// TemplateModels.swift — v5.0 W8（MASTER-50 FR-9 / 引擎契约 TEMPLATES-README）：
// 模板数据层——templates.json（20 家族 spec）/ tokens.json（色板/字体/密度值域权威）/ 简历内容模型。
//
// 铁律（契约 §1）：模板=数据——单一排版引擎吃全部模板，模板零代码；代码内禁止硬编码
// 任何色值/字号（值域唯一来源=tokens.json）；禁止自创模板。
//
// CJK 回退（FR-50-97）：bundle OFL Latin 字体（Lato/Inter/Source Sans 3/EB Garamond/Merriweather）
// 优先；中文字符走系统 PingFang SC（无豆腐保证）；Noto SC 子集资产到位后经 cjk_* 键接入。
import SwiftUI
import CoreText

// MARK: - tokens.json（值域权威）

struct TemplateTokens: Codable {
    struct Theme: Codable {
        let name: String
        let primary: String
        let accent: String
        let rule: String
        let text: String
        let muted: String
    }
    struct FontPair: Codable {
        let name: String?      // v5.1.6：tokens.json 实际只有 vibe，无 name——此前必填导致整个 tokens 解码失败
        let vibe: String?
        let header: String
        let body: String
        let cjk_header: String?
        let cjk_body: String?
    }
    struct Density: Codable {
        let name: String
        let margin_pt: Double
        let section_gap_pt: Double
        let line_height: Double
    }
    struct SizeScale: Codable {
        let name: Double
        let headline: Double
        let section_title: Double
        let job_title: Double
        let body: Double
        let meta: Double
    }
    let themes: [String: Theme]
    let font_pairs: [String: FontPair]
    let density: [String: Density]
    let size_scale_pt: SizeScale

    static func load() -> TemplateTokens? {
        guard let url = Bundle.main.url(forResource: "tokens", withExtension: "json"),
              let data = try? Data(contentsOf: url) else { return nil }
        return try? JSONDecoder().decode(TemplateTokens.self, from: data)
    }
}

// MARK: - templates.json（20 家族 spec；差异全在数据）

struct TemplateSpec: Codable, Identifiable {
    struct Layout: Codable {
        let type: String            // single | two_col
        let header: String          // centered | left | band | side_band | offset
        let order: [String]?
        let main: [String]?
        let side: [String]?
        let main_ratio: Double?
    }
    let id: String                  // t01…t20
    let slug: String
    let name: String                // 中文显示名
    let en: String
    let family: String              // ats_classic | modern | two_col | creative | student
    let tier: String                // A=解析友好 / B=人看优先
    let audience: String            // 货架文案（P50-21 副行）
    let pair: String
    let theme_default: String
    let density_default: String
    let name_size: Double
    let layout: Layout
    let decor: [String]
    let docx: String?

    static func loadAll() -> [TemplateSpec] {
        guard let url = Bundle.main.url(forResource: "templates", withExtension: "json"),
              let data = try? Data(contentsOf: url),
              let pack = try? JSONDecoder().decode(TemplatePack.self, from: data) else { return [] }
        return pack.templates
    }

    struct TemplatePack: Codable { let templates: [TemplateSpec] }

    // 五系 Tab（P50-21；顺序=families 词典序）
    static let familyTabs: [(key: String, name: String)] = [
        ("ats_classic", L10n("ATS Classic")), ("modern", L10n("Modern professional")), ("executive", L10n("Executive leadership")),
        ("technical", L10n("Technical engineering")), ("early", L10n("Early career")),
    ]

    /// spec 校验器（D50-W8-03：20 模板加载零错误——缺字段/坏引用即报，不静默）
    static func validate(_ specs: [TemplateSpec], tokens: TemplateTokens) -> [String] {
        var errors: [String] = []
        let ids = Set(specs.map(\.id))
        if ids.count != specs.count { errors.append(L10n("Duplicate template id")) }
        for t in specs {
            if tokens.font_pairs[t.pair] == nil { errors.append(L10n("{0} Missing font pair: {1}", t.id, t.pair)) }
            if tokens.themes[t.theme_default] == nil { errors.append(L10n("{0} Default swatches missing: {1}", t.id, t.theme_default)) }
            if tokens.density[t.density_default] == nil { errors.append(L10n("{0} Default density missing: {1}", t.id, t.density_default)) }
            if t.tier != "A" && t.tier != "B" { errors.append(L10n("{0} tier illegal: {1}", t.id, t.tier)) }
            if t.layout.type == "two_col" && (t.layout.main == nil || t.layout.side == nil) {
                errors.append(L10n("{0} Double column missing main/side allocation", t.id))
            }
        }
        return errors
    }
}

// MARK: - 简历内容模型（04 §8：核心键 + custom_sections + education.details；kind 四原子）

struct ResumeContent: Codable {
    struct Contact: Codable {
        var name: String?
        var headline: String?
        var email: String?
        var phone: String?
        var location: String?
        var links: [String]?
        // 任意键兜底（解析产物可能带额外联系方式键——缺失段整段跳过，禁 N/A）
    }
    struct EducationDetail: Codable {
        var gpa: String?
        var relevant_coursework: [String]?
        var honors: [String]?
    }
    struct Education: Codable {
        var school: String?
        var degree: String?
        var dates: String?
        var detail: String?
        var details: EducationDetail?   // FR-50-101：课程优先归宿=education.details 子块
    }
    struct Experience: Codable {     // dated_entries 同构（experience/custom dated_entries 共用）
        var company: String?         // dated_entries 里语义=org
        var org: String?
        var title: String?
        var location: String?
        var dates: String?
        var bullets: [String]?
    }
    struct CustomSection: Codable {  // FR-50-101：扩展节任意数量
        var id: String?
        var title: String
        var kind: String             // blob | list | dated_entries | chips（四原子）
        var items: [CustomItem]?
        var text: String?            // blob 载荷
    }
    struct CustomItem: Codable {
        var title: String?
        var org: String?
        var location: String?
        var dates: String?
        var bullets: [String]?
        var value: String?           // chips/list 简单项
    }

    var name: String?
    var headline: String?
    var contact: Contact?
    var summary: String?
    var skills: [String]?
    var experience: [Experience]?
    var projects: [Project]?
    var education: [Education]?
    var certifications: [String]?
    var languages: [String]?
    var custom_sections: [CustomSection]?
    // S57 课程建议（不覆盖 relevant_coursework；仅用户点“应用建议”时使用）
    var course_suggestion: CourseSuggestion?
    struct CourseSuggestion: Codable {
        var keep: [String]?
        var drop: [String]?
        var reason: String?
    }

    struct Project: Codable {
        var name: String?
        var detail: String?
        var dates: String?
    }

    /// 从版本正文解析（兼容三种形态：内容 JSON / 纯文本 / 旧 payload full_text）
    static func parse(versionFullText: String) -> ResumeContent {
        if let data = versionFullText.data(using: .utf8),
           let c = try? JSONDecoder().decode(ResumeContent.self, from: data),
           c.name != nil || c.experience != nil || c.summary != nil || c.projects != nil || c.education != nil || c.skills != nil {
            return c
        }
        // v5.1.7：纯文本 → 标准节结构化（模板才能排出 summary/skills/experience/education 差异）
        return ResumeTextParser.parse(versionFullText)
    }

    static func loadSample() -> ResumeContent? {
        guard let url = Bundle.main.url(forResource: "sample-resume", withExtension: "json"),
              let data = try? Data(contentsOf: url),
              let sample = try? JSONDecoder().decode(SampleFile.self, from: data) else { return nil }
        return sample.en
    }
    struct SampleFile: Codable { let en: ResumeContent?; let zh: ResumeContent?; let student: ResumeContent? }
}

// MARK: - 用户属性选择（P50-21 三行 chip；持久化=全局上次选择 + 每版本 override）

struct TemplateAttrs: Codable, Equatable {
    var theme: String
    var pair: String
    var density: String

    static func resolved(spec: TemplateSpec, override: TemplateAttrs?, lastUsed: TemplateAttrs?) -> TemplateAttrs {
        let o = override ?? lastUsed
        return TemplateAttrs(
            theme: o?.theme ?? spec.theme_default,
            pair: o?.pair ?? spec.pair,
            density: o?.density ?? spec.density_default)
    }
    static let lastUsedKey = "pp.template.last_used"
    static func loadLastUsed() -> TemplateAttrs? {
        guard let data = UserDefaults.standard.data(forKey: lastUsedKey) else { return nil }
        return try? JSONDecoder().decode(TemplateAttrs.self, from: data)
    }
    static func saveLastUsed(_ a: TemplateAttrs) {
        if let data = try? JSONEncoder().encode(a) {
            UserDefaults.standard.set(data, forKey: lastUsedKey)
        }
    }
}
