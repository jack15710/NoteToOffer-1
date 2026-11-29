package studentresume

import (
	"path/filepath"
	"testing"

	"pivotpath/server/internal/store"
)

// r43b 回归：旧库（r41/r42）里 student_resume_snapshots 没有 parse_json/text_hash，
// SchemaDDL 里若先 CREATE INDEX(text_hash) 会失败并中断 EnsureSchema（18082 实测：
// `[seed] studentresume schema: SQL logic error: no such column: text_hash`）。
// 本测试手工造旧表结构，断言 EnsureSchema 先 ALTER 再建索引、可重复执行。
func TestEnsureSchemaUpgradesLegacyStudentTables(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 旧版（r37）表：无 parse_json/text_hash，无 idempotency_key。
	if _, err := st.DB.Exec(`CREATE TABLE student_resume_snapshots (
		id TEXT PRIMARY KEY, account_id TEXT NOT NULL, source TEXT NOT NULL DEFAULT 'pasted',
		cleaned_text TEXT NOT NULL, preprocessing_notes TEXT NOT NULL DEFAULT '[]',
		profile_json TEXT NOT NULL DEFAULT '{}', units_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`CREATE TABLE student_review_runs (
		id TEXT PRIMARY KEY, account_id TEXT NOT NULL, snapshot_id TEXT NOT NULL DEFAULT '',
		target_role TEXT NOT NULL DEFAULT '', company_name TEXT NOT NULL DEFAULT '', jd_text TEXT NOT NULL DEFAULT '',
		input_language TEXT NOT NULL DEFAULT 'en',
		status TEXT NOT NULL DEFAULT 'queued', p1_output TEXT NOT NULL DEFAULT '', report_json TEXT NOT NULL DEFAULT '{}',
		score_json TEXT NOT NULL DEFAULT '{}', validation_json TEXT NOT NULL DEFAULT '{}',
		prompt_version TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
		quota_counted INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, completed_at TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}

	if err := EnsureSchema(st.DB); err != nil {
		t.Fatalf("旧库 EnsureSchema 失败（索引必须先于 ALTER 之后）：%v", err)
	}
	// 幂等：第二次启动不报错。
	if err := EnsureSchema(st.DB); err != nil {
		t.Fatalf("第二次 EnsureSchema 应幂等：%v", err)
	}

	hasColumn := func(table, col string) bool {
		var n int
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('` + table + `') WHERE name='` + col + `'`).Scan(&n)
		return n > 0
	}
	for _, c := range []struct{ table, col string }{
		{"student_resume_snapshots", "parse_json"},
		{"student_resume_snapshots", "text_hash"},
		{"student_review_runs", "idempotency_key"},
	} {
		if !hasColumn(c.table, c.col) {
			t.Fatalf("%s 缺列 %s（旧库升级失败）", c.table, c.col)
		}
	}
	var idx int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_srs_snap_hash'`).Scan(&idx)
	if idx == 0 {
		t.Fatal("idx_srs_snap_hash 未创建（ALTER 之后应补建）")
	}
	// 新列可写：模拟一次解析快照落库。
	if _, err := st.DB.Exec(`INSERT INTO student_resume_snapshots
		(id,account_id,source,cleaned_text,preprocessing_notes,profile_json,units_json,parse_json,text_hash,created_at)
		VALUES('s1','a1','paste','text','[]','{}','[]','{}','h1','2026-11-20T00:00:00Z')`); err != nil {
		t.Fatalf("升级后写入失败：%v", err)
	}
}
