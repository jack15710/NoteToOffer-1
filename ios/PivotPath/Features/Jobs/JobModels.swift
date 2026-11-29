// JobModels.swift — 岗位发现（r21）iOS 模型。
//
// 数据来源：GET /api/jobs、GET /api/jobs/{id}、POST /api/jobs/{id}/save。
// 服务端字段全部可选解码：接口缺字段时 UI 自动隐藏，不编造额度/签证/公司信息。
// visa_signal 只有 history / unknown；unknown 不代表“不 sponsor”。
import Foundation

/// r74 A7：GET /api/jobs/by-direction 的方向卡。
struct JobDirectionCard: Decodable, Identifiable, Hashable {
    var direction: String
    var label: String?
    var count: Int?
    var items: [JobCard]?
    var suggested: Bool?
    // r74 追加：自建方向筛选项 + 推送偏好（真实推送后续版本）
    var company_filter: String? = nil
    var position_filter: String? = nil
    var push_enabled: Bool? = nil
    var new_count: Int? = nil

    var id: String { direction }
    var companyFilters: [String] {
        (company_filter ?? "")
            .split(whereSeparator: { $0 == "," || $0 == "，" || $0 == "·" || $0 == ";" || $0 == "、" })
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
    }
    var companyFilterText: String { companyFilters.joined(separator: " · ") }
    var positionFilterText: String {
        (position_filter ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }
    var pushOn: Bool { push_enabled ?? true }
    var newCount: Int { new_count ?? 0 }
    var title: String {
        let l = (label ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return l.isEmpty ? direction : l
    }
    var jobCount: Int { count ?? items?.count ?? 0 }
    var isSuggested: Bool {
        if let s = suggested { return s }
        return ["engineering", "marketing", "admin"].contains(direction.lowercased())
    }
}

/// by-direction 的两种返回壳（data 对象 cards/directions，或 data 直接数组由 JobAPI 兜底）。
struct JobDirectionCardsBox: Decodable {
    var cards: [JobDirectionCard]?
    var directions: [JobDirectionCard]?
    var items: [JobDirectionCard]?
}

struct JobDirectionMutationBox: Decodable {
    var ok: Bool?
    var direction: String?
    var deleted: Bool?
}

enum JobVariantState: String {
    case none, queued, generating, ready, failed, applied
    var label: String {
        switch self {
        case .none: return L10n("Not generated")
        case .queued: return L10n("Queued")
        case .generating: return L10n("Generating")
        case .ready: return L10n("Variant ready")
        case .failed: return L10n("Variant failed")
        case .applied: return L10n("Applied")
        }
    }
}

struct JobDirectionInfoBox: Decodable {
    struct MasterRef: Decodable {
        var id: String?
        var history_id: String?
        var position: String?
        var title: String?
        var created_at: String?
        var full_text: String?
        var resume_id: String? { history_id ?? id }
    }
    var direction: String?
    var label: String?
    var master_history_id: String?
    var master_resume_id: String?
    var master_resume: MasterRef?
    var master: MasterRef?
    var pending: [JobCard]?
    var pending_jobs: [JobCard]?
    var jobs: [JobCard]?
    var applied: [JobCard]?
    var applied_jobs: [JobCard]?
    var applied_count: Int?
    var batch_size: Int?

    var masterID: String { master_history_id ?? master_resume_id ?? master_resume?.resume_id ?? master?.resume_id ?? "" }
    var pendingJobs: [JobCard] { pending ?? pending_jobs ?? jobs ?? [] }
    var appliedJobs: [JobCard] { applied ?? applied_jobs ?? [] }
}

struct JobVariantBox: Decodable {
    var id: String?
    var variant_id: String?
    var status: String?
    var history_id: String?
    var output_history_id: String?
    var download_url: String?
    var error: String?
    var message: String?
    var resumeHistoryID: String { output_history_id ?? history_id ?? "" }
    var state: JobVariantState {
        switch (status ?? "").lowercased() {
        case "ready", "done", "completed": return .ready
        case "queued", "pending": return .queued
        case "generating", "running": return .generating
        case "failed", "error": return .failed
        default: return .none
        }
    }
}

struct JobApplyBox: Decodable {
    var ok: Bool?
    var status: String?
    var application_id: String?
    var applied_at: String?
}

struct JobApplicationRow: Decodable, Identifiable {
    var id: String?
    var job_id: String?
    var company: String?
    var title: String?
    var status: String?
    var applied_at: String?
    var updated_at: String?
    var variant_id: String?
    var variant_history_id: String?
    var variant_label: String?
    var location: String?
    var rowID: String { id ?? (job_id ?? "\(company ?? "")-\(title ?? "")") }
    var statusLabel: String {
        switch (status ?? "").lowercased() {
        case "applied": return L10n("Applied")
        case "interviewing", "interview": return L10n("Interviewing")
        case "offer": return L10n("Offer")
        case "rejected": return L10n("Rejected")
        default: return status ?? L10n("Applied")
        }
    }
}

struct JobApplicationsBox: Decodable {
    var applications: [JobApplicationRow]?
    var items: [JobApplicationRow]?
    var total: Int?
    var all: [JobApplicationRow] { applications ?? items ?? [] }
}

struct JobBatchItem: Decodable, Identifiable, Hashable {
    var job_id: String?
    var company: String?
    var title: String?
    var status: String?
    var message: String?
    var error: String?
    var variant_id: String?
    var id: String { job_id ?? "\(company ?? "")-\(title ?? "")" }
    var statusLabel: String {
        switch (status ?? "").lowercased() {
        case "queued", "pending": return L10n("Queued")
        case "generating", "running", "processing": return L10n("Generating")
        case "ready", "done", "completed": return L10n("Variant ready")
        case "failed", "error": return L10n("Failed")
        case "cancelled", "canceled": return L10n("Cancelled")
        case "applied": return L10n("Applied")
        default: return status ?? L10n("Queued")
        }
    }
    var isDone: Bool {
        ["ready","done","completed","failed","error","cancelled","canceled","applied"].contains((status ?? "").lowercased())
    }
}

struct JobBatch: Decodable, Identifiable, Hashable {
    var id: String?
    var direction: String?
    var status: String?
    var total: Int?
    var done: Int?
    var failed: Int?
    var queue_position: Int?
    var items: [JobBatchItem]?
    var created_at: String?
    var updated_at: String?
    var batchID: String { id ?? "" }
    var totalCount: Int { total ?? items?.count ?? 0 }
    var doneCount: Int { done ?? (items ?? []).filter(\.isDone).count }
    var progress: Double { totalCount > 0 ? Double(doneCount) / Double(totalCount) : 0 }
    var isTerminal: Bool {
        ["completed","done","finished","cancelled","canceled","failed","interrupted"].contains((status ?? "").lowercased())
            || (totalCount > 0 && doneCount >= totalCount)
    }
    var statusLabel: String {
        if isTerminal {
            switch (status ?? "").lowercased() {
            case "cancelled","canceled","interrupted": return L10n("Interrupted")
            case "failed": return L10n("Failed")
            default: return L10n("Completed")
            }
        }
        return L10n("Generating")
    }
    var queuedCount: Int { items?.filter { !$0.isDone }.count ?? max(0, totalCount - doneCount) }
}

struct JobBatchCreateBox: Decodable {
    var batch_id: String?
    var id: String?
    var status: String?
    var queue_position: Int?
    var batch: JobBatch?
    var jobID: String? { batch_id ?? id }
}

struct JobBatchQueueBox: Decodable {
    var queue: [JobBatch]?
    var batches: [JobBatch]?
    var running: JobBatch?
    var active: JobBatch?
    var batch: JobBatch?
    var total: Int?
    var all: [JobBatch] { queue ?? batches ?? [] }
}

struct JobDirectionPageBox: Decodable {
    var items: [JobCard]?
    var jobs: [JobCard]?
    var total: Int?
    var page: Int?
    var pages: Int?
    var page_count: Int?
    var card: JobDirectionCard?
    var allItems: [JobCard] { items ?? jobs ?? card?.items ?? [] }
    var pageCount: Int? { pages ?? page_count }
}

struct JobListResponse: Decodable {
    var items: [JobCard]?
    var next_cursor: String?
    var total: Int?
    var resume_skills: [String]?
    var note: String?
}

struct JobCard: Decodable, Identifiable, Hashable {
    var id: String
    var source: String?
    var company: String?
    var title: String?
    var location: String?
    var remote: Bool?
    var url: String?
    var posted_at: String?
    var summary: String?
    var skills: [String]?
    var visa_signal: String?
    var h1b_approvals: Int?
    var h1b_fy: Int?
    var h1b_note: String?
    var match_score: Int?
    var matched_keywords: [String]?
    var match_tags: [String]?
    var saved: Bool?
    var save_status: String?
    // r75 批量投递：变体/投递状态（服务端按岗位下发）
    var variant_status: String?
    var variant_id: String?
    var variant_history_id: String?
    var has_variant: Bool?
    var application_status: String?
    var applied: Bool?
    var applied_at: String?

    /// QA 深链/详情直开用（只有 id，详情页会自己拉全量）。
    init(id: String) { self.id = id }

    private enum CodingKeys: String, CodingKey {
        case id, source, company, title, location, remote, url, posted_at, summary, skills
        case visa_signal, h1b_approvals, h1b_fy, h1b_note
        case match_score, matched_keywords, match_tags, saved, save_status
        case variant_status, variant_id, variant_history_id, has_variant
        case application_status, applied, applied_at
    }

    var titleText: String {
        let t = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? L10n("Roles") : t
    }
    var companyText: String {
        let c = (company ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return c.isEmpty ? L10n("The company is not marked") : c
    }
    var locationText: String {
        let l = (location ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return l.isEmpty ? L10n("Location not marked") : l
    }
    var isRemote: Bool { remote ?? false }
    var isH1BHistory: Bool { visa_signal == "history" }
    var isSaved: Bool { saved ?? false }
    var savedStatusText: String {
        switch save_status ?? "" {
        case "applied": return L10n("Delivered")
        case "saved": return L10n("Saved")
        default: return L10n("Save")
        }
    }
    var isApplied: Bool {
        (applied ?? false) || (application_status ?? "").lowercased() == "applied"
            || (application_status ?? "").lowercased() == "interviewing"
            || (application_status ?? "").lowercased() == "offer"
            || (application_status ?? "").lowercased() == "rejected"
    }
    var variantState: JobVariantState {
        if isApplied { return .applied }
        let s = (variant_status ?? "").lowercased()
        switch s {
        case "ready", "done", "completed": return .ready
        case "queued", "pending": return .queued
        case "generating", "running", "processing": return .generating
        case "failed", "error": return .failed
        default:
            if has_variant == true || !(variant_id ?? "").isEmpty { return .ready }
            return .none
        }
    }
    var applicationStatusText: String {
        switch (application_status ?? "").lowercased() {
        case "applied": return L10n("Applied")
        case "interviewing", "interview": return L10n("Interviewing")
        case "offer": return L10n("Offer")
        case "rejected": return L10n("Rejected")
        case "saved": return L10n("Saved")
        default: return L10n("Applied")
        }
    }
    var postedLine: String { JobFormat.relative(posted_at) }
    var matchLine: String? {
        let tags = (match_tags?.isEmpty == false ? match_tags : matched_keywords) ?? []
        if !tags.isEmpty {
            return L10n("Match ·") + tags.prefix(3).joined(separator: " / ")
        }
        if let score = match_score, score > 0 {
            return L10n("Match score {0}", score)
        }
        return nil
    }
    var h1bLine: String? {
        guard isH1BHistory else { return nil }
        let n = h1b_approvals ?? 0
        if let fy = h1b_fy, fy > 0 {
            return L10n("H-1B history approved {0} cases · FY{1}", n, fy)
        }
        return L10n("H-1B approval history {0}", n)
    }
    var skillTags: [String] {
        Array((skills ?? []).prefix(6))
    }
}

struct JobDetail: Decodable, Identifiable {
    var id: String
    var source: String?
    var company: String?
    var title: String?
    var location: String?
    var remote: Bool?
    var url: String?
    var posted_at: String?
    var summary: String?
    var skills: [String]?
    var visa_signal: String?
    var h1b_approvals: Int?
    var h1b_fy: Int?
    var h1b_note: String?
    var match_score: Int?
    var matched_keywords: [String]?
    var match_tags: [String]?
    var saved: Bool?
    var save_status: String?
    var description: String?
    var fetched_at: String?
    var match_reason: String?
    var apply_note: String?

    private enum CodingKeys: String, CodingKey {
        case id, source, company, title, location, remote, url, posted_at, summary, skills
        case visa_signal, h1b_approvals, h1b_fy, h1b_note
        case match_score, matched_keywords, match_tags, saved, save_status
        case description, fetched_at, match_reason, apply_note
    }

    init(id: String) { self.id = id }

    var titleText: String {
        let t = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? L10n("Roles") : t
    }
    var companyText: String {
        let c = (company ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return c.isEmpty ? L10n("The company is not marked") : c
    }
    var locationText: String {
        let l = (location ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return l.isEmpty ? L10n("Location not marked") : l
    }
    var isRemote: Bool { remote ?? false }
    var isH1BHistory: Bool { visa_signal == "history" }
    var h1bLine: String? {
        guard isH1BHistory else { return nil }
        let n = h1b_approvals ?? 0
        if let fy = h1b_fy, fy > 0 { return L10n("H-1B history approved {0} cases · FY{1}", n, fy) }
        return L10n("H-1B approval history {0}", n)
    }
    var keywords: [String] { (match_tags?.isEmpty == false ? match_tags : matched_keywords) ?? [] }
    var isSaved: Bool { saved ?? false }
    var savedStatusText: String {
        switch save_status ?? "" {
        case "applied": return L10n("Delivered")
        case "saved": return L10n("Saved")
        default: return L10n("Save role")
        }
    }
    var postedLine: String { JobFormat.relative(posted_at) }
    var jdText: String {
        let d = (description ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return d.isEmpty ? (summary ?? "") : d
    }
}

struct JobSaveResult: Decodable {
    var saved: Bool?
    var status: String?
    var job_id: String?
    var created: Bool?
}

struct JobSearchContext: Hashable {
    var q: String = ""
    var direction: String = ""
    var resumeID: String = ""
    var empty: Bool { q.isEmpty && direction.isEmpty && resumeID.isEmpty }
}

enum JobFormat {
    static func date(_ iso: String?) -> Date? {
        guard let iso, !iso.isEmpty else { return nil }
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        if let d = f.date(from: iso) { return d }
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f.date(from: iso)
    }

    // i18n：相对发布时间按语言出文案；日期本身走 L10nFormat（English → Nov 17 / 中文 → 11月17日）。
    static func relative(_ iso: String?) -> String {
        guard let d = date(iso) else { return L10n("Date posted unknown") }
        let cal = Calendar.current
        let now = Date()
        let days = cal.dateComponents([.day], from: cal.startOfDay(for: d), to: cal.startOfDay(for: now)).day ?? 0
        if days <= 0 { return L10n("Posted today") }
        if days == 1 { return L10n("Posted yesterday") }
        if days < 30 { return L10n("Posted {0} days ago", days) }
        return L10n("Posted {0}", L10nFormat.shortDate(iso ?? ""))
    }

    static func shortDate(_ iso: String?) -> String {
        guard let iso, date(iso) != nil else { return "" }
        return L10nFormat.shortDate(iso)
    }
}
