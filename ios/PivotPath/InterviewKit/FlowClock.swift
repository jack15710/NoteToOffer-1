// FlowClock.swift — r88 面试单时钟核心（纯逻辑，无副作用；可用 swiftc 独立验证）。
//
// 唯一状态：waiting / speaking；唯一输入：noteVoice/noteASR（证据）与 step(now:)（0.25s tick）。
// 推进只看 silence = now − lastVoiceAt：
//   waiting：15s 提醒 · 25s 三选一（剩余秒 = 35 − silence 推导）· 35s 结束；证据 → answering
//   answering：命中结束短语 → 静音 ≥2s 提交；否则 ≥6s 提交；elapsed ≥120s 硬顶提交
import Foundation

struct FlowClock {
    enum Phase { case waiting, speaking }
    enum Cmd: Equatable {
        case none
        case enterAnswering
        case nudge
        case showConfirm(remainingSec: Int)
        case updateConfirm(remainingSec: Int)
        case endWait
        case submit(reason: String)
    }

    struct Params {
        var nudgeMs = 15000.0
        var confirmMs = 25000.0
        var forceEndMs = 35000.0
        var answerEndMs = 6000.0
        var finishSilenceMs = 2000.0
        var maxAnswerMs = 120_000.0
    }

    private(set) var phase: Phase = .waiting
    private(set) var lastVoiceAt: Double = 0
    private(set) var answerStart: Double = 0
    private(set) var finishArmed = false
    private(set) var nudged = false
    private(set) var confirmVisible = false
    private(set) var asrTextAt: Double = 0
    var asrHealthy = false
    private var voiceSeen = false
    private var lastConfirmSec = -1

    /// 进入 waiting（TTS 播完）。lastVoiceAt 重锚定到 now。
    mutating func beginWindow(now: Double) {
        phase = .waiting
        lastVoiceAt = now
        answerStart = 0
        finishArmed = false
        nudged = false
        confirmVisible = false
        voiceSeen = false
        asrTextAt = 0
        lastConfirmSec = -1
    }

    /// 进入 answering（证据触发或"继续本题"带缓存）。清文本是调用方的事；时钟只重锚定。
    mutating func beginAnswering(now: Double) {
        phase = .speaking
        lastVoiceAt = now
        answerStart = now
        finishArmed = false
        confirmVisible = false
        voiceSeen = false
        lastConfirmSec = -1
    }

    /// 「继续本题」：重置 waiting 窗口（等价于回到 15/25/35 起点），已转写文本保留。
    mutating func continueWindow(now: Double) {
        phase = .waiting
        lastVoiceAt = now
        nudged = false
        confirmVisible = false
        voiceSeen = false
        lastConfirmSec = -1
    }

    /// r89：自播 TTS（题目/提醒）开始/结束时重置静音测量——
    /// TTS 自己的声音不算证据，也不把旧静音累计进新窗口。
    mutating func reanchorSilence(now: Double) {
        lastVoiceAt = now
        voiceSeen = false
    }

    /// 仅收起确认条（显示态），不动计时。
    mutating func dismissConfirm() {
        confirmVisible = false
        lastConfirmSec = -1
    }

    mutating func noteVoice(now: Double) {
        if now > lastVoiceAt { lastVoiceAt = now }
        voiceSeen = true
    }

    mutating func noteASR(now: Double) {
        asrTextAt = now
        noteVoice(now: now)
    }

    mutating func armFinish(_ on: Bool) { finishArmed = on }

    /// 每步返回一条命令；无副作用推进。evidence 在 waiting 相位统一转 answering。
    mutating func step(now: Double, p: Params) -> Cmd {
        let sawVoice = voiceSeen
        voiceSeen = false
        switch phase {
        case .waiting:
            if sawVoice { return .enterAnswering }
            let silence = now - lastVoiceAt
            if !confirmVisible {
                if silence >= p.forceEndMs { return .endWait }
                if silence >= p.confirmMs {
                    confirmVisible = true
                    let remaining = max(0, Int(ceil((p.forceEndMs - silence) / 1000)))
                    lastConfirmSec = remaining
                    return .showConfirm(remainingSec: remaining)
                }
                if !nudged, silence >= p.nudgeMs {
                    nudged = true
                    return .nudge
                }
            } else {
                if silence >= p.forceEndMs { return .endWait }
                let remaining = max(0, Int(ceil((p.forceEndMs - silence) / 1000)))
                if remaining != lastConfirmSec {
                    lastConfirmSec = remaining
                    return .updateConfirm(remainingSec: remaining)
                }
            }
            return .none
        case .speaking:
            let silence = now - lastVoiceAt
            if silence >= (finishArmed ? p.finishSilenceMs : p.answerEndMs) {
                return .submit(reason: finishArmed ? "closing_hard" : "auto_round2")
            }
            if now - answerStart >= p.maxAnswerMs { return .submit(reason: "hard_cap") }
            return .none
        }
    }
}
