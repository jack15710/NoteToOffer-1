# v7.1 r17 · 邀请制灰度闭环（邀请码 + 不收费模式 + 权益时间/次数）

> **r20 更新**：邀请制 SKU 已纳入统一目录 `config_items.catalog.skus`（默认
> `id=gray_invite`）；`catalog.gray_sku` 仅在新目录缺失/坏 JSON 时兼容回退，冲突时新目录优先。
> 见 `docs/v71-r20-sku-catalog.md`。

- 日期：2026-11-16（r17）
- 主题：灰度**不收费**，邀请码准入；限制**权益时间 + 次数**；邀请码免费。
- 结论：**邀请制免费灰度可上线**（SQLite 单实例，注册用户 1 万以内，注意事件/日志增长）。
- 范围外（明确不做）：真实 StoreKit / 单次评审包购买 / 学生模式两套结构 / 完整 SKU 后台。

## 1. 产品口径（用户已拍板）

1. 灰度不收费：新增 `feature.payments=false`（默认 false）。false 时购买端点 403 `PAYMENTS_DISABLED`，
   iOS 付费墙/我的/首页不出购买按钮与价格，只出邀请码兑换与「邀请制内测 · 剩余 N 天」。
2. 准入用邀请码：一码一账号、免费；成功只写 `entitlements(source=invite)`，**不写 purchases、不扣钱**。
3. 权益 = `standard` 层级 + 低配额：七项次数走 `config_items` 的灰度 SKU `catalog.gray_sku.grants`；
   同一份定义也用于 seed `quota.std.*`（付费档回退值）。
4. 到期自动失效回 free，不自动续期；到期前 3 天提示；到期后「内测已结束，可申请新的邀请码」。
5. 天数/次数不写死：邀请码 `grant_days` 默认取灰度 SKU `period_days`（默认 30），Admin 可按批/按码指定。
6. 已有 mock/旧权益保留可读；不删旧 SKU/entitlements。

## 2. 数据模型（迁移 55）

```sql
CREATE TABLE invite_codes (
  code         TEXT PRIMARY KEY,          -- 展示码 PP-XXXX-XXXX（查找忽略大小写/连字符）
  max_uses     INTEGER NOT NULL DEFAULT 1,
  used_count   INTEGER NOT NULL DEFAULT 0,
  used_by      TEXT NOT NULL DEFAULT '',  -- 唯一兑换账号（一码一账号）
  used_at      TEXT NOT NULL DEFAULT '',
  grant_days   INTEGER NOT NULL DEFAULT 30,
  expires_at   TEXT NOT NULL DEFAULT '',  -- 邀请码本身的有效期（空=不过期）
  note         TEXT NOT NULL DEFAULT '',
  created_by   TEXT NOT NULL DEFAULT 'admin',
  created_at   TEXT NOT NULL,
  revoked_at   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_invite_created ON invite_codes(created_at DESC);
CREATE INDEX idx_invite_used_by ON invite_codes(used_by);
```

- 只加表，不改旧表、不删历史；schema 54 → **55**。
- 兑换写 `entitlements`：`sku=<gray.id>_<days>d`（默认 `std_invite_30d`）、`source='invite'`、
  `active=1`、`expires_at=now+days`。重复兑换同一码同账号：幂等返回 `already_active=true`，不新增行。
- 第二张码：从「已有邀请权益到期时间」续起（不吞剩余天数）。

## 3. 配置（config_items，唯一可调处）

### 3.1 `catalog.gray_sku`（灰度档 = 可配置产品）

```json
{
  "id": "std_invite",
  "name": "邀请制内测 · 标准权益",
  "kind": "invite",
  "tier": "standard",
  "period_days": 30,
  "price": 0,
  "grants": {"review":3,"generate":3,"align":2,"diag":1,"direction":1,"coach":10,"organize":1},
  "active": true,
  "description": "邀请码免费开通标准权益；到期自动回到免费档，不自动续期。"
}
```

| 字段 | 含义 | 运行影响 |
|---|---|---|
| `id` | 权益 sku 前缀 | 权益 sku = `<id>_<days>d`；`entitlements.Tier` 认该前缀为 standard（改 id 不用改代码） |
| `name`/`description` | 用户面文案 | 付费墙/邀请页展示 |
| `kind` | 固定 `invite` | 非 invite 归一化回 invite |
| `tier` | 固定 `standard` | 非 standard 归一化 |
| `period_days` | 邀请码默认发放天数 | Admin 生成码未指定 days 时使用；1–3650 |
| `price` | 0=免费 | 本轮不参与计费 |
| `grants` | 七项月配额 | 持有邀请权益的账号实时读它（`entitlements.Limit`），0=不含 |
| `active` | 内测开关 | false=停止**新兑换**（已激活权益不回收） |

- 后续付费 SKU builder 可直接复用该结构（本轮不做完整后台，只做单键 + SKU 页邀请码卡片）。
- 管理端：`/admin/product/skus` 顶部「配置中心」可改 `catalog.gray_sku`（JSON，热生效）；
  同页「邀请码（邀请制内测）」卡可批量生成/看/撤销。

### 3.2 `feature.payments`

| 值 | 行为 |
|---|---|
| `false`（默认） | `POST /api/purchase/mock`（含 v7.1 SKU）→ **403 `PAYMENTS_DISABLED`**；`/api/paywall/config.payments_enabled=false` + `invite_mode=true`；iOS 只出邀请码兑换；首页/权益卡出「邀请制内测 · 剩余 N 天」 |
| `true` | 恢复原 mock 购买与付费墙（价格/SKU 配置原样保留，不实际扣款） |

### 3.3 `quota.std.*`（付费档回退值；seed 默认来自灰度 grants）

| 键 | 默认 |
|---|---|
| `quota.std.review_per_month` | 3 |
| `quota.std.generate_per_month` | 3 |
| `quota.std.align_per_month` | 2 |
| `quota.std.diag_per_month` | 1 |
| `quota.std.direction_per_month` | 1 |
| `quota.std.coach_per_month` | 10 |
| `quota.std.organize_per_month` | 1 |

- 邀请权益账号的月配额**实时读 `catalog.gray_sku.grants`**（所以管理员改 SKU 立刻生效）；
  `quota.std.*` 是付费 standard 档与「灰度 SKU 缺该键」时的回退。
- 旧库升级不会覆盖已存在的 `quota.std.*`（Seed 只补缺），因此升级库可能仍是 13/13/…；
  这不影响邀请用户（读 grants）。新干净库为 3/3/2/1/1/10/1。
- `quota.std.coach_per_day` 仍为 10（日额度与月额度同时生效）。

## 4. API

### 4.1 用户（Bearer 登录）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/invite/redeem` | `{code}` → `tier=standard`、`sku`、`expires_at`、`days_remaining`、`grant_days`、`already_active`、`gray_sku`、`quotas`（七项 limit/used/remaining） |
| GET | `/api/invite/status` | `payments_enabled`、`tier`、`invite{active,sku,expires_at,days_remaining,expiring_soon,expired}`、`gray_sku`、`quotas` |
| GET | `/api/home/status` | 新增 `payments_enabled`、`invite`、`gray_sku`（首页「内测 · 剩余 N 天」数据源） |
| GET | `/api/paywall/config` | 新增 `payments_enabled`、`invite_mode`、`gray_sku`（价格/SKU 仍下发，客户端邀请模式不展示） |

错误码（客户端按码分支）：

| HTTP | code | 场景 |
|---|---|---|
| 400 | `INVITE_CODE_REQUIRED` | 空码/未登录 |
| 404 | `INVITE_NOT_FOUND` | 码不存在 |
| 409 | `INVITE_EXPIRED` | 码已过期 |
| 409 | `INVITE_USED` | 已被使用（含同账号兑换过但权益已到期） |
| 409 | `INVITE_REVOKED` | 已撤销 |
| 409 | `INVITE_CLOSED` | `catalog.gray_sku.active=false` |
| 403 | `PAYMENTS_DISABLED` | `feature.payments=false` 时调用购买端点 |

### 4.2 管理（Bearer admin token）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/admin/invites` | `{count,days,note}`（可选 `expires_in_days`、`actor`）批量生成；`days=0` 用灰度 SKU `period_days`；写 `admin_audit(action=invite_generate)` |
| GET | `/api/admin/invites` | `?status=unused|used|revoked|expired&limit=` 列表（带 `status`、`used_count`、`grant_days`、`expires_at`、`gray_sku`） |
| POST | `/api/admin/invites/{code}/revoke` | 撤销（幂等；写 `admin_audit(action=invite_revoke)`；**不回收已激活权益**） |
| POST | `/admin/product/invites/generate` | 后台 SKU 页表单（同服务） |
| POST | `/admin/product/invites/revoke` | 后台 SKU 页表单 |

生成码格式 `PP-XXXX-XXXX`（去 I/O/0/1 的 32 字符表，8 位随机；唯一冲突重试 20 次）。

## 5. iOS

- 新 `Features/Me/InviteV71View.swift`：`InviteRedeemCard`（兑换 + 状态 + 七项剩余）+ `InviteV71View` 页面；
  模型 `V71InviteStatus/V71InviteState/V71InviteQuota/V71InviteRedeemResult/V71GraySKU`。
- `AppState.inviteStatus` + `loadInviteStatus()` / `redeemInvite()`；`bootstrap` 与切号重置接线。
- 付费墙 `PaywallView`：`payments_enabled=false` → 不出购买按钮/价格、不显示「恢复购买」；
  改为邀请卡 + 「邀请制内测期间不收费 · 无需购买」。
- 我的 `MeView`：邀请制下「输入邀请码开通内测权益 / 邀请码 / 内测权益（标准 · 剩余 N 天）/ 到期 / 付费模式」。
- 首页 `HomeView`：欢迎区「邀请制内测 · 剩余 N 天」（到期→「内测已结束 · 可申请新的邀请码」）；
  会员/权益卡显示剩余与到期；变体/方向/评审额度提示不再引导购买，改「邀请码」入口。
- 兑换成功文案：**「标准权益 · 30 天 · 评审剩余 3/生成 3」**（数字实时来自服务端）。
- 到期前 3 天：黄色提示「内测权益还剩 N 天 · 到期前可申请新的邀请码续期」。
- QA 深链（仅 Debug env）：`PP_INVITE=1` 打开邀请页、`PP_PAYWALL=1` 打开会员页。

## 6. 验证摘要

- 单测：`internal/invite` 4 个测试函数（覆盖生成/兑换/重复幂等/过期/已用/撤销/超用/不存在/灰度 SKU/续期 10 类场景）+ `internal/httpapi` 4 例；全量 `go test ./...` 全绿。
- 真实 HTTP（副本 `/tmp/v71r17run`，端口 18127，P1 指向本地挂起网关，不跑真实模型）：
  admin 生成 3 码 → 新设备兑换 → tier/到期/剩余正确 → 3 次 review 202、**第 4 次 429 `QUOTA_EXCEEDED`（每月 3/3）**；
  重复兑换 `already_active`；第二账号 `INVITE_USED`；撤销 `INVITE_REVOKED`；未知 `INVITE_NOT_FOUND`；
  `purchase/mock` 403 `PAYMENTS_DISABLED`；邀请码相关操作对 `fact_event/agg_funnel_daily/llm_calls/purchases`
  **0 增量**。
- iOS：BUILD SUCCEEDED；`V71InviteUITests` **3/3 passed**（兑换/到期/付费墙邀请模式）。
- 干净库：schema **55**、accounts **0**、非空 api_key **0**、`config_items` **83**、`prompt_versions` **54**、
  `invite_codes` **0**。
- 截图：`docs/v71-invite-redeem.png`、`docs/v71-invite-expired.png`、`docs/v71-paywall-invite.png`
  （另 `docs/v71-invite-before.png` 兑换前空态）。

## 7. 边界 / 已知限制

- 不做真实 StoreKit；`feature.payments=true` 仍走 mock 购买（只写权益/账本，不扣款）。
- 不做完整 SKU 后台（下一轮）；本轮灰度档是一个 JSON 键 + 后台邀请码卡。
- 撤销邀请码只阻止新兑换，**不回收已激活权益**（如需回收需另行人工/后台撤销 entitlement）。
- 邀请码分发（邮件/群）仍是人工；`expires_in_days` 可选，默认码不过期。
- 升级上来的旧库 `quota.std.*` 可能仍是 r16 的值；邀请用户以 `catalog.gray_sku.grants` 为准。
- 不写事件/漏斗表：灰度准入不产生 `fact_event`，需要运营查看的数据从 `invite_codes`/`admin_audit` 查。
