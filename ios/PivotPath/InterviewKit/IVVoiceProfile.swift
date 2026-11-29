// IVVoiceProfile.swift — v3.12.0（PRD v3.12.0-CN FR-B）面试语音参数（一处定义，两处消费）。
//
// 数据流（B1）：InterviewHomeView（选择器）写 UserDefaults
//   → QuestionVoice.speak（出题语音）与 FillerVoice.play（填充音）读取——同一副嗓子。
//
// 与人格参数的关系（防双重叠加）：
//   · customized == false → 完全沿用现状：人格参数生效（服务端 persona tts_rate/tts_pitch_hz，
//     端侧 v3.12.0 起解码应用；v3.11.0 端侧实际未应用，本包补齐数据链路）；
//   · customized == true  → 用户参数覆盖人格参数（覆盖不叠加——人格 1.15 × 用户 1.3 = 1.5 会失控）。
//     选择器顶部「跟随面试官人格（推荐）/恢复跟随人格」一键切回。
//
// 老用户零变化：不进选择器、不动任何一项 → customized=false。
//   默认人格 gentle（rate=1.0/pitch=0）与 v3.11.0 端侧行为完全一致；
//   sprint 云端声学场不受本文件影响（服务端声学，人格参数在云端本就生效）。
//
// 端侧 TTS 参数调研结论（B0，Apple 官方文档口径，iOS 17–26）：
//   · voice  AVSpeechSynthesisVoice（identifier 定位；zh 区过滤 zh-* 并隐藏 novelty）✅ 进选择器
//   · rate   [0,1] 系统默认 0.5，本产品基准 0.8（v3.9.15 实测调优）；展示为 0.6×–1.4× ✅ 进
//   · pitch  [0.5,2.0] 默认 1.0；可听区间窄，做三档（0.85/1.0/1.15）不做连续滑条 ✅ 进
//   · volume 用户用系统音量键是肌肉记忆，App 内音量条冗余 ❌ 不进
//   · pre/postUtteranceDelay 内部节奏参数（回声窗/判停由耐心滑轨承载）❌ 不进
//   · Personal Voice 仅 en-US 设备可用——CN 包不渲染该入口（US 包见 FR-U1）
//   · 口型：AVSpeechSynthesizer 无 viseme/音素回调，维持既有「帧交替」策略（语言无关）
import AVFoundation
import Foundation

/// r72：出题语言（en/zh）。会话 question_language 优先；缺失时按简历/岗位文本 CJK 占比回退。
enum InterviewVoiceLanguage: String {
    case zh
    case en

    var speechLocaleID: String {
        switch self {
        case .zh: return "zh-CN"
        case .en: return "en-US"
        }
    }

    var languagePrefix: String {
        switch self {
        case .zh: return "zh"
        case .en: return "en"
        }
    }

    /// 与服务端 resume.CJKRatio 同口径：汉字（含扩展 A/兼容区）占非空白字符比例 ≥30% → zh。
    static func cjkRatio(_ text: String) -> Double {
        guard !text.isEmpty else { return 0 }
        var total = 0
        var cjk = 0
        for ch in text {
            if ch == " " || ch == "\n" || ch == "\t" || ch == "\r" { continue }
            total += 1
            let v = ch.unicodeScalars.first?.value ?? 0
            if (0x4E00...0x9FFF).contains(v)
                || (0x3400...0x4DBF).contains(v)
                || (0xF900...0xFAFF).contains(v) {
                cjk += 1
            }
        }
        return total > 0 ? Double(cjk) / Double(total) : 0
    }

    /// 真实字段优先；空/未知时用简历 + 岗位 + JD 文本回退；仍无文本则用界面语言兜底。
    static func resolve(questionLanguage: String?,
                        resumeText: String?,
                        position: String?,
                        jdText: String?,
                        fallback: AppLanguage) -> InterviewVoiceLanguage {
        let raw = (questionLanguage ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if raw.hasPrefix("zh") { return .zh }
        if raw.hasPrefix("en") { return .en }
        let sample = [resumeText, position, jdText]
            .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .joined(separator: " ")
        if !sample.isEmpty {
            return cjkRatio(sample) >= 0.30 ? .zh : .en
        }
        return fallback == .zhHans ? .zh : .en
    }
}

struct IVVoiceProfile: Equatable {
    var voiceIdentifier: String?   // nil = 系统默认 zh-CN 声（不选即兼容，与现状一致）
    var rateMult: Double           // 0.6–1.4，缺省 1.0
    var pitchMult: Double          // 0.85 / 1.0 / 1.15 三档，缺省 1.0
    var customized: Bool           // 用户动过任何一项即 true（此后用户参数覆盖人格参数）

    static let `default` = IVVoiceProfile(voiceIdentifier: nil, rateMult: 1.0, pitchMult: 1.0, customized: false)

    // MARK: UserDefaults 持久化（B4 键名契约）

    static func load() -> IVVoiceProfile {
        let d = UserDefaults.standard
        var p = IVVoiceProfile.default
        guard d.object(forKey: "iv_voice_custom") != nil else { return p } // 老用户零变化：无记录=全缺省
        p.customized = d.bool(forKey: "iv_voice_custom")
        if let id = d.string(forKey: "iv_voice_id"), !id.isEmpty {
            p.voiceIdentifier = id
        }
        if d.object(forKey: "iv_rate_mult") != nil {
            p.rateMult = min(1.4, max(0.6, d.double(forKey: "iv_rate_mult")))
        }
        if d.object(forKey: "iv_pitch_mult") != nil {
            p.pitchMult = min(1.15, max(0.85, d.double(forKey: "iv_pitch_mult")))
        }
        return p
    }

    func save() {
        let d = UserDefaults.standard
        d.set(customized, forKey: "iv_voice_custom")
        d.set(voiceIdentifier ?? "", forKey: "iv_voice_id")
        d.set(rateMult, forKey: "iv_rate_mult")
        d.set(pitchMult, forKey: "iv_pitch_mult")
    }

    /// 一键切回：恢复跟随面试官人格（customized=false，人格参数重新生效）。
    mutating func resetToFollowPersona() {
        self = .default
        save()
    }

    // MARK: 声学参数解析（QuestionVoice / FillerVoice 同一公式——同一副嗓子）

    /// 生效音色：用户选了音色 → 该 identifier（卸载/失效兜底 zh-CN 系统声）；否则系统 zh-CN 默认声。
    var resolvedVoice: AVSpeechSynthesisVoice? {
        let lang = LocalizationManager.shared.language
        if let id = voiceIdentifier, let v = AVSpeechSynthesisVoice(identifier: id),
           v.language.hasPrefix(lang.speechLanguagePrefix) { return v }
        // 语言切换后旧音色不再适用于当前语言 → 回退当前语言系统声（英文默认 en-US）
        return AVSpeechSynthesisVoice(language: lang.speechLocaleID)
    }

    /// r72：按出题语言选音色。用户选择同语言音色优先；否则 catalog tts.voice_en；
    /// 再按本地默认（en 优先 Samantha/Ava 女声）；都找不到→回退当前默认并打日志。
    func resolvedVoice(for language: InterviewVoiceLanguage, catalogVoiceEN: String? = nil) -> AVSpeechSynthesisVoice? {
        if let id = voiceIdentifier, let v = AVSpeechSynthesisVoice(identifier: id),
           v.language.lowercased().hasPrefix(language.languagePrefix) {
            return v
        }

        if language == .en {
            if let raw = catalogVoiceEN?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty {
                if let v = Self.resolveVoice(raw, language: .en) {
                    NSLog("[interview-tts] using catalog voice_en=\(raw) -> \(v.name) [\(v.identifier)]")
                    return v
                }
                NSLog("[interview-tts] catalog voice_en=\(raw) not installed; falling back to local English voice")
            }
            if let v = Self.preferredEnglishVoice() {
                return v
            }
            NSLog("[interview-tts] no preferred en-US voice; falling back to current default")
            return resolvedVoice
        }

        if let v = Self.preferredChineseVoice() {
            return v
        }
        NSLog("[interview-tts] no zh-CN voice; falling back to current default")
        return resolvedVoice
    }

    /// catalog voice_en 可能是 full identifier，也可能是系统音色名（Samantha / Ava）。
    private static func resolveVoice(_ raw: String, language: InterviewVoiceLanguage) -> AVSpeechSynthesisVoice? {
        if let v = AVSpeechSynthesisVoice(identifier: raw),
           v.language.lowercased().hasPrefix(language.languagePrefix) {
            return v
        }
        let pool = AVSpeechSynthesisVoice.speechVoices().filter {
            $0.language.lowercased().hasPrefix(language.languagePrefix)
        }
        if let v = pool.first(where: { $0.name.caseInsensitiveCompare(raw) == .orderedSame }) { return v }
        if let v = pool.first(where: {
            $0.name.localizedCaseInsensitiveContains(raw)
                || $0.identifier.localizedCaseInsensitiveContains(raw)
        }) { return v }
        if let v = AVSpeechSynthesisVoice(language: raw),
           v.language.lowercased().hasPrefix(language.languagePrefix) {
            return v
        }
        return nil
    }

    private static func preferredChineseVoice() -> AVSpeechSynthesisVoice? {
        // 现有行为：系统 zh-CN 默认声（中文包已长期使用）。
        if let v = AVSpeechSynthesisVoice(language: "zh-CN") { return v }
        let pool = AVSpeechSynthesisVoice.speechVoices().filter {
            $0.language.lowercased().hasPrefix("zh")
        }
        return pool.first
    }

    private static func preferredEnglishVoice() -> AVSpeechSynthesisVoice? {
        var pool = AVSpeechSynthesisVoice.speechVoices().filter {
            $0.language.lowercased().hasPrefix("en")
        }
        if #available(iOS 17.0, *) {
            pool = pool.filter { !$0.voiceTraits.contains(.isNoveltyVoice) }
        }
        let us = pool.filter { $0.language.lowercased() == "en-us" }
        let candidates = us.isEmpty ? pool : us
        // 优先常见系统女声；有 Samantha/Ava 时用它们。
        for name in ["Samantha", "Ava", "Allison", "Susan", "Nicky", "Karen", "Moira"] {
            if let v = candidates.first(where: { $0.name.caseInsensitiveCompare(name) == .orderedSame }) {
                return v
            }
        }
        if let v = AVSpeechSynthesisVoice(language: "en-US") { return v }
        return candidates.first
    }

    /// 生效语速。r43a：面试场次 pace 覆盖（0–1 → 0.35 + 0.30×pace，spec §2.5）；
    /// 无 pace（非面试间调用 / 未设）时沿用原基准 0.8 × 生效倍率，clamp [0.35, 1.0]。
    /// 倍率来源：customized ? 用户 rateMult : 人格 rate（人格域 [0.5,1.2] 防御性钳制）。
    func effectiveRate(personaRate: Double) -> Float {
        if let pace = IVVoiceProfile.sessionPace {
            return InterviewParams.speechRate(forPace: pace)
        }
        let mult = customized ? rateMult : min(1.2, max(0.5, personaRate <= 0 ? 1 : personaRate))
        return Float(min(1.0, max(0.35, 0.8 * mult)))
    }

    /// r43a：本场面试语速（0–1）。InterviewRoomView 进场写入、离场清除；
    /// 出题语音（QuestionVoice）与填充音（FillerVoice）同一份公式，避免两副嗓子。
    static var sessionPace: Double?

    /// 生效音调：customized ? 用户档位 : 人格 ±Hz → 1 + Hz/100，clamp [0.5, 2.0]（AVSpeech 口径）。
    func effectivePitch(personaPitchHz: Double) -> Float {
        let p = customized ? pitchMult : (1.0 + personaPitchHz / 100.0)
        return Float(min(2.0, max(0.5, p)))
    }

    // MARK: 音色列表（zh 区；novelty 趣味音色隐藏——B0 口径）

    static func voices() -> [AVSpeechSynthesisVoice] {
        let prefix = LocalizationManager.shared.language.speechLanguagePrefix
        let all = AVSpeechSynthesisVoice.speechVoices().filter { $0.language.hasPrefix(prefix) }
        if #available(iOS 17.0, *) {
            return all.filter { !$0.voiceTraits.contains(.isNoveltyVoice) }
        }
        return all
    }

    /// quality 徽标（仅 enhanced/premium 显示；default 静默）。
    /// v3.14.0 热修：旧实现误用 voiceTraits（Traits 仅有 isNovelty/isPersonalVoice，无 isPremium/isEnhanced）——
    /// 音质等级属于 quality 枚举（iOS 9 起，premium iOS 16 起），且无需 iOS 17 门。
    static func qualityBadge(_ v: AVSpeechSynthesisVoice) -> String? {
        switch v.quality {
        case .premium: return L10n("HD")
        case .enhanced: return L10n("Enhance")
        default: return nil
        }
    }
}

/// IVPersonaVoice 面试官人格的端侧声学参数（服务端 catalog personas 下发 tts_rate/tts_pitch_hz；
/// v3.11.0 客户端未解码——本包补齐；缺省 = 中性 1.0/0，等价温和引导人格）。
struct IVPersonaVoice: Equatable {
    var rate: Double      // 语速倍率（现网人格域 0.95–1.15）
    var pitchHz: Double   // 音高偏移（现网人格域 ±2Hz）

    static let neutral = IVPersonaVoice(rate: 1.0, pitchHz: 0)
}
