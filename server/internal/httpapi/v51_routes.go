// v51_routes.go — v5.1 W9/W10 第一刀：方向探索 + 弹药库/盘点/教练卡。
// 设计原则：端点无 LLM/未配槽位时返回可用的确定性兜底（不阻塞 UI）；有 key 时走 flash/full 槽位。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/bragcoach"
	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/commerce"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/deepdig"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
)

func v51ID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (s *Server) routesV51() {
	m := s.mux
	m.HandleFunc("POST /api/discovery/start", s.requireAuthOrDevice(s.handleDiscoveryStart))
	m.HandleFunc("POST /api/discovery/answer", s.requireAuthOrDevice(s.handleDiscoveryAnswer))
	m.HandleFunc("POST /api/discovery/directions", s.requireAuthOrDevice(s.handleDiscoveryDirections))
	m.HandleFunc("POST /api/discovery/mirror-input", s.requireAuthOrDevice(s.handleDiscoveryMirrorInput))
	m.HandleFunc("POST /api/discovery/assemble", s.requireAuthOrDevice(s.handleDiscoveryAssemble))
	m.HandleFunc("POST /api/discovery/deep", s.requireAuthOrDevice(s.handleDiscoveryDeep))
	m.HandleFunc("GET /api/role-profile", s.requireAuthOrDevice(s.handleRoleProfile))
	m.HandleFunc("GET /api/mining/progress", s.requireAuthOrDevice(s.handleMiningProgress))
	m.HandleFunc("POST /api/mining/run", s.requireAuthOrDevice(s.handleMiningRun))
	m.HandleFunc("POST /api/mining/deep-analysis", s.requireAuthOrDevice(s.handleMiningDeepAnalysis))
	m.HandleFunc("POST /api/mining/attach", s.requireAuthOrDevice(s.handleMiningAttach))
	m.HandleFunc("POST /api/coach/generate", s.requireAuthOrDevice(s.handleCoachGenerate))
	m.HandleFunc("GET /api/coach/card", s.requireAuthOrDevice(s.handleCoachGet))
	m.HandleFunc("POST /api/coach/check", s.requireAuthOrDevice(s.handleCoachCheck))
	m.HandleFunc("POST /api/review/card/ask", s.requireAuthOrDevice(s.handleReviewAsk))
	m.HandleFunc("GET /api/mining/market-alert", s.requireAuthOrDevice(s.handleMarketAlert))
	m.HandleFunc("POST /api/resume/structure", s.requireAuthOrDevice(s.handleResumeStructure))
	m.HandleFunc("POST /api/discovery/match", s.requireAuthOrDevice(s.handleDiscoveryMatch))
	m.HandleFunc("POST /api/discovery/resolve", s.requireAuthOrDevice(s.handleDiscoveryResolve))
	m.HandleFunc("GET /api/me/direction", s.requireAuthOrDevice(s.handleMeDirection))
	m.HandleFunc("GET /api/interview/pack", s.requireAuthOrDevice(s.handleInterviewPack))
}

/* ---------- helpers ---------- */

func (s *Server) v51LatestResume(accID string) (text, digID, position string) {
	// r61：优先用「用户最近一次解析过的简历」——他刚粘贴进来的那份才是要挖方向的那份。
	// 之前只看 resume_history / deep_digs，导致「同一账号有多份简历」时挖的是旧的那份。
	_ = s.Store.DB.QueryRow(`SELECT cleaned_text FROM resume_snapshots
		WHERE account_id=? AND COALESCE(cleaned_text,'')<>''
		ORDER BY created_at DESC, rowid DESC LIMIT 1`, accID).Scan(&text)
	// text 兜底链：深度盘点 → 版本线（保持 r61 行为）。
	if strings.TrimSpace(text) == "" {
		_ = s.Store.DB.QueryRow(`SELECT resume_text, id FROM deep_digs WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accID).Scan(&text, &digID)
	}
	if strings.TrimSpace(text) == "" {
		_ = s.Store.DB.QueryRow(`SELECT full_text, COALESCE(dig_id,''), COALESCE(position,'') FROM resume_history WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accID).Scan(&text, &digID, &position)
	}
	// r61d 回归修复：position/dig 的来源必须与 text 解耦。
	// 快照命中时上面两个兜底分支都不会跑，digID/position 会一直是空 —— direction_cards
	// 查询依赖 digID，于是「有快照的用户」position 恒为空（/api/me/direction 空、方向卡丢失）。
	if digID == "" {
		_ = s.Store.DB.QueryRow(`SELECT id FROM deep_digs WHERE account_id=? AND state='reported'
			ORDER BY created_at DESC, rowid DESC LIMIT 1`, accID).Scan(&digID)
	}
	if position == "" {
		// 简历版本上的岗位快照比方向卡更贴近「用户当前岗位」；取最近一条非空值。
		_ = s.Store.DB.QueryRow(`SELECT COALESCE(position,'') FROM resume_history
			WHERE account_id=? AND COALESCE(position,'')<>''
			ORDER BY created_at DESC, rowid DESC LIMIT 1`, accID).Scan(&position)
	}
	if position == "" && digID != "" {
		_ = s.Store.DB.QueryRow(`SELECT title FROM direction_cards WHERE deep_dig_id=? ORDER BY rank LIMIT 1`, digID).Scan(&position)
	}
	return
}

// normalizeDiscoveryLanguage 把常见语言写法归一为两位小写代码；未知值原样小写返回，
// 这样新增 S51_<LANG> prompt 文件即可生效，不需要改调用点。
func normalizeDiscoveryLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh_cn", "zh-hans", "zh_hans", "cn", "chinese", "中文", "简体中文":
		return "zh"
	case "en", "en-us", "en_us", "en-gb", "english", "英文", "英语":
		return "en"
	case "ja", "ja-jp", "jp", "japanese", "日本語", "日语":
		return "ja"
	case "ko", "ko-kr", "kr", "korean", "한국어", "韩语":
		return "ko"
	case "es", "es-es", "spanish", "西班牙语":
		return "es"
	case "de", "de-de", "german", "德语":
		return "de"
	case "fr", "fr-fr", "french", "法语":
		return "fr"
	case "pt", "pt-br", "portuguese", "葡萄牙语":
		return "pt"
	case "it", "it-it", "italian", "意大利语":
		return "it"
	case "ru", "ru-ru", "russian", "俄语":
		return "ru"
	}
	return strings.ToLower(strings.TrimSpace(lang))
}

// discoveryLanguageOfText 从简历原文判断语言（不新增 DB 查询）：
// 假名→ja、谚文→ko、汉字占比≥30%→zh、西里尔→ru，其余按 en。
// 只用于选 S51_<LANG> 槽位；尚无对应 prompt 的语言会自动回退 S51_EN。
func discoveryLanguageOfText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	var han, kana, hangul, cyrillic, latin int
	for _, r := range text {
		switch {
		case (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0xF900 && r <= 0xFAFF):
			han++
		case (r >= 0x3040 && r <= 0x30FF) || (r >= 0x31F0 && r <= 0x31FF):
			kana++
		case r >= 0xAC00 && r <= 0xD7AF:
			hangul++
		case r >= 0x0400 && r <= 0x04FF:
			cyrillic++
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
			latin++
		}
	}
	total := han + kana + hangul + cyrillic + latin
	if total == 0 {
		return ""
	}
	ratio := func(n int) float64 { return float64(n) / float64(total) }
	switch {
	case ratio(kana) >= 0.10: // 日文常同时含大量汉字，先看假名
		return "ja"
	case ratio(hangul) >= 0.30:
		return "ko"
	case ratio(han) >= 0.30:
		return "zh"
	case ratio(cyrillic) >= 0.30:
		return "ru"
	}
	return "en"
}

// DiscoverySlotForLanguage 方向卡槽位选择（与 P1/P2 的语言拆分同口径）：
// S51_<LANG> 存在则用；否则 zh→S51_ZH、其余语言→S51_EN；再缺则回退语言中立的 S51。
// 多语言扩展只加 server/config/prompts/s51_<lang>.json，不改 handler。
func (s *Server) DiscoverySlotForLanguage(lang string) string {
	return discoverySlotForLanguage(lang, func(slot string) bool {
		return s != nil && s.Cfg != nil && s.Cfg.Slot(slot) != nil
	})
}

func discoverySlotForLanguage(lang string, exists func(string) bool) string {
	if exists == nil {
		return "S51"
	}
	lang = normalizeDiscoveryLanguage(lang)
	if lang == "" {
		return "S51" // 无简历/无语言：语言中立兜底
	}
	if exists("S51_" + strings.ToUpper(lang)) {
		return "S51_" + strings.ToUpper(lang)
	}
	// 已知/未知语言的兜底：中文回落语言中立的 S51（自带中文），其余回落英文，再回退 S51。
	if lang != "zh" && exists("S51_EN") {
		return "S51_EN"
	}
	return "S51"
}

// discoverySlotForResume 语言来源 = 本次实际使用的简历原文（优先最近简历），不新增查询。
func (s *Server) discoverySlotForResume(resume string) (slot, lang string) {
	lang = discoveryLanguageOfText(resume)
	return s.DiscoverySlotForLanguage(lang), lang
}

func v51FirstSentence(text string, max int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	cut := []rune(text)
	if len(cut) > max {
		cut = cut[:max]
	}
	return string(cut)
}

func v51AnswerText(answers map[string]string) string {
	var b strings.Builder
	for _, v := range answers {
		if strings.TrimSpace(v) != "" {
			b.WriteString(v)
			b.WriteString("\n")
		}
	}
	return strings.TrimSpace(b.String())
}

func v51QuestionsFallback(resume string) []map[string]any {
	anchor := v51FirstSentence(resume, 42)
	if anchor == "" {
		anchor = "你刚才说的经历"
	}
	return []map[string]any{
		{"id": "q1", "text": "先说说你最近一段最投入的工作——你具体负责什么、做成了什么？",
			"standard":   "这个方向通常看：结果可量化、职责边界清楚、能说清你的个人贡献。",
			"prompt":     "你从事过哪些相关工作？盯过哪些指标？",
			"speed_hint": "现在不行也可以先写上，后面赶紧补——模拟面试帮你兑现。",
			"anchor":     "你在简历里写了：" + anchor},
		{"id": "q2", "text": "哪件事是你主动推动、而不是被安排的？当时最难的取舍是什么？",
			"standard":   "面试官想判断：你是执行者还是能独立判断的人。",
			"prompt":     "你做过哪些需要自己拍板的决定？",
			"speed_hint": "现在不行也可以先写上，后面赶紧补——模拟面试帮你兑现。",
			"anchor":     "你在简历里写了：" + anchor},
		{"id": "q3", "text": "如果换到你想去的方向，你觉得哪段经历最能迁移过去？",
			"standard":   "转方向看：可迁移能力、学习速度、对新方向关键指标的理解。",
			"prompt":     "你接触过新方向的哪些工作或指标？",
			"speed_hint": "现在不行也可以先写上，后面赶紧补——模拟面试帮你兑现。",
			"anchor":     "你在简历里写了：" + anchor},
	}
}

func (s *Server) v51DirectionsFallback(accID, position string) []map[string]any {
	out := []map[string]any{}
	rows, err := s.Store.DB.Query(`SELECT title, COALESCE(pool_position,'') FROM direction_cards WHERE account_id=? ORDER BY rank LIMIT 4`, accID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var t, p string
			if rows.Scan(&t, &p) == nil && strings.TrimSpace(t) != "" {
				if p == "" {
					p = t
				}
				out = append(out, map[string]any{"title": t, "typical_roles": []string{p}, "confidence": 0.72,
					"evidence": []string{"来自你的简历与方向卡"}, "gaps": []string{"补充一个可量化结果"}, "steps": []string{"先补一条相关经历", "用面试练到能讲"}})
			}
		}
	}
	if len(out) == 0 {
		title := position
		if title == "" {
			title = "产品经理"
		}
		out = append(out, map[string]any{"title": title, "typical_roles": []string{title, "产品助理"}, "confidence": 0.55,
			"evidence": []string{"来自你刚才的回答"}, "gaps": []string{"信息不足——再答几题可以补全"}, "steps": []string{"补一段相关项目", "做一次模拟面试"}})
		out = append(out, map[string]any{"title": "运营 / 增长", "typical_roles": []string{"用户运营", "增长运营"}, "confidence": 0.45,
			"evidence": []string{"来自可迁移能力"}, "gaps": []string{"信息不足——再答几题可以补全"}, "steps": []string{"补一条数据结果"}})
	}
	return out
}

func v51ProfileFallback(direction, tier string) map[string]any {
	if direction == "" {
		direction = "产品经理"
	}
	return map[string]any{
		"direction": direction, "tier": tier,
		"keywords": map[string]any{"base": []string{"需求分析", "用户研究", "数据分析", "SQL", "Python", "原型设计"}, "advanced": []string{"商业判断", "增长实验", "跨团队协作", "AI 产品"}},
		"requirements": []map[string]any{
			{"id": "r1", "title": "数据分析", "detail": "能独立取数、看懂漏斗与留存，用数据判断优先级。", "metric": "SQL / 转化率 / 留存"},
			{"id": "r2", "title": "用户研究", "detail": "能设计访谈与问卷，把用户语言转成需求。", "metric": "访谈样本 / 需求命中"},
			{"id": "r3", "title": "需求与优先级", "detail": "能说清为什么先做这个、不做那个。", "metric": "ROI / 影响面"},
			{"id": "r4", "title": "项目推进", "detail": "能协调研发/设计/运营，把项目按时落地。", "metric": "上线时间 / 交付范围"},
			{"id": "r5", "title": "结果闭环", "detail": "能说清上线后的业务结果与复盘。", "metric": "转化率 / 留存 / 收入"},
			{"id": "r6", "title": "行业理解", "detail": "知道这个方向的关键指标与竞争格局。", "metric": "行业关键指标"},
		},
		"screening_line":  []string{"SQL", "数据分析", "用户研究", "项目落地"},
		"interview_focus": []string{"讲清一个完整项目", "数据结果与归因", "失败复盘"},
		"sample_writing":  "负责〔项目/模块〕，通过〔方法/动作〕将〔核心指标〕从〔X〕提升到〔Y〕，覆盖〔范围〕。",
	}
}

func (s *Server) v51GetSession(accID, sid string) (map[string]any, error) {
	var id, resume, hint, questions, answers, directions, profile, manifest, stage string
	err := s.Store.DB.QueryRow(`SELECT id,resume_text,direction_hint,questions_json,answers_json,directions_json,profile_json,manifest_json,stage
		FROM discovery_sessions WHERE id=? AND account_id=?`, sid, accID).Scan(&id, &resume, &hint, &questions, &answers, &directions, &profile, &manifest, &stage)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "resume_text": resume, "direction_hint": hint, "stage": stage,
		"questions_json": questions, "answers_json": answers, "directions_json": directions, "profile_json": profile, "manifest_json": manifest}, nil
}

/* ---------- discovery ---------- */

func (s *Server) handleDiscoveryStart(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		ResumeText    string `json:"resume_text"`
		DirectionHint string `json:"direction_hint"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	resume := strings.TrimSpace(req.ResumeText)
	position := ""
	if resume == "" {
		resume, _, position = s.v51LatestResume(acc.ID)
	}
	if strings.TrimSpace(req.DirectionHint) != "" {
		position = strings.TrimSpace(req.DirectionHint)
	}
	questions := v51QuestionsFallback(resume)
	vars := map[string]string{"resume_text": resume, "direction_hint": position}
	var out struct {
		Questions []map[string]any `json:"questions"`
	}
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: "discovery"})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, "S36A", vars, &out); err == nil && len(out.Questions) > 0 {
		questions = out.Questions
	} else if err != nil {
		fmt.Printf("[v51] S36A fallback: %v\n", err)
	}
	sid := v51ID("dsc_")
	now := time.Now().UTC().Format(time.RFC3339)
	qj, _ := json.Marshal(questions)
	if _, err := s.Store.DB.Exec(`INSERT INTO discovery_sessions(id,account_id,stage,resume_text,direction_hint,questions_json,answers_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, sid, acc.ID, "asking", resume, position, string(qj), "{}", now, now); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "探索会话创建失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"session_id": sid, "questions": questions, "resume_loaded": resume != "", "position": position})
}

func (s *Server) handleDiscoveryAnswer(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SessionID  string `json:"session_id"`
		QuestionID string `json:"question_id"`
		Answer     string `json:"answer"`
		Skipped    bool   `json:"skipped"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	sess, err := s.v51GetSession(acc.ID, req.SessionID)
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "探索会话不存在")
		return
	}
	answers := map[string]string{}
	_ = json.Unmarshal([]byte(sess["answers_json"].(string)), &answers)
	if req.Skipped {
		answers[req.QuestionID] = "[跳过]"
	} else {
		answers[req.QuestionID] = strings.TrimSpace(req.Answer)
	}
	aj, _ := json.Marshal(answers)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.Store.DB.Exec(`UPDATE discovery_sessions SET answers_json=?, updated_at=? WHERE id=?`, string(aj), now, req.SessionID)
	WriteJSON(w, http.StatusOK, map[string]any{"saved": true, "skipped": req.Skipped, "answers": answers})
}

func (s *Server) handleDiscoveryDirections(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SessionID string `json:"session_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	sess, err := s.v51GetSession(acc.ID, req.SessionID)
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "探索会话不存在")
		return
	}
	resume := sess["resume_text"].(string)
	position := sess["direction_hint"].(string)
	answers := sess["answers_json"].(string)
	// v5.1 F17：48h 同简历 hash 去重——直接复用最近一次方向卡
	var cached string
	_ = s.Store.DB.QueryRow(`SELECT directions_json FROM discovery_sessions WHERE account_id=? AND id<>? AND resume_text=? AND directions_json<>'' AND created_at>=? ORDER BY created_at DESC LIMIT 1`,
		acc.ID, req.SessionID, sess["resume_text"].(string), time.Now().UTC().Add(-48*time.Hour).Format(time.RFC3339)).Scan(&cached)
	if cached != "" {
		var ds []map[string]any
		if json.Unmarshal([]byte(cached), &ds) == nil && len(ds) > 0 {
			WriteJSON(w, http.StatusOK, map[string]any{"directions": ds, "cached_48h": true})
			return
		}
	}
	directions := s.v51DirectionsFallback(acc.ID, position)
	var out struct {
		Directions []map[string]any `json:"directions"`
	}
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: req.SessionID})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, "S36B", map[string]string{"resume_text": resume, "answers": answers}, &out); err == nil && len(out.Directions) > 0 {
		directions = out.Directions
	} else if err != nil {
		fmt.Printf("[v51] S36B fallback: %v\n", err)
	}
	dj, _ := json.Marshal(directions)
	_, _ = s.Store.DB.Exec(`UPDATE discovery_sessions SET directions_json=?, stage='directions', updated_at=? WHERE id=?`, string(dj), time.Now().UTC().Format(time.RFC3339), req.SessionID)
	WriteJSON(w, http.StatusOK, map[string]any{"directions": directions})
}

func (s *Server) handleDiscoveryDeep(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SessionID string `json:"session_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	sess, err := s.v51GetSession(acc.ID, req.SessionID)
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "探索会话不存在")
		return
	}
	fmt.Printf("[v51][full] s36d deep account=%s session=%s\n", acc.ID, req.SessionID)
	var out struct {
		Directions []map[string]any `json:"directions"`
	}
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: req.SessionID})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, "S36D", map[string]string{
		"resume_text": sess["resume_text"].(string), "answers": sess["answers_json"].(string)}, &out); err != nil {
		WriteErr(w, http.StatusBadGateway, CodeInternal, "深度重评失败："+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"directions": out.Directions, "deep": true})
}

func (s *Server) handleDiscoveryMirrorInput(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SessionID     string `json:"session_id"`
		RequirementID string `json:"requirement_id"`
		State         string `json:"state"` // have|none|unsure
		Text          string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if _, err := s.v51GetSession(acc.ID, req.SessionID); err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "探索会话不存在")
		return
	}
	content := strings.TrimSpace(req.Text)
	if content == "" {
		content = map[string]string{"have": "有相关经历", "none": "没有", "unsure": "不确定"}[req.State]
	}
	_, err := s.Store.DB.Exec(`INSERT INTO material_items(id,account_id,channel,ref_id,content_extract,direction_tags,created_at)
		VALUES(?,?,?,?,?,?,?)`, v51ID("mat_"), acc.ID, "answer", req.SessionID, content,
		req.RequirementID+"|"+req.State, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "材料入池失败")
		return
	}
	var n int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM material_items WHERE account_id=? AND channel='answer' AND ref_id=?`, acc.ID, req.SessionID).Scan(&n)
	WriteJSON(w, http.StatusOK, map[string]any{"saved": true, "count": n})
}

func (s *Server) handleDiscoveryAssemble(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SessionID string `json:"session_id"`
		Direction string `json:"direction"`
		Company   string `json:"company"`
		JD        string `json:"jd_text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if _, err := s.v51GetSession(acc.ID, req.SessionID); err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "探索会话不存在")
		return
	}
	resume, _, position := s.v51LatestResume(acc.ID)
	if strings.TrimSpace(resume) == "" {
		// v5.1 无简历路径：用照镜子/探询材料拼一份“粗稿”，保证首挖可启动（manifest 仍是权威账本）
		var parts []string
		rows0, _ := s.Store.DB.Query(`SELECT content_extract FROM material_items WHERE account_id=? AND channel='answer' AND ref_id=? ORDER BY created_at`, acc.ID, req.SessionID)
		if rows0 != nil {
			for rows0.Next() {
				var t string
				if rows0.Scan(&t) == nil && strings.TrimSpace(t) != "" {
					parts = append(parts, strings.TrimSpace(t))
				}
			}
			rows0.Close()
		}
		if len(parts) > 0 {
			resume = "方向探索材料：\n" + strings.Join(parts, "\n")
		}
	}
	if strings.TrimSpace(req.Direction) != "" {
		position = strings.TrimSpace(req.Direction)
	}
	resumeID := ""
	_ = s.Store.DB.QueryRow(`SELECT id FROM resume_history WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, acc.ID).Scan(&resumeID)
	answers := []string{}
	rows, _ := s.Store.DB.Query(`SELECT id FROM material_items WHERE account_id=? AND channel='answer' AND ref_id=? ORDER BY created_at`, acc.ID, req.SessionID)
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				answers = append(answers, id)
			}
		}
	}
	ammo := []string{}
	rows2, _ := s.Store.DB.Query(`SELECT id FROM material_items WHERE account_id=? AND channel='ammo' ORDER BY created_at DESC LIMIT 20`, acc.ID)
	if rows2 != nil {
		defer rows2.Close()
		for rows2.Next() {
			var id string
			if rows2.Scan(&id) == nil {
				ammo = append(ammo, id)
			}
		}
	}
	manifest := map[string]any{"resume": []string{}, "answers": answers, "ammo": ammo}
	if resumeID != "" {
		manifest["resume"] = []string{resumeID}
	}
	mj, _ := json.Marshal(manifest)
	_, _ = s.Store.DB.Exec(`UPDATE discovery_sessions SET manifest_json=?, stage='assembled', updated_at=? WHERE id=?`, string(mj), time.Now().UTC().Format(time.RFC3339), req.SessionID)
	WriteJSON(w, http.StatusOK, map[string]any{"manifest": manifest, "resume_text": resume, "position": position,
		"company": req.Company, "jd_text": req.JD, "answers": len(answers), "ammo": len(ammo), "no_new_version": true})
}

/* ---------- role profile ---------- */

func (s *Server) handleRoleProfile(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	direction := strings.TrimSpace(r.URL.Query().Get("direction"))
	tier := strings.TrimSpace(r.URL.Query().Get("tier"))
	if tier == "" {
		tier = "mid"
	}
	if direction == "" {
		direction = "产品经理"
	}
	var raw string
	_ = s.Store.DB.QueryRow(`SELECT profile_json FROM role_profiles WHERE direction=? AND tier=?`, direction, tier).Scan(&raw)
	if strings.TrimSpace(raw) != "" {
		var obj map[string]any
		if json.Unmarshal([]byte(raw), &obj) == nil {
			obj["cached"] = true
			WriteJSON(w, http.StatusOK, obj)
			return
		}
	}
	profile := v51ProfileFallback(direction, tier)
	var out map[string]any
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: "role-profile"})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, "S53", map[string]string{"direction": direction, "tier": tier}, &out); err == nil && len(out) > 0 {
		// 槽位可能只回部分字段：requirements 缺失时用确定性兜底补齐，保证照镜子页可用
		if reqs, ok := out["requirements"].([]any); !ok || len(reqs) == 0 {
			if fbReqs, ok2 := profile["requirements"]; ok2 {
				out["requirements"] = fbReqs
			}
		}
		if _, ok := out["keywords"]; !ok {
			out["keywords"] = profile["keywords"]
		}
		if _, ok := out["screening_line"]; !ok {
			out["screening_line"] = profile["screening_line"]
		}
		out["direction"] = direction
		out["tier"] = tier
		profile = out
	} else if err != nil {
		fmt.Printf("[v51] S53 失败，使用确定性画像兜底: %v\n", err)
	}
	pj, _ := json.Marshal(profile)
	_, _ = s.Store.DB.Exec(`INSERT INTO role_profiles(direction,tier,profile_json,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(direction,tier) DO UPDATE SET profile_json=excluded.profile_json, updated_at=excluded.updated_at`,
		direction, tier, string(pj), time.Now().UTC().Format(time.RFC3339))
	profile["cached"] = false
	WriteJSON(w, http.StatusOK, profile)
}

/* ---------- mining / coach ---------- */

// v51MiningGate 盘点闸（r43a，2026-11-20 拍板：盘点不该被“记录条数/关键词/冷却”卡住）。
//
// 旧规则（已删除）：7 条记录 或 300 字 + 3 条关键词命中 + 距上次 3 天冷却；
// 新规则：只看权益月额度 —— ready = limit>0 && month<limit。
//   - 余额字段仍保留（new_notes/new_chars/relevant_hits/need_notes/need_chars/cooldown_days），
//     但恒为 0 且不参与判定，只为旧客户端（MiningProgress 非 Optional 解码）不炸；
//   - 无记录也可盘点：run 侧只校验权益并在事务里扣次数，失败/空产出退款语义不变。
func (s *Server) v51MiningGate(accID string) map[string]any {
	// r11：月配额来自 quota.mining.per_month（热读 config_items）；计数用 entitlements 钱包 ledger。
	limit := s.Entitlements.Limit("", entitlements.FeatureMining, entitlements.PeriodMonth)
	remaining := s.Entitlements.Remaining(accID, entitlements.FeatureMining)
	month := limit - remaining
	if month < 0 {
		month = 0
	}
	ready := limit > 0 && month < limit
	msg := ""
	switch {
	case limit <= 0:
		msg = "盘点当前未开放（后台 quota.mining.per_month=0）"
	case !ready:
		msg = fmt.Sprintf("本月盘点次数已用完（%d/%d，下月 1 日重置）", month, limit)
	default:
		msg = fmt.Sprintf("本月剩余 %d 次，随时可盘点", remaining)
	}
	return map[string]any{
		"new_notes": 0, "new_chars": 0, "relevant_hits": 0,
		"need_notes": 0, "need_chars": 0, "cooldown_days": 0,
		"month_used": month, "month_limit": limit, "remaining": remaining,
		"ready": ready, "message": msg,
	}
}

func (s *Server) handleMiningProgress(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, s.v51MiningGate(acc.ID))
}

func (s *Server) handleMiningRun(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	g := s.v51MiningGate(acc.ID)
	if g["ready"] != true {
		WriteJSON(w, http.StatusOK, g)
		return
	}
	// r11：唯一配额入口（月 cap 来自 quota.mining.per_month）；失败/空产出退配额。
	runID := v51ID("mine_")
	if _, err := s.Entitlements.Consume(acc.ID, entitlements.FeatureMining, runID); err != nil {
		writeEntitlementErr(w, err)
		return
	}
	var last string
	_ = s.Store.DB.QueryRow(`SELECT created_at FROM mining_runs WHERE account_id=? ORDER BY created_at DESC LIMIT 1`, acc.ID).Scan(&last)
	rows, _ := s.Store.DB.Query(`SELECT id, transcript_text FROM work_events WHERE account_id=? AND status='active' AND created_at>? ORDER BY created_at LIMIT 30`, acc.ID, last)
	var captures []string
	var ids []string
	for rows.Next() {
		var id, t string
		if rows.Scan(&id, &t) == nil {
			ids = append(ids, id)
			captures = append(captures, t)
		}
	}
	rows.Close()
	cards := []map[string]any{}
	signals := []string{}
	if len(captures) > 0 {
		var out struct {
			Cards   []map[string]any `json:"cards"`
			Signals []string         `json:"signals"`
		}
		ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: "mining"})
		if err := s.LLM.CompleteJSON(ctx, acc.ID, "S54", map[string]string{"captures": strings.Join(captures, "\n---\n"), "keywords": "SQL,数据分析,用户研究"}, &out); err == nil {
			cards, signals = out.Cards, out.Signals
		}
		if len(cards) == 0 {
			for i, c := range captures {
				if i >= 3 {
					break
				}
				cards = append(cards, map[string]any{"title": v51FirstSentence(c, 14), "content": v51FirstSentence(c, 80), "source": "your_notes"})
			}
		}
	}
	if len(cards) == 0 {
		// 空产出禁推「盘点完成：0 结果」——不写 run、不启动冷却；已扣配额退回。
		s.Entitlements.Refund(acc.ID, entitlements.FeatureMining, runID)
		WriteJSON(w, http.StatusOK, map[string]any{"ready": false, "cards": []any{}, "signals": []string{},
			"message": "这次没有整理出可用的弹药卡——继续记，下一次盘点会有结果"})
		return
	}
	cj, _ := json.Marshal(cards)
	sj, _ := json.Marshal(signals)
	if _, err := s.Store.DB.Exec(`INSERT INTO mining_runs(id,account_id,window_from,new_chars,new_notes,relevant_hits,cards_json,signals_json,status,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, runID, acc.ID, last, g["new_chars"], g["new_notes"], g["relevant_hits"], string(cj), string(sj), "done", time.Now().UTC().Format(time.RFC3339)); err != nil {
		s.Entitlements.Refund(acc.ID, entitlements.FeatureMining, runID)
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "盘点落库失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ready": true, "cards": cards, "signals": signals, "capture_ids": ids})
}

func (s *Server) handleMiningDeepAnalysis(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.Entitlements.Enabled("feature.direction_mining") {
		WriteErr(w, http.StatusConflict, "FEATURE_DISABLED", "方向挖掘当前未开放（后台 feature.direction_mining）")
		return
	}
	// r11：免费额度来自 quota.free.mining_deep_per_month（默认 1），走 entitlements 统一入口；
	// v7.1 tier 由 entitlements 提供（legacy s.tier 会把 v7.1 standard 误判成 free）。
	quotaRef := ""
	if tier, _ := s.Resume.Tier(acc.ID); tier == "free" {
		quotaRef = v51ID("deep_")
		if _, err := s.Entitlements.Consume(acc.ID, entitlements.FeatureMiningDeep, quotaRef); err != nil {
			writeEntitlementErr(w, err)
			return
		}
	}
	fmt.Printf("[v51][full] s55 deep-analysis account=%s\n", acc.ID)
	// 真实随记输入：最近 30 条 active 记录（不再用「最近随记」占位）
	rows, qerr := s.Store.DB.Query(`SELECT transcript_text FROM work_events WHERE account_id=? AND status='active' ORDER BY created_at DESC LIMIT 30`, acc.ID)
	if qerr != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取随记失败")
		return
	}
	var notes []string
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil && strings.TrimSpace(t) != "" {
			notes = append(notes, t)
		}
	}
	rows.Close()
	if len(notes) == 0 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "还没有随记——先记几条再深度分析")
		return
	}
	var out map[string]any
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: "brag"})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, "S55", map[string]string{"captures": strings.Join(notes, "\n---\n")}, &out); err != nil {
		if quotaRef != "" {
			s.Entitlements.Refund(acc.ID, entitlements.FeatureMiningDeep, quotaRef) // 失败退配额
		}
		WriteErr(w, http.StatusBadGateway, CodeInternal, "深度分析失败："+err.Error())
		return
	}
	out["free_readonly"] = true
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleMiningAttach(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if tier, _ := s.Resume.Tier(acc.ID); tier == "free" {
		WriteErr(w, http.StatusPaymentRequired, "PAYWALL", "整合进简历是订阅权益——先升级，再整合")
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
		Direction string `json:"direction"`
		JD        string `json:"jd_text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	_, _, position := s.v51LatestResume(acc.ID)
	if req.Direction != "" {
		position = req.Direction
	}
	var versionID string
	_ = s.Store.DB.QueryRow(`SELECT id FROM resume_history WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, acc.ID).Scan(&versionID)
	if versionID == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "还没有简历版本——先完成一次评审")
		return
	}
	rows, _ := s.Store.DB.Query(`SELECT id FROM work_events WHERE account_id=? AND status='active' ORDER BY created_at DESC LIMIT 40`, acc.ID)
	noteIDs := []string{}
	if rows != nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				noteIDs = append(noteIDs, id)
			}
		}
		rows.Close()
	}
	if len(noteIDs) == 0 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "还没有可整合的随记")
		return
	}
	out, err := s.Dig.StartIntegration(acc.ID, versionID, noteIDs, req.JD, position)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	out["attached"] = true
	out["message"] = "已并入重写管线——系统会隐式消费全部随记"
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleCoachGenerate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		NoteID         string `json:"note_id"`
		Text           string `json:"text"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if strings.TrimSpace(req.Text) == "" && req.NoteID != "" {
		_ = s.Store.DB.QueryRow(`SELECT transcript_text FROM work_events WHERE id=? AND account_id=?`, req.NoteID, acc.ID).Scan(&req.Text)
	}
	if strings.TrimSpace(req.Text) == "" {
		WriteJSON(w, http.StatusOK, map[string]any{"generated": false})
		return
	}
	// v5.1 兼容：旧入口保留“相关闸”（新 /api/brag/{note_id}/coach 不做此闸，用户可主动问）。
	related := false
	for _, k := range []string{"SQL", "数据分析", "用户研究", "转化率", "留存", "产品", "增长", "指标", "项目"} {
		if strings.Contains(req.Text, k) {
			related = true
			break
		}
	}
	if !related {
		WriteJSON(w, http.StatusOK, map[string]any{"generated": false, "reason": "irrelevant"})
		return
	}
	noteID := strings.TrimSpace(req.NoteID)
	if noteID == "" {
		noteID = bragAdhocNoteID(req.Text)
	}
	st, quota, err := s.bragCoach().Ask(r.Context(), acc.ID, noteID, req.Text, "", "", req.IdempotencyKey)
	if err != nil {
		if be, ok := bragcoach.AsErr(err); ok {
			switch be.Code {
			case bragcoach.CodeLLMFailed, bragcoach.CodeEmptyResult, bragcoach.CodeNotFound, bragcoach.CodeBadRequest:
				// 旧契约：失败返回 200 + generated=false（额度已在 Ask 内退回）。
				WriteJSON(w, http.StatusOK, map[string]any{"generated": false, "reason": be.Msg})
				return
			}
		}
		writeBragCoachErr(w, err)
		return
	}
	out := map[string]any{"generated": true, "quota": quota}
	if st.Latest != nil {
		v := *st.Latest
		out["attention"] = v.Output.CareerContribution
		out["approach"] = v.EditedText
		if strings.TrimSpace(v.EditedText) == "" {
			out["approach"] = v.Output.EditableNote
		}
		ev := append(append([]string{}, v.Output.MetricsToTrack...), v.Output.NextActions...)
		out["evidence_items"] = ev
		out["version"] = v.Version
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleCoachGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	card, err := s.bragCoach().LegacyCard(acc.ID, r.URL.Query().Get("note_id"))
	if err != nil || card == nil {
		WriteJSON(w, http.StatusOK, map[string]any{"generated": false})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"generated": true, "attention": card["attention"], "approach": card["approach"],
		"evidence_items": card["evidence_items"], "version": card["version"], "version_id": card["version_id"],
		"card": card,
	})
}

func (s *Server) handleCoachCheck(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		NoteID string `json:"note_id"`
		Index  int    `json:"index"`
		Done   bool   `json:"done"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	var flags string
	_ = s.Store.DB.QueryRow(`SELECT done_flags FROM notes_coach_cards WHERE note_id=? AND account_id=?`, req.NoteID, acc.ID).Scan(&flags)
	m := map[string]bool{}
	_ = json.Unmarshal([]byte(flags), &m)
	m[fmt.Sprint(req.Index)] = req.Done
	b, _ := json.Marshal(m)
	_, _ = s.Store.DB.Exec(`UPDATE notes_coach_cards SET done_flags=? WHERE note_id=? AND account_id=?`, string(b), req.NoteID, acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"saved": true})
}

// handleReviewAsk v5.1：ask 卡闭环——用户回答直接落成该卡 rewritten（用户语言，不编造）。
func (s *Server) handleReviewAsk(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.Entitlements.Enabled("feature.ask_ledger") {
		WriteErr(w, http.StatusConflict, "FEATURE_DISABLED", "评审 ask 卡回写当前未开放（后台 feature.ask_ledger）")
		return
	}
	var req struct {
		ReportID string `json:"report_id"`
		CardID   string `json:"card_id"`
		Answer   string `json:"answer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Answer) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要回答")
		return
	}
	var owner, s2 string
	if err := s.Store.DB.QueryRow(`SELECT account_id, stage2_json FROM review_reports WHERE id=?`, req.ReportID).Scan(&owner, &s2); err != nil || owner != acc.ID {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "评审报告不存在")
		return
	}
	var out deepdig.ReviewCardsOutput
	if err := json.Unmarshal([]byte(s2), &out); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "卡片数据损坏")
		return
	}
	found := false
	for i := range out.Cards {
		if out.Cards[i].ID == req.CardID {
			out.Cards[i].Revised = strings.TrimSpace(req.Answer)
			out.Cards[i].Original = ""
			out.Cards[i].Op = "rewrite"
			out.Cards[i].CardType = "rewrite"
			out.Cards[i].Provenance = []string{"answer"}
			out.Cards[i].DecisionChanged = "补上了这块真实信息，面试官能判断你是否做过"
			found = true
			raw, _ := json.Marshal(out)
			_, _ = s.Store.DB.Exec(`UPDATE review_reports SET stage2_json=? WHERE id=?`, string(raw), req.ReportID)
			WriteJSON(w, http.StatusOK, map[string]any{"card": out.Cards[i], "accepted": true})
			return
		}
	}
	if !found {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "卡片不存在")
	}
}

// handleMarketAlert v5.1 FR-50-142 轻通道：零 LLM，关键词与已审进行业事件对撞。
func (s *Server) handleMarketAlert(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	keywords := []string{"产品", "数据", "AI", "运营", "增长"}
	var raw string
	_ = s.Store.DB.QueryRow(`SELECT profile_json FROM role_profiles ORDER BY updated_at DESC LIMIT 1`).Scan(&raw)
	if raw != "" {
		var p struct {
			Keywords struct {
				Base     []string `json:"base"`
				Advanced []string `json:"advanced"`
			} `json:"keywords"`
		}
		if json.Unmarshal([]byte(raw), &p) == nil {
			all := append(p.Keywords.Base, p.Keywords.Advanced...)
			if len(all) > 0 {
				keywords = all
			}
		}
	}
	rows, _ := s.Store.DB.Query(`SELECT id,company,direction,kind,summary,action_hint,at FROM industry_events WHERE status='approved' ORDER BY at DESC LIMIT 20`)
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var id, company, direction, kind, summary, hint, at string
			if rows.Scan(&id, &company, &direction, &kind, &summary, &hint, &at) != nil {
				continue
			}
			blob := company + " " + direction + " " + summary
			for _, k := range keywords {
				if strings.Contains(blob, k) {
					WriteJSON(w, http.StatusOK, map[string]any{"alert": map[string]any{
						"id": id, "company": company, "direction": direction, "kind": kind,
						"summary": summary, "action_hint": hint, "at": at, "matched_keyword": k,
					}, "zero_llm": true})
					return
				}
			}
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"alert": nil, "zero_llm": true})
}

// handleResumeStructure v5.1.8：模板导出前把纯文本转结构化（S57，flash；只搬运不改写；v5.3.2 正式收编）。
func (s *Server) handleResumeStructure(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Text      string `json:"text"`
		Direction string `json:"direction"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要简历全文")
		return
	}
	var out map[string]any
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: "structure"})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, "S57", map[string]string{"source_text": req.Text, "direction": req.Direction}, &out); err != nil {
		WriteErr(w, http.StatusBadGateway, CodeInternal, "结构化失败："+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleDiscoveryMatch v5.2 P50-22：简历→4 张方向卡（s51 initial_match，flash）。
func (s *Server) handleDiscoveryMatch(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		ResumeText string `json:"resume_text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	resume, _, position := s.v51LatestResume(acc.ID)
	if strings.TrimSpace(req.ResumeText) != "" {
		resume = req.ResumeText
	}
	// r63：语言优先取自本次实际使用的简历原文（最近简历 / 请求覆盖），再替换成兜底文案；
	// 这样「无简历」不会被中文占位文案误判成 zh。
	slot, detectedLang := s.discoverySlotForResume(resume)
	if strings.TrimSpace(resume) == "" {
		resume = "（简历未上传，仅按用户自填方向匹配）"
	}
	// r11：预算双闸来自 quota.discovery.total / quota.discovery.daily（不再写死总 50 / 日 20）；
	// 只锁生成不锁前进：用尽时给确定性兜底卡。
	ref := v51ID("disc_")
	quota, qerr := s.Entitlements.Consume(acc.ID, entitlements.FeatureDiscovery, ref)
	if qerr != nil {
		if ee, ok := entitlements.AsError(qerr); ok && (ee.Code == entitlements.CodeQuotaExceeded || ee.Code == entitlements.CodePaywallRequired) {
			cards := s.v51MatchFallback(acc.ID, position)
			WriteJSON(w, http.StatusOK, map[string]any{"cards": cards, "budget_left": 0, "budget_exhausted": true,
				"generated": false, "quota_error": ee, "language": detectedLang, "prompt_slot": slot})
			return
		}
		writeEntitlementErr(w, qerr)
		return
	}
	var out struct {
		Cards []map[string]any `json:"cards"`
	}
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: "match"})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, slot, map[string]string{"mode": "initial_match", "resume_text": resume, "user_direction": ""}, &out); err != nil || len(out.Cards) < 2 {
		if err != nil {
			fmt.Printf("[v52] %s fallback: %v\n", slot, err)
			s.Entitlements.Refund(acc.ID, entitlements.FeatureDiscovery, ref) // 模型失败：退回本次预算
		}
		out.Cards = s.v51MatchFallback(acc.ID, position)
	}
	// 服务端补 rank/default_note/typical_roles（模型漏字段时保证 UI）
	for i := range out.Cards {
		out.Cards[i]["rank"] = i + 1
		if i == 0 {
			if _, ok := out.Cards[i]["default_note"]; !ok {
				out.Cards[i]["default_note"] = "系统默认按此方向为你起步——不满意可以换或自己填。"
			}
		}
	}
	sid := v51ID("dsc_")
	now := time.Now().UTC().Format(time.RFC3339)
	qj, _ := json.Marshal(out.Cards)
	_, _ = s.Store.DB.Exec(`INSERT INTO discovery_sessions(id,account_id,stage,resume_text,direction_hint,questions_json,answers_json,directions_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, sid, acc.ID, "match", resume, position, "[]", "{}", string(qj), now, now)
	WriteJSON(w, http.StatusOK, map[string]any{"session_id": sid, "cards": out.Cards,
		"budget_left": quota.Remaining, "budget_today": quota.RemainingBy[entitlements.PeriodDay],
		"generated": true, "quota": quota, "language": detectedLang, "prompt_slot": slot})
}

func (s *Server) v51MatchFallback(accID, position string) []map[string]any {
	ds := s.v51DirectionsFallback(accID, position)
	out := []map[string]any{}
	for i, d := range ds {
		title := fmt.Sprint(d["title"])
		out = append(out, map[string]any{"rank": i + 1, "title": title, "family": "general",
			"match": 82 - i*8, "reasons": []map[string]any{{"quote": "来自你的简历与方向卡", "link": "与该方向的核心要求匹配"}},
			"typical_roles": d["typical_roles"], "default_note": func() string {
				if i == 0 {
					return "系统默认按此方向为你起步——不满意可以换或自己填。"
				}
				return ""
			}()})
	}
	for len(out) < 4 {
		out = append(out, map[string]any{"rank": len(out) + 1, "title": "待补充方向", "family": "general", "match": 50,
			"reasons":       []map[string]any{{"quote": "简历材料不足", "link": "先选一个方向，后续照镜子补证据"}},
			"typical_roles": []string{}, "default_note": ""})
	}
	return out[:4]
}

// handleDiscoveryResolve v5.2：自填方向→jd_ready/细分（s51 resolve）。
func (s *Server) handleDiscoveryResolve(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SessionID string `json:"session_id"`
		Direction string `json:"direction"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	direction := strings.TrimSpace(req.Direction)
	if direction == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请填写方向")
		return
	}
	resume, _, _ := s.v51LatestResume(acc.ID)
	slot, _ := s.discoverySlotForResume(resume)
	var out map[string]any
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: "resolve"})
	if err := s.LLM.CompleteJSON(ctx, acc.ID, slot, map[string]string{"mode": "resolve", "resume_text": resume, "user_direction": direction}, &out); err != nil {
		fmt.Printf("[v52] %s resolve fallback: %v\n", slot, err)
		out = map[string]any{"mode": "resolve", "jd_ready": true, "canonical_role": direction, "calibration": "按你填的方向展开", "sub_directions": []any{}}
	}
	if req.SessionID != "" {
		_, _ = s.Store.DB.Exec(`UPDATE discovery_sessions SET chosen_direction=?, updated_at=? WHERE id=? AND account_id=?`, direction, time.Now().UTC().Format(time.RFC3339), req.SessionID, acc.ID)
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleMeDirection v5.2 P50-19：当前主方向（discovery 选中 > 简历岗位快照）。
func (s *Server) handleMeDirection(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var dir string
	_ = s.Store.DB.QueryRow(`SELECT chosen_direction FROM discovery_sessions WHERE account_id=? AND chosen_direction<>'' ORDER BY created_at DESC LIMIT 1`, acc.ID).Scan(&dir)
	if strings.TrimSpace(dir) == "" {
		_, _, dir = s.v51LatestResume(acc.ID)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"current_direction": dir, "has_direction": strings.TrimSpace(dir) != ""})
}

// handleInterviewPack v5.2：面试包余额（entitlements × quota.interview_pack.size − ledger 使用）。
// r11：价格/场次配置化（pricing.interview_pack.amount / quota.interview_pack.size），不再写死（默认 $9.99/5 场）。
func (s *Server) handleInterviewPack(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var packs, used, credits int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND sku='interview_pack' AND active=1`, acc.ID).Scan(&packs)
	_ = s.Store.DB.QueryRow(`SELECT COALESCE(SUM(-delta),0) FROM ledger_entries WHERE account_id=? AND kind='interview_pack_use'`, acc.ID).Scan(&used)
	_ = s.Store.DB.QueryRow(`SELECT COALESCE(SUM(balance),0) FROM quota_wallets WHERE account_id=? AND kind='interview_pack' AND period_start='lifetime'`, acc.ID).Scan(&credits)
	if credits < 0 {
		credits = 0
	}
	size := s.Entitlements.PackSize()
	// r20：catalog.skus 的 interview_pack 是唯一口径（价格/场次）；缺失时回退旧 pricing/quota 键。
	amount := cfgval.Float(s.Store.DB, "pricing.interview_pack.amount", 9.99)
	currency := cfgval.String(s.Store.DB, "pricing.interview_pack.currency", "USD")
	if sku, ok := configcatalog.LoadCatalogSKU(s.Store.DB, "interview_pack"); ok {
		amount, currency = sku.Price, sku.Currency
		if n := sku.Grants["interview_full"]; n > 0 {
			size = n
		} else if n := sku.Grants["interview"]; n > 0 { // 旧目录 full 别名
			size = n
		}
	}
	total := packs*size + credits
	left := total - used
	if left < 0 {
		left = 0
	}
	WriteJSON(w, http.StatusOK, map[string]any{"packs": packs, "credits": credits, "total": total, "used": used, "left": left,
		"price": commerce.FormatMoney(currency, amount), "amount": amount, "currency": currency, "size": size})
}
