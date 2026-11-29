// Models.swift — 全部 API 载荷模型（与服务端信封 data 结构一一对应）。
import Foundation

// MARK: 账号

struct Account: Codable, Identifiable {
    let id: String
    let email: String
    let display_name: String?
    let tier: String?
    let is_device: Bool? // v3.9.6：本机账户（设备号直连、未绑邮箱）
    let username: String?
    let email_verified: Bool?
}

// MARK: 付费墙

struct PaywallView_: Codable {
    let tier: String
    /// v7.1 两档层级：free | brag | standard（旧 tier 字段保留兼容）
    let v71_tier: String?
    let entitlements: [Entitlement]
    let subscription: Subscription?
    let founding_used: Int?
    let founding_cap: Int?
    struct Entitlement: Codable, Identifiable {
        let sku: String
        let source: String
        let expires_at: String?
        var id: String { sku }
    }
    struct Subscription: Codable {
        let sku: String
        let period_end: String
        let auto_renew: Bool
        let locked_price: Double?
    }
}

struct PricingConfig: Codable {
    let table: [PricingItem]
    struct PricingItem: Codable, Identifiable {
        let id: String
        let name: String
        let price: String
        let price_num: Double?
        let kind: String?
        let period: String?
        let tier: String?
        let includes: String?
        let note: String?
    }
}

// MARK: 深挖

struct DigStartBox: Codable {
    let dig: DigMeta
    let already_running: Bool?   // v3.11.0 FR-C：同账号已有进行中深挖时复用（不扣额不重建）——true 时直接续看
    struct DigMeta: Codable {
        let id: String
        let state: String
        let phases: [String]?
    }
}

// MARK: - v3.11.0 PRD v1.5：深挖实时状态（GET /api/deepdig/state 扩展契约：FR-B 真实进度 + FR-C 断点续看）

/// 深挖状态（今日页进行中卡 / 等待页 / 输入页预填 共用数据源）
struct DigStateBox: Codable {
    let has_dig: Bool
    let dig_id: String?
    let mode: String?
    let state: String?              // digging | fire1_done | reported | failed（服务端原始值）
    let created_at: String?
    let stages: [DigStage]?         // 完整阶段列表（含首项「读取简历」；jd_resume 模式含 JD 三层解码）
    let stage: String?              // 当前阶段键
    let stage_index: Int?           // 当前第几阶段（1-based）
    let stages_total: Int?
    let stage_label: String?        // 阶段中文名（服务端下发，与本地文案同源）
    let progress: Int?              // 服务端权威进度 0-100（运行中封顶 97；reported=100）
    let chars_out: Int?
    let chars_expected: Int?
    let elapsed_sec: Int?           // 本单已用时（秒）
    let error: String?              // failed 时的用户可读失败原因
    let inputs: DigInputs?          // 本单输入回传（输入页预填 / 失败后零重新粘贴）
    let free_digs_remaining: Int?       // 免费账号本月剩余深挖次数（付费账号不下发=nil）
    let free_interviews_remaining: Int? // 免费账号今日剩余面试场次（付费账号不下发=nil）

    var isRunning: Bool { state == "digging" || state == "fire1_done" }
    var isReported: Bool { state == "reported" }
    var isFailed: Bool { state == "failed" }

    struct DigStage: Codable, Identifiable {
        let key: String
        let label: String
        var id: String { key }
    }
    struct DigInputs: Codable {
        let mode: String?
        let resume_text: String?
        let jd_text: String?
        let intent: String?
    }
}

// MARK: - v3.11.0 PRD v1.5 FR-D：历史交付简历版本库（GET /api/resume/history）

struct ResumeHistoryBox: Codable {
    let versions: [Version]
    struct Version: Codable, Identifiable {
        let id: String
        let source: String          // original | resume_1 | resume_2 | user_import
        let dig_id: String?
        let created_at: String
        let scores: ScoresSnap?
        let text_hash: String?
        let full_text: String
        let position: String?       // v5.3：目标岗位，用于 S57 课程建议/缓存隔离
        let score_card: ScoreCard?  // R12 依据卡快照（可缺省）
        // v3.14.0 FR-B B6：版本递增 + 当前交付版标记（服务端新行带 generation；旧行 nil）
        let generation: Int?
        let is_current: Bool?
    }
    struct ScoresSnap: Codable {
        let resume: Double?
        let ability: Double?
        let m2: Int?
    }
}

// MARK: - v3.11.0 PRD v1.5 FR-E：付费墙情境参数（六个触发点各自带文案，不再无差别弹价目表）

enum PaywallReason: String, Identifiable {
    case onePlusOne      // OnePlusOneResumeView 付费墙卡（免费点生成 403 后）
    case versionB        // 历史：B 版锁定 / 403（词汇已统一为简历 2）
    case interviewQuota  // InterviewHomeView 配额不足
    case sprintPack      // InterviewHomeView 冲刺包
    case growthAdvanced  // GrowthView 升级卡
    case digQuota        // v3.14.0 FR-A A7：深挖额度耗尽（D8 标记 deprecated——v4.0 起触发点切换 .roundtableNewDig；枚举保留兼容老会话数据）
    // v4.0 圆桌四触发点（§4.3-7 定案：raw-value 枚举禁止关联值——只追加无关联值 case）
    case roundtableRole     // 点锁定座位/锁定意见分区/直播 truncated 与 count 条的锁标
    case roundtablePolish   // 润色入口
    case directionRereview  // 新方向生成入口
    case roundtableNewDig   // 当月第 2 次深挖 start（替代 .digQuota 触发点）
    // v4.2 D13 预埋（下一波接线）：投递预演额度满触发点——枚举先就位，UI 触发点随后续波次接。
    case screeningFull
    // P-04 新墙位：单方向 3 轮免费重评耗尽（Wave C 加；B 波的 interviewMonthlyCap/directionQuota 各自独立追加不冲突）
    case reReviewQuota
    // v4.5 D3-2（P-41）：L0 月 2 场墙位——当月第 3 场开面拦截（InterviewHomeView POST 前客户端预判，服务端闸为准）
    case interviewMonthlyCap
    // v4.5 D2（MASTER-42 01 §4.3）：免费第 2 个方向（POST /api/directions 系 DIRECTION_QUOTA）
    case directionQuota
    // v5.0 W8（FR-50-96）：简历模板导出——导出统一墙（无新增墙位，沿用 P50-06 统一文案）
    case resumeExport
    // v7.1 P0：主流程「确认，生成简历」402——生成墙只出标准三档（02 §7.2 / 10 P1-2）
    case resumeGenerate
    // v5.0 W2-06（FR-50-29）：方向页——免费 3/4 方向润色挂墙（P50-05 逐字件）
    case directionPolish
    // r43a（P0）：主流程「开始评审」402/额度用尽——评审墙（不再只 return 无反馈）
    case resumeReview
    case generic         // 其余 / 兜底
    var id: String { rawValue }

    /// 情境卡文案（v4.0 四触发点逐字锁定 §6.6；旧触发点保留原文案）
    var contextCopy: String {
        switch self {
        case .onePlusOne: return L10n("1+1 resume has been arranged for you - pay to get the current enhanced version + switch to the customized version immediately for a fee, usually it will be published in one or two minutes")
        case .versionB: return L10n("Resume 2 · Switch to custom version ready – unlocked and delivered in full at once with Resume 1")
        case .interviewQuota: return L10n("The current quota will be reached after this practice - interviews are counted according to SKU configuration (complete/quick interview), and the interview package can be purchased continuously; it will be consumed once after starting, and there will be no refund if you quit midway.")
        case .sprintPack: return L10n("Just one sprint? Pay per session — no subscription needed.")
        case .growthAdvanced: return L10n("Growth Curve · Heat Map · Repeat - Turn every practice you practice into visible progress")
        case .digQuota: return L10n("This month’s free roundtable reviews have run out – subscribe to unlock unlimited reviews and 1+1 resumes")  // v4.4.1 D0-3：深挖术语退役
        case .roundtableRole: return L10n("The three decision-making reviews (interviewer, hiring manager, and senior management) will re-evaluate based on your latest changes - what you pay for is not inventory, but a new review")
        case .roundtablePolish: return L10n("Polish the modified paragraphs you have implemented - first deal with a few comments in the minutes, which can be used immediately after unlocking")
        case .directionRereview: return L10n("Re-evaluation in any direction - 30 copies per month, covering any real job search plan")
        case .roundtableNewDig: return L10n("The first roundtable is for free; open a new roundtable and unlock decision-making seats (pro includes unlimited new roundtables; repeated submission of the same resume within 30 days will reuse the last result)")
        case .screeningFull: return L10n("The quota for this month's application screening has been used up - the preview will continue after unlocking, and each review will be available for review")
        case .reReviewQuota: return L10n("The 3 rounds of free re-evaluations in this direction have been used up - the pass is 30 copies per month, and the sprint package is unlimited for 7 days")
        case .interviewMonthlyCap: return L10n("The interview quota has been used up - complete interviews/quick interviews will be counted according to the interview quota of the current SKU, and the interview package can continue to be purchased; it will be consumed once after starting, and no refund will be given if you exit midway.")
        case .directionQuota: return L10n("New directions are pass rights - 30 directions are re-evaluated and generated monthly")
        case .resumeExport: return L10n("The report has been completely generated - paid unlock export and interview quota; interview quota is calculated according to SKU configuration")  // r26：不承诺无限面试
        case .resumeGenerate: return L10n("Report and modification confirmed - upgrade to standard membership and generate a complete master resume")  // v7.1 生成墙（不含价格，价格由配置下发）
        case .directionPolish: return L10n("The first direction is included - unlock unlimited direction polishing and exporting")  // v5.0 W2-06：P50-05 逐字件
        case .resumeReview: return L10n("This month's five-seat reviews are used up - upgrade to Standard to keep reviewing; your resume and inputs are saved.")  // r43a：评审墙
        case .generic: return L10n("Roundtable review · Long-distance race to the end - one price, full application")  // v4.4.1 D0-3：深挖术语退役
        }
    }

    /// v4.0 白盒情境文案（带 payload 时优先：该角色 N 条意见 + 认领维度 + teaser 预告制）
    /// v4.2 D13：.screeningFull 白盒同款纪律——三计数 + 缺失词名单 + 快改 teaser（服务端 gate
    /// 侧同名数据直拼，不客户端二次发挥；缺 payload 时回落基线 contextCopy）
    func contextCopy(payload: PaywallPayload?) -> String {
        guard let p = payload else { return contextCopy }
        if self == .screeningFull {
            var copy = ""
            if let h = p.hits, let m = p.misses, let r = p.redundant {
                copy = L10n("Hit {0} · Missing {1} · Redundant {2} - Complete comparison, step-by-step modifications and AI preliminary screening official's comments, presented immediately after unlocking this round", h, m, r)
            }
            if let terms = p.missingTerms, !terms.isEmpty {
                copy += (copy.isEmpty ? "" : "\n") + L10n("Missing words: {0}", terms.prefix(12).joined(separator: L10nPunct.list))
            }
            if let t = p.fixHintTeaser, !t.isEmpty { copy += "\n" + L10nPunct.quoted(t) }
            return copy.isEmpty ? contextCopy : copy
        }
        guard self == .roundtableRole else { return contextCopy }
        var copy = ""
        if let n = p.opinionCount, n > 0 {
            copy += L10n("{0} formed {1} comments to be unlocked - after unlocking, they will be reviewed again based on your latest modifications (the number of comments may be different from the current round).", p.roleName ?? L10n("Decision review"), n)
        } else {
            copy = contextCopy
        }
        if let dims = p.dimensions, !dims.isEmpty {
            let names = dims.compactMap { RTDimension.names[$0] }.joined(separator: L10nPunct.list)
            if !names.isEmpty { copy += L10n("Claimed dimensions: {0}.", names) }
        }
        if let t = p.teaser, !t.isEmpty { copy += "\n" + L10nPunct.quoted(t) }
        return copy.isEmpty ? contextCopy : copy
    }
}

/// v4.0 白盒情境数据（§4.3-7：PaywallContext 新增 payload 字段——情境数据走 struct，不走枚举关联值）
struct PaywallPayload {
    var role: String?
    var roleName: String?      // 角色短头衔（服务端未下发时本地映射）
    var opinionCount: Int?
    var teaser: String?
    var dimensions: [String]?
    // v4.2 F3：rt_paywall_show 的 entry 枚举（§5.10：seat_lock/radar_lock/truncated_tap/
    // complete_card/polish_btn/direction_btn/new_dig/screening_full——调用点显式携带，缺省由 reason 映射）
    var entry: String?
    // v4.2 D13：.screeningFull 独用扩展字段组（白盒情境卡：命中/缺失/冗余三计数 + 缺失词名单 +
    // 快改 teaser——服务端闸门态 report.paywall_payload 直传；其它 reason 一律不携带，不共用）
    var hits: Int?
    var misses: Int?
    var redundant: Int?
    var missingTerms: [String]?
    var fixHintTeaser: String?
    init(role: String? = nil, opinionCount: Int? = nil, teaser: String? = nil, dimensions: [String]? = nil, entry: String? = nil,
         hits: Int? = nil, misses: Int? = nil, redundant: Int? = nil, missingTerms: [String]? = nil, fixHintTeaser: String? = nil) {
        self.role = role
        self.roleName = RTRole.shorts[role ?? ""]
        self.opinionCount = opinionCount
        self.teaser = teaser
        self.dimensions = dimensions
        self.entry = entry
        self.hits = hits
        self.misses = misses
        self.redundant = redundant
        self.missingTerms = missingTerms
        self.fixHintTeaser = fixHintTeaser
    }
}

struct PaywallContext: Identifiable {
    let reason: PaywallReason
    // v4.0：白盒情境数据（nil = 旧触发点/无情境——文案回落 contextCopy 基线）
    var payload: PaywallPayload?
    init(reason: PaywallReason, payload: PaywallPayload? = nil) {
        self.reason = reason
        self.payload = payload
    }
    var id: String { reason.rawValue + (payload?.role ?? "") }
}

struct DigReport: Codable {
    let dig_id: String
    let state: String
    let tier: String
    let phases: [String]
    let scores: Scores
    // v3.14.1 FR-C1（决策 #22 提前）：_display 双轨收编——服务端 scores_display 优先
    //（服务端热更 score_calib 后 iOS 不发版口径即跟随），客户端 InteractMath mirror（n=5）兑底。
    // 旧报告/未下发时 nil → mirror；raw 字段原样保留（DB/旧客户端兼容）。
    let scores_display: ScoresDisplay?
    let position: Position
    let salary_band: SalaryBand?   // v3.11.0 FR-A：全局钱途档已下线——服务端停填后恒为 nil；字段保留仅为旧缓存报告解码兼容（所有展示位已删）
    let directions: [DirectionCard]
    let underrated_things: [String]
    let gap_items: [GapItem]
    let resume_versions: ResumeVersions
    let version_compare: [[String: String]]?   // 同一条 bullet 两版对照（全员可见——营销渗透）
    let first_batch_questions: [String]?
    let jd_decode: JDDecode?
    let prediction_list: [Prediction]?
    let market_calibration: MarketCalibration?
    // v3.10.0 PRD v1.4：评分依据卡 + 交互确认层（旧报告无此字段=nil——P0 无角标、P2/P3 不渲染）
    let score_cards: ScoreCardsBox?
    let interact: InteractBox?

    struct Scores: Codable {
        let resume: Double
        let ability: Double
    }
    // v3.14.1 FR-C1：服务端 reportView.ScoresDisplay 同构（{resume, ability}，1 位小数）
    struct ScoresDisplay: Codable {
        let resume: Double?
        let ability: Double?
    }
    /// 分数统一读法（FR-C1）：简历分——_display 优先，smoothInt mirror（n=5）兑底。
    /// 全 App 分数展示一律经此（Int 展示位；1 位小数展示位用 resumeDisplay1）。
    var resumeDisplay: Int {
        if let d = scores_display?.resume { return Int(d.rounded()) }
        return InteractMath.smoothInt(scores.resume, n: 5)
    }
    /// 分数统一读法（FR-C1）：能力分（同构）
    var abilityDisplay: Int {
        if let d = scores_display?.ability { return Int(d.rounded()) }
        return InteractMath.smoothInt(scores.ability, n: 5)
    }
    /// 分数统一读法（FR-C1）：简历分 1 位小数版（分数条/增量展示位，样式同 1+1 scoreBar）
    var resumeDisplay1: Double {
        if let d = scores_display?.resume { return (d * 10).rounded() / 10 }
        return InteractMath.smooth1(scores.resume, n: 5)
    }
    /// 分数统一读法（FR-C1）：能力分 1 位小数版
    var abilityDisplay1: Double {
        if let d = scores_display?.ability { return (d * 10).rounded() / 10 }
        return InteractMath.smooth1(scores.ability, n: 5)
    }
    struct Position: Codable {
        let percentile: Double
        let wording: String
        let pool: String
    }
    // v3.14.0 A3 热修：DirectionCard 补 Hashable（navigationDestination(item:) 的绑定类型要求；
    // 成员全值类型 + id=String，Swift 自动合成 ==/hash，零手写）。id 冲突时可用 Hashable
    // 的 title 兼容，但 Identifiable 语义不变。
    struct DirectionCard: Codable, Identifiable, Hashable {
        let title: String
        let why: String
        let pool_position: String
        let gaps: [String]
        let underrated: String
        // v3.8 资产库增量（服务端 v3.6 起下发；旧报告缺省 nil——UI 各处判空降级，不砸不崩）
        let dimension_scores: DimensionScores?      // 五维能力（雷达图燃料）
        let evidence: [DirectionEvidence]?          // 逐字证据链（服务端硬闸校验后存活）
        let salary_estimate: SalaryEstimate?        // 该方向薪资估算（entry/median/note）
        let expected_score_range: [Double]?         // 补齐差距后的可达分区间（对账承诺）
        let job_keywords: [String]?                 // v3.8 投递搜索词（去投递入口直连职位列表）
        var id: String { title }
    }
    struct GapItem: Codable, Identifiable {
        let id: String
        let title: String
        let desc: String
        let priority: String
        let confidence: Double
        let status: String
        let reconciliation: String?   // v3.8 对账纪律：这个置信度从素材哪里得出（一句话）
    }
    struct ResumeVersions: Codable {
        let a: ResumeVersion
        let b: ResumeVersion
    }
    struct ResumeVersion: Codable {
        let id: String?
        let locked: Bool
        let unlock_note: String?
        let full_text: String?
        let sections: [ResumeSection]?
        struct ResumeSection: Codable {
            let heading: String?
            let items: [ResumeItem]?
            struct ResumeItem: Codable {
                let text: String
                let locked: Bool?
            }
        }
    }
    struct JDDecode: Codable {
        let surface: [String]?
        let real: [RealItem]?
        let latent: [String]?
        struct RealItem: Codable {
            let jd_says: String
            let actually_wants: String
            let why: String
        }
    }
    struct Prediction: Codable, Identifiable {
        let question: String
        let probability: String
        let struck: Bool
        var id: String { question }
    }
    struct MarketCalibration: Codable {
        let pool: String
        let vs_pool: [VSItem]?
        struct VSItem: Codable {
            let dim: String
            let you: String
            let pool_top25: String
        }
    }
}

// MARK: - 钱途档位（v3.6：能力分→薪资档；梯子+当前档+下一档，档位由服务端确定性换算）
// v3.10.0 重构时此结构体被误删（只剩 MARK 注释）导致 DigReport/GrowthView.ReverifyBox 编译失败——v3.10.2 原样恢复

struct SalaryBand: Codable {
    let current: Band
    let next: NextBand?
    let ladder: [Band]
    let note: String?

    struct Band: Codable, Identifiable {
        let band: String      // P1..P5
        let label: String     // 档位名（入门执行/独立负责/…）
        let range: String     // 月薪区间（如 9-14K）
        let min_ability: Double?
        var id: String { band }
    }
    struct NextBand: Codable {
        let band: String
        let label: String
        let range: String
        let ability_needed: Double   // 距下一档还差多少能力分
        let gaps: [String]?          // 升档缺口（优先级最高的前几条差距）
    }
}

// MARK: - v3.10.0 PRD v1.4 赋分体系模型

/// 评分依据卡（R12：无依据不入账——基准 74 怎么来的唯一数据源）
struct ScoreCardsBox: Codable {
    let resume: ScoreCard?
    let ability: ScoreCard?
    let benchmark: [BenchmarkItem]?
}

struct ScoreCard: Codable {
    let total: Double
    let dimensions: [Dim]

    struct Dim: Codable, Identifiable {
        let name: String
        let max: Int
        let score: Int
        let items: [Item]?
        var id: String { name }

        struct Item: Codable, Identifiable {
            let quote: String?
            let type: String     // deduction | strength
            let reason: String
            let points: Int
            var id: String { (quote ?? "") + reason }
        }
    }
}

/// 行业基准四态（have/unwritten/gap/terminology 分开单列）
struct BenchmarkItem: Codable, Identifiable {
    let topic: String
    let state: String    // have | unwritten | gap | terminology
    let evidence: String?
    let action: String?
    var id: String { topic + state }
}

/// 交互确认层（P2）：体检卡 + 分数状态
struct InteractBox: Codable {
    let segments: [InteractSegment]
    let score_state: InteractScoreState
}

struct InteractSegment: Codable, Identifiable {
    let id: String
    let seq: Int
    let quote: String
    let verdict: String          // 说得好 | 有问题
    let issues: [String]?
    let suggestion: String
    let question: String
    let suggestion_class: String // safe | gap
    let default_action: String   // adopted | none
    var status: String           // pending | adopted | edited | rejected（服务端权威；客户端乐观更新）
    var edited_text: String?     // 编辑落地的最终文本

    var isSafe: Bool { suggestion_class == "safe" }
}

/// 赋分公式同源（服务端 score 包 ↔ 客户端预览；FR8.8 同公式对账）
enum InteractMath {
    static func weight(safeCount: Int) -> Double { safeCount > 10 ? 20.0 / Double(safeCount) : 2.0 }
    static func points(status: String, safeCount: Int) -> Double {
        let w = weight(safeCount: safeCount)
        switch status {
        case "adopted": return w
        case "edited": return w / 2.0
        default: return 0
        }
    }
    static func bonus(segments: [InteractSegment]) -> Double {
        let safe = segments.filter { $0.isSafe }
        guard !safe.isEmpty else { return 0 }
        let sum = safe.reduce(0.0) { $0 + points(status: $1.status, safeCount: safe.count) }
        return min(sum, 20)
    }
    static func final(s0: Double, bonus: Double) -> Double { min(s0 + bonus, 100) }
    static func processedCount(_ segments: [InteractSegment]) -> Int {
        segments.filter { $0.status != "pending" }.count
    }

    // MARK: - v3.13.0 FR-A 分数贝叶斯平滑（客户端镜像；服务端出分口权威，A7-2）
    //
    // display = C + (raw − C) × n/(n + m)；raw 预钳 [0,100]；n=证据单元数。
    // 100 为渐近线：m>0 且 C<100 ⇒ 有限 n 永达不到；disabled/无效配置 ⇒ 直出 raw。
    // calib 常数从 /api/config/public 的 score_calib 下发（AppState.loadPublicConfig 启动拉取）；
    // 拉取失败/旧服务端 ⇒ 离线兑底 65/2/enabled（A7-2 口径）。

    /// 平滑校准（热更：bootstrap 拉取后覆盖；默认离线兑底）
    static var calib: ScoreCalib = ScoreCalib(enabled: true, priorC: 65, priorM: 2)

    /// 镜像平滑（与服务端 score.Smooth 同公式；QA 断言服务端 _display 与此逐点相等 ±0.01，A8-6）
    static func smooth(raw: Double, n: Int) -> Double {
        let c = calib
        var r = raw.isNaN ? 0 : raw
        r = min(max(r, 0), 100)
        guard c.enabled, c.priorM > 0, c.priorC >= 0, c.priorC < 100 else { return r }
        let nn = max(n, 0)
        let w = Double(nn) / (Double(nn) + c.priorM)
        return c.priorC + (r - c.priorC) * w
    }

    /// 分数本体显示（现网习惯取整）
    static func smoothInt(_ raw: Double, n: Int) -> Int { Int((smooth(raw: raw, n: n)).rounded()) }

    /// 过渡/增量显示（保留一位小数）
    static func smooth1(_ raw: Double, n: Int) -> Double { (smooth(raw: raw, n: n) * 10).rounded() / 10 }

    /// 1+1 简历分展示口径（A8-3）：s0 镜像（n=5）→ final 镜像（n=5+已处理）与增量（展示差，1 位小数）。
    /// 不变式②在 RAW 层执法（服务端 EnforceM2）；展示层两把尺子各自平滑互不传染
    /// （顶格 M2 被 EnforceM2 拉至 100 时 tab1=90 / tab0=95.3——证据权重差异的诚实展示，见交付报告偏差 d）。
    static func onePlus1Display(s0Raw: Double, finalRaw: Double, processed: Int) -> (s0: Double, final: Double, delta: Double) {
        let nF = 5 + max(processed, 0)
        let s0d = smooth(raw: s0Raw, n: 5)
        let fd = smooth(raw: finalRaw, n: nF)
        let s0v = (s0d * 10).rounded() / 10
        let fv = (fd * 10).rounded() / 10
        let dv = ((fd - s0d) * 10).rounded() / 10
        return (s0: s0v, final: fv, delta: dv)
    }
}

/// 平滑校准参数（/api/config/public → score_calib；v3.13.0 FR-A）
struct ScoreCalib: Codable {
    var enabled: Bool
    var priorC: Double
    var priorM: Double
    enum CodingKeys: String, CodingKey {
        case enabled
        case priorC = "prior_c"
        case priorM = "prior_m"
    }
}

struct InteractScoreState: Codable {
    let s0: Double
    let confirmed_bonus: Double
    let projected: Double
    let processed: Int
    let total: Int
    let ledger: [LedgerLine]?

    struct LedgerLine: Codable, Identifiable {
        let index: Int
        let status: String
        let points: Double
        var id: Int { index }
    }
}

/// 交互确认提交回执（POST /api/deepdig/interact）
struct InteractReplyBox: Codable {
    let s0: Double
    let confirmed_bonus: Double
    let projected: Double
    let processed: Int
    let total: Int
}

/// 1+1 生成任务发起回执
struct OnePlus1StartBox: Codable {
    let job_id: String
    let snapshot_id: String?
    let state: String
    let snapshot_version: Int?
}

/// 1+1 生成状态（轮询）
struct OnePlus1StatusBox: Codable {
    let job_id: String
    let state: String          // pending | running | done | failed
    let error: String?
    let locked: Bool?
    let unlock_note: String?
    let snapshot_version: Int?
    let resume_1: OnePlus1Doc?
    let resume_2: OnePlus1Doc?
    let m2: Int?
    let m2_enforced: Bool?
    let resume_1_final: Double?
    let confirmed_bonus: Double?
    // v3.13.0 FR-A：展示口径增量字段（服务端出分口权威；旧服务端/老结果无此字段=nil——
    // 客户端回退镜像公式，A7-2）
    let s0_display: Double?
    let resume_1_final_display: Double?
    let confirmed_bonus_display: Double?
    let m2_display: Double?
    let defense_card: [DefenseItem]?
    let coverage_1: OnePlus1Coverage?
    let coverage_2: OnePlus1Coverage?
    let match_factors: MatchFactorsBox?
    let r7_misses: [R7Miss]?
    // v3.14.0 FR-B B3：补发的存量字段 + 版本卡元数据（旧服务端缺省=nil——判空降级）
    let structure_2: Structure2Box?
    let focus_2: Focus2Box?
    let diff_1: DiffBox?
    let diff_2: DiffBox?
    let job_kind: String?          // oneplus1 | ondemand
    let created_at: String?
    let generated_at: String?

    struct OnePlus1Doc: Codable {
        let sections: [Section]
        let positioning: String?
        let full_text: String?
        let change_log: [ChangeLogItem]?
        let locked: Bool?
        // v3.14.0 FR-B：简历 2 重构思路（订阅；S27 v2 产物才有）
        let rebuild_thesis: String?

        struct Section: Codable, Identifiable {
            let heading: String
            let items: [Item]
            var id: String { heading }
            struct Item: Codable, Identifiable {
                let text: String?
                let locked: Bool?
                var id: String { (text ?? "") + (locked.map(String.init) ?? "") }
            }
        }
    }

    struct ChangeLogItem: Codable, Identifiable {
        let segment_id: String?
        let before: String
        let after: String
        let reason: String
        var id: String { before + after }
    }
}

struct OnePlus1Coverage: Codable {
    let woven_keywords: [String]?
    let missing: [Missing]?

    struct Missing: Codable, Identifiable {
        let keyword: String
        let note: String?
        var id: String { keyword }
    }
}

struct DefenseItem: Codable, Identifiable {
    let claim: String
    let question: String
    let answer_skeleton: String
    let risk: String   // green | yellow | red
    var id: String { claim + question }
}

// MARK: - v3.14.0 FR-B：1+1 程序级行级 diff / 结构检查 / 聚焦投影（与服务端 diff.go 同构）

struct DiffStatsBox: Codable {
    let added: Int
    let rewritten: Int
    let removed: Int
    let kept: Int
    let orig_lines: Int
    let new_lines: Int
}

struct DiffBlockBox: Codable, Identifiable {
    let op: String          // keep | add | remove | rewrite
    let before: String?
    let after: String?
    let reason_kind: String? // confirmed | explained | minor_rewrite | pivot_cut
    let reason: String?
    var id: String { (op ?? "") + "|" + (before ?? "") + "|" + (after ?? "") }
}

struct DiffBox: Codable {
    let stats: DiffStatsBox?
    let blocks: [DiffBlockBox]?
    let titles: [String]?   // 免费层投影：前 3 条改动标题（无正文）
}

struct Structure2Box: Codable {
    let checks: [Bool]?
    let notes: [String]?
}

struct Focus2Box: Codable {
    let related_ratio: Double?
    let removed_note: String?
}

// MARK: - v3.14.0 FR-A：备考卡（interview_plans）

struct InterviewPlanList: Codable {
    var plans: [InterviewPlanBox]
}

struct InterviewPlanBox: Codable, Identifiable {
    let id: String
    let company: String
    let jd_text: String
    let interview_at: String?
    let status: String        // active | archived
    let created_at: String?

    /// JD 摘要（前 60 字，卡片副行）
    var jdSummary: String {
        let t = jd_text.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.count > 60 ? String(t.prefix(60)) + "…" : t
    }

    /// 面试时间显示（2026-11-08 14:30）
    var interview_at_display: String? {
        guard let at = interview_at, !at.isEmpty else { return nil }
        return String(at.prefix(16)).replacingOccurrences(of: "T", with: " ")
    }

    /// 倒计时文案（有 interview_at 且未过时）
    var countdownText: String? {
        guard let at = interview_at, !at.isEmpty,
              let d = ISO8601DateFormatter().date(from: at) else { return nil }
        let sec = d.timeIntervalSinceNow
        if sec <= 0 { return nil }
        if sec < 3600 { return L10n("{0} minutes left", Int(sec / 60)) }
        if sec < 86400 { return L10n("{0} hours left", Int(sec / 3600)) }
        return L10n("{0} days left", Int(sec / 86400))
    }
}

struct MatchFactorsBox: Codable {
    let coverage: Factor
    let focus: Factor
    let structure: Factor

    struct Factor: Codable {
        let score: Int
        let max: Int
        let detail: [String]?
    }
}

struct R7Miss: Codable, Identifiable {
    let segment_id: String
    let text: String
    let points: Double
    var id: String { segment_id }
}

/// 能力分曲线（GET /api/score/ability/curve）
struct AbilityCurveBox: Codable {
    let baseline: Double
    let points: [Point]

    struct Point: Codable, Identifiable {
        let session_id: String
        let ts: String
        let m: Double
        let official_after: Double
        let tier_counts: TierCounts?
        var id: String { session_id }
    }

    struct TierCounts: Codable {
        let good: Int
        let fair: Int
        let poor: Int
    }
}

/// 主张核验地图（GET /api/score/claims）
struct ClaimsBox: Codable {
    let claims: [Claim]
    let counts: Counts
    let verified: Int
    let total: Int

    struct Claim: Codable, Identifiable {
        let id: String
        let text: String
        let dimension: String
        let status: String    // untested | good | fair | poor
        let last_session_id: String?
        let last_ts: String?
    }

    struct Counts: Codable {
        let untested: Int
        let good: Int
        let fair: Int
        let poor: Int
    }
}

// MARK: - 五维能力（v3.8 资产库：雷达图/能力条燃料；服务端 v3.6 起随方向卡下发）

struct DimensionScores: Codable, Equatable, Hashable {   // v3.14.0-hotfix2：补 Hashable——DirectionCard 的 ==/hash 自动合成需要成员类型全 Hashable（成员全 Double）
    let skill_transfer: Double   // 技能可迁移度
    let market_demand: Double    // 市场需求度
    let entry_ease: Double       // 入行友好度
    let growth_ceiling: Double   // 成长天花板
    let salary_fit: Double       // 薪资匹配度

    /// 维度键 → 中文名（雷达图与能力条的统一标签源）
    static let dimKeys: [(key: String, label: String, hint: String)] = [
        ("skill_transfer",  L10n("Skills are transferable"), L10n("The proportion of existing capabilities that can be directly transferred to the past")),
        ("market_demand",   L10n("Market demand"),  L10n("The current recruitment volume and trend in this direction")),
        ("entry_ease",      L10n("Industry friendly"),  L10n("Threshold for entry with current identity")),
        ("growth_ceiling",  L10n("Growth ceiling"), L10n("Rank and salary cap after 3-5 years")),
        ("salary_fit",      L10n("Salary matching"),  L10n("The gap between entry-level salary and current level")),
    ]

    func value(forKey key: String) -> Double {
        switch key {
        case "skill_transfer": return skill_transfer
        case "market_demand": return market_demand
        case "entry_ease": return entry_ease
        case "growth_ceiling": return growth_ceiling
        case "salary_fit": return salary_fit
        default: return 0
        }
    }

    var average: Double {
        let v = [skill_transfer, market_demand, entry_ease, growth_ceiling, salary_fit]
        return v.reduce(0, +) / Double(max(v.count, 1))
    }
}

// MARK: - 方向证据（v3.8 资产库：quote 必须是简历原文逐字片段——服务端硬闸校验后才会下发）

struct DirectionEvidence: Codable, Identifiable, Hashable {   // v3.14.0-hotfix2：补 Hashable——DirectionCard 合成链（成员全 String）
    let quote: String      // 简历原文逐字片段
    let source: String     // 出处（如：简历·华东建材）
    let supports: String   // 支撑的五维字段名（skill_transfer 等）
    var id: String { quote + "·" + source }

    /// supports 键 → 五维中文名（展示用；未知键原样返回）
    var supportsLabel: String {
        DimensionScores.dimKeys.first { $0.key == supports }?.label ?? supports
    }
}

// MARK: - 方向薪资估算（v3.8 资产库：入门/中位区间 + 城市口径说明）

struct SalaryEstimate: Codable, Hashable {   // v3.14.0-hotfix2：补 Hashable——DirectionCard 合成链（成员全 String）
    let entry: String    // 入门期区间（如 12-16K/月）
    let median: String   // 中位区间
    let note: String     // 城市与口径假设
}

// MARK: 今日摸题

struct TodayBox: Codable {
    let day: String
    var questions: [TodayQuestion]   // v3.9.1：var —— 「再来一组」需原地换题（GrowthView nextBatch）
    let streak: Streak
    let tier: String
    let position_plus: Double?
    // v4.5（MASTER-42 D4）：随记字段增量（旧服务端缺省 nil——hero 对勾态/录音页门禁）
    let captured_today: Int?
    let capture_enabled: Bool?
    let has_resume: Bool?
    let sprint: SprintInfo?   // v4.5 冲刺卡数据源（无 sprint 不渲染——静态结构就位）
    struct TodayQuestion: Codable, Identifiable, Hashable {   // v3.14.0-hotfix3：补 Hashable——InterviewTabView:61 navigationDestination(item:) 的绑定类型要求（成员全 String/Bool/Double，纯合成增量）
        let id: String
        let question: String
        let source: String
        let gap_id: String?
        let gap_title: String?
        let answered: Bool
        let got_it: Bool
        let conf_before: Double?
        let conf_after: Double?
        let score: Double?
    }
    struct Streak: Codable {
        let count: Int
        let active_today: Bool
    }
}

/// v4.5 冲刺卡数据源（sprints 行投影；today.sprint=nil → 冲刺卡不渲染）
struct SprintInfo: Codable, Identifiable {
    let id: String
    let direction_id: String?
    let started_at: String?
    let ends_at: String?
}

struct AnswerBox: Codable {
    let question_id: String
    let score: Double
    let verdict: String
    let tips: [String]
    let rubric: [RubricDim]?
    let evidence: [String]?
    let gap_confidence: Double?
    let gap_confidence_delta: Double?
    struct RubricDim: Codable, Identifiable {
        let dim: String
        let score: Double
        let comment: String
        var id: String { dim }
    }
}

struct GotItBox: Codable {
    let question_id: String
    let gap_closed: Bool
    let closed_gaps_total: Int
    let position_plus: Double?
}

// MARK: 成长

struct GrowthCurveBox: Codable {
    let position_history: [PositionEvent]
    let gaps: GapStats
    let streak: TodayBox.Streak
    let confidence_events_recent: [ConfidenceEvent]
    let avg_confidence: Double?
    struct PositionEvent: Codable, Identifiable {
        let resume_score: Double
        let ability_score: Double
        let percentile: Double
        let pool: String
        let note: String
        let at: String
        var id: String { at + note }
    }
    struct GapStats: Codable {
        let open: Int
        let doing: Int
        let closed: Int
    }
    struct ConfidenceEvent: Codable, Identifiable {
        let delta: Double
        let after: Double
        let at: String
        var id: String { at }
    }
}

struct GapBoard: Codable {
    let gaps: [GapView]
    struct GapView: Codable, Identifiable {
        let id: String
        let title: String
        let desc: String
        let priority: String
        let confidence: Double
        let status: String
        let heat: String
    }
}

// MARK: 面试舱

struct IVCatalog: Codable {
    let interviewers: [Interviewer]
    let scenes: [Scene]
    let personas: [Persona]
    let profiles: [String: Profile]
    let vad: VAD
    let tts: TTSInfo
    let asr: ASRInfo?
    // v3 heartbeat/silence（旧 catalog 缺省 → 20/20 兜底）
    let idle_prompt_seconds: Int?
    let idle_abandon_seconds: Int?
    let server_timeout_seconds: Int?

    // r72：四轮 / 追问档位 / 结束阈值 / 回声参数（真实 catalog 字段）
    let rounds: [CatalogRound]?
    let followup_tiers: [CatalogFollowupTier]?
    let default_tier: String?
    let followup_stop_seconds: Int?
    let hard_stop_seconds: Int?
    let echo: CatalogEcho?
    let idle: CatalogIdle?
    // r84 面试交互参数（旧后端缺省 → 客户端默认）
    let wait_nudge_ms: Int?
    let wait_confirm_ms: Int?
    let wait_force_end_ms: Int?
    let wait_confirm_timeout_ms: Int?
    let wait_max_continue: Int?
    let answer_end_ms: Int?
    let asr_extend_max: Int?
    let asr_extend_ms: Int?
    let echo_guard_ms: Int?
    let echo_window_ms: Int?
    let finish_phrases_zh: [String]?
    let finish_phrases_en: [String]?
    let preflight_timeout_ms: Int?
    let submit_timeout_ms: Int?
    let submit_max_failures: Int?
    struct Interviewer: Codable, Identifiable {
        let id: String
        let name: String
        let gender: String
        let style: String
        let persona: String
        let desc: String
    }
    struct Scene: Codable, Identifiable {
        let key: String
        let name: String
        let weights: [String]
        let locale: String
        var id: String { key }
    }
    struct Persona: Codable, Identifiable {
        let key: String
        let name: String
        let tts_rate: Double?      // v3.12.0（FR-B）：人格语速倍率（服务端 catalog 本就下发，端侧本包起解码；缺省 1.0）
        let tts_pitch_hz: Double?  // v3.12.0（FR-B）：人格音高偏移 Hz（缺省 0）
        var id: String { key }

        /// 端侧声学参数（IVVoiceProfile 消费；字段缺失/旧后端 → 中性 = v3.11.0 端侧行为）
        var voice: IVPersonaVoice {
            IVPersonaVoice(rate: tts_rate ?? 1.0, pitchHz: tts_pitch_hz ?? 0)
        }
    }
    struct CatalogRound: Codable, Identifiable {
        let key: String
        let name: String
        let seat: String
        let bank_size: Int
        let question_count: Int
        let difficulty_min: Double?
        let difficulty_max: Double?
        let role_brief: String?
        let focus: String?
        let avoid: String?
        var id: String { key }
    }
    struct CatalogFollowupTier: Codable, Identifiable {
        let key: String
        let name: String
        let followups: Int
        let units: Int
        let `default`: Bool?
        var id: String { key }
    }
    struct CatalogEcho: Codable {
        let silence_enabled: Bool?
        let guard_ms: Int?
        let window_ms: Int?
        let window_factor: Double?
        let barge_in_sustain_ms: Int?
    }
    struct CatalogIdle: Codable {
        let prompt_seconds: Int?
        let abandon_seconds: Int?
    }
    struct Profile: Codable {
        let duration_sec: Int
        let question_count: Int
        let max_followups_per_question: Int
    }
    struct VAD: Codable {
        let silence_ms: Int
        let rounds: Int
        let min_answer_ms: Int
        let max_answer_sec: Double?
        let barge_in_sustain_ms: Int
        let noise_mult: Double
        let thresh_min: Double
        let thresh_max: Double
        let closing_silence_ms: Int
        let nudge_start_ms: Int
        let soft_wrap_seconds: Int
        let first_round_ms: Int
        // r84 optional
        let wait_nudge_ms: Int?
        let wait_confirm_ms: Int?
        let wait_force_end_ms: Int?
        let wait_confirm_timeout_ms: Int?
        let wait_max_continue: Int?
        let answer_end_ms: Int?
        let asr_extend_max: Int?
        let asr_extend_ms: Int?
        let echo_guard_ms: Int?
        let echo_window_ms: Int?
        let revive_sustain_ms: Int
        let revive_gap_ms: Int
        let revive_max: Int
        let revive_idle_ms: Int? // v3.5：复活倾听空闲上限（缺省 12s）
    }
    struct TTSInfo: Codable {
        let triple: [String]
        let fps: Int
        let tl_pipeline: String
        let question_track: String? // v3.9：出题语音轨道（client=App 本地合成零成本；server=服务端三件套；nil=旧后端）
        let voice_en: String? // r72：英文 TTS 优先音色（identifier 或系统音色名；nil=旧后端）
    }
    /// v3.9：作答转写轨道（工作流 iv_asr 节点投影；nil=旧后端，走冲刺云端/日常端侧旧语义）
    struct ASRInfo: Codable {
        let chunk_seconds: Int?
        let answer_track: String?        // 日常场（client | server）
        let answer_track_sprint: String? // 冲刺场
    }
}

struct IVCreateBox: Codable, Hashable {
    let session: IVSession
    let first: IVQuestion
    // r26：开面即扣后返回的面试权益快照（remaining/limit/source；旧服务端为 nil）
    let entitlement: IVInterviewEntitlement?
    let quota: IVInterviewEntitlement?
}

// MARK: - r26 面试权益（完整面试 / 快面 / 面试包）

struct IVInterviewEntitlement: Codable, Hashable {
    let tier: String?
    let source: String?      // sku | free
    let sku: String?
    let full: IVInterviewGrant?
    let quick: IVInterviewGrant?
    let pack_left: Int?

    struct IVInterviewGrant: Codable, Hashable {
        let feature: String?
        let source: String?  // sku | free | pack
        let sku: String?
        let limit: Int?
        let remaining: Int?
        let period: String?
        let expires_at: String?
        let units: Int?
        let units_limit: Int?
    }

    var fullRemaining: Int { full?.remaining ?? 0 }
    var fullLimit: Int { full?.limit ?? 0 }
    var quickRemaining: Int { quick?.remaining ?? 0 }
    var quickLimit: Int { quick?.limit ?? 0 }
    var packLeft: Int { pack_left ?? 0 }
    /// r72：面试钱包以半次单位存；优先新字段，旧服务端回退「次 ×2」。
    // r72 服务端 grant.remaining/limit 已经是半次单位（不再乘 2）
    var fullUnits: Int { full?.units ?? fullRemaining }
    var fullUnitsLimit: Int { full?.units_limit ?? fullLimit }
    /// 完整面试可用 = SKU/免费额度 或 面试包次数。
    var canStartFull: Bool { fullRemaining > 0 || packLeft > 0 }
    var canStartQuick: Bool { quickRemaining > 0 }
    var sourceLabel: String {
        if source == "sku" {
            if let sku, !sku.isEmpty { return L10n("SKU entitlements · {0}", sku) }
            return L10n("SKU entitlements")
        }
        return L10n("Free credits")
    }
}

/// r26：GET /api/interview/quota（名额横幅/付费墙面试额度卡共用）。
struct IVQuotaBox: Codable {
    let paid: Bool?
    let tier: String?
    let source: String?
    let sku: String?
    let quick_left: Int?
    let full_left: Int?
    let quick_limit: Int?
    let full_limit: Int?
    let quick_used: Int?
    let full_used: Int?
    let pack_left: Int?
    let pack_size: Int?
    // r72：半次单位（1 次 = 2 单位）；旧服务端缺失则回退旧字段
    let full_units: Int?
    let full_units_limit: Int?
    let quick_units: Int?
    let quick_units_limit: Int?
    let entitlement: IVInterviewEntitlement?
    let quota: IVInterviewEntitlement?

    var ent: IVInterviewEntitlement? { entitlement ?? quota }

    /// r72：半次单位余额；优先顶层新字段，其次 entitlement，最后旧字段 ×2。
    var fullUnits: Int { full_units ?? ent?.fullUnits ?? (full_left ?? 0) }
    var fullUnitsLimit: Int { full_units_limit ?? ent?.fullUnitsLimit ?? (full_limit ?? 0) }
    var quickUnits: Int { quick_units ?? ent?.quick?.units ?? ent?.quick?.remaining ?? (quick_left ?? 0) }
    var quickUnitsLimit: Int { quick_units_limit ?? ent?.quick?.units_limit ?? ent?.quick?.limit ?? (quick_limit ?? 0) }
}

struct IVSession: Codable, Identifiable, Hashable {
    let id: String
    let mode: String
    let type: String
    let scene: SceneRef
    let persona: String
    let interviewer: String
    let state: String
    let voice: Bool
    let q_total: Int
    let q_index: Int
    let followup_count: Int
    let followup_max: Int
    let remaining_sec: Int
    let cloud: Bool? // v3.5：冲刺场（云端轨；日常场 nil/false）
    // r26：本场主面试官（四席不是四轮——只显示这一位）
    let seat: String?
    let seat_name: String?
    let main_interviewer: String?
    // r28：本场出题实际复用的「所选简历版本」评审资产（旧服务端 nil/空）
    let review_asset_id: String?
    let review_findings_count: Int?
    // v3.14.0 FR-A A5：本场 JD（live 实战预演建场时可选携带；房间 headerBar 徽标 + S14 出题 vars）
    let jd_text: String?
    // v5.0（P50-13 ⑥⑦）：场次均分（服务端 List AVG(interview_turns.score)——折线图与最近十次单源）
    let avg_score: Double?
    let position: String?
    let company: String?
    let report_pending: Bool?
    // r72：轮次 / 追问档位 / 总题位（含追问）/ 本场扣的半次单位
    let round: String?
    let followup_tier: String?
    let planned_questions: Int?
    let credits_units: Int?
    // r72：出题语言（en/zh；可能暂空 → 客户端按简历/岗位文本回退）
    let question_language: String?
    // 会话详情/建场若下发简历正文，用于语言回退（旧后端 nil）
    let resume_text: String?
    struct SceneRef: Codable, Hashable {
        let key: String
        let name: String
    }
}

struct IVQuestion: Codable, Identifiable, Hashable {
    let qid: String
    let kind: String
    let question: String
    let intent: String?
    let test_points: [String]?
    let source: String?
    let audio: IVAudio?
    // r72：题库难度（0..1）与考察维度；旧后端 nil 不展示
    let difficulty: Double?
    let dimension: String?
    let followup_hint: String?
    var id: String { qid }
    struct IVAudio: Codable, Hashable {
        let key: String
        let dur: Double
        let wav: String
        let vis: String
        let tl: String
    }
}

// v3.9.15：端侧实时转写上传回执（服务端完成词兜底检测）
struct IVPartialAck: Codable {
    let ok: Bool
    let done: Bool
}

/// v3: POST /api/interview/sessions/{sid}/heartbeat（asking 阶段）
struct IVHeartbeatBox: Codable {
    let idle_prompt_seconds: Int?
    let idle_abandon_seconds: Int?
    let server_timeout_seconds: Int?
}

/// r72：面试页粘贴/上传简历 → 落 resume_history（source=interview_paste/interview_upload）。
struct InterviewResumeBox: Codable {
    let history_id: String?
    let id: String?
    let position: String?
    let direction_id: String?
    let source: String?
    var resumeID: String? { history_id ?? id }
}

// v3.9.15：简历草稿（粘贴即时落库 + 指纹）
struct ResumeDraftBox: Codable {
    let text: String
    let fingerprint: String?
    let updated_at: String?
    let chars: Int?
}

// v3.9.15：简历文件解析回执（DOCX 服务端 / PDF+TXT 端侧）
struct ResumeParseBox: Codable {
    let text: String
    let chars: Int?
    let fingerprint: String?
}

struct IVAnswerBox: Codable {
    let session_id: String
    let answered_qid: String
    let next: String
    let question: IVQuestion?
    let progress: IVProgress?
    let eval: IVEval?
    struct IVProgress: Codable {
        let answered: Int
        let total: Int
        let followups_used: Int
        let followups_max: Int
        let total_planned: Int?
    }
    struct IVEval: Codable {
        let followup: Bool?
        let followup_question: String?
        let weakest_qid: String?
        let reason: String?
        let items: [EvalItem]?
        struct EvalItem: Codable, Identifiable {
            let qid: String
            let score: Double
            let comment: String
            var id: String { qid }
        }
    }
}

struct IVReport: Codable {
    let rubric: String?
    let verdict: String?
    let score: Double?
    // v3.13.0 FR-A：报告总分平滑展示（服务端出分口；nil=旧报告——回退镜像 n=answers_count）
    let score_display: Double?
    let summary: String?
    let pressure_index: PressureIndex?
    let dimensions_light: [DimLight]?
    let dimensions: [DimFull]?
    let answers: [AnswerDetail]?
    let suggestions: [Suggestion]?
    let best_answers: [BestAnswer]?
    let coverage: Coverage?
    let upgrade_note: String?
    let ended_reason: String?
    let warnings: [String]?
    let difficulty_groups: [String: DifficultyGroup]?
    let tier: String?
    let scene: String?
    let answers_count: Int?
    // v3.10.0 PRD FR6.6：能力分账本（R1）+ 主张核验更新（R5）——旧报告无此字段=nil 判空降级
    let ability_ledger: AbilityLedger?
    let claim_updates: [ClaimUpdateItem]?
    // r26：报告只署名本场主面试官（不出现四席各一轮）
    let seat: String?
    let seat_name: String?
    let main_interviewer: String?
    // r28：本场出题复用的评审资产（该简历版本）；旧报告/无资产为 nil
    let review_asset_id: String?
    let review_findings_count: Int?
    // r76：报告权限（后端权威；旧报告缺省=true，不回归锁旧报告）
    let report_unlocked: Bool?
    let unlocked: Bool?
    let paid: Bool?

    /// 本场分数卡数据（R1：实测分/三档计数/官方分前后/逐问档位依据）
    struct AbilityLedger: Codable {
        let session_score: Double
        let tier_counts: TierCounts
        let official_before: Double
        let official_after: Double
        let n_sessions: Int
        let baseline: Double
        let per_question: [PerQuestion]?

        struct TierCounts: Codable {
            let good: Int
            let fair: Int
            let poor: Int
        }
        struct PerQuestion: Codable, Identifiable {
            let qid: String
            let question_summary: String
            let tier: String      // good | fair | poor
            let evidence_quote: String?
            let why_not_next: String?
            var id: String { qid }
        }
    }

    /// 主张核验更新行（R5：本场新核验/待复测高亮）
    struct ClaimUpdateItem: Codable, Identifiable {
        let claim_id: String
        let claim_text: String
        let dimension: String
        let tier: String
        let prev_tier: String
        var id: String { claim_id }
    }

    struct PressureIndex: Codable {
        let score: Int
        let note: String
        let escalated_units: Int
        let total_units: Int
        let composure_level: String
    }
    struct DimLight: Codable, Identifiable {
        let dim: String
        let name: String
        let level: String
        var id: String { dim }
    }
    struct DimFull: Codable, Identifiable {
        let dim: String
        let name: String
        let level: String
        let score: Double?
        let evidence: String?
        var id: String { dim }
    }
    struct GrowthAdvice: Codable, Hashable {
        var knowledge: [String] = []
        var skill: [String] = []
        var project: [String] = []
        var isEmpty: Bool { knowledge.isEmpty && skill.isEmpty && project.isEmpty }

        enum Keys: String, CodingKey {
            case knowledge, knowledge_items
            case skill, skills
            case project, projects
        }

        init(from decoder: Decoder) throws {
            // 容错：对象 / 字符串 / 数组都接受；分类值可为 String 或 [String]。
            if let single = try? decoder.singleValueContainer(), let s = try? single.decode(String.self) {
                let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
                knowledge = t.isEmpty ? [] : [t]
                return
            }
            let c = try decoder.container(keyedBy: Keys.self)
            knowledge = Self.flex(c, .knowledge) ?? Self.flex(c, .knowledge_items) ?? []
            skill = Self.flex(c, .skill) ?? Self.flex(c, .skills) ?? []
            project = Self.flex(c, .project) ?? Self.flex(c, .projects) ?? []
        }

        func encode(to encoder: Encoder) throws {
            var c = encoder.container(keyedBy: Keys.self)
            try c.encode(knowledge, forKey: .knowledge)
            try c.encode(skill, forKey: .skill)
            try c.encode(project, forKey: .project)
        }

        private static func flex(_ c: KeyedDecodingContainer<Keys>, _ key: Keys) -> [String]? {
            if let a = try? c.decode([String].self, forKey: key) { return a.filter { !$0.isEmpty } }
            if let s = try? c.decode(String.self, forKey: key) {
                return s.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : [s]
            }
            return nil
        }
    }

    struct AnswerDetail: Codable, Identifiable {
        let qid: String
        let kind: String
        let question: String
        let score: Double
        let comment: String
        let transcript_head: String?
        // A4-UI：后端新增字段（旧报告 nil → 对应块不显示）。
        var answer: String?
        var reference_answer: String?
        var growth_advice: GrowthAdvice?
        // r72：难度档位字符串（basic/standard/stretch）+ 数值 0..1 + 考察维度
        var difficulty: String?
        var difficulty_score: Double?
        var dimension: String?
        var id: String { qid }
    }
    struct DifficultyGroup: Codable {
        let count: Int?
        let avg_score: Double?
    }
    struct Suggestion: Codable, Identifiable {
        let id: String?
        let target_hint: String
        let advice: String
        let rationale: String
        let severity: String
    }
    struct BestAnswer: Codable, Identifiable {
        let qid: String
        let question: String
        let your_score: Double
        let skeleton: String
        let missing: String
        var id: String { qid }
    }
    struct Coverage: Codable {
        let session_coverage: Int
        let untested_points: [String]?
    }
}

struct IVSessionList: Codable {
    let sessions: [IVSessionRow]
    struct IVSessionRow: Codable, Identifiable {
        let id: String
        let mode: String
        let type: String
        let scene: String
        let persona: String
        let interviewer: String
        let state: String
        let q_total: Int
        let created_at: String
        let avg_score: Double?
        // v3.13.0 FR-A：场次均分平滑展示（服务端出分口；nil=旧服务端——回退镜像）
        let avg_score_display: Double?
        // v3.10.0 R11 历史场次扩展（无账本的旧场次不带——判空降级）
        let m: Double?
        let tier_counts: TierCountsLite?
        // v4.5 D3-1（P0-3 三投影键贯通）：开面锁版本落库回读——历史按简历版本分组 /
        // 报告页「回到这版简历」回链数据源（旧服务端不下发=nil 判空降级）
        let direction_id: String?
        let resume_history_id: String?
        // r26：主面试官（房间/历史/报告统一显示）
        let seat: String?
        let seat_name: String?
        let main_interviewer: String?
        // r28：该场复用的评审资产（所选简历版本）；旧服务端 nil
        let review_asset_id: String?
        let review_findings_count: Int?
        let report_pending: Bool?

        struct TierCountsLite: Codable {
            let good: Int
            let fair: Int
            let poor: Int
        }
    }
}

// MARK: 行业风向（v3.5：首页轮播数据源）

struct IndustryBrief: Codable {
    let benchmark: Benchmark
    let carousel: [Event]
    let events: [Event]
    let updated_at: String?
    struct Benchmark: Codable {
        let resume: Double
        let ability: Double
        let sample: String?
    }
    struct Event: Codable, Identifiable {
        let id: String?           // 静态种子无 id（nil 可容错）
        let company: String
        let direction: String?
        let kind: String          // hiring | layoff
        let number_label: String?
        let note: String?
        let summary: String?
        let source_name: String?  // 信源在场（不编造红线）
        let action_hint: String?  // 行动尾巴（焦虑→三步内可点动作）
        let relevance: String?
        let at: String?
    }
}

// MARK: 面试舱本地（timeline v1）

struct LipTimeline: Decodable {
    let duration_ms: Int
    let events: [LipEvent]
    let idle: IdleCfg?
    let fps: Int?
    struct LipEvent: Decodable {
        let t_ms: Int
        let frame: String?
        let cmd: String?
        let fade_ms: Int?
        enum CodingKeys: String, CodingKey {
            case t_ms, frame, cmd
            case fade_ms = "fade_ms"
        }
    }
    struct IdleCfg: Decodable {
        let loop: [String]?
        let step_ms: Int?
    }
}

struct PortraitManifest: Decodable {
    let frames: [String: FrameSpec]
    let idle: IdleSpec?
    struct FrameSpec: Decodable {
        let file: String
        let weights: [String: Double]?
    }
    struct IdleSpec: Decodable {
        let loop: [String]?
        let step_ms: Int?
    }
}

// MARK: - v4.0 圆桌评审（§5 数据契约的 iOS 侧全集）

/// 五角色键（全局锁定流水线序：ai_screen → hr → junior_interviewer → hiring_manager → executive）
enum RTRole {
    static let order = ["ai_screen", "hr", "junior_interviewer", "hiring_manager", "executive"]
    static let titles: [String: String] = [
        "ai_screen": L10n("AI preliminary screening · keyword scanning"),
        "hr": L10n("HR Manager · 8 years in technology industry recruitment"),
        "junior_interviewer": L10n("Junior Interviewer·Technical"),
        "hiring_manager": L10n("Hiring manager · Business leader"),
        "executive": L10n("Senior · Decider"),
    ]
    static let shorts: [String: String] = [
        "ai_screen": L10n("AI initial screening"), "hr": L10n("HR manager"), "junior_interviewer": L10n("First interview"),
        "hiring_manager": L10n("Hiring manager"), "executive": L10n("Executive"),
    ]
    static let colors: [String: String] = [
        "ai_screen": "blue", "hr": "yellow", "junior_interviewer": "green",
        "hiring_manager": "accent", "executive": "violet",
    ]
    static let dimensions: [String: [String]] = [
        "ai_screen": ["D1"], "hr": ["D2", "D3"],
        "junior_interviewer": ["D4", "D5", "D6"], "hiring_manager": ["D4", "D6", "D7", "D8"],
        "executive": ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"],
    ]
    static let free: Set<String> = ["ai_screen", "hr"]
    static func isPaid(_ r: String) -> Bool { !free.contains(r) }
}

/// 八维（D1-D8）名称与轴序（雷达顶点正上顺时针）
enum RTDimension {
    static let order = ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"]
    static let names: [String: String] = [
        "D1": L10n("Keywords and terms"), "D2": L10n("Format and expression"), "D3": L10n("Job fit"), "D4": L10n("Quantification of achievements"),
        "D5": L10n("Professional depth"), "D6": L10n("Detail credibility"), "D7": L10n("Growth trajectory"), "D8": L10n("Business value"),
    ]
    static func isFree(_ d: String) -> Bool { d == "D1" || d == "D2" || d == "D3" }
}

/// 直播事件（GET /api/deepdig/roundtable?cursor=）
struct RTLiveBox: Codable {
    let events: [RTEvent]
    let seats: [RTSeat]
    let finished: Bool
    let cursor_max: Int
    let headline: String?
    let closed: Bool?
    let heartbeat: Bool?
    let rt_live_enabled: Bool?
}

struct RTEvent: Codable, Identifiable {
    let seq: Int
    let t_ms: Int?
    let kind: String          // reveal | truncated | count | seat | verdict
    let role: String?
    let opinion_id: String?
    let content: String?
    let dimension: String?
    let impact: String?
    let state: String?        // seat 事件
    let headline: String?     // verdict 事件
    let closing_statement: String?
    var id: Int { seq }
    var isReveal: Bool { kind == "reveal" }
    var isTruncated: Bool { kind == "truncated" }
    var isCount: Bool { kind == "count" }
    var isSeat: Bool { kind == "seat" }
    var isVerdict: Bool { kind == "verdict" }
}

struct RTSeat: Codable, Identifiable {
    let role: String
    let state: String         // empty | seated | speaking | verdict_done
    let dimension_scores: [String: Double]?
    var id: String { role }
}

/// 会议纪要（GET /api/deepdig/roundtable/minutes）
/// v4.2 F2：顶层新增 second_round 分区（dop_ 续评存货——购买重评后的第二回合交付）
struct RTMinutesBox: Codable {
    let dig_id: String?
    let state: String?
    let headline: String?
    let closing_statement: String?
    let roles: [RTRoleEntry]
    let second_round: RTSecondRound?   // v4.2 F2：第二回合分区（旧服务端 nil → 不渲染）
    let industry_bands: [String: RTIndustryBand]?
    let dimension_ledgers: [RTDimensionLedger]?
    let hottest: [RTHottest]?
    let events_total: Int?
    let finished: Bool?
    let rt_live_enabled: Bool?
}

/// v4.2 F2：第二回合分区（minutes 顶层 second_round；items 与第一回合意见对象完全同构）
struct RTSecondRound: Codable {
    let exists: Bool
    let based_on: String?                  // "snapshot"（织入修订稿——第二回合组头角标「基于你的修改稿」）
    let eval_input_snapshot_hash: String? // 最新完成重评的织入快照哈希
    let items: [RTOpinion]?                // 每条 round=2、delta_vs_first=true；free 层仅 revealed_persist=true 意见
    let locked_count: Int?                 // free 层被锁起的第二回合意见计数（grandfather 混合态）
    let teaser: String?                    // 锁概要（服务端文案「续评已生成——解锁后查看全部第二回合意见」）
}

/// v4.2 F2：解锁重评 job 状态（GET /api/deepdig/roundtable/rereview?task_id=，缺省取最新）
struct RTRereviewBox: Codable {
    let task_id: String?
    let kind: String?      // rereview | rereview_zero_edit
    let state: String?    // running | done | failed | none（none=从未发起）
    let dig_id: String?
    let error: String?
    let result: RTRereviewResult?
    struct RTRereviewResult: Codable {
        let rereview: String?          // "done"
        let reused_inventory: Bool?    // 零编辑 → 直接揭示原 S30 存货（不重跑 LLM）
    }
}

struct RTRoleEntry: Codable, Identifiable {
    let role: String
    let title: String?
    let short: String?
    let dimensions: [String]?
    let count: Int?
    let processed: Int?
    let color: String?
    let free: Bool?
    let based_on: String?             // v4.2 F2："original"（第一回合存量——组头角标「基于你修改前的版本」）
    let round: Int?                   // v4.2 F2：1=第一回合（缺省按第一回合渲染；旧服务端 nil）
    let locked_count: Int?            // v4.2 F4 grandfather 混合态：付费角色组已 reveal 之外的待解锁计数
    let teaser: String?              // free 层付费角色概要截断
    let opinions: [RTOpinion]?       // 免费角色/pro 全量；free 层付费角色 nil 或已 reveal 子集（D5）
    let dimension_scores: [String: Double]?
    var id: String { role }
}

struct RTOpinion: Codable, Identifiable {
    let id: String
    let seq: Int?
    let role: String?
    let type: String                 // advantage | disadvantage
    let dimension: String
    let content: String
    let evidence_quote: String?
    let resume_line_ref: String?
    let industry_band: String?
    let impact: String?
    let template: RTTemplate?
    let weight: Int?
    let status: String?              // pending | accepted | edited | rejected | deferred | converted
    let edited_text: String?
    let reason: String?
    // v4.2 契约扩展（F2/F4）
    let round: Int?                 // 1=第一回合（entry.round）；2=第二回合（second_round.items）
    let delta_vs_first: Bool?       // 第二回合意见「较上一回合」差值徽标（F2.2，逐字文案）
    let revealed_persist: Bool?    // D5 grandfather：已 reveal 的意见到期后服务端永不再锁
}

struct RTTemplate: Codable {
    let pattern: String?
    let slots_hint: [String]?
    let example_filled: String?
}

struct RTIndustryBand: Codable {
    let band: String?
    let range: [Double]?
    let name: String?
}

/// 维度展示账本（§5.6.1：dim_raw + B·n/(n+m) 单调不减；free 层仅 D1-D3 下发）
struct RTDimensionLedger: Codable, Identifiable {
    let dimension: String
    let name: String?
    let raw: Double?
    let b: Double?
    let n: Int?
    let display: Double?
    let free: Bool?
    var id: String { dimension }
}

/// 最狠三条（跨角色高 impact disadvantage Top3；free 态付费条目 locked=true 仅 teaser）
struct RTHottest: Codable, Identifiable {
    let role: String?
    let opinion_id: String?
    let dimension: String?
    let impact: String?
    let teaser: String?
    let locked: Bool?
    var id: String { (opinion_id ?? "") + (role ?? "") + (dimension ?? "") }
}

/// 角色档案卡（GET /api/deepdig/roundtable/role-intro）
struct RTRoleIntroBox: Codable {
    let roles: [RTRoleCard]
    struct RTRoleCard: Codable, Identifiable {
        let role: String
        let title: String?
        let short: String?
        let manifesto: String?
        let dimensions: [String]?
        let dimension_names: [String]?
        let philosophy: String?
        let sample: String?
        let prop: String?
        let color: String?
        let free: Bool?
        let disclosure: String?
        var id: String { role }
    }
}

/// 意见交互提交（InteractUpdate 契约扩展：op_ 前缀五 status；weight 服务端赋值不进请求体）
struct RTInteractUpdate: Codable {
    let id: String
    let status: String
    var edited_text: String?
    var reason: String?
    init(id: String, status: String, editedText: String? = nil, reason: String? = nil) {
        self.id = id
        self.status = status
        self.edited_text = editedText
        self.reason = reason
    }
}

/// 意见交互回包（interactState + roundtable 维度账本）
struct RTInteractStateBox: Codable {
    let s0: Double?
    let confirmed_bonus: Double?
    let processed: Int?
    let total: Int?
    let roundtable: [RTDimensionLedger]?
}

/// 润色任务（POST/GET /api/deepdig/roundtable/polish）
struct RTPolishJobBox: Codable {
    let task_id: String?
    let state: String?
    let error: String?
    let result: RTPolishResult?
    struct RTPolishResult: Codable {
        let polished: [PolishedSection]?
    }
    struct PolishedSection: Codable, Identifiable {
        let section_id: String
        let polished_text: String
        let changes: [Change]?
        var id: String { section_id }
        struct Change: Codable {
            let type: String?
            let before: String?
            let after: String?
            let reason: String?
        }
    }
}

/// 方向重评任务（POST/GET /api/deepdig/roundtable/direction）
struct RTDirectionJobBox: Codable {
    let task_id: String?
    let kind: String?
    let state: String?
    let error: String?
    let result: RTDirectionResult?
    struct RTDirectionResult: Codable {
        let direction_weights: [String: Double]?
        let weight_rationale: String?
        let dimension_scores: [String: Double]?
        let delta_opinions: [RTDeltaOpinion]?
        let top_focus: [String]?
    }
    struct RTDeltaOpinion: Codable, Identifiable {
        let id: String
        let role: String?
        let type: String?
        let dimension: String?
        let content: String?
        let evidence_quote: String?
        let relation: String?
        let vs_main: String?
        let impact: String?
        let template: RTTemplate?
    }
}

// MARK: - v4.2 D13：投递预演（screening —— 目标 JD × 简历版本 对照报告）

/// GET /api/deepdig/screening/resumes（可选简历行；按文本哈希去重；is_default 行 = 最近完成圆桌的修订稿）
struct ScreeningResumesBox: Codable {
    let resumes: [ScreeningResumeRow]
}

struct ScreeningResumeRow: Codable, Identifiable {
    let kind: String              // dig | history
    let dig_id: String?
    let history_id: String?
    let source: String?           // dig 行=织入修订稿；history 行=original | resume_1 | resume_2 | user_import
    let label: String?
    let edited_count: Int?        // 已落地编辑数
    let last_roundtable_at: String?
    let text_hash: String?
    let is_default: Bool?
    var id: String { (dig_id ?? "") + (history_id ?? "") + (text_hash ?? "") }
}

/// GET /api/deepdig/screening/list（最近 50 条；报告永久可见——不随权益回收）
struct ScreeningListBox: Codable {
    let items: [ScreeningListItem]
}

struct ScreeningListItem: Codable, Identifiable {
    let screening_id: String
    let jd_digest: String?
    let score: Int?               // -1 = 未完成
    let status: String?
    let used_text_hash: String?
    let created_at: String?
    var id: String { screening_id }
}

/// POST / GET /api/deepdig/screening 统一状态视图（201 新建 / 200 同对象复用 / 轮询 GET 同构；
/// first_free 仅 POST 201 携带；gated=true 时 report 为闸门裁剪视图——两形态字段全可选按需渲染）
struct ScreeningStatusBox: Codable {
    let screening_id: String?
    let task_id: String?
    let state: String             // screening | reported | failed
    let used_text_hash: String?
    let jd_digest: String?
    let created_at: String?
    let source: Source?
    let reused: Bool?             // 7 天内同 (简历, JD 归一化) 重复提交 → 200 完整状态视图
    let score: Int?
    let gated: Bool?              // 免费层同对象第二次起 → true（缺失词名单 + gate_line 收口）
    let report: ScreeningReport?
    let error: String?
    let first_free: Bool?         // 仅 POST 201 响应携带
    struct Source: Codable {
        let dig_id: String?
        let history_id: String?
    }
    /// used_text_hash 尾 8 位（scr_start / scr_gate_hit 的 fingerprint 口径）
    var fingerprint8: String? {
        guard let h = used_text_hash, h.count >= 8 else { return nil }
        return String(h.suffix(8))
    }
    /// used_text_hash 尾 4 位（报告头「对照对象」徽标口径）
    var hash4: String? {
        guard let h = used_text_hash, h.count >= 4 else { return nil }
        return String(h.suffix(4))
    }
}

/// 对照报告正文（gated=false 全量 / gated=true 闸门裁剪——同一 struct 两形态，字段全可选按需渲染；
/// 免责声明 disclaimer 一律服务端下发直接渲染，客户端不重复硬编码）
struct ScreeningReport: Codable {
    // ── 全量态（gated=false）──
    let jd_requirements: [JDRequirement]?
    let matches: [Match]?
    let missing: [Missing]?
    let redundant: [Redundant]?
    let parse_check: ParseCheck?
    let verdict_comment: String?
    let counts: Counts?
    let quick_fixes: [QuickFix]?       // ≤3 条（severity × class 权重服务端已排序）
    let score: Int?
    let score_formula: String?
    let disclaimer: String?
    let used_text_hash: String?
    // ── 闸门态（gated=true——免费层同对象第二次起）──
    let missing_terms: [String]?       // 纯词，severity 降序
    let gate_line: String?            // 收口行（服务端原文直渲染）
    let locked_sections: [String]?
    let paywall_reason: String?
    let paywall_payload: GatePayload?

    struct JDRequirement: Codable, Identifiable {
        let term: String
        let reqClass: String?     // hard | core | plus（服务端键 "class"——Swift 关键字转映射）
        let jd_evidence: String?
        var id: String { term + (reqClass ?? "") }
        enum CodingKeys: String, CodingKey {
            case term
            case reqClass = "class"
            case jd_evidence
        }
    }
    struct Match: Codable, Identifiable {
        let term: String
        let evidence_quote: String?
        let strength: String?    // strong | weak
        var id: String { term + (evidence_quote ?? "") }
    }
    struct Missing: Codable, Identifiable {
        let term: String
        let severity: String?    // high | mid | low
        let ever_did: Bool?      // true = 你其实做过但没写出来
        let fix_hint: String?
        var id: String { term }
    }
    struct Redundant: Codable, Identifiable {
        let term: String
        let note: String?
        var id: String { term + (note ?? "") }
    }
    struct ParseCheck: Codable {
        let date_format: String?    // ok | warn
        let contact: String?        // ok | warn
        let structure: String?       // ok | warn
        let notes: [String]?
    }
    struct Counts: Codable {
        let hits: Int?
        let misses: Int?
        let redundant: Int?
    }
    struct QuickFix: Codable, Identifiable {
        let term: String
        let severity: String?    // high | mid | low
        let reqClass: String?    // hard | core | plus（服务端键 "class"）
        let ever_did: Bool?
        let fix_hint: String?
        var id: String { term }
        enum CodingKeys: String, CodingKey {
            case term
            case severity
            case reqClass = "class"
            case ever_did
            case fix_hint
        }
    }
    struct GatePayload: Codable {
        let hits: Int?
        let misses: Int?
        let redundant: Int?
        let missing_terms: [String]?
        let fix_hint_teaser: String?
    }
}

/// 失败卡「重试 = 再次 POST 同参」的提交参数（AppState.lastScreeningParams——跨页复看失败单时兜底）
struct ScreeningStartParams {
    let digID: String?
    let historyID: String?
    let jdText: String
    let intent: String?
}

/// E2 来源预绑定简历（{dig_id 或 history_id, label}；sourceHint = 1+1 产物按 source 行解析）
struct ScreeningSourceRef {
    var digID: String?
    var historyID: String?
    var label: String?
    var sourceHint: String?   // "resume_1" | "resume_2"（E2 主锚点——/screening/resumes source 匹配）
    init(digID: String? = nil, historyID: String? = nil, label: String? = nil, sourceHint: String? = nil) {
        self.digID = digID
        self.historyID = historyID
        self.label = label
        self.sourceHint = sourceHint
    }
}

/// 快改任务跨页传递（对照报告「去润色」→ PolishView 顶部提示卡——仅提示性预填，不动 scope 逻辑）
struct PolishPrefillTask {
    let term: String
    let fixHint: String
}

// MARK: - v4.5 随手记 / 时间线 / 工具 Tab（MASTER-42 04 §4.2——信封 data 一一对应）

/// 时间线事件（六源 union：version | completed_interview | review_summary | capture | delivery | milestone——04 §6.4）
struct TimelineEvent: Codable, Identifiable, Hashable {
    let kind: String
    let id: String
    let at: String
    let title: String
    let sub: String?
    let ref_id: String?
    // r89：已问过教练（服务端投影；旧服务端缺省 nil=未问）
    var has_coach: Bool? = nil
}

/// GET /api/timeline?cursor=&limit= → data{events[], next_cursor}
struct TimelineBox: Codable {
    let events: [TimelineEvent]
    let next_cursor: String?
}

/// 随记记录（POST/GET/PUT /api/captures 族 data=capture；organized_json 为服务端整理摘要原文 JSON）
struct CaptureRecord: Codable, Identifiable {
    let id: String
    let occurred_at: String
    let captured_at: String?
    let transcript_text: String
    let organized_json: String?
    let tags: [String]?
    let sensitive_level: String?
    let origin: String?
    let origin_ref: String?
    let created_at: String?
}

/// POST /api/captures → data{capture, reused}
struct CaptureSaveBox: Codable {
    let capture: CaptureRecord
    let reused: Bool
}

/// organized_json 解析（就地升级摘要——{kind,title,summary,tags,quantifiers}）
struct CaptureOrganized: Codable {
    let kind: String?
    let title: String?
    let summary: String?
    let tags: [String]?
    let quantifiers: [String]?
}

/// 无网暂存队列行（UserDefaults pp.pending_captures；联网重放——JSON 数组逐条 POST）
struct PendingCapture: Codable {
    let transcript_text: String
    let occurred_at: String
    let origin: String?
    let origin_ref: String?
}

/// POST /api/captures/{id}/retry → data{queued:true}
struct CaptureRetryBox: Codable { let queued: Bool? }

/// DELETE /api/captures/{id} → data{deleted:true}
struct CaptureDeleteBox: Codable { let deleted: Bool? }

/// offer 申报 → data{ok, cert_card{direction, company, reported_at, signature}}
struct OfferReportBox: Codable {
    let ok: Bool?
    let cert_card: CertCard?
    struct CertCard: Codable {
        let direction: String?
        let company: String?
        let reported_at: String?
        let signature: String?
    }
}

/// GET /api/directions → data{directions[]}（offer 申报选方向 Picker 数据源；Wave B 简历 Tab 同源复用）
struct DirectionsListBox: Codable {
    let directions: [DirectionListItem]
}

struct DirectionListItem: Codable, Identifiable {
    let id: String
    let title: String
    let role_family: String?
    let latest_history_id: String?
    let latest_score: Double?
    let version_count: Int?
    let interview_count: Int?
    let apply_count: Int?
    let created_at: String?
}

// MARK: - v4.5 D2（MASTER-42 04 §4.2）：方向详情 / 版本时间线 / 建方向回包 DTO 组

/// GET /api/directions/{id} → data{direction, versions[], sessions[]}（版本时间线 + 场次聚合——SSOT §6.3）
struct DirectionDetailBox: Codable {
    let direction: DirectionItem
    let versions: [DirectionVersionRow]
    let sessions: [DirectionSessionRow]
}

/// 方向行（详情页 direction 载荷 / 建方向回包内嵌——store.Direction JSON 同构）
struct DirectionItem: Codable, Identifiable {
    let id: String
    let title: String
    let role_family: String?
    let origin: String?
    let latest_history_id: String?
    let created_at: String?
}

/// 版本时间线行（分数读快照——服务端聚合口已保证，禁止客户端拿实时分拼装）
struct DirectionVersionRow: Codable, Identifiable {
    let id: String
    let source: String?
    let score: Double?
    let ability: Double?
    let chars: Int?
    let created_at: String?
}

/// 方向详情 · 场次摘要行
struct DirectionSessionRow: Codable, Identifiable {
    let id: String
    let role: String?
    let state: String?
    let score: Int?
    let created_at: String?
}

/// POST /api/directions / POST /api/directions/{id}（推荐转正）→ data{direction{id}, job_id, state:"running"}
struct DirectionCreateBox: Codable {
    let direction: DirectionItem
    let job_id: String?
    let state: String?
}

/// POST /api/directions/{id}/versions → data{job_id, state:"running"}（轮询 GET /api/directions 直到 latest_history_id 回填）
struct DirectionVersionJobBox: Codable {
    let job_id: String?
    let state: String?
}

/// v4.5 D2：role_family → 中文名三族小字典（方向卡 chip / 开面确认区共用；qbank 词表对齐）
enum RoleFamily {
    static let names: [String: String] = [
        "data-analyst": L10n("Data analysis"),
        "product-manager": L10n("Product manager"),
        "java-backend": L10n("Java backend"),
    ]
    /// 中文名（未知族回落原值展示——防御旧数据）
    static func name(_ key: String?) -> String {
        guard let k = key, !k.isEmpty else { return "" }
        return names[k] ?? k
    }
}

/// v4.5 D2：navigationDestination(item:) 深链路由载荷（ResumeRoute 关联值 → 稳定 id）
extension AppState.ResumeRoute: Identifiable {
    var id: String {
        switch self {
        case .newDirection(let family, let hint): return "new-\(family)-\(hint ?? "")"
        case .directionDetail(let id): return "dir-\(id)"
        case .versionDetail(let historyID): return "ver-\(historyID)"
        }
    }
}

/// GET /api/me/export/captures → data{captures[], count}
struct ExportCapturesBox: Codable {
    let captures: [CaptureRecord]
    let count: Int?
}

/// GET /api/me/export/all → data{captures[], resume_versions[], note}
struct ExportAllBox: Codable {
    let captures: [CaptureRecord]
    let resume_versions: [ExportResumeVersion]
    let note: String?
}

struct ExportResumeVersion: Codable, Identifiable {
    let id: String?
    let source: String?
    let full_text: String?
    let created_at: String?
}

/// DELETE /api/me → data{deleted:true}
struct DeleteMeBox: Codable { let deleted: Bool? }

/// GET /api/growth/radar → data{enabled, hints{}}（v4.5 只落存储位不出卡——灰度默认 false 不渲染）
struct GrowthRadarBox: Codable {
    let enabled: Bool?
    // P-50：「我的」页冲刺包剩余行数据源（有 sprint 字段 = 冲刺进行中；旧服务端缺省 nil 兑容）
    let sprint: SprintInfo?
}
