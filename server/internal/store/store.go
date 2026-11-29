// Package store 存储层：默认 SQLite（modernc.org/sqlite 纯 Go 驱动，无 cgo，跨平台单二进制）；
// DB_DRIVER=postgres 时走 PostgreSQL/Neon（pgx/v5）。SQL 方言差异在 pgcompat 驱动层抹平，
// 业务包继续用 *sql.DB + SQLite 风格 SQL，不感知方言。
// 纪律：服务端是唯一 source of truth；所有写操作在事务内完成（原子操作铁律）。
// 迁移：schema_migrations 版本表，只增不改（与契约"只加不改"纪律同源；两种驱动版本号一致）。
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// 支持的数据库驱动。默认 sqlite（本地/回滚路径），生产灰度用 postgres（Neon）。
const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
)

// Store 包装数据库连接。
//
// driver 为空等价 sqlite——兼容历史上 `&store.Store{DB: db}` 的写法（deepdig 等包直接构造）。
// 判断方言请用 s.Driver()，不要直接读字段。
type Store struct {
	DB     *sql.DB
	driver string
}

// Driver 返回当前方言："sqlite" 或 "postgres"。
func (s *Store) Driver() string {
	if s == nil || s.driver == "" {
		return DriverSQLite
	}
	return s.driver
}

// IsPostgres 是否运行在 PostgreSQL（Neon）。
func (s *Store) IsPostgres() bool { return s.Driver() == DriverPostgres }

// openConfig Open 的可选项集合。
type openConfig struct {
	driver string
	dsn    string
}

// Option Open 选项。
type Option func(*openConfig)

// WithDriver 选择驱动：sqlite（默认）| postgres。
func WithDriver(driver string) Option { return func(c *openConfig) { c.driver = driver } }

// WithDSN postgres 连接串（postgres://...，Neon 建议 -pooler + sslmode=require）。
func WithDSN(dsn string) Option { return func(c *openConfig) { c.dsn = dsn } }

// Open 打开（或创建）数据库。
//
//   - 默认（无选项 / DB_DRIVER=sqlite）：打开 path 指向的 SQLite；WAL + busy_timeout。
//   - DB_DRIVER=postgres：忽略 path，使用 WithDSN / DATABASE_URL 连接 PostgreSQL（Neon）。
//
// 业务层不感知方言；SQL 兼容在驱动层完成（internal/store/pgcompat）。
func Open(path string, opts ...Option) (*Store, error) {
	cfg := openConfig{driver: DriverSQLite}
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	switch strings.ToLower(strings.TrimSpace(cfg.driver)) {
	case "", DriverSQLite:
		return openSQLite(path)
	case DriverPostgres:
		return openPostgres(cfg.dsn)
	default:
		return nil, fmt.Errorf("unknown DB_DRIVER %q: want %q or %q", cfg.driver, DriverSQLite, DriverPostgres)
	}
}

// OpenFromEnv 按环境变量选择驱动：DB_DRIVER（默认 sqlite）+ DATABASE_URL。
func OpenFromEnv(path string) (*Store, error) {
	return Open(path, WithDriver(os.Getenv("DB_DRIVER")), WithDSN(os.Getenv("DATABASE_URL")))
}

// openSQLite 打开（或创建）数据库；WAL 模式 + busy_timeout（并发写安全）
func openSQLite(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// v9.15.3：_txlock=immediate —— Go 的 Begin() 默认 deferred，读后再写时若其它连接已提交，
	// SQLite 会立刻报 "database is locked (517/SQLITE_BUSY_SNAPSHOT)"（mock 购买实测踩到）。
	// IMMEDIATE 在 BEGIN 即取写锁，配合 busy_timeout 串行化写者，避免快照升级失败。
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// 连接池策略：WAL 允许并发读 + 单写者；busy_timeout(5s) 吸收写冲突。
	// 池上限保持小（写路径串行化压力低——单一用户纪律），但不设为 1：
	// MaxOpenConns(1) 下"rows 提前 break + 后续写"会永久死锁（连接被占），
	// 小池将其降级为最多 5s 的 BUSY 等待，可自动恢复。
	db.SetMaxOpenConns(4)
	s := &Store{DB: db, driver: DriverSQLite}
	migrateStart := time.Now()
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	storeBootMark("migrate", migrateStart)
	legacyStart := time.Now()
	// v4.5 D1-2：存量数据回填（幂等——幂等键 = source_ref / 已回填状态检查；二次启动零写入）
	if err := s.migrateLegacyData(); err != nil {
		db.Close()
		return nil, fmt.Errorf("legacy migrate: %w", err)
	}
	storeBootMark("legacy", legacyStart)
	return s, nil
}

// Close 关闭
func (s *Store) Close() error { return s.DB.Close() }

/* ---------- 迁移 ---------- */

var migrations = []string{
	// v1：M1 骨架（账号/会话/商业化/审计）
	`
        CREATE TABLE IF NOT EXISTS accounts (
                id            TEXT PRIMARY KEY,
                email         TEXT NOT NULL UNIQUE,
                pass_hash     TEXT NOT NULL DEFAULT '',
                siwa_sub      TEXT UNIQUE,
                display_name  TEXT NOT NULL DEFAULT '',
                banned        INTEGER NOT NULL DEFAULT 0,
                deleted_at    TEXT,
                created_at    TEXT NOT NULL,
                updated_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_accounts_siwa ON accounts(siwa_sub);

        CREATE TABLE IF NOT EXISTS sessions (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL REFERENCES accounts(id),
                kind         TEXT NOT NULL,               -- access | refresh
                token_hash   TEXT NOT NULL UNIQUE,        -- SHA-256(token)，明文不落库
                device       TEXT NOT NULL DEFAULT '',
                expires_at   TEXT NOT NULL,
                revoked_at   TEXT,
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_sessions_account ON sessions(account_id);

        CREATE TABLE IF NOT EXISTS entitlements (
                id          TEXT PRIMARY KEY,
                account_id  TEXT NOT NULL REFERENCES accounts(id),
                sku         TEXT NOT NULL,                -- basic | pro_quarterly | pro_yearly | campaign
                source      TEXT NOT NULL,                -- iap | founding | grant
                active      INTEGER NOT NULL DEFAULT 1,
                expires_at  TEXT,                         -- NULL=永久（basic/campaign 买断）
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_ent_account ON entitlements(account_id);

        CREATE TABLE IF NOT EXISTS purchases (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL REFERENCES accounts(id),
                sku          TEXT NOT NULL,
                price_usd    REAL NOT NULL,
                currency     TEXT NOT NULL DEFAULT 'USD',
                state        TEXT NOT NULL,               -- pending | verified | refunded
                receipt_hash TEXT NOT NULL DEFAULT '',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_purchases_account ON purchases(account_id);

        CREATE TABLE IF NOT EXISTS subscriptions (
                id            TEXT PRIMARY KEY,
                account_id    TEXT NOT NULL REFERENCES accounts(id),
                sku           TEXT NOT NULL,              -- pro_quarterly | pro_yearly
                period_start  TEXT NOT NULL,
                period_end    TEXT NOT NULL,
                auto_renew    INTEGER NOT NULL DEFAULT 1,
                cancel_at     TEXT,
                locked_price  REAL NOT NULL DEFAULT 0,    -- founding 锁价（0=非锁价）
                created_at    TEXT NOT NULL,
                updated_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_subs_account ON subscriptions(account_id);

        CREATE TABLE IF NOT EXISTS ledger_entries (
                id            INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id    TEXT NOT NULL REFERENCES accounts(id),
                kind          TEXT NOT NULL,              -- dig_free | dig_paid | live_quota | pro_period | campaign_buy | ...
                delta         INTEGER NOT NULL,           -- 正负计数（次数型）
                balance_after INTEGER NOT NULL,           -- 变动后余额（次数型）
                ref_id        TEXT NOT NULL DEFAULT '',   -- 关联实体（deep_dig/session/purchase id）
                note          TEXT NOT NULL DEFAULT '',
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_ledger_account ON ledger_entries(account_id, kind);

        CREATE TABLE IF NOT EXISTS admin_audit (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                admin_id    TEXT NOT NULL,
                action      TEXT NOT NULL,                -- config_write | slot_write | ...
                target      TEXT NOT NULL,
                before_json TEXT NOT NULL DEFAULT '',
                after_json  TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS kv (
                key   TEXT PRIMARY KEY,
                value TEXT NOT NULL
        );
        `,
	// v2：M2 深挖两火 + 成长飞轮账本
	`
        CREATE TABLE IF NOT EXISTS deep_digs (
                id          TEXT PRIMARY KEY,
                account_id  TEXT NOT NULL REFERENCES accounts(id),
                mode        TEXT NOT NULL,               -- resume_only | jd_resume
                state       TEXT NOT NULL,               -- digging|fire1_done|reported|failed
                resume_text TEXT NOT NULL,
                jd_text     TEXT NOT NULL DEFAULT '',
                intent      TEXT NOT NULL DEFAULT '',
                resume_hash TEXT NOT NULL,
                fire1_json  TEXT NOT NULL DEFAULT '',
                fire2_json  TEXT NOT NULL DEFAULT '',
                error       TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL,
                updated_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_digs_account ON deep_digs(account_id, created_at);

        CREATE TABLE IF NOT EXISTS gap_items (
                id          TEXT PRIMARY KEY,
                account_id  TEXT NOT NULL REFERENCES accounts(id),
                deep_dig_id TEXT NOT NULL,
                title       TEXT NOT NULL,
                description TEXT NOT NULL DEFAULT '',
                priority    TEXT NOT NULL DEFAULT 'mid',   -- high | mid | low
                confidence  REAL NOT NULL DEFAULT 50,      -- 信心指数（EMA）
                status      TEXT NOT NULL DEFAULT 'open',  -- open | doing | closed
                created_at  TEXT NOT NULL,
                closed_at   TEXT
        );
        CREATE INDEX IF NOT EXISTS idx_gaps_account ON gap_items(account_id, status);

        CREATE TABLE IF NOT EXISTS direction_cards (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL REFERENCES accounts(id),
                deep_dig_id  TEXT NOT NULL,
                rank         INTEGER NOT NULL,
                title        TEXT NOT NULL,
                why          TEXT NOT NULL DEFAULT '',
                pool_position TEXT NOT NULL DEFAULT '',
                gaps_json    TEXT NOT NULL DEFAULT '[]',
                underrated   TEXT NOT NULL DEFAULT '',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_dirs_account ON direction_cards(account_id);

        CREATE TABLE IF NOT EXISTS daily_questions (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL REFERENCES accounts(id),
                dig_id       TEXT NOT NULL DEFAULT '',
                gap_id       TEXT NOT NULL DEFAULT '',
                day          TEXT NOT NULL,               -- YYYY-MM-DD（账号本地日）
                seq          INTEGER NOT NULL DEFAULT 0,
                question_text TEXT NOT NULL,
                q_source     TEXT NOT NULL DEFAULT 'gap', -- gap | llm_first_batch
                answer_text  TEXT NOT NULL DEFAULT '',
                conf_before  REAL,
                conf_after   REAL,
                score        REAL,
                rubric_json  TEXT NOT NULL DEFAULT '',
                got_it       INTEGER NOT NULL DEFAULT 0,
                created_at   TEXT NOT NULL,
                answered_at  TEXT
        );
        CREATE INDEX IF NOT EXISTS idx_daily_account_day ON daily_questions(account_id, day);

        CREATE TABLE IF NOT EXISTS confidence_events (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id  TEXT NOT NULL,
                gap_id      TEXT NOT NULL,
                question_id TEXT NOT NULL DEFAULT '',
                delta       REAL NOT NULL,
                after_value REAL NOT NULL,
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_conf_account ON confidence_events(account_id);

        CREATE TABLE IF NOT EXISTS position_scores (
                id            INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id    TEXT NOT NULL,
                dig_id        TEXT NOT NULL DEFAULT '',
                resume_score  REAL NOT NULL,
                ability_score REAL NOT NULL,
                percentile    REAL NOT NULL,
                pool_type     TEXT NOT NULL DEFAULT '通用中级候选池',
                note          TEXT NOT NULL DEFAULT '',  -- deepdig | gap_closed +1 | reverify
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_pos_account ON position_scores(account_id);

        -- DEPRECATED v4.5: 被 resume_history 取代，勿用作真源（04 §1；仅存量读兼容——06 红线：只增不删）
        CREATE TABLE IF NOT EXISTS resume_versions (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL REFERENCES accounts(id),
                dig_id       TEXT NOT NULL,
                ver          TEXT NOT NULL,               -- A | B | A2（重验版）
                payload_json TEXT NOT NULL,
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_resume_versions ON resume_versions(account_id, ver);

        CREATE TABLE IF NOT EXISTS llm_calls (
                id             INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id     TEXT NOT NULL DEFAULT '',
                slot           TEXT NOT NULL,
                prompt_version INTEGER NOT NULL DEFAULT 0,
                supplier       TEXT NOT NULL,
                tokens_in      INTEGER NOT NULL DEFAULT 0,
                tokens_out     INTEGER NOT NULL DEFAULT 0,
                latency_ms     INTEGER NOT NULL DEFAULT 0,
                cost_usd       REAL NOT NULL DEFAULT 0,
                ok             INTEGER NOT NULL DEFAULT 1,
                trace_id       TEXT NOT NULL DEFAULT '',
                created_at     TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_llm_calls ON llm_calls(account_id, slot);
        `,
	// v3：M3 面试舱（coldstart 同进程嵌入）
	`
        CREATE TABLE IF NOT EXISTS interview_sessions (
                id            TEXT PRIMARY KEY,
                account_id    TEXT NOT NULL REFERENCES accounts(id),
                mode          TEXT NOT NULL,               -- drill | live
                type          TEXT NOT NULL,               -- mini | standard
                scene_key     TEXT NOT NULL DEFAULT '',
                scene_name    TEXT NOT NULL DEFAULT '',
                persona_key   TEXT NOT NULL DEFAULT 'gentle',
                interviewer_id TEXT NOT NULL DEFAULT 'mei',
                state         TEXT NOT NULL,               -- asking | followup | finished | reported
                voice         INTEGER NOT NULL DEFAULT 1,  -- 语音轨（0=纯文本）
                q_total       INTEGER NOT NULL DEFAULT 0,
                q_index       INTEGER NOT NULL DEFAULT 0,
                followup_count INTEGER NOT NULL DEFAULT 0,
                followup_max  INTEGER NOT NULL DEFAULT 0,
                resume_text   TEXT NOT NULL DEFAULT '',
                jd_text       TEXT NOT NULL DEFAULT '',
                direction     TEXT NOT NULL DEFAULT '',
                current_qid   TEXT NOT NULL DEFAULT '',
                created_at    TEXT NOT NULL,
                updated_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_iv_sessions ON interview_sessions(account_id, created_at);

        CREATE TABLE IF NOT EXISTS interview_turns (
                id            INTEGER PRIMARY KEY AUTOINCREMENT,
                session_id    TEXT NOT NULL REFERENCES interview_sessions(id),
                qid           TEXT NOT NULL,
                seq           INTEGER NOT NULL DEFAULT 0,
                kind          TEXT NOT NULL DEFAULT 'question', -- question | followup
                question      TEXT NOT NULL,
                intent        TEXT NOT NULL DEFAULT '',
                test_points_json TEXT NOT NULL DEFAULT '[]',
                source        TEXT NOT NULL DEFAULT 'bank',     -- bank | llm | resume | jd | behavior | followup | generic
                answer        TEXT NOT NULL DEFAULT '',
                answered_at   TEXT,
                score         REAL NOT NULL DEFAULT 0,
                comment       TEXT NOT NULL DEFAULT '',
                is_followup_for TEXT NOT NULL DEFAULT '',
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_iv_turns ON interview_turns(session_id, qid);

        CREATE TABLE IF NOT EXISTS interview_reports (
                session_id    TEXT PRIMARY KEY,
                account_id    TEXT NOT NULL,
                report_json   TEXT NOT NULL,
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_iv_reports ON interview_reports(account_id);

        CREATE TABLE IF NOT EXISTS qbank_questions (
                id            TEXT PRIMARY KEY,
                text          TEXT NOT NULL,
                intent        TEXT NOT NULL DEFAULT '',
                test_points_json TEXT NOT NULL DEFAULT '[]',
                dim_hints_json   TEXT NOT NULL DEFAULT '[]',
                difficulty    TEXT NOT NULL DEFAULT 'L2',
                direction_id  TEXT NOT NULL DEFAULT '',
                role_family   TEXT NOT NULL DEFAULT '',
                status        TEXT NOT NULL DEFAULT 'approved',
                usage_count   INTEGER NOT NULL DEFAULT 0,
                last_used_at  TEXT NOT NULL DEFAULT '',
                dedup_hash    TEXT NOT NULL DEFAULT '',
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_qbank_pick ON qbank_questions(status, direction_id);
        `,
	// v4：M6 供应商网关（v3.5）——LLM 缓存计量 + ASR/TTS 用量账本
	`
        ALTER TABLE llm_calls ADD COLUMN provider TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN model TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN cached_tokens INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE llm_calls ADD COLUMN cache_mode TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN prefix_hash TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN cost_yuan REAL NOT NULL DEFAULT 0;
        CREATE INDEX IF NOT EXISTS idx_llm_calls_slot ON llm_calls(slot, created_at);
        CREATE INDEX IF NOT EXISTS idx_llm_calls_day ON llm_calls(substr(created_at,1,10));

        CREATE TABLE IF NOT EXISTS asr_calls (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id  TEXT NOT NULL DEFAULT '',
                supplier    TEXT NOT NULL,
                stage       TEXT NOT NULL DEFAULT '',
                audio_bytes INTEGER NOT NULL DEFAULT 0,
                audio_ms    INTEGER NOT NULL DEFAULT 0,
                text_chars  INTEGER NOT NULL DEFAULT 0,
                latency_ms  INTEGER NOT NULL DEFAULT 0,
                cost_yuan   REAL NOT NULL DEFAULT 0,
                ok          INTEGER NOT NULL DEFAULT 1,
                trace_id    TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_asr_calls_day ON asr_calls(substr(created_at,1,10));

        CREATE TABLE IF NOT EXISTS tts_calls (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id  TEXT NOT NULL DEFAULT '',
                supplier    TEXT NOT NULL,
                voice       TEXT NOT NULL DEFAULT '',
                text_chars  INTEGER NOT NULL DEFAULT 0,
                audio_bytes INTEGER NOT NULL DEFAULT 0,
                cached      INTEGER NOT NULL DEFAULT 0,
                latency_ms  INTEGER NOT NULL DEFAULT 0,
                cost_yuan   REAL NOT NULL DEFAULT 0,
                ok          INTEGER NOT NULL DEFAULT 1,
                trace_id    TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_tts_calls_day ON tts_calls(substr(created_at,1,10));

        CREATE TABLE IF NOT EXISTS sprint_usage (
                account_id TEXT PRIMARY KEY,
                packs     INTEGER NOT NULL DEFAULT 0,
                used      INTEGER NOT NULL DEFAULT 0,
                updated_at TEXT NOT NULL DEFAULT ''
        );
        `,
	// v5：M6 行业动态库（v3.5）——白名单信源 + AI 摘编 + 过审 + 日更审计
	`
        CREATE TABLE IF NOT EXISTS industry_events (
                id           TEXT PRIMARY KEY,
                company      TEXT NOT NULL,
                direction    TEXT NOT NULL DEFAULT '',
                kind         TEXT NOT NULL,               -- hiring | layoff
                number_label TEXT NOT NULL DEFAULT '',
                note         TEXT NOT NULL DEFAULT '',
                summary      TEXT NOT NULL DEFAULT '',    -- App 内摘要（不跳外链）
                source_name  TEXT NOT NULL DEFAULT '',    -- 信源名（必填：不编造信源红线）
                source_url   TEXT NOT NULL DEFAULT '',    -- 信源 URL（仅存证，永不下发 App）
                action_hint  TEXT NOT NULL DEFAULT '',    -- 行动尾巴（焦虑→动作 三步规则）
                relevance    TEXT NOT NULL DEFAULT '',    -- 与用户方向的可迁移解读
                status       TEXT NOT NULL DEFAULT 'approved', -- draft | approved | rejected | hidden
                at           TEXT NOT NULL,               -- 事件日期 YYYY-MM-DD
                created_at   TEXT NOT NULL,
                updated_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_industry_status ON industry_events(status, at DESC);

        CREATE TABLE IF NOT EXISTS industry_runs (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                day         TEXT NOT NULL,
                trigger     TEXT NOT NULL DEFAULT '',    -- daily | admin
                fetched     INTEGER NOT NULL DEFAULT 0,
                drafted     INTEGER NOT NULL DEFAULT 0,
                approved    INTEGER NOT NULL DEFAULT 0,
                ok          INTEGER NOT NULL DEFAULT 1,
                note        TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_industry_runs ON industry_runs(day);
        `,
	// v6：v3.5.1 配置版本 + 每场成本核算——方案快照可回滚、调用归因到业务场次与配置版本
	`
        CREATE TABLE IF NOT EXISTS config_versions (
                id           INTEGER PRIMARY KEY AUTOINCREMENT,
                label        TEXT NOT NULL DEFAULT '',   -- 方案名（空=保存时自动存档）
                note         TEXT NOT NULL DEFAULT '',
                config_json  TEXT NOT NULL,              -- server.json 全量快照
                auto         INTEGER NOT NULL DEFAULT 0, -- 1=自动存档 0=具名方案
                active       INTEGER NOT NULL DEFAULT 0, -- 当前生效版本（llm_calls 归因锚点）
                created_at   TEXT NOT NULL,
                activated_at TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_cfgver ON config_versions(active, id);

        ALTER TABLE llm_calls ADD COLUMN config_version INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE llm_calls ADD COLUMN biz_type TEXT NOT NULL DEFAULT '';  -- interview | deepdig | growth | industry | admin
        ALTER TABLE llm_calls ADD COLUMN biz_id TEXT NOT NULL DEFAULT '';    -- 面试 sid / 深挖 digID / 行业日更日
        CREATE INDEX IF NOT EXISTS idx_llm_calls_biz ON llm_calls(biz_type, biz_id);
        CREATE INDEX IF NOT EXISTS idx_llm_calls_ver ON llm_calls(config_version);

        ALTER TABLE asr_calls ADD COLUMN config_version INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE asr_calls ADD COLUMN biz_type TEXT NOT NULL DEFAULT '';
        ALTER TABLE asr_calls ADD COLUMN biz_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE tts_calls ADD COLUMN config_version INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE tts_calls ADD COLUMN biz_type TEXT NOT NULL DEFAULT '';
        ALTER TABLE tts_calls ADD COLUMN biz_id TEXT NOT NULL DEFAULT '';
        `,
	// v7：v3.5.2 数据链路定位——llm_calls 带业务调用点（哪个函数哪一行发起调用）
	`
        ALTER TABLE llm_calls ADD COLUMN caller TEXT NOT NULL DEFAULT ''; -- 业务调用点 file:line（数据链路定位锚点）
        CREATE INDEX IF NOT EXISTS idx_llm_calls_caller ON llm_calls(caller);
        `,
	// v8：v3.9.6 注册后置 + 资产工坊——设备号直连账户（accounts.device_id）+ 九槽位运行记录（asset_runs）
	`
        ALTER TABLE accounts ADD COLUMN device_id TEXT NOT NULL DEFAULT '';
        CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_device ON accounts(device_id) WHERE device_id != '';

        CREATE TABLE IF NOT EXISTS asset_runs (
                id          TEXT PRIMARY KEY,
                account_id  TEXT NOT NULL REFERENCES accounts(id),
                slot        TEXT NOT NULL,               -- S13/S15-S21/S26（资产工坊九槽位）
                inputs_json TEXT NOT NULL DEFAULT '',    -- 本次输入（审计与回放）
                output_json TEXT NOT NULL DEFAULT '',    -- 槽位产出 JSON
                ok          INTEGER NOT NULL DEFAULT 1,
                error       TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_asset_runs ON asset_runs(account_id, slot, created_at);
        `,
	// v9：v3.9.15 简历草稿即时落库（指纹）+ 面试实时字幕留证
	`
        CREATE TABLE IF NOT EXISTS resume_drafts (
                account_id  TEXT PRIMARY KEY REFERENCES accounts(id),
                text        TEXT NOT NULL,
                fingerprint TEXT NOT NULL,               -- SHA-256 前 16 hex（内容指纹）
                updated_at  TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS interview_partials (
                sid        TEXT NOT NULL,                -- 面试场次
                qid        TEXT NOT NULL,                -- 题目
                text       TEXT NOT NULL,                -- 端侧实时转写（最新）
                done_hit   INTEGER NOT NULL DEFAULT 0,   -- 服务端完成词检测命中标记
                updated_at TEXT NOT NULL,
                PRIMARY KEY (sid, qid)
        );
        `,
	// v10：v3.10.0 PRD v1.4 简历产品重构——交互确认层 + 事实库快照 + 1+1 生成任务
	// + 主张池 + 分数审计账本 + 面试单问三档（能力分账本燃料）。
	`
        ALTER TABLE deep_digs ADD COLUMN snapshot_version INTEGER NOT NULL DEFAULT 0;

        CREATE TABLE IF NOT EXISTS interact_segments (
                id               TEXT PRIMARY KEY,           -- isg_ 前缀
                account_id       TEXT NOT NULL REFERENCES accounts(id),
                dig_id           TEXT NOT NULL,
                seq              INTEGER NOT NULL DEFAULT 0,  -- 服务端顺序（客户端不得重排）
                quote            TEXT NOT NULL DEFAULT '',    -- 素材原文逐字片段（锚点，可校验）
                verdict          TEXT NOT NULL DEFAULT '',    -- 说得好 | 有问题
                issues_json      TEXT NOT NULL DEFAULT '[]',  -- 问题清单
                suggestion       TEXT NOT NULL DEFAULT '',    -- 建议表述（safe=提案；gap=补齐路径）
                question         TEXT NOT NULL DEFAULT '',    -- 确认问句
                suggestion_class TEXT NOT NULL DEFAULT 'safe',-- safe | gap
                default_action   TEXT NOT NULL DEFAULT 'adopted', -- safe 默认 adopted；gap 恒 none
                status           TEXT NOT NULL DEFAULT 'pending', -- pending|adopted|edited|rejected（服务端权威）
                edited_text      TEXT NOT NULL DEFAULT '',    -- 用户编辑后的最终文本（edited 时）
                claim_id         TEXT NOT NULL DEFAULT '',    -- 关联主张（主张池抽样用）
                created_at       TEXT NOT NULL,
                updated_at       TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_iseg_dig ON interact_segments(dig_id, seq);

        CREATE TABLE IF NOT EXISTS fact_snapshots (
                id            TEXT PRIMARY KEY,            -- fs_ 前缀
                account_id    TEXT NOT NULL,
                dig_id        TEXT NOT NULL,
                version       INTEGER NOT NULL DEFAULT 1,   -- 每次提交 +1（界面只展示最新版产物）
                snapshot_json TEXT NOT NULL,                -- 素材 + 确认记录（所有简历生成的唯一事实来源）
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_fsnap ON fact_snapshots(account_id, dig_id, version);

        CREATE TABLE IF NOT EXISTS resume_jobs (
                id          TEXT PRIMARY KEY,               -- rj_ 前缀
                account_id  TEXT NOT NULL REFERENCES accounts(id),
                dig_id      TEXT NOT NULL,
                snapshot_id TEXT NOT NULL DEFAULT '',
                kind        TEXT NOT NULL DEFAULT 'oneplus1', -- oneplus1 | ondemand
                direction   TEXT NOT NULL DEFAULT '',       -- 按需生成的目标方向（oneplus1 为空）
                jd_text     TEXT NOT NULL DEFAULT '',       -- 按需生成可贴 JD
                state       TEXT NOT NULL DEFAULT 'pending', -- pending|running|done|failed
                result_json TEXT NOT NULL DEFAULT '',       -- 1+1 产物（双简历 + 三件套 + 匹配分）
                error       TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL,
                updated_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_rjob ON resume_jobs(account_id, kind, created_at);

        CREATE TABLE IF NOT EXISTS claims (
                id              TEXT PRIMARY KEY,           -- clm_ 前缀
                account_id      TEXT NOT NULL REFERENCES accounts(id),
                dig_id          TEXT NOT NULL,
                text            TEXT NOT NULL,              -- 主张文本（quote 截断）
                dimension       TEXT NOT NULL DEFAULT '',   -- 能力五维归属
                status          TEXT NOT NULL DEFAULT 'untested', -- untested|good|fair|poor
                last_session_id TEXT NOT NULL DEFAULT '',
                last_ts         TEXT NOT NULL DEFAULT '',
                created_at      TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_claims ON claims(account_id, status);

        CREATE TABLE IF NOT EXISTS score_audit (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id  TEXT NOT NULL,
                score_kind  TEXT NOT NULL,                  -- resume | ability | match
                delta       REAL NOT NULL DEFAULT 0,        -- 本次变动分值
                after_value REAL NOT NULL DEFAULT 0,        -- 变动后数值
                trigger     TEXT NOT NULL,                  -- confirm | interview | generate | baseline
                ref_id      TEXT NOT NULL DEFAULT '',       -- 条目 ID / 场次 ID / 任务 ID
                note        TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_saudit ON score_audit(account_id, score_kind, created_at);

        ALTER TABLE interview_turns ADD COLUMN tier TEXT NOT NULL DEFAULT '';           -- good|fair|poor（S22 三档）
        ALTER TABLE interview_turns ADD COLUMN evidence_quote TEXT NOT NULL DEFAULT ''; -- 逐字引用回答关键句
        ALTER TABLE interview_turns ADD COLUMN why_not_next TEXT NOT NULL DEFAULT '';   -- 为什么不是上一档
        ALTER TABLE interview_turns ADD COLUMN claim_id TEXT NOT NULL DEFAULT '';       -- 挂主张（能力分账本）

        CREATE TABLE IF NOT EXISTS iv_ledgers (
                session_id    TEXT PRIMARY KEY,             -- 面试场次
                account_id    TEXT NOT NULL,
                session_score REAL NOT NULL DEFAULT 0,      -- 单场实测分 m
                official_after REAL NOT NULL DEFAULT 0,     -- 该场结算后官方能力分
                tier_good     INTEGER NOT NULL DEFAULT 0,
                tier_fair     INTEGER NOT NULL DEFAULT 0,
                tier_poor     INTEGER NOT NULL DEFAULT 0,
                ledger_json   TEXT NOT NULL DEFAULT '',     -- AbilityLedger 全量（含逐问依据）
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_ivledger ON iv_ledgers(account_id, created_at);
        `,
	// v3.11.0（PRD v1.5 FR-D）：历史交付简历版本库——重投三档判定的数据底座
	// （原文重投=同 hash 沿用历史评分；只增不改=只加不减；其他改动=±2 噪声带取历史值）
	`
        CREATE TABLE IF NOT EXISTS resume_history (
                id          TEXT PRIMARY KEY,             -- ver_ 前缀
                account_id  TEXT NOT NULL REFERENCES accounts(id),
                dig_id      TEXT NOT NULL,                -- 关联 deep_digs.id
                source      TEXT NOT NULL,                -- original | resume_1 | resume_2 | user_import
                parent_id   TEXT NOT NULL DEFAULT '',     -- resume_1/2 → original 行 id
                full_text   TEXT NOT NULL,
                text_hash   TEXT NOT NULL,                -- sha256(归一化文本：去空白+全角转半角) 前 12 位十六进制
                scores      TEXT NOT NULL DEFAULT '',     -- JSON 快照 {resume, ability, m2?}
                score_card  TEXT NOT NULL DEFAULT '',     -- JSON 快照（R12 双评分依据卡）
                created_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_rh_hash ON resume_history(account_id, text_hash);
        CREATE INDEX IF NOT EXISTS idx_rh_account ON resume_history(account_id, created_at);
        `,
	// v3.12.0（PRD v3.12.0-CN FR-A）提示词优化管理台——优化运行记录。
	// 流程：一键优化产草稿（draft）→ 人工编辑 → AI 评估（evaluated）→ 采纳才落盘热更（adopted）/放弃（rejected）。
	// base_snapshot=优化时的原稿全文（L3 视图）；candidate=优化稿全文（含后续人工编辑）——全文对全文，
	// G1 占位符守恒直接可比。全程留痕，永不直接生效（生效唯一路径=adopt 走既有热更通道）。
	`
        CREATE TABLE IF NOT EXISTS prompt_opt_runs (
                id              INTEGER PRIMARY KEY AUTOINCREMENT,
                slot_id         TEXT NOT NULL,             -- S11 / S27 / L1:red_lines / REPAIR ...
                target_language TEXT NOT NULL,             -- zh-CN | en-US
                base_snapshot   TEXT NOT NULL,             -- 优化时的原稿全文（JSON 快照）
                candidate       TEXT NOT NULL,             -- 优化稿（含后续人工编辑）
                operator_notes  TEXT NOT NULL DEFAULT '',  -- 一键优化时填的附加指令
                eval_result     TEXT NOT NULL DEFAULT '',  -- 评估 JSON 原文（可多次评估，留最后一次）
                status          TEXT NOT NULL DEFAULT 'draft', -- draft | evaluated | adopted | rejected
                created_at      INTEGER NOT NULL,
                updated_at      INTEGER NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_popt_slot ON prompt_opt_runs(slot_id, id);
        `,
	// v3.14.0 FR-B B6：resume_history 版本递增列（同 dig+source 重生成 → generation+1 新行；
	// 幂等跳过改为版本演进——版本史不再永远停留第一次出稿）
	`
        ALTER TABLE resume_history ADD COLUMN generation INTEGER NOT NULL DEFAULT 0;
        `,
	// v3.14.0 FR-A A2：备考卡（interview_plans——新表零历史包袱；只聚合既有数据不新增生成链路）
	`
        CREATE TABLE IF NOT EXISTS interview_plans (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL REFERENCES accounts(id),
                company      TEXT NOT NULL,
                jd_text      TEXT NOT NULL,
                interview_at TEXT NOT NULL DEFAULT '',
                status       TEXT NOT NULL DEFAULT 'active',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_iplans_account ON interview_plans(account_id, status, created_at);
        `,
	// v4.0 圆桌评审（§5.1 存储）：roundtable_opinions（结构化意见权威 + 交互列五 status）。
	// 幂等键 = dig_id（重评/重跑整组重建：入库前 DELETE 旧行）。
	`
        CREATE TABLE IF NOT EXISTS roundtable_opinions (
                id               TEXT PRIMARY KEY,
                dig_id           TEXT NOT NULL,
                account_id       TEXT NOT NULL,
                seq              INTEGER NOT NULL,
                role             TEXT NOT NULL,
                type             TEXT NOT NULL,
                dimension        TEXT NOT NULL,
                content          TEXT NOT NULL,
                evidence_quote   TEXT NOT NULL,
                resume_line_ref  TEXT NOT NULL,
                industry_band    TEXT NOT NULL,
                impact           TEXT NOT NULL,
                template_json    TEXT NOT NULL DEFAULT '',
                weight           INTEGER NOT NULL DEFAULT 0,
                status           TEXT NOT NULL DEFAULT 'pending',
                edited_text      TEXT NOT NULL DEFAULT '',
                reason           TEXT NOT NULL DEFAULT '',
                processed_at     TEXT NOT NULL DEFAULT '',
                created_at       TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_rt_opinions ON roundtable_opinions(dig_id, role, seq);
        `,
	// v4.0：roundtable_events（director 时间轴权威落库，回放语义——服务重启不丢直播）。
	// seq 在 dig 内唯一且单调递增（时间轴一次性落库，确定性可重算）。
	`
        CREATE TABLE IF NOT EXISTS roundtable_events (
                id           INTEGER PRIMARY KEY AUTOINCREMENT,
                dig_id       TEXT NOT NULL,
                seq          INTEGER NOT NULL,
                kind         TEXT NOT NULL,
                role         TEXT NOT NULL DEFAULT '',
                opinion_id   TEXT NOT NULL DEFAULT '',
                payload_json TEXT NOT NULL DEFAULT '',
                created_at   TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_rt_events_seq ON roundtable_events(dig_id, seq);
        `,
	// v4.0：analytics_events（§5.10 埋点通道——独立于 trace.go 调试动线；批量上报、限保留）
	`
        CREATE TABLE IF NOT EXISTS analytics_events (
                id           INTEGER PRIMARY KEY AUTOINCREMENT,
                event_name   TEXT NOT NULL,
                dig_id       TEXT NOT NULL DEFAULT '',
                role         TEXT NOT NULL DEFAULT '',
                payload_json TEXT NOT NULL DEFAULT '',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_analytics_evt ON analytics_events(event_name, created_at);
        `,
	// v4.0：roundtable_jobs（润色 S31 / 方向重评 S32 / 解锁重评 job 型任务——异步轮询 4s 模式）
	`
        CREATE TABLE IF NOT EXISTS roundtable_jobs (
                id              TEXT PRIMARY KEY,
                dig_id          TEXT NOT NULL,
                account_id      TEXT NOT NULL,
                kind            TEXT NOT NULL,
                direction_title TEXT NOT NULL DEFAULT '',
                scope_json      TEXT NOT NULL DEFAULT '',
                state           TEXT NOT NULL DEFAULT 'running',
                result_json     TEXT NOT NULL DEFAULT '',
                error           TEXT NOT NULL DEFAULT '',
                created_at      TEXT NOT NULL,
                updated_at      TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_rt_jobs ON roundtable_jobs(account_id, kind, created_at);
        `,
	// v4.0：deep_digs 圆桌内嵌列（§5.5：S30 在 fire1 与 fire2 之间；state 不新增，用列表达窗口）
	`
        ALTER TABLE deep_digs ADD COLUMN roundtable_started_at TEXT NOT NULL DEFAULT '';
        `,
	`
        ALTER TABLE deep_digs ADD COLUMN s30_json TEXT NOT NULL DEFAULT '';
        `,
	// v4.2 F4（D5 grandfather）：意见行解锁标记——首次在任意 pro 窗口内 reveal 即置位，落库不回退。
	`
        ALTER TABLE roundtable_opinions ADD COLUMN revealed_persist INTEGER NOT NULL DEFAULT 0;
        `,
	// v4.2 F1（重评输入快照化）：rereview job 行落库织入文本 + 快照哈希 + 已应用意见清单。
	`
        ALTER TABLE roundtable_jobs ADD COLUMN eval_input_text TEXT NOT NULL DEFAULT '';
        ALTER TABLE roundtable_jobs ADD COLUMN eval_input_snapshot_hash TEXT NOT NULL DEFAULT '';
        ALTER TABLE roundtable_jobs ADD COLUMN applied_op_ids TEXT NOT NULL DEFAULT '';
        `,
	// v4.2 D13（投递预演）：screenings 表（闸门键 = used_text_hash 实际对照对象；7 天 (used_text_hash, jd_norm_hash) 复用）。
	// full_visible = 生成时即全量可见（pro 生成或同对象首免）——「已生成的报告永久全量可见」的 grandfather 落点。
	`
        CREATE TABLE IF NOT EXISTS screenings (
                id             TEXT PRIMARY KEY,   -- screening_id（scr_ 前缀）
                account_id     TEXT NOT NULL,
                dig_id         TEXT NOT NULL DEFAULT '',  -- 来源 dig（可空）
                history_id     TEXT NOT NULL DEFAULT '',  -- 来源 resume_history 版本 id（ver_ 前缀；可空）
                used_text_hash TEXT NOT NULL,      -- 闸门/复用键（实际送去对照的织入修订稿哈希）
                jd_norm_hash   TEXT NOT NULL,      -- 复用键（JD 归一化哈希）
                jd_digest      TEXT NOT NULL,      -- 列表展示用 JD 摘要
                status         TEXT NOT NULL,      -- screening | reported | failed
                score          INTEGER NOT NULL DEFAULT -1, -- 吻合度（冗余列，供列表查询；-1=未完成）
                full_visible   INTEGER NOT NULL DEFAULT 0, -- 生成时即全量（grandfather：不随权益到期回收）
                result_json    TEXT NOT NULL DEFAULT '',
                error          TEXT NOT NULL DEFAULT '',
                used_text      TEXT NOT NULL DEFAULT '', -- 实际对照文本（R8 对账基准 + 审计）
                created_at     TEXT NOT NULL,
                updated_at     TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_screenings_acc ON screenings(account_id, created_at);
        CREATE INDEX IF NOT EXISTS idx_screenings_gate ON screenings(account_id, used_text_hash);
        CREATE INDEX IF NOT EXISTS idx_screenings_reuse ON screenings(used_text_hash, jd_norm_hash, created_at);
        `,
	// v4.5 D1-1（迁移 #24）：随记 work_events（MASTER-42 04 §2.1 逐字）+ 既有表增列（04 §3）。
	// 只增不改：新表 CREATE IF NOT EXISTS；既有表只 ALTER ADD COLUMN；claims 旧行不动（M1 合并口径）。
	`
        CREATE TABLE IF NOT EXISTS work_events (
                id              TEXT PRIMARY KEY,     -- we_ 前缀
                account_id      TEXT NOT NULL,
                occurred_at     TEXT NOT NULL,        -- 用户可改（ISO8601）
                captured_at     TEXT NOT NULL,        -- 落库时间
                transcript_text TEXT NOT NULL,        -- 用户可编辑（唯一用户写口）
                organized_json  TEXT NOT NULL DEFAULT '',   -- S34 整理结果异步回填（服务端写）
                tags            TEXT NOT NULL DEFAULT '[]', -- JSON 数组，对齐 qbank role_family 词表
                evidence_ptr    TEXT NOT NULL DEFAULT '',   -- 附件指针 v4.5.x 预留
                sensitive_level TEXT NOT NULL DEFAULT 'normal', -- normal|high
                dedup_hash      TEXT NOT NULL,        -- 归一化文本 SHA-256 前 16 位
                status          TEXT NOT NULL DEFAULT 'active', -- active|deleted（软删）
                origin          TEXT NOT NULL DEFAULT 'capture', -- capture | interview_harvest
                origin_ref      TEXT NOT NULL DEFAULT '', -- interview_harvest 时 = session_id
                created_at      TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_work_events_dedup ON work_events(account_id, dedup_hash);
        CREATE INDEX IF NOT EXISTS idx_work_events_account ON work_events(account_id, status, occurred_at DESC);
        ALTER TABLE interview_sessions ADD COLUMN direction_id      TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN resume_history_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE resume_history     ADD COLUMN direction_id      TEXT NOT NULL DEFAULT '';
        ALTER TABLE resume_history     ADD COLUMN fact_snapshot_id  TEXT NOT NULL DEFAULT '';
        ALTER TABLE roundtable_opinions ADD COLUMN history_id       TEXT NOT NULL DEFAULT '';
        -- 注：04 §3 的「ALTER TABLE claims ADD COLUMN account_id」经实测为文档误判——
        -- claims 表 v3.x 原生即账号级（account_id TEXT NOT NULL REFERENCES accounts(id) 原生列，
        -- store.go:536），无需增列；「新行 account_id 必填」原生已满足。工程偏差已登记 worklog。
        `,
	// v4.5 D1-1（迁移 #25）：career_facts 母简历骨架 + directions 方向实体（04 §2.2/§2.3 逐字）。
	// 存量迁移（interact_segments → career_facts）在 Go 侧 migrateLegacyFacts() 完成
	//（SQLite 无内置 sha256；dedup_hash 与防御过滤需程序逻辑——工程偏差已登记 worklog）。
	`
        CREATE TABLE IF NOT EXISTS career_facts (
                id          TEXT PRIMARY KEY,
                account_id  TEXT NOT NULL,
                kind        TEXT NOT NULL,      -- experience|achievement|skill|project|education|certificate|preference
                content_json TEXT NOT NULL,
                source      TEXT NOT NULL,      -- dig|interview|edit|screening|user|capture
                source_ref  TEXT NOT NULL DEFAULT '',  -- 来源对象 id（幂等键组成部分）
                confidence  REAL NOT NULL,      -- 0-100（dig=70；capture=60；面试检验上调；手改=90）
                status      TEXT NOT NULL DEFAULT 'active', -- active|superseded|deleted（软删，保审计链）
                dedup_hash  TEXT NOT NULL,
                created_at  TEXT NOT NULL,
                updated_at  TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_career_facts_dedup ON career_facts(account_id, dedup_hash);
        CREATE TABLE IF NOT EXISTS directions (
                id               TEXT PRIMARY KEY,  -- dir_ 前缀
                account_id       TEXT NOT NULL,
                title            TEXT NOT NULL,
                role_family      TEXT NOT NULL,     -- 对齐 qbank role_family 词汇
                origin           TEXT NOT NULL,     -- dig_card|user|radar
                origin_ref       TEXT NOT NULL DEFAULT '', -- direction_card id（dig_card 时）
                latest_history_id TEXT NOT NULL DEFAULT '',
                status           TEXT NOT NULL DEFAULT 'active', -- active|archived（软删/归档）
                created_at       TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_directions_account ON directions(account_id, status);
        `,
	// v4.5 D7（迁移 #26）：writeback_events 异步回写队列（04 §2.4 逐字）。
	// 消费器与 roundtable job 引擎同构（INSERT pending → 4s 轮询 → 单事务 handler → done；
	// 失败 retries+1，max_retries 后置 failed 终态 + 退避）。
	`
        CREATE TABLE IF NOT EXISTS writeback_events (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL,
                source_ref   TEXT NOT NULL,    -- 幂等键：来源对象唯一标识（如 we_xxx / sid / digID:segId）
                kind         TEXT NOT NULL,    -- dig_confirm|interview_verify|capture_organize
                payload_json TEXT NOT NULL,
                status       TEXT NOT NULL DEFAULT 'pending', -- pending|done|failed
                retries      INTEGER NOT NULL DEFAULT 0,
                applied_at   TEXT NOT NULL DEFAULT '',
                created_at   TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_writeback_source ON writeback_events(account_id, kind, source_ref);
        `,
	// v4.5（迁移 #27）：fact_links（M1 档位只建表不填充）+ sprints（L2 冲刺实体）（04 §2.5/§2.6 逐字）。
	`
        CREATE TABLE IF NOT EXISTS fact_links (
                history_id TEXT NOT NULL,
                fact_id    TEXT NOT NULL,
                usage      TEXT NOT NULL,  -- used|rewritten|omitted（diff.go 三级归类自动填充）
                created_at TEXT NOT NULL,
                PRIMARY KEY (history_id, fact_id)
        );
        CREATE TABLE IF NOT EXISTS sprints (
                id           TEXT PRIMARY KEY,  -- spr_ 前缀
                account_id   TEXT NOT NULL,
                direction_id TEXT NOT NULL DEFAULT '', -- 冲刺目标方向（可后绑）
                started_at   TEXT NOT NULL,
                ends_at      TEXT NOT NULL,     -- started_at + 7 天
                status       TEXT NOT NULL DEFAULT 'active', -- active|archived（申报 offer 后归档）
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_sprints_account ON sprints(account_id, status);
        `,
	// v4.5（迁移 #28，QA-A16/B11/D11 修复）：sprints.archived_at（offer 申报归档时点——timeline 里程碑即时呈现）
	// + radar_hints（雷达状态存储位——04 §4.2「account 级：开关位 + 每 role_family 上次提示时间戳」；06 §4.6 可永久关闭）。只增不改。
	`
        ALTER TABLE sprints ADD COLUMN archived_at TEXT NOT NULL DEFAULT '';

        CREATE TABLE IF NOT EXISTS radar_hints (
                account_id   TEXT PRIMARY KEY,
                off          INTEGER NOT NULL DEFAULT 0,   -- 用户永久关闭雷达（06 §4.6；v4.5.x 出卡消费）
                hints_json   TEXT NOT NULL DEFAULT '{}',   -- 每 role_family 上次提示时间戳（04 §4.2）
                updated_at   TEXT NOT NULL DEFAULT ''
        );
        `,
	// v5.0.0（迁移 #29，MASTER-50 04 §2/§3）：星型模型底座。只加不改——
	// 新建 review_reports（评审报告段一/段二）/ integration_runs（随记整合任务）/ user_actions（首页动态流）；
	// interview_reports 沿用 v3 既有表（同名重建违反只加不改）→ ALTER 增列承载 v5 终评结构；
	// interview_sessions / entitlements / resume_history 按 04 §3 增列清单扩展。
	// 幂等：schema_migrations 版本机制（04 §7 的 kv.migration_v5_done 标记键同义——版本表即标记）。
	`
        ALTER TABLE interview_sessions ADD COLUMN resume_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN resume_version_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN position TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN company TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN timbre TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN talk_speed TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN pressure TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN duration_secs INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE interview_sessions ADD COLUMN transcript_ref TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN status TEXT NOT NULL DEFAULT '';  -- v5 生命周期 running|done|abandoned（state 列语义不动）
        ALTER TABLE interview_sessions ADD COLUMN per_dim_json TEXT NOT NULL DEFAULT '';
        ALTER TABLE entitlements ADD COLUMN free_interview_3min_used INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE entitlements ADD COLUMN free_interview_full_used INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE resume_history ADD COLUMN origin TEXT NOT NULL DEFAULT '';       -- firstdig|review_edit|integration（''=v5 前存量=legacy）
        ALTER TABLE resume_history ADD COLUMN origin_meta TEXT NOT NULL DEFAULT '';  -- JSON：{"adopted":x,"total":n} / {"notes":n}
        ALTER TABLE interview_reports ADD COLUMN interview_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_reports ADD COLUMN total_score REAL NOT NULL DEFAULT 0;
        ALTER TABLE interview_reports ADD COLUMN summary TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_reports ADD COLUMN rounds_json TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_reports ADD COLUMN diagnosis_json TEXT NOT NULL DEFAULT '';

        CREATE TABLE IF NOT EXISTS review_reports (
          id TEXT PRIMARY KEY,
          account_id TEXT NOT NULL,
          resume_version_id TEXT NOT NULL DEFAULT '',  -- 关联版本；首挖进行中为空，落版后回填
          fingerprint TEXT NOT NULL DEFAULT '',        -- 三组 token 的规范化指纹（skills/achievements/experience）
          stage1_json TEXT NOT NULL DEFAULT '',        -- 段一：优劣势角色归属 + 八维分角色评分 + 加权总分 + 四方向匹配（内含 dig_id 锚）
          stage2_json TEXT NOT NULL DEFAULT '',        -- 段二：意见卡数组（一段一卡/建议者多选/严重度/指标来源/关键词chip/预期增益）
          stage2_status TEXT NOT NULL DEFAULT 'pending', -- pending|streaming|ready|failed
          score_snapshot REAL NOT NULL DEFAULT 0,      -- 版本分快照（落版时写；版本分=快照、禁读实时分）
          created_at TEXT DEFAULT (datetime('now'))
        );
        CREATE INDEX IF NOT EXISTS idx_review_account ON review_reports(account_id, created_at);

        CREATE TABLE IF NOT EXISTS integration_runs (
          id TEXT PRIMARY KEY,
          account_id TEXT NOT NULL,
          resume_version_id TEXT NOT NULL,   -- 整合目标版本
          note_ids TEXT NOT NULL DEFAULT '', -- JSON 数组（随手记域只读引用，不复制数据）
          jd_text TEXT NOT NULL DEFAULT '',
          position TEXT NOT NULL DEFAULT '',
          cards_json TEXT NOT NULL DEFAULT '', -- 产出意见卡（建议者=来自随记）
          model_tier TEXT NOT NULL DEFAULT '', -- full(首次)|flash(后续)
          status TEXT NOT NULL DEFAULT 'pending',
          created_at TEXT DEFAULT (datetime('now'))
        );
        CREATE INDEX IF NOT EXISTS idx_integration_account ON integration_runs(account_id, created_at);

        CREATE TABLE IF NOT EXISTS user_actions (
          id TEXT PRIMARY KEY,
          account_id TEXT NOT NULL,
          kind TEXT NOT NULL,        -- interview|capture|review
          summary TEXT NOT NULL,     -- 用户面文案（零泄漏口径：面试/随手记/评审三类）
          occurred_at TEXT DEFAULT (datetime('now'))
        );
        CREATE INDEX IF NOT EXISTS idx_actions_account ON user_actions(account_id, occurred_at);
        `,
	// v5.0.0（迁移 #30，MASTER-50 04 §3 增补 2026-11-08）：简历模板系统（FR-9/W8）——
	// 每版本模板与属性 override；值域权威 = 资源包 tokens.json（代码禁硬编码色值/字号）。
	`
        ALTER TABLE resume_history ADD COLUMN template_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE resume_history ADD COLUMN template_attrs TEXT NOT NULL DEFAULT '';  -- JSON {theme,pair,density}；空=沿用户上次选择
        `,
	// v5.0.4（迁移 #31）：简历版本必须携带方向岗位快照（用户口径：一份简历 = 一个方向职位）。
	// position 是创建时的快照（方向改名不影响历史简历）；direction_id 保留关联键。
	// 面试创建时以该 position 自动填充目标岗位，禁止用户手填（避免填错/漂移）。
	`
        ALTER TABLE resume_history ADD COLUMN position TEXT NOT NULL DEFAULT '';
        `,
	// v5.1（迁移 #32）：方向探索 / 弹药库 / 画像缓存 / 盘点 / 教练卡。
	// 只增表增列；capture/notes 域 schema 零侵入（教练卡独立表）。
	`
        CREATE TABLE IF NOT EXISTS discovery_sessions (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                stage TEXT NOT NULL DEFAULT 'asking',
                resume_text TEXT NOT NULL DEFAULT '',
                direction_hint TEXT NOT NULL DEFAULT '',
                questions_json TEXT NOT NULL DEFAULT '',
                answers_json TEXT NOT NULL DEFAULT '',
                directions_json TEXT NOT NULL DEFAULT '',
                profile_json TEXT NOT NULL DEFAULT '',
                manifest_json TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_discovery_account ON discovery_sessions(account_id, created_at);
        CREATE TABLE IF NOT EXISTS material_items (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                channel TEXT NOT NULL,              -- resume | answer | ammo
                ref_id TEXT NOT NULL DEFAULT '',
                content_extract TEXT NOT NULL DEFAULT '',
                direction_tags TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_material_account ON material_items(account_id, created_at);
        CREATE INDEX IF NOT EXISTS idx_material_channel ON material_items(account_id, channel);
        CREATE TABLE IF NOT EXISTS role_profiles (
                direction TEXT NOT NULL,
                tier TEXT NOT NULL,
                profile_json TEXT NOT NULL DEFAULT '',
                updated_at TEXT NOT NULL,
                PRIMARY KEY (direction, tier)
        );
        CREATE TABLE IF NOT EXISTS mining_runs (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                window_from TEXT NOT NULL DEFAULT '',
                new_chars INTEGER NOT NULL DEFAULT 0,
                new_notes INTEGER NOT NULL DEFAULT 0,
                relevant_hits INTEGER NOT NULL DEFAULT 0,
                cards_json TEXT NOT NULL DEFAULT '',
                signals_json TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL DEFAULT 'done',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_mining_account ON mining_runs(account_id, created_at);
        CREATE TABLE IF NOT EXISTS notes_coach_cards (
                note_id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                attention TEXT NOT NULL DEFAULT '',
                approach TEXT NOT NULL DEFAULT '',
                evidence_json TEXT NOT NULL DEFAULT '[]',
                done_flags TEXT NOT NULL DEFAULT '{}',
                created_at TEXT NOT NULL
        );
        ALTER TABLE deep_digs ADD COLUMN manifest_json TEXT NOT NULL DEFAULT '';
        `,
	// v5.2（迁移 #33）：方向匹配选定主方向持久化（P50-19/22）。
	`
        ALTER TABLE discovery_sessions ADD COLUMN chosen_direction TEXT NOT NULL DEFAULT '';
        `,
	// v5.2（迁移 #34）：面试场次制单席位。
	`
        ALTER TABLE interview_sessions ADD COLUMN seat TEXT NOT NULL DEFAULT '';
        `,
	// v5.3（迁移 #35）：教育详情编辑持久化（GPA/相关课程/荣誉）。
	`
        ALTER TABLE resume_history ADD COLUMN education_details_json TEXT NOT NULL DEFAULT '';
        `,
	// v6.0 Sprint 0（迁移 #36）：学生版 + 租户模型（schools/cohorts/student_profiles/
	// school_memberships/alumni_paths/activity_opportunities/student_outcomes/consent_records）。
	// 纪律：只加不改；学生明细永远绑定 account_id，学校只见聚合（03 §2、09 §5）。
	`
        CREATE TABLE IF NOT EXISTS schools (
                id            TEXT PRIMARY KEY,
                name          TEXT NOT NULL,
                domain        TEXT NOT NULL DEFAULT '',
                logo_url      TEXT NOT NULL DEFAULT '',
                settings_json TEXT NOT NULL DEFAULT '{}',
                created_at    TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS cohorts (
                id               TEXT PRIMARY KEY,
                school_id        TEXT NOT NULL,
                name             TEXT NOT NULL,
                term             TEXT NOT NULL DEFAULT '',
                graduation_year  INTEGER NOT NULL DEFAULT 0,
                created_at       TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_cohorts_school ON cohorts(school_id, graduation_year);
        CREATE TABLE IF NOT EXISTS student_profiles (
                account_id       TEXT PRIMARY KEY,
                school_id        TEXT NOT NULL DEFAULT '',
                cohort_id        TEXT NOT NULL DEFAULT '',
                major            TEXT NOT NULL DEFAULT '',
                degree           TEXT NOT NULL DEFAULT '',
                grad_term        TEXT NOT NULL DEFAULT '',
                grad_year        INTEGER NOT NULL DEFAULT 0,
                is_international INTEGER NOT NULL DEFAULT 0,
                target_direction TEXT NOT NULL DEFAULT '',
                visibility       TEXT NOT NULL DEFAULT 'private',
                account_mode     TEXT NOT NULL DEFAULT 'student',
                consent_version  TEXT NOT NULL DEFAULT '',
                onboarded_at     TEXT NOT NULL DEFAULT '',
                created_at       TEXT NOT NULL,
                updated_at       TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_student_profiles_school ON student_profiles(school_id, grad_year);
        CREATE TABLE IF NOT EXISTS school_memberships (
                id         TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                school_id  TEXT NOT NULL,
                cohort_id  TEXT NOT NULL DEFAULT '',
                role       TEXT NOT NULL DEFAULT 'student',
                status     TEXT NOT NULL DEFAULT 'active',
                created_at TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_membership_account_school ON school_memberships(account_id, school_id);
        CREATE INDEX IF NOT EXISTS idx_membership_school ON school_memberships(school_id, status);
        CREATE TABLE IF NOT EXISTS school_admins (
                id            TEXT PRIMARY KEY,
                school_id     TEXT NOT NULL,
                email         TEXT NOT NULL,
                display_name  TEXT NOT NULL DEFAULT '',
                token_hash    TEXT NOT NULL UNIQUE,
                role          TEXT NOT NULL DEFAULT 'admin',
                created_at    TEXT NOT NULL,
                last_login_at TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_school_admins_school ON school_admins(school_id);
        CREATE TABLE IF NOT EXISTS alumni_paths (
                id                     TEXT PRIMARY KEY,
                school_id              TEXT NOT NULL DEFAULT '',
                major                  TEXT NOT NULL,
                direction              TEXT NOT NULL,
                title                  TEXT NOT NULL,
                sample_size            INTEGER NOT NULL DEFAULT 0,
                year_from              INTEGER NOT NULL DEFAULT 0,
                year_to                INTEGER NOT NULL DEFAULT 0,
                source                 TEXT NOT NULL DEFAULT 'major_preset',
                confidence             TEXT NOT NULL DEFAULT 'low',
                milestones_json        TEXT NOT NULL DEFAULT '[]',
                courses_json           TEXT NOT NULL DEFAULT '[]',
                activities_json        TEXT NOT NULL DEFAULT '[]',
                employers_json         TEXT NOT NULL DEFAULT '[]',
                updated_at             TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_alumni_paths_school ON alumni_paths(school_id, major, direction);
        CREATE TABLE IF NOT EXISTS activity_opportunities (
                id                     TEXT PRIMARY KEY,
                school_id              TEXT NOT NULL DEFAULT '',
                title                  TEXT NOT NULL,
                type                   TEXT NOT NULL DEFAULT '',
                deadline               TEXT NOT NULL DEFAULT '',
                tags_json              TEXT NOT NULL DEFAULT '[]',
                evidence_template_json TEXT NOT NULL DEFAULT '[]',
                source                 TEXT NOT NULL DEFAULT '',
                status                 TEXT NOT NULL DEFAULT 'draft',
                created_at             TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_activity_school ON activity_opportunities(school_id, status, deadline);
        CREATE TABLE IF NOT EXISTS student_outcomes (
                id            TEXT PRIMARY KEY,
                account_id    TEXT NOT NULL,
                term          TEXT NOT NULL DEFAULT '',
                type          TEXT NOT NULL DEFAULT '',
                employer      TEXT NOT NULL DEFAULT '',
                role          TEXT NOT NULL DEFAULT '',
                self_reported INTEGER NOT NULL DEFAULT 1,
                verified      INTEGER NOT NULL DEFAULT 0,
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_student_outcomes_account ON student_outcomes(account_id, created_at);
        CREATE TABLE IF NOT EXISTS consent_records (
                id         TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                school_id  TEXT NOT NULL DEFAULT '',
                scope      TEXT NOT NULL,
                granted    INTEGER NOT NULL DEFAULT 0,
                version    TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_consent_account ON consent_records(account_id, scope);
        CREATE TABLE IF NOT EXISTS student_events (
                id          TEXT PRIMARY KEY,
                account_id  TEXT NOT NULL,
                school_id   TEXT NOT NULL DEFAULT '',
                name        TEXT NOT NULL,
                props_json  TEXT NOT NULL DEFAULT '{}',
                occurred_at TEXT NOT NULL
        );
        ALTER TABLE work_events ADD COLUMN student_tags_json TEXT NOT NULL DEFAULT '';
        ALTER TABLE work_events ADD COLUMN evidence_json     TEXT NOT NULL DEFAULT '';
        ALTER TABLE work_events ADD COLUMN visibility        TEXT NOT NULL DEFAULT 'private';
        ALTER TABLE resume_history ADD COLUMN student_activities_json TEXT NOT NULL DEFAULT '';
        `,
	// v6.0 Sprint 0（迁移 #37）：Growth OS 数据层（CRM/内容/渠道/排期/收件箱/人工待办/自动化/归因）。
	// 纪律：合法来源才入 CRM；营销频次上限与退订在规则层强制（11 §2/§7）。
	`
        CREATE TABLE IF NOT EXISTS contacts (
                id               TEXT PRIMARY KEY,
                email            TEXT NOT NULL UNIQUE,
                name             TEXT NOT NULL DEFAULT '',
                campus           TEXT NOT NULL DEFAULT '',
                major            TEXT NOT NULL DEFAULT '',
                grad_year        INTEGER NOT NULL DEFAULT 0,
                org              TEXT NOT NULL DEFAULT '',
                role             TEXT NOT NULL DEFAULT '',
                consent_version  TEXT NOT NULL DEFAULT '',
                consent_scope    TEXT NOT NULL DEFAULT '',
                source           TEXT NOT NULL DEFAULT '',
                campaign_id      TEXT NOT NULL DEFAULT '',
                utm_source       TEXT NOT NULL DEFAULT '',
                utm_medium       TEXT NOT NULL DEFAULT '',
                utm_campaign     TEXT NOT NULL DEFAULT '',
                utm_content      TEXT NOT NULL DEFAULT '',
                segment          TEXT NOT NULL DEFAULT '',
                suppression      INTEGER NOT NULL DEFAULT 0,
                unsubscribed_at  TEXT NOT NULL DEFAULT '',
                created_at       TEXT NOT NULL,
                updated_at       TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_contacts_segment ON contacts(segment, suppression);
        CREATE TABLE IF NOT EXISTS campaigns (
                id               TEXT PRIMARY KEY,
                name             TEXT NOT NULL,
                goal             TEXT NOT NULL DEFAULT '',
                audience         TEXT NOT NULL DEFAULT '',
                status           TEXT NOT NULL DEFAULT 'draft',
                channel_mix_json TEXT NOT NULL DEFAULT '[]',
                start_at         TEXT NOT NULL DEFAULT '',
                end_at           TEXT NOT NULL DEFAULT '',
                created_at       TEXT NOT NULL,
                updated_at       TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS content_variants (
                id               TEXT PRIMARY KEY,
                campaign_id      TEXT NOT NULL DEFAULT '',
                platform         TEXT NOT NULL DEFAULT 'x',
                title            TEXT NOT NULL DEFAULT '',
                body             TEXT NOT NULL DEFAULT '',
                model_name       TEXT NOT NULL DEFAULT '',
                temperature      REAL NOT NULL DEFAULT 0,
                prompt_version   TEXT NOT NULL DEFAULT '',
                risk_flags_json  TEXT NOT NULL DEFAULT '[]',
                utm_json         TEXT NOT NULL DEFAULT '{}',
                status           TEXT NOT NULL DEFAULT 'draft',
                variant_label    TEXT NOT NULL DEFAULT 'A',
                experiment_id    TEXT NOT NULL DEFAULT '',
                created_by       TEXT NOT NULL DEFAULT '',
                approved_by      TEXT NOT NULL DEFAULT '',
                approved_at      TEXT NOT NULL DEFAULT '',
                created_at       TEXT NOT NULL,
                updated_at       TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_content_campaign ON content_variants(campaign_id, status);
        CREATE TABLE IF NOT EXISTS social_accounts (
                id         TEXT PRIMARY KEY,
                platform   TEXT NOT NULL,
                handle     TEXT NOT NULL DEFAULT '',
                mode       TEXT NOT NULL DEFAULT 'assisted',
                status     TEXT NOT NULL DEFAULT 'active',
                created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS scheduled_posts (
                id              TEXT PRIMARY KEY,
                content_id      TEXT NOT NULL,
                platform        TEXT NOT NULL DEFAULT '',
                account_id      TEXT NOT NULL DEFAULT '',
                scheduled_at    TEXT NOT NULL DEFAULT '',
                status          TEXT NOT NULL DEFAULT 'scheduled',
                attempts        INTEGER NOT NULL DEFAULT 0,
                live_url        TEXT NOT NULL DEFAULT '',
                last_error      TEXT NOT NULL DEFAULT '',
                created_at      TEXT NOT NULL,
                updated_at      TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_sched_due ON scheduled_posts(status, scheduled_at);
        CREATE TABLE IF NOT EXISTS post_attempts (
                id           TEXT PRIMARY KEY,
                post_id      TEXT NOT NULL,
                attempted_at TEXT NOT NULL,
                result       TEXT NOT NULL DEFAULT '',
                detail       TEXT NOT NULL DEFAULT '',
                live_url     TEXT NOT NULL DEFAULT ''
        );
        CREATE TABLE IF NOT EXISTS inbox_threads (
                id              TEXT PRIMARY KEY,
                channel         TEXT NOT NULL DEFAULT 'email',
                from_email      TEXT NOT NULL DEFAULT '',
                subject         TEXT NOT NULL DEFAULT '',
                intent          TEXT NOT NULL DEFAULT 'support',
                status          TEXT NOT NULL DEFAULT 'open',
                priority        TEXT NOT NULL DEFAULT 'normal',
                sla_due_at      TEXT NOT NULL DEFAULT '',
                last_message_at TEXT NOT NULL DEFAULT '',
                created_at      TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_inbox_status ON inbox_threads(status, priority, sla_due_at);
        CREATE TABLE IF NOT EXISTS inbox_messages (
                id         TEXT PRIMARY KEY,
                thread_id  TEXT NOT NULL,
                direction  TEXT NOT NULL DEFAULT 'in',
                body       TEXT NOT NULL DEFAULT '',
                draft      TEXT NOT NULL DEFAULT '',
                sent_by    TEXT NOT NULL DEFAULT '',
                auto       INTEGER NOT NULL DEFAULT 0,
                created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS automation_rules (
                id              TEXT PRIMARY KEY,
                name            TEXT NOT NULL,
                trigger_key     TEXT NOT NULL,
                conditions_json TEXT NOT NULL DEFAULT '{}',
                actions_json    TEXT NOT NULL DEFAULT '[]',
                freq_cap_week   INTEGER NOT NULL DEFAULT 2,
                enabled         INTEGER NOT NULL DEFAULT 0,
                created_at      TEXT NOT NULL,
                updated_at      TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS ops_tasks (
                id             TEXT PRIMARY KEY,
                kind           TEXT NOT NULL,
                title          TEXT NOT NULL,
                why            TEXT NOT NULL DEFAULT '',
                campaign_id    TEXT NOT NULL DEFAULT '',
                platform       TEXT NOT NULL DEFAULT '',
                payload_json   TEXT NOT NULL DEFAULT '{}',
                checklist_json TEXT NOT NULL DEFAULT '[]',
                due_at         TEXT NOT NULL DEFAULT '',
                priority       TEXT NOT NULL DEFAULT 'normal',
                status         TEXT NOT NULL DEFAULT 'backlog',
                assignee       TEXT NOT NULL DEFAULT '',
                live_url       TEXT NOT NULL DEFAULT '',
                skip_reason    TEXT NOT NULL DEFAULT '',
                created_at     TEXT NOT NULL,
                updated_at     TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_ops_tasks_status ON ops_tasks(status, due_at, priority);
        CREATE TABLE IF NOT EXISTS ops_task_events (
                id         TEXT PRIMARY KEY,
                task_id    TEXT NOT NULL,
                actor      TEXT NOT NULL DEFAULT '',
                action     TEXT NOT NULL,
                note       TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_task_events ON ops_task_events(task_id, created_at);
        CREATE TABLE IF NOT EXISTS growth_attribution (
                id            TEXT PRIMARY KEY,
                subject_id    TEXT NOT NULL,
                subject_kind  TEXT NOT NULL DEFAULT 'contact',
                channel       TEXT NOT NULL DEFAULT '',
                campaign      TEXT NOT NULL DEFAULT '',
                utm_source    TEXT NOT NULL DEFAULT '',
                utm_medium    TEXT NOT NULL DEFAULT '',
                utm_content   TEXT NOT NULL DEFAULT '',
                referral_code TEXT NOT NULL DEFAULT '',
                event         TEXT NOT NULL DEFAULT 'visit',
                created_at    TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_attr_subject ON growth_attribution(subject_id, event);
        `,
	// v6.0 Sprint 0（迁移 #38）：Admin Console 2.0 配置中心（参数注册/影响说明/发布单/指标字典）。
	// 纪律：价格/额度/权益/开关一律进参数表；发布必须走 draft→simulate→approve→canary→publish（12 §2/§3）。
	`
        CREATE TABLE IF NOT EXISTS config_parameters (
                key              TEXT PRIMARY KEY,
                section          TEXT NOT NULL DEFAULT 'general',
                label            TEXT NOT NULL DEFAULT '',
                value_type       TEXT NOT NULL DEFAULT 'int',
                value_json       TEXT NOT NULL,
                default_json     TEXT NOT NULL,
                min_value        REAL NOT NULL DEFAULT 0,
                max_value        REAL NOT NULL DEFAULT 0,
                unit             TEXT NOT NULL DEFAULT '',
                scope            TEXT NOT NULL DEFAULT 'global',
                impact           TEXT NOT NULL DEFAULT '',
                cost_formula     TEXT NOT NULL DEFAULT '',
                revenue_formula  TEXT NOT NULL DEFAULT '',
                risk             TEXT NOT NULL DEFAULT 'low',
                owner            TEXT NOT NULL DEFAULT 'ops',
                approval_level   TEXT NOT NULL DEFAULT 'single',
                rollback_note    TEXT NOT NULL DEFAULT '',
                editable         INTEGER NOT NULL DEFAULT 1,
                updated_at       TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS config_releases (
                id              TEXT PRIMARY KEY,
                status          TEXT NOT NULL DEFAULT 'draft',
                note            TEXT NOT NULL DEFAULT '',
                diff_json       TEXT NOT NULL DEFAULT '{}',
                simulation_json TEXT NOT NULL DEFAULT '{}',
                approvals_json  TEXT NOT NULL DEFAULT '[]',
                canary_pct      INTEGER NOT NULL DEFAULT 0,
                created_by      TEXT NOT NULL DEFAULT '',
                published_at    TEXT NOT NULL DEFAULT '',
                rolled_back_at  TEXT NOT NULL DEFAULT '',
                created_at      TEXT NOT NULL,
                updated_at      TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS config_release_items (
                id         TEXT PRIMARY KEY,
                release_id TEXT NOT NULL,
                key        TEXT NOT NULL,
                old_json   TEXT NOT NULL DEFAULT '',
                new_json   TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_release_items ON config_release_items(release_id);
        CREATE TABLE IF NOT EXISTS config_audit (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                actor       TEXT NOT NULL DEFAULT '',
                action      TEXT NOT NULL,
                target      TEXT NOT NULL DEFAULT '',
                before_json TEXT NOT NULL DEFAULT '',
                after_json  TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS metric_dictionary (
                key         TEXT PRIMARY KEY,
                scope       TEXT NOT NULL DEFAULT 'student',
                label       TEXT NOT NULL DEFAULT '',
                definition  TEXT NOT NULL DEFAULT '',
                formula     TEXT NOT NULL DEFAULT '',
                source      TEXT NOT NULL DEFAULT '',
                refresh     TEXT NOT NULL DEFAULT 'realtime',
                sample_rule TEXT NOT NULL DEFAULT '',
                updated_at  TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS event_dictionary (
                name       TEXT PRIMARY KEY,
                scope      TEXT NOT NULL DEFAULT 'student',
                label      TEXT NOT NULL DEFAULT '',
                props_json TEXT NOT NULL DEFAULT '[]',
                trigger    TEXT NOT NULL DEFAULT '',
                updated_at TEXT NOT NULL
        );
        `,
	// v6.0 Sprint 0（迁移 #39）：LLM profiles / 路由 / 成本归因（12 §5）。
	`
        CREATE TABLE IF NOT EXISTS llm_profiles (
                id                 TEXT PRIMARY KEY,
                name               TEXT NOT NULL,
                provider           TEXT NOT NULL DEFAULT '',
                base_url           TEXT NOT NULL DEFAULT '',
                api_key_env        TEXT NOT NULL DEFAULT '',
                api_key_mask       TEXT NOT NULL DEFAULT '',
                model              TEXT NOT NULL DEFAULT '',
                temperature        REAL NOT NULL DEFAULT 0.3,
                max_tokens         INTEGER NOT NULL DEFAULT 4096,
                timeout_seconds    INTEGER NOT NULL DEFAULT 120,
                fallback_json      TEXT NOT NULL DEFAULT '[]',
                cost_cap_usd       REAL NOT NULL DEFAULT 0,
                daily_budget_usd   REAL NOT NULL DEFAULT 0,
                allowed_tasks_json TEXT NOT NULL DEFAULT '[]',
                json_schema        TEXT NOT NULL DEFAULT '',
                external_retrieval INTEGER NOT NULL DEFAULT 0,
                status             TEXT NOT NULL DEFAULT 'active',
                created_at         TEXT NOT NULL,
                updated_at         TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS llm_routes (
                id         TEXT PRIMARY KEY,
                task_type  TEXT NOT NULL,
                audience   TEXT NOT NULL DEFAULT 'all',
                platform   TEXT NOT NULL DEFAULT 'all',
                language   TEXT NOT NULL DEFAULT 'all',
                campaign   TEXT NOT NULL DEFAULT '',
                profile_id TEXT NOT NULL,
                weight     INTEGER NOT NULL DEFAULT 100,
                priority   INTEGER NOT NULL DEFAULT 0,
                enabled    INTEGER NOT NULL DEFAULT 1,
                updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_llm_routes_task ON llm_routes(task_type, audience, enabled);
        ALTER TABLE llm_calls ADD COLUMN feature       TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN campaign_id   TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN route_id      TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN cost_usd_real REAL NOT NULL DEFAULT 0;
        `,
	// v6.0 Sprint 0（迁移 #40）：A/B 实验（对象/变体/持久分配/holdout）。
	`
        CREATE TABLE IF NOT EXISTS experiments (
                id              TEXT PRIMARY KEY,
                name            TEXT NOT NULL,
                hypothesis      TEXT NOT NULL DEFAULT '',
                unit            TEXT NOT NULL DEFAULT 'contact',
                status          TEXT NOT NULL DEFAULT 'draft',
                primary_metric  TEXT NOT NULL DEFAULT '',
                guardrails_json TEXT NOT NULL DEFAULT '[]',
                min_sample      INTEGER NOT NULL DEFAULT 100,
                holdout_pct     INTEGER NOT NULL DEFAULT 0,
                created_at      TEXT NOT NULL,
                updated_at      TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS experiment_variants (
                id            TEXT PRIMARY KEY,
                experiment_id TEXT NOT NULL,
                variant_key   TEXT NOT NULL,
                name          TEXT NOT NULL DEFAULT '',
                payload_json  TEXT NOT NULL DEFAULT '{}',
                weight        INTEGER NOT NULL DEFAULT 50,
                is_control    INTEGER NOT NULL DEFAULT 0,
                created_at    TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_variant_key ON experiment_variants(experiment_id, variant_key);
        CREATE TABLE IF NOT EXISTS experiment_assignments (
                id            TEXT PRIMARY KEY,
                experiment_id TEXT NOT NULL,
                unit_id       TEXT NOT NULL,
                variant_key   TEXT NOT NULL,
                assigned_at   TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_assign_unit ON experiment_assignments(experiment_id, unit_id);
        `,
	// v6.0 Sprint 0（迁移 #41）：Prompt 版本注册表（S51 v5 / S53 v7 / S57 v4 / S58 v1 /
	// s59 v1 / s34v2 v5 / S14 v5 / S23 / S38 v4；双目录同步由 admin 接口校验）。
	`
        CREATE TABLE IF NOT EXISTS prompt_versions (
                id          TEXT PRIMARY KEY,
                slot        TEXT NOT NULL,
                version     INTEGER NOT NULL,
                status      TEXT NOT NULL DEFAULT 'active',
                checksum    TEXT NOT NULL DEFAULT '',
                notes       TEXT NOT NULL DEFAULT '',
                promoted_by TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_prompt_version ON prompt_versions(slot, version);
        `,
	// v6.0 Sprint 0（迁移 #42）：学生配额/权益用量、分享卡、referral、Campus Crew/社团 code，
	// 以及 Console/租户查询索引。价格与额度全部来自配置中心（13 §3），本表只记账。
	`
        CREATE TABLE IF NOT EXISTS student_usage (
                account_id TEXT NOT NULL,
                feature    TEXT NOT NULL,
                window_key TEXT NOT NULL,
                used       INTEGER NOT NULL DEFAULT 0,
                updated_at TEXT NOT NULL,
                PRIMARY KEY (account_id, feature, window_key)
        );
        CREATE TABLE IF NOT EXISTS share_cards (
                id           TEXT PRIMARY KEY,
                account_id   TEXT NOT NULL,
                kind         TEXT NOT NULL DEFAULT 'direction',
                payload_json TEXT NOT NULL DEFAULT '{}',
                public_slug  TEXT NOT NULL DEFAULT '',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_share_account ON share_cards(account_id, created_at);
        CREATE TABLE IF NOT EXISTS referrals (
                id              TEXT PRIMARY KEY,
                code            TEXT NOT NULL,
                inviter_account TEXT NOT NULL DEFAULT '',
                invited_account TEXT NOT NULL DEFAULT '',
                status          TEXT NOT NULL DEFAULT 'issued',
                reward_applied  INTEGER NOT NULL DEFAULT 0,
                created_at      TEXT NOT NULL,
                redeemed_at     TEXT NOT NULL DEFAULT ''
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_referral_code ON referrals(code);
        CREATE TABLE IF NOT EXISTS campus_programs (
                id         TEXT PRIMARY KEY,
                kind       TEXT NOT NULL DEFAULT 'org_code',
                name       TEXT NOT NULL,
                code       TEXT NOT NULL UNIQUE,
                school_id  TEXT NOT NULL DEFAULT '',
                pro_days   INTEGER NOT NULL DEFAULT 0,
                seats      INTEGER NOT NULL DEFAULT 0,
                status     TEXT NOT NULL DEFAULT 'active',
                created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS student_plans (
                id          TEXT PRIMARY KEY,
                account_id  TEXT NOT NULL,
                direction   TEXT NOT NULL DEFAULT '',
                source_kind TEXT NOT NULL DEFAULT 'path',
                source_ref  TEXT NOT NULL DEFAULT '',
                title       TEXT NOT NULL DEFAULT '',
                evidence    TEXT NOT NULL DEFAULT '',
                deadline    TEXT NOT NULL DEFAULT '',
                status      TEXT NOT NULL DEFAULT 'planned',
                created_at  TEXT NOT NULL,
                updated_at  TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_student_plans ON student_plans(account_id, status, created_at);
        CREATE INDEX IF NOT EXISTS idx_student_usage_window ON student_usage(feature, window_key);
        CREATE INDEX IF NOT EXISTS idx_events_account ON student_events(account_id, occurred_at);
        CREATE INDEX IF NOT EXISTS idx_events_school ON student_events(school_id, name, occurred_at);
        `,
	// v6.1（迁移 #43）：学生投递板（W1-03 的 apply_checklist 落地）。
	// 纪律：一行 = 一个岗位；状态机 saved→applied→interviewing→offer|rejected|withdrawn；
	// 跟进提醒只存「日期 + 一句 next_action」，不发自动营销。
	`
        CREATE TABLE IF NOT EXISTS student_applications (
                id                TEXT PRIMARY KEY,
                account_id        TEXT NOT NULL,
                company           TEXT NOT NULL DEFAULT '',
                role              TEXT NOT NULL DEFAULT '',
                direction         TEXT NOT NULL DEFAULT '',
                source            TEXT NOT NULL DEFAULT '',
                url               TEXT NOT NULL DEFAULT '',
                status            TEXT NOT NULL DEFAULT 'saved',
                applied_at        TEXT NOT NULL DEFAULT '',
                next_action       TEXT NOT NULL DEFAULT '',
                next_action_at    TEXT NOT NULL DEFAULT '',
                notes             TEXT NOT NULL DEFAULT '',
                resume_version_id TEXT NOT NULL DEFAULT '',
                created_at        TEXT NOT NULL,
                updated_at        TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_student_apps ON student_applications(account_id, status, updated_at DESC);
        `,
	// v6.2（迁移 #44）：支付层（订单/事件/优惠券/兑换记录/退款/锁价）。
	// 纪律：金额一律「分」；幂等键 (account_id, idempotency_key) 唯一；退款撤权益不删订单；
	// 锁定价格写 grandfather_prices，涨价不影响老用户（grandfathering）。
	`
        CREATE TABLE IF NOT EXISTS payment_orders (
                id                TEXT PRIMARY KEY,
                account_id        TEXT NOT NULL,
                sku               TEXT NOT NULL,
                amount_cents      INTEGER NOT NULL,
                list_amount_cents INTEGER NOT NULL,
                currency          TEXT NOT NULL DEFAULT 'USD',
                provider          TEXT NOT NULL DEFAULT 'mock',
                provider_ref      TEXT NOT NULL DEFAULT '',
                status            TEXT NOT NULL DEFAULT 'created',
                coupon_code       TEXT NOT NULL DEFAULT '',
                idempotency_key   TEXT NOT NULL DEFAULT '',
                metadata_json     TEXT NOT NULL DEFAULT '{}',
                created_at        TEXT NOT NULL,
                updated_at        TEXT NOT NULL,
                paid_at           TEXT NOT NULL DEFAULT ''
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_pay_idem ON payment_orders(account_id, idempotency_key) WHERE idempotency_key <> '';
        CREATE INDEX IF NOT EXISTS idx_pay_account ON payment_orders(account_id, created_at DESC);
        CREATE INDEX IF NOT EXISTS idx_pay_status ON payment_orders(status, created_at DESC);
        CREATE TABLE IF NOT EXISTS payment_events (
                id           INTEGER PRIMARY KEY AUTOINCREMENT,
                order_id     TEXT NOT NULL,
                kind         TEXT NOT NULL,
                provider     TEXT NOT NULL DEFAULT '',
                payload_json TEXT NOT NULL DEFAULT '{}',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_pay_events ON payment_events(order_id, id);
        CREATE TABLE IF NOT EXISTS coupons (
                code            TEXT PRIMARY KEY,
                kind            TEXT NOT NULL DEFAULT 'percent',
                percent         INTEGER NOT NULL DEFAULT 0,
                amount_cents    INTEGER NOT NULL DEFAULT 0,
                bonus_days      INTEGER NOT NULL DEFAULT 0,
                plan_scope      TEXT NOT NULL DEFAULT 'all',
                max_redemptions INTEGER NOT NULL DEFAULT 0,
                redeemed        INTEGER NOT NULL DEFAULT 0,
                starts_at       TEXT NOT NULL DEFAULT '',
                ends_at         TEXT NOT NULL DEFAULT '',
                active          INTEGER NOT NULL DEFAULT 1,
                created_at      TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS coupon_redemptions (
                code        TEXT NOT NULL,
                account_id  TEXT NOT NULL,
                order_id    TEXT NOT NULL DEFAULT '',
                created_at  TEXT NOT NULL,
                PRIMARY KEY (code, account_id)
        );
        CREATE TABLE IF NOT EXISTS refunds (
                id           TEXT PRIMARY KEY,
                order_id     TEXT NOT NULL,
                amount_cents INTEGER NOT NULL,
                reason       TEXT NOT NULL DEFAULT '',
                actor        TEXT NOT NULL DEFAULT '',
                provider     TEXT NOT NULL DEFAULT 'mock',
                provider_ref TEXT NOT NULL DEFAULT '',
                status       TEXT NOT NULL DEFAULT 'succeeded',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_refunds_order ON refunds(order_id, created_at);
        CREATE TABLE IF NOT EXISTS grandfather_prices (
                sku         TEXT NOT NULL,
                account_id  TEXT NOT NULL,
                price_cents INTEGER NOT NULL,
                created_at  TEXT NOT NULL,
                PRIMARY KEY (sku, account_id)
        );
        `,
	// v6.4（迁移 #45）：Apple IAP 订阅映射（original_transaction_id → 账户/SKU/状态/到期）。
	// 用途：App Store Server Notifications 只带交易号，不带我们的账户 id；
	// 靠这张表把续订/退款/过期事件落到正确账户。
	`
        CREATE TABLE IF NOT EXISTS apple_subscriptions (
                original_transaction_id TEXT PRIMARY KEY,
                account_id              TEXT NOT NULL,
                sku                     TEXT NOT NULL,
                product_id              TEXT NOT NULL DEFAULT '',
                environment             TEXT NOT NULL DEFAULT '',
                status                  TEXT NOT NULL DEFAULT 'active',
                expires_at              TEXT NOT NULL DEFAULT '',
                updated_at              TEXT NOT NULL,
                created_at              TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_apple_sub_account ON apple_subscriptions(account_id, sku);
        `,
	// v6.6（迁移 #46）：学生身份验证（.edu / 学校域名邮箱）。
	// 分级：0=未验证（可用 Free，但不享学生折扣、不进 Console 聚合）；
	//       1=邮箱域名已验证（可享学生价、可进学校 cohort 聚合）；2=人工/第三方（预留）。
	`
        ALTER TABLE student_profiles ADD COLUMN verification_level INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE student_profiles ADD COLUMN verified_email   TEXT NOT NULL DEFAULT '';
        ALTER TABLE student_profiles ADD COLUMN verified_at      TEXT NOT NULL DEFAULT '';
        CREATE TABLE IF NOT EXISTS student_verifications (
                id         TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                email      TEXT NOT NULL,
                domain     TEXT NOT NULL DEFAULT '',
                code_hash  TEXT NOT NULL,
                expires_at TEXT NOT NULL,
                attempts   INTEGER NOT NULL DEFAULT 0,
                status     TEXT NOT NULL DEFAULT 'pending',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_stu_verify_account ON student_verifications(account_id, created_at DESC);
        `,
	// v6.14（迁移 #47）：校方名单导入（CSV）→ 一人一码 → 学生认领后绑定学校/专业/届别并记为已验证。
	`
        CREATE TABLE IF NOT EXISTS school_invites (
                id         TEXT PRIMARY KEY,
                school_id  TEXT NOT NULL,
                email      TEXT NOT NULL,
                major      TEXT NOT NULL DEFAULT '',
                grad_year  INTEGER NOT NULL DEFAULT 0,
                cohort     TEXT NOT NULL DEFAULT '',
                code       TEXT NOT NULL UNIQUE,
                status     TEXT NOT NULL DEFAULT 'issued',
                claimed_by TEXT NOT NULL DEFAULT '',
                claimed_at TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_school_invite_email ON school_invites(school_id, email);
        CREATE INDEX IF NOT EXISTS idx_school_invite_status ON school_invites(school_id, status);
        `,
	// v6.16（迁移 #48）：退订挽留记录（pause7 / cancel_at_period_end + 流失原因）。
	`
        CREATE TABLE IF NOT EXISTS subscription_cancellations (
                id              TEXT PRIMARY KEY,
                account_id      TEXT NOT NULL,
                subscription_id TEXT NOT NULL DEFAULT '',
                sku             TEXT NOT NULL DEFAULT '',
                reason          TEXT NOT NULL DEFAULT '',
                note            TEXT NOT NULL DEFAULT '',
                offer           TEXT NOT NULL DEFAULT 'none',
                status          TEXT NOT NULL DEFAULT 'canceled',
                created_at      TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_cancel_reason ON subscription_cancellations(reason, created_at);
        `,
	// v7.1（迁移 #50）：Growth 社区/博主机会库 + outreach 队列（草稿→复制/发送）。
	`
        CREATE TABLE IF NOT EXISTS growth_opportunities (
                id           TEXT PRIMARY KEY,
                platform     TEXT NOT NULL,
                community    TEXT NOT NULL,
                source_url   TEXT NOT NULL DEFAULT '',
                rules_url    TEXT NOT NULL DEFAULT '',
                contact      TEXT NOT NULL DEFAULT '',
                member_count INTEGER NOT NULL DEFAULT 0,
                relevance    INTEGER NOT NULL DEFAULT 0,
                risk         TEXT NOT NULL DEFAULT 'low',
                source_kind  TEXT NOT NULL DEFAULT '',
                note         TEXT NOT NULL DEFAULT '',
                created_at   TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_opp_platform ON growth_opportunities(platform, relevance DESC);
        CREATE TABLE IF NOT EXISTS growth_outreach (
                id             TEXT PRIMARY KEY,
                opportunity_id TEXT NOT NULL,
                channel        TEXT NOT NULL DEFAULT 'email',
                subject        TEXT NOT NULL DEFAULT '',
                body           TEXT NOT NULL DEFAULT '',
                status         TEXT NOT NULL DEFAULT 'draft',
                provider_id    TEXT NOT NULL DEFAULT '',
                sent_at        TEXT NOT NULL DEFAULT '',
                created_at     TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_outreach_status ON growth_outreach(status, created_at DESC);
        -- v8.0（迁移 #51）：Content Intelligence Engine（热点→聚类→角度→平台稿→Memory→审批→推送）
        CREATE TABLE IF NOT EXISTS trend_sources (
                id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL,
                url TEXT NOT NULL, config_json TEXT NOT NULL DEFAULT '{}',
                status TEXT NOT NULL DEFAULT 'active', last_fetch_at TEXT NOT NULL DEFAULT '',
                last_error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS trend_items (
                id TEXT PRIMARY KEY, source_id TEXT NOT NULL DEFAULT '', external_id TEXT NOT NULL DEFAULT '',
                url TEXT NOT NULL, title TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '',
                author TEXT NOT NULL DEFAULT '', community TEXT NOT NULL DEFAULT '',
                published_at TEXT NOT NULL DEFAULT '', engagement_json TEXT NOT NULL DEFAULT '{}',
                language TEXT NOT NULL DEFAULT 'en', content_hash TEXT NOT NULL,
                fetched_at TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_trend_item_hash ON trend_items(content_hash);
        CREATE TABLE IF NOT EXISTS trend_clusters (
                id TEXT PRIMARY KEY, title TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '',
                why_now TEXT NOT NULL DEFAULT '', score INTEGER NOT NULL DEFAULT 0,
                freshness INTEGER NOT NULL DEFAULT 0, velocity INTEGER NOT NULL DEFAULT 0,
                audience_fit INTEGER NOT NULL DEFAULT 0, product_fit INTEGER NOT NULL DEFAULT 0,
                novelty INTEGER NOT NULL DEFAULT 0, risk TEXT NOT NULL DEFAULT 'low',
                confidence TEXT NOT NULL DEFAULT 'low', item_ids_json TEXT NOT NULL DEFAULT '[]',
                created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS content_angles (
                id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, angle TEXT NOT NULL,
                hook TEXT NOT NULL, why_travels TEXT NOT NULL DEFAULT '',
                platforms_json TEXT NOT NULL DEFAULT '[]', proof_needed_json TEXT NOT NULL DEFAULT '[]',
                risk TEXT NOT NULL DEFAULT 'low', novelty_score INTEGER NOT NULL DEFAULT 0,
                status TEXT NOT NULL DEFAULT 'draft', created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS content_candidates (
                id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, angle_id TEXT NOT NULL,
                status TEXT NOT NULL DEFAULT 'draft', summary TEXT NOT NULL DEFAULT '',
                key_points_json TEXT NOT NULL DEFAULT '[]', sources_json TEXT NOT NULL DEFAULT '[]',
                selected_platforms_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS cie_content_variants (
                id TEXT PRIMARY KEY, candidate_id TEXT NOT NULL, platform TEXT NOT NULL,
                title TEXT NOT NULL DEFAULT '', body TEXT NOT NULL DEFAULT '', hook TEXT NOT NULL DEFAULT '',
                hashtags_json TEXT NOT NULL DEFAULT '[]', cta TEXT NOT NULL DEFAULT '',
                summary TEXT NOT NULL DEFAULT '', sources_json TEXT NOT NULL DEFAULT '[]',
                risk TEXT NOT NULL DEFAULT 'low', novelty_score INTEGER NOT NULL DEFAULT 0,
                similarity REAL NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'draft',
                novelty_reason TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS content_fingerprints (
                id TEXT PRIMARY KEY, candidate_id TEXT NOT NULL, platform TEXT NOT NULL,
                embedding_json TEXT NOT NULL DEFAULT '{}', content_hash TEXT NOT NULL, created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS content_feedback (
                id TEXT PRIMARY KEY, candidate_id TEXT NOT NULL, action TEXT NOT NULL,
                reason TEXT NOT NULL DEFAULT '', actor TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS brand_knowledge (
                id TEXT PRIMARY KEY, kind TEXT NOT NULL, title TEXT NOT NULL,
                content TEXT NOT NULL, source TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL
        );
        -- v8.1（迁移 #52）：内容表现回流（CIE-009，24h/7d）
        CREATE TABLE IF NOT EXISTS content_performance (
                id TEXT PRIMARY KEY, candidate_id TEXT NOT NULL, variant_id TEXT NOT NULL DEFAULT '',
                platform TEXT NOT NULL DEFAULT '', window TEXT NOT NULL DEFAULT '24h',
                impressions INTEGER NOT NULL DEFAULT 0, likes INTEGER NOT NULL DEFAULT 0,
                comments INTEGER NOT NULL DEFAULT 0, clicks INTEGER NOT NULL DEFAULT 0,
                signups INTEGER NOT NULL DEFAULT 0, activations INTEGER NOT NULL DEFAULT 0,
                removals INTEGER NOT NULL DEFAULT 0, cost_cents INTEGER NOT NULL DEFAULT 0,
                recorded_at TEXT NOT NULL
        );
        -- v9.0（迁移 #53）：X OAuth2 PKCE state + Growth 邮件发送记录
        -- v9.2（迁移 #54）：运营计划编排（计划/运行/步骤）
        CREATE TABLE IF NOT EXISTS ops_plans (
                id TEXT PRIMARY KEY, name TEXT NOT NULL, channel TEXT NOT NULL,
                account_id TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '',
                cron TEXT NOT NULL, timezone TEXT NOT NULL DEFAULT 'America/New_York',
                source TEXT NOT NULL DEFAULT 'radar', approver TEXT NOT NULL DEFAULT 'human',
                status TEXT NOT NULL DEFAULT 'draft', steps_json TEXT NOT NULL DEFAULT '[]',
                next_run_at TEXT NOT NULL DEFAULT '', last_run_at TEXT NOT NULL DEFAULT '',
                is_template INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS ops_plan_runs (
                id TEXT PRIMARY KEY, plan_id TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'running',
                started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '',
                live_url TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
                window_key TEXT NOT NULL DEFAULT '', cost_cents INTEGER NOT NULL DEFAULT 0,
                created_at TEXT NOT NULL
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_plan_window ON ops_plan_runs(plan_id, window_key);
        CREATE TABLE IF NOT EXISTS ops_plan_steps (
                id TEXT PRIMARY KEY, run_id TEXT NOT NULL, node TEXT NOT NULL,
                status TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '',
                ms INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS oauth_states (
                state      TEXT PRIMARY KEY,
                platform   TEXT NOT NULL,
                verifier   TEXT NOT NULL,
                redirect   TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS growth_email_sends (
                id         TEXT PRIMARY KEY,
                to_email   TEXT NOT NULL,
                subject    TEXT NOT NULL,
                status     TEXT NOT NULL DEFAULT 'sent',
                provider   TEXT NOT NULL DEFAULT 'resend',
                provider_id TEXT NOT NULL DEFAULT '',
                error      TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS outreach_suppressions (
                email      TEXT PRIMARY KEY,
                reason     TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );
        `,
	// v7.0（迁移 #49）：Reddit/X 真实发布所需账号凭证与发布回填（密文列由 secretbox 加密）。
	`
        -- v7.0（迁移 #49）：Reddit/X 真实发布所需的账号凭证与发布回填。
        ALTER TABLE social_accounts ADD COLUMN username          TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN client_id         TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN client_secret_enc TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN refresh_token_enc TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN access_token_enc  TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN token_expires_at  TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN default_subreddit TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN karma             INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE social_accounts ADD COLUMN account_created_utc INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE social_accounts ADD COLUMN connected_at      TEXT NOT NULL DEFAULT '';
        ALTER TABLE social_accounts ADD COLUMN last_error        TEXT NOT NULL DEFAULT '';
        ALTER TABLE scheduled_posts ADD COLUMN subreddit  TEXT NOT NULL DEFAULT '';
        ALTER TABLE scheduled_posts ADD COLUMN live_checked_at TEXT NOT NULL DEFAULT '';
        ALTER TABLE scheduled_posts ADD COLUMN removed_reason  TEXT NOT NULL DEFAULT '';
        `,
	// v9.15.2（迁移 #50）：管理后台最终重构 —— 5 张核心表（字段按 ADMIN-CONSOLE-FINAL §10.1 逐字）+ 角色矩阵。
	`
        CREATE TABLE IF NOT EXISTS dim_account (
                account_id        TEXT PRIMARY KEY,
                created_at        TEXT NOT NULL,
                first_source      TEXT NOT NULL DEFAULT '',
                first_campaign    TEXT NOT NULL DEFAULT '',
                campus_id         TEXT NOT NULL DEFAULT '',
                school_id         TEXT NOT NULL DEFAULT '',
                billing_account_id TEXT NOT NULL DEFAULT '',
                mode_first        TEXT NOT NULL DEFAULT '',
                mode_current      TEXT NOT NULL DEFAULT '',
                plan_current      TEXT NOT NULL DEFAULT 'free',
                payer_type        TEXT NOT NULL DEFAULT 'none',
                is_international  INTEGER NOT NULL DEFAULT 0,
                status            TEXT NOT NULL DEFAULT 'active'
        );
        CREATE TABLE IF NOT EXISTS fact_event (
                event_id        TEXT PRIMARY KEY,
                occurred_at     TEXT NOT NULL,
                account_id      TEXT NOT NULL DEFAULT '',
                anonymous_id    TEXT NOT NULL DEFAULT '',
                session_id      TEXT NOT NULL DEFAULT '',
                event_name      TEXT NOT NULL,
                feature         TEXT NOT NULL DEFAULT '',
                mode            TEXT NOT NULL DEFAULT '',
                plan            TEXT NOT NULL DEFAULT '',
                platform        TEXT NOT NULL DEFAULT '',
                app_version     TEXT NOT NULL DEFAULT '',
                source          TEXT NOT NULL DEFAULT '',
                properties_json TEXT NOT NULL DEFAULT '{}',
                schema_version  INTEGER NOT NULL DEFAULT 1
        );
        CREATE INDEX IF NOT EXISTS idx_fact_event_name ON fact_event(event_name, occurred_at);
        CREATE INDEX IF NOT EXISTS idx_fact_event_account ON fact_event(account_id, occurred_at);
        CREATE TABLE IF NOT EXISTS fact_user_day (
                date                TEXT NOT NULL,
                account_id          TEXT NOT NULL,
                mode                TEXT NOT NULL DEFAULT '',
                plan                TEXT NOT NULL DEFAULT '',
                opened              INTEGER NOT NULL DEFAULT 0,
                used                INTEGER NOT NULL DEFAULT 0,
                features_used_json  TEXT NOT NULL DEFAULT '{}',
                brags_created       INTEGER NOT NULL DEFAULT 0,
                coach_calls         INTEGER NOT NULL DEFAULT 0,
                resume_exports      INTEGER NOT NULL DEFAULT 0,
                interviews_completed INTEGER NOT NULL DEFAULT 0,
                llm_calls           INTEGER NOT NULL DEFAULT 0,
                llm_cost_usd        REAL NOT NULL DEFAULT 0,
                revenue_usd         REAL NOT NULL DEFAULT 0,
                is_paid             INTEGER NOT NULL DEFAULT 0,
                PRIMARY KEY (date, account_id)
        );
        CREATE TABLE IF NOT EXISTS fact_llm_call (
                call_id       TEXT PRIMARY KEY,
                account_id    TEXT NOT NULL DEFAULT '',
                occurred_at   TEXT NOT NULL,
                feature       TEXT NOT NULL DEFAULT '',
                slot          TEXT NOT NULL DEFAULT '',
                provider      TEXT NOT NULL DEFAULT '',
                model         TEXT NOT NULL DEFAULT '',
                route_id      TEXT NOT NULL DEFAULT '',
                tokens_in     INTEGER NOT NULL DEFAULT 0,
                tokens_out    INTEGER NOT NULL DEFAULT 0,
                cached_tokens INTEGER NOT NULL DEFAULT 0,
                cost_usd      REAL NOT NULL DEFAULT 0,
                latency_ms    INTEGER NOT NULL DEFAULT 0,
                success       INTEGER NOT NULL DEFAULT 1,
                campaign_id   TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_fact_llm_day ON fact_llm_call(occurred_at);
        CREATE TABLE IF NOT EXISTS fact_revenue (
                transaction_id     TEXT PRIMARY KEY,
                account_id         TEXT NOT NULL DEFAULT '',
                billing_account_id TEXT NOT NULL DEFAULT '',
                occurred_at        TEXT NOT NULL,
                type               TEXT NOT NULL,
                plan               TEXT NOT NULL DEFAULT '',
                market             TEXT NOT NULL DEFAULT '',
                gross_usd          REAL NOT NULL DEFAULT 0,
                net_usd            REAL NOT NULL DEFAULT 0,
                payment_fee_usd    REAL NOT NULL DEFAULT 0,
                coupon             TEXT NOT NULL DEFAULT '',
                channel            TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_fact_rev_day ON fact_revenue(occurred_at);
        CREATE TABLE IF NOT EXISTS admin_roles (
                role        TEXT PRIMARY KEY,
                can_json    TEXT NOT NULL DEFAULT '[]',
                cannot_json TEXT NOT NULL DEFAULT '[]',
                owner       TEXT NOT NULL DEFAULT '',
                note        TEXT NOT NULL DEFAULT ''
        );
        `,
	// v9.15.2（迁移 #51）：F5Bot 关键词邮件入站（真实内容源；不依赖 Reddit OAuth）。
	`
        CREATE TABLE IF NOT EXISTS f5bot_inbox (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                mailbox     TEXT NOT NULL DEFAULT '',
                subject     TEXT NOT NULL DEFAULT '',
                body        TEXT NOT NULL DEFAULT '',
                received_at TEXT NOT NULL,
                created_at  TEXT NOT NULL,
                saved_items INTEGER NOT NULL DEFAULT 0
        );
        CREATE INDEX IF NOT EXISTS idx_f5bot_created ON f5bot_inbox(created_at);
        `,
	// v9.15.2（迁移 #52）：§10.6 派生/聚合表（报表只查这些表；先删后算，重跑不翻倍）。
	`
        ALTER TABLE dim_account ADD COLUMN first_open_at TEXT NOT NULL DEFAULT '';
        CREATE TABLE IF NOT EXISTS fact_feature_day (
                date TEXT NOT NULL,
                account_id TEXT NOT NULL,
                feature TEXT NOT NULL,
                uses INTEGER NOT NULL DEFAULT 0,
                last_used_at TEXT NOT NULL DEFAULT '',
                PRIMARY KEY (date, account_id, feature)
        );
        CREATE TABLE IF NOT EXISTS fact_store_download (
                date TEXT NOT NULL,
                platform TEXT NOT NULL,
                country TEXT NOT NULL DEFAULT '',
                downloads INTEGER NOT NULL DEFAULT 0,
                source TEXT NOT NULL DEFAULT 'store',
                PRIMARY KEY (date, platform, country)
        );
        CREATE TABLE IF NOT EXISTS agg_daily_overview (
                date TEXT PRIMARY KEY,
                downloads INTEGER NOT NULL DEFAULT 0,
                first_opens INTEGER NOT NULL DEFAULT 0,
                new_accounts INTEGER NOT NULL DEFAULT 0,
                dau_open INTEGER NOT NULL DEFAULT 0,
                dau_use INTEGER NOT NULL DEFAULT 0,
                payers INTEGER NOT NULL DEFAULT 0,
                revenue_usd REAL NOT NULL DEFAULT 0,
                llm_cost_usd REAL NOT NULL DEFAULT 0,
                posts_published INTEGER NOT NULL DEFAULT 0
        );
        CREATE TABLE IF NOT EXISTS agg_funnel_daily (
                date TEXT NOT NULL,
                step TEXT NOT NULL,
                users INTEGER NOT NULL DEFAULT 0,
                PRIMARY KEY (date, step)
        );
        CREATE TABLE IF NOT EXISTS job_runs (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                job TEXT NOT NULL,
                date TEXT NOT NULL,
                status TEXT NOT NULL DEFAULT 'running',
                error TEXT NOT NULL DEFAULT '',
                started_at TEXT NOT NULL,
                finished_at TEXT NOT NULL DEFAULT ''
        );
        `,
	// v7.1（迁移 #54）：r2 数据模型 —— 快照/评审/重写/额度/配置中心。
	// 只加不改：新表 IF NOT EXISTS；既有表只 ADD COLUMN；基线已有 config_versions（配置快照）不复用，
	// 配置发布继续走 config_releases/config_release_items，已发布值落 config_items。
	`
        ALTER TABLE work_events ADD COLUMN episode_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE resume_history ADD COLUMN is_master INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE resume_history ADD COLUMN variant_of TEXT NOT NULL DEFAULT '';
        ALTER TABLE resume_history ADD COLUMN variant_mode TEXT NOT NULL DEFAULT '';
        ALTER TABLE entitlements ADD COLUMN revoked_at TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN ref_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE llm_calls ADD COLUMN tokens_cache_read INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE prompt_versions ADD COLUMN body TEXT NOT NULL DEFAULT '';

        CREATE TABLE IF NOT EXISTS resume_snapshots (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                source_history_id TEXT NOT NULL DEFAULT '',
                cleaned_text TEXT NOT NULL,
                preprocessing_notes TEXT NOT NULL DEFAULT '',
                profile_json TEXT NOT NULL DEFAULT '{}',
                units_json TEXT NOT NULL DEFAULT '[]',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_snapshot_account ON resume_snapshots(account_id, created_at DESC);

        CREATE TABLE IF NOT EXISTS resume_units (
                snapshot_id TEXT NOT NULL,
                id TEXT NOT NULL,
                seq INTEGER NOT NULL,
                section TEXT NOT NULL DEFAULT '',
                kind TEXT NOT NULL DEFAULT '',
                text TEXT NOT NULL,
                parent_id TEXT NOT NULL DEFAULT '',
                PRIMARY KEY(snapshot_id, id)
        );

        CREATE TABLE IF NOT EXISTS resume_profiles (
                account_id TEXT PRIMARY KEY,
                name TEXT NOT NULL DEFAULT '',
                headline_override TEXT NOT NULL DEFAULT '',
                contacts_json TEXT NOT NULL DEFAULT '[]',
                links_json TEXT NOT NULL DEFAULT '[]',
                location TEXT NOT NULL DEFAULT '',
                updated_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS resume_exports (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                history_id TEXT NOT NULL,
                template_id TEXT NOT NULL,
                format TEXT NOT NULL,
                file_path TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS review_runs (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                snapshot_id TEXT NOT NULL,
                resume_hash TEXT NOT NULL,
                mode TEXT NOT NULL,
                target_role TEXT NOT NULL,
                company_name TEXT NOT NULL DEFAULT '',
                jd_text TEXT NOT NULL DEFAULT '',
                jd_hash TEXT NOT NULL DEFAULT '',
                jd_source TEXT NOT NULL DEFAULT '',
                kind TEXT NOT NULL DEFAULT 'full',
                candidate_context TEXT NOT NULL DEFAULT '',
                output_language TEXT NOT NULL DEFAULT '',
                merge_session_id TEXT NOT NULL DEFAULT '',
                units_json TEXT NOT NULL DEFAULT '',
                p1_output TEXT NOT NULL DEFAULT '',
                derived_json TEXT NOT NULL DEFAULT '',
                validation_json TEXT NOT NULL DEFAULT '',
                score_json TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL,
                prompt_version TEXT NOT NULL DEFAULT '',
                model TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '',
                quota_counted INTEGER NOT NULL DEFAULT 0,
                cost_usd REAL NOT NULL DEFAULT 0,
                created_at TEXT NOT NULL,
                completed_at TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_review_account ON review_runs(account_id, created_at DESC);
        CREATE INDEX IF NOT EXISTS idx_review_hash ON review_runs(account_id, resume_hash);

        CREATE TABLE IF NOT EXISTS review_submissions (
                id TEXT PRIMARY KEY,
                review_id TEXT NOT NULL,
                approved_revision_ids_json TEXT NOT NULL DEFAULT '[]',
                answers_json TEXT NOT NULL DEFAULT '[]',
                user_text_json TEXT NOT NULL DEFAULT '{}',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_submission_review ON review_submissions(review_id, created_at DESC);

        CREATE TABLE IF NOT EXISTS rewrite_runs (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                review_id TEXT NOT NULL,
                submission_id TEXT NOT NULL,
                template_id TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL,
                p2_input_json TEXT NOT NULL DEFAULT '',
                p2_output_json TEXT NOT NULL DEFAULT '',
                validation_json TEXT NOT NULL DEFAULT '',
                stale INTEGER NOT NULL DEFAULT 0,
                new_history_id TEXT NOT NULL DEFAULT '',
                applied_count INTEGER NOT NULL DEFAULT 0,
                skipped_count INTEGER NOT NULL DEFAULT 0,
                prompt_version TEXT NOT NULL DEFAULT '',
                model TEXT NOT NULL DEFAULT '',
                cost_usd REAL NOT NULL DEFAULT 0,
                quota_counted INTEGER NOT NULL DEFAULT 0,
                output_language TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                completed_at TEXT NOT NULL DEFAULT '',
                UNIQUE(review_id, submission_id)
        );
        CREATE INDEX IF NOT EXISTS idx_rewrite_review ON rewrite_runs(review_id, created_at DESC);

        CREATE TABLE IF NOT EXISTS growth_actions (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                direction_id TEXT NOT NULL DEFAULT '',
                source TEXT NOT NULL,
                source_review_id TEXT NOT NULL DEFAULT '',
                source_missing_evidence_id TEXT NOT NULL DEFAULT '',
                title TEXT NOT NULL,
                rationale TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL DEFAULT 'open',
                linked_brag_ids_json TEXT NOT NULL DEFAULT '[]',
                created_at TEXT NOT NULL,
                completed_at TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_growth_account ON growth_actions(account_id, status, created_at DESC);

        CREATE TABLE IF NOT EXISTS episodes (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                title TEXT NOT NULL,
                kind TEXT NOT NULL DEFAULT '',
                org TEXT NOT NULL DEFAULT '',
                role TEXT NOT NULL DEFAULT '',
                started_at TEXT NOT NULL DEFAULT '',
                ended_at TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL DEFAULT 'active',
                created_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_episode_account ON episodes(account_id, status);

        CREATE TABLE IF NOT EXISTS weekly_digests (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                week_start TEXT NOT NULL,
                tier TEXT NOT NULL,
                summary_text TEXT NOT NULL DEFAULT '',
                keywords_json TEXT NOT NULL DEFAULT '[]',
                entry_ids_json TEXT NOT NULL DEFAULT '[]',
                episode_updates_json TEXT NOT NULL DEFAULT '[]',
                organized_at TEXT NOT NULL,
                UNIQUE(account_id, week_start, tier)
        );

        CREATE TABLE IF NOT EXISTS merge_sessions (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                review_id TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL,
                candidate_episode_ids_json TEXT NOT NULL DEFAULT '[]',
                facts_json TEXT NOT NULL DEFAULT '[]',
                context_text TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                completed_at TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_merge_account ON merge_sessions(account_id, created_at DESC);

        CREATE TABLE IF NOT EXISTS capture_usage (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id TEXT NOT NULL,
                capture_id TEXT NOT NULL,
                review_id TEXT NOT NULL DEFAULT '',
                history_id TEXT NOT NULL DEFAULT '',
                merge_session_id TEXT NOT NULL DEFAULT '',
                stage TEXT NOT NULL DEFAULT 'merge',
                status TEXT NOT NULL DEFAULT 'active',
                integrated_at TEXT NOT NULL,
                UNIQUE(capture_id, merge_session_id)
        );
        CREATE INDEX IF NOT EXISTS idx_usage_review ON capture_usage(review_id);
        CREATE INDEX IF NOT EXISTS idx_usage_history ON capture_usage(history_id);

        CREATE TABLE IF NOT EXISTS quota_wallets (
                account_id TEXT NOT NULL,
                kind TEXT NOT NULL,
                period_start TEXT NOT NULL,
                balance INTEGER NOT NULL DEFAULT 0,
                cap INTEGER NOT NULL DEFAULT 0,
                updated_at TEXT NOT NULL,
                PRIMARY KEY (account_id, kind, period_start)
        );

        CREATE TABLE IF NOT EXISTS quota_ledger_entries (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                account_id TEXT NOT NULL,
                kind TEXT NOT NULL,
                delta INTEGER NOT NULL,
                reason TEXT NOT NULL,
                ref_id TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                UNIQUE(account_id, kind, ref_id, reason)
        );
        CREATE INDEX IF NOT EXISTS idx_quota_ledger ON quota_ledger_entries(account_id, kind, created_at DESC);

        CREATE TABLE IF NOT EXISTS variant_runs (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                mode TEXT NOT NULL,
                master_history_id TEXT NOT NULL DEFAULT '',
                jd_text TEXT NOT NULL DEFAULT '',
                jd_hash TEXT NOT NULL DEFAULT '',
                company_name TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL,
                output_history_id TEXT NOT NULL DEFAULT '',
                p2_output_json TEXT NOT NULL DEFAULT '',
                keyword_coverage_json TEXT NOT NULL DEFAULT '',
                prompt_version TEXT NOT NULL DEFAULT '',
                model TEXT NOT NULL DEFAULT '',
                cost_usd REAL NOT NULL DEFAULT 0,
                quota_counted INTEGER NOT NULL DEFAULT 0,
                error TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                completed_at TEXT NOT NULL DEFAULT ''
        );

        CREATE TABLE IF NOT EXISTS direction_runs (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                resume_history_id TEXT NOT NULL DEFAULT '',
                resume_text TEXT NOT NULL DEFAULT '',
                target_context TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL,
                output_json TEXT NOT NULL DEFAULT '',
                prompt_version TEXT NOT NULL DEFAULT '',
                model TEXT NOT NULL DEFAULT '',
                cost_usd REAL NOT NULL DEFAULT 0,
                quota_counted INTEGER NOT NULL DEFAULT 0,
                error TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                completed_at TEXT NOT NULL DEFAULT ''
        );

        CREATE TABLE IF NOT EXISTS units_cache (
                resume_hash TEXT PRIMARY KEY,
                resume_text TEXT NOT NULL,
                units_json TEXT NOT NULL,
                prompt_version TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS config_items (
                key TEXT PRIMARY KEY,
                value_json TEXT NOT NULL,
                updated_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS p2_input_map_versions (
                id TEXT PRIMARY KEY,
                version INTEGER NOT NULL,
                blocks_json TEXT NOT NULL,
                status TEXT NOT NULL,
                created_at TEXT NOT NULL
        );
        `,
	// v55：邀请制灰度邀请码（r17；只加表，不改旧表/不删历史）。
	// 一码一账号：used_by 记录唯一兑换账号；max_uses 默认 1（保留多用途语义但不放宽一码一账号）。
	// grant_days = 发放天数（默认来自 catalog.gray_sku.period_days，Admin 可按码指定）。
	`
        CREATE TABLE IF NOT EXISTS invite_codes (
                code         TEXT PRIMARY KEY,
                max_uses     INTEGER NOT NULL DEFAULT 1,
                used_count   INTEGER NOT NULL DEFAULT 0,
                used_by      TEXT NOT NULL DEFAULT '',
                used_at      TEXT NOT NULL DEFAULT '',
                grant_days   INTEGER NOT NULL DEFAULT 30,
                expires_at   TEXT NOT NULL DEFAULT '',
                note         TEXT NOT NULL DEFAULT '',
                created_by   TEXT NOT NULL DEFAULT 'admin',
                created_at   TEXT NOT NULL,
                revoked_at   TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_invite_created ON invite_codes(created_at DESC);
        CREATE INDEX IF NOT EXISTS idx_invite_used_by ON invite_codes(used_by);
        `,
	// v56（r18）：语言字段拆分 —— review_runs 增加 report_language / resume_language；
	// 旧 output_language 保留兼容（不回填、不改旧行）。只加列，不删历史。
	//   - report_language：五席意见/findings/questions/interview_preparation 的语言（zh|en）
	//   - resume_language：最终简历语言（当前产品只有 en；字段留扩展）
	// 旧行两列为空 → 读取时回退 output_language（GetReview/RunReview）。
	`
        ALTER TABLE review_runs ADD COLUMN report_language TEXT NOT NULL DEFAULT '';
        ALTER TABLE review_runs ADD COLUMN resume_language TEXT NOT NULL DEFAULT '';
        `,
	// v57（r21）：岗位发现 MVP —— 只存公开 ATS 职位（Greenhouse / Lever）的展示字段：
	//   URL / 标题 / 公司 / 地点 / 公开 JD 正文；不存申请人、不代理投递、不抓 LinkedIn/Indeed。
	//   - job_postings：唯一 (source, source_job_id) 防重复 ingest；dedupe_hash 建索引（跨源同岗排查）。
	//   - visa_signal：默认 unknown（未接入公开 LCA 数据，不编造 sponsor）。
	//   - job_saves：账号维度收藏/已投递；唯一 (account_id, job_id) 保证保存幂等。
	`
        CREATE TABLE IF NOT EXISTS job_postings (
                id             TEXT PRIMARY KEY,
                source         TEXT NOT NULL,
                source_job_id  TEXT NOT NULL,
                company        TEXT NOT NULL,
                title          TEXT NOT NULL,
                location       TEXT NOT NULL DEFAULT '',
                remote         INTEGER NOT NULL DEFAULT 0,
                url            TEXT NOT NULL DEFAULT '',
                description    TEXT NOT NULL DEFAULT '',
                posted_at      TEXT NOT NULL DEFAULT '',
                fetched_at     TEXT NOT NULL,
                active         INTEGER NOT NULL DEFAULT 1,
                dedupe_hash    TEXT NOT NULL,
                skills_json    TEXT NOT NULL DEFAULT '[]',
                visa_signal    TEXT NOT NULL DEFAULT 'unknown',
                created_at     TEXT NOT NULL,
                UNIQUE(source, source_job_id)
        );
        CREATE INDEX IF NOT EXISTS idx_job_active_posted ON job_postings(active, posted_at DESC);
        CREATE INDEX IF NOT EXISTS idx_job_dedupe ON job_postings(dedupe_hash);
        CREATE INDEX IF NOT EXISTS idx_job_company ON job_postings(company);
        CREATE INDEX IF NOT EXISTS idx_job_source ON job_postings(source, active);

        CREATE TABLE IF NOT EXISTS job_saves (
                id         TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                job_id     TEXT NOT NULL,
                status     TEXT NOT NULL DEFAULT 'saved',
                created_at TEXT NOT NULL,
                UNIQUE(account_id, job_id)
        );
        CREATE INDEX IF NOT EXISTS idx_job_saves_account ON job_saves(account_id, created_at DESC);
        `,
	// v58（r21）：USCIS H-1B Employer Data Hub 公开历史数据（FY2023 CSV）。
	//   - 只读公开数据、可重抓；按 (normalized_name, fiscal_year, state, city) 聚合；
	//   - 不存申请人；不判断未来 sponsor；未命中 = unknown（绝不写 no_sponsor）。
	`
        CREATE TABLE IF NOT EXISTS h1b_employers (
                id                   TEXT PRIMARY KEY,
                normalized_name      TEXT NOT NULL,
                display_name         TEXT NOT NULL,
                fiscal_year          INTEGER NOT NULL,
                initial_approval     INTEGER NOT NULL DEFAULT 0,
                continuing_approval  INTEGER NOT NULL DEFAULT 0,
                state                TEXT NOT NULL DEFAULT '',
                city                 TEXT NOT NULL DEFAULT '',
                raw_json             TEXT NOT NULL DEFAULT '',
                created_at           TEXT NOT NULL,
                UNIQUE(normalized_name, fiscal_year, state, city)
        );
        CREATE INDEX IF NOT EXISTS idx_h1b_norm ON h1b_employers(normalized_name);
        CREATE INDEX IF NOT EXISTS idx_h1b_fy ON h1b_employers(fiscal_year);
        `,
	// v59（r28）：评审资产（每个简历版本一条）——
	// 把「这份简历版本对应的五席描述/关注点 + 排查问题 + 风险/缺口 + 证据 + 评分」
	// 从 review_runs（P1 JSON/derived）归一后绑定到 history_id，供面试 Create 按选中的
	// 简历版本复用；不再按账号取「最近一份 reported」。
	// 只加表：不改 review_runs/resume_history/rewrite_runs，不删历史。
	//   - UNIQUE(history_id)：一个简历版本只有一条资产（variant 从父资产复制，源=variant）；
	//   - source：review（P2 finalize 时写入）| variant（岗位对齐复制）| backfill（旧数据回填）。
	`
        CREATE TABLE IF NOT EXISTS review_assets (
                id               TEXT PRIMARY KEY,
                account_id       TEXT NOT NULL,
                review_id        TEXT NOT NULL DEFAULT '',
                history_id       TEXT NOT NULL DEFAULT '',
                snapshot_id      TEXT NOT NULL DEFAULT '',
                target_role      TEXT NOT NULL DEFAULT '',
                company_name     TEXT NOT NULL DEFAULT '',
                jd_hash          TEXT NOT NULL DEFAULT '',
                seat             TEXT NOT NULL DEFAULT '',
                seat_description TEXT NOT NULL DEFAULT '',
                seat_focus       TEXT NOT NULL DEFAULT '',
                findings_json    TEXT NOT NULL DEFAULT '[]',
                risks_json       TEXT NOT NULL DEFAULT '[]',
                evidence_json    TEXT NOT NULL DEFAULT '[]',
                panel_json       TEXT NOT NULL DEFAULT '{}',
                score_json       TEXT NOT NULL DEFAULT '{}',
                source           TEXT NOT NULL DEFAULT 'review',
                created_at       TEXT NOT NULL,
                UNIQUE(history_id)
        );
        CREATE INDEX IF NOT EXISTS idx_review_asset_review ON review_assets(review_id);
        CREATE INDEX IF NOT EXISTS idx_review_asset_account_history ON review_assets(account_id, history_id);
        `,
	// r43a（2026-11-20）：面试语速/难度滑块（0..1，缺省 0.5）。
	// 只增列：pace 只影响 TTS 语速（端侧 AVSpeech 与云端 provider 分端换算，见 interview/params.go）；
	// difficulty 只影响 S14 提问/追问力度，不改变评分口径（默认不改变分数）。
	// 幂等：版本表保证只执行一次；PostgreSQL 侧由 pgcompat 重写为 ADD COLUMN IF NOT EXISTS + double precision。
	`
        ALTER TABLE interview_sessions ADD COLUMN pace REAL NOT NULL DEFAULT 0.5;
        ALTER TABLE interview_sessions ADD COLUMN difficulty REAL NOT NULL DEFAULT 0.5;
        `,
	// r43b（迁移 #61，2026-11-20）：LLM 解析（us_resume_1.0）——
	//   - parse_json：模型 sections + 服务端 warnings（供 iOS 解析页/复看）；
	//   - text_hash：解析即建快照的去重键（同账号同文本仅 1 个快照，不写 resume_history）。
	// 学生表（student_resume_snapshots）由 studentresume.EnsureSchema 幂等补列——
	// 该表在 store 迁移之后才创建，不能放进本迁移。
	`
        ALTER TABLE resume_snapshots ADD COLUMN parse_json TEXT NOT NULL DEFAULT '{}';
        ALTER TABLE resume_snapshots ADD COLUMN text_hash TEXT NOT NULL DEFAULT '';
        CREATE INDEX IF NOT EXISTS idx_resume_snap_hash ON resume_snapshots(account_id, text_hash);
        `,
	// r43b（迁移 #62）：评审幂等键——同 (account_id, idempotency_key) 只建一个 run、只扣一次额度；
	// 空 key 不参与唯一约束（partial unique index，SQLite/PG 同语法）。学生表由
	// studentresume.EnsureSchema 同形补列（该表在 store 迁移之后创建）。
	`
        ALTER TABLE review_runs ADD COLUMN idempotency_key TEXT NOT NULL DEFAULT '';
        CREATE UNIQUE INDEX IF NOT EXISTS idx_review_idem ON review_runs(account_id, idempotency_key) WHERE idempotency_key<>'';
        `,
	// r45a（迁移 #63）：随手记「问教练」v2 —— 一条 brag 一个 thread，多版本（最多保留 3 版）。
	//   - threads：note_id = work_events.id（UNIQUE(account_id,note_id)）；
	//   - versions：source=ai|user|legacy；input_json/output_json/edited_text；idem_key 幂等防重复扣；
	//   - 旧 notes_coach_cards 保留（兼容读 + 双写），计数改按 versions(source='ai'/'legacy')。
	// 只加表：不改 notes_coach_cards / work_events。
	`
        CREATE TABLE IF NOT EXISTS brag_coach_threads (
                id              TEXT PRIMARY KEY,
                account_id      TEXT NOT NULL,
                note_id         TEXT NOT NULL,
                current_version INTEGER NOT NULL DEFAULT 0,
                created_at      TEXT NOT NULL,
                updated_at      TEXT NOT NULL,
                UNIQUE(account_id, note_id)
        );
        CREATE INDEX IF NOT EXISTS idx_bct_account ON brag_coach_threads(account_id, updated_at DESC);

        CREATE TABLE IF NOT EXISTS brag_coach_versions (
                id             TEXT PRIMARY KEY,
                thread_id      TEXT NOT NULL,
                account_id     TEXT NOT NULL,
                note_id        TEXT NOT NULL,
                version        INTEGER NOT NULL,
                source         TEXT NOT NULL DEFAULT 'ai',   -- ai | user | legacy
                input_json     TEXT NOT NULL DEFAULT '{}',
                output_json    TEXT NOT NULL DEFAULT '{}',
                edited_text    TEXT NOT NULL DEFAULT '',
                idem_key       TEXT NOT NULL DEFAULT '',
                prompt_version TEXT NOT NULL DEFAULT '',
                model          TEXT NOT NULL DEFAULT '',
                status         TEXT NOT NULL DEFAULT 'done',
                created_at     TEXT NOT NULL,
                UNIQUE(thread_id, version)
        );
        CREATE INDEX IF NOT EXISTS idx_bcv_account_created ON brag_coach_versions(account_id, created_at);
        CREATE INDEX IF NOT EXISTS idx_bcv_note ON brag_coach_versions(account_id, note_id, version DESC);
        CREATE UNIQUE INDEX IF NOT EXISTS idx_bcv_idem ON brag_coach_versions(account_id, idem_key) WHERE idem_key<>'';
        `,
	// r45a-fix（迁移 #64）：3 版保留改为「v1 + latest + latest 的输入版本」。
	//   - AI 版本记录 input_version_id（命中 user 编辑版 → 该 user 版；否则 latest AI 版）；
	//   - 裁剪不再按 latest-1，避免把用户编辑版（真正的下一轮输入）裁掉。
	`
        ALTER TABLE brag_coach_versions ADD COLUMN input_version_id TEXT NOT NULL DEFAULT '';
        `,
	// r45b（迁移 #65）：简历个人信息补列——解析 contact 的 email/phone/work_authorization 可回填；
	// 旧数据不影响（GetProfile 会从 contacts_json 兜底推导 email/phone）。
	`
        ALTER TABLE resume_profiles ADD COLUMN email TEXT NOT NULL DEFAULT '';
        ALTER TABLE resume_profiles ADD COLUMN phone TEXT NOT NULL DEFAULT '';
        ALTER TABLE resume_profiles ADD COLUMN work_authorization TEXT NOT NULL DEFAULT '';
        `,
	// r45e（迁移 #66）：投递版 1+1 独立运行表——只读 master（resume_history/rewrite p2_output_json），
	// 输出存本表，不写/不覆盖 master；失败退款（FeatureTailor）。
	`
        CREATE TABLE IF NOT EXISTS tailor_runs (
                id             TEXT PRIMARY KEY,
                account_id     TEXT NOT NULL,
                history_id     TEXT NOT NULL DEFAULT '',
                review_id      TEXT NOT NULL DEFAULT '',
                jd             TEXT NOT NULL DEFAULT '',
                company        TEXT NOT NULL DEFAULT '',
                position       TEXT NOT NULL DEFAULT '',
                status         TEXT NOT NULL DEFAULT 'queued',
                output_json    TEXT NOT NULL DEFAULT '',
                dropped_json   TEXT NOT NULL DEFAULT '[]',
                page_estimate  INTEGER NOT NULL DEFAULT 0,
                template_id    TEXT NOT NULL DEFAULT 'ats_classic',
                error          TEXT NOT NULL DEFAULT '',
                prompt_version TEXT NOT NULL DEFAULT '',
                model          TEXT NOT NULL DEFAULT '',
                created_at     TEXT NOT NULL,
                updated_at     TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_tailor_account_history ON tailor_runs(account_id, history_id, created_at DESC);
        CREATE INDEX IF NOT EXISTS idx_tailor_account_status ON tailor_runs(account_id, status, created_at DESC);
        `,
	// r46a（迁移 #67）：失败可观测——人类可读短句（error）+ 稳定错误码（error_code）+ 技术详情（error_detail）分离。
	// review/rewrite 各加两列；旧行默认空串。
	`
        ALTER TABLE review_runs  ADD COLUMN error_code   TEXT NOT NULL DEFAULT '';
        ALTER TABLE review_runs  ADD COLUMN error_detail TEXT NOT NULL DEFAULT '';
        ALTER TABLE rewrite_runs ADD COLUMN error_code   TEXT NOT NULL DEFAULT '';
        ALTER TABLE rewrite_runs ADD COLUMN error_detail TEXT NOT NULL DEFAULT '';
        `,
	// r46b（迁移 #68）：邀请码按权益 SKU/渠道——每条码可选 catalog.skus 的 SKU，并记录 channel/campaign。
	// sku_id 为空 = 旧 gray 兼容路径（行为完全不变）。
	`
        ALTER TABLE invite_codes ADD COLUMN sku_id   TEXT NOT NULL DEFAULT '';
        ALTER TABLE invite_codes ADD COLUMN channel  TEXT NOT NULL DEFAULT '';
        ALTER TABLE invite_codes ADD COLUMN campaign TEXT NOT NULL DEFAULT '';
        `,
	// r47a（迁移 #69）：投递版支持学生线——tailor_runs.line 区分 professional/student。
	// 学生线 master 读 student_resume_history.resume_json；不读/不改普通 resume_history。
	`
        ALTER TABLE tailor_runs ADD COLUMN line TEXT NOT NULL DEFAULT 'professional';
        `,
	// r49（迁移 #70）：邀请码批次化——不同批次绑定不同 SKU/渠道/权益快照；旧码 batch_id 为空。
	`
        CREATE TABLE IF NOT EXISTS invite_batches (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL DEFAULT '',
                sku_id TEXT NOT NULL DEFAULT '',
                channel TEXT NOT NULL DEFAULT '',
                campaign TEXT NOT NULL DEFAULT '',
                days INTEGER NOT NULL DEFAULT 0,
                grants_json TEXT NOT NULL DEFAULT '{}',
                note TEXT NOT NULL DEFAULT '',
                active INTEGER NOT NULL DEFAULT 1,
                created_by TEXT NOT NULL DEFAULT 'admin',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_invite_batch_created ON invite_batches(created_at DESC);
        ALTER TABLE invite_codes ADD COLUMN batch_id TEXT NOT NULL DEFAULT '';
        CREATE INDEX IF NOT EXISTS idx_invite_code_batch ON invite_codes(batch_id);
        `,
	// r54（迁移 #71）：Brag 批量 digest（30 条一次 LLM）。
	`
        CREATE TABLE IF NOT EXISTS brag_digests (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                seq INTEGER NOT NULL DEFAULT 0,
                status TEXT NOT NULL DEFAULT 'queued',
                quota_counted INTEGER NOT NULL DEFAULT 0,
                note_count INTEGER NOT NULL DEFAULT 0,
                note_ids_json TEXT NOT NULL DEFAULT '[]',
                notes_json TEXT NOT NULL DEFAULT '[]',
                overall_json TEXT NOT NULL DEFAULT '{}',
                prompt_version TEXT NOT NULL DEFAULT '',
                model TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                completed_at TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_brag_digests_account ON brag_digests(account_id, status, created_at DESC);
        CREATE TABLE IF NOT EXISTS brag_digest_notes (
                digest_id TEXT NOT NULL,
                note_id TEXT NOT NULL,
                coach_version_id TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                PRIMARY KEY(digest_id, note_id)
        );
        CREATE INDEX IF NOT EXISTS idx_brag_digest_notes_note ON brag_digest_notes(note_id);
        `,
	// r68（迁移 #72）：页数自适应/压缩兜底可观测——目标页与压缩结果直接落在 rewrite_runs，
	// 便于后台/审计按列查询（validation_json 仍保留完整明细）。
	`
        ALTER TABLE rewrite_runs ADD COLUMN condense_attempts     INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE rewrite_runs ADD COLUMN condense_ratio        REAL NOT NULL DEFAULT 0;
        ALTER TABLE rewrite_runs ADD COLUMN condensed_history_id  TEXT NOT NULL DEFAULT '';
        `,
	// r69（迁移 #73）：面试沉默超时 / 开始即扣可观测 / 结束原因。
	//   last_activity_at 由建场/作答/音频/心跳刷新；后台 sweeper 超过 idle 窗口即按弃场出报告。
	//   quota_counted=1 表示本场已在 Create 扣过权益（开始即扣、不退）。
	//   ended_reason: completed | idle_timeout | abandoned | expired（报告与会话都可见）。
	`
        ALTER TABLE interview_sessions ADD COLUMN last_activity_at TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN ended_reason TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN quota_counted INTEGER NOT NULL DEFAULT 0;
        CREATE INDEX IF NOT EXISTS idx_iv_sessions_activity ON interview_sessions(state, last_activity_at);
        `,
	// r70（迁移 #74）：注册闭环（先验证邮箱再设用户名+强密码）。
	//   accounts.username：唯一、lower、3-24、字母数字下划线；旧账号为空串（部分唯一索引允许多个空串）。
	//   accounts.email_verified_at：老的有密码账号按 created_at 回填（不锁死存量用户）；
	//   设备号/SIWA 账号 pass_hash 为空，不受「未验证」业务闸影响。
	//   email_verifications：6 位数字码、10 分钟有效、错 5 次作废、同一码只能用一次（consumed_at）。
	`
        ALTER TABLE accounts ADD COLUMN username TEXT NOT NULL DEFAULT '';
        ALTER TABLE accounts ADD COLUMN email_verified_at TEXT NOT NULL DEFAULT '';
        CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_username_lower ON accounts(lower(username)) WHERE username <> '';
        UPDATE accounts SET email_verified_at = created_at WHERE pass_hash <> '' AND email_verified_at = '';
        CREATE TABLE IF NOT EXISTS email_verifications (
                email       TEXT NOT NULL,
                code_hash   TEXT NOT NULL,
                purpose     TEXT NOT NULL,
                expires_at  TEXT NOT NULL,
                attempts    INTEGER NOT NULL DEFAULT 0,
                created_at  TEXT NOT NULL,
                consumed_at TEXT NOT NULL DEFAULT '',
                PRIMARY KEY(email, purpose)
        );
        CREATE INDEX IF NOT EXISTS idx_email_verifications_created ON email_verifications(created_at);
        `,
	// r71（迁移 #75）：IAP（StoreKit 2）交易账本——纯新增表。
	//   transaction_id 唯一 = 同一笔 Apple 交易只发一次权益（服务端二次幂等；
	//   payment_orders 的外部幂等键同时兜底）。raw_json 保留验签后的交易摘要便于审计。
	`
        CREATE TABLE IF NOT EXISTS iap_transactions (
                transaction_id          TEXT PRIMARY KEY,
                original_transaction_id TEXT NOT NULL DEFAULT '',
                account_id              TEXT NOT NULL,
                product_id              TEXT NOT NULL,
                sku                     TEXT NOT NULL,
                environment             TEXT NOT NULL DEFAULT '',
                purchase_date_ms        INTEGER NOT NULL DEFAULT 0,
                expires_date_ms         INTEGER NOT NULL DEFAULT 0,
                verified                INTEGER NOT NULL DEFAULT 0,
                revoked                 INTEGER NOT NULL DEFAULT 0,
                raw_json                TEXT NOT NULL DEFAULT '',
                created_at              TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_iap_tx_account ON iap_transactions(account_id, created_at);
        CREATE INDEX IF NOT EXISTS idx_iap_tx_original ON iap_transactions(original_transaction_id);
        `,
	// r72（迁移 #76）：面试权益半次单位 + 轮次/追问档位/题位/难度字段。
	//   钱包只翻倍面试相关 kind（review/brag 等其它钱包保持原单位，避免波及其它链路）。
	//   旧余额 1 次 → 2 单位；之后扣减 2/3/4 单位（基本/温和/严厉）。
	`
        UPDATE quota_wallets SET balance=balance*2, cap=cap*2
          WHERE kind IN ('interview_full','interview_quick','interview_full_free','interview_quick_free','interview_pack');
        ALTER TABLE interview_sessions ADD COLUMN round TEXT NOT NULL DEFAULT '';
        ALTER TABLE interview_sessions ADD COLUMN followup_tier TEXT NOT NULL DEFAULT 'gentle';
        ALTER TABLE interview_sessions ADD COLUMN planned_questions INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE interview_sessions ADD COLUMN credits_units INTEGER NOT NULL DEFAULT 0;
        ALTER TABLE interview_turns ADD COLUMN difficulty DOUBLE PRECISION NOT NULL DEFAULT 0;
        `,
	// r72（迁移 #77）：面试题库（按简历版本 + 轮次 + 岗位懒生成；每题最多用 2 次）。
	`
        CREATE TABLE IF NOT EXISTS interview_question_bank (
                id                TEXT PRIMARY KEY,
                account_id        TEXT NOT NULL,
                resume_history_id TEXT NOT NULL,
                round             TEXT NOT NULL,
                position          TEXT NOT NULL,
                question          TEXT NOT NULL,
                dimension         TEXT NOT NULL DEFAULT '',
                difficulty        DOUBLE PRECISION NOT NULL DEFAULT 0,
                intent            TEXT NOT NULL DEFAULT '',
                followup_hint     TEXT NOT NULL DEFAULT '',
                usage_count       INTEGER NOT NULL DEFAULT 0,
                last_used_at      TEXT NOT NULL DEFAULT '',
                generated_at      TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_iqb_lookup ON interview_question_bank(account_id, resume_history_id, round, position);
        `,
	// r72（迁移 #78）：题目语言（zh/en）——由简历/岗位 CJK 占比决定，报告与 TTS 音色跟随。
	`
        ALTER TABLE interview_sessions ADD COLUMN question_language TEXT NOT NULL DEFAULT '';
        `,
	// r72（迁移 #79）：岗位抓取 last_seen_at——连续 stale_days 天未出现才下架。
	`
        ALTER TABLE job_postings ADD COLUMN last_seen_at TEXT NOT NULL DEFAULT '';
        UPDATE job_postings SET last_seen_at=fetched_at WHERE last_seen_at='';
        `,
	// r72（迁移 #80）：账号级方向卡（≤5，唯一 account+direction）。
	`
        CREATE TABLE IF NOT EXISTS jobs_direction_cards (
                account_id TEXT NOT NULL,
                direction  TEXT NOT NULL,
                position   INTEGER NOT NULL DEFAULT 0,
                suggested  INTEGER NOT NULL DEFAULT 0,
                created_at TEXT NOT NULL,
                PRIMARY KEY(account_id, direction)
        );
        CREATE INDEX IF NOT EXISTS idx_jdc_account ON jobs_direction_cards(account_id, position);
        `,
	// r72（迁移 #81）：自动收录公司候选池。
	`
        CREATE TABLE IF NOT EXISTS job_company_candidates (
                id           TEXT PRIMARY KEY,
                name         TEXT NOT NULL,
                ats          TEXT NOT NULL DEFAULT '',
                token        TEXT NOT NULL DEFAULT '',
                source       TEXT NOT NULL DEFAULT '',
                status       TEXT NOT NULL DEFAULT 'pending',
                probe_result TEXT NOT NULL DEFAULT '',
                job_count    INTEGER NOT NULL DEFAULT 0,
                created_at   TEXT NOT NULL,
                updated_at   TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_jcc_status ON job_company_candidates(status, created_at);
        `,
	// r72（迁移 #82）：方向卡筛选项 + 推送开关 + 新岗位计数水位。
	`
        ALTER TABLE jobs_direction_cards ADD COLUMN company_filter TEXT NOT NULL DEFAULT '';
        ALTER TABLE jobs_direction_cards ADD COLUMN position_filter TEXT NOT NULL DEFAULT '';
        ALTER TABLE jobs_direction_cards ADD COLUMN push_enabled INTEGER NOT NULL DEFAULT 1;
        ALTER TABLE jobs_direction_cards ADD COLUMN last_seen_job_at TEXT NOT NULL DEFAULT '';
        `,
	// r72（迁移 #83）：候选探测重试计数 + 岗位审核白名单。
	`
        ALTER TABLE job_company_candidates ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
        CREATE TABLE IF NOT EXISTS job_moderation_whitelist (
                company    TEXT PRIMARY KEY,
                created_at TEXT NOT NULL
        );
        `,
	// r72（迁移 #84）：按方向批量投递——主简历、岗位变体、投递记录、批次。
	`
        CREATE TABLE IF NOT EXISTS direction_masters (
                account_id        TEXT NOT NULL,
                direction         TEXT NOT NULL,
                master_history_id TEXT NOT NULL,
                set_at            TEXT NOT NULL,
                PRIMARY KEY(account_id, direction)
        );
        ALTER TABLE variant_runs ADD COLUMN job_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE variant_runs ADD COLUMN retry_count INTEGER NOT NULL DEFAULT 0;
        CREATE UNIQUE INDEX IF NOT EXISTS idx_variant_job ON variant_runs(account_id, job_id) WHERE job_id != '';
        CREATE TABLE IF NOT EXISTS job_applications (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                job_id TEXT NOT NULL,
                direction TEXT NOT NULL DEFAULT '',
                master_history_id TEXT NOT NULL DEFAULT '',
                variant_run_id TEXT NOT NULL DEFAULT '',
                status TEXT NOT NULL DEFAULT 'todo',
                applied_at TEXT NOT NULL DEFAULT '',
                note TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL,
                UNIQUE(account_id, job_id)
        );
        CREATE INDEX IF NOT EXISTS idx_job_app_status ON job_applications(account_id, status, updated_at DESC);
        CREATE TABLE IF NOT EXISTS job_batches (
                id TEXT PRIMARY KEY,
                account_id TEXT NOT NULL,
                direction TEXT NOT NULL,
                job_ids_json TEXT NOT NULL DEFAULT '[]',
                items_json TEXT NOT NULL DEFAULT '[]',
                status TEXT NOT NULL DEFAULT 'queued',
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL,
                started_at TEXT NOT NULL DEFAULT '',
                finished_at TEXT NOT NULL DEFAULT ''
        );
        CREATE INDEX IF NOT EXISTS idx_job_batches_account ON job_batches(account_id, status, created_at);
        `,
	// r72（迁移 #85）：岗位方向标签（关键词分类，查询走索引，替代 LIKE 慢查询）。
	`
        CREATE TABLE IF NOT EXISTS job_direction_tags (
                job_id TEXT NOT NULL,
                tag    TEXT NOT NULL,
                PRIMARY KEY(job_id, tag)
        );
        CREATE INDEX IF NOT EXISTS idx_jdt_tag_job ON job_direction_tags(tag, job_id);
        `,
	// r72（迁移 #86）：每个账号首次快面报告免费标记。
	`
        ALTER TABLE interview_reports ADD COLUMN free_first_quick INTEGER NOT NULL DEFAULT 0;
        `, // v87：岗位美国地点预计算（首页混排/美国过滤走索引）。
	`
        ALTER TABLE job_postings ADD COLUMN is_us INTEGER NOT NULL DEFAULT 0;
        UPDATE job_postings SET is_us=1 WHERE lower(location) LIKE '%united states%' OR lower(location) LIKE '%usa%' OR lower(location) LIKE '%u.s.%' OR lower(location) LIKE '%remote - us%' OR lower(location) LIKE '%remote (us)%' OR lower(location) LIKE '%remote in us%' OR lower(location) LIKE '%, us%' OR lower(location) LIKE '% us /%' OR lower(location) LIKE 'us%' OR lower(location) LIKE '%, al%' OR lower(location) LIKE '%, ak%' OR lower(location) LIKE '%, az%' OR lower(location) LIKE '%, ar%' OR lower(location) LIKE '%, ca%' OR lower(location) LIKE '%, co%' OR lower(location) LIKE '%, ct%' OR lower(location) LIKE '%, de%' OR lower(location) LIKE '%, fl%' OR lower(location) LIKE '%, ga%' OR lower(location) LIKE '%, hi%' OR lower(location) LIKE '%, id%' OR lower(location) LIKE '%, il%' OR lower(location) LIKE '%, in%' OR lower(location) LIKE '%, ia%' OR lower(location) LIKE '%, ks%' OR lower(location) LIKE '%, ky%' OR lower(location) LIKE '%, la%' OR lower(location) LIKE '%, me%' OR lower(location) LIKE '%, md%' OR lower(location) LIKE '%, ma%' OR lower(location) LIKE '%, mi%' OR lower(location) LIKE '%, mn%' OR lower(location) LIKE '%, ms%' OR lower(location) LIKE '%, mo%' OR lower(location) LIKE '%, mt%' OR lower(location) LIKE '%, ne%' OR lower(location) LIKE '%, nv%' OR lower(location) LIKE '%, nh%' OR lower(location) LIKE '%, nj%' OR lower(location) LIKE '%, nm%' OR lower(location) LIKE '%, ny%' OR lower(location) LIKE '%, nc%' OR lower(location) LIKE '%, nd%' OR lower(location) LIKE '%, oh%' OR lower(location) LIKE '%, ok%' OR lower(location) LIKE '%, or%' OR lower(location) LIKE '%, pa%' OR lower(location) LIKE '%, ri%' OR lower(location) LIKE '%, sc%' OR lower(location) LIKE '%, sd%' OR lower(location) LIKE '%, tn%' OR lower(location) LIKE '%, tx%' OR lower(location) LIKE '%, ut%' OR lower(location) LIKE '%, vt%' OR lower(location) LIKE '%, va%' OR lower(location) LIKE '%, wa%' OR lower(location) LIKE '%, wv%' OR lower(location) LIKE '%, wi%' OR lower(location) LIKE '%, wy%' OR lower(location) LIKE '%, dc%';
        CREATE INDEX IF NOT EXISTS idx_job_us_posted ON job_postings(active, is_us, posted_at DESC);
        `,
	// v88：修正美国地点判定边界（v87 的 '%, ne' 误匹配 Netherlands 等）。
	`
        UPDATE job_postings SET is_us=0;
        UPDATE job_postings SET is_us=1 WHERE lower(location) LIKE '%united states%' OR lower(location) LIKE '%usa%' OR lower(location) LIKE '%u.s.%' OR lower(location) LIKE '%remote - us%' OR lower(location) LIKE '%remote (us)%' OR lower(location) LIKE '%remote in us%' OR lower(location) LIKE '%remote, us%' OR lower(location) LIKE '%remote - usa%' OR (lower(location) LIKE '%, al' OR lower(location) LIKE '%, al %' OR lower(location) LIKE '%, al,%' OR lower(location) LIKE '%, ak' OR lower(location) LIKE '%, ak %' OR lower(location) LIKE '%, ak,%' OR lower(location) LIKE '%, az' OR lower(location) LIKE '%, az %' OR lower(location) LIKE '%, az,%' OR lower(location) LIKE '%, ar' OR lower(location) LIKE '%, ar %' OR lower(location) LIKE '%, ar,%' OR lower(location) LIKE '%, ca' OR lower(location) LIKE '%, ca %' OR lower(location) LIKE '%, ca,%' OR lower(location) LIKE '%, co' OR lower(location) LIKE '%, co %' OR lower(location) LIKE '%, co,%' OR lower(location) LIKE '%, ct' OR lower(location) LIKE '%, ct %' OR lower(location) LIKE '%, ct,%' OR lower(location) LIKE '%, de' OR lower(location) LIKE '%, de %' OR lower(location) LIKE '%, de,%' OR lower(location) LIKE '%, fl' OR lower(location) LIKE '%, fl %' OR lower(location) LIKE '%, fl,%' OR lower(location) LIKE '%, ga' OR lower(location) LIKE '%, ga %' OR lower(location) LIKE '%, ga,%' OR lower(location) LIKE '%, hi' OR lower(location) LIKE '%, hi %' OR lower(location) LIKE '%, hi,%' OR lower(location) LIKE '%, id' OR lower(location) LIKE '%, id %' OR lower(location) LIKE '%, id,%' OR lower(location) LIKE '%, il' OR lower(location) LIKE '%, il %' OR lower(location) LIKE '%, il,%' OR lower(location) LIKE '%, in' OR lower(location) LIKE '%, in %' OR lower(location) LIKE '%, in,%' OR lower(location) LIKE '%, ia' OR lower(location) LIKE '%, ia %' OR lower(location) LIKE '%, ia,%' OR lower(location) LIKE '%, ks' OR lower(location) LIKE '%, ks %' OR lower(location) LIKE '%, ks,%' OR lower(location) LIKE '%, ky' OR lower(location) LIKE '%, ky %' OR lower(location) LIKE '%, ky,%' OR lower(location) LIKE '%, la' OR lower(location) LIKE '%, la %' OR lower(location) LIKE '%, la,%' OR lower(location) LIKE '%, me' OR lower(location) LIKE '%, me %' OR lower(location) LIKE '%, me,%' OR lower(location) LIKE '%, md' OR lower(location) LIKE '%, md %' OR lower(location) LIKE '%, md,%' OR lower(location) LIKE '%, ma' OR lower(location) LIKE '%, ma %' OR lower(location) LIKE '%, ma,%' OR lower(location) LIKE '%, mi' OR lower(location) LIKE '%, mi %' OR lower(location) LIKE '%, mi,%' OR lower(location) LIKE '%, mn' OR lower(location) LIKE '%, mn %' OR lower(location) LIKE '%, mn,%' OR lower(location) LIKE '%, ms' OR lower(location) LIKE '%, ms %' OR lower(location) LIKE '%, ms,%' OR lower(location) LIKE '%, mo' OR lower(location) LIKE '%, mo %' OR lower(location) LIKE '%, mo,%' OR lower(location) LIKE '%, mt' OR lower(location) LIKE '%, mt %' OR lower(location) LIKE '%, mt,%' OR lower(location) LIKE '%, ne' OR lower(location) LIKE '%, ne %' OR lower(location) LIKE '%, ne,%' OR lower(location) LIKE '%, nv' OR lower(location) LIKE '%, nv %' OR lower(location) LIKE '%, nv,%' OR lower(location) LIKE '%, nh' OR lower(location) LIKE '%, nh %' OR lower(location) LIKE '%, nh,%' OR lower(location) LIKE '%, nj' OR lower(location) LIKE '%, nj %' OR lower(location) LIKE '%, nj,%' OR lower(location) LIKE '%, nm' OR lower(location) LIKE '%, nm %' OR lower(location) LIKE '%, nm,%' OR lower(location) LIKE '%, ny' OR lower(location) LIKE '%, ny %' OR lower(location) LIKE '%, ny,%' OR lower(location) LIKE '%, nc' OR lower(location) LIKE '%, nc %' OR lower(location) LIKE '%, nc,%' OR lower(location) LIKE '%, nd' OR lower(location) LIKE '%, nd %' OR lower(location) LIKE '%, nd,%' OR lower(location) LIKE '%, oh' OR lower(location) LIKE '%, oh %' OR lower(location) LIKE '%, oh,%' OR lower(location) LIKE '%, ok' OR lower(location) LIKE '%, ok %' OR lower(location) LIKE '%, ok,%' OR lower(location) LIKE '%, or' OR lower(location) LIKE '%, or %' OR lower(location) LIKE '%, or,%' OR lower(location) LIKE '%, pa' OR lower(location) LIKE '%, pa %' OR lower(location) LIKE '%, pa,%' OR lower(location) LIKE '%, ri' OR lower(location) LIKE '%, ri %' OR lower(location) LIKE '%, ri,%' OR lower(location) LIKE '%, sc' OR lower(location) LIKE '%, sc %' OR lower(location) LIKE '%, sc,%' OR lower(location) LIKE '%, sd' OR lower(location) LIKE '%, sd %' OR lower(location) LIKE '%, sd,%' OR lower(location) LIKE '%, tn' OR lower(location) LIKE '%, tn %' OR lower(location) LIKE '%, tn,%' OR lower(location) LIKE '%, tx' OR lower(location) LIKE '%, tx %' OR lower(location) LIKE '%, tx,%' OR lower(location) LIKE '%, ut' OR lower(location) LIKE '%, ut %' OR lower(location) LIKE '%, ut,%' OR lower(location) LIKE '%, vt' OR lower(location) LIKE '%, vt %' OR lower(location) LIKE '%, vt,%' OR lower(location) LIKE '%, va' OR lower(location) LIKE '%, va %' OR lower(location) LIKE '%, va,%' OR lower(location) LIKE '%, wa' OR lower(location) LIKE '%, wa %' OR lower(location) LIKE '%, wa,%' OR lower(location) LIKE '%, wv' OR lower(location) LIKE '%, wv %' OR lower(location) LIKE '%, wv,%' OR lower(location) LIKE '%, wi' OR lower(location) LIKE '%, wi %' OR lower(location) LIKE '%, wi,%' OR lower(location) LIKE '%, wy' OR lower(location) LIKE '%, wy %' OR lower(location) LIKE '%, wy,%' OR lower(location) LIKE '%, dc' OR lower(location) LIKE '%, dc %' OR lower(location) LIKE '%, dc,%');
        `,
	// r72（迁移 #89）：岗位列表缓存（只存 ID + total；每页 10，最多 5 页）。
	`
        CREATE TABLE IF NOT EXISTS job_listing_cache (
                cache_key    TEXT NOT NULL,
                page         INTEGER NOT NULL,
                job_ids_json TEXT NOT NULL,
                total        INTEGER NOT NULL,
                computed_at  TEXT NOT NULL,
                PRIMARY KEY(cache_key, page)
        );
        `,
}

func (s *Store) migrate() error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var cur int
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&cur); err != nil {
		return err
	}
	for i := cur; i < len(migrations); i++ {
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration v%d: %w", i+1, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, datetime('now'))`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
