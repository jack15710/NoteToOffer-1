// report_v50.go — v5.0 W5（FR-50-45/46/47 / P50-16）：
// 终评（S38 高质量一次）+ 面试报告落库 + 报告读取（免费完整可看——看免费导出付费）+
// 会话完成收束（r26：名额在 Create 开始即扣，Finish 不再扣减；中途放弃/失败不退）。
package interview

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
)

// FinishSessionV50 会话完成钩子：status running→done 翻转 + 动态流。
// r26：面试权益已在 Create「开始即扣」（含免费额度），完成时不再扣减——
// MarkInterviewDone 的重复扣路径彻底绕开；中途放弃/失败不退款（不补回）。
// 在报告生成（state='reported'）路径调用；sprint 座位仍在建场时扣。
func (s *Service) FinishSessionV50(sid, accountID string) {
	var typ string
	_ = s.DB.QueryRow(`SELECT type FROM interview_sessions WHERE id=? AND account_id=?`, sid, accountID).Scan(&typ)
	if typ == "sprint" {
		return // 冲刺座位在建场时扣——不占完整/快面额度
	}
	res, err := s.DB.Exec(`UPDATE interview_sessions SET status='done', updated_at=?
		WHERE id=? AND account_id=? AND status='running'`,
		time.Now().UTC().Format(time.RFC3339), sid, accountID)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		actID := "act_" + sid
		if len(sid) > 3 {
			actID = "act_" + sid[3:]
		}
		_, _ = s.DB.Exec(`INSERT INTO user_actions(id,account_id,kind,summary,occurred_at) VALUES(?,?,?,?,?)`,
			actID, accountID, "interview", "模拟面试一场", time.Now().UTC().Format(time.RFC3339))
	}
}

// InterviewReportV50 GET /api/interview/report/{iid}：报告全文（免费可看）；
// 首次读取且未落库 → S38 终评一次（高质量）+ 落 interview_reports（新列——迁移 #29）。
func (s *Service) InterviewReportV50(accountID, iid string) (map[string]any, error) {
	// 所有权 + 主面试官（r26：报告只署名本场单席）+ r28 评审资产回链
	var acc, seat, historyID string
	if e := s.DB.QueryRow(`SELECT account_id, COALESCE(seat,''), COALESCE(resume_history_id,'') FROM interview_sessions WHERE id=?`, iid).Scan(&acc, &seat, &historyID); e != nil || acc != accountID {
		return nil, err("NOT_FOUND", "面试报告不存在")
	}

	// 已落库直接回（rounds_json/diagnosis_json 结构化列）
	var total float64
	var summary, roundsJSON, diagJSON string
	e := s.DB.QueryRow(`SELECT COALESCE(total_score,0), COALESCE(summary,''), COALESCE(rounds_json,''), COALESCE(diagnosis_json,'')
		FROM interview_reports WHERE session_id=?`, iid).Scan(&total, &summary, &roundsJSON, &diagJSON)
	if e != nil || roundsJSON == "" {
		// 终评一次（高质量模型；免费用户同样可看——转化主战场）
		var resumeText, position string
		_ = s.DB.QueryRow(`SELECT COALESCE(resume_text,''), COALESCE(position,'') FROM interview_sessions WHERE id=?`, iid).Scan(&resumeText, &position)
		transcript := s.transcriptOf(iid)
		var out struct {
			Score         float64 `json:"score"`
			Verdict       string  `json:"verdict"`
			QuestionNotes []any   `json:"question_notes"`
			Diagnosis     []any   `json:"diagnosis"`
		}
		seatName, seatCharter := seatMeta(seat)
		// v9.14：S38 也要归因到本场（P0-1 数据流：每场成本核算不漏终评）
		ctx38 := llm.WithBiz(context.Background(), llm.Biz{Type: "interview", ID: iid})
		if e2 := s.LLM.CompleteJSON(ctx38, accountID, "S38", map[string]string{
			"transcript": transcript, "resume_text": resumeText, "position": position,
			"intent": position, "seat": seat, "seat_name": seatName, "seat_charter": seatCharter,
			"tier": "mid", "session_type": "standard",
		}, &out); e2 != nil {
			return nil, err("INTERNAL", "终评生成失败——稍后重试")
		}
		total = out.Score
		summary = out.Verdict
		rj, _ := json.Marshal(out.QuestionNotes)
		dj, _ := json.Marshal(out.Diagnosis)
		roundsJSON, diagJSON = string(rj), string(dj)
		now := time.Now().UTC().Format(time.RFC3339)
		// 既有 interview_reports 表（session_id PK）——ALTER 新列承载结构化终评；report_json 兼容旧读者
		_, _ = s.DB.Exec(`INSERT INTO interview_reports(session_id,account_id,report_json,interview_id,total_score,summary,rounds_json,diagnosis_json,created_at)
			VALUES(?,?,?,?,?,?,?,?,?)
			ON CONFLICT(session_id) DO UPDATE SET interview_id=excluded.interview_id, total_score=excluded.total_score,
			summary=excluded.summary, rounds_json=excluded.rounds_json, diagnosis_json=excluded.diagnosis_json`,
			iid, accountID, "", iid, total, summary, roundsJSON, diagJSON, now)
	}
	assetID, findingsN := s.reviewAssetMeta(accountID, historyID)
	out := map[string]any{
		"interview_id": iid, "total_score": total, "summary": summary,
		"export":           s.exportAllowed(accountID), // entitlement 决定（看免费导出付费——FR-50-81）
		"seat":             seat,
		"seat_name":        MainInterviewer(seat),
		"main_interviewer": MainInterviewer(seat),
		"review_asset_id":  assetID, "review_findings_count": findingsN,
	}
	var rounds, diag any
	_ = json.Unmarshal([]byte(roundsJSON), &rounds)
	_ = json.Unmarshal([]byte(diagJSON), &diag)
	out["rounds"] = rounds
	out["diagnosis"] = diag
	return out, nil
}

// transcriptOf 全程问答转写（interview_turns：question/answer 交替序）。
func (s *Service) transcriptOf(sid string) string {
	rows, e := s.DB.Query(`SELECT question, answer FROM interview_turns WHERE session_id=? AND answer != '' ORDER BY rowid`, sid)
	if e != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var q, a string
		if rows.Scan(&q, &a) == nil {
			b.WriteString("问：" + q + "\n答：" + a + "\n\n")
		}
	}
	if b.Len() > 24000 {
		b = strings.Builder{}
		b.WriteString(truncateStr(s.transcriptOfFull(sid), 24000))
	}
	return b.String()
}

func (s *Service) transcriptOfFull(sid string) string { return s.transcriptOf(sid) } // 预留分页口径

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// exportAllowed 导出墙（统一权益——commerce.CanExport 单源；此处在 interview 域内联判 tier）
func (s *Service) exportAllowed(accountID string) bool {
	var n int
	now := time.Now().UTC().Format(time.RFC3339)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements
		WHERE account_id=? AND active=1 AND (sku LIKE 'pro%' OR sku='basic') AND (expires_at IS NULL OR expires_at >= ?)`,
		accountID, now).Scan(&n)
	return n > 0
}

// QuotaV50 名额横幅数据（r26：SKU 配置优先；无 SKU 才回退免费 1 full + 1 quick）。
// 同时保留 r25 的 quick_left/full_left/paid 旧字段，iOS 老版本仍可解码。
func (s *Service) QuotaV50(accountID string) (map[string]any, error) {
	ent := s.entitlements().ResolveInterview(accountID)
	fullUsed, quickUsed := ent.Full.Limit-ent.Full.Remaining, ent.Quick.Limit-ent.Quick.Remaining
	if fullUsed < 0 {
		fullUsed = 0
	}
	if quickUsed < 0 {
		quickUsed = 0
	}
	paid := ent.Source == entitlements.InterviewSourceSKU || s.exportAllowed(accountID)
	return map[string]any{
		"tier": ent.Tier, "source": ent.Source, "sku": ent.SKU,
		"paid":       paid,
		"quick_used": quickUsed, "full_used": fullUsed,
		"quick_left": ent.Quick.Remaining, "full_left": ent.Full.Remaining,
		"quick_limit": ent.Quick.Limit, "full_limit": ent.Full.Limit,
		"pack_left":   ent.PackLeft,
		"pack_size":   s.entitlements().PackSize(),
		"entitlement": ent, "quota": ent,
		"payments_enabled": s.entitlements().PaymentsEnabled(),
	}, nil
}
