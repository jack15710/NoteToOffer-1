// InterviewParams.swift — r43a（P0）：面试三参数归一化 + 端侧 TTS 语速映射。
//
// 背景（r43 spec §2.5）：旧实现把三个 chip 的**本地化显示串**直接当枚举发给服务端
// （"Normal"/"Balanced"/"Warm"），而服务端只认中文枚举 → 英文界面开完整面试 100% 400。
// 现在：
//   · 语速/难度改为 0–1 连续滑块（数值 + 语义标签）；请求体同时发数字（pace/difficulty）
//     与旧字段（talk_speed/pressure，**始终中文枚举**，旧服务端也认）；
//   · 音色展示值统一映射回中文枚举（timbre），英文界面不再 400；
//   · 端侧 TTS 语速 = 0.35 + 0.30 × pace（与服务端 TTS 同公式，默认 0.5 → 0.50）。
import Foundation

enum InterviewParams {
    static let defaultPace: Double = 0.5
    static let defaultDifficulty: Double = 0.5

    static func clamp01(_ v: Double) -> Double { min(1, max(0, v)) }

    // MARK: - 端侧 TTS 语速（spec §2.5：rate = 0.35 + 0.30 × pace）

    static func speechRate(forPace pace: Double) -> Float {
        let p = clamp01(pace)
        return Float(min(1.0, max(0.35, 0.35 + 0.30 * p)))
    }

    // MARK: - 语义档（0/1/2；滑块显示用）

    /// 语速档：<0.34 慢 / ≤0.66 标准 / 其余 快
    static func paceBucket(_ pace: Double) -> Int {
        let p = clamp01(pace)
        if p < 0.34 { return 0 }
        if p <= 0.66 { return 1 }
        return 2
    }

    /// 难度档：<0.34 温和 / ≤0.66 标准 / 其余 压力面
    static func difficultyBucket(_ difficulty: Double) -> Int {
        let d = clamp01(difficulty)
        if d < 0.34 { return 0 }
        if d <= 0.66 { return 1 }
        return 2
    }

    /// 语速语义标签（展示）
    static func paceLabel(_ pace: Double) -> String {
        switch paceBucket(pace) {
        case 0: return L10n("Slow")
        case 1: return L10n("Normal")
        default: return L10n("Fast")
        }
    }

    /// 难度语义标签（展示）
    static func difficultyLabel(_ difficulty: Double) -> String {
        switch difficultyBucket(difficulty) {
        case 0: return L10n("Gentle")
        case 1: return L10n("Balanced")
        default: return L10n("Stress interview")
        }
    }

    // MARK: - 旧字段兼容（始终发中文枚举，服务端 r43a 会归一化；旧服务端同样通过）

    static func legacyTalkSpeed(_ pace: Double) -> String {
        ["慢", "标准", "快"][paceBucket(pace)]
    }

    static func legacyPressure(_ difficulty: Double) -> String {
        ["温和", "标准", "压力面"][difficultyBucket(difficulty)]
    }

    /// 音色展示值 → 服务端中文枚举（旧服务端 validTimbres 只认 甜美/严厉/沉稳/亲和）。
    /// 值域来自 InterviewHomeV5View 的 chipRow（Warm/Strict/Calm/Approachable 或中文）。
    static func canonicalTimbre(_ display: String) -> String {
        switch display {
        case "甜美", "Warm": return "甜美"
        case "严厉", "Strict": return "严厉"
        case "沉稳", "Calm": return "沉稳"
        case "亲和", "Approachable": return "亲和"
        default: return display
        }
    }
}


// MARK: - r72 四轮 + 追问档位（文档 §2/§6/§7）

enum InterviewRound: String, CaseIterable, Identifiable {
    case hr, r1, r2, final
    var id: String { rawValue }

    /// 服务端兼容 seat 键（旧字段，仍随请求发送）。
    var seat: String {
        switch self {
        case .hr: return "ruth"
        case .r1: return "vera"
        case .r2: return "dean"
        case .final: return "sterling"
        }
    }

    var cardTitle: String {
        switch self {
        case .hr: return L10n("HR screen")
        case .r1: return L10n("Round 1")
        case .r2: return L10n("Round 2")
        case .final: return L10n("Final round")
        }
    }

    var persona: String {
        switch self {
        case .hr: return L10n("Ruth · Gatekeeper")
        case .r1: return L10n("Vera · Truth detector")
        case .r2: return "Dean · Bar Raiser"
        case .final: return L10n("Sterling · Final Boss")
        }
    }

    var focus: String {
        switch self {
        case .hr: return L10n("Motivation, stability, fit, red flags")
        case .r1: return L10n("Depth, metrics, technical judgement")
        case .r2: return L10n("Cross-team delivery, trade-offs, load-bearing experience")
        case .final: return L10n("Strategy, growth, culture fit")
        }
    }

    var bankSize: Int {
        switch self {
        case .hr: return 20
        case .r1: return 40
        case .r2: return 30
        case .final: return 15
        }
    }

    var mainlineRange: String {
        switch self {
        case .hr: return "8–10"
        case .r1: return "10"
        case .r2: return "8"
        case .final: return "5–6"
        }
    }

    var summaryLine: String {
        L10n("{0} · {1} · bank {2} · mainline {3}", cardTitle, persona, String(bankSize), mainlineRange)
    }
}

enum FollowupTier: String, CaseIterable, Identifiable {
    case basic, gentle, strict
    var id: String { rawValue }

    /// 每场追问数 N（文档 §6）。
    var followupCount: Int {
        switch self {
        case .basic: return 1
        case .gentle: return 4
        case .strict: return 6
        }
    }

    /// 本场扣减的半次单位（2 / 3 / 4）。
    var units: Int {
        switch self {
        case .basic: return 2
        case .gentle: return 3
        case .strict: return 4
        }
    }

    /// 界面展示的「次」（units / 2，1.0 / 1.5 / 2.0）。
    var creditText: String { InterviewParams.unitsText(units) }

    var title: String {
        switch self {
        case .basic: return L10n("Minimal follow-ups")
        case .gentle: return L10n("Gentle")
        case .strict: return L10n("Strict")
        }
    }

    var detail: String {
        switch self {
        case .basic: return L10n("{0} follow-up · uses {1} credits", String(followupCount), creditText)
        case .gentle: return L10n("{0} follow-ups · uses {1} credits", String(followupCount), creditText)
        case .strict: return L10n("{0} follow-ups · uses {1} credits", String(followupCount), creditText)
        }
    }

    static let defaultTier: FollowupTier = .basic // r89：默认「基本（基本不追问）」
}

extension InterviewParams {
    /// 半次单位 → 「1.0 / 1.5 / 2.0」。
    static func unitsText(_ units: Int) -> String {
        String(format: "%.1f", Double(units) / 2.0)
    }

    /// r72：按语速放大回声窗 / 起音确证窗（TTS 越慢，尾音越长）。
    /// pace=0.5 时 1.0×；慢端最高 1.6×；快端最低 0.7×。
    static func echoScale(forPace pace: Double, factor: Double = 1.6) -> Double {
        let p = clamp01(pace)
        let maxF = max(1.0, factor)
        // 默认语速 1.0×；语速越慢向 factor 放大，越快向 0.7× 收缩。
        let raw = p <= 0.5
            ? 1.0 + (0.5 - p) * 2.0 * (maxF - 1.0)
            : 1.0 - (p - 0.5) * 2.0 * (1.0 - 0.7)
        return min(maxF, max(0.7, raw))
    }
}
