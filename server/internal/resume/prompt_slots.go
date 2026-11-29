package resume

import (
	"database/sql"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"pivotpath/server/internal/jobs"
	"pivotpath/server/internal/runtimecfg"
)

// RuntimePromptSlot 一个“运行时直接调模型”的 prompt 槽位。
// 这些槽位在 v7.1 之前没有 prompt_versions 注册行（只有 S* 槽位），因此运行时只能
// go:embed 兜底；启动时把它们以 v1 active 写入 prompt_versions，后台才能热改正文。
type RuntimePromptSlot struct {
	Slot     string
	Body     string
	Source   string // 来源标注（embed 文件名），写入 notes 便于审计
	Purpose  string // 一句话用途（后台槽位清单）
	Caller   string // 实际调用方/函数
	Node     string // 对应节点/槽位 ID（通常等于 Slot）
	Stage    string // 产品阶段
	Language string // 输入/输出语言：en/zh；空=语言中立
	UserFlow string // 用户动线/阶段（后台展示）
}

// EmbeddedRuntimePromptSlots 返回 v7.1 的 8 个运行时 prompt 槽位与 go:embed 正文
// （r21 新增 JOB_SOURCE_DISCOVERY_EN；r43b 新增 RESUME_PARSE_EN 简历解析）。
// 顺序固定，便于日志/测试断言。
func EmbeddedRuntimePromptSlots() []RuntimePromptSlot {
	return []RuntimePromptSlot{
		{Slot: "P1_REVIEW_EN", Body: p1Template, Source: "embed:p1_review_en.txt",
			Purpose: "五席简历评审 P1：简历/JD → findings、候选问题、可执行 operations、评分卡（用户可看完整报告）",
			Caller:  "resume/review.go · Service.RunReview（P1 主调用 + REPAIR）", Node: "P1_REVIEW_EN", Stage: "评审", Language: "en", UserFlow: "简历主流程 · 解析后评审"},
		{Slot: "P2_REWRITE_EN", Body: p2Template, Source: "embed:p2_rewrite_en.txt",
			Purpose: "P2 重写：按用户确认的 operations 生成最终英文简历与变更摘要",
			Caller:  "resume/rewrite.go · Service.RunRewrite", Node: "P2_REWRITE_EN", Stage: "生成", Language: "en", UserFlow: "简历主流程 · 确认后生成"},
		{Slot: "ALIGN_JD_EN", Body: alignJDTemplate, Source: "embed:align_jd_en.txt",
			Purpose: "岗位变体对齐（有 JD）：把主简历对齐到目标岗位，保留受保护事实",
			Caller:  "resume/variant.go · Service.RunVariant", Node: "ALIGN_JD_EN", Stage: "变体", Language: "en", UserFlow: "岗位变体 · 对齐生成"},
		{Slot: "ALIGN_LIGHT_EN", Body: alignLightTemplate, Source: "embed:align_light_en.txt",
			Purpose: "轻量岗位对齐（无 JD/轻量模式）：只做措辞与关键词对齐，不重写事实",
			Caller:  "resume/variant.go · Service.RunVariant（light）", Node: "ALIGN_LIGHT_EN", Stage: "变体", Language: "en", UserFlow: "岗位变体 · 旧轻量兼容"},
		{Slot: "ALIGN_JD_ZH", Body: alignJDTemplateZH, Source: "embed:align_jd_zh.txt",
			Purpose: "岗位变体对齐（中文）：把主简历对齐到目标岗位，输出中文简历",
			Caller:  "resume/variant.go · Service.RunVariant（zh）", Node: "ALIGN_JD_ZH", Stage: "变体", Language: "zh", UserFlow: "岗位变体 · 对齐生成"},
		{Slot: "ALIGN_LIGHT_ZH", Body: alignLightTemplateZH, Source: "embed:align_light_zh.txt",
			Purpose: "轻量岗位对齐（中文）：措辞与关键词对齐，不重写事实",
			Caller:  "resume/variant.go · Service.RunVariant（zh/light）", Node: "ALIGN_LIGHT_ZH", Stage: "变体", Language: "zh", UserFlow: "岗位变体 · 旧轻量兼容"},
		{Slot: "DIRECTION_EXPLORE", Body: directionTemplate, Source: "embed:direction_explore_en.txt",
			Purpose: "方向探索：基于简历与目标上下文生成方向卡（证据/差距/匹配度）",
			Caller:  "resume/variant.go · Service.RunDirection", Node: "DIRECTION_EXPLORE", Stage: "方向", Language: "", UserFlow: "方向发现 · 探索"},
		{Slot: "BRAG_COACH_EN", Body: bragCoachSlotBody(), Source: "config:brag_coach_en.json",
			Purpose: "成长账本单条问教练：输出可执行的指标/补全步骤/职业贡献/下一步/可编辑笔记",
			Caller:  "bragcoach/service.go · Service.Ask（/api/brag/{note_id}/coach 与 /api/coach/generate）", Node: "BRAG_COACH_EN", Stage: "教练", Language: "en", UserFlow: "成长账本 · 单条问教练"},
		{Slot: "BRAG_ORGANIZE_EN", Body: bragOrganizeTemplate, Source: "embed:brag_organize_en.txt",
			Purpose: "成长素材整理：把 brag 证据整理成岗位向简历 bullet，不编造事实",
			Caller:  "resume/organize.go · Service.OrganizeMaterials", Node: "BRAG_ORGANIZE_EN", Stage: "素材", Language: "en", UserFlow: "Brag 整理 · 旧接口兼容"},
		{Slot: jobs.SourceDiscoverySlot, Body: jobs.SourceDiscoveryPrompt(), Source: "embed:job_source_discovery_en.txt",
			Purpose: "岗位源推荐：LLM 只提名候选公司/ATS，服务端实测 200+jobs>0 后才自动加入",
			Caller:  "jobs/recommend.go · Service.RecommendSources", Node: jobs.SourceDiscoverySlot, Stage: "岗位发现", Language: "en", UserFlow: "岗位发现 · 来源推荐"},
		{Slot: "P1_REVIEW_ZH", Body: p1TemplateZH, Source: "embed:p1_review_zh.txt",
			Purpose: "五席简历评审 P1（中文单语言）：报告/简历/提示词均为中文",
			Caller:  "resume/review.go · Service.RunReview（zh）", Node: "P1_REVIEW_ZH", Stage: "评审", Language: "zh", UserFlow: "简历主流程 · 解析后评审"},
		{Slot: "P2_REWRITE_ZH", Body: p2TemplateZH, Source: "embed:p2_rewrite_zh.txt",
			Purpose: "P2 重写（中文单语言）：生成最终中文简历",
			Caller:  "resume/rewrite.go · Service.RunRewrite（zh）", Node: "P2_REWRITE_ZH", Stage: "生成", Language: "zh", UserFlow: "简历主流程 · 确认后生成"},
		{Slot: "RESUME_PARSE_ZH", Body: resumeParseTemplateZH, Source: "embed:resume_parse_zh.txt",
			Purpose: "简历解析（中文）：us_resume_1.0，不翻译不改写",
			Caller:  "resume/parse.go · Service.ParseOnly（zh）", Node: "RESUME_PARSE_ZH", Stage: "解析", Language: "zh", UserFlow: "简历主流程 · 输入解析"},
		{Slot: "RESUME_PARSE_EN", Body: resumeParseTemplate, Source: "embed:resume_parse_en.txt",
			Purpose: "简历解析（us_resume_1.0）：只抽取 sections/contact/warnings；unit/行号由服务端生成",
			Caller:  "resume/parse.go · Service.ParseOnly（ParseAndSnapshot / 学生 v2 parse）", Node: "RESUME_PARSE_EN", Stage: "解析", Language: "en", UserFlow: "简历主流程 · 输入解析"},
	}
}

// DefaultRuntimePromptBody 返回某个运行时槽位的当前 embed 默认正文（后台“恢复默认”用）。
// 只覆盖运行时槽位；配置槽位（S*/G*/REPAIR）请读 config/prompts 文件。
func DefaultRuntimePromptBody(slot string) (string, bool) {
	slot = strings.ToUpper(strings.TrimSpace(slot))
	for _, sl := range EmbeddedRuntimePromptSlots() {
		if strings.ToUpper(sl.Slot) == slot && strings.TrimSpace(sl.Body) != "" {
			return sl.Body, true
		}
	}
	return "", false
}

// EnsureRuntimePromptSlots 启动时幂等注册缺失的 prompt 槽位（v1 / active）。
//
// 两类来源：
//  1. 运行时直接调模型的 8 个槽位（P1/P2/ALIGN_JD/ALIGN_LIGHT/DIRECTION_EXPLORE/BRAG_ORGANIZE/
//     JOB_SOURCE_DISCOVERY_EN/RESUME_PARSE_EN）：
//     body = go:embed 正文，notes = "embed:<file>"（记录来源 embed）。
//  2. 配置目录里已加载但尚未注册的槽位（正常由 main 的 SeedPromptVersions 完成；这里兜底
//     httpapi 直接构造/新增文件未重新 seed 的情况）：body = config/prompts/<slot>.json 原文，
//     notes = "config:<file>"。
//
// 纪律（r10）：
//   - **只新增缺失 slot**：某 slot 已有任意行（active/retired/draft 都算）→ 完全不动；
//     绝不覆盖正文、不改状态、不删行。已有 48 条 S* 行因此保持原样（内容与 checksum 不变）。
//   - 用 INSERT OR IGNORE + UNIQUE(slot,version) 兜底并发启动；幂等（第二次启动返回 0）。
//   - 注册后让 runtimecfg 进程内 prompt 缓存失效，下一次 P1/P2/align/direction 直接读 DB 正文
//     （日志 source=db:pv_...）。
//   - 只写 prompt_versions（配置表），不写任何事件/漏斗表。
func (s *Service) runtimePromptSlotsHash() string {
	var b strings.Builder
	for _, sl := range EmbeddedRuntimePromptSlots() {
		b.WriteString(strings.ToUpper(sl.Slot))
		b.WriteString("|")
		b.WriteString(sl.Body)
		b.WriteString("\n")
	}
	if s.Cfg != nil {
		slots := s.Cfg.Slots()
		keys := make([]string, 0, len(slots))
		for slot := range slots {
			keys = append(keys, slot)
		}
		sort.Strings(keys)
		for _, slot := range keys {
			raw, ok := s.Cfg.SlotRaw(slot)
			if !ok || len(raw) == 0 {
				continue
			}
			status := "active"
			if cfgSlot := slots[slot]; cfgSlot != nil && strings.TrimSpace(cfgSlot.Status) != "" {
				status = cfgSlot.Status
			}
			b.WriteString(strings.ToUpper(slot))
			b.WriteString("|")
			b.WriteString(status)
			b.WriteString("|")
			b.Write(raw)
			b.WriteString("\n")
		}
	}
	return sha256Hex(b.String())
}

func (s *Service) requiredRuntimeSlots() []string {
	seen := map[string]bool{}
	for _, sl := range EmbeddedRuntimePromptSlots() {
		seen[strings.ToUpper(sl.Slot)] = true
	}
	if s.Cfg != nil {
		for slot := range s.Cfg.Slots() {
			if raw, ok := s.Cfg.SlotRaw(slot); ok && len(raw) > 0 {
				seen[strings.ToUpper(slot)] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for slot := range seen {
		out = append(out, slot)
	}
	sort.Strings(out)
	return out
}

func (s *Service) EnsureRuntimePromptSlots() (int, error) {
	if s.DB == nil {
		return 0, errf("db unavailable")
	}
	seedHash := s.runtimePromptSlotsHash()
	var stored string
	_ = s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "prompt.runtime.slots.hash").Scan(&stored)
	if stored == seedHash {
		return 0, nil
	}
	if stored == "" {
		slots := s.requiredRuntimeSlots()
		ph := make([]string, len(slots))
		args := make([]any, len(slots))
		for i, slot := range slots {
			ph[i] = "?"
			args[i] = slot
		}
		var have int
		if err := s.DB.QueryRow(`SELECT COUNT(DISTINCT slot) FROM prompt_versions WHERE slot IN (`+strings.Join(ph, ",")+`)`, args...).Scan(&have); err == nil && have >= len(slots) {
			_, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
				ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "prompt.runtime.slots.hash", seedHash)
			return 0, nil
		}
	}
	created := 0
	ensure := func(slot, body, notes, promotedBy, status string) error {
		if strings.TrimSpace(slot) == "" || strings.TrimSpace(body) == "" {
			return nil
		}
		if status == "" {
			status = "active"
		}
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(1) FROM prompt_versions WHERE slot=?`, slot).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return nil // 已有该 slot：不新增、不覆盖（可能是后台发布的正文）
		}
		id := "pv_" + strings.ToLower(slot) + "_v1"
		res, err := s.DB.Exec(`INSERT OR IGNORE INTO prompt_versions
			(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
			VALUES(?,?,1,?,?,?,?,?,?)`,
			id, slot, status, sha256Hex(body)[:16], notes, promotedBy, nowISO(), body)
		if err != nil {
			return err
		}
		if rows, _ := res.RowsAffected(); rows > 0 {
			created++
		}
		return nil
	}
	for _, sl := range EmbeddedRuntimePromptSlots() {
		if err := ensure(sl.Slot, sl.Body, sl.Source, "startup-embed", "active"); err != nil {
			return created, err
		}
	}
	// r100：P1 提示词升级（问题附带 suggested_answer）。只在「当前 active 仍是 embed 种子且正文
	// 还没有 suggested_answer」时自动发布新版；后台自定义过的（promoted_by != startup-embed）一律不碰。
	// r104：embed 正文与 active 版本不一致时自动发布新版（仅限种子来源的 prompt；
	// 后台自定义（promoted_by=admin 等）一律不碰）。这样提示词随代码更新，不会出现
	// 「代码改了、DB 里还是旧正文」的悄悄失效。
	if n, err := s.syncSeededPrompts(); err != nil {
		return created, err
	} else if n > 0 {
		created += n
	}
	// 配置目录兜底：只补“有文件、没行”的槽位，正文用文件原样（整份 slot JSON），
	// 状态沿用文件声明（active/dormant/retired），与 SeedPromptVersions 口径一致。
	if s.Cfg != nil {
		for slot, cfgSlot := range s.Cfg.Slots() {
			raw, ok := s.Cfg.SlotRaw(slot)
			if !ok || len(raw) == 0 {
				continue
			}
			status := "active"
			if cfgSlot != nil && strings.TrimSpace(cfgSlot.Status) != "" {
				status = cfgSlot.Status
			}
			file := strings.ToLower(slot) + ".json"
			if err := ensure(slot, string(raw), "config:"+file, "startup-config", status); err != nil {
				return created, err
			}
		}
	}
	if created > 0 {
		runtimecfg.InvalidateAllPrompts()
	}
	_, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "prompt.runtime.slots.hash", seedHash)
	return created, nil
}

// RuntimePromptSlotStatus 诊断用：某 slot 当前 active 版本（无行时返回空）。
// 只读；Admin 配置中心/自检脚本可用。
func (s *Service) RuntimePromptSlotStatus(slot string) (id string, version int, source string, err error) {
	err = s.DB.QueryRow(`SELECT id, version, COALESCE(notes,'') FROM prompt_versions
		WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&id, &version, &source)
	if err == sql.ErrNoRows {
		return "", 0, "", nil
	}
	return
}

// defaultPromptUpgrades 历史默认正文 checksum（旧 embed 行识别用）。
// 除这些明确旧 checksum 外，notes 以 "embed:" 开头的 active 行也视为“默认种子行”，
// 可升级到当前 embed；后台自定义正文（notes 非 embed / 已被标记 edited）一律不动。
var defaultPromptUpgrades = map[string][]string{
	"P1_REVIEW_EN":  {"3101630cd721f72e", "91db2c620acad1c8"},
	"P2_REWRITE_EN": {"9c6354bdbf306b9f", "ac6fd9fa9f010172"},
}

// UpgradeRuntimePromptDefaults 把仍是“旧 embed 默认正文”的运行时 active 行升级到当前 embed。
//
// 识别规则（保守）：
//   - checksum 等于当前 embed → 已最新，跳过；
//   - checksum 命中 defaultPromptUpgrades 已知旧值 → 升级（即使 notes 丢失）；
//   - notes 以 "embed:" 开头 → 是启动种子行，升级（旧库常见；P1 4.3 之前正文没有固定旧 checksum）；
//   - 其它（后台发布/编辑）→ 保留，不覆盖，只写一条 warning 日志。
//
// 只更新原行的 body/checksum/notes，不新增版本、不改版本号、不删历史；幂等。
func (s *Service) UpgradeRuntimePromptDefaults() (int, error) {
	if s.DB == nil {
		return 0, errf("db unavailable")
	}
	// 一次查询取全部 active 行（按 slot 内 version 倒序），避免 14 个 slot × 一条查询。
	rows, err := s.DB.Query(`SELECT slot,id,checksum,COALESCE(body,''),COALESCE(notes,'')
		FROM prompt_versions WHERE status='active' ORDER BY slot, version DESC`)
	if err != nil {
		return 0, err
	}
	type activeRow struct{ id, checksum, body, notes string }
	active := map[string]activeRow{}
	for rows.Next() {
		var slot string
		var r activeRow
		if rows.Scan(&slot, &r.id, &r.checksum, &r.body, &r.notes) == nil {
			if _, exists := active[slot]; !exists {
				active[slot] = r
			}
		}
	}
	rows.Close()
	upgraded := 0
	for _, sl := range EmbeddedRuntimePromptSlots() {
		slot := strings.ToUpper(sl.Slot)
		newBody := sl.Body
		if strings.TrimSpace(newBody) == "" {
			continue
		}
		newChecksum := sha256Hex(newBody)[:16]
		r, ok := active[slot]
		if !ok {
			continue // 无 active 行：交给 EnsureRuntimePromptSlots/后台
		}
		if r.checksum == newChecksum {
			continue // 已是最新默认
		}
		// r121：后台发布/人工写入的版本（notes 以 admin: 开头）永不被内置默认覆盖，避免热更后重启回退。
		if strings.HasPrefix(strings.TrimSpace(r.notes), "admin:") {
			continue
		}
		seeded := strings.HasPrefix(strings.TrimSpace(r.notes), "embed:")
		knownOld := false
		for _, old := range defaultPromptUpgrades[slot] {
			if r.checksum == old || sha256Hex(r.body)[:16] == old {
				knownOld = true
				break
			}
		}
		if !seeded && !knownOld {
			log.Printf("[seed] prompt 默认正文未升级（非 embed 种子/后台自定义）slot=%s id=%s checksum=%s", slot, r.id, r.checksum)
			continue
		}
		upNotes := strings.TrimSpace(r.notes)
		if upNotes == "" {
			upNotes = sl.Source
		}
		if !strings.Contains(upNotes, "default-upgraded") {
			upNotes += " | default-upgraded:" + newChecksum
		}
		if _, err := s.DB.Exec(`UPDATE prompt_versions SET body=?, checksum=?, notes=? WHERE id=?`,
			newBody, newChecksum, upNotes, r.id); err != nil {
			return upgraded, err
		}
		upgraded++
		log.Printf("[seed] prompt 默认正文升级 slot=%s id=%s old=%s new=%s source=%s", slot, r.id, r.checksum, newChecksum, sl.Source)
	}
	if upgraded > 0 {
		runtimecfg.InvalidateAllPrompts()
	}
	return upgraded, nil
}

// bragCoachSlotBody 读取 config/prompts/brag_coach_en.json；文件缺失时用最小可用正文兜底。
func bragCoachSlotBody() string {
	for _, p := range []string{"config/prompts/brag_coach_en.json", "../../config/prompts/brag_coach_en.json", "../../../config/prompts/brag_coach_en.json"} {
		if b, err := os.ReadFile(filepath.Clean(p)); err == nil && len(b) > 0 {
			return string(b)
		}
	}
	return `{"slot_id":"BRAG_COACH_EN","version":1,"status":"active","sections":[{"section_id":"task","body":"Return one minified JSON coaching note with metrics_to_track/how_to_complete/career_contribution/next_actions/editable_note. Never invent facts."}]}`
}

// upgradeP1PromptsForSuggestions r100 一次性升级：给仍在使用 embed 种子、且正文没有
// suggested_answer 的 P1 槽位发布新版本（max version+1, active），旧行置 retired。
// 绝不覆盖后台发布的自定义正文（promoted_by != startup-embed 直接跳过）。
func (s *Service) upgradeP1PromptsForSuggestions() (int, error) {
	if s.DB == nil {
		return 0, nil
	}
	upgraded := 0
	for _, sl := range EmbeddedRuntimePromptSlots() {
		slot := strings.ToUpper(strings.TrimSpace(sl.Slot))
		if slot != P1SlotForLanguage(LangChinese) && slot != P1SlotForLanguage(LangEnglish) {
			continue
		}
		if !strings.Contains(sl.Body, "suggested_answer") {
			continue
		}
		var id, promoted, body string
		err := s.DB.QueryRow(`SELECT id, COALESCE(promoted_by,''), COALESCE(body,'') FROM prompt_versions
			WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&id, &promoted, &body)
		if err != nil {
			continue // 没有 active 行：交给 ensure 注册
		}
		if promoted != "startup-embed" || strings.Contains(body, "suggested_answer") {
			continue
		}
		var next int
		if err := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0)+1 FROM prompt_versions WHERE slot=?`, slot).Scan(&next); err != nil {
			return upgraded, err
		}
		newID := "pv_" + strings.ToLower(slot) + "_v" + strconv.Itoa(next)
		if _, err := s.DB.Exec(`UPDATE prompt_versions SET status='retired' WHERE slot=? AND status='active'`, slot); err != nil {
			return upgraded, err
		}
		if _, err := s.DB.Exec(`INSERT INTO prompt_versions
			(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
			VALUES(?,?,?,'active',?,?,?,?,?)`,
			newID, slot, next, sha256Hex(sl.Body)[:16],
			"r100: 问题附带 suggested_answer（默认采用，可弃用）", "r100-upgrade", nowISO(), sl.Body); err != nil {
			return upgraded, err
		}
		log.Printf("[prompt] r100 升级 %s → %s（v%d）：suggested_answer", slot, newID, next)
		upgraded++
	}
	return upgraded, nil
}

// upgradeP2PromptsForProjectBullets r101：P2 提示词新增「项目锚点」硬规则。
// 同样的保护：只升级 startup-embed 且正文还没有 project_bullet 的槽位。
func (s *Service) upgradeP2PromptsForProjectBullets() (int, error) {
	if s.DB == nil {
		return 0, nil
	}
	upgraded := 0
	for _, sl := range EmbeddedRuntimePromptSlots() {
		slot := strings.ToUpper(strings.TrimSpace(sl.Slot))
		if slot != P2SlotForLanguage(LangChinese) && slot != P2SlotForLanguage(LangEnglish) {
			continue
		}
		if !strings.Contains(sl.Body, "project_bullet") {
			continue
		}
		var id, promoted, body string
		err := s.DB.QueryRow(`SELECT id, COALESCE(promoted_by,''), COALESCE(body,'') FROM prompt_versions
			WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&id, &promoted, &body)
		if err != nil {
			continue
		}
		if promoted != "startup-embed" || strings.Contains(body, "project_bullet") {
			continue
		}
		var next int
		if err := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0)+1 FROM prompt_versions WHERE slot=?`, slot).Scan(&next); err != nil {
			return upgraded, err
		}
		newID := "pv_" + strings.ToLower(slot) + "_v" + strconv.Itoa(next)
		if _, err := s.DB.Exec(`UPDATE prompt_versions SET status='retired' WHERE slot=? AND status='active'`, slot); err != nil {
			return upgraded, err
		}
		if _, err := s.DB.Exec(`INSERT INTO prompt_versions
			(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
			VALUES(?,?,?,'active',?,?,?,?,?)`,
			newID, slot, next, sha256Hex(sl.Body)[:16],
			"r101: 项目锚点关键词规则（project_bullet 插到对应项目下）", "r101-upgrade", nowISO(), sl.Body); err != nil {
			return upgraded, err
		}
		log.Printf("[prompt] r101 升级 %s → %s（v%d）：project_bullet", slot, newID, next)
		upgraded++
	}
	return upgraded, nil
}

// syncSeededPrompts r104：把「种子来源」的提示词与 go:embed 正文对齐。
//
// 背景：prompt_versions 的 active 正文优先于 embed。之前只在「缺少某个标记」时升级，
// 导致改了 embed 但 DB 里还是旧版本（例如 keyword_suggestions 加进文件后没生效）。
// 规则：
//   - 只处理 promoted_by ∈ {startup-embed, r100-upgrade, r101-upgrade, embed-sync} 的槽位；
//   - 正文 sha256 相同 → 跳过；
//   - 不同 → 发布 max(version)+1 / active，旧行置 retired，promoted_by=embed-sync；
//   - 后台发布/自定义（promoted_by=admin 等）永不覆盖。
func (s *Service) syncSeededPrompts() (int, error) {
	if s.DB == nil {
		return 0, nil
	}
	seedOrigins := map[string]bool{
		"startup-embed": true,
		"r100-upgrade":  true,
		"r101-upgrade":  true,
		"embed-sync":    true,
	}
	published := 0
	for _, sl := range EmbeddedRuntimePromptSlots() {
		slot := strings.ToUpper(strings.TrimSpace(sl.Slot))
		body := sl.Body
		if strings.TrimSpace(slot) == "" || strings.TrimSpace(body) == "" {
			continue
		}
		var id, promoted, active string
		err := s.DB.QueryRow(`SELECT id, COALESCE(promoted_by,''), COALESCE(body,'') FROM prompt_versions
			WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&id, &promoted, &active)
		if err != nil {
			continue // 没有 active 行：交给 ensure 注册
		}
		if !seedOrigins[promoted] {
			continue // 后台自定义，不覆盖
		}
		if sha256Hex(active) == sha256Hex(body) {
			continue
		}
		var next int
		if err := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0)+1 FROM prompt_versions WHERE slot=?`, slot).Scan(&next); err != nil {
			return published, err
		}
		newID := "pv_" + strings.ToLower(slot) + "_v" + strconv.Itoa(next)
		if _, err := s.DB.Exec(`UPDATE prompt_versions SET status='retired' WHERE slot=? AND status='active'`, slot); err != nil {
			return published, err
		}
		if _, err := s.DB.Exec(`INSERT INTO prompt_versions
			(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
			VALUES(?,?,?,'active',?,?,?,?,?)`,
			newID, slot, next, sha256Hex(body)[:16],
			"embed-sync: 提示词随代码更新（旧版置 retired）", "embed-sync", nowISO(), body); err != nil {
			return published, err
		}
		log.Printf("[prompt] embed-sync %s → %s（v%d）", slot, newID, next)
		published++
	}
	return published, nil
}
