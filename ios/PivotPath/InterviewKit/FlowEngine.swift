// FlowEngine.swift — r88 面试交互：全场唯一 silence 时钟（用户拍板的重写版）。
//
// 证据（lastVoiceAt 只有 VAD / ASR 两个写入源，OR 关系，不搞 AND 门控）：
//   ① VAD 确证出声：门限以上的声音按 250ms 节流回调；要求"声音流持续 ≥voiceSustainMs
//      且流内间隔 ≤vadGapGraceMs"（瞬态尖峰如关门/单发咳嗽不成证据）；
//      answering 中 VAD 持续报声但 ASR 超过 vadArbitrationMs 无新字 → 暂停 VAD 刷新权
//      （环境噪声源：吸尘器/电视，silence 照常走 → 照常提交）。
//   ② ASR 新字：partial/final 与上一帧不同（先过 echo 文本过滤）——小声说话、VAD 漏检也有效。
// 自播回声窗：题目/提醒 TTS 播放期与收尾 echoGuardMs 内，VAD 证据作废（ASR 由文本过滤挡）。
// 推进（唯一 tick 0.25s，只看 silence = now − lastVoiceAt）：
//   waiting：15s 提醒（播放不再动 ASR/门限）· 25s 三选一（剩余秒 = 35 − silence 推导，
//            不再独立倒计时/暂停）· 35s 结束；期间任何证据 → answering（不清文本）。
//   answering：命中结束短语（"我讲完了/that's all"…）→ 该题静音阈值临时 2s 提前提交；
//            否则 silence ≥6s 提交；elapsed ≥120s 硬顶提交（唯一非静音兜底，可配）。
// 计时核心在 FlowClock（纯逻辑，可注入 now 做单测）；本类只做副作用映射与证据资格判定。
import Foundation
import QuartzCore

// MARK: - 引擎（副作用映射 + 证据资格；计时核心见 FlowClock.swift）

@MainActor
final class FlowEngine: ObservableObject {
    enum Phase: String {
        case off, aiSpeaking = "ai_speaking", waiting, speaking, thinking, reviveListening = "revive_listen" // reviveListening 仅留旧 UI 兼容，r88 不再进入
    }

    struct ConcludeInfo {
        let reason: String
        let transcript: String
        let spokenMs: Double
        let elapsedMs: Double
    }

    struct WaitConfirmState {
        let visible: Bool
        let paused: Bool
        let seconds: Int
        let canContinue: Bool
    }

    struct FlowParams {
        // waiting / 确认条
        var waitNudgeMs = 15000
        var waitConfirmMs = 25000
        var waitForceEndMs = 35000
        var waitMaxContinue = 2
        // answering
        var answerEndMs = 6000
        var finishPhraseSilenceMs = 2000
        var maxAnswerSec = 120.0
        // 证据资格
        var voiceSustainMs = 250       // 声音流需持续的最短时长
        var vadGapGraceMs = 300        // 声音流内允许的帧间隙（超过即视为新声源）
        var vadArbitrationMs = 10000   // VAD 报声但 ASR 无新字超时 → 暂停 VAD 刷新权
        var echoGuardMs = 500          // 自播 TTS 收尾回声窗
        var echoWindowMs = 10000
        var finishPhrasesZh: [String] = ["我讲完了", "我说完了", "讲完了", "说完了", "就这些"]
        var finishPhrasesEn: [String] = ["that's all", "that is all", "I'm done", "that's it", "that's everything"]

        var clock: FlowClock.Params {
            FlowClock.Params(nudgeMs: Double(waitNudgeMs), confirmMs: Double(waitConfirmMs),
                             forceEndMs: Double(waitForceEndMs), answerEndMs: Double(answerEndMs),
                             finishSilenceMs: Double(finishPhraseSilenceMs), maxAnswerMs: maxAnswerSec * 1000)
        }
    }

    let vad: VADKit
    let voice: FillerVoice
    private weak var asr: SpeechRecognizer?

    var params = FlowParams()

    var onConclude: ((ConcludeInfo) -> Void)?
    var onPhaseChange: ((Phase) -> Void)?
    var onBargeIn: (() -> Void)?      // 旧契约保留（房间置空字幕）；r88 未触发点
    var onPartial: ((String) -> Void)?
    var onAvatarTalk: ((Bool) -> Void)?
    var onAvatarTalkFlip: ((Bool) -> Void)?
    var abortTTS: (() -> Void)?
    var onWaitState: ((WaitConfirmState) -> Void)?
    var onWaitNudge: (() -> Void)?
    var onWaitEnd: ((String, String) -> Void)? // cached text, reason
    var onWaitSkip: (() -> Void)?

    @Published private(set) var phase: Phase = .off
    @Published private(set) var droppedEchoes = 0

    /// r92：当前静音秒数（只看 lastVoiceAt，与时钟同一口径）。UI 诊断条/倒计时用。
    var silenceMs: Double { max(0, Self.now() - clock.lastVoiceAt) }
    /// r97：时钟节拍计数（诊断用）。若 waiting 时这个数不再增长 = 时钟被停了。
    private(set) var tickCount: Int = 0
    var clockConfirmVisible: Bool { clock.confirmVisible }

    private var clock = FlowClock()
    private var clockRunning = false
    private var tick: Timer?
    private var qid = ""
    private var finals: [String] = []
    private var partial = ""
    private var lastPartialSeen = ""
    private var answerStart: Double = 0
    private var continueCount = 0
    private var dead = false

    // 证据资格辅助状态
    private var vadVoiceSince: Double?     // 当前声音流起点（流内间隙 ≤ vadGapGraceMs 视为同一声源）
    private var lastVadActivityAt: Double = 0
    private var selfEchoUntil: Double = 0  // 自播 TTS（题目/提醒）回声窗截止
    private var asrUnmuteWork: DispatchWorkItem?

    // r88a：自播 TTS（题目/提醒）期间硬静音 ASR——外放路由下系统 AEC 挡不全，残余合成语音
    // 会被识别进转写并污染静音时钟；混音期用户语音本就不可用（双讲），静音零损失。
    private func muteASRNow() {
        asrUnmuteWork?.cancel(); asrUnmuteWork = nil
        vad.setASRMuted(true)
    }

    private func unmuteASRNow() {
        asrUnmuteWork?.cancel(); asrUnmuteWork = nil
        vad.setASRMuted(false)
    }

    /// r89：自播 TTS 边界重置静音测量（lastVoiceAt 重锚定 + 声流状态清零）。
    private func resetSilenceForSelfPlay() {
        clock.reanchorSilence(now: Self.now())
        vadVoiceSince = nil
        lastVadActivityAt = 0
    }

    /// 回声尾窗（echoGuardMs）走完再解除——题尾混响/提醒尾音不再漏进识别。
    private func unmuteASRAfterEchoGuard() {
        asrUnmuteWork?.cancel()
        let work = DispatchWorkItem { [weak self] in
            guard let self, !self.dead else { return }
            self.vad.setASRMuted(false)
        }
        asrUnmuteWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + Double(params.echoGuardMs) / 1000, execute: work)
    }

    private var questionPlaying = false
    private var questionText = ""
    private var reminderPlaying = false
    private var reminderText = ""
    private var reminderStartedAt: Double = 0
    private var recentPlayed: [(text: String, endAt: Double)] = []

    init(vad: VADKit, voice: FillerVoice, asr: SpeechRecognizer) {
        self.vad = vad
        self.voice = voice
        self.asr = asr
        vad.silenceDetectionEnabled = false // VAD 只出信号，不自己判停
        wire()
    }

    private static func now() -> Double { CACurrentMediaTime() * 1000 }

    private var asrHealthy: Bool {
        guard let a = asr else { return false }
        return !a.unavailable
    }

    private func wire() {
        vad.onVADStart = { [weak self] in self?.vadOnsetLog() }
        vad.onVADSilence = nil
        vad.onVoiceActivity = { [weak self] in self?.vadActivity() }
        voice.onTalking = { [weak self] on in self?.onAvatarTalk?(on) }
        voice.onTalkingFlip = { [weak self] f in self?.onAvatarTalkFlip?(f) }
        asr?.onPartial = { [weak self] p in self?.onASRPartial(p) }
        asr?.onFinal = { [weak self] t in self?.onASRFinal(t) }
    }

    private func setPhase(_ p: Phase) {
        guard !dead, phase != p else { return }
        let from = phase.rawValue
        phase = p
        NSLog("PP_R88_PHASE from=\(from) to=\(p.rawValue)")
        onPhaseChange?(p)
    }

    // MARK: - 公共 API

    func beginQuestion(qid: String, text: String) {
        dead = false
        self.qid = qid
        finals = []; partial = ""; lastPartialSeen = "" // 跨题边界清转写（answering 内不再清文本）
        stopClock()
        hideConfirm(notify: true)
        continueCount = 0
        asr?.stopSegments()
        vad.stopRecording()
        vad.setObserve(false) // TTS 期间 VAD 停观测（回声进不了证据链）
        vad.freezeNoiseCalibration = false
        questionPlaying = true
        questionText = text
        muteASRNow() // 播放期停 ASR（直控，不受 echo.silence_enabled 配置影响）
        resetSilenceForSelfPlay() // r89：题目播放开始重置静音测量
        setPhase(.aiSpeaking)
    }

    func aiDone() {
        guard !dead, phase == .aiSpeaking else { return }
        finishQuestionPlayback()
        // 播放 finished 后留 100ms 音频管线排空，再开 VAD / 开 ASR / 进 waiting。
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.10) { [weak self] in
            guard let self, !self.dead, self.phase == .aiSpeaking else { return }
            self.beginWindow()
        }
    }

    private func beginWindow() {
        vad.setObserve(true)
        unmuteASRAfterEchoGuard() // 题尾混响窗走完再开 ASR（r88a：避免尾音漏进识别）
        selfEchoUntil = Self.now() + Double(params.echoGuardMs) // 题尾回声窗
        vadVoiceSince = nil
        lastVadActivityAt = 0
        clock.beginWindow(now: Self.now())
        NSLog("PP_R88_WAITING qid=\(qid) at=\(Int(Self.now()))")
        vad.startRecording(rounds: 1, minGate: false)
        asr?.startSegments()
        setPhase(.waiting)
        startClock()
    }

    @discardableResult
    func concludeNow(reason: String) -> String {
        stopClock()
        hideConfirm(notify: true)
        vad.stopRecording()
        asr?.stopSegments()
        let text = harvestText()
        setPhase(.off)
        return text
    }

    func harvestText() -> String {
        var t = finals.joined()
        if !partial.isEmpty, !t.contains(partial) { t += partial }
        return t.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func kill() {
        dead = true
        stopClock()
        hideConfirm(notify: false)
        asr?.stopSegments()
        voice.abort()
        vad.stopRecording()
        vad.setObserve(false)
        vad.freezeNoiseCalibration = false
        unmuteASRNow()
        setPhase(.off)
    }

    // MARK: - 时钟

    private func startClock() {
        guard !clockRunning else { return }
        NSLog("PP_R97_CLOCK_START phase=\(phase.rawValue)")
        clockRunning = true
        tick?.invalidate()
        tick = Timer.scheduledTimer(withTimeInterval: 0.25, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.onTick() }
        }
    }

    private func stopClock() {
        NSLog("PP_R97_CLOCK_STOP phase=\(phase.rawValue) ticks=\(tickCount)")
        clockRunning = false
        tick?.invalidate()
        tick = nil
    }

    /// r93：弹出居中确认框时暂停整条流程——停钟后既不会 35s 自动结束，也不会继续累计静音。
    /// 用户点「继续/跳过/结束」后再恢复或收尾。
    func pauseClockForConfirm() {
        stopClock()
    }

    /// 当前静音秒数（弹窗文案用）。
    var silenceSecondsNow: Int { Int(silenceMs / 1000) }

    private func onTick() {
        guard !dead, clockRunning else { return }
        tickCount += 1
        let now = Self.now()
        let cmd = clock.step(now: now, p: params.clock)
        switch cmd {
        case .none:
            break
        case .enterAnswering:
            beginAnswering()
        case .nudge:
            playWaitReminder()
        case .showConfirm(let sec), .updateConfirm(let sec):
            pushConfirmState(seconds: sec, visible: true)
        case .endWait:
            endFromWait(reason: "silent_end")
        case .submit(let reason):
            submitAnswer(reason: reason)
        }
    }

    // MARK: - waiting / 确认条

    private func pushConfirmState(seconds: Int, visible: Bool) {
        onWaitState?(WaitConfirmState(visible: visible, paused: false,
                                      seconds: seconds,
                                      canContinue: continueCount < params.waitMaxContinue))
    }

    private func hideConfirm(notify: Bool) {
        clock.dismissConfirm()
        if notify { pushConfirmState(seconds: 0, visible: false) }
    }

    func continueFromWait() {
        guard phase == .waiting, clock.confirmVisible else { return }
        guard continueCount < params.waitMaxContinue else { return }
        continueCount += 1
        hideConfirm(notify: true)
        if harvestText().isEmpty {
            clock.continueWindow(now: Self.now()) // 无缓存：回到 15/25/35 起点
            setPhase(.waiting)
            startClock()                          // r93：确认框暂停过 → 恢复等待计时
        } else {
            beginAnswering()                       // 有缓存：带着已说内容直接进 answering
        }
    }

    func skipFromWait() {
        guard phase == .waiting, clock.confirmVisible else { return }
        hideConfirm(notify: true)
        finals = []; partial = ""; lastPartialSeen = ""
        stopClock()
        vad.stopRecording()
        asr?.stopSegments()
        setPhase(.off)
        onWaitSkip?()
    }

    func endFromWait(reason: String) {
        let cached = harvestText()
        hideConfirm(notify: true)
        stopClock()
        vad.stopRecording()
        asr?.stopSegments()
        setPhase(.off)
        onWaitEnd?(cached, reason)
    }

    // MARK: - answering

    private func beginAnswering() {
        if reminderPlaying {
            voice.abort()
            reminderPlaying = false
            selfEchoUntil = 0
        }
        clock.beginAnswering(now: Self.now())
        answerStart = clock.answerStart
        vad.freezeNoiseCalibration = true
        unmuteASRNow()
        if !vad.isRecording {
            vad.startRecording(rounds: 1, minGate: false)
            asr?.startSegments()
        }
        setPhase(.speaking)
        NSLog("PP_R88_ANSWERING qid=\(qid) chars=\(harvestText().count)")
        startClock() // r93：确认框暂停过 → 进入答题时恢复计时
    }

    func finishAnswerNow() {
        guard !dead, phase == .speaking else { return }
        submitAnswer(reason: "manual")
    }

    private func submitAnswer(reason: String) {
        guard !dead, phase == .speaking else { return }
        NSLog("PP_R88_SUBMIT reason=\(reason) qid=\(qid) chars=\(harvestText().count)")
        stopClock()
        asr?.stopSegments()
        vad.stopRecording()
        vad.freezeNoiseCalibration = false
        setPhase(.thinking)
        let spoken = vad.spokenMs
        let elapsed = answerStart > 0 ? Self.now() - answerStart : 0
        let text = harvestText()
        onConclude?(ConcludeInfo(reason: reason, transcript: text, spokenMs: spoken, elapsedMs: elapsed))
    }

    // MARK: - 证据资格与写入

    /// VAD 证据资格（纯判定，可测）：声音流持续 ≥sustainMs + 非自播回声 + ASR 仲裁。
    /// runStreamSince 由调用方按 gapGraceMs 维护（流中断归 nil）。
    static func vadEvidenceAllowed(now: Double, runStreamSince: Double?,
                                   selfEchoUntil: Double, asrTextAt: Double, asrHealthy: Bool,
                                   sustainMs: Double, arbitrationMs: Double) -> Bool {
        if now < selfEchoUntil { return false } // 自己在出声（题目/提醒 TTS 尾窗）
        guard let since = runStreamSince, now - since >= sustainMs else { return false }
        // 噪声仲裁：ASR 可用但长期无新字 → 当前声源大概率是环境噪声
        if asrHealthy, asrTextAt > 0, now - asrTextAt >= arbitrationMs { return false }
        return true
    }

    private func vadActivity() {
        guard !dead, phase == .waiting || phase == .speaking else { return }
        let now = Self.now()
        if lastVadActivityAt > 0, now - lastVadActivityAt > Double(params.vadGapGraceMs) {
            vadVoiceSince = nil
        }
        if vadVoiceSince == nil { vadVoiceSince = now }
        lastVadActivityAt = now
        let allowed = Self.vadEvidenceAllowed(now: now,
                                              runStreamSince: vadVoiceSince,
                                              selfEchoUntil: selfEchoUntil,
                                              asrTextAt: clock.asrTextAt,
                                              asrHealthy: asrHealthy,
                                              sustainMs: Double(params.voiceSustainMs),
                                              arbitrationMs: Double(params.vadArbitrationMs))
        guard allowed else { return }
        clock.noteVoice(now: now)
        NSLog("PP_R88_VOICE src=vad at=\(Int(now))")
    }

    private func vadOnsetLog() {
        // 起音确证只留日志（证据走 vadActivity 的持续流判定）
        NSLog("PP_R88_VAD_ONSET phase=\(phase.rawValue)")
    }

    private func noteASREvidence(_ text: String) {
        let now = Self.now()
        clock.noteASR(now: now)
        NSLog("PP_R88_VOICE src=asr at=\(Int(now)) chars=\(text.count)")
    }

    // MARK: - ASR

    private func onASRPartial(_ p: String) {
        guard !dead, !p.isEmpty else { return }
        if isRecentEcho(p) { droppedEchoes += 1; return }
        onPartial?(p)
        guard phase == .waiting || phase == .speaking else { return }
        partial = p
        if p != lastPartialSeen {
            lastPartialSeen = p
            noteASREvidence(p)
        }
        if phase == .speaking { armFinishPhrase() }
    }

    private func onASRFinal(_ text: String) {
        guard !dead, !text.isEmpty else { return }
        if isRecentEcho(text) {
            droppedEchoes += 1
            #if DEBUG
            NSLog("PP_R88_ECHO_DROPPED final=\(text.prefix(24))")
            #endif
            return
        }
        guard phase == .waiting || phase == .speaking else { return }
        finals.append(text)
        partial = ""
        lastPartialSeen = ""
        noteASREvidence(text)
        if phase == .speaking { armFinishPhrase() }
    }

    /// 结束短语命中（尾缀匹配，≥10 有效字符）：命中后该题静音阈值临时 2s。
    private func armFinishPhrase() {
        let armed = matchesFinishPhrase()
        if armed != clock.finishArmed {
            clock.armFinish(armed)
            if armed { NSLog("PP_R88_FINISH_PHRASE qid=\(qid)") }
        }
    }

    private func matchesFinishPhrase() -> Bool {
        let spoken = (finals + [partial]).joined()
        let chars = spoken.filter { !$0.isWhitespace && !$0.isPunctuation }
        guard chars.count >= 10 else { return false }
        let tail = String(spoken.suffix(20))
        let normalized = Self.normalize(tail)
        guard !normalized.isEmpty else { return false }
        let phrases = params.finishPhrasesZh + params.finishPhrasesEn
        return phrases.map(Self.normalize).contains { !$0.isEmpty && normalized.hasSuffix($0) }
    }

    // MARK: - 等待提醒 / 回声

    private func playWaitReminder() {
        onWaitNudge?()
        guard let text = FillerVoice.texts["wait_nudge"], !text.isEmpty else { return }
        reminderPlaying = true
        reminderText = text
        reminderStartedAt = Self.now()
        selfEchoUntil = reminderStartedAt + 8000 // 提醒音频回声窗上限（reminderDone 后收缩到 echoGuardMs）
        muteASRNow() // r88a：提醒期间静音 ASR（外放下提醒语音会被识别进转写，文本回声过滤挡不全）
        resetSilenceForSelfPlay() // r89：提醒开始重置静音测量
        NSLog("PP_R88_TTS_STARTED kind=wait_reminder chars=\(text.count)")
        voice.play("wait_nudge") { [weak self] _ in
            Task { @MainActor in self?.reminderDone() }
        }
    }

    private func reminderDone() {
        guard reminderPlaying else { return }
        reminderPlaying = false
        if !reminderText.isEmpty { recentPlayed.append((reminderText, Self.now())) }
        NSLog("PP_R88_TTS_FINISHED kind=wait_reminder elapsed=\(String(format: "%.2f", (Self.now() - reminderStartedAt) / 1000))")
        reminderText = ""
        selfEchoUntil = Self.now() + Double(params.echoGuardMs)
        resetSilenceForSelfPlay() // r89：提醒结束重置静音测量（用户获得完整新一轮静音窗口）
        unmuteASRAfterEchoGuard() // r88a：提醒尾窗走完再恢复收音
    }

    private func finishQuestionPlayback() {
        if questionPlaying, !questionText.isEmpty {
            recentPlayed.append((questionText, Self.now()))
        }
        questionPlaying = false
        questionText = ""
    }

    private func isRecentEcho(_ text: String) -> Bool {
        guard !text.isEmpty else { return false }
        let now = Self.now()
        recentPlayed.removeAll { now - $0.endAt > Double(params.echoWindowMs) }
        if questionPlaying, isEchoOf(text, questionText) { return true }
        if reminderPlaying, isEchoOf(text, reminderText) { return true }
        for item in recentPlayed where now - item.endAt <= Double(params.echoWindowMs) {
            if isEchoOf(text, item.text) { return true }
        }
        return false
    }

    private func isEchoOf(_ text: String, _ played: String) -> Bool {
        guard !text.isEmpty, !played.isEmpty else { return false }
        let t = Self.normalize(text), p = Self.normalize(played)
        guard !t.isEmpty else { return false }
        if Double(t.count) > Double(p.count) * 1.8 { return false }
        let arrT = Array(t), arrP = Array(p)
        guard arrT.count <= 64, arrP.count <= 64 else { return false }
        var prev = [Int](repeating: 0, count: arrP.count + 1)
        for i in 1...arrT.count {
            var cur = [Int](repeating: 0, count: arrP.count + 1)
            for j in 1...arrP.count {
                cur[j] = arrT[i-1] == arrP[j-1] ? prev[j-1] + 1 : max(prev[j], cur[j-1])
            }
            prev = cur
        }
        return Double(prev[arrP.count]) >= Double(t.count) * 0.6
    }

    private static func normalize(_ s: String) -> String {
        let punctuation = "，。！？；：、,.!?;:…—·\"“”‘’（）()-_'’"
        return String(s.lowercased().unicodeScalars.filter {
            !punctuation.unicodeScalars.contains($0) && !$0.properties.isWhitespace
        })
    }

    // MARK: - r88 QA clock injection

    /// 仅 QA：真实时钟；持续注入声音活动 20s，之后停 6s 自动提交。
    func qaStartContinuousAnswer(duration: TimeInterval = 20, seconds: @escaping (Double) -> Void = { _ in }) {
        dead = false
        stopClock()
        hideConfirm(notify: true)
        if !vad.isRecording { vad.startRecording(rounds: 1, minGate: false) }
        finals = ["QA continuous speech"]
        partial = ""; lastPartialSeen = ""
        clock.beginAnswering(now: Self.now())
        answerStart = clock.answerStart
        vad.freezeNoiseCalibration = true
        setPhase(.speaking)
        startClock()
        Task { @MainActor [weak self] in
            let steps = max(1, Int(duration / 0.25))
            for i in 0...steps {
                guard let self, !self.dead, self.phase == .speaking else { return }
                self.clock.noteVoice(now: Self.now())
                seconds(Double(i) * 0.25)
                NSLog("PP_R88_VOICE src=vad at=\(Int(self.clock.lastVoiceAt)) qa=1")
                if i == steps { break }
                try? await Task.sleep(nanoseconds: 250_000_000)
            }
        }
    }
}
