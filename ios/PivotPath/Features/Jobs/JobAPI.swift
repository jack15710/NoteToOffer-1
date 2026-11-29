// JobAPI.swift — 岗位发现 API 薄封装（r21）。
// 只走 /api/jobs 三端点；不在客户端拼价格/签证结论。
import Foundation

@MainActor
final class JobAPI {
    static let shared = JobAPI()
    private let api = APIClient.shared

    func list(q: String, direction: String, location: String, remote: Bool,
              visa: String, limit: Int, cursor: String, resumeID: String,
              mixed: Bool = false,
              timeout: TimeInterval? = nil, lane: APIClient.RequestLane = .standard) async -> APIResult<JobListResponse> {
        var items: [(String, String)] = []
        func put(_ k: String, _ v: String) {
            let t = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !t.isEmpty { items.append((k, t)) }
        }
        put("q", q)
        put("direction", direction)
        put("location", location)
        if mixed { items.append(("mixed", "1")) }
        if remote { items.append(("remote", "1")) }
        put("visa", visa)
        if limit > 0 { items.append(("limit", String(limit))) }
        put("cursor", cursor)
        put("resume_id", resumeID)
        return await api.request("GET", path("/api/jobs", items), timeout: timeout, lane: lane)
    }

    /// r74：方向卡（≤5）。兼容 data={cards|directions|items} 与 data=[...] 两种壳。
    func directionCards(cards: Int? = nil) async -> APIResult<[JobDirectionCard]> {
        let base = "/api/jobs/by-direction"
        let path = cards.map { base + "?cards=\($0)" } ?? base
        let box: APIResult<JobDirectionCardsBox> = await api.request("GET", path)
        if case .ok(let b) = box, let list = b.cards ?? b.directions ?? b.items {
            return .ok(list)
        }
        let arr: APIResult<[JobDirectionCard]> = await api.request("GET", path)
        if case .ok(let list) = arr { return .ok(list) }
        if case .fail(let e) = box { return .fail(e) }
        if case .fail(let e) = arr { return .fail(e) }
        return .fail(APIError(code: "UNKNOWN", message: L10n("The direction cards are temporarily unavailable.")))
    }

    /// 卡内翻页：GET /api/job-directions/{direction}?page=N（只在翻页时调用）。
    func directionPage(_ direction: String, page: Int) async -> APIResult<JobDirectionPageBox> {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/?#")
        let enc = direction.addingPercentEncoding(withAllowedCharacters: allowed) ?? direction
        return await api.request("GET", "/api/job-directions/\(enc)?page=\(max(1, page))")
    }

    func addDirection(_ direction: String, companyFilter: String = "",
                      positionFilter: String = "", pushEnabled: Bool = true) async -> APIResult<Void> {
        let r: APIResult<JobDirectionMutationBox> = await api.request(
            "POST", "/api/job-directions", body: [
                "direction": direction,
                "company_filter": companyFilter,
                "position_filter": positionFilter,
                "push_enabled": pushEnabled,
            ])
        switch r {
        case .ok: return .ok(())
        case .fail(let e): return .fail(e)
        }
    }

    func deleteDirection(_ direction: String) async -> APIResult<Void> {
        // 后端合同：DELETE /api/job-directions?direction=…（也兼容 body，但客户端用 query）。
        let r: APIResult<JobDirectionMutationBox> = await api.request(
            "DELETE", path("/api/job-directions", [("direction", direction)]))
        switch r {
        case .ok: return .ok(())
        case .fail(let e): return .fail(e)
        }
    }

    // MARK: - r75 批量投递

    private func directionPath(_ direction: String, suffix: String = "") -> String {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/?#")
        let enc = direction.addingPercentEncoding(withAllowedCharacters: allowed) ?? direction
        return "/api/job-directions/\(enc)" + suffix
    }

    func directionInfo(_ direction: String) async -> APIResult<JobDirectionInfoBox> {
        await api.request("GET", directionPath(direction))
    }

    func setDirectionMaster(_ direction: String, historyID: String) async -> APIResult<JobDirectionMutationBox> {
        await api.request("PUT", directionPath(direction, suffix: "/master"), body: ["history_id": historyID])
    }

    func createBatch(direction: String, jobIDs: [String]) async -> APIResult<JobBatchCreateBox> {
        await api.request("POST", "/api/job-batches", body: [
            "direction": direction,
            "job_ids": jobIDs,
        ])
    }

    func batch(id: String) async -> APIResult<JobBatch> {
        await api.request("GET", "/api/job-batches/\(id)")
    }

    func batchQueue() async -> APIResult<JobBatchQueueBox> {
        await api.request("GET", "/api/job-batches/queue")
    }

    func batchAction(_ id: String, _ action: String) async -> APIResult<JobBatch> {
        await api.request("POST", "/api/job-batches/\(id)/\(action)")
    }

    func variant(jobID: String) async -> APIResult<JobVariantBox> {
        await api.request("GET", "/api/jobs/\(jobID)/variant")
    }

    func generateVariant(jobID: String, resumeHistoryID: String = "") async -> APIResult<JobVariantBox> {
        var body: [String: Any] = [:]
        let rid = resumeHistoryID.trimmingCharacters(in: .whitespacesAndNewlines)
        if !rid.isEmpty { body["resume_history_id"] = rid }
        return await api.request("POST", "/api/jobs/\(jobID)/variant", body: body)
    }

    func apply(jobID: String, status: String = "applied") async -> APIResult<JobApplyBox> {
        await api.request("POST", "/api/jobs/\(jobID)/apply", body: ["status": status])
    }

    func applications() async -> APIResult<JobApplicationsBox> {
        await api.request("GET", "/api/job-applications")
    }

    func detail(id: String, context: JobSearchContext) async -> APIResult<JobDetail> {
        var items: [(String, String)] = []
        func put(_ k: String, _ v: String) {
            let t = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !t.isEmpty { items.append((k, t)) }
        }
        put("q", context.q)
        put("direction", context.direction)
        put("resume_id", context.resumeID)
        return await api.request("GET", path("/api/jobs/\(id)", items))
    }

    func save(id: String, status: String = "saved") async -> APIResult<JobSaveResult> {
        await api.request("POST", "/api/jobs/\(id)/save", body: ["status": status])
    }

    /// APIClient.requestURL 会统一重编码 query；这里只负责生成未双重编码的查询串。
    private func path(_ base: String, _ items: [(String, String)]) -> String {
        guard !items.isEmpty else { return base }
        var comps = URLComponents()
        comps.queryItems = items.map { URLQueryItem(name: $0.0, value: $0.1) }
        guard let q = comps.percentEncodedQuery, !q.isEmpty else { return base }
        return base + "?" + q
    }
}
