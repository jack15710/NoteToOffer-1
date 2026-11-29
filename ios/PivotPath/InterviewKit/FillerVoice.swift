// FillerVoice.swift — 填充音端侧合成（零成本轨）。
//
// coldstart 用预合成音频（web 可预生成）；iOS 端用 AVSpeechSynthesizer 现场合成
// ——同一台设备、零网络、零账单。台词与 coldstart public.json 同源：
//   nudge_start 「想好了就可以开始说，不着急。」
//   supplement   「好的好的。」（beta3.8：确认句替代疑问句，不误导继续讲）
//   barge_in     「啊，你说，我在听。」
//   revive_ack   「好，你继续补充。」
//   soft_wrap    「时间差不多了，可以收个尾。」
//
// 播放期间：① onTalking/onTalkingFlip 驱动口型动画（AVSpeechSynthesizer 无振幅可取，
// 用口型帧交替模拟"说话感"——coldstart CSS talk 动画的 SwiftUI 等价）；
// ② FlowEngine 置 fillerBusy（VAD 门限抬升 + 回声滤除）。
// Catalyst：AVSpeechSynthesizer 可用（AVFAudio）；zh-CN 嗓音系统齐备。
//
// v3.12.0（PRD FR-B）：声学参数同源读 IVVoiceProfile（与出题语音同一副嗓子——
// 用户选了音色/语速/音调，填充音同样生效）；rate 不再硬编码 0.8 而走同一公式
// 0.8 ×（customized ? 用户倍率 : 人格倍率）；persona 由面试间注入（与出题语音同人格）。
import AVFoundation
import Foundation

final class FillerVoice: NSObject, ObservableObject, AVSpeechSynthesizerDelegate {
    // r84：删填充音；只保留 waiting 提醒一句（TTS）。
    static let texts: [String: String] = [
        "wait_nudge": L10n("You can start when you're ready, no rush."),
    ]

    private let synth = AVSpeechSynthesizer()
    private var talkTimer: Timer?
    private var currentID: String?
    // 当前 utterance 身份标记：play() 里 stop() 触发的旧 utterance didCancel 经
    // DispatchQueue.main.async 延后执行——不校验身份会误清新一次播报的
    // currentID/onDone，导致 didFinish 被 guard 挡掉、FlowEngine.fillerDone 永不回调。
    private var currentUtterance: AVSpeechUtterance?

    /// 人格声学参数（v3.12.0：面试间注入——与出题语音同人格，同一副嗓子说 nudge/收尾）
    var persona: IVPersonaVoice = .neutral
    /// r72：与出题语言同轨（房间注入；填充音和题面同一副嗓子）。
    var questionLanguage: InterviewVoiceLanguage = .zh
    var catalogVoiceEN: String? = nil

    /// onTalking(Bool)：开始/结束说话（口型动画开关）
    var onTalking: ((Bool) -> Void)?
    /// onTalkingFlip(Bool)：说话中口型帧交替（0.16s 节拍）
    var onTalkingFlip: ((Bool) -> Void)?
    /// onDone(id)：播完统一回调（FlowEngine 兜底字幕计时从此起算）
    var onDone: ((String) -> Void)?

    override init() {
        super.init()
        synth.delegate = self
    }

    var isSpeaking: Bool { synth.isSpeaking }

    /// 播一条填充音（fire-and-forget；0ms 出声——端侧无网络往返）
    func play(_ id: String, onDone: ((String) -> Void)?) {
        stop()
        guard let text = Self.texts[id] else { return }
        currentID = id
        let u = AVSpeechUtterance(string: text)
        let profile = IVVoiceProfile.load()
        u.voice = profile.resolvedVoice(for: questionLanguage, catalogVoiceEN: catalogVoiceEN)
        // v3.12.0：同公式（基准 0.8 × 生效倍率，clamp [0.35,1.0]）——不再硬编码 0.8；
        // 未自定义且中性人格时 = 0.8×1.0，与 v3.11.0 填充音行为一致（老用户零变化）
        u.rate = profile.effectiveRate(personaRate: persona.rate)
        u.pitchMultiplier = profile.effectivePitch(personaPitchHz: persona.pitchHz)
        currentUtterance = u
        self.onDone = onDone
        synth.speak(u)
        startTalkAnimation()
    }

    /// 立即冲刷（抢话/收束时盖不掉用户声音——coldstart speak.abort 同源）
    func abort() {
        stop()
    }

    private func stop() {
        synth.stopSpeaking(at: .immediate)
        stopTalkAnimation()
    }

    // MARK: - 口型动画（说话感兜底：帧交替）

    private func startTalkAnimation() {
        onTalking?(true)
        talkTimer?.invalidate()
        var flip = false
        talkTimer = Timer.scheduledTimer(withTimeInterval: 0.16, repeats: true) { [weak self] _ in
            flip.toggle()
            self?.onTalkingFlip?(flip)
        }
    }

    private func stopTalkAnimation() {
        talkTimer?.invalidate()
        talkTimer = nil
        onTalking?(false)
    }

    // MARK: - AVSpeechSynthesizerDelegate

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        DispatchQueue.main.async { [weak self] in
            guard let self, utterance === self.currentUtterance, let id = self.currentID else { return }
            self.currentUtterance = nil
            self.currentID = nil
            self.stopTalkAnimation()
            let cb = self.onDone
            self.onDone = nil
            cb?(id)
        }
    }

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didCancel utterance: AVSpeechUtterance) {
        DispatchQueue.main.async { [weak self] in
            // 只处理「当前」utterance 的取消（abort/stop）——旧 utterance 的迟到 cancel 不动新状态
            guard let self, utterance === self.currentUtterance else { return }
            self.currentUtterance = nil
            self.currentID = nil
            self.stopTalkAnimation()
            self.onDone = nil
        }
    }
}
