package store

import (
	"path/filepath"
	"testing"
	"time"
)

// TestMigrationsIdempotent 迁移幂等：同一库重开两次不报错、版本不重复执行。
func TestMigrationsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migrate.db")
	st1, err := Open(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	var v1 int
	if err := st1.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v1); err != nil {
		t.Fatal(err)
	}
	if v1 < 42 {
		t.Fatalf("迁移版本应 >=42，实际 %d", v1)
	}
	st1.Close()

	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen (idempotent): %v", err)
	}
	defer st2.Close()
	var v2, n int
	if err := st2.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v2); err != nil {
		t.Fatal(err)
	}
	if err := st2.DB.QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if v2 != v1 || n != v1 {
		t.Fatalf("重启后迁移被重复执行: v1=%d v2=%d rows=%d", v1, v2, n)
	}
}

// TestStudentEditionSchema v6.0 新增表/列存在（Sprint 0 契约）。
func TestStudentEditionSchema(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "schema.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tables := []string{
		"schools", "cohorts", "student_profiles", "school_memberships", "school_admins", "alumni_paths",
		"activity_opportunities", "student_outcomes", "consent_records", "student_events", "student_usage",
		"share_cards", "referrals", "campus_programs", "student_plans",
		"contacts", "campaigns", "content_variants", "social_accounts", "scheduled_posts", "post_attempts",
		"inbox_threads", "inbox_messages", "automation_rules", "ops_tasks", "ops_task_events", "growth_attribution",
		"config_parameters", "config_releases", "config_release_items", "config_audit", "metric_dictionary",
		"event_dictionary", "llm_profiles", "llm_routes", "experiments", "experiment_variants",
		"experiment_assignments", "prompt_versions",
	}
	for _, tb := range tables {
		var name string
		if err := st.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, tb).Scan(&name); err != nil {
			t.Fatalf("缺少表 %s: %v", tb, err)
		}
	}
	// work_events 学生列
	cols := map[string]bool{}
	rows, err := st.DB.Query(`PRAGMA table_info(work_events)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, c := range []string{"student_tags_json", "evidence_json", "visibility"} {
		if !cols[c] {
			t.Fatalf("work_events 缺少学生列 %s", c)
		}
	}
}

// TestLegacyOpinionsBackfillNoResumeHistory 回归（v9.14 真实走查）：
// 深挖在 S12 失败 → 本 dig 只有 roundtable_opinions、没有 resume_history；
// 旧回填 SQL 的 COALESCE(两个子查询) 皆为 NULL → history_id NOT NULL 违约 → 服务起不来。
// 修复后：无版本可映射的行保持 ”，启动/重开不报错。
func TestLegacyOpinionsBackfillNoResumeHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opinions.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	now := "2026-11-11T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_x','x@test.com',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO roundtable_opinions(id,dig_id,account_id,seq,role,type,dimension,content,evidence_quote,resume_line_ref,industry_band,impact,created_at)
		VALUES('op_1','dig_no_version','acc_x',1,'ver','opinion','structure','c','q','r','中位','m',?)`, now); err != nil {
		t.Fatal(err)
	}
	// 模拟重启：回填事务重跑（旧实现此处返回 NOT NULL constraint failed）。
	// Open 已在空库上打过一次性 marker；这里删掉 marker 以真正重跑。
	if _, err := st.DB.Exec(`DELETE FROM kv WHERE key=?`, legacyMigrationMarker); err != nil {
		t.Fatal(err)
	}
	if err := st.migrateLegacyData(); err != nil {
		t.Fatalf("回填无版本的旧意见不得报错: %v", err)
	}
	var hid string
	if err := st.DB.QueryRow(`SELECT history_id FROM roundtable_opinions WHERE id='op_1'`).Scan(&hid); err != nil {
		t.Fatal(err)
	}
	if hid != "" {
		t.Fatalf("无 resume_history 的行应保持空 history_id，got %q", hid)
	}
	st.Close()
	if _, err := Open(path); err != nil {
		t.Fatalf("修复后重启应成功: %v", err)
	}
}

// TestSchemaV56LanguageColumns r18：review_runs 增加 report_language / resume_language，
// 旧 output_language 仍在；r21 迁移 57 只加岗位表，v56 列必须继续保留（只加列，不改旧行）。
func TestSchemaV56LanguageColumns(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "v56.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	if err := st.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v < 56 {
		t.Fatalf("schema version = %d, want >=56", v)
	}
	cols := map[string]bool{}
	rows, err := st.DB.Query(`PRAGMA table_info(review_runs)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, c := range []string{"output_language", "report_language", "resume_language"} {
		if !cols[c] {
			t.Fatalf("review_runs 缺少列 %s", c)
		}
	}
}

// TestSchemaV57JobTables r21：岗位发现两张新表 + 唯一约束/索引；只加表，不动旧表。
// schema 版本在 r21 为 58（57 岗位表 + 58 H-1B 表）。
func TestSchemaV57JobTables(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "v57.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	if err := st.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v < 57 {
		t.Fatalf("schema version = %d, want >=57", v)
	}
	// 两张表的关键列（列表 + 详情 + 收藏状态）。
	cols := map[string]map[string]bool{}
	for _, table := range []string{"job_postings", "job_saves"} {
		cols[table] = map[string]bool{}
		rows, err := st.DB.Query(`PRAGMA table_info(` + table + `)`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var cid int
			var name, typ string
			var notnull, pk int
			var dflt any
			if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
				t.Fatal(err)
			}
			cols[table][name] = true
		}
		rows.Close()
	}
	for _, c := range []string{"source", "source_job_id", "company", "title", "location", "remote", "url",
		"description", "posted_at", "fetched_at", "active", "dedupe_hash", "skills_json", "visa_signal", "created_at"} {
		if !cols["job_postings"][c] {
			t.Fatalf("job_postings 缺少列 %s", c)
		}
	}
	for _, c := range []string{"account_id", "job_id", "status", "created_at"} {
		if !cols["job_saves"][c] {
			t.Fatalf("job_saves 缺少列 %s", c)
		}
	}
	// 同一 (source, source_job_id) 不能插两次；同一 (account, job) 只能保存一次。
	now := "2026-11-17T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,fetched_at,dedupe_hash,created_at)
		VALUES('job_1','greenhouse','1','Stripe','Backend Engineer',?,'h1',?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,fetched_at,dedupe_hash,created_at)
		VALUES('job_2','greenhouse','1','Stripe','Backend Engineer',?,'h1',?)`, now, now); err == nil {
		t.Fatal("(source, source_job_id) 唯一约束失效：重复岗位被插入")
	}
	if _, err := st.DB.Exec(`INSERT INTO job_saves(id,account_id,job_id,status,created_at) VALUES('jsv_1','acc','job_1','saved',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO job_saves(id,account_id,job_id,status,created_at) VALUES('jsv_2','acc','job_1','saved',?)`, now); err == nil {
		t.Fatal("(account_id, job_id) 唯一约束失效：同一岗位可重复保存")
	}
}

// TestSchemaV58H1BEmployers r21：USCIS H-1B 公开历史表 + normalized_name 索引；只读公开数据。
func TestSchemaV58H1BEmployers(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "v58.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	if err := st.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v < 58 {
		t.Fatalf("schema version = %d, want >=58", v)
	}
	cols := map[string]bool{}
	rows, err := st.DB.Query(`PRAGMA table_info(h1b_employers)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, c := range []string{"normalized_name", "display_name", "fiscal_year", "initial_approval",
		"continuing_approval", "state", "city", "raw_json", "created_at"} {
		if !cols[c] {
			t.Fatalf("h1b_employers 缺少列 %s", c)
		}
	}
	var idx int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_h1b_norm'`).Scan(&idx); err != nil {
		t.Fatal(err)
	}
	if idx != 1 {
		t.Fatal("h1b_employers 缺少 normalized_name 索引 idx_h1b_norm")
	}
	now := "2026-11-17T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO h1b_employers(id,normalized_name,display_name,fiscal_year,initial_approval,
		continuing_approval,state,city,raw_json,created_at) VALUES('h1b_1','STRIPE','STRIPE INC',2023,7,48,'CA','S SAN FRAN','{}',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO h1b_employers(id,normalized_name,display_name,fiscal_year,initial_approval,
		continuing_approval,state,city,raw_json,created_at) VALUES('h1b_2','STRIPE','STRIPE INC',2023,7,48,'CA','S SAN FRAN','{}',?)`, now); err == nil {
		t.Fatal("h1b_employers 唯一约束失效：同一 employer/fy/state/city 可重复")
	}
}

// TestSchemaV59ReviewAssets r28：评审资产表（每份简历版本一条）。
// 只加表：review_assets 关键列 + UNIQUE(history_id) + review/account 索引；
// 不要求旧表变化。
func TestSchemaV59ReviewAssets(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "v59.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	if err := st.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v < 59 {
		t.Fatalf("schema version = %d, want >=59", v)
	}
	cols := map[string]bool{}
	rows, err := st.DB.Query(`PRAGMA table_info(review_assets)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, c := range []string{"id", "account_id", "review_id", "history_id", "snapshot_id", "target_role",
		"company_name", "jd_hash", "seat", "seat_description", "seat_focus", "findings_json", "risks_json",
		"evidence_json", "panel_json", "score_json", "source", "created_at"} {
		if !cols[c] {
			t.Fatalf("review_assets 缺少列 %s", c)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	ins := `INSERT INTO review_assets(id,account_id,review_id,history_id,seat,created_at) VALUES(?,?,?,?,?,?)`
	if _, err := st.DB.Exec(ins, "ra_1", "acc", "rv_1", "ver_1", "ruth", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(ins, "ra_2", "acc", "rv_2", "ver_1", "vera", now); err == nil {
		t.Fatal("UNIQUE(history_id) 失效：同一简历版本可写两条资产")
	}
	// 主键 id 唯一，不同 history 可写。
	if _, err := st.DB.Exec(ins, "ra_3", "acc", "rv_2", "ver_2", "vera", now); err != nil {
		t.Fatalf("不同 history 应可写：%v", err)
	}
}
