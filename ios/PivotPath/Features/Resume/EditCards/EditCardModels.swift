// EditCardModels.swift — v5.0 W3-01（规格 v2 §2/§7/§8 / FR-50-106 / QA-F07/F08）：
// 编辑模块卡片数据合同 + 会话状态机 + 预估分引擎（客户端估算口径）。
//
// 卡片供给合同（服务端 S35 输出，一段一卡/≤10/建议者多选/严重度/指标三态/关键词chip/预期增益/op 四类操作）。
// 红线（规格 §8）：指标三级来源（real 绿「来自你的随记」/mean 黄/blank 黄卡）；AI 补齐可整句删除；
// 跳过项永不被批量采纳覆盖；drop 卡逐字件「这条建议不写进这份简历——你的原始记录不受影响」。
// 分数口径（规格 §7）：卡面预览分 = 客户端估算（Σ gains×八维权重）；落版分 = 服务端 S36 快照。
import SwiftUI

// MARK: - 卡片（服务端 S35 stage2_json 解码）

struct ReviewCard: Codable, Identifiable {
    let id: String
    let section_title: String
    let original: String
    let revised: String
    let severity: Int
    let advisors: [String]
    let metric_source: String   // real | mean | blank
    let metric_value: String?
    let metric_unit: String?
    let ai_filled: Bool
    let keywords: [String]?
    let gains: [String: Double]?
    let context_before: String?
    let context_after: String?
    let reason: String?
    let op: String?             // rewrite | reorganize | add | drop | ask（v5.1）
    let card_type: String?
    let provenance: [String]?
    let decision_changed: String?

    var opKind: CardOp { CardOp(rawValue: card_type ?? op ?? "") ?? .rewrite }

    /// v5.1 ask 卡闭环：用户回答直接成为 rewritten（用户自己的语言）
    func answered(_ text: String) -> ReviewCard {
        ReviewCard(id: id, section_title: section_title, original: "", revised: text,
                   severity: severity, advisors: advisors, metric_source: "real",
                   metric_value: nil, metric_unit: nil, ai_filled: false, keywords: keywords,
                   gains: gains, context_before: nil, context_after: nil, reason: reason,
                   op: "rewrite", card_type: "rewrite", provenance: ["answer"],
                   decision_changed: L10n("By adding this piece of real information, the interviewer can determine whether you have done"))
    }
}

enum CardOp: String {
    case rewrite, reorganize, add, drop, ask
    var label: String {
        switch self {
        case .rewrite: return L10n("Rewrite")
        case .reorganize: return L10n("Homecoming")
        case .add: return L10n("New")
        case .drop: return L10n("Not included in this resume")
        case .ask: return L10n("Want information")
        }
    }
    var symbol: String {
        switch self {
        case .rewrite: return "pencil.and.list.clipboard"
        case .reorganize: return "arrow.triangle.branch"
        case .add: return "plus.square.on.square"
        case .drop: return "minus.circle"
        case .ask: return "questionmark.bubble"
        }
    }
}

struct ReviewStage2: Codable {
    let cards: [ReviewCard]?
    let more_count: Int?
    let strength: String?   // v5.1：conservative|standard|aggressive
    let draft_text: String? // v5.1：重写稿全文
}

// MARK: - 卡片会话状态（采纳即暂存/已完成堆栈 chip 撤销/跳过可找回——规格 §4/§5）

enum CardState: Equatable {
    case pending
    case adopted
    case skipped
}

struct CardDecision: Identifiable {  // 会话内状态不落盘（草稿恢复=v5.1；规格 §1 落版即清）
    let cardID: String
    var state: CardState
    var metricValue: String?    // 「改指标」用户真实数值（覆盖卡片占位）
    var id: String { cardID }
}

// MARK: - 编辑会话（预估分引擎 + 堆栈/撤销语义；随版本缓存——落版即清）

@MainActor
final class EditSession: ObservableObject {
    let reportID: String
    @Published var cards: [ReviewCard]
    let overflowCount: Int
    @Published var decisions: [String: CardDecision] = [:]
    @Published var metricDraft: String = ""      // 改指标 sheet 草稿
    @Published var adoptAllArmed = false         // 采纳全部二段确认（首点展开再点执行）
    let baseScore: Double                        // 改以前（段一 resume 分）
    let profile: String                          // 资历画像档位（预估基准切换）
    let strength: String                         // v5.1：默认视图随强度档
    let draftText: String                        // v5.1：重写稿（成稿视图底稿）
    var defaultMode: String { strength == "conservative" ? "full" : "cards" }

    /// 会话内撤销锚：已完成堆栈（底部横滚 chip「已采纳 N」——点 chip 撤销该条，规格 §5.1）
    var adoptedCards: [ReviewCard] {
        cards.filter { decisions[$0.id]?.state == .adopted }
    }
    var skippedCards: [ReviewCard] {
        cards.filter { decisions[$0.id]?.state == .skipped }
    }
    var pendingCards: [ReviewCard] {
        cards.filter { decisions[$0.id]?.state == nil || decisions[$0.id]?.state == .pending }
    }
    var hasDecision: Bool { !decisions.isEmpty }

    init(reportID: String, cards: [ReviewCard], overflowCount: Int, baseScore: Double, profile: String, strength: String = "standard", draftText: String = "") {
        self.reportID = reportID
        self.cards = cards
        self.overflowCount = overflowCount
        self.baseScore = baseScore
        self.profile = profile
        self.strength = strength
        self.draftText = draftText
        // 默认影响降序（规格 §9-3：前三卡就是最大分差——正反馈前置）；drop 卡沉底（决策权在用户，不抢注意力）
        self.cards.sort {
            let a = $0.opKind == .drop ? 99 : $0.severity
            let b = $1.opKind == .drop ? 99 : $1.severity
            return a != b ? a > b : estGain($0) > estGain($1)
        }
    }

    func state(of id: String) -> CardState { decisions[id]?.state ?? .pending }
    func decision(of id: String) -> CardDecision? { decisions[id] }

    func adopt(_ c: ReviewCard) {
        decisions[c.id] = CardDecision(cardID: c.id, state: .adopted,
                                       metricValue: decisions[c.id]?.metricValue)
    }
    func skip(_ c: ReviewCard) {
        decisions[c.id] = CardDecision(cardID: c.id, state: .skipped,
                                       metricValue: decisions[c.id]?.metricValue)
    }
    func undo(_ c: ReviewCard) { decisions[c.id] = nil } // 会话内撤销（就近后悔药——规格 §9-5）
    func replaceCard(_ c: ReviewCard) {
        if let i = cards.firstIndex(where: { $0.id == c.id }) { cards[i] = c }
    }
    func unskip(_ c: ReviewCard) { decisions[c.id] = nil }

    /// 采纳全部 = 应用所有未处理项（已跳过的保持跳过——规格 §5.3/红线 2.8）
    func adoptAll() {
        for c in pendingCards { adopt(c) }
        adoptAllArmed = false
    }

    // MARK: 预估分引擎（客户端估算口径——规格 §7；落版分=服务端 S36 快照，两者分离存储）

    /// 八维权重（估算口径内部常数；落版以服务端 S36 为准）
    static let dimWeights: [String: Double] = [
        "direction": 0.24, "evidence": 0.18, "experience": 0.16, "impact": 0.14,
        "keywords": 0.10, "skills": 0.08, "summary": 0.06, "clarity": 0.04,
    ]
    /// 增益换算：gains 值域 0.5-3 → 分值增益（×2.2 ≈ 单卡最高 6.6 分——估到 84 的量级感）
    private func estGain(_ c: ReviewCard) -> Double {
        let g = c.gains ?? [:]
        let weighted = g.reduce(0.0) { $0 + $1.value * (Self.dimWeights[$1.key] ?? 0.08) }
        return weighted * 2.2 * (c.opKind == .drop ? 0.4 : 1)
    }
    var estimatedScore: Double {
        var delta = 0.0
        for c in adoptedCards {
            var g = estGain(c)
            if let mv = decisions[c.id]?.metricValue, !(mv ?? "").isEmpty, c.metric_source == "mean" || c.metric_source == "blank" {
                g += 1.2 // 用户补了真实数字：留白/均值卡 → 真实数据增益（红线：AI 永不编造，用户补的才算）
            }
            delta += g
        }
        // 学生/初级档：封顶随档位（资历画像注入评分口径——FR-50-103）
        let cap: Double = profile == "intern" ? 68 : profile == "entry" ? 76 : 97
        return min(cap, round((baseScore + delta) * 10) / 10)
    }
    var adoptedCount: Int { adoptedCards.count }
    var totalDecidable: Int { cards.count }
}
