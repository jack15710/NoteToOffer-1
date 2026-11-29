package httpapi

import "testing"

// r61 回归：挖掘要用「用户最近解析的那份简历」。
// 历史坑：先查 deep_digs / resume_history，同账号有多份简历时会挖到旧的那份。
func TestLatestResumePrefersLatestSnapshot(t *testing.T) {
	s, db := testServer(t)
	acc := "acct_disc_latest"
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,'disc-latest@t.local','2026-11-01T00:00:00Z','2026-11-01T00:00:00Z')`, acc); err != nil {
		t.Fatal(err)
	}
	now1 := "2026-11-01T00:00:00Z"
	now2 := "2026-11-02T00:00:00Z"
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,source,full_text,created_at,dig_id,text_hash) VALUES('ver_old',?,'upload','OLD RESUME TEXT',?,'','h1')`, acc, now1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_new',?,'','NEW PARSED RESUME TEXT','[]',?)`, acc, now2); err != nil {
		t.Fatal(err)
	}
	text, _, _ := s.v51LatestResume(acc)
	if text != "NEW PARSED RESUME TEXT" {
		t.Fatalf("应优先最近解析的简历，实际 %q", text)
	}
	// 没有快照时回退 resume_history（保持旧行为）
	acc2 := "acct_disc_history"
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,'disc-history@t.local','2026-11-01T00:00:00Z','2026-11-01T00:00:00Z')`, acc2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,source,full_text,created_at,dig_id,text_hash) VALUES('ver_h',?,'upload','HISTORY TEXT',?,'','h2')`, acc2, now1); err != nil {
		t.Fatal(err)
	}
	if text2, _, _ := s.v51LatestResume(acc2); text2 != "HISTORY TEXT" {
		t.Fatalf("无快照时应回退 history，实际 %q", text2)
	}
}

// r61d 回归：有快照时 text 走快照分支，position/dig 也必须独立解析。
// 真实现象：/api/me/direction 对有快照的用户恒为空（position 只在 history 兜底分支里赋值）。
func TestLatestResumeSnapshotKeepsPositionFromHistory(t *testing.T) {
	s, db := testServer(t)
	acc := "acct_disc_snapshot_pos"
	now := "2026-11-03T00:00:00Z"
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,'disc-snap-pos@t.local',?,?)`, acc, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,source,full_text,created_at,dig_id,text_hash,position)
		VALUES('ver_pos',?,'upload','LATEST VERSION TEXT',?,'','h_pos','高级后端工程师')`, acc, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_pos',?,'ver_pos','SNAPSHOT PARSED TEXT','[]',?)`, acc, now); err != nil {
		t.Fatal(err)
	}
	text, _, position := s.v51LatestResume(acc)
	if text != "SNAPSHOT PARSED TEXT" {
		t.Fatalf("text 仍应优先最近解析快照，实际 %q", text)
	}
	if position != "高级后端工程师" {
		t.Fatalf("有快照时 position 也必须从 resume_history.position 独立解析，实际 %q", position)
	}
}

// 快照命中、resume_history 没有 position 时：仍要从 deep_digs → direction_cards 取到岗位。
func TestLatestResumeSnapshotFallsBackToDirectionCard(t *testing.T) {
	s, db := testServer(t)
	acc := "acct_disc_snapshot_dircard"
	now := "2026-11-04T00:00:00Z"
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,'disc-snap-dir@t.local',?,?)`, acc, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_dir',?,'','SNAPSHOT ONLY TEXT','[]',?)`, acc, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO deep_digs(id,account_id,mode,state,resume_text,resume_hash,created_at,updated_at)
		VALUES('dig_dir',?,'resume_only','reported','DIG TEXT','rh',?,?)`, acc, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO direction_cards(id,account_id,deep_dig_id,rank,title,created_at)
		VALUES('dc_dir',?,'dig_dir',1,'Backend Engineer',?)`, acc, now); err != nil {
		t.Fatal(err)
	}
	text, digID, position := s.v51LatestResume(acc)
	if text != "SNAPSHOT ONLY TEXT" {
		t.Fatalf("text 应为快照，实际 %q", text)
	}
	if digID != "dig_dir" {
		t.Fatalf("digID 应独立解析到最近 reported 盘点，实际 %q", digID)
	}
	if position != "Backend Engineer" {
		t.Fatalf("position 应从 direction_cards 兜底拿到，实际 %q", position)
	}
}
