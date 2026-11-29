package resume

// organize.go — v7.1 r16「Brag 素材整理（整理进简历）」后端。
//
// 产品口径（用户拍板）：
//   - 只做素材整理：从用户自己的 brag / capture 记录里挑出对目标方向有用的素材，
//     给出建议 section / 建议 bullet / why_fit / strength / missing_facts；
//     不生成简历、不出五席、不出分、不写任何表（结果由 iOS 持有）。
//   - 免费 → 402 PAYWALL_REQUIRED（不跑 LLM）；Brag/标准 走 quota.<tier>.organize_per_month
//     （默认 1 / 3 次/月）；次数用完 → 429 QUOTA_EXCEEDED；失败自动退款（Refund 幂等）。
//   - 证据唯一来源 work_events（capture / brag / interview_harvest 共用），不造记录、不写事件表、
//     不新增表/迁移（schema 仍 54）。
//   - 不虚构：brag_id 必须来自本次输入；why_fit 必须引用该条事实（服务端做 grounding 标注）；
//     输出数字只允许来自该条 facts（否则进 warnings，不阻断）。
//   - Prompt：BRAG_ORGANIZE_EN，go:embed 默认正文 + 启动注册 prompt_versions（r10 机制），
//     后台可改、发布后同进程下一次调用即生效。

import (
	"context"
	"log"
	"regexp"
	"strings"

	"pivotpath/server/internal/entitlements"
)

// reWord 英文/数字词（grounding 共享词检测用）。
var reWord = regexp.MustCompile(`[a-z][a-z0-9]{2,}`)

// OrganizeMaterial 一条可进简历的素材（brag_id 必为本次输入里的 work_events.id）。
type OrganizeMaterial struct {
	BragID       string   `json:"brag_id"`
	Section      string   `json:"section"` // summary|experience|projects|skills|education|certifications|other
	Bullet       string   `json:"bullet"`
	WhyFit       string   `json:"why_fit"`       // 为什么能进这个方向（必须引用该条事实）
	Strength     string   `json:"strength"`      // high|medium|low
	MissingFacts []string `json:"missing_facts"` // 还缺哪些事实（不编造）
	OccurredAt   string   `json:"occurred_at"`   // 服务端补：证据时间
	Origin       string   `json:"origin"`        // 服务端补：capture|brag|interview_harvest
	Grounded     bool     `json:"grounded"`      // 服务端 grounding 检查：why_fit 是否引用了该条事实
	NumberIssues []string `json:"number_issues"` // 服务端数字检查：bullet/why_fit 里无来源的数字
}

// OrganizeRejected 不推荐进该方向的一条记录。
type OrganizeRejected struct {
	BragID     string `json:"brag_id"`
	Reason     string `json:"reason"`
	OccurredAt string `json:"occurred_at,omitempty"`
	Origin     string `json:"origin,omitempty"`
}

// OrganizeFitSummary 方向匹配 / 缺口（英文内容，UI 中文）。
type OrganizeFitSummary struct {
	Overall      string   `json:"overall"` // strong|partial|weak
	DirectionFit string   `json:"direction_fit"`
	Gaps         []string `json:"gaps"`
}

// OrganizeResult 一次整理的完整结果（同步返回；不落库）。
type OrganizeResult struct {
	OrganizeID      string                `json:"organize_id"` // 业务单号（日志/幂等参考；不建表）
	Tier            string                `json:"tier"`        // free|brag|standard（403/429 前也会带）
	TargetDirection string                `json:"target_direction"`
	Role            string                `json:"role,omitempty"`
	Company         string                `json:"company,omitempty"`
	FitSummary      OrganizeFitSummary    `json:"fit_summary"`
	Materials       []OrganizeMaterial    `json:"materials"`
	NotRecommended  []OrganizeRejected    `json:"not_recommended"`
	Warnings        []string              `json:"warnings"`
	EntriesUsed     int                   `json:"entries_used"`
	Quota           entitlements.Decision `json:"quota"`
	PromptSource    string                `json:"prompt_source"` // embed | db:pv_...
	CreatedAt       string                `json:"created_at"`
}

// organizeBudgetOut 输出预算（config_items model.brag_organize_budget_out；缺省 8000，钳制 1k..20k）。
func (s *Service) organizeBudgetOut() int {
	n := s.cfgInt("model.brag_organize_budget_out", 8000)
	if n < 1000 {
		n = 1000
	}
	if n > 20000 {
		n = 20000
	}
	return n
}

// organizeSectionSet 允许的 section 枚举（模型给了别的值 → other）。
var organizeSectionSet = map[string]bool{
	"summary": true, "experience": true, "projects": true, "skills": true,
	"education": true, "certifications": true, "other": true,
}

// OrganizeMaterials 「整理进简历」：Brag 素材整理（只整理素材；同步调用一次模型）。
//
// 顺序（重要）：
//  1. 参数校验（target_direction 必填）→ 422，不扣配额；
//  2. 取证据（capture_ids 为空 → 最近 40 条 active，跳过 sensitive=high）→ 无数据 422，不扣配额；
//  3. 扣配额（free=0 → 402，付费层用尽 → 429，不跑 LLM）；
//  4. 调模型 → 解析/校验 → 结构化结果；任何失败退款（Refund 幂等）。
func (s *Service) OrganizeMaterials(accountID, targetDirection, role, company, jd string, captureIDs []string) (*OrganizeResult, error) {
	target := strings.TrimSpace(targetDirection)
	role = strings.TrimSpace(role)
	if target == "" && role != "" {
		target = role // 兼容客户端只传 role 的情况（target_direction 是主字段）
	}
	if target == "" {
		return nil, &BadInputError{Msg: "target_direction 必填：先写清目标方向/岗位（例如 Backend Engineer / growth marketing）"}
	}
	facts, err := s.loadMergeFacts(accountID, captureIDs, false)
	if err != nil {
		return nil, err
	}
	facts = filterOrganizeFacts(facts)
	if len(facts) == 0 {
		return nil, &BadInputError{Msg: "还没有可整理的 brag / 随手记：先记一笔真实经历（/api/captures 或「记一笔」），再来整理"}
	}

	id := newID("og_")
	dec, err := s.ent().Consume(accountID, entitlements.FeatureOrganize, id)
	if err != nil {
		return nil, err // 402 PAYWALL_REQUIRED / 429 QUOTA_EXCEEDED（都发生在调用模型之前）
	}
	refunded := false
	refund := func() {
		if refunded {
			return
		}
		refunded = true
		s.ent().Refund(accountID, entitlements.FeatureOrganize, id)
	}
	// 埋点：整理真实失败（error_code 稳定枚举；失败已退款）。
	emitFail := func(code string) {
		s.emit("brag_organized", accountID, map[string]any{
			"run_id": id, "status": "failed", "tier": dec.Tier, "error_code": code,
		})
	}

	if s.LLM == nil {
		refund()
		emitFail("llm_unavailable")
		return nil, errf("模型未配置（llm unavailable），已退回本次配额")
	}
	entries := s.renderOrganizeEntries(facts)
	tmpl, ver := s.promptTemplate("BRAG_ORGANIZE_EN", bragOrganizeTemplate)
	source := promptSourceLabel(ver)
	prompt := renderPrompt(tmpl, map[string]string{
		"TARGET":       organizeTargetBlock(target, role, company, jd),
		"BRAG_ENTRIES": entries,
	})
	maxTok := s.organizeBudgetOut()
	log.Printf("[resume] brag organize %s tier=%s entries=%d prompt=BRAG_ORGANIZE_EN source=%s max_tokens=%d",
		id, dec.Tier, len(facts), source, maxTok)

	// 流式纪律（用户拍板）：brag 整理同样不设总超时（长摘要持续有字节就必须继续）。
	ctx := context.Background()
	resp, err := s.LLM.CompleteText(ctx, accountID, "BRAG_ORGANIZE_EN", "", prompt, maxTok, 0.2)
	if err != nil {
		refund()
		emitFail("llm_error")
		return nil, errf("模型调用失败：%v", err)
	}
	raw, err := parseJSONObject(resp.Text)
	if err != nil {
		refund()
		emitFail("json_invalid")
		return nil, errf("素材整理 JSON 解析失败（未扣配额）：%v", err)
	}

	out := s.buildOrganizeResult(id, dec, target, role, company, facts, raw, source)
	if len(out.Materials) == 0 {
		// 模型没给出任何可用素材 = 失败（别把空结果当成功交付），退款。
		refund()
		emitFail("empty_result")
		return nil, errf("模型没有给出可用素材（已退回本次配额）；请补充目标方向或稍后重试")
	}
	// 埋点：整理真实完成（只放单号/条数/层级，不放素材正文）。
	s.emit("brag_organized", accountID, map[string]any{
		"run_id": out.OrganizeID, "status": "done", "materials": len(out.Materials), "tier": dec.Tier,
	})
	log.Printf("[resume] brag organize %s done materials=%d not_recommended=%d warnings=%d",
		id, len(out.Materials), len(out.NotRecommended), len(out.Warnings))
	return out, nil
}

// filterOrganizeFacts 去掉空正文（没内容进 prompt 只会浪费上下文）并保留顺序。
func filterOrganizeFacts(facts []MergeFact) []MergeFact {
	out := make([]MergeFact, 0, len(facts))
	for _, f := range facts {
		if strings.TrimSpace(f.Text) == "" {
			continue
		}
		out = append(out, f)
	}
	return out
}

// organizeTargetBlock 目标区（英文标签；用户输入原文不改写）。
func organizeTargetBlock(target, role, company, jd string) string {
	var b strings.Builder
	b.WriteString("target_direction: " + target + "\n")
	if role != "" && role != target {
		b.WriteString("role: " + role + "\n")
	}
	if company != "" {
		b.WriteString("company: " + company + "\n")
	}
	if strings.TrimSpace(jd) != "" {
		b.WriteString("job_description:\n" + capRunes(strings.TrimSpace(jd), 6000) + "\n")
	}
	return strings.TrimSpace(b.String())
}

// renderOrganizeEntries 渲染证据区：每条都带 id（模型只能引用这些 id）。
func (s *Service) renderOrganizeEntries(facts []MergeFact) string {
	var b strings.Builder
	for i, f := range facts {
		b.WriteString("[" + itoa(i+1) + "] id: " + f.CaptureID + "\n")
		b.WriteString("    occurred_at: " + orStr(f.OccurredAt, "unknown") + " · origin: " + orStr(f.Origin, "capture"))
		if len(f.Tags) > 0 {
			b.WriteString(" · tags: " + strings.Join(f.Tags, ", "))
		}
		b.WriteString("\n    text: " + strings.ReplaceAll(capRunes(strings.TrimSpace(f.Text), 1200), "\n", " ") + "\n")
		if f.Organized != nil {
			title := str(f.Organized["title"])
			summary := str(f.Organized["summary"])
			if title != "" || summary != "" {
				b.WriteString("    organized: " + strings.TrimSpace(title+" — "+summary) + "\n")
			}
		}
		var ev []string
		for _, k := range []string{"role", "scale", "action", "result", "number", "artifact"} {
			if v := strings.TrimSpace(str(f.Evidence[k])); v != "" {
				ev = append(ev, k+"="+v)
			}
		}
		if len(ev) > 0 {
			b.WriteString("    evidence_fields: " + strings.Join(ev, "; ") + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// buildOrganizeResult 把模型输出收敛成结构化结果（丢弃/标注不可信内容，不静默放过）。
//
//   - brag_id 不在本次输入 → 丢弃并 warning（不虚构 id）；
//   - bullet/why_fit 为空 → 丢弃并 warning；
//   - section 不在枚举 → other；
//   - strength 不在 high/medium/low → medium；
//   - why_fit 与该条事实无共同内容词 → grounded=false + warning（提示人工核对，不静默放行）；
//   - bullet/why_fit 出现该条事实里没有的数字 → number_issues + warning（不阻断）；
//   - 模型漏掉的输入条目 → not_recommended（reason=模型未覆盖），保证每条有归属。
func (s *Service) buildOrganizeResult(id string, dec entitlements.Decision, target, role, company string,
	facts []MergeFact, raw map[string]any, promptSource string) *OrganizeResult {
	byID := make(map[string]MergeFact, len(facts))
	for _, f := range facts {
		byID[f.CaptureID] = f
	}
	seen := map[string]bool{}
	warns := []string{}
	materials := []OrganizeMaterial{}
	for _, m := range arr(raw["materials"]) {
		mm := strMap(m)
		bragID := strings.TrimSpace(str(mm["brag_id"]))
		fact, ok := byID[bragID]
		if !ok || bragID == "" {
			warns = append(warns, "模型引用了不存在的素材 id（已忽略）："+orStr(bragID, "空"))
			continue
		}
		if seen[bragID] {
			continue
		}
		bullet := strings.TrimSpace(str(mm["bullet"]))
		why := strings.TrimSpace(str(mm["why_fit"]))
		if bullet == "" || why == "" {
			warns = append(warns, "素材 "+bragID+" 缺少 bullet 或 why_fit（已忽略）")
			continue
		}
		seen[bragID] = true
		section := strings.ToLower(strings.TrimSpace(str(mm["section"])))
		if !organizeSectionSet[section] {
			section = "other"
		}
		strength := strings.ToLower(strings.TrimSpace(str(mm["strength"])))
		if strength != "high" && strength != "medium" && strength != "low" {
			strength = "medium"
		}
		missing := []string{}
		for _, x := range arr(mm["missing_facts"]) {
			if v := strings.TrimSpace(str(x)); v != "" {
				missing = append(missing, v)
			}
		}
		grounded := whyFitGrounded(why, fact)
		if !grounded {
			warns = append(warns, "素材 "+bragID+" 的 why_fit 未引用该条事实（请人工核对）")
		}
		numbers := ValidateNumberClaims(bullet+"\n"+why, []string{organizeFactSource(fact)})
		issues := []string{}
		for _, n := range numbers {
			issues = append(issues, n.Number)
			warns = append(warns, "素材 "+bragID+" 的 "+n.Number+" 未在该条记录中找到来源")
		}
		materials = append(materials, OrganizeMaterial{
			BragID: bragID, Section: section, Bullet: bullet, WhyFit: why, Strength: strength,
			MissingFacts: missing, OccurredAt: fact.OccurredAt, Origin: fact.Origin,
			Grounded: grounded, NumberIssues: issues,
		})
	}

	notRec := []OrganizeRejected{}
	for _, r := range arr(raw["not_recommended"]) {
		rm := strMap(r)
		bragID := strings.TrimSpace(str(rm["brag_id"]))
		fact, ok := byID[bragID]
		if !ok || bragID == "" || seen[bragID] {
			continue
		}
		seen[bragID] = true
		notRec = append(notRec, OrganizeRejected{BragID: bragID, Reason: strings.TrimSpace(str(rm["reason"])),
			OccurredAt: fact.OccurredAt, Origin: fact.Origin})
	}
	// 模型漏掉的条目：明确标为未覆盖（不编造“不符合方向”的理由）。
	for _, f := range facts {
		if seen[f.CaptureID] {
			continue
		}
		seen[f.CaptureID] = true
		notRec = append(notRec, OrganizeRejected{BragID: f.CaptureID, Reason: "模型未覆盖（可手动判断是否使用）",
			OccurredAt: f.OccurredAt, Origin: f.Origin})
		warns = append(warns, "有 1 条记录未被模型覆盖："+f.CaptureID)
	}

	fs := strMap(raw["fit_summary"])
	overall := strings.ToLower(strings.TrimSpace(str(fs["overall"])))
	if overall != "strong" && overall != "partial" && overall != "weak" {
		overall = "partial"
	}
	gaps := []string{}
	for _, g := range arr(fs["gaps"]) {
		if v := strings.TrimSpace(str(g)); v != "" {
			gaps = append(gaps, v)
		}
	}
	for _, w := range arr(raw["warnings"]) {
		if v := strings.TrimSpace(str(w)); v != "" {
			warns = append(warns, v)
		}
	}
	if strings.TrimSpace(str(fs["direction_fit"])) == "" {
		warns = append(warns, "模型未给出 fit_summary.direction_fit（已留空）")
	}
	return &OrganizeResult{
		OrganizeID: id, Tier: dec.Tier, TargetDirection: target, Role: role, Company: company,
		FitSummary: OrganizeFitSummary{Overall: overall, DirectionFit: strings.TrimSpace(str(fs["direction_fit"])), Gaps: gaps},
		Materials:  materials, NotRecommended: notRec, Warnings: warns, EntriesUsed: len(facts),
		Quota: dec, PromptSource: promptSource, CreatedAt: nowISO(),
	}
}

// organizeFactSource 一条证据的可溯源文本（数字校验/grounding 都用它）。
func organizeFactSource(f MergeFact) string {
	var b strings.Builder
	b.WriteString(f.Text)
	if f.Organized != nil {
		b.WriteString(" " + str(f.Organized["title"]) + " " + str(f.Organized["summary"]))
	}
	for _, k := range []string{"role", "scale", "action", "result", "number", "artifact"} {
		b.WriteString(" " + str(f.Evidence[k]))
	}
	return b.String()
}

// whyFitGrounded why_fit 是否引用了该条事实（宽松 grounding：共享 ≥4 字符的英文词，
// 或共享 ≥2 个连续中文字符即可）。不要求逐字，避免把合理改写判成虚构。
func whyFitGrounded(why string, f MergeFact) bool {
	why = strings.ToLower(normalizeText(why))
	if strings.TrimSpace(why) == "" {
		return false
	}
	src := strings.ToLower(normalizeText(organizeFactSource(f)))
	if strings.TrimSpace(src) == "" {
		return false
	}
	// 英文/数字词（≥4 字符），过滤掉常见虚词。
	stop := map[string]bool{"with": true, "that": true, "this": true, "from": true, "have": true, "your": true,
		"their": true, "will": true, "been": true, "were": true, "they": true, "them": true, "than": true,
		"then": true, "also": true, "into": true, "over": true, "more": true, "most": true, "such": true,
		"when": true, "what": true, "which": true, "while": true, "about": true, "would": true, "could": true,
		"should": true, "there": true, "these": true, "those": true, "resume": true, "bullet": true}
	for _, tok := range reWord.FindAllString(why, -1) {
		if len(tok) < 4 || stop[tok] {
			continue
		}
		if strings.Contains(src, tok) {
			return true
		}
	}
	// 中文：任意连续 2 字片段命中即算引用（中文没有空格分词）。
	runes := []rune(why)
	for i := 0; i+2 <= len(runes); i++ {
		seg := string(runes[i : i+2])
		if isCJKSeg(seg) && strings.Contains(src, seg) {
			return true
		}
	}
	return false
}

func isCJKSeg(s string) bool {
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}
