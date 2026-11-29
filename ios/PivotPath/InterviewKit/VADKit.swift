// VADKit.swift — coldstart CaptureKit（audio.js beta3.4-3.7）的 iOS 端侧移植。
//
// 单一麦克风 tap 双消费者：VAD 数字信号 + SFSpeechRecognizer 喂流（onFrame 回调）。
// 核心机制（参数与 server catalog.vad 同源，coldstart 实测值）：
//   自适应门限 thresh = clamp(底噪×noiseMult, threshMin, threshMax)——底噪 EMA 只在静音帧回灌
//   （开麦前 40 帧无条件标定）；说话帧绝不污染门限。
//   起音确证：持续 ≥ bargeInSustainMs 高于门限才算真开口（咳嗽/回声瞬态拒之门外）。
//   两轮静音判停：第 1 轮走 firstRoundMs 静默展期（不播声音）；收尾语命中（closingFast）
//   直接用收缩窗。第 2 轮静音 → onAutoStop。
//   ASL partial 第二路"正在说话"信号：asrLiveUntil 窗内一切判停冻结（VAD 漏检兜底）。
//   fillerBoost：填充音播放期门限 ×2.2 且底噪停灌（AEC 残漏进不了门，回声不抬门限）。
//   填充音题尾回声窗：TTS 收流后 tailEchoMs 内忽略确证（防自己尾音触发抢话）。
//   observe 模式：非录音期 VAD 存活（ai_speaking 抢话观察）。
//   markSpeech：外部证据（ASR partial）与 VAD 同权——开口补全 + 静音计时重算。
import AVFoundation
import Foundation
import QuartzCore

final class VADKit: ObservableObject {
    // 参数（catalog.vad 投影 + 耐心滑轨覆盖 silenceMs/nudgeStartMs）
    struct Params {
        var silenceMs: Int = 2500          // 判停静音（第 2 轮）
        var firstRoundMs: Int = 2500       // 第 1 轮静默展期（v3.9.15：3600→2500，配合滑轨上限 5s——最坏两轮 7.5s 内收口）
        var closingSilenceMs: Int = 2000   // 收尾语命中后的收缩窗
        var rounds: Int = 2                // 静音判停轮数
        var minAnswerMs: Int = 8000        // 短于此跳过识别（防咳嗽误触发）
        var bargeInSustainMs: Int = 350     // 起音确证窗
        var noiseMult: Double = 2.2        // 门限 = 底噪 × 2.2
        var threshMin: Double = 0.0045     // clamp 下界
        var threshMax: Double = 0.035      // clamp 上界
        var maxAnswerSec: Double = 90      // 硬顶（v3.9.15：180→90——旧行为噪音环境静默收不了轮次时干等 3 分钟，用户实测体感“还在等”的根源）
        var asrLiveMs: Double = 1500       // ASR partial 新鲜度窗
        var fillerBoostMult: Double = 2.2  // 填充音期门限抬升
        var tailEchoMs: Double = 100       // TTS 收流后仅音频管线排空
    }

    var params = Params()
    /// r84：FlowEngine 接管 waiting/answering 计时后，VAD 只提供起音/电平，不再自己判停。
    var silenceDetectionEnabled = true
    /// r84：answering 期间冻结底噪/门限校准。
    var freezeNoiseCalibration = false

    // 信号出口
    var onFrame: ((AVAudioPCMBuffer) -> Void)?     // 消费者：SpeechRecognizer 喂识别
    var onVADStart: (() -> Void)?                  // 确证出声（一次起音一次回调）
    var onVADSilence: (() -> Void)?                // 出声段结束
    var onVoiceActivity: (() -> Void)?             // r84 持续语音活动（每 250ms 最多一次）
    var onSilenceRound: ((Int) -> Bool)?                      // 静音轮次（返回 false = 本轮不计数：口语太短宽限）
    var onAutoStop: ((Bool) -> Void)?              // 判停（hadSpeech）
    var onLevel: ((Double) -> Void)?                // 电平（0-1，UI 展示）

    // 状态（只读观察）
    private(set) var isRecording = false
    private(set) var isObserving = false
    private(set) var micOn = false
    private(set) var spokenMs: Double = 0

    // 引擎与 tap（单 tap：本类独占，喂给 onFrame 消费者）
    private let engine = AVAudioEngine()
    private var generation = 0

    // VAD 内部状态
    private var noiseFloor: Double = 0.006
    private var speechThresh: Double = 0.015
    private var calibFrames = 0
    private var speechRunStart: Double?      // 当前连续出声段起点（确证窗用）
    private var speechSince: Double?         // 确证后的说话起点
    private(set) var lastSpeechRunMs: Double = 0 // r84 最近一次连续出声时长
    private(set) var lastSpeechEndedAt: Double = 0
    private var silenceSince: Double?
    private var roundsUsed = 0
    private var minGate = true               // false = 单轮快速收束（复活倾听）
    private var closingFast = false
    private var curRounds = 2
    private var fillerBoost = false
    // r72 §9.1：TTS/填充音播放期硬静音 ASR（不喂 SpeechRecognizer）；VAD 仍可抢话。
    private var asrMuted = false
    private var asrLiveUntil: Double = 0
    private var lastFrameAt: Double = 0
    private var lastTtsEndAt: Double = 0     // TTS 收流时刻（题尾回声窗）
    private var lastVoiceActivityCallbackAt: Double = 0

    private static func now() -> Double {
        CACurrentMediaTime() * 1000
    }

    // MARK: - 麦克风生命周期

    /// 开麦（权限在更上层已请求过；此处只装配 tap）
    func startMic() throws {
        guard !micOn else { return }
        let session = AVAudioSession.sharedInstance()
        #if os(iOS) && !targetEnvironment(macCatalyst)
        try session.setCategory(.playAndRecord, mode: .voiceChat, options: [.duckOthers, .defaultToSpeaker])
        try session.setActive(true, options: .notifyOthersOnDeactivation)
        #endif
        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        let gen = generation + 1
        generation = gen
        input.installTap(onBus: 0, bufferSize: 2048, format: format) { [weak self] buffer, _ in
            guard let self, self.generation == gen else { return }
            self.handleFrame(buffer)
        }
        engine.prepare()
        try engine.start()
        micOn = true
        calibFrames = 0 // 每次开麦重新标定底噪
    }

    func stopMic() {
        asrMuted = false
        generation += 1
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
        micOn = false
        resetRunState()
    }

    // MARK: - v4.4.1 D0-2（Bug2）生命周期三件套

    /// 会话自愈（解锁/回前台/mediaServicesWereReset 调用）：
    /// engine 仍在跑 → 幂等空操作；已死（锁屏被系统停掉/媒体服务重启）→ 先洗后重建。
    /// tap 由 generation 门牌防僵尸回调；setCategory+setActive 重占 audio focus。
    func ensureMic() {
        if micOn && engine.isRunning { return }
        stopMic()
        try? startMic()
    }

    /// 提示 TTS 已收流（题尾回声窗起点——coldstart probe.lastTtsAt 同源）
    func noteTTSEnded() {
        lastTtsEndAt = Self.now()
    }

    /// r72 §9.1：TTS/填充音期间硬静音 ASR（麦克风 tap 仍跑 VAD，但不喂识别）。
    func setASRMuted(_ muted: Bool) {
        asrMuted = muted
    }

    // MARK: - 录音/观察相位

    func startRecording(rounds: Int, minGate: Bool) {
        curRounds = max(1, rounds)
        self.minGate = minGate
        roundsUsed = 0
        spokenMs = 0
        speechSince = nil
        silenceSince = nil
        speechRunStart = nil
        lastSpeechRunMs = 0
        lastSpeechEndedAt = 0
        closingFast = false
        isRecording = true
    }

    func stopRecording() {
        isRecording = false
    }

    func setObserve(_ on: Bool) {
        isObserving = on
    }

    func resetRounds() {
        roundsUsed = 0
        speechSince = nil
        silenceSince = nil
    }

    /// 收尾语命中：窗收缩 + 第 1 轮也走快速窗
    func setClosingFast() {
        closingFast = true
    }

    func setFillerBusy(_ on: Bool) {
        fillerBoost = on
    }

    // MARK: - 外部"正在说话"证据（与 VAD 同权）

    /// ASR partial 新鲜度续期（判停冻结）
    func notifyASRLive() {
        asrLiveUntil = Self.now() + params.asrLiveMs
    }

    /// 外部确证正在说话（探针/复活窗）：开口补全 + 静音计时重算（beta3.7 markSpeech 同源）
    func markSpeech(provenMs: Double) {
        let t = Self.now()
        asrLiveUntil = t + params.asrLiveMs
        if speechSince == nil {
            speechSince = t
            silenceSince = nil
            if isRecording {
                spokenMs += min(3000, provenMs)
            }
            onVADStart?()
        } else {
            silenceSince = t
            if isRecording {
                spokenMs += min(1500, provenMs)
            }
        }
    }

    // MARK: - 帧处理（VAD 全量逻辑；主线程串行）

    private func handleFrame(_ buffer: AVAudioPCMBuffer) {
        let rms = Self.rmsOf(buffer)
        // 先喂消费者（识别/录音），再跑 VAD
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            if !self.asrMuted { self.onFrame?(buffer) }
            self.process(rms: rms)
        }
    }

    private func process(rms: Double) {
        let t = Self.now()
        let dt = lastFrameAt > 0 ? min(400, t - lastFrameAt) : 0
        lastFrameAt = t
        guard isRecording || isObserving else { return }
        onLevel?(min(1, rms * 4))

        let effThresh = fillerBoost
            ? min(params.threshMax * 1.5, speechThresh * params.fillerBoostMult)
            : speechThresh

        if rms > effThresh {
            if t - lastVoiceActivityCallbackAt >= 250 {
                lastVoiceActivityCallbackAt = t
                onVoiceActivity?()
            }
            if speechRunStart == nil { speechRunStart = t }
            if let run = speechRunStart, t - run >= Double(params.bargeInSustainMs) {
                if speechSince == nil {
                    speechSince = run // 确证回溯到段起点（coldstart 同源）
                    silenceSince = nil
                    onVADStart?()
                } else {
                    silenceSince = nil
                }
            }
            if speechSince != nil, isRecording {
                spokenMs += dt
            }
        } else {
            // 静音帧：回灌底噪 EMA（说话帧绝不污染；填充音期/answering 停灌防自锁）
            if !fillerBoost && !freezeNoiseCalibration {
                if calibFrames < 40 {
                    calibFrames += 1
                    noiseFloor = noiseFloor * 0.8 + rms * 0.2
                } else {
                    noiseFloor = noiseFloor * 0.98 + rms * 0.02
                }
                speechThresh = max(params.threshMin, min(params.threshMax, noiseFloor * params.noiseMult))
            }
            if speechRunStart != nil, speechSince != nil {
                lastSpeechRunMs = max(0, t - (speechSince ?? t))
                lastSpeechEndedAt = t
            }
            speechRunStart = nil
            if speechSince != nil {
                if silenceSince == nil {
                    silenceSince = t
                    onVADSilence?()
                }
                guard isRecording, silenceDetectionEnabled else { return }
                let asrLive = t < asrLiveUntil
                let roundWindow = (roundsUsed == 0 && !closingFast)
                    ? Double(params.firstRoundMs) : Double(closingFast && roundsUsed == 0 ? params.closingSilenceMs : params.silenceMs)
                let roundsActive = isRecording && curRounds > 1
                let gateOk = roundsActive || !minGate || (t - (speechSince ?? t)) >= Double(params.minAnswerMs)
                if !asrLive, (t - (silenceSince ?? t)) >= roundWindow, gateOk {
                    if roundsActive, roundsUsed < curRounds - 1 {
                        let n = roundsUsed + 1
                        let counted = onSilenceRound?(n) ?? true
                        silenceSince = t // 下一轮的静音窗重新起算
                        if counted { roundsUsed += 1 }
                    } else {
                        stopRecording()
                        onAutoStop?(speechSince != nil)
                    }
                }
            }
        }
        // 硬顶（r84 由 FlowEngine answering 计时接管）
        if silenceDetectionEnabled, isRecording, spokenMs > 0, spokenMs >= params.maxAnswerSec * 1000 {
            stopRecording()
            onAutoStop?(speechSince != nil)
        }
    }

    // MARK: - 工具

    private static func rmsOf(_ buffer: AVAudioPCMBuffer) -> Double {
        guard let ch = buffer.floatChannelData?[0] else { return 0 }
        let n = Int(buffer.frameLength)
        guard n > 0 else { return 0 }
        var sum: Float = 0
        for i in 0..<n { sum += ch[i] * ch[i] }
        return Double((sum / Float(n)).squareRoot())
    }

    private func resetRunState() {
        speechSince = nil
        silenceSince = nil
        speechRunStart = nil
        lastSpeechRunMs = 0
        lastSpeechEndedAt = 0
        spokenMs = 0
        roundsUsed = 0
        asrLiveUntil = 0
    }

    /// 当前连续出声时长（VAD 确证后）；answering 双条件用。
    var currentSpeechRunMs: Double {
        guard let run = speechRunStart else { return 0 }
        return max(0, Self.now() - run)
    }

    /// 题尾回声窗是否仍在（防 TTS 尾音触发抢话）
    var inTailEchoWindow: Bool {
        lastTtsEndAt > 0 && Self.now() - lastTtsEndAt < params.tailEchoMs
    }
}
