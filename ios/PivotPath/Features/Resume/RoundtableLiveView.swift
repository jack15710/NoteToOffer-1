// RoundtableLiveView.swift — v4.0 第二幕 · 上桌与直播评议（§6.2；整页替换 DigAnimationView）
//
// 跨页契约继承（§4.3——DigAnimationView 删除，契约迁移清单逐条核对）：
//   ①resumeDig 参数续看语义（进行中单直达续看不重开挖不重粘贴）；
//   ②finishReported 三连：进度完成 → app.digState = box 回写 → loadLatestDig → 跳报告页
//    （直播页「查看会议纪要」按钮 verdict 后 finished=true 时走同款三连）；
//   ③retryStart 空载荷真重启（POST start 空载荷——服务端 restartLatestFailed 复用 inputs）；
//   ⑤四件套读法（本页无分数展示——R8 红线不涉）；
//   ⑥入口收敛（PasteResumeView 仍是唯一宿主）。
//
// 数据流（§5.3/§6.2）：1s 轮询 + 游标（AppStorage rt_cursor_{digId}）；
//   task: while !finished && elapsed < 480s { GET roundtable?cursor=lastSeq; apply(event) }
//   兜底（480s 或 finished 但无 verdict）：loadLatestDig → goReport（沿用超时兜底语义）。
//   切后台回前台/杀 app 重进 → 读持久 cursor 拉增量 catch-up（每条 300ms 快放，不重播已看段）；
//   直播已结束后重进 → 宣判定格卡（不重播）。
import SwiftUI

struct RoundtableLiveView: View {
    let mode: String
    var resumeDig: Bool = false   // §4.3-1：进行中单直达续看（不 POST start，直接轮询）

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) var showPaywall
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    // 页面状态机：live（轮询中）→ verdictShown（宣判卡，停留用户可控）→ minutes（纪要）
    // failed（失败卡——沿用失败卡结构 + 术语表文案）
    private enum Flow { case live, verdict, failed, minutesReady }

    @State private var flow: Flow = .live
    @State private var events: [RTEvent] = []          // 本会话已接收事件（增量 append）
    @State private var seats: [RTSeat] = []
    @State private var cursor = 0
    @State private var finished = false
    @State private var closed = false
    @State private var headline: String?
    @State private var closing: String?
    @State private var failedError: String?
    @State private var retryBusy = false
    // 按钮触发的轮询任务句柄（goMinutes 60s / retryStart→run 480s）——离场 cancel，
    // 否则非结构化 Task 在页面销毁后继续空转请求（try? sleep 会吞掉取消信号，需显式检查）
    @State private var buttonPollTask: Task<Void, Never>?
    @State private var showRoleIntro = false
    @State private var introRoles: [RTRoleIntroBox.RTRoleCard] = []
    @State private var goReport = false
    @State private var connectLost = false             // 网络错误 → 顶部细横幅「评议中断，正在重连」
    @State private var lostSince: Date?               // 断连起点（120s 后横幅升级提示——不判死）
    @State private var reconnectHint = false          // v5.0：断连较久的升级提示态（回首页稍后再来；评审服务端继续）
    @State private var minutesBusy = false             // 宣判卡按钮「评议仍在进行…」态（§5.4 finished 竞态）
    @State private var seatLights: [String: String] = [:] // role → seat state（本地渲染状态机）
    @State private var elapsedSec = 0
    @State private var pollRound = 0
    // v4.2 F9/D11：直播灰度开关（minutes/live 响应都带 rt_live_enabled；false → 静态简版 + 埋点 cohort control）
    @State private var liveEnabled = true
    // v4.2 F10：catch-up 快放（seq 落后 cursor_max ≥3 条 → 每条 300ms 渐显、30s 内追平）
    @State private var catchup = false
    @State private var catchupVisibleSeq = 0           // 快放已播到的事件 seq（只播未看段——不重播已看）
    @State private var catchupPacer: Task<Void, Never>?
    // v4.2 F9：rt_live_start 首包后发（cohort 按真实开关取 live/control）
    @State private var startTracked = false
    // v5.0.1 安全网：直播端点连续失败（如旧包 query 被编码成 %3F → 404）时，
    // state 轮询一旦 reported 就直接进报告页，避免「AI 关键词」处永久冻结。
    @State private var liveFailStreak = 0

    // 游标持久化（§5.3：AppStorage rt_cursor_{digId}，每次 apply 后写回）
    private var cursorKey: String { "rt_cursor_\(digID)" }

    private var digID: String { app.digState?.dig_id ?? lastDigIDValue }
    @State private var lastDigIDValue: String = ""
    private var persistedCursorValue: Int {
        get { UserDefaults.standard.integer(forKey: cursorKey) }
        nonmutating set { UserDefaults.standard.set(newValue, forKey: cursorKey) }
    }

    var body: some View {
        VStack(spacing: 0) {
            if flow == .failed {
                failureCard
            } else if flow == .verdict {
                verdictCard
            } else {
                liveScene
            }
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationBarBackButtonHidden(flow == .live)
        .navigationDestination(isPresented: $goReport) {
            DirectionReportView(dig: app.latestDig)   // §4.3-2：finishReported 三连的第三跳
        }
        .sheet(isPresented: $showRoleIntro) {
            RTRoleIntroSheet(roles: introRoles)
                .environmentObject(app)
        }
        .task { await run() }
        .onDisappear {
            if !startTracked { // 首包从未到达（全程断网）——补发 start 保持 start/leave 成对
                startTracked = true
                app.analyticsTrack("rt_live_start", digID: digID, payload: ["cohort": cohort])
            }
            app.analyticsTrack("rt_live_leave", digID: digID, payload: ["last_seq": cursor, "cohort": cohort])
            app.analyticsFlush()
            catchupPacer?.cancel()
            buttonPollTask?.cancel()
        }
        .onChange(of: scenePhase) { phase in
            // 切后台回前台 → 带持久 cursor 拉增量（只补未看事件）——§6.2 catch-up
            if phase == .active && flow == .live { pollRound += 1 }
        }
    }

    // MARK: - 直播主场景（圆桌全景 45% + 发言区 25% + 纪要堆 15% + 底部状态行）

    private var liveScene: some View {
        VStack(spacing: 10) {
            if catchup { catchupBanner } // v4.2 F10：进度顶栏（快放期常驻）
            if connectLost {
                reconnectBanner
            }
            RTAILiveBadge()
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 16)
            Spacer(minLength: 4)
            tableScene
            Spacer(minLength: 4)
            speechArea
            // v4.2 F9：灰度降级态无纪要堆（整句 300ms 渐显、无打字机）
            if !chipsEvents.isEmpty, liveEnabled {
                RTMinutesStack(chips: chipsEvents)
                    .padding(.horizontal, 16)
            }
            bottomStatus
            // r45f：直播页禁后退是设计（评审即直播），但要把“评审仍在服务端继续”说清楚。
            if flow == .live {
                Text(L10n("You can leave it running — the review continues on the server."))
                    .font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 24)
            }
            // §6.2-5 dismiss：仅保留「先去逛逛」文案行为，无跳过按钮（直播即评审）
            if flow == .live {
                Button(L10n("Go shopping first · You can view it on today’s page after completion")) { dismiss() }
                    .font(PP.font(12)).foregroundColor(PP.textLow)
                    .padding(.bottom, 18)
            }
        }
    }

    /// v4.2 F10：catch-up 进度顶栏（「评议已进行到 n/5」，n=已发言角色数；快放期常驻）
    private var catchupBanner: some View {
        Text(L10n("The review has reached {0}/5", spokenCount))
            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
            .frame(maxWidth: .infinity)
            .padding(.vertical, 6)
            .background(PP.accent.opacity(0.12))
    }

    /// 已发言角色数（speaking 或 verdict_done——正在说/说完都算已发言）
    private var spokenCount: Int {
        RTRole.order.filter { ["speaking", "verdict_done"].contains(seatState($0)) }.count
    }

    /// v4.2 F9：埋点 cohort（live / control——灰度降级态带 control）
    private var cohort: String { liveEnabled ? "live" : "control" }

    /// 圆桌全景（L1）：桌面中央简历文档卡 + 五座位 + 第六席
    private var tableScene: some View {
        GeometryReader { geo in
            let w = geo.size.width
            let h = geo.size.height
            let cx = w / 2
            let cy = h * 0.5
            ZStack {
                Ellipse()
                    .fill(PP.bgCardHi)
                    .frame(width: w * 0.82, height: h * 0.5) // v5.0 加宽降高
                    .position(x: cx, y: cy)
                Ellipse()
                    .stroke(PP.textLow.opacity(0.22), lineWidth: 1)
                    .frame(width: w * 0.82, height: h * 0.5) // v5.0 加宽降高
                    .position(x: cx, y: cy)
                // 简历文档卡（上桌动画落位；Reduce Motion → 渐显）
                RoundedRectangle(cornerRadius: 4)
                    .fill(PP.bg)
                    .frame(width: 40, height: 52)
                    .overlay(
                        VStack(spacing: 3.5) {
                            ForEach(0..<5, id: \.self) { _ in
                                Rectangle().fill(PP.textLow.opacity(0.5)).frame(height: 2).padding(.horizontal, 6)
                            }
                        }
                    )
                    .shadow(color: PP.accent.opacity(0.25), radius: 8, y: 3)
                    .position(x: cx, y: cy)
                ForEach(Array(RTRole.order.enumerated()), id: \.element) { i, role in
                    let angle = Double(i) / 5.0 * 2 * .pi - .pi / 2
                    let rx = w * 0.82 / 2 + 22 // v5.0 加宽
                    let ry = h * 0.4 / 2 + 20
                    RTSeatView(role: role, state: seatState(role), locked: RTRole.isPaid(role)) {
                        Task { await openRoleIntro(role) }
                    }
                    .position(x: cx + rx * CGFloat(cos(angle)) * 0.9,
                              y: cy + ry * CGFloat(sin(angle)) * 0.9)
                }
                // 第六席「你」
                VStack(spacing: 2) {
                    ZStack {
                        RoundedRectangle(cornerRadius: 7)
                            .strokeBorder(PP.textLow.opacity(0.9), lineWidth: 1.5)
                            .frame(width: 38, height: 38)
                            .background(RoundedRectangle(cornerRadius: 7).fill(PP.bgCard).opacity(0.6))
                        Text(L10n("You"))
                            .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                    }
                }
                .position(x: cx, y: h * 0.5 + h * 0.4)
            }
        }
        .frame(height: UIScreen.main.bounds.height * 0.24) // v5.0 P50-03：加宽降高（≤ 旧版 60%——评审报告 A2 观感契约）
        .padding(.horizontal, 12)
    }

    /// 发言区（当前发言角色的发言条；reveal/truncated → 打字机；count → 计数条）
    private var speechArea: some View {
        VStack(spacing: 6) {
            if let cur = currentSpeech {
                RTSpeechBar(role: cur.role ?? "",
                            type: speechType(cur),
                            content: cur.content ?? "",
                            truncated: cur.isTruncated,
                            staticReveal: catchup || !liveEnabled) {
                    // truncated/count 条锁标 tap → 付费墙（payload：角色 + teaser）
                    // v4.2 F3：rt_truncated_tap_paywall {role}
                    app.analyticsTrack("rt_truncated_tap_paywall", digID: digID, role: cur.role,
                                       payload: ["role": cur.role ?? ""])
                    showPaywall.wrappedValue = PaywallContext(
                        reason: .roundtableRole,
                        payload: PaywallPayload(role: cur.role,
                                                opinionCount: nil,
                                                teaser: cur.content,
                                                dimensions: RTRole.dimensions[cur.role ?? ""],
                                                entry: "truncated_tap"))
                }
                .padding(.horizontal, 16)
            } else if let hb = heartbeatText {
                // 防冻心跳（S30 生成期）：「评议仍在进行——{role} 正在形成意见」+ 流式字数（用户走查诉求：
                // 等待页要看得见数据在流——chars_out 来自服务端 SSE 逐块累计，真实非编造）
                HStack(spacing: 8) {
                    RTRoleAvatar(role: hb.role ?? "", size: 30)
                    Text(hb.content ?? "")
                        .font(PP.font(13))
                        .foregroundColor(PP.textMid)
                    if let chars = app.digState?.chars_out, chars > 0 {
                        Text(L10n("{0} words written", chars))
                            .font(PP.font(12, .bold)).foregroundColor(PP.accentText)
                            .monospacedDigit()
                    }
                }
                .padding(12)
                .background(RoundedRectangle(cornerRadius: 14).fill(PP.bgCard))
            } else if let st = app.digState, st.state == "digging" || st.state == "fire1_done" {
                // v5.0 hotfix（2026-11-08 用户走查）：fire1 等待窗（真模型解析+评分，分钟级）此前是
                // 静态「五位评审正在入座…」一动不动——换成实时进度：流式字数（S11/S12 SSE 计数）+ 阶段名
                VStack(spacing: 6) {
                    if let chars = st.chars_out, chars > 0 {
                        Text(L10n("The reviewer has written {0} words", chars))
                            .font(PP.font(15, .bold)).foregroundColor(PP.accentText)
                            .monospacedDigit()
                    } else {
                        Text(L10n("The panel is studying your resume..."))
                            .font(PP.font(14)).foregroundColor(PP.textMid)
                    }
                    if let label = st.stage_label, label.isEmpty == false {
                        Text(label).font(PP.font(12)).foregroundColor(PP.textLow)
                    }
                }
                .padding(.vertical, 24)
            } else {
                Text(L10n("The five reviewers are taking their seats..."))
                    .font(PP.font(13)).foregroundColor(PP.textLow)
                    .padding(.vertical, 24)
            }
        }
        .frame(maxHeight: .infinity, alignment: .top)
    }

    /// 底部状态行：座位点亮计数（2/5 已表态，禁止百分比与进度条）+ 已用时
    private var bottomStatus: some View {
        HStack {
            Text(L10n("{0}/5 expressed their opinion", verdictDoneCount))
                .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
            Spacer()
            Text(String(format: "%02d:%02d", elapsedSec / 60, elapsedSec % 60))
                .font(PP.font(12)).foregroundColor(PP.textLow)
        }
        .padding(.horizontal, 20)
        .padding(.bottom, 6)
    }

    // MARK: - 宣判卡（峰值时刻，停留用户可控——不自动切页 §5.4）

    private var verdictCard: some View {
        VStack(spacing: 18) {
            Spacer(minLength: 30)
            // 五座位色点汇流（QA-4 P2 修复：汇流可见 + 渐显动画；reduce motion 直接全显）
            HStack(spacing: 10) {
                ForEach(RTRole.order, id: \.self) { role in
                    Circle()
                        .fill(PP.rtRoleColor(role))
                        .frame(width: 10, height: 10)
                }
            }
            .opacity(dotsShown ? 1 : (reduceMotion ? 1 : 0.01))
            .scaleEffect(dotsShown ? 1.0 : 0.6)
            .animation(.easeInOut(duration: 0.4), value: dotsShown)
            .task {
                if !reduceMotion {
                    try? await Task.sleep(nanoseconds: 300_000_000)
                    withAnimation { dotsShown = true }
                }
            }
            Text(L10n("Review completed"))
                .font(PP.font(12, .bold))
                .foregroundColor(PP.green)
                .padding(.horizontal, 10).padding(.vertical, 4)
                .background(Capsule().fill(PP.green.opacity(0.14)))
            Text(headline ?? L10n("This roundtable review has been completed"))
                .font(PP.font(18, .bold))
                .foregroundColor(PP.textHi)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 24)
            if let c = closing, !c.isEmpty {
                Text(c)
                    .font(PP.font(15))
                    .foregroundColor(PP.textMid)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 28)
            }
            Spacer(minLength: 20)
            // §4.3-2：finished=true → finishReported 三连；false → 按钮暂显「评议仍在进行…」+1s 轮询（上限 60s）
            Button {
                buttonPollTask = Task { await goMinutes() }
            } label: {
                PPPrimaryButton(title: minutesBusy ? L10n("Comments are still in progress…") : L10n("View meeting minutes"), loading: minutesBusy)
            }
            .buttonStyle(.plain)
            .disabled(minutesBusy)
            .padding(.horizontal, 24)
            // 上限 60s 超时兜底：按钮变「稍后在成长页查看」
            if minutesTimeout {
                Button(L10n("Check out later on the growth page")) { dismiss() }
                    .font(PP.font(13)).foregroundColor(PP.textLow)
                    .padding(.bottom, 24)
            } else {
                Color.clear.frame(height: 24)
            }
        }
    }
    @State private var minutesTimeout = false
    @State private var dotsShown = false   // QA-4 P2：五座位色点汇流（verdict 卡开场动画）

    // MARK: - 失败卡（v4.2 F7 失败态可达：S30/dig state=failed / 重连 120s 超时——隐喻内文案逐字）

    private var failureCard: some View {
        VStack(spacing: 14) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 40))
                .foregroundColor(PP.red)
            Text(L10n("This review could not be completed"))
                .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
            Text(failedError ?? L10n("Please try again later"))
                .font(PP.font(14)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .lineLimit(3)
            Text(L10n("Your resume and JD have been reserved"))
                .font(PP.font(12)).foregroundColor(PP.textLow)
            Button {
                buttonPollTask = Task { await retryStart() }
            } label: {
                PPPrimaryButton(title: L10n("Try again later"), loading: retryBusy)
            }
            .buttonStyle(.plain)
            .disabled(retryBusy)
            Button(L10n("Return to homepage")) { dismiss() }
                .font(PP.font(14, .semibold)).foregroundColor(PP.textMid)
                .padding(.top, 2)
        }
        .modifier(PP.cardBG())
        .padding(.horizontal, 24)
    }

    private var reconnectBanner: some View {
        VStack(spacing: 0) {
            Text(reconnectHint ? L10n("The review was interrupted and is being reconnected - the review is still continuing on the server and will not be lost.") : L10n("Commentary interrupted, reconnecting"))
                .font(PP.font(11))
                .foregroundColor(PP.yellow)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 5)
                .background(PP.yellow.opacity(0.1))
            if reconnectHint {
                Button {
                    dismiss()
                } label: {
                    Text(L10n("Go back to the home page and come back later (the review will continue and the report will be retained after it is released)"))
                        .font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 5)
                        .background(PP.yellow.opacity(0.06))
                }
            }
        }
    }

    // MARK: - 数据流（1s 轮询 + 游标；480s 兜底；v4.2 F7：failed 状态可达 + 重连 120s 上限）

    private func run() async {
        // 续看语义：读持久 cursor 增量 catch-up（不重播已看段）；cursor 丢失才从 0 全量
        cursor = persistedCursorValue
        if let st = app.digState, let id = st.dig_id { lastDigIDValue = id }
        // v4.2 F7：续看进页时深挖单已 failed → 直接进失败卡
        if resumeDig, await refreshDigState() { return }
        var rounds = 0
        // v5.0 口径（2026-11-08 产品裁决）：流式只要有数据在发（含 Seq:0 心跳）就一直等待——
        // 取消 480s 总上限与「断连 120s 自动判死」；失败卡唯一入口=服务端 state=failed（refreshDigState）。
        // 真断连仅常驻横幅提示（120s 后升级），评审在服务端继续跑，回首页经续用卡可接上。
        while flow == .live {
            guard !Task.isCancelled else { return }
            let r: APIResult<RTLiveBox> = await app.rtLive(cursor: cursor)
            switch r {
            case .ok(let box):
                connectLost = false
                lostSince = nil
                reconnectHint = false
                liveFailStreak = 0
                if let le = box.rt_live_enabled { liveEnabled = le } // v4.2 F9：灰度开关回填
                if !startTracked {
                    // v4.2 F9：首包后发（cohort 按真实开关取 live/control）
                    startTracked = true
                    app.analyticsTrack("rt_live_start", digID: digID, payload: ["cohort": cohort])
                }
                apply(box)
                if box.finished, box.events.contains(where: { $0.isVerdict }) {
                    catchupPacer?.cancel()
                    flow = .verdict
                    app.analyticsTrack("rt_verdict_shown", digID: digID, payload: ["dwell_ms": rounds * 1000])
                    app.analyticsFlush()
                    // §4.3-2：终态 box 回写全局 digState（拉一次 state 拿完整终态）
                    await refreshDigState()
                    return
                }
                if box.finished {
                    // finished 且无 verdict（强制收束路径）：兜底进纪要
                    catchupPacer?.cancel()
                    await finishReportedFallback()
                    return
                }
                if box.closed == true, flow == .live {
                    // 强制收束（诚实优先）——顶部摘要条语义由文案承担，继续轮询至 finished
                }
            case .fail(let e):
                // v5.0 hotfix（2026-11-08 实机走查）：409 ROUNDTABLE_NOT_READY=fire1 未完成的服务端契约
                // （§5.9 客户端显示等待态）——不是断连；挂「评议中断」横幅纯属误导。
                if e.code == "ROUNDTABLE_NOT_READY" {
                    connectLost = false
                    lostSince = nil
                    reconnectHint = false
                } else {
                    liveFailStreak += 1
                    connectLost = true // 自动重试（轮询循环天然重试）；绝不弹系统 alert
                    if lostSince == nil { lostSince = Date() }
                    // v5.0：断连满 120s 只升级横幅提示（不判死——评审在服务端继续，回首页可接上）
                    if let ls = lostSince, Date().timeIntervalSince(ls) >= 120 {
                        reconnectHint = true
                    }
                }
            }
            // v5.0：state 轮询 8s→2s（chars_out 流式字数/阶段推进的刷新节奏——等待页活起来）
            if rounds % 2 == 0, await refreshDigState() { return } // v4.2 F7：S30/dig state=failed → 失败卡
            try? await Task.sleep(nanoseconds: 1_000_000_000)
            rounds += 1
            if rounds % 1 == 0 { elapsedSec = rounds }
        }
        if flow == .live { // 保险分支（终态均经 return 离场）：按旧兜底语义拉一次最新单
            await finishReportedFallback()
        }
    }

    /// 事件应用（apply 后写回持久 cursor——§5.3；v4.2 F10：backlog ≥3 → catch-up 快放）
    private func apply(_ box: RTLiveBox) {
        let cursorBefore = cursor
        for ev in box.events {
            // v4.4.1 D0-1（Bug1）：Seq:0 防冻心跳透传——S30 生成期服务端每 3s 一条
            // 「评议仍在进行——X 正在形成意见」（assemble.go 心跳合成），旧 guard 将其丢弃，
            // 页面卡死在「五位评审正在入座…」。心跳不推进 cursor（持久化零污染）、不发
            // rt_seat_speaking 埋点（防生成期埋点刷屏）；座位轮转由 box.seats 承担（服务端已轮转）。
            // 注意：全部心跳共享 RTEvent.id=0（Models.swift id=seq），本视图仅经
            // heartbeatText/chipsEvents/currentSpeech 过滤消费——禁止任何直接 ForEach(events)。
            if ev.seq == 0 {
                events.append(ev)
                continue
            }
            guard ev.seq > cursor else { continue }
            cursor = ev.seq
            events.append(ev)
            switch ev.kind {
            case "seat":
                if let role = ev.role, let st = ev.state {
                    seatLights[role] = st
                    if st == "speaking" {
                        app.analyticsTrack("rt_seat_speaking", digID: digID, role: role)
                    }
                }
            case "reveal":
                app.analyticsTrack("rt_opinion_reveal", digID: digID, role: ev.role,
                                   payload: ["opinion_id": ev.opinion_id ?? "", "impact": ev.impact ?? ""])
            case "truncated":
                app.analyticsTrack("rt_opinion_truncated", digID: digID, role: ev.role,
                                   payload: ["opinion_id": ev.opinion_id ?? ""])
            default:
                break
            }
        }
        // v4.2 F10：seq 落后 cursor_max ≥3 条 → 快放模式（每条 300ms 渐显、30s 内追平；触发埋 rt_catchup）
        let backlog = box.cursor_max - cursorBefore
        if backlog >= 3, !catchup, flow == .live {
            catchup = true
            catchupVisibleSeq = cursorBefore
            app.analyticsTrack("rt_catchup", digID: digID, payload: ["backlog_count": backlog])
            runCatchupPacer()
        }
        seats = box.seats
        finished = box.finished
        closed = box.closed ?? false
        if box.headline != nil { headline = box.headline }
        if let v = box.events.last(where: { $0.isVerdict }) {
            headline = v.headline ?? headline
            closing = v.closing_statement
        }
        // 游标持久化（每次 apply 后写回）
        persistedCursorValue = cursor
    }

    /// v4.2 F10：catch-up 步进器（每条 300ms 渐显——devdoc §5.3 原规格，不自创倍速参数；
    /// 30s 内追平（backlog ≤100 条时）；追平后恢复直播节奏/打字机）
    private func runCatchupPacer() {
        catchupPacer?.cancel()
        catchupPacer = Task { @MainActor in
            while catchup, !Task.isCancelled {
                guard let next = events.first(where: { $0.seq > catchupVisibleSeq }) else {
                    catchup = false // 已追平：退出快放
                    return
                }
                catchupVisibleSeq = next.seq
                try? await Task.sleep(nanoseconds: 300_000_000)
            }
        }
    }

    /// 当前发言（快放期只取已播到的事件；最后一条 reveal/truncated/count/心跳）
    private var currentSpeech: RTEvent? {
        visibleEvents.last(where: { $0.isReveal || $0.isTruncated || $0.isCount })
    }

    /// 快放可见集（catchup 期 = seq ≤ catchupVisibleSeq；直播期 = 全量）
    private var visibleEvents: [RTEvent] {
        if catchup { return events.filter { $0.seq <= catchupVisibleSeq } }
        return events
    }

    private var heartbeatText: RTEvent? {
        events.last(where: { $0.isSeat && $0.state == "speaking" && $0.content != nil })
    }

    private var chipsEvents: [RTEvent] {
        visibleEvents.filter { $0.isReveal || $0.isTruncated }
    }

    private func speechType(_ ev: RTEvent) -> String {
        if ev.isCount { return "count" }
        // truncated 事件不带 type——由 opinion 类型推断不可得，用中性色条（锁标自表达）
        if ev.isTruncated { return "neutral" }
        return "neutral" // reveal 事件仅含 content；优劣势色条由纪要层类型承载（直播层中性主色）
    }

    private func seatState(_ role: String) -> String {
        seatLights[role] ?? seats.first(where: { $0.role == role })?.state ?? "empty"
    }

    private var verdictDoneCount: Int {
        RTRole.order.filter { seatState($0) == "verdict_done" }.count
    }

    private func openRoleIntro(_ role: String) async {
        let r: APIResult<RTRoleIntroBox> = await app.rtRoleIntro()
        if case .ok(let box) = r {
            introRoles = box.roles
        }
        showRoleIntro = true
    }

    /// §4.3-2：finishReported 三连（digState 回写 → loadLatestDig → push 报告页）
    private func goMinutes() async {
        if finished {
            await app.loadLatestDig()
            app.analyticsTrack("rt_minutes_open", digID: digID)
            goReport = true
            return
        }
        // §5.4 竞态：verdict 后 finished 仍 false → 按钮暂显「评议仍在进行…」+ 1s 轮询（上限 60s；
        // v4.2 术语红线：等待态文案族——「生成中」禁用）
        minutesBusy = true
        for _ in 0..<60 {
            let r: APIResult<RTLiveBox> = await app.rtLive(cursor: cursor)
            if case .ok(let box) = r {
                apply(box)
                if box.finished {
                    minutesBusy = false
                    await app.loadLatestDig()
                    app.analyticsTrack("rt_minutes_open", digID: digID)
                    goReport = true
                    return
                }
            }
            try? await Task.sleep(nanoseconds: 1_000_000_000)
            if Task.isCancelled { minutesBusy = false; return } // 离场即停（try? 吞取消信号——显式检查）
        }
        minutesBusy = false
        minutesTimeout = true
    }

    private func finishReportedFallback() async {
        if await refreshDigState() { return } // v4.2 F7：480s 兜底前先查 failed——失败单不推报告页
        await app.loadLatestDig()
        goReport = true
    }

    /// §4.3-2 终态回写 + v4.2 F7 失败态可达：state=failed → flow=.failed（错误摘要进卡）。
    /// 返回 true = 已进失败卡（调用方停止轮询）；failed 也回写 digState（单一状态源）。
    /// @discardableResult：verdict 终态路径只回写不消费返回值。
    @discardableResult
    private func refreshDigState() async -> Bool {
        let r: APIResult<DigStateBox> = await app.api.request("GET", "/api/deepdig/state")
        if case .ok(let box) = r {
            app.digState = box
            if box.isFailed, flow == .live {
                catchupPacer?.cancel()
                flow = .failed
                failedError = box.error
                return true
            }
            // v5.0.1：直播端点连续失败但 state 已 reported → 不再死等直播，直接进报告页
            if box.isReported, flow == .live, liveFailStreak >= 5 {
                catchupPacer?.cancel()
                await finishReportedFallback()
                return true
            }
        }
        return false
    }

    /// §4.3-3：retryStart 空载荷真重启（服务端 restartLatestFailed 复用 inputs，不重复扣额）
    private func retryStart() async {
        retryBusy = true
        defer { retryBusy = false }
        let r: APIResult<DigStartBox> = await app.api.request("POST", "/api/deepdig/start",
                                                              body: ["mode": mode, "resume_text": ""])
        switch r {
        case .ok:
            failedError = nil
            connectLost = false
            lostSince = nil
            reconnectHint = false
            events = []
            cursor = 0
            persistedCursorValue = 0
            catchup = false // v4.2 F10：重启单重置快放态
            catchupVisibleSeq = 0
            flow = .live
            await run()
        case .fail(let e):
            failedError = e.message.isEmpty ? L10n("Restart failed, please try again later") : e.message
        }
    }
}
