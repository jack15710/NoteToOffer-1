// rewrite.go — SQLite → PostgreSQL 的 SQL 兼容层（驱动级，业务代码不改）。
//
// 覆盖（按需、最小侵入）：
//   - ? / ?N 占位符 → $1..$n（跳过字符串/注释里的 ?）
//   - INSERT OR IGNORE → INSERT ... ON CONFLICT DO NOTHING
//   - INSERT OR REPLACE → INSERT ... ON CONFLICT (主键) DO UPDATE SET ...=EXCLUDED...
//     （无法通用时返回明确错误，绝不静默跳过）
//   - datetime('now'[,mod]) / date(...) / julianday(...) → PG 兼容函数
//   - PRAGMA table_info(t) → information_schema 查询；其它 PRAGMA → 空操作
//   - DDL：INTEGER PRIMARY KEY AUTOINCREMENT → identity、INTEGER→BIGINT、
//     REAL→double precision、BLOB→bytea、ALTER TABLE ADD COLUMN → IF NOT EXISTS
//   - rowid → ctid；LIKE → ILIKE（SQLite 默认大小写不敏感）；MAX(a,b)/MIN(a,b) → GREATEST/LEAST
//   - INSERT 到自增表时追加 RETURNING <id>，让 database/sql 的 LastInsertId 可用
//
// 说明：这是"方言层"的机械转换，不改变业务语义；无法安全转换的语句会返回
// *UnsupportedError（含原 SQL），不会静默跳过或猜测。
package pgcompat

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Result 一次重写的结果。
type Result struct {
	// SQL 重写后的 PostgreSQL 语句。
	SQL string
	// LastInsertIDColumn 非空表示 SQL 末尾追加了 RETURNING <col>；
	// 驱动应改用 Query 执行并取最后一行的该列作为 LastInsertId。
	LastInsertIDColumn string
}

// UnsupportedError 无法自动兼容的 SQL（明确报错，不静默）。
type UnsupportedError struct {
	Reason string
	Table  string
	SQL    string
}

func (e *UnsupportedError) Error() string {
	var b strings.Builder
	b.WriteString("pgcompat: unsupported SQLite SQL: ")
	b.WriteString(e.Reason)
	if e.Table != "" {
		b.WriteString(" (table=")
		b.WriteString(e.Table)
		b.WriteString(")")
	}
	b.WriteString("; offending SQL: ")
	b.WriteString(compactSQL(e.SQL))
	b.WriteString("; hint: rewrite this statement with PostgreSQL syntax and branch on store.Driver()")
	return b.String()
}

func compactSQL(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

// Rewriter SQL 重写器。
type Rewriter struct {
	schema         *Schema
	reservedIdents map[string]string
}

// NewRewriter 用 SQLite DDL（migrations 原文即可）构建重写器。
func NewRewriter(ddl ...string) *Rewriter {
	s := NewSchema()
	for _, d := range ddl {
		s.AddDDL(d)
	}
	return NewRewriterWithSchema(s)
}

// NewRewriterWithSchema 用已构建的 schema 构建重写器。
func NewRewriterWithSchema(s *Schema) *Rewriter {
	if s == nil {
		s = NewSchema()
	}
	return &Rewriter{
		schema: s,
		// PostgreSQL 保留字中被本库当作列名的标识符：加双引号即可（DML/DDL 同一处理）。
		reservedIdents: map[string]string{
			"window": `"window"`,
		},
	}
}

// Schema 返回底层 schema（测试/检查用）。
func (r *Rewriter) Schema() *Schema { return r.schema }

// RewriteSQL 便捷方法：只返回 SQL。
func (r *Rewriter) RewriteSQL(query string) (string, error) {
	res, err := r.Rewrite(query)
	return res.SQL, err
}

// Rewrite 重写一条 SQL（可以是多条 DDL 拼在同一个字符串里，迁移就是这样）。
func (r *Rewriter) Rewrite(query string) (Result, error) {
	if strings.TrimSpace(query) == "" {
		return Result{SQL: query}, nil
	}
	// 显式原生 SQL 逃生口：以 -- pgcompat:raw 开头的语句原样执行（用于 bootstrap）。
	if strings.HasPrefix(strings.TrimSpace(query), "-- pgcompat:raw") {
		return Result{SQL: query}, nil
	}

	first, _, _, _ := firstWord(query)

	// PRAGMA 单独处理：table_info 需要映射到 information_schema（hasColumn 依赖它）。
	if first == "pragma" {
		return r.rewritePragma(query)
	}

	sql := query

	// 1) 保留字标识符加引号（window）。
	sql = replaceWordsFold(sql, r.reservedIdents)

	// 2) DDL 方言转换（AUTOINCREMENT / INTEGER / REAL / BLOB / ADD COLUMN）。
	if first == "create" || first == "alter" || first == "drop" {
		var err error
		sql, err = r.rewriteDDL(sql)
		if err != nil {
			return Result{}, err
		}
	}

	// 3) 函数级重写：date/datetime/julianday、标量 MAX/MIN。
	var err error
	sql, err = rewriteFuncCalls(sql, map[string]func([]string) (string, bool){
		"date":      sqliteDateCall,
		"datetime":  sqliteDatetimeCall,
		"julianday": sqliteJuliandayCall,
		"max":       scalarGreatest,
		"min":       scalarLeast,
		"round":     sqliteRound,
	})
	if err != nil {
		return Result{}, err
	}

	// 4) 标识符/运算符级重写。
	sql = replaceWordFold(sql, "rowid", "ctid")
	sql = replaceWordFold(sql, "like", "ILIKE")

	// 5) INSERT 系列。
	lastInsertCol := ""
	if first == "insert" {
		sql, lastInsertCol, err = r.rewriteInsert(sql)
		if err != nil {
			return Result{}, err
		}
	}

	// 6) 占位符最后统一转 $n（函数重写可能引入新的 ?）。
	sql, err = rewritePlaceholders(sql)
	if err != nil {
		return Result{}, err
	}
	return Result{SQL: sql, LastInsertIDColumn: lastInsertCol}, nil
}

/* ---------- PRAGMA ---------- */

var rePragmaTableInfo = regexp.MustCompile(`(?is)^\s*PRAGMA\s+(?:[A-Za-z_][A-Za-z0-9_]*\s*\.\s*)?table_info\s*\(\s*"?([A-Za-z_][A-Za-z0-9_]*)"?\s*\)\s*;?\s*$`)

func (r *Rewriter) rewritePragma(query string) (Result, error) {
	if m := rePragmaTableInfo.FindStringSubmatch(query); m != nil {
		// 与 SQLite PRAGMA table_info 的 6 列对齐：cid,name,type,notnull,dflt_value,pk
		sql := fmt.Sprintf(`SELECT (c.ordinal_position - 1)::bigint AS cid,
       c.column_name::text AS name,
       c.data_type::text AS type,
       CASE WHEN c.is_nullable = 'NO' THEN 1 ELSE 0 END AS notnull,
       c.column_default::text AS dflt_value,
       COALESCE((SELECT 1 FROM information_schema.table_constraints tc
                  JOIN information_schema.key_column_usage kcu
                    ON kcu.constraint_name = tc.constraint_name AND kcu.table_schema = tc.table_schema
                 WHERE tc.constraint_type = 'PRIMARY KEY'
                   AND tc.table_schema = c.table_schema AND tc.table_name = c.table_name
                   AND kcu.column_name = c.column_name LIMIT 1), 0) AS pk
  FROM information_schema.columns c
 WHERE c.table_schema = current_schema() AND c.table_name = '%s'
 ORDER BY c.ordinal_position`, strings.ToLower(m[1]))
		return Result{SQL: sql}, nil
	}
	// journal_mode / busy_timeout / foreign_keys 等连接级 PRAGMA：PostgreSQL 无对应物，空操作。
	return Result{SQL: "SELECT 1"}, nil
}

/* ---------- DDL ---------- */

func (r *Rewriter) rewriteDDL(sql string) (string, error) {
	// INTEGER PRIMARY KEY AUTOINCREMENT → BIGINT identity
	sql, _ = replaceSeqFold(sql, []string{"integer", "primary", "key", "autoincrement"},
		"BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY")

	// ALTER TABLE ... ADD COLUMN [IF NOT EXISTS]（PostgreSQL 幂等）
	sql = addColumnIfNotExists(sql)

	// 类型映射（SQLite 动态类型 → PostgreSQL 静态类型）
	sql = replaceWordsFold(sql, map[string]string{
		"integer": "BIGINT",
		"real":    "DOUBLE PRECISION",
		"blob":    "BYTEA",
	})

	// 仍有 AUTOINCREMENT：说明 DDL 形态超出支持范围，明确报错。
	if m := buildMask(sql); m != nil {
		if idx := indexOfCodeWord(sql, m, "autoincrement"); idx >= 0 {
			return "", &UnsupportedError{Reason: "AUTOINCREMENT in unsupported DDL form", SQL: sql}
		}
	}
	return sql, nil
}

var reAddColumn = regexp.MustCompile(`(?is)\bADD\s+COLUMN\s+`)

func addColumnIfNotExists(sql string) string {
	locs := reAddColumn.FindAllStringIndex(sql, -1)
	if len(locs) == 0 {
		return sql
	}
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		rest := strings.TrimSpace(sql[loc[1]:])
		if strings.HasPrefix(strings.ToUpper(rest), "IF NOT EXISTS") {
			continue
		}
		b.WriteString(sql[last:loc[1]])
		b.WriteString("IF NOT EXISTS ")
		last = loc[1]
	}
	b.WriteString(sql[last:])
	return b.String()
}

func indexOfCodeWord(sql string, m mask, word string) int {
	for i := 0; i < len(sql); i++ {
		if m.protected(i) || !isIdentStart(sql[i]) {
			continue
		}
		j := i
		for j < len(sql) && isIdentChar(sql[j]) {
			j++
		}
		if strings.EqualFold(sql[i:j], word) {
			return i
		}
		i = j - 1
	}
	return -1
}

/* ---------- date / datetime / julianday ---------- */

func isNowLiteral(arg string) bool {
	a := strings.TrimSpace(arg)
	a = strings.TrimPrefix(a, "'")
	a = strings.TrimSuffix(a, "'")
	return strings.EqualFold(strings.TrimSpace(a), "now")
}

func sqliteDateCall(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	var base string
	if isNowLiteral(args[0]) {
		base = "sqlite_date(now()::text)"
	} else {
		base = "sqlite_date((" + strings.TrimSpace(args[0]) + ")::text)"
	}
	for _, mod := range args[1:] {
		base = "sqlite_date_mod(" + base + ", (" + strings.TrimSpace(mod) + ")::text)"
	}
	return base, true
}

func sqliteDatetimeCall(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	var base string
	if isNowLiteral(args[0]) {
		base = "sqlite_datetime(now()::text)"
	} else {
		base = "sqlite_datetime((" + strings.TrimSpace(args[0]) + ")::text)"
	}
	for _, mod := range args[1:] {
		base = "sqlite_datetime_mod(" + base + ", (" + strings.TrimSpace(mod) + ")::text)"
	}
	return base, true
}

func sqliteJuliandayCall(args []string) (string, bool) {
	if len(args) != 1 {
		return "", false
	}
	return "sqlite_julianday((" + strings.TrimSpace(args[0]) + ")::text)", true
}

// scalarGreatest 把 SQLite 的标量 max(a,b) 转成 PostgreSQL GREATEST(a,b)。
// 单参数 max(...) 是聚合函数，保持不动。
func scalarGreatest(args []string) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	return "GREATEST(" + strings.Join(args, ", ") + ")", true
}

func scalarLeast(args []string) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	return "LEAST(" + strings.Join(args, ", ") + ")", true
}

// sqliteRound PostgreSQL 没有 round(double precision, int)（只有 round(numeric, int)），
// 而本库金额/成本列是 double precision；SQLite 的 round(x,n) 语义与 numeric 版一致。
func sqliteRound(args []string) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	rest := make([]string, 0, len(args)-1)
	for _, a := range args[1:] {
		rest = append(rest, strings.TrimSpace(a))
	}
	return "ROUND(CAST(" + strings.TrimSpace(args[0]) + " AS NUMERIC), " + strings.Join(rest, ", ") + ")", true
}

/* ---------- INSERT ---------- */

var (
	reInsertOrIgnore = regexp.MustCompile(`(?is)^(\s*)INSERT\s+OR\s+IGNORE\s+INTO\s+`)
	reInsertInto     = regexp.MustCompile(`(?is)^\s*INSERT\s+INTO\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:\(([^)]*)\))?`)
)

func (r *Rewriter) rewriteInsert(sql string) (string, string, error) {
	if reInsertOrIgnore.MatchString(sql) {
		sql = reInsertOrIgnore.ReplaceAllString(sql, "${1}INSERT INTO ")
		if !containsWordSeq(sql, "on", "conflict") {
			sql = appendClause(sql, "ON CONFLICT DO NOTHING")
		}
		return sql, "", nil
	}
	if reInsertOrReplacePrefix.MatchString(sql) {
		upsert, err := r.rewriteInsertOrReplace(sql)
		if err != nil {
			return "", "", err
		}
		return upsert, "", nil
	}
	// 普通 INSERT：若目标表有自增列，追加 RETURNING <id> 供 LastInsertId 使用。
	return r.appendIdentityReturning(sql)
}

func (r *Rewriter) rewriteInsertOrReplace(sql string) (string, error) {
	m := reInsertOrReplace.FindStringSubmatchIndex(sql)
	if m == nil {
		return "", &UnsupportedError{Reason: "INSERT OR REPLACE without an explicit column list", SQL: sql}
	}
	tbl := strings.ToLower(sql[m[2]:m[3]])
	cols := splitColumnList(sql[m[4]:m[5]])
	rest := sql[m[1]:]

	t := r.schema.Lookup(tbl)
	if t == nil {
		return "", &UnsupportedError{
			Reason: "INSERT OR REPLACE target table is not in the schema registry; add its DDL to store.migrations or rewrite it manually",
			Table:  tbl,
			SQL:    sql,
		}
	}
	if len(t.PK) == 0 {
		return "", &UnsupportedError{Reason: "target table has no primary key; INSERT OR REPLACE cannot be rewritten generically", Table: tbl, SQL: sql}
	}
	have := map[string]bool{}
	for _, c := range cols {
		have[c] = true
	}
	for _, pk := range t.PK {
		if !have[pk] {
			return "", &UnsupportedError{
				Reason: fmt.Sprintf("INSERT OR REPLACE omits primary-key column %q; rewrite manually as INSERT ... ON CONFLICT (%s) DO UPDATE",
					pk, strings.Join(t.PK, ", ")),
				Table: tbl,
				SQL:   sql,
			}
		}
	}
	if containsWordSeq(rest, "on", "conflict") || containsWordSeq(rest, "returning") {
		return "", &UnsupportedError{Reason: "INSERT OR REPLACE combined with ON CONFLICT/RETURNING is not supported", Table: tbl, SQL: sql}
	}

	var updates []string
	for _, c := range cols {
		if containsStr(t.PK, c) {
			continue
		}
		updates = append(updates, c+"=EXCLUDED."+c)
	}
	conflict := "ON CONFLICT (" + strings.Join(t.PK, ", ") + ")"
	if len(updates) == 0 {
		conflict += " DO NOTHING"
	} else {
		conflict += " DO UPDATE SET " + strings.Join(updates, ", ")
	}
	var b strings.Builder
	b.WriteString("INSERT INTO ")
	b.WriteString(tbl)
	b.WriteString(" (")
	b.WriteString(strings.Join(cols, ", "))
	b.WriteString(") ")
	b.WriteString(strings.TrimSpace(rest))
	b.WriteString(" ")
	b.WriteString(conflict)
	if strings.HasSuffix(strings.TrimSpace(rest), ";") {
		b.WriteString(";")
	}
	return b.String(), nil
}

func (r *Rewriter) appendIdentityReturning(sql string) (string, string, error) {
	m := reInsertInto.FindStringSubmatch(sql)
	if m == nil {
		return sql, "", nil
	}
	t := r.schema.Lookup(strings.ToLower(m[1]))
	if t == nil || t.Identity == "" {
		return sql, "", nil
	}
	if containsWordSeq(sql, "on", "conflict") || containsWordSeq(sql, "returning") {
		return sql, "", nil
	}
	return appendClause(sql, `RETURNING "`+t.Identity+`"`), t.Identity, nil
}

// appendClause 在语句末尾（分号之前）追加子句。
func appendClause(sql, clause string) string {
	trimmed := strings.TrimRight(sql, " \t\r\n")
	semi := ""
	if strings.HasSuffix(trimmed, ";") {
		semi = ";"
		trimmed = strings.TrimRight(trimmed[:len(trimmed)-1], " \t\r\n")
	}
	return trimmed + " " + clause + semi
}

// containsWordSeq 判断代码区是否按顺序出现 words（大小写不敏感，允许任意空白）。
func containsWordSeq(sql string, words ...string) bool {
	m := buildMask(sql)
	for i := 0; i < len(sql); i++ {
		if m.protected(i) || !isIdentStart(sql[i]) {
			continue
		}
		if _, ok := matchWordSeq(sql, m, i, words); ok {
			return true
		}
	}
	return false
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

/* ---------- 占位符 ---------- */

// rewritePlaceholders ? / ?N → $n。字符串与注释内的 ? 保持原样。
func rewritePlaceholders(sql string) (string, error) {
	m := buildMask(sql)
	used := map[int]bool{}
	next := 1
	var b strings.Builder
	i := 0
	for i < len(sql) {
		if m.protected(i) {
			b.WriteByte(sql[i])
			i++
			continue
		}
		if sql[i] == '?' && i+1 < len(sql) && sql[i+1] == '?' {
			// PostgreSQL 的 ?? 转义（本库不用）；原样保留并跳过。
			b.WriteString("??")
			i += 2
			continue
		}
		if sql[i] == '?' {
			j := i + 1
			num := 0
			hasNum := false
			for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
				num = num*10 + int(sql[j]-'0')
				hasNum = true
				j++
			}
			if hasNum {
				if num <= 0 {
					return "", &UnsupportedError{Reason: "invalid placeholder number in SQL", SQL: sql}
				}
				b.WriteString("$")
				b.WriteString(strconv.Itoa(num))
				used[num] = true
				i = j
				continue
			}
			for used[next] {
				next++
			}
			b.WriteString("$")
			b.WriteString(strconv.Itoa(next))
			used[next] = true
			next++
			i++
			continue
		}
		b.WriteByte(sql[i])
		i++
	}
	return b.String(), nil
}
