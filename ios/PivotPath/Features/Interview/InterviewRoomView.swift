// InterviewRoomView.swift — 面试间（v3.5 冷启动零按钮协议版 · v3.9 语音轨道热切换）。
//
// 语音场（coldstart 对话流移植；需求 2/4）：
//   答题期间无任何启停按钮——判停交给端侧状态机（两轮静音 + 收尾语 + 语音指令
//   + 硬顶 + 复活窗 + 抢话）。UI 只做三件事：显示、字幕（信任基石）、
//   一个极低视觉权重的「停止」备用钮（用户明示要求保留）。
// 文本场（noMic 模式）：打字者自己掌握节奏——编辑器 + 提交，不武装语音工具。
//
// v3.9 语音轨道（运营后台工作流 iv_tts / iv_asr 节点投影，热切换产品形态）：
//   · 出题语音 track=client → App 本地合成（QuestionVoice，零云成本）；server → 服务端三件套播放。
//   · 作答转写 track=server → App 录音上传 /answer-audio（云端转写权威，端侧文本作降级兜底）；
//     client → 端侧 SFSpeech 识别提交（现状轨道）。冲刺场默认云端声学实测（产品卖点）。
import SwiftUI

private enum PreflightState: Equatable { case checking, ready, busy }
private struct HealthAck: Decodable { let ok: Bool?; let status: String? }

struct InterviewRoomView: View {
    let session: IVSession
    let first: IVQuestion

    @EnvironmentObject var app: AppState

    @State private var current: IVQuestion
    @State private var progress: IVAnswerBox.IVProgress?
    @State private var busy = false
    @State private var finished = false
    @State private var error: APIError?
    @State private var reviveNotice = false

    // 语音场状态机（懒建：文本场不装配麦克风）
    @State private var vad = VADKit()
    @State private var fillerVoice = FillerVoice()
    @State private var speech = SpeechRecognizer()
    @State private var qVoice = QuestionVoice()   // v3.9：端侧出题语音（iv_tts=client 轨）
    @State private var recorder = AnswerRecorder() // v3.9：云轨作答录音（iv_asr=server 轨）
    @State private var flow: FlowEngine?
    @State private var flowMode = false
    // v7.1 r25（IV-P0-01）：麦克风/语音识别拒绝或不可用 → 真正切文字模式（textBody）。
    // 只标记状态、不伪装成语音态：保留跳过/提前结束，同时 TextEditor + 提交回答可答完整场。
    @State private var textFallback = false
    @State private var fallbackReason = ""
    // 离场标志（L-3 竞态）：setup 在权限弹窗/端侧模型装弹等挂起点期间用户退出页面时，
    // teardown 先跑（此时 flow 尚未装配、kill 够不着麦克风）——setup 各阶段检查此标志，
    // 离场后不再开麦/播音；startMic 之后才发现离场则补拆
    @State private var departed = false
    @State private var partialText = ""
    @State private var fillerCaption = ""
    @State private var phaseLabel = ""
    @State private var micLevel: Double = 0
    @State private var avatarFrame = "kf01"
    @State private var fillerTalking = false
    // v3.9.5：端侧 ASR 路由状态（onReceive 订阅 SpeechRecognizer 的 @Published）
    @State private var asrUnavailable = false
    @State private var asrEngineLabel = ""
    @State private var awaitTyping = false // 识别不可用且零转写：转打字补答（不误报"未作答"）

    // v3.9.15：端侧实时转写上传节流状态（fire-and-forget，失败不打扰判停主链路）
    @State private var lastPartialUploadAt = Date.distantPast
    @State private var lastPartialUploaded = ""

    // v3：asking 心跳 + 客户端沉默流程
    @State private var heartbeatTask: Task<Void, Never>?
    @State private var idleWatchTask: Task<Void, Never>?
    @State private var idlePromptVisible = false
    @State private var idlePromptSeconds = 20
    @State private var idleAbandonSeconds = 20
    /// r97：语音房间已关闭「沉默弃场」看门狗；心跳回包不得再把阈值写回来（真因）。
    @State private var idleWatchdogDisabled = false
    @State private var serverTimeoutSeconds = 0
    @State private var lastUserActivityAt = Date()
    @State private var lastHeartbeatAt = Date.distantPast
    // r76：快面 180 秒倒计时 / TTS 后 ASR 守卫
    @State private var quickRemaining = 180
    @State private var quickTimer: Timer?
    @State private var asrUnmuteTask: Task<Void, Never>?
    @State private var asrUnmuteWork: DispatchWorkItem?
    // r84 preflight / waiting confirm / answering / submit failure
    @State private var preflightState: PreflightState = .checking
    @State private var preflightError = ""
    @State private var setupStarted = false
    @State private var waitConfirmVisible = false
    @State private var waitConfirmPaused = false
    @State private var waitConfirmSeconds = 10
    @State private var waitCanContinue = true
    @State private var waitNudgeShown = false
    @State private var isAnswering = false
    @State private var answerDone = false
    @State private var submitErrorText: String?
    @State private var lastSubmitText = ""
    @State private var submitFailureCount = 0
    @State private var currentPhase: FlowEngine.Phase = .waiting
    @State private var qaClockSeconds: Double = 0

    // 文本场
    @State private var answer = ""
    @StateObject private var ttsPlayer = TTSTriplePlayer()

    struct IVEvalFlash: Identifiable {
        let id = UUID()
        let title: String
        let detail: String
    }

    // r43a（P0）：本场语速（0–1，来自面试首页滑块）。端侧出题语音与填充音同源消费；
    // 进房写入 IVVoiceProfile.sessionPace、离场清除（不影响其它页面）。
    var pace: Double

    init(session: IVSession, first: IVQuestion, pace: Double = InterviewParams.defaultPace) {
        self.session = session
        self.first = first
        self.pace = InterviewParams.clamp01(pace)
        _current = State(initialValue: first)
        IVVoiceProfile.sessionPace = InterviewParams.clamp01(pace)
    }

    private var qaTiming: Bool {
        ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_TIMING"] == "1"
    }
    private var qaQuick: Bool {
        ProcessInfo.processInfo.environment["PP_QA_QUICK_ROOM"] == "1"
    }

    private var voiceEligible: Bool {
        session.voice && speechAvailable
    }

    private var speechAvailable: Bool {
        #if canImport(Speech) && !targetEnvironment(macCatalyst)
        return true
        #else
        return false // Mac Catalyst：文本轨兜底（评分诚实规则）
        #endif
    }

    // MARK: - v3.9 语音轨道解析（catalog 投影；旧后端 nil → 旧语义兜底）

    /// 出题语音走端侧（App 本地合成，零云成本）
    private var clientQuestionTTS: Bool {
        app.catalog?.tts.question_track == "client"
    }

    /// 本场作答转写轨道（冲刺场优先用冲刺投影；旧后端：冲刺=云端、日常=端侧）
    private var answerTrack: String {
        if session.type == "sprint", let t = app.catalog?.asr?.answer_track_sprint { return t }
        if let t = app.catalog?.asr?.answer_track { return t }
        return session.type == "sprint" ? "server" : "client"
    }

    /// 云轨作答（App 录音上传；仅语音场——文本场无音频可传）
    private var serverAnswerTrack: Bool {
        answerTrack == "server" && flowMode
    }

    var body: some View {
        ZStack {
            VStack(spacing: 0) {
                headerBar
            // r92-FIX：15s 提醒 / 25s 三选一 放在 header 正下方——固定区，不進 ScrollView、
            // 不依赖 safeAreaInset、不与浮岛 TabBar 抢位置。真机（iPhone 13 Pro Max）上
            // 之前底部方案的两种写法都"看不见"，这里改成顶部固定区，理论上不存在被遮挡的可能。
            waitPromptPanel
                if preflightState == .checking {
                    preflightCheckingCard
                } else if preflightState == .busy {
                    serviceBusyCard
                } else if !textFallback && (voiceEligible || flowMode) {
                    flowBody
                } else {
                    textBody
                }
            }
            // r95：三选一确认弹窗**画在房间自己身上**（房间是本导航栈最上层）。
            // 之前放在 RootTabView 的 ZStack，快面是 Tab→QuickFace→房间 的多层 push，
            // 真机上弹窗被压在下面 → 用户"完全看不到确认流程"。
            if let req = app.waitConfirm {
                WaitConfirmModal(request: req)
                    .zIndex(1000)
                    .transition(.opacity)
            }
        }
        .background(PP.bg.ignoresSafeArea())
        // v3.9.16：键盘修复——点任意非编辑区域收起 + 键盘上沿「收起」条（文本场/打字补答）
        .ppDismissKeyboardOnTap()
        .ppKeyboardDismissBar()
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(isPresented: $finished) {
            InterviewReportView(sessionID: session.id)
        }
        .task {
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_BUSY"] == "1" {
                preflightError = "QA service unavailable"
                preflightState = .busy
                return
            }
            if isQARoom {
                preflightState = .ready
                await setup()
                startIdleSystems()
                startQuickCountdownIfNeeded()
                return
            }
            await runPreflight()
            guard preflightState == .ready else { return }
            await setup()
            startIdleSystems()
            startQuickCountdownIfNeeded()
        }
        .onDisappear { teardown() }
        // v4.4.1 D0-2（Bug2）三件套接线：解锁/来电/媒体服务重启 → 挂起-恢复自愈（防「解锁后无响应」）
        .onAppear {
            AudioLifecycle.shared.register("interview_room") { event in
                handleAudioLifecycle(event)
            }
        }
        .onDisappear {
            AudioLifecycle.shared.unregister("interview_room")
        }
        // v3.9.5：端侧 ASR 路由状态订阅（识别引擎徽标 + 不可用降级 UI）
        .onReceive(speech.$unavailable) { unavailable in
            asrUnavailable = unavailable
            // v7.1 r25：语音识别中途不可用且不是云轨作答 → 立即文字兜底（不误报「未作答」）。
            // r91：QA 截图房间跳过该兜底——模拟器没有端侧识别，否则会在 1s 内被切成文字模式，
            // 导致"确认条是否被浮岛盖住"根本没法看（真机有识别，不受影响）。
            if unavailable && flowMode && !serverAnswerTrack && !isQARoom {
                enterTextFallback(L10n("Voice recognition is not available"))
            }
        }
        .onReceive(speech.$engineLabel) { asrEngineLabel = $0 }
    }

    // MARK: - r84 开面前健康检查

    private var isQARoom: Bool {
        let env = ProcessInfo.processInfo.environment
        return env["PP_QA_R72_ROOM"] == "1" || env["PP_QA_INTERVIEW_WAIT"] == "1"
            || env["PP_QA_INTERVIEW_CONFIRM"] == "1" || env["PP_QA_INTERVIEW_ANSWER"] == "1"
            || env["PP_QA_INTERVIEW_TEXT"] == "1"
            || env["PP_QA_R90_WAITFLOW"] == "1"
            || env["PP_QA_WAITFLOW_IN_TAB"] == "1"
            || env["PP_QA_INTERVIEW_SUBMITFAIL"] == "1"
    }

    private func runPreflight() async {
        preflightState = .checking
        preflightError = ""
        let timeoutMs = app.catalog?.preflight_timeout_ms ?? 3000
        let r: APIResult<HealthAck> = await app.api.request("GET", "/api/health",
                                                            timeout: Double(max(500, timeoutMs)) / 1000)
        switch r {
        case .ok: preflightState = .ready
        case .fail(let e):
            preflightError = e.message
            preflightState = .busy
        }
    }

    private var preflightCheckingCard: some View {
        VStack(spacing: 10) {
            ProgressView().tint(PP.accentText)
            Text(L10n("Checking service…")).font(PP.font(13)).foregroundColor(PP.textMid)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(PP.bg)
    }

    private var serviceBusyCard: some View {
        VStack(spacing: 12) {
            Image(systemName: "wifi.exclamationmark")
                .font(.system(size: 30, weight: .semibold)).foregroundColor(PP.red)
            Text(L10n("The service is busy. Please try again later."))
                .font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                .multilineTextAlignment(.center)
            if !preflightError.isEmpty {
                Text(preflightError).font(PP.font(10)).foregroundColor(PP.textLow)
                    .multilineTextAlignment(.center)
            }
            Button {
                Task {
                    await runPreflight()
                    if preflightState == .ready {
                        await setup(); startIdleSystems(); startQuickCountdownIfNeeded()
                    }
                }
            } label: {
                Text(L10n("Retry"))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.onColor)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
            .buttonStyle(.plain)
            .padding(.horizontal, 40)
            .accessibilityIdentifier("interview.serviceRetry")
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(PP.bg)
        .accessibilityIdentifier("interview.serviceBusy")
    }

    // MARK: - 装配 / 拆卸

    private func setup() async {
        #if DEBUG
        if isQARoom {
            // QA 截图：不请求麦克风/接口。
            textFallback = false
            flowMode = true
            current = first
            if qaQuick {
                quickRemaining = 180
                progress = IVAnswerBox.IVProgress(answered: 1, total: 4, followups_used: 0,
                                                  followups_max: 0, total_planned: 4)
                partialText = ""
                phaseLabel = L10n("Listening to you...")
            } else {
                progress = IVAnswerBox.IVProgress(answered: 5, total: 14, followups_used: 1,
                                                  followups_max: 4, total_planned: 14)
                partialText = "I led the payment migration to Go microservices; p95 dropped from 420 to 260 ms and failed captures fell 38%."
                phaseLabel = L10n("Listening to you...")
            }
            currentPhase = .waiting
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_WAIT"] == "1" {
                phaseLabel = L10n("Thinking - speak when you think about it")
                waitNudgeShown = true
            }
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_CONFIRM"] == "1" {
                phaseLabel = L10n("Thinking - speak when you think about it")
                waitConfirmVisible = true
                waitConfirmSeconds = 7
                waitCanContinue = true
                // r93：确认已改为全屏居中弹窗 → QA 注入也走同一个弹窗
                app.waitConfirm = WaitConfirmRequest(
                    silenceSeconds: 25,
                    canContinue: true,
                    onEnd: { app.waitConfirm = nil },
                    onContinue: { app.waitConfirm = nil },
                    onSkip: { app.waitConfirm = nil })
            }
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_ANSWER"] == "1" {
                phaseLabel = L10n("Listening to you...")
                currentPhase = .speaking
                isAnswering = true
            }
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_SUBMITFAIL"] == "1" {
                submitErrorText = L10n("Submission failed. Retry.")
                submitFailureCount = 1
            }
            if ProcessInfo.processInfo.environment["PP_QA_R90_WAITFLOW"] == "1"
                || ProcessInfo.processInfo.environment["PP_QA_WAITFLOW_IN_TAB"] == "1" {
                // r91 QA：引擎驱动的真实 waiting 流（非注入状态）——加速参数下亲眼验证
                // 2s 提醒 → 4s 确认条 → 10s 结束的完整链路与渲染位置。
                // PP_QA_WAITFLOW_IN_TAB：从 Tab 内路由进入，用来验证「条子是否被浮岛 TabBar 盖住」。
                let engine = FlowEngine(vad: vad, voice: fillerVoice, asr: speech)
                wireEngine(engine)
                engine.params.waitNudgeMs = 2000
                engine.params.waitConfirmMs = 4000
                engine.params.waitForceEndMs = 10000
                engine.params.echoGuardMs = 100
                flow = engine
                engine.beginQuestion(qid: "qa-waitflow", text: "QA waiting flow: stay silent, confirm bar at 4s, force end at 10s.")
                engine.aiDone() // 跳过 TTS：直接进 waiting，时钟开始跑
                return
            }
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_TEXT"] == "1" {
                // r88 文本输入面试 QA：文字轨布局（编辑框 + 提交条），不启语音引擎。
                textFallback = true
                flowMode = false
                phaseLabel = ""
                answer = "I led the payment migration to Go microservices; p95 dropped from 420 to 260 ms."
            }
            if ProcessInfo.processInfo.environment["PP_QA_R84_TTS"] == "1" {
                // 仅 QA：播放完整题面，验证 finished 回调 + 日志；不启动 FlowEngine。
                playQuestion(first)
            }
            if ProcessInfo.processInfo.environment["PP_QA_R84_CLOCK"] == "1" {
                // QA 时钟：真实 FlowEngine 计时器，持续注入 20s 声音活动，再停 6s 自动提交。
                let engine = FlowEngine(vad: vad, voice: fillerVoice, asr: speech)
                wireEngine(engine)
                engine.onConclude = { info in
                    NSLog("PP_R84_QA_CLOCK_SUBMIT reason=\(info.reason) chars=\(info.transcript.count)")
                    self.currentPhase = .thinking
                }
                flow = engine
                engine.qaStartContinuousAnswer(duration: 20) { sec in
                    qaClockSeconds = sec
                }
            }
            return
        }
        #endif
        PortraitPack.shared.warmup()
        fillerVoice.persona = personaVoice // v3.12.0 FR-B：填充音与出题语音同一副嗓子（同人格声学参数）
        fillerVoice.questionLanguage = questionVoiceLanguage
        fillerVoice.catalogVoiceEN = catalogVoiceEN
        NSLog("[interview-tts] session lang=\(session.question_language ?? "nil") resolved=\(questionVoiceLanguage.rawValue)")
        guard voiceEligible else {
            playQuestion(first)
            return
        }
        // 麦克风+识别两个弹窗提前完成（评审报告：预检零设备仪式）
        guard await SpeechRecognizer.requestPermission() else {
            enterTextFallback(L10n("Microphone/voice recognition not authorized"))
            playQuestion(first)
            return
        }
        if departed { return } // 竞态：授权弹窗期间已离场——不再装配
        flowMode = true
        await speech.warmUp() // v3.9.5 版本路由：iOS 26 端侧大模型轨探测（装不上静默回落 SFSpeech）
        if departed { return } // 竞态：端侧模型装弹期间已离场
        // v7.1 r25（IV-P0-01）：识别引擎不可用（模拟器/受限环境/权限被收回）→ 文字模式，
        // 不再让用户停在「识别引擎：探测中」的语音假死态。
        if speech.unavailable {
            enterTextFallback(L10n("Speech recognition is not available in this environment"))
            playQuestion(first)
            return
        }
        let engine = FlowEngine(vad: vad, voice: fillerVoice, asr: speech)
        wireEngine(engine)
        flow = engine
        configureVAD() // 此时 flow 已就位：vad.params + flow.params 一并装配
        do {
            try vad.startMic()
        } catch {
            enterTextFallback(L10n("Microphone startup failed"))
            playQuestion(first)
            return
        }
        if departed { // 竞态：开麦成功后才离场——teardown 先跑时 flow 还是 nil、kill 够不到麦克风
            teardown() // 幂等补拆：关麦 + 断开接线闭包
            return
        }
        beginFlowQuestion(first)
    }

    /// v7.1 r25（IV-P0-01）：进入文字兜底态。拆掉语音状态机/麦克风，但保留本场会话与进度——
    /// textBody 的 TextEditor + 提交回答可完成整场；跳过/提前结束仍在 textSubmitBar。
    /// 不做「重试麦克风」假动作（权限已被拒绝时无法二次弹窗；系统设置由用户自行处理）。
    private func enterTextFallback(_ reason: String) {
        textFallback = true
        fallbackReason = reason
        flowMode = false
        flow?.kill()
        flow = nil
        vad.stopMic()
        setASRMuted(false)
        recorder.reset()
        partialText = ""
        phaseLabel = ""
        error = nil
    }

    private func configureVAD() {
        var p = VADKit.Params()
        // r88：门限三元组防御——catalog ≤0（r84 起 server.json 不再带旧字段，Go 零值直出
        // noise_mult/thresh_*=0 会把门限毒化成 0，静音判定全废）时回落内置默认；正值照用。
        let cm = app.catalog?.vad.noise_mult ?? 0
        let cMin = app.catalog?.vad.thresh_min ?? 0
        let cMax = app.catalog?.vad.thresh_max ?? 0
        p.noiseMult = cm > 0 ? cm : VADKit.Params().noiseMult
        p.threshMin = cMin > 0 ? cMin : VADKit.Params().threshMin
        p.threshMax = (cMax > 0 && cMax > p.threshMin) ? cMax : VADKit.Params().threshMax
        if let v = app.catalog?.vad, v.barge_in_sustain_ms > 0 {
            p.bargeInSustainMs = v.barge_in_sustain_ms
        }
        // r72 §9.4：回声窗 / 起音确证窗按 TTS 语速放大；catalog echo 可调。
        let echoCfg = app.catalog?.echo
        let echoFactor = max(1.0, echoCfg?.window_factor ?? 1.6)
        let baseBarge = echoCfg?.barge_in_sustain_ms ?? p.bargeInSustainMs
        let echoScale = InterviewParams.echoScale(forPace: pace, factor: echoFactor)
        p.bargeInSustainMs = Int(Double(baseBarge) * echoScale)
        p.tailEchoMs = p.tailEchoMs * echoScale
        vad.params = p

        var fp = FlowEngine.FlowParams()
        if let v = app.catalog?.vad {
            // r88 单时钟参数（catalog；缺省用 spec 默认）
            fp.waitNudgeMs = max(1000, v.wait_nudge_ms ?? 15000)
            fp.waitConfirmMs = max(1000, v.wait_confirm_ms ?? 25000)
            fp.waitForceEndMs = max(1000, v.wait_force_end_ms ?? 35000)
            fp.waitMaxContinue = max(0, v.wait_max_continue ?? 2)
            fp.answerEndMs = max(1000, v.answer_end_ms ?? 6000)
            fp.maxAnswerSec = Double(max(10, v.max_answer_sec ?? 120))
            fp.echoGuardMs = max(0, v.echo_guard_ms ?? app.catalog?.echo?.guard_ms ?? 500)
            fp.echoWindowMs = max(1000, v.echo_window_ms ?? app.catalog?.echo?.window_ms ?? 10000)
        }
        if let e = app.catalog?.echo {
            fp.echoWindowMs = max(1000, e.window_ms ?? fp.echoWindowMs)
            fp.echoGuardMs = max(0, e.guard_ms ?? fp.echoGuardMs)
        }
        if let zh = app.catalog?.finish_phrases_zh, !zh.isEmpty { fp.finishPhrasesZh = zh }
        if let en = app.catalog?.finish_phrases_en, !en.isEmpty { fp.finishPhrasesEn = en }
        // r95 防御：确认阈值必须「明显早于」自动结束。若后台把 confirm ≥ forceEnd（或两者贴得太近），
        // 时钟永远先命中 forceEnd → 弹窗一次都不会出现，用户只看到"到点直接结束"。
        if fp.waitConfirmMs >= fp.waitForceEndMs {
            NSLog("PP_R95_PARAM_FIX confirm=\(fp.waitConfirmMs) force=\(fp.waitForceEndMs) -> force=\(fp.waitConfirmMs + 10000)")
            fp.waitForceEndMs = fp.waitConfirmMs + 10_000
        } else if fp.waitForceEndMs - fp.waitConfirmMs < 5_000 {
            fp.waitForceEndMs = fp.waitConfirmMs + 5_000
        }
        NSLog("PP_R95_PARAMS nudge=\(fp.waitNudgeMs) confirm=\(fp.waitConfirmMs) force=\(fp.waitForceEndMs) answer=\(fp.answerEndMs) quick=\(session.mode == "quick")")
        flow?.params = fp
    }

    private func wireEngine(_ engine: FlowEngine) {
        vad.onFrame = { buffer in
            speech.feed(buffer) // 单 tap 双消费者：识别喂流
            if serverAnswerTrack {
                recorder.feed(buffer) // v3.9：云轨第三消费者——作答录音（题目播报期 pause 门控）
            }
        }
        vad.onLevel = { lvl in
            micLevel = lvl
        }
        engine.onPartial = { text in
            partialText = text
            markUserActivity()
            uploadPartialThrottled(text)
        }
        engine.onPhaseChange = { phase in
            phaseLabel = Self.phaseText(phase)
            currentPhase = phase
            reviveNotice = (phase == .reviveListening)
            isAnswering = (phase == .speaking)
            if phase == .speaking { waitNudgeShown = false }
            if phase == .waiting { answerDone = false }
            // v3.9 云轨录音窗口：开答起累计；题目播报/离场暂停（防题面回声入云转写）
            if serverAnswerTrack {
                switch phase {
                case .aiSpeaking, .off:
                    recorder.pause()
                case .waiting, .speaking, .thinking, .reviveListening:
                    if !recorder.active { recorder.start() } // 首次开答起累计（清掉抢话前零碎）
                }
            }
        }
        engine.onConclude = { info in
            markUserActivity()
            // v3.9.5：零转写分流——云轨音频照传（云端转写权威）；
            // 端侧轨且识别不可用（模拟器等）不误报"静默未作答"，转打字补答
            if info.transcript.isEmpty {
                if speech.unavailable && !serverAnswerTrack {
                    awaitTyping = true
                } else {
                    Task { await submit(text: L10n("(This question was not answered after a long period of silence)")) }
                }
            } else {
                Task { await submit(text: info.transcript) }
            }
        }
        engine.abortTTS = {
            ttsPlayer.stop()
            qVoice.stop() // v3.9：端侧出题语音同样可被抢话打断
            vad.noteTTSEnded()
            unmuteASRAfterGuard() // 中断后也走 500ms 守卫；随后播 barge_in 会再次静音
        }
        engine.onAvatarTalk = { on in
            fillerTalking = on
            if !on { avatarFrame = "kf01" }
        }
        engine.onAvatarTalkFlip = { flip in
            // 填充音说话口型（端侧 TTS 无振幅可取：帧交替模拟）
            avatarFrame = flip ? "kf03" : "kf05"
        }
        engine.onBargeIn = {
            partialText = ""
        }
        engine.onWaitState = { state in
            waitConfirmVisible = state.visible
            waitConfirmPaused = state.paused
            waitConfirmSeconds = state.seconds
            waitCanContinue = state.canContinue
            waitNudgeShown = false
            // r93：确认改为「全屏居中弹窗」，并且弹窗期间暂停整条流程。
            // 不再依赖底部/顶部的内联条，避免任何布局遮挡问题。
            if state.visible {
                NSLog("PP_R95_CONFIRM_SHOW sil=\(engine.silenceSecondsNow)s quick=\(session.mode == "quick")")
                engine.pauseClockForConfirm()
                app.waitConfirm = WaitConfirmRequest(
                    silenceSeconds: engine.silenceSecondsNow,
                    canContinue: state.canContinue,
                    onEnd: { [weak engine] in
                        app.waitConfirm = nil
                        engine?.endFromWait(reason: "silent_end")
                    },
                    onContinue: { [weak engine] in
                        app.waitConfirm = nil
                        engine?.continueFromWait()
                    },
                    onSkip: { [weak engine] in
                        app.waitConfirm = nil
                        engine?.skipFromWait()
                    })
            } else {
                app.waitConfirm = nil
            }
        }
        engine.onWaitNudge = {
            waitNudgeShown = true
        }
        engine.onWaitEnd = { cached, reason in
            NSLog("PP_R95_WAIT_END reason=\(reason) cached=\(cached.count)")
            Task { await endInterviewFromWait(cached: cached, reason: reason) }
        }
        engine.onWaitSkip = {
            Task { await submit(text: L10n("(Skip this question without answering)")) }
        }
    }

    private var idlePromptBanner: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "hourglass")
                .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.yellow)
            Text(L10n("You can skip this question or talk through your approach."))
                .font(PP.font(12)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.yellow.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("room.idle.prompt")
    }

    private var asrSilenceEnabled: Bool {
        app.catalog?.echo?.silence_enabled ?? true
    }

    private func setASRMuted(_ on: Bool) {
        if on {
            asrUnmuteTask?.cancel(); asrUnmuteTask = nil
            asrUnmuteWork?.cancel(); asrUnmuteWork = nil
        }
        vad.setASRMuted(on && asrSilenceEnabled)
    }

    /// r84：播放器 finished 回调后调度 echo_guard_ms 再解除；不用 Timer。
    private func unmuteASRAfterGuard() {
        guard asrSilenceEnabled else { vad.setASRMuted(false); return }
        asrUnmuteWork?.cancel()
        let ms = max(0, app.catalog?.vad.echo_guard_ms ?? app.catalog?.echo?.guard_ms ?? 500)
        let work = DispatchWorkItem { [self] in
            guard !departed else { return }
            vad.setASRMuted(false)
        }
        asrUnmuteWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + Double(ms) / 1000, execute: work)
    }

    private func startQuickCountdownIfNeeded() {
        // r90：快面去掉 180 秒全会话硬上限——四道题、其余与正常流程一致（等待/作答引擎计时不变）；
        // 兜底仍有：服务端 160s 无活动 idle 清扫 + 30 分钟场次过期。名字仍叫「三分钟快面」。
        guard session.mode == "quick", !finished else { return }
        return
        quickRemaining = max(0, session.remaining_sec > 0 ? session.remaining_sec : 180)
        quickTimer?.invalidate()
        quickTimer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in
            Task { @MainActor in
                guard !self.finished, !self.departed else { return }
                if self.quickRemaining > 0 { self.quickRemaining -= 1 }
                if self.quickRemaining <= 0 {
                    self.quickTimer?.invalidate(); self.quickTimer = nil
                    await self.finish(reason: "timeout")
                }
            }
        }
    }

    private var quickCountdownText: String {
        String(format: "%d:%02d", quickRemaining / 60, quickRemaining % 60)
    }

    private func startIdleSystems() {
        #if DEBUG
        if ProcessInfo.processInfo.environment["PP_QA_R72_ROOM"] == "1" { return }
        #endif
        guard !departed, !finished else { return }
        let state = session.state
        guard state == "asking" || state == "in_progress" else { return }
        idlePromptSeconds = max(1, app.catalog?.idle?.prompt_seconds ?? app.catalog?.idle_prompt_seconds ?? 20)
        idleAbandonSeconds = max(1, app.catalog?.idle?.abandon_seconds ?? app.catalog?.idle_abandon_seconds ?? 20)
        // r96（真因修复）：语音房间**无条件**关掉「沉默弃场」看门狗。
        // 之前只在 flowMode==true 时关，而 flowMode 是在 setup() 里才置上的；若看门狗先起跑，
        // 就会按 20s 提示 + 20s 弃场（合计 40s）把场次直接 finish(idle_timeout)——
        // 真机上表现就是"静音到 25 秒左右面试直接结束、确认弹窗一次都没出现"。
        // 这是两套并行计时：waiting 由引擎的 FlowClock 负责（15/25/35），看门狗必须让位。
        let voiceRoom = session.voice || flowMode || !textFallback
        idleWatchdogDisabled = voiceRoom
        if voiceRoom { idlePromptSeconds = 9999; idleAbandonSeconds = 9999 }
        NSLog("PP_R96_IDLE_CFG voice=\(session.voice) flow=\(flowMode) text=\(textFallback) -> prompt=\(idlePromptSeconds) abandon=\(idleAbandonSeconds)")
        serverTimeoutSeconds = app.catalog?.server_timeout_seconds ?? 0
        lastUserActivityAt = Date()
        idlePromptVisible = false
        heartbeatTask?.cancel()
        heartbeatTask = Task { @MainActor in
            while !Task.isCancelled && !self.finished {
                await self.sendHeartbeat()
                try? await Task.sleep(nanoseconds: 12_000_000_000)
            }
        }
        idleWatchTask?.cancel()
        idleWatchTask = Task { @MainActor in
            while !Task.isCancelled && !self.finished {
                try? await Task.sleep(nanoseconds: 1_000_000_000)
                guard !self.finished else { return }
                let idle = Date().timeIntervalSince(self.lastUserActivityAt)
                if idle >= Double(self.idlePromptSeconds) { self.idlePromptVisible = true }
                if idle >= Double(self.idlePromptSeconds + self.idleAbandonSeconds) {
                    NSLog("PP_R96_IDLE_FIRE idle=\(Int(idle))s prompt=\(self.idlePromptSeconds) abandon=\(self.idleAbandonSeconds)")
                    self.idlePromptVisible = false
                    await self.finish(reason: "idle_timeout")
                    return
                }
            }
        }
    }

    private func markUserActivity() {
        lastUserActivityAt = Date()
        idlePromptVisible = false
        if Date().timeIntervalSince(lastHeartbeatAt) >= 8 {
            Task { await sendHeartbeat() }
        }
    }

    private func markNewQuestion() {
        lastUserActivityAt = Date()
        idlePromptVisible = false
    }

    private func sendHeartbeat() async {
        guard !finished, !departed else { return }
        let r: APIResult<IVHeartbeatBox> = await app.api.request(
            "POST", "/api/interview/sessions/\(session.id)/heartbeat", body: [:])
        lastHeartbeatAt = Date()
        guard case .ok(let b) = r else { return }
        // r97（真因）：服务端心跳回包带 idle_prompt/abandon（20/20）。旧代码无条件写回，
        // 把 startIdleSystems 里设的 9999 覆盖成 20/20 → 40 秒后看门狗照样 finish(idle_timeout)，
        // 正好撞在 waiting 的 25s 确认阈值上，表现为"25 秒左右直接结束、弹窗没出现"。
        // 语音房间由引擎的 FlowClock 计时，这里绝不回写。
        if !idleWatchdogDisabled {
            if let v = b.idle_prompt_seconds, v > 0 { idlePromptSeconds = v }
            if let v = b.idle_abandon_seconds, v > 0 { idleAbandonSeconds = v }
        }
        if let v = b.server_timeout_seconds, v > 0 { serverTimeoutSeconds = v }
    }

    private func beginFlowQuestion(_ q: IVQuestion) {
        markNewQuestion()
        current = q
        partialText = ""
        fillerCaption = ""
        awaitTyping = false // v3.9.5：新题重置打字补答卡
        recorder.reset() // v3.9：新题录音缓冲清零
        waitConfirmVisible = false
        waitConfirmPaused = false
        waitNudgeShown = false
        isAnswering = false
        answerDone = false
        submitErrorText = nil
        submitFailureCount = 0
        flow?.beginQuestion(qid: q.qid, text: q.question)
        playQuestion(q)
    }

    private func teardown() {
        departed = true
        app.waitConfirm = nil // r93：离场清掉全局确认弹窗，避免残留在别的页面之上
        heartbeatTask?.cancel(); heartbeatTask = nil
        idleWatchTask?.cancel(); idleWatchTask = nil
        quickTimer?.invalidate(); quickTimer = nil
        asrUnmuteTask?.cancel(); asrUnmuteTask = nil
        asrUnmuteWork?.cancel(); asrUnmuteWork = nil
        // r43a：离场清除本场语速覆盖，避免影响后续页面/下一场（默认 0.5 由下一场 init 重设）。
        IVVoiceProfile.sessionPace = nil
        // 断开视图接线闭包：闭包捕获视图结构体副本（持 @State 装箱对象引用）→ 与引擎对象
        // 互持成环——不清空则每进一场面试泄漏一组 VAD/ASR/TTS 引擎对象
        flow?.onPartial = nil
        flow?.onPhaseChange = nil
        flow?.onConclude = nil
        flow?.abortTTS = nil
        flow?.onAvatarTalk = nil
        flow?.onAvatarTalkFlip = nil
        flow?.onBargeIn = nil
        flow?.onWaitState = nil
        flow?.onWaitNudge = nil
        flow?.onWaitEnd = nil
        flow?.onWaitSkip = nil
        flow?.kill()
        flow = nil
        vad.onFrame = nil
        vad.onLevel = nil
        ttsPlayer.onFrame = nil
        ttsPlayer.onDone = nil
        qVoice.onTalking = nil
        qVoice.onTalkingFlip = nil
        qVoice.onDone = nil
        ttsPlayer.stop()
        qVoice.stop()
        setASRMuted(false)
        recorder.reset()
        speech.shutdown() // v3.9.5：结束 analyzer 会话，释放端侧模型资源
        vad.stopMic() // 离场兜底关麦：setup 挂起点期间退出时 flow 尚未装配、上方 kill 够不着
                      // 麦克风（stopMic 幂等——generation 门牌防僵尸回调）
    }

    // MARK: - v4.4.1 D0-2（Bug2）生命周期三件套：挂起 / 恢复 / 媒体重建
    //
    // 挂起（interruption .began）：停两个 TTS 定时器 + 暂停播放/合成 + ASR 段挂起（gen 门牌防僵尸回调）。
    // 恢复（scenePhase active / interruption .ended+.shouldResume）：会话自愈——ensureMic 重占
    //   audio focus（engine 已死则先洗后重建 tap）；FlowEngine 按当前相位恢复：aiSpeaking → TTS 续播；
    //   waiting/speaking/reviveListening → ASR 重启续听（transcript 已积累文本经 onFinal 保留，不丢）。
    // mediaReset（媒体服务重启）：一切引擎对象作废——麦克风强制重建 + ASR 重启；TTS 播放器已死，
    //   按「播完」收口（onDone 语义）让状态机推进到 waiting——会话不冻结，题目可经追问/重听补回。
    private func handleAudioLifecycle(_ event: AudioLifecycle.Event) {
        guard flow != nil, !finished else { return } // 已终局/未装配：无需自愈
        switch event {
        case .suspend:
            ttsPlayer.pauseForInterruption()
            qVoice.pauseForInterruption()
            speech.stopSegments()
        case .resume:
            vad.ensureMic()
            switch flow?.phase {
            case .aiSpeaking:
                ttsPlayer.resumeFromInterruption()
                qVoice.resumeFromInterruption()
            case .waiting, .speaking, .reviveListening:
                speech.startSegments()
            default:
                break
            }
        case .mediaReset:
            vad.ensureMic()
            speech.startSegments()
            if ttsPlayer.isPlaying {
                ttsPlayer.stop()
                ttsPlayer.onDone?() // 按「播完」收口：FlowEngine.aiDone → waiting → 续听
            }
            qVoice.stop()
        }
    }

    // MARK: - v3.9.15 端侧实时转写随时上传后台（留证 + 服务端完成词兜底；2s 节流）

    private func uploadPartialThrottled(_ text: String) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count >= 4 else { return }
        let now = Date()
        let changed = abs(t.count - lastPartialUploaded.count) >= 8
        guard now.timeIntervalSince(lastPartialUploadAt) >= 2 || (changed && !t.isEmpty && lastPartialUploaded.isEmpty) else { return }
        lastPartialUploadAt = now
        lastPartialUploaded = t
        let qid = current.qid
        let sid = session.id
        let api = APIClient.shared // fire-and-forget：不留証失败不打扰判停主链路
        Task { () -> Void in
            let _: APIResult<IVPartialAck> = await api.request("POST", "/api/interview/sessions/\(sid)/partial",
                                                                 body: ["qid": qid, "text": t], auth: true)
        }
    }

    // MARK: - 语音场 UI（零按钮）

    private var flowBody: some View {
        ScrollView {
            VStack(spacing: 14) {
                if idlePromptVisible { idlePromptBanner }
                if let error { PPErrorBanner(error: error) { } }
                avatarSection
                questionCard
                if qaClockSeconds > 0 {
                    HStack(spacing: 6) {
                        Image(systemName: "clock.arrow.circlepath").foregroundColor(PP.blue)
                        Text(currentPhase == .thinking
                             ? L10n("QA clock 20.0s · 6s silence → submitted")
                             : L10n("QA clock {0}s · continuous speech, not submitted", String(format: "%.1f", qaClockSeconds)))
                            .font(PP.font(10, .semibold)).foregroundColor(PP.textMid)
                    }
                    .padding(9).frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.blue.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 9)))
                    .accessibilityIdentifier("room.qaClock")
                }
                if isAnswering || answerDone { finishAnswerButton }
                if submitErrorText != nil { submitErrorBanner }
                if qaTiming { qaTimingCard }
                if qaQuick { qaQuickCard }
                liveCaption
                if asrUnavailable { asrLimitCard }
                if awaitTyping { typingCard }
                phaseBar
                flowControlBar // v3.9.15：跳过此题 / 提前结束（用户自主控制权）
            }
            .padding(16)
        }
        .ppTabBarContentInset()
        // r91-FIX：确认条已上移到 body 的 safeAreaInset（见上），此处不再重复渲染。
    }

    // MARK: - v3.9.15 语音场控制条（跳过此题 / 提前结束——用户明确要求“可以选择是否需要结束”）

    /// r92-FIX：等待提示固定区（header 正下方）。只要有提醒或确认条就整块占位，
    /// 因此不会被滚动内容挤走、也不会被底部浮岛覆盖。
    /// 另外：waiting 期间即使还没到 15s，也给一行「已静音 Ns」——让等待期本身可见，
    /// 真机再出现"什么都没发生"时，直接看这行数字就能判断是时钟没走还是 UI 没显示。
    @ViewBuilder
    private var waitPromptPanel: some View {
        let waiting = currentPhase == .waiting
        if waiting || waitNudgeShown {
            VStack(alignment: .leading, spacing: 6) {
                if waitNudgeShown {
                    waitNudgeBanner
                } else {
                    TimelineView(.periodic(from: .now, by: 0.5)) { _ in
                        // 弹窗期间时钟已暂停：显示冻结值，别再会让用户误以为"还在数秒"
                let sil = app.waitConfirm?.silenceSeconds ?? Int((flow?.silenceMs ?? 0) / 1000)
                        HStack(spacing: 6) {
                            Image(systemName: "waveform").font(.system(size: 11)).foregroundColor(PP.accentText)
                            Text("\(L10n("Waiting for you to speak...")) \(sil)s")
                                .font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                                .accessibilityIdentifier("interview.waitSilence")
                            Spacer(minLength: 0)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 10).padding(.vertical, 7)
                        .background(PP.accentSoft.opacity(0.5).clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                }
            }
            .padding(.horizontal, 12)
            .padding(.top, 6)
            .padding(.bottom, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bg)
            .overlay(alignment: .bottom) {
                Rectangle().fill(PP.hairline).frame(height: 0.5)
            }
            .transition(.opacity)
            .animation(.easeInOut(duration: 0.15), value: waitNudgeShown)
            .accessibilityIdentifier("interview.waitPromptPanel")
        }
    }

    private var waitNudgeBanner: some View {
        HStack(spacing: 7) {
            Image(systemName: "bell.badge").font(.system(size: 13, weight: .semibold)).foregroundColor(PP.yellow)
            Text(L10n("Reminder played: take your time, no rush."))
                .font(PP.font(11)).foregroundColor(PP.textHi)
            Spacer(minLength: 0)
        }
        .padding(10)
        .background(PP.yellow.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("interview.waitNudge")
    }

    private var waitConfirmBar: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                Image(systemName: "questionmark.circle.fill").foregroundColor(PP.yellow)
                Text(L10n("End this interview?"))
                    .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                Spacer(minLength: 0)
                Text(waitConfirmPaused ? L10n("Paused · you are speaking") : "0:" + String(format: "%02d", waitConfirmSeconds))
                    .font(PP.font(10, .semibold)).foregroundColor(waitConfirmPaused ? PP.green : PP.red)
            }
            HStack(spacing: 7) {
                Button {
                    flow?.endFromWait(reason: "silent_end")
                } label: {
                    Text(L10n("End interview"))
                        .font(PP.font(11, .semibold)).foregroundColor(PP.onColor)
                        .frame(maxWidth: .infinity, minHeight: 36)
                        .background(PP.red.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("interview.confirm.end")
                if waitCanContinue {
                    Button {
                        flow?.continueFromWait()
                    } label: {
                        Text(L10n("Continue this question"))
                            .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity, minHeight: 36)
                            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("interview.confirm.continue")
                }
                Button {
                    flow?.skipFromWait()
                } label: {
                    Text(L10n("Skip this question"))
                        .font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                        .frame(maxWidth: .infinity, minHeight: 36)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("interview.confirm.skip")
            }
        }
        .padding(10)
        .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 11)))
        .overlay(RoundedRectangle(cornerRadius: 11).strokeBorder(PP.yellow.opacity(0.25), lineWidth: 1))
        .accessibilityIdentifier("interview.waitConfirm")
    }

    private var finishAnswerButton: some View {
        HStack {
            Spacer()
            Button {
                answerDone = true
                flow?.finishAnswerNow()
            } label: {
                Label(L10n("I'm done"), systemImage: "checkmark.circle")
                    .font(PP.font(11, .semibold))
                    .foregroundColor(answerDone ? PP.textLow : PP.accentText)
                    .padding(.horizontal, 12).frame(minHeight: 36)
                    .background((answerDone ? PP.bgCardHi : PP.accentSoft).clipShape(Capsule()))
            }
            .buttonStyle(.plain)
            .disabled(answerDone)
            .accessibilityIdentifier("interview.doneButton")
            Spacer()
        }
    }

    private var submitErrorBanner: some View {
        HStack(spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill").foregroundColor(PP.red)
            Text(submitErrorText ?? L10n("Submission failed. Retry."))
                .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
            Spacer(minLength: 0)
            Button(L10n("Retry")) { Task { await retrySubmit() } }
                .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                .buttonStyle(.plain)
                .disabled(busy)
        }
        .padding(10)
        .background(PP.red.opacity(0.09).clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("interview.submitError")
    }

    private var flowControlBar: some View {
        HStack(spacing: 12) {
            Button {
                guard !busy else { return }
                _ = flow?.concludeNow(reason: "manual") // 丢弃当前段（silent：不回调 onConclude）
                Task { await submit(text: L10n("(Skip this question without answering)")) }
            } label: {
                Label(L10n("Skip this question"), systemImage: "arrow.forward.circle")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                    .padding(.horizontal, 16).padding(.vertical, 12)
                    .frame(maxWidth: .infinity)
                    .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 13)))
            }
            .buttonStyle(.plain)
            .disabled(busy)

            Button {
                guard !busy else { return }
                Task { await finish() }
            } label: {
                Label(L10n("End early"), systemImage: "flag.checkered")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.red.opacity(0.85))
                    .padding(.horizontal, 16).padding(.vertical, 12)
                    .frame(maxWidth: .infinity)
                    .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 13)))
            }
            .buttonStyle(.plain)
            .disabled(busy)
        }
        .padding(.top, 2)
    }

    private var avatarSection: some View {
        VStack(spacing: 10) {
            VisemeAvatarView(frame: avatarFrame, size: 190)
            HStack(spacing: 12) {
                if !fillerCaption.isEmpty {
                    Text(fillerCaption)
                        .font(PP.font(12, .medium)).foregroundColor(PP.yellow)
                }
                if ttsPlayer.isPlaying {
                    Label(L10n("The interviewer is thinking about the question..."), systemImage: "waveform")
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                }
            }
        }
        .frame(maxWidth: .infinity)
        .modifier(PP.cardBG())
    }

    private var qaTimingCard: some View {
        VStack(alignment: .leading, spacing: 5) {
            Label(L10n("QA timing check"), systemImage: "stopwatch")
                .font(PP.font(12, .bold)).foregroundColor(PP.accentText)
            Text(L10n("waiting: 15s reminder → 25s three-choice bar → 35s end."))
            Text(L10n("answering: 6s silence submit; finish phrase holds 2s; max 120s."))
            Text(L10n("ASR extends at most 2 × 1.5s; noise calibration frozen while answering."))
            Text(L10n("Echo window 10s; TTS/reminder hard-muted + 500ms guard."))
        }
        .font(PP.font(10.5)).foregroundColor(PP.textMid)
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 11)))
        .accessibilityIdentifier("room.timingCheck")
    }

    private var qaQuickCard: some View {
        VStack(alignment: .leading, spacing: 4) {
            Label(L10n("Quick mode · 4 questions · 180s hard cap"), systemImage: "timer")
                .font(PP.font(12, .bold)).foregroundColor(PP.accentText)
            Text(L10n("No follow-ups; auto finish at 0:00."))
                .font(PP.font(10.5)).foregroundColor(PP.textMid)
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 11)))
        .accessibilityIdentifier("room.quickMode")
    }

    private var liveCaption: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label(L10n("Live subtitles"), systemImage: "captions.bubble.fill")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.green)
                if !asrEngineLabel.isEmpty {
                    Text(L10n("Recognition engine: {0}", asrEngineLabel))
                        .font(PP.font(10)).foregroundColor(asrUnavailable ? PP.red : PP.textLow)
                }
                Spacer()
                if micLevel > 0.02 {
                    Circle().fill(PP.green).frame(width: 8, height: 8)
                        .opacity(0.4 + 0.6 * micLevel)
                    Text(L10n("Listening")).font(PP.font(11)).foregroundColor(PP.green)
                }
            }
            Text(partialText.isEmpty ? L10n("(Open the screen as soon as you open your mouth - the cornerstone of trust)") : partialText)
                .font(PP.font(13)).foregroundColor(partialText.isEmpty ? PP.textLow : PP.textMid)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            Text(L10n("Pause for 6 seconds and the answer is submitted · Tap “I'm done” to submit immediately · Keep talking to continue."))
                .font(PP.font(10)).foregroundColor(PP.textLow)
            #if DEBUG
            if ProcessInfo.processInfo.environment["PP_QA_R72_ROOM"] == "1" {
                Label(L10n("QA echo check · TTS/filler captions filtered; live captions contain user speech only."),
                      systemImage: "checkmark.shield.fill")
                    .font(PP.font(10, .semibold)).foregroundColor(PP.green)
                    .accessibilityIdentifier("room.echoClean")
            }
            #endif
        }
        .modifier(PP.cardBG())
    }

    // v3.9.5：端侧识别不可用降级卡（模拟器/受限环境）——判停与录音照常，转打字补答
    private var asrLimitCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Label(L10n("End-side speech recognition is not available in this environment"), systemImage: "exclamationmark.triangle.fill")
                .font(PP.font(13, .semibold)).foregroundColor(PP.yellow)
            Text(L10n("Commonly seen in simulators (officially restricted by Apple, real devices are not affected). Voice judgment and recording work as usual; if you have spoken, please type below to answer this question."))
                .font(PP.font(11)).foregroundColor(PP.textMid)
            Button {
                awaitTyping = true
            } label: {
                Label(L10n("Type to answer this question"), systemImage: "keyboard")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(PP.cardBG())
    }

    // v3.9.5：打字补答卡（识别不可用/零转写时出现；提交/跳过后自动收起）
    private var typingCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Typed answer")).font(PP.font(13, .semibold)).foregroundColor(PP.yellow)
                Spacer()
                Text("\(answer.count)/500")
                    .font(PP.font(11)).foregroundColor(answer.count >= 500 ? PP.red : PP.textLow)
            }
            TextEditor(text: $answer).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(14))
                .frame(minHeight: 110)
                .scrollContentBackground(.hidden)
                .padding(8)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                .onChange(of: answer) { _, v in
                    if v.count > 500 { answer = String(v.prefix(500)) } // 与服务端 input_limits 同步
                }
            HStack {
                Button {
                    awaitTyping = false
                    Task { await submit(text: L10n("(Skip this question without answering)")) }
                } label: {
                    Text(L10n("Skip this question")).font(PP.font(12, .semibold)).foregroundColor(PP.textLow)
                }
                .buttonStyle(.plain)
                Spacer()
                Button {
                    let text = answer
                    awaitTyping = false
                    Task { await submit(text: text) }
                } label: {
                    PPPrimaryButton(title: busy ? L10n("Submitting…") : L10n("Submit answer"), loading: busy)
                }
                .disabled(busy || answer.count < 2)
                .buttonStyle(.plain)
            }
        }
        .modifier(PP.cardBG())
    }

    private var phaseBar: some View {
        HStack(spacing: 12) {
            Label(phaseLabel, systemImage: "dot.radiowaves.left.and.right")
                .font(PP.font(12, .semibold)).foregroundColor(reviveNotice ? PP.green : PP.accentText)
            Spacer()
            if reviveNotice {
                Text(L10n("Listening, you continue"))
                    .font(PP.font(12, .bold)).foregroundColor(PP.green)
            }
        }
        .padding(.horizontal, 2)
    }

    private var roomPhaseStatus: String {
        switch currentPhase {
        case .waiting: return L10n("Waiting for you to speak…")
        case .speaking, .reviveListening: return L10n("Listening to you…")
        case .thinking: return L10n("Submitting…")
        case .aiSpeaking: return L10n("Interviewer is asking…")
        case .off: return ""
        }
    }

    private static func phaseText(_ p: FlowEngine.Phase) -> String {
        switch p {
        case .aiSpeaking: return L10n("The interviewer is talking (you can interrupt at any time)")
        case .waiting: return L10n("Thinking - speak when you think about it")
        case .speaking: return L10n("Listening to you...")
        case .thinking: return L10n("Stop and observe (continue if you continue)")
        case .reviveListening: return L10n("Additional listening")
        case .off: return ""
        }
    }

    // MARK: - 文本场 UI（打字者自己掌握节奏）

    private var textBody: some View {
        ScrollView {
            VStack(spacing: 14) {
                if idlePromptVisible { idlePromptBanner }
                if textFallback { textFallbackBanner }
                if let error { PPErrorBanner(error: error) { } }
                avatarSection
                questionCard
                textEditorCard
            }
            .padding(16)
        }
        .onChange(of: answer) { _, _ in markUserActivity() }
        .safeAreaInset(edge: .bottom) { textSubmitBar }
        .ppTabBarContentInset()
    }

    /// v7.1 r25（IV-P0-01）：明确告知已切文字模式（不是仍停留在语音态）。
    private var textFallbackBanner: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "keyboard.badge.ellipsis")
                .font(.system(size: 18)).foregroundColor(PP.accentText)
            VStack(alignment: .leading, spacing: 3) {
                Text(L10n("Cut text mode"))
                    .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Text(L10n("{0} — Enter the text below to answer, and you can answer the whole question; skipping/ending early is still available.", fallbackReason))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer()
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.accent.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
        .accessibilityIdentifier("interview.textModeBanner")
    }

    private var textEditorCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            TextEditor(text: $answer).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(14))
                .frame(minHeight: 130)
                .scrollContentBackground(.hidden)
                .padding(9)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                .accessibilityIdentifier("interview.textEditor")
                .onChange(of: answer) { _, v in
                    if v.count > 500 { answer = String(v.prefix(500)) } // v3.9.5：与服务端 input_limits 同步
                    uploadPartialThrottled(v) // r88 文本场：打字续命（/partial 刷 last_activity + 完成词检测）
                }
            HStack {
                Text(L10n("{0}/500 (automatic truncation exceeded)", answer.count))
                    .font(PP.font(10)).foregroundColor(answer.count >= 500 ? PP.red : PP.textLow)
                Spacer()
                Text(L10n("Text Mode: Expression/Toughness Two Dimensions without audio credentials, by contract not_evaluated (scoring honesty rules)"))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
        }
        .modifier(PP.cardBG())
    }

    private var textSubmitBar: some View {
        VStack(spacing: 8) {
            HStack(spacing: 12) {
                Button {
                    Task { await submit(text: answer) }
                } label: {
                    PPPrimaryButton(title: busy ? L10n("Submitting…") : L10n("Submit answer"), loading: busy)
                }
                .disabled(busy || answer.count < 2)
                .buttonStyle(.plain)
                .accessibilityIdentifier("interview.textSubmit")
                Button {
                    guard !busy else { return }
                    Task { await submit(text: L10n("(Skip this question without answering)")) }
                } label: {
                    Text(L10n("Skip this question"))
                        .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                        .padding(.horizontal, 14).padding(.vertical, 12)
                        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 13)))
                }
                .buttonStyle(.plain)
                .disabled(busy)
                .accessibilityIdentifier("interview.textSkip")
            }
            Button {
                Task { await finish() }
            } label: {
                Text(L10n("End early"))
                    .font(PP.font(12)).foregroundColor(PP.red.opacity(0.85))
            }
            .buttonStyle(.plain)
            .disabled(busy)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(PP.bgCard)
    }

    // MARK: - 公共部件

    private var headerBar: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 10) {
                PPBadge(text: session.scene.name.isEmpty ? L10n("Universal mixing surface") : session.scene.name, tint: PP.accentText)
                // v3.14.0 FR-A A5-3：本场 JD 徽标（jd_text 非空时显示；live 实战预演按 JD 出题的在场提示）
                if let jd = session.jd_text, !jd.isEmpty {
                    PPBadge(text: "JD · \(String(jd.prefix(12)))…", tint: PP.blue)
                }
                PPBadge(text: personaName, tint: PP.yellow)
                if session.cloud == true {
                    PPBadge(text: L10n("Sprint · Cloud Rail"), tint: PP.green)
                }
                Spacer()
                VStack(alignment: .trailing, spacing: 2) {
                    // r90：快面去时限——整场倒计时徽标移除（finish(reason: timeout) 不再触发）
                    Text(progressLabel)
                        .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                        .accessibilityIdentifier("room.progress")
                    if let followupProgressLabel {
                        Text(followupProgressLabel)
                            .font(PP.font(10, .semibold)).foregroundColor(PP.red)
                            .accessibilityIdentifier("room.followupProgress")
                    }
                }
                // v3.9.15：旧备用停止钮已由底部控制条（跳过此题/提前结束）取代——不再“无文本误触直接终结整场”
            }
            ProgressView(value: Double(answeredCount), total: Double(max(plannedTotal, 1)))
                .tint(PP.accent)
                .frame(height: 3)
            if !roomPhaseStatus.isEmpty {
                Text(roomPhaseStatus)
                    .font(PP.font(11, .semibold))
                    .foregroundColor(currentPhase == .thinking ? PP.red : PP.accentText)
                    .accessibilityIdentifier("room.phaseStatus")
            }
            // r26：本场主面试官（四席不是四轮——只显示这一位；单独一行避免小屏截断）
            Text(L10n("Main interviewer: {0}", mainInterviewer))
                .font(PP.font(11, .semibold)).foregroundColor(PP.violet)
                .accessibilityIdentifier("room.mainInterviewer")
            // r28：本场题目来自「所选简历版本」的评审资产（无资产时 0 不显示）
            if let n = session.review_findings_count, n > 0 {
                Text(L10n("Questions for {0} review questions for this version", n))
                    .font(PP.font(10)).foregroundColor(PP.textMid)
                    .accessibilityIdentifier("room.reviewFindings")
            }
            #if DEBUG
            // r92 诊断条（仅 Debug 构建）：把引擎真实状态打在屏幕上。
            // 真机复现"看不到确认条"时，只要截图就能判断是"状态没到"还是"UI 没显示"。
            TimelineView(.periodic(from: .now, by: 0.5)) { _ in
                let sil = Int((flow?.silenceMs ?? 0) / 1000)
                Text("dbg r97 · tk=\(flow?.tickCount ?? 0) phase=\(currentPhase.rawValue) sil=\(sil)s c=\(waitConfirmVisible ? 1 : 0) n=\(waitNudgeShown ? 1 : 0) clk=\(flow?.clockConfirmVisible == true ? 1 : 0) modal=\(app.waitConfirm != nil ? 1 : 0) n/\(flow?.params.waitNudgeMs ?? 0) c/\(flow?.params.waitConfirmMs ?? 0) f/\(flow?.params.waitForceEndMs ?? 0)")
                    .font(.system(size: 9, weight: .medium, design: .monospaced))
                    .foregroundColor(PP.textLow)
                    .accessibilityIdentifier("room.debugHud")
            }
            #endif
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(PP.bgCard)
    }

    private var personaName: String {
        app.catalog?.personas.first(where: { $0.key == session.persona })?.name ?? session.persona
    }

    /// r26：主面试官展示名（旧场次缺字段时回退席位名/评审团，绝不空白）。
    private var mainInterviewer: String {
        if let m = session.main_interviewer, !m.isEmpty { return m }
        if let n = session.seat_name, !n.isEmpty { return n }
        return L10n("Panel")
    }

    /// v3.12.0（FR-B）：本场人格的端侧声学参数（catalog 下发；旧后端缺失 → 中性 = v3.11.0 行为）。
    /// 出题语音与填充音同源消费（同一副嗓子）；customized=true 时被用户参数覆盖（IVVoiceProfile）。
    private var personaVoice: IVPersonaVoice {
        app.catalog?.personas.first(where: { $0.key == session.persona })?.voice ?? .neutral
    }

    /// r72：会话 question_language 优先；缺失按简历/岗位/JD CJK 占比回退（服务端 30% 同口径）。
    private var questionVoiceLanguage: InterviewVoiceLanguage {
        InterviewVoiceLanguage.resolve(questionLanguage: session.question_language,
                                       resumeText: session.resume_text,
                                       position: session.position,
                                       jdText: session.jd_text,
                                       fallback: LocalizationManager.shared.language)
    }

    private var catalogVoiceEN: String? { app.catalog?.tts.voice_en }

    /// r72：进度 = 已答 / 总题位（含追问）；追问时额外显示「追问 · 1/4」。
    private var answeredCount: Int {
        progress?.answered ?? max(0, session.q_index)
    }

    private var plannedTotal: Int {
        progress?.total_planned ?? session.planned_questions ?? progress?.total ?? session.q_total
    }

    private var followupUsed: Int {
        progress?.followups_used ?? session.followup_count
    }

    private var followupMax: Int {
        progress?.followups_max ?? session.followup_max
    }

    private var isFollowupQuestion: Bool { current.kind == "followup" }

    private var progressLabel: String {
        L10n("{0}/{1} answered", answeredCount, plannedTotal)
    }

    private var followupProgressLabel: String? {
        guard isFollowupQuestion else { return nil }
        return L10n("Follow-up · {0}/{1}", followupUsed, followupMax)
    }

    private var questionCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                PPBadge(text: qaQuick
                        ? L10n("Question {0}", answeredCount + 1)
                        : (isFollowupQuestion
                           ? L10n("Follow-up · {0}/{1}", followupUsed, followupMax)
                           : L10n("Question {0}", answeredCount + 1)),
                        tint: !qaQuick && isFollowupQuestion ? PP.red : PP.accentText)
                    .accessibilityIdentifier("room.questionBadge")
                if let src = current.source { PPBadge(text: src, tint: PP.textLow) }
                Spacer()
                Button {
                    replayQuestion()
                } label: {
                    Label(L10n("Hard of hearing"), systemImage: "speaker.wave.2.fill")
                        .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            }
            Text(current.question)
                .font(PP.font(19, .bold)).foregroundColor(PP.textHi)
            if let intent = current.intent, !intent.isEmpty {
                Text(L10n("Inspection: {0}", intent)).font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(PP.cardBG())
    }

    // MARK: - 动作

    private func playQuestion(_ q: IVQuestion) {
        guard !departed else { return } // 离场后不再播音（setup 竞态路径可能晚到此处）
        // v3.9 端侧出题语音轨：工作流 iv_tts=端侧（服务端不下发音频），
        // 或服务端三件套缺失（云合成失败）——App 本地合成兜底，永不黑洞
        if clientQuestionTTS || q.audio == nil {
            speakQuestionLocally(q)
            return
        }
        guard let audio = q.audio else { return }
        setASRMuted(true) // r72 §9.1 题面 TTS 期间硬静音 ASR
        let startedAt = Date()
        NSLog("PP_R84_TTS_STARTED kind=question qid=\(q.qid) dur=\(audio.dur)")
        let wavURL = app.api.audioURL(audio.wav)
        Task {
            let tl: LipTimeline? = await app.api.fetchDecoded(audio.tl, as: LipTimeline.self)
            ttsPlayer.onFrame = { f in avatarFrame = f }
            ttsPlayer.onDone = {
                NSLog("PP_R84_TTS_FINISHED kind=question qid=\(q.qid) elapsed=\(String(format: "%.2f", Date().timeIntervalSince(startedAt)))")
                self.vad.noteTTSEnded()
                self.unmuteASRAfterGuard()
                self.flow?.aiDone()
            }
            ttsPlayer.play(wavURL: wavURL, timeline: tl)
        }
    }

    /// v3.9 端侧出题语音：AVSpeechSynthesizer 本地合成题面（零网络零账单）。
    /// 口型帧交替模拟（与填充音同策略）；自然播完 → 题尾回声窗 + 开答（抢话路径已自行开答，幂等）。
    private func speakQuestionLocally(_ q: IVQuestion) {
        let startedAt = Date()
        NSLog("PP_R84_TTS_STARTED kind=question_local qid=\(q.qid) chars=\(q.question.count)")
        qVoice.onTalking = { on in
            fillerTalking = on
            if !on { avatarFrame = "kf01" }
        }
        qVoice.onTalkingFlip = { flip in
            avatarFrame = flip ? "kf03" : "kf05"
        }
        qVoice.onDone = {
            NSLog("PP_R84_TTS_FINISHED kind=question_local qid=\(q.qid) elapsed=\(String(format: "%.2f", Date().timeIntervalSince(startedAt)))")
            self.vad.noteTTSEnded()
            self.unmuteASRAfterGuard()
            if self.flowMode {
                self.flow?.aiDone() // 幂等：抢话路径已自行开答
            }
        }
        setASRMuted(true) // r72 §9.1 本地题面 TTS 硬静音 ASR
        qVoice.speak(q.question, persona: personaVoice,
                     language: questionVoiceLanguage,
                     catalogVoiceEN: catalogVoiceEN) // r72：音色随 question_language；catalog voice_en 优先本地默认
        // 纯文本模式（无 flow）播完只收口，不启动作答状态机；服务端三件套缺失时同样本地兜底。
    }

    private func replayQuestion() {
        ttsPlayer.stop()
        qVoice.stop()
        vad.noteTTSEnded()
        setASRMuted(true)
        recorder.reset()
        flow?.beginQuestion(qid: current.qid, text: current.question)
        playQuestion(current)
    }

    private func postAnswer(_ text: String) async -> APIResult<IVAnswerBox> {
        let timeoutMs = max(1000, app.catalog?.submit_timeout_ms ?? 10000)
        let timeout = Double(timeoutMs) / 1000
        if serverAnswerTrack, let wav = recorder.takeWav() {
            return await app.api.postMultipart("/api/interview/sessions/\(session.id)/answer-audio",
                                                fileField: "audio", fileName: "answer.wav",
                                                mimeType: "audio/wav", fileData: wav,
                                                fields: ["text": text], timeout: timeout)
        }
        return await app.api.request("POST", "/api/interview/sessions/\(session.id)/answer",
                                     body: ["text": text], timeout: timeout)
    }

    private func submit(text: String) async {
        guard !busy else { return }
        markUserActivity()
        busy = true
        defer { busy = false }
        guard text.count >= 2 else { return }
        lastSubmitText = text
        let r = await postAnswer(text)
        switch r {
        case .ok(let box):
            submitErrorText = nil
            submitFailureCount = 0
            answer = ""
            partialText = ""
            progress = box.progress
            // r72 §6：S22 场中评估已退役；提交后直接按 next/question 推进。
            if box.next == "report" {
                await finish()
            } else if let q = box.question {
                if flowMode {
                    beginFlowQuestion(q)
                } else {
                    current = q
                    markNewQuestion()
                    playQuestion(q)
                }
            }
        case .fail(let e):
            submitFailureCount += 1
            submitErrorText = L10n("Submission failed. Retry.")
            error = nil
            let maxFailures = max(1, app.catalog?.submit_max_failures ?? 2)
            if submitFailureCount >= maxFailures {
                await finish(reason: "server_error")
            } else if e.code == "TIMEOUT" {
                NSLog("PP_R84_SUBMIT_TIMEOUT")
            }
        }
    }

    private func retrySubmit() async {
        guard !busy, !lastSubmitText.isEmpty else { return }
        await submit(text: lastSubmitText)
    }

    private func endInterviewFromWait(cached: String, reason: String) async {
        guard !busy else { return }
        busy = true
        waitConfirmVisible = false
        if !cached.isEmpty {
            _ = await postAnswer(cached)
        }
        busy = false
        await finish(reason: reason)
    }

    private func finish(reason: String = "completed") async {
        busy = true
        waitConfirmVisible = false
        isAnswering = false
        quickTimer?.invalidate(); quickTimer = nil
        asrUnmuteTask?.cancel(); asrUnmuteTask = nil
        asrUnmuteWork?.cancel(); asrUnmuteWork = nil
        defer { busy = false }
        flow?.kill()
        ttsPlayer.stop()
        setASRMuted(false)
        let r: APIResult<IVReport> = await app.api.request("POST", "/api/interview/sessions/\(session.id)/finish", body: ["reason": reason])
        if case .fail(let e) = r {
            error = e
        }
        finished = true // 报告页有重试
    }
}
