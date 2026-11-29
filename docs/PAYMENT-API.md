# 支付层 API（v6.2 · Sprint 5 骨架）

> 目标：把「价格 → 优惠 → 订单 → 支付 → 权益 → 退款」变成可验证、可幂等、可审计的一条链；
> 真实通道（Stripe / Apple IAP）以 provider 接入，**未配置时绝不假装成功**。
> 金额一律「分」（int64），禁止浮点金额入库。

## 1. 概念

| 概念 | 说明 |
|---|---|
| Quote | 下单前报价：原价、锁价、优惠券、应付 |
| Order | 订单：`created → paid → refunded/partially_refunded`（或 `failed`） |
| Idempotency | `(account_id, idempotency_key)` 唯一：网络重试不重复扣费/发货 |
| Grandfather | 首次购买写 `grandfather_prices`；之后调价不影响老用户续费价 |
| Coupon | `percent` / `amount` / `days`；作用域、名额、时间窗、每账户一次 |
| Refund | 全额撤权益（`entitlements.active=0`）；部分退款保留权益；写审计 |
| Provider | `mock`（开发/演示，下单即支付）、`stripe`（webhook 签名已实现）、`apple_iap`（未接入） |

## 2. 学生端

### GET /api/student/payments/quote?sku=student_season&coupon=OFF20
```json
{ "quote": { "sku":"student_season","name":"学生投递季通行证",
    "list_amount_cents":1499,"amount_cents":1199,"discount_cents":300,
    "currency":"USD","coupon_code":"OFF20","coupon_note":"OFF20（20% off）",
    "grandfathered":false,"kind":"subscription","period":"quarterly","plan_days":90,"bonus_days":0 },
  "note":"金额单位为分；锁价用户（grandfathered）优先于优惠券" }
```
- 只允许 `student_*` 商品（职场 SKU 走既有 `/api/purchase/mock`）。
- 错误：`SKU_UNKNOWN` 400 / `COUPON_INVALID` 400 / `COUPON_EXHAUSTED` 409 / `COUPON_ALREADY_USED` 409。

### POST /api/student/payments/orders
```json
{"sku":"student_season","coupon_code":"OFF20","idempotency_key":"<uuid>","provider":"mock"}
```
- `idempotency_key` 必填；重放返回同一订单 + `extra.idempotent_replay=true`。
- `provider=mock` → 立即 `paid` 并发权益（entitlement + subscription + purchase + 锁价）。
- `provider=stripe` → 返回订单 + `provider_error`（未配置密钥时）；订单保持 `created`，可用 webhook 完成。
- `provider=apple_iap` → 501 `PROVIDER_NOT_CONFIGURED`。

### GET /api/student/payments/orders → `{"orders":[...]}`

## 3. 管理端（Bearer admin token）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/payments/orders?account=` | 订单列表 |
| POST | `/api/admin/payments/orders/{id}/refund` | `{amount_cents,reason,actor}`；空金额=全额；原因必填 |
| GET | `/api/admin/payments/refunds?order=` | 退款记录 |
| GET/POST | `/api/admin/payments/coupons` | 优惠券列表/创建 |
| GET | `/api/admin/payments/summary` | 收入/付费账户/订单/退款/券 |
| 页面 | `/admin/os/payments` | 可视化：订单、退款表单、优惠券创建 |

## 4. Provider Webhook

### POST /api/payments/webhook/{provider}
- **stripe**：校验 `Stripe-Signature: t=...,v1=...`（HMAC-SHA256(`t.body`, `STRIPE_WEBHOOK_SECRET`)）。
  - 支持事件：`payment_intent.succeeded` → 订单 paid + 发权益（幂等）；`payment_intent.payment_failed` → failed。
  - 签名错误 → 401 `SIGNATURE_INVALID`；未配置密钥 → 501 `PROVIDER_NOT_CONFIGURED`。
- **apple_iap**：未接入 → 501（需 App Store Server API 密钥与 receipt 校验，不在本轮）。

## 5. 金额与配置

- 价格来源：`server.json pricing.table`（学生 SKU：`student_season` / `student_annual` / `student_interview_pack`）。
- 额度来源：配置中心 `student.season.*` / `student.annual.*` / `interview_pack.*`（Admin → 配置中心）。
- 涨价流程：配置中心发布新价 → 新用户按新价；老用户 `grandfather_prices` 锁旧价（`Quote.grandfathered=true`）。

## 6. 尚未做

- 真实 Stripe CreateIntent（需 `STRIPE_SECRET_KEY` 与前端 SDK）；
- Apple IAP receipt/JWS 校验与 App Store Server Notifications；
- 部分退款的按比例权益调整策略（当前：保留权益，由运营决定）；
- 税务/发票/多币种换算。

## 5. r17：邀请制灰度（不收费）与支付总开关

- `feature.payments`（`config_items`，默认 **false**）：false 时 `POST /api/purchase/mock`（含 v7.1
  `brag_*`/`std_*` SKU）**一律 403 `PAYMENTS_DISABLED`**，不落 `purchases`；iOS 付费墙不出购买按钮/价格。
  价格/SKU/mock 购买代码全部保留，改成 `true` 即恢复（当前仍 mock，不真实扣款）。
- 灰度准入改为邀请码：`POST /api/invite/redeem` 只写 `entitlements(source=invite, sku=std_invite_<days>d)`，
  **不写 purchases、不扣钱**；管理端 `/api/admin/invites` 批量生成/列表/撤销；完整契约见
  `docs/v71-r17-invite-gray.md`。
- 学生端 `student_*` 支付端点本轮未改（仍走各自 provider 逻辑）；灰度期 App 主流程不引导购买。
