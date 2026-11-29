// AudioLifecycle.swift — v4.4.1 D0-2（Bug2）：App 级音频生命周期三件套。
//
// 病灶（QA 深度报告）：三态锁屏（TTS 播报中 / 答题录音中 / 静默判停窗）解锁后面试舱无响应。
// 根因链：锁屏/来电触发系统 interruption，AVAudioSession 被静默改变 → VAD tap 停帧、
// TTS 播放器停走、ASR 识别段断流 → FlowEngine 相位机永不推进（无帧即无 tick）。
// 三件套（05 任务书 D0-2）：
//   ① App 级 scenePhase 协调器（RootTabView onChange 桥接本单例；active → 会话重激活 + 按相位恢复）
//   ② AVAudioSession.interruptionNotification（.began → 挂起；.ended + .shouldResume → 重激活恢复）
//   ③ mediaServicesWereReset → 引擎重建兜底（媒体服务重启后一切引擎对象作废）
// 挂起策略与 UIBackgroundModes:audio（Info.plist 既有）相容：后台态不停播——TTS 自有音频
// 令系统保活；仅作答无关期（aiSpeaking）暂停 ASR 段省电。真正必须恢复的时刻 = 回前台/解锁。
import AVFoundation
import SwiftUI

@MainActor
final class AudioLifecycle {
    static let shared = AudioLifecycle()

    enum Event {
        case suspend      // interruption .began / 后台作答无关期
        case resume       // scenePhase active / interruption .ended + shouldResume
        case mediaReset   // mediaServicesWereReset：引擎对象全作废，重建
    }

    /// 注册方（面试舱等持音频引擎的视图）。key 固定字符串；重复注册覆盖。
    private var handlers: [String: (Event) -> Void] = [:]
    private var wired = false
    private var lastPhase: ScenePhase = .inactive

    func register(_ key: String, _ handler: @escaping (Event) -> Void) {
        handlers[key] = handler
        activate()
    }

    func unregister(_ key: String) {
        handlers[key] = nil
    }

    private func emit(_ e: Event) {
        for h in handlers.values { h(e) }
    }

    /// App 桥接（RootTabView `.onChange(of: scenePhase)` 调用；幂等防抖）。
    /// background 不广播挂起（UIBackgroundModes:audio 下 TTS 播报属合法后台音频，
    /// 停播会打断设计内的锁屏听题）；恢复广播在 active——解锁/回前台即自愈入口。
    func scenePhase(_ phase: ScenePhase) {
        guard phase != lastPhase else { return }
        lastPhase = phase
        if phase == .active { emit(.resume) }
    }

    /// 安装系统通知观察者（幂等；首个 register 时自动安装）。
    private func activate() {
        guard !wired else { return }
        wired = true
        let nc = NotificationCenter.default
        nc.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: .main) { [weak self] note in
            Task { @MainActor in
                guard let self else { return }
                let ty = (note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt)
                    .flatMap(AVAudioSession.InterruptionType.init(rawValue:))
                let opts = (note.userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt)
                    .flatMap(AVAudioSession.InterruptionOptions.init(rawValue:))
                switch ty {
                case .began:
                    self.emit(.suspend)
                case .ended where opts?.contains(.shouldResume) == true:
                    self.emit(.resume)
                default:
                    break // .ended 无 shouldResume：交由 scenePhase active 兜底恢复
                }
            }
        }
        nc.addObserver(forName: AVAudioSession.mediaServicesWereResetNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in
                self?.emit(.mediaReset)
            }
        }
    }
}
