// postgres.go — PostgreSQL（Neon）打开路径：连接池、SSL 校验、兼容函数、版本化迁移。
//
// 迁移版本号与 SQLite 完全一致（复用 store.migrations 原文，按 PostgreSQL 方言重写后执行），
// 因此同一份 schema_migrations 版本表在两种驱动下语义相同。
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"pivotpath/server/internal/store/pgcompat"
)

const (
	// pgMigrationLockKey 迁移互斥（pg_advisory_xact_lock）：ACA 多副本同时冷启动时串行化迁移。
	pgMigrationLockKey = 7304157
	// pgCompatLockKey 兼容函数安装互斥：并发 CREATE OR REPLACE FUNCTION 会 XX000。
	pgCompatLockKey = 7304158
)

// pgEnsureMigrationTable 在 advisory lock 保护下建版本表。
// 并发 CREATE TABLE IF NOT EXISTS 在 PostgreSQL 有已知的 pg_type 唯一键竞争，
// 所以与迁移共用同一把锁串行化。
func (s *Store) pgEnsureMigrationTable(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '120s'`); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d)`, pgMigrationLockKey)); err != nil {
		tx.Rollback()
		return fmt.Errorf("postgres migration: acquire advisory lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		tx.Rollback()
		return fmt.Errorf("postgres migration: create schema_migrations: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("postgres migration: commit schema_migrations: %w", err)
	}
	return nil
}

func storeBootMark(label string, start time.Time) {
	if os.Getenv("PIVOTPATH_BOOT_TRACE") != "1" {
		return
	}
	log.Printf("[boot] store.%s %dms", label, time.Since(start).Milliseconds())
}

// openPostgres 连接 PostgreSQL（Neon）并完成迁移。
func openPostgres(dsn string) (*Store, error) {
	bootStart := time.Now()
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf(`DB_DRIVER=postgres requires DATABASE_URL

set DATABASE_URL to your Neon connection string, e.g.
  postgres://USER:PASSWORD@ep-xxxx-pooler.region.aws.neon.tech/DBNAME?sslmode=require
(the "-pooler" host is recommended for serverless/long-lived app connections)`)
	}
	if err := validatePostgresDSN(dsn); err != nil {
		return nil, err
	}

	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid DATABASE_URL: %w\nhint: expected postgres://USER:PASSWORD@HOST/DB?sslmode=require (Neon pooled host ends with -pooler)", err)
	}
	// PgBouncer 事务池（Neon -pooler）下不依赖服务端命名预处理语句：
	// simple protocol 由客户端安全内联参数，同时避开参数类型推断差异（SQLite 动态类型）。
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PG_QUERY_EXEC_MODE"))) {
	case "", "simple", "simple_protocol":
		cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	case "exec":
		cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	case "cache", "cache_statement":
		cfg.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	case "cache_describe":
		cfg.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	default:
		return nil, fmt.Errorf("invalid PG_QUERY_EXEC_MODE %q (want simple|exec|cache|cache_describe)", os.Getenv("PG_QUERY_EXEC_MODE"))
	}
	if _, ok := cfg.RuntimeParams["application_name"]; !ok {
		cfg.RuntimeParams["application_name"] = "pivotpath-server"
	}

	connector := stdlib.GetConnector(*cfg)
	db := sql.OpenDB(pgcompat.NewConnector(connector, pgcompat.NewRewriter(migrations...)))
	// Neon serverless：小池 + 定期换连接（冷启动/扩缩容后旧连接可能被回收）。
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)

	s := &Store{DB: db, driver: DriverPostgres}
	// 稳定态：fast_ready 查询本身会建立 Neon 连接；命中时省掉单独的 ping RTT。
	if s.pgFastBootReady() {
		log.Printf("[store] postgres connected: %s", DescribeDSN(dsn))
		storeBootMark("fast_ready", bootStart)
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] store.open skipped (compat+schema+legacy markers ready)")
		}
		return s, nil
	}
	if err := pingPostgres(db); err != nil {
		db.Close()
		return nil, err
	}
	storeBootMark("ping", bootStart)
	log.Printf("[store] postgres connected: %s", DescribeDSN(dsn))

	compatStart := time.Now()
	if err := bootstrapCompat(db); err != nil {
		db.Close()
		return nil, err
	}
	storeBootMark("compat", compatStart)
	migrateStart := time.Now()
	if err := s.migratePostgres(); err != nil {
		db.Close()
		return nil, err
	}
	storeBootMark("migrate", migrateStart)
	legacyStart := time.Now()
	if err := s.migrateLegacyData(); err != nil {
		db.Close()
		return nil, fmt.Errorf("legacy migrate: %w", err)
	}
	storeBootMark("legacy", legacyStart)
	return s, nil
}

// pgFastBootReady 用一条只读查询确认 compat/schema/legacy 三个 marker 都已就绪。
// 命中时跳过 compat 检查、迁移版本检查和 legacy 回填检查（稳定态冷启动省 2–3 个 Neon RTT）。
func (s *Store) pgFastBootReady() bool {
	sum := sha256.Sum256([]byte(pgcompat.CompatDDL))
	hash := hex.EncodeToString(sum[:])
	var compatHash, legacy string
	var schema int
	err := s.DB.QueryRow(`SELECT
		COALESCE((SELECT ddl_hash FROM pg_compat_meta WHERE id=1),''),
		COALESCE((SELECT MAX(version) FROM schema_migrations),0),
		COALESCE((SELECT value FROM kv WHERE key=?),'')`, legacyMigrationMarker).Scan(&compatHash, &schema, &legacy)
	return err == nil && compatHash == hash && schema >= len(migrations) && legacy == "1"
}

// bootstrapCompat 安装 SQLite 兼容函数/聚合。
//
// ACA 多副本同时冷启动时，并发 CREATE OR REPLACE FUNCTION 会撞
// "tuple concurrently updated"（SQLSTATE XX000）；用事务级 advisory lock 串行化。
// 事务级锁在 PgBouncer 事务池（Neon -pooler）下同样安全。
func bootstrapCompat(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sum := sha256.Sum256([]byte(pgcompat.CompatDDL))
	hash := hex.EncodeToString(sum[:])
	// 快路径：marker 表存在且 hash 一致时只做一条只读查询，不再开 advisory-lock 事务。
	var fast string
	if err := db.QueryRowContext(ctx, `SELECT ddl_hash FROM pg_compat_meta WHERE id=1`).Scan(&fast); err == nil && fast == hash {
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] store.compat skipped (hash match, precheck)")
		}
		return nil
	}
	// 兼容旧库：没有 pg_compat_meta（第一轮 marker 上线前）但函数已经由历史启动装好。
	// 只做一条 pg_proc 计数查询，避免在 Neon 首次冷启动重放几十个 CREATE OR REPLACE FUNCTION。
	var funcs int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_proc WHERE proname IN (
		'sqlite_ts','sqlite_datetime','sqlite_date','sqlite_datetime_mod','sqlite_date_mod',
		'sqlite_julianday','json_extract','json_valid','json_array_length','json_set',
		'pgcompat_json_group_object_sfunc','pgcompat_json_group_object_final')`).Scan(&funcs)
	if funcs >= 12 {
		// 补 marker：下次冷启动直接命中 hash 快路径，不再做 pg_proc 扫描。
		_, _ = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS pg_compat_meta(
			id INTEGER PRIMARY KEY, ddl_hash TEXT NOT NULL)`)
		_, _ = db.ExecContext(ctx, `INSERT INTO pg_compat_meta(id,ddl_hash) VALUES(1,?)
			ON CONFLICT(id) DO UPDATE SET ddl_hash=excluded.ddl_hash`, hash)
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] store.compat skipped (legacy functions present; marker written)")
		}
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("postgres compat functions: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '60s'`); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d)`, pgCompatLockKey)); err != nil {
		tx.Rollback()
		return fmt.Errorf("postgres compat functions: acquire advisory lock: %w", err)
	}
	// CompatDDL 是几十个 CREATE OR REPLACE FUNCTION：每次冷启动都执行会明显拖慢 Neon。
	// 用 DDL 内容 hash 做版本标记；相同版本直接跳过（DDL 变更时 hash 自动变化，会重装）。
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS pg_compat_meta(
		id INTEGER PRIMARY KEY, ddl_hash TEXT NOT NULL)`); err != nil {
		tx.Rollback()
		return fmt.Errorf("postgres compat meta: %w", err)
	}
	var current string
	_ = tx.QueryRowContext(ctx, `SELECT ddl_hash FROM pg_compat_meta WHERE id=1`).Scan(&current)
	if current == hash {
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("postgres compat functions: commit: %w", err)
		}
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] store.compat.ddl skipped (hash match)")
		}
		return nil
	}
	ddlStart := time.Now()
	if _, err := tx.ExecContext(ctx, pgcompat.CompatDDL); err != nil {
		tx.Rollback()
		return fmt.Errorf("postgres compat functions: %w", err)
	}
	if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
		log.Printf("[boot] store.compat.ddl applied %dms", time.Since(ddlStart).Milliseconds())
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO pg_compat_meta(id,ddl_hash) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET ddl_hash=excluded.ddl_hash`, hash); err != nil {
		tx.Rollback()
		return fmt.Errorf("postgres compat meta: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("postgres compat functions: commit: %w", err)
	}
	return nil
}

// pingPostgres 带重试的连接检查（Neon 冷启动可能 1–3s，偶发 5s+）。
func pingPostgres(db *sql.DB) error {
	const attempts = 4
	delays := []time.Duration{0, 700 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if d := delays[i]; d > 0 {
			time.Sleep(d)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := db.PingContext(ctx)
		cancel()
		if err == nil {
			if i > 0 {
				log.Printf("[store] postgres 连接成功（第 %d/%d 次尝试）", i+1, attempts)
			}
			return nil
		}
		lastErr = err
		log.Printf("[store] postgres 连接失败（第 %d/%d 次）: %v", i+1, attempts, err)
	}
	return fmt.Errorf(`cannot connect to PostgreSQL: %w

hints:
  - Neon URL shape: postgres://USER:PASSWORD@ep-xxxx-pooler.region.aws.neon.tech/DB?sslmode=require
  - use the "-pooler" host for app traffic (this server keeps a small pool)
  - Neon free instances may take a few seconds to wake up; connection was retried %d times
  - on Azure Container Apps, confirm DATABASE_URL secret and outbound egress`, lastErr, attempts)
}

// validatePostgresDSN 明确失败：空串/非法/对非本机禁用 SSL。
func validatePostgresDSN(dsn string) error {
	info, err := parseDSNInfo(dsn)
	if err != nil {
		return err
	}
	if info.host == "" {
		return fmt.Errorf("invalid DATABASE_URL: missing host (got %s)", DescribeDSN(dsn))
	}
	if info.sslmode == "" {
		if !isLocalHost(info.host) {
			log.Printf("[store] warning: DATABASE_URL has no sslmode; Neon requires TLS — append ?sslmode=require")
		}
		return nil
	}
	switch info.sslmode {
	case "disable", "allow", "prefer":
		if !isLocalHost(info.host) {
			return fmt.Errorf("refusing DATABASE_URL with sslmode=%s against non-local host %q: Neon requires TLS; use sslmode=require (or verify-full)",
				info.sslmode, info.host)
		}
	}
	return nil
}

func isLocalHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasPrefix(h, "/")
}

type dsnInfo struct {
	host    string
	dbname  string
	sslmode string
}

// parseDSNInfo 支持 postgres:// URL 与 key=value 两种 DSN 形式。
func parseDSNInfo(dsn string) (dsnInfo, error) {
	var info dsnInfo
	d := strings.TrimSpace(dsn)
	if strings.HasPrefix(d, "postgres://") || strings.HasPrefix(d, "postgresql://") {
		u, err := url.Parse(d)
		if err != nil {
			return info, fmt.Errorf("invalid DATABASE_URL: %w", err)
		}
		info.host = u.Hostname()
		info.dbname = strings.TrimPrefix(u.Path, "/")
		info.sslmode = strings.ToLower(u.Query().Get("sslmode"))
		return info, nil
	}
	// key=value 形式（libpq / pgx）
	for _, field := range strings.Fields(d) {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, "'\"")
		switch strings.ToLower(k) {
		case "host":
			info.host = v
		case "dbname":
			info.dbname = v
		case "sslmode":
			info.sslmode = strings.ToLower(v)
		}
	}
	if info.host == "" && !strings.Contains(d, "=") {
		return info, fmt.Errorf("invalid DATABASE_URL: expected postgres://... or key=value DSN")
	}
	return info, nil
}

// DescribeDSN 生成可安全写日志的连接串描述（不含密码）。
func DescribeDSN(dsn string) string {
	info, err := parseDSNInfo(dsn)
	if err != nil {
		return "(unparseable DSN)"
	}
	ssl := info.sslmode
	if ssl == "" {
		ssl = "(default)"
	}
	db := info.dbname
	if db == "" {
		db = "(default)"
	}
	return fmt.Sprintf("host=%s db=%s sslmode=%s", info.host, db, ssl)
}

// migratePostgres 版本化迁移：与 SQLite 相同的 migrations 切片，按 PostgreSQL 方言重写后执行。
//
// 并发安全：每版本一个事务，事务内先取 pg_advisory_xact_lock（PgBouncer 事务池安全），
// 拿到锁后重新读 schema_migrations，避免多副本重复执行。
func (s *Store) migratePostgres() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// 快路径：绝大多数冷启动 schema 已是最新，先用一条只读查询判断，避免 advisory lock/建表事务。
	var cur int
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&cur); err == nil && cur >= len(migrations) {
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] store.migrate skipped (schema v%d)", cur)
		}
		return nil
	}
	if err := s.pgEnsureMigrationTable(ctx); err != nil {
		return err
	}

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("postgres migration aborted: %w", err)
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '120s'`); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d)`, pgMigrationLockKey)); err != nil {
			tx.Rollback()
			return fmt.Errorf("postgres migration: acquire advisory lock: %w", err)
		}
		var cur int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&cur); err != nil {
			tx.Rollback()
			return err
		}
		if cur >= len(migrations) {
			if err := tx.Commit(); err != nil {
				return err
			}
			return nil
		}
		v := cur + 1
		if _, err := tx.ExecContext(ctx, migrations[cur]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration v%d (postgres): %w", v, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, datetime('now'))`, v); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration v%d: record version: %w", v, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration v%d: commit: %w", v, err)
		}
		log.Printf("[store] postgres migration v%d applied", v)
	}
}
