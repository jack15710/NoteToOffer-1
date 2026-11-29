// AnswerRecorder.swift — v3.9 云轨作答录音（工作流 iv_asr 节点选云端条目时）。
//
// 语义：运营后台把「作答转写」节点绑到云端条目（腾讯云/Azure）后，
// App 判停时把作答音频以 multipart 上传 /answer-audio——云端转写为权威文本，
// 端侧 SFSpeech 文本作转写失败时的降级兜底（冲刺包「云端声学实测」卖点的真链路）。
// 采集：与 VADKit 单 tap 共存（onFrame 喂流）；题目播报期暂停（防题面回声混入云转写），
// 开答起累计；任意输入格式经 AVAudioConverter 统一 16k mono 16bit（与服务端
// audioMsOf 时长估算口径一致）。
import AVFoundation
import Foundation

final class AnswerRecorder {
    private var pcm: [Int16] = []
    private(set) var active = false
    private let targetSR: Double = 16000
    private var converter: AVAudioConverter?
    private var outFormat: AVAudioFormat?

    /// 开答起累计（题切换调用；清空上一题缓冲）
    func start() {
        pcm.removeAll(keepingCapacity: true)
        active = true
    }

    /// 题目播报期暂停（aiSpeaking：防题面回声入云转写）
    func pause() {
        active = false
    }

    func reset() {
        pcm.removeAll()
        active = false
    }

    var durationSec: Double { Double(pcm.count) / targetSR }

    /// onFrame 喂流：任意采样率/声道 → 16k mono Int16 累计
    func feed(_ buffer: AVAudioPCMBuffer) {
        guard active else { return }
        if outFormat == nil {
            outFormat = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: targetSR, channels: 1, interleaved: true)
        }
        guard let out = outFormat else { return }
        let inFmt = buffer.format
        if converter == nil {
            converter = AVAudioConverter(from: inFmt, to: out)
        }
        guard let conv = converter else { return }
        let ratio = targetSR / inFmt.sampleRate
        let cap = AVAudioFrameCount(Double(buffer.frameLength) * ratio + 32)
        guard let outBuf = AVAudioPCMBuffer(pcmFormat: out, frameCapacity: cap) else { return }
        var fed = false
        var err: NSError?
        conv.convert(to: outBuf, error: &err) { _, status in
            if fed {
                status.pointee = .noDataNow
                return nil
            }
            fed = true
            status.pointee = .haveData
            return buffer
        }
        if err == nil, outBuf.frameLength > 0, let ptr = outBuf.int16ChannelData?[0] {
            pcm.append(contentsOf: UnsafeBufferPointer(start: ptr, count: Int(outBuf.frameLength)))
        }
    }

    /// 判停时取走完整 WAV（44 字节头 + PCM）；不足 0.3s 返回 nil（视为没录上，走端侧文本）
    func takeWav() -> Data? {
        active = false
        defer { pcm.removeAll() }
        guard pcm.count > Int(0.3 * targetSR) else { return nil }
        let byteRate = UInt32(targetSR * 2)
        let dataSize = UInt32(pcm.count * 2)
        var wav = Data(capacity: 44 + Int(dataSize))
        func le32(_ v: UInt32) { wav.append(contentsOf: [UInt8(v & 255), UInt8((v >> 8) & 255), UInt8((v >> 16) & 255), UInt8((v >> 24) & 255)]) }
        func le16(_ v: UInt16) { wav.append(contentsOf: [UInt8(v & 255), UInt8((v >> 8) & 255)]) }
        wav.append(contentsOf: Array("RIFF".utf8)); le32(36 + dataSize)
        wav.append(contentsOf: Array("WAVE".utf8))
        wav.append(contentsOf: Array("fmt ".utf8)); le32(16); le16(1); le16(1)
        le32(UInt32(targetSR)); le32(byteRate); le16(2); le16(16)
        wav.append(contentsOf: Array("data".utf8)); le32(dataSize)
        pcm.withUnsafeBufferPointer { buf in
            wav.append(contentsOf: UnsafeBufferPointer(
                start: UnsafeRawPointer(buf.baseAddress!).assumingMemoryBound(to: UInt8.self),
                count: pcm.count * 2))
        }
        return wav
    }
}
