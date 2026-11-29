// HomeView.swift — r66 首页 v3（两层滚动）。
//
// 自上而下：品牌行（无问候）→ 3 行行业动态（84pt）→ 主卡（约225）→ 两个半高卡（用法文案）→ Today（107）
// → 岗位卡（固定380–420，卡内搜索+10条内部滚动）→ 90pt 末尾留白。
// 整页自然滚动；Home tab 不再预留 68pt 根底部 inset，其它 tab 保持不变。
import SwiftUI

// MARK: - r77 首页响应式尺寸（统一 helper；不使用整页 scaleEffect）

struct HomeMetrics {
    let scale: CGFloat
    func s(_ value: CGFloat) -> CGFloat { value * scale }
    func font(_ size: CGFloat, _ weight: Font.Weight = .regular) -> Font {
        PP.font(size * scale, weight)
    }
    func icon(_ size: CGFloat, _ weight: Font.Weight = .semibold) -> Font {
        .system(size: size * scale, weight: weight)
    }
}

private struct HomeScaleKey: EnvironmentKey {
    static let defaultValue = HomeMetrics(scale: 1)
}
extension EnvironmentValues {
    var homeScale: HomeMetrics {
        get { self[HomeScaleKey.self] }
        set { self[HomeScaleKey.self] = newValue }
    }
}

struct HomeView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.homeScale) private var hs
    @ObservedObject private var tabMetrics = PPTabBarMetrics.shared
    @Environment(\.showPaywall) private var showPaywall

    // 数据（全部来自现有端点）
    @State private var status: V71HomeStatus?
    @State private var history: V71HomeHistory?
    @State private var profile: V71HomeProfile?
    @State private var recentReview: V71Review?
    @State private var interviewQuota: V71HomeInterviewQuota?
    @State private var interviewPack: V71HomeInterviewPack?
    @State private var interviewActive = false
    @State private var interviewToday = false
    @State private var directionDoneToday = HomeDailyChecklist.directionDoneToday

    // 行业动态（公开接口；无数据整条隐藏）
    @State private var industryBrief: IndustryBrief?

    // 分区块错误（可见降级，不是空数组静默）
    @State private var statusError: String?
    @State private var historyError: String?
    @State private var reviewError: String?
    @State private var inviteError: String?
    @State private var entitlementError: String?
    @State private var interviewError: String?

    // 加载状态
    @State private var hasLoaded = false
    @State private var isLoading = false
    @State private var loadGeneration = 0
    @State private var lastLoadedAt: Date?
    @State private var loadStartedAt: Date?
    @State private var revealElapsedMs: Int?
    @State private var coreRevealTask: Task<Void, Never>?
    @State private var optionalLoadTasks: [Task<Void, Never>] = []
    @State private var jobPicksTask: Task<Void, Never>?
    @State private var jobPicksLoading = false
    @State private var jobPicksStartedGeneration: Int?
    @State private var jobPicksResumeID: String?

    private enum LoadBudget {
        static let coreRequest: TimeInterval = 7
        static let optionalRequest: TimeInterval = 6
        static let revealNanos: UInt64 = 1_500_000_000
        static let reappearRefreshInterval: TimeInterval = 60
    }

    /// r24 验收钩子：Debug + PP_HOME_TIMING=1 时把首屏揭示毫秒数挂到主卡 kicker 上。
    private struct RevealTimingValue: ViewModifier {
        let ms: Int?

        @ViewBuilder
        func body(content: Content) -> some View {
            #if DEBUG
            if ProcessInfo.processInfo.environment["PP_HOME_TIMING"] == "1", let ms {
                content.accessibilityIdentifier("home.main.reveal.\(ms)")
            } else {
                content
            }
            #else
            content
            #endif
        }
    }

    // 导航
    @State private var goNewReview = false
    @State private var reviewNavID: String?
    @State private var versionNavID: String?
    @State private var goVariant = false
    @State private var goDirection = false
    @State private var goIndustry = false
    @State private var goJobs = false
    @State private var goJobsDirections = false
    @State private var jobPicks: [JobCard] = []
    @State private var jobsError: String?
    @State private var jobsSearchText = ""
    @State private var jobsSearchResults: [JobCard] = []
    @State private var jobsSearchError: String?
    @State private var jobsSearchLoading = false
    @State private var jobsSearchTask: Task<Void, Never>?
    @State private var qaJob: JobCard?
    @State private var qaOpened = false

    @State private var reviewPollTask: Task<Void, Never>?
    @State private var showInvite = false
    @FocusState private var jobsSearchFocused: Bool

    // MARK: - 派生状态

    private var isStudent: Bool { app.accountMode == "student" }

    private var tier: String {
        if let t = app.paywall?.v71_tier?.lowercased(), !t.isEmpty { return t }
        if let t = status?.tier?.lowercased(), !t.isEmpty { return t }
        switch app.tier {
        case "pro": return "standard"
        case "basic": return "brag"
        default: return app.tier.lowercased()
        }
    }

    private var reviewRemaining: Int? {
        status?.review_remaining ?? status?.review_quota?.remaining
    }

    private var inviteMode: Bool {
        if let p = status?.payments_enabled { return p == false }
        if let p = app.inviteStatus?.payments_enabled { return p == false }
        return false
    }

    private var inviteState: V71InviteState? {
        status?.invite ?? app.inviteStatus?.invite
    }

    /// 当前简历：is_master 优先，其次 is_current，再取最新 review_rewrite，最后第一条（服务端已倒序）。
    private var currentVersion: V71HomeResumeVersion? {
        guard let versions = history?.versions, !versions.isEmpty else { return nil }
        if let master = versions.first(where: { $0.isMaster }) { return master }
        if let current = versions.first(where: { $0.isCurrent }) { return current }
        if let rewrite = versions.first(where: { $0.source == "review_rewrite" }) { return rewrite }
        return versions.first
    }

    private var hasMasterResume: Bool { currentVersion != nil }

    private var canStartReview: Bool {
        if tier == "brag" { return false }
        if let remaining = reviewRemaining { return remaining > 0 }
        return true
    }

    // MARK: - 主卡 CTA 状态（沿用旧版 5-seat panel 卡逻辑）

    private enum HomeCTA {
        case start
        case running(String)
        case ready(String)
        case failed(V71Review)
        case hasVersion(V71HomeResumeVersion)
    }

    private var cta: HomeCTA {
        if let r = recentReview {
            switch r.status {
            case "queued", "running":
                return .running(r.review_id)
            case "done":
                if reviewNeedsGeneration(r) { return .ready(r.review_id) }
            case "failed":
                if currentVersion == nil { return .failed(r) }
            default:
                break
            }
        }
        if let v = currentVersion { return .hasVersion(v) }
        return .start
    }

    private enum CTASecondary {
        case newReview
        case viewReview(String)
        case viewVersion(String)
        case upgrade
    }

    private var ctaSecondary: CTASecondary? {
        switch cta {
        case .start:
            return nil
        case .running, .ready:
            return .newReview
        case .failed(let r):
            return .viewReview(r.review_id)
        case .hasVersion(let v):
            // 旧版层级：主按钮是 Run a new review，次入口是 View current resume；
            // 额度用完时主按钮退回查看版本，次入口给升级/邀请码。
            return canStartReview ? .viewVersion(v.id) : .upgrade
        }
    }

    // MARK: - Body

    var body: some View {
        GeometryReader { geo in
            NavigationStack {
                ScrollViewReader { proxy in
                    ScrollView {
                    // A7：用外层几何原点 + 浮岛真实 frame 计算可用高度；
                    // 避免 ScrollView 内 contentTop 在安全区/滚动下抖动。
                    let islandTop = tabMetrics.frameInWindow.minY > 0
                        ? tabMetrics.frameInWindow.minY
                        : geo.size.height + geo.frame(in: .global).minY - PPTabBar.contentInset
                    // F：整体缩放（字号/卡片/内边距/图标同倍率），间距单独 clamp(8…24)。
                    let scale = min(1.15, max(0.92, geo.size.width / 390))
                    // 外层 GeometryReader 的 frame 已经位于安全区下沿；不要再加 safeAreaInsets.top（会双重扣减）。
                    let contentTop = geo.frame(in: .global).minY
                    let targetHeight = max(0, islandTop - contentTop - 8)
                    A7HomeLayout(available: targetHeight,
                                 minGap: 8,
                                 maxGap: 24,
                                 stretchIndex: nil) {
                        // ① A7 品牌行（问候 + N 标 + NoteToOffer）
                        HomeHeader(
                            greeting: greeting,
                            inviteLine: heroInviteLine,
                            inviteActive: inviteState?.active == true,
                            onInviteTap: { showInvite = true }
                        )

                        // 分区错误：各自可见降级 + 重试
                        if let e = inviteError {
                            inlineError(e) { Task { await loadInvite() } }
                        }
                        if let e = entitlementError {
                            inlineError(e) { Task { await loadEntitlements(force: true) } }
                        }
                        if let e = interviewError {
                            inlineError(e) { Task { await loadInterview() } }
                        }
                        if let e = statusError {
                            inlineError(e) { Task { await loadStatus() } }
                        }

                        if isLoading && !hasLoaded {
                            loadingCard
                        } else {
                            // ② 主卡（5-seat，现有内容）
                            mainReviewCard
                            // ③ 两张次卡
                            secondaryCards
                            // ④ 三格状态
                            statusStats
                            // ⑤ Jobs for you（2 条跨方向 + View all）——旧岗位大卡不再渲染
                            jobsForYouSection
                                .id("home.jobs")
                        }
                    }
                    .padding(.horizontal, hs.s(20))
                    .padding(.top, hs.s(0))
                }
                .background(PP.bg.ignoresSafeArea())
                .refreshable { await loadAll(force: true) }
                // r66：首页无大标题、无右上角 Career；刷新仍可用下拉手势。
                .toolbar(.hidden, for: .navigationBar)
                .ppKeyboardDone()
                .onAppear {
                    if !hasLoaded {
                        Task { await loadAll() }
                    } else if !isLoading,
                              lastLoadedAt.map({ Date().timeIntervalSince($0) > LoadBudget.reappearRefreshInterval }) ?? true {
                        Task { await loadAll(force: true) }
                    }
                    directionDoneToday = HomeDailyChecklist.directionDoneToday
                    if !qaOpened, ProcessInfo.processInfo.environment["PP_JOBS"] == "1" {
                        qaOpened = true
                        goJobs = true
                    }
                    // r74 QA（仅 env）：直接打开方向卡页/方向详情，供截图。
                    if !qaOpened, ProcessInfo.processInfo.environment["PP_QA_JOBS_DIRECTIONS"] == "1" {
                        qaOpened = true
                        goJobsDirections = true
                    }
                    // QA：直接打开额度提示所在的首屏（仅环境变量，正常启动不生效）。
                    if !qaOpened, let flow = ProcessInfo.processInfo.environment["PP_OPEN_FLOW"] {
                        switch flow {
                        case "review": qaOpened = true; goNewReview = true
                        case "direction": qaOpened = true; goDirection = true
                        default: break
                        }
                    }
                }
                .onReceive(app.$paywall) { paywall in
                    if paywall != nil { entitlementError = nil }
                    guard hasLoaded, !isLoading else { return }
                    Task { await reloadStatusOnly() }
                }
                .onDisappear { reviewPollTask?.cancel(); jobsSearchTask?.cancel() }
                .navigationDestination(isPresented: $goNewReview) { ReviewFlowV71View() }
                .navigationDestination(item: $reviewNavID) { rid in
                    ReviewFlowV71View(initialReviewID: rid)
                }
                .navigationDestination(item: $versionNavID) { vid in
                    VersionDetailView(historyID: vid)
                }
                .navigationDestination(isPresented: $goVariant) { VariantV71View() }
                .navigationDestination(isPresented: $goDirection) { DirectionV71View() }
                .navigationDestination(isPresented: $goIndustry) {
                    HomeIndustryFeedView(events: industryEvents,
                                         updatedAt: industryBriefResolved?.updated_at)
                }
                .navigationDestination(isPresented: $goJobs) { JobDiscoveryView() }
                .navigationDestination(isPresented: $goJobsDirections) { JobsDirectionsView() }
                .navigationDestination(item: $qaJob) { job in
                    JobDetailView(jobID: job.id, initial: job,
                                  context: JobSearchContext(direction: currentVersion?.position ?? "",
                                                            resumeID: currentVersion?.id ?? ""))
                }
                .sheet(isPresented: $showInvite) {
                    NavigationStack {
                        InviteV71View()
                            .toolbar {
                                ToolbarItem(placement: .cancellationAction) {
                                    Button(L10n("Close")) { showInvite = false }
                                }
                            }
                    }
                }
                // QA 截图钩子：PP_HOME_SCROLL=jobs 时滚到岗位段（仅环境变量触发，不影响正常使用）。
                .task {
                    guard ProcessInfo.processInfo.environment["PP_HOME_SCROLL"] == "jobs" else { return }
                    // 第一张方向卡在 section 内异步加载；滚动目标始终存在。
                    try? await Task.sleep(nanoseconds: 1_200_000_000)
                    withAnimation(.easeInOut(duration: 0.35)) {
                        proxy.scrollTo("home.jobs", anchor: .top)
                    }
                }
                }
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: .ppEntitlementsChanged)) { _ in
            Task { await loadAll(force: true) }
        }
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .task {
            guard ProcessInfo.processInfo.environment["PP_QA_FOCUS_JOBS_SEARCH"] == "1" else { return }
            try? await Task.sleep(nanoseconds: 2_500_000_000)
            jobsSearchFocused = true
        }
    }

    // MARK: - ① 品牌行数据

    private var heroInviteLine: String? {
        guard inviteMode, let inv = inviteState else { return nil }
        // 顶部只留一个很小的入口（参考图没有额外 chip），完整邀请说明在 Invite 页。
        if inv.active == true { return L10n("{0} days left", inv.days_remaining ?? 0) }
        if inv.expired == true { return L10n("Beta ended") }
        return L10n("Invite code")
    }

    private var greeting: String {
        let h = Calendar.current.component(.hour, from: Date())
        let time: String
        switch h {
        case 5..<11: time = L10n("Good morning")
        case 11..<13: time = L10n("Good afternoon")
        case 13..<18: time = L10n("Good afternoon")
        default: time = L10n("Good evening")
        }
        if let name = profile?.name?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty {
            if let first = name.split(separator: " ").first, name.contains(" ") {
                return L10n("{0}, {1}", time, String(first))
            }
            return L10n("{0}, {1}", time, name)
        }
        return time
    }

    // MARK: - ③ 主卡（旧版 5-seat panel 内容与层级）

    private var mainReviewCard: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 8) {
                Text(L10n("5-SEAT REVIEW"))
                    .font(hs.font(11, .bold))
                    .tracking(0.6)
                    .foregroundColor(PP.accentText)
                    .lineLimit(1)
                    .minimumScaleFactor(0.85)
                    .modifier(RevealTimingValue(ms: revealElapsedMs))
                Spacer(minLength: 6)
                PPSeatRings(ringSize: 16, lineWidth: 2.0, overlap: 3.0)
            }

            if let v = currentVersion {
                Text(heroTitle(v))
                    .font(hs.font(HomeType.mainTitle, .bold))
                    .foregroundColor(PP.textHi)
                    .lineLimit(2)
                    .minimumScaleFactor(0.9)
                    .frame(minHeight: 68, alignment: .topLeading)
                    .accessibilityIdentifier("home.main.title")

                HStack(spacing: 8) {
                    Text(heroMetaLine1(v))
                        .font(hs.font(HomeType.meta))
                        .foregroundColor(PP.textMid)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                    Spacer(minLength: 4)
                    Text(ctaEntitlementChip)
                        .font(hs.font(HomeType.meta, .semibold))
                        .foregroundColor(ctaEntitlementTint)
                        .lineLimit(1)
                        .padding(.horizontal, hs.s(8))
                        .padding(.vertical, hs.s(4))
                        .background(ctaEntitlementTint.opacity(0.14).clipShape(Capsule()))
                }

                Button(action: handlePrimaryCTA) {
                    PPPrimaryButton(title: primaryCTATitle, height: hs.s(52))
                }
                .buttonStyle(PPPrimaryButtonStyle())
                .accessibilityIdentifier("home.hero.cta")

                if let secondary = ctaSecondary {
                    Button(action: { handleSecondaryCTA(secondary) }) {
                        HStack(spacing: 4) {
                            Text(secondaryCTATitle(secondary))
                                .font(hs.font(HomeType.body, .semibold))
                            Image(systemName: "chevron.right")
                                .font(.system(size: hs.s(11), weight: .semibold))
                        }
                        .foregroundColor(PP.accentText)
                        .frame(minHeight: hs.s(26))
                    }
                    .buttonStyle(.plain)
                }
            } else if let e = historyError {
                inlineError(e) { Task { await loadHistory() } }
            } else if history == nil {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Loading your resume…"))
                        .font(hs.font(HomeType.body))
                        .foregroundColor(PP.textMid)
                    Spacer(minLength: 0)
                }
                .frame(minHeight: 120, alignment: .center)
            } else {
                Text(L10n("Start with one master resume review"))
                    .font(hs.font(24, .bold))
                    .foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
                Text(isStudent ? L10n("The first internship resume, starting from the course/club/project")
                                : L10n("Paste your resume once, get a five-seat review, and turn it into an application-ready version."))
                    .font(hs.font(HomeType.body))
                    .foregroundColor(PP.textMid)
                    .lineLimit(3)
                    .fixedSize(horizontal: false, vertical: true)
                Button(action: handlePrimaryCTA) {
                    PPPrimaryButton(title: primaryCTATitle)
                }
                .buttonStyle(PPPrimaryButtonStyle())
                .accessibilityIdentifier("home.hero.cta")
                heroStepsStrip
            }

            if let state = ctaStateLine, showStateLine {
                Text(state)
                    .font(hs.font(HomeType.body))
                    .foregroundColor(PP.textMid)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let e = reviewError {
                inlineError(e) { Task { await loadRecentReview() } }
            }
            Spacer(minLength: 0)
        }
        .padding(hs.s(16))
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(heroBackground)
        .overlay(
            RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
                .stroke(PP.accent.opacity(0.22), lineWidth: 1.2)
        )
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("home.main")
    }

    private var heroBackground: some View {
        ZStack {
            PP.bgCard
            LinearGradient(colors: [PP.accent.opacity(0.05), .clear],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
        }
        .clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous))
    }

    private func heroTitle(_ v: V71HomeResumeVersion) -> String {
        if let p = v.position?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty { return p }
        return L10n("Master resume")
    }

    private func heroMetaLine1(_ v: V71HomeResumeVersion) -> String {
        var parts: [String] = [L10nFormat.shortDate(v.created_at)]
        if let n = history?.versions.count, n > 0 {
            parts.append(n == 1 ? L10n("1 version") : L10n("{0} versions", n))
        }
        return parts.joined(separator: " · ")
    }

    /// 主卡右上角徽标：按真实权益说真话（标准=五席评审；Brag=需标准；免费=首场免费）。
    private var ctaEntitlementChip: String {
        switch tier {
        case "standard": return L10n("Five-seat review")
        case "brag": return L10n("Standard membership required")
        default: return L10n("First review free")
        }
    }

    private var ctaEntitlementTint: Color {
        switch tier {
        case "standard": return PP.green
        case "brag": return PP.yellow
        default: return PP.accent
        }
    }

    private var primaryCTATitle: String {
        switch cta {
        case .start:
            return isStudent ? L10n("Start your first review · The first review is free")
                             : L10n("Start review · First one free")
        case .running:
            return L10n("View review progress")
        case .ready:
            return L10n("Continue to confirm & generate")
        case .failed:
            return L10n("Start a new review")
        case .hasVersion:
            return canStartReview ? L10n("Run a new review") : L10n("View current resume")
        }
    }

    private func secondaryCTATitle(_ secondary: CTASecondary) -> String {
        switch secondary {
        case .newReview: return L10n("Facts changed? Run a new review")
        case .viewReview: return L10n("View last review")
        case .viewVersion: return L10n("View current resume")
        case .upgrade: return inviteMode ? L10n("Enter an invite code") : L10n("Upgrade")
        }
    }

    private var showStateLine: Bool {
        switch cta {
        case .start, .failed: return true
        case .hasVersion, .running, .ready: return false
        }
    }

    private var ctaStateLine: String? {
        switch cta {
        case .start:
            return nil
        case .running:
            return L10n("Five-seat review in progress · You can leave and pick up where you left off.")
        case .ready:
            return L10n("Review complete. Confirm the edits to generate your full resume.")
        case .failed:
            return L10n("Last review didn't finish · Start again; existing versions are unaffected.")
        case .hasVersion(let v):
            let n = history?.versions.count ?? 1
            if n == 1 {
                return L10n("1 version · Updated {0} · A new review uses 1 review credit.", L10nFormat.shortDate(v.created_at))
            }
            return L10n("{0} versions · Updated {1} · A new review uses 1 review credit.", n, L10nFormat.shortDate(v.created_at))
        }
    }

    private var heroStepsStrip: some View {
        HStack(spacing: 10) {
            heroStep("1.circle.fill", L10n("Paste"))
            heroStep("2.circle.fill", L10n("Review"))
            heroStep("3.circle.fill", L10n("Generate"))
        }
        .padding(.top, hs.s(2))
    }

    private func heroStep(_ icon: String, _ text: String) -> some View {
        HStack(spacing: 4) {
            Image(systemName: icon)
                .font(hs.icon(15))
                .foregroundColor(PP.accentText)
            Text(text)
                .font(hs.font(HomeType.meta))
                .foregroundColor(PP.textMid)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
        }
    }

    private func handlePrimaryCTA() {
        switch cta {
        case .start, .failed:
            goNewReview = true
        case .hasVersion(let v):
            if canStartReview { goNewReview = true } else { versionNavID = v.id }
        case .running(let id), .ready(let id):
            reviewNavID = id
        }
    }

    private func handleSecondaryCTA(_ secondary: CTASecondary) {
        switch secondary {
        case .newReview:
            goNewReview = true
        case .viewReview(let id):
            reviewNavID = id
        case .viewVersion(let id):
            versionNavID = id
        case .upgrade:
            if inviteMode { showInvite = true } else { openPaywall() }
        }
    }

    // MARK: - ④ A7 三格状态

    private var statusStats: some View {
        HStack(spacing: 10) {
            statCell(reviewCreditText, label: L10n("review credits"), id: "home.stat.review")
            statCell(interviewCreditText, label: L10n("interviews left"), id: "home.stat.interview")
            statCell(bragCountText, label: L10n("brag notes"), id: "home.stat.brag")
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("home.stats")
    }

    private func statCell(_ value: String, label: String, id: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(value)
                .font(hs.font(19, .bold))
                .foregroundColor(PP.textHi)
                .lineLimit(1).minimumScaleFactor(0.75)
            Text(label)
                .font(hs.font(10.5, .medium))
                .foregroundColor(PP.textMid)
                .lineLimit(1).minimumScaleFactor(0.8)
        }
        .padding(hs.s(16))
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous)))
        .accessibilityIdentifier(id)
    }

    private var reviewCreditText: String {
        if let n = reviewRemaining { return "\(n)" }
        return "—"
    }

    private var interviewCreditText: String {
        guard interviewQuota != nil || interviewPack != nil else { return "—" }
        // r72 面试钱包已改为半次单位；面试包 left 同单位。界面显示 units/2。
        let full = interviewQuota?.full_left ?? 0
        let pack = interviewPack?.left ?? 0
        return InterviewParams.unitsText(full + pack)
    }

    private var bragCountText: String {
        if let n = status?.brag?.total { return "\(n)" }
        if let n = status?.brag?.streak { return "\(n)" }
        return "—"
    }

    // MARK: - ⑤ A7 Jobs for you（嵌入第一张方向卡 + View all）

    private var jobsForYouSection: some View {
        HomeDirectionJobsSection { goJobsDirections = true }
    }

    private func homeJobRow(_ job: JobCard) -> some View {
        HStack(spacing: 8) {
            Circle().fill(PP.accent).frame(width: hs.s(7), height: hs.s(7))
            Text(job.companyText)
                .font(hs.font(14, .semibold)).foregroundColor(PP.textHi)
                .lineLimit(1)
            Text("· " + job.titleText)
                .font(hs.font(14)).foregroundColor(PP.textMid)
                .lineLimit(1)
            Spacer(minLength: 6)
            Text(job.locationText)
                .font(hs.font(11.5)).foregroundColor(PP.textLow)
                .lineLimit(1).minimumScaleFactor(0.75)
        }
        .padding(.horizontal, hs.s(14))
        .padding(.vertical, hs.s(12))
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous)
            .strokeBorder(PP.hairline, lineWidth: 1))
        .contentShape(Rectangle())
    }

    // MARK: - ④ 两个半高卡（保持现有内容与入口）

    private var secondaryCards: some View {
        HStack(spacing: 12) {
            Button(action: handleVariantTap) {
                secondaryCard(icon: "target", tint: PP.blue,
                              title: L10n("Resume variants"),
                              sub: variantSubtitle)
            }
            .buttonStyle(.plain)

            Button(action: handleDirectionTap) {
                secondaryCard(icon: "safari", tint: PP.violet,
                              title: L10n("Direction"),
                              sub: directionSubtitle)
            }
            .buttonStyle(.plain)
        }
    }

    private func secondaryCard(icon: String, tint: Color, title: String, sub: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                PPIconTile(symbol: icon, tint: tint, size: hs.s(28))
                Spacer(minLength: 0)
                Image(systemName: "chevron.right")
                    .font(.system(size: hs.s(11), weight: .semibold))
                    .foregroundColor(PP.textLow)
            }
            Text(title)
                .font(hs.font(15, .semibold))
                .foregroundColor(PP.textHi)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
            Text(sub)
                .font(hs.font(HomeType.meta))
                .foregroundColor(PP.textMid)
                .lineLimit(3)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(hs.s(12))
        .frame(maxWidth: .infinity, minHeight: 128, maxHeight: 128, alignment: .topLeading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(
            RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
                .stroke(tint.opacity(0.16), lineWidth: 1)
        )
    }

    private var variantSubtitle: String {
        L10n("Pick a version + JD. Reuse a reviewed version to tailor faster.")
    }

    private func handleVariantTap() {
        if inviteMode, tier != "standard" {
            showInvite = true
            return
        }
        if tier == "free" && !hasMasterResume {
            openPaywall()
        } else {
            goVariant = true
        }
    }

    private var directionSubtitle: String {
        L10n("Start with a direction. Turn it into a ready target list.")
    }

    private func handleDirectionTap() {
        if inviteMode, tier != "standard" {
            showInvite = true
            return
        }
        if tier == "brag" {
            openPaywall()
        } else {
            HomeDailyChecklist.markDirectionDone()
            directionDoneToday = true
            goDirection = true
        }
    }

    // MARK: - ⑤ Today 三件事

    private enum StatusKind: String, Hashable {
        case brag, interview, member
    }

    private var todayTasks: [HomeTodayTask] {
        [
            HomeTodayTask(kind: .brag, title: L10n("Log a brag"),
                          done: (status?.brag?.streak ?? 0) > 0),
            HomeTodayTask(kind: .direction, title: L10n("Explore a direction"),
                          done: directionDoneToday),
            HomeTodayTask(kind: .interview, title: L10n("Practice one interview question"),
                          done: interviewToday)
        ]
    }

    private func handleTodayTap(_ kind: HomeTodayTask.Kind) {
        switch kind {
        case .brag: handleStatusTap(.brag)
        case .direction: handleDirectionTap()
        case .interview: handleStatusTap(.interview)
        }
    }

    private func handleStatusTap(_ kind: StatusKind) {
        switch kind {
        case .brag:
            app.pendingTab = .capture
        case .interview:
            if interviewActive || (interviewQuota?.full_left ?? 0) > 0 || (interviewPack?.left ?? 0) > 0 {
                app.pendingTab = .interview
            } else {
                showPaywall.wrappedValue = PaywallContext(reason: .interviewQuota)
            }
        case .member:
            if tier == "standard" {
                app.pendingTab = .me
            } else if inviteMode {
                showInvite = true
            } else {
                openPaywall()
            }
        }
    }

    // MARK: - ② 行业动态数据（/api/industry/brief）

    private var industryBriefResolved: IndustryBrief? { industryBrief ?? app.industry }

    private var industryEvents: [IndustryBrief.Event] {
        guard let brief = industryBriefResolved else { return [] }
        var out: [IndustryBrief.Event] = []
        func add(_ event: IndustryBrief.Event) {
            guard !out.contains(where: { sameIndustryEvent($0, event) }) else { return }
            out.append(event)
        }
        brief.carousel.forEach(add)
        brief.events.forEach(add)
        return Array(out.prefix(30))
    }

    private var industryHeadline: IndustryBrief.Event? { industryEvents.first }

    private func sameIndustryEvent(_ a: IndustryBrief.Event, _ b: IndustryBrief.Event) -> Bool {
        if let x = a.id, let y = b.id, !x.isEmpty, !y.isEmpty { return x == y }
        return a.company == b.company && a.at == b.at
    }

    // MARK: - ⑥ 岗位（两层滚动：卡内搜索 + 10 条内部滚动；卡高自适应）

    /// 按屏幕高度分配，380–420pt；390×844 上约 405pt。
    private func jobCardHeight(for screenHeight: CGFloat) -> CGFloat {
        min(max(screenHeight * 0.48, 380), 420)
    }

    private func jobPicksSection(height: CGFloat) -> some View {
        let query = jobsSearchText.trimmingCharacters(in: .whitespacesAndNewlines)
        let rows = query.isEmpty ? jobPicks : jobsSearchResults
        let error = query.isEmpty ? jobsError : jobsSearchError
        let loading = query.isEmpty ? jobPicksLoading : jobsSearchLoading

        return VStack(spacing: 0) {
            // 卡内顶部：搜索条（职位 / 公司 / 地点；300ms 防抖 GET /api/jobs?q=）
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: hs.s(13), weight: .semibold))
                    .foregroundColor(PP.textLow)
                TextField(L10n("Search roles, companies, locations"), text: $jobsSearchText)
                    .font(hs.font(HomeType.body))
                    .foregroundColor(PP.textHi)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.search)
                    .accessibilityIdentifier("home.jobs.search")
                    .focused($jobsSearchFocused)
                    .onChange(of: jobsSearchText) { _, _ in onJobsSearchChanged() }
                if !jobsSearchText.isEmpty {
                    Button {
                        jobsSearchText = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(hs.icon(14))
                            .foregroundColor(PP.textLow)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text(L10n("Clear")))
                }
            }
            .padding(.horizontal, hs.s(10))
            .frame(height: hs.s(34))
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
            .overlay(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .strokeBorder(PP.hairline, lineWidth: 1)
            )
            .padding(.horizontal, hs.s(12))
            .padding(.top, hs.s(10))
            .padding(.bottom, hs.s(8))

            if let error, rows.isEmpty {
                VStack(spacing: 8) {
                    Text(error)
                        .font(hs.font(HomeType.meta))
                        .foregroundColor(PP.textMid)
                        .multilineTextAlignment(.center)
                        .lineLimit(3)
                    Button {
                        if query.isEmpty {
                            startJobPicksIfNeeded(generation: loadGeneration, force: true)
                        } else {
                            onJobsSearchChanged()
                        }
                    } label: {
                        Text(L10n("Retry"))
                            .font(hs.font(HomeType.meta, .semibold))
                            .foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .padding(.horizontal, hs.s(16))
            } else if rows.isEmpty {
                VStack(spacing: 8) {
                    if loading {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Matching roles…"))
                            .font(hs.font(HomeType.meta))
                            .foregroundColor(PP.textMid)
                    } else if query.isEmpty {
                        Text(L10n("No matched roles yet · Explore jobs from public ATS boards"))
                            .font(hs.font(HomeType.meta))
                            .foregroundColor(PP.textMid)
                            .multilineTextAlignment(.center)
                    } else {
                        Text(L10n("No roles match this search"))
                            .font(hs.font(HomeType.meta))
                            .foregroundColor(PP.textMid)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .padding(.horizontal, hs.s(16))
            } else {
                ScrollView {
                    LazyVStack(spacing: 8) {
                        ForEach(Array(rows.prefix(10).enumerated()), id: \.element.id) { pair in
                            NavigationLink {
                                JobDetailView(jobID: pair.element.id, initial: pair.element,
                                              context: JobSearchContext(direction: currentVersion?.position ?? "",
                                                                        resumeID: currentVersion?.id ?? ""))
                            } label: {
                                jobPickLine(pair.element)
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("home.jobs.row.\(pair.offset + 1)")
                        }
                    }
                    .padding(.horizontal, hs.s(12))
                    .padding(.bottom, hs.s(12))
                }
                .scrollIndicators(.hidden)
                .scrollDismissesKeyboard(.interactively)
                .overlay(alignment: .top) {
                    if loading {
                        ProgressView().tint(PP.accentText).padding(.top, hs.s(4))
                    }
                }
            }
        }
        .frame(maxWidth: .infinity)
        .frame(height: height)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(
            RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
                .strokeBorder(PP.hairline, lineWidth: 1)
        )
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("home.jobs.card")
    }

    /// 一个岗位一行：公司 · 职位 · 地点；职位 14 regular，公司/地点 11，行距 8。
    private func jobPickLine(_ job: JobCard) -> some View {
        (Text(job.companyText + " · ")
            .font(hs.font(HomeType.meta))
            .foregroundColor(PP.textMid)
         + Text(job.titleText)
            .font(hs.font(HomeType.jobTitle, .regular))
            .foregroundColor(PP.textHi)
         + Text(" · " + job.locationText)
            .font(hs.font(HomeType.meta))
            .foregroundColor(PP.textMid))
            .lineLimit(1)
            .truncationMode(.tail)
            .padding(.vertical, hs.s(4))
            .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
            .contentShape(Rectangle())
    }

    private func onJobsSearchChanged() {
        jobsSearchTask?.cancel()
        let q = jobsSearchText.trimmingCharacters(in: .whitespacesAndNewlines)
        if q.isEmpty {
            jobsSearchResults = []
            jobsSearchError = nil
            jobsSearchLoading = false
            return
        }
        jobsSearchLoading = true
        jobsSearchTask = Task {
            try? await Task.sleep(nanoseconds: 300_000_000)
            if Task.isCancelled { return }
            await loadJobSearch(q)
        }
    }

    @MainActor
    private func loadJobSearch(_ q: String) async {
        let resumeID = currentVersion?.id ?? ""
        let direction = currentVersion?.position ?? ""
        let r = await JobAPI.shared.list(q: q, direction: direction, location: "United States", remote: false,
                                         visa: "", limit: 10, cursor: "", resumeID: resumeID,
                                         timeout: LoadBudget.optionalRequest, lane: .core)
        guard q == jobsSearchText.trimmingCharacters(in: .whitespacesAndNewlines) else { return }
        jobsSearchLoading = false
        switch r {
        case .ok(let res):
            jobsSearchResults = res.items ?? []
            jobsSearchError = nil
        case .fail(let e):
            jobsSearchResults = []
            jobsSearchError = L10n("Couldn't search roles: {0}", e.message)
        }
    }

    @MainActor
    private func loadJobPicks(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        #if DEBUG
        if ProcessInfo.processInfo.environment["PP_QA_HOME_JOBS"] == "1" {
            let json = """
            [{"id":"qa-home-1","company":"Stripe","title":"Backend Engineer","location":"San Francisco, CA","posted_at":"2026-11-23T00:00:00Z"},
             {"id":"qa-home-2","company":"Grab","title":"Software Engineer, Payments","location":"Remote - US","remote":true,"posted_at":"2026-11-23T00:00:00Z"}]
            """
            if let d = json.data(using: .utf8) {
                jobPicks = (try? JSONDecoder().decode([JobCard].self, from: d)) ?? []
                jobsError = nil
                jobPicksLoading = false
                return
            }
        }
        #endif
        let resumeID = currentVersion?.id ?? ""
        jobPicksResumeID = resumeID
        // A7：跨方向混排取最新 2 条；后端 mixed 快接口（忽略 location/resume，约 83ms）。
        let r = await JobAPI.shared.list(q: "", direction: "", location: "", remote: false,
                                         visa: "", limit: 2, cursor: "", resumeID: "",
                                         mixed: true,
                                         timeout: LoadBudget.optionalRequest, lane: .core)
        guard generation == loadGeneration else { return }
        jobPicksLoading = false
        switch r {
        case .ok(let res):
            jobPicks = res.items ?? []
            jobsError = nil
        case .fail(let e):
            jobsError = L10n("Couldn't load job recommendations: {0}", e.message)
        }
        if resumeID != (currentVersion?.id ?? "") {
            startJobPicksIfNeeded(generation: generation, force: true)
        }
    }

    // MARK: - 交互

    private func openPaywall() {
        showPaywall.wrappedValue = PaywallContext(reason: .generic)
    }

    // MARK: - 数据加载（r24：核心区 2s 首屏 + 可选区分区降级）

    @MainActor
    private func loadAll(force: Bool = false) async {
        guard !isLoading else { return }
        if hasLoaded && !force { return }
        isLoading = true
        loadGeneration &+= 1
        let generation = loadGeneration
        loadStartedAt = Date()
        jobPicksTask?.cancel()
        jobPicksTask = nil
        jobPicksLoading = false
        jobPicksStartedGeneration = nil
        jobPicksResumeID = nil
        if !hasLoaded {
            statusError = nil; historyError = nil; reviewError = nil
            inviteError = nil; entitlementError = nil; interviewError = nil
        }
        startOptionalLoads(generation: generation)
        await loadCore(generation: generation)
        if let serverID = status?.recent_review_id, !serverID.isEmpty, recentReview?.review_id != serverID {
            optionalLoadTasks.append(Task { await loadRecentReview(generation: generation) })
        }
        if !qaOpened, let jid = ProcessInfo.processInfo.environment["PP_JOB_ID"], !jid.isEmpty {
            qaOpened = true
            qaJob = JobCard(id: jid)
        }
        lastLoadedAt = Date()
        isLoading = false
    }

    @MainActor
    private func startOptionalLoads(generation: Int) {
        optionalLoadTasks.forEach { $0.cancel() }
        optionalLoadTasks = [
            Task { await loadEntitlements(generation: generation) },
            Task { await loadInterview(generation: generation) },
            Task { await loadInvite(generation: generation) },
            Task { await loadRecentReview(generation: generation) },
            Task { await loadIndustryBrief(generation: generation) }
        ]
    }

    @MainActor
    private func loadCore(generation: Int) async {
        coreRevealTask?.cancel()
        coreRevealTask = Task { @MainActor in
            try? await Task.sleep(nanoseconds: LoadBudget.revealNanos)
            guard !Task.isCancelled, generation == loadGeneration else { return }
            revealCore(generation: generation, deadlineExpired: true)
        }
        async let s: Void = loadStatus(generation: generation)
        async let h: Void = loadHistory(generation: generation)
        async let p: Void = loadProfile(generation: generation)
        _ = await (s, h, p)
        coreRevealTask?.cancel()
        coreRevealTask = nil
        revealCore(generation: generation, deadlineExpired: false)
    }

    @MainActor
    private func revealCore(generation: Int, deadlineExpired: Bool) {
        guard generation == loadGeneration else { return }
        if !hasLoaded {
            hasLoaded = true
            if status == nil && statusError == nil {
                statusError = deadlineExpired
                    ? L10n("Status is loading slowly · Showing the rest first")
                    : L10n("Couldn't load status: no data returned")
            }
            if history == nil && historyError == nil {
                historyError = deadlineExpired
                    ? L10n("Resume versions are loading slowly · Showing the rest first")
                    : L10n("Couldn't load resume versions: no data returned")
            }
            #if DEBUG
            if let start = loadStartedAt {
                let ms = Int(Date().timeIntervalSince(start) * 1000)
                revealElapsedMs = ms
                let sinceSkeleton = PPStartupTrace.skeletonUptime.map { Int((ProcessInfo.processInfo.systemUptime - $0) * 1000) } ?? -1
                NSLog("PP_HOME_REVEAL source=\(deadlineExpired ? "deadline" : "core") elapsed_ms=\(ms) since_skeleton_ms=\(sinceSkeleton) status=\(status == nil ? "nil" : "ok") history=\(history == nil ? "nil" : "ok")")
            }
            #endif
        }
    }

    @MainActor
    private func startJobPicksIfNeeded(generation: Int, force: Bool = false) {
        guard generation == loadGeneration else { return }
        if !force, jobPicksStartedGeneration == generation { return }
        guard !jobPicksLoading else { return }
        jobPicksStartedGeneration = generation
        jobPicksLoading = true
        jobPicksTask?.cancel()
        jobPicksTask = Task { await loadJobPicks(generation: generation) }
    }

    @MainActor
    private func reloadStatusOnly() async {
        let generation = loadGeneration
        async let s: Void = loadStatus(generation: generation)
        async let iv: Void = loadInterview(generation: generation)
        _ = await (s, iv)
    }

    // MARK: 核心区

    @MainActor
    private func loadStatus(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        let r: APIResult<V71HomeStatus> = await app.api.request("GET", "/api/home/status",
                                                                timeout: LoadBudget.coreRequest,
                                                                lane: .core)
        guard generation == loadGeneration else { return }
        switch r {
        case .ok(let s):
            status = s
            statusError = nil
        case .fail(let e):
            statusError = L10n("Couldn't load status: {0}", e.message)
        }
    }

    @MainActor
    private func loadHistory(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        let r: APIResult<V71HomeHistory> = await app.api.request("GET", "/api/resume/history",
                                                                 timeout: LoadBudget.coreRequest,
                                                                 lane: .core)
        guard generation == loadGeneration else { return }
        switch r {
        case .ok(let h):
            history = h
            historyError = nil
        case .fail(let e):
            historyError = L10n("Couldn't load resume versions: {0}", e.message)
        }
    }

    @MainActor
    private func loadProfile(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        let r: APIResult<V71HomeProfile> = await app.api.request("GET", "/api/resume/profile",
                                                                 timeout: LoadBudget.coreRequest,
                                                                 lane: .core)
        guard generation == loadGeneration else { return }
        if case .ok(let p) = r { profile = p }
    }

    // MARK: 可选区

    @MainActor
    private func loadEntitlements(generation: Int? = nil, force: Bool = false) async {
        let generation = generation ?? loadGeneration
        if app.paywall != nil && !force { return }
        let r = await app.loadPaywall(timeout: LoadBudget.optionalRequest, lane: .optional)
        guard generation == loadGeneration else { return }
        switch r {
        case .ok:
            entitlementError = nil
        case .fail(let e):
            entitlementError = L10n("Couldn't load entitlements: {0}", e.message)
        }
    }

    @MainActor
    private func loadInterview(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        async let quota: APIResult<V71HomeInterviewQuota> = app.api.request("GET", "/api/interview/quota",
                                                                          timeout: LoadBudget.optionalRequest,
                                                                          lane: .optional)
        async let pack: APIResult<V71HomeInterviewPack> = app.api.request("GET", "/api/interview/pack",
                                                                         timeout: LoadBudget.optionalRequest,
                                                                         lane: .optional)
        async let sessions: APIResult<V71HomeInterviewSessions> = app.api.request("GET", "/api/interview/sessions",
                                                                                 timeout: LoadBudget.optionalRequest,
                                                                                 lane: .optional)
        let (q, p, s) = await (quota, pack, sessions)
        guard generation == loadGeneration else { return }
        var firstError: String?
        switch q {
        case .ok(let v): interviewQuota = v
        case .fail(let e): firstError = firstError ?? e.message
        }
        switch p {
        case .ok(let v): interviewPack = v
        case .fail(let e): firstError = firstError ?? e.message
        }
        switch s {
        case .ok(let v):
            interviewActive = v.sessions.contains(where: { $0.isInProgress })
            interviewToday = v.sessions.contains { session in
                guard let created = session.created_at else { return false }
                return isToday(created)
            }
        case .fail(let e): firstError = firstError ?? e.message
        }
        interviewError = firstError.map { L10n("Couldn't load interview data: {0}", $0) }
    }

    @MainActor
    private func loadIndustryBrief(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        let r: APIResult<IndustryBrief> = await app.api.request("GET", "/api/industry/brief",
                                                                auth: false,
                                                                timeout: LoadBudget.optionalRequest,
                                                                lane: .optional)
        guard generation == loadGeneration else { return }
        if case .ok(let v) = r { industryBrief = v }
    }

    @MainActor
    private func loadInvite(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        let r = await app.loadInviteStatus(timeout: LoadBudget.optionalRequest, lane: .optional)
        guard generation == loadGeneration else { return }
        switch r {
        case .ok:
            inviteError = nil
        case .fail(let e):
            inviteError = L10n("Couldn't load invite status: {0}", e.message)
        }
    }

    @MainActor
    private func loadRecentReview(generation: Int? = nil) async {
        let generation = generation ?? loadGeneration
        let rid = effectiveReviewID
        guard !rid.isEmpty else {
            recentReview = nil
            reviewError = nil
            reviewPollTask?.cancel()
            return
        }
        let r = await V71API.shared.review(id: rid, timeout: LoadBudget.optionalRequest, lane: .optional)
        guard generation == loadGeneration, rid == effectiveReviewID else { return }
        switch r {
        case .ok(let review):
            recentReview = review
            reviewError = nil
            startReviewPolling()
        case .fail(let e):
            if e.code == "NOT_FOUND" {
                recentReview = nil
                reviewError = L10n("That review no longer exists (it may have been cleaned up). You can start a new one.")
                if V71LocalState.lastReviewID == rid { V71LocalState.clearLastReviewID() }
            } else {
                reviewError = L10n("Couldn't load recent reviews: {0}", e.message)
            }
        }
    }

    private var effectiveReviewID: String {
        if let id = status?.recent_review_id, !id.isEmpty { return id }
        let env = ProcessInfo.processInfo.environment["PP_HOME_REVIEW_ID"] ?? ""
        if !env.isEmpty {
            V71LocalState.setLastReviewID(env)
            return env
        }
        return V71LocalState.lastReviewID
    }

    @MainActor
    private func startReviewPolling() {
        reviewPollTask?.cancel()
        guard let r = recentReview, r.status == "running" || r.status == "queued" else { return }
        let rid = r.review_id
        reviewPollTask = Task {
            for _ in 0..<60 {
                try? await Task.sleep(nanoseconds: 10_000_000_000)
                if Task.isCancelled { return }
                let res = await V71API.shared.review(id: rid)
                if case .ok(let updated) = res {
                    recentReview = updated
                    reviewError = nil
                    if updated.status != "running" && updated.status != "queued" { return }
                }
            }
        }
    }

    // MARK: - 状态推断

    private func reviewNeedsGeneration(_ r: V71Review) -> Bool {
        guard r.status == "done" else { return false }
        if V71LocalState.generatedReviewID == r.review_id { return false }
        if let v = currentVersion {
            if V71LocalState.generatedHistoryID == v.id { return false }
            guard v.source == "review_rewrite" else { return true }
            if let started = V71LocalState.lastReviewStartedAt, let created = parseTime(v.created_at) {
                return created < started
            }
            return false
        }
        return true
    }

    // MARK: - 小组件

    private func inlineError(_ message: String, retry: @escaping () -> Void) -> some View {
        HStack(alignment: .top, spacing: 6) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(hs.icon(11))
                .foregroundColor(PP.red)
                .padding(.top, hs.s(1))
            Text(message)
                .font(hs.font(HomeType.meta))
                .foregroundColor(PP.red)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 4)
            Button(action: retry) {
                Text(L10n("Retry"))
                    .font(hs.font(HomeType.meta, .semibold))
                    .foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, hs.s(10))
        .padding(.vertical, hs.s(7))
        .background(PP.red.opacity(0.09).clipShape(RoundedRectangle(cornerRadius: 9)))
    }

    private var loadingCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 9) {
                ProgressView().tint(PP.accentText)
                Text(L10n("Preparing your home…"))
                    .font(hs.font(HomeType.body, .semibold))
                    .foregroundColor(PP.textHi)
            }
            Text(L10n("Loading your resume, weekly status and quota"))
                .font(hs.font(HomeType.meta))
                .foregroundColor(PP.textLow)
            RoundedRectangle(cornerRadius: 8).fill(PP.bgCardHi).frame(height: hs.s(44))
            RoundedRectangle(cornerRadius: 8).fill(PP.bgCardHi).frame(height: hs.s(44))
        }
        .padding(hs.s(16))
        .frame(maxWidth: .infinity, minHeight: 160, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
    }

    // MARK: - 文案/格式化

    private func parseTime(_ iso: String) -> Date? {
        var raw = iso.trimmingCharacters(in: .whitespacesAndNewlines)
        if raw.isEmpty { return nil }
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        if let d = f.date(from: raw) { return d }
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f.date(from: raw) { return d }
        if raw.contains(" ") {
            raw = raw.replacingOccurrences(of: " ", with: "T")
            if let d = f.date(from: raw) { return d }
            let df = DateFormatter()
            df.locale = Locale(identifier: "en_US_POSIX")
            df.timeZone = TimeZone(identifier: "UTC")
            df.dateFormat = "yyyy-MM-dd'T'HH:mm:ss"
            if let d = df.date(from: raw) { return d }
        }
        return nil
    }

    private func isToday(_ iso: String) -> Bool {
        guard let d = parseTime(iso) else { return false }
        return Calendar.current.isDateInToday(d)
    }
}


// MARK: - r79 首页嵌入第一张方向卡

private struct HomeDirectionJobsSection: View {
    @Environment(\.homeScale) private var hs
    let onViewAll: () -> Void
    @State private var card: JobDirectionCard?
    @State private var loading = true
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Text(L10n("Jobs for you"))
                    .font(hs.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer(minLength: 0)
                Button(action: onViewAll) {
                    HStack(spacing: 2) {
                        Text(L10n("View all"))
                        Text("›")
                    }
                    .font(hs.font(12.5, .semibold))
                    .foregroundColor(PP.accentText)
                    .frame(minHeight: hs.s(28))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("home.jobs.viewAll")
            }

            if let card {
                DirectionJobsCardView(card: card, showMenu: false)
            } else if loading {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Loading direction roles…"))
                        .font(hs.font(12)).foregroundColor(PP.textMid)
                    Spacer(minLength: 0)
                }
                .frame(minHeight: hs.s(46))
            } else {
                HStack(alignment: .top, spacing: 6) {
                    Text(error ?? L10n("No direction card yet."))
                        .font(hs.font(11)).foregroundColor(PP.textMid).lineLimit(2)
                    Spacer(minLength: 0)
                    Button(L10n("Retry")) { Task { await load() } }
                        .font(hs.font(11, .semibold)).foregroundColor(PP.accentText)
                        .buttonStyle(.plain)
                }
            }
        }
        .task { await load() }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("home.jobs")
    }

    private func load() async {
        loading = true
        error = nil
        if ProcessInfo.processInfo.environment["PP_QA_HOME_EMBED"] == "1" {
            card = JobsDirectionsQA.cards().first
            loading = false
            return
        }
        let r = await JobAPI.shared.directionCards(cards: 1)
        loading = false
        switch r {
        case .ok(let cards):
            card = cards.first
            if card == nil { error = L10n("No direction card yet.") }
        case .fail(let e):
            error = L10n("Couldn't load direction roles: {0}", e.message)
        }
    }
}

// MARK: - r74 A7 铺满布局

/// 计算自然内容高度；把「可用高度 − 自然高度」全部均分到区块间距（下限 minGap，上限 maxGap），
/// 最后一子视图底边落在 available 上；内容溢出时整体高度 > available，由外层 ScrollView 滚动。
private struct A7HomeLayout: Layout {
    let available: CGFloat
    let minGap: CGFloat
    let maxGap: CGFloat
    /// 当间距已达上限仍有剩余高度时，把剩余塞进主卡（主卡底部 Spacer 吸收），
    /// 保证区块间距仍 ≤24、底部不出现大片空白。
    let stretchIndex: Int?

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? 0
        let heights = subviews.map { $0.sizeThatFits(ProposedViewSize(width: width, height: nil)).height }
        let contentH = heights.reduce(0, +)
        let count = max(0, subviews.count - 1)
        guard count > 0 else { return CGSize(width: width, height: contentH) }
        let minTotal = contentH + minGap * CGFloat(count)
        guard available > minTotal else {
            return CGSize(width: width, height: minTotal)
        }
        let raw = (available - contentH) / CGFloat(count)
        let fittedGap = min(maxGap, max(minGap, raw))
        return CGSize(width: width, height: contentH + fittedGap * CGFloat(count))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let width = bounds.width
        let heights = subviews.map { $0.sizeThatFits(ProposedViewSize(width: width, height: nil)).height }
        let contentH = heights.reduce(0, +)
        let count = max(0, subviews.count - 1)
        let minTotal = contentH + minGap * CGFloat(count)
        let raw = count > 0 ? (available - contentH) / CGFloat(count) : minGap
        let gap = available <= minTotal ? minGap : min(maxGap, max(minGap, raw))
        var y = bounds.minY
        for (i, sub) in subviews.enumerated() {
            let h = heights[i]
            sub.place(at: CGPoint(x: bounds.minX, y: y),
                      proposal: ProposedViewSize(width: width, height: h))
            y += h
            if i < subviews.count - 1 { y += gap }
        }
    }
}
