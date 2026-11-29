package studentresume

import "database/sql"

// SchemaDDL 学生评审/重写独立表；与普通 review_runs/rewrite_runs/resume_history 完全分离。
// 保持 schema_migrations 版本不变（59），用 IF NOT EXISTS 幂等创建。
const SchemaDDL = `
CREATE TABLE IF NOT EXISTS student_resume_snapshots (
  id TEXT PRIMARY KEY, account_id TEXT NOT NULL, source TEXT NOT NULL DEFAULT 'pasted',
  cleaned_text TEXT NOT NULL, preprocessing_notes TEXT NOT NULL DEFAULT '[]',
  profile_json TEXT NOT NULL DEFAULT '{}', units_json TEXT NOT NULL DEFAULT '[]',
  parse_json TEXT NOT NULL DEFAULT '{}', text_hash TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_srs_snap_account ON student_resume_snapshots(account_id, created_at);
CREATE TABLE IF NOT EXISTS student_review_runs (
  id TEXT PRIMARY KEY, account_id TEXT NOT NULL, snapshot_id TEXT NOT NULL DEFAULT '',
  target_role TEXT NOT NULL DEFAULT '', company_name TEXT NOT NULL DEFAULT '', jd_text TEXT NOT NULL DEFAULT '',
  input_language TEXT NOT NULL DEFAULT 'en', report_language TEXT NOT NULL DEFAULT 'en', resume_language TEXT NOT NULL DEFAULT 'en',
  idempotency_key TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'queued', p1_output TEXT NOT NULL DEFAULT '', report_json TEXT NOT NULL DEFAULT '{}',
  score_json TEXT NOT NULL DEFAULT '{}', validation_json TEXT NOT NULL DEFAULT '{}',
  prompt_version TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  quota_counted INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, completed_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_srr_account ON student_review_runs(account_id, created_at);
CREATE TABLE IF NOT EXISTS student_review_submissions (
  id TEXT PRIMARY KEY, review_id TEXT NOT NULL, approved_json TEXT NOT NULL DEFAULT '[]',
  answers_json TEXT NOT NULL DEFAULT '[]', user_text_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_srsub_review ON student_review_submissions(review_id);
CREATE TABLE IF NOT EXISTS student_rewrite_runs (
  id TEXT PRIMARY KEY, account_id TEXT NOT NULL, review_id TEXT NOT NULL, submission_id TEXT NOT NULL,
  template_id TEXT NOT NULL DEFAULT 'ats_classic', status TEXT NOT NULL DEFAULT 'queued',
  p2_input_json TEXT NOT NULL DEFAULT '{}', p2_output_json TEXT NOT NULL DEFAULT '{}',
  validation_json TEXT NOT NULL DEFAULT '{}', new_history_id TEXT NOT NULL DEFAULT '',
  applied_count INTEGER NOT NULL DEFAULT 0, skipped_count INTEGER NOT NULL DEFAULT 0,
  prompt_version TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', quota_counted INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL, completed_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_srw_account ON student_rewrite_runs(account_id, created_at);
CREATE TABLE IF NOT EXISTS student_resume_history (
  id TEXT PRIMARY KEY, account_id TEXT NOT NULL, source TEXT NOT NULL DEFAULT 'review_rewrite',
  parent_id TEXT NOT NULL DEFAULT '', full_text TEXT NOT NULL, text_hash TEXT NOT NULL DEFAULT '',
  resume_json TEXT NOT NULL DEFAULT '{}',
  template_id TEXT NOT NULL DEFAULT 'ats_classic', review_id TEXT NOT NULL DEFAULT '',
  rewrite_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_srh_account ON student_resume_history(account_id, created_at);
CREATE TABLE IF NOT EXISTS student_review_assets (
  id TEXT PRIMARY KEY, account_id TEXT NOT NULL, review_id TEXT NOT NULL,
  history_id TEXT NOT NULL DEFAULT '', findings_json TEXT NOT NULL DEFAULT '[]',
  risks_json TEXT NOT NULL DEFAULT '[]', panel_json TEXT NOT NULL DEFAULT '{}',
  score_json TEXT NOT NULL DEFAULT '{}', source TEXT NOT NULL DEFAULT 'review', created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sra_review ON student_review_assets(review_id);
CREATE TABLE IF NOT EXISTS student_roundtable_runs (
  id TEXT PRIMARY KEY, account_id TEXT NOT NULL, review_id TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'queued',
  output_json TEXT NOT NULL DEFAULT '{}', prompt_version TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  quota_counted INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, completed_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_srt_review ON student_roundtable_runs(review_id);
CREATE TABLE IF NOT EXISTS student_variant_runs (
  id TEXT PRIMARY KEY, account_id TEXT NOT NULL, history_id TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'align', jd_text TEXT NOT NULL DEFAULT '', company TEXT NOT NULL DEFAULT '',
  position TEXT NOT NULL DEFAULT '', target_role TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'queued', output_json TEXT NOT NULL DEFAULT '{}',
  new_history_id TEXT NOT NULL DEFAULT '', prompt_version TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '', quota_counted INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL, completed_at TEXT NOT NULL DEFAULT ''
);
`

func EnsureSchema(db *sql.DB) error {
	if _, err := db.Exec(SchemaDDL); err != nil {
		return err
	}
	// 旧 r37 学生的表没有 input_language；幂等补齐，不改普通表。
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('student_review_runs') WHERE name='input_language'`).Scan(&n)
	if n == 0 {
		_, _ = db.Exec(`ALTER TABLE student_review_runs ADD COLUMN input_language TEXT NOT NULL DEFAULT 'en'`)
	}
	var rj int
	_ = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('student_resume_history') WHERE name='resume_json'`).Scan(&rj)
	if rj == 0 {
		_, _ = db.Exec(`ALTER TABLE student_resume_history ADD COLUMN resume_json TEXT NOT NULL DEFAULT '{}'`)
	}
	// r43b：学生解析快照（parse_json/text_hash）+ 评审幂等键（同 key 重放返回同一 run）。
	// 旧库纪律：列必须先 ALTER 成功，再造依赖它的索引；否则旧表上 CREATE INDEX 会失败并
	// 中断 EnsureSchema（18082 实测：[seed] studentresume schema: no such column: text_hash）。
	ensureCol := func(table, col, ddl string) {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('` + table + `') WHERE name='` + col + `'`).Scan(&n)
		if n == 0 {
			_, _ = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + ddl)
		}
	}
	ensureCol("student_resume_snapshots", "parse_json", `parse_json TEXT NOT NULL DEFAULT '{}'`)
	ensureCol("student_resume_snapshots", "text_hash", `text_hash TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_srs_snap_hash ON student_resume_snapshots(account_id, text_hash)`)
	ensureCol("student_review_runs", "idempotency_key", `idempotency_key TEXT NOT NULL DEFAULT ''`)
	// r46c：报告/简历语言（默认 en；旧行读取时按 input_language 回退）。
	ensureCol("student_review_runs", "report_language", `report_language TEXT NOT NULL DEFAULT 'en'`)
	ensureCol("student_review_runs", "resume_language", `resume_language TEXT NOT NULL DEFAULT 'en'`)
	_, _ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_srr_idem ON student_review_runs(account_id, idempotency_key) WHERE idempotency_key<>''`)
	return nil
}
