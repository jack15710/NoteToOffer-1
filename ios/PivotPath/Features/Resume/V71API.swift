// V71API.swift — v7.1 快照/评审/确认/生成 API 薄封装。
import Foundation

@MainActor
final class V71API {
    static let shared = V71API()
    private let api = APIClient.shared

    func createSnapshot(text: String, fileName: String = "resume.txt") async -> APIResult<V71Snapshot> {
        await api.request("POST", "/api/resume/snapshots", body: [
            "source": "paste", "file_name": fileName, "text": text
        ])
    }

    func snapshot(id: String) async -> APIResult<V71Snapshot> {
        await api.request("GET", "/api/resume/snapshots/\(id)")
    }

    func profile() async -> APIResult<V71Profile> {
        await api.request("GET", "/api/resume/profile")
    }

    /// PUT /api/resume/profile 是整行 upsert：请求里少发任何一列，服务端就把该列写成空串。
    /// 因此 V71Profile 的每个字段都必须出现在 body 里（r62 补上 work_authorization——
    /// 之前每次 startReview 保存都会把用户填的工作授权清空）。
    func saveProfile(_ p: V71Profile) async -> APIResult<V71Profile> {
        await api.request("PUT", "/api/resume/profile", body: [
            "name": p.name, "headline_override": p.headline_override,
            // r61：email/phone 之前没发给服务端 → 每次保存都会把解析出来的邮箱电话清空，
            // 最终 PDF 因此缺少联系方式（实测 Shovon 简历导出无 email/phone/link）。
            "email": p.email, "phone": p.phone,
            "contacts": p.contacts.map { ["type": $0.type, "value": $0.value] },
            "links": p.links.map { ["label": $0.label, "url": $0.url] },
            "location": p.location,
            // r62（P1-1）：work_authorization 之前漏发，整行 upsert 每次都清空用户填的值。
            "work_authorization": p.work_authorization
        ])
    }

    /// r43b：贴入即解析（POST /api/resume/parse，us_resume_1.0）。返回 snapshot_id + units + display。
    /// 与旧 docx 上传解析同路径不同负载（旧的是 multipart）；旧上传入口不受影响。
    func parseResume(text: String, fileName: String = "resume.txt", language: String = "en") async -> APIResult<V71ParseBox> {
        await api.request("POST", "/api/resume/parse", body: [
            "text": text, "source": "paste", "file_name": fileName, "base64": "",
            "language": language
        ], timeout: 120)
    }

    /// r43b：圆桌视图（服务端由 P1 panel 确定性映射，不新增模型调用）。
    func roundtableView(reviewID: String) async -> APIResult<V71RoundtableViewBox> {
        await api.request("GET", "/api/resume/reviews/\(reviewID)/roundtable-view")
    }

    /// r119：方向门禁（主流程 / 学生流程共用一个接口）。
    /// 只有 kind=single 且 normalized_title 非空才算通过；multiple / unclear / invalid 一律
    /// 交给调用方弹选择/重新描述，绝不放行原始文本。
    func directionCheck(text: String) async throws -> DirectionCheckResult {
        let r: APIResult<DirectionCheckResult> = await api.request(
            "POST", "/api/resume/direction-check", body: ["text": text], timeout: 60)
        switch r {
        case .ok(let v): return v
        case .fail(let e): throw e
        }
    }

    /// r18：语言拆分 —— report_language=zh/en（五席意见/报告），resume_language=en（最终简历）。
    /// 同时带旧 output_language（= resume 语言）兼容旧服务端。
    /// r43b：confirm_similar / idempotency_key —— 相似确认后用同一个 key 重发，服务端只扣一次。
    /// r118：kind=align 走同一套评审管线（扣「对齐」权益），入口在岗位详情「变体简历（快速对齐 JD）」。
    func createReview(snapshotID: String, targetRole: String, company: String, jd: String,
                      candidateContext: String, reportLanguage: String, resumeLanguage: String,
                      mergeSessionID: String = "",
                      confirmSimilar: Bool = false,
                      idempotencyKey: String = "",
                      kind: String = "full") async -> APIResult<V71ReviewStart> {
        var body: [String: Any] = [
            "snapshot_id": snapshotID, "target_role": targetRole, "company_name": company,
            "jd_text": jd, "candidate_context": candidateContext,
            "report_language": reportLanguage, "resume_language": resumeLanguage,
            "output_language": resumeLanguage, "kind": kind,
            "confirm_similar": confirmSimilar
        ]
        if !mergeSessionID.isEmpty { body["merge_session_id"] = mergeSessionID }
        if !idempotencyKey.isEmpty { body["idempotency_key"] = idempotencyKey }
        return await api.request("POST", "/api/resume/reviews", body: body)
    }

    // r63：旧的 saveProfileExtended 已删除——它会发 headline_override:"" 且只带
    // linkedin/github links，整行 upsert 会清掉用户已有 headline/contacts/links。
    // 个人信息卡改为 read-modify-write 后统一走 saveProfile（全字段 PUT）。

    /// 一键 B001（标准会员；确定性聚合，不跑 LLM）。确认 Sheet 展示 capture_count/truncated/context_text 后
    /// 才把 merge_session_id 传给 createReview。
    func createMergeSession(captureIDs: [String] = [], includeSensitive: Bool = false) async -> APIResult<V71MergeBox> {
        await api.request("POST", "/api/merge/sessions", body: [
            "capture_ids": captureIDs, "include_sensitive": includeSensitive
        ])
    }

    func review(id: String, timeout: TimeInterval? = nil, lane: APIClient.RequestLane = .standard) async -> APIResult<V71Review> {
        await api.request("GET", "/api/resume/reviews/\(id)", timeout: timeout, lane: lane)
    }

    /// r63：保存「补齐缺口」页的编辑结果（逐条采用；不扣权益）。
    /// body: {"items":[{term,gap_statement,placement,user_material}]}；返回更新后的 keyword_gap。
    func saveKeywordGaps(reviewID: String, items: [[String: String]]) async -> APIResult<V71KeywordGapSaveBox> {
        await api.request("PUT", "/api/resume/reviews/\(reviewID)/keyword-gaps", body: ["items": items])
    }

    func submit(reviewID: String, approved: [String], answers: [[String: String]], userText: [String: String]) async -> APIResult<V71SubmitResult> {
        await api.request("POST", "/api/resume/reviews/\(reviewID)/submit", body: [
            "approved_revision_ids": approved, "confirmations": answers, "user_text": userText
        ])
    }

    func generate(reviewID: String, submissionID: String, templateID: String, resumeLanguage: String) async -> APIResult<[String: String]> {
        let r: APIResult<V71GenerateBox> = await api.request("POST", "/api/resume/reviews/\(reviewID)/generate", body: [
            "submission_id": submissionID, "template_id": templateID,
            "resume_language": resumeLanguage, "output_language": resumeLanguage
        ])
        switch r {
        case .ok(let b): return .ok(["rewrite_id": b.rewrite_id, "status": b.status])
        case .fail(let e): return .fail(e)
        }
    }

    func rewrite(id: String) async -> APIResult<V71Rewrite> {
        await api.request("GET", "/api/resume/rewrites/\(id)")
    }

    /// r16：数字 warning 的 inline 修改（服务端只替换精确文本，不调模型、不扣配额）。
    /// 返回新 full_text + 重算后的 number_warnings，客户端就地刷新结果页。
    func editRewrite(id: String, edits: [[String: String]]) async -> APIResult<V71EditResult> {
        await api.request("POST", "/api/resume/rewrites/\(id)/edit", body: ["edits": edits])
    }

    /// r16：读取一次 merge session（整理进简历 → 合并预览带进 ReviewFlow）。
    func mergeSession(id: String) async -> APIResult<V71MergeSessionBox> {
        await api.request("GET", "/api/merge/sessions/\(id)")
    }

    /// 生成前查剩余（模板页提示“将消耗 1 次生成权益”）。
    func generateQuota() async -> APIResult<V71GenerateQuota> {
        await api.request("GET", "/api/resume/generate/quota")
    }

    /// 版本线：standard 变体选主简历版本（is_master/is_current 由服务端标记）。
    func history() async -> APIResult<V71HistoryBox> {
        await api.request("GET", "/api/resume/history")
    }

    // MARK: - r12 导出 / 模板（服务端渲染，不调模型）

    /// 结构化 resume（owner 校验；含可选模板列表与当前模板）。
    func resumeDetail(id: String) async -> APIResult<V71ResumeDetail> {
        await api.request("GET", "/api/resume/rewrites/\(id)/resume")
    }

    /// 换模板：只更新 rewrite_runs.template_id（不重跑 LLM）；再次导出按新模板重渲染。
    func setRewriteTemplate(rewriteID: String, templateID: String) async -> APIResult<V71TemplateSet> {
        await api.request("POST", "/api/resume/rewrites/\(rewriteID)/template",
                          body: ["template_id": templateID])
    }

    /// 导出 PDF/DOCX：带 Bearer 头下载原始文件（文件名来自 Content-Disposition，英文）。
    func exportRewrite(id: String, format: String, templateID: String) async -> APIResult<DownloadedFile> {
        await api.download("/api/resume/rewrites/\(id)/export?format=\(format)&template_id=\(templateID)")
    }

    // MARK: - r17 邀请制灰度（邀请码兑换 / 权益到期与剩余）

    /// 当前账号的邀请权益状态：payments_enabled / tier / invite（到期、剩余天数）/ 七项剩余次数。
    func inviteStatus(timeout: TimeInterval? = nil, lane: APIClient.RequestLane = .standard) async -> APIResult<V71InviteStatus> {
        await api.request("GET", "/api/invite/status", timeout: timeout, lane: lane)
    }

    /// 兑换邀请码：一码一账号；成功只开通 entitlements（不产生购买/扣款）；重复兑换幂等。
    func redeemInvite(code: String) async -> APIResult<V71InviteRedeemResult> {
        await api.request("POST", "/api/invite/redeem", body: ["code": code])
    }

    // MARK: - r45e 投递版 1+1（独立权益 tailor / 独立槽位 TAILOR_JD_EN / 独立表 tailor_runs）

    /// 以完整版主简历（rewrite.new_history_id）为唯一事实源，生成一份按 JD 精简的 1 页投递版。
    /// 只读 master：服务端不写 resume_history、不改 rewrite，返回 202 + queued。
    func createTailor(historyID: String, reviewID: String, jd: String,
                      company: String = "", position: String = "",
                      templateID: String = "",
                      // r47a：学生线投递版（line=student）；专业线默认 professional，路径不变。
                      line: String = "professional") async -> APIResult<V71TailorStart> {
        var body: [String: Any] = ["history_id": historyID, "jd": jd, "line": line]
        if !reviewID.isEmpty { body["review_id"] = reviewID }
        if !company.isEmpty { body["company"] = company }
        if !position.isEmpty { body["position"] = position }
        if !templateID.isEmpty { body["template_id"] = templateID }
        return await api.request("POST", "/api/resume/tailor", body: body)
    }

    /// 轮询一次投递版（status: queued / running / done / failed；done 时带 output/dropped/page_estimate）。
    func tailor(id: String) async -> APIResult<V71Tailor> {
        await api.request("GET", "/api/resume/tailor/\(id)")
    }

    /// 同一主简历下的投递版（新的在前）；用于离开结果页后回来恢复最近一次生成状态。
    func tailors(historyID: String) async -> APIResult<V71TailorList> {
        var path = "/api/resume/tailors"
        if !historyID.isEmpty { path += "?history_id=\(historyID)" }
        return await api.request("GET", path)
    }

    /// 投递版 DOCX/PDF：服务端按 tailor_runs.template_id 渲染；文件名/缺失字段来自响应头。
    func downloadTailorExport(id: String, format: String) async -> APIResult<DownloadedFile> {
        await api.download("/api/resume/tailor/\(id)/export?format=\(format)")
    }
}

// MARK: - r119 方向门禁（POST /api/resume/direction-check）

/// 服务端给出的候选方向（normalized_title = 标准英文岗位名，可直接当 target_role）。
struct DirectionCheckCandidate: Codable, Identifiable, Hashable {
    var raw: String
    var normalized_title: String
    var level: String?
    var confidence: String?

    var id: String { raw + "|" + normalized_title }
}

struct DirectionCheckResult: Codable {
    /// single | multiple | unclear | invalid
    var kind: String
    var directions: [DirectionCheckCandidate]?
    var needs_choice: Bool?
    /// 仅 kind=single 时非空。
    var normalized_title: String?
    var note: String?

    /// 唯一可放行的方向；nil = 必须让用户选择或重新描述（没有「带原文继续」的出口）。
    var resolvedTitle: String? {
        let title = (normalized_title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard kind == "single", !title.isEmpty else { return nil }
        return title
    }

    /// 丢弃 normalized_title 为空的候选（服务端理论上不会下发，防御性过滤）。
    var candidates: [DirectionCheckCandidate] {
        (directions ?? []).filter {
            !$0.normalized_title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
    }
}

struct V71GenerateBox: Codable { var rewrite_id: String; var status: String }

/// r16：POST /api/resume/rewrites/{id}/edit 的响应。
struct V71EditResult: Codable {
    var rewrite_id: String
    var full_text: String?
    var new_history_id: String?
    var edits_applied: Int?
    var number_warnings: [V71NumberWarning]?
    var warnings: [String]?
}

struct V71MergeSessionBox: Codable {
    var merge_session: V71MergeSession?
    var capture_usage: [V71MergeUsage]?
}
struct V71MergeUsage: Codable, Hashable {
    var capture_id: String?
    var review_id: String?
    var history_id: String?
    var stage: String?
    var integrated_at: String?
}

extension V71API {
    /// r25（IV-P0-02）：position = JD 目标岗位（岗位详情带 jobTitle 时直传；服务端仍会回退
    /// master 版本岗位/company，不猜）；写入新版本的 resume_history.position/direction_id。
    func createVariant(mode: String, historyID: String, resumeText: String, jd: String, company: String, position: String = "", language: String) async -> APIResult<V71VariantStart> {
        await api.request("POST", "/api/resume/variants", body: [
            "mode": mode, "master_history_id": historyID, "resume_text": resumeText,
            "jd_text": jd, "company_name": company, "position": position, "output_language": language
        ])
    }
    func variant(id: String) async -> APIResult<V71Variant> {
        await api.request("GET", "/api/resume/variants/\(id)")
    }
    func exploreDirections(resumeText: String, context: String, language: String) async -> APIResult<V71DirectionStart> {
        await api.request("POST", "/api/directions/explore", body: [
            "resume_text": resumeText, "target_context": context, "output_language": language
        ])
    }
    func direction(id: String) async -> APIResult<V71DirectionBox> {
        await api.request("GET", "/api/directions/explore/\(id)")
    }
    func createDiagnostic(snapshotID: String, role: String, company: String, jd: String, context: String, language: String) async -> APIResult<V71ReviewStart> {
        let r: APIResult<V71DiagStart> = await api.request("POST", "/api/resume/diagnostics", body: [
            "snapshot_id": snapshotID, "target_role": role, "company_name": company,
            "jd_text": jd, "candidate_context": context, "output_language": language
        ])
        switch r {
        case .ok(let b): return .ok(V71ReviewStart(review_id: b.diagnostic_id, status: b.status, estimated_seconds: nil))
        case .fail(let e): return .fail(e)
        }
    }
    func diagnostic(id: String) async -> APIResult<V71Review> {
        await api.request("GET", "/api/resume/diagnostics/\(id)")
    }
}
struct V71DiagStart: Codable { var diagnostic_id: String; var status: String }
