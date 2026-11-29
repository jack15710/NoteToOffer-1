// review_stage.go — v5.0.0 两段产出编排（MASTER-50 04 §5 / FR-50-21）。
//
// 段一：优劣势按角色归属（圆桌 opinions）+ 八维评分与加权总分 + 四方向推荐及匹配度
//
//	（首方向=主方向）→ review_reports.stage1_json（内含 dig_id 锚）。
//
// 段二：S35 槽位把意见转化为「一段一卡」修改卡片 → stage2_json（编辑模块数据源）。
//
// 编排时序决策（PROGRESS-v5 决策记录）：段二在 run() 内、S12 之后、reported 之前执行——
// ①进度完整性（s35_cards 段在 stageList 内，若移到 reported 之后进度归一化会破）；
// ②P50-03「段一先出撑演出」由圆桌直播承载（先于本段）；③编辑页仍以 stage2_status
// 轮询呈现流式进场（pending→streaming→ready）。S35 失败 → stage2_status='failed'，
// 深挖单照常 reported（段一完整可用——演出不被段二拖死，重试走编辑页拉取即重跑）。
package deepdig

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

// ReviewCardsOutput S35 输出契约（编辑模块卡片供给合同，规格 v2 §2）
type ReviewCardsOutput struct {
	Cards     []ReviewCard `json:"cards"`
	MoreCount int          `json:"more_count"`
	Strength  string       `json:"strength,omitempty"`   // v5.1：conservative|standard|aggressive
	DraftText string       `json:"draft_text,omitempty"` // v5.1：重写稿全文（成稿视图底稿）
}

// ReviewCard 意见卡（一段一卡/建议者多选/指标三态/关键词chip/预期增益）
type ReviewCard struct {
	ID              string             `json:"id"` // 服务端生成（card_ 前缀）——客户端采纳锚
	SectionTitle    string             `json:"section_title"`
	Original        string             `json:"original"`
	Revised         string             `json:"revised"`
	Severity        int                `json:"severity"` // 3=高 2=中 1=低
	Advisors        []string           `json:"advisors"`
	MetricSource    string             `json:"metric_source"` // real|mean|blank
	MetricValue     string             `json:"metric_value"`
	MetricUnit      string             `json:"metric_unit"`
	AIFilled        bool               `json:"ai_filled"`
	Keywords        []string           `json:"keywords"`
	Gains           map[string]float64 `json:"gains"`
	ContextBefore   string             `json:"context_before"`
	ContextAfter    string             `json:"context_after"`
	Reason          string             `json:"reason"`
	Op              string             `json:"op"` // v5.1 五类：rewrite|reorganize|add|drop|ask
	CardType        string             `json:"card_type,omitempty"`
	Provenance      []string           `json:"provenance,omitempty"`
	DecisionChanged string             `json:"decision_changed,omitempty"`
}

// crossModuleRefs v5.0.4：评审意见卡禁止引用其他模块（随手记/笔记）——模型会幻觉「另见随记」，
// 而 S35 输入里根本没有随手记数据。命中即丢弃该卡（宁可少一条，不可编造）。
var crossModuleRefs = []string{"随手记", "随记", "备忘录", "记录本"}

func hasCrossModuleRef(c ReviewCard) bool {
	probe := c.Revised + " " + c.Reason + " " + c.ContextBefore + " " + c.ContextAfter + " " + c.SectionTitle
	for _, w := range crossModuleRefs {
		if strings.Contains(probe, w) {
			return true
		}
	}
	// 「笔记」可能是简历正文里的合法词（学习笔记/会议笔记）——只在「另见/详见笔记」这类指路句里判红
	if strings.Contains(probe, "笔记") && (strings.Contains(probe, "另见") || strings.Contains(probe, "详见")) {
		return true
	}
	return false
}

// filterCrossModuleCards 丢弃跨模块引用卡；返回丢弃数（供日志/QA）。
func filterCrossModuleCards(out *ReviewCardsOutput) int {
	if out == nil {
		return 0
	}
	kept := make([]ReviewCard, 0, len(out.Cards))
	dropped := 0
	for _, c := range out.Cards {
		if hasCrossModuleRef(c) {
			dropped++
			log.Printf("[review] 丢弃跨模块引用意见卡 %s：%s", c.ID, c.Reason)
			continue
		}
		kept = append(kept, c)
	}
	out.Cards = kept
	return dropped
}

// buildReviewStage 段一装配 + 段二执行（run() 在 S12 成功后、reported 更新前调用）。
// 返回 review_reports.id（空串=建行失败——段二缺席不影响深挖单完成）。
func (s *Service) buildReviewStage(ctx context.Context, digID, accountID, resume, jd string, f1 *Fire1) string {
	st := &store.Store{DB: s.DB} // Store 为 DB 薄包装（本服务生命周期内复用同一连接池）

	// —— 段一：角色归属优劣势（圆桌 opinions 按序）+ 评分 + 方向（首方向=主方向）——
	type roleFB struct {
		Role    string `json:"role"`
		Type    string `json:"type"` // pro|con
		Dim     string `json:"dimension"`
		Content string `json:"content"`
		Impact  string `json:"impact"`
	}
	feedback := []roleFB{}
	rows, err := s.DB.Query(`SELECT role, type, dimension, content, impact FROM roundtable_opinions
		WHERE dig_id=? ORDER BY seq`, digID)
	if err == nil {
		for rows.Next() {
			var f roleFB
			if rows.Scan(&f.Role, &f.Type, &f.Dim, &f.Content, &f.Impact) == nil {
				feedback = append(feedback, f)
			}
		}
		rows.Close()
	}

	type dirItem struct {
		Title      string   `json:"title"`
		MatchScore float64  `json:"match_score"`
		Primary    bool     `json:"primary"`
		Keywords   []string `json:"job_keywords,omitempty"`
	}
	dirs := []dirItem{}
	for i, d := range f1.Directions {
		match := 0.0
		if d.DimensionScores != nil {
			match = d.DimensionScores.Average() * 20 // 五维均值 → 百分制匹配分
		}
		if match == 0 {
			match = f1.Scores.Resume
		}
		dirs = append(dirs, dirItem{Title: d.Title, MatchScore: match, Primary: i == 0, Keywords: d.JobKeywords})
	}

	fingerprintJSON, _ := json.Marshal(f1.Fingerprint)
	// v5.0 FR-10（FR-50-102/103）：解析退化三态 + 候选管道 + 资历画像——写入 stage1 单源
	degrade, candidates, profile := analyzeInput(resume)
	if degrade == DegradeUltraShort {
		// 超短文档评分基准切学生/初级档（FR-50-102③：流程不断，档位覆盖）
		if profile.Profile == "" || profile.Profile == "mid" || profile.Profile == "senior" {
			profile = ResumeProfile{Profile: "entry", Basis: "超短文档（<100 词）→ 初级档基准"}
		}
	}
	stage1 := map[string]any{
		"dig_id":              digID,
		"scores":              f1.Scores,
		"dimensions":          f1.ScoreCards,
		"directions":          dirs,
		"role_feedback":       feedback,
		"position_percentile": f1.Position,
		"fingerprint":         json.RawMessage(fingerprintJSON),
		"degrade":             degrade,
		"candidates":          candidates,
		"profile":             profile.Profile,
		"profile_basis":       profile.Basis,
		// v5.1 FR-50-136：方向相关性最高权重；证据质量替代原「量化」
		"score_weights": map[string]float64{
			"direction": 0.24, "evidence": 0.18, "experience": 0.16, "impact": 0.14,
			"keywords": 0.10, "skills": 0.08, "summary": 0.06, "clarity": 0.04,
		},
	}
	s1raw, _ := json.Marshal(stage1)

	rrID, iderr := newID("rr")
	if iderr != nil {
		log.Printf("[review] review_reports id 生成失败：%v", iderr)
		return ""
	}
	if err := st.CreateReviewReport(rrID, accountID, string(fingerprintJSON), string(s1raw)); err != nil {
		log.Printf("[review] review_reports 建行失败：%v", err)
		return ""
	}

	// —— 段二：S35 意见卡（失败 → failed；深挖单照常 reported）——
	// v5.0 FR-50-104：JD 可选双模式——有 JD=jd_targeted（关键词瞄准）；无 JD=generic（按岗位方向通用优化，匹配分降权由客户端标注「无 JD 对照」）
	cardMode := "jd_targeted"
	if strings.TrimSpace(jd) == "" {
		cardMode = "generic"
	}
	st.SetReviewStage2(rrID, "streaming", "")
	var op strings.Builder
	for _, f := range feedback {
		fmt.Fprintf(&op, "- %s（%s）%s：%s\n", f.Role, f.Type, f.Dim, f.Content)
	}
	brief, _ := json.Marshal(map[string]any{"scores": f1.Scores, "directions": dirs, "profile": profile.Profile})
	var manifestRaw string
	_ = s.DB.QueryRow(`SELECT COALESCE(manifest_json,'') FROM deep_digs WHERE id=?`, digID).Scan(&manifestRaw)
	vars := map[string]string{
		"resume_text":  resume,
		"manifest":     manifestRaw,
		"jd_text":      jd,
		"stage1_brief": string(brief),
		"opinions":     op.String(),
		// v5.0 FR-10：双模式（jd_targeted | generic）+ 资历画像档位（S35 槽位变量——槽位文件无此变量时静默忽略）
		"card_mode": cardMode,
		"profile":   profile.Profile,
	}
	var out ReviewCardsOutput
	ctx35, ctr35 := llm.WithCharsCounter(ctx)
	s.prog.setCounter(digID, ctr35)
	if err := s.LLM.CompleteJSON(ctx35, accountID, "S35", vars, &out); err != nil {
		log.Printf("[review] S35 段二失败（深挖单照常 reported，段一完整可用）：%v", err)
		st.SetReviewStage2(rrID, "failed", `{"error":"cards_failed"}`)
		return rrID
	}
	for i := range out.Cards {
		if out.Cards[i].ID == "" {
			out.Cards[i].ID = fmt.Sprintf("card_%s_%d", rrID[3:], i)
		}
		// v5.1 契约兜底（模型未给时也保证 UI 可渲染；不编数字）
		if out.Cards[i].CardType == "" {
			out.Cards[i].CardType = out.Cards[i].Op
			if out.Cards[i].CardType == "" {
				out.Cards[i].CardType = "rewrite"
			}
		}
		if out.Cards[i].DecisionChanged == "" {
			out.Cards[i].DecisionChanged = "让面试官更快看到你的结果与判断"
		}
	}
	// v5.1：provenance 收口（无 manifest 时只允许原简历；有 ammo 才允许 ammo 出处）
	dropByProvenance := validateCardProvenance(&out, manifestRaw)
	if dropByProvenance > 0 {
		log.Printf("[review] provenance 校验丢弃 %d 张卡（manifest=%s）", dropByProvenance, clipRunesReview(manifestRaw, 120))
	}
	if out.DraftText == "" {
		out.DraftText = composeReviewDraft(resume, out.Cards)
	}
	if out.Strength == "" {
		n := len([]rune(resume))
		switch {
		case n < 600:
			out.Strength = "aggressive"
		case n > 1500:
			out.Strength = "conservative"
		default:
			out.Strength = "standard"
		}
	}
	if dropped := filterCrossModuleCards(&out); dropped > 0 {
		log.Printf("[review] S35 跨模块引用卡丢弃 %d 张（余 %d 张）", dropped, len(out.Cards))
	}
	if len(out.Cards) == 0 {
		log.Printf("[review] S35 全部意见卡被跨模块过滤——置 failed，段一完整可用")
		st.SetReviewStage2(rrID, "failed", `{"error":"cards_cross_module_only"}`)
		return rrID
	}
	raw, _ := json.Marshal(out)
	st.SetReviewStage2(rrID, "ready", string(raw))
	return rrID
}

// validateCardProvenance v5.1：卡出处必须 ∈ manifest；manifest 无 ammo 时禁止 ammo/随记 出处。
func validateCardProvenance(out *ReviewCardsOutput, manifestRaw string) int {
	if out == nil {
		return 0
	}
	ids := map[string]bool{}
	hasAmmo := false
	var m map[string][]string
	if json.Unmarshal([]byte(manifestRaw), &m) == nil {
		for k, arr := range m {
			for _, id := range arr {
				ids[id] = true
				if k == "ammo" {
					hasAmmo = true
				}
			}
		}
	}
	dropped := 0
	kept := make([]ReviewCard, 0, len(out.Cards))
	for _, c := range out.Cards {
		if !hasAmmo {
			probe := strings.Join(c.Provenance, " ") + " " + c.Revised + " " + c.Reason
			if strings.Contains(probe, "ammo") || strings.Contains(probe, "随记") || strings.Contains(probe, "随手记") {
				dropped++
				continue
			}
		}
		// 只校验像 id 的出处（LLM 可能写「原简历」/「回答」等语义值，保留并归一）
		valid := make([]string, 0, len(c.Provenance))
		for _, p := range c.Provenance {
			if strings.HasPrefix(p, "ver_") || strings.HasPrefix(p, "mat_") || strings.HasPrefix(p, "res_") {
				if ids[p] {
					valid = append(valid, p)
				}
			} else {
				valid = append(valid, p)
			}
		}
		if len(valid) == 0 {
			valid = []string{"resume"}
		}
		c.Provenance = valid
		kept = append(kept, c)
	}
	out.Cards = kept
	return dropped
}

// composeReviewDraft 在模型未给 draft_text 时，用卡片的 original→revised 组合重写稿（只用于展示/交接）。
func composeReviewDraft(resume string, cards []ReviewCard) string {
	lines := strings.Split(resume, "\n")
	for _, c := range cards {
		switch c.CardType {
		case "drop":
			if c.Original != "" {
				lines = removeLineContains(lines, c.Original)
			}
		case "add":
			if c.Revised != "" {
				lines = append(lines, c.Revised)
			}
		case "ask":
			// 待用户回答：保留原文
		default:
			if c.Original != "" && c.Revised != "" {
				replaced := false
				for i := range lines {
					if strings.Contains(lines[i], c.Original) {
						lines[i] = strings.Replace(lines[i], c.Original, c.Revised, 1)
						replaced = true
						break
					}
				}
				if !replaced {
					lines = append(lines, c.Revised)
				}
			}
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func removeLineContains(lines []string, needle string) []string {
	out := lines[:0]
	for _, l := range lines {
		if !strings.Contains(l, needle) {
			out = append(out, l)
		}
	}
	return out
}

func clipRunesReview(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
