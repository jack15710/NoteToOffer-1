// TTSTriplePlayer.swift — TTS 三件套播放器（wav 主时钟 + tl 时间轴驱动 A7 换帧）。
//
// 协议（服务端 /api/interview/audio/{key}.wav|.vis|.tl）：
//   wav = 8k mono PCM 音频；tl = timeline v1 {duration_ms, events[{t_ms,frame,cmd,fade_ms}], idle}
//   A7 包：底图 + 7 张嘴部关键帧整图换帧（kf01 闭合基准；未知帧 id 保持当前帧容错）
import AVFoundation
import SwiftUI

@MainActor
final class TTSTriplePlayer: NSObject, ObservableObject, AVAudioPlayerDelegate {
    @Published var isPlaying = false
    @Published var currentFrame = "kf01"

    private var player: AVAudioPlayer?
    private var timeline: LipTimeline?
    private var display: Timer?
    private var evIdx = 0
    private var idleAnchor: Double = 0
    private var idleStep: Double = 0.9

    // 回调给头像层
    var onFrame: ((String) -> Void)?
    var onDone: (() -> Void)?   // v3.5：播完回调（FlowEngine.aiDone 的触发源）

    func play(wavURL: URL, timeline: LipTimeline?) {
        stop()
        self.timeline = timeline
        evIdx = 0
        idleAnchor = 0
        idleStep = max(0.12, Double(timeline?.idle?.step_ms ?? 900) / 1000)
        do {
            #if os(iOS) && !targetEnvironment(macCatalyst)
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.playback, mode: .default)
            try session.setActive(true)
            #endif
            player = try AVAudioPlayer(contentsOf: wavURL)
            player?.delegate = self
            player?.play()
            isPlaying = true
            display = Timer.scheduledTimer(withTimeInterval: 1.0 / 30.0, repeats: true) { [weak self] _ in
                Task { @MainActor in self?.tick() }
            }
        } catch {
            isPlaying = false
        }
    }

    private func tick() {
        guard let player, let tl = timeline, player.isPlaying else { return }
        let t = player.currentTime
        // 游标推进（正反皆可）
        while evIdx + 1 < tl.events.count, Double(tl.events[evIdx + 1].t_ms) / 1000 <= t { evIdx += 1 }
        while evIdx > 0, Double(tl.events[evIdx].t_ms) / 1000 > t { evIdx -= 1 }
        guard evIdx < tl.events.count else { return }
        let ev = tl.events[evIdx]
        var frame = currentFrame
        if ev.cmd == "idle" {
            idleAnchor = Double(ev.t_ms) / 1000
            if let loop = tl.idle?.loop, !loop.isEmpty {
                let k = Int(max(0, t - idleAnchor) / idleStep) % loop.count
                frame = loop[k]
            }
        } else if let f = ev.frame {
            frame = f
        }
        if frame != currentFrame {
            currentFrame = frame
            onFrame?(frame)
        }
    }

    func stop() {
        display?.invalidate()
        display = nil
        player?.stop()
        player = nil
        isPlaying = false
        if currentFrame != "kf01" {
            currentFrame = "kf01"
            onFrame?("kf01")
        }
    }

    // MARK: - v4.4.1 D0-2（Bug2）生命周期三件套：挂起/恢复（锁屏与来电不冻结）

    /// 挂起（interruption .began）：停 30fps 换帧定时器 + 暂停播放（保留位置，不重置状态）。
    /// 不用 stop()——stop 会杀播放位置与 onDone 语义，解锁后无法续播。
    func pauseForInterruption() {
        display?.invalidate()
        display = nil
        player?.pause()
    }

    /// 恢复（解锁/回前台/interruption .ended+.shouldResume）：从暂停位置续播 + 重建换帧定时器。
    func resumeFromInterruption() {
        guard isPlaying, player != nil else { return }
        _ = player?.play() // AVAudioPlayer.play() 自暂停位置续播
        if display == nil {
            display = Timer.scheduledTimer(withTimeInterval: 1.0 / 30.0, repeats: true) { [weak self] _ in
                Task { @MainActor in self?.tick() }
            }
        }
    }

    nonisolated func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        Task { @MainActor in
            self.stop()
            self.onDone?()
        }
    }
}
