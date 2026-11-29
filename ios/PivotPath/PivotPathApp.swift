// PivotPathApp.swift — 入口：启动门（v3.9.6 注册后置）+ 暖黑主题 + 5 Tab 根视图。
// v3.9.6 启动语义：首启不再出登录页——静默设备号建号直进主界面；
//   注册/登录只发生在「我的」页与付费墙之后（绑邮箱=本机账户原地升级，资产全保留）。
import SwiftUI
#if canImport(UIKit)
import UIKit   // r44：TabBar 不透明外观（避免内容透字）
#endif

enum PPStartupTrace {
    static let launchUptime = ProcessInfo.processInfo.systemUptime
    static var skeletonUptime: TimeInterval?
}

@main
struct PivotPathApp: App {
    @StateObject private var app = AppState.shared
    @StateObject private var api = APIClient.shared
    // v7.1 r31 i18n：语言包管理器（默认 English；切换后 .id(language) 重建根视图，立即生效）
    @StateObject private var loc = LocalizationManager.shared
    // v7.1 r32 外观：Light 默认 / Dark / System；根部 preferredColorScheme 即时生效
    @StateObject private var theme = ThemeManager.shared
    @State private var gate: Gate = .bootstrapping

    init() {
        // 初始化启动时间基准（static let 是懒加载；在 App init 主动取一次，
        // 这样 BootSplash.onAppear 量到的是 App 入口→首帧，而不是首次访问 static 的 0）。
        _ = PPStartupTrace.launchUptime
        #if DEBUG
        DispatchQueue.main.async { QAPDFExport.renderIfRequested() }
        #endif
    }

    enum Gate { case bootstrapping, ready, offline, legacyAuth, configError(String) }

    var body: some Scene {
        WindowGroup {
            Group {
                switch gate {
                case .bootstrapping: BootSplash()
                case .ready:
                    // r70：账号删除后强制回登录页（token/缓存已清；登录成功再回主界面）。
                    if app.forceAuth {
                        NavigationStack {
                            AuthView(onDone: {
                                app.forceAuth = false
                                gate = .ready
                                Task { await app.bootstrap() }
                            })
                        }
                    } else if ProcessInfo.processInfo.environment["PP_TEMPLATE_DEMO"] == "1" {
                        NavigationStack { TemplatePickerView(versionID: "demo", versionName: L10n("Sample resume"), fullText: "", direction: nil, onExported: nil) }
                    } else if ProcessInfo.processInfo.environment["PP_LEDGER"] == "1" {
                        // QA 截图入口（仅环境变量，不改变正常导航）：直接打开成长账本页
                        NavigationStack { BragLedgerView() }
                    } else if ProcessInfo.processInfo.environment["PP_QA_LANGUAGE"] == "1" {
                        NavigationStack { LanguageSettingsView() }
                    } else if ProcessInfo.processInfo.environment["PP_INVITE"] == "1" {
                        // r17 QA 截图入口：直接打开邀请码兑换（邀请制灰度；行为与「我的/付费墙」一致）
                        NavigationStack { InviteV71View() }
                    } else if let did = ProcessInfo.processInfo.environment["PP_BRAG_DIGEST_ID"], !did.isEmpty {
                        NavigationStack { BragDigestDetailView(digestID: did) }
                    } else if ProcessInfo.processInfo.environment["PP_BRAG_DIGEST"] == "1" {
                        NavigationStack { BragDigestView() }
                    } else if ProcessInfo.processInfo.environment["PP_STUDENT_UPGRADE"] == "1" {
                        // r48a QA（仅 env）：直达学生升级页
                        NavigationStack { StudentUpgradeView() }
                    } else if ProcessInfo.processInfo.environment["PP_PAYWALL"] == "1" {
                        // r17 QA 截图入口：直接打开会员/付费墙（feature.payments=false 时只出邀请码兑换）
                        PaywallView()
                    } else if ProcessInfo.processInfo.environment["PP_BRAG_ORGANIZE"] == "1" {
                        // r16 QA 截图入口：直接打开「整理进简历」（自带会员页，行为与正常导航一致）
                        BragOrganizeQARoot()
                    } else if ProcessInfo.processInfo.environment["PP_V71_INPUT"] == "1" {
                        // r18 QA 截图入口：直接停在 v7.1 输入页（中文简历 → 英文简历模式切换）
                        NavigationStack { ReviewFlowV71View() }
                    } else if ProcessInfo.processInfo.environment["PP_STUDENT_REVIEW"] == "1" {
                        // r38 QA 截图入口：学生评审（复用 ReviewFlow；不走普通线）
                        NavigationStack {
                            ReviewFlowV71View(prefillTargetRole: ProcessInfo.processInfo.environment["PP_V71_PREFILL_ROLE"] ?? "Software Engineer Intern",
                                              service: .student)
                        }
                    } else if let rid = ProcessInfo.processInfo.environment["PP_STUDENT_REPORT_ID"], !rid.isEmpty {
                        // r40 QA：直接打开学生报告（验证圆桌恢复/额度/失败，不走普通线）
                        NavigationStack {
                            ReviewFlowV71View(initialReviewID: rid, service: .student)
                        }
                    } else if let wid = ProcessInfo.processInfo.environment["PP_STUDENT_REWRITE_ID"], !wid.isEmpty {
                        // r40 QA：直接打开学生结果页（PDF/DOCX/history 导出截图）
                        NavigationStack {
                            ReviewFlowV71View(service: .student, initialRewriteID: wid)
                        }
                    } else if let wid = ProcessInfo.processInfo.environment["PP_V71_REWRITE_ID"], !wid.isEmpty {
                        // r12 QA 截图入口：直接打开 v7.1 结果页（导出/换模板面板）
                        NavigationStack { ReviewFlowV71View() }
                    } else if ProcessInfo.processInfo.environment["PP_AUTH"] == "1" {
                        // r31 i18n QA 截图入口：登录/注册页（仅 env，不改正常导航）
                        NavigationStack { AuthView() }
                    } else if let rid = (ProcessInfo.processInfo.environment["PP_V71_REVIEW_ID"] ?? UserDefaults.standard.string(forKey: "pp.debug_review_id")), !rid.isEmpty {
                        NavigationStack { ReviewFlowV71View() }
                    } else if (ProcessInfo.processInfo.environment["PP_QA_R72_ROOM"] == "1"
                               || ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_WAIT"] == "1"
                               || ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_CONFIRM"] == "1"
                               || ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_ANSWER"] == "1"
                               || ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_SUBMITFAIL"] == "1"
                               || ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_TEXT"] == "1"
                               || ProcessInfo.processInfo.environment["PP_QA_R90_WAITFLOW"] == "1"
                               || ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_BUSY"] == "1"),
                              let pair = R72QASamples.room() {
                        // r72 QA（仅 env）：追问进度 + 回声过滤截图；不请求麦克风/接口。
                        NavigationStack { InterviewRoomView(session: pair.session, first: pair.question) }
                    } else if ProcessInfo.processInfo.environment["PP_QA_COACH_CARD"] == "1" {
                        NavigationStack { CoachCardQADemoView() } // r89：独立教练页下线，QA 直开教练卡组件
                    } else if ProcessInfo.processInfo.environment["PP_QA_QUICK_FACE"] == "1" {
                        NavigationStack { QuickFaceView() }
                    } else if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_REPORT"] == "1" {
                        // QA（仅 env）：A4-UI 面试报告结构截图；报告数据为 DEBUG fixture。
                        NavigationStack { InterviewReportView(sessionID: "qa-report") }
                    } else {
                        // i18n：语言切换 → 根视图按 language 重建（数据在 AppState 单例，不丢）
                        RootTabView()
                    }
                case .offline: OfflineGate(retry: { Task { await bootstrap() } })
                case .configError(let message): ConfigErrorGate(message: message)
                case .legacyAuth: AuthView(onDone: {
                    gate = .ready
                    Task { await app.bootstrap() }
                })
                }
            }
            .preferredColorScheme(theme.colorScheme)
            .tint(PP.accentText)
            .environmentObject(app)
            .environment(\.locale, loc.language.locale)
            .task {
                await bootstrap()
                // r71：Transaction.updates 全局监听（续订/退款/恢复购买）；只上报服务端验签，不发权益。
                await MainActor.run { StoreKitManager.shared.startObserving() }
            }
        }
    }

    /// 启动门：① 地址探测回退链（Debug 真机 Mac .local / 模拟器 127.0.0.1；不再写死旧 IP）→ ② 有 token 直进 →
    /// ③ 无 token 设备号静默建号 → ④ 服务端不认识 /api/auth/device（<v3.9.6）→ 登录页兜底。
    private enum BootOutcome { case ready, offline, legacyAuth }

    private func bootstrap() async {
        if ProcessInfo.processInfo.environment["PP_STUDENT_HOME"] == "1" {
            app.accountMode = "student"
        }
        gate = .bootstrapping
        // Release：PPAPIBaseURL 为空/非法时明确报配置错误（不回退局域网地址）。
        if let msg = api.configurationError {
            gate = .configError(msg)
            return
        }
        // 启动门专用总预算：resolveBaseURL + deviceLogin 合计最多 8s。
        // 超时 → 离线/重试卡；绝不让 URLSession 默认 30s 把 splash 拖住。
        let gateStart = ProcessInfo.processInfo.systemUptime
        let outcome = await withTaskGroup(of: BootOutcome.self) { group in
            group.addTask { await self.runBootAuth() }
            group.addTask {
                try? await Task.sleep(nanoseconds: 8_000_000_000)
                return .offline
            }
            let first = await group.next() ?? .offline
            group.cancelAll()
            return first
        }
        #if DEBUG
        let outcomeName: String
        switch outcome {
        case .ready: outcomeName = "ready"
        case .offline: outcomeName = "offline"
        case .legacyAuth: outcomeName = "legacyAuth"
        }
        let gateMs = Int((ProcessInfo.processInfo.systemUptime - gateStart) * 1000)
        let skeletonMs = PPStartupTrace.skeletonUptime.map { Int((ProcessInfo.processInfo.systemUptime - $0) * 1000) } ?? -1
        NSLog("PP_BOOT_GATE outcome=%@ gate_ms=%d since_skeleton_ms=%d", outcomeName, gateMs, skeletonMs)
        #endif
        switch outcome {
        case .ready:
            gate = .ready
            await app.bootstrap()
        case .offline:
            gate = .offline
        case .legacyAuth:
            gate = .legacyAuth
        }
    }

    /// 只做启动门需要的两件事；由外层 8s 总预算限时。
    private func runBootAuth() async -> BootOutcome {
        guard await api.resolveBaseURL() else { return .offline }
        if api.isSignedIn {
            // r66-qa：本地有 token 时先做一次短鉴权自检。token 失效（服务端换密钥/清库/过期）
            // 时清掉本地登录态并重新设备登录，避免带着死 token 进首页后满屏「请先登录」。
            switch await api.checkSession() {
            case .valid:
                return .ready
            case .unreachable:
                // 网络问题不误清登录态：照常进首页（首页分区自行降级/重试）。
                return .ready
            case .invalid:
                NSLog("PP_BOOT_AUTH stale_token=1 -> device_login")
                api.logoutLocal()
            }
        }
        if await api.deviceLogin() == nil { return .ready }
        // v3：登录失败/超时一律走离线/重试卡，不再用登录页接住超时。
        return .offline
    }
}

// MARK: - 启动中 / 离线卡

private struct BootSplash: View {
    // v3：品牌行 + 首页形状骨架先出；不再只显示一个小 spinner。
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 8) {
                HomeHeader(inviteLine: nil, inviteActive: false)
                // 进度反馈放在品牌行正下方，首屏可见；不放到长骨架末尾（会落出屏幕）。
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small).tint(PP.accentText)
                    Text(L10n("Connecting · Preparing your workspace…"))
                        .font(PP.font(11))
                        .foregroundColor(PP.textLow)
                    Spacer(minLength: 0)
                }
                .padding(.top, 2)
                .padding(.bottom, 2)
                skeletonTicker
                skeletonMain
                HStack(spacing: 12) {
                    skeletonHalf
                    skeletonHalf
                }
                skeletonToday
                skeletonJobs
                Spacer(minLength: 24)
            }
            .padding(.horizontal, 16)
            .padding(.top, 0)
        }
        .background(PP.bg.ignoresSafeArea())
        .accessibilityIdentifier("app.boot.skeleton")
        .onAppear {
            if PPStartupTrace.skeletonUptime == nil {
                PPStartupTrace.skeletonUptime = ProcessInfo.processInfo.systemUptime
                #if DEBUG
                NSLog("PP_BOOT_SKELETON since_launch_ms=%d", Int((PPStartupTrace.skeletonUptime! - PPStartupTrace.launchUptime) * 1000))
                #endif
            }
        }
    }

    private var skeletonTicker: some View {
        VStack(spacing: 0) {
            ForEach(0..<3, id: \.self) { i in
                HStack(spacing: 8) {
                    Circle().fill(PP.accent.opacity(0.45)).frame(width: 6, height: 6)
                    bar(width: i == 1 ? 150 : 110, height: 9)
                    bar(width: 90, height: 9)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 10)
                .frame(height: 28)
            }
        }
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusTile, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: PP.radiusTile, style: .continuous)
            .strokeBorder(PP.hairline, lineWidth: 1))
    }

    private var skeletonMain: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                bar(width: 90, height: 10)
                Spacer()
                bar(width: 78, height: 9)
            }
            bar(width: 220, height: 26)
            bar(width: 150, height: 26)
            HStack {
                bar(width: 120, height: 9)
                Spacer()
                bar(width: 82, height: 16)
            }
            RoundedRectangle(cornerRadius: 15, style: .continuous)
                .fill(PP.accent.opacity(0.18))
                .frame(height: 52)
            bar(width: 150, height: 10)
        }
        .padding(10)
        .frame(maxWidth: .infinity, minHeight: 225, alignment: .topLeading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
            .strokeBorder(PP.hairline, lineWidth: 1))
    }

    private var skeletonHalf: some View {
        VStack(alignment: .leading, spacing: 8) {
            Circle().fill(PP.bgCardHi).frame(width: 24, height: 24)
            bar(width: 120, height: 12)
            bar(width: 150, height: 8)
            bar(width: 110, height: 8)
            Spacer(minLength: 0)
        }
        .padding(8)
        .frame(maxWidth: .infinity, minHeight: 96, alignment: .topLeading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
            .strokeBorder(PP.hairline, lineWidth: 1))
    }

    private var skeletonToday: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                bar(width: 70, height: 11)
                Spacer()
                bar(width: 58, height: 8)
            }
            ForEach(0..<3, id: \.self) { i in
                HStack(spacing: 8) {
                    Circle().strokeBorder(PP.hairline, lineWidth: 1.2).frame(width: 17, height: 17)
                    bar(width: i == 2 ? 190 : 130, height: 9)
                    Spacer(minLength: 0)
                }
                .frame(height: 26)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
            .strokeBorder(PP.hairline, lineWidth: 1))
    }

    private var skeletonJobs: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundColor(PP.textLow.opacity(0.5))
                bar(width: 210, height: 9)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 10)
            .frame(height: 34)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
            .padding(12)
            ForEach(0..<3, id: \.self) { i in
                HStack(spacing: 8) {
                    bar(width: i == 1 ? 220 : 180, height: 9)
                    bar(width: 80, height: 9)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 12)
                .frame(height: 28)
            }
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, minHeight: 260, alignment: .top)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
            .strokeBorder(PP.hairline, lineWidth: 1))
    }

    private func bar(width: CGFloat, height: CGFloat) -> some View {
        RoundedRectangle(cornerRadius: height / 2, style: .continuous)
            .fill(PP.textLow.opacity(0.14))
            .frame(width: width, height: height)
    }
}

private struct OfflineGate: View {
    var retry: () -> Void
    @State private var showSettings = false

    var body: some View {
        VStack(spacing: 18) {
            Spacer(minLength: 80)
            Image(systemName: "wifi.exclamationmark")
                .font(.system(size: 44)).foregroundColor(PP.yellow)
            Text(L10n("Can't reach the server"))
                .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
            #if DEBUG
            Text(L10n("Three checks:\n① Start the server on your Mac: open Terminal in the unzipped folder and run ./run.sh until you see “✅ Service ready”.\n② Keep your iPhone and Mac on the same Wi-Fi. Debug default on a device is http://hejiedeMacBook-Air.local:18080; the simulator uses http://127.0.0.1:18080.\n③ Still failing? Set PP_BASE_URL to your Mac address, or check the address under “Backend server” below."))
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.leading)
                .frame(maxWidth: 460)
            #else
            // Release 只连 Info.plist 配置的生产 HTTPS 地址：不向用户暴露局域网排查/改地址入口。
            Text(L10n("Can't reach the server right now. Check your connection and try again, or contact support if it keeps failing."))
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 460)
            #endif
            HStack(spacing: 12) {
                Button { retry() } label: { PPPrimaryButton(title: L10n("Retry"), loading: false) }
                #if DEBUG
                Button { showSettings = true } label: {
                    Label(L10n("Backend server"), systemImage: "server.rack")
                        .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 18).padding(.vertical, 14)
                        .background(PP.bgCard.clipShape(PP.cardShape))
                }
                #endif
            }
            Spacer(minLength: 60)
        }
        .padding(.horizontal, 24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(PP.bg.ignoresSafeArea())
        .sheet(isPresented: $showSettings) { ServerSettingsSheet() }
    }
}

/// Release 配置错误门：Info.plist 的 PPAPIBaseURL 为空/非法时显示（不静默连局域网）。
private struct ConfigErrorGate: View {
    let message: String

    var body: some View {
        VStack(spacing: 16) {
            Spacer(minLength: 80)
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 44)).foregroundColor(PP.red)
            Text(L10n("Backend URL not configured"))
                .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
            Text(message)
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 460)
            Text(L10n("Fix: set PPAPIBaseURL (your production HTTPS domain) in Info.plist and rebuild."))
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 460)
            Spacer(minLength: 60)
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(PP.bg.ignoresSafeArea())
        .accessibilityIdentifier("app.config.error")
    }
}

// MARK: - 5 Tab 根（v4.5 D4 P-00 二次重构：开始 / 简历 / 工具 / 面试阵容 / 我的）
// 「方向」并入「简历」（方向分组——Wave B）；PathsView 退役不删（direction_cards 数据仍在 DirectionReportView）；
// 「面试」更名「面试阵容」升序至第 4；「工具」第 3（随记/投递/检查/工具箱的家）。
// A0 铁律 5：跨 Tab 深链一律切 Tab + 目标 Tab 栈内推入（AppState.pendingTab 消费），不跨栈渲染。

struct RootTabView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.scenePhase) private var scenePhase
    // i18n：语言切换只重建各 Tab 内容，不重建 TabView——当前 Tab 与导航状态不丢
    @ObservedObject private var loc = LocalizationManager.shared
    // i18n：Tab 选择持久化——冷启动恢复上次 Tab
    @State private var tab: Tab
    // v3.11.0 PRD v1.5 FR-E：付费墙改为情境弹窗——PaywallContext 携带触发点文案（不再无差别弹价目表）
    @State private var paywallContext: PaywallContext?
    // v4.5 P-01：一次性迁移浮层（新 key pp.migration_v45；二次启动不再出现）
    // QA/UI 测试：PP_SKIP_ONBOARDING=1 跳过迁移浮层与首启模式门（不写偏好、不改正常流程）
    @State private var showMigration = ProcessInfo.processInfo.environment["PP_SKIP_ONBOARDING"] != "1"
        && !UserDefaults.standard.bool(forKey: "pp.migration_v45")
    // v6.0 学生模式：首启模式门（r126：只有勾选「以后默认进入这个模式」才自动进入，否则每次启动都问）
    @State private var showStudentEntry = false
    // r127：推广中心首次介绍（每个账号一次；模式选定后出现，可随时关闭，不阻塞主流程）
    @State private var showPromoIntro = false

    init() {
        // r44：悬浮 TabBar 改成不透明（旧版透出内容——“Unlock with invite” 会透在 Tab 文字后面）。
        #if canImport(UIKit)
        // r47b：系统 TabBar 彻底隐藏（自定义 PPTabBar 接管；.toolbar(.hidden) 在 iOS 26 上不生效）。
        UITabBar.appearance().isHidden = true
        let ap = UITabBarAppearance()
        ap.configureWithOpaqueBackground()
        ap.backgroundColor = UIColor(PP.bg)
        ap.shadowColor = UIColor(PP.hairline)
        UITabBar.appearance().standardAppearance = ap
        UITabBar.appearance().scrollEdgeAppearance = ap
        #endif
        // QA/截图：PP_TAB 可强制初始 Tab（不写偏好）；正常启动恢复上次 Tab。
        if let forced = ProcessInfo.processInfo.environment["PP_TAB"],
           let t = Tab(rawValue: forced) {
            _tab = State(initialValue: t)
            return
        }
        let raw = UserDefaults.standard.string(forKey: "pp.tab") ?? Tab.start.rawValue
        _tab = State(initialValue: Tab(rawValue: raw) ?? .start)
    }

    enum Tab: String, Hashable { case start, resume, interview, capture, me }  // v5.0 FR-50-01：五 Tab 定稿（首页/简历/面试/随手记/我的）；tools 退役（QA-F14）

    /// 学生模式 = 首页/简历/随手记三个 Tab 换学生版；面试与「我的」保持原样（学生也用现有面试）。
    private var isStudentMode: Bool { app.accountMode == "student" }

    /// r126 启动路由：只有用户勾选过「以后默认进入这个模式」且有记住的档位才直接进入；
    /// 否则每次启动都展示三档选择器。服务端 account_mode 只用于选择器里的默认高亮，
    /// 绝不用来单独决定进入哪个模式。
    private func evaluateStudentGate() {
        guard ProcessInfo.processInfo.environment["PP_SKIP_ONBOARDING"] != "1" else { return }
        guard !showMigration else { return }
        if StudentModePreference.autostart, let stage = StudentModeStage.stored {
            app.accountMode = stage.accountMode
            maybeShowPromoIntro()
            return
        }
        // 未开启自动进入：清掉本地模式，避免启动瞬间按旧模式路由；等用户在 chooser 里选。
        app.accountMode = nil
        showStudentEntry = true
    }

    /// r127：推广中心首次介绍——模式选定后、每个账号一次；sheet 可关闭，不阻塞任何流程。
    private func maybeShowPromoIntro() {
        guard ProcessInfo.processInfo.environment["PP_SKIP_ONBOARDING"] != "1" else { return }
        guard !showMigration, !showStudentEntry, !showPromoIntro else { return }
        guard app.accountMode != nil else { return }
        let key = (app.account?.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !key.isEmpty else { return }
        guard UserDefaults.standard.string(forKey: "pp.promo_intro_seen") != key else { return }
        UserDefaults.standard.set(key, forKey: "pp.promo_intro_seen")
        showPromoIntro = true
    }

    @ViewBuilder
    private var homeTab: some View {
        if isStudentMode { StudentHomeView() } else { HomeView() }
    }

    @ViewBuilder
    private var resumeTab: some View {
        if isStudentMode { StudentResumeView() } else { ResumeHubView() }
    }

    @ViewBuilder
    private var captureTab: some View {
        if isStudentMode { StudentBragView() } else { CaptureTabView() }
    }

    /// r91 QA：把面试房间放进 Tab 内（保留浮岛 TabBar），用来验证确认条/提醒横幅
    /// 是否真的排在浮岛之上而不是被它盖住。仅 PP_QA_WAITFLOW_IN_TAB=1 生效。
    @ViewBuilder
    private var interviewTabContent: some View {
        #if DEBUG
        if ProcessInfo.processInfo.environment["PP_QA_WAITFLOW_IN_TAB"] == "1",
           let pair = R72QASamples.room() {
            NavigationStack { InterviewRoomView(session: pair.session, first: pair.question) }
        } else {
            InterviewTabView()
        }
        #else
        InterviewTabView()
        #endif
    }

    var body: some View {
        // r47b：系统悬浮玻璃 TabBar 会透出正文 → 换成自定义不透明 TabBar（系统 bar 隐藏）。
        ZStack(alignment: .bottom) {
        TabView(selection: $tab) {
            // 启动时恢复上次 Tab（切语言重建根视图不跳回首页）

            homeTab
                .id(loc.language)
                .tabItem { Label(L10n("Home"), systemImage: "flame.fill") } // v5.0 FR-50-01：五 Tab 定稿——首页（P50-01/02 两态）
                .tag(Tab.start)
            resumeTab
                .id(loc.language)
                .tabItem { Label(L10n("Resume"), systemImage: "doc.text.fill") }
                .tag(Tab.resume)
            interviewTabContent
                .id(loc.language)
                .tabItem { Label(L10n("Interview"), systemImage: "person.wave.2.fill") } // v5.0 FR-50-01：Tab 枚举与顺序冻结
                .tag(Tab.interview)
            captureTab
                .id(loc.language)
                .tabItem { Label(L10n("Journal"), systemImage: "pencil.line") } // v5.0 W6-01（P50-18）
                .tag(Tab.capture)
            MeView()
                .id(loc.language)
                .tabItem { Label(L10n("Me"), systemImage: "person.crop.circle.fill") }
                .tag(Tab.me)
        }
        .toolbar(.hidden, for: .tabBar)
        // r63 (#4)：PPTabBar 以 ZStack 覆盖在内容之上，TabView 内容此前没有为它留底部安全区
        // → 导出页/结果页/报告页的底部 CTA 会被 Tab 遮住。这里用浮岛组件导出的实际覆盖高度
        // （岛高 58 + 底距 10 = 68）给所有 Tab 内容留白；浮岛改高度时这里自动同步。
        .safeAreaInset(edge: .bottom, spacing: 0) {
            // v3：首页去掉 68pt 根预留（整页滚到浮岛下方，末尾自带 90pt 留白）；
            // 其它 Tab 继续保留浮岛高度的底部安全区。
            if tab != .start {
                Color.clear.frame(height: PPTabBar.contentInset).allowsHitTesting(false)
            }
        }
        VStack(spacing: 0) {
            Spacer(minLength: 0)
            PPTabBar(selection: $tab)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
        .ignoresSafeArea(.keyboard, edges: .bottom)

        }
        // r95：确认弹窗改由 InterviewRoomView 自己绘制（房间在最上层，避免被多层 push 盖住）。
        .onChange(of: tab) { _, newValue in
            UserDefaults.standard.set(newValue.rawValue, forKey: "pp.tab")
        }
        // v6.0 / r126：拉旧学生档案（只读；不再用于启动路由），然后按 pp.mode_autostart 决定是否跳过选择器。
        .task {
            await app.loadStudentProfile()
            evaluateStudentGate()
        }
        // r126：登录/切号后账号作用域被清空 → 重新按「自动进入 / 每次询问」规则决定模式。
        .onChange(of: app.needsModeGate) { _, requested in
            guard requested else { return }
            app.needsModeGate = false
            evaluateStudentGate()
        }
        // r127：账号在启动后到位时再尝试展示一次推广介绍（模式已选才有意义）。
        .onChange(of: app.account?.id) { _, _ in
            maybeShowPromoIntro()
        }
        // v6.0：首启模式门（全屏两卡；选择即写 pp.account_mode，之后只在「我的」里切换）
        .fullScreenCover(isPresented: $showStudentEntry, onDismiss: {
            maybeShowPromoIntro()
        }) {
            StudentEntryView(onDone: { showStudentEntry = false })
        }
        // r127：推广中心首次介绍（1 页；可关闭；不阻塞评审）。
        .sheet(isPresented: $showPromoIntro) {
            PromoIntroView()
        }
        // r126：切到学生模式不再强制 onboarding；学生模式 = 粘贴简历 → 评审。
        // v3.14.0 FR-A：跨 Tab 深链消费（任意深页 app.pendingTab = .interview → 切 Tab）
        .onReceive(app.$pendingTab) { pending in
            if let pending {
                tab = pending
                app.pendingTab = nil
            }
        }
        // v3.11.0 PRD v1.5 FR-E：sheet(item:)——按触发点带情境文案弹付费墙
        .sheet(item: $paywallContext) { ctx in
            PaywallView(context: ctx)
        }
        // v3.14.0 FR-A A7-1 / v4.5 P-01：一次性迁移浮层（首启展示；「我知道了」写 UserDefaults pp.migration_v45）
        // v6.0：onDismiss 后再判模式门——避免首启两个 presentation 同时抢弹（sheet vs fullScreenCover）
        .sheet(isPresented: $showMigration, onDismiss: { evaluateStudentGate() }) {
            MigrationNotice {
                showMigration = false
                UserDefaults.standard.set(true, forKey: "pp.migration_v45")
            }
        }
        .onReceive(app.$tier) { _ in }
        // v4.4.1 D0-2（Bug2）：App 级 scenePhase 协调器——解锁/回前台广播 resume
        // （interruption/mediaReset 观察者在 AudioLifecycle 单例内安装，此处仅桥接相位）
        // v4.5 D4：回前台同时重放无网暂存随记（pp.pending_captures 队列——成功即移除）
        .onChange(of: scenePhase) { _, phase in
            AudioLifecycle.shared.scenePhase(phase)
            if phase == .active {
                Task { await app.replayPendingCaptures() }
                // v9.15.3 P0-1：app_open 按天去重（冷启动 bootstrap 也会调；成功才落标记）
                Task { await app.trackOncePerDay("app_open", ["feature": "launch"]) }
            }
        }
        // v3.11.0 PRD v1.5 FR-E：环境键直传 Binding（调用方 showPaywall.wrappedValue = PaywallContext(reason: .interviewQuota) 等）
        .environment(\.showPaywall, $paywallContext)
    }
}

// MARK: - v4.5 P-01：一次性迁移浮层（四条逐字文案——禁用词零出现）

private struct MigrationNotice: View {
    var onDone: () -> Void
    var body: some View {
        VStack(spacing: 16) {
            Image(systemName: "arrow.triangle.2.circlepath.circle.fill")
                .font(.system(size: 40)).foregroundColor(PP.accentText)
            Text(L10n("What's new in this update"))
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            VStack(alignment: .leading, spacing: 10) {
                Label(L10n("Directions now live in Resume — your direction cards are in the Resume tab, and mock interviews start from a card in one tap."), systemImage: "doc.text.fill")
                Label(L10n("The new Tools page brings applications, checks, practice and your journal together."), systemImage: "wrench.and.screwdriver.fill")
                Label(L10n("The Interview tab is now Interview Lineup — pick a lead interviewer who asks every question. Past interviews are grouped by resume version."), systemImage: "person.wave.2.fill")
                Label(L10n("Your career timeline lives on Home — every entry you log appears there."), systemImage: "flame.fill")
            }
            .font(PP.font(13)).foregroundColor(PP.textMid)
            .frame(maxWidth: .infinity, alignment: .leading)
            Button {
                onDone()
            } label: {
                PPPrimaryButton(title: L10n("Got it"), height: 48)
            }
            .buttonStyle(.plain)
        }
        .padding(24)
        .frame(maxWidth: .infinity)
        .background(PP.bg.ignoresSafeArea())
            }
}

// 环境键：任意 Tab 拉起付费墙
// v3.11.0 PRD v1.5 FR-E：value 类型由 Binding<Bool> 改为 Binding<PaywallContext?>——弹窗自带触发点文案
private struct PaywallKey: EnvironmentKey {
    static let defaultValue: Binding<PaywallContext?> = .constant(nil)
}
extension EnvironmentValues {
    var showPaywall: Binding<PaywallContext?> {
        get { self[PaywallKey.self] }
        set { self[PaywallKey.self] = newValue }
    }
}

// MARK: - 登录/注册（v3.9.6 后置：仅老服务器兜底 /「我的」页切换账号 / 付费墙后注册入口）

struct AuthView: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var app: AppState
    @State private var mode = "login"
    @State private var email = ""
    @State private var password = ""
    @State private var busy = false
    @State private var errMsg: String?
    @State private var goSettings = false
    @State private var showEmailVerify = false
    @State private var verifyEmail = ""
    var asSheet: Bool = false          // 以 sheet 弹出时展示「完成」按钮
    var onDone: (() -> Void)? = nil    // 登录/注册成功回调

    var body: some View {
        VStack(spacing: 0) {
            Spacer(minLength: 60)
            VStack(alignment: .leading, spacing: 10) {
                PPBadge(text: "NoteToOffer")   // r29 品牌：显示名统一 NoteToOffer
                Text(L10n("Your next direction is already in your resume."))
                    .font(PP.font(34, .bold))
                    .foregroundColor(PP.textHi)
                Text(L10n("One roundtable review. A career-long habit. Resume review and interview practice in one place."))  // v4.4.1 D0-3：深挖术语退役
                    .font(PP.font(15))
                    .foregroundColor(PP.textMid)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 24)

            Spacer(minLength: 24)

            VStack(spacing: 14) {
                Picker("", selection: $mode) {
                    Text(L10n("Log in")).tag("login")
                    Text(L10n("Sign up")).tag("register")
                }
                .pickerStyle(.segmented)
                TextField(L10n("Email"), text: $email)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .textFieldStyle(PPFieldStyle())
                SecureField(L10n("Password (8+ characters)"), text: $password)
                    .textFieldStyle(PPFieldStyle())
                if let errMsg {
                    Text(errMsg).font(PP.font(13)).foregroundColor(PP.red)
                }
                Button {
                    Task { await submit() }
                } label: {
                    PPPrimaryButton(title: mode == "login" ? L10n("Log in") : L10n("Create account"), loading: busy)
                }
                .disabled(busy || email.isEmpty || password.isEmpty)
                if asSheet {
                    Button(L10n("Done")) { dismiss() }
                        .font(PP.font(14)).foregroundColor(PP.textLow)
                }
            }
            .padding(24)
            .background(PP.bgCard.clipShape(PP.cardShape))
            .padding(.horizontal, 20)

            Spacer(minLength: 16)
            Button {
                goSettings = true
            } label: {
                Label(APIClient.shared.baseURL.host ?? "127.0.0.1", systemImage: "server.rack")
                    .font(PP.font(12))
                    .foregroundColor(PP.textLow)
            }
            .padding(.bottom, 24)
        }
        .background(PP.bg.ignoresSafeArea())
        // v3.9.16：键盘修复——点任意非编辑区域收起（登录/注册表单）
        .ppDismissKeyboardOnTap()
        .ppKeyboardDismissBar()
        .sheet(isPresented: $goSettings) { ServerSettingsSheet() }
        .sheet(isPresented: $showEmailVerify) {
            AccountUpgradeSheet(mode: .register, prefillEmail: verifyEmail) {
                Task { await submit() }
            }
        }
    }

    private func submit() async {
        busy = true
        defer { busy = false }
        // v3.9.6：透传服务端真实文案（连不上/邮箱占用/密码弱——不再一律“不正确”）
        if mode == "login" {
            let r = await APIClient.shared.loginResult(email: email, password: password)
            if case .fail(let e) = r {
                if e.code == "EMAIL_NOT_VERIFIED" {
                    verifyEmail = email
                    errMsg = L10n("Email not verified. Verify it to continue.")
                    showEmailVerify = true
                } else {
                    errMsg = e.message.isEmpty ? L10n("Connection failed, please try again later") : e.message
                }
                return
            }
        } else {
            let msg = await APIClient.shared.register(email: email, password: password)
            if let msg {
                errMsg = msg
                return
            }
        }
        // v3.14.1 FR-D2：登录/注册成功 = 切号/建号——先清账号作用域状态
        // （旧账号的 latestDig/digState/tier/paywall/草稿门禁/深链残留不串进新会话），
        // 再拉新账号 tier（loadPaywall 即时正确；其余数据由各 Tab task/onAppear 重拉）。
        app.resetScopedState()
        await app.reloadAccount()
        await app.loadPaywall()
        await app.loadStudentProfile() // v6.0：切号后恢复该账号的学生档案（只读）
        app.needsModeGate = true       // r126：切号后重新走启动模式选择
        onDone?()
        if asSheet { dismiss() }
    }
}

struct PPFieldStyle: TextFieldStyle {
    func _body(configuration: TextField<Self._Label>) -> some View {
        configuration
            .font(PP.font(16))
            .padding(14)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
    }
}

// MARK: - 服务器地址（Debug 联调；真机默认 Mac .local，模拟器默认 127.0.0.1）

struct ServerSettingsSheet: View {
    @Environment(\.dismiss) var dismiss
    @State private var url = APIClient.shared.baseURL.absoluteString
    @State private var health: String?

    var body: some View {
        NavigationStack {
            Form {
                Section(L10n("Current server")) {
                    Text(APIClient.shared.baseURL.absoluteString)
                        .font(PP.font(12, .semibold))
                        .foregroundColor(PP.accentText)
                        .textSelection(.enabled)
                }
                Section(L10n("Backend URL")) {
                    TextField(APIClient.localDefaultBaseURL.absoluteString, text: $url)
                        .keyboardType(.URL)
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                    Button(L10n("Save & test")) {
                        let clean = url.trimmingCharacters(in: .whitespaces).replacingOccurrences(of: "/$", with: "", options: .regularExpression)
                        if let u = URL(string: clean) {
                            APIClient.shared.baseURL = u
                            url = clean
                        }
                        Task { await ping() }
                    }
                }
                Section(L10n("Health check")) {
                    Text(health ?? L10n("Not tested"))
                        .font(PP.font(13))
                        .foregroundColor(health == nil ? PP.textLow : health!.contains("ok") ? PP.green : PP.red)
                }
                #if DEBUG
                Section {
                    Button(L10n("Reset to local default")) {
                        APIClient.shared.resetDebugBaseURL()
                        url = APIClient.shared.baseURL.absoluteString
                        health = nil
                    }
                } footer: {
                    Text(L10n("Debug default: simulator 127.0.0.1; physical device Mac .local. Normal Debug startup no longer uses a fixed LAN IP."))
                }
                #endif
            }
            .navigationTitle(L10n("Server"))
            // v3.9.16：键盘修复——点非编辑区域收起 + 键盘上沿「收起」条
            .ppDismissKeyboardOnTap()
            .ppKeyboardDismissBar()
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Done")) { dismiss() } } }
        }
            }

    private func ping() async {
        struct H: Codable { let ok: Bool; let version: String }
        let r: APIResult<H> = await APIClient.shared.request("GET", "/api/health", auth: false)
        switch r {
        case .ok(let h): health = "ok · \(h.version)"
        case .fail(let e): health = "❌ \(e.message)"
        }
    }
}
