# Apple 内购接入说明（StoreKit 2 + App Store Server Notifications V2）

> 结论先说：**iOS 内数字订阅必须走 Apple IAP**（App Store Review 3.1.1）。本仓库已实现
> 「客户端 StoreKit 2 → 服务端 JWS 验签 → 幂等发权益 → 通知 V2（续订/过期/退款/撤销）」的完整链路。
> **当前产品形态：App 内不出现任何购买入口**（邀请码解锁维持现状）；上线/开放时只需打开
> `iap.enabled` 开关并配置 Apple 商品与密钥（代码不需要再改结构）。

## 1. 商品（App Store Connect 里创建）

| product_id | 类型 | 价格 | 对应 SKU |
|---|---|---|---|
| `com.notetooffer.app.std.monthly` | Auto-Renewable Subscription（1 个月） | $19.99 | `std_monthly` |
| `com.notetooffer.app.std.annual` | Auto-Renewable Subscription（1 年） | $99.99 | `std_annual` |
| `com.notetooffer.app.brag.monthly` | Auto-Renewable Subscription（1 个月） | $3.99 | `brag_monthly` |
| `com.notetooffer.app.pack.interview` | Consumable | $9.99 | `interview_pack` |
| `com.notetooffer.app.student.season` | Auto-Renewable Subscription（3 个月） | $14.99 | `student_season` |
| `com.notetooffer.app.student.annual` | Auto-Renewable Subscription（1 年） | $29.99 | `student_annual` |
| `com.notetooffer.app.student.interviewpack` | Consumable | $9.99 | `student_interview_pack` |

> 本地沙盒**已经接进 scheme**：`PivotPath.xcscheme` 的 LaunchAction 里已配置
> `StoreKitConfigurationFileReference = ../../../PivotPath/Resources/StoreKit/PivotPath.storekit`。
> 里面已加入 std monthly/annual、brag monthly、interview_pack 与学生商品；Xcode Run 即可用本地商品，
> 无需 App Store 账号。**StoreKit 配置只在 Xcode 启动时生效**；`simctl launch` / Maestro 直接拉起
> 不会带上它（商品为空 → 页面显示「商品不可用」，不会崩）。

## 2. 服务端环境变量

| 变量 | 说明 |
|---|---|
| `APPLE_BUNDLE_ID` | 默认 `com.notetooffer.app` |
| `APPLE_ROOT_CERTS_PEM` | 指向 Apple 根证书 PEM（如 `AppleRootCA-G3.pem`）。**生产必须配**（`strict`） |
| `APPLE_ISSUER_ID` | App Store Server API Issuer ID（配置齐全才算 IAP 已配置） |
| `APPLE_KEY_ID` | App Store Server API Key ID |
| `APPLE_PRIVATE_KEY` | App Store Server API 私钥（`.p8` 内容；也可用 `APPLE_PRIVATE_KEY_FILE` 指向文件） |
| `APPLE_IAP_ALLOW_UNVERIFIED=1` | 仅开发/测试：允许「ES256 自洽 + claims 校验」，`verified=false`；**不得用于生产** |
| `APPLE_IAP_PRODUCTS` | 可选覆盖映射：`pid1=sku1,pid2=sku2`（覆盖默认 DefaultProducts） |
| `IAP_ENABLED=1` | 可选：等价于后台 `iap.enabled=true`（仅影响 UI 开关，不影响验签接口） |

`POST /api/iap/verify` 的配置闸：
- 未配置（无 bundle/根证书/Server API 凭据，且未开开发模式）→ **501 `IAP_NOT_CONFIGURED`**；
- 开发模式 `APPLE_IAP_ALLOW_UNVERIFIED=1` → 可用但 `verified=false`；
- 生产：`APPLE_ROOT_CERTS_PEM` + issuer/key/private 齐全 → `strict`。

信任模式（`GET /api/iap/products` 返回 `trust_mode`）：
- `strict`：配置了根证书，做完整链校验；
- `unverified-dev`：开发模式，自洽校验 + claims（绝不用于生产）；
- `not-configured`：无证书且未开开发模式 → 验签请求返回 501。

## 3. 服务端接口（r71 正式入口）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/iap/verify`（requireAuth） | `{jws, product_id}` → 校验 bundle/product/有效期 + 幂等发权益；回执 `{duplicate, sku, transaction, order?}` |
| POST | `/api/iap/notify` | App Store Server Notifications V2：`{signedPayload}`；验签失败拒绝 |
| GET | `/api/iap/products`（requireAuth） | `{enabled, iap_enabled, configured, bundle_id, trust_mode, products[]}`（enabled=后台开关；当前 App 不展示购买入口） |
| GET | `/api/student/payments/apple/products` | 旧学生入口（保留兼容） |
| POST | `/api/student/payments/apple/verify` | 旧学生入口（保留兼容；请求体 `signed_transaction`） |
| POST | `/api/payments/webhook/apple` | 旧通知入口（保留兼容；V2） |

幂等与账本：
- `iap_transactions.transaction_id` 唯一（迁移 #75）：同一 `transactionId` 只发一次权益；
- `payment_orders.idempotency_key = ext:apple_iap:<txn>` 二次兜底；
- `apple_subscriptions` 保存 `original_transaction_id → account/sku/状态/到期`，通知里的续订/过期/退款据此落到正确账户。

通知处理：
- `SUBSCRIBED` / `DID_RENEW` / `OFFER_REDEEMED` → 发权益（续订顺延）；
- `EXPIRED` / `GRACE_PERIOD_EXPIRED` → 停权益；
- `REFUND` / `REVOKE` → 退款 + 停权益；
- `DID_CHANGE_RENEWAL_STATUS` → 记录状态（不自动停）。

## 4. 客户端

`ios/PivotPath/Features/Student/StoreKitManager.swift`
- `Product.products(for:)` 载入商品；`purchase()` 后把 `VerificationResult.jwsRepresentation` 上报
  `POST /api/iap/verify`（服务端验签通过才 `finish()`；失败保留交易，下次启动/重试由 `Transaction.updates` 重放）；
- `Transaction.updates` 在 App 启动后全局监听续订/退款/家庭共享；
- `AppStore.sync()` 恢复购买，逐笔上报（服务端幂等）。

**购买入口**：App 正常路径**不出现任何购买入口**（邀请码解锁维持现状）。
仅在「我的 → 账号/权益」的 **DEBUG** 分支出现 `IAP (debug)` 隐藏调试页
（`Features/Me/IAPDebugView.swift`，release 编译时整体剔除），用于 StoreKit Configuration 联调。

## 5. 以后打开付费墙要改哪里

1. 服务端配置：`iap.enabled=true`（配置中心键；也兼容 `iap_enabled`）与 `feature.payments=true`
   （付费模式总开关）；确认 Apple 商品已创建、生产凭据/根证书已配。
2. 客户端：把「我的 → 账号/权益」的现有 `PaywallView` / `StudentUpgradeView` 入口恢复为正常展示
   （当前邀请制下由 `feature.payments=false` 隐藏购买按钮，只出邀请码兑换）；
   如需新入口，复用 `StoreKitManager.purchase(productID:)` + `/api/iap/products`，不再改服务端协议。
3. 移除/保留 DEBUG 调试页均可（它不参与生产路径）。

## 6. 验证清单

1. App Store Connect 建商品 + 填价格（先 StoreKit Configuration/沙盒）；
2. 服务器配 `APPLE_ROOT_CERTS_PEM` + `APPLE_ISSUER_ID/APPLE_KEY_ID/APPLE_PRIVATE_KEY`，切 `strict`；
3. 配 App Store Server Notifications V2 URL（`/api/iap/notify`）；
4. 沙盒交易跑一遍：购买 → verify（含重复上报）→ 续订 → 退款 → 过期；
5. 生产灰度先 10 个内部账号，观察验签失败率与权益一致性。
