// StudentModels.swift — 学生模式（Student Edition M0）数据模型。
//
// 纪律：
//   - 与 docs/STUDENT-API-CONTRACT.md 一一对应；英文接口字段不动，注释用中文。
//   - 所有字段宽容解码（缺字段/类型不符 → 默认值），旧服务端 / 空数据不崩。
//   - `home.next_action.kind` 先用 String 存，再映射枚举（未知值不导致整页解码失败）。
import Foundation

// MARK: - 宽容解码工具（缺字段/类型不符一律回落默认值）

extension KeyedDecodingContainer {
    func ppString(_ key: Key) -> String { (try? decodeIfPresent(String.self, forKey: key)) ?? "" }
    func ppInt(_ key: Key) -> Int { (try? decodeIfPresent(Int.self, forKey: key)) ?? 0 }
    func ppBool(_ key: Key) -> Bool { (try? decodeIfPresent(Bool.self, forKey: key)) ?? false }
    func ppDouble(_ key: Key) -> Double { (try? decodeIfPresent(Double.self, forKey: key)) ?? 0 }
    func ppStrings(_ key: Key) -> [String] { (try? decodeIfPresent([String].self, forKey: key)) ?? [] }
    func ppArray<T: Decodable>(_ key: Key, _ type: T.Type) -> [T] {
        (try? decodeIfPresent([T].self, forKey: key)) ?? []
    }
    func ppObject<T: Decodable>(_ key: Key, _ type: T.Type) -> T? {
        try? decodeIfPresent(T.self, forKey: key)
    }
}

// MARK: - 0. 入口与模式

struct StudentEntryCard: Decodable, Identifiable {
    var id: String
    var title: String
    var subtitle: String
    var body: String
    var cta: String
    var bullets: [String]

    enum CodingKeys: String, CodingKey { case id, title, subtitle, body, cta, bullets }

    init(id: String, title: String, subtitle: String, body: String, cta: String, bullets: [String]) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.body = body
        self.cta = cta
        self.bullets = bullets
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        title = c.ppString(.title)
        subtitle = c.ppString(.subtitle)
        body = c.ppString(.body)
        cta = c.ppString(.cta)
        bullets = c.ppStrings(.bullets)
    }

    /// 服务端不可达时的本地兜底（文案与 entry 端点一致）
    static let fallbackCards: [StudentEntryCard] = [
        StudentEntryCard(
            id: "student", title: "我是学生", subtitle: "从第一条 brag 到第一份 offer",
            body: "方向不确定也能开始：先记证据，再定方向，最后才写简历。", cta: "进入学生模式",
            bullets: ["专业常见方向 4 条", "学期路径 + 学校活动", "学生简历：教育在前、无实习也合法"]),
        StudentEntryCard(
            id: "professional", title: "我是职场人", subtitle: "深挖 → 圆桌评审 → 模板导出",
            body: "现有主流程不变：简历深挖、评审、面试、成长档案。", cta: "进入职场模式",
            bullets: ["简历深挖与五席评审", "模拟面试", "模板导出（ATS 单栏）"]),
    ]
}

struct StudentEntryBox: Decodable {
    var mode: String
    var hasProfile: Bool
    var cards: [StudentEntryCard]
    var note: String

    enum CodingKeys: String, CodingKey { case mode, hasProfile = "has_profile", cards, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mode = c.ppString(.mode)
        hasProfile = c.ppBool(.hasProfile)
        cards = c.ppArray(.cards, StudentEntryCard.self)
        note = c.ppString(.note)
    }
}

struct StudentModeBox: Decodable {
    var mode: String
    var profile: StudentProfile?
    var needsOnboarding: Bool

    enum CodingKeys: String, CodingKey { case mode, profile, needsOnboarding = "needs_onboarding" }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mode = c.ppString(.mode)
        profile = c.ppObject(.profile, StudentProfile.self)
        needsOnboarding = c.ppBool(.needsOnboarding)
    }
}

// MARK: - 1. Onboarding / Profile

struct StudentProfile: Decodable {
    var accountID: String = ""
    var schoolID: String = ""
    var schoolName: String = ""
    var cohortID: String = ""
    var major: String = ""
    var degree: String = ""
    var gradTerm: String = ""
    var gradYear: Int = 0
    var isInternational = false
    var targetDirection: String = ""
    var visibility: String = ""
    var accountMode: String = ""
    var consentVersion: String = ""
    var onboardedAt: String = ""
    var createdAt: String = ""
    var updatedAt: String = ""

    enum CodingKeys: String, CodingKey {
        case accountID = "account_id", schoolID = "school_id", schoolName = "school_name", cohortID = "cohort_id"
        case major, degree, gradTerm = "grad_term", gradYear = "grad_year", isInternational = "is_international"
        case targetDirection = "target_direction", visibility, accountMode = "account_mode"
        case consentVersion = "consent_version", onboardedAt = "onboarded_at", createdAt = "created_at", updatedAt = "updated_at"
    }

    init() {}

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accountID = c.ppString(.accountID)
        schoolID = c.ppString(.schoolID)
        schoolName = c.ppString(.schoolName)
        cohortID = c.ppString(.cohortID)
        major = c.ppString(.major)
        degree = c.ppString(.degree)
        gradTerm = c.ppString(.gradTerm)
        gradYear = c.ppInt(.gradYear)
        isInternational = c.ppBool(.isInternational)
        targetDirection = c.ppString(.targetDirection)
        visibility = c.ppString(.visibility)
        accountMode = c.ppString(.accountMode)
        consentVersion = c.ppString(.consentVersion)
        onboardedAt = c.ppString(.onboardedAt)
        createdAt = c.ppString(.createdAt)
        updatedAt = c.ppString(.updatedAt)
    }
}

/// 轻量档案摘要（AppState.studentProfile 单源；「我的」页只读展示 + 首启模式门判据）
struct StudentProfileSummary: Equatable {
    var accountID: String
    var schoolID: String
    var schoolName: String
    var major: String
    var degree: String
    var gradTerm: String
    var gradYear: Int
    var targetDirection: String
    var accountMode: String
    var isInternational: Bool
    var visibility: String

    init(profile: StudentProfile) {
        accountID = profile.accountID
        schoolID = profile.schoolID
        schoolName = profile.schoolName
        major = profile.major
        degree = profile.degree
        gradTerm = profile.gradTerm
        gradYear = profile.gradYear
        targetDirection = profile.targetDirection
        accountMode = profile.accountMode
        isInternational = profile.isInternational
        visibility = profile.visibility
    }

    /// major + grad_year 是 onboarding 必填——齐了才算「已有档案」
    var isOnboarded: Bool { !major.isEmpty && gradYear > 0 }

    var schoolDisplay: String { schoolName.isEmpty ? "还没有学校" : schoolName }

    var graduationDisplay: String {
        let term = gradTerm.isEmpty ? "" : gradTerm + " "
        return gradYear > 0 ? "\(term)\(gradYear)".trimmingCharacters(in: .whitespaces) : "未填写"
    }
}

struct StudentProfileBox: Decodable {
    var profile: StudentProfile?
    var mode: String
    var exists: Bool
    var plan: String

    enum CodingKeys: String, CodingKey { case profile, mode, exists, plan }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        profile = c.ppObject(.profile, StudentProfile.self)
        mode = c.ppString(.mode)
        exists = c.ppBool(.exists)
        plan = c.ppString(.plan)
    }
}

struct StudentSchoolOption: Decodable, Identifiable {
    var id: String
    var name: String
    var domain: String
    var demo: Bool

    enum CodingKeys: String, CodingKey { case id, name, domain, demo }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        name = c.ppString(.name)
        domain = c.ppString(.domain)
        demo = c.ppBool(.demo)
    }
}

struct StudentOptionsBox: Decodable {
    var schools: [StudentSchoolOption]
    var majors: [String]
    var degrees: [String]
    var gradTerms: [String]
    var consentVersion: String
    var consentCopy: String
    var steps: [String]

    enum CodingKeys: String, CodingKey {
        case schools, majors, degrees, gradTerms = "grad_terms"
        case consentVersion = "consent_version", consentCopy = "consent_copy", steps
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        schools = c.ppArray(.schools, StudentSchoolOption.self)
        majors = c.ppStrings(.majors)
        degrees = c.ppStrings(.degrees)
        gradTerms = c.ppStrings(.gradTerms)
        consentVersion = c.ppString(.consentVersion)
        consentCopy = c.ppString(.consentCopy)
        steps = c.ppStrings(.steps)
    }

    /// 服务端不可达时的本地兜底（学校列表为空，学位/学期用契约里的固定枚举）
    static var fallback: StudentOptionsBox { StudentOptionsBox(decoder: EmptyDecoder()) }
}

struct StudentOnboardingBox: Decodable {
    var profile: StudentProfile?
    var accountMode: String

    enum CodingKeys: String, CodingKey { case profile, accountMode = "account_mode" }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        profile = c.ppObject(.profile, StudentProfile.self)
        accountMode = c.ppString(.accountMode)
    }
}

// MARK: - 2. 学生 Home

enum StudentNextActionKind: String {
    case findDirection = "find_direction"
    case recordBrag = "record_brag"
    case buildResume = "build_resume"
    case practiceInterview = "practice_interview"
    case applyChecklist = "apply_checklist"
    case unknown = "unknown"
}

struct StudentNextAction: Decodable {
    var kind: String
    var title: String
    var body: String
    var cta: String
    var deepLink: String
    var rationale: String
    var checklist: [StudentChecklistItem] = []

    enum CodingKeys: String, CodingKey {
        case kind, title, body, cta, deepLink = "deep_link", rationale, checklist
    }

    init(kind: String, title: String, body: String, cta: String, deepLink: String, rationale: String,
         checklist: [StudentChecklistItem] = []) {
        self.kind = kind
        self.title = title
        self.body = body
        self.cta = cta
        self.deepLink = deepLink
        self.rationale = rationale
        self.checklist = checklist
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = c.ppString(.kind)
        title = c.ppString(.title)
        body = c.ppString(.body)
        cta = c.ppString(.cta)
        deepLink = c.ppString(.deepLink)
        rationale = c.ppString(.rationale)
        checklist = c.ppArray(.checklist, StudentChecklistItem.self)
    }

    /// String → 枚举（未知值落到 .unknown，不抛错）
    var actionKind: StudentNextActionKind { StudentNextActionKind(rawValue: kind) ?? .unknown }

    var ctaText: String { cta.isEmpty ? "继续" : cta }
}

struct StudentTimelineNode: Decodable, Identifiable {
    var id: String
    var title: String
    var window: String
    var start: String
    var end: String
    var kind: String
    var detail: String
    var status: String
    var deadline: String
    var source: String

    enum CodingKeys: String, CodingKey {
        case id, title, window, start, end, kind, detail, status, deadline, source
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        title = c.ppString(.title)
        window = c.ppString(.window)
        start = c.ppString(.start)
        end = c.ppString(.end)
        kind = c.ppString(.kind)
        detail = c.ppString(.detail)
        status = c.ppString(.status)
        deadline = c.ppString(.deadline)
        source = c.ppString(.source)
    }

    var isActive: Bool { status == "active" }
    var isSchoolSource: Bool { source == "school" }
}

struct StudentStreak: Decodable {
    var days: Int
    var thisWeek: Int
    var lastCapturedAt: String

    enum CodingKeys: String, CodingKey { case days, thisWeek = "this_week", lastCapturedAt = "last_captured_at" }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        days = c.ppInt(.days)
        thisWeek = c.ppInt(.thisWeek)
        lastCapturedAt = c.ppString(.lastCapturedAt)
    }
}

struct StudentReadiness: Decodable {
    var directionSelected: Bool
    var bragCount: Int
    var resumeComplete: Bool
    var interviewCount: Int

    enum CodingKeys: String, CodingKey {
        case directionSelected = "direction_selected", bragCount = "brag_count"
        case resumeComplete = "resume_complete", interviewCount = "interview_count"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        directionSelected = c.ppBool(.directionSelected)
        bragCount = c.ppInt(.bragCount)
        resumeComplete = c.ppBool(.resumeComplete)
        interviewCount = c.ppInt(.interviewCount)
    }
}

struct StudentActivityCard: Decodable, Identifiable {
    var id: String
    var title: String
    var type: String
    var deadline: String
    var evidenceToCapture: [String]

    enum CodingKeys: String, CodingKey {
        case id, title, type, deadline, evidenceToCapture = "evidence_to_capture"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        title = c.ppString(.title)
        type = c.ppString(.type)
        deadline = c.ppString(.deadline)
        evidenceToCapture = c.ppStrings(.evidenceToCapture)
    }
}

struct StudentHome: Decodable {
    var mode: String
    var major: String
    var gradYear: Int
    var greeting: String
    var weekLine: String
    var nextAction: StudentNextAction?
    var timeline: [StudentTimelineNode]
    var streak: StudentStreak?
    var readiness: StudentReadiness?
    var schoolActivities: [StudentActivityCard]
    var plan: String
    var apply: StudentApplyChecklist?

    enum CodingKeys: String, CodingKey {
        case mode, major, gradYear = "grad_year", greeting, weekLine = "week_line"
        case nextAction = "next_action", timeline, streak, readiness
        case schoolActivities = "school_activities", plan, apply
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mode = c.ppString(.mode)
        major = c.ppString(.major)
        gradYear = c.ppInt(.gradYear)
        greeting = c.ppString(.greeting)
        weekLine = c.ppString(.weekLine)
        nextAction = c.ppObject(.nextAction, StudentNextAction.self)
        timeline = c.ppArray(.timeline, StudentTimelineNode.self)
        streak = c.ppObject(.streak, StudentStreak.self)
        readiness = c.ppObject(.readiness, StudentReadiness.self)
        schoolActivities = c.ppArray(.schoolActivities, StudentActivityCard.self)
        plan = c.ppString(.plan)
        apply = c.ppObject(.apply, StudentApplyChecklist.self)
    }

    /// 服务端没下发 next_action 时的兜底主 CTA（仍保证「唯一主按钮」）
    var primaryAction: StudentNextAction {
        nextAction ?? StudentNextAction(
            kind: StudentNextActionKind.findDirection.rawValue,
            title: "先花 3 分钟，看看你专业常见的 4 条路。",
            body: "不用现在决定，先知道有哪些选择。",
            cta: "找方向", deepLink: "student://directions", rationale: "还没有选主方向")
    }

    var streakDays: Int { streak?.days ?? 0 }
    var weekCount: Int { streak?.thisWeek ?? 0 }
    var readinessValue: StudentReadiness {
        readiness ?? StudentReadiness(decoder: EmptyDecoder())
    }
}

struct StudentTimelineBox: Decodable {
    var nodes: [StudentTimelineNode]
    var note: String

    enum CodingKeys: String, CodingKey { case nodes, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodes = c.ppArray(.nodes, StudentTimelineNode.self)
        note = c.ppString(.note)
    }
}

// MARK: - 3. 方向

struct StudentCohortDistribution: Decodable, Identifiable {
    var direction: String
    var pct: Int
    var count: Int
    var id: String { direction }

    enum CodingKeys: String, CodingKey { case direction, pct, count }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        direction = c.ppString(.direction)
        pct = c.ppInt(.pct)
        count = c.ppInt(.count)
    }
}

struct StudentCohortBaseline: Decodable {
    var available: Bool
    var sampleSize: Int
    var yearRange: String
    var source: String
    var distribution: [StudentCohortDistribution]
    var note: String
    var demo: Bool

    enum CodingKeys: String, CodingKey {
        case available, sampleSize = "sample_size", yearRange = "year_range", source
        case distribution, note, demo
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        available = c.ppBool(.available)
        sampleSize = c.ppInt(.sampleSize)
        yearRange = c.ppString(.yearRange)
        source = c.ppString(.source)
        distribution = c.ppArray(.distribution, StudentCohortDistribution.self)
        note = c.ppString(.note)
        demo = c.ppBool(.demo)
    }

    /// 硬约束：available=false 或 sample_size<10 时，页面任何位置不得出现「本校 X%」
    var canShowPercent: Bool { available && sampleSize >= 10 }
}

struct StudentDirectionReason: Decodable, Identifiable {
    var quote: String
    var link: String
    var source: String
    var id: String { quote + link + source }

    enum CodingKeys: String, CodingKey { case quote, link, source }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        quote = c.ppString(.quote)
        link = c.ppString(.link)
        source = c.ppString(.source)
    }
}

struct StudentDirectionCard: Decodable, Identifiable {
    var title: String
    var match: Int
    var reasons: [StudentDirectionReason]
    var typicalRoles: [String]
    var cohortNote: String
    var majorNote: String
    var sponsorshipNote: String
    var reasonsSource: String
    var typicalCourses: [String]
    var suggestedActions: [String]
    var id: String { title }

    enum CodingKeys: String, CodingKey {
        case title, match, reasons, typicalRoles = "typical_roles"
        case cohortNote = "cohort_note", majorNote = "major_note", sponsorshipNote = "sponsorship_note"
        case reasonsSource = "reasons_source", typicalCourses = "typical_courses", suggestedActions = "suggested_actions"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = c.ppString(.title)
        match = c.ppInt(.match)
        reasons = c.ppArray(.reasons, StudentDirectionReason.self)
        typicalRoles = c.ppStrings(.typicalRoles)
        cohortNote = c.ppString(.cohortNote)
        majorNote = c.ppString(.majorNote)
        sponsorshipNote = c.ppString(.sponsorshipNote)
        reasonsSource = c.ppString(.reasonsSource)
        typicalCourses = c.ppStrings(.typicalCourses)
        suggestedActions = c.ppStrings(.suggestedActions)
    }
}

struct StudentDirectionsBox: Decodable {
    var major: String
    var gradYear: Int
    var majorPreset: [String]
    var cohortBaseline: StudentCohortBaseline?
    var cards: [StudentDirectionCard]
    var selected: String
    var prompt: String
    var note: String

    enum CodingKeys: String, CodingKey {
        case major, gradYear = "grad_year", majorPreset = "major_preset"
        case cohortBaseline = "cohort_baseline", cards, selected, prompt, note
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        major = c.ppString(.major)
        gradYear = c.ppInt(.gradYear)
        majorPreset = c.ppStrings(.majorPreset)
        cohortBaseline = c.ppObject(.cohortBaseline, StudentCohortBaseline.self)
        cards = c.ppArray(.cards, StudentDirectionCard.self)
        selected = c.ppString(.selected)
        prompt = c.ppString(.prompt)
        note = c.ppString(.note)
    }

    var cohortCanShowPercent: Bool { cohortBaseline?.canShowPercent == true }
}

struct StudentResolveBox: Decodable {
    var direction: String
    var matched: Bool
    var jdReady: Bool
    var subPaths: [String]
    var note: String
    var directions: StudentDirectionsBox?

    enum CodingKeys: String, CodingKey {
        case direction, matched, jdReady = "jd_ready", subPaths = "sub_paths", note, directions
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        direction = c.ppString(.direction)
        matched = c.ppBool(.matched)
        jdReady = c.ppBool(.jdReady)
        subPaths = c.ppStrings(.subPaths)
        note = c.ppString(.note)
        directions = c.ppObject(.directions, StudentDirectionsBox.self)
    }
}

// MARK: - 4. 路径 / 计划

struct StudentMilestone: Decodable, Identifiable {
    var id: String
    var year: Int
    var semester: String
    var action: String
    var evidence: String
    var deadline: String
    var deadlineKind: String
    var kind: String
    var source: String
    var status: String

    enum CodingKeys: String, CodingKey {
        case id, year, semester, action, evidence, deadline
        case deadlineKind = "deadline_kind", kind, source, status
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        year = c.ppInt(.year)
        semester = c.ppString(.semester)
        action = c.ppString(.action)
        evidence = c.ppString(.evidence)
        deadline = c.ppString(.deadline)
        deadlineKind = c.ppString(.deadlineKind)
        kind = c.ppString(.kind)
        source = c.ppString(.source)
        status = c.ppString(.status)
    }

    var isSchoolActivity: Bool { source == "school_activity" }
    var statusText: String {
        switch status {
        case "past": return "已过去"
        case "current": return "进行中"
        case "upcoming": return "待开始"
        default: return "学期窗口"
        }
    }
}

struct StudentPathBox: Decodable {
    var direction: String
    var major: String
    var title: String
    var source: String
    var sampleSize: Int
    var confidence: String
    var milestones: [StudentMilestone]
    var courses: [String]
    var activities: [String]
    var note: String
    var schoolPaths: [String]

    enum CodingKeys: String, CodingKey {
        case direction, major, title, source, sampleSize = "sample_size", confidence
        case milestones, courses, activities, note, schoolPaths = "school_paths"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        direction = c.ppString(.direction)
        major = c.ppString(.major)
        title = c.ppString(.title)
        source = c.ppString(.source)
        sampleSize = c.ppInt(.sampleSize)
        confidence = c.ppString(.confidence)
        milestones = c.ppArray(.milestones, StudentMilestone.self)
        courses = c.ppStrings(.courses)
        activities = c.ppStrings(.activities)
        note = c.ppString(.note)
        schoolPaths = c.ppStrings(.schoolPaths)
    }
}

struct StudentPlanItem: Decodable, Identifiable {
    var id: String
    var title: String
    var evidence: String
    var deadline: String
    var direction: String
    var status: String
    var createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, title, evidence, deadline, direction, status, createdAt = "created_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        title = c.ppString(.title)
        evidence = c.ppString(.evidence)
        deadline = c.ppString(.deadline)
        direction = c.ppString(.direction)
        status = c.ppString(.status)
        createdAt = c.ppString(.createdAt)
    }
}

struct StudentPlansBox: Decodable {
    var items: [StudentPlanItem]

    enum CodingKeys: String, CodingKey { case items }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = c.ppArray(.items, StudentPlanItem.self)
    }
}

struct StudentPlanAddBox: Decodable {
    var id: String

    enum CodingKeys: String, CodingKey { case id }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
    }
}

// MARK: - 5. Brag / 活动教练

struct StudentBragEvidence: Decodable {
    var role: String
    var scale: String
    var action: String
    var result: String
    var number: String
    var artifact: String
    var tags: [String]

    enum CodingKeys: String, CodingKey { case role, scale, action, result, number, artifact, tags }

    init(role: String = "", scale: String = "", action: String = "", result: String = "",
         number: String = "", artifact: String = "", tags: [String] = []) {
        self.role = role
        self.scale = scale
        self.action = action
        self.result = result
        self.number = number
        self.artifact = artifact
        self.tags = tags
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        role = c.ppString(.role)
        scale = c.ppString(.scale)
        action = c.ppString(.action)
        result = c.ppString(.result)
        number = c.ppString(.number)
        artifact = c.ppString(.artifact)
        tags = c.ppStrings(.tags)
    }

    var isEmpty: Bool {
        role.isEmpty && scale.isEmpty && action.isEmpty && result.isEmpty && number.isEmpty
            && artifact.isEmpty && tags.isEmpty
    }

    var asBody: [String: Any] {
        ["role": role, "scale": scale, "action": action, "result": result,
         "number": number, "artifact": artifact, "tags": tags]
    }
}

struct StudentBrag: Decodable, Identifiable {
    var id: String
    var text: String
    var occurredAt: String
    var capturedAt: String
    var tags: [String]
    var evidence: StudentBragEvidence
    var visibility: String
    var status: String
    var hasEvidence: Bool

    enum CodingKeys: String, CodingKey {
        case id, text, occurredAt = "occurred_at", capturedAt = "captured_at", tags, evidence
        case visibility, status, hasEvidence = "has_evidence"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        text = c.ppString(.text)
        occurredAt = c.ppString(.occurredAt)
        capturedAt = c.ppString(.capturedAt)
        tags = c.ppStrings(.tags)
        evidence = c.ppObject(.evidence, StudentBragEvidence.self) ?? StudentBragEvidence()
        visibility = c.ppString(.visibility)
        status = c.ppString(.status)
        hasEvidence = c.ppBool(.hasEvidence)
    }
}

struct StudentBragsBox: Decodable {
    var items: [StudentBrag]
    var note: String

    enum CodingKeys: String, CodingKey { case items, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = c.ppArray(.items, StudentBrag.self)
        note = c.ppString(.note)
    }
}

struct StudentAdvice: Decodable {
    var verdict: String
    var reason: String
    var evidenceToCapture: [String]
    var bulletDraft: String
    var alternative: String
    var source: String
    var disclaimer: String

    enum CodingKeys: String, CodingKey {
        case verdict, reason, evidenceToCapture = "evidence_to_capture"
        case bulletDraft = "bullet_draft", alternative, source, disclaimer
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        verdict = c.ppString(.verdict)
        reason = c.ppString(.reason)
        evidenceToCapture = c.ppStrings(.evidenceToCapture)
        bulletDraft = c.ppString(.bulletDraft)
        alternative = c.ppString(.alternative)
        source = c.ppString(.source)
        disclaimer = c.ppString(.disclaimer)
    }

    var verdictText: String {
        switch verdict {
        case "worth_it": return "值得做"
        case "maybe": return "可以做，但要挑重点"
        case "skip": return "性价比一般"
        default: return "建议"
        }
    }
}

// MARK: - 6. 学生简历

struct StudentEducation: Decodable {
    var school: String = ""
    var degree: String = ""
    var major: String = ""
    var gradDate: String = ""
    var location: String = ""
    var gpa: String = ""
    var majorGPA: String = ""
    var relevantCoursework: [String] = []
    var honors: [String] = []

    enum CodingKeys: String, CodingKey {
        case school, degree, major, gradDate = "grad_date", location, gpa
        case majorGPA = "major_gpa", relevantCoursework = "relevant_coursework", honors
    }

    init() {}

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        school = c.ppString(.school)
        degree = c.ppString(.degree)
        major = c.ppString(.major)
        gradDate = c.ppString(.gradDate)
        location = c.ppString(.location)
        gpa = c.ppString(.gpa)
        majorGPA = c.ppString(.majorGPA)
        relevantCoursework = c.ppStrings(.relevantCoursework)
        honors = c.ppStrings(.honors)
    }

    var asBody: [String: Any] {
        ["school": school, "degree": degree, "major": major, "grad_date": gradDate,
         "location": location, "gpa": gpa, "major_gpa": majorGPA,
         "relevant_coursework": relevantCoursework, "honors": honors]
    }
}

struct StudentResumeActivity: Decodable {
    var organization: String
    var role: String
    var dates: String
    var impact: String

    enum CodingKeys: String, CodingKey { case organization, role, dates, impact }

    init(organization: String = "", role: String = "", dates: String = "", impact: String = "") {
        self.organization = organization
        self.role = role
        self.dates = dates
        self.impact = impact
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        organization = c.ppString(.organization)
        role = c.ppString(.role)
        dates = c.ppString(.dates)
        impact = c.ppString(.impact)
    }

    var asBody: [String: Any] {
        ["organization": organization, "role": role, "dates": dates, "impact": impact]
    }
}

struct StudentResume: Decodable {
    var resumeID: String
    var source: String
    var templateID: String
    var education: StudentEducation
    var activities: [StudentResumeActivity]
    var textChars: Int
    var createdAt: String
    var gpaAdvice: String
    var gpaDisplayed: Bool
    var experienceFree: Bool
    var note: String

    enum CodingKeys: String, CodingKey {
        case resumeID = "resume_id", source, templateID = "template_id", education, activities
        case textChars = "text_chars", createdAt = "created_at", gpaAdvice = "gpa_advice"
        case gpaDisplayed = "gpa_displayed", experienceFree = "experience_free", note
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        resumeID = c.ppString(.resumeID)
        source = c.ppString(.source)
        templateID = c.ppString(.templateID)
        education = c.ppObject(.education, StudentEducation.self) ?? StudentEducation()
        activities = c.ppArray(.activities, StudentResumeActivity.self)
        textChars = c.ppInt(.textChars)
        createdAt = c.ppString(.createdAt)
        gpaAdvice = c.ppString(.gpaAdvice)
        gpaDisplayed = c.ppBool(.gpaDisplayed)
        experienceFree = c.ppBool(.experienceFree)
        note = c.ppString(.note)
    }
}

struct StudentCourseSuggestion: Decodable {
    var keep: [String]
    var drop: [String]
    var reason: String
    var range: String
    var defaultCount: Int
    var requiresConfirmation: Bool
    var source: String

    enum CodingKeys: String, CodingKey {
        case keep, drop, reason, range, defaultCount = "default_count"
        case requiresConfirmation = "requires_confirmation", source
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        keep = c.ppStrings(.keep)
        drop = c.ppStrings(.drop)
        reason = c.ppString(.reason)
        range = c.ppString(.range)
        defaultCount = c.ppInt(.defaultCount)
        requiresConfirmation = c.ppBool(.requiresConfirmation)
        source = c.ppString(.source)
    }
}

struct StudentResumeBox: Decodable {
    var resume: StudentResume?
    var courseSuggestion: StudentCourseSuggestion?
    var templatesNote: String

    enum CodingKeys: String, CodingKey {
        case resume, courseSuggestion = "course_suggestion", templatesNote = "templates_note"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        resume = c.ppObject(.resume, StudentResume.self)
        courseSuggestion = c.ppObject(.courseSuggestion, StudentCourseSuggestion.self)
        templatesNote = c.ppString(.templatesNote)
    }
}

struct StudentCourseSuggestionBox: Decodable {
    var suggestion: StudentCourseSuggestion?
    var note: String

    enum CodingKeys: String, CodingKey { case suggestion, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        suggestion = c.ppObject(.suggestion, StudentCourseSuggestion.self)
        note = c.ppString(.note)
    }
}

struct StudentQuotaState: Decodable {
    var feature: String
    var plan: String
    var limit: Int
    var used: Int
    var remaining: Int
    var window: String
    var resetAt: String

    enum CodingKeys: String, CodingKey {
        case feature, plan, limit, used, remaining, window, resetAt = "reset_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        feature = c.ppString(.feature)
        plan = c.ppString(.plan)
        limit = c.ppInt(.limit)
        used = c.ppInt(.used)
        remaining = c.ppInt(.remaining)
        window = c.ppString(.window)
        resetAt = c.ppString(.resetAt)
    }
}

struct StudentExportBox: Decodable {
    var allowed: Bool
    var format: String
    var quota: StudentQuotaState?
    var note: String

    enum CodingKeys: String, CodingKey { case allowed, format, quota, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        allowed = c.ppBool(.allowed)
        format = c.ppString(.format)
        quota = c.ppObject(.quota, StudentQuotaState.self)
        note = c.ppString(.note)
    }
}

// MARK: - 7. Career Record / 分享 / 权益

struct StudentRecordEvent: Decodable, Identifiable {
    var at: String
    var kind: String
    var title: String
    var summary: String
    var id: String { at + "|" + kind + "|" + title + "|" + summary }

    enum CodingKeys: String, CodingKey { case at, kind, title, summary }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        at = c.ppString(.at)
        kind = c.ppString(.kind)
        title = c.ppString(.title)
        summary = c.ppString(.summary)
    }

    var kindIcon: String {
        switch kind {
        case "brag": return "pencil.line"
        case "direction": return "safari.fill"
        case "resume": return "doc.text.fill"
        case "interview": return "mic.fill"
        case "outcome": return "checkmark.seal.fill"
        case "plan": return "calendar.badge.plus"
        case "share": return "square.and.arrow.up"
        default: return "circle.fill"
        }
    }
}

struct StudentOutcome: Decodable, Identifiable {
    var id: String
    var term: String
    var type: String
    var employer: String
    var role: String
    var selfReported: Bool
    var verified: Bool
    var createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, term, type, employer, role, selfReported = "self_reported"
        case verified, createdAt = "created_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        term = c.ppString(.term)
        type = c.ppString(.type)
        employer = c.ppString(.employer)
        role = c.ppString(.role)
        selfReported = c.ppBool(.selfReported)
        verified = c.ppBool(.verified)
        createdAt = c.ppString(.createdAt)
    }
}

struct StudentRecordBox: Decodable {
    var accountID: String
    var profile: StudentProfile?
    var events: [StudentRecordEvent]
    var brags: [StudentBrag]
    var plans: [StudentPlanItem]
    var outcomes: [StudentOutcome]
    var education: StudentEducation
    var activities: [StudentResumeActivity]
    var exportedAt: String
    var schemaVersion: String

    enum CodingKeys: String, CodingKey {
        case accountID = "account_id", profile, events, brags, plans, outcomes, education
        case activities, exportedAt = "exported_at", schemaVersion = "schema_version"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accountID = c.ppString(.accountID)
        profile = c.ppObject(.profile, StudentProfile.self)
        events = c.ppArray(.events, StudentRecordEvent.self)
        brags = c.ppArray(.brags, StudentBrag.self)
        plans = c.ppArray(.plans, StudentPlanItem.self)
        outcomes = c.ppArray(.outcomes, StudentOutcome.self)
        education = c.ppObject(.education, StudentEducation.self) ?? StudentEducation()
        activities = c.ppArray(.activities, StudentResumeActivity.self)
        exportedAt = c.ppString(.exportedAt)
        schemaVersion = c.ppString(.schemaVersion)
    }
}

struct StudentSharePayload: Decodable {
    var major: String
    var direction: String
    var gradYear: Int
    var bragCount: Int
    var streakDays: Int
    var resumeComplete: Bool
    var interviewCount: Int
    var badge: String

    enum CodingKeys: String, CodingKey {
        case major, direction, gradYear = "grad_year", bragCount = "brag_count"
        case streakDays = "streak_days", resumeComplete = "resume_complete"
        case interviewCount = "interview_count", badge
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        major = c.ppString(.major)
        direction = c.ppString(.direction)
        gradYear = c.ppInt(.gradYear)
        bragCount = c.ppInt(.bragCount)
        streakDays = c.ppInt(.streakDays)
        resumeComplete = c.ppBool(.resumeComplete)
        interviewCount = c.ppInt(.interviewCount)
        badge = c.ppString(.badge)
    }
}

struct StudentShareCard: Decodable {
    var id: String
    var kind: String
    var slug: String
    var payload: StudentSharePayload?
    var valid: Bool
    var note: String
    var referralCode: String

    enum CodingKeys: String, CodingKey {
        case id, kind, slug, payload, valid, note, referralCode = "referral_code"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        kind = c.ppString(.kind)
        slug = c.ppString(.slug)
        payload = c.ppObject(.payload, StudentSharePayload.self)
        valid = c.ppBool(.valid)
        note = c.ppString(.note)
        referralCode = c.ppString(.referralCode)
    }
}

struct StudentDeletedCounts: Decodable {
    var brags: Int
    var resumes: Int

    enum CodingKeys: String, CodingKey { case brags, resumes }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        brags = c.ppInt(.brags)
        resumes = c.ppInt(.resumes)
    }
}

struct StudentDeleteBox: Decodable {
    var deleted: StudentDeletedCounts?
    var note: String

    enum CodingKeys: String, CodingKey { case deleted, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        deleted = c.ppObject(.deleted, StudentDeletedCounts.self)
        note = c.ppString(.note)
    }
}

struct StudentReferralBox: Decodable {
    var code: String
    var redeemed: Int
    var rewardAI: Int
    var link: String

    enum CodingKeys: String, CodingKey { case code, redeemed, rewardAI = "reward_ai_actions", link }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = c.ppString(.code)
        redeemed = c.ppInt(.redeemed)
        rewardAI = c.ppInt(.rewardAI)
        link = c.ppString(.link)
    }
}

/// r48a：学生 SKU（服务端 /api/student/entitlements 的 plans[]）。
struct StudentPlan: Decodable, Identifiable, Hashable {
    var id: String
    var name: String
    var nameEn: String
    var priceUSD: Double?
    var days: Int?
    var period: String?
    var grants: [String: Int]
    var description: String

    enum CodingKeys: String, CodingKey {
        case id, name, days, period, grants, description
        case nameEn = "name_en"
        case priceUSD = "price_usd"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        name = c.ppString(.name)
        nameEn = (try? c.decodeIfPresent(String.self, forKey: .nameEn)) ?? ""
        priceUSD = (try? c.decodeIfPresent(Double.self, forKey: .priceUSD))
        days = (try? c.decodeIfPresent(Int.self, forKey: .days))
        period = (try? c.decodeIfPresent(String.self, forKey: .period))
        grants = (try? c.decodeIfPresent([String: Int].self, forKey: .grants)) ?? [:]
        description = (try? c.decodeIfPresent(String.self, forKey: .description)) ?? ""
    }

    var displayName: String {
        LocalizationManager.shared.isChinese ? name : (nameEn.isEmpty ? name : nameEn)
    }
}

struct StudentEntitlementsBox: Decodable {
    var plan: String
    var quotas: [StudentQuotaState]
    var notes: [String]
    var prices: [String: Double]
    // r48a：真实 SKU 权益（缺失时回落到旧 prices，不显示写死的 60/6）
    var plans: [StudentPlan]

    enum CodingKeys: String, CodingKey { case plan, quotas, notes, prices, plans }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        plan = c.ppString(.plan)
        quotas = c.ppArray(.quotas, StudentQuotaState.self)
        notes = c.ppStrings(.notes)
        prices = (try? c.decodeIfPresent([String: Double].self, forKey: .prices)) ?? [:]
        plans = (try? c.decodeIfPresent([StudentPlan].self, forKey: .plans)) ?? []
    }
}

// MARK: - 导出文件载荷（GET /api/student/record/export 返回裸文件，不是信封）

struct StudentDownload {
    var data: Data
    var filename: String
}

// MARK: - 空解码器（仅用于给「服务端未下发」的模型造默认值）

/// 一个永远抛错的 Decoder：任何字段解码都失败 → pp* 助手的默认值生效。
/// 用途：StudentHome.readinessValue / StudentOptionsBox 兜底等「理论上不该走到」的分支。
struct EmptyDecoder: Decoder {
    var codingPath: [CodingKey] = []
    var userInfo: [CodingUserInfoKey: Any] = [:]
    func container<Key>(keyedBy type: Key.Type) throws -> KeyedDecodingContainer<Key> where Key: CodingKey {
        throw DecodingError.dataCorrupted(.init(codingPath: codingPath, debugDescription: "empty"))
    }
    func unkeyedContainer() throws -> UnkeyedDecodingContainer {
        throw DecodingError.dataCorrupted(.init(codingPath: codingPath, debugDescription: "empty"))
    }
    func singleValueContainer() throws -> SingleValueDecodingContainer {
        throw DecodingError.dataCorrupted(.init(codingPath: codingPath, debugDescription: "empty"))
    }
}

extension StudentReadiness {
    /// 兜底空状态（服务端未下发 readiness 时避免整页空白）
    init(decoder: EmptyDecoder) {
        directionSelected = false
        bragCount = 0
        resumeComplete = false
        interviewCount = 0
    }
}

extension StudentOptionsBox {
    init(decoder: EmptyDecoder) {
        schools = []
        majors = []
        degrees = ["BS", "BA", "MS", "MA", "BBA", "MEng"]
        gradTerms = ["Spring", "Summer", "Fall", "Winter"]
        consentVersion = "2026-11-student-v1"
        consentCopy = "你的记录属于你。学校只能看到匿名的 cohort 趋势，看不到你的随记原文。你可以随时导出或删除全部记录；删除后只保留匿名计数。"
        steps = ["学校（可跳过）", "专业 / 学位 / 毕业时间", "国际学生？目标方向（可不知道）", "隐私说明"]
    }
}


// MARK: - 9. 投递板（apply checklist）

struct StudentChecklistItem: Decodable, Identifiable {
    var key: String
    var title: String
    var done: Bool
    var hint: String
    var id: String { key }

    enum CodingKeys: String, CodingKey { case key, title, done, hint }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = c.ppString(.key)
        title = c.ppString(.title)
        done = c.ppBool(.done)
        hint = c.ppString(.hint)
    }
}

struct StudentApplyChecklist: Decodable {
    var total: Int
    var applied: Int
    var interviewing: Int
    var offers: Int
    var items: [StudentChecklistItem]
    var nextHint: String
    var note: String

    enum CodingKeys: String, CodingKey {
        case total, applied, interviewing, offers, items
        case nextHint = "next_hint", note
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        total = c.ppInt(.total)
        applied = c.ppInt(.applied)
        interviewing = c.ppInt(.interviewing)
        offers = c.ppInt(.offers)
        items = c.ppArray(.items, StudentChecklistItem.self)
        nextHint = c.ppString(.nextHint)
        note = c.ppString(.note)
    }

    var doneCount: Int { items.filter(\.done).count }
}

struct StudentApplication: Decodable, Identifiable {
    var id: String
    var company: String
    var role: String
    var direction: String
    var source: String
    var url: String
    var status: String
    var appliedAt: String
    var nextAction: String
    var nextActionAt: String
    var notes: String
    var resumeVersionID: String
    var createdAt: String
    var updatedAt: String

    enum CodingKeys: String, CodingKey {
        case id, company, role, direction, source, url, status
        case appliedAt = "applied_at", nextAction = "next_action", nextActionAt = "next_action_at"
        case notes, resumeVersionID = "resume_version_id", createdAt = "created_at", updatedAt = "updated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        company = c.ppString(.company)
        role = c.ppString(.role)
        direction = c.ppString(.direction)
        source = c.ppString(.source)
        url = c.ppString(.url)
        status = c.ppString(.status)
        appliedAt = c.ppString(.appliedAt)
        nextAction = c.ppString(.nextAction)
        nextActionAt = c.ppString(.nextActionAt)
        notes = c.ppString(.notes)
        resumeVersionID = c.ppString(.resumeVersionID)
        createdAt = c.ppString(.createdAt)
        updatedAt = c.ppString(.updatedAt)
    }

    var statusLabel: String {
        switch status {
        case "saved": return "待投"
        case "applied": return "已投"
        case "interviewing": return "面试中"
        case "offer": return "Offer"
        case "rejected": return "未通过"
        case "withdrawn": return "已撤回"
        default: return status
        }
    }
}

struct StudentApplicationBox: Decodable {
    var applications: [StudentApplication]
    var count: Int
    var checklist: StudentApplyChecklist?
    var note: String

    enum CodingKeys: String, CodingKey { case applications, count, checklist, note }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        applications = c.ppArray(.applications, StudentApplication.self)
        count = c.ppInt(.count)
        checklist = c.ppObject(.checklist, StudentApplyChecklist.self)
        note = c.ppString(.note)
    }
}


/// 只有 {"ok":true} 的简单回执（DELETE 等）。
struct StudentSimpleOK: Decodable {
    var ok: Bool
    enum CodingKeys: String, CodingKey { case ok }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = c.ppBool(.ok)
    }
}


// MARK: - 10. 支付（报价 / 订单）

struct StudentQuote: Decodable {
    var sku: String
    var name: String
    var listAmountCents: Int
    var amountCents: Int
    var discountCents: Int
    var currency: String
    var couponCode: String
    var couponNote: String
    var grandfathered: Bool
    var kind: String
    var period: String
    var planDays: Int
    var bonusDays: Int

    enum CodingKeys: String, CodingKey {
        case sku, name, currency, kind, period
        case listAmountCents = "list_amount_cents", amountCents = "amount_cents"
        case discountCents = "discount_cents", couponCode = "coupon_code", couponNote = "coupon_note"
        case grandfathered, planDays = "plan_days", bonusDays = "bonus_days"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sku = c.ppString(.sku)
        name = c.ppString(.name)
        listAmountCents = c.ppInt(.listAmountCents)
        amountCents = c.ppInt(.amountCents)
        discountCents = c.ppInt(.discountCents)
        currency = c.ppString(.currency)
        couponCode = c.ppString(.couponCode)
        couponNote = c.ppString(.couponNote)
        grandfathered = c.ppBool(.grandfathered)
        kind = c.ppString(.kind)
        period = c.ppString(.period)
        planDays = c.ppInt(.planDays)
        bonusDays = c.ppInt(.bonusDays)
    }

    var priceText: String { String(format: "$%.2f", Double(amountCents) / 100) }
    var listText: String { String(format: "$%.2f", Double(listAmountCents) / 100) }
}

struct StudentQuoteBox: Decodable {
    var quote: StudentQuote?
    var note: String
    enum CodingKeys: String, CodingKey { case quote, note }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        quote = try? c.decodeIfPresent(StudentQuote.self, forKey: .quote)
        note = c.ppString(.note)
    }
}

struct StudentPaymentOrder: Decodable {
    var id: String
    var sku: String
    var amountCents: Int
    var currency: String
    var provider: String
    var status: String
    var couponCode: String
    var createdAt: String
    var paidAt: String

    enum CodingKeys: String, CodingKey {
        case id, sku, currency, provider, status
        case amountCents = "amount_cents", couponCode = "coupon_code"
        case createdAt = "created_at", paidAt = "paid_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.ppString(.id)
        sku = c.ppString(.sku)
        amountCents = c.ppInt(.amountCents)
        currency = c.ppString(.currency)
        provider = c.ppString(.provider)
        status = c.ppString(.status)
        couponCode = c.ppString(.couponCode)
        createdAt = c.ppString(.createdAt)
        paidAt = c.ppString(.paidAt)
    }

    var paid: Bool { status == "paid" }
}

struct StudentOrderBox: Decodable {
    var order: StudentPaymentOrder?
    var providerError: String
    enum CodingKeys: String, CodingKey { case order, providerError = "provider_error" }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        order = try? c.decodeIfPresent(StudentPaymentOrder.self, forKey: .order)
        providerError = c.ppString(.providerError)
    }
}


struct StudentOrderListBox: Decodable {
    var orders: [StudentPaymentOrder]
    enum CodingKeys: String, CodingKey { case orders }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        orders = c.ppArray(.orders, StudentPaymentOrder.self)
    }
}


// MARK: - 12. Apple 内购

struct StudentAppleTransactionInfo: Decodable {
    var transactionID: String
    var originalTransactionID: String
    var productID: String
    var sku: String
    var environment: String
    var verified: Bool
    var expiresDateMS: Int64

    enum CodingKeys: String, CodingKey {
        case transactionID = "transaction_id", originalTransactionID = "original_transaction_id"
        case productID = "product_id", sku, environment, verified, expiresDateMS = "expires_date_ms"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        transactionID = c.ppString(.transactionID)
        originalTransactionID = c.ppString(.originalTransactionID)
        productID = c.ppString(.productID)
        sku = c.ppString(.sku)
        environment = c.ppString(.environment)
        verified = c.ppBool(.verified)
        expiresDateMS = Int64(c.ppInt(.expiresDateMS))
    }
}

struct StudentAppleVerifyBox: Decodable {
    var order: StudentPaymentOrder?
    var transaction: StudentAppleTransactionInfo?
    var plan: String
    var note: String
    enum CodingKeys: String, CodingKey { case order, transaction, plan, note }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        order = try? c.decodeIfPresent(StudentPaymentOrder.self, forKey: .order)
        transaction = try? c.decodeIfPresent(StudentAppleTransactionInfo.self, forKey: .transaction)
        plan = c.ppString(.plan)
        note = c.ppString(.note)
    }
}

struct StudentAppleProductsBox: Decodable {
    var bundleID: String
    var products: [String: String]
    var trustMode: String
    var note: String
    enum CodingKeys: String, CodingKey { case bundleID = "bundle_id", products, trustMode = "trust_mode", note }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        bundleID = c.ppString(.bundleID)
        products = (try? c.decodeIfPresent([String: String].self, forKey: .products)) ?? [:]
        trustMode = c.ppString(.trustMode)
        note = c.ppString(.note)
    }
}


// MARK: - 13. 社团/校园 code

struct StudentOrgCodeBox: Decodable {
    var code: String
    var kind: String
    var proDays: Int
    var expiresAt: String
    var plan: String
    var mode: String
    var note: String

    enum CodingKeys: String, CodingKey {
        case code, kind, expiresAt = "expires_at", plan, mode, note
        case proDays = "pro_days"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = c.ppString(.code)
        kind = c.ppString(.kind)
        proDays = c.ppInt(.proDays)
        expiresAt = c.ppString(.expiresAt)
        plan = c.ppString(.plan)
        mode = c.ppString(.mode)
        note = c.ppString(.note)
    }
}


// MARK: - 14. 学生身份验证

struct StudentVerificationStatus: Decodable {
    var level: Int
    var verifiedEmail: String
    var verifiedAt: String
    var required: Bool
    var note: String

    enum CodingKeys: String, CodingKey {
        case level, verifiedEmail = "verified_email", verifiedAt = "verified_at", required, note
        case discountRequired = "discount_required"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        level = c.ppInt(.level)
        verifiedEmail = c.ppString(.verifiedEmail)
        verifiedAt = c.ppString(.verifiedAt)
        required = c.ppBool(.required)
        note = c.ppString(.note)
    }
}

struct StudentVerificationStart: Decodable {
    var email: String
    var domain: String
    var expiresInSeconds: Int
    var delivery: String
    var note: String
    var debugCode: String

    enum CodingKeys: String, CodingKey {
        case email, domain, delivery, note, expiresInSeconds = "expires_in_seconds", debugCode = "debug_code"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        email = c.ppString(.email)
        domain = c.ppString(.domain)
        expiresInSeconds = c.ppInt(.expiresInSeconds)
        delivery = c.ppString(.delivery)
        note = c.ppString(.note)
        debugCode = c.ppString(.debugCode)
    }
}
