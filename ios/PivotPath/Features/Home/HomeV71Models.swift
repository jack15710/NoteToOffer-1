// HomeV71Models.swift — v7.1 首页专用 Codable（只读现有端点，不新造后端）。
//
// 数据来源（02-UX-FLOWS §1 首页 / 01-PRD §3 首页 IA）：
//   · GET /api/home/status          → V71HomeStatus（tier / review+generate 配额 / brag / interview / recent_review）
//   · GET /api/resume/history       → V71HomeHistory（最近简历；is_master/is_current/template_id 可选）
//   · GET /api/resume/profile       → V71HomeProfile（问候语里的姓名）
//   · GET /api/paywall/entitlements → AppState.paywall（会员层级；AppState 统一维护）
//   · GET /api/paywall/config       → V71HomePaywallConfig（v71_skus[].includes：档位额度文案，数字由服务端
//                                     quota.* 实时生成；首页只解析数字，不写死 13/10/50/1）
//   · GET /api/interview/quota      → V71HomeInterviewQuota（免费面试剩余 full_left；“免费 1 场”的唯一来源）
//   · GET /api/interview/pack       → V71HomeInterviewPack（面试包价格/场次；“面试包 $x/N 场”的唯一来源）
//   · GET /api/interview/sessions   → V71HomeInterviewSessions（“继续上次面试”只认 asking/in_progress）
//
// 纪律：服务端尚未返回的字段保持 nil，界面只展示真实存在的字段，不编造额度/价格/场次。
import Foundation

// MARK: - 首页聚合状态

struct V71HomeStatus: Decodable {
    var tier: String?
    var review_remaining: Int?
    var review_quota: V71QuotaDecision?
    // 版本线 agent 正在加：generate_quota/generate_remaining。现在没有就 nil（界面自动隐藏）。
    var generate_remaining: Int?
    var generate_quota: V71QuotaDecision?
    // 最近评审（服务端字段优先于本机 UserDefaults；字段未上线时保持 nil）。
    var recent_review_id: String?
    var recent_review: V71HomeRecentReview?
    // 本周状态（r14 起 /api/home/status 已下发；字段缺失时该格不渲染）。
    var brag: V71HomeBrag?
    var interview: V71HomeInterview?
    // r17：邀请制灰度（服务端 feature.payments=false 时首页显示「邀请制内测 · 剩余 N 天」，不引导购买）。
    var payments_enabled: Bool?
    var invite: V71InviteState?

    enum CodingKeys: String, CodingKey {
        case tier
        case review_remaining, review_quota
        case generate_remaining, generate_quota
        case recent_review_id, recent_review
        case last_review_id, last_review
        case brag, interview
        case payments_enabled, invite
    }

    /// 手写解码：首页聚合接口在迭代中，最近评审字段可能是 id 字符串或对象；
    /// 任一新增字段形态不匹配都不能拖垮整个首页状态（其余额度字段继续可用）。
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tier = try? c.decodeIfPresent(String.self, forKey: .tier)
        review_remaining = try? c.decodeIfPresent(Int.self, forKey: .review_remaining)
        review_quota = try? c.decodeIfPresent(V71QuotaDecision.self, forKey: .review_quota)
        generate_remaining = try? c.decodeIfPresent(Int.self, forKey: .generate_remaining)
        generate_quota = try? c.decodeIfPresent(V71QuotaDecision.self, forKey: .generate_quota)

        var rid = try? c.decodeIfPresent(String.self, forKey: .recent_review_id)
        var recent = try? c.decodeIfPresent(V71HomeRecentReview.self, forKey: .recent_review)
        if let s = try? c.decodeIfPresent(String.self, forKey: .recent_review), !s.isEmpty {
            rid = s // recent_review 直接给 id 字符串
        }
        if rid == nil, let s = try? c.decodeIfPresent(String.self, forKey: .last_review_id) { rid = s }
        if recent == nil { recent = try? c.decodeIfPresent(V71HomeRecentReview.self, forKey: .last_review) }
        if let nested = recent?.reviewID, !nested.isEmpty { rid = nested }
        recent_review_id = rid
        recent_review = recent

        brag = try? c.decodeIfPresent(V71HomeBrag.self, forKey: .brag)
        interview = try? c.decodeIfPresent(V71HomeInterview.self, forKey: .interview)
        payments_enabled = try? c.decodeIfPresent(Bool.self, forKey: .payments_enabled)
        invite = try? c.decodeIfPresent(V71InviteState.self, forKey: .invite)
    }
}

/// /api/home/status 可能下发的最近评审摘要（只取 id/status；详细五席走 GET /api/reviews/{id}）。
struct V71HomeRecentReview: Codable {
    var review_id: String?
    var id: String?
    var status: String?
    var reviewID: String? { review_id ?? id }
}

/// 本周状态 · 账本（GET /api/home/status → brag）。
/// 字段缺失（0 条记录时服务端仍会下发 0）时按“无记录”空态处理；未知字段忽略。
struct V71HomeBrag: Codable {
    var streak: Int?
    var week: Int?
    var total: Int?
    /// 服务端暂未下发“待补全”计数；有值时首页才显示「N 条待补全」，不臆造。
    var unfiled: Int?
}

/// 本周状态 · 面试（GET /api/home/status → interview）。
struct V71HomeInterview: Codable {
    var sessions: Int?
}

/// 与服务端 entitlements.Decision 对齐（只取首页用得到、且允许缺省的字段）。
struct V71QuotaDecision: Codable {
    var feature: String?
    var tier: String?
    var allowed: Bool?
    var limit: Int?
    var used: Int?
    var remaining: Int?
    var period: String?
    var limits: [String: Int]?
    var remaining_by: [String: Int]?
}

// MARK: - 会员档位额度（GET /api/paywall/config → v71_skus[].includes）

struct V71HomePaywallConfig: Decodable {
    var v71_skus: [V71HomePlanSKU]?
}

struct V71HomePlanSKU: Decodable {
    var id: String?
    var name: String?
    var tier: String?
    var price: String?
    var amount: Double?
    /// 例：`完整评审 13 次/月 + 岗位对齐 10 次/月 + …`（数字由服务端 quota.* 生成）
    var includes: String?
}

/// 从 `/api/paywall/config` 的 includes 文案解析出的**档位额度**（不是剩余量）。
/// 首页“会员额度”格只依赖它 + `/api/home/status` 的 review_quota.limit；两者都没有就不显示数字。
struct V71HomePlanLimits {
    var review: Int?
    var generate: Int?
    var align: Int?
    var diag: Int?
    var coach: Int?
    var direction: Int?

    var isEmpty: Bool {
        review == nil && generate == nil && align == nil && diag == nil && coach == nil && direction == nil
    }

    /// 解析 includes：按 " + " 切段，跳过「不含…」段，取段内第一个整数。
    /// 例：`教练卡 50 次/月（每日 10 次）` → 50；`不含完整评审` → nil。
    static func parse(includes: String?) -> V71HomePlanLimits {
        var out = V71HomePlanLimits()
        guard let text = includes?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty else {
            return out
        }
        func number(after label: String) -> Int? {
            for raw in text.components(separatedBy: "+") {
                let seg = raw.trimmingCharacters(in: .whitespaces)
                guard seg.contains(label), !seg.hasPrefix("不含") else { continue }
                if let n = firstInt(in: seg) { return n }
            }
            return nil
        }
        out.review = number(after: "完整评审")
        out.generate = number(after: "完整简历生成")
        out.align = number(after: "岗位对齐")
        out.diag = number(after: "简历体检")
        out.coach = number(after: "教练卡")
        out.direction = number(after: "方向探索")
        return out
    }

    private static func firstInt(in text: String) -> Int? {
        guard let r = text.range(of: "[0-9]+", options: .regularExpression) else { return nil }
        return Int(text[r])
    }

    /// 某档位优先用月付 SKU（月额度与档位口径一致），没有再退到该档第一条。
    static func from(skus: [V71HomePlanSKU]?, tier: String) -> V71HomePlanLimits {
        guard let skus, !skus.isEmpty, tier != "free" else { return V71HomePlanLimits() }
        let candidates = skus.filter { ($0.tier ?? "").lowercased() == tier }
        guard !candidates.isEmpty else { return V71HomePlanLimits() }
        let monthly = candidates.first { ($0.id ?? "").contains("monthly") } ?? candidates[0]
        return parse(includes: monthly.includes)
    }
}

// MARK: - 面试额度（GET /api/interview/quota、/api/interview/pack、/api/interview/sessions）

/// 面试名额（P50-13 同源端点）：免费场次剩余是“免费 1 场”的唯一真实来源。
struct V71HomeInterviewQuota: Decodable {
    var full_left: Int?
    var full_used: Int?
    var quick_left: Int?
    var quick_used: Int?
    var paid: Bool?
}

/// 面试包：价格/场次读服务端配置（不写死 $9.99/5）。
struct V71HomeInterviewPack: Decodable {
    var price: String?
    var size: Int?
    var left: Int?
    var total: Int?
    var used: Int?
    var packs: Int?
    var amount: Double?
    var currency: String?
}

struct V71HomeInterviewSessions: Decodable {
    var sessions: [V71HomeInterviewSession]
}

struct V71HomeInterviewSession: Decodable {
    var id: String?
    var state: String?
    var created_at: String?

    /// 「继续上次面试」只认真正回答中的场次；finished 是答完待 finish（本版无续场入口），不算进行中。
    var isInProgress: Bool {
        switch (state ?? "").lowercased() {
        case "asking", "in_progress": return true
        default: return false
        }
    }
}

// MARK: - 简历版本史（GET /api/resume/history）

struct V71HomeHistory: Codable {
    var versions: [V71HomeResumeVersion]
}

struct V71HomeResumeVersion: Codable, Identifiable, Hashable {
    var id: String
    var source: String
    var created_at: String
    var full_text: String
    // v7.1 版本线新增/既有可选字段：服务端没返回时保持 nil。
    // is_master 在 DB 里是 INTEGER 0/1，服务端既可能下 bool 也可能下 0/1——用 FlexibleBool 两种都收。
    var is_current: V71FlexibleBool?
    var is_master: V71FlexibleBool?
    var template_id: String?
    var variant_of: String?
    var variant_mode: String?
    var generation: Int?
    var position: String?
    var text_hash: String?
    var scores: V71HomeScores?

    var isCurrent: Bool { is_current?.value == true }
    var isMaster: Bool { is_master?.value == true }
}

/// 兼容 Bool / 0-1 Int / "0"/"1"/"true" 字符串（服务端 map[string]any 的三种可能形态）。
struct V71FlexibleBool: Codable, Hashable {
    var value: Bool

    init(_ value: Bool) { self.value = value }

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let b = try? c.decode(Bool.self) {
            value = b
            return
        }
        if let i = try? c.decode(Int.self) {
            value = i != 0
            return
        }
        if let s = try? c.decode(String.self) {
            switch s.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
            case "1", "true", "yes": value = true
            case "0", "false", "no", "": value = false
            default:
                throw DecodingError.dataCorruptedError(in: c, debugDescription: L10n("Unable to parse boolean value: {0}", s))
            }
            return
        }
        throw DecodingError.typeMismatch(Bool.self, DecodingError.Context(
            codingPath: decoder.codingPath, debugDescription: L10n("Expect Bool / 0-1 / String Boolean")))
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(value)
    }
}

struct V71HomeScores: Codable, Hashable {
    var resume: Double?
    var ability: Double?
    var m2: Int?
}

// MARK: - 简历 Profile（只取问候语需要的姓名；其它字段忽略）

struct V71HomeProfile: Codable {
    var name: String?
}
