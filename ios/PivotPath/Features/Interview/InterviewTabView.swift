// InterviewTabView.swift — 面试 Tab 根视图（v3.14.0 FR-A D1 方案②：面试升为一级 Tab）。
//
// 三 section（自上而下）：
//   ① 备考中（有卡时显示）——新实体「备考卡」（interview_plans：岗位名 + JD + 面试时间）；
//      点卡 → 备考详情页（JD 原文 + 押题清单 + 防守卡摘要 + 「按此 JD 开一场实战」）；
//   ② 练习场（常驻；无备考卡时置顶）——「开一场」入口卡（面试舱开局面板）+
//      「今日摸一道」整块迁入（D5：摸题/刷题的家 = 面试 Tab 练习场；接口链路零改动只搬家）；
//      门禁：无 reported 圆桌评审 → 摸题区显示「先完成第一场圆桌评审」引导卡（服务端 /api/today has_resume
//      守卫配套停发兜底题）；「开一场」沿 hasResume 门禁（alert → PasteResumeView）；
//      已答题可回看（只读讲评态）；
//   ③ 历史复盘——历史面试场次列表（行可点 → 报告页；修复「面试舱历史行不可点」）。
//
// 纪律（PRD A0 铁律 5）：本 Tab 是面试舱唯一宿主；跨 Tab 深链一律「切 Tab + 目标 Tab 栈内推入」
// （AppState.pendingTab / pendingInterviewLaunch），禁止跨 Tab 渲染页面。
import SwiftUI

struct InterviewTabView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    // v7.1 r25（IV-P1-03）：面试栈 path——报告尾部出口由 Tab 根 pop 到真实目标。
    @State private var path = NavigationPath()
    @State private var showHistory = false
    // v7.1 r25：view-based NavigationLink 不会写入 path 值栈，单清 path 不能保证 pop 到根；
    // 换 NavigationStack 的 id 强制重建到根（报告尾部三个出口的真实 pop）。
    @State private var stackKey = UUID()
    // 练习场：摸题（D5 迁入）
    @State private var today: TodayBox?
    @State private var drillError: APIError?
    // 历史复盘
    @State private var history: IVSessionList?
    // v4.5 D3-3：历史按简历版本分组——方向名/当前交付版判定数据源（GET /api/directions）
    @State private var directions: [DirectionListItem] = []
    // 备考卡
    @State private var plans: InterviewPlanList?
    @State private var planError: APIError?
    @State private var showNewPlan = false
    @State private var editingPlan: InterviewPlanBox?
    // 开一场门禁（沿 v3.9.16 行为：未输入简历 alert → PasteResumeView）
    @State private var goPanel = false
    // v4.5 D3-3：开面面板深链请求（四角色卡「开面」/方向卡「模拟面试」/练习场「开一场」共用——
    // navigationDestination(isPresented:) 推入时携带；深链消费后置 nil）
    @State private var panelLaunch = AppState.InterviewLaunchRequest()
    @State private var goResumeInput = false
    @State private var showResumeGate = false
    // v4.5 D3-3：四角色卡「开面」→ 选方向 sheet（选完即推入开面确认页）
    @State private var pickingRole: IVRoleCard?

    var body: some View {
        NavigationStack(path: $path) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    // v5.0 W5-01（P50-13/14）：面试首页重构（四席逐字卡/简历横滚/配置区/名额横幅/折线/最近十次）
                    // plans/练习场（刷题）退役——FR-50-42 刷题入口不存在（红线 2.3）；面试官画像并入面试报告（01 §6 处置表）
                    InterviewHomeV5View()
                        .environmentObject(app)
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            // v5.0.4：键盘收起双保险（滚动即收 + 点空白收；修复输入条停在顶部/点空白不收起）
            .scrollDismissesKeyboard(.interactively)
            .ppDismissKeyboardOnTap()
            .navigationTitle(L10n("Mock interview"))   // r90：「面试阵容」→「模拟面试」
            .refreshable { await loadAll() }
            .task { await loadAll() }
            .onAppear { Task { await loadAll() } }
            // v7.1 r25（IV-P1-03）：报告尾部三个出口由 Tab 根消费——pop 根 / 推历史 / 重置开面。
            // 不能只 dismiss：报告是从面试间推入的，dismiss 会回到已结束的面试间（审计 IV-P1-03）。
            .navigationDestination(isPresented: $showHistory) {
                InterviewHistoryView()
            }
            .onReceive(app.$pendingInterviewRoute) { route in
                guard let route else { return }
                app.pendingInterviewRoute = nil
                path = NavigationPath()
                stackKey = UUID()   // 强制重建到 Tab 根（view-based 链接也能被清掉）
                switch route {
                case .root:
                    break
                case .history:
                    DispatchQueue.main.async { showHistory = true }
                case .newSession:
                    // 重置开面状态：新首页消费空 launch（清 JD/company/highlight），不继承上一场。
                    DispatchQueue.main.async { app.pendingInterviewLaunch = AppState.InterviewLaunchRequest() }
                }
            }
            // v7.1 r25（IV-P1-04）：深链不再在这里消费——InterviewHomeV5View 直接消费
            // pendingInterviewLaunch，把 direction/version/JD/role 落到 V5 首页状态。
            // v5.0：开面面板=本 Tab v5 首页（InterviewHomeV5View）——旧 goPanel 死路径已移除。
            .navigationDestination(isPresented: $goResumeInput) {
                ReviewFlowV71View()
            }
            .alert(L10n("Add your resume first"), isPresented: $showResumeGate) {
                Button(L10n("Add resume")) { goResumeInput = true }
                Button(L10n("Got it"), role: .cancel) { }
            } message: {
                Text(app.isPaid
                     ? L10n("Both mock interviews and practice use questions from your resume. Paste it first, then start.")
                     : L10n("{0} free mock or practice sessions per day, with questions from your resume.\n\nPaste your resume first, then start.", app.freeInterviewsRemaining))
            }
            .sheet(isPresented: $showNewPlan) {
                PlanEditSheet(plans: $plans)
            }
            .sheet(item: $pickingRole) { role in
                // v4.5 D3-3：四角色卡「开面」→ 先选方向（版本默认最新）→ 角色即该卡角色
                RoleDirectionPickerSheet(directions: directions, onPick: { dirID in
                    pickingRole = nil
                    panelLaunch = AppState.InterviewLaunchRequest(directionID: dirID, roleHint: role.name)
                    goPanel = true
                })
            }
            .sheet(item: $editingPlan) { plan in
                // v3.14.1 FR-A5：sheet 内容包 NavigationStack——PlanDetailView 内的 NavigationLink
                //（「按此 JD 开一场实战」）在无 NavigationStack 的 sheet 里 100% 无响应（头号卖点按钮假死）。
                NavigationStack {
                    PlanDetailView(plan: plan)
                }
            }
        }
        .id(stackKey)
    }

    // MARK: 数据

    private func loadAll() async {
        async let t: () = loadToday()
        async let h: () = loadHistory()
        async let p: () = loadPlans()
        async let d: () = loadDirections()   // v4.5 D3-3：历史分组方向名映射
        _ = await (t, h, p, d)
    }

    /// v4.5 D3-3：方向列表（历史按版本分组的组头映射——失败静默退「版本简历」文案）
    private func loadDirections() async {
        let r: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        if case .ok(let box) = r { directions = box.directions }
    }

    private func loadToday() async {
        struct TodayWrap: Codable {
            let day: String
            let questions: [TodayBox.TodayQuestion]
            let streak: TodayBox.Streak
            let has_resume: Bool?
            let captured_today: Int?      // v4.5 D4：透传随记字段（TodayBox 新增可选成员——编译必填补齐）
            let capture_enabled: Bool?
        }
        let r: APIResult<TodayWrap> = await app.api.request("GET", "/api/today")
        if case .ok(let box) = r {
            today = TodayBox(day: box.day, questions: box.questions, streak: box.streak,
                             tier: app.tier, position_plus: nil,
                             captured_today: box.captured_today, capture_enabled: box.capture_enabled,
                             has_resume: box.has_resume, sprint: nil)
        }
    }

    private func loadHistory() async {
        let r: APIResult<IVSessionList> = await app.api.request("GET", "/api/interview/sessions?history=1")
        if case .ok(let v) = r { history = v }
    }

    private func loadPlans() async {
        let r: APIResult<InterviewPlanList> = await app.api.request("GET", "/api/interview/plans")
        if case .ok(let v) = r { plans = v }
        if case .fail(let e) = r { planError = e }
    }

    // MARK: ① v4.5 D3-3（P-40）：四角色卡天团（2×2 网格——静态形象位档 C）

    /// 四角色卡（逐字文案：角色名 + 职责行；开面 → 选方向 sheet → 开面确认页）
    private let roleCards: [IVRoleCard] = [
        IVRoleCard(name: L10n("HR screen"), duty: L10n("The person who screens your resume first"), icon: "person.crop.circle"),
        IVRoleCard(name: L10n("Round 1"), duty: L10n("Technical depth and business credibility"), icon: "briefcase.fill"),
        IVRoleCard(name: L10n("Round 2"), duty: L10n("Hiring manager: management, coordination, delivery"), icon: "person.2.fill"),
        IVRoleCard(name: L10n("Executive round"), duty: L10n("Personality and fit"), icon: "star.fill"),
    ]

    private var roleGrid: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Mock interview"))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            LazyVGrid(columns: [GridItem(.flexible(), spacing: 10), GridItem(.flexible(), spacing: 10)], spacing: 10) {
                ForEach(roleCards) { card in
                    roleCardView(card)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    private func roleCardView(_ card: IVRoleCard) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            Image(systemName: card.icon)
                .font(.system(size: 19)).foregroundColor(PP.textLow)
                .frame(width: 34, height: 34)
                .background(PP.bgCardHi.clipShape(Circle()))
            Text(card.name)
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(card.duty)
                .font(PP.font(11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                pickingRole = card
            } label: {
                Text(L10n("Start interview"))
                    .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 40)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
            .buttonStyle(.plain)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14)))
    }

    // MARK: ② 备考中

    @ViewBuilder
    private var plansSection: some View {
        let active = (plans?.plans ?? []).filter { $0.status == "active" }
        if !active.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(L10n("Interview prep · {0}", active.count)).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Button {
                        showNewPlan = true
                    } label: {
                        Label(L10n("New prep card"), systemImage: "plus.circle.fill")
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                }
                ForEach(active) { plan in
                    planCard(plan)
                }
            }
            .modifier(PP.cardBG())
        } else if plans != nil {
            // 无备考卡 → 练习场置顶；此处仅留一行入口（Tab 永不空屏：事件驱动+习惯驱动两种波形）
            Button {
                showNewPlan = true
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "calendar.badge.plus").font(.system(size: 15)).foregroundColor(PP.accentText)
                    Text(L10n("Interview coming up? Create a prep card and paste the JD to collect likely questions and defense cards."))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                    Spacer()
                    Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                .padding(11)
                .modifier(PP.cardBG())
            }
            .buttonStyle(.plain)
        }
    }

    private func planCard(_ plan: InterviewPlanBox) -> some View {
        Button {
            editingPlan = plan
        } label: {
            HStack(spacing: 10) {
                Image(systemName: "briefcase.fill")
                    .font(.system(size: 16)).foregroundColor(PP.accentText)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(plan.company).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                        if let left = plan.countdownText {
                            PPBadge(text: left, tint: PP.red)
                        }
                    }
                    if !plan.jdSummary.isEmpty {
                        Text(plan.jdSummary).font(PP.font(11)).foregroundColor(PP.textMid).lineLimit(2)
                    }
                }
                Spacer()
                Image(systemName: "chevron.right").font(.system(size: 12)).foregroundColor(PP.textLow)
            }
            .padding(11)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
        }
        .buttonStyle(.plain)
    }

    // MARK: ③ 练习场

    private var practiceSection: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text(L10n("Practice")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("See credits on the start screen")) // r26：付费/邀请/标准均按 SKU grants 计次，不再写“不限场”
                    .font(PP.font(11)).foregroundColor(PP.textMid)
            }
            // 「开一场」入口卡（面试舱唯一宿主入口；门禁沿 v3.9.16）
            Button {
                if app.hasResume {
                    panelLaunch = AppState.InterviewLaunchRequest()   // v4.5 D3-3：普通开场（无预绑）
                    goPanel = true
                } else {
                    showResumeGate = true
                }
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: app.hasResume ? "person.wave.2.fill" : "lock.fill")
                        .font(.system(size: 17))
                        .foregroundColor(app.hasResume ? PP.accentText : PP.textLow)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L10n("Start a mock interview")).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                        Text(L10n("Practice or full mock · Paste this role's JD · AI interviewer"))
                            .font(PP.font(11)).foregroundColor(PP.textMid)
                    }
                    Spacer()
                    Image(systemName: "chevron.right").font(.system(size: 12)).foregroundColor(PP.textLow)
                }
                .padding(12)
                .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 13)))
            }
            .buttonStyle(.plain)
            .opacity(app.hasResume ? 1 : 0.75)

            // 「今日摸一道」（D5 迁入；门禁：无 reported 深挖 → 引导卡）
            drillBlock
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder
    private var drillBlock: some View {
        if app.hasResume, let today {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(L10n("Daily question")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Text(today.streak.active_today ? L10n("{0} consecutive days", today.streak.count) : L10n("No question practiced today"))
                        .font(PP.font(11)).foregroundColor(today.streak.active_today ? PP.green : PP.textLow)
                }
                ForEach(Array(today.questions.enumerated()), id: \.element.id) { i, q in
                    Button {
                        // v5.0：刷题退役——drillTarget 不再消费
                    } label: {
                        HStack(spacing: 10) {
                            Text("\(i + 1)").font(PP.font(12, .bold))
                                .frame(width: 24, height: 24)
                                .background((q.answered ? PP.green : PP.accent).opacity(0.18).clipShape(Circle()))
                                .foregroundColor(q.answered ? PP.green : PP.accentText)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(q.question).font(PP.font(13, .medium)).foregroundColor(PP.textHi)
                                    .lineLimit(2).multilineTextAlignment(.leading)
                                if let gt = q.gap_title, !gt.isEmpty {
                                    PPBadge(text: gt, tint: PP.yellow)
                                }
                            }
                            Spacer()
                            Image(systemName: q.answered ? "book" : "chevron.right")
                                .foregroundColor(q.answered ? PP.textLow : PP.textLow)
                        }
                        .padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                }
                Button {
                    Task { await nextBatch() }
                } label: {
                    Text(app.tier == "free" ? L10n("Another set (unlimited with a subscription)") : L10n("Another set · Unlimited"))
                        .font(PP.font(12, .semibold))
                        .foregroundColor(app.tier == "free" ? PP.textLow : PP.accentText)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 9)
                        .background((app.tier == "free" ? PP.bgCard : PP.accentSoft).clipShape(RoundedRectangle(cornerRadius: 10)))
                }
                .buttonStyle(.plain)
            }
        } else if app.hasResume {
            ProgressView().tint(PP.accentText).frame(maxWidth: .infinity)
        } else {
            // 门禁引导卡（A2 空态规范；服务端 /api/today has_resume 守卫配套停发兜底题）
            VStack(alignment: .leading, spacing: 8) {
                Label(L10n("Complete your first roundtable review first"), systemImage: "doc.text.magnifyingglass")
                    .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                Text(L10n("The question-taking and gap-closed loop generates questions based on your resume - there is no question-taking/question-taking function before uploading your resume."))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                NavigationLink {
                    ReviewFlowV71View()
                } label: {
                    // v3.14.1 FR-D5 / v4.4.1 D0-3：话术收敛——统一「开始第一场圆桌评审」（深挖术语退役，与 ResumeHubView:83 口径对齐）
                    Text(L10n("Start your first roundtable review")).font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            }
            .padding(12)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
        }
    }

    private func nextBatch() async {
        struct NextBox: Codable { let questions: [TodayBox.TodayQuestion] }
        let r: APIResult<NextBox> = await app.api.request("POST", "/api/today/next")
        if case .ok(let v) = r {
            today?.questions = v.questions
        } else if case .fail(let e) = r {
            drillError = e
        }
    }

    // MARK: ④ 历史复盘（v4.5 D3-3 P-40 第 5 区：按简历版本分组——组头「X 方向 · 当前交付版/版本简历」；
    // resume_history_id 为空的行归「更早的面试」防御性分组放最底）

    /// 历史分组载荷（组 key = direction_id|resume_history_id；「更早的面试」固定尾组）
    private struct SessionGroup: Identifiable {
        let key: String
        let title: String
        let sessions: [IVSessionList.IVSessionRow]
        var id: String { key }
    }

    @ViewBuilder
    private var historySection: some View {
        if let history, !history.sessions.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(L10n("Interview history · {0}", history.sessions.count)).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                }
                ForEach(groupedSessions(history.sessions)) { group in
                    sessionGroupBlock(group)
                }
            }
            .modifier(PP.cardBG())
        }
    }

    @ViewBuilder
    private func sessionGroupBlock(_ group: SessionGroup) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(group.title)
                .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
            ForEach(group.sessions) { s in
                // v3.14.1 FR-D6：按 state 渲染——reported ✓ 可看报告；finished（答完待 finish）
                // 可点（报告页错误态有「重新生成报告」重试兜底）；未完成场次（asking 2h 内
                // 或已收敛 abandoned）点入中断场次卡（题目数/已答数/中断说明 + 作废入口）——
                // 点入不再 404 死页；续场入口是 v3.15 FR-G3 本版不做。
                if s.state == "reported" || s.state == "finished" || s.report_pending == true {
                    NavigationLink {
                        InterviewReportView(sessionID: s.id)
                    } label: {
                        historyRow(s)
                    }
                    .buttonStyle(.plain)
                } else {
                    NavigationLink {
                        InterruptedSessionView(session: s) {
                            Task { await loadAll() }
                        }
                    } label: {
                        historyRow(s)
                    }
                    .buttonStyle(.plain)
                }
            }
        }
        .padding(10)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    /// 分组：resume_history_id 非空按 (direction_id, resume_history_id) 组——组头取方向名映射
    ///（该 history == 方向 latest_history_id → 「当前交付版」，否则「版本简历」——拿不到版本序的诚实口径）；
    /// 空行归「更早的面试」（防御性分组——旧服务端/未锁版本场次；放最底）。
    private func groupedSessions(_ sessions: [IVSessionList.IVSessionRow]) -> [SessionGroup] {
        var order: [String] = []
        var buckets: [String: [IVSessionList.IVSessionRow]] = [:]
        var titles: [String: String] = [:]
        for s in sessions {
            let hid = s.resume_history_id ?? ""
            let did = s.direction_id ?? ""
            if hid.isEmpty {
                if buckets["legacy"] == nil {
                    order.append("legacy")
                    titles["legacy"] = L10n("Earlier interviews")
                }
                buckets["legacy", default: []].append(s)
            } else {
                let key = "\(did)|\(hid)"
                if buckets[key] == nil {
                    order.append(key)
                    let dTitle = directions.first { $0.id == did }?.title ?? ""
                    let isLatest = directions.first { $0.id == did }?.latest_history_id == hid
                    titles[key] = dTitle.isEmpty ? L10n("Version resume") : L10n("{0} direction · {1}", dTitle, isLatest ? L10n("Current application version") : L10n("Version resume"))
                }
                buckets[key, default: []].append(s)
            }
        }
        // 「更早的面试」固定放最底（防御性分组不压正常组）
        if let idx = order.firstIndex(of: "legacy") {
            order.remove(at: idx)
            order.append("legacy")
        }
        return order.map { SessionGroup(key: $0, title: titles[$0] ?? "", sessions: buckets[$0] ?? []) }
    }

    private func historyRow(_ s: IVSessionList.IVSessionRow) -> some View {
        HStack(spacing: 10) {
            Image(systemName: s.state == "reported" ? "checkmark.circle.fill" : "circle.dashed")
                .foregroundColor(s.state == "reported" ? PP.green : PP.textLow)
            VStack(alignment: .leading, spacing: 2) {
                Text("\(s.scene.isEmpty ? L10n("Universal") : s.scene) · \(s.persona)")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                Text(s.created_at.prefix(10))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
            Spacer()
            if s.state == "finished" || s.report_pending == true {
                PPBadge(text: L10n("Report pending"), tint: PP.yellow)
            } else if s.state != "reported" {
                // v3.14.1 FR-D6：未完成场次终态徽标（asking 2h 内或已收敛 abandoned；点入看说明）
                PPBadge(text: L10n("Incomplete · View details"), tint: PP.textMid)
            }
            if let sc = s.avg_score_display ?? (s.avg_score.map { InteractMath.smooth1($0 * 10, n: max(s.q_total, 1)) / 10 }) {
                Text(String(format: "%.1f", sc)).font(PP.font(13, .bold)).foregroundColor(PP.accentText)
            }
        }
        .padding(9)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }
}

// MARK: - v4.5 D3-3（P-40）：四角色卡数据 + 选方向 sheet

/// 四角色卡（逐字文案：name 职责 duty；icon 静态形象位档 C——不做头像包）
struct IVRoleCard: Identifiable {
    let name: String
    let duty: String
    let icon: String
    var id: String { name }
}

/// 四角色卡「开面」→ 选方向 sheet（选完 → InterviewLaunchRequest(directionID, roleHint) 推入开面确认页；
/// 版本默认该方向最新版——InterviewHomeView 落库时兑底 latest_history_id）
struct RoleDirectionPickerSheet: View {
    let directions: [DirectionListItem]
    var onPick: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var app: AppState
    @State private var selectedID = ""
    @State private var loading = true

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Label(L10n("Pick a direction to start"), systemImage: "person.crop.circle.badge.clock")
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    if loading {
                        ProgressView().tint(PP.accentText)
                    } else if directions.isEmpty {
                        Text(L10n("No directions yet. Create one in the Resume tab, then come back."))
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    } else {
                        ForEach(directions) { d in
                            Button {
                                selectedID = d.id
                            } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: selectedID == d.id ? "checkmark.circle.fill" : "circle")
                                        .foregroundColor(selectedID == d.id ? PP.accentText : PP.textLow)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(d.title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                                        Text(L10n("{0} versions · Latest version", d.version_count ?? 0))
                                            .font(PP.font(11)).foregroundColor(PP.textLow)
                                    }
                                    Spacer()
                                    let familyName = RoleFamily.name(d.role_family)
                                    if !familyName.isEmpty {
                                        PPBadge(text: familyName, tint: PP.blue)
                                    }
                                }
                                .padding(11)
                                .frame(minHeight: 48)
                                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Choose direction"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L10n("Cancel")) { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(L10n("Start interview")) {
                        if !selectedID.isEmpty {
                            onPick(selectedID)
                        }
                    }
                    .disabled(selectedID.isEmpty)
                }
            }
            .task {
                // 默认选中首个已有版本的方向（版本默认最新——开面落库时同源兑底）
                if !directions.isEmpty && selectedID.isEmpty {
                    selectedID = directions.first(where: { ($0.latest_history_id ?? "").isEmpty == false })?.id
                        ?? directions.first?.id ?? ""
                }
                loading = false
            }
        }
            }
}

// MARK: - v3.14.1 FR-D6：中断场次卡（未完成场次点入不再 404——题目数/已答数/中断说明 + 作废入口）

struct InterruptedSessionView: View {
    let session: IVSessionList.IVSessionRow
    var onVoided: () -> Void

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var answered: Int?
    @State private var voidBusy = false
    @State private var error: APIError?

    /// 详情端点最小解码（progress.answered/total；服务端 sessionView 同构）
    private struct SessionDetailBox: Codable {
        let progress: ProgressBox?
        struct ProgressBox: Codable { let answered: Int?; let total: Int? }
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let error { PPErrorBanner(error: error) { } }
                VStack(alignment: .leading, spacing: 10) {
                    Label(L10n("This interview wasn't completed"), systemImage: "clock.badge.exclamationmark")
                        .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                    Text("\(session.scene.isEmpty ? L10n("Universal") : session.scene) · \(session.persona) · \(String(session.created_at.prefix(10)))")
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                    Text(L10n("{0} questions in this session{1}. Sessions unfinished for over 2 hours are archived as incomplete.", session.q_total, answered.map { L10n(", {0} questions answered before interruption", $0) } ?? ""))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(L10n("Interrupted sessions don't produce a report. Resume is coming in v3.15. For now, discard this session or start a new one."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .modifier(PP.cardBG())

                Button {
                    Task { await voidSession() }
                } label: {
                    PPPrimaryButton(title: voidBusy ? L10n("Processing…") : L10n("Discard session"), height: 44)
                }
                .buttonStyle(.plain)
                .disabled(voidBusy)
                Text(L10n("Discarding removes it from history. Other sessions and skill scores are unaffected."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Incomplete sessions"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await loadDetail() }
    }

    private func loadDetail() async {
        let r: APIResult<SessionDetailBox> = await app.api.request("GET", "/api/interview/sessions/\(session.id)")
        if case .ok(let v) = r { answered = v.progress?.answered }
    }

    /// 作废（DELETE /api/interview/sessions/{sid} 软删；只有未完成场次可作废；
    /// 回包 {voided:true} 走泛型 request + 本地解码盒——APIClient.request 支持任意 method）
    private func voidSession() async {
        struct VoidBox: Codable { let voided: Bool? }
        voidBusy = true
        defer { voidBusy = false }
        let r: APIResult<VoidBox> = await app.api.request("DELETE", "/api/interview/sessions/\(session.id)")
        if case .fail(let e) = r {
            error = e
        } else {
            onVoided()
            dismiss()
        }
    }
}

// MARK: - 新建备考 sheet（岗位名 + JD + 面试时间）

struct PlanEditSheet: View {
    @Binding var plans: InterviewPlanList?
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var app: AppState
    @State private var company = ""
    @State private var jd = ""
    @State private var at = Date()
    @State private var hasAt = false
    @State private var busy = false
    @State private var error: APIError?

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if let error { PPErrorBanner(error: error) }
                    VStack(alignment: .leading, spacing: 8) {
                        Text(L10n("Role name *")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                        TextField(L10n("e.g. Senior Product Manager at NoteToOffer"), text: $company)
                            .font(PP.font(14))
                            .padding(11)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        Text(L10n("Original JD *")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                        TextEditor(text: $jd).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                            .font(PP.font(13))
                            .frame(minHeight: 130)
                            .scrollContentBackground(.hidden)
                            .padding(9)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                        Text(L10n("After you paste a JD, this prep card collects likely questions and defense cards; full mocks can use this JD."))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        Toggle(L10n("Set interview time (optional)"), isOn: $hasAt)
                            .font(PP.font(13))
                        if hasAt {
                            DatePicker(L10n("Time"), selection: $at)
                                .font(PP.font(13))
                        }
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("New prep card"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(busy ? L10n("Saving…") : L10n("Save")) { Task { await save() } }
                        .disabled(busy || company.isEmpty || jd.count < 10)
                }
            }
        }
        .ppKeyboardDone()
            }

    private func save() async {
        busy = true
        defer { busy = false }
        let r: APIResult<InterviewPlanList> = await app.api.request("POST", "/api/interview/plans", body: [
            "company": company,
            "jd_text": jd,
            "interview_at": hasAt ? ISO8601DateFormatter().string(from: at) : "",
        ])
        switch r {
        case .ok(let v):
            plans = v
            dismiss()
        case .fail(let e): error = e
        }
    }
}

// MARK: - 备考详情页（JD 原文 + 押题清单 + 防守卡摘要 + 按此 JD 开一场实战）

struct PlanDetailView: View {
    let plan: InterviewPlanBox
    @EnvironmentObject var app: AppState
    @State private var jdExpanded = false
    @State private var status: OnePlus1StatusBox?
    @State private var archived = false

    private var predictedQuestions: [String] { app.latestDig?.first_batch_questions ?? [] }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                headerCard
                jdCard
               predictCard
                defenseCard
                actionCard
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Prep · {0}", plan.company))
        .navigationBarTitleDisplayMode(.inline)
        .task { await loadDefense() }
    }

    private var headerCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(plan.company).font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if let left = plan.countdownText, !archived {
                    PPBadge(text: left, tint: PP.red)
                }
                if archived || plan.status == "archived" {
                    PPBadge(text: L10n("Completed"), tint: PP.textLow)
                }
            }
            if let at = plan.interview_at_display {
                Text(L10n("Interview time · {0}", at)).font(PP.font(12)).foregroundColor(PP.textMid)
            }
        }
        .modifier(PP.cardBG())
    }

    private var jdCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Original JD")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Button(jdExpanded ? L10n("Close") : L10n("Expand")) { withAnimation { jdExpanded.toggle() } }
                    .font(PP.font(12)).foregroundColor(PP.accentText)
            }
            Text(plan.jd_text)
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .lineLimit(jdExpanded ? nil : 4)
                .lineSpacing(3)
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder
    private var predictCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Likely questions · From your latest roundtable review")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
            if predictedQuestions.isEmpty {
                Text(L10n("No likely questions yet. They collect here after a roundtable review."))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            } else {
                ForEach(predictedQuestions, id: \.self) { q in
                    Label(q, systemImage: "target")
                        .font(PP.font(12)).foregroundColor(PP.textHi)
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
            }
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder
    private var defenseCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Interview defense cards")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
            if let defs = status?.defense_card, !defs.isEmpty {
                // 订阅：完整答法；免费：摘要口径（D4 精神——数量 + 标题，不含答法全文）
                if app.isPaid {
                    ForEach(defs.prefix(6)) { d in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text(d.claim).font(PP.font(13, .semibold)).foregroundColor(PP.textHi).lineLimit(1)
                                Spacer()
                                HeatDot(heat: d.risk)
                            }
                            Text(L10n("Your interviewer may ask: {0}", d.question)).font(PP.font(12)).foregroundColor(PP.textMid)
                            Text(d.answer_skeleton).font(PP.font(12)).foregroundColor(PP.textHi)
                        }
                        .padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                    }
                } else {
                    Text(L10n("{0} defense cards (the claims most likely to be challenged, plus answer outlines). Upgrade to unlock full answers.", defs.count))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                    ForEach(defs.prefix(3)) { d in
                        Label(d.claim, systemImage: "shield.lefthalf.filled")
                            .font(PP.font(12)).foregroundColor(PP.textHi)
                            .lineLimit(1)
                    }
                }
            } else if status != nil {
                Text(L10n("No defense cards yet. They're generated with your 1+1 resume."))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            } else {
                ProgressView().tint(PP.accentText)
            }
        }
        .modifier(PP.cardBG())
    }

    private var actionCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !archived && plan.status == "active" {
                // v5.0：plans UI 退役（面试官画像并入面试报告——处置表）；JD 实战走首页输入区
                EmptyView()
                .buttonStyle(.plain)
                Button {
                    Task { await archive() }
                } label: {
                    Text(L10n("Interview done — archive it")).font(PP.font(12, .semibold)).foregroundColor(PP.textLow)
                }
                .buttonStyle(.plain)
            } else {
                Text(L10n("Archived. Create a new prep card for your next interview."))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            }
        }
        .modifier(PP.cardBG())
    }

    private func loadDefense() async {
        let r: APIResult<OnePlus1StatusBox> = await app.api.request("GET", "/api/deepdig/oneplus1/status")
        if case .ok(let v) = r { status = v }
    }

    private func archive() async {
        struct Box: Codable { let plans: [InterviewPlanBox] }
        let r: APIResult<Box> = await app.api.request("PUT", "/api/interview/plans/\(plan.id)", body: ["status": "archived"])
        if case .ok = r { archived = true }
    }
}
