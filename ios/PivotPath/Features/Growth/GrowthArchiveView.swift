// GrowthView.swift — 开始 Tab 根视图（v3.14.0 FR-A D1 → v4.5 D4 P-10 开始页重排）。
//
// v4.5 重排后首屏（自上而下）：① 回流横幅（≥90 天未记且随记>0）② 今日面板（问候 + 连胜微标 +
// 「说给 App 听」hero + 冲刺卡）③ 雷达卡「最近的方向感」——v4.5.x 数据积累版不出卡（不渲染）
// ④ 成长时间线主体（统计微条 + 最近 7 条混合事件流 GET /api/timeline）⑤ 空态双入口（无 dig 且
// timeline 空）⑥ 既有区块：圆桌状态卡/行业风向/场景入口卡/差距看板/分位爬坡（保持不动）。
// 摸题已迁至面试 Tab 练习场（D5）；本页不再出现题目内容。
// v3.11.0 FR-A：钱途档展示下线（v3.13.0 起含评分口径卡 ScoreCalibNotice）。
import SwiftUI

struct GrowthArchiveView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    @State private var curve: GrowthCurveBox?
    @State private var gaps: GapBoard?
    @State private var error: APIError?
    @State private var reverifyBusy = false
    @State private var reverifyResult: ReverifyBox?
    // v4.2 F13.2：最近一场圆桌的 headline 摘要（minutes 端点下发；两态占位行附属信息）
    @State private var minutesHeadline: String?

    // MARK: v4.5 D4 P-10 开始页重排状态
    @State private var today: TodayBox?              // 问候/连胜/hero 对勾态/冲刺卡数据源
    @State private var showCapture = false            // hero → CaptureRecorderView sheet
    @State private var showOffer = false              // 冲刺卡「有好消息？」→ offer 申报 sheet
    @State private var timelineLoaded = false         // 首拉完成（空态判据——防首屏闪烁）
    @State private var organizeNotice = false         // 「已帮你整理好了」toast（timeline 刷新检测到新整理条目）
    @State private var organizeTask: Task<Void, Never>?
    // 回流横幅：pp.banner_dismissed_at 时间戳 + 7 天判定
    @State private var bannerDismissedAt = UserDefaults.standard.double(forKey: "pp.banner_dismissed_at")

    struct ReverifyBox: Codable {
        let scores: Scores
        // v3.14.1 FR-C2：复核出分口 _display（服务端同款算式；旧服务端缺省=nil → 客户端 mirror 兑底）
        let scores_display: ScoresDisplay?
        let position: Position
        let salary_band: SalaryBand?   // 字段保留仅为旧载荷解码兼容（v3.11.0 起恒 nil）
        let note: String
        struct Scores: Codable { let resume: Double; let ability: Double }
        struct ScoresDisplay: Codable { let resume: Double?; let ability: Double? }
        struct Position: Codable { let percentile: Double; let wording: String; let pool: String }
        /// 统一读法（FR-C1 同构）：_display 优先，smoothInt mirror（n=5）兑底
        var resumeDisplay: Int {
            if let d = scores_display?.resume { return Int(d.rounded()) }
            return InteractMath.smoothInt(scores.resume, n: 5)
        }
        var abilityDisplay: Int {
            if let d = scores_display?.ability { return Int(d.rounded()) }
            return InteractMath.smoothInt(scores.ability, n: 5)
        }
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let error { PPErrorBanner(error: error) { showPaywall.wrappedValue = PaywallContext(reason: .growthAdvanced) } }

                    // v3.13.0 FR-A A7-3：一次性评分口径说明卡（与深挖结果页同源）
                    ScoreCalibNotice()

                    // ── v4.5 P-10 重排（自上而下）：回流横幅 → 今日面板 → 成长时间线主体 ──
                    if bannerVisible { returnBanner }
                    todayPanel
                    timelineSection

                    // ── ⑤ 既有区块：圆桌状态卡 + 行业风向（2s 轮询深挖实时状态） ──
                    todayBlock

                    // ── ⑥ 场景入口卡（核心动作一步直达；配额信息在副文案） ──
                    sceneEntries

                    // ── ⑦ 差距看板（全员）+ 分位爬坡/重验（Pro） ──
                    if app.isPro {
                        proContent
                    } else {
                        freeContent
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("Start"))  // v4.4.1 D0-3：「成长」→「开始」
            .task {
                await app.loadDigState()
                await app.loadLatestDig()
                await app.loadIndustry()
                await app.loadResumeStatus()
                await loadToday()          // v4.5 P-10：问候/连胜/hero 对勾态/冲刺卡数据源
                await refreshTimeline()    // v4.5 P-10：时间线主体（GET /api/timeline?limit=7）
                await load()
                // running 期间每 2s 轮询实时状态（视图移除时随 task 自动取消）
                while !Task.isCancelled {
                    if app.digState?.isRunning != true { break }
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                    await app.loadDigState()
                }
                // 轮询至挖完：补拉一次报告，进度卡接管最新成绩
                if app.digState?.isReported == true, app.latestDig?.dig_id != app.digState?.dig_id {
                    await app.loadLatestDig()
                }
                await loadMinutesHeadline()   // v4.2 F13.2：两态占位行的 headline 摘要（若有）
            }
            // v4.5 P-10：随记 sheet 关闭后同屏闭环——回前台/关 sheet 重拉 today + timeline
            .onAppear {
                Task {
                    await app.loadDigState()
                    await loadToday()
                    await refreshTimeline()
                }
            }
            .refreshable {
                await app.loadDigState()
                await app.loadLatestDig()
                await app.loadIndustry()
                await app.loadResumeStatus()
                await loadToday()          // v4.5 P-10
                await refreshTimeline()    // v4.5 P-10
                await load()
                await loadMinutesHeadline()   // v4.2 F13.2
            }
            // v4.5 P-10：hero → 随记录音页（entry=start_hero——sheet 关闭后 onAppear 重拉 timeline）
            .sheet(isPresented: $showCapture) {
                CaptureRecorderView(entry: "start_hero")
                    .environmentObject(app)
            }
            // v4.5 P-10：冲刺卡「有好消息？」→ offer 申报 sheet
            .sheet(isPresented: $showOffer) {
                OfferReportSheet(onReported: {
                    Task {
                        await loadToday()
                        await refreshTimeline()   // 归档冲刺 → milestone 事件即时上墙
                    }
                })
                .environmentObject(app)
            }
        }
    }

    // MARK: v4.5 P-10 ① 回流横幅（≥90 天未记且随记 >0；关闭 7 天记忆 pp.banner_dismissed_at）

    private var bannerDismissed: Bool {
        bannerDismissedAt > 0 && Date().timeIntervalSince1970 - bannerDismissedAt < 7 * 86400
    }

    private var bannerVisible: Bool {
        guard !bannerDismissed, timelineLoaded else { return false }
        guard let last = app.timelineEvents.first, let days = TimelineFmt.daysSince(last.at), days >= 90 else { return false }
        return captureTotal > 0
    }

    /// 随记总数口径（今日已记数与时间线窗口内随记条数取大——回流判定与文案 X）
    private var captureTotal: Int {
        let inWindow = app.timelineEvents.filter { $0.kind == "capture" }.count
        return max(today?.captured_today ?? 0, inWindow)
    }

    private var returnBanner: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                NavigationLink {
                    TimelineAllView()
                } label: {
                    HStack(spacing: 10) {
                        Image(systemName: "tray.full.fill")
                            .font(.system(size: 18)).foregroundColor(PP.accentText)
                        Text(L10n("All {0} of your demerits are still there, none of them have been lost.", captureTotal))
                            .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                    }
                }
                .buttonStyle(.plain)
                Spacer()
                Button {
                    bannerDismissedAt = Date().timeIntervalSince1970
                    UserDefaults.standard.set(bannerDismissedAt, forKey: "pp.banner_dismissed_at")
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 18)).foregroundColor(PP.textLow)
                }
                .buttonStyle(.plain)
                .frame(minHeight: 44)
            }
            Button {
                app.pendingTab = .resume   // 右侧次链接：看看简历
            } label: {
                Text(L10n("View resume →"))
                    .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
            }
            .buttonStyle(.plain)
            .frame(minHeight: 44)
        }
        .padding(14)
        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous)))
    }

    // MARK: v4.5 P-10 ② 今日面板（问候 + 连胜微标 + 「说给 App 听」hero + 冲刺卡）

    private var greeting: String {
        let h = Calendar.current.component(.hour, from: Date())
        if h < 12 { return L10n("Good morning") }
        if h < 18 { return L10n("Good afternoon") }
        return L10n("Good evening")
    }

    private var todayPanel: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(greeting)
                    .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if let st = today?.streak, st.count > 0 {
                    PPBadge(text: L10n("Streak {0} days", st.count), tint: PP.accentText)
                }
            }
            heroCaptureCard
            sprintCard
        }
    }

    /// 今日已记（today.captured_today > 0）→ 对勾态「今天记过了」次级样式仍可再记
    private var capturedToday: Bool {
        (today?.captured_today ?? 0) > 0
    }

    private var heroCaptureCard: some View {
        Button {
            showCapture = true
        } label: {
            HStack(spacing: 12) {
                ZStack {
                    RoundedRectangle(cornerRadius: 16)
                        .fill(capturedToday ? PP.green.opacity(0.16) : PP.accent.opacity(0.16))
                        .frame(width: 52, height: 52)
                    Image(systemName: capturedToday ? "checkmark.circle.fill" : "mic.fill")
                        .font(.system(size: 22))
                        .foregroundColor(capturedToday ? PP.green : PP.accentText)
                }
                VStack(alignment: .leading, spacing: 3) {
                    Text(L10n("Tell the App"))
                        .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                    Text(capturedToday ? L10n("Remembered it today") : L10n("Have you made a note today?"))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                }
                Spacer()
                Image(systemName: "chevron.right").font(.system(size: 13)).foregroundColor(PP.textLow)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background((capturedToday ? PP.green : PP.accent).opacity(0.08)
                .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous)))
            .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous)
                .stroke((capturedToday ? PP.green : PP.accent).opacity(0.35), lineWidth: 1.2))
        }
        .buttonStyle(.plain)
        .frame(minHeight: 44)
    }

    /// 冲刺卡（数据源 today.sprint——无 sprint 不渲染；GET /api/growth/radar 灰度位 v4.5.x 同判不出卡）
    @ViewBuilder
    private var sprintCard: some View {
        if let sprint = today?.sprint {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Label(L10n("Sprint in progress"), systemImage: "flag.fill")
                        .font(PP.font(15, .bold)).foregroundColor(PP.accentText)
                    Spacer()
                    if let ends = sprint.ends_at, !ends.isEmpty {
                        Text(L10n("To {0}", String(ends.prefix(10))))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                }
                Text(L10n("Every transaction recorded in this process is in the timeline; when you get the offer point, \"Is there any good news?\" - certification and filing."))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                Button {
                    showOffer = true
                } label: {
                    Label(L10n("Any good news?"), systemImage: "party.popper.fill")
                        .font(PP.font(14, .semibold)).foregroundColor(PP.green)
                        .frame(minHeight: 44)
                }
                .buttonStyle(.plain)
            }
            .modifier(PP.cardBG())
        }
    }

    // MARK: v4.5 P-10 ④ 成长时间线主体（统计微条 + 最近 7 条混合事件流）
    // （雷达卡「最近的方向感」：v4.5.x 数据积累版不出卡——灰度默认 false，本波不渲染）

    /// 空态双入口接管（timeline 空且无 dig）——emptyProgressCard 同态避双报
    private var dualEmptyShown: Bool {
        timelineLoaded && app.timelineEvents.isEmpty && app.latestDig == nil
    }

    @ViewBuilder
    private var timelineSection: some View {
        if dualEmptyShown {
            emptyDualCard
        } else if timelineLoaded && !app.timelineEvents.isEmpty {
            timelineCard
        }
    }

    private var timelineCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(L10n("Growth timeline"))
                    .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                Spacer()
                NavigationLink {
                    TimelineAllView()
                } label: {
                    Text(L10n("View all →"))
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                        .frame(minHeight: 44)
                }
                .buttonStyle(.plain)
            }
            if organizeNotice {
                Label(L10n("Already organized for you"), systemImage: "sparkles")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.green)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
                    .background(PP.green.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 9)))
            }
            Text(L10n("Total {0} items · Longest winning streak {1} days", app.timelineEvents.count, today?.streak.count ?? 0))
                .font(PP.font(11)).foregroundColor(PP.textLow)
            ForEach(app.timelineEvents) { e in
                timelineRow(e)
            }
        }
        .modifier(PP.cardBG())
    }

    /// 事件行卡（TimelineRowView 同源——kind 图标 + title + 相对时间；随记条目 organized 后 title 即摘要）
    private func timelineRow(_ e: TimelineEvent) -> some View {
        TimelineRowView(e: e)
    }

    /// 空态双入口卡（timeline 空且无 dig）：把经历理全 / 先记一笔也行
    private var emptyDualCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Sort out the experience"))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Paste your resume once, and five reviewers will comment publicly; every note you write down will appear in the timeline."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            NavigationLink {
                ReviewFlowV71View()
            } label: {
                PPPrimaryButton(title: L10n("Sorting out the experience - starting the first roundtable review"), height: 44)
            }
            .buttonStyle(.plain)
            Button {
                showCapture = true
            } label: {
                Text(L10n("It’s okay to write down something first"))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 44)
            }
            .buttonStyle(.plain)
        }
        .modifier(PP.cardBG())
    }

    // MARK: v4.5 P-10 数据（GET /api/today + GET /api/timeline?limit=7）

    private func loadToday() async {
        let r: APIResult<TodayBox> = await app.api.request("GET", "/api/today")
        if case .ok(let box) = r {
            today = box
            app.captureEnabled = box.capture_enabled   // 灰度位镜像（AppState 单源）
        }
    }

    private func refreshTimeline() async {
        let before = app.timelineEvents
        await app.loadTimeline()
        timelineLoaded = true
        detectOrganizedUpgrade(before, app.timelineEvents)
    }

    /// 「已帮你整理好了」toast 判据：刷新前后同一条 capture 的 title 变了（原文 → 服务端整理摘要）
    private func detectOrganizedUpgrade(_ before: [TimelineEvent], _ after: [TimelineEvent]) {
        let prev = Dictionary(uniqueKeysWithValues: before.map { ($0.id, $0.title) })
        for e in after where e.kind == "capture" {
            if let old = prev[e.id], old != e.title {
                organizeNotice = true
                organizeTask?.cancel()
                organizeTask = Task {
                    try? await Task.sleep(nanoseconds: 3_000_000_000)
                    if !Task.isCancelled { organizeNotice = false }
                }
                return
            }
        }
    }

    // MARK: ① 今日区块

    private var todayBlock: some View {
        VStack(alignment: .leading, spacing: 16) {
            // 深挖进行中 / 报告已就绪（优先级高于进度卡）
            if app.digState?.isRunning == true {
                digRunningCard
            } else if app.hasUnseenReport {
                digReadyCard
            }
            // v4.5 P-10：空态双入口卡接管（timeline 空且无 dig）——emptyProgressCard 同态避双报
            if app.latestDig == nil && !app.latestDigLoading && !dualEmptyShown {
                emptyProgressCard
            } else if let dig = app.latestDig {
                progressCard(dig)
            } else {
                ProgressView().tint(PP.accentText).padding(.top, 40)
            }
            industryCarousel
        }
    }

    private var digRunningCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: "flame.fill")
                    .font(.system(size: 16)).foregroundColor(PP.accentText)
                // v4.2 F6.2：等待文案统一圆桌语境（允许文案族：「五位评审正在传阅你的简历」「评议仍在进行」；
                // 「深挖进行中 · 正在分析」+服务端阶段标签机器词退役）
                Text(L10n("Review is still in progress"))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
            }
            Text(L10n("Five reviewers are circulating your resume"))
                .font(PP.font(11)).foregroundColor(PP.textMid)
            // v4.2 F13.2：进度条/百分比隐喻退役（「正在分析 + 百分比进度条」判死刑）——
            // 改两态占位：上一场圆桌已完成（+headline 摘要若有）/ 还没开过圆桌
            Text(previousRoundtableLine)
                .font(PP.font(11)).foregroundColor(PP.textMid)
            NavigationLink {
                RoundtableLiveView(mode: app.digState?.mode ?? "resume_only", resumeDig: true)
            } label: {
                Text(L10n("Enter the roundtable →"))   // v4.2 F13.2：「查看进度」进度隐喻退役
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .modifier(PP.cardBG())
    }

    private var digReadyCard: some View {
        NavigationLink {
            DirectionReportView(dig: app.latestDig)
                .onAppear {
                    if let id = app.digState?.dig_id { AppState.markDigSeen(id) }
                }
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 16)).foregroundColor(PP.green)
                Text(L10n("Report is ready · View →"))
                    .font(PP.font(15, .bold)).foregroundColor(PP.green)
                Spacer()
            }
            .modifier(PP.cardBG())
        }
        .buttonStyle(.plain)
    }

    /// 冲刺进度卡（达标线对比——不编行业均分；三分数统一口径：简历分/能力分）
    private func progressCard(_ dig: DigReport) -> some View {
        let target = 75.0 // 目标岗位达标线（分位口径；正式版从 public.json position_target 下发）
        let pct = min(dig.position.percentile, 100)
        let gap = max(0, target - pct)
        return VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(L10n("My sprint progress")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Spacer()
            }
            // v4.2 F13.2：两态占位（有已完成圆桌）——「上一场圆桌已完成」+最近 headline 摘要（若有）
            Text(previousRoundtableLine)
                .font(PP.font(11)).foregroundColor(PP.textMid)
                .lineLimit(1)
            HStack(alignment: .firstTextBaseline, spacing: 18) {
                VStack(alignment: .leading, spacing: 2) {
                    // v3.14.1 FR-C2：接入统一读法（scores_display 优先，mirror 兑底；原 raw Int 截断退役）
                    Text("\(dig.resumeDisplay)")
                        .font(PP.font(34, .bold)).foregroundColor(PP.accentText)
                    Text(L10n("Resume score")).font(PP.font(11)).foregroundColor(PP.textLow)
                }
                VStack(alignment: .leading, spacing: 2) {
                    Text("\(dig.abilityDisplay)")
                        .font(PP.font(34, .bold)).foregroundColor(PP.blue)
                    Text(L10n("Capability score")).font(PP.font(11)).foregroundColor(PP.textLow)
                }
                Spacer()
                VStack(alignment: .trailing, spacing: 2) {
                    Text(dig.position.wording)
                        .font(PP.font(15, .bold)).foregroundColor(PP.green)
                    Text(dig.position.pool).font(PP.font(10)).foregroundColor(PP.textLow)
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                GeometryReader { g in
                    ZStack(alignment: .leading) {
                        Capsule().fill(PP.bgCardHi).frame(height: 8)
                        Capsule().fill(PP.accent)
                            .frame(width: g.size.width * pct / 100, height: 8)
                        Circle().fill(PP.green)
                            .frame(width: 10, height: 10)
                            .offset(x: g.size.width * target / 100 - 5)
                    }
                }
                .frame(height: 10)
                Text(gap > 0
                     ? L10n("Exceeded {0}% of the candidates · Still {1} points away from reaching the target position - practice an interview to get the fastest rise", Int(pct), Int(gap))
                     : L10n("Exceeded {0}% of candidates · Passed the mark - go to the interview according to this density", Int(pct)))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
            }
        }
        .modifier(PP.cardBG())
    }

    /// 无深挖空态（A7：无兜底题、付费卡不置顶——引导卡）
    private var emptyProgressCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label(L10n("Start with a resume"), systemImage: "doc.text.magnifyingglass")
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            // v4.2 F13.2：两态占位（无已完成圆桌）→「还没开过圆桌」；
            // v4.2 F6.3：旧不实时长口径清零——改诚实口径（全程约 6 至 10 分钟）
            Text(L10n("I haven't held a roundtable yet - paste your resume once, and five reviewers will comment publicly (the whole process takes about 6 to 10 minutes): resume double points, candidate pool position, accessible directions, and gap list."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            Text(L10n("Before uploading your resume, the question brushing and quiz functions will not appear - lay a solid foundation first."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(PP.cardBG())
    }

    /// v4.2 F13.2 两态占位行：有已完成圆桌 →「上一场圆桌已完成」（+最近 headline 摘要若有；
    /// DigReport 无 headline 字段——摘要在 minutes 端点，由 loadMinutesHeadline 拉取）；无 →「还没开过圆桌」
    private var previousRoundtableLine: String {
        guard app.latestDig != nil else { return L10n("No roundtable reviews yet") }
        if let h = minutesHeadline, !h.isEmpty {
            return L10n("The last roundtable has been completed · {0}", h)
        }
        return L10n("The last roundtable has been completed")
    }

    /// v4.2 F13.2：最近一场圆桌 headline 摘要（GET minutes；无已完成圆桌/无 headline 静默降级）
    private func loadMinutesHeadline() async {
        guard app.latestDig != nil else { return }
        let r: APIResult<RTMinutesBox> = await app.rtMinutes()
        if case .ok(let box) = r { minutesHeadline = box.headline }
    }

    private var industryCarousel: some View {
        Group {
            if let ind = app.industry, !ind.carousel.isEmpty {
                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Text(L10n("Industry trends")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                        Spacer()
                        Text(L10n("Update {0}", ind.updated_at ?? ""))
                            .font(PP.font(10)).foregroundColor(PP.textLow)
                    }
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 10) {
                            ForEach(Array(ind.carousel.enumerated()), id: \.element.id) { _, e in
                                industryCard(e)
                            }
                        }
                    }
                    Text(L10n("In-app summaries do not jump to external links · Each article has a source · Only recruitment/layoff updates"))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                }
                .modifier(PP.cardBG())
            }
        }
    }

    private func industryCard(_ e: IndustryBrief.Event) -> some View {
        let hiring = e.kind == "hiring"
        return VStack(alignment: .leading, spacing: 6) {
            HStack {
                PPBadge(text: hiring ? L10n("Enrollment expansion") : L10n("Shrink"), tint: hiring ? PP.green : PP.red)
                Text(e.number_label ?? "")
                    .font(PP.font(11, .bold)).foregroundColor(hiring ? PP.green : PP.red)
            }
            Text(e.company).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(e.summary ?? e.note ?? "")
                .font(PP.font(11)).foregroundColor(PP.textMid)
                .lineLimit(2)
            Text(e.direction ?? "").font(PP.font(10)).foregroundColor(PP.textLow)
            if let hint = e.action_hint, !hint.isEmpty {
                Label(hint, systemImage: "arrow.right.circle.fill")
                    .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                    .lineLimit(2)
            }
            if let src = e.source_name, !src.isEmpty {
                Text(L10n("Source: {0}", src)).font(PP.font(9)).foregroundColor(PP.textLow)
            }
        }
        .frame(width: 218, alignment: .leading)
        .padding(12)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
    }

    // MARK: ② 场景入口卡（配额信息在副文案；双大按钮取消——Tab 已直达）

    private var sceneEntries: some View {
        VStack(spacing: 12) {
            Button {
                // 铁律 5：切 Tab + 目标 Tab 栈内推入（面试舱由面试 Tab 自动推入）
                // v4.5（03 §0.1）：深链载荷升为 InterviewLaunchRequest（当前全空 = 默认开局面板）
                app.pendingInterviewLaunch = AppState.InterviewLaunchRequest()
                app.pendingTab = .interview
            } label: {
                sceneCard(icon: app.hasResume ? "person.wave.2.fill" : "lock.fill",
                          tint: PP.accentText,
                          title: L10n("Start a mock interview"),
                          sub: !app.hasResume
                            ? L10n("Enter your resume first and then unlock it")
                            : (app.tier == "free" ? L10n("Free {0} sessions left · Can be posted JD actual combat preview", app.freeInterviewsRemaining) : L10n("Practice / mock interview · AI interviewer")))
            }
            .buttonStyle(.plain)
            .opacity(app.hasResume ? 1 : 0.75)

            NavigationLink {
                ReviewFlowV71View()
            } label: {
                // v4.0 §6.1 联动：深挖入口卡加 L2 座位条迷你圆桌；免费次数口径动态化（free_digs_remaining 单源，v4.0 起月 1 次）
                VStack(alignment: .leading, spacing: 6) {
                    sceneCard(icon: "person.3.fill", tint: PP.yellow,
                              title: app.latestDig == nil ? L10n("Start your first roundtable review") : L10n("Another roundtable review"), // v4.0：圆桌语境；v4.2 F13.2 统一「场」口径
                              sub: app.latestDig == nil
                                ? L10n("5 reviewers · Live discussion of your resume")
                                : (app.tier == "free"
                                    ? L10n("There are {0} sessions left for free this month · Compared with {1} points from the previous round", app.freeDigsRemaining, app.latestDig.map { $0.resumeDisplay } ?? 0)
                                    : L10n("Compare to previous round {0} points · No limit to times", app.latestDig.map { $0.resumeDisplay } ?? 0)))
                    RTMiniSeatBar()
                        .padding(.leading, 16)
                }
            }
            .buttonStyle(.plain)
        }
    }

    private func sceneCard(icon: String, tint: Color, title: String, sub: String) -> some View {
        HStack(spacing: 12) {
            ZStack {
                RoundedRectangle(cornerRadius: 16).fill(tint.opacity(0.16)).frame(width: 52, height: 52)
                Image(systemName: icon).font(.system(size: 22)).foregroundColor(tint)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                Text(sub).font(PP.font(10)).foregroundColor(PP.textMid).lineLimit(1)
            }
            Spacer(minLength: 0)
        }
        .padding(14)
        .frame(maxWidth: .infinity)
        .background(tint.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).stroke(tint.opacity(0.35), lineWidth: 1.2))
    }

    // MARK: ③ 免费层（差距看板全员；曲线=Pro）

    private var freeContent: some View {
        Group {
            streakBanner
            gapBoard
            upgradeCard
        }
    }

    // MARK: ④ Pro 内容

    private var proContent: some View {
        Group {
            if let curve {
                positionChart(curve)
                gapStats(curve)
                if let r = reverifyResult { reverifyCard(r) }
                reverifyButton
            } else {
                ProgressView().tint(PP.accentText).padding(.top, 40)
            }
            gapBoard
        }
    }

    private var streakBanner: some View {
        HStack(spacing: 12) {
            Image(systemName: "flame.fill").font(.system(size: 24)).foregroundColor(PP.accentText)
            VStack(alignment: .leading, spacing: 2) {
                Text(L10n("Both lines are crawling · Every point has a source"))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Text(L10n("Position Curve · Gap Closed Loop · Confidence EMA"))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            }
            Spacer()
        }
        .modifier(PP.cardBG())
    }

    // MARK: 位置曲线

    private func positionChart(_ c: GrowthCurveBox) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(L10n("Position · Quarter Climb")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if let avg = c.avg_confidence {
                    Text(L10n("Average confidence {0}", Int(avg))).font(PP.font(12)).foregroundColor(PP.textMid)
                }
            }
            if c.position_history.count >= 2 {
                PositionSparkline(events: c.position_history)
                    .frame(height: 120)
            }
            ForEach(c.position_history.suffix(3).reversed()) { e in
                HStack(spacing: 10) {
                    Text(e.note)
                        .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                    Spacer()
                    Text(L10n("{0} Quantile", Int(e.percentile)))
                        .font(PP.font(12, .bold)).foregroundColor(PP.accentText)
                    Text(String(e.at.prefix(10)))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                }
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
        }
        .modifier(PP.cardBG())
    }

    private func gapStats(_ c: GrowthCurveBox) -> some View {
        HStack(spacing: 10) {
            statBlock(c.gaps.open, L10n("To be started"), PP.red)
            statBlock(c.gaps.doing, L10n("In progress"), PP.yellow)
            statBlock(c.gaps.closed, L10n("Closed loop"), PP.green)
        }
        .modifier(PP.cardBG())
    }

    private func statBlock(_ n: Int, _ label: String, _ tint: Color) -> some View {
        VStack(spacing: 4) {
            Text("\(n)").font(PP.font(24, .bold)).foregroundColor(tint)
            Text(label).font(PP.font(11)).foregroundColor(PP.textMid)
        }
        .frame(maxWidth: .infinity)
    }

    // MARK: 重验

    private var reverifyButton: some View {
        Button {
            Task { await reverify() }
        } label: {
            PPPrimaryButton(title: reverifyBusy ? L10n("Retesting…") : L10n("Comprehensive re-examination · Fire1 lightweight re-run"), loading: reverifyBusy)
        }
        .disabled(reverifyBusy)
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private func reverifyCard(_ r: ReverifyBox) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Label(r.note, systemImage: "checkmark.seal.fill")
                .font(PP.font(14, .bold)).foregroundColor(PP.green)
            HStack(spacing: 16) {
                // v3.14.1 FR-C2：复核卡接入统一读法（ReverifyBox.resumeDisplay/abilityDisplay）
                Text(L10n("Resume {0}", r.resumeDisplay)).font(PP.font(13)).foregroundColor(PP.textHi)
                Text(L10n("Ability {0}", r.abilityDisplay)).font(PP.font(13)).foregroundColor(PP.textHi)
                Spacer()
                Text(r.position.wording).font(PP.font(15, .bold)).foregroundColor(PP.accentText)
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 差距看板（全员）

    private var gapBoard: some View {
        Group {
            if let gaps {
                VStack(alignment: .leading, spacing: 10) {
                    Text(L10n("Gap Board · Heat")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    ForEach(gaps.gaps) { g in
                        HStack(spacing: 10) {
                            HeatDot(heat: g.heat)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(g.title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                                Text(g.desc).font(PP.font(11)).foregroundColor(PP.textMid).lineLimit(2)
                            }
                            Spacer()
                            VStack(alignment: .trailing, spacing: 3) {
                                Text("\(Int(g.confidence))").font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                                PPBadge(text: g.status == "closed" ? L10n("Closed loop") : g.status == "doing" ? L10n("In progress") : L10n("To be started"),
                                        tint: g.status == "closed" ? PP.green : g.status == "doing" ? PP.yellow : PP.textLow)
                            }
                        }
                        .padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                    }
                    // 差距看板联动：去练习场追差距（切面试 Tab；服务端出题天然含 gap 优先）
                    Button {
                        app.pendingTab = .interview
                    } label: {
                        Text(L10n("Go practice → (Interview Tab Practice Ground · Natural priority gap in asking questions)"))
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                }
                .modifier(PP.cardBG())
            }
        }
    }

    private var upgradeCard: some View {
        Button {
            showPaywall.wrappedValue = PaywallContext(reason: .growthAdvanced)
        } label: {
            VStack(spacing: 6) {
                Image(systemName: "chart.line.uptrend.xyaxis").font(.system(size: 22)).foregroundColor(PP.accentText)
                Text(L10n("Growth analysis (curve · heat · revalidation) is a premium version benefit"))
                    .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Text(L10n("$69/year ($39 for the first year) · $12.99/month ($6.99 for the first month)"))   // P-04：升级卡价格行换价（三处口径一致）
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            }
            .frame(maxWidth: .infinity)
            .padding(18)
            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 15)))
        }
        .buttonStyle(.plain)
    }

    // MARK: 数据

    private func load() async {
        let gapsReq: APIResult<GapBoard> = await app.api.request("GET", "/api/growth/gaps")
        if case .ok(let g) = gapsReq {
            gaps = g
        }
        if app.isPro {
            let curveReq: APIResult<GrowthCurveBox> = await app.api.request("GET", "/api/growth/curve")
            if case .ok(let c) = curveReq { curve = c }
        }
    }

    private func reverify() async {
        reverifyBusy = true
        defer { reverifyBusy = false }
        let r: APIResult<ReverifyBox> = await app.api.request("POST", "/api/growth/reverify")
        if case .ok(let v) = r {
            reverifyResult = v
            await load()
        }
    }

    private static func mmss(_ sec: Int) -> String {
        String(format: "%02d:%02d", sec / 60, sec % 60)
    }
}

// MARK: - 位置折线（SwiftCharts 免依赖实现）

struct PositionSparkline: View {
    let events: [GrowthCurveBox.PositionEvent]

    var body: some View {
        GeometryReader { geo in
            let w = geo.size.width
            let h = geo.size.height
            let values = events.map(\.percentile)
            let minV = min(values.min() ?? 0, 40)
            let maxV = max(values.max() ?? 100, 90)
            let span = max(maxV - minV, 1)

            ZStack {
                ForEach(0..<4) { i in
                    Path { p in
                        let y = h * CGFloat(i) / 3
                        p.move(to: CGPoint(x: 0, y: y))
                        p.addLine(to: CGPoint(x: w, y: y))
                    }
                    .stroke(PP.textLow.opacity(0.15), lineWidth: 0.5)
                }
                Path { p in
                    for (i, v) in values.enumerated() {
                        let x = w * CGFloat(i) / max(CGFloat(values.count - 1), 1)
                        let y = h - h * CGFloat((v - minV) / span)
                        if i == 0 { p.move(to: CGPoint(x: x, y: y)) } else { p.addLine(to: CGPoint(x: x, y: y)) }
                    }
                }
                .stroke(PP.accent, style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
                ForEach(Array(values.enumerated()), id: \.offset) { i, v in
                    Circle()
                        .fill(PP.accent)
                        .frame(width: 6, height: 6)
                        .position(
                            x: w * CGFloat(i) / max(CGFloat(values.count - 1), 1),
                            y: h - h * CGFloat((v - minV) / span)
                        )
                }
            }
        }
    }
}

// MARK: - v4.5 P-10：offer 申报 sheet（冲刺卡「有好消息？」——选方向 + 公司名可选 → 认证卡）

struct OfferReportSheet: View {
    var onReported: (() -> Void)? = nil
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var directions: [DirectionListItem] = []
    @State private var selectedID: String = ""
    @State private var company = ""
    @State private var busy = false
    @State private var errMsg: String?
    @State private var cert: OfferReportBox.CertCard?

    var body: some View {
        NavigationStack {
            Group {
                if let cert {
                    certCard(cert)
                } else {
                    form
                }
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(cert != nil ? L10n("Customs clearance certification") : L10n("Give good news"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
            }
            .task { await loadDirections() }
        }
            }

    private var form: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Label(L10n("Choose a direction and report good news"), systemImage: "party.popper.fill")
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                if directions.isEmpty {
                    Text(L10n("There is no direction yet—a roundtable review will be held first, and the direction given by the reviewer will appear here."))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                } else {
                    Picker(L10n("Direction"), selection: $selectedID) {
                        ForEach(directions) { d in
                            Text(d.title).tag(d.id)
                        }
                    }
                    .pickerStyle(.menu)
                    TextField(L10n("Company name (optional)"), text: $company)
                        .font(PP.font(14))
                        .padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                    if let errMsg {
                        Text(errMsg).font(PP.font(12)).foregroundColor(PP.red)
                    }
                    Button {
                        Task { await submit() }
                    } label: {
                        PPPrimaryButton(title: busy ? L10n("Declaring...") : L10n("Confirm declaration"), loading: busy)
                    }
                    .disabled(busy || selectedID.isEmpty)
                    .buttonStyle(.plain)
                    Text(L10n("After the declaration, the sprint is archived and the milestones are recorded on the timeline; the certification can be shared at any time."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                }
            }
            .padding(16)
        }
    }

    /// 认证卡（「通关认证：X 方向 offer 到手」+ 英文署名 + 分享）
    private func certCard(_ c: OfferReportBox.CertCard) -> some View {
        VStack(spacing: 14) {
            Image(systemName: "checkmark.seal.fill")
                .font(.system(size: 44)).foregroundColor(PP.green)
            Text(L10n("Customs clearance certification: {0} direction offer available", c.direction ?? L10n("Your")))
                .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
                .multilineTextAlignment(.center)
            if let comp = c.company, !comp.isEmpty {
                Text(comp).font(PP.font(13)).foregroundColor(PP.textMid)
            }
            Text("NoteToOffer — You speak ten seconds; we keep your career.")
                .font(PP.font(11)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
            ShareLink(item: certShareText(c)) {
                Label(L10n("Share this certification"), systemImage: "square.and.arrow.up.fill")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.onAccent)
                    .padding(.horizontal, 16).padding(.vertical, 10)
                    .background(PP.green.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
            Button(L10n("Accept")) { dismiss() }
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                .frame(minHeight: 44)
            if let at = c.reported_at, !at.isEmpty {
                Text(String(at.prefix(10))).font(PP.font(10)).foregroundColor(PP.textLow)
            }
        }
        .padding(20)
        .frame(maxWidth: 460)
        .frame(maxWidth: .infinity)
    }

    private func certShareText(_ c: OfferReportBox.CertCard) -> String {
        let head = L10n("Customs clearance certification: {0} direction offer available", c.direction ?? "")
        let comp = (c.company ?? "").isEmpty ? "" : " · \(c.company ?? "")"
        return "\(head)\(comp)\nNoteToOffer — You speak ten seconds; we keep your career."
    }

    /// GET /api/directions（方向 Picker 数据源；SSOT 聚合口）
    private func loadDirections() async {
        let r: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        if case .ok(let box) = r {
            directions = box.directions
            if selectedID.isEmpty { selectedID = box.directions.first?.id ?? "" }
        }
    }

    /// POST /api/me/offer {direction_id, company?} → data{ok, cert_card}
    private func submit() async {
        busy = true
        defer { busy = false }
        var body: [String: Any] = ["direction_id": selectedID]
        let comp = company.trimmingCharacters(in: .whitespaces)
        if !comp.isEmpty { body["company"] = comp }
        let r: APIResult<OfferReportBox> = await app.api.request("POST", "/api/me/offer", body: body)
        switch r {
        case .ok(let box):
            cert = box.cert_card
            onReported?()
        case .fail(let e):
            errMsg = e.message.isEmpty ? L10n("Declaration failed - try again") : e.message
        }
    }
}
