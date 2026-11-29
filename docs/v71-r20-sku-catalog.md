# v7.1 r20 · 统一 SKU 产品目录（订阅 / 单次包 / 邀请制）

- 日期：2026-11-17（r20）
- 主题：所有产品 SKU 从一套可配置目录生成；Admin 可增/改/复制/停用/排序；
  改价格/权益/周期后 App 不用发版；灰度 `gray_invite` 纳入同一结构。
- 范围：只改 **server** + 必要的 **iOS `PaywallView.swift`**；不改 Home / ReviewFlow / Info.plist，
  不新增表、不改 schema，不打包（父 agent 统一打 r20）。
- 结论：**目录/购买/消费/Admin/iOS 全部跑通**；`feature.payments=false` 仍 403 邀请模式。

## 1. 数据模型（`config_items` key `catalog.skus`）

JSON 数组，每个元素：

```json
{
  "id": "std_monthly",
  "name": "标准会员 · 月付",
  "kind": "subscription|one_off|invite",
  "tier": "brag|standard|pack",
  "price": 19.99,
  "currency": "USD",
  "period_days": 30,
  "store_product_id": "com.pivotpath.std.monthly",
  "intro_price": 0,
  "active": true,
  "sort": 10,
  "badge": "",
  "description": "...",
  "grants": {"review":3,"generate":3,"align":2,"diag":1,"direction":1,"coach":10,"organize":1}
}
```

默认种子（9 个，顺序 = sort）：

| sort | id | kind | tier | 价格/周期 | 主要 grants |
|---:|---|---|---|---|---|
| 10 | `brag_monthly` | subscription | brag | $3.99 / 30 天 | align 1、diag 1、coach 50/日 10、organize 1 |
| 20 | `brag_intro_first_month` | subscription | brag | $1.99 / 30 天 | 同 Brag 月付（首月体验） |
| 30 | `brag_annual` | subscription | brag | $29.99 / 365 天 | 同 Brag |
| 40 | `std_monthly` | subscription | standard | $19.99 / 30 天 | review 3、generate 3、align 2、diag 1、direction 1、coach 10、organize 1 |
| 50 | `std_quarterly` | subscription | standard | $39.99 / 90 天 | 同标准 |
| 60 | `std_annual` | subscription | standard | $99.99 / 365 天 | 同标准 |
| 70 | `interview_pack` | one_off | pack | $9.99 / 0 天 | interview 5 |
| 80 | `review_single` | one_off | pack | $9.99 / 0 天 | review 1 |
| 90 | `gray_invite` | invite | standard | $0 / 30 天 | 3/3/2/1/1/10/1 |

- 缺键/坏 JSON：运行时回退 `internal/configcatalog.DefaultCatalogSKUs()`（同样 9 个），付费墙不会打挂。
- `catalog.gray_sku` 保留兼容：邀请码/权益优先读 `catalog.skus` 中 `id=gray_invite`（其次任一
  `kind=invite`）；目录键缺失/坏 JSON 时才回退旧 `catalog.gray_sku`。两者冲突时新目录优先。
- 目录里没写的 invite grant 视为 0（显式“不含”），不回退到 `quota.std.*` 旧默认值；
  `gray_invite.active=false` 只停止新兑换，已激活邀请权益仍按 grants 生效（不回收）。

## 2. 校验（Admin 保存/预览 400）

- `id` 非空、唯一、`a-z/0-9/_`（1–64）；
- `kind` ∈ `subscription|one_off|invite`；`tier` ∈ `brag|standard|pack`；
- `price >= 0`、`intro_price >= 0`；`period_days >= 0`，订阅必须 `> 0`（invite/one_off 可 0）；
- `grants` 非负（键 `a-z/0-9/_`）；未知 grant 键保留并展示，不静默丢；
- `store_product_id` 非空时全局唯一（空可重复）；复制自动清空 store id，需运营填新商品 ID；
- 校验失败不落库、不写审计。

## 3. 后端

### 3.1 目录/购买

- `commerce.V71SKUs()`：读 `catalog.skus`，只返回 `active=true`，按 `sort` 升序；
  原来 6 个订阅的旧库回退路径保留（`pricing.*` 兼容别名仍可读，仅目录键缺失时）。
- `V71SKU(id)`：active 才可购买；`V71SKUAny(id)` 供购买端点识别归档项。
- `Includes`：由该 SKU 的 `grants` 生成（不再手写次数）；`includes_source` =
  `config_items:catalog.skus.grants`；`config_key` = `catalog.skus`。
- 订阅档 grants 用于付费墙权益文案；实际扣减仍按现有 `quota.<tier>.*`（不改变 r17 的配额模型）。
- one_off / invite 的 grants 是实际发放口径。

### 3.2 购买分派（`POST /api/purchase/mock`）

`feature.payments=false` 仍是统一第一道 403 `PAYMENTS_DISABLED`（与 r17 一致）。

| kind | 行为 |
|---|---|
| subscription | 原路径：`purchases` + `subscriptions` + `entitlements(source=mock)` + `ledger_entries`；金额/币种/周期来自目录 |
| one_off | `purchases` + `quota_wallets`（`review_pack` / `interview_pack` lifetime credit）+ `quota_ledger_entries`；**不写 subscriptions/entitlements**；可连续回购（不做 60s 去重，仍受 10 次/小时限流） |
| invite | 不售卖：400 `SKU_NOT_SELLABLE`；请走 `POST /api/invite/redeem` |

- `review_single` → `grants.review` 次 `review_pack`；`interview_pack` → `grants.interview` 次
  `interview_pack`。
- 归档（active=false）商品：付费墙不出现；购买 400 `SKU_UNKNOWN`（不会落到旧 SKU 路径）。
- 未新增表：复用 `config_items / purchases / quota_wallets / quota_ledger_entries / admin_audit`。

### 3.3 单次评审包消费

- `entitlements.ConsumeReview`：先走现有 `FeatureReview` 月/终身配额；额度为 0/用尽
  （`PAYWALL_REQUIRED`/`QUOTA_EXCEEDED`）时回退 `review_pack` lifetime credit。
- `review_runs.quota_counted`：`1` = 扣层级配额；`2` = 扣单次包。失败退款按该值分流
  （`Refund` vs `RefundReviewPack`，均幂等）。
- `GET /api/home/status` 增加 `review_pack_remaining`。
- 面试包：`GET /api/interview/pack` 与面试域 `interviewPackLeft` 的 total = 历史
  entitlements × 每包场次 + one_off credits；每包场次优先读目录 `interview_pack.grants.interview`
  （旧 interview 域硬编码 10 场已改为与 `/api/interview/pack`/目录同源 5 场）。

### 3.4 Admin API（Bearer admin token）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/skus` | 列表（含归档项）+ source（config_items/defaults/fallback）+ 付费墙投影 |
| POST | `/api/admin/skus` | 新建/复制（`copy_from`）；写 `admin_audit(action=sku_create)` |
| PUT | `/api/admin/skus/{id}` | 更新价格/grants/active/sort/周期/文案等；`sku_update` |
| POST | `/api/admin/skus/{id}/archive` | 归档 active=false；`sku_archive`（不物理删除） |
| POST | `/api/admin/skus/preview` | 校验并返回 paywall 投影，不落库 |

- 校验/冲突统一 400；不存在 404；写操作都落 `admin_audit`。
- 后台页面 `/admin/product/skus` 新增「产品 SKU 目录」卡片：表格（列表）、行内编辑
  （价格/周期/sort/active/grants/badge）、新建、复制、停用；表单动作：
  `/admin/product/skus/update|create|copy|archive`。

## 4. iOS（仅 `Features/Me/PaywallView.swift`）

- 只读 `/api/paywall/config.v71_skus`，不写死 SKU 数量/价格。
- `kind=subscription` 按 tier 分组；`kind=one_off` 显示「单次包」并可购买；
  `kind=invite` 显示「邀请制」、不出现购买按钮。
- `payments=false` 仍走邀请码模式（InviteRedeemCard / 不展示购买与价格）。
- 未改 Home / ReviewFlow / Info.plist。

## 5. 验证

- `go test ./...`：**全绿**（新增 configcatalog / commerce / entitlements / admin2 / httpapi 测试）。
- 真实 HTTP（临时干净库，端口 18128，`payments=true` 仅测试）：
  - 9 个默认 SKU，`one_off` = interview_pack + review_single，`invite` = gray_invite；
  - Admin 新建 → 复制 → 改价 → 归档：付费墙 9 → 11 → 10 实时变化；
  - 改 `std_monthly` 价格 21.99 / review 7 / generate 9 → paywall 立即变；
  - 买 review_single → `review_pack` +1；买 interview_pack → interview 次数 +5；
    两者不写 subscription；
  - 买 gray_invite → 400 `SKU_NOT_SELLABLE`；
  - `quota.free.review_total=0` + 买 review_single → 发起评审成功，`review_runs.quota_counted=2`，
    `quota_ledger_entries` 有 `review_pack spend`；
  - 归档 review_single → 付费墙消失，购买 400 `SKU_UNKNOWN`；
  - `feature.payments=false` → 购买 403 `PAYMENTS_DISABLED`，paywall `invite_mode=true`；
  - `/admin/product/skus` 200，含 SKU 表格/编辑/复制/停用表单；
  - `admin_audit`: sku_create / sku_update / sku_archive 均有记录。
- iOS：`xcodebuild ... build CODE_SIGNING_ALLOWED=NO` → **BUILD SUCCEEDED**。
- 干净库：schema **56** 不变；`config_items` **84**（r17 83 + `catalog.skus`）；0 账号 / 0 api_key。
- 结构化证据：`qa/v71/r20-verification.json`。

## 6. 边界 / 已知限制

- 订阅档的 grants 只是付费墙权益文案；实际扣减仍按 `quota.<tier>.*`（若要让订阅实际额度也随
  SKU grants 变，需要下一轮把配额来源切到“账号持有的订阅 SKU grants”，会牵动 r11/r17 配额模型）。
- 单次包的 `interview_pack`/`review_pack` 余额是 lifetime credit；未做购买票据校验（仍 mock 通道）。
- 归档不回收历史购买/权益；继续可用/可退（符合“不物理删除”）。
- `catalog.skus` 在配置中心仍以 JSON 字符串呈现；结构化编辑请走 SKU 卡片/API。
- 未做真实 StoreKit；`payments=true` 仍是 mock 购买。
