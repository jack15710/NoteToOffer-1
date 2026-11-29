// brags.go — 学生 brag（随手记）+ 活动教练 s34v2 student 模式。
// 纪律：10 秒可存纯文本；证据可选；默认 private；学校 Console 永远看不到原文（09 §3.4）。
package student

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/store"
)

// Evidence 证据字段（可折叠补全，不强制）。
type Evidence struct {
	Role     string   `json:"role"`     // 我的角色
	Scale    string   `json:"scale"`    // 规模/人数
	Action   string   `json:"action"`   // 动作
	Result   string   `json:"result"`   // 结果
	Number   string   `json:"number"`   // 数字（必须来自学生自己）
	Artifact string   `json:"artifact"` // 产出物链接
	Tags     []string `json:"tags"`     // competency tags
}

// Empty 判断证据是否为空。
func (e Evidence) Empty() bool {
	return e.Role == "" && e.Scale == "" && e.Action == "" && e.Result == "" && e.Number == "" && e.Artifact == "" && len(e.Tags) == 0
}

// Brag 一条记录。
type Brag struct {
	ID          string   `json:"id"`
	Text        string   `json:"text"`
	OccurredAt  string   `json:"occurred_at"`
	CapturedAt  string   `json:"captured_at"`
	Tags        []string `json:"tags"`
	Evidence    Evidence `json:"evidence"`
	Visibility  string   `json:"visibility"` // private | resume_ok
	Status      string   `json:"status"`
	HasEvidence bool     `json:"has_evidence"`
}

// BragRequest 创建记录请求。
type BragRequest struct {
	Text       string   `json:"text"`
	OccurredAt string   `json:"occurred_at"`
	Tags       []string `json:"tags"`
	Evidence   Evidence `json:"evidence"`
	Visibility string   `json:"visibility"`
}

// CreateBrag 记录一条（10 秒纯文本即可）。
func (s *Service) CreateBrag(accountID string, req BragRequest) (*Brag, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, Err(CodeBadRequest, "写点什么再保存（10 秒就够）")
	}
	if len([]rune(text)) > 4000 {
		return nil, Err(CodeBadRequest, "单条记录不要超过 4000 字")
	}
	occurred := strings.TrimSpace(req.OccurredAt)
	if occurred == "" {
		occurred = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", occurred); err != nil {
		if _, err2 := time.Parse(time.RFC3339, occurred); err2 != nil {
			return nil, Err(CodeBadRequest, "occurred_at 需要 YYYY-MM-DD 或 RFC3339")
		}
	}
	visibility := req.Visibility
	if visibility != "resume_ok" {
		visibility = "private"
	}
	st := &store.Store{DB: s.DB}
	// v7.1 P0：学生 brag 是「结构化成就」而不是随手记——按 work_events.origin 既有枚举
	// （capture | brag | interview_harvest）落 brag，账本 kind 筛选才能区分两类记录。
	// 不新增列、不改历史数据；timeline / merge / organize 均不依赖 origin='capture'。
	we, created, err := st.InsertWorkEvent(accountID, text, occurred, "brag", "")
	if err != nil {
		return nil, err
	}
	if we == nil {
		return nil, Err(CodeInternal, "保存失败")
	}
	tagsJSON, _ := json.Marshal(nonNil(req.Tags))
	evJSON, _ := json.Marshal(req.Evidence)
	if _, err := s.DB.Exec(`UPDATE work_events SET student_tags_json=?, evidence_json=?, visibility=? WHERE id=?`,
		string(tagsJSON), string(evJSON), visibility, we.ID); err != nil {
		return nil, err
	}
	if created {
		s.Track(accountID, s.schoolOf(accountID), "student_brag_created", map[string]any{
			"chars": len([]rune(text)), "has_evidence": !req.Evidence.Empty(), "visibility": visibility,
		})
	}
	out := &Brag{
		ID: we.ID, Text: text, OccurredAt: occurred, CapturedAt: we.CapturedAt,
		Tags: nonNil(req.Tags), Evidence: req.Evidence, Visibility: visibility,
		Status: "active", HasEvidence: !req.Evidence.Empty(),
	}
	return out, nil
}

// ListBrags 最近记录（学生自己）。
func (s *Service) ListBrags(accountID string, limit int) ([]Brag, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.Query(`SELECT id,transcript_text,occurred_at,captured_at,student_tags_json,evidence_json,visibility,status
		FROM work_events WHERE account_id=? AND status='active' ORDER BY created_at DESC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Brag{}
	for rows.Next() {
		var b Brag
		var tags, ev string
		if err := rows.Scan(&b.ID, &b.Text, &b.OccurredAt, &b.CapturedAt, &tags, &ev, &b.Visibility, &b.Status); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(tags), &b.Tags)
		_ = json.Unmarshal([]byte(ev), &b.Evidence)
		b.Tags = nonNil(b.Tags)
		b.HasEvidence = !b.Evidence.Empty()
		out = append(out, b)
	}
	return out, rows.Err()
}

/* ---------- 活动教练（s34v2 mode=student_activity） ---------- */

// AdviceRequest 活动教练输入。
type AdviceRequest struct {
	Activity  string `json:"activity"`
	Type      string `json:"type"`
	Hours     int    `json:"hours"`
	Direction string `json:"direction"`
}

// Advice 活动教练输出（严格按 04 §4 contract）。
type Advice struct {
	Verdict          string   `json:"verdict"` // worth_it | maybe | skip
	Reason           string   `json:"reason"`
	EvidenceToCapture []string `json:"evidence_to_capture"`
	BulletDraft      string   `json:"bullet_draft"`
	Alternative      string   `json:"alternative"`
	Source           string   `json:"source"` // llm | rule
	Disclaimer       string   `json:"disclaimer"`
}

// ActivityAdvice 活动教练：有 LLM 走 s34v2，无 LLM 走规则（都可离线演示）。
func (s *Service) ActivityAdvice(ctx context.Context, accountID string, req AdviceRequest) (*Advice, error) {
	activity := strings.TrimSpace(req.Activity)
	if activity == "" {
		return nil, Err(CodeBadRequest, "activity 不能为空")
	}
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	direction := strings.TrimSpace(req.Direction)
	if direction == "" && p != nil {
		direction = p.TargetDirection
	}
	if direction == "" {
		direction = "探索中（未定方向）"
	}
	preset, known := PresetFor("")
	if p != nil {
		preset, known = PresetFor(p.Major)
	}
	if !known {
		preset = genericPreset
	}
	pd, hasDir := findPresetDirection(preset, direction)
	// 先扣额度（AI 教练次数），规则模式同样计数（产品口径：教练动作统一计次）
	if err := s.CheckQuota(accountID, FeatureAIActions); err != nil {
		return nil, err
	}
	if s.LLM != nil {
		vars := map[string]string{
			"activity": activity, "type": req.Type, "hours": fmt.Sprintf("%d", req.Hours),
			"direction": direction, "major": preset.Major, "mode": "student_activity",
		}
		var out struct {
			Verdict           string   `json:"verdict"`
			Reason            string   `json:"reason"`
			EvidenceToCapture []string `json:"evidence_to_capture"`
			BulletDraft       string   `json:"bullet_draft"`
			Alternative       string   `json:"alternative"`
		}
		// v9.15.2：活动教练主槽位 = S34V2（学生专用教练卡）；S34S 作为兼容回退。
		err = s.LLM.CompleteJSON(ctx, accountID, "S34V2", vars, &out)
		if err != nil || out.Verdict == "" {
			err = s.LLM.CompleteJSON(ctx, accountID, "S34S", vars, &out)
		}
		if err == nil && out.Verdict != "" {
			adv := &Advice{
				Verdict: out.Verdict, Reason: out.Reason,
				EvidenceToCapture: nonNil(out.EvidenceToCapture), BulletDraft: sanitizeBullet(out.BulletDraft, activity),
				Alternative: out.Alternative, Source: "llm",
				Disclaimer: "AI 建议，待核实；不承诺 offer。数字必须来自你自己。",
			}
			_, _ = s.Consume(accountID, FeatureAIActions)
			s.Track(accountID, s.schoolOf(accountID), "student_activity_advice", map[string]any{"verdict": adv.Verdict, "source": "llm"})
			return adv, nil
		}
	}
	adv := ruleAdvice(activity, req.Type, req.Hours, direction, pd, hasDir)
	if _, err := s.Consume(accountID, FeatureAIActions); err != nil {
		return nil, err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_activity_advice", map[string]any{"verdict": adv.Verdict, "source": "rule"})
	return adv, nil
}

// ruleAdvice 确定性规则（离线可用；结论保守、不承诺 offer）。
func ruleAdvice(activity, typ string, hours int, direction string, pd PresetDirection, hasDir bool) *Advice {
	text := strings.ToLower(activity + " " + typ)
	hits := 0
	for _, k := range pd.Keywords {
		if k != "" && strings.Contains(text, strings.ToLower(k)) {
			hits++
		}
	}
	adv := &Advice{Source: "rule", Disclaimer: "规则建议（未接 AI 时）；待核实，不承诺 offer。"}
	switch {
	case hours > 0 && hours > 20 && hits == 0:
		adv.Verdict = "skip"
		adv.Reason = fmt.Sprintf("%d 小时、和「%s」方向没有直接证据关系：同样的时间做一个能写进简历的项目更划算。", hours, direction)
		adv.Alternative = "换一个能产出 artifact 的项目/比赛；或把时间压到 ≤8 小时只做参与。"
	case hits >= 2:
		adv.Verdict = "worth_it"
		adv.Reason = fmt.Sprintf("和「%s」的证据链直接相关（命中：%s）。去，但必须带着「结束时拿到什么」去。", direction, pd.Title)
		adv.Alternative = ""
	default:
		adv.Verdict = "maybe"
		adv.Reason = fmt.Sprintf("和「%s」部分相关；值不值得取决于你能不能在结束时拿到可展示结果。", direction)
		adv.Alternative = "如果只是签到/听讲座，优先选能产出一个 artifact 的活动。"
	}
	adv.EvidenceToCapture = []string{"团队人数", "你的角色", "你负责的具体动作", "最终结果/排名", "可展示的产出（链接/截图）"}
	if len(pd.TypicalActivities) > 0 {
		adv.EvidenceToCapture = append(adv.EvidenceToCapture, "与方向相关的能力标签："+strings.Join(pd.TypicalActivities, " / "))
	}
	adv.BulletDraft = fmt.Sprintf("在「%s」中担任〔你的角色〕，与〔N〕人协作，负责〔具体动作〕，最终〔结果/排名〕。（待核实：数字与结果请替换成你的真实数据）", activity)
	if !hasDir {
		adv.Reason = "还没有主方向，先按「能产出什么」判断：没有 artifact 的活动优先级最低。"
	}
	return adv
}

// sanitizeBullet 禁止承诺式文案 + 强制「待核实」标记。
func sanitizeBullet(s, activity string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fmt.Sprintf("在「%s」中担任〔你的角色〕，完成〔动作〕，结果〔数字〕。（待核实）", activity)
	}
	for _, bad := range []string{"保证", "保offer", "包就业", "一定能拿"} {
		s = strings.ReplaceAll(s, bad, "可能")
	}
	if !strings.Contains(s, "待核实") {
		s += "（待核实：数字必须来自你自己）"
	}
	return s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
