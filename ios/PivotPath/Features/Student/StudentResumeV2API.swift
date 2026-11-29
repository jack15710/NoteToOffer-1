// StudentResumeV2API.swift — 学生评审/重写独立后端 v2（v7.1 r38）
//
// 端点：/api/student/resume/v2/*
//   snapshots / reviews / reviews/{id}/submit / reviews/{id}/generate /
//   rewrites/{id} / rewrites/{id}/template / rewrites/{id}/export /
//   history / history/{id}/export / reviews/{id}/review-asset /
//   variants / quota
//
// 学生服务独立表/额度/Prompt；普通 /api/resume/* 不参与。本文件只做网络 + DTO →
// 现有 V71* UI 模型的映射，不复制 UI、不写普通线数据。
import Foundation

// MARK: - 额度

struct StudentV2Quota: Codable, Hashable {
    var limit: Int = 0
    var used: Int = 0
    var remaining: Int = 0
    var period: String?
}

struct StudentV2QuotaBox: Decodable {
    var quotas: [String: StudentV2Quota] = [:]
    var note: String?

    private enum CodingKeys: String, CodingKey { case quotas, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        quotas = (try? c.decode([String: StudentV2Quota].self, forKey: .quotas)) ?? [:]
        note = try? c.decodeIfPresent(String.self, forKey: .note)
    }

    func quota(_ feature: String) -> StudentV2Quota? { quotas[feature] }

    var review: StudentV2Quota? { quota("student_review") }
    var generate: StudentV2Quota? { quota("student_generate") }
    var roundtable: StudentV2Quota? { quota("student_roundtable") }
    var align: StudentV2Quota? { quota("student_align") }
}

// MARK: - DTO（与 studentresume ReviewPublic/RewritePublic 对齐）

struct StudentV2SnapshotDTO: Decodable {
    var snapshot_id: String
    var cleaned_text: String
    var preprocessing_notes: [String]?
    var profile: V71Profile?
    var units: [V71Unit]?
}

struct StudentV2SnapshotBox: Decodable {
    var snapshot: StudentV2SnapshotDTO?
    var snapshot_id: String?
}

struct StudentV2ReviewStartBox: Decodable {
    var review_id: String
    var status: String
    var estimated_seconds: Int?
    var input_language: String?
    var report_language: String?
    var resume_language: String?
}

struct StudentV2ReviewDTO: Decodable {
    var review_id: String
    var status: String
    var target_role: String?
    var company_name: String?
    var prompt_version: String?
    var error: String?
    var input_language: String?
    var report_language: String?
    var resume_language: String?
    var findings: [V71Finding]?
    var questions: [V71Question]?
    var operations: [V71Operation]?
    var scorecard: V71Scorecard?
    var panel: [V71Panel]?
    var expert_assessments: [V71Expert]?
    var synthesis: V71Synthesis?
    var keyword_plan: V71KeywordPlan?
    var limitations: [V71Limitation]?
}

struct StudentV2SubmitDTO: Decodable {
    var submission_id: String
    var approved_count: Int?
}

struct StudentV2GenerateDTO: Decodable {
    var rewrite_id: String
    var status: String
    var quota_counted: Bool?
}

struct StudentV2GenerateResult {
    var rewriteID: String
    var status: String
    var quotaCounted: Bool
}

struct StudentV2RewriteDTO: Decodable {
    var rewrite_id: String
    var status: String
    var template_id: String?
    var new_history_id: String?
    var full_text: String?
    var warnings: [V71Warning]?
    var error: String?
    var quota_counted: Bool?
}

struct StudentV2HistoryRow: Decodable, Identifiable {
    var history_id: String
    var source: String
    var template_id: String?
    var created_at: String
    var full_text: String?
    var id: String { history_id }
}

struct StudentV2HistoryBox: Decodable {
    var versions: [StudentV2HistoryRow]?
}

struct StudentV2TemplateBox: Decodable {
    var rewrite_id: String?
    var template_id: String?
    var requires_llm: Bool?
}

struct StudentV2Asset: Decodable {
    var id: String?
    var review_id: String?
    var history_id: String?
    var findings: [V71Finding]?
    var panel: [V71Panel]?
    var score: V71Scorecard?
    var source: String?
    var created_at: String?
}

struct StudentV2VariantResult: Decodable {
    var variant_id: String?
    var status: String?
    var new_history_id: String?
    var quota_counted: Bool?
}

// MARK: - Roundtable（可恢复：GET 最近一次成功结果）

/// 圆桌条目兼容字符串/对象：panel 为 seat/view，findings/risks 为对象；空字段不伪造。
struct StudentV2RoundtableEntry: Decodable, Identifiable, Hashable {
    var id: String
    var seat: String?
    var view: String?
    var title: String?
    var text: String?
    var explanation: String?
    var recommendation: String?
    var risk: String?
    var risk_id: String?
    var finding_id: String?
    var description: String?
    var severity: String?
    var mitigation: String?
    var evidence: [String]?

    private enum K: String, CodingKey {
        case seat, view, title, text, explanation, recommendation, risk
        case risk_id, finding_id, description, severity, mitigation, evidence
    }

    init(from decoder: Decoder) throws {
        if let single = try? decoder.singleValueContainer().decode(String.self) {
            id = UUID().uuidString
            text = single
            return
        }
        let c = try decoder.container(keyedBy: K.self)
        seat = try? c.decodeIfPresent(String.self, forKey: .seat)
        view = try? c.decodeIfPresent(String.self, forKey: .view)
        title = try? c.decodeIfPresent(String.self, forKey: .title)
        text = try? c.decodeIfPresent(String.self, forKey: .text)
        explanation = try? c.decodeIfPresent(String.self, forKey: .explanation)
        recommendation = try? c.decodeIfPresent(String.self, forKey: .recommendation)
        risk = try? c.decodeIfPresent(String.self, forKey: .risk)
        risk_id = try? c.decodeIfPresent(String.self, forKey: .risk_id)
        finding_id = try? c.decodeIfPresent(String.self, forKey: .finding_id)
        description = try? c.decodeIfPresent(String.self, forKey: .description)
        severity = try? c.decodeIfPresent(String.self, forKey: .severity)
        mitigation = try? c.decodeIfPresent(String.self, forKey: .mitigation)
        evidence = try? c.decodeIfPresent([String].self, forKey: .evidence)
        id = seat ?? risk_id ?? finding_id ?? title ?? view ?? text ?? UUID().uuidString
    }

    var seatLabel: String? {
        guard let seat, !seat.isEmpty else { return nil }
        switch seat {
        case "recruiter": return L10n("Recruiter")
        case "hiring_manager": return L10n("Hiring manager")
        case "technical_interviewer": return L10n("Technical interviewer")
        case "career_coach": return L10n("Career coach")
        default: return seat.replacingOccurrences(of: "_", with: " ").capitalized
        }
    }

    var displayTitle: String {
        seatLabel ?? title ?? risk ?? risk_id ?? finding_id ?? text ?? L10n("Roundtable")
    }

    var displayDetail: String? {
        var parts: [String] = []
        for value in [view, explanation, recommendation, description, mitigation, text] {
            if let value, !value.isEmpty, value != displayTitle, !parts.contains(value) {
                parts.append(value)
            }
        }
        if let evidence, !evidence.isEmpty { parts.append(evidence.joined(separator: " · ")) }
        return parts.isEmpty ? nil : parts.joined(separator: "\n")
    }
}

struct StudentV2RoundtableResult: Decodable, Identifiable {
    var roundtable_id: String
    var review_id: String?
    var status: String?
    var prompt_version: String?
    var report_language: String?
    var resume_language: String?
    var panel: [StudentV2RoundtableEntry]?
    var opinions: [StudentV2RoundtableEntry]?
    var findings: [StudentV2RoundtableEntry]?
    var risks: [StudentV2RoundtableEntry]?
    var error: String?
    var cost_usd: Double?
    var tokens_in: Int?
    var tokens_out: Int?
    var latency_ms: Int?
    var id: String { roundtable_id }

    private enum K: String, CodingKey {
        case roundtable, roundtable_id, review_id, status, prompt_version
        case report_language, resume_language, panel, opinions, findings, risks
        case error, cost_usd, tokens_in, tokens_out, latency_ms
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: K.self)
        if let nested = try? c.decode(StudentV2RoundtableResult.self, forKey: .roundtable) {
            self = nested
            return
        }
        roundtable_id = (try? c.decode(String.self, forKey: .roundtable_id)) ?? UUID().uuidString
        review_id = try? c.decodeIfPresent(String.self, forKey: .review_id)
        status = try? c.decodeIfPresent(String.self, forKey: .status)
        prompt_version = try? c.decodeIfPresent(String.self, forKey: .prompt_version)
        report_language = try? c.decodeIfPresent(String.self, forKey: .report_language)
        resume_language = try? c.decodeIfPresent(String.self, forKey: .resume_language)
        panel = try? c.decodeIfPresent([StudentV2RoundtableEntry].self, forKey: .panel)
        opinions = try? c.decodeIfPresent([StudentV2RoundtableEntry].self, forKey: .opinions)
        findings = try? c.decodeIfPresent([StudentV2RoundtableEntry].self, forKey: .findings)
        risks = try? c.decodeIfPresent([StudentV2RoundtableEntry].self, forKey: .risks)
        error = try? c.decodeIfPresent(String.self, forKey: .error)
        cost_usd = try? c.decodeIfPresent(Double.self, forKey: .cost_usd)
        tokens_in = try? c.decodeIfPresent(Int.self, forKey: .tokens_in)
        tokens_out = try? c.decodeIfPresent(Int.self, forKey: .tokens_out)
        latency_ms = try? c.decodeIfPresent(Int.self, forKey: .latency_ms)
    }
}

// MARK: - API

@MainActor
final class StudentResumeV2API {
    static let shared = StudentResumeV2API()
    private let api = APIClient.shared
    private init() {}

    // MARK: 0. 额度

    func quota() async -> APIResult<StudentV2QuotaBox> {
        await api.request("GET", "/api/student/resume/v2/quota")
    }

    // MARK: 1. Snapshot / Review

    /// r43b：学生线贴入即解析（POST /api/student/resume/v2/parse，契约与普通线同形）。
    func parseResume(text: String, fileName: String = "student-resume.txt",
                     language: String = "en") async -> APIResult<V71ParseBox> {
        await api.request("POST", "/api/student/resume/v2/parse", body: [
            "text": text, "source": "paste", "file_name": fileName, "base64": "",
            "language": language
        ], timeout: 120)
    }

    /// r43b：学生圆桌视图（避开既有 run 端点，契约同普通线）。
    func roundtableView(reviewID: String) async -> APIResult<V71RoundtableViewBox> {
        await api.request("GET", "/api/student/resume/v2/reviews/\(reviewID)/roundtable-view")
    }

    func createSnapshot(text: String, source: String = "pasted", fileName: String = "student-resume.txt") async -> APIResult<V71Snapshot> {
        let r: APIResult<StudentV2SnapshotBox> = await api.request("POST", "/api/student/resume/v2/snapshots", body: [
            "source": source, "file_name": fileName, "text": text
        ])
        switch r {
        case .ok(let box):
            guard let d = box.snapshot else {
                return .fail(APIError(code: "BAD_ENVELOPE", message: L10n("The server returned an incomplete student snapshot.")))
            }
            let notes = (d.preprocessing_notes ?? []).joined(separator: "\n")
            return .ok(V71Snapshot(snapshot_id: d.snapshot_id,
                                   cleaned_text: d.cleaned_text,
                                   preprocessing_notes: notes,
                                   units: d.units ?? [],
                                   profile: d.profile ?? V71Profile(),
                                   source_history_id: nil))
        case .fail(let e):
            return .fail(e)
        }
    }

    func createReview(snapshotID: String, targetRole: String, company: String, jd: String,
                      inputLanguage: String,
                      // r46c：学生线也支持报告语言（中文输入 → 中文报告 / 英文简历）
                      reportLanguage: String = "zh",
                      resumeLanguage: String = "en",
                      confirmSimilar: Bool = false,
                      idempotencyKey: String = "") async -> APIResult<V71ReviewStart> {
        var body: [String: Any] = [
            "snapshot_id": snapshotID, "target_role": targetRole,
            "company_name": company, "jd_text": jd,
            "input_language": inputLanguage,
            "report_language": reportLanguage,
            "resume_language": resumeLanguage,
            "confirm_similar": confirmSimilar
        ]
        if !idempotencyKey.isEmpty { body["idempotency_key"] = idempotencyKey }
        let r: APIResult<StudentV2ReviewStartBox> = await api.request("POST", "/api/student/resume/v2/reviews", body: body)
        switch r {
        case .ok(let b):
            return .ok(V71ReviewStart(review_id: b.review_id, status: b.status, estimated_seconds: b.estimated_seconds))
        case .fail(let e):
            return .fail(e)
        }
    }

    func review(id: String) async -> APIResult<V71Review> {
        let r: APIResult<StudentV2ReviewDTO> = await api.request("GET", "/api/student/resume/v2/reviews/\(id)")
        switch r {
        case .ok(let d):
            return .ok(mapReview(d))
        case .fail(let e):
            return .fail(e)
        }
    }

    /// POST 学生圆桌：同步返回；消耗 1 次 student_roundtable，失败后端退款。
    func roundtable(reviewID: String) async -> APIResult<StudentV2RoundtableResult> {
        await api.request("POST", "/api/student/resume/v2/reviews/\(reviewID)/roundtable",
                          body: nil, timeout: 480)
    }

    /// GET 最近一次成功圆桌；404 = 无结果（不扣额度）。
    func latestRoundtable(reviewID: String) async -> APIResult<StudentV2RoundtableResult> {
        await api.request("GET", "/api/student/resume/v2/reviews/\(reviewID)/roundtable", timeout: 30)
    }

    func submit(reviewID: String, approved: [String], answers: [[String: String]], userText: [String: String]) async -> APIResult<V71SubmitResult> {
        let r: APIResult<StudentV2SubmitDTO> = await api.request("POST", "/api/student/resume/v2/reviews/\(reviewID)/submit", body: [
            "approved_revision_ids": approved,
            "confirmations": answers,
            "user_text": userText
        ])
        switch r {
        case .ok(let d):
            return .ok(V71SubmitResult(submission_id: d.submission_id,
                                       approved_count: d.approved_count ?? approved.count,
                                       needs_info_count: 0))
        case .fail(let e):
            return .fail(e)
        }
    }

    // MARK: 2. Generate / Rewrite

    func generate(reviewID: String, submissionID: String, templateID: String) async -> APIResult<StudentV2GenerateResult> {
        let r: APIResult<StudentV2GenerateDTO> = await api.request("POST", "/api/student/resume/v2/reviews/\(reviewID)/generate", body: [
            "submission_id": submissionID, "template_id": templateID
        ])
        switch r {
        case .ok(let d):
            return .ok(StudentV2GenerateResult(rewriteID: d.rewrite_id,
                                               status: d.status,
                                               quotaCounted: d.quota_counted ?? true))
        case .fail(let e):
            return .fail(e)
        }
    }

    func rewrite(id: String) async -> APIResult<V71Rewrite> {
        let r: APIResult<StudentV2RewriteDTO> = await api.request("GET", "/api/student/resume/v2/rewrites/\(id)")
        switch r {
        case .ok(let d):
            return .ok(mapRewrite(d))
        case .fail(let e):
            return .fail(e)
        }
    }

    func setTemplate(rewriteID: String, templateID: String) async -> APIResult<V71TemplateSet> {
        let r: APIResult<StudentV2TemplateBox> = await api.request("POST", "/api/student/resume/v2/rewrites/\(rewriteID)/template", body: [
            "template_id": templateID
        ])
        switch r {
        case .ok(let d):
            return .ok(V71TemplateSet(rewrite_id: d.rewrite_id, template_id: d.template_id,
                                      rerender: false, requires_llm: d.requires_llm ?? false,
                                      note: L10n("Template saved for student PDF/DOCX export.")))
        case .fail(let e):
            return .fail(e)
        }
    }

    // MARK: 3. History / Export

    func history() async -> APIResult<V71HistoryBox> {
        let r: APIResult<StudentV2HistoryBox> = await api.request("GET", "/api/student/resume/v2/history")
        switch r {
        case .ok(let b):
            let rows = (b.versions ?? []).map {
                V71HistoryVersion(id: $0.history_id, source: $0.source, created_at: $0.created_at,
                                  full_text: $0.full_text, position: nil, generation: nil,
                                  is_master: nil, is_current: nil, variant_of: nil,
                                  variant_mode: nil, template_id: $0.template_id)
            }
            return .ok(V71HistoryBox(versions: rows))
        case .fail(let e):
            return .fail(e)
        }
    }

    /// JSON / TXT / PDF / DOCX 导出。PDF/DOCX 可选模板；返回原始文件，由 UI 写临时文件后分享。
    func export(rewriteID: String? = nil, historyID: String? = nil, format: String,
                template: String? = nil) async -> APIResult<DownloadedFile> {
        var query = "format=\(format)"
        if (format == "pdf" || format == "docx"), let template, !template.isEmpty {
            query += "&template=\(template)"
        }
        let path: String
        if let historyID, !historyID.isEmpty {
            path = "/api/student/resume/v2/history/\(historyID)/export?\(query)"
        } else if let rewriteID, !rewriteID.isEmpty {
            path = "/api/student/resume/v2/rewrites/\(rewriteID)/export?\(query)"
        } else {
            return .fail(APIError(code: "VALIDATION_FAILED", message: L10n("No student resume version to export.")))
        }
        return await api.download(path)
    }

    // MARK: 4. Asset / Variant

    func reviewAsset(reviewID: String) async -> APIResult<StudentV2Asset> {
        await api.request("GET", "/api/student/resume/v2/reviews/\(reviewID)/review-asset")
    }

    func createVariant(historyID: String, mode: String = "align", jd: String,
                       company: String, position: String) async -> APIResult<StudentV2VariantResult> {
        await api.request("POST", "/api/student/resume/v2/variants", body: [
            "history_id": historyID, "mode": mode, "jd_text": jd,
            "company": company, "position": position
        ])
    }

    // MARK: - 映射到现有 UI 模型

    private func mapReview(_ d: StudentV2ReviewDTO) -> V71Review {
        V71Review(
            review_id: d.review_id,
            status: d.status,
            kind: "student",
            jd_source: nil,
            report_language: d.report_language ?? "en",
            resume_language: d.resume_language ?? "en",
            output_language: "en",
            preprocessing_notes: nil,
            panel: d.panel,
            expert_assessments: d.expert_assessments,
            findings: d.findings,
            questions: d.questions,
            revision_operations: d.operations,
            scorecard: d.scorecard,
            synthesis: d.synthesis,
            keyword_plan: d.keyword_plan,
            profile: nil,
            error: d.error,
            brag_context_used: nil,
            input_language: d.input_language,
            limitations: d.limitations
        )
    }

    private func mapRewrite(_ d: StudentV2RewriteDTO) -> V71Rewrite {
        V71Rewrite(
            rewrite_id: d.rewrite_id,
            status: d.status,
            new_history_id: d.new_history_id,
            resume_language: "en",
            language: "en",
            full_text: d.full_text,
            changes_summary: nil,
            warnings: d.warnings,
            number_warnings: nil,
            applied_operations: nil,
            dropped_units: nil,
            error: d.error,
            quota_counted: d.quota_counted
        )
    }
}

// MARK: - 学生额度/错误文案

enum StudentV2ErrorCopy {
    static func display(_ e: APIError, feature: String) -> String {
        guard e.code == "QUOTA_EXCEEDED" else { return e.message }
        switch feature {
        case "student_review":
            return L10n("Your student resume review credits are used up for this period.")
        case "student_generate":
            return L10n("Your student resume generation credits are used up for this period.")
        case "student_roundtable":
            return L10n("Your student roundtable credits are used up for this period.")
        case "student_align":
            return L10n("Your student alignment credits are used up for this period.")
        default:
            return L10n("Your student credits are used up for this period.")
        }
    }

    static func isQuota(_ e: APIError) -> Bool { e.code == "QUOTA_EXCEEDED" }
}
