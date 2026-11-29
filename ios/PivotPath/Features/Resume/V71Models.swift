// V71Models.swift — v7.1 快照/评审/重写数据模型（与 04-API-CONTRACT r2 对齐）。
import Foundation

extension APIError {
    var isPaywall: Bool { code == "PAYWALL_REQUIRED" }
}

struct V71Contact: Codable, Hashable { var type: String; var value: String }
struct V71Link: Codable, Hashable { var label: String; var url: String }

struct V71Profile: Codable, Hashable {
    var name: String = ""
    var headline_override: String = ""
    var contacts: [V71Contact] = []
    var links: [V71Link] = []
    var location: String = ""
    // r45b：后端已落库这三列——必须解码，否则 GET 回包被丢掉、重开页面看不到保存值。
    var email: String = ""
    var phone: String = ""
    var work_authorization: String = ""
}

struct V71Unit: Codable, Identifiable, Hashable {
    var id: String
    var seq: Int
    var section: String
    var kind: String
    var text: String
    var parent_id: String?
    var parentId: String { parent_id ?? "" }
}

struct V71Snapshot: Codable {
    var snapshot_id: String
    var cleaned_text: String
    var preprocessing_notes: String
    var units: [V71Unit]
    var profile: V71Profile
    var source_history_id: String?
}

struct V71Panel: Codable, Identifiable, Hashable {
    var expert_id: String
    var simulated_professional_title: String?
    var expertise: String?
    var selection_rationale: String?
    var id: String { expert_id }
    var roleShort: String {
        switch expert_id {
        case "AI_SCREENING_EXPERT": return L10n("AI filtering")
        case "HR_EXPERT": return "HR"
        case "INITIAL_INTERVIEWER": return L10n("First interview")
        case "HIRING_MANAGER": return L10n("Hiring manager")
        case "COMPANY_EXECUTIVE": return L10n("Executive")
        default: return expert_id
        }
    }
    var icon: String {
        switch expert_id {
        case "AI_SCREENING_EXPERT": return "doc.text.magnifyingglass"
        case "HR_EXPERT": return "person.2"
        case "INITIAL_INTERVIEWER": return "phone"
        case "HIRING_MANAGER": return "briefcase"
        case "COMPANY_EXECUTIVE": return "crown"
        default: return "person"
        }
    }
}

// MARK: - role_specific（P1 每席专属字段；服务端原样透传，缺失则不渲染）

/// 关键词匹配/缺口条目（AI_SCREENING_EXPERT）。
struct V71RoleTerm: Codable, Hashable {
    var term: String?
    var status: String?
    var requirement_id: String?
    var placement: String?
    var suggested_placement_source_id: String?
}

/// 初面官可能追问的问题（INITIAL_INTERVIEWER.likely_questions）。
struct V71RoleQuestion: Codable, Hashable {
    var question: String?
    var triggered_by_source_ids: [String]?
    var what_a_good_answer_shows: String?
}

/// 初面官待澄清项（INITIAL_INTERVIEWER.clarification_needs）。
struct V71Clarification: Codable, Hashable {
    var note: String?
    var evidence_status: String?
    var source_id: String?
}

/// 招聘经理缺口分类（HIRING_MANAGER.gap_classification）。
struct V71Gap: Codable, Hashable {
    var gap_type: String?
    var note: String?
    var requirement_id: String?
}

/// 每席 role_specific 正文。字段与 P1 实际 JSON 一致（P0-D）；未知键由 Codable 忽略。
struct V71RoleSpecific: Codable, Hashable {
    // AI_SCREENING_EXPERT
    var requirements_basis: String?
    var must_have_terms_found: Int?
    var must_have_terms_total: Int?
    var matched_terms: [V71RoleTerm]?
    var missing_or_weak_terms: [V71RoleTerm]?
    var parsing_observations: [String]?
    var hard_filter_risks: [String]?
    // HR_EXPERT
    var scan_summary: String?
    var narrative_and_progression_notes: [String]?
    var length_and_structure_notes: [String]?
    // INITIAL_INTERVIEWER
    var clarification_needs: [V71Clarification]?
    var likely_questions: [V71RoleQuestion]?
    // HIRING_MANAGER
    var gap_classification: [V71Gap]?
    var emphasize_source_ids: [String]?
    var reframe_source_ids: [String]?
    var deemphasize_source_ids: [String]?
    // COMPANY_EXECUTIVE
    var deciding_factors: [String]?
    var biggest_risks: [String]?
    var what_would_change_the_decision: [String]?
}

struct V71Expert: Codable, Identifiable, Hashable {
    var expert_id: String
    var observations: [String]?
    var score_basis: String?
    var criterion_scores: [Int?]?
    var confidence: String?
    var decision: String?
    var decision_rationale: String?
    var decision_conditions: [String]?
    /// 服务端 P1 原样透传：{ "<EXPERT_ID>": { ... } }
    var role_specific: [String: V71RoleSpecific?]?
    var id: String { expert_id }
    var decisionLabel: String {
        switch decision ?? "" {
        case "advance": return L10n("Recommended promotion")
        case "advance_with_reservations": return L10n("Advance with reservations")
        case "request_clarification": return L10n("Need clarification")
        case "do_not_advance_on_current_evidence": return L10n("Insufficient evidence")
        default: return decision ?? "—"
        }
    }
    var decisionColor: String {
        switch decision ?? "" {
        case "advance": return "green"
        case "advance_with_reservations": return "amber"
        case "request_clarification": return "amber"
        case "do_not_advance_on_current_evidence": return "red"
        default: return "gray"
        }
    }
}

struct V71Finding: Codable, Identifiable, Hashable {
    var finding_id: String
    var type: String?
    var priority: String?
    var title: String?
    var explanation: String?
    var practical_impact: String?
    var recommendation: String?
    var expert_ids: [String]?
    var resume_source_ids: [String]?
    var id: String { finding_id }
    var typeLabel: String {
        switch type ?? "" {
        case "strength": return L10n("Advantages")
        case "presentation_issue": return L10n("Present")
        case "evidence_gap": return L10n("Evidence gap")
        case "qualification_gap": return L10n("Qualification gap")
        case "inconsistency": return L10n("Inconsistent")
        case "screening_risk": return L10n("Screening for risks")
        default: return type ?? L10n("Question")
        }
    }
}

struct V71Placeholder: Codable, Hashable {
    var token: String
    var question_id: String
}

struct V71Operation: Codable, Identifiable, Hashable {
    var revision_id: String
    var operation: String?
    var target_source_id: String?
    var target_text_head: String?
    var original_text: String?
    var replacement_text: String?
    var reason: String?
    var application_status: String?
    var priority: String?
    var finding_ids: [String]?
    var question_ids: [String]?
    var depends_on_revision_ids: [String]?
    var placeholder_tokens: [V71Placeholder]?
    var hidden: Bool?
    var id: String { revision_id }
    var statusLabel: String {
        switch application_status ?? "" {
        case "ready_to_apply": return L10n("Ready to apply")
        case "requires_confirmation": return L10n("Need your confirmation")
        case "blocked_pending_information": return L10n("Need additional facts")
        default: return application_status ?? ""
        }
    }
}

struct V71Question: Codable, Identifiable, Hashable {
    var question_id: String
    var question: String?
    var why_it_matters: String?
    var related_revision_ids: [String]?
    // r100：AI 建议回答（默认采用，可弃用）；数字单独拆出来方便改
    var suggested_answer: String?
    var suggested_numbers: [V71SuggestedNumber]?
    var suggestion_note: String?
    var id: String { question_id }
}

/// r101：P1 给的「项目锚点」关键词建议。
struct V71KeywordSuggestion: Codable, Hashable, Identifiable {
    var term: String?
    /// r108：p1 = 模型生成；template = 服务端模板兜底（无完全匹配项目）
    var source: String?
    var project_source_id: String?
    var project_title: String?
    var rationale: String?
    var draft_bullet: String?
    var suggested_numbers: [V71SuggestedNumber]?
    var id: String { (term ?? "") + "|" + (project_source_id ?? "") }
}

struct V71SuggestedNumber: Codable, Hashable {
    var label: String?
    var value: Double?
    var unit: String?
    var display: String {
        let v = value ?? 0
        let vs = v == v.rounded() ? String(Int(v)) : String(v)
        return (label ?? "") + " " + vs + (unit ?? "")
    }
}

struct V71Dimension: Codable, Hashable, Identifiable {
    var dimension_id: String
    var original_score: Double?
    var projected_score: Double?
    var conditional_projected_score: Double?
    var original_justification: String?
    var projected_justification: String?
    var id: String { dimension_id }
    var label: String {
        switch dimension_id {
        case "JOB_ALIGNMENT": return L10n("Job matching")
        case "EVIDENCE_AND_CREDIBILITY": return L10n("The evidence is credible")
        case "ACHIEVEMENT_AND_BUSINESS_IMPACT": return L10n("Outcome Impact")
        case "SCREENING_READINESS": return L10n("Screening ready")
        case "CLARITY_AND_POSITIONING": return L10n("Clear positioning")
        default: return dimension_id
        }
    }
}

struct V71Scorecard: Codable {
    var dimensions: [V71Dimension]?
    var original_overall: Double?
    var projected_overall: Double?
    var conditional_overall: Double?
    var overall_delta: Double?
    var comparison_summary: String?
    var score_disclaimer: String?
}

struct V71Term: Codable, Hashable {
    var term: String
    init(from decoder: Decoder) throws {
        if let s = try? decoder.singleValueContainer().decode(String.self) {
            term = s; return
        }
        let c = try decoder.container(keyedBy: Keys.self)
        term = (try? c.decode(String.self, forKey: .term)) ?? (try? c.decode(String.self, forKey: .name)) ?? ""
    }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); try c.encode(term) }
    enum Keys: String, CodingKey { case term, name }
}

struct V71KeywordPlan: Codable {
    var terms_to_add_or_strengthen: [V71Term]?
    var terms_not_to_claim_without_evidence: [String]?
}

// MARK: - r63：JD 关键词缺口（GET review 下发；PUT .../keyword-gaps 保存）
//
// 后端契约（2026-11-22）：
//   "keyword_gap": [{term,term_variants,priority,status,jd_evidence,gap_statement,
//                    placement,user_prompt,ats_risk}]
//   "keyword_coverage": {must_total,must_covered,nice_total,nice_covered}
// 保存 body: {"items":[{term,gap_statement,placement,user_material}]}
struct V71KeywordGap: Codable, Identifiable, Hashable {
    var term: String
    var term_variants: [String]?
    var priority: String?
    var status: String?
    var jd_evidence: String?
    var gap_statement: String?
    var placement: String?
    var user_prompt: String?
    var ats_risk: String?

    var id: String { term }
}

struct V71KeywordCoverage: Codable, Hashable {
    var must_total: Int?
    var must_covered: Int?
    var nice_total: Int?
    var nice_covered: Int?
}

struct V71KeywordGapSaveBox: Codable {
    var keyword_gap: [V71KeywordGap]?
    var updated: Int?
}

struct V71Prep: Codable, Identifiable, Hashable {
    var topic: String
    var preparation_action: String?
    var id: String { topic + (preparation_action ?? "") }
}

struct V71Synthesis: Codable {
    var overall_recommendation: String?
    var recommendation_rationale: String?
    var interview_preparation: [V71Prep]?
    var top_strength_finding_ids: [String]?
    var main_blocker_or_uncertainty_finding_ids: [String]?
}

struct V71Review: Codable {
    var review_id: String
    var status: String
    /// r107：评审进行中已输出字符数（结束后不再下发）
    var progress_chars: Int64?
    var kind: String?
    var jd_source: String?
    // r18：报告语言 / 最终简历语言（旧 output_language 继续下发兼容）
    var report_language: String?
    var resume_language: String?
    var output_language: String?
    var preprocessing_notes: String?
    var panel: [V71Panel]?
    var expert_assessments: [V71Expert]?
    var findings: [V71Finding]?
    var questions: [V71Question]?
    var revision_operations: [V71Operation]?
    var scorecard: V71Scorecard?
    var synthesis: V71Synthesis?
    var keyword_plan: V71KeywordPlan?
    /// v3：P1 terms_not_to_claim_without_evidence 的扁平字段（无证据关键词页数据源）。
    var no_evidence_terms: [String]?
    // r101：项目锚点建议（每个无证据关键词一条，含真实项目单元 ID）
    var keyword_suggestions: [V71KeywordSuggestion]?
    /// 已保存的确认/弃用状态：term → {text, project_source_id, discarded}
    var no_evidence_bullets: [String: V71KeywordBullet]?
    /// r102：项目选择器候选（来自简历的 experience/projects 单元）
    var anchor_units: [V71AnchorUnit]?
    // r63：JD 关键词缺口（老评审/学生线可能不下发 → nil，步骤自动跳过）
    var keyword_gap: [V71KeywordGap]?
    var keyword_coverage: V71KeywordCoverage?
    /// 补句状态：pending（后台生成中，缺口页每 5s 轮询）/ done / failed。
    var keyword_gap_status: String?
    var profile: V71Profile?
    var error: String?
    // r46a：后端新字段（兼容 nil）
    var error_code: String?
    var retryable: Bool?
    var brag_context_used: Bool?
    // r38 学生 v2：输入语言（en/zh）与报告限制；普通线不下发 → nil
    var input_language: String?
    var limitations: [V71Limitation]?
}

struct V71Limitation: Codable, Hashable {
    var limitation: String?
    var effect_on_assessment: String?
    var information_needed: String?
}

// MARK: - r43b 解析（POST /api/resume/parse，us_resume_1.0）
//
// 客户端只消费「服务端扁平化后的 units + display.numbered_lines」——模型输出的 sections
// 结构（experience/education/projects 各自不同）不在这里解码，避免多态 Codable 的脆性。
// 模块列表 = units（parent_id 组树），行号 = source_start_line，行文案 = display.numbered_lines。

struct V71ParseUnit: Codable, Identifiable, Hashable {
    var id: String
    var seq: Int?
    var section: String?
    var kind: String?            // heading | entry_heading | summary | bullet | skills | entry | paragraph
    var text: String
    var parent_id: String?
    var source_start_line: Int?
    var source_end_line: Int?
}

struct V71ParseNumberedLine: Codable, Identifiable, Hashable {
    var no: Int
    var unit_id: String
    var text: String
    var id: String { "\(no)-\(unit_id)" }
}

struct V71ParseDisplay: Codable, Hashable {
    var numbered_lines: [V71ParseNumberedLine]?
}

struct V71ParseWarning: Codable, Hashable {
    var code: String?
    var section: String?
    var message: String?
    var excerpt: String?
}

/// parse 里只取 UI 真正用到的字段（姓名预填 + completeness 提示）；其余字段忽略也不报错。
struct V71ParseLocation: Codable, Hashable {
    var city: String?
    var state: String?
    var country: String?
}

struct V71ParseLink: Codable, Hashable {
    var type: String?      // linkedin | github | portfolio | other
    var url: String?
    var label: String?
}

struct V71ParseContact: Codable, Hashable {
    var full_name: String?
    var name_en: String?
    var headline: String?
    // r45b：个人信息（全部可选；解析有就预填，没有留空由用户填）
    var email: String?
    var phone: String?
    var location: V71ParseLocation?
    var links: [V71ParseLink]?
    var work_authorization: V71ParseWorkAuth?

    var linkedInURL: String? { links?.first { ($0.type ?? "").lowercased() == "linkedin" }?.url }
    var githubURL: String? { links?.first { ($0.type ?? "").lowercased() == "github" }?.url }
}

struct V71ParseWorkAuth: Codable, Hashable {
    var status: String?
    var requires_sponsorship: Bool?
    var note: String?
}

struct V71ParseCompleteness: Codable, Hashable {
    var bullet_count: Int?
    var metric_count: Int?
    var missing: [String]?
}

/// r120：解析结果里的 education entry（学生「我的档案」从简历预填学校/专业/学位/毕业/GPA/课程）。
/// 字段与 server/internal/resume/parse.go 的 ParseEntry 同名——缺字段一律 optional，旧服务端不报错。
struct V71ParseEntry: Codable, Hashable {
    var institution: String?
    var degree: String?
    var degree_level: String?
    var major: String?
    var minor: String?
    var gpa: String?
    var gpa_scale: String?
    var coursework: [String]?
    var honors: [String]?
    var date: String?
    var raw_dates: String?
    var start: String?
    var end: String?
    var current: Bool?
}

struct V71ParseSection: Codable, Hashable {
    var type: String?
    var heading: String?
    var text: String?
    var entries: [V71ParseEntry]?
}

struct V71ParseDoc: Codable, Hashable {
    var schema_version: String?
    var language: String?
    var contact: V71ParseContact?
    var sections: [V71ParseSection]?
    var warnings: [V71ParseWarning]?
    var completeness: V71ParseCompleteness?
}

struct V71ParseBox: Codable {
    var snapshot_id: String
    // r61：解析结果里的 profile（姓名/邮箱/电话/链接），用于预填并保存账号联系方式。
    var profile: V71Profile?
    var parse: V71ParseDoc?
    var units: [V71ParseUnit]?
    var display: V71ParseDisplay?
    var warnings: [V71ParseWarning]?
    var fallback: Bool?
    var parse_version: String?
    var prompt_version: String?
    var reused: Bool?

    /// units 为空时用 numbered_lines 兜底（服务端扁平化异常仍可展示）。
    var resolvedUnits: [V71ParseUnit] {
        if let u = units, !u.isEmpty { return u }
        return (display?.numbered_lines ?? []).map {
            V71ParseUnit(id: $0.unit_id, seq: $0.no, section: nil, kind: "paragraph",
                         text: $0.text, parent_id: nil, source_start_line: nil, source_end_line: nil)
        }
    }
    var allWarnings: [V71ParseWarning] {
        let a = warnings ?? []
        if !a.isEmpty { return a }
        return parse?.warnings ?? []
    }
}

// MARK: - r43b 圆桌视图（GET /api/resume/reviews/{id}/roundtable-view）

struct V71SeatOpinion: Codable, Identifiable, Hashable {
    var seat: String
    var title: String?
    var name: String?
    var verdict: String?          // pass | flag | reject | mixed
    /// r43b：服务端归一后的正文（来自 P1 expert_assessments[].decision_rationale）
    var opinion: String?
    var highlights: [String]?
    var concerns: [String]?
    var quote: String?
    // r43b：P1 expert_assessments 的真实字段——observations 数组 + confidence 文案。
    // 服务端 roundtable-view 会把它们原样带出；没有就不渲染（不空占位）。
    var observations: [String]?
    var confidence: String?
    var id: String { seat }
}

struct V71RoundtableViewBox: Codable {
    var status: String?
    var seats: [V71SeatOpinion]?
    var synthesis: String?
    var report_language: String?
}

// MARK: - r43b 相似确认（409 / requires_confirmation）

struct V71SimilarInfo: Codable, Hashable {
    var history_id: String?
    var created_at: String?
    var title: String?
    var score: Double?
    var similarity: Double?
}

struct V71ReviewStart: Codable {
    // 相似确认响应形如 {requires_confirmation:true, similar_to, message}，**没有 review_id**——
    // 因此两个主键必须可选，否则解码阶段就失败、弹窗永远出不来（r43b 修正）。
    var review_id: String?
    var status: String?
    var estimated_seconds: Int?
    // r43b：相似简历需要二次确认（可能随 200 返回，也可能是 409 的 error_code）
    var requires_confirmation: Bool?
    var similar_to: V71SimilarInfo?
    var message: String?
    var idempotency_key: String?
}
struct V71SubmitResult: Codable { var submission_id: String; var approved_count: Int; var needs_info_count: Int }
struct V71Rewrite: Codable {
    var rewrite_id: String
    var status: String
    var new_history_id: String?
    var resume_language: String?
    var language: String?
    var full_text: String?
    var changes_summary: [String]?
    var warnings: [V71Warning]?
    var number_warnings: [V71NumberWarning]?
    var applied_operations: [V71Applied]?
    var dropped_units: [V71Dropped]?
    var error: String?
    // r38 学生 v2：是否计入 student_generate；普通线不下发 → nil
    var quota_counted: Bool?
}

/// P2 业绩数字来源 warning（r15：不阻断交付，只提醒修改）。
struct V71NumberWarning: Codable, Hashable, Identifiable {
    var number: String?
    var context: String?
    var reason: String?
    var id: String { (number ?? "") + "|" + (context ?? "") }
}
struct V71Warning: Codable, Hashable { var severity: String?; var code: String?; var detail: String? }
struct V71Applied: Codable, Hashable { var revision_id: String?; var outcome: String?; var note: String? }
struct V71Dropped: Codable, Hashable { var src: String?; var reason: String?; var merged_into: String? }

// MARK: - v7.1 变体 / 方向 / 版本线
struct V71VariantStart: Codable { var variant_id: String; var status: String }
struct V71Variant: Codable {
    var variant_id: String
    var status: String
    var mode: String?
    var new_history_id: String?
    var changes_summary: [String]?
    var full_text: String?
    var error: String?
}

/// GET /api/resume/history 的版本行（master/current 用于标准变体选版本）。
struct V71HistoryBox: Codable { var versions: [V71HistoryVersion]? }
struct V71HistoryVersion: Codable, Identifiable, Hashable {
    var id: String
    var source: String
    var created_at: String
    var full_text: String?
    var position: String?
    var generation: Int?
    var is_master: Bool?
    var is_current: Bool?
    var variant_of: String?
    var variant_mode: String?
    var template_id: String?

    /// 是否可当“主简历”选用：服务端 master > current > 旧上传原稿兜底。
    var isMasterLike: Bool {
        is_master == true || is_current == true || source == "resume_1" || source == "resume_2"
    }
    var sourceLabel: String {
        switch source {
        case "review_rewrite": return L10n("Review generation")
        case "variant": return L10n("Variants")
        case "upload": return L10n("Upload")
        case "brag_digest": return L10n("Brag materials")
        case "resume_1": return L10n("Main resume")
        case "resume_2": return L10n("Resume 2")
        default: return source
        }
    }
    var shortLabel: String {
        var parts = [String(created_at.prefix(10)), sourceLabel]
        if let m = variant_mode, !m.isEmpty { parts.append(m == "standard" ? L10n("Full variant") : L10n("Lightweight")) }
        return parts.joined(separator: " · ")
    }
}

/// GET /api/resume/generate/quota（生成前提示“将消耗 1 次”）。
struct V71GenerateQuota: Codable {
    var tier: String?
    var generate_remaining: Int?
    var consumes_per_new_version: Int?
    var free_retry_same_submission: Bool?
}

struct V71DirectionStart: Codable { var direction_id: String; var status: String }
struct V71DirectionItem: Codable, Identifiable, Hashable {
    var title: String
    var match: Double?
    var why: String?
    var evidence: [String]?
    var gaps: [String]?
    var keywords: [String]?
    var id: String { title }
}
struct V71DirectionOutput: Codable { var directions: [V71DirectionItem]?; var notes: String? }
struct V71DirectionBox: Codable {
    var direction_id: String
    var status: String
    var output: V71DirectionOutput?
    var error: String?
}

// MARK: - v7.1 Merge / B001（标准会员；一键创建，确认后才注入评审）
struct V71MergeFact: Codable, Hashable {
    var text: String?
    var source_entry_ids: [String]?
    var gap: String?
    var is_sample: Bool?
}
struct V71MergeSession: Codable, Identifiable {
    var id: String
    var status: String
    var review_id: String?
    var candidate_episode_ids: [String]?
    var facts: [V71MergeFact]?
    var context_text: String?
    var context_chars: Int?
    var context_tokens_estimated: Int?
    var truncated: Bool?
    var capture_count: Int?
    var created_at: String?
}
struct V71MergeBox: Codable {
    var merge_session: V71MergeSession?
    var note: String?
}

// MARK: - v7.1 r12 导出 / 模板（服务端渲染 PDF/DOCX，不重跑模型）
struct V71TemplateInfo: Codable, Identifiable, Hashable {
    var id: String
    var name: String
    /// r45e：t01…t20 的服务端中英文名（`name` 是中文、`name_en` 是英文）；
    /// 英文界面不能直接显示 `name`，否则导出说明里会冒出中文模板名。
    var name_en: String? = nil
    /// r110：服务端导出的模板分类（ATS/Modern/Executive/Technical/Early）与 ATS 安全标记。
    var category: String? = nil
    var ats_safe: Bool? = nil

    var displayName: String {
        if !LocalizationManager.shared.isChinese,
           let en = name_en?.trimmingCharacters(in: .whitespacesAndNewlines), !en.isEmpty {
            return en
        }
        return name
    }

    /// 服务端不可达时的兜底（与服务端 resumeexport 模板 id 一致）。
    static let defaults: [V71TemplateInfo] = [
        V71TemplateInfo(id: "ats_classic", name: "ATS Classic"),
        V71TemplateInfo(id: "modern", name: "Modern"),
        V71TemplateInfo(id: "executive", name: "Executive"),
    ]
}

struct V71ResumeDetail: Codable {
    var rewrite_id: String
    var status: String
    var template_id: String?
    var new_history_id: String?
    var full_text: String?
    var language: String?
    var templates: [V71TemplateInfo]?
}

struct V71TemplateSet: Codable {
    var rewrite_id: String?
    var template_id: String?
    var rerender: Bool?
    var requires_llm: Bool?
    var note: String?
}

// MARK: - r45e 投递版 1+1（POST/GET /api/resume/tailor*；独立槽位 TAILOR_JD_EN）
//
// 口径：投递版只读 master，输出存 tailor_runs；不写 resume_history、不覆盖完整版。
// `output` 是同一份 resume schema（header + sections），客户端只做只读预览；导出始终由服务端渲染。
// 解码全部可选/容错：模型偶发多一个字段不应让整个 Tailor 响应解码失败（失败退款路径仍需可展示）。

struct V71TailorStart: Codable {
    var tailor_id: String
    var status: String
}

struct V71TailorList: Decodable {
    var tailors: [V71Tailor]?
}

/// 被删除/合并的片段（服务端原样透传：section / entry / text / reason）。
struct V71TailorDropped: Codable, Hashable, Identifiable {
    var section: String?
    var entry: String?
    var text: String?
    var reason: String?

    var id: String {
        [section ?? "", entry ?? "", text ?? "", reason ?? ""].joined(separator: "|")
    }

    /// 人类可读的删除原因（未知原因原样显示，不吞信息）。
    var reasonLabel: String {
        switch (reason ?? "").lowercased() {
        case "irrelevant_to_jd": return L10n("Not relevant to this JD")
        case "duplicate": return L10n("Duplicate")
        case "low_signal": return L10n("Low value")
        case "shorten": return L10n("Shortened")
        case "budget": return L10n("Page limit")
        default: return reason ?? ""
        }
    }

    var sectionLabel: String {
        switch (section ?? "").lowercased() {
        case "summary": return L10n("Summary")
        case "experience": return L10n("Experience")
        case "education": return L10n("Education")
        case "skills": return L10n("Skills")
        case "projects": return L10n("Projects")
        default: return section ?? ""
        }
    }
}

/// resume schema 里的文本节点（服务端可能是 `"text"`，也可能是 `{text:...}`）。
struct V71TailorText: Decodable, Hashable {
    let text: String

    init(from decoder: Decoder) throws {
        if let c = try? decoder.singleValueContainer(), let s = try? c.decode(String.self) {
            text = s
            return
        }
        let c = try decoder.container(keyedBy: CodingKeys.self)
        text = (try? c.decode(String.self, forKey: .text)) ?? ""
    }

    enum CodingKeys: String, CodingKey { case text }
}

struct V71TailorContact: Decodable, Hashable {
    var type: String?
    var value: String?
}

struct V71TailorLink: Decodable, Hashable {
    var label: String?
    var url: String?
}

struct V71TailorGroup: Decodable, Hashable {
    var label: String?
    var items: [V71TailorText]?
}

struct V71TailorEntry: Decodable, Hashable {
    var organization: String?
    var role: String?
    var period: String?
    var institution: String?
    var credential: String?
    var summary: [V71TailorText]?
    var bullets: [V71TailorText]?
    var details: [V71TailorText]?
}

struct V71TailorSection: Decodable, Hashable {
    var id: String?
    var title: String?
    var type: String?
    var items: [V71TailorText]?
    var groups: [V71TailorGroup]?
    var entries: [V71TailorEntry]?
}

struct V71TailorResume: Decodable, Hashable {
    var header: V71TailorHeader?
    var sections: [V71TailorSection]?
}

struct V71TailorHeader: Decodable, Hashable {
    var name: String?
    var headline: V71TailorText?
    var contacts: [V71TailorContact]?
    var links: [V71TailorLink]?
}

struct V71TailorOutput: Decodable {
    var resume: V71TailorResume?
    var dropped: [V71TailorDropped]?
    var page_estimate: Int?
    var warnings: [String]?
    var number_warnings: [String]?
}

struct V71Tailor: Decodable, Identifiable {
    var tailor_id: String
    var status: String
    var output: V71TailorOutput?
    var dropped: [V71TailorDropped]?
    var page_estimate: Int?
    var template_id: String?
    var error: String?
    // 服务端附带（列表/详情都下发；只用于排序/排障，不展示内部 ID）
    var history_id: String?
    var review_id: String?
    var created_at: String?
    var updated_at: String?

    var id: String { tailor_id }

    /// 服务端顶层 `dropped` 是权威审计列表；`output.dropped` 只是同一份拷贝。
    var resolvedDropped: [V71TailorDropped] { dropped ?? output?.dropped ?? [] }
    var resolvedPageEstimate: Int {
        let p = page_estimate ?? output?.page_estimate ?? 0
        return p > 0 ? p : 1
    }
    var resolvedTemplateID: String {
        let t = (template_id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? "ats_classic" : t
    }
    var isRunning: Bool { status == "queued" || status == "running" }

    /// 202 响应只有 id/status；先本地占位再轮询（自定义 init(from:) 会吞掉 memberwise init）。
    init(tailor_id: String, status: String, output: V71TailorOutput? = nil,
         dropped: [V71TailorDropped]? = nil, page_estimate: Int? = nil,
         template_id: String? = nil, error: String? = nil,
         history_id: String? = nil, review_id: String? = nil,
         created_at: String? = nil, updated_at: String? = nil) {
        self.tailor_id = tailor_id
        self.status = status
        self.output = output
        self.dropped = dropped
        self.page_estimate = page_estimate
        self.template_id = template_id
        self.error = error
        self.history_id = history_id
        self.review_id = review_id
        self.created_at = created_at
        self.updated_at = updated_at
    }

    // 容错解码：单个可选字段类型不符（例如模型多返回一个对象）不应让整条记录失败，
    // 否则客户端会误报“生成失败”，而服务端其实已经生成完成。
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tailor_id = (try? c.decode(String.self, forKey: .tailor_id)) ?? ""
        status = (try? c.decode(String.self, forKey: .status)) ?? "unknown"
        output = try? c.decode(V71TailorOutput.self, forKey: .output)
        dropped = try? c.decode([V71TailorDropped].self, forKey: .dropped)
        page_estimate = try? c.decode(Int.self, forKey: .page_estimate)
        template_id = try? c.decode(String.self, forKey: .template_id)
        error = try? c.decode(String.self, forKey: .error)
        history_id = try? c.decode(String.self, forKey: .history_id)
        review_id = try? c.decode(String.self, forKey: .review_id)
        created_at = try? c.decode(String.self, forKey: .created_at)
        updated_at = try? c.decode(String.self, forKey: .updated_at)
    }

    enum CodingKeys: String, CodingKey {
        case tailor_id, status, output, dropped, page_estimate, template_id, error
        case history_id, review_id, created_at, updated_at
    }
}

/// r101：用户确认/改过的项目锚点（后端 no_evidence_bullets 的值）。
struct V71KeywordBullet: Codable, Hashable {
    var term: String?
    var project_source_id: String?
    var text: String?
    var discarded: Bool?
    var source: String?
}

/// r102：项目选择器的一项（简历里的经历/项目单元）。
struct V71AnchorUnit: Codable, Hashable, Identifiable {
    var id: String
    var label: String?
    var section: String?
}
