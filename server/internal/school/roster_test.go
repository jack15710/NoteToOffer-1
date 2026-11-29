package school

import (
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

func rosterSvc(t *testing.T) (*Service, *store.Store) {
	st, err := store.Open(filepath.Join(t.TempDir(), "roster.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.DB.Exec(`INSERT INTO schools (id,name,domain,created_at)
		VALUES('sch1','Demo','demo.edu','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	for _, acc := range []string{"acc_claim"} {
		if _, err := st.DB.Exec(`INSERT INTO accounts (id,email,pass_hash,display_name,created_at,updated_at)
			VALUES(?,?, '', 'x','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`, acc, acc+"@demo.edu"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(`INSERT INTO student_profiles (account_id,school_id,major,degree,grad_term,grad_year,is_international,
			target_direction,consent_version,account_mode,onboarded_at,created_at,updated_at)
			VALUES(?,'','Information Systems','BS','Spring',2027,0,'','v1','student','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`, acc); err != nil {
			t.Fatal(err)
		}
	}
	return &Service{DB: st.DB}, st
}

func TestImportRosterAndClaim(t *testing.T) {
	svc, st := rosterSvc(t)
	csvBody := "email,major,grad_year,cohort\n" +
		"alice@demo.edu,Information Systems,2027,cohort_2027\n" +
		"bob@demo.edu,Data Science,2028,cohort_2028\n" +
		"bob@demo.edu,Data Science,2028,cohort_2028\n" + // 重复行
		"not-an-email,,,\n"
	res, err := svc.ImportRoster("sch1", csvBody)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Total != 4 || res.Imported != 2 || res.Duplicates != 1 || res.Skipped != 1 {
		t.Fatalf("导入统计错误: %+v", res)
	}
	rows, err := svc.ListInvites("sch1", 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("名单读取失败: %v %d", err, len(rows))
	}
	for _, r := range rows {
		if strings.Contains(r.Email, "@demo.edu") && !strings.Contains(r.Email, "***") {
			t.Fatalf("邮箱未打码: %s", r.Email)
		}
		if len(r.Code) != 8 {
			t.Fatalf("邀请码长度错误: %s", r.Code)
		}
	}
	// 认领
	out, err := svc.ClaimInvite("acc_claim", rows[0].Code)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if out["school_id"] != "sch1" {
		t.Fatalf("认领未绑定学校: %+v", out)
	}
	var schoolID, major string
	var lvl, grad int
	if err := st.DB.QueryRow(`SELECT school_id,major,grad_year,verification_level FROM student_profiles WHERE account_id='acc_claim'`).
		Scan(&schoolID, &major, &grad, &lvl); err != nil {
		t.Fatal(err)
	}
	if schoolID != "sch1" || lvl != 1 || grad == 0 {
		t.Fatalf("档案未更新: school=%s major=%s grad=%d lvl=%d", schoolID, major, grad, lvl)
	}
	// 二次认领必须失败（一人一码）
	if _, err := svc.ClaimInvite("acc_claim", rows[0].Code); err == nil {
		t.Fatal("重复认领应失败")
	}
}
