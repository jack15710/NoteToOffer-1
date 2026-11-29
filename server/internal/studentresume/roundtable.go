package studentresume

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"pivotpath/server/internal/jsonout"
)

// minRoundtableSeats 非严格解析（修复/宽容）时至少要求的席位数。
// 圆桌输出直接展示给用户；panel/opinions 被截断时不能当成功（旧实现严格 JSON 失败会 fail）。
const minRoundtableSeats = 2

// Roundtable 学生圆桌：独立槽位/额度/记录；不写普通表，不读普通 P1/P2。
func (s *Service) Roundtable(accountID, reviewID string) (map[string]any, error) {
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	r, err := s.GetReview(accountID, reviewID)
	if err != nil {
		return nil, err
	}
	if r.Status != "done" {
		return nil, errf("CONFLICT", "学生评审未完成")
	}
	if err := s.consume(accountID, "student_roundtable", ""); err != nil {
		return nil, err
	}
	id := newID("srt_")
	_, _ = s.DB.Exec(`INSERT INTO student_roundtable_runs(id,account_id,review_id,status,quota_counted,created_at)
		VALUES(?,?,?,'running',1,?)`, id, accountID, reviewID, nowISO())
	fail := func(msg string) (map[string]any, error) {
		_, _ = s.DB.Exec(`UPDATE student_roundtable_runs SET status='failed',error=?,completed_at=? WHERE id=?`, msg, nowISO(), id)
		s.refund(accountID, "student_roundtable")
		return nil, errf("INTERNAL", msg)
	}
	sn, err := s.GetSnapshot(accountID, r.SnapshotID)
	if err != nil {
		return fail("snapshot unavailable")
	}
	var p1 map[string]any
	_ = json.Unmarshal([]byte(r.P1Output), &p1)
	body, ver := ActiveBody(s.DB, "ROUNDTABLE_STUDENT")
	ctxPayload := map[string]any{
		"units": sn.Units, "target_role": r.TargetRole, "company": r.CompanyName,
		"panel": p1["panel"], "findings": p1["consolidated_findings"], "operations": p1["revision_operations"],
		"scorecard": p1["scorecard"], "language": studentLangOr(r.ReportLanguage),
	}
	prompt := body + "\n\nSTUDENT_REVIEW_CONTEXT (JSON):\n" + jsonText(ctxPayload)
	// 流式纪律（用户拍板）：学生圆桌不设总超时，只按 LLM 层断流 60s 判定。
	ctx := context.Background()
	resp, err := s.LLM.CompleteText(ctx, accountID, "ROUNDTABLE_STUDENT", "", prompt, 8000, 0.2)
	if err != nil {
		return fail("llm: " + err.Error())
	}
	// r61：统一解析梯子（能修就不重发）。
	raw, jrep, jerr := jsonout.Parse(resp.Text, nil)
	if jerr != nil {
		return fail("roundtable JSON invalid: " + jerr.Error())
	}
	if jrep.Repaired {
		log.Printf("[studentresume] roundtable json repaired level=%s note=%s", jrep.Level, jrep.Note)
	}
	panel := asSliceAny(raw["panel"])
	if len(panel) == 0 {
		// 真实 DeepSeek 圆桌按标准圆桌 schema 输出 seats；归一为 panel，保持接口稳定。
		panel = asSliceAny(raw["seats"])
	}
	opinions := []any{}
	if arr, ok := raw["opinions"].([]any); ok {
		opinions = arr
	} else {
		for _, p := range panel {
			if m, ok := p.(map[string]any); ok {
				if v, ok := m["view"].(string); ok && strings.TrimSpace(v) != "" {
					opinions = append(opinions, v)
				}
			}
		}
	}
	// r63c（审查 P2-16）：走修复梯子后，非 strict 的解析必须仍满足圆桌形状——
	// 至少 minRoundtableSeats 席、opinions 非空；否则 fail 让用户重试（旧行为：严格解析失败即 fail）。
	if jrep.Level != jsonout.LevelStrict {
		if len(panel) < minRoundtableSeats {
			return fail(fmt.Sprintf("roundtable JSON incomplete: panel/seats=%d (<%d) level=%s", len(panel), minRoundtableSeats, jrep.Level))
		}
		if len(opinions) == 0 {
			return fail(fmt.Sprintf("roundtable JSON incomplete: opinions empty level=%s", jrep.Level))
		}
	}
	findings := asSliceAny(raw["findings"])
	if len(findings) == 0 {
		// 圆桌模型未单列 findings 时，沿用本次 P1 的已验证 findings（结构化、来源可见）。
		findings = asSliceAny(p1["consolidated_findings"])
	}
	risks := asSliceAny(raw["risks"])
	out := map[string]any{
		"roundtable_id": id, "review_id": reviewID, "status": "done", "prompt_version": ver,
		"report_language": studentLangOr(r.ReportLanguage), "resume_language": studentLangOr(r.ResumeLanguage),
		"panel": panel, "opinions": opinions, "findings": findings, "risks": risks,
		"tokens_in": resp.TokensIn, "tokens_out": resp.TokensOut, "cost_usd": resp.CostUSD, "latency_ms": resp.LatencyMs,
	}
	if _, err := s.DB.Exec(`UPDATE student_roundtable_runs SET status='done',output_json=?,prompt_version=?,completed_at=? WHERE id=?`,
		jsonText(out), ver, nowISO(), id); err != nil {
		return fail("persist failed: " + err.Error())
	}
	return out, nil
}

func asSliceAny(v any) []any {
	if a, ok := v.([]any); ok && a != nil {
		return a
	}
	return []any{}
}

// LatestRoundtable 返回该 review 最近一次成功圆桌；只读、不扣额度。
// 失败 run 不会覆盖/遮蔽上一次成功；没有任何成功记录时返回 NOT_FOUND（契约见 R39 文档）。
func (s *Service) LatestRoundtable(accountID, reviewID string) (map[string]any, error) {
	if _, err := s.GetReview(accountID, reviewID); err != nil {
		return nil, err
	}
	var id, output, pv, created string
	err := s.DB.QueryRow(`SELECT id,output_json,prompt_version,created_at FROM student_roundtable_runs
		WHERE account_id=? AND review_id=? AND status='done'
		ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, reviewID).Scan(&id, &output, &pv, &created)
	if err != nil {
		return nil, errf("NOT_FOUND", "该 review 还没有成功的圆桌结果")
	}
	var out map[string]any
	if json.Unmarshal([]byte(output), &out) != nil {
		return nil, errf("INTERNAL", "圆桌结果不可读")
	}
	if out == nil {
		out = map[string]any{}
	}
	out["roundtable_id"] = id
	out["status"] = "done"
	out["prompt_version"] = pv
	out["review_id"] = reviewID
	out["created_at"] = created
	if _, ok := out["panel"]; !ok {
		out["panel"] = []any{}
	}
	if _, ok := out["opinions"]; !ok {
		out["opinions"] = []any{}
	}
	if _, ok := out["findings"]; !ok {
		out["findings"] = []any{}
	}
	if _, ok := out["risks"]; !ok {
		out["risks"] = []any{}
	}
	if _, ok := out["report_language"]; !ok {
		out["report_language"] = "en"
	}
	if _, ok := out["resume_language"]; !ok {
		out["resume_language"] = "en"
	}
	return out, nil
}
