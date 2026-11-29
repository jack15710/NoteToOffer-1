package school

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

func testService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "school.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st.DB), st
}

func seedTwoSchools(t *testing.T, st *store.Store) {
	t.Helper()
	now := "2026-01-01T00:00:00Z"
	for _, s := range []struct{ id, name, domain string }{
		{"school_a", "Alpha University", "alpha.edu"},
		{"school_b", "Beta College", "beta.edu"},
	} {
		if _, err := st.DB.Exec(`INSERT INTO schools (id,name,domain,settings_json,created_at) VALUES(?,?,?,'{}',?)`,
			s.id, s.name, s.domain, now); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(`INSERT INTO school_admins (id,school_id,email,token_hash,role,created_at)
			VALUES(?,?,?,?,?,?)`, "sa_"+s.id, s.id, "admin@"+s.domain, hash("tok-"+s.id), "admin", now); err != nil {
			t.Fatal(err)
		}
	}
}

// hash 与 school.Authenticate 同口径：sha256 hex。
func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestTenantIsolation(t *testing.T) {
	svc, st := testService(t)
	seedTwoSchools(t, st)

	adA, err := svc.Authenticate("tok-school_a")
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if adA.SchoolID != "school_a" {
		t.Fatalf("admin 学校错误: %s", adA.SchoolID)
	}
	if err := EnsureTenant(adA, "school_b"); err == nil {
		t.Fatal("跨租户访问必须被拒绝")
	} else if code, _, ok := AsErr(err); !ok || code != "TENANT_DENIED" {
		t.Fatalf("错误码应为 TENANT_DENIED: %v", err)
	}
	if err := EnsureTenant(adA, "school_a"); err != nil {
		t.Fatalf("本校访问应允许: %v", err)
	}
	if _, err := svc.Authenticate("bogus"); err == nil {
		t.Fatal("无效 token 必须拒绝")
	}
}

func seedStudent(t *testing.T, st *store.Store, schoolID, accID, major string, bragText string) {
	t.Helper()
	now := "2026-11-01T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO accounts (id,email,pass_hash,display_name,created_at,updated_at)
		VALUES(?,?, '', 'x', ?, ?)`, accID, accID+"@x.edu", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO student_profiles
		(account_id,school_id,major,degree,grad_term,grad_year,target_direction,visibility,account_mode,onboarded_at,created_at,updated_at)
		VALUES(?,?,?,'BS','Spring',2027,'Data Analytics','cohort_aggregate','student',?,?,?)`,
		accID, schoolID, major, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO school_memberships (id,account_id,school_id,role,status,created_at)
		VALUES(?,?,?,'student','active',?)`, "m_"+accID, accID, schoolID, now); err != nil {
		t.Fatal(err)
	}
	if bragText != "" {
		if _, err := st.DB.Exec(`INSERT INTO work_events (id,account_id,occurred_at,captured_at,transcript_text,
			organized_json,tags,evidence_ptr,sensitive_level,dedup_hash,status,origin,origin_ref,created_at)
			VALUES(?,?,?,?,'','','[]','','normal',?,'active','capture','',?)`,
			"we_"+accID, accID, now[:10], now, "dh"+accID, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.DB.Exec(`UPDATE student_profiles SET verification_level=1, verified_email=? WHERE account_id=?`,
		accID+"@x.edu", accID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO student_events (id,account_id,school_id,name,props_json,occurred_at)
		VALUES(?,?,?,'student_onboarded','{}',?)`, "ev_"+accID, accID, schoolID, now); err != nil {
		t.Fatal(err)
	}
}

// TestConsoleNeverReturnsPrivateText Console 任何出口都不能出现学生 brag 原文/简历全文。
func TestConsoleNeverReturnsPrivateText(t *testing.T) {
	svc, st := testService(t)
	seedTwoSchools(t, st)
	secret := "绝密随记：某公司内部数据 12345"
	seedStudent(t, st, "school_a", "acc_p1", "Information Systems", secret)
	seedStudent(t, st, "school_a", "acc_p2", "Computer Science", "普通记录")
	// 简历全文也不得外泄
	if _, err := st.DB.Exec(`INSERT INTO resume_history (id,account_id,dig_id,source,parent_id,full_text,text_hash,created_at)
		VALUES('rh1','acc_p1','','student_manual','',?,'h1','2026-11-01T00:00:00Z')`, "简历全文：机密项目细节"); err != nil {
		t.Fatal(err)
	}

	rows, err := svc.Students("school_a", "", "")
	if err != nil {
		t.Fatalf("students: %v", err)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "绝密") || strings.Contains(string(b), "机密") {
		t.Fatalf("学生列表泄漏私文: %s", string(b))
	}
	for _, k := range []string{"@x.edu", "email", "name", "transcript"} {
		if strings.Contains(string(b), k) {
			t.Fatalf("学生列表出现 PII 字段 %q: %s", k, string(b))
		}
	}
	ov, err := svc.Overview("school_a", "")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	ob, _ := json.Marshal(ov)
	if strings.Contains(string(ob), "绝密") || strings.Contains(string(ob), "机密") {
		t.Fatal("总览泄漏私文")
	}
	csv, err := svc.CSV("school_a")
	if err != nil {
		t.Fatalf("csv: %v", err)
	}
	if strings.Contains(string(csv), "绝密") || strings.Contains(string(csv), "@x.edu") {
		t.Fatal("CSV 泄漏私文/PII")
	}
}

func TestOverviewAggregates(t *testing.T) {
	svc, st := testService(t)
	seedTwoSchools(t, st)
	seedStudent(t, st, "school_a", "acc1", "Information Systems", "记录一")
	seedStudent(t, st, "school_a", "acc2", "Information Systems", "记录二")
	seedStudent(t, st, "school_b", "acc3", "Finance", "B 校记录")

	ov, err := svc.Overview("school_a", "")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if ov.Invited != 2 || ov.Activated != 2 {
		t.Fatalf("租户聚合错误: invited=%d activated=%d", ov.Invited, ov.Activated)
	}
	if ov.BragTotal != 2 {
		t.Fatalf("B 校 brag 不应计入: %d", ov.BragTotal)
	}
	if ov.DirectionRate <= 0 {
		t.Fatal("方向确定率应 >0")
	}
	if len(ov.ByMajor) != 1 || ov.ByMajor[0].Major != "Information Systems" {
		t.Fatalf("按专业聚合错误: %+v", ov.ByMajor)
	}
	if ov.ByMajor[0].Activated != 2 {
		t.Fatalf("专业激活数错误: %+v", ov.ByMajor[0])
	}
	// 低样本专业不应影响其他专业（模板层按 Activated<10 隐藏百分比）
	if ov.ByMajor[0].Activated >= 10 {
		t.Fatal("测试数据应 <10，用于验证模板样本规则")
	}
}

func TestContentCRUDAndAudit(t *testing.T) {
	svc, st := testService(t)
	seedTwoSchools(t, st)
	a, err := svc.CreateActivity("school_a", Activity{Title: "Spring Career Fair", Type: "career_fair",
		Deadline: "2027-03-01", EvidencePrompts: []string{"投了几家"}}, "admin@alpha.edu")
	if err != nil {
		t.Fatalf("create activity: %v", err)
	}
	if a.Status != "draft" {
		t.Fatalf("默认应为 draft: %s", a.Status)
	}
	acts, _ := svc.Activities("school_a")
	if len(acts) != 1 {
		t.Fatalf("活动未落库: %d", len(acts))
	}
	actsB, _ := svc.Activities("school_b")
	if len(actsB) != 0 {
		t.Fatal("租户隔离失败：B 校看到 A 校活动")
	}
	p, err := svc.CreatePath("school_a", SchoolPath{Major: "Information Systems", Direction: "Data Analytics",
		SampleSize: 12, Milestones: []any{map[string]any{"year": 2, "action": "比赛"}}}, "admin@alpha.edu")
	if err != nil {
		t.Fatalf("create path: %v", err)
	}
	if p.SampleSize != 12 {
		t.Fatalf("路径样本数错误: %d", p.SampleSize)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM config_audit WHERE action LIKE 'school_%'`).Scan(&n)
	if n < 2 {
		t.Fatalf("内容变更必须写审计: %d", n)
	}
}

func TestAnonIDStableAndNonReversible(t *testing.T) {
	a := anonID("acc_p1")
	b := anonID("acc_p1")
	c := anonID("acc_p2")
	if a != b {
		t.Fatal("anon id 必须稳定")
	}
	if a == c {
		t.Fatal("不同学生 anon id 不能相同")
	}
	if strings.Contains(a, "acc_p1") {
		t.Fatal("anon id 不应包含原始 id")
	}
}
