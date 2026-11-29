// QuestionVoice.swift — v3.9 端侧出题语音（工作流 iv_tts 节点选「端侧」条目时的 App 本地轨道）。
//
// 语义：运营后台把「出题语音」节点绑到端侧条目后，服务端不再合成/下发三件套
// （catalog tts.question_track == "client"），App 用 AVSpeechSynthesizer 现场合成
// 题目播报——零网络、零账单（产品形态：端侧零成本；与填充音同源策略）。
// 服务端三件套缺失（云合成失败省略 audio 键）时同样兜底到本地——面试间永不黑洞。
// 口型：AVSpeechSynthesizer 无振幅可取，帧交替模拟说话感（与 FillerVoice 同策略）。
// onDone 只在自然播完（didFinish）触发——抢话 stop/重听 stop 不触发（判停交给状态机）。
//
// v3.12.0（PRD FR-B）：声学参数改走 IVVoiceProfile（一处定义两处消费）——
//   · 音色：用户选了音色用之（兑底 zh-CN 系统声），否则系统 zh-CN 默认声（与现状一致）；
//   · 语速：0.8 ×（customized ? 用户倍率 : 人格倍率）clamp [0.35, 1.0]——v3.11.0 端侧实际
//     未应用人格参数（speak 无参调用），本包补齐链路；默认人格（1.0）行为与 v3.11.0 逐字一致；
//   · 音调：customized ? 用户三档 : 人格 ±Hz → 1+Hz/100，clamp [0.5, 2.0]；
//   · 防双重叠加：customized=true 时用户参数覆盖人格参数（不乘叠）。
import AVFoundation
import Foundation

final class QuestionVoice: NSObject, ObservableObject, AVSpeechSynthesizerDelegate {
    private let synth = AVSpeechSynthesizer()
    private var talkTimer: Timer?
    private(set) var isSpeaking = false
    private var doneFired = false
    // 当前 utterance 身份标记：speak() 里 stop() 触发的旧 utterance didCancel 若迟于
    // 新状态设置执行，会把新播报的 isSpeaking/口型清掉 → 0.6s 兜底提前 fireDone →
    // 题目未念完就开答（题面 TTS 混入作答转写）。delegate 一律校验身份。
    private var currentUtterance: AVSpeechUtterance?

    /// onTalking(Bool)：开始/结束播报（口型动画开关）
    var onTalking: ((Bool) -> Void)?
    /// onTalkingFlip(Bool)：播报中口型帧交替（0.16s 节拍）
    var onTalkingFlip: ((Bool) -> Void)?
    /// onDone：自然播完回调（题尾回声窗起点 + 正常开答；抢话路径已自行开答，此处幂等）
    var onDone: (() -> Void)?

    override init() {
        super.init()
        synth.delegate = self
    }

    /// 合成题目文本（persona：人格声学参数——customized=false 时生效，customized=true 被用户参数覆盖）
    /// r72：language 来自会话 question_language/回退；en 用英文女声，catalog tts.voice_en 优先于本地默认。
    func speak(_ text: String, persona: IVPersonaVoice = .neutral,
               language: InterviewVoiceLanguage = .zh, catalogVoiceEN: String? = nil) {
        stop()
        doneFired = false
        let u = AVSpeechUtterance(string: text)
        let profile = IVVoiceProfile.load()
        u.voice = profile.resolvedVoice(for: language, catalogVoiceEN: catalogVoiceEN)
        if let v = u.voice {
            NSLog("[interview-tts] question lang=\(language.rawValue) voice=\(v.name) [\(v.identifier)]")
        } else {
            NSLog("[interview-tts] question lang=\(language.rawValue) no voice resolved")
        }
        // v3.9.15 基准 0.5→0.8（用户实测反馈太慢）；v3.12.0 起叠人格/用户倍率，clamp [0.35, 1.0]
        u.rate = profile.effectiveRate(personaRate: persona.rate)
        u.pitchMultiplier = profile.effectivePitch(personaPitchHz: persona.pitchHz)
        isSpeaking = true
        onTalking?(true)
        startTalkAnimation()
        currentUtterance = u
        synth.speak(u)
        // 合成器没起来（无声卡/静音环境等极端）→ 0.6s 后按播完收口——面试间永不黑洞
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.6) { [weak self] in
            guard let self, !self.isSpeaking, !self.doneFired else { return }
            self.fireDone()
        }
    }

    /// 立即停（抢话 abortTTS / 重听 / 离场；不触发 onDone——判停归状态机）
    func stop() {
        synth.stopSpeaking(at: .immediate)
        currentUtterance = nil
        talkTimer?.invalidate()
        talkTimer = nil
        if isSpeaking {
            isSpeaking = false
            onTalking?(false)
        }
    }

    // MARK: - v4.4.1 D0-2（Bug2）生命周期三件套：合成器挂起/恢复

    /// 挂起（interruption .began）：停口型动画定时器 + 合成器暂停（保留未播完文本）
    func pauseForInterruption() {
        talkTimer?.invalidate()
        talkTimer = nil
        synth.pauseSpeaking(at: .word)
    }

    /// 恢复（解锁/回前台）：续播 + 重建口型动画
    func resumeFromInterruption() {
        guard isSpeaking else { return }
        synth.continueSpeaking()
        startTalkAnimation()
    }

    private func fireDone() {
        guard !doneFired else { return }
        doneFired = true
        onDone?()
    }

    private func startTalkAnimation() {
        var flip = false
        talkTimer?.invalidate()
        talkTimer = Timer.scheduledTimer(withTimeInterval: 0.16, repeats: true) { [weak self] _ in
            guard let self, self.isSpeaking else { return }
            flip.toggle()
            self.onTalkingFlip?(flip)
        }
    }

    // MARK: AVSpeechSynthesizerDelegate

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        guard utterance === currentUtterance else { return }
        currentUtterance = nil
        talkTimer?.invalidate()
        talkTimer = nil
        isSpeaking = false
        onTalking?(false)
        fireDone()
    }

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didCancel utterance: AVSpeechUtterance) {
        // 只处理「当前」utterance 的取消——旧 utterance 的迟到 cancel 不动新播报状态
        guard utterance === currentUtterance else { return }
        currentUtterance = nil
        talkTimer?.invalidate()
        talkTimer = nil
        if isSpeaking {
            isSpeaking = false
            onTalking?(false)
        }
    }
}
