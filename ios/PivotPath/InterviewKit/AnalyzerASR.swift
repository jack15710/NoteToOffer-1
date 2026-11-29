// AnalyzerASR.swift — v3.9.5 iOS 26+ 端侧识别轨（SpeechAnalyzer / SpeechTranscriber）。
//
// 产品语义（用户拍板：检测系统版本路由代码路径，最大化端侧 ASR 性能）：
//   iOS 26 引入的新一代纯端侧语音识别——长音频、低延迟、自动语言管理，
//   比 SFSpeechRecognizer 更适合面试长答场景。本类只做三件事：
//     1. 探测（isAvailable / supportedLocale / installedLocales 三重校验——
//        zh 模型未装不自动下载，静默回落旧轨，不在面试间弹下载）；
//     2. 装配（SpeechAnalyzer 会话 + bestAvailableAudioFormat 采样率统一）；
//     3. 喂流（VADKit.onFrame → 转换 → AnalyzerInput；作答期开闸、念题期关闸防回声）。
//
// 结果语义与 SFSpeech 轨对齐（FlowEngine 零改动消费）：
//   volatile → onPartial（当前句实时文本）；isFinal → onFinal（该句定稿）。
//   长音频由系统模型原生支持——无需 SFSpeech 的分段重启（判停/复活期音频零丢失）。
import AVFoundation
import Foundation
// v3.9.8：本类经 AnalyzerTrack 协议被宿主间接持有（宿主部署目标 iOS 17，不能直接引用本类型）；
// 整文件以 canImport(SpeechAnalyzer) 门控——旧 Xcode 无此框架时自动编译为空，回落 SFSpeech 轨。

#if canImport(SpeechAnalyzer) && !targetEnvironment(macCatalyst)
import Speech
import SpeechAnalyzer   // v3.9.8：SpeechTranscriber/SpeechAnalyzer/AnalyzerInput 在独立框架，仅 import Speech 找不到符号

@available(iOS 26.0, *)
@MainActor
final class AnalyzerASR: AnalyzerTrack {
    var onPartial: ((String) -> Void)?
    var onFinal: ((String) -> Void)?

    private var transcriber: SpeechTranscriber?
    private var inputBuilder: AsyncStream<AnalyzerInput>.Continuation?
    private var targetFmt: AVAudioFormat?
    private var converter: AVAudioConverter?
    private var consumeTask: Task<Void, Never>?
    private var segmentPartial = ""   // v5.0.6：当前段未 final 文本（停止/流中断时落定）
    private var active = false // 作答期开闸（FlowEngine.startSegments/stopSegments 门控）

    /// 三重探测 + 装配；任一步不满足返回 nil（上层回落 SFSpeech 轨）
    static func make(locale: Locale) async -> AnalyzerASR? {
        guard await SpeechTranscriber.isAvailable else { return nil }
        guard await SpeechTranscriber.supportedLocale(equivalentTo: locale) != nil else { return nil }
        let installed = await SpeechTranscriber.installedLocales
        guard installed.contains(where: { $0.identifier(.bcp47) == locale.identifier(.bcp47) }) else {
            return nil // 语言模型未安装：不自动下载（面试间不弹窗），回落旧轨
        }
        let t = SpeechTranscriber(locale: locale,
                                  transcriptionOptions: [],
                                  reportingOptions: [.volatileResults],
                                  attributeOptions: [])
        guard let fmt = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [t]) else { return nil }
        let a = SpeechAnalyzer(modules: [t])
        let (stream, cont) = AsyncStream<AnalyzerInput>.makeStream()
        guard (try? await a.start(inputSequence: stream)) != nil else { return nil }
        let asr = AnalyzerASR()
        asr.transcriber = t
        asr.inputBuilder = cont
        asr.targetFmt = fmt
        asr.consumeTask = Task { [weak asr] in
            do {
                for try await r in t.results {
                    guard let asr else { return }
                    let text = String(r.text.characters)
                    if text.isEmpty { continue }
                    if r.isFinal {
                        asr.segmentPartial = ""
                        asr.onFinal?(text)
                    } else {
                        asr.segmentPartial = text
                        asr.onPartial?(text)
                    }
                }
            } catch {
                // v5.0.6：结果流中断前把当前段 partial 落定，避免前半段被下一段覆盖
                if let asr { asr.commitPartial() }
            }
        }
        return asr
    }

    // MARK: - 门控（与 SFSpeech 轨同一开关节奏）

    func startSegments() { active = true }
    func stopSegments() {
        commitPartial()   // v5.0.6：停止/分段切换前落定当前段
        active = false
    }

    /// 把当前段未 final 的文本作为 final 回调出去（幂等）。
    func commitPartial() {
        let t = segmentPartial
        segmentPartial = ""
        if !t.isEmpty { onFinal?(t) }
    }

    var isRunning: Bool { active }

    // MARK: - 喂流（VADKit.onFrame → 16k/系统格式 → AnalyzerInput）

    func feed(_ buffer: AVAudioPCMBuffer) {
        guard active, let cont = inputBuilder, let fmt = targetFmt else { return }
        if buffer.format == fmt {
            cont.yield(AnalyzerInput(buffer: buffer))
            return
        }
        let inFmt = buffer.format
        if converter == nil {
            converter = AVAudioConverter(from: inFmt, to: fmt)
        }
        guard let conv = converter else { return }
        let ratio = fmt.sampleRate / inFmt.sampleRate
        let cap = AVAudioFrameCount(Double(buffer.frameLength) * ratio + 32)
        guard let out = AVAudioPCMBuffer(pcmFormat: fmt, frameCapacity: cap) else { return }
        var fed = false
        var err: NSError?
        conv.convert(to: out, error: &err) { _, status in
            if fed {
                status.pointee = .noDataNow
                return nil
            }
            fed = true
            status.pointee = .haveData
            return buffer
        }
        if err == nil, out.frameLength > 0 {
            cont.yield(AnalyzerInput(buffer: out))
        }
    }

    // MARK: - 收场（离场调用；结束分析会话释放端侧模型资源）

    func kill() {
        commitPartial()
        active = false
        consumeTask?.cancel()
        consumeTask = nil
        inputBuilder?.finish()
        inputBuilder = nil
        let a = transcriber
        transcriber = nil
        if let a {
            Task { try? await a.finalizeAndFinishThroughEndOfInput() }
        }
    }
}
#endif
