# v7.1 后端数据库连接池 / rows·tx 生命周期审计（r24 首页挂起根因）

- 日期：2026-11-17
- 范围：仅 `server/` 连接池、`rows`/`tx` 生命周期、SQLite/Postgres 同路径；不改产品功能、不改 iOS、不打包、不写 docs 正文。
- 结论：**根因是 `entitlements.Tier` 在 rows 未关闭时发起第二次 DB 查询，造成连接池自锁（不是泄漏后未 Close 的字面 leak）**。已在 `entitlements.Tier` 修复，并加了可稳定失败于旧代码的回归测试。SQLite / Postgres 压测均无挂起、无连接残留。

## 1. 现象与复现

### 1.1 复现命令

```bash
# 干净 SQLite 测试服务 + 300 请求 / 并发 12（默认）
bash qa/v71/repro_db_pool_hang.sh

# 目标压力：500 请求 / 并发 16
REQUESTS=500 CONCURRENCY=16 bash qa/v71/repro_db_pool_hang.sh
```

脚本会：临时目录建干净 DB → 启动 `cmd/pivotpath`（`PIVOTPATH_SEED=off`）→ 建设备账号 →
混合压测 `/api/home/status`、`/api/resume/history`、`/api/jobs`、`/api/invite/status`、
`/api/resume/profile` → 压测后探针 `/api/health`、`/api/auth/device`、`/api/home/status`；
失败时自动 `SIGQUIT` 抓 goroutine dump。

### 1.2 修复前（HEAD `3706d4a`）实测

- 200 次首页请求 / 并发 8：前 3 个 200（3–11ms），其余全部 8s 超时；此后永久挂起。
- `/api/health` 始终 200（不查 DB）。
- `/api/auth/device`、`/api/home/status` 永久无响应。
- 临时 `db.Stats()` 端点显示：`in_use=4 open=4 idle=0 max_open=4`，`in_use` 不回落。
- SIGQUIT 抓到的关键栈（4 个完全相同的持有者）：

```
database/sql.(*DB).conn                       sql.go:1374   ← 等第 2 条连接
database/sql.(*DB).QueryRow                   sql.go:1861
configcatalog.loadLegacyGraySKU               gray_sku.go:125
configcatalog.GraySKUCompatibleIDs            skus.go:430
entitlements.(*Service).Tier                  entitlements.go:138   ← 手中 rows 仍占用第 1 条连接
resume.(*Service).Tier / entitlements.Status  quota.go:34 / entitlements.go:1040
httpapi.(*Server).handleHomeStatusV71         resume_v71_routes.go:336–337
```

所有后续请求的栈：

```
database/sql.(*DB).conn
database/sql.(*DB).QueryRow
account.(*Service).Authenticate               account.go:375
httpapi.(*Server).requireAuth.func1           auth_routes.go:80
```

## 2. 根因（file:line）

`entitlements.Tier`（修复前 `server/internal/entitlements/entitlements.go:131–138`）：

1. `s.DB.Query("SELECT sku, expires_at FROM entitlements …")` 打开 `rows`，`defer rows.Close()`；
2. 但 `defer` 要到函数返回才执行；函数在循环前调用
   `configcatalog.GraySKUCompatibleIDs(s.DB)`（`skus.go:427/430` → `gray_sku.go:125` 的 `QueryRow`）；
3. 这条嵌套查询需要**第二条连接**，而当前 goroutine 的 rows 还占着第一条。

池上限：SQLite `SetMaxOpenConns(4)`（`store.go:104`），Postgres `10`（`postgres.go:94`）。
并发首页请求同时进入该窗口时，4 个请求各持 1 条连接、各等第 2 条连接 → 互相占满、永久等待。
没有 context timeout，没有自动恢复路径；所有后续请求在 `account.Authenticate` 等连接，表现为
「health 正常、auth/device 永久挂起」。

放大因素：`/api/home/status` 每请求调用 `Tier` **约 11 次**
（`resume.Tier` 1 次 + `Entitlements.Status` 2 次 + `inviteStatusPayload` 内 `Tier` 1 次 + 7×`Status`），
8 并发即足以稳定触发；这不是客户端问题，确定性 stub/真实客户端都会遇到。

> 说明：静态扫描里 `defer rows.Close()` 本身不是根因。`database/sql` 的 `Rows.Next()` 在读到 EOF
> 时会自动 Close；真正的危险是**rows 尚未耗尽/未关闭时又发起 DB 查询**（循环内嵌套，或循环后
> 仍持有 rows 就查库）。本审计按该口径区分「字面未 Close」与「持 rows 再查库」。

## 3. 修复（diff 摘要）

### 3.1 `server/internal/entitlements/entitlements.go`（根因修复）

- 新增 `activeEntitlements(accountID)`：只负责读 rows，函数返回前必定 `Close`；
- `Tier` 先拿到 `[]entRow`，rows 已关闭后，再调用 `configcatalog.GraySKUCompatibleIDs(s.DB)` 并做层级判定；
- tier 计算语义、优先级、过期/撤销过滤、SKU 前缀规则全部不变；
- 新增注释纪律：`rows` 未关闭时禁止再查库（SQLite 4 / PG 10 下会池自锁）。

### 3.2 `server/internal/entitlements/entitlements_test.go`（回归测试）

`TestTierNoNestedQueryWhileRowsOpen`：`MaxOpenConns(1)` + 5s 看门狗。
旧代码 5s 超时失败；新代码 0.15s 通过。用单连接把「持 rows 再查库」变成确定性失败，
不依赖并发时序。

### 3.3 `server/internal/jobs/search.go` + `search_pool_test.go`（同类加固）

- `Search` 在 scan 循环后、调用 `savedMap`/`LoadH1BAliases` 前**显式 `rows.Close()`**（defer 保留兜底）。
- 说明：当前 `Search` 循环会完整读到 EOF，`Rows.Next()` 到 EOF 会自动 Close，所以旧代码在本仓库
  现有数据下不一定复现；该修改防御未来在循环内提前 `return/break`，并让生命周期显式化。
- `TestSearchClosesRowsBeforeNestedQuery`：3 条 `job_postings` + `MaxOpenConns(1)` + C=4 + 5s 看门狗。
  该测试在旧/新代码均通过（符合上面的自动 Close 语义），作为后续重构的护栏。

### 3.4 未改（按约定）

- 临时 pprof / dbstats 调试端点已删除；`server/cmd/pivotpath/main.go` 恢复零 diff。
- 未改 `deepdig/prior.go`（见剩余风险；该文件正由 r25 其他 agent 修改，避免冲突）。
- 未调整 `MaxOpenConns` / `MaxIdleConns` / `busy_timeout`。

## 4. 压测结果

环境：本机 macOS / Go 1.27.3；SQLite 单文件 + WAL；本地 Postgres 55432（`MaxOpenConns=10`）。
延迟是本地开发机数字，不代表线上。

| 场景 | 请求 | 并发 | 结果 | p50 / p95 / max | 池状态 |
|---|---:|---:|---|---|---|
| 旧代码 SQLite `/api/home/status` | 200 | 8 | 前 3 个 200，其余超时挂起 | — | `in_use=4` 不回落 |
| 新代码 SQLite 混合（无数据） | 3×500 | 16 | 1500/1500 | 3–4 / 15–20 / 46ms | 压测后 `in_use=0`，`open=2` |
| 新代码 SQLite 混合（5 岗位 + 3 收藏 + 3 历史版本） | 2×500 | 16 | 1000/1000 | 4–5 / 18–20 / 40ms | 无挂起，探针全 200 |
| 新代码 Postgres 混合（无数据） | 3×500 | 16 | 1500/1500 | 7–11 / 46–98 / 148ms | `in_use=0`，5 idle |
| 新代码 Postgres 混合（4 岗位 + 3 收藏 + 3 历史版本） | 2×500 | 16 | 1000/1000 | 8–9 / 54–73 / 118ms | `in_use=0`，5 idle |

每次压测后探针：`/api/health`、`/api/auth/device`、`/api/home/status` 均 200，无永久挂起。
Postgres 结束时 `pg_stat_activity` 仅 5 个 idle + 1 个 psql 自身，无残留 active 业务连接。

## 5. 测试

- `go test ./...`：全绿（exit 0，含 `internal/resume`；r25 其他 agent 的中间态失败已由对方修复）。
- `go test ./... -count=1`：全绿（最终干净跑，见本轮日志）。
- 重点包：`entitlements`、`jobs`、`httpapi`、`deepdig`、`store` 均通过。
- 旧代码回归验证：`TestTierNoNestedQueryWhileRowsOpen` 在旧 `Tier` 上 5s 失败、新代码通过。

## 6. 剩余风险 / 后续

1. **`deepdig.ResumeHistory` 同类风险（未修，按约定留给后续）**
   `prior.go` 当前 `ResumeHistory`（约 316 行起）在 `for rows.Next()` 循环内对
   `position`/`direction_id` 为空的行调用 `deriveResumeMeta` 并 `UPDATE resume_history`。
   旧数据若存在空岗位/方向的行，并发 `/api/resume/history` 会复现同类池自锁。
   本轮因 `prior.go` 正被 r25 其他 agent 修改而未改；建议后续单独修复（先收集 rows 再回填）。
2. **其他包的静态候选（未批量改）**
   审计脚本在 `commerce`、`growth`、`interview`、`ops`、`school`、`student`、`cfgver`、
   `contentintel`、`directions`、`httpapi/v51_routes.go`、`deepdig` 等发现「rows 活跃窗口内
   再次查库」的候选点。多数发生在循环结束之后（`Rows.Next()` 到 EOF 已自动 Close），风险低；
   **循环内嵌套**才是高危。建议后续按同一纪律逐个人工确认，不在本轮扩大改动面。
   典型候选：`commerce.go:490`、`growth.go:443`、`interview.go:822`、`ops.go:102`、
   `school.go:363`、`student/record.go:104`、`cfgver.go:198`、`deepdig/deepdig.go:1039`、
   `deepdig/interact.go:418`、`deepdig/deepdig.go:325`（启动期 `Exec` 嵌在 rows 循环内）。
3. **SQLite 单写者 / 部署并发**
   WAL + `_txlock=immediate` + `busy_timeout(5000)` 下写事务串行；池 4 只适合本地/单实例。
   多副本共享同一 SQLite 文件不受支持；ACA 生产走 Postgres（池 10）仍需注意 Neon PgBouncer
   事务池与长事务。首页状态条每请求约 35 条短查询（Tier 重复调用是历史设计），高并发下会出现
   排队等待（本地 1500 请求累计 wait 4.2s，但无泄漏）；本审计未改查询次数/缓存语义。
4. **无 DB context timeout**
   目前 handler 的 DB 调用基本无 `context.WithTimeout`；本次没有用超时掩盖泄漏。
   若后续要防「单条慢查询占死连接」，建议在请求层加短超时并区分错误，不要只调大池。

## 7. 变更文件

- `server/internal/entitlements/entitlements.go`（根因修复）
- `server/internal/entitlements/entitlements_test.go`（回归测试）
- `server/internal/jobs/search.go`（同类加固：显式 Close）
- `server/internal/jobs/search_pool_test.go`（并发回归护栏）
- `qa/v71/db_pool_soak.py`（混合压测/探针，退出码可用）
- `qa/v71/repro_db_pool_hang.sh`（干净 SQLite 一键复现/回归，失败自动 SIGQUIT）
- `qa/v71/db-pool-audit.md`（本报告）
