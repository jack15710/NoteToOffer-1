package pgcompat

import (
	"strings"
	"testing"
)

const testDDL = `
CREATE TABLE IF NOT EXISTS accounts (
        id            TEXT PRIMARY KEY,
        email         TEXT NOT NULL UNIQUE,
        created_at    TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS kv (
        key   TEXT PRIMARY KEY,
        value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS admin_audit (
        id          INTEGER PRIMARY KEY AUTOINCREMENT,
        admin_id    TEXT NOT NULL,
        action      TEXT NOT NULL,
        target      TEXT NOT NULL,
        before_json TEXT NOT NULL DEFAULT '',
        after_json  TEXT NOT NULL DEFAULT '',
        created_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS resume_units (
        snapshot_id TEXT NOT NULL,
        id          TEXT NOT NULL,
        seq         INTEGER NOT NULL DEFAULT 0,
        section     TEXT NOT NULL DEFAULT '',
        kind        TEXT NOT NULL DEFAULT '',
        text        TEXT NOT NULL DEFAULT '',
        parent_id   TEXT NOT NULL DEFAULT '',
        PRIMARY KEY(snapshot_id, id)
);
CREATE TABLE IF NOT EXISTS content_performance (
        id TEXT PRIMARY KEY,
        platform TEXT NOT NULL DEFAULT '',
        window TEXT NOT NULL DEFAULT '24h',
        impressions INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_email ON accounts(email);
`

func newTestRewriter(t *testing.T) *Rewriter {
	t.Helper()
	return NewRewriter(testDDL)
}

func mustRewrite(t *testing.T, rw *Rewriter, sql string) Result {
	t.Helper()
	res, err := rw.Rewrite(sql)
	if err != nil {
		t.Fatalf("rewrite failed: %v\nSQL: %s", err, sql)
	}
	return res
}

func TestRewritePlaceholders(t *testing.T) {
	rw := newTestRewriter(t)
	cases := []struct{ in, want string }{
		{`SELECT * FROM accounts WHERE id=? AND email=?`, `$1`},
		{`SELECT '?' AS q, id FROM accounts WHERE id=?`, `$1`},
		{"SELECT ? /* ? */ FROM kv WHERE key=?", `$1`},
		{`SELECT * FROM accounts WHERE a=?1 AND b=?2 AND c=?1`, `$1`},
		{`SELECT * FROM kv WHERE value LIKE '%?%' AND key=?`, `$1`},
	}
	for _, c := range cases {
		got := mustRewrite(t, rw, c.in).SQL
		if !strings.Contains(got, c.want) {
			t.Errorf("rewrite(%q) = %q, want contains %q", c.in, got, c.want)
		}
	}
	// 字符串里的 ? 不能改，也不能计入编号
	got := mustRewrite(t, rw, `SELECT * FROM kv WHERE value='? ?' AND key=?`).SQL
	if !strings.Contains(got, `value='? ?'`) || !strings.Contains(got, "key=$1") {
		t.Fatalf("string literal ? must be preserved and not numbered: %q", got)
	}
	// 注释里的 ? 不能改
	got = mustRewrite(t, rw, "SELECT 1 -- what?\nFROM kv WHERE key=?").SQL
	if !strings.Contains(got, "-- what?") || !strings.Contains(got, "key=$1") {
		t.Fatalf("comment ? must be preserved: %q", got)
	}
	// 编号占位符保持编号
	got = mustRewrite(t, rw, `SELECT * FROM accounts WHERE a=?1 AND b=?2 AND c=?1`).SQL
	if !strings.Contains(got, "a=$1") || !strings.Contains(got, "b=$2") || !strings.Contains(got, "c=$1") {
		t.Fatalf("numbered placeholders: %q", got)
	}
}

func TestRewriteInsertOrIgnore(t *testing.T) {
	rw := newTestRewriter(t)
	got := mustRewrite(t, rw, `INSERT OR IGNORE INTO kv(key, value) VALUES(?,?)`).SQL
	want := `INSERT INTO kv(key, value) VALUES($1,$2) ON CONFLICT DO NOTHING`
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}

	got = mustRewrite(t, rw, `INSERT OR IGNORE INTO kv(key,value) VALUES(?,?);`).SQL
	if !strings.HasSuffix(got, `ON CONFLICT DO NOTHING;`) {
		t.Fatalf("trailing semicolon handling: %q", got)
	}

	// INSERT ... SELECT + ORDER BY/LIMIT 也要能追加
	got = mustRewrite(t, rw, `INSERT OR IGNORE INTO kv(key,value)
		SELECT 'k_'||id, datetime('now') FROM accounts WHERE email LIKE '%x%' ORDER BY created_at DESC LIMIT 1`).SQL
	if !strings.HasSuffix(strings.TrimSpace(got), "ON CONFLICT DO NOTHING") {
		t.Fatalf("INSERT..SELECT missing ON CONFLICT: %q", got)
	}
	if !strings.Contains(got, "sqlite_datetime(now()::text)") {
		t.Fatalf("datetime rewrite missing: %q", got)
	}
	if !strings.Contains(got, "LIMIT 1 ON CONFLICT DO NOTHING") {
		t.Fatalf("ON CONFLICT must follow LIMIT: %q", got)
	}
	if strings.Contains(got, "ON CONFLICT DO NOTHING ON CONFLICT") {
		t.Fatalf("double append: %q", got)
	}
}

func TestRewriteInsertOrReplace(t *testing.T) {
	rw := newTestRewriter(t)

	got := mustRewrite(t, rw, `INSERT OR REPLACE INTO kv(key, value) VALUES(?,?)`).SQL
	want := `INSERT INTO kv (key, value) VALUES($1,$2) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}

	// 复合主键 + 全部列
	got = mustRewrite(t, rw, `INSERT OR REPLACE INTO resume_units(snapshot_id,id,seq,section,kind,text,parent_id) VALUES(?,?,?,?,?,?,?)`).SQL
	if !strings.Contains(got, `ON CONFLICT (snapshot_id, id) DO UPDATE SET seq=EXCLUDED.seq`) {
		t.Fatalf("composite pk upsert: %q", got)
	}

	// 只有主键列 → DO NOTHING
	got = mustRewrite(t, rw, `INSERT OR REPLACE INTO kv(key) VALUES(?)`).SQL
	if !strings.Contains(got, `ON CONFLICT (key) DO NOTHING`) {
		t.Fatalf("pk-only upsert: %q", got)
	}

	// 未知表 → 明确错误
	if _, err := rw.Rewrite(`INSERT OR REPLACE INTO nosuch(key,value) VALUES(?,?)`); err == nil {
		t.Fatal("expected error for unknown table")
	} else if !strings.Contains(err.Error(), "nosuch") {
		t.Fatalf("error should name the table: %v", err)
	}

	// 省略主键列 → 明确错误
	if _, err := rw.Rewrite(`INSERT OR REPLACE INTO kv(value) VALUES(?)`); err == nil {
		t.Fatal("expected error for missing pk column")
	}

	// 无列清单 → 明确错误
	if _, err := rw.Rewrite(`INSERT OR REPLACE INTO kv VALUES(?,?)`); err == nil {
		t.Fatal("expected error for missing column list")
	}
}

func TestRewriteDDL(t *testing.T) {
	rw := newTestRewriter(t)
	in := `CREATE TABLE IF NOT EXISTS demo (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		score REAL NOT NULL DEFAULT 0,
		payload BLOB,
		window TEXT NOT NULL DEFAULT '24h',
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	);`
	got := mustRewrite(t, rw, in).SQL
	for _, want := range []string{
		`id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY`,
		`score DOUBLE PRECISION NOT NULL DEFAULT 0`,
		`payload BYTEA`,
		`"window" TEXT NOT NULL DEFAULT '24h'`,
		`DEFAULT (sqlite_datetime(now()::text))`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("DDL missing %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"AUTOINCREMENT", "INTEGER", "REAL", "BLOB"} {
		if strings.Contains(got, bad) {
			t.Errorf("DDL still contains %q:\n%s", bad, got)
		}
	}

	// ALTER TABLE ADD COLUMN 幂等
	got = mustRewrite(t, rw, `ALTER TABLE accounts ADD COLUMN device_id TEXT NOT NULL DEFAULT ''`).SQL
	if !strings.Contains(got, "ADD COLUMN IF NOT EXISTS device_id") {
		t.Fatalf("alter add column: %q", got)
	}
	// 已带 IF NOT EXISTS 不重复加
	got2 := mustRewrite(t, rw, got).SQL
	if strings.Count(got2, "IF NOT EXISTS") != 1 {
		t.Fatalf("alter idempotency: %q", got2)
	}

	// 二次重写已转换 DDL 应稳定（幂等）
	again := mustRewrite(t, rw, got).SQL
	if again != got {
		t.Fatalf("DDL rewrite not idempotent:\nfirst: %s\nsecond: %s", got, again)
	}
}

func TestRewritePragma(t *testing.T) {
	rw := newTestRewriter(t)
	got := mustRewrite(t, rw, `PRAGMA table_info(work_events)`).SQL
	for _, want := range []string{"information_schema.columns", `table_name = 'work_events'`, "dflt_value", "notnull"} {
		if !strings.Contains(got, want) {
			t.Errorf("pragma table_info missing %q:\n%s", want, got)
		}
	}
	if !strings.HasPrefix(got, "SELECT") {
		t.Fatalf("pragma table_info should become SELECT: %q", got)
	}
	for _, p := range []string{`PRAGMA journal_mode=WAL`, `PRAGMA busy_timeout=5000`, `PRAGMA foreign_keys=ON`} {
		if got := mustRewrite(t, rw, p).SQL; got != "SELECT 1" {
			t.Errorf("pragma %q = %q, want SELECT 1", p, got)
		}
	}
}

func TestRewriteDateFunctions(t *testing.T) {
	rw := newTestRewriter(t)
	cases := []struct{ in, want string }{
		{`SELECT datetime('now')`, `sqlite_datetime(now()::text)`},
		{`SELECT datetime('now','-14 days')`, `sqlite_datetime_mod(sqlite_datetime(now()::text), ('-14 days')::text)`},
		{`SELECT datetime(created_at)`, `sqlite_datetime((created_at)::text)`},
		{`SELECT date('now','localtime')`, `sqlite_date_mod(sqlite_date(now()::text), ('localtime')::text)`},
		{`SELECT date('now', ?)`, `sqlite_date_mod(sqlite_date(now()::text), ($1)::text)`},
		{`SELECT date(?,'+1 day')`, `sqlite_date_mod(sqlite_date(($1)::text), ('+1 day')::text)`},
		{`SELECT date(substr(a.created_at,1,10), ?)`, `sqlite_date_mod(sqlite_date((substr(a.created_at,1,10))::text), ($1)::text)`},
		{`SELECT julianday(done_at)`, `sqlite_julianday((done_at)::text)`},
		{`SELECT substr(datetime('now'),1,10)`, `substr(sqlite_datetime(now()::text),1,10)`},
	}
	for _, c := range cases {
		got := mustRewrite(t, rw, c.in).SQL
		if !strings.Contains(got, c.want) {
			t.Errorf("rewrite(%q) = %q, want contains %q", c.in, got, c.want)
		}
	}
	// julianday 差值语义（*1440 分钟）保持
	got := mustRewrite(t, rw, `SELECT COALESCE(AVG((julianday(done_at)-julianday(created_at))*1440.0),0)`).SQL
	if !strings.Contains(got, "sqlite_julianday((done_at)::text)") || !strings.Contains(got, "sqlite_julianday((created_at)::text)") {
		t.Fatalf("julianday diff: %q", got)
	}
}

func TestRewriteLikeRowidAndScalarMax(t *testing.T) {
	rw := newTestRewriter(t)
	got := mustRewrite(t, rw, `SELECT id FROM accounts WHERE email LIKE 'Stripe%' ORDER BY created_at DESC, rowid DESC LIMIT 1`).SQL
	if !strings.Contains(got, "email ILIKE 'Stripe%'") {
		t.Fatalf("LIKE→ILIKE: %q", got)
	}
	if !strings.Contains(got, "created_at DESC, ctid DESC") {
		t.Fatalf("rowid→ctid: %q", got)
	}
	// 字符串里的 LIKE/rowid 不能被改
	got = mustRewrite(t, rw, `SELECT 'LIKE rowid' FROM kv WHERE value=?`).SQL
	if !strings.Contains(got, "'LIKE rowid'") {
		t.Fatalf("string LIKE/rowid changed: %q", got)
	}
	// 别名列 rowid
	got = mustRewrite(t, rw, `SELECT id FROM accounts h ORDER BY h.rowid DESC`).SQL
	if !strings.Contains(got, "h.ctid DESC") {
		t.Fatalf("qualified rowid: %q", got)
	}
	// 标量 max → GREATEST；聚合 max 不变
	got = mustRewrite(t, rw, `UPDATE kv SET value=MAX(value,80) WHERE key=?`).SQL
	if !strings.Contains(got, "GREATEST(value, 80)") {
		t.Fatalf("scalar max: %q", got)
	}
	got = mustRewrite(t, rw, `SELECT MAX(version) FROM accounts`).SQL
	if !strings.Contains(got, "MAX(version)") {
		t.Fatalf("aggregate max must stay: %q", got)
	}
	// NOT LIKE
	got = mustRewrite(t, rw, `SELECT id FROM accounts WHERE email NOT LIKE '%x%'`).SQL
	if !strings.Contains(got, "NOT ILIKE '%x%'") {
		t.Fatalf("NOT LIKE: %q", got)
	}
}

func TestRewriteReservedIdent(t *testing.T) {
	rw := newTestRewriter(t)
	got := mustRewrite(t, rw, `SELECT platform, window FROM content_performance WHERE window=?`).SQL
	if strings.Count(got, `"window"`) != 2 {
		t.Fatalf("window should be quoted twice: %q", got)
	}
	if !strings.Contains(got, `"window"=$1`) {
		t.Fatalf("window placeholder: %q", got)
	}
	// 字符串里的 window 不动
	got = mustRewrite(t, rw, `SELECT 'window' FROM content_performance`).SQL
	if !strings.Contains(got, "'window'") || strings.Contains(got, `'"window"'`) {
		t.Fatalf("string window changed: %q", got)
	}
}

func TestRewriteIdentityReturning(t *testing.T) {
	rw := newTestRewriter(t)
	res := mustRewrite(t, rw, `INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at) VALUES(?,?,?,?,?,?)`)
	if res.LastInsertIDColumn != "id" {
		t.Fatalf("LastInsertIDColumn = %q, want id", res.LastInsertIDColumn)
	}
	if !strings.HasSuffix(strings.TrimSpace(res.SQL), `RETURNING "id"`) {
		t.Fatalf("missing RETURNING: %q", res.SQL)
	}
	// 非自增表不追加
	res = mustRewrite(t, rw, `INSERT INTO accounts(id,email,created_at) VALUES(?,?,?)`)
	if res.LastInsertIDColumn != "" || strings.Contains(res.SQL, "RETURNING") {
		t.Fatalf("plain insert should not get RETURNING: %+v", res)
	}
	// 已有 ON CONFLICT 不追加
	res = mustRewrite(t, rw, `INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING`)
	if res.LastInsertIDColumn != "" {
		t.Fatalf("ON CONFLICT insert must not get RETURNING: %+v", res)
	}
	// 已有 RETURNING 不重复
	res = mustRewrite(t, rw, `INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at) VALUES(?,?,?,?,?,?) RETURNING id`)
	if res.LastInsertIDColumn != "" || strings.Count(strings.ToUpper(res.SQL), "RETURNING") != 1 {
		t.Fatalf("existing RETURNING duplicated: %+v", res)
	}
	// 分号位置
	res = mustRewrite(t, rw, `INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at) VALUES(?,?,?,?,?,?);`)
	if !strings.HasSuffix(res.SQL, `RETURNING "id";`) {
		t.Fatalf("RETURNING before semicolon: %q", res.SQL)
	}
}

func TestRewriteRawMarker(t *testing.T) {
	rw := newTestRewriter(t)
	in := "-- pgcompat:raw\nCREATE OR REPLACE FUNCTION f() RETURNS int LANGUAGE sql AS $$ SELECT 1 WHERE true $$;"
	res := mustRewrite(t, rw, in)
	if res.SQL != in {
		t.Fatalf("raw marker should bypass rewriting:\n got: %s\nwant: %s", res.SQL, in)
	}
}

func TestRewriteMigrationsDDL(t *testing.T) {
	// 由 store 包注入真实 migrations（见 store/postgres_test.go）；此处用测试 DDL 验证
	// 多语句 DDL 全量转换与幂等。
	rw := newTestRewriter(t)
	out := mustRewrite(t, rw, testDDL)
	for _, bad := range []string{"AUTOINCREMENT", "BLOB", " REAL ", "rowid"} {
		if strings.Contains(out.SQL, bad) {
			t.Fatalf("migrations DDL still contains %q:\n%s", bad, out.SQL)
		}
	}
	again := mustRewrite(t, rw, out.SQL)
	if again.SQL != out.SQL {
		t.Fatalf("migrations DDL rewrite not idempotent:\nfirst: %s\nsecond: %s", out.SQL, again.SQL)
	}
}

func TestSchemaParsing(t *testing.T) {
	s := NewSchema()
	s.AddDDL(testDDL)
	if got := s.Lookup("admin_audit"); got == nil || got.Identity != "id" {
		t.Fatalf("admin_audit identity: %+v", got)
	}
	if got := s.Lookup("resume_units"); got == nil || len(got.PK) != 2 || got.PK[0] != "snapshot_id" || got.PK[1] != "id" {
		t.Fatalf("resume_units pk: %+v", got)
	}
	if got := s.Lookup("kv"); got == nil || len(got.PK) != 1 || got.PK[0] != "key" {
		t.Fatalf("kv pk: %+v", got)
	}
	if got := s.Lookup("accounts"); got == nil || len(got.PK) != 1 || got.PK[0] != "id" {
		t.Fatalf("accounts pk: %+v", got)
	}
	if got := s.Lookup("accounts"); !got.HasUnique([]string{"email"}) {
		t.Fatalf("accounts.email should be unique: %+v", got)
	}
	// 唯一索引解析
	s2 := NewSchema()
	s2.AddDDL(`CREATE UNIQUE INDEX IF NOT EXISTS idx_membership ON school_memberships(account_id, school_id);`)
	tb := s2.Lookup("school_memberships")
	if tb == nil || !tb.HasUnique([]string{"school_id", "account_id"}) {
		t.Fatalf("unique index not parsed: %+v", tb)
	}
	// ALTER TABLE ADD COLUMN 补列
	s2.AddDDL(`ALTER TABLE school_memberships ADD COLUMN role TEXT NOT NULL DEFAULT 'member';`)
	if tb := s2.Lookup("school_memberships"); len(tb.Columns) != 1 || tb.Columns[0] != "role" {
		t.Fatalf("alter add column: %+v", tb)
	}
}

func TestEmptyAndComments(t *testing.T) {
	rw := newTestRewriter(t)
	if got := mustRewrite(t, rw, "   \n\t ").SQL; strings.TrimSpace(got) != "" {
		t.Fatalf("empty SQL changed: %q", got)
	}
	got := mustRewrite(t, rw, "-- leading comment\nSELECT 1").SQL
	if !strings.Contains(got, "leading comment") || !strings.Contains(got, "SELECT 1") {
		t.Fatalf("leading comment lost: %q", got)
	}
}

func TestRewriteRoundAndJsonPath(t *testing.T) {
	rw := newTestRewriter(t)
	got := mustRewrite(t, rw, `SELECT ROUND(SUM(cost_usd), 2) FROM kv`).SQL
	if !strings.Contains(got, `ROUND(CAST(SUM(cost_usd) AS NUMERIC), 2)`) {
		t.Fatalf("round(double,int) rewrite: %q", got)
	}
	// 单参数 round 保持原样（PG 有 round(double)）
	got = mustRewrite(t, rw, `SELECT ROUND(assisted_avg) FROM kv`).SQL
	if !strings.Contains(got, "ROUND(assisted_avg)") {
		t.Fatalf("single-arg round must stay: %q", got)
	}
	// JSON 路径字符串里的 $ / . 不能被占位符/函数重写破坏
	got = mustRewrite(t, rw, `SELECT '$.'||? , json_extract(value,'$.summary') FROM kv`).SQL
	if !strings.Contains(got, `'$.'||$1`) || !strings.Contains(got, `json_extract(value,'$.summary')`) {
		t.Fatalf("json path handling: %q", got)
	}
}
