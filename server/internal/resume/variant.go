package resume

import (
	"pivotpath/server/internal/promo"
	"context"
	"encoding/json"
	"log"
	"strings"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/reviewasset"
)

// Variant 岗位对齐（standard 选主简历 / light 上传即对齐）。
type Variant struct {
	ID              string         `json:"variant_id"`
	Status          string         `json:"status"`
	Mode            string         `json:"mode"`
	MasterHistoryID string         `json:"master_history_id"`
	NewHistoryID    string         `json:"new_history_id,omitempty"`
	KeywordCoverage map[string]any `json:"keyword_coverage,omitempty"`
	ChangesSummary  []string       `json:"changes_summary,omitempty"`
	Unapproved      []string       `json:"unapproved_changes,omitempty"`
	Warnings        []any          `json:"warnings,omitempty"`
	FullText        string         `json:"full_text,omitempty"`
	Error           string         `json:"error,omitempty"`
	CreatedAt       string         `json:"created_at"`
}

// StartVariant 岗位对齐。position = JD 目标岗位（iOS 岗位详情有 jobTitle 时直传；缺失时由
// master 版本岗位快照/company 回退）。direction_id 由同名 active 方向或 master 版本继承。
func (s *Service) StartVariant(accountID, mode, historyID, resumeText, jd, company, position, outputLang string) (string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "standard" && mode != "light" {
		return "", errf("mode 必须是 standard 或 light")
	}
	if mode == "light" && !s.ent().Enabled("feature.light_align") {
		return "", &GateError{Code: "FEATURE_DISABLED", Msg: "轻量岗位对齐当前未开放（后台 feature.light_align）"}
	}
	if mode == "standard" {
		h, err := s.getHistory(accountID, historyID)
		if err != nil {
			return "", err
		}
		if h == "" {
			return "", errf("master resume not found")
		}
		resumeText = h
	} else if len([]rune(strings.TrimSpace(resumeText))) < 50 {
		return "", errf("light 对齐需要粘贴简历文本（≥50 字）")
	}
	jd = strings.TrimSpace(jd)
	if jd == "" {
		return "", errf("JD 不能为空")
	}
	id := newID("vr")
	// r11：唯一配额入口（cap 读 quota.<tier>.align_per_month；免费默认 0 → PAYWALL_REQUIRED）。
	if promo.Take(s.DB, accountID, promo.KindOf(entitlements.FeatureAlign), id) {
		// 走推广钱包，不扣原配额
	} else if _, err := s.ent().Consume(accountID, entitlements.FeatureAlign, id); err != nil {
		return "", err
	}
	now := nowISO()
	_, err := s.DB.Exec(`INSERT INTO variant_runs(id,account_id,mode,master_history_id,jd_text,jd_hash,company_name,status,quota_counted,created_at)
		VALUES(?,?,?,?,?,?,?, 'queued', 1, ?)`, id, accountID, mode, historyID, jd, sha256Hex(jd), company, now)
	if err != nil {
		s.ent().Refund(accountID, entitlements.FeatureAlign, id)
		return "", err
	}
	go s.RunVariant(context.Background(), id, accountID, mode, resumeText, jd, company, position, outputLang)
	return id, nil
}

// StartJobVariant r72 按岗位生成变体：同岗位幂等复用；align 在 LLM 前扣；失败不退，
// 但内部自动免费重试一次（retry_count 0→1）。返回复用/新建的 variant_run id。
func (s *Service) StartJobVariant(accountID, jobID, historyID, jd, company, position, outputLang string) (string, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return "", errf("job_id 不能为空")
	}
	var existing string
	if err := s.DB.QueryRow(`SELECT id FROM variant_runs WHERE account_id=? AND job_id=? LIMIT 1`, accountID, jobID).Scan(&existing); err == nil && existing != "" {
		return existing, nil
	}
	if strings.TrimSpace(historyID) == "" {
		return "", errf("缺少方向主简历")
	}
	resumeText, err := s.getHistory(accountID, historyID)
	if err != nil || strings.TrimSpace(resumeText) == "" {
		return "", errf("主简历不存在")
	}
	jd = strings.TrimSpace(jd)
	if jd == "" {
		return "", errf("岗位 JD 为空")
	}
	id := newID("vr")
	if promo.Take(s.DB, accountID, promo.KindOf(entitlements.FeatureAlign), id) {
		// 走推广钱包
	} else if _, err := s.ent().Consume(accountID, entitlements.FeatureAlign, id); err != nil {
		return "", err
	}
	now := nowISO()
	if _, err := s.DB.Exec(`INSERT INTO variant_runs(id,account_id,mode,master_history_id,jd_text,jd_hash,company_name,status,quota_counted,job_id,retry_count,created_at)
		VALUES(?,?,'standard',?,?,?,?, 'queued', 1, ?, 0, ?)`,
		id, accountID, historyID, jd, sha256Hex(jd), company, jobID, now); err != nil {
		return "", err
	}
	go s.RunVariant(context.Background(), id, accountID, "standard", resumeText, jd, company, position, outputLang)
	return id, nil
}

// JobVariant 岗位变体状态（复用/生成中/完成）。
func (s *Service) JobVariant(accountID, jobID string) (map[string]any, error) {
	var id, status, output, p2, errMsg, created string
	var retry int
	if err := s.DB.QueryRow(`SELECT id,status,COALESCE(output_history_id,''),COALESCE(p2_output_json,''),COALESCE(error,''),created_at,COALESCE(retry_count,0)
		FROM variant_runs WHERE account_id=? AND job_id=? ORDER BY created_at DESC LIMIT 1`, accountID, jobID).
		Scan(&id, &status, &output, &p2, &errMsg, &created, &retry); err != nil {
		return nil, errf("该岗位尚未生成变体")
	}
	return map[string]any{"variant_run_id": id, "status": status, "output_history_id": output,
		"p2_output_json": p2, "error": errMsg, "retry_count": retry, "created_at": created}, nil
}

func (s *Service) getHistory(accountID, historyID string) (string, error) {
	if historyID == "" {
		return "", nil
	}
	var text string
	err := s.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id=? AND account_id=?`, historyID, accountID).Scan(&text)
	if err != nil {
		return "", nil
	}
	return text, nil
}

func (s *Service) RunVariant(ctx context.Context, id, accountID, mode, resumeText, jd, company, requestedPosition, outputLang string) {
	var jobID string
	_ = s.DB.QueryRow(`SELECT COALESCE(job_id,'') FROM variant_runs WHERE id=?`, id).Scan(&jobID)
	fail := func(msg string) {
		_, _ = s.DB.Exec(`UPDATE variant_runs SET status='failed', error=?, completed_at=? WHERE id=?`, msg, nowISO(), id)
		if jobID == "" {
			s.ent().Refund(accountID, entitlements.FeatureAlign, id) // 普通对齐失败退款；批量投递不退款
			return
		}
		// r72 批量投递：失败不退；允许一次免费重试（不重新扣费）。
		var retry int
		_ = s.DB.QueryRow(`SELECT COALESCE(retry_count,0) FROM variant_runs WHERE id=?`, id).Scan(&retry)
		if retry < 1 {
			_, _ = s.DB.Exec(`UPDATE variant_runs SET retry_count=retry_count+1, status='queued', error='' WHERE id=?`, id)
			go s.RunVariant(context.Background(), id, accountID, mode, resumeText, jd, company, requestedPosition, outputLang)
		}
	}
	if outputLang == "" {
		outputLang = "en"
	}
	// r55：variant 只有一个对齐语义（有 master 或粘贴文本），统一使用 ALIGN_JD；
	// 旧 ALIGN_LIGHT 仅保留历史版本/兼容，不再作为独立 Prompt。
	slot := "ALIGN_JD_EN"
	embed := alignJDTemplate
	if normalizeLangCode(outputLang) == LangChinese {
		slot, embed = "ALIGN_JD_ZH", alignJDTemplateZH
	}
	vars := map[string]string{
		"MASTER_RESUME":      sanitize(capRunes(resumeText, 60000)),
		"JD_TEXT":            sanitize(capRunes(jd, 20000)),
		"COMPANY_NAME":       sanitize(company),
		"PROTECTED_FACTS":    "",
		"TERMS_NOT_TO_CLAIM": "",
		"OUTPUT_LANGUAGE":    outputLang,
	}
	tmpl, ver := s.promptTemplate(slot, embed)
	log.Printf("[resume] align input prompt=%s source=%s", slot, promptSourceLabel(ver))
	_, _ = s.DB.Exec(`UPDATE variant_runs SET status='running' WHERE id=?`, id)
	resp, err := s.LLM.CompleteText(ctx, accountID, slot, "", renderPrompt(tmpl, vars), 80000, 0.2)
	if err != nil {
		fail("模型调用失败: " + err.Error())
		return
	}
	m, jrep, err := parseJSONObjectDetailed(resp.Text, nil)
	if err != nil || jrep.Truncated {
		// r61d：截断（括号/字符串在 EOF 未配平）与解析失败一样，都不允许直接交付：
		// 半截 bullet 会原样进投递版。给一次「补全/修复」重发；仍截断则失败退款。
		var repairPrompt string
		if err != nil {
			repairPrompt = "你上一次返回的 JSON 不合法（错误：" + err.Error() + "）。只修复 JSON 语法（括号/引号/逗号/键），不要改内容，返回一个完整 minified JSON 对象，不要 Markdown。\n\n"
		} else {
			repairPrompt = "你上一次返回的 JSON 在末尾被截断（字符串/括号未闭合）。请返回一个完整 minified JSON 对象：补齐被截断的内容，确保所有字符串/数组/对象都闭合；不要 Markdown、不要在 JSON 外解释。\n\n"
		}
		rep, rerr := s.LLM.CompleteText(ctx, accountID, slot, "", repairPrompt+capRunes(resp.Text, 50000), 80000, 0.1)
		if rerr == nil {
			m, jrep, err = parseJSONObjectDetailed(rep.Text, nil)
		}
		if err != nil {
			fail("JSON 解析失败（repair 后）: " + err.Error())
			return
		}
		if jrep.Truncated {
			fail("输出被截断（repair 后括号/引号仍未闭合），未交付半截内容")
			return
		}
	}
	m = normalizeFlatVariant(m)
	resume := strMap(m["resume"])
	text := renderResumeText(resume)
	if text == "" {
		fail("输出缺少 resume")
		return
	}
	if strings.Contains(text, "{{") || strings.Contains(text, "```") {
		fail("输出含占位符或 Markdown")
		return
	}
	now := nowISO()
	// v7.1 r25（IV-P0-02）：variant 版本也落岗位/方向——岗位取 JD 目标岗位（请求直传）→
	// master 版本岗位快照 → company；方向取同名 active 方向 → master 已锁方向。拿不到留空。
	position, directionID := s.variantResumeMeta(accountID, id, requestedPosition, company)
	histID := newID("ver")
	if _, err := s.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,is_master,variant_of,variant_mode,position,direction_id,created_at)
		VALUES(?,?,?,'variant',?,?,?,0,?,?,?,?,?)`, histID, accountID, "", id, text, sha256Hex(text), id, mode, position, directionID, now); err != nil {
		fail("写 resume_history 失败: " + err.Error())
		return
	}
	// v7.1 r28：variant 继承父版本的评审资产（source=variant；seat 沿用父资产主席）。
	// 没有父资产就留空——面试 Create 走「无资产」回退，不猜、不复制最近 reported。
	s.copyReviewAssetForVariant(accountID, id, histID, position, company, sha256Hex(jd))
	kw, _ := json.Marshal(m["keyword_coverage"])
	raw, _ := json.Marshal(m)
	_, _ = s.DB.Exec(`UPDATE variant_runs SET status='done', output_history_id=?, p2_output_json=?, keyword_coverage_json=?, completed_at=? WHERE id=?`,
		histID, string(raw), string(kw), now, id)
	// 埋点：岗位对齐真实完成（新版本已落库）；只放 ID/枚举/计数，不放简历/JD 正文。
	var masterID string
	_ = s.DB.QueryRow(`SELECT master_history_id FROM variant_runs WHERE id=?`, id).Scan(&masterID)
	s.emit("variant_created", accountID, map[string]any{
		"variant_id": id, "mode": mode, "master_history_id": masterID,
		"history_id": histID, "jd_chars": len([]rune(jd)),
	})
}

// copyReviewAssetForVariant 把父版本的评审资产复制到 variant 新版本。
// 失败不阻断 variant（资产可由启动/懒回填补齐），但绝不把别的版本资产塞进来。
func (s *Service) copyReviewAssetForVariant(accountID, variantID, newHistoryID, position, company, jdHash string) {
	if s.DB == nil || strings.TrimSpace(newHistoryID) == "" {
		return
	}
	var masterID string
	_ = s.DB.QueryRow(`SELECT COALESCE(master_history_id,'') FROM variant_runs WHERE id=? AND account_id=?`,
		variantID, accountID).Scan(&masterID)
	if strings.TrimSpace(masterID) == "" || masterID == newHistoryID {
		return
	}
	parent, err := reviewasset.GetByHistory(s.DB, accountID, masterID)
	if err != nil {
		log.Printf("[resume] variant %s 父版本 %s 无评审资产，留空（不猜）", variantID, masterID)
		return
	}
	child := reviewasset.CloneForVariant(parent, accountID, newHistoryID, position, company, jdHash, reviewasset.SourceVariant, "")
	if _, err := reviewasset.Insert(s.DB, child); err != nil {
		log.Printf("[resume] variant %s 复制评审资产失败（保留父资产，不影响生成）: %v", variantID, err)
	}
}

// variantResumeMeta 解析 variant 版本岗位/方向（IV-P0-02）。
// position 优先级：请求目标岗位（岗位详情 jobTitle）→ master 版本 position → company（对齐目标公司，
// 与「JD 目标岗位/company」口径一致）；direction_id：同名 active 方向 → master 版本已锁方向。
// 全部拿不到就留空——面试首页会出「绑定岗位/方向」修复卡，服务端 Create 明确 400，不静默猜。
func (s *Service) variantResumeMeta(accountID, variantID, requestedPosition, company string) (position, directionID string) {
	position = strings.TrimSpace(capRunes(requestedPosition, 120))
	var masterID, masterPos, masterDir string
	_ = s.DB.QueryRow(`SELECT COALESCE(master_history_id,'') FROM variant_runs WHERE id=? AND account_id=?`, variantID, accountID).Scan(&masterID)
	if masterID != "" {
		_ = s.DB.QueryRow(`SELECT COALESCE(position,''), COALESCE(direction_id,'') FROM resume_history WHERE id=? AND account_id=?`,
			masterID, accountID).Scan(&masterPos, &masterDir)
	}
	if position == "" {
		position = strings.TrimSpace(masterPos)
	}
	if position == "" {
		position = strings.TrimSpace(capRunes(company, 120))
	}
	if position != "" {
		_ = s.DB.QueryRow(`SELECT id FROM directions WHERE account_id=? AND status='active' AND title=? ORDER BY created_at DESC LIMIT 1`,
			accountID, position).Scan(&directionID)
	}
	if directionID == "" && masterDir != "" && (masterPos == "" || position == strings.TrimSpace(masterPos)) {
		directionID = masterDir
	}
	if position == "" && directionID != "" {
		_ = s.DB.QueryRow(`SELECT COALESCE(title,'') FROM directions WHERE id=? AND account_id=?`, directionID, accountID).Scan(&position)
	}
	return strings.TrimSpace(position), strings.TrimSpace(directionID)
}

func (s *Service) GetVariant(accountID, id string) (*Variant, error) {
	var v Variant
	var raw, kw, errMsg string
	err := s.DB.QueryRow(`SELECT id,mode,master_history_id,status,COALESCE(output_history_id,''),COALESCE(p2_output_json,''),COALESCE(keyword_coverage_json,''),COALESCE(error,''),created_at
		FROM variant_runs WHERE id=? AND account_id=?`, id, accountID).
		Scan(&v.ID, &v.Mode, &v.MasterHistoryID, &v.Status, &v.NewHistoryID, &raw, &kw, &errMsg, &v.CreatedAt)
	if err != nil {
		return nil, errf("variant not found")
	}
	if raw != "" {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil {
			v.FullText = renderResumeText(m["resume"])
			v.ChangesSummary = strSlice(m["change_log"])
			v.Unapproved = strSlice(m["unapproved_changes"])
			if arr, ok := m["warnings"].([]any); ok {
				v.Warnings = arr
			}
		}
	}
	if kw != "" {
		_ = json.Unmarshal([]byte(kw), &v.KeywordCoverage)
	}
	v.Error = errMsg
	if v.Status == "done" && v.FullText == "" {
		v.Status = "needs_attention"
		v.Error = "variant output empty"
	}
	return &v, nil
}

// Direction 方向探索。
type Direction struct {
	ID        string         `json:"direction_id"`
	Status    string         `json:"status"`
	Output    map[string]any `json:"output,omitempty"`
	Error     string         `json:"error,omitempty"`
	CreatedAt string         `json:"created_at"`
}

func (s *Service) StartDirection(accountID, resumeText, targetContext, outputLang string) (string, error) {
	if len([]rune(strings.TrimSpace(resumeText))) < 50 {
		return "", errf("方向探索需要简历文本（≥50 字）")
	}
	id := newID("dr")
	// r11：唯一配额入口（免费 lifetime 1 / 标准 3 次/月 / Brag 默认 0 → PAYWALL_REQUIRED）。
	if promo.Take(s.DB, accountID, promo.KindOf(entitlements.FeatureDirection), id) {
		// 走推广钱包
	} else if _, err := s.ent().Consume(accountID, entitlements.FeatureDirection, id); err != nil {
		return "", err
	}
	_, err := s.DB.Exec(`INSERT INTO direction_runs(id,account_id,resume_text,target_context,status,quota_counted,created_at) VALUES(?,?,?,?, 'queued',1,?)`,
		id, accountID, capRunes(resumeText, 60000), targetContext, nowISO())
	if err != nil {
		s.ent().Refund(accountID, entitlements.FeatureDirection, id)
		return "", err
	}
	go s.RunDirection(context.Background(), id, accountID, resumeText, targetContext, outputLang)
	return id, nil
}

func (s *Service) RunDirection(ctx context.Context, id, accountID, resumeText, targetContext, outputLang string) {
	fail := func(msg string) {
		_, _ = s.DB.Exec(`UPDATE direction_runs SET status='failed', error=?, completed_at=? WHERE id=?`, msg, nowISO(), id)
		s.ent().Refund(accountID, entitlements.FeatureDirection, id) // 失败退配额（幂等）
	}
	if outputLang == "" {
		outputLang = "en"
	}
	vars := map[string]string{
		"RESUME_TEXT":     sanitize(capRunes(resumeText, 60000)),
		"TARGET_CONTEXT":  sanitize(capRunes(targetContext, 10000)),
		"OUTPUT_LANGUAGE": outputLang,
	}
	tmpl, ver := s.promptTemplate("DIRECTION_EXPLORE", directionTemplate)
	log.Printf("[resume] direction input prompt=DIRECTION_EXPLORE source=%s", promptSourceLabel(ver))
	_, _ = s.DB.Exec(`UPDATE direction_runs SET status='running' WHERE id=?`, id)
	resp, err := s.LLM.CompleteText(ctx, accountID, "DIRECTION_EXPLORE", "", renderPrompt(tmpl, vars), 20000, 0.3)
	if err != nil {
		fail("模型调用失败: " + err.Error())
		return
	}
	m, err := parseJSONObject(resp.Text)
	if err != nil {
		fail("JSON 解析失败: " + err.Error())
		return
	}
	dirs, _ := m["directions"].([]any)
	if len(dirs) < 2 {
		fail("directions 少于 2 条")
		return
	}
	raw, _ := json.Marshal(m)
	_, _ = s.DB.Exec(`UPDATE direction_runs SET status='done', output_json=?, completed_at=? WHERE id=?`, string(raw), nowISO(), id)
	// 埋点：方向探索真实完成（cards=模型给出的方向数）。
	s.emit("direction_explored", accountID, map[string]any{
		"direction_id": id, "cards": len(dirs),
	})
}

func (s *Service) GetDirection(accountID, id string) (*Direction, error) {
	var d Direction
	var raw, errMsg string
	err := s.DB.QueryRow(`SELECT id,status,COALESCE(output_json,''),COALESCE(error,''),created_at FROM direction_runs WHERE id=? AND account_id=?`, id, accountID).
		Scan(&d.ID, &d.Status, &raw, &errMsg, &d.CreatedAt)
	if err != nil {
		return nil, errf("direction not found")
	}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &d.Output)
	}
	d.Error = errMsg
	return &d, nil
}

func strSlice(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func textItem(v any) map[string]any {
	if s, ok := v.(string); ok {
		return map[string]any{"text": s, "src": []any{}, "ops": []any{}}
	}
	m := strMap(v)
	if m == nil {
		return map[string]any{"text": "", "src": []any{}, "ops": []any{}}
	}
	if _, ok := m["text"]; !ok {
		m["text"] = str(m["value"])
	}
	if _, ok := m["src"]; !ok {
		m["src"] = []any{}
	}
	if _, ok := m["ops"]; !ok {
		m["ops"] = []any{}
	}
	return m
}

func textList(v any) []any {
	out := []any{}
	switch x := v.(type) {
	case string:
		for _, p := range strings.Split(x, ",") {
			if strings.TrimSpace(p) != "" {
				out = append(out, textItem(strings.TrimSpace(p)))
			}
		}
	case []any:
		for _, it := range x {
			out = append(out, textItem(it))
		}
	}
	return out
}

// normalizeFlatVariant 兼容模型把 resume 平铺在根上的情况（light 对齐常见）。
func normalizeFlatVariant(m map[string]any) map[string]any {
	if rv, ok := m["resume"].(map[string]any); ok && len(rv) > 0 {
		if h, ok2 := rv["header"].(map[string]any); ok2 && len(h) > 0 {
			return m
		}
		if len(arr(rv["sections"])) > 0 {
			return m
		}
		m["resume"] = flatToResume(rv)
		return m
	}
	if _, ok := m["name"]; ok || m["experience"] != nil || m["summary"] != nil {
		m["resume"] = flatToResume(m)
	}
	return m
}

func flatToResume(m map[string]any) map[string]any {
	r := map[string]any{}
	headline := str(m["headline"])
	if headline == "" {
		headline = str(m["title"])
	}
	header := map[string]any{
		"name":     str(m["name"]),
		"headline": map[string]any{"text": headline, "src": []any{}, "ops": []any{}},
		"contacts": []any{},
		"links":    []any{},
	}
	r["header"] = header
	sections := []any{}
	if s := str(m["summary"]); s != "" {
		sections = append(sections, map[string]any{"id": "summary", "type": "paragraphs", "title": "Summary", "src": []any{}, "items": []any{textItem(s)}})
	}
	if ex, ok := m["experience"].([]any); ok && len(ex) > 0 {
		entries := []any{}
		for _, e := range ex {
			em := strMap(e)
			if em == nil {
				continue
			}
			entries = append(entries, map[string]any{
				"organization": str(em["company"]), "role": str(em["title"]),
				"location": str(em["location"]), "period": str(em["dates"]),
				"src": []any{}, "summary": []any{}, "bullets": textList(em["bullets"]),
			})
		}
		sections = append(sections, map[string]any{"id": "experience", "type": "experience", "title": "Experience", "src": []any{}, "entries": entries})
	}
	if pr, ok := m["projects"].([]any); ok && len(pr) > 0 {
		entries := []any{}
		for _, e := range pr {
			em := strMap(e)
			if em == nil {
				continue
			}
			entries = append(entries, map[string]any{
				"organization": str(em["name"]), "role": "", "location": "", "period": str(em["dates"]),
				"src": []any{}, "summary": []any{}, "bullets": textList(em["bullets"]),
			})
		}
		sections = append(sections, map[string]any{"id": "projects", "type": "experience", "title": "Projects", "src": []any{}, "entries": entries})
	}
	if ed, ok := m["education"].([]any); ok && len(ed) > 0 {
		entries := []any{}
		for _, e := range ed {
			em := strMap(e)
			if em == nil {
				continue
			}
			entries = append(entries, map[string]any{
				"organization": str(em["school"]), "role": str(em["degree"]),
				"location": str(em["location"]), "period": str(em["dates"]),
				"src": []any{}, "summary": []any{}, "bullets": []any{},
			})
		}
		sections = append(sections, map[string]any{"id": "education", "type": "education", "title": "Education", "src": []any{}, "entries": entries})
	}
	if sk := m["skills"]; sk != nil {
		items := textList(sk)
		if len(items) > 0 {
			sections = append(sections, map[string]any{"id": "skills", "type": "skills", "title": "Skills", "src": []any{}, "groups": []any{map[string]any{"label": nil, "items": items}}})
		}
	}
	r["sections"] = sections
	return r
}
