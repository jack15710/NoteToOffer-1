// EducationEditorView.swift — v5.3 独立教育详情编辑页
// 入口：版本全文页工具栏「教育详情」；保存后模板导出读取同一份 details。
import SwiftUI

struct EducationEditorView: View {
    let versionID: String
    let fullText: String
    let direction: String?
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss

    struct Editable: Identifiable {
        let id = UUID()
        var school = ""
        var degree = ""
        var dates = ""
        var gpa = ""
        var courses = ""
        var honors = ""
    }
    @State private var items: [Editable] = []
    @State private var loading = true
    @State private var saving = false
    @State private var errorText: String?
    @State private var suggestion: ResumeContent.CourseSuggestion?
    @State private var suggestBusy = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Text(L10n("Education details")).font(PP.font(22, .bold)).foregroundColor(PP.textHi)
                    Text(L10n("GPA, relevant courses, and honors will enter the education section of the PDF/DOCX. Courses are separated by commas; student resumes recommend only keeping 6-8 courses related to the target direction."))
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                    Button { Task { await loadSuggestion() } } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "sparkles")
                            Text(suggestBusy ? L10n("Generating suggestions…") : L10n("AI recommends retaining 6 doors (adjustable)"))
                        }.font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    }.disabled(suggestBusy || loading)
                    if let s = suggestion {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(L10n("It is recommended to keep the {0} gate", s.keep?.count ?? 0)).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                            if let why = s.reason, !why.isEmpty { Text(why).font(PP.font(10)).foregroundColor(PP.textLow) }
                            Button(L10n("Application suggestions (can be modified again)")) {
                                if let keep = s.keep, !keep.isEmpty, !items.isEmpty { items[0].courses = keep.joined(separator: ", ") }
                            }.font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                        }.padding(10).background(PP.violet.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
                    }
                    if loading { ProgressView().tint(PP.accentText) }
                    ForEach($items) { $it in
                        VStack(alignment: .leading, spacing: 8) {
                            field(L10n("School"), text: $it.school)
                            field(L10n("Degree/Major"), text: $it.degree)
                            field(L10n("Time"), text: $it.dates)
                            field("GPA", text: $it.gpa)
                            field(L10n("Related courses (comma separated)"), text: $it.courses)
                            field(L10n("Honors/Awards (comma separated)"), text: $it.honors)
                        }
                        .padding(12).modifier(PP.cardBG())
                    }
                    if let e = errorText { Text(e).font(PP.font(11)).foregroundColor(PP.red) }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("Education details"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
                ToolbarItem(placement: .primaryAction) {
                    Button(saving ? L10n("Saving…") : L10n("Save")) { Task { await save() } }
                        .disabled(saving || items.isEmpty)
                }
            }
            .task { await load() }
        }
            }

    private func field(_ title: String, text: Binding<String>) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title).font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
            TextField(title, text: text)
                .font(PP.font(13)).foregroundColor(PP.textHi)
                .padding(10).background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
        }
    }

    private func load() async {
        struct Box: Codable { let education: [ResumeContent.Education]? }
        let r: APIResult<Box> = await app.api.request("GET", "/api/resume/version/\(versionID)/education")
        var ed: [ResumeContent.Education] = []
        if case .ok(let b) = r, let saved = b.education, !saved.isEmpty {
            ed = saved
        } else {
            var parsed = ResumeContent.parse(versionFullText: fullText)
            parsed = ResumeTextParser.enrichEducation(parsed)
            ed = parsed.education ?? []
        }
        items = ed.map { e in
            Editable(school: e.school ?? "", degree: e.degree ?? "", dates: e.dates ?? "",
                     gpa: e.details?.gpa ?? "",
                     courses: (e.details?.relevant_coursework ?? []).joined(separator: ", "),
                     honors: (e.details?.honors ?? []).joined(separator: ", "))
        }
        if items.isEmpty { items = [Editable()] }
        loading = false
    }

    private func loadSuggestion() async {
        suggestBusy = true; defer { suggestBusy = false }
        let r: APIResult<ResumeContent> = await app.api.request("POST", "/api/resume/structure",
            body: ["text": fullText, "direction": direction ?? ""])
        if case .ok(let c) = r { suggestion = c.course_suggestion }
    }

    private func save() async {
        saving = true; errorText = nil
        defer { saving = false }
        let ed: [ResumeContent.Education] = items.map { it in
            let cw = it.courses.split(whereSeparator: { ",，、;；".contains($0) }).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
            let hn = it.honors.split(whereSeparator: { ",，、;；".contains($0) }).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
            let details: ResumeContent.EducationDetail? = (it.gpa.isEmpty && cw.isEmpty && hn.isEmpty) ? nil
                : .init(gpa: it.gpa.isEmpty ? nil : it.gpa, relevant_coursework: cw.isEmpty ? nil : cw, honors: hn.isEmpty ? nil : hn)
            return .init(school: it.school.isEmpty ? nil : it.school, degree: it.degree.isEmpty ? nil : it.degree,
                         dates: it.dates.isEmpty ? nil : it.dates, detail: nil, details: details)
        }
        struct Box: Codable { let saved: Bool? }
        let r: APIResult<Box> = await app.api.request("PUT", "/api/resume/version/\(versionID)/education", body: ["education": ed])
        if case .fail(let e) = r { errorText = e.message; return }
        dismiss()
    }
}
