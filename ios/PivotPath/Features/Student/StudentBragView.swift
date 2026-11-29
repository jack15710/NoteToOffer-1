// StudentBragView.swift — 学生「随手记」：大输入框 + chips + 可折叠证据 + 最近记录 + 活动教练 sheet。
//
// 纪律：10 秒纯文本也能存（不强填证据）；活动教练消耗 AI 额度（429 → 行内升级提示，不崩）。
import SwiftUI

/// r47a：标签 canonical 是中文（发 API 用），展示按语言映射；中文界面原样。
enum StudentTagDisplay {
    static func display(_ t: String) -> String {
        guard !LocalizationManager.shared.isChinese else { return t }
        let map = ["课程项目": "Course project", "社团": "Club", "比赛": "Competition",
                   "实习": "Internship", "志愿": "Volunteer", "研究": "Research", "项目": "Project"]
        return map[t] ?? t
    }
}

// MARK: - 根视图（Tab 根 / Home 栈内推入共用）

struct StudentBragView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var student = StudentAPI.shared

    var embedded: Bool

    @State private var text = ""
    @State private var tags: Set<String> = []
    @State private var showEvidence = false
    @State private var evidence = StudentBragEvidence()
    @State private var saving = false
    @State private var errorText: String?
    @State private var toast: String?

    @State private var brags: [StudentBrag] = []
    @State private var loading = true
    @State private var showCoach = false

    private let tagOptions = ["课程项目", "社团", "比赛", "实习", "志愿", "研究"]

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

                StudentCard(title: L10n("New entry"), kicker: "10 SECONDS") {
                    StudentBragComposerFields(
                        text: $text,
                        selectedTags: $tags,
                        showEvidence: $showEvidence,
                        evidence: $evidence,
                        tagOptions: tagOptions,
                        saving: saving,
                        onSave: { Task { await save() } })
                    if let errorText {
                        Text(errorText)
                            .font(PP.font(12, .semibold))
                            .foregroundColor(PP.red)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }

                coachEntry
                recentSection
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Brag journal"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .sheet(isPresented: $showCoach) {
            StudentActivityCoachSheet(
                prefillDirection: app.studentProfile?.targetDirection ?? "",
                onDraft: { draft in
                    text = draft
                    showEvidence = false
                    toast = "草稿已填入，记得改成你的真实数字"
                })
        }
        .studentToast($toast)
        .ppDismissKeyboardOnTap()
        .ppKeyboardDismissBar()
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(L10n("What small win happened today?"))
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Course projects, clubs, competitions, internships — 10 seconds of text is enough; evidence can come later."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var coachEntry: some View {
        Button { showCoach = true } label: {
            HStack(spacing: 11) {
                Image(systemName: "sparkles")
                    .font(.system(size: 17)).foregroundColor(PP.violet)
                    .frame(width: 38, height: 38)
                    .background(PP.violet.opacity(0.14).clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                VStack(alignment: .leading, spacing: 2) {
                    Text(L10n("Activity coach")).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                    Text(L10n("Worth doing? Take a look before you decide")).font(PP.font(11)).foregroundColor(PP.textMid)
                }
                Spacer()
                Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
        }
        .buttonStyle(.plain)
    }

    private var recentSection: some View {
        StudentCard(title: L10n("Recent entries"), kicker: "RECENT") {
            if loading && brags.isEmpty {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Loading…")).font(PP.font(12)).foregroundColor(PP.textMid)
                }
            } else if brags.isEmpty {
                StudentEmptyState(icon: "pencil.line",
                                  title: L10n("No entries yet"),
                                  message: L10n("The first one doesn't need to be perfect — what happened and what you did is enough for a resume bullet later."))
            } else {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(brags.prefix(20)) { b in
                        // r46a：学生 brag 就是 work_events 行（id=we_…），直接复用同一教练组件/接口。
                        VStack(alignment: .leading, spacing: 0) {
                            bragRow(b)
                            BragCoachInlineSection(noteID: b.id, bragText: b.text)
                        }
                    }
                }
                StudentInlineNote(text: L10n("Only you can see the original text; the school console never gets it."))
            }
        }
    }

    private func bragRow(_ b: StudentBrag) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Text(StudentFmt.shortDate(b.occurredAt))
                    .font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                ForEach(b.tags.prefix(3), id: \.self) { t in
                    PPBadge(text: StudentTagDisplay.display(t), tint: PP.accentText)
                }
                Spacer()
                if b.hasEvidence {
                    PPBadge(text: "有证据", tint: PP.green)
                }
            }
            Text(b.text)
                .font(PP.font(13)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            if b.hasEvidence {
                let ev = b.evidence
                let parts = [ev.role, ev.scale, ev.action, ev.result, ev.number, ev.artifact].filter { !$0.isEmpty }
                if !parts.isEmpty {
                    Text(parts.joined(separator: " · "))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                        .lineLimit(3)
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
    }

    // MARK: 数据

    private func load() async {
        loading = true
        defer { loading = false }
        let r = await student.brags()
        if case .ok(let box) = r {
            brags = box.items
            errorText = nil
        } else if case .fail(let e) = r, brags.isEmpty {
            errorText = e.message
        }
    }

    private func save() async {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            errorText = L10n("Write something first (10 seconds is enough)")
            return
        }
        saving = true
        errorText = nil
        defer { saving = false }
        let r = await student.createBrag(
            text: trimmed,
            tags: Array(tags).sorted(),
            occurredAt: "",
            visibility: "private",
            evidence: evidence.isEmpty ? StudentBragEvidence() : evidence)
        switch r {
        case .ok:
            text = ""
            tags = []
            evidence = StudentBragEvidence()
            showEvidence = false
            toast = "已保存"
            await load()
        case .fail(let e):
            errorText = e.message
        }
    }
}

// MARK: - 输入组件（根视图与 sheet 共用）

struct StudentBragComposerFields: View {
    @Binding var text: String
    @Binding var selectedTags: Set<String>
    @Binding var showEvidence: Bool
    @Binding var evidence: StudentBragEvidence

    var tagOptions: [String] = ["课程项目", "社团", "比赛", "实习", "志愿", "研究"]
    var saving = false
    var onSave: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            ZStack(alignment: .topLeading) {
                TextEditor(text: $text).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                    .accessibilityLabel("记录内容")
                    .font(PP.font(14))
                    .frame(minHeight: 130)
                    .padding(6)
                    .scrollContentBackground(.hidden)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                if text.isEmpty {
                    Text(L10n("e.g. 48h data competition, team of 3, I did SQL cleaning and modeling, top 10.\nIt doesn't need to be complete — write it down first."))
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                        .padding(14)
                        .allowsHitTesting(false)
                }
            }

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(tagOptions, id: \.self) { t in
                        Button {
                            if selectedTags.contains(t) { selectedTags.remove(t) } else { selectedTags.insert(t) }
                        } label: {
                            StudentChip(title: StudentTagDisplay.display(t), selected: selectedTags.contains(t))
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            Button {
                withAnimation(.easeInOut(duration: 0.18)) { showEvidence.toggle() }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: showEvidence ? "chevron.down" : "chevron.right")
                        .font(.system(size: 10, weight: .bold)).foregroundColor(PP.textLow)
                    Text(L10n("Add evidence (optional)")).font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                    if !evidence.isEmpty {
                        PPBadge(text: "已填", tint: PP.green)
                    }
                    Spacer()
                }
            }
            .buttonStyle(.plain)

            if showEvidence {
                VStack(spacing: 8) {
                    evidenceField("我的角色", $evidence.role)
                    evidenceField("规模/人数", $evidence.scale)
                    evidenceField("我做的动作", $evidence.action)
                    evidenceField("结果", $evidence.result)
                    evidenceField("数字（必须真实）", $evidence.number)
                    evidenceField("产出物链接", $evidence.artifact)
                }
                .transition(.opacity)
            }

            Button(action: onSave) {
                HStack(spacing: 8) {
                    if saving { ProgressView().tint(PP.onAccent) }
                    Text(saving ? L10n("Saving…") : L10n("Save this entry"))
                        .font(PP.font(15, .semibold)).foregroundColor(PP.onAccent)
                }
                .frame(maxWidth: .infinity)
                .frame(height: 46)
                .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous)))
            }
            .disabled(saving)
        }
    }

    private func evidenceField(_ label: String, _ binding: Binding<String>) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(PP.font(10)).foregroundColor(PP.textLow)
            TextField(label, text: binding)
                .font(PP.font(13))
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
        }
    }
}

// MARK: - 记一条（sheet；路径页复用）

struct StudentBragComposerSheet: View {
    @Environment(\.dismiss) private var dismiss
    @StateObject private var student = StudentAPI.shared

    var onSaved: ((StudentBrag) -> Void)?

    @State private var text: String
    @State private var tags: Set<String>
    @State private var showEvidence = false
    @State private var evidence = StudentBragEvidence()
    @State private var saving = false
    @State private var errorText: String?

    private let tagOptions = ["课程项目", "社团", "比赛", "实习", "志愿", "研究"]

    init(prefillText: String = "", prefillTags: [String] = [], onSaved: ((StudentBrag) -> Void)? = nil) {
        _text = State(initialValue: prefillText)
        _tags = State(initialValue: Set(prefillTags))
        self.onSaved = onSaved
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Text(L10n("Write what happened and what you did; evidence can come later."))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                    StudentBragComposerFields(
                        text: $text, selectedTags: $tags, showEvidence: $showEvidence,
                        evidence: $evidence, tagOptions: tagOptions, saving: saving,
                        onSave: { Task { await save() } })
                    if let errorText {
                        Text(errorText).font(PP.font(12, .semibold)).foregroundColor(PP.red)
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("New entry"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L10n("Cancel")) { dismiss() }.foregroundColor(PP.textLow)
                }
            }
            .ppDismissKeyboardOnTap()
            .ppKeyboardDismissBar()
        }
            }

    private func save() async {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            errorText = L10n("Write something first (10 seconds is enough)")
            return
        }
        saving = true
        errorText = nil
        defer { saving = false }
        let r = await student.createBrag(text: trimmed, tags: Array(tags).sorted(), occurredAt: "",
                                         visibility: "private",
                                         evidence: evidence.isEmpty ? StudentBragEvidence() : evidence)
        switch r {
        case .ok(let brag):
            onSaved?(brag)
            dismiss()
        case .fail(let e):
            errorText = e.message
        }
    }
}

// MARK: - 活动教练 sheet

struct StudentActivityCoachSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) private var showPaywall
    @StateObject private var student = StudentAPI.shared

    var onDraft: ((String) -> Void)?

    @State private var activity = ""
    @State private var type = "competition"
    @State private var hoursText = ""
    @State private var direction: String
    @State private var advice: StudentAdvice?
    @State private var checked: Set<String> = []
    @State private var busy = false
    @State private var addingPlan = false
    @State private var errorText: String?
    @State private var quotaMessage: String?
    @State private var toast: String?

    private let typeOptions: [(String, String)] = [
        ("competition", "比赛"), ("club", "社团"), ("project", "项目"),
        ("internship", "实习"), ("volunteer", "志愿"), ("research", "研究"),
    ]

    init(prefillDirection: String = "", onDraft: ((String) -> Void)? = nil) {
        _direction = State(initialValue: prefillDirection)
        self.onDraft = onDraft
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if advice == nil {
                        inputForm
                    } else if let advice {
                        resultView(advice)
                    }
                    if let errorText { StudentInlineError(text: errorText) }
                    if let quotaMessage {
                        StudentQuotaHint(message: quotaMessage) {
                            showPaywall.wrappedValue = PaywallContext(reason: .generic)
                        }
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Activity coach"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L10n("Close")) { dismiss() }.foregroundColor(PP.textLow)
                }
            }
            .ppDismissKeyboardOnTap()
            .ppKeyboardDismissBar()
            .studentToast($toast)
        }
            }

    // MARK: 输入

    private var inputForm: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Activity name")).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                TextField("比如 校内 48h 数据分析比赛", text: $activity)
                    .font(PP.font(14)).padding(11)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
            }

            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Type")).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(typeOptions.indices, id: \.self) { i in
                            let option = typeOptions[i]
                            Button { type = option.0 } label: {
                                StudentChip(title: option.1, selected: type == option.0)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
            }

            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L10n("Estimated hours")).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                    TextField("24", text: $hoursText)
                        .keyboardType(.numberPad)
                        .font(PP.font(14)).padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
                }
                VStack(alignment: .leading, spacing: 6) {
                    Text(L10n("Target direction")).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                    TextField("Data Analytics", text: $direction)
                        .font(PP.font(14)).padding(11)
                        .autocorrectionDisabled()
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
                }
            }

            Button {
                Task { await ask() }
            } label: {
                HStack(spacing: 8) {
                    if busy { ProgressView().tint(PP.onAccent) }
                    Text(busy ? "教练正在看…" : "让教练看一眼")
                        .font(PP.font(15, .semibold)).foregroundColor(PP.onAccent)
                }
                .frame(maxWidth: .infinity).frame(height: 46)
                .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous)))
            }
            .disabled(busy)

            StudentInlineNote(text: "消耗 1 次 AI 教练额度（Free 每月 5 次）；只给建议，最终由你决定。")
        }
    }

    // MARK: 结果

    private func resultView(_ advice: StudentAdvice) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 8) {
                PPBadge(text: advice.verdictText, tint: verdictColor(advice.verdict))
                if advice.source == "rule" {
                    PPBadge(text: "规则建议", tint: PP.textMid)
                }
                Spacer()
            }
            Text(advice.reason)
                .font(PP.font(13)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)

            if !advice.evidenceToCapture.isEmpty {
                StudentCard(title: L10n("Evidence to capture before it ends"), kicker: "CHECKLIST") {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(advice.evidenceToCapture, id: \.self) { item in
                            Button {
                                if checked.contains(item) { checked.remove(item) } else { checked.insert(item) }
                            } label: {
                                HStack(alignment: .top, spacing: 8) {
                                    Image(systemName: checked.contains(item) ? "checkmark.square.fill" : "square")
                                        .font(.system(size: 15))
                                        .foregroundColor(checked.contains(item) ? PP.green : PP.textLow)
                                    Text(item)
                                        .font(PP.font(12)).foregroundColor(PP.textMid)
                                        .multilineTextAlignment(.leading)
                                        .fixedSize(horizontal: false, vertical: true)
                                    Spacer()
                                }
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
            }

            if !advice.bulletDraft.isEmpty {
                StudentCard(title: L10n("Bullet draft"), kicker: "DRAFT") {
                    VStack(alignment: .leading, spacing: 7) {
                        HStack(spacing: 6) {
                            PPBadge(text: "待核实", tint: PP.yellow)
                            Text(L10n("Replace numbers and results with your real data"))
                                .font(PP.font(10)).foregroundColor(PP.textLow)
                        }
                        Text(advice.bulletDraft)
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }

            if !advice.alternative.isEmpty {
                StudentInlineNote(text: "替代方案：\(advice.alternative)", icon: "arrow.triangle.branch")
            }
            if !advice.disclaimer.isEmpty {
                StudentInlineNote(text: advice.disclaimer)
            }

            HStack(spacing: 10) {
                Button {
                    Task { await addToPlan(advice) }
                } label: {
                    StudentSecondaryButton(title: addingPlan ? "加入中…" : "加入计划",
                                           icon: "calendar.badge.plus", busy: addingPlan)
                }
                .buttonStyle(.plain)
                .disabled(addingPlan)
                Button {
                    onDraft?(advice.bulletDraft)
                    dismiss()
                } label: {
                    StudentSecondaryButton(title: "记一条草稿", icon: "pencil.line", tint: PP.green)
                }
                .buttonStyle(.plain)
                Spacer()
            }
        }
    }

    private func verdictColor(_ v: String) -> Color {
        switch v {
        case "worth_it": return PP.green
        case "maybe": return PP.yellow
        case "skip": return PP.red
        default: return PP.textMid
        }
    }

    // MARK: 动作

    private func ask() async {
        let name = activity.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            errorText = "先写一下是什么活动"
            return
        }
        busy = true
        errorText = nil
        quotaMessage = nil
        defer { busy = false }
        let r = await student.activityAdvice(activity: name, type: type,
                                             hours: Int(hoursText) ?? 0,
                                             direction: direction.trimmingCharacters(in: .whitespaces))
        switch r {
        case .ok(let a):
            advice = a
            checked = []
        case .fail(let e):
            if e.isQuota {
                quotaMessage = "AI 教练额度用完了（\(e.message)）。次月重置，或查看订阅。"
            } else {
                errorText = e.message
            }
        }
    }

    private func addToPlan(_ advice: StudentAdvice) async {
        guard !addingPlan else { return }
        addingPlan = true
        defer { addingPlan = false }
        let picked = advice.evidenceToCapture.filter { checked.contains($0) }
        let evidence = picked.isEmpty ? advice.bulletDraft : picked.joined(separator: " · ")
        let r = await student.addPlan(direction: direction.trimmingCharacters(in: .whitespaces),
                                      title: activity.trimmingCharacters(in: .whitespaces),
                                      evidence: evidence, deadline: "",
                                      sourceKind: "activity_advice", sourceRef: "")
        switch r {
        case .ok:
            toast = "已加入我的计划"
        case .fail(let e):
            errorText = e.message
        }
    }
}
