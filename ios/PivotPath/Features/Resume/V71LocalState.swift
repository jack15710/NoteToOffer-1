// V71LocalState.swift — v7.1 最近评审/生成的本机记录（只存 id 与时间戳，不造业务数据）。
//
// 为什么需要：服务端没有 review 列表/最近一条接口，`/api/resume/history` 也不回传 review_id。
// 首页要显示「最近评审」与判断「评审已完成但还没生成」，只能依赖本机最近一次真实操作：
//   · 发起评审 → markReviewStarted（记录 review_id + 本机开始时间）
//   · 生成成功 → markGenerated（记录 review_id / rewrite_id / new_history_id）
// 这些 key 只影响首页状态推断，不写入服务端、不影响业务；换账号时在 AppState.resetScopedState 里
// 不清理（设备级测试记录）——但 review id 会随服务端 404 在首页自动失效并清除。
import Foundation

enum V71LocalState {
    private enum Key {
        static let lastReviewID = "pp.v71.last_review_id"
        static let lastReviewStartedAt = "pp.v71.last_review_started_at"
        static let generatedReviewID = "pp.v71.generated_review_id"
        static let lastRewriteID = "pp.v71.last_rewrite_id"
        static let generatedHistoryID = "pp.v71.generated_history_id"
        static let draft = "pp.v71.draft"                 // r43b：Step0/1 草稿（24h）
    }

    // MARK: r43b 草稿（text/targetRole/company/jd/inputMode/snapshotID，24h 有效）

    struct Draft: Codable {
        var text: String = ""
        var targetRole: String = ""
        var company: String = ""
        var jd: String = ""
        var inputMode: String = "english"
        var snapshotID: String = ""
        var savedAt: Double = 0
    }

    private static let draftTTL: TimeInterval = 24 * 3600

    /// 24h 内才返回；过期自动清理（避免旧简历在新会话里“诈尸”）。
    static var draft: Draft? {
        guard let data = UserDefaults.standard.data(forKey: Key.draft),
              let d = try? JSONDecoder().decode(Draft.self, from: data) else { return nil }
        guard Date().timeIntervalSince1970 - d.savedAt < draftTTL else {
            UserDefaults.standard.removeObject(forKey: Key.draft)
            return nil
        }
        if d.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return nil }
        return d
    }

    static func saveDraft(_ d: Draft) {
        var copy = d
        copy.savedAt = Date().timeIntervalSince1970
        guard let data = try? JSONEncoder().encode(copy) else { return }
        UserDefaults.standard.set(data, forKey: Key.draft)
    }

    static func clearDraft() {
        UserDefaults.standard.removeObject(forKey: Key.draft)
    }

    // MARK: 最近评审

    static var lastReviewID: String {
        UserDefaults.standard.string(forKey: Key.lastReviewID) ?? ""
    }

    static func setLastReviewID(_ id: String) {
        guard !id.isEmpty else { return }
        UserDefaults.standard.set(id, forKey: Key.lastReviewID)
    }

    static func clearLastReviewID() {
        UserDefaults.standard.removeObject(forKey: Key.lastReviewID)
    }

    /// 本机发起评审的时间（用于判断「当前版本是不是这次评审生成的」；不是服务端 created_at）。
    static var lastReviewStartedAt: Date? {
        let t = UserDefaults.standard.double(forKey: Key.lastReviewStartedAt)
        return t > 0 ? Date(timeIntervalSince1970: t) : nil
    }

    /// 发起一次新评审：记录 id/时间，并清掉上一次的生成标记（同一 review 尚未生成）。
    static func markReviewStarted(id: String) {
        guard !id.isEmpty else { return }
        let d = UserDefaults.standard
        d.set(id, forKey: Key.lastReviewID)
        d.set(Date().timeIntervalSince1970, forKey: Key.lastReviewStartedAt)
        if d.string(forKey: Key.generatedReviewID) != id {
            d.removeObject(forKey: Key.generatedReviewID)
            d.removeObject(forKey: Key.generatedHistoryID)
        }
    }

    // MARK: 生成结果

    static var generatedReviewID: String {
        UserDefaults.standard.string(forKey: Key.generatedReviewID) ?? ""
    }

    static var lastRewriteID: String {
        UserDefaults.standard.string(forKey: Key.lastRewriteID) ?? ""
    }

    static var generatedHistoryID: String {
        UserDefaults.standard.string(forKey: Key.generatedHistoryID) ?? ""
    }

    /// 生成成功（或轮询到 rewrite.new_history_id 时）写入；供首页判断当前版本来源。
    static func markGenerated(reviewID: String, rewriteID: String, historyID: String?) {
        let d = UserDefaults.standard
        if !reviewID.isEmpty { d.set(reviewID, forKey: Key.generatedReviewID) }
        if !rewriteID.isEmpty { d.set(rewriteID, forKey: Key.lastRewriteID) }
        if let historyID, !historyID.isEmpty { d.set(historyID, forKey: Key.generatedHistoryID) }
    }
}
