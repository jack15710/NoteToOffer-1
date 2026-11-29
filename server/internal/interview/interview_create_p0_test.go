package interview

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/qbank"
	"pivotpath/server/internal/store"
	"pivotpath/server/internal/tts"
)

// v7.1 r25（IV-P0-02 / IV-P1-05 / IV-P1-07）：面试 Create 的四类 4xx + 参数落库。
func createP0Svc(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "iv.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	bank := qbank.New(st.DB)
	if n, err := bank.ImportSeeds("../../config/qbank_seeds"); err != nil || n == 0 {
		t.Fatalf("导入题库种子失败: n=%d err=%v", n, err)
	}
	svc := New(st.DB, cfg, nil, bank, tts.New(st.DB, cfg), nil, t.TempDir())
	// r90：本文件各用例按「免费终身 1 场」的旧口径断言扣费机制——显式钉住配额键（默认已改 50）。
	now0 := time.Now().UTC().Format(time.RFC3339)
	for _, k := range []string{"quota.free.interview_full_total", "quota.free.interview_quick_total"} {
		if _, err := st.DB.Exec(`INSERT INTO config_items(key, value_json, updated_at) VALUES(?, '1', ?)
			ON CONFLICT(key) DO UPDATE SET value_json='1', updated_at=excluded.updated_at`, k, now0); err != nil {
			t.Fatalf("钉住 %s: %v", k, err)
		}
	}
	ts := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES
		('a1','a1@test.local',?,?),('a2','a2@test.local',?,?)`, ts, ts, ts, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_backend','a1','Backend Engineer','backend','active','manual',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// A 账号已绑定岗位/方向的版本。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
		VALUES('ver_a','a1','','upload','',1,'A 的简历正文','ha','Backend Engineer','dir_backend',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// B 账号版本（A 不得读取）。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
		VALUES('ver_b','a2','','upload','',1,'B 的机密简历正文','hb','Backend Engineer','',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// A 账号未绑定岗位/方向的版本。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_unbound','a1','','upload','',0,'未绑定岗位的简历','hu',?)`, ts); err != nil {
		t.Fatal(err)
	}
	return svc, st.DB
}

func ivCode(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatalf("期望 4xx 业务错误，实际成功")
	}
	code, _, ok := AsErr(err)
	if !ok {
		t.Fatalf("错误不是业务错误: %v", err)
	}
	return code
}

func TestCreateWritesResumeHistoryIDAndDirection(t *testing.T) {
	svc, db := createP0Svc(t)
	box, err := svc.Create("a1", "free", CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_a", ResumeVersionID: "ver_a", Position: "客户端乱填岗位",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid, _ := box["session"].(map[string]any)["id"].(string)
	if sid == "" {
		t.Fatalf("Create 未返回 session.id: %+v", box)
	}
	var histID, dirID, position, full string
	if err := db.QueryRow(`SELECT resume_history_id, direction_id, position, resume_text FROM interview_sessions WHERE id=?`, sid).
		Scan(&histID, &dirID, &position, &full); err != nil {
		t.Fatal(err)
	}
	if histID != "ver_a" {
		t.Fatalf("resume_history_id = %q，期望 ver_a（IV-P1-05）", histID)
	}
	if dirID != "dir_backend" {
		t.Fatalf("direction_id = %q，期望 dir_backend", dirID)
	}
	if position != "Backend Engineer" {
		t.Fatalf("position = %q，期望简历岗位快照（服务端覆盖客户端传值）", position)
	}
	if strings.Contains(full, "机密") {
		t.Fatalf("读取到了他人简历正文")
	}
	// IV-P1-05：历史按版本过滤可用。
	got, err := svc.List("a1", "ver_a", "")
	if err != nil || len(got) != 1 {
		t.Fatalf("history_id 过滤 = %d 条 err=%v，期望 1", len(got), err)
	}
	if other, _ := svc.List("a1", "ver_unbound", ""); len(other) != 0 {
		t.Fatalf("其他版本过滤不应命中，实际 %d 条", len(other))
	}
}

func TestCreateRejectsUnboundResume(t *testing.T) {
	svc, _ := createP0Svc(t)
	_, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_unbound"})
	if code := ivCode(t, err); code != "BAD_REQUEST" {
		t.Fatalf("code = %s，期望 BAD_REQUEST", code)
	}
	if !strings.Contains(err.Error(), "绑定岗位/方向") {
		t.Fatalf("4xx 文案未提示绑定入口: %v", err)
	}
}

func TestCreateRejectsCrossAccountResume(t *testing.T) {
	svc, db := createP0Svc(t)
	_, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_b"})
	if code := ivCode(t, err); code != "BAD_REQUEST" {
		t.Fatalf("code = %s，期望 BAD_REQUEST", code)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM interview_sessions WHERE account_id='a1'`).Scan(&n)
	if n != 0 {
		t.Fatalf("跨账号失败请求仍建场 %d 条", n)
	}
	var text string
	_ = db.QueryRow(`SELECT COALESCE(MAX(resume_text),'') FROM interview_sessions WHERE account_id='a1'`).Scan(&text)
	if strings.Contains(text, "机密") {
		t.Fatalf("跨账号读取到了他人简历")
	}
}

func TestCreateMissingResumeAndQuickPosition4xx(t *testing.T) {
	svc, _ := createP0Svc(t)
	// 完整面试必选简历。
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard"}); ivCode(t, err) != "BAD_REQUEST" {
		t.Fatalf("无简历未 400: %v", err)
	}
	// 快面无简历豁免，但岗位必填。
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "quick", Type: "mini"}); ivCode(t, err) != "BAD_REQUEST" {
		t.Fatalf("快面无岗位未 400: %v", err)
	}
}
