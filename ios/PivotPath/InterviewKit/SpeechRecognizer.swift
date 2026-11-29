// SpeechRecognizer.swift — 端侧识别（v3.9.5 版本路由双轨）。
//
// 路由纪律（用户拍板：检测系统版本给出对应代码路径，最大化端侧 ASR 性能）：
//   iOS 26+  → SpeechAnalyzer/SpeechTranscriber（纯端侧大模型：长音频、低延迟、
//              zh 模型未装不自动下载、静默回落）—— 见 AnalyzerASR.swift；
//   iOS 25-  → SFSpeechRecognizer 分段长答（现状轨，真机可靠）；
//   两轨共同的运行期防护：识别任务连续 4 次无果而终（模拟器常见
//              kLSRErrorDomain Code=300 / isAvailable=false——苹果官方示例即声明
//              "The sample app doesn't run in Simulator"）→ 停止重启风暴、标记
//              unavailable；语音判停（VAD）不受影响，UI 层转打字补答；
//   Mac Catalyst：Speech 框架不可用 → 桩实现（文本轨兜底，永不崩溃）。
//
// v3.5 语义保留：VADKit 单 tap 喂流（onFrame → feed）；partial/final 双回调，
// final 是 FlowEngine 收束文本的组成部分。
import AVFoundation
import Foundation

#if canImport(Speech) && !targetEnvironment(macCatalyst)
import Speech

/// iOS 26 端侧轨接入协议（类型擦除，v3.9.8 编译修复）：AnalyzerASR 仅 iOS 26+ 可用，
/// 而宿主 SpeechRecognizer 部署目标 iOS 17——存储属性直接持有 AnalyzerASR 类型会
/// 编译失败（'AnalyzerASR' is only available in iOS 26.0 or newer）。
/// 经本协议间接持有即可兼容：26 轨在 warmUp 运行期装配；旧 Xcode 无 SpeechAnalyzer
/// 框架时自动编译为 nil，静默回落 SFSpeech 轨。
@MainActor
protocol AnalyzerTrack: AnyObject {
    func startSegments()
    func stopSegments()
    func feed(_ buffer: AVAudioPCMBuffer)
    func kill()
}

@MainActor
final class SpeechRecognizer: ObservableObject {
    @Published var transcript = ""
    @Published var permissionDenied = false
    @Published private(set) var unavailable = false   // v3.9.5：此环境端侧识别不可用（模拟器常见）
    @Published private(set) var engineLabel = L10n("Detecting") // v3.9.5：路由结果（UI 徽标）

    var onPartial: ((String) -> Void)?
    var onFinal: ((String) -> Void)?

    private var analyzer: (any AnalyzerTrack)?   // iOS 26 轨（类型擦除接入，warmUp 运行期装配）
    private var recognizer: SFSpeechRecognizer?   // 旧系统轨
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var task: SFSpeechRecognitionTask?
    private var segmentGen = 0
    private var segmentText = ""   // v5.0.6：当前段已识别文本（段结束/重启前必须落定，防丢字）
    private var active = false
    private var errorRun = 0 // SFSpeech 轨连续失败计数（风暴防护）
    private let localeID: String
    // v4.5 P-02：随记轨强制端侧（requiresOnDeviceRecognition=true——你的语音只在手机上转成文字）；
    // 面试轨保持混合模式（旧口径——端上有字数限制，混合更稳）。默认 false = 面试轨不动。
    private let forceOnDevice: Bool

    init(locale: String = LocalizationManager.shared.language.speechLocaleID, onDeviceOnly: Bool = false) {
        localeID = locale
        forceOnDevice = onDeviceOnly
        recognizer = SFSpeechRecognizer(locale: Locale(identifier: locale))
    }

    /// 权限预检（进面试间之前完成两个弹窗——评审报告评分诚实规则）
    nonisolated static func requestPermission() async -> Bool {
        let sessionGranted = await withCheckedContinuation { c in
            AVAudioSession.sharedInstance().requestRecordPermission { c.resume(returning: $0) }
        }
        guard sessionGranted else { return false }
        let speechGranted = await withCheckedContinuation { c in
            SFSpeechRecognizer.requestAuthorization { c.resume(returning: $0 == .authorized) }
        }
        return speechGranted
    }

    var isRunning: Bool { active }

    /// v3.9.5 路由探测（进面试间后、开麦前调一次）：iOS 26 优先装配端侧大模型轨
    func warmUp() async {
        #if canImport(SpeechAnalyzer)
        // SpeechAnalyzer 框架在场（Xcode 26+）：运行期再按系统版本路由
        if #available(iOS 26.0, *) {
            if let a = await AnalyzerASR.make(locale: Locale(identifier: localeID)) {
                analyzer = a
                a.onPartial = { [weak self] p in
                    guard let self else { return }
                    self.transcript = p
                    self.onPartial?(p)
                }
                a.onFinal = { [weak self] t in
                    self?.onFinal?(t)
                }
                engineLabel = L10n("IOS 26 client-side engine") // v4.5 口径：用户面徽标（06 §2「大模型」禁用词——引擎表述）
                return
            }
        }
        #endif
        // 旧系统轨 / 26 轨装不上（或本 Xcode 无 SpeechAnalyzer 框架）：SFSpeech 兜底（真机可靠；模拟器多在运行期失败 → unavailable）
        if recognizer == nil {
            unavailable = true
            engineLabel = L10n("End-to-end identification is not available")
        } else {
            engineLabel = L10n("System identification")
        }
    }

    /// 开始分段识别（FlowEngine.armAnswer 调用；analyzer 轨=开闸，SFSpeech 轨=分段启动）
    func startSegments() {
        active = true
        if let a = analyzer {
            a.startSegments()
            return
        }
        beginSegment()
    }

    /// 停止识别（FlowEngine.finalize/kill 调用）
    func stopSegments() {
        // v5.0.6：停之前把当前段 partial 落定——否则 30 字左右一次分段重启/停止会丢前半段
        commitSegmentText()
        active = false
        segmentGen += 1
        request?.endAudio()
        task?.cancel()
        task = nil
        analyzer?.stopSegments()
    }

    /// 把当前段未 final 的文本作为 final 回调出去（幂等）。
    private func commitSegmentText() {
        let t = segmentText
        segmentText = ""
        if !t.isEmpty { onFinal?(t) }
    }

    /// 离场收场（视图 teardown 调用）：analyzer 会话结束释放端侧模型资源
    func shutdown() {
        stopSegments()
        analyzer?.kill()
        analyzer = nil
    }

    /// VADKit.onFrame 喂流（同一 tap，双消费者）
    func feed(_ buffer: AVAudioPCMBuffer) {
        if let a = analyzer {
            a.feed(buffer)
            return
        }
        request?.append(buffer)
    }

    private func beginSegment() {
        guard active, !unavailable else { return }
        commitSegmentText()   // v5.0.6：上一段若因错误/重启没走 final，先把已识别文字交给上层
        segmentGen += 1
        let gen = segmentGen
        task?.cancel()
        request?.endAudio()
        let req = SFSpeechAudioBufferRecognitionRequest()
        req.shouldReportPartialResults = true
        if recognizer?.supportsOnDeviceRecognition == true {
            // v4.5 P-02：随记轨强制端侧（只在手机上转成文字）；面试轨保持混合（端上有字数限制，混合更稳）
            req.requiresOnDeviceRecognition = forceOnDevice
        }
        request = req
        task = recognizer?.recognitionTask(with: req) { [weak self] result, error in
            Task { @MainActor in
                guard let self, self.segmentGen == gen else { return }
                if let result {
                    self.errorRun = 0
                    let text = result.bestTranscription.formattedString
                    self.segmentText = text
                    self.transcript = text
                    self.onPartial?(text)
                    if result.isFinal, !text.isEmpty {
                        self.segmentText = ""
                        self.onFinal?(text)
                    }
                }
                if error != nil {
                    // v5.0.6：分段因错误中断时，先提交本段已识别文字，避免前半段消失
                    self.commitSegmentText()
                    // 风暴防护：连续 4 段无果而终 = 此环境识别服务不可用（模拟器 kLSR 常见）
                    // ——停重启、标记 unavailable，语音判停照常、UI 转打字补答
                    self.errorRun += 1
                    if self.errorRun >= 4 {
                        self.unavailable = true
                        self.active = false
                        self.engineLabel = L10n("End-to-end identification is not available")
                        return
                    }
                }
                if error != nil || (result?.isFinal ?? false) {
                    if self.active, !self.unavailable, self.segmentGen == gen {
                        self.beginSegment() // 段结束自动续听（长答不断流）
                    }
                }
            }
        }
    }
}

#else
// Mac Catalyst 桩：Speech 不可用——文本轨兜底（评测维度按"无音频凭据"诚实跳过）
@MainActor
final class SpeechRecognizer: ObservableObject {
    @Published var transcript = ""
    @Published var permissionDenied = true
    @Published private(set) var unavailable = true
    @Published private(set) var engineLabel = L10n("Not supported on this platform")

    var onPartial: ((String) -> Void)?
    var onFinal: ((String) -> Void)?

    init(locale: String = LocalizationManager.shared.language.speechLocaleID, onDeviceOnly: Bool = false) {} // v4.5 P-02：随记轨同签名（Mac 桩恒不可用）

    nonisolated static func requestPermission() async -> Bool { false }
    func warmUp() async {}
    func startSegments() {}
    func stopSegments() { permissionDenied = true }
    func shutdown() {}
    func feed(_ buffer: AVAudioPCMBuffer) {}
    var isRunning: Bool { false }
}
#endif
