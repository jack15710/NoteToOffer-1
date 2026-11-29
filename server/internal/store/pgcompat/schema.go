// schema.go — 从 SQLite DDL 解析表结构（主键 / 自增列 / 唯一约束 / 列名）。
//
// 用途（只在驱动/迁移层，不碰业务代码）：
//  1. INSERT OR REPLACE → 按主键 ON CONFLICT (...) DO UPDATE：需要知道主键列；
//  2. AUTOINCREMENT 身份列 → INSERT ... RETURNING <id>：需要知道自增列；
//  3. 静态扫描（pgsql_scan_test.go）校验 ON CONFLICT 目标列确有唯一约束。
package pgcompat

import (
	"fmt"
	"regexp"
	"strings"
)

// Table 一张表的最小结构信息。
type Table struct {
	Name     string
	Columns  []string   // 声明顺序
	PK       []string   // 主键列（声明顺序）
	Uniques  [][]string // 其它唯一约束/唯一索引
	Identity string     // AUTOINCREMENT / serial 列（无则空）
}

// Schema 表结构注册表。
type Schema struct {
	Tables map[string]*Table
}

// NewSchema 空注册表。
func NewSchema() *Schema { return &Schema{Tables: map[string]*Table{}} }

// AddDDL 解析一段 DDL（可含多条语句），合并进注册表。
func (s *Schema) AddDDL(ddl string) {
	clean := stripSQLComments(ddl)
	for _, stmt := range splitStatements(clean) {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		s.addStatement(stmt)
	}
}

func (s *Schema) table(name string) *Table {
	name = strings.ToLower(name)
	t := s.Tables[name]
	if t == nil {
		t = &Table{Name: name}
		s.Tables[name] = t
	}
	return t
}

// Lookup 查表结构。
func (s *Schema) Lookup(name string) *Table {
	if s == nil {
		return nil
	}
	return s.Tables[strings.ToLower(name)]
}

var (
	reCreateTable = regexp.MustCompile(`(?is)^CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	reCreateUIdx  = regexp.MustCompile(`(?is)^CREATE\s+UNIQUE\s+INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?[A-Za-z_][A-Za-z0-9_]*\s+ON\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)`)
	reAlterAdd    = regexp.MustCompile(`(?is)^ALTER\s+TABLE\s+([A-Za-z_][A-Za-z0-9_]*)\s+ADD\s+(?:COLUMN\s+)?(?:IF\s+NOT\s+EXISTS\s+)?([A-Za-z_][A-Za-z0-9_]*)`)
	rePkTable     = regexp.MustCompile(`(?is)^PRIMARY\s+KEY\s*\(([^)]*)\)`)
	reUniqueTable = regexp.MustCompile(`(?is)^UNIQUE\s*\(([^)]*)\)`)
	reColName     = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s`)
	rePrimaryKey  = regexp.MustCompile(`(?is)\bPRIMARY\s+KEY\b`)
	reAutoinc     = regexp.MustCompile(`(?is)\bAUTOINCREMENT\b`)
	reUniqueWord  = regexp.MustCompile(`(?is)\bUNIQUE\b`)
)

func (s *Schema) addStatement(stmt string) {
	if m := reCreateTable.FindStringSubmatchIndex(stmt); m != nil {
		name := stmt[m[2]:m[3]]
		open := m[1] - 1 // 指向 '('
		close, ok := lastMatchingParen(stmt, open)
		if !ok {
			return
		}
		body := stmt[open+1 : close]
		s.parseTableBody(name, body)
		return
	}
	if m := reCreateUIdx.FindStringSubmatch(stmt); m != nil {
		t := s.table(m[1])
		cols := splitColumnList(m[2])
		if len(cols) > 0 {
			t.addUnique(cols)
		}
		return
	}
	if m := reAlterAdd.FindStringSubmatch(stmt); m != nil {
		t := s.table(m[1])
		t.addColumn(m[2])
		return
	}
}

func (s *Schema) parseTableBody(name, body string) {
	t := s.table(name)
	for _, part := range splitTopLevel(body) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if m := rePkTable.FindStringSubmatch(part); m != nil {
			t.PK = splitColumnList(m[1])
			continue
		}
		if m := reUniqueTable.FindStringSubmatch(part); m != nil {
			t.addUnique(splitColumnList(m[1]))
			continue
		}
		if strings.HasPrefix(strings.ToUpper(part), "CONSTRAINT ") {
			// CONSTRAINT name PRIMARY KEY (...)/UNIQUE (...)：去前缀再判一次
			rest := part
			if i := strings.Index(strings.ToUpper(rest), "PRIMARY KEY"); i > 0 {
				rest = rest[i:]
			} else if i := strings.Index(strings.ToUpper(rest), "UNIQUE"); i > 0 {
				rest = rest[i:]
			}
			if m := rePkTable.FindStringSubmatch(rest); m != nil {
				t.PK = splitColumnList(m[1])
			} else if m := reUniqueTable.FindStringSubmatch(rest); m != nil {
				t.addUnique(splitColumnList(m[1]))
			}
			continue
		}
		m := reColName.FindStringSubmatch(part)
		if m == nil {
			continue
		}
		col := strings.ToLower(m[1])
		rest := part[len(m[0]):]
		t.addColumn(col)
		if rePrimaryKey.MatchString(rest) {
			t.PK = []string{col}
		}
		if reAutoinc.MatchString(rest) {
			t.Identity = col
		}
		if reUniqueWord.MatchString(rest) {
			t.addUnique([]string{col})
		}
	}
}

func (t *Table) addColumn(col string) {
	col = strings.ToLower(col)
	for _, c := range t.Columns {
		if c == col {
			return
		}
	}
	t.Columns = append(t.Columns, col)
}

func (t *Table) addUnique(cols []string) {
	if len(cols) == 0 {
		return
	}
	for _, u := range t.Uniques {
		if eqCols(u, cols) {
			return
		}
	}
	t.Uniques = append(t.Uniques, cols)
}

func eqCols(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// HasUnique 判断 cols（无序比较）是否被主键或某个唯一约束覆盖。
func (t *Table) HasUnique(cols []string) bool {
	if t == nil || len(cols) == 0 {
		return false
	}
	if sameColSet(t.PK, cols) {
		return true
	}
	for _, u := range t.Uniques {
		if sameColSet(u, cols) {
			return true
		}
	}
	return false
}

func sameColSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, x := range a {
		seen[strings.ToLower(x)]++
	}
	for _, x := range b {
		x = strings.ToLower(x)
		if seen[x] == 0 {
			return false
		}
		seen[x]--
	}
	return true
}

func splitColumnList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		p = strings.Trim(p, `"`)
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		out = append(out, strings.ToLower(p))
	}
	return out
}

// splitStatements 按代码区（注释/字符串已清理）的分号切分语句。
func splitStatements(sql string) []string {
	var out []string
	start := 0
	for i := 0; i < len(sql); i++ {
		if sql[i] == ';' {
			out = append(out, sql[start:i])
			start = i + 1
		}
	}
	out = append(out, sql[start:])
	return out
}

// lastMatchingParen 返回从 open 开始配对的 ')'（对已清理 DDL 使用）。
func lastMatchingParen(s string, open int) (int, bool) {
	if open < 0 || open >= len(s) || s[open] != '(' {
		return 0, false
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// ValidateInsertOrReplace 预检：INSERT OR REPLACE 是否可自动转成 upsert。
// 返回主键列；不可行时返回明确错误（供静态扫描与运行时提示共用）。
func (s *Schema) ValidateInsertOrReplace(sql string) (table string, pk []string, err error) {
	return analyzeInsertOrReplace(s, sql)
}

// analyzeInsertOrReplace 解析 INSERT OR REPLACE 语句并返回表名/主键。
func analyzeInsertOrReplace(schema *Schema, sql string) (string, []string, error) {
	m := reInsertOrReplace.FindStringSubmatchIndex(sql)
	if m == nil {
		return "", nil, fmt.Errorf("not an INSERT OR REPLACE statement")
	}
	tbl := strings.ToLower(sql[m[2]:m[3]])
	cols := splitColumnList(sql[m[4]:m[5]])
	t := schema.Lookup(tbl)
	if t == nil {
		return tbl, nil, fmt.Errorf("INSERT OR REPLACE into unknown table %q", tbl)
	}
	if len(t.PK) == 0 {
		return tbl, nil, fmt.Errorf("table %q has no primary key; cannot rewrite INSERT OR REPLACE", tbl)
	}
	have := map[string]bool{}
	for _, c := range cols {
		have[c] = true
	}
	for _, pk := range t.PK {
		if !have[pk] {
			return tbl, nil, fmt.Errorf("INSERT OR REPLACE into %q omits primary-key column %q; rewrite manually as INSERT ... ON CONFLICT (%s) DO UPDATE",
				tbl, pk, strings.Join(t.PK, ", "))
		}
	}
	return tbl, t.PK, nil
}

var (
	reInsertOrReplacePrefix = regexp.MustCompile(`(?is)^\s*INSERT\s+OR\s+REPLACE\s+INTO\s+`)
	reInsertOrReplace       = regexp.MustCompile(`(?is)^\s*INSERT\s+OR\s+REPLACE\s+INTO\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)`)
)
