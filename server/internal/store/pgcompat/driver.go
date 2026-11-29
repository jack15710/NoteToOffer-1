// driver.go — 包装 pgx/v5/stdlib 的 database/sql 驱动，在驱动层完成 SQLite→PostgreSQL 兼容。
//
// 选择在 driver.Connector/Conn/Stmt 层拦截，而不是改 129 处业务 SQL：
//   - 业务代码继续用 *sql.DB + `?` 占位符 + SQLite 方言；
//   - 这里把 SQL 重写后再交给 pgx；
//   - INSERT 到自增表时用 RETURNING 补回 LastInsertId（pgx 不支持 LastInsertId）；
//   - 参数统一归一化为 driver.Value（bool→0/1、[]byte→string、time.Time→RFC3339），
//     因为本库 schema 里没有任何 BOOLEAN/BYTEA 列，全部是 INTEGER/TEXT。
package pgcompat

import (
	"context"
	"database/sql/driver"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Connector 包装底层 Connector（pgx stdlib），每次 Connect 返回重写版连接。
type Connector struct {
	inner driver.Connector
	rw    *Rewriter
}

// NewConnector inner 通常是 stdlib.GetConnector(...)；rw 由 migrations DDL 构建。
func NewConnector(inner driver.Connector, rw *Rewriter) driver.Connector {
	return &Connector{inner: inner, rw: rw}
}

// Connect 建立底层连接并包装。
func (c *Connector) Connect(ctx context.Context) (driver.Conn, error) {
	ci, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &conn{inner: ci, rw: c.rw}, nil
}

// Driver 供 database/sql 使用。
func (c *Connector) Driver() driver.Driver { return c }

// Open 实现 driver.Driver（sql.Open 不会走到这里，Connector 已提供连接）。
func (c *Connector) Open(string) (driver.Conn, error) { return nil, driver.ErrSkip }

/* ---------- conn ---------- */

type conn struct {
	inner driver.Conn
	rw    *Rewriter
}

var (
	_ driver.Conn               = (*conn)(nil)
	_ driver.ConnPrepareContext = (*conn)(nil)
	_ driver.ConnBeginTx        = (*conn)(nil)
	_ driver.ExecerContext      = (*conn)(nil)
	_ driver.QueryerContext     = (*conn)(nil)
	_ driver.NamedValueChecker  = (*conn)(nil)
	_ driver.Pinger             = (*conn)(nil)
	_ driver.SessionResetter    = (*conn)(nil)
	_ driver.Validator          = (*conn)(nil)
)

func (c *conn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	res, err := c.rw.Rewrite(query)
	if err != nil {
		return nil, err
	}
	var st driver.Stmt
	if pc, ok := c.inner.(driver.ConnPrepareContext); ok {
		st, err = pc.PrepareContext(ctx, res.SQL)
	} else {
		st = &fallbackStmt{conn: c.inner, query: res.SQL}
	}
	if err != nil {
		return nil, err
	}
	return &stmt{inner: st, lastInsertCol: res.LastInsertIDColumn}, nil
}

func (c *conn) Close() error { return c.inner.Close() }

func (c *conn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if bt, ok := c.inner.(driver.ConnBeginTx); ok {
		return bt.BeginTx(ctx, opts)
	}
	if opts.Isolation != 0 || opts.ReadOnly {
		return nil, fmt.Errorf("pgcompat: transaction options not supported by underlying driver")
	}
	return c.inner.Begin()
}

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	res, err := c.rw.Rewrite(query)
	if err != nil {
		return nil, err
	}
	if res.LastInsertIDColumn != "" {
		return c.execReturning(ctx, res.SQL, args)
	}
	if ex, ok := c.inner.(driver.ExecerContext); ok {
		return ex.ExecContext(ctx, res.SQL, args)
	}
	st, err := c.inner.Prepare(res.SQL)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	return st.Exec(namedToValues(args))
}

func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	res, err := c.rw.Rewrite(query)
	if err != nil {
		return nil, err
	}
	if qc, ok := c.inner.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, res.SQL, args)
	}
	st, err := c.inner.Prepare(res.SQL)
	if err != nil {
		return nil, err
	}
	return st.Query(namedToValues(args))
}

// execReturning 执行带 RETURNING 的 INSERT，并把最后一行的自增列作为 LastInsertId。
func (c *conn) execReturning(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	rows, err := c.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	dest := make([]driver.Value, 1)
	var lastID int64
	var n int64
	for {
		if err := rows.Next(dest); err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
		n++
		if id, ok := toInt64(dest[0]); ok {
			lastID = id
		}
	}
	return lastInsertResult{id: lastID, affected: n}, nil
}

func (c *conn) Ping(ctx context.Context) error {
	if p, ok := c.inner.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *conn) ResetSession(ctx context.Context) error {
	if sr, ok := c.inner.(driver.SessionResetter); ok {
		return sr.ResetSession(ctx)
	}
	return nil
}

func (c *conn) IsValid() bool {
	if v, ok := c.inner.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

// CheckNamedValue 归一化参数类型。
// 本库 schema 没有 BOOLEAN/BYTEA 列：bool 落 INTEGER 0/1（SQLite 语义），
// []byte 落 TEXT（SQLite 会把 blob 读成 []byte、写入 TEXT 也是原字节）。
func (c *conn) CheckNamedValue(nv *driver.NamedValue) error {
	if nv.Name != "" {
		return fmt.Errorf("pgcompat: named parameters are not supported (got %q)", nv.Name)
	}
	v, err := normalizeValue(nv.Value)
	if err != nil {
		return err
	}
	nv.Value = v
	return nil
}

/* ---------- stmt ---------- */

type stmt struct {
	inner         driver.Stmt
	lastInsertCol string
}

var (
	_ driver.Stmt             = (*stmt)(nil)
	_ driver.StmtExecContext  = (*stmt)(nil)
	_ driver.StmtQueryContext = (*stmt)(nil)
)

func (s *stmt) Close() error  { return s.inner.Close() }
func (s *stmt) NumInput() int { return s.inner.NumInput() }

func (s *stmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), valuesToNamed(args))
}

func (s *stmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), valuesToNamed(args))
}

func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if s.lastInsertCol != "" {
		rows, err := s.QueryContext(ctx, args)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		dest := make([]driver.Value, 1)
		var lastID, n int64
		for {
			if err := rows.Next(dest); err != nil {
				if err == io.EOF {
					break
				}
				return nil, err
			}
			n++
			if id, ok := toInt64(dest[0]); ok {
				lastID = id
			}
		}
		return lastInsertResult{id: lastID, affected: n}, nil
	}
	if ec, ok := s.inner.(driver.StmtExecContext); ok {
		return ec.ExecContext(ctx, args)
	}
	return s.inner.Exec(namedToValues(args))
}

func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	if qc, ok := s.inner.(driver.StmtQueryContext); ok {
		return qc.QueryContext(ctx, args)
	}
	return s.inner.Query(namedToValues(args))
}

// fallbackStmt 底层驱动不支持 ConnPrepareContext 时的兜底。
type fallbackStmt struct {
	conn  driver.Conn
	query string
}

func (s *fallbackStmt) Close() error  { return nil }
func (s *fallbackStmt) NumInput() int { return -1 }
func (s *fallbackStmt) Exec(args []driver.Value) (driver.Result, error) {
	if ex, ok := s.conn.(driver.Execer); ok {
		return ex.Exec(s.query, args)
	}
	return nil, driver.ErrSkip
}
func (s *fallbackStmt) Query(args []driver.Value) (driver.Rows, error) {
	if q, ok := s.conn.(driver.Queryer); ok {
		return q.Query(s.query, args)
	}
	return nil, driver.ErrSkip
}

/* ---------- result / helpers ---------- */

type lastInsertResult struct {
	id       int64
	affected int64
}

func (r lastInsertResult) LastInsertId() (int64, error) { return r.id, nil }
func (r lastInsertResult) RowsAffected() (int64, error) { return r.affected, nil }

func namedToValues(nvs []driver.NamedValue) []driver.Value {
	out := make([]driver.Value, len(nvs))
	for i, nv := range nvs {
		out[i] = nv.Value
	}
	return out
}

func valuesToNamed(vals []driver.Value) []driver.NamedValue {
	out := make([]driver.NamedValue, len(vals))
	for i, v := range vals {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return out
}

func toInt64(v driver.Value) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	case []byte:
		n, err := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// normalizeValue 把 Go 值归一化成 pgx simple-protocol 能安全内联的 driver.Value。
func normalizeValue(v any) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case bool:
		if x {
			return int64(1), nil
		}
		return int64(0), nil
	case string:
		return x, nil
	case []byte:
		// 本库无 bytea 列；SQLite 语义下 blob 与 text 互通。
		return string(x), nil
	case time.Time:
		// 本库时间列全是 TEXT（RFC3339 秒级，与 nowISO() 一致）；
		// 不用 Nano：混合精度会破坏 created_at 的字典序比较。
		return x.UTC().Format(time.RFC3339), nil
	case int64:
		return x, nil
	case float64:
		return x, nil
	}
	if vr, ok := v.(driver.Valuer); ok {
		val, err := vr.Value()
		if err != nil {
			return nil, fmt.Errorf("pgcompat: parameter conversion failed: %w", err)
		}
		return normalizeValue(val)
	}
	cv, err := driver.DefaultParameterConverter.ConvertValue(v)
	if err != nil {
		return nil, fmt.Errorf("pgcompat: unsupported parameter type %T: %w", v, err)
	}
	switch cv.(type) {
	case nil, bool, string, []byte, time.Time, int64, float64:
		return normalizeValue(cv)
	default:
		return nil, fmt.Errorf("pgcompat: unsupported parameter type %T", v)
	}
}
