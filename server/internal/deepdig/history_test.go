package deepdig

import (
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

// TestResumeHistoryVersionLine r13：history API 必须下发版本线字段，并且只标一个当前版本。
func TestResumeHistoryVersionLine(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES
		('a1','a1@test.local',?,?),('a2','a2@test.local',?,?)`, ts, ts, ts, ts); err != nil {
		t.Fatal(err)
	}
	tm := func(min int) string {
		return time.Date(2026, 11, 16, 10, min, 0, 0, time.UTC).Format(time.RFC3339)
	}
	// a1：旧多 master（最坏数据）+ 变体 + 旧 resume_1；a2：只有旧 resume_1（无 master）。
	if _, err := st.DB.Exec(`INSERT INTO resume_history
		(id,account_id,dig_id,source,parent_id,is_master,variant_of,variant_mode,full_text,text_hash,template_id,created_at) VALUES
		('ver_legacy','a1','','resume_1','',0,'','','LEGACY','h0','','` + tm(0) + `'),
		('ver_old_master','a1','','review_rewrite','',1,'','','OLD MASTER','h1','modern','` + tm(1) + `'),
		('ver_new_master','a1','','review_rewrite','ver_old_master',1,'','','NEW MASTER','h2','executive','` + tm(2) + `'),
		('ver_variant','a1','','variant','',0,'vr_abc','standard','VARIANT','h3','','` + tm(3) + `'),
		('ver_legacy2','a2','','resume_1','',0,'','','LEGACY2','h4','','` + tm(0) + `')`); err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: st.DB}
	box, err := svc.ResumeHistory("a1", "standard")
	if err != nil {
		t.Fatal(err)
	}
	versions, _ := box["versions"].([]map[string]any)
	if len(versions) != 4 {
		t.Fatalf("versions=%d，期望 4", len(versions))
	}
	// 倒序：变体(t3) → 新 master(t2) → 旧 master(t1) → legacy(t0)
	byID := map[string]map[string]any{}
	for _, v := range versions {
		byID[v["id"].(string)] = v
	}
	cur := byID["ver_new_master"]
	if cur["is_current"] != true || cur["is_master"] != true {
		t.Fatalf("最新 master 应为当前版本: %+v", cur)
	}
	if cur["template_id"] != "executive" {
		t.Fatalf("template_id 未下发: %+v", cur)
	}
	old := byID["ver_old_master"]
	if old["is_master"] != false || old["is_current"] != false {
		t.Fatalf("旧多 master 应降级为历史版本: %+v", old)
	}
	variant := byID["ver_variant"]
	if variant["is_current"] != false || variant["variant_of"] != "vr_abc" || variant["variant_mode"] != "standard" {
		t.Fatalf("变体字段错误: %+v", variant)
	}
	legacy := byID["ver_legacy"]
	if legacy["is_current"] != false {
		t.Fatalf("有 master 时旧 resume_1 不应标记当前: %+v", legacy)
	}
	// 统计：全账号只能有一个 is_current=true。
	n := 0
	for _, v := range versions {
		if v["is_current"] == true {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("is_current=true 行数 = %d，期望 1", n)
	}

	// 没有 master 的旧账号：最新 resume_1 兜底为当前版本。
	box2, err := svc.ResumeHistory("a2", "standard")
	if err != nil {
		t.Fatal(err)
	}
	v2 := box2["versions"].([]map[string]any)
	if len(v2) != 1 || v2[0]["is_current"] != true || v2[0]["is_master"] != false {
		t.Fatalf("无 master 兜底错误: %+v", v2)
	}
}
