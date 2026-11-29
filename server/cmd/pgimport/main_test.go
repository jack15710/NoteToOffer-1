package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"pivotpath/server/internal/store"
)

// TestSelectTablesAndHelpers 纯函数单测（无需数据库）。
func TestSelectTablesAndHelpers(t *testing.T) {
	all := []string{"accounts", "kv", "wf_models"}
	got, err := selectTables(all, "")
	if err != nil || len(got) != 3 {
		t.Fatalf("select all: %v %v", got, err)
	}
	got, err = selectTables(all, "KV, wf_models")
	if err != nil || len(got) != 2 || got[0] != "kv" || got[1] != "wf_models" {
		t.Fatalf("select case-insensitive: %v %v", got, err)
	}
	if _, err := selectTables(all, "nosuch"); err == nil {
		t.Fatal("unknown table must error and list available tables")
	}
	if _, err := selectTables(all, ","); err == nil {
		t.Fatal("empty selection must error")
	}

	common, only := intersectCols([]string{"id", "a", "b"}, []string{"ID", "b", "c"})
	if strings.Join(common, ",") != "id,b" || strings.Join(only, ",") != "a" {
		t.Fatalf("intersectCols: common=%v only=%v", common, only)
	}

	// checksum 行编码必须稳定、区分 NULL/空串/类型
	a := encodeRow([]any{nil, "", int64(1), 1.5, "x"})
	b := encodeRow([]any{nil, "", int64(1), 1.5, "x"})
	c := encodeRow([]any{nil, "", int64(2), 1.5, "x"})
	if string(a) != string(b) {
		t.Fatal("encodeRow must be deterministic")
	}
	if string(a) == string(c) {
		t.Fatal("encodeRow must distinguish values")
	}
}

// TestImportSkipsMissingTargetTable fresh PG（server 未启动）缺 wf_* 运行时表时：
// 跳过该表而不是失败；其余表正常导入；-truncate 只清空存在的表。
func TestImportSkipsMissingTargetTable(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_URL"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping pgimport integration test")
	}
	ctx := context.Background()
	pg, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open pg: %v", err)
	}
	defer pg.Close()

	// 自建目标表（不动业务表），同时验证"存在的表正常导入 + checksum"
	const targetTable = "zz_pgimport_target"
	const missingTable = "zz_pgimport_runtime"
	_, _ = pg.ExecContext(ctx, `DROP TABLE IF EXISTS `+targetTable)
	if _, err := pg.ExecContext(ctx, `CREATE TABLE `+targetTable+` (id TEXT PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatalf("create target table: %v", err)
	}
	defer func() { _, _ = pg.ExecContext(ctx, `DROP TABLE IF EXISTS `+targetTable) }()

	dir := t.TempDir()
	sqlitePath := filepath.Join(dir, "src.db")
	st, err := store.Open(sqlitePath)
	if err != nil {
		t.Fatalf("create sqlite source: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, q := range []string{
		`INSERT INTO kv(key,value) VALUES('zz_pgimport_k1','v1')`,
		`INSERT INTO kv(key,value) VALUES('zz_pgimport_k2','中文 ✓')`,
		`CREATE TABLE ` + targetTable + ` (id TEXT PRIMARY KEY, v TEXT)`,
		`INSERT INTO ` + targetTable + `(id,v) VALUES('t1','a'),('t2','b'),('t3','c')`,
		// 模拟 server 运行时才创建的表：SQLite 有、fresh PG 没有
		`CREATE TABLE ` + missingTable + ` (id TEXT PRIMARY KEY, v TEXT)`,
		`INSERT INTO ` + missingTable + `(id,v) VALUES('m1','x')`,
		`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('zz_imp_acc','zz-import@test.example','` + now + `','` + now + `')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatalf("seed sqlite %q: %v", q, err)
		}
	}
	st.Close()

	_, _ = pg.ExecContext(ctx, `DELETE FROM kv WHERE key LIKE 'zz\_pgimport\_k%' ESCAPE '\'`)
	_, _ = pg.ExecContext(ctx, `DELETE FROM accounts WHERE id='zz_imp_acc'`)
	defer func() {
		_, _ = pg.ExecContext(ctx, `DELETE FROM kv WHERE key LIKE 'zz\_pgimport\_k%' ESCAPE '\'`)
		_, _ = pg.ExecContext(ctx, `DELETE FROM accounts WHERE id='zz_imp_acc'`)
	}()

	// 1) 存在表 + 缺失运行时表同批：缺失表 skip，不失败
	if err := run(sqlitePath, dsn, false, true, targetTable+","+missingTable, 50, 2*time.Minute); err != nil {
		t.Fatalf("import with missing runtime table must not fail: %v", err)
	}
	var n int
	if err := pg.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+targetTable).Scan(&n); err != nil || n != 3 {
		t.Fatalf("target table rows = %d, %v (want 3)", n, err)
	}
	var reg sql.NullString
	if err := pg.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, missingTable).Scan(&reg); err != nil {
		t.Fatal(err)
	}
	if reg.Valid {
		t.Fatalf("missing runtime table %q must not be created by pgimport", missingTable)
	}

	// 2) 仅缺失表 + -truncate：应空跑成功（不生成 TRUNCATE 语句、不失败）
	if err := run(sqlitePath, dsn, false, true, missingTable, 50, 2*time.Minute); err != nil {
		t.Fatalf("truncate with missing-only table must not fail: %v", err)
	}

	// 3) 普通表（kv）不带 truncate 导入 + 清理
	if err := run(sqlitePath, dsn, false, false, "kv", 50, 2*time.Minute); err != nil {
		t.Fatalf("import kv: %v", err)
	}
	if err := pg.QueryRowContext(ctx, `SELECT COUNT(*) FROM kv WHERE key LIKE 'zz\_pgimport\_k%' ESCAPE '\'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("kv rows = %d, %v (want 2)", n, err)
	}

	// 4) dry-run 对缺失表只报告、不失败
	if err := run(sqlitePath, dsn, true, false, missingTable, 50, 2*time.Minute); err != nil {
		t.Fatalf("dry-run with missing table must not fail: %v", err)
	}

	// 5) 重跑 target：ON CONFLICT DO NOTHING 幂等，仍是 3 行
	if err := run(sqlitePath, dsn, false, false, targetTable, 50, 2*time.Minute); err != nil {
		t.Fatalf("re-run target: %v", err)
	}
	if err := pg.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+targetTable).Scan(&n); err != nil || n != 3 {
		t.Fatalf("target after re-run = %d, %v", n, err)
	}
}
