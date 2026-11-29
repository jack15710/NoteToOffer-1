// StudentResumeView.swift — 学生简历（教育在前）：教育 / GPA 展示开关 / 课程建议 / Activities / 导出。
//
// 纪律：
//   - GPA 展示开关只影响展示，不删数据；<3.5 只给建议、不自动隐藏。
//   - 课程建议只「建议」，必须用户点「应用」才 PUT .../courses {confirm:true}。
//   - Activities 可增删排序；无实习经历合法（空态文案说明）。
//   - 导出 POST .../resume/export；429 额度不足 → 行内升级提示，不崩。
import SwiftUI

struct StudentResumeView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) private var showPaywall
    @StateObject private var student = StudentAPI.shared

    var embedded: Bool

    // 教育
    @State private var school = ""
    @State private var degree = "BS"
    @State private var major = ""
    @State private var gradDate = ""
    @State private var location = ""
    @State private var gpa = ""
    @State private var majorGPA = ""
    @State private var courses: [String] = []
    @State private var courseInput = ""
    @State private var honors: [String] = []
    @State private var honorInput = ""

    // Activities
    @State private var drafts: [ActivityDraft] = []

    // GPA 展示开关（本地持久；隐藏后数据仍在服务端/表单里）
    @AppStorage("pp.student_gpa_displayed") private var showGPA = true

    // 课程建议
    @State private var suggestion: StudentCourseSuggestion?
    @State private var suggestionPicked: Set<String> = []
    @State private var suggestionBusy = false

    // 页面状态
    @State private var loading = true
    @State private var savingEducation = false
    @State private var savingActivities = false
    @State private var exporting = false
    @State private var exportText: String?
    @State private var exportPDFURL: URL?
    @State private var exportDOCXURL: URL?
    @State private var exportQuotaText: String?
    @State private var note: String?
    @State private var errorText: String?
    @State private var quotaMessage: String?
    @State private var toast: String?
    @State private var needOnboarding = false

    struct ActivityDraft: Identifiable {
        let id = UUID()
        var organization = ""
        var role = ""
        var dates = ""
        var impact = ""
    }

    private let degreeOptions = ["BS", "BA", "MS", "MA", "BBA", "MEng"]

    init(embedded: Bool = false) {
        self.embedded = embedded
    }

    var body: some View {
        if embedded {
            content
        } else {
            NavigationStack { content }
        }
    }

    private var content: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header
                if let errorText { StudentInlineError(text: errorText) }
                if let quotaMessage {
                    StudentQuotaHint(message: quotaMessage) {
                        showPaywall.wrappedValue = PaywallContext(reason: .generic)
                    }
                }
                if let note { StudentInlineNote(text: note, icon: "doc.text") }

                if loading && drafts.isEmpty && major.isEmpty {
                    HStack(spacing: 10) {
                        ProgressView().tint(PP.accentText)
                        Text("正在加载学生简历…").font(PP.font(13)).foregroundColor(PP.textMid)
                    }
                    .frame(maxWidth: .infinity).padding(.vertical, 30)
                } else if needOnboarding {
                    onboardingPrompt
                } else {
                    educationCard
                    gpaCard
                    coursesCard
                    activitiesCard
                    exportCard
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle("学生简历")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        // v6.1 fix：onboarding 完成后档案变化 → 重新拉简历（Tab 可能在首启时就已创建并加载过空数据）
        .onChange(of: app.studentProfile?.accountID) { _, _ in
            Task { await load() }
        }
        .studentToast($toast)
        .ppDismissKeyboardOnTap()
        .ppKeyboardDismissBar()
    }

    // MARK: 顶部

    private var header: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text("教育在前，课程与活动自动成稿。")
                .font(PP.font(19, .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            Text("没有实习经历也合法——学生简历先看教育、课程和 Activities；证据够一条就能成稿。")
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 6) {
                if let p = app.studentProfile {
                    PPBadge(text: p.major, tint: PP.accentText)
                    PPBadge(text: p.graduationDisplay, tint: PP.textMid)
                }
                if let r = resume, !r.source.isEmpty {
                    PPBadge(text: r.source == "student_manual" ? "学生简历" : r.source, tint: PP.textMid)
                }
            }
        }
    }

    // MARK: 教育

    private var educationCard: some View {
        StudentCard(title: "教育", kicker: "EDUCATION · 前置") {
            VStack(alignment: .leading, spacing: 10) {
                field("学校", $school, "Cascadia State University (Demo)")
                field("专业", $major, "Information Systems")
                field("毕业时间", $gradDate, "Spring 2027")

                VStack(alignment: .leading, spacing: 5) {
                    Text("学位").font(PP.font(10)).foregroundColor(PP.textLow)
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(degreeOptions, id: \.self) { d in
                                Button { degree = d } label: {
                                    StudentChip(title: d, selected: degree == d)
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }
                }
                field("地点（可选）", $location, "Seattle, WA")

                VStack(alignment: .leading, spacing: 6) {
                    Text("荣誉（可选）").font(PP.font(10)).foregroundColor(PP.textLow)
                    if !honors.isEmpty {
                        FlowChips(items: honors, removable: true, onTap: { _ in }, onRemove: { h in
                            honors.removeAll { $0 == h }
                        })
                    }
                    HStack(spacing: 8) {
                        TextField("Dean's List", text: $honorInput)
                            .font(PP.font(13)).padding(10)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                        Button { addHonor() } label: {
                            StudentSecondaryButton(title: "添加", icon: "plus")
                        }
                        .buttonStyle(.plain)
                        .disabled(honorInput.trimmingCharacters(in: .whitespaces).isEmpty)
                    }
                }

                Button {
                    Task { await saveEducation() }
                } label: {
                    HStack(spacing: 8) {
                        if savingEducation { ProgressView().tint(PP.accentText) }
                        Text(savingEducation ? "保存中…" : "保存教育信息")
                            .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                    }
                    .frame(maxWidth: .infinity).frame(height: 44)
                    .background(PP.accent.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .stroke(PP.accent.opacity(0.35), lineWidth: 1))
                }
                .disabled(savingEducation)
            }
        }
    }

    // MARK: GPA（展示开关 + 建议）

    private var gpaCard: some View {
        StudentCard(title: "GPA", kicker: "GRADES") {
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 10) {
                    gpaField("Cumulative GPA", $gpa)
                    gpaField("Major GPA", $majorGPA)
                }

                Toggle(isOn: $showGPA) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("在简历里展示 GPA").font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                        Text(showGPA ? "当前展示；数据始终保留" : "已隐藏展示；数据仍保留，随时可开")
                            .font(PP.font(10)).foregroundColor(PP.textLow)
                    }
                }
                .tint(PP.accentText)

                if let advice = gpaAdviceText {
                    Text(advice)
                        .font(PP.font(11)).foregroundColor(PP.yellow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !showGPA {
                    StudentInlineNote(text: "已隐藏 GPA 展示（数据仍在）。想恢复时打开上面的开关即可。", icon: "eye.slash")
                }
            }
        }
    }

    private func gpaField(_ label: String, _ binding: Binding<String>) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(PP.font(10)).foregroundColor(PP.textLow)
            TextField("3.4", text: binding)
                .keyboardType(.decimalPad)
                .font(PP.font(14)).padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
        }
    }

    /// GPA < 3.5 只给建议，不自动隐藏
    private var gpaAdviceText: String? {
        if let advice = resume?.gpaAdvice, !advice.isEmpty { return advice }
        if let v = Double(gpa.replacingOccurrences(of: ",", with: ".")), v > 0, v < 3.5 {
            return "GPA <3.5：建议把 Major GPA 放在前面，或突出课程项目；不会自动隐藏你的 GPA。"
        }
        return nil
    }

    // MARK: 课程（≤8）+ 建议

    private var coursesCard: some View {
        StudentCard(title: "相关课程（≤8）", kicker: "COURSEWORK") {
            VStack(alignment: .leading, spacing: 10) {
                if courses.isEmpty {
                    Text("还没有课程——建议 4–8 门，挑与目标方向相关的。")
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                } else {
                    FlowChips(items: courses, removable: true, onTap: { _ in }, onRemove: { c in
                        courses.removeAll { $0 == c }
                    })
                }

                HStack(spacing: 8) {
                    TextField("添加一门课程", text: $courseInput)
                        .font(PP.font(13)).padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                    Button { addCourse() } label: {
                        StudentSecondaryButton(title: "添加", icon: "plus")
                    }
                    .buttonStyle(.plain)
                    .disabled(courseInput.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                if courses.count >= 8 {
                    Text("已达上限 8 门（服务端硬约束）").font(PP.font(10)).foregroundColor(PP.yellow)
                }

                Divider().overlay(PP.bgCardHi)

                if let s = suggestion {
                    suggestionPreview(s)
                } else {
                    Button {
                        Task { await loadSuggestion() }
                    } label: {
                        StudentSecondaryButton(title: suggestionBusy ? "正在生成建议…" : "看看课程建议",
                                               icon: "sparkles", tint: PP.accentText, busy: suggestionBusy)
                    }
                    .buttonStyle(.plain)
                    .disabled(suggestionBusy)
                    StudentInlineNote(text: "只建议，不覆盖；应用前需要你确认。")
                }
            }
        }
    }

    private func suggestionPreview(_ s: StudentCourseSuggestion) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                PPBadge(text: "课程建议", tint: PP.accentText)
                Text("建议 \(s.range) 门 · 勾选后应用").font(PP.font(10)).foregroundColor(PP.textLow)
                Spacer()
            }
            if !s.reason.isEmpty {
                Text(s.reason)
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !s.keep.isEmpty {
                Text("建议保留 / 加入")
                    .font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                FlowChips(items: s.keep, selectable: true, selected: suggestionPicked, onTap: { c in
                    if suggestionPicked.contains(c) { suggestionPicked.remove(c) } else { suggestionPicked.insert(c) }
                })
            }
            if !s.drop.isEmpty {
                Text("建议替换")
                    .font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                FlowChips(items: s.drop, onTap: { _ in })
            }
            HStack(spacing: 8) {
                Button {
                    Task { await applySuggestion() }
                } label: {
                    StudentSecondaryButton(title: "应用（会覆盖当前课程）", icon: "checkmark",
                                           tint: PP.green, busy: suggestionBusy)
                }
                .buttonStyle(.plain)
                .disabled(suggestionBusy || suggestionPicked.isEmpty)
                Button {
                    suggestion = nil
                    suggestionPicked = []
                } label: {
                    StudentSecondaryButton(title: "不用了", tint: PP.textMid)
                }
                .buttonStyle(.plain)
                Spacer()
            }
        }
        .padding(10)
        .background(PP.accent.opacity(0.06).clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
    }

    // MARK: Activities & Leadership

    private var activitiesCard: some View {
        StudentCard(title: "Activities & Leadership", kicker: "ACTIVITIES") {
            VStack(alignment: .leading, spacing: 10) {
                if drafts.isEmpty {
                    StudentEmptyState(icon: "person.2.fill",
                                      title: "没有实习也合法",
                                      message: "社团、课程项目、比赛、志愿都可以放这里；先加一条，教育在前照样成稿。")
                }
                ForEach($drafts) { $draft in
                    activityRow($draft)
                }
                Button {
                    if drafts.count < 12 {
                        drafts.append(ActivityDraft())
                    } else {
                        toast = "Activities 最多 12 条"
                    }
                } label: {
                    StudentSecondaryButton(title: "加一条 Activity", icon: "plus", tint: PP.accentText)
                }
                .buttonStyle(.plain)

                Button {
                    Task { await saveActivities() }
                } label: {
                    HStack(spacing: 8) {
                        if savingActivities { ProgressView().tint(PP.accentText) }
                        Text(savingActivities ? "保存中…" : "保存 Activities")
                            .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                    }
                    .frame(maxWidth: .infinity).frame(height: 44)
                    .background(PP.accent.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .stroke(PP.accent.opacity(0.35), lineWidth: 1))
                }
                .disabled(savingActivities)
            }
        }
    }

    private func activityRow(_ draft: Binding<ActivityDraft>) -> some View {
        let id = draft.wrappedValue.id
        let idx = drafts.firstIndex { $0.id == id } ?? 0
        return VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                Text("第 \(idx + 1) 条").font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                Spacer()
                Button {
                    moveActivity(id, up: true)
                } label: {
                    Image(systemName: "arrow.up").font(.system(size: 11, weight: .bold))
                        .foregroundColor(idx == 0 ? PP.textLow.opacity(0.4) : PP.textMid)
                        .padding(6)
                }
                .buttonStyle(.plain)
                .disabled(idx == 0)
                Button {
                    moveActivity(id, up: false)
                } label: {
                    Image(systemName: "arrow.down").font(.system(size: 11, weight: .bold))
                        .foregroundColor(idx >= drafts.count - 1 ? PP.textLow.opacity(0.4) : PP.textMid)
                        .padding(6)
                }
                .buttonStyle(.plain)
                .disabled(idx >= drafts.count - 1)
                Button {
                    drafts.removeAll { $0.id == id }
                } label: {
                    Image(systemName: "trash").font(.system(size: 11))
                        .foregroundColor(PP.red).padding(6)
                }
                .buttonStyle(.plain)
            }
            miniField("组织", draft.organization, "Data Club")
            miniField("角色", draft.role, "Analyst")
            miniField("时间", draft.dates, "2025-2026")
            miniField("Impact", draft.impact, "做了什么、带来什么结果（可写数字）")
        }
        .padding(10)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
    }

    private func moveActivity(_ id: UUID, up: Bool) {
        guard let idx = drafts.firstIndex(where: { $0.id == id }) else { return }
        let target = up ? idx - 1 : idx + 1
        guard target >= 0, target < drafts.count else { return }
        withAnimation { drafts.swapAt(idx, target) }
    }

    // MARK: 导出

    private var exportCard: some View {
        StudentCard(title: "导出", kicker: "EXPORT") {
            VStack(alignment: .leading, spacing: 9) {
                Text("服务端校验导出额度；PDF/DOCX 由客户端本地渲染。Free 版每月 1 次导出。")
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 10) {
                    Button {
                        Task { await exportResume() }
                    } label: {
                        StudentSecondaryButton(title: exporting ? "导出中…" : "导出学生简历",
                                               icon: "square.and.arrow.up", busy: exporting)
                    }
                    .buttonStyle(.plain)
                    .disabled(exporting)
                    if let pdf = exportPDFURL {
                        ShareLink(item: pdf) {
                            StudentSecondaryButton(title: "PDF", icon: "doc.richtext", tint: PP.green)
                        }
                    }
                    if let dx = exportDOCXURL {
                        ShareLink(item: dx) {
                            StudentSecondaryButton(title: "DOCX", icon: "doc.badge.arrow.up", tint: PP.accentText)
                        }
                    }
                    if let text = exportText, !text.isEmpty {
                        ShareLink(item: text) {
                            StudentSecondaryButton(title: "文本版", icon: "doc.text", tint: PP.textMid)
                        }
                    }
                    Spacer()
                }
                if let quota = exportQuotaText {
                    StudentInlineNote(text: quota)
                }
            }
        }
    }

    // MARK: 空态

    /// r126：不再收集学生档案——没有历史档案时直接引导去「粘贴简历 → 评审」。
    private var onboardingPrompt: some View {
        StudentCard {
            StudentEmptyState(icon: "doc.text.magnifyingglass",
                              title: L10n("Paste your resume to start the review"),
                              message: L10n("Student mode no longer asks for a student profile. Paste or import your resume, then run the review."))
            NavigationLink {
                ReviewFlowV71View(service: .student)
            } label: {
                PPPrimaryButton(title: L10n("Paste resume & start review"), height: 46)
            }
            .buttonStyle(.plain)
        }
    }

    // MARK: 表单小件

    private func field(_ label: String, _ binding: Binding<String>, _ placeholder: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(PP.font(10)).foregroundColor(PP.textLow)
            TextField(placeholder, text: binding)
                .font(PP.font(14)).padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                .autocorrectionDisabled()
        }
    }

    private func miniField(_ label: String, _ binding: Binding<String>, _ placeholder: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label).font(PP.font(9)).foregroundColor(PP.textLow)
            TextField(placeholder, text: binding)
                .font(PP.font(12)).padding(8)
                .background(PP.bg.clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous)))
        }
    }

    // MARK: 数据

    private func load() async {
        loading = true
        defer { loading = false }
        let r = await student.resume()
        switch r {
        case .ok(let box):
            needOnboarding = false
            errorText = nil
            apply(resume: box.resume)
            if suggestion == nil, let cs = box.courseSuggestion {
                suggestion = cs
                suggestionPicked = Set(cs.keep)
            }
        case .fail(let e):
            if e.code == "PROFILE_MISSING" {
                needOnboarding = true
                errorText = nil
            } else {
                errorText = e.message
            }
        }
    }

    private func apply(resume: StudentResume?) {
        guard let resume else { return }
        let ed = resume.education
        school = ed.school
        degree = ed.degree.isEmpty ? degree : ed.degree
        major = ed.major
        gradDate = ed.gradDate
        location = ed.location
        gpa = ed.gpa
        majorGPA = ed.majorGPA
        courses = ed.relevantCoursework
        honors = ed.honors
        drafts = resume.activities.map {
            var d = ActivityDraft()
            d.organization = $0.organization
            d.role = $0.role
            d.dates = $0.dates
            d.impact = $0.impact
            return d
        }
        if gradDate.isEmpty, let p = app.studentProfile, p.gradYear > 0 {
            gradDate = "\(p.gradTerm) \(p.gradYear)".trimmingCharacters(in: .whitespaces)
        }
        if major.isEmpty, let p = app.studentProfile, !p.major.isEmpty {
            major = p.major
        }
        self.resume = resume
    }

    @State private var resume: StudentResume?

    private func addCourse() {
        let c = courseInput.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !c.isEmpty else { return }
        guard courses.count < 8 else { toast = "最多 8 门课程"; return }
        guard !courses.contains(where: { $0.caseInsensitiveCompare(c) == .orderedSame }) else {
            courseInput = ""
            return
        }
        courses.append(c)
        courseInput = ""
    }

    private func addHonor() {
        let h = honorInput.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !h.isEmpty else { return }
        guard !honors.contains(where: { $0.caseInsensitiveCompare(h) == .orderedSame }) else {
            honorInput = ""
            return
        }
        honors.append(h)
        honorInput = ""
    }

    private func saveEducation() async {
        if courses.count > 8 {
            errorText = "相关课程最多 8 门（当前 \(courses.count) 门）"
            return
        }
        savingEducation = true
        errorText = nil
        quotaMessage = nil
        defer { savingEducation = false }
        var ed = StudentEducation()
        ed.school = school.trimmingCharacters(in: .whitespaces)
        ed.degree = degree
        ed.major = major.trimmingCharacters(in: .whitespaces)
        ed.gradDate = gradDate.trimmingCharacters(in: .whitespaces)
        ed.location = location.trimmingCharacters(in: .whitespaces)
        ed.gpa = gpa.trimmingCharacters(in: .whitespaces)
        ed.majorGPA = majorGPA.trimmingCharacters(in: .whitespaces)
        ed.relevantCoursework = courses
        ed.honors = honors
        let r = await student.saveEducation(ed)
        switch r {
        case .ok(let res):
            resume = res
            toast = "教育信息已保存"
        case .fail(let e):
            errorText = e.isQuota ? "额度不足：\(e.message)" : e.message
        }
    }

    private func saveActivities() async {
        savingActivities = true
        errorText = nil
        quotaMessage = nil
        defer { savingActivities = false }
        let acts = drafts
            .filter { !($0.organization.trimmingCharacters(in: .whitespaces).isEmpty
                        && $0.impact.trimmingCharacters(in: .whitespaces).isEmpty
                        && $0.role.trimmingCharacters(in: .whitespaces).isEmpty) }
            .map { StudentResumeActivity(organization: $0.organization, role: $0.role,
                                         dates: $0.dates, impact: $0.impact) }
        let r = await student.saveActivities(acts)
        switch r {
        case .ok(let res):
            resume = res
            toast = "Activities 已保存"
        case .fail(let e):
            errorText = e.isQuota ? "额度不足：\(e.message)" : e.message
        }
    }

    private func loadSuggestion() async {
        suggestionBusy = true
        errorText = nil
        quotaMessage = nil
        defer { suggestionBusy = false }
        let r = await student.courseSuggestion()
        switch r {
        case .ok(let box):
            suggestion = box.suggestion
            suggestionPicked = Set(box.suggestion?.keep ?? [])
            if !box.note.isEmpty { note = box.note }
        case .fail(let e):
            if e.isQuota {
                quotaMessage = "课程建议额度不足（\(e.message)）。可以先自己填 4–8 门相关课程，或升级后继续。"
            } else {
                errorText = e.message
            }
        }
    }

    private func applySuggestion() async {
        guard !suggestionPicked.isEmpty else { return }
        suggestionBusy = true
        errorText = nil
        defer { suggestionBusy = false }
        let ordered = (suggestion?.keep ?? []).filter { suggestionPicked.contains($0) }
        let r = await student.applyCourses(ordered)
        switch r {
        case .ok(let res):
            courses = res.education.relevantCoursework
            resume = res
            suggestion = nil
            suggestionPicked = []
            toast = "已应用课程建议（\(courses.count) 门）"
        case .fail(let e):
            errorText = e.message
        }
    }

    private func exportResume() async {
        exporting = true
        errorText = nil
        quotaMessage = nil
        exportQuotaText = nil
        defer { exporting = false }
        let r = await student.exportResume(format: "pdf")
        switch r {
        case .ok(let box):
            if box.allowed {
                exportText = buildResumeText()
                let input = exportInput()
                if let pdf = StudentResumeExport.pdf(input) {
                    exportPDFURL = StudentResumeExport.tempFile(pdf, name: "学生简历-ATS.pdf")
                }
                if let dx = StudentResumeExport.docx(input) {
                    exportDOCXURL = StudentResumeExport.tempFile(dx, name: "学生简历-ATS.docx")
                }
                if let q = box.quota {
                    exportQuotaText = "本月导出额度：剩 \(q.remaining)/\(q.limit) 次"
                } else {
                    exportQuotaText = box.note
                }
                toast = exportPDFURL != nil ? "已生成 ATS 文本层简历（PDF/DOCX）" : "已生成可分享文本版；服务端已记账"
            } else {
                errorText = box.note.isEmpty ? "导出未获准" : box.note
            }
        case .fail(let e):
            if e.isQuota {
                quotaMessage = "导出额度不足（\(e.message)）。Free 版每月 1 次——升级后可以继续导出。"
            } else {
                errorText = e.message
            }
        }
    }

    /// 导出输入（把表单状态映射到模板引擎；GPA 按展示开关决定是否写入）。
    private func exportInput() -> StudentResumeExportInput {
        StudentResumeExportInput(
            name: app.account?.display_name ?? "",
            school: school, degree: degree, major: major, gradDate: gradDate, location: location,
            gpa: gpa, majorGPA: majorGPA, showGPA: showGPA,
            courses: courses, honors: honors,
            activities: drafts.map { StudentResumeActivity(organization: $0.organization, role: $0.role,
                                                           dates: $0.dates, impact: $0.impact) }
        )
    }

    private func buildResumeText() -> String {
        var lines: [String] = []
        let name = app.studentProfile?.major ?? major
        lines.append("\(name) · 学生简历（文本版）")
        lines.append("")
        lines.append("教育")
        lines.append("\(school) | \(degree) \(major) | \(gradDate)")
        if showGPA {
            var g = "GPA \(gpa)"
            if !majorGPA.isEmpty { g += " · Major GPA \(majorGPA)" }
            lines.append(g)
        }
        if !courses.isEmpty {
            lines.append("相关课程：\(courses.joined(separator: ", "))")
        }
        if !honors.isEmpty {
            lines.append("荣誉：\(honors.joined(separator: ", "))")
        }
        if !drafts.isEmpty {
            lines.append("")
            lines.append("Activities & Leadership")
            for d in drafts where !d.organization.isEmpty {
                lines.append("- \(d.organization) | \(d.role) | \(d.dates) | \(d.impact)")
            }
        }
        lines.append("")
        lines.append("（NoteToOffer 学生模式导出；GPA 展示开关：\(showGPA ? "开" : "关")）")
        return lines.joined(separator: "\n")
    }
}

// MARK: - 可换行 chips（课程/荣誉/建议共用）

struct FlowChips: View {
    let items: [String]
    var selectable = false
    var selected: Set<String> = []
    var removable = false
    var onTap: (String) -> Void
    var onRemove: ((String) -> Void)? = nil

    var body: some View {
        // 简易换行：每行 2 个（学生端课程/荣誉文案普遍短，够用且不会撑破布局）
        let cols = [GridItem(.flexible(), spacing: 6), GridItem(.flexible(), spacing: 6)]
        LazyVGrid(columns: cols, alignment: .leading, spacing: 6) {
            ForEach(items, id: \.self) { item in
                HStack(spacing: 4) {
                    Button { onTap(item) } label: {
                        StudentChip(title: item, selected: selectable && selected.contains(item))
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .buttonStyle(.plain)
                    if removable, let onRemove {
                        Button { onRemove(item) } label: {
                            Image(systemName: "xmark").font(.system(size: 9, weight: .bold))
                                .foregroundColor(PP.textLow).padding(4)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
    }
}
