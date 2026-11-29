package httpapi

// 错误码枚举（M1 子集；语义继承 alpha14 信封纪律：客户端按码分支，message 仅展示）。
// 命名风格与 alpha14 一致（大写下划线）。后续里程碑增量追加，禁止改义。
const (
	CodeInternal     = "INTERNAL"      // 500 服务端内部错误
	CodeBadRequest   = "BAD_REQUEST"   // 400 请求参数不合法
	CodeUnauthorized = "UNAUTHORIZED"  // 401 未登录 / token 无效或过期
	CodeForbidden    = "FORBIDDEN"     // 403 已登录但无权操作
	CodeNotFound     = "NOT_FOUND"     // 404 资源不存在
	CodeRateLimited  = "RATE_LIMITED"  // 429 触发限流
	CodeEmailTaken   = "EMAIL_TAKEN"   // 409 邮箱已被注册
	CodeEmailInvalid = "EMAIL_INVALID" // 400 邮箱格式不合法
	CodePasswordWeak = "PASSWORD_WEAK" // 400 密码强度不足
	// r70 注册闭环
	CodeEmailNotVerified = "EMAIL_NOT_VERIFIED" // 403 邮箱未验证（可重发验证码）
	CodeUsernameTaken    = "USERNAME_TAKEN"     // 409 用户名已被占用
	CodeUsernameInvalid  = "USERNAME_INVALID"   // 400 用户名格式不合法
	CodeCodeInvalid      = "CODE_INVALID"       // 400 验证码不正确/已失效
	CodeCodeExpired      = "CODE_EXPIRED"       // 400 验证码已过期
	// r71 IAP
	CodeIAPNotConfigured   = "IAP_NOT_CONFIGURED"   // 501 Apple IAP 未配置（不影响现有功能）
	CodeAccountBanned      = "ACCOUNT_BANNED"       // 403 账号被封禁（保险丝）
	CodeTokenExpired       = "TOKEN_EXPIRED"        // 401 refresh token 已过期（需重新登录）
	CodeSIWAInvalid        = "SIWA_INVALID"         // 401 Sign in with Apple 凭据无效
	CodeSIWAUnverified     = "SIWA_UNVERIFIED"      // 501 SIWA 真实验签未接入
	CodeConfigInvalid      = "CONFIG_INVALID"       // 400 配置结构校验失败（admin 热更预检）
	CodeAdminDenied        = "ADMIN_DENIED"         // 401 admin 鉴权失败
	CodeSKUUnknown         = "SKU_UNKNOWN"          // 400 购买项不在 SKU 目录
	CodePaymentDisabled    = "PAYMENT_DISABLED"     // 409 当前支付通道关闭（payment_mock=false 且真实 IAP 未接入）
	CodeEntMissing         = "ENTITLEMENT_MISSING"  // 403 无对应权益
	CodeQuotaExceeded      = "QUOTA_EXCEEDED"       // 429 免费额度已用尽（引导升级）
	CodeQuestionMissing    = "QUESTION_NOT_FOUND"   // 404 每日题不存在
	CodeAlreadyOwned       = "ALREADY_OWNED"        // 409 消耗品未用完拒买（v3.14.1 FR-B1：iOS 错误透传按码分流）
	CodeRoundtableNotReady = "ROUNDTABLE_NOT_READY" // 409 圆桌评审尚未开始（v4.0 §5.9：S30 未开始时直播端点被调用）

	// v7.1（r2 API 契约）
	CodeValidationFailed = "VALIDATION_FAILED" // 400 字段/样本/理由链
	CodePaywallRequired  = "PAYWALL_REQUIRED"  // 402 生成/merge/变体/方向额度
	CodeRunFailed        = "RUN_FAILED"        // 500 LLM/校验失败
	CodeConflict         = "CONFLICT"          // 409 重复生成/状态冲突

	// r17：邀请制灰度（feature.payments=false 时购买端点硬闸）
	CodePaymentsDisabled = "PAYMENTS_DISABLED" // 403 邀请制内测期间不开放购买（只用邀请码兑换）
	// r20：邀请制 SKU 不售卖（购买端点明确拒绝，客户端引导邀请码）
	CodeSKUNotSellable = "SKU_NOT_SELLABLE" // 400 邀请制商品不可购买

	// r43b：解析输入不是简历（422；客户端提示“这看起来不是简历”并保留草稿）
	CodeNotAResume = "NOT_A_RESUME"
)
