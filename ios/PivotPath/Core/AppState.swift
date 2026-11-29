// AppState.swift — 全局状态：会话/付费层/目录缓存；集中驱动 5 Tab。
import SwiftUI
import Combine

extension Notification.Name {
    /// 权益（邀请码/会员）变化——跨页即时刷新用（r48b）。
    static let ppEntitlementsChanged = Notification.Name("pp.entitlements.changed")
    /// r91：随手记新增/编辑/删除后广播——随手记时间线、全部页、首页计数即时重拉。
    /// object = 受影响的 note id。
    static let ppCaptureChanged = Notification.Name("pp.capture.changed")
}

@MainActor
final class AppState: ObservableObject {
    static let shared = AppState()

    let api = APIClient.shared

    // 会话与层
    @Published var account: Account?
    /// r93：面试「等你开口」的三选一确认弹窗请求（全屏居中、盖在所有页面之上）。
    /// 弹窗常显期间面试时钟已暂停；必须点一个按钮才继续。
    @Published var waitConfirm: WaitConfirmRequest?
    /// r70：账号删除后强制回登录页（根视图消费；AuthView 成功后清除）。
    @Published var forceAuth: Bool = false
    @Published var tier: String = "free"
    @Published var paywall: PaywallView_?
    /// r71 IAP：后台开关 iap_enabled（GET /api/iap/products）。false=App 不展示任何购买入口。
    @Published var iapEnabled = false
    /// r17：邀请制灰度状态（GET /api/invite/status）。nil=未拉取；payments_enabled=false 时
    /// 付费墙/首页/我的只展示邀请码入口与「内测 · 剩余 N 天」，不引导购买。
    @Published var inviteStatus: V71InviteStatus?
    @Published var catalog: IVCatalog?

    // MARK: v4.2 F2：tier 变更专用信号（专用 publisher——latestDig/digState 等其它 @Published 变更不触发）
    /// 购买成功（free→pro）→ RoundtableMinutesSection 立即重拉 minutes（≤3s 断言 post_purchase_visibility_within_3s）；
    /// tier 唯一写口 setTier（同值不重发）
    let tierChanged = PassthroughSubject<String, Never>()
    private var lastTier: String = "free"

    // MARK: v4.2 F2：解锁重评（购买成功后服务端自动起 rereview job——客户端只轮询不 POST）
    enum RereviewPhase: Equatable { case idle, running, done, failed }
    @Published var rereviewPhase: RereviewPhase = .idle
    @Published var rereviewFromRoleUnlock = false   // 购买来源=圆桌角色解锁（PaywallReason.roundtableRole）
    @Published var rereviewError: String?           // failed 时的服务端/超时摘要（纪要页失败卡副文案）

    // 深挖最新报告（跨 Tab 共享：方向 Tab/简历 Tab 复用）
    @Published var latestDig: DigReport?
    @Published var latestDigLoading = false

    // v3.11.0 PRD v1.5 FR-C：深挖实时状态（今日页「进行中卡/就绪卡」共用数据源；GET /api/deepdig/state）
    @Published var digState: DigStateBox?

    // v3.9.16 简历在场状态（首页模拟面试门禁：未输入简历不可开始）
    // resumeDraftChars = 服务端草稿字数（-1 = 未拉取/拉取失败）；latestDig 在场也视同已有简历
    @Published var resumeDraftChars = -1

    var hasResume: Bool {
        if latestDig != nil { return true } // 挖过 = 必然交过 ≥80 字简历
        return resumeDraftChars >= 80       // 与「≥80 字起挖」同门槛
    }

    // 行业风向（v3.5 首页轮播；公开端点，未登录也可看）
    @Published var industry: IndustryBrief?

    // MARK: v3.14.0 FR-A / v4.5 D4：跨 Tab 深链中枢（A0 铁律 5——跨 Tab 一律「切 Tab + 目标 Tab 栈内推入」，
    // 由 RootTabView/InterviewTabView 消费；禁止在 A Tab 导航栈里渲染 B Tab 页面）
    @Published var pendingTab: RootTabView.Tab?
    // MARK: v4.5（03 §0.1）深链载荷升级：Tab+路由二级负载（消费即清——onReceive 置 nil + resetScopedState 同清单）
    /// 简历 Tab 栈内路由（方向卡/版本史深链；Wave B 简历页消费——本波先保类型链路）
    @Published var pendingResumeRoute: ResumeRoute?
    /// 切到面试 Tab 后自动推入面试舱（成长今日区块「开一场模拟」等深链；nil=无待消费请求）
    @Published var pendingInterviewLaunch: InterviewLaunchRequest?
    /// v7.1 r25（IV-P1-02/03/10）：面试栈内路由——报告尾部「去练题/回历史/再来一场」由 Tab 根消费，
    /// 真正 pop 到 Tab 根 / 推历史列表 / 重置开面，而不是 dismiss 回已结束的面试间。
    @Published var pendingInterviewRoute: InterviewNavRoute?
    /// 工具 Tab 栈内路由（预演报告/新建预演/投递板深链；ToolsView/ResumeHub 消费）
    @Published var pendingToolsRoute: ToolsRoute?

    // MARK: v4.5 D4：随记灰度（GET /api/today capture_enabled；nil=未拉取——录音页按可用态降级）
    @Published var captureEnabled: Bool?

    // MARK: v6.0 学生模式（Student Edition M0）——一个账户两种模式；不改服务端
    /// 当前模式（student / professional / nil=还没选过）；读 UserDefaults("pp.account_mode")
    @Published var accountMode: String? = UserDefaults.standard.string(forKey: "pp.account_mode")
    /// r126：本地模式切换已生效、但服务端同步失败（「我的」显示「稍后重试同步」）。
    @Published var modeSyncNeeded = false
    /// r126：登录/切号后请求重新走启动模式选择（RootTabView 消费后置 false）。
    @Published var needsModeGate = false
    /// 学生档案摘要（GET /api/student/profile）；nil = 未 onboarding / 职场账户
    @Published var studentProfile: StudentProfileSummary?

    // MARK: v4.5 D4：成长时间线（开始页最近 7 条 + 二级页分页共用单源）
    @Published var timelineEvents: [TimelineEvent] = []
    @Published var timelineNextCursor: String?   // 非空 = 还有下一页（二级页续拉）

    // MARK: v4.5（03 §0.1）：深链中枢载荷类型（全项目依赖——定义在 AppState 同文件，Tab 枚举仍在 RootTabView）

    /// 简历 Tab 栈内路由（方向详情/新建方向/版本详情；Hashable——navigationDestination(item:) 要求）
    enum ResumeRoute: Hashable {
        case newDirection(roleFamily: String, titleHint: String?)
        case directionDetail(id: String)
        case versionDetail(historyID: String)
    }

    /// 面试 Tab 栈内路由（报告尾部出口；消费即清——与 pendingTab/pendingInterviewLaunch 同清单）
    enum InterviewNavRoute: Equatable {
        case root        // pop 到面试 Tab 根（去练题/回首页）
        case history     // pop 到根后推历史复盘列表
        case newSession  // pop 到根并重置开面状态（再来一场）
    }

    /// 面试 Tab 自动开局面板请求（direction/resume 版本/JD/角色预绑——当前全空即「开一场」默认面板）
    struct InterviewLaunchRequest: Equatable {
        var directionID: String? = nil
        var resumeHistoryID: String? = nil
        var jdText: String? = nil
        var roleHint: String? = nil
    }

    /// 工具 Tab 栈内路由（预演报告/新建预演/投递板）
    enum ToolsRoute: Equatable {
        case screeningReport(id: String)
        case screeningNew
        case applyBoard
    }

    // MARK: v4.5 D4：成长时间线（GET /api/timeline——开始页重拉同屏闭环）

    /// 首页口径（limit=7；供 onAppear/pull-to-refresh/记下一笔后重拉）
    func loadTimeline(limit: Int = 7) async {
        let r: APIResult<TimelineBox> = await api.request("GET", "/api/timeline?limit=\(limit)")
        if case .ok(let box) = r {
            timelineEvents = box.events
            timelineNextCursor = box.next_cursor
        }
    }

    /// Brag/Journal 专用：时间线只取 capture（后端 kinds=capture）；不污染其它页共享 timeline。
    func captureTimeline(limit: Int = 20) async -> APIResult<TimelineBox> {
        await api.request("GET", "/api/timeline?limit=\(limit)&kinds=capture")
    }

    /// 二级页分页口径（TimelineAllView 游标续拉；cursor=nil = 首页从现在往回）
    func timelinePage(cursor: String?, limit: Int = 20) async -> APIResult<TimelineBox> {
        var path = "/api/timeline?limit=\(limit)"
        if let c = cursor, !c.isEmpty {
            let enc = c.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? c
            path += "&cursor=\(enc)"
        }
        return await api.request("GET", path)
    }

    // MARK: v4.5 D4：无网随记暂存重放（pp.pending_captures 本地队列——联网 bootstrap 后逐条 POST）

    // 防重入锁：bootstrap 与 scenePhase active 双触发源可能并发进入——
    // 无锁时两条重放循环各自 POST 同一笔 → 时间线重复记录。
    private var isReplayingPendingCaptures = false

    /// 暂存入队（POST 失败时调用；JSON 数组存 UserDefaults）
    func enqueuePendingCapture(_ item: PendingCapture) {
        var list = Self.loadPendingCaptures()
        list.append(item)
        if let data = try? JSONEncoder().encode(list) {
            UserDefaults.standard.set(data, forKey: "pp.pending_captures")
        }
    }

    /// 重放（成功即移除；app 进前台/联网 bootstrap 后调——静默失败不打扰主流程）
    func replayPendingCaptures() async {
        guard !isReplayingPendingCaptures else { return }
        let list = Self.loadPendingCaptures()
        guard !list.isEmpty else { return }
        isReplayingPendingCaptures = true
        defer { isReplayingPendingCaptures = false }
        var remaining: [PendingCapture] = []
        for item in list {
            var body: [String: Any] = ["transcript_text": item.transcript_text, "occurred_at": item.occurred_at]
            if let o = item.origin, !o.isEmpty { body["origin"] = o }
            if let ref = item.origin_ref, !ref.isEmpty { body["origin_ref"] = ref }
            let r: APIResult<CaptureSaveBox> = await api.request("POST", "/api/captures", body: body)
            switch r {
            case .ok:
                continue // 成功即移除
            case .fail:
                remaining.append(item)
            }
        }
        if remaining.count != list.count {
            if let data = try? JSONEncoder().encode(remaining) {
                UserDefaults.standard.set(data, forKey: "pp.pending_captures")
            }
            // 至少一条重放成功就刷新；全部成功时 remaining 为空，也必须更新时间线
            //（旧条件 !remaining.isEmpty 会漏掉「全部成功」的刷新——时间线残留已 POST 的旧快照）。
            await loadTimeline()
        }
    }

    private static func loadPendingCaptures() -> [PendingCapture] {
        guard let data = UserDefaults.standard.data(forKey: "pp.pending_captures") else { return [] }
        return (try? JSONDecoder().decode([PendingCapture].self, from: data)) ?? []
    }
    // MARK: v4.2 D13：投递预演特性灰度（nil=未探测；true=可用；false=灰度关——/screening/resumes 404 时隐藏三入口）
    @Published var screeningAvailable: Bool?
    @Published var screeningResumesCache: ScreeningResumesBox?
    /// 快改任务跨页传递（对照报告「去润色」→ PolishView 顶部提示性预填卡）
    @Published var pendingPolishPrefill: PolishPrefillTask?
    /// 最近一次预演提交参数（失败卡「重试 = 再次 POST 同参」——服务端自动重启该单；
    /// 跨页复看失败单时拿来兑底，切号即清）
    @Published var lastScreeningParams: ScreeningStartParams?

    var isPro: Bool { tier == "pro" }
    var isBasic: Bool { tier == "basic" }
    var isPaid: Bool { tier == "pro" || tier == "basic" } // v11 合并交付后付费即 pro（basic 兼容旧数据）

    /// tier 唯一写口：变更时发 tierChanged（专用信号——不与 objectWillChange 混用，其它 @Published 变更不误触发）
    private func setTier(_ newTier: String) {
        guard newTier != lastTier else { return }
        lastTier = newTier
        tier = newTier
        tierChanged.send(newTier)
    }

    // v3.9.6：启动门（PivotPathApp.bootstrap）统一驱动，不再自启拉取；
    // v4.2 F3：30s 批量上报定时器上链（原 AnalyticsBuffer.timer 声明后从未调度——死代码修复）
    init() {
        startAnalyticsTimer()
    }

    func bootstrap() async {
        await reloadAccount()
        async let c: () = loadCatalog()
        // r24：这两个全局可选请求走独立连接池 + 8s 上限，挂住时不占用首页核心/岗位请求的默认连接池。
        async let p: APIResult<PaywallView_> = loadPaywall(timeout: 8, lane: .optional)
        async let ie: () = loadIAPStatus() // r71：IAP 购买入口开关（当前默认 false）
        async let inv: APIResult<V71InviteStatus> = loadInviteStatus(timeout: 8, lane: .optional)
        async let i: () = loadIndustry()
        async let pc: () = loadPublicConfig() // v3.13.0 FR-A：score_calib 下发（客户端镜像常数热更）
        _ = await (c, p, i, pc, inv, ie)
        // v3 启动时序：进首页后的串行尾全部并发，各自 8s 取消上限；
        // 不 await、不互相依赖、失败不影响其它，首页首帧不受影响。
        startBootstrapTail()
    }

    private func startBootstrapTail() {
        let operations: [@MainActor () async -> Void] = [
            { await self.loadResumeStatus() },
            { await self.loadLatestDig() },
            { await self.replayPendingCaptures() },
            { await self.resumeRereviewIfNeeded() },
            { await self.trackOncePerDay("app_open", ["feature": "launch"]) }
        ]
        for operation in operations {
            let job = Task { @MainActor in await operation() }
            Task {
                try? await Task.sleep(nanoseconds: 8_000_000_000)
                job.cancel()
            }
        }
    }

    // MARK: 账号与权益

    // /api/me 为扁平载荷（id/email/display_name 直出，无 account 包裹、无 tier）
    private struct MeFlat: Codable {
        let id: String
        let email: String
        let display_name: String?
        let is_device: Bool? // v3.9.6：本机账户标志
        let username: String?
        let email_verified: Bool?
    }

    // MARK: v3.11.0 PRD v1.5：深挖实时状态 + 免费额度 + 已读标记

    /// FR-C：拉取深挖实时状态（.fail 静默忽略——断网时今日页自然降级为旧卡片，不打扰）
    func loadDigState() async {
        let r: APIResult<DigStateBox> = await api.request("GET", "/api/deepdig/state")
        if case .ok(let v) = r { digState = v }
    }

    /// FR-E：免费额度便捷读数（缺省 3 = 服务端 free_monthly=3 / free_daily=3 单源对齐；
    /// 付费账号服务端不下发=nil——付费层 UI 不展示额度文案，此读数仅兜底）
    var freeDigsRemaining: Int { digState?.free_digs_remaining ?? 3 }
    var freeInterviewsRemaining: Int { digState?.free_interviews_remaining ?? 3 }

    /// FR-C：报告已读标记（UserDefaults 跨启动持久；dig_id 变化即视为有新报告未读）
    static func markDigSeen(_ id: String) {
        UserDefaults.standard.set(id, forKey: "last_seen_dig_id")
        // UserDefaults 写入不触发 objectWillChange——手动通知，让就绪卡所在视图即时重算消失
        shared.objectWillChange.send()
    }

    /// FR-C：有未读报告（reported 且 dig_id ≠ 上次已看）——今日页绿色就绪卡依据
    var hasUnseenReport: Bool {
        guard let s = digState, s.isReported else { return false }
        return s.dig_id != UserDefaults.standard.string(forKey: "last_seen_dig_id")
    }

    // MARK: 行业风向

    func loadIndustry() async {
        let r: APIResult<IndustryBrief> = await api.request("GET", "/api/industry/brief", auth: false)
        if case .ok(let v) = r { industry = v }
    }

    func reloadAccount() async {
        // v3.5 修复：旧代码调 /api/auth/me（服务端从未有过这条路由——永远静默失败）。
        // 正确端点是 /api/me（服务端另加 /api/auth/me 兼容别名双保险）。tier 由 loadPaywall 维护。
        let r: APIResult<MeFlat> = await api.request("GET", "/api/me")
        if case .ok(let m) = r {
            account = Account(id: m.id, email: m.email, display_name: m.display_name, tier: tier,
                              is_device: m.is_device, username: m.username, email_verified: m.email_verified)
        }
    }

    // MARK: - v9.15.2 客户端埋点（20 事件白名单；失败静默，不阻塞业务）
    private struct TrackAck: Codable { let ok: Bool? }
    func track(_ name: String, _ props: [String: Any] = [:]) {
        Task { let _: APIResult<TrackAck> = await api.request("POST", "/api/analytics/event", body: ["name": name, "props": props]) }
    }

    /// v9.15.3 P0-1：按天去重上报（app_open）。只有服务端确认 ok 才写本地标记——
    /// 首启时账号/token 可能尚未就绪，失败则下次启动/回前台自动补报，不再静默丢事件。
    func trackOncePerDay(_ name: String, _ props: [String: Any] = [:]) async {
        let key = "pp.track.\(name)"
        let today = String(ISO8601DateFormatter().string(from: Date()).prefix(10))
        if UserDefaults.standard.string(forKey: key) == today { return }
        let r: APIResult<TrackAck> = await api.request("POST", "/api/analytics/event", body: ["name": name, "props": props])
        if case .ok = r { UserDefaults.standard.set(today, forKey: key) }
    }

    /// r17：邀请权益状态（首页/付费墙/我的共用；兑换后立即重拉）。
    /// 配额签名：只比较关键额度的 remaining，用来判断是否需要广播刷新。
    private static func quotaSignature(_ s: V71InviteStatus?) -> String {
        guard let q = s?.quotas else { return "" }
        return ["review", "generate", "roundtable", "align", "coach", "tailor"]
            .map { "\($0)=\(q[$0]?.remaining ?? -1)" }
            .joined(separator: ",")
    }

    /// r24：可选超时 + 返回结果——首页用它做分区降级；失败时保留旧 inviteStatus（不误判付费/邀请）。
    @discardableResult
    func loadInviteStatus(timeout: TimeInterval? = nil, lane: APIClient.RequestLane = .standard) async -> APIResult<V71InviteStatus> {
        let r: APIResult<V71InviteStatus> = await V71API.shared.inviteStatus(timeout: timeout, lane: lane)
        if case .ok(let v) = r {
            let before = Self.quotaSignature(inviteStatus)
            inviteStatus = v
            // r48b：只有配额真的变化才广播——监听者会再拉一次，无条件广播会自激。
            if Self.quotaSignature(v) != before {
                NotificationCenter.default.post(name: .ppEntitlementsChanged, object: nil)
            }
        }
        return r
    }

    /// r17：邀请码兑换（成功 → 重拉邀请状态与权益层级，页面立即显示剩余/到期）。
    func redeemInvite(code: String) async -> APIResult<V71InviteRedeemResult> {
        let r = await V71API.shared.redeemInvite(code: code)
        if case .ok = r {
            await loadInviteStatus()
            await loadPaywall()
            // r48b：兑换成功一定广播（即使签名巧合相同），让首页/付费墙立刻重拉。
            NotificationCenter.default.post(name: .ppEntitlementsChanged, object: nil)
        }
        return r
    }

    /// r24：返回结果供首页判断分区失败；默认超时仍为 APIClient 的 30s。
    @discardableResult
    func loadPaywall(timeout: TimeInterval? = nil, lane: APIClient.RequestLane = .standard) async -> APIResult<PaywallView_> {
        let r: APIResult<PaywallView_> = await api.request("GET", "/api/paywall/entitlements",
                                                           timeout: timeout, lane: lane)
        if case .ok(let v) = r {
            paywall = v
            setTier(v.tier) // v4.2 F2：tier 唯一写口（变更 → tierChanged → 纪要页立即重拉 minutes）
        }
        return r
    }

    /// r71：后台 IAP 开关（GET /api/iap/products）。失败静默（旧服务端没有该端点时保持关闭）。
    func loadIAPStatus() async {
        struct Box: Decodable { let enabled: Bool? }
        let r: APIResult<Box> = await api.request("GET", "/api/iap/products", timeout: 8, lane: .optional)
        if case .ok(let box) = r { iapEnabled = box.enabled ?? false }
    }

    func loadCatalog() async {
        let r: APIResult<IVCatalog> = await api.request("GET", "/api/interview/catalog", auth: false)
        if case .ok(let v) = r { catalog = v }
    }

    // MARK: 公共配置（v3.13.0 FR-A：score_calib 平滑校准下发；静默失败=离线兑底 65/2，A7-2）

    // 注意：/api/config/public 为裸 JSON（带 ETag，无 ok/data 信封）——走 fetchDecoded 而非 request。
    func loadPublicConfig() async {
        struct PublicCfgBox: Codable {
            let score_calib: ScoreCalib?
        }
        if let v = await api.fetchDecoded("/api/config/public", as: PublicCfgBox.self),
           let calib = v.score_calib {
            InteractMath.calib = calib
        }
    }

    // MARK: 深挖

    func loadLatestDig() async {
        // r46a：没有进行中/已完成圆桌时不要打 /api/deepdig/report（18081 上会 404 刷日志）。
        // digState 已知 has_dig=false → 直接跳过；未知时仍请求一次（兼容未进过 state 的旧路径）。
        if let st = digState, st.has_dig == false { return }
        latestDigLoading = true
        defer { latestDigLoading = false }
        let r: APIResult<DigReport> = await api.request("GET", "/api/deepdig/report")
        // 404/NOT_FOUND 不清空已有报告（旧数据可能仍在）；其余错误同样静默保持旧值。
        if case .ok(let v) = r { latestDig = v }
    }

    // v3.9.16：拉取简历草稿字数（今日页门禁依据；PasteResumeView 保存成功后也会直接回写）
    func loadResumeStatus() async {
        let r: APIResult<ResumeDraftBox> = await api.request("GET", "/api/resume/draft")
        if case .ok(let box) = r {
            resumeDraftChars = box.text.count
        }
    }

    // MARK: 购买（mock；StoreKit 2 接线见 PaywallView 注释）

    /// mock 购买（v3.13.0 FR-D：错误透传——返回 nil=成功；非 nil=真实失败原因（APIError 原样上抛，
    /// 由 PaywallView 展示服务端文案；不再把通道关/SKU 无效/网络错折叠成同一句硬编码）
    func purchaseMock(sku: String) async -> APIError? {
        // v3.14.1 FR-A1：BuyBox 改空结构体——信封层 ok 键在 Envelope 外层，data 载荷是 PurchaseResult
        //（无 ok 键）；原先 `let ok: Bool` 导致 keyNotFound → BAD_ENVELOPE 把购买成功响应当失败弹 JSON。
        // 先例：APIClient.swift Nothing（空 Decodable）。
        struct BuyBox: Codable {}
        track("purchase_started", ["feature": "paywall", "sku": sku])
        let r: APIResult<BuyBox> = await api.request("POST", "/api/purchase/mock", body: ["sku": sku])
        if case .ok = r {
            await loadPaywall()
            return nil
        }
        if case .fail(let e) = r {
            return e
        }
        return APIError(code: "PURCHASE_FAIL", message: L10n("Order failed"))
    }

    // MARK: v6.0 学生模式（模式门 / 档案）

    /// 拉取学生档案（旧学生页面的只读数据；r126 起不再用服务端 mode 路由启动）。
    /// 静默失败——离线时不阻塞主流程。
    func loadStudentProfile() async {
        let r: APIResult<StudentProfileBox> = await api.request("GET", "/api/student/profile")
        guard case .ok(let box) = r else { return }
        studentProfile = box.profile.map { StudentProfileSummary(profile: $0) }
    }

    /// 切换模式（POST /api/student/mode + 写 UserDefaults("pp.account_mode")）
    /// 返回信封结果，调用方（我的 / 入口卡）用 .fail 做行内提示。
    @discardableResult
    func setAccountMode(_ mode: String) async -> APIResult<StudentModeBox> {
        let r: APIResult<StudentModeBox> = await api.request("POST", "/api/student/mode", body: ["mode": mode])
        if case .ok(let box) = r {
            accountMode = box.mode.isEmpty ? mode : box.mode
            UserDefaults.standard.set(accountMode ?? mode, forKey: "pp.account_mode")
            studentProfile = box.profile.map { StudentProfileSummary(profile: $0) }
        }
        return r
    }

    // MARK: - r121 三档模式（学生 / 应届早期 / 职场）

    /// 当前三档档位。accountMode 仍只有 student / professional 两值：
    ///   · professional → 职场人士（忽略残留的旧学生档位）
    ///   · student      → 本机记的学生档位（在校 / 毕业 0–2 年），没有 key 时回落「在校生 / 应届生」
    ///   · 未选          → 只返回本机已存的档位（nil = 无默认高亮）
    var studentStage: StudentModeStage? {
        switch accountMode {
        case "professional":
            return .professional
        case "student":
            if let stored = StudentModeStage.stored, stored.isStudentFlow { return stored }
            return .student
        default:
            return StudentModeStage.stored
        }
    }

    /// r126：切换模式/档位——本地立即生效（不等网络、不受 feature gate/离线阻断），
    /// 随后异步同步服务端；同步失败只标记 modeSyncNeeded（「我的」显示「稍后重试同步」）。
    /// 切完把 Tab 拉回首页：切到职场时落地职场首页（不是学生首页）。
    func switchStudentModeLocally(_ stage: StudentModeStage) {
        accountMode = stage.accountMode
        UserDefaults.standard.set(stage.accountMode, forKey: "pp.account_mode")
        StudentModeStage.store(stage)
        pendingTab = .start
        modeSyncNeeded = false
        Task { [weak self] in
            guard let self else { return }
            let r = await self.setAccountMode(stage.accountMode)
            if case .fail = r { self.modeSyncNeeded = true }
        }
    }

    /// 「我的」里的「稍后重试同步」。
    func retryModeSync() async {
        guard let stage = studentStage else { return }
        let r = await setAccountMode(stage.accountMode)
        if case .fail = r {
            modeSyncNeeded = true
        } else {
            modeSyncNeeded = false
        }
    }

    // MARK: 作用域状态重置（v3.14.1 FR-D2）

    /// 切号/登出时清账号作用域状态——与 signOut 同清单，另加深链中枢残留
    /// （pendingTab/pendingInterviewLaunch/pendingResumeRoute/pendingToolsRoute：上个账号触发的跨 Tab 深链不能常到新账号的会话里）。
    /// 旧版只登出清、登录不清：切号后上个账号的 latestDig/digState/tier/paywall/
    /// resumeDraftChars 全部残留（free 新号看到 pro 界面/旧报告串号）。
    func resetScopedState() {
        account = nil
        setTier("free")
        paywall = nil
        inviteStatus = nil
        latestDig = nil
        latestDigLoading = false
        digState = nil
        resumeDraftChars = -1
        pendingTab = nil
        pendingResumeRoute = nil
        pendingInterviewLaunch = nil
        pendingInterviewRoute = nil
        pendingToolsRoute = nil
        // v4.5 D4：随记/时间线作用域同清（旧账号事件流不串进新会话）
        timelineEvents = []
        timelineNextCursor = nil
        captureEnabled = nil
        // v4.2 F2：重评作用域状态同清（上个账号的续评横幅/入口/失败卡不串进新会话）
        rereviewPhase = .idle
        rereviewFromRoleUnlock = false
        rereviewError = nil
        // v4.2 D13：预演作用域同清（灰度探测/缓存/快改预填/重试参数不串进新账号会话）
        screeningAvailable = nil
        screeningResumesCache = nil
        pendingPolishPrefill = nil
        lastScreeningParams = nil
        // v6.0：学生模式作用域同清（模式门重新走一次；服务端模式由 loadStudentProfile 恢复）
        studentProfile = nil
        accountMode = nil
        UserDefaults.standard.removeObject(forKey: "pp.account_mode")
        // r121：三档档位也是账号作用域，切号/登出同清（旧账号回落按 account_mode 推断）
        StudentModeStage.clear()
        modeSyncNeeded = false
    }

    // MARK: 登出

    func signOut() async {
        await api.logout()
        resetScopedState() // v3.14.1 FR-D2：与切号同清单（含深链中枢残留）
    }

    /// r70：账号已删除后的本地收尾（不再请求 /api/auth/logout——服务端 session 已随级联删除失效）。
    /// 清 token + 作用域缓存 + 网络缓存/离线队列，并让根视图立刻进入登录页。
    func completeAccountDeletion() {
        api.logoutLocal()
        resetScopedState()
        URLCache.shared.removeAllCachedResponses()
        UserDefaults.standard.removeObject(forKey: "pp.pending_captures")
        // r126：账号已删除——清掉「以后默认进入这个模式」，回到首启选择/登录。
        StudentModePreference.setAutostart(false)
        forceAuth = true
    }

    /// r126：DELETE /api/account（App Store 账号删除）。成功后由调用方走 completeAccountDeletion。
    /// 服务端成功只回 {"ok":true}，用 requestVoid 避免 Envelope 因 data 缺失误判失败。
    func deleteAccount() async -> APIResult<Void> {
        await api.requestVoid("DELETE", "/api/account")
    }
}

// MARK: - v4.0 圆桌评审（直播轮询 + 纪要 + 意见交互 + 埋点收集）

extension AppState {

    /// 直播增量拉取（1s 轮询 + 游标；§5.3/§6.2）
    /// cursor 持久化在调用方（AppStorage rt_cursor_{digId}）；本方法纯透传。
    func rtLive(cursor: Int) async -> APIResult<RTLiveBox> {
        await api.request("GET", cursor > 0 ? "/api/deepdig/roundtable?cursor=\(cursor)" : "/api/deepdig/roundtable")
    }

    /// 会议纪要（minutes 端点）
    func rtMinutes() async -> APIResult<RTMinutesBox> {
        await api.request("GET", "/api/deepdig/roundtable/minutes")
    }

    /// 五角色档案卡（首页 hero / 直播座位点击 bottom sheet）
    func rtRoleIntro() async -> APIResult<RTRoleIntroBox> {
        await api.request("GET", "/api/deepdig/roundtable/role-intro")
    }

    /// 意见交互提交（op_ 前缀五 status；回包含维度展示账本 roundtable[]）
    func rtSubmitOpinion(_ update: RTInteractUpdate) async -> APIResult<RTInteractStateBox> {
        await api.request("POST", "/api/deepdig/interact", body: ["updates": [update]])
    }

    /// 润色任务发起（pro）
    func rtPolishStart(scope: [String]) async -> APIResult<RTPolishJobBox> {
        await api.request("POST", "/api/deepdig/roundtable/polish", body: ["scope": scope])
    }

    /// 润色任务轮询（4s）
    func rtPolishStatus(taskID: String) async -> APIResult<RTPolishJobBox> {
        await api.request("GET", "/api/deepdig/roundtable/polish?task_id=\(taskID)")
    }

    /// 方向重评发起（pro；30 份/月）
    func rtDirectionStart(title: String) async -> APIResult<RTDirectionJobBox> {
        await api.request("POST", "/api/deepdig/roundtable/direction", body: ["direction_title": title])
    }

    /// 方向重评轮询（4s）
    func rtDirectionStatus(taskID: String) async -> APIResult<RTDirectionJobBox> {
        await api.request("GET", "/api/deepdig/roundtable/direction?task_id=\(taskID)")
    }

    // MARK: - v4.2 F2：解锁重评（GET /api/deepdig/roundtable/rereview；购买成功后服务端自动起 job，无需客户端 POST）

    /// rereview job 状态（缺省取最新；state=none 表示从未发起）
    func rtRereviewStatus() async -> APIResult<RTRereviewBox> {
        await api.request("GET", "/api/deepdig/roundtable/rereview")
    }

    /// 购买成功 → 启动 rereview 轮询（2s 间隔、90s 兜底）：期间纪要页顶部轻横幅「续评进行中」；
    /// 终态埋 rt_rereview_success（elapsed_ms）/ rt_rereview_fail；fromRoleUnlock=圆桌角色解锁来源 →
    /// 完成后纪要页自动重拉 minutes 并滚动到第二回合分区，其它来源给常驻入口按钮。
    func startRereviewPolling(fromRoleUnlock: Bool) {
        rereviewFromRoleUnlock = fromRoleUnlock
        rereviewPhase = .running
        rereviewError = nil
        let digAtStart = digState?.dig_id
        Task { // 继承 @MainActor（AppState 类级隔离）——埋点/状态写回均主线程
            let startedAt = Date()
            var netErr: String?
            for _ in 0..<45 { // 2s × 45 = 90s 兜底
                let r: APIResult<RTRereviewBox> = await rtRereviewStatus()
                if case .ok(let box) = r {
                    switch box.state {
                    case "done":
                        let ms = Int(Date().timeIntervalSince(startedAt) * 1000)
                        analyticsTrack("rt_rereview_success", digID: box.dig_id ?? digAtStart,
                                       payload: ["elapsed_ms": ms])
                        rereviewPhase = .done
                        return
                    case "failed":
                        analyticsTrack("rt_rereview_fail", digID: box.dig_id ?? digAtStart)
                        rereviewError = box.error
                        rereviewPhase = .failed
                        return
                    default:
                        break // running / none（购买到 job 建行有竞态窗——继续等）
                    }
                } else if case .fail(let e) = r {
                    netErr = e.message // 网络抖动：静默继续至 90s 兜底（埋点纪律：永不阻塞主流程）
                }
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
            // 90s 兜底超时 → 失败态（纪要页常驻重试卡可达）
            analyticsTrack("rt_rereview_fail", digID: digAtStart)
            rereviewError = netErr
            rereviewPhase = .failed
        }
    }

    /// 失败卡「点击重试」：重拉 rereview 端点（服务端重启语义）→ 复用同一轮询动线
    func retryRereview() {
        startRereviewPolling(fromRoleUnlock: rereviewFromRoleUnlock)
    }

    /// 跨启动恢复：付费账号重进 app 时若 rereview job 仍在跑/已终态 → 恢复横幅/入口/失败卡
    func resumeRereviewIfNeeded() async {
        guard isPaid, latestDig != nil || digState != nil else { return }
        let r: APIResult<RTRereviewBox> = await rtRereviewStatus()
        if case .ok(let box) = r {
            switch box.state {
            case "running":
                startRereviewPolling(fromRoleUnlock: false) // 来源不可考 → 按其它来源（完成后给常驻入口）
            case "done":
                rereviewPhase = .done
            case "failed":
                rereviewError = box.error
                rereviewPhase = .failed
            default:
                break // none / 未知 → idle
            }
        }
    }

    // MARK: v4.0 埋点（§5.10：缓冲 + 30s/20 条批量 + 静默丢弃——埋点永不阻塞主流程）

    private struct AnalyticsBuffer {
        static var events: [[String: Any]] = []
        static var timer: Timer?
        static var timerScheduled = false // v4.2 F3：确保只调度一次
    }

    /// v4.2 F3 死代码修复：AnalyticsBuffer.timer 此前声明后从未调度——现在真正上链
    /// （Timer 30s repeating → analyticsFlush；main RunLoop .common——滚动中不暂停；幂等只调度一次）
    private func startAnalyticsTimer() {
        guard !AnalyticsBuffer.timerScheduled else { return }
        AnalyticsBuffer.timerScheduled = true
        let t = Timer(timeInterval: 30, repeats: true) { _ in
            Task { @MainActor in AppState.shared.analyticsFlush() }
        }
        RunLoop.main.add(t, forMode: .common)
        AnalyticsBuffer.timer = t
    }

    func analyticsTrack(_ name: String, digID: String? = nil, role: String? = nil, payload: [String: Any]? = nil) {
        var ev: [String: Any] = ["event_name": name]
        if let d = digID { ev["dig_id"] = d }
        if let r = role { ev["role"] = r }
        if let p = payload { ev["payload"] = p }
        AnalyticsBuffer.events.append(ev)
        if AnalyticsBuffer.events.count >= 20 {
            analyticsFlush()
        }
    }

    /// 批量上报（失败静默丢弃；调用点不 await 结果——永不阻塞主流程）
    func analyticsFlush() {
        guard !AnalyticsBuffer.events.isEmpty else { return }
        let batch = AnalyticsBuffer.events
        AnalyticsBuffer.events = []
        Task.detached { [weak self] in
            let _: APIResult<AnalyticsAckBox> = await self?.api.request("POST", "/api/analytics/batch",
                                                                        body: ["events": batch]) ?? .fail(APIError(code: "SKIP", message: ""))
        }
    }

    struct AnalyticsAckBox: Codable { let stored: Int? }
}

// MARK: - v4.2 D13：投递预演（screening —— JD × 简历对照报告；照 rtMinutes 等既有模式）

extension AppState {

    /// 特性可用性探测 + 可选简历行列表（三入口共用；404 → available=false 隐藏三入口；
    /// 行列表缓存 screeningResumesCache——对照报告头「对照对象」label 反查同源）
    @discardableResult
    func screeningResumes() async -> APIResult<ScreeningResumesBox> {
        let r: APIResult<ScreeningResumesBox> = await api.request("GET", "/api/deepdig/screening/resumes")
        if case .ok(let box) = r {
            screeningResumesCache = box
            screeningAvailable = true
        } else if case .fail(let e) = r, e.code == "NOT_FOUND" {
            screeningAvailable = false // 特性灰度关
        }
        return r
    }

    /// 发起预演（source 二选一非空；7 天内同 (简历, JD 归一化) → 200 reused=true 完整状态视图；
    /// 每次提交都留存 lastScreeningParams——失败卡「重试 = 再 POST 同参」跨页可兑底）
    func screeningStart(digID: String?, historyID: String?, jdText: String, intent: String?) async -> APIResult<ScreeningStatusBox> {
        lastScreeningParams = ScreeningStartParams(digID: digID, historyID: historyID, jdText: jdText, intent: intent)
        var source: [String: Any] = [:]
        if let d = digID, !d.isEmpty { source["dig_id"] = d }
        if let h = historyID, !h.isEmpty { source["history_id"] = h }
        var body: [String: Any] = ["source": source, "jd_text": jdText]
        if let i = intent, !i.isEmpty { body["intent"] = i }
        return await api.request("POST", "/api/deepdig/screening", body: body)
    }

    /// 状态轮询（缺省取最近一条；2s 间隔由调用方驱动；gated 态在 report 内自判定）
    func screeningStatus(id: String?) async -> APIResult<ScreeningStatusBox> {
        if let id = id, !id.isEmpty {
            return await api.request("GET", "/api/deepdig/screening?screening_id=\(id)")
        }
        return await api.request("GET", "/api/deepdig/screening")
    }

    /// 预演记录（最近 50 条；简历中枢「投递预演记录」分区数据源；报告永久可见不随权益回收）
    func screeningList() async -> APIResult<ScreeningListBox> {
        await api.request("GET", "/api/deepdig/screening/list")
    }
}
