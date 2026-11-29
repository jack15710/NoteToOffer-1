package deepdig

import (
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

// v7.1 r25（IV-P0-02）：旧版本岗位/方向安全回填。
// 覆盖：① review_rewrite 可从 review_runs.target_role + 同名方向推导；
// ② variant 可从 variant_runs.master_history_id 的 master 岗位/方向推导；
// ③ 无任何确定性来源的 upload 版本保持留空（不猜）；④ 跨账号不受影响；⑤ 幂等。
func TestBackfillResumeHistoryMetaR25(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ts := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES
		('a1','a1@test.local',?,?),('a2','a2@test.local',?,?)`, ts, ts, ts, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_backend','a1','Backend Engineer','backend','active','manual',?),
		      ('dir_master','a1','Data Analyst','data','active','manual',?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	// 主版本（用于 variant 推导）。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
		VALUES('ver_master','a1','','review_rewrite','',1,'MASTER','h0','Data Analyst','dir_master',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// 旧 review_rewrite 版本：无 position/direction，但 review target_role + 同名方向可推导。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_review','a1','','review_rewrite','ver_master',0,'REVIEW','h1',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES('rv_old','a1','sn_none','h1','professional','Backend Engineer','done',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,status,new_history_id,created_at,completed_at)
		VALUES('rw_old','a1','rv_old','sub_old','done','ver_review',?,?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	// 旧 variant 版本：从 master 继承岗位/方向。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,variant_of,variant_mode,full_text,text_hash,created_at)
		VALUES('ver_variant','a1','','variant','vr_old',0,'vr_old','standard','VARIANT','h2',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO variant_runs(id,account_id,mode,master_history_id,jd_text,jd_hash,company_name,status,output_history_id,completed_at,created_at)
		VALUES('vr_old','a1','standard','ver_master','JD','jh','Acme','done','ver_variant',?,?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	// 无来源的 upload 版本：必须留空。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_upload','a1','','upload','',0,'UPLOAD','h3',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// 他人账号同构行：回填不得越权。
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_other','a2','','review_rewrite','',0,'OTHER','h4',?)`, ts); err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: st.DB}
	if n := svc.BackfillResumeHistoryMeta("a1"); n < 2 {
		t.Fatalf("回填行数 = %d，期望至少 2（review + variant）", n)
	}
	type row struct{ pos, dir string }
	get := func(id string) row {
		var r row
		_ = st.DB.QueryRow(`SELECT COALESCE(position,''), COALESCE(direction_id,'') FROM resume_history WHERE id=?`, id).Scan(&r.pos, &r.dir)
		return r
	}
	if r := get("ver_review"); r.pos != "Backend Engineer" || r.dir != "dir_backend" {
		t.Fatalf("review_rewrite 回填 = %+v，期望 Backend Engineer/dir_backend", r)
	}
	if r := get("ver_variant"); r.pos != "Data Analyst" || r.dir != "dir_master" {
		t.Fatalf("variant 回填 = %+v，期望 master 的 Data Analyst/dir_master", r)
	}
	if r := get("ver_upload"); r.pos != "" || r.dir != "" {
		t.Fatalf("无来源 upload 版本不应被猜写：%+v", r)
	}
	if r := get("ver_other"); r.pos != "" || r.dir != "" {
		t.Fatalf("跨账号行被回填：%+v", r)
	}
	// 幂等：第二次不再有可补行。
	if n := svc.BackfillResumeHistoryMeta("a1"); n != 0 {
		t.Fatalf("第二次回填行数 = %d，期望 0（幂等）", n)
	}
}
