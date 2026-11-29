package deepdig

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"pivotpath/server/internal/store"
)

// v9.5.5：S11 v3 seats → 圆桌意见/事件 的落库契约测试（S30 退役后的唯一路径）。
func TestPersistS11SeatsContract(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "seats.db"))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { st.Close() })
	svc := New(st.DB, nil, nil)
	digID := "dig_seats_1"
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO accounts (id,email,pass_hash,display_name,created_at,updated_at)
		VALUES('acc1','a@x.edu','','a','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil { t.Fatal(err) }
	if _, err := st.DB.Exec(`INSERT INTO deep_digs (id,account_id,mode,state,resume_text,resume_hash,created_at,updated_at)
		VALUES(?,?,'resume_only','reported','r','h','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`, digID, "acc1"); err != nil { t.Fatal(err) }
	var f1 Fire1
	seats := []struct{ seat string; verdict string; points [][2]string }{
		{"HR 席", "影响力偏弱", [][2]string{{"pro", "项目有量化结果"}, {"weakness", "缺少协作证据"}}},
		{"业务席", "方向匹配", [][2]string{{"pro", "与目标岗位同域"}, {"weakness", "缺行业术语"}}},
		{"技术席", "证据不足", [][2]string{{"pro", "技术栈覆盖"}, {"weakness", "无规模数据"}}},
		{"同行席", "可读性好", [][2]string{{"pro", "结构清晰"}, {"weakness", "动词重复"}}},
		{"潜力席", "有成长线", [][2]string{{"pro", "两年递进"}, {"weakness", "缺反馈闭环"}}},
	}
	for _, s := range seats {
		seat := struct {
			Seat     string `json:"seat"`
			Verdict  string `json:"verdict"`
			TierNote string `json:"tier_note"`
			Points   []struct {
				Kind              string `json:"kind"`
				Text              string `json:"text"`
				Anchor            string `json:"anchor"`
				ContradictionType string `json:"contradiction_type"`
			} `json:"points"`
		}{Seat: s.seat, Verdict: s.verdict}
		for _, p := range s.points {
			seat.Points = append(seat.Points, struct {
				Kind              string `json:"kind"`
				Text              string `json:"text"`
				Anchor            string `json:"anchor"`
				ContradictionType string `json:"contradiction_type"`
			}{Kind: p[0], Text: p[1], Anchor: "简历第 2 行"})
		}
		f1.Seats = append(f1.Seats, seat)
	}
	f1.VerdictLine.Level = "B"
	f1.VerdictLine.Reason = "证据够用，但协作与规模需要补"
	f1.MergedQuestions = append(f1.MergedQuestions, struct {
		Question    string   `json:"question"`
		Roles       []string `json:"roles"`
		Anchor      string   `json:"anchor"`
		Priority    string   `json:"priority"`
		StandardRef string   `json:"standard_ref"`
	}{Question: "这个项目的团队规模？", Roles: []string{"HR 席", "业务席"}, Priority: "high"})

	if err := svc.persistS11Seats(digID, "acc1", &f1); err != nil {
		t.Fatalf("persist: %v", err)
	}
	var ops, pros, cons, events, verdicts int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM roundtable_opinions WHERE dig_id=?`, digID).Scan(&ops)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM roundtable_opinions WHERE dig_id=? AND type='pro'`, digID).Scan(&pros)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM roundtable_opinions WHERE dig_id=? AND type='con'`, digID).Scan(&cons)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM roundtable_events WHERE dig_id=?`, digID).Scan(&events)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM roundtable_events WHERE dig_id=? AND kind='verdict'`, digID).Scan(&verdicts)
	if ops != 10 || pros != 5 || cons != 5 { t.Fatalf("意见应 10（pro/con 各5），实际 ops=%d pro=%d con=%d", ops, pros, cons) }
	if events != 11 || verdicts != 1 { t.Fatalf("事件应 11（10 reveal + 1 verdict），实际 %d/%d", events, verdicts) }
	roles := map[string]bool{}
	rows, _ := st.DB.Query(`SELECT DISTINCT role FROM roundtable_opinions WHERE dig_id=?`, digID)
	for rows.Next() { var r string; _ = rows.Scan(&r); roles[r] = true }
	rows.Close()
	if len(roles) != 5 { t.Fatalf("应有 5 个座位，实际 %d: %v", len(roles), roles) }
	var s30 string
	_ = st.DB.QueryRow(`SELECT s30_json FROM deep_digs WHERE id=?`, digID).Scan(&s30)
	if s30 != `{"seats":true}` { t.Fatalf("s30_json 应标记 seats，实际 %q", s30) }
	// verdict 事件 payload 含 headline/closing
	var payload string
	_ = st.DB.QueryRow(`SELECT payload_json FROM roundtable_events WHERE dig_id=? AND kind='verdict'`, digID).Scan(&payload)
	var vp map[string]any
	if err := json.Unmarshal([]byte(payload), &vp); err != nil { t.Fatalf("verdict payload 非法: %v", err) }
	if vp["headline"] == "" || vp["kind"] != "verdict" { t.Fatalf("verdict payload 缺字段: %v", vp) }
	// 幂等：重复落库不重复
	if err := svc.persistS11Seats(digID, "acc1", &f1); err != nil { t.Fatal(err) }
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM roundtable_opinions WHERE dig_id=?`, digID).Scan(&ops)
	if ops != 10 { t.Fatalf("重复落库应保持 10 条，实际 %d", ops) }
}
