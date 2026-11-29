// pgimport — SQLite → PostgreSQL 数据迁移工具（PivotPath v7.1，Neon 灰度用）。
//
// 行为：
//  1. 连 SQLite（只读）；列出用户表；按外键依赖做拓扑排序（父表先导入）。
//  2. 连 PostgreSQL；先跑 schema 迁移（复用 server/internal/store 的 migrations 与
//     PostgreSQL 方言重写），幂等。
//  3. 单事务按表导入（INSERT ... ON CONFLICT DO NOTHING，可安全重跑）；
//     任何 SQL 失败 → 整个事务回滚，目标库保持导入前状态。
//  4. 每表行数 + SHA-256 行级 checksum（源/目标双方同口径），关键表不一致即失败。
//  5. -truncate 先清空所选表（同事务，失败回滚）；-dry-run 只读演练，不写目标库。
//
// 用法：
//
//	pgimport -sqlite data/pivotpath.db -pg "$DATABASE_URL"
//	pgimport -sqlite data/pivotpath.db -pg "$DATABASE_URL" -dry-run
//	pgimport -sqlite data/pivotpath.db -pg "$DATABASE_URL" -truncate -tables accounts,kv
//
// 部署顺序（ACA + Neon 灰度）：
//  1. 先启动一次 server（DB_DRIVER=postgres）→ 跑 migrations + 创建运行时表
//     （wf_models / wf_node_models / wf_global_default 由 httpapi.ensureModelTables 建）。
//  2. 停写 / 缩容后跑 pgimport 导入数据（-dry-run 先演练）。
//  3. 重启 / 滚动更新 server 生效。
//
// 若跳过第 1 步：missing 的运行时表打印 "skip missing target table" 并继续，不失败；
// 其余表照常导入。待 server 启动补齐运行时表后重跑 pgimport 即可
// （INSERT ... ON CONFLICT DO NOTHING，幂等可重入）。
//
// 注意：不删除/改名任何表；-truncate 只清空显式选择且目标库存在的表（默认全部用户表）。
package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"pivotpath/server/internal/store"
)

func main() {
	var (
		sqlitePath = flag.String("sqlite", "", "SQLite 数据库文件路径（只读打开）")
		pgDSN      = flag.String("pg", os.Getenv("DATABASE_URL"), "PostgreSQL/Neon DSN（默认读 DATABASE_URL）")
		dryRun     = flag.Bool("dry-run", false, "只演练：读取 SQLite 并检查目标库，不写任何数据/不建表")
		truncate   = flag.Bool("truncate", false, "导入前清空所选表（同事务；失败整体回滚）")
		tablesFlag = flag.String("tables", "", "只导入这些表（逗号分隔；默认全部用户表）")
		batch      = flag.Int("batch", 100, "多行 INSERT 每批行数")
		timeout    = flag.Duration("timeout", 30*time.Minute, "整体超时")
	)
	flag.Parse()

	if err := run(*sqlitePath, *pgDSN, *dryRun, *truncate, *tablesFlag, *batch, *timeout); err != nil {
		log.Fatalf("[pgimport] FAILED: %v", err)
	}
}

func run(sqlitePath, pgDSN string, dryRun, truncate bool, tablesFlag string, batch int, timeout time.Duration) error {
	if strings.TrimSpace(sqlitePath) == "" {
		return errors.New("-sqlite is required (path to the SQLite database file)")
	}
	if fi, err := os.Stat(sqlitePath); err != nil {
		return fmt.Errorf("sqlite file %q: %w", sqlitePath, err)
	} else if fi.IsDir() {
		return fmt.Errorf("sqlite path %q is a directory", sqlitePath)
	}
	if strings.TrimSpace(pgDSN) == "" {
		return errors.New("-pg is required (or set DATABASE_URL), e.g. postgres://...neon.tech/db?sslmode=require")
	}
	if batch <= 0 {
		batch = 100
	}
	if batch > 1000 {
		batch = 1000
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// ---- SQLite（只读）----
	sq, err := sql.Open("sqlite", "file:"+sqlitePath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}
	defer sq.Close()
	if err := sq.PingContext(ctx); err != nil {
		return fmt.Errorf("open sqlite %q: %w", sqlitePath, err)
	}

	allTables, err := listSQLiteTables(ctx, sq)
	if err != nil {
		return err
	}
	if len(allTables) == 0 {
		return fmt.Errorf("no user tables found in %s", sqlitePath)
	}
	selected, err := selectTables(allTables, tablesFlag)
	if err != nil {
		return err
	}
	ordered, err := orderByFK(ctx, sq, selected)
	if err != nil {
		return err
	}

	log.Printf("[pgimport] source=%s tables=%d selected=%d mode=%s", sqlitePath, len(allTables), len(ordered), modeLabel(dryRun, truncate))

	// ---- 源端概览（表/列/行数/checksum）----
	plans := make([]tablePlan, 0, len(ordered))
	var totalRows int64
	for _, tbl := range ordered {
		cols, err := sqliteColumns(ctx, sq, tbl)
		if err != nil {
			return err
		}
		n, sum, capped, err := tableFingerprint(ctx, sq, tbl, cols, 0)
		if err != nil {
			return fmt.Errorf("checksum sqlite.%s: %w", tbl, err)
		}
		if capped {
			log.Printf("[pgimport] WARN %s: >%d rows; per-row checksum truncated", tbl, maxChecksumRows)
		}
		plans = append(plans, tablePlan{name: tbl, srcCols: cols, srcCount: n, srcChecksum: sum})
		totalRows += n
	}

	// ---- dry-run：只检查目标库，不建表/不写数据 ----
	if dryRun {
		return dryRunReport(ctx, pgDSN, plans, totalRows, truncate)
	}

	// ---- 目标库：先 schema（store.Open 会跑 migrations + 兼容函数）----
	st, err := store.Open("", store.WithDriver(store.DriverPostgres), store.WithDSN(pgDSN))
	if err != nil {
		return fmt.Errorf("postgres open/migrate: %w", err)
	}
	defer st.Close()
	log.Printf("[pgimport] target postgres ready (%s)", store.DescribeDSN(pgDSN))

	// 目标库实际存在的表：migrations 建 161 张，wf_* 运行时表由 server 启动时创建。
	// fresh PG（server 还没启动过）会缺 wf_*：跳过并提示，不能让整批导入失败。
	targetTables, err := listPostgresTables(ctx, st.DB)
	if err != nil {
		return err
	}
	existing := make([]tablePlan, 0, len(plans))
	var skipped []tablePlan
	for _, p := range plans {
		if !targetTables[p.name] {
			skipped = append(skipped, p)
			continue
		}
		existing = append(existing, p)
	}
	plans = existing
	for _, p := range skipped {
		log.Printf("[pgimport] skip missing target table %q (%d source rows): runtime table? start the server once so workflow_models.go creates it, then re-run pgimport",
			p.name, p.srcCount)
	}
	if len(plans) == 0 {
		log.Printf("[pgimport] nothing to import: all %d selected table(s) are missing in PostgreSQL; start the server once, then re-run", len(skipped))
		return nil
	}

	// 目标端现有行数（决定是否可做 checksum 校验）
	preCount := map[string]int64{}
	for _, p := range plans {
		var n int64
		if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM `+quoteIdent(p.name)).Scan(&n); err != nil {
			return fmt.Errorf("count postgres.%s: %w", p.name, err)
		}
		preCount[p.name] = n
	}

	// ---- 单事务导入 ----
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if truncate {
		var quoted []string
		for _, p := range plans {
			quoted = append(quoted, quoteIdent(p.name))
		}
		stmt := "TRUNCATE TABLE " + strings.Join(quoted, ", ") + " RESTART IDENTITY"
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("truncate (all selected tables in one statement): %w\nhint: FK from an unselected table? pass -tables with all referencing tables or run without -truncate", err)
		}
		log.Printf("[pgimport] truncated %d table(s)", len(plans))
	}

	results := make([]importResult, 0, len(plans))
	for _, p := range plans {
		pgCols, err := postgresColumns(ctx, tx, p.name)
		if err != nil {
			return err
		}
		if len(pgCols) == 0 {
			return fmt.Errorf("target table %q not found in PostgreSQL after migrations", p.name)
		}
		cols, missing := intersectCols(p.srcCols, pgCols)
		if len(cols) == 0 {
			return fmt.Errorf("table %q: no common columns between SQLite and PostgreSQL", p.name)
		}
		if len(missing) > 0 {
			log.Printf("[pgimport] WARN %s: columns present in SQLite but not in PostgreSQL are skipped: %v", p.name, missing)
		}
		inserted, err := importTable(ctx, sq, tx, p.name, cols, batch)
		if err != nil {
			return fmt.Errorf("import %s: %w (transaction rolled back)", p.name, err)
		}
		if err := resetIdentity(ctx, tx, p.name); err != nil {
			return fmt.Errorf("reset identity for %s: %w (transaction rolled back)", p.name, err)
		}
		res := importResult{name: p.name, srcCount: p.srcCount, inserted: inserted}
		// checksum 只在"目标原本为空"或显式 -truncate 时有意义（否则目标有额外旧行）。
		if truncate || preCount[p.name] == 0 {
			n, sum, _, err := tableFingerprint(ctx, tx, p.name, cols, 0)
			if err != nil {
				return fmt.Errorf("checksum postgres.%s: %w", p.name, err)
			}
			res.pgCount, res.pgSum, res.verified = n, sum, true
			if n != p.srcCount {
				return fmt.Errorf("verification failed for %s: sqlite=%d rows, postgres=%d rows (transaction rolled back)", p.name, p.srcCount, n)
			}
			if sum != p.srcChecksum {
				return fmt.Errorf("verification failed for %s: checksum mismatch sqlite=%s postgres=%s (transaction rolled back)", p.name, shortSum(p.srcChecksum), shortSum(sum))
			}
		}
		results = append(results, res)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	committed = true

	// ---- 报告 ----
	var importedRows int64
	for _, r := range results {
		importedRows += r.srcCount
	}
	log.Printf("[pgimport] done: %d table(s), %d source rows", len(results), importedRows)
	fmt.Printf("\n%-34s %10s %10s %-10s %s\n", "table", "sqlite", "inserted", "verified", "checksum")
	for _, r := range results {
		v := "skipped(had rows)"
		sum := "-"
		if r.verified {
			v = "yes"
			sum = shortSum(r.pgSum)
		}
		fmt.Printf("%-34s %10d %10d %-10s %s\n", r.name, r.srcCount, r.inserted, v, sum)
	}
	if len(skipped) > 0 {
		fmt.Printf("\nskipped (target table missing; start the server once to create runtime tables, then re-run):\n")
		for _, p := range skipped {
			fmt.Printf("  %-34s %10d source rows\n", p.name, p.srcCount)
		}
		log.Printf("[pgimport] WARN skipped %d table(s) missing in PostgreSQL: %v", len(skipped), tableNames(skipped))
	}
	return nil
}

func tableNames(plans []tablePlan) []string {
	out := make([]string, len(plans))
	for i, p := range plans {
		out[i] = p.name
	}
	return out
}

const maxChecksumRows = 1_000_000

// tablePlan 单表迁移计划（源端快照）。
type tablePlan struct {
	name        string
	srcCols     []string
	srcCount    int64
	srcChecksum string
}

// importResult 单表导入结果。
type importResult struct {
	name     string
	srcCount int64
	inserted int64
	verified bool
	pgCount  int64
	pgSum    string
}

func modeLabel(dryRun, truncate bool) string {
	if dryRun {
		return "dry-run"
	}
	if truncate {
		return "truncate+import"
	}
	return "import"
}

/* ---------- SQLite 元数据 ---------- */

func listSQLiteTables(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table'
		AND name NOT LIKE 'sqlite_%' AND name <> 'schema_migrations' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list sqlite tables: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func sqliteColumns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+quoteIdent(table)+`)`)
	if err != nil {
		return nil, fmt.Errorf("pragma table_info(%s): %w", table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, name)
	}
	return cols, rows.Err()
}

func selectTables(all []string, flag string) ([]string, error) {
	flag = strings.TrimSpace(flag)
	if flag == "" {
		return all, nil
	}
	known := map[string]bool{}
	for _, t := range all {
		known[t] = true
	}
	var out []string
	for _, raw := range strings.Split(flag, ",") {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if !known[t] {
			// 大小写不敏感匹配
			found := ""
			for _, a := range all {
				if strings.EqualFold(a, t) {
					found = a
					break
				}
			}
			if found == "" {
				return nil, fmt.Errorf("-tables: table %q not found in SQLite (available: %s)", t, strings.Join(all, ", "))
			}
			t = found
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, errors.New("-tables: no table selected")
	}
	return out, nil
}

// orderByFK 按 SQLite 外键依赖拓扑排序（父表先导入）；遇环时剩余表按字母序追加。
func orderByFK(ctx context.Context, db *sql.DB, tables []string) ([]string, error) {
	inSet := map[string]bool{}
	for _, t := range tables {
		inSet[t] = true
	}
	children := map[string][]string{} // parent -> children
	indeg := map[string]int{}
	for _, t := range tables {
		indeg[t] = 0
	}
	for _, t := range tables {
		rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_list(`+quoteIdent(t)+`)`)
		if err != nil {
			return nil, fmt.Errorf("pragma foreign_key_list(%s): %w", t, err)
		}
		for rows.Next() {
			var id, seq int
			var parent, from, to, onUpdate, onDelete, match string
			if err := rows.Scan(&id, &seq, &parent, &from, &to, &onUpdate, &onDelete, &match); err != nil {
				rows.Close()
				return nil, err
			}
			parent = strings.ToLower(parent)
			if !inSet[parent] || parent == t {
				continue
			}
			children[parent] = append(children[parent], t)
			indeg[t]++
		}
		rows.Close()
	}
	var queue []string
	for _, t := range tables {
		if indeg[t] == 0 {
			queue = append(queue, t)
		}
	}
	sort.Strings(queue)
	var out []string
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		out = append(out, n)
		kids := children[n]
		sort.Strings(kids)
		for _, k := range kids {
			indeg[k]--
			if indeg[k] == 0 {
				queue = append(queue, k)
			}
		}
	}
	if len(out) != len(tables) {
		rest := []string{}
		for _, t := range tables {
			found := false
			for _, o := range out {
				if o == t {
					found = true
					break
				}
			}
			if !found {
				rest = append(rest, t)
			}
		}
		sort.Strings(rest)
		log.Printf("[pgimport] WARN foreign-key cycle among tables; appending in alphabetical order: %v", rest)
		out = append(out, rest...)
	}
	return out, nil
}

/* ---------- 目标端元数据 ---------- */

// listPostgresTables 当前 schema 下已存在的表（migrations + server 启动创建的运行时表）。
// fresh PG 上 wf_* 运行时表可能不存在：调用方应 skip 而不是失败。
func listPostgresTables(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
	if err != nil {
		return nil, fmt.Errorf("list postgres tables: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

func postgresColumns(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = ? ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, fmt.Errorf("postgres columns(%s): %w", table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

func intersectCols(src, dst []string) (common, srcOnly []string) {
	dstSet := map[string]bool{}
	for _, c := range dst {
		dstSet[strings.ToLower(c)] = true
	}
	for _, c := range src {
		if dstSet[strings.ToLower(c)] {
			common = append(common, c)
		} else {
			srcOnly = append(srcOnly, c)
		}
	}
	return common, srcOnly
}

/* ---------- 导入 ---------- */

func importTable(ctx context.Context, sq *sql.DB, tx *sql.Tx, table string, cols []string, batch int) (int64, error) {
	if batch <= 0 {
		batch = 100
	}
	sel := "SELECT " + strings.Join(quoteAll(cols), ", ") + " FROM " + quoteIdent(table)
	rows, err := sq.QueryContext(ctx, sel)
	if err != nil {
		return 0, fmt.Errorf("read sqlite: %w", err)
	}
	defer rows.Close()

	insertPrefix := "INSERT INTO " + quoteIdent(table) + " (" + strings.Join(quoteAll(cols), ", ") + ") VALUES "
	var (
		inserted int64
		values   []string
		args     []any
		nCols    = len(cols)
	)
	flush := func() error {
		if len(values) == 0 {
			return nil
		}
		stmt := insertPrefix + strings.Join(values, ", ") + " ON CONFLICT DO NOTHING"
		res, err := tx.ExecContext(ctx, stmt, args...)
		if err != nil {
			return err
		}
		// 实际写入行数（重复行被 ON CONFLICT 忽略 → 0），而不是发送的行数。
		if n, rerr := res.RowsAffected(); rerr == nil {
			inserted += n
		} else {
			inserted += int64(len(values))
		}
		values = values[:0]
		args = args[:0]
		return nil
	}

	raw := make([]any, nCols)
	ptrs := make([]any, nCols)
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return inserted, fmt.Errorf("scan row: %w", err)
		}
		ph := make([]string, nCols)
		for i := range ph {
			ph[i] = "?"
		}
		values = append(values, "("+strings.Join(ph, ", ")+")")
		for i := 0; i < nCols; i++ {
			args = append(args, normalizeSQLiteValue(raw[i]))
		}
		if len(values) >= batch {
			if err := flush(); err != nil {
				return inserted, fmt.Errorf("insert batch: %w", err)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return inserted, err
	}
	if err := flush(); err != nil {
		return inserted, fmt.Errorf("insert batch: %w", err)
	}
	return inserted, nil
}

func normalizeSQLiteValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	default:
		return v
	}
}

// resetIdentity 把 identity/serial 序列推进到 MAX(col)+1（导入显式 id 后必须做，否则后续插入撞主键）。
func resetIdentity(ctx context.Context, tx *sql.Tx, table string) error {
	rows, err := tx.QueryContext(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = ?
		  AND (is_identity = 'YES' OR column_default LIKE 'nextval(%')
		ORDER BY ordinal_position`, table)
	if err != nil {
		return err
	}
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return err
		}
		cols = append(cols, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, col := range cols {
		q := fmt.Sprintf(`SELECT setval(pg_get_serial_sequence('%s', '%s'), COALESCE((SELECT MAX(%s) FROM %s), 0) + 1, false)`,
			strings.ReplaceAll(table, "'", "''"), strings.ReplaceAll(col, "'", "''"),
			quoteIdent(col), quoteIdent(table))
		if _, err := tx.ExecContext(ctx, q); err != nil {
			// pg_get_serial_sequence 返回 NULL 时会报错；说明不是 serial，忽略。
			if strings.Contains(err.Error(), "null value") {
				continue
			}
			return fmt.Errorf("%s.%s: %w", table, col, err)
		}
	}
	return nil
}

/* ---------- checksum ---------- */

// tableFingerprint 返回行数 + 行级 SHA-256（与数据库/驱动无关的规范化编码）。
// order-independent：对每行编码后排序再哈希，避免 SQLite/PostgreSQL 排序规则差异。
func tableFingerprint(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, table string, cols []string, limit int) (count int64, sum string, capped bool, err error) {
	q := "SELECT " + strings.Join(quoteAll(cols), ", ") + " FROM " + quoteIdent(table)
	if limit > 0 {
		q += " LIMIT " + strconv.Itoa(limit)
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return 0, "", false, err
	}
	defer rows.Close()
	h := sha256.New()
	var hashes [][32]byte
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return 0, "", false, err
		}
		enc := encodeRow(raw)
		hashes = append(hashes, sha256.Sum256(enc))
		count++
		if count > maxChecksumRows {
			capped = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return 0, "", false, err
	}
	sort.Slice(hashes, func(i, j int) bool {
		return string(hashes[i][:]) < string(hashes[j][:])
	})
	for _, hh := range hashes {
		h.Write(hh[:])
	}
	return count, hex.EncodeToString(h.Sum(nil)), capped, nil
}

// encodeRow 生成稳定的行编码（类型标记 + 长度前缀，避免拼接歧义）。
func encodeRow(vals []any) []byte {
	var b []byte
	for _, v := range vals {
		switch x := v.(type) {
		case nil:
			b = append(b, 'N')
		case string:
			b = append(b, 'S')
			b = appendLen(b, len(x))
			b = append(b, x...)
		case []byte:
			b = append(b, 'S')
			b = appendLen(b, len(x))
			b = append(b, x...)
		case int64:
			b = append(b, 'I')
			b = strconv.AppendInt(b, x, 10)
			b = append(b, 0)
		case int32:
			b = append(b, 'I')
			b = strconv.AppendInt(b, int64(x), 10)
			b = append(b, 0)
		case int:
			b = append(b, 'I')
			b = strconv.AppendInt(b, int64(x), 10)
			b = append(b, 0)
		case bool:
			b = append(b, 'I')
			if x {
				b = append(b, '1')
			} else {
				b = append(b, '0')
			}
			b = append(b, 0)
		case float64:
			b = append(b, 'F')
			b = strconv.AppendFloat(b, x, 'g', -1, 64)
			b = append(b, 0)
		case float32:
			b = append(b, 'F')
			b = strconv.AppendFloat(b, float64(x), 'g', -1, 32)
			b = append(b, 0)
		case time.Time:
			b = append(b, 'S')
			s := x.UTC().Format(time.RFC3339Nano)
			b = appendLen(b, len(s))
			b = append(b, s...)
		default:
			s := fmt.Sprintf("%v", x)
			b = append(b, 'S')
			b = appendLen(b, len(s))
			b = append(b, s...)
		}
	}
	return b
}

func appendLen(b []byte, n int) []byte {
	b = strconv.AppendInt(b, int64(n), 10)
	return append(b, ':')
}

func shortSum(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func quoteAll(cols []string) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = quoteIdent(c)
	}
	return out
}

// quoteIdent 只允许安全标识符；表/列名来自数据库元数据，仍然校验以防注入。
func quoteIdent(s string) string {
	ok := s != "" && (func() bool {
		for i, r := range s {
			if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9') {
				continue
			}
			return false
		}
		return true
	})()
	if !ok {
		log.Fatalf("[pgimport] refusing unsafe identifier %q", s)
	}
	return `"` + s + `"`
}

/* ---------- dry-run ---------- */

func dryRunReport(ctx context.Context, pgDSN string, plans []tablePlan, totalRows int64, truncate bool) error {
	db, err := sql.Open("pgx", pgDSN)
	if err != nil {
		return fmt.Errorf("dry-run: open postgres: %w", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("dry-run: connect postgres: %w", err)
	}
	log.Printf("[pgimport] dry-run: target reachable (%s); no writes will be made", store.DescribeDSN(pgDSN))
	if truncate {
		log.Printf("[pgimport] dry-run: -truncate would clear all %d selected tables", len(plans))
	}

	fmt.Printf("\n%-34s %10s %-10s %s\n", "table", "rows", "target", "notes")
	var problems, missing int
	for _, p := range plans {
		pgCols, err := queryPostgresColumns(ctx, db, p.name)
		if err != nil {
			return err
		}
		target, note := "ready", ""
		switch {
		case len(pgCols) == 0:
			target = "missing"
			missing++
			note = "will be skipped: migrations create most tables at import; runtime wf_* tables need one server start"
		default:
			common, srcOnly := intersectCols(p.srcCols, pgCols)
			if len(common) == 0 {
				target = "mismatch"
				note = "no common columns"
				problems++
			} else if len(srcOnly) > 0 {
				target = "partial"
				note = "columns only in SQLite: " + strings.Join(srcOnly, ",")
				problems++
			}
		}
		fmt.Printf("%-34s %10d %-10s %s\n", p.name, p.srcCount, target, note)
	}
	fmt.Printf("\nplanned: %d table(s), %d row(s), %d missing/skipped, checksum=%s\n", len(plans), totalRows, missing, "sha256")
	if missing > 0 {
		log.Printf("[pgimport] dry-run: %d table(s) missing in PostgreSQL will be skipped (start the server once to create runtime tables, then re-run)", missing)
	}
	if problems > 0 {
		return fmt.Errorf("dry-run found %d schema compatibility problem(s); fix before importing", problems)
	}
	return nil
}

func queryPostgresColumns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}
