package store

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"pivotpath/server/internal/analytics"
	"pivotpath/server/internal/store/pgcompat"
)

// TestPostgresRewriteAllMigrations 纯静态检查：58 条迁移 DDL 全部可自动转换，
// 且转换结果不含 SQLite 专有写法（AUTOINCREMENT/REAL/BLOB/PRAGMA/rowid）。
// 不需要数据库，SQLite CI 也会跑。
func TestPostgresRewriteAllMigrations(t *testing.T) {
	rw := pgcompat.NewRewriter(migrations...)
	for i, m := range migrations {
		out, err := rw.RewriteSQL(m)
		if err != nil {
			t.Fatalf("migration v%d rewrite failed: %v", i+1, err)
		}
		for _, bad := range []string{"AUTOINCREMENT", "BLOB", "PRAGMA", "rowid", " REAL "} {
			if strings.Contains(out, bad) {
				t.Fatalf("migration v%d still contains %q", i+1, bad)
			}
		}
		if strings.Contains(strings.ToUpper(out), "INSERT OR IGNORE") || strings.Contains(strings.ToUpper(out), "INSERT OR REPLACE") {
			t.Fatalf("migration v%d still contains SQLite INSERT OR ...", i+1)
		}
	}
	// 迁移覆盖的表的主键/自增列要能被解析（INSERT OR REPLACE/RETURNING 依赖）。
	s := rw.Schema()
	for _, tc := range []struct {
		table    string
		pk       []string
		identity string
	}{
		{"resume_units", []string{"snapshot_id", "id"}, ""},
		{"units_cache", []string{"resume_hash"}, ""},
		{"kv", []string{"key"}, ""},
		{"fact_revenue", []string{"transaction_id"}, ""},
		{"fact_llm_call", []string{"call_id"}, ""},
		{"admin_audit", []string{"id"}, "id"},
		{"llm_calls", []string{"id"}, "id"},
		{"config_versions", []string{"id"}, "id"},
		{"prompt_opt_runs", []string{"id"}, "id"},
		{"f5bot_inbox", []string{"id"}, "id"},
		{"job_runs", []string{"id"}, "id"},
	} {
		tb := s.Lookup(tc.table)
		if tb == nil {
			t.Fatalf("schema missing table %s", tc.table)
		}
		if len(tb.PK) != len(tc.pk) {
			t.Fatalf("%s pk = %v, want %v", tc.table, tb.PK, tc.pk)
		}
		for j := range tc.pk {
			if tb.PK[j] != tc.pk[j] {
				t.Fatalf("%s pk = %v, want %v", tc.table, tb.PK, tc.pk)
			}
		}
		if tb.Identity != tc.identity {
			t.Fatalf("%s identity = %q, want %q", tc.table, tb.Identity, tc.identity)
		}
	}
}

func testPostgres(t *testing.T) (*Store, string) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_URL"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping PostgreSQL integration test")
	}
	st, err := Open("", WithDriver(DriverPostgres), WithDSN(dsn))
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st, dsn
}

// TestPostgresMigrateIdempotent 真实 PG：迁移全量执行、版本号与 SQLite 一致、重开幂等。
func TestPostgresMigrateIdempotent(t *testing.T) {
	st, _ := testPostgres(t)
	var v, n int
	if err := st.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != len(migrations) {
		t.Fatalf("schema version = %d, want %d (=len(migrations))", v, len(migrations))
	}
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != v {
		t.Fatalf("schema_migrations rows = %d, want %d", n, v)
	}
	// 关键表都在
	for _, tb := range []string{"accounts", "sessions", "resume_history", "work_events", "admin_audit",
		"fact_user_day", "fact_llm_call", "content_performance", "h1b_employers", "schema_migrations"} {
		var name string
		if err := st.DB.QueryRow(`SELECT table_name FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=?`, tb).Scan(&name); err != nil {
			t.Fatalf("missing table %s: %v", tb, err)
		}
	}
	// 重开：幂等（不重复执行、不报错）
	st.Close()
	st2, err := Open("", WithDriver(DriverPostgres), WithDSN(os.Getenv("TEST_POSTGRES_URL")))
	if err != nil {
		t.Fatalf("reopen postgres: %v", err)
	}
	defer st2.Close()
	var v2, n2 int
	if err := st2.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v2); err != nil {
		t.Fatal(err)
	}
	if err := st2.DB.QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&n2); err != nil {
		t.Fatal(err)
	}
	if v2 != v || n2 != n {
		t.Fatalf("reopen changed migrations: v=%d→%d rows=%d→%d", v, v2, n, n2)
	}
}

// TestPostgresSQLCompat 真实 PG：驱动层 SQL 兼容（? 占位符、INSERT OR IGNORE/REPLACE、
// LastInsertId、datetime/date、LIKE、PRAGMA、rowid、标量 MAX、bool/time 参数、事务回滚）。
func TestPostgresSQLCompat(t *testing.T) {
	st, _ := testPostgres(t)
	const accID = "it_pg_acc_1"
	const email = "it-pg-case@test.example"
	_, _ = st.DB.Exec(`DELETE FROM accounts WHERE id=?`, accID)
	defer func() { _, _ = st.DB.Exec(`DELETE FROM accounts WHERE id=?`, accID) }()

	// 1) time.Time 参数 → TEXT（RFC3339）+ LIKE 大小写不敏感 + 多占位符
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)`,
		accID, email, time.Now(), time.Now()); err != nil {
		t.Fatalf("insert account with time.Time params: %v", err)
	}
	var gotEmail string
	if err := st.DB.QueryRow(`SELECT email FROM accounts WHERE id=? AND email LIKE ?`, accID, "IT-PG-CASE@test.example").Scan(&gotEmail); err != nil {
		t.Fatalf("LIKE should be case-insensitive (SQLite semantics): %v", err)
	}
	// 字符串里的 ? 不被当占位符
	var q string
	if err := st.DB.QueryRow(`SELECT '?' || ? FROM accounts WHERE id=?`, "x", accID).Scan(&q); err != nil || q != "?x" {
		t.Fatalf("literal ? handling: q=%q err=%v", q, err)
	}

	// 2) LastInsertId（AUTOINCREMENT → identity + RETURNING）
	res, err := st.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,datetime('now'))`, "it_admin", "test", "target", "", "")
	if err != nil {
		t.Fatalf("insert admin_audit: %v", err)
	}
	id1, err := res.LastInsertId()
	if err != nil || id1 <= 0 {
		t.Fatalf("LastInsertId = %d, %v (want >0)", id1, err)
	}
	res2, err := st.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,datetime('now'))`, "it_admin", "test", "target2", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id2, _ := res2.LastInsertId()
	if id2 <= id1 {
		t.Fatalf("identity sequence not advancing: id1=%d id2=%d", id1, id2)
	}
	// datetime('now') 写入的是可比较的 RFC3339 文本
	var recent int
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM admin_audit WHERE id=? AND datetime(created_at) > datetime('now','-1 day')`, id2).Scan(&recent); err != nil || recent != 1 {
		t.Fatalf("datetime('now') comparison: n=%d err=%v", recent, err)
	}
	defer st.DB.Exec(`DELETE FROM admin_audit WHERE id IN (?,?)`, id1, id2)

	// 3) INSERT OR IGNORE（重复主键不报错、不覆盖）
	_, _ = st.DB.Exec(`DELETE FROM kv WHERE key=?`, "it_kv")
	defer st.DB.Exec(`DELETE FROM kv WHERE key=?`, "it_kv")
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO kv(key,value) VALUES(?,?)`, "it_kv", "v1"); err != nil {
		t.Fatalf("insert or ignore: %v", err)
	}
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO kv(key,value) VALUES(?,?)`, "it_kv", "v2"); err != nil {
		t.Fatalf("insert or ignore duplicate: %v", err)
	}
	var kv1 string
	if err := st.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "it_kv").Scan(&kv1); err != nil || kv1 != "v1" {
		t.Fatalf("INSERT OR IGNORE must keep first row: %q %v", kv1, err)
	}

	// 4) INSERT OR REPLACE（upsert）
	if _, err := st.DB.Exec(`INSERT OR REPLACE INTO kv(key,value) VALUES(?,?)`, "it_kv", "v3"); err != nil {
		t.Fatalf("insert or replace: %v", err)
	}
	if err := st.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "it_kv").Scan(&kv1); err != nil || kv1 != "v3" {
		t.Fatalf("INSERT OR REPLACE upsert: %q %v", kv1, err)
	}

	// 5) INSERT OR IGNORE ... SELECT ... ORDER BY ... LIMIT 1（wf_node_models 同型）
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO kv(key,value)
		SELECT 'it_pick_' || id, 'picked' FROM accounts WHERE id=? ORDER BY created_at DESC LIMIT 1`, accID); err != nil {
		t.Fatalf("insert or ignore select: %v", err)
	}
	defer st.DB.Exec(`DELETE FROM kv WHERE key LIKE 'it\_pick\_%' ESCAPE '\'`)
	var picked string
	if err := st.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "it_pick_"+accID).Scan(&picked); err != nil || picked != "picked" {
		t.Fatalf("insert or ignore select result: %q %v", picked, err)
	}

	// 6) PRAGMA table_info → information_schema（hasColumn 依赖）
	rows, err := st.DB.Query(`PRAGMA table_info(accounts)`)
	if err != nil {
		t.Fatalf("pragma table_info: %v", err)
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			t.Fatalf("pragma scan: %v", err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, c := range []string{"id", "email", "created_at", "device_id"} {
		if !cols[c] {
			t.Fatalf("PRAGMA table_info(accounts) missing %s (got %v)", c, cols)
		}
	}

	// 7) rowid → ctid（ORDER BY rowid）
	if _, err := st.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)`, "it_kv2", "a"); err != nil {
		t.Fatal(err)
	}
	defer st.DB.Exec(`DELETE FROM kv WHERE key=?`, "it_kv2")
	var lastKey string
	if err := st.DB.QueryRow(`SELECT key FROM kv WHERE key LIKE 'it\_kv%' ESCAPE '\' ORDER BY rowid DESC LIMIT 1`).Scan(&lastKey); err != nil {
		t.Fatalf("ORDER BY rowid: %v", err)
	}

	// 8) 标量 MAX(a,b) → GREATEST
	var mx int
	if err := st.DB.QueryRow(`SELECT MAX(?,?)`, 3, 9).Scan(&mx); err != nil || mx != 9 {
		t.Fatalf("scalar MAX(a,b): %d %v", mx, err)
	}

	// 9) bool 参数落 INTEGER 0/1
	if _, err := st.DB.Exec(`UPDATE accounts SET banned=? WHERE id=?`, true, accID); err != nil {
		t.Fatalf("bool param: %v", err)
	}
	var banned int
	if err := st.DB.QueryRow(`SELECT banned FROM accounts WHERE id=?`, accID).Scan(&banned); err != nil || banned != 1 {
		t.Fatalf("bool→int: %d %v", banned, err)
	}
	if _, err := st.DB.Exec(`UPDATE accounts SET banned=? WHERE id=?`, false, accID); err != nil {
		t.Fatal(err)
	}

	// 10) 事务回滚
	tx, err := st.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO kv(key,value) VALUES(?,?)`, "it_tx", "x"); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var cnt int
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM kv WHERE key=?`, "it_tx").Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("rollback failed: cnt=%d err=%v", cnt, err)
	}

	// 11) JSON 兼容函数（json_extract/json_valid/json_set/json_group_object）
	var summary string
	if err := st.DB.QueryRow(`SELECT COALESCE(json_extract(?, '$.summary'),'')`, `{"summary":"s1","n":2}`).Scan(&summary); err != nil || summary != "s1" {
		t.Fatalf("json_extract: %q %v", summary, err)
	}
	var valid bool
	if err := st.DB.QueryRow(`SELECT json_valid(?)`, `{"a":1}`).Scan(&valid); err != nil || !valid {
		t.Fatalf("json_valid: %v %v", valid, err)
	}
	var setOut string
	if err := st.DB.QueryRow(`SELECT json_set(?, '$.'||?, COALESCE(CAST(json_extract(?, '$.'||?) AS REAL),0)+1)`,
		`{"brag_coach":1}`, "brag_coach", `{"brag_coach":1}`, "brag_coach").Scan(&setOut); err != nil {
		t.Fatalf("json_set: %v", err)
	}
	if !strings.Contains(setOut, "2") {
		t.Fatalf("json_set should increment: %q", setOut)
	}
	var grouped string
	if err := st.DB.QueryRow(`SELECT json_group_object(k,v) FROM (SELECT 'a' AS k, 1::bigint AS v UNION ALL SELECT 'b', 2::bigint) s`).Scan(&grouped); err != nil {
		t.Fatalf("json_group_object: %v", err)
	}
	if !strings.Contains(grouped, `"a"`) || !strings.Contains(grouped, `"b"`) {
		t.Fatalf("json_group_object result: %q", grouped)
	}

	// 11b) ROUND(double,int) → numeric（admin 数据页原样 SQL）+ json_array_length
	var rounded float64
	if err := st.DB.QueryRow(`SELECT ROUND(1.2345, 2)`).Scan(&rounded); err != nil || rounded < 1.22 || rounded > 1.24 {
		t.Fatalf("ROUND(double,int): %v %v", rounded, err)
	}
	if err := st.DB.QueryRow(`SELECT ROUND(SUM(impressions), 2) FROM content_performance WHERE platform=?`, "it_round").Scan(&rounded); err == nil {
		t.Fatalf("ROUND(SUM) over empty set should be NULL like SQLite")
	}
	var arrLen int
	if err := st.DB.QueryRow(`SELECT json_array_length(?)`, `["a","b","c"]`).Scan(&arrLen); err != nil || arrLen != 3 {
		t.Fatalf("json_array_length: %d %v", arrLen, err)
	}

	// 12) julianday 差值（分钟）语义
	var mins float64
	if err := st.DB.QueryRow(`SELECT (julianday(?) - julianday(?)) * 1440.0`,
		"2026-11-17 12:00:00", "2026-11-17 11:30:00").Scan(&mins); err != nil {
		t.Fatalf("julianday: %v", err)
	}
	if mins < 29.9 || mins > 30.1 {
		t.Fatalf("julianday minutes = %v, want ~30", mins)
	}

	// 13) ?N 编号占位符
	var joined string
	if err := st.DB.QueryRow(`SELECT ?1 || '-' || ?2 || '-' || ?1`, "a", "b").Scan(&joined); err != nil || joined != "a-b-a" {
		t.Fatalf("numbered placeholders: %q %v", joined, err)
	}

	// 14) 保留字列 window（content_performance）
	_, _ = st.DB.Exec(`DELETE FROM content_performance WHERE id=?`, "it_cp")
	if _, err := st.DB.Exec(`INSERT INTO content_performance(id,candidate_id,platform,window,impressions,recorded_at) VALUES(?,?,?,?,?,?)`, "it_cp", "it_cand", "x", "24h", 5, "2026-11-17T00:00:00Z"); err != nil {
		t.Fatalf("insert window column: %v", err)
	}
	var win string
	if err := st.DB.QueryRow(`SELECT window FROM content_performance WHERE id=?`, "it_cp").Scan(&win); err != nil || win != "24h" {
		t.Fatalf("select window column: %q %v", win, err)
	}
	defer st.DB.Exec(`DELETE FROM content_performance WHERE id=?`, "it_cp")

	// 15) INSERT OR REPLACE 复合主键（resume_units）
	_, _ = st.DB.Exec(`DELETE FROM resume_units WHERE snapshot_id=?`, "it_snap")
	defer st.DB.Exec(`DELETE FROM resume_units WHERE snapshot_id=?`, "it_snap")
	for i, txt := range []string{"first", "second"} {
		if _, err := st.DB.Exec(`INSERT OR REPLACE INTO resume_units(snapshot_id,id,seq,section,kind,text,parent_id) VALUES(?,?,?,?,?,?,?)`,
			"it_snap", "u1", i, "s", "k", txt, ""); err != nil {
			t.Fatalf("composite upsert #%d: %v", i, err)
		}
	}
	var txt string
	if err := st.DB.QueryRow(`SELECT text FROM resume_units WHERE snapshot_id=? AND id=?`, "it_snap", "u1").Scan(&txt); err != nil || txt != "second" {
		t.Fatalf("composite upsert value: %q %v", txt, err)
	}

	// 16) 聚合 SUM(bigint) → numeric 也能扫进 int/float（pgx 返回字符串再转换）
	var sumInt int
	if err := st.DB.QueryRow(`SELECT COALESCE(SUM(impressions),0) FROM content_performance WHERE platform=?`, "no-such").Scan(&sumInt); err != nil || sumInt != 0 {
		t.Fatalf("SUM scan into int: %d %v", sumInt, err)
	}
}

// TestPostgresDescribeDSN 日志脱敏与 SSL 校验。
func TestPostgresDescribeDSN(t *testing.T) {
	dsn := "postgres://user:secret@ep-x-pooler.us-east-2.aws.neon.tech/mydb?sslmode=require"
	got := DescribeDSN(dsn)
	if strings.Contains(got, "secret") || !strings.Contains(got, "sslmode=require") || !strings.Contains(got, "mydb") {
		t.Fatalf("DescribeDSN leaks or misses info: %q", got)
	}
	if err := validatePostgresDSN("postgres://user:pw@ep-x.neon.tech/db?sslmode=disable"); err == nil {
		t.Fatal("sslmode=disable against remote host must fail explicitly")
	}
	if err := validatePostgresDSN("postgres://user:pw@localhost:5432/db?sslmode=disable"); err != nil {
		t.Fatalf("local sslmode=disable should be allowed: %v", err)
	}
	if err := validatePostgresDSN("not a dsn"); err == nil {
		t.Fatal("garbage DSN must fail")
	}
	if _, err := Open("", WithDriver(DriverPostgres), WithDSN("")); err == nil {
		t.Fatal("empty DATABASE_URL must fail")
	}
	if _, err := Open("", WithDriver("mysql")); err == nil {
		t.Fatal("unknown driver must fail")
	}
}

// TestPostgresNoSQLiteLeftovers 静态扫描：业务 SQL 里不应残留只能 SQLite 跑、
// 且无法自动转换的写法（sqlite_master / last_insert_rowid 等）。
// 详细 file:line 报告见 pgsql_scan_test.go。
func TestPostgresNoSQLiteLeftovers(t *testing.T) {
	for _, sqlText := range []string{
		`SELECT COALESCE(MAX(version),0) FROM schema_migrations`,
		`INSERT INTO schema_migrations(version, applied_at) VALUES(?, datetime('now'))`,
	} {
		rw := pgcompat.NewRewriter(migrations...)
		if _, err := rw.RewriteSQL(sqlText); err != nil {
			t.Fatalf("rewrite %q: %v", sqlText, err)
		}
	}
}

// TestPostgresDateModifiers date()/datetime() 的修饰符与参数形式（ops/admin 查询原样 SQL）。
func TestPostgresDateModifiers(t *testing.T) {
	st, _ := testPostgres(t)
	now := time.Now().UTC()

	var got string
	if err := st.DB.QueryRow(`SELECT date('now','localtime','-' || ? || ' day')`, 7).Scan(&got); err != nil {
		t.Fatalf("date('now','localtime','-'||?||' day'): %v", err)
	}
	want := now.AddDate(0, 0, -7).Format("2006-01-02")
	if got != want {
		t.Fatalf("date modifier = %q, want %q", got, want)
	}

	if err := st.DB.QueryRow(`SELECT date('now', ?)`, "-3 days").Scan(&got); err != nil {
		t.Fatalf("date('now', ?): %v", err)
	}
	if want := now.AddDate(0, 0, -3).Format("2006-01-02"); got != want {
		t.Fatalf("date('now', ?) = %q, want %q", got, want)
	}

	var ts string
	if err := st.DB.QueryRow(`SELECT datetime('now', ?)`, "-2 hours").Scan(&ts); err != nil {
		t.Fatalf("datetime('now', ?): %v", err)
	}
	parsed, err := time.Parse("2006-01-02T15:04:05Z", ts)
	if err != nil {
		t.Fatalf("datetime output not RFC3339: %q (%v)", ts, err)
	}
	if d := now.Sub(parsed); d < 90*time.Minute || d > 150*time.Minute {
		t.Fatalf("datetime('now','-2 hours') = %s, want ~2h before %s", ts, now)
	}

	// etl: date(?,'+1 day') || 'T00:00:00Z'
	var boundary string
	if err := st.DB.QueryRow(`SELECT date(?, '+1 day') || 'T00:00:00Z'`, "2026-11-17").Scan(&boundary); err != nil {
		t.Fatalf("date(?,'+1 day'): %v", err)
	}
	if boundary != "2026-11-18T00:00:00Z" {
		t.Fatalf("date(?, '+1 day') = %q", boundary)
	}

	// 闰年边界
	if err := st.DB.QueryRow(`SELECT date(?, '+1 day')`, "2024-02-28").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "2024-02-29" {
		t.Fatalf("leap day = %q", got)
	}
}

// TestPostgresPreparedStatements prepared INSERT 也要能拿到 LastInsertId（驱动 Stmt 包装路径）。
func TestPostgresPreparedStatements(t *testing.T) {
	st, _ := testPostgres(t)
	stmt, err := st.DB.Prepare(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,datetime('now'))`)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	res, err := stmt.Exec("it_prep", "test", "t", "", "")
	stmt.Close()
	if err != nil {
		t.Fatalf("prepared exec: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil || id <= 0 {
		t.Fatalf("prepared LastInsertId = %d, %v", id, err)
	}
	defer st.DB.Exec(`DELETE FROM admin_audit WHERE id=?`, id)

	// prepared 查询 + 参数
	q, err := st.DB.Prepare(`SELECT COUNT(1) FROM admin_audit WHERE id=? AND action=?`)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	var n int
	if err := q.QueryRow(id, "test").Scan(&n); err != nil {
		t.Fatalf("prepared query: %v", err)
	}
	if n != 1 {
		t.Fatalf("prepared query count = %d", n)
	}
}

// TestPostgresAnalyticsPipeline 真实业务 SQL：事件摄取（json_set）→ ETL（json_group_object、
// date(?,'+1 day')、INSERT OR IGNORE ... SELECT、事务内 LastInsertId）→ 漏斗/聚合。
func TestPostgresAnalyticsPipeline(t *testing.T) {
	st, _ := testPostgres(t)
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	acc := "it_etl_acc"
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM fact_user_day WHERE account_id=?`,
			`DELETE FROM fact_feature_day WHERE account_id=?`,
			`DELETE FROM fact_event WHERE account_id=?`,
			`DELETE FROM fact_llm_call WHERE account_id=?`,
			`DELETE FROM fact_revenue WHERE account_id=?`,
			`DELETE FROM dim_account WHERE account_id=?`,
			`DELETE FROM accounts WHERE id=?`,
			`DELETE FROM job_runs WHERE date=? AND job='daily_agg'`,
			`DELETE FROM fact_store_download WHERE platform=?`,
		} {
			_, _ = st.DB.Exec(q, acc)
		}
		_, _ = st.DB.Exec(`DELETE FROM fact_store_download WHERE platform=?`, "it_platform")
	}
	cleanup()
	defer cleanup()

	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)`,
		acc, "it-etl@test.example", now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	if err := analytics.Ingest(st.DB, analytics.EventInput{EventName: "app_open", AccountID: acc, OccurredAt: now}); err != nil {
		t.Fatalf("ingest app_open: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := analytics.Record(st.DB, acc, "server", "feature_used", map[string]any{"feature": "brag_coach"}, now); err != nil {
			t.Fatalf("record feature_used: %v", err)
		}
	}
	if err := analytics.Record(st.DB, acc, "server", "brag_created", nil, now); err != nil {
		t.Fatalf("record brag_created: %v", err)
	}

	// json_set 累加（analytics.Record → UPDATE fact_user_day ... json_set）
	var featJSON string
	if err := st.DB.QueryRow(`SELECT features_used_json FROM fact_user_day WHERE date=? AND account_id=?`, day, acc).Scan(&featJSON); err != nil {
		t.Fatalf("read features_used_json: %v", err)
	}
	var cnt float64
	if err := st.DB.QueryRow(`SELECT CAST(json_extract(?, '$.'||?) AS REAL)`, featJSON, "brag_coach").Scan(&cnt); err != nil {
		t.Fatalf("json_extract features: %v", err)
	}
	if cnt != 2 {
		t.Fatalf("features_used_json counter = %v, want 2 (%s)", cnt, featJSON)
	}

	// ON CONFLICT(date,platform,country) DO UPDATE
	if err := analytics.RecordStoreDownload(st.DB, day, "it_platform", "US", 5); err != nil {
		t.Fatalf("store download: %v", err)
	}
	if err := analytics.RecordStoreDownload(st.DB, day, "it_platform", "US", 9); err != nil {
		t.Fatalf("store download upsert: %v", err)
	}
	var downloads int
	if err := st.DB.QueryRow(`SELECT downloads FROM fact_store_download WHERE date=? AND platform=? AND country=?`, day, "it_platform", "US").Scan(&downloads); err != nil {
		t.Fatalf("read store download: %v", err)
	}
	if downloads != 9 {
		t.Fatalf("ON CONFLICT DO UPDATE didn't update: %d", downloads)
	}

	// ETL：事务 + LastInsertId（job_runs）+ 大 CTE + json_group_object + date()
	counts, err := analytics.RunETL(st.DB, day)
	if err != nil {
		t.Fatalf("RunETL: %v", err)
	}
	if counts["fact_user_day"] < 1 || counts["agg_funnel_daily"] < 1 {
		t.Fatalf("ETL counts: %v", counts)
	}
	var features string
	if err := st.DB.QueryRow(`SELECT features_used_json FROM fact_user_day WHERE date=? AND account_id=?`, day, acc).Scan(&features); err != nil {
		t.Fatalf("ETL fact_user_day: %v", err)
	}
	if !strings.Contains(features, "brag_coach") {
		t.Fatalf("ETL features_used_json = %q", features)
	}
	var status string
	if err := st.DB.QueryRow(`SELECT status FROM job_runs WHERE date=? AND job='daily_agg' ORDER BY id DESC LIMIT 1`, day).Scan(&status); err != nil {
		t.Fatalf("job_runs: %v", err)
	}
	if status != "done" {
		t.Fatalf("job_runs.status = %q, want done (tx LastInsertId/update path)", status)
	}
	var steps int
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM agg_funnel_daily WHERE date=?`, day).Scan(&steps); err != nil || steps < 12 {
		t.Fatalf("agg_funnel_daily steps = %d, %v", steps, err)
	}
}

// TestPostgresTimelinePage 六源 UNION（?1..?4 编号占位符、子查询别名、json_extract、|| 拼接）。
func TestPostgresTimelinePage(t *testing.T) {
	st, _ := testPostgres(t)
	now := time.Now().UTC()
	acc := "it_timeline_acc"
	_, _ = st.DB.Exec(`DELETE FROM work_events WHERE account_id=?`, acc)
	defer st.DB.Exec(`DELETE FROM work_events WHERE account_id=?`, acc)
	if _, err := st.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,dedup_hash,created_at)
		VALUES(?,?,?,?,?,?,?)`, "we_it_timeline", acc, now.Format(time.RFC3339), now.Format(time.RFC3339),
		"timeline 测试随记", "itdh1", now.Format(time.RFC3339)); err != nil {
		t.Fatalf("insert work_event: %v", err)
	}
	events, _, err := st.TimelinePage(acc, now.Add(24*time.Hour).Format(time.RFC3339), "", 7)
	if err != nil {
		t.Fatalf("TimelinePage: %v", err)
	}
	var found bool
	for _, e := range events {
		if e.ID == "we_it_timeline" {
			found = true
			if e.Kind != "capture" {
				t.Fatalf("timeline event kind = %q, want capture", e.Kind)
			}
		}
	}
	if !found {
		t.Fatalf("timeline missing inserted capture event (got %d events)", len(events))
	}
}

// TestPostgresRuntimeWorkflowTables httpapi.ensureModelTables 的运行时 DDL/DML 原样在 PG 上执行
// （hasColumn 的 PRAGMA table_info → information_schema、ALTER ADD COLUMN 幂等、INSERT..SELECT..LIMIT）。
func TestPostgresRuntimeWorkflowTables(t *testing.T) {
	st, _ := testPostgres(t)
	for _, q := range []string{
		`DROP TABLE IF EXISTS wf_node_models`,
		`DROP TABLE IF EXISTS wf_global_default`,
		`DROP TABLE IF EXISTS wf_models`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatalf("cleanup %q: %v", q, err)
		}
	}
	defer func() {
		for _, q := range []string{`DROP TABLE IF EXISTS wf_node_models`, `DROP TABLE IF EXISTS wf_global_default`, `DROP TABLE IF EXISTS wf_models`} {
			_, _ = st.DB.Exec(q)
		}
	}()

	ddl := []string{
		`CREATE TABLE IF NOT EXISTS wf_models (
			id TEXT PRIMARY KEY,name TEXT NOT NULL,provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL,base_url TEXT NOT NULL DEFAULT '',api_key_env TEXT NOT NULL DEFAULT '',
			temperature REAL NOT NULL DEFAULT 0.7,max_tokens INTEGER NOT NULL DEFAULT 2048,
			timeout_seconds INTEGER NOT NULL DEFAULT 60,enabled INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS wf_global_default (
			id INTEGER PRIMARY KEY CHECK (id=1),model_id TEXT NOT NULL DEFAULT '',updated_at TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS wf_node_models (
			node_id TEXT PRIMARY KEY,model_id TEXT NOT NULL,updated_at TEXT NOT NULL DEFAULT '')`,
	}
	for i, q := range ddl {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatalf("runtime DDL #%d: %v", i, err)
		}
	}
	if _, err := st.DB.Exec(`ALTER TABLE wf_models ADD COLUMN api_key TEXT NOT NULL DEFAULT ''`); err != nil {
		t.Fatalf("ALTER ADD COLUMN: %v", err)
	}
	// 等价 hasColumn：PRAGMA table_info 已映射到 information_schema
	rows, err := st.DB.Query(`PRAGMA table_info(wf_models)`)
	if err != nil {
		t.Fatalf("pragma: %v", err)
	}
	hasKey := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if name == "api_key" {
			hasKey = true
		}
	}
	rows.Close()
	if !hasKey {
		t.Fatal("hasColumn-equivalent did not see api_key after ALTER")
	}
	// 第二次 ALTER 必须幂等（IF NOT EXISTS）
	if _, err := st.DB.Exec(`ALTER TABLE wf_models ADD COLUMN api_key TEXT NOT NULL DEFAULT ''`); err != nil {
		t.Fatalf("second ALTER ADD COLUMN should be no-op: %v", err)
	}

	if _, err := st.DB.Exec(`INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,datetime('now'))`, "wm_glm53", "智谱 · GLM-5.3", "zhipu", "glm-5.3", "", "ZHIPU_API_KEY", 0.7, 0, 60, 1); err != nil {
		t.Fatalf("insert wf_models: %v", err)
	}
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO wf_node_models(node_id,model_id,updated_at)
		SELECT 'P1_REVIEW_EN', id, datetime('now') FROM wf_models
		WHERE enabled=1 AND model LIKE 'glm-5.3%' ORDER BY (model='glm-5.3') DESC, name LIMIT 1`); err != nil {
		t.Fatalf("insert..select..order by bool: %v", err)
	}
	var modelID string
	if err := st.DB.QueryRow(`SELECT model_id FROM wf_node_models WHERE node_id=?`, "P1_REVIEW_EN").Scan(&modelID); err != nil {
		t.Fatalf("node binding: %v", err)
	}
	if modelID != "wm_glm53" {
		t.Fatalf("node binding = %q", modelID)
	}
	// 重复执行不报错（INSERT OR IGNORE）
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO wf_node_models(node_id,model_id,updated_at)
		SELECT 'P1_REVIEW_EN', id, datetime('now') FROM wf_models
		WHERE enabled=1 AND model LIKE 'glm-5.3%' ORDER BY (model='glm-5.3') DESC, name LIMIT 1`); err != nil {
		t.Fatalf("repeat insert or ignore: %v", err)
	}
}

// TestPostgresConcurrentMigrate ACA 多副本同时冷启动：pg_advisory_xact_lock + 锁内重读版本，
// 保证迁移只执行一次、不重复写 schema_migrations、不因并发 DDL 报错。
func TestPostgresConcurrentMigrate(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_URL"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping concurrency test")
	}
	st, _ := testPostgres(t)
	// 清空版本表，强制下一次 Open 重跑全部迁移（DDL 必须幂等）。
	if _, err := st.DB.Exec(`DELETE FROM schema_migrations`); err != nil {
		t.Fatalf("reset schema_migrations: %v", err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Open("", WithDriver(DriverPostgres), WithDSN(dsn))
			if err == nil {
				s.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent open: %v", err)
		}
	}
	var v, n int
	if err := st.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if v != len(migrations) || n != len(migrations) {
		t.Fatalf("after concurrent migrations: version=%d rows=%d, want %d/%d", v, n, len(migrations), len(migrations))
	}
}
