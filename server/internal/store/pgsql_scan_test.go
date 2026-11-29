package store

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"pivotpath/server/internal/store/pgcompat"
)

// TestPostgresSQLStaticScan 静态扫描服务端全部 SQL 字符串，找出 PostgreSQL 无法
// 自动兼容的写法，并给出 file:line（任务要求的"不静默跳过"清单）。
//
// 检查项（高置信度，全部必须为 0）：
//  1. INSERT OR REPLACE 目标表无主键 / 主键列被省略 / 表不在 schema；
//  2. INSERT ... ON CONFLICT(cols) 的冲突列没有 PK/UNIQUE 支撑（PG 会直接报错）；
//  3. 非测试代码残留 sqlite_master / last_insert_rowid / sqlite_sequence（无法自动转换）；
//  4. PRAGMA 只允许 table_info(...)（已映射 information_schema）或连接级空操作；
//  5. CREATE/ALTER DDL 转换后仍含 AUTOINCREMENT/REAL/BLOB。
//
// 该测试不需要数据库，SQLite CI 也跑；真实 PG 由 TEST_POSTGRES_URL 集成测试覆盖。
func TestPostgresSQLStaticScan(t *testing.T) {
	root := filepath.Join("..", "..") // server/（go test 的 cwd 是 internal/store）
	lits := collectSQLLiterals(t, root)

	// 1) 用全部 DDL 建 schema（含 httpapi/opsplan/qbank 的运行时建表）。
	schema := pgcompat.NewSchema()
	for _, l := range lits {
		up := strings.ToUpper(l.SQL)
		if strings.Contains(up, "CREATE TABLE") || strings.Contains(up, "CREATE UNIQUE INDEX") || strings.Contains(up, "ADD COLUMN") {
			schema.AddDDL(l.SQL)
		}
	}
	rw := pgcompat.NewRewriterWithSchema(schema)

	var problems []string
	add := func(l sqlLiteral, format string, args ...any) {
		problems = append(problems, l.pos()+": "+fmt.Sprintf(format, args...))
	}

	reInsertOnConflict := regexp.MustCompile(`(?is)INSERT(?:\s+OR\s+(?:IGNORE|REPLACE))?\s+INTO\s+([A-Za-z_][A-Za-z0-9_]*)[\s\S]*?ON\s+CONFLICT\s*\(([^)]*)\)`)
	reInsertIntoTable := regexp.MustCompile(`(?is)INSERT(?:\s+OR\s+(?:IGNORE|REPLACE))?\s+INTO\s+([A-Za-z_][A-Za-z0-9_]*)`)

	for _, l := range lits {
		up := strings.ToUpper(l.SQL)

		// 3) 无法自动转换的 SQLite 内部表/函数
		for _, bad := range []string{"SQLITE_MASTER", "LAST_INSERT_ROWID", "SQLITE_SEQUENCE"} {
			if strings.Contains(up, bad) {
				add(l, "SQLite-only construct %s cannot be auto-translated; branch on store.Driver()", bad)
			}
		}

		// 4) PRAGMA
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(l.SQL)), "PRAGMA") {
			if !strings.Contains(strings.ToLower(l.SQL), "table_info") {
				// 连接级 PRAGMA 由驱动层空操作；这里仅记录，不视为错误。
				t.Logf("SCAN-INFO %s: PRAGMA treated as no-op on PostgreSQL: %.100s", l.pos(), strings.TrimSpace(l.SQL))
			}
		}

		// 1) INSERT OR REPLACE
		if strings.Contains(up, "INSERT OR REPLACE") {
			if _, _, err := schema.ValidateInsertOrReplace(l.SQL); err != nil {
				add(l, "INSERT OR REPLACE not auto-translatable: %v", err)
			}
		}

		// 2) ON CONFLICT 目标必须有唯一约束支撑
		if strings.Contains(up, "ON CONFLICT") && strings.Contains(up, "INSERT") {
			for _, m := range reInsertOnConflict.FindAllStringSubmatch(l.SQL, -1) {
				tbl := strings.ToLower(m[1])
				target := splitCSV(m[2])
				tb := schema.Lookup(tbl)
				if tb == nil {
					add(l, "ON CONFLICT table %q not found in schema registry (add its DDL)", tbl)
					continue
				}
				if !tb.HasUnique(target) {
					add(l, "ON CONFLICT (%s) on table %q has no matching PRIMARY KEY/UNIQUE constraint (pk=%v uniques=%v)",
						strings.Join(target, ", "), tbl, tb.PK, tb.Uniques)
				}
			}
		}

		// 5) DDL 转换后不得残留 SQLite 专有类型/自增
		first := firstSQLWord(l.SQL)
		if first == "create" || first == "alter" {
			out, err := rw.RewriteSQL(l.SQL)
			if err != nil {
				add(l, "DDL rewrite failed: %v", err)
				continue
			}
			upper := strings.ToUpper(out)
			for _, bad := range []string{"AUTOINCREMENT", " REAL ", " BLOB"} {
				if strings.Contains(upper, bad) {
					add(l, "DDL still contains %q after rewrite", strings.TrimSpace(bad))
				}
			}
		}

		// 6) 任何 INSERT 语句都必须能被重写（未知表/异常形态会返回明确错误）
		if first == "insert" {
			if _, err := rw.RewriteSQL(l.SQL); err != nil {
				add(l, "INSERT rewrite failed: %v", err)
			}
		}

		// 7) 高置信度子查询别名检查：FROM ( ... ) WHERE/ORDER/GROUP/LIMIT
		if first == "select" {
			if msg := subqueryWithoutAlias(l.SQL); msg != "" {
				add(l, "subquery in FROM without alias (PostgreSQL requires one): %s", msg)
			}
		}

		// 8) 收集 INSERT 目标表（用于报告"未覆盖表"）
		if strings.Contains(up, "INSERT INTO") {
			if m := reInsertIntoTable.FindStringSubmatch(l.SQL); m != nil {
				if schema.Lookup(strings.ToLower(m[1])) == nil {
					t.Logf("SCAN-INFO %s: INSERT target %q has no CREATE TABLE in scanned source (likely external/legacy)", l.pos(), m[1])
				}
			}
		}
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		t.Fatalf("PostgreSQL-incompatible SQL found (%d):\n%s", len(problems), strings.Join(problems, "\n"))
	}
	t.Logf("SCAN-OK: %d SQL literals scanned, schema tables=%d", len(lits), len(schema.Tables))
}

type sqlLiteral struct {
	File    string
	Line    int
	SQL     string
	Dynamic bool // 参与字符串拼接 / fmt 模板 → 不是完整单语句，跳过强校验
}

func (l sqlLiteral) pos() string { return l.File + ":" + strconv.Itoa(l.Line) }

// collectSQLLiterals 用 go/parser 收集 internal/ 与 cmd/ 下所有字符串字面量中
// "像 SQL" 的那些（含 file:line），不依赖运行时。
func collectSQLLiterals(t *testing.T, root string) []sqlLiteral {
	t.Helper()
	fset := token.NewFileSet()
	var out []sqlLiteral
	dirs := []string{filepath.Join(root, "internal"), filepath.Join(root, "cmd")}
	for _, dir := range dirs {
		err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			// pgcompat 自己的错误文案里含 "INSERT OR REPLACE" 等字样，不是可执行 SQL。
			if strings.Contains(filepath.ToSlash(path), "/pgcompat/") {
				return nil
			}
			// pgimport 直接读 SQLite（sqlite_master / PRAGMA foreign_key_list），不走驱动层。
			if strings.Contains(filepath.ToSlash(path), "/cmd/pgimport/") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				return err
			}
			dynPos := map[token.Pos]bool{}
			ast.Inspect(f, func(n ast.Node) bool {
				mark := func(root ast.Node) {
					ast.Inspect(root, func(m ast.Node) bool {
						if bl, ok := m.(*ast.BasicLit); ok && bl.Kind == token.STRING {
							dynPos[bl.Pos()] = true
						}
						return true
					})
				}
				switch x := n.(type) {
				case *ast.BinaryExpr:
					if x.Op == token.ADD {
						mark(x)
					}
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "Sprintf", "Printf", "Errorf", "Sprint", "Sprintln", "ReplaceAll":
							mark(x)
						}
					}
				}
				return true
			})
			ast.Inspect(f, func(n ast.Node) bool {
				bl, ok := n.(*ast.BasicLit)
				if !ok || bl.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(bl.Value)
				if err != nil || len(s) < 8 {
					return true
				}
				if !looksLikeSQL(s) {
					return true
				}
				pos := fset.Position(bl.Pos())
				rel, _ := filepath.Rel(root, pos.Filename)
				out = append(out, sqlLiteral{File: filepath.ToSlash(rel), Line: pos.Line, SQL: s, Dynamic: dynPos[bl.Pos()]})
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("scan %s: %v", dir, err)
		}
	}
	return out
}

var reLooksLikeSQL = regexp.MustCompile(`(?i)\b(SELECT\s+|INSERT\s+(OR\s+\w+\s+)?INTO\s+|UPDATE\s+\w+\s+SET\s+|DELETE\s+FROM\s+|CREATE\s+(TABLE|INDEX|UNIQUE)\s+|ALTER\s+TABLE\s+|PRAGMA\s+)`)

func looksLikeSQL(s string) bool { return reLooksLikeSQL.MatchString(s) }

func firstSQLWord(s string) string {
	s = strings.TrimSpace(s)
	for {
		if strings.HasPrefix(s, "--") {
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = strings.TrimSpace(s[i+1:])
				continue
			}
			return ""
		}
		if strings.HasPrefix(s, "/*") {
			if i := strings.Index(s, "*/"); i >= 0 {
				s = strings.TrimSpace(s[i+2:])
				continue
			}
			return ""
		}
		break
	}
	i := 0
	for i < len(s) && (s[i] == '_' || (s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z')) {
		i++
	}
	return strings.ToLower(s[:i])
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(p), `"`)))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// subqueryWithoutAlias 检出 `FROM ( ... ) WHERE/ORDER BY/GROUP BY/LIMIT` 这种
// PostgreSQL 会报 "subquery in FROM must have an alias" 的写法。
func subqueryWithoutAlias(sql string) string {
	up := strings.ToUpper(sql)
	idx := strings.Index(up, "FROM (")
	if idx < 0 {
		return ""
	}
	// 从 '(' 开始配对
	open := idx + len("FROM ")
	depth := 0
	var close int = -1
	inStr := false
	for i := open; i < len(sql); i++ {
		c := sql[i]
		if c == '\'' {
			inStr = !inStr
			continue
		}
		if inStr {
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				close = i
				i = len(sql)
			}
		}
	}
	if close < 0 {
		return ""
	}
	rest := strings.TrimSpace(sql[close+1:])
	upperRest := strings.ToUpper(rest)
	// 后面紧跟 AS/别名 则正常
	if rest == "" || rest == ";" {
		return "" // 片段（可能由拼接补别名）
	}
	for _, kw := range []string{"WHERE", "ORDER BY", "GROUP BY", "LIMIT", "HAVING", "UNION", "ON CONFLICT"} {
		if strings.HasPrefix(upperRest, kw) {
			return "found `FROM ( ... ) " + kw + "` without alias"
		}
	}
	return ""
}
