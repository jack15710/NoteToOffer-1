// StudentPathView.swift — 学期路径（按 year 分组：action / evidence / deadline）。
//
// 纪律：每学期 ≤3 个 action 由服务端保证；source == "school_activity" 用强调色（学校本地节点）。
// 「加入我的计划」→ POST /api/student/paths/plan；「记一条」→ 复用 brag 输入 sheet。
import SwiftUI

struct StudentPathView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var student = StudentAPI.shared

    @State private var path: StudentPathBox?
    @State private var plans: [StudentPlanItem] = []
    @State private var loading = true
    @State private var errorText: String?
    @State private var toast: String?
    @State private var addingID: String?
    @State private var addedIDs: Set<String> = []
    @State private var bragMilestone: StudentMilestone?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header
                if let errorText {
                    StudentInlineError(text: errorText)
                }
                if loading && path == nil {
                    HStack(spacing: 10) {
                        ProgressView().tint(PP.accentText)
                        Text("正在按你的毕业年份排学期路径…").font(PP.font(13)).foregroundColor(PP.textMid)
                    }
                    .frame(maxWidth: .infinity).padding(.vertical, 30)
                } else if let path {
                    if path.milestones.isEmpty {
                        StudentCard {
                            StudentEmptyState(icon: "map",
                                              title: "这条路径还没有节点",
                                              message: "换个方向看看，或先记一条证据——路径会随你的记录更新。")
                        }
                    } else {
                        ForEach(yearGroups) { group in
                            yearSection(group)
                        }
                    }
                    extras(path)
                    if !plans.isEmpty {
                        planSection
                    }
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle("学期路径")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .sheet(item: $bragMilestone) { m in
            StudentBragComposerSheet(
                prefillText: m.action,
                prefillTags: m.isSchoolActivity ? ["社团"] : [],
                onSaved: { _ in
                    bragMilestone = nil
                    toast = "已记一条"
                })
        }
        .studentToast($toast)
    }

    // MARK: 分组

    private struct YearGroup: Identifiable {
        let year: Int
        let items: [StudentMilestone]
        var id: Int { year }
    }

    private var yearGroups: [YearGroup] {
        guard let path else { return [] }
        let grouped = Dictionary(grouping: path.milestones, by: { $0.year })
        return grouped.keys.sorted().map { y in
            YearGroup(year: y, items: (grouped[y] ?? []).sorted { $0.semester < $1.semester })
        }
    }

    private func yearLabel(_ year: Int) -> String {
        year > 0 ? "第 \(year) 年" : "未标注年级"
    }

    // MARK: 顶部

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(path?.title.isEmpty == false ? (path?.title ?? "") : "学期路径")
                .font(PP.font(19, .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 6) {
                if let p = path, !p.direction.isEmpty {
                    PPBadge(text: p.direction, tint: PP.accentText)
                }
                if let p = path, p.sampleSize > 0 {
                    PPBadge(text: "样本 \(p.sampleSize)", tint: PP.textMid)
                }
                if let p = path, !p.confidence.isEmpty {
                    PPBadge(text: "置信度 \(p.confidence)", tint: PP.textMid)
                }
            }
            if let p = path, !p.note.isEmpty {
                Text(p.note)
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let p = app.studentProfile, p.targetDirection.isEmpty {
                HStack(spacing: 8) {
                    Text("还没选主方向——这是专业预设的探索路径。")
                        .font(PP.font(11)).foregroundColor(PP.yellow)
                    Spacer()
                }
            }
        }
    }

    // MARK: 年度分区

    private func yearSection(_ group: YearGroup) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(yearLabel(group.year))
                    .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Text("\(group.items.count) 个节点")
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                Spacer()
            }
            ForEach(group.items) { m in
                milestoneCard(m)
            }
        }
    }

    private func milestoneCard(_ m: StudentMilestone) -> some View {
        let tint = m.isSchoolActivity ? PP.violet : PP.accent
        let added = addedIDs.contains(m.id)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                if !m.semester.isEmpty {
                    Text(m.semester)
                        .font(PP.font(10, .semibold)).foregroundColor(tint)
                }
                if m.isSchoolActivity {
                    PPBadge(text: "学校活动", tint: PP.violet)
                }
                Spacer()
                PPBadge(text: m.statusText,
                        tint: m.status == "past" ? PP.textLow : (m.status == "current" ? PP.green : PP.yellow))
            }

            Text(m.action)
                .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)

            if !m.evidence.isEmpty {
                HStack(alignment: .top, spacing: 6) {
                    Image(systemName: "checklist")
                        .font(.system(size: 10)).foregroundColor(tint).padding(.top, 2)
                    Text("证据：\(m.evidence)")
                        .font(PP.font(11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if !m.deadline.isEmpty {
                HStack(spacing: 5) {
                    Image(systemName: "clock").font(.system(size: 10)).foregroundColor(PP.textLow)
                    Text("deadline：\(m.deadline)（学期窗口）")
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                }
            }

            HStack(spacing: 8) {
                if added {
                    PPBadge(text: "已加入计划", tint: PP.green)
                } else {
                    Button {
                        Task { await addPlan(m) }
                    } label: {
                        StudentSecondaryButton(title: addingID == m.id ? "加入中…" : "加入我的计划",
                                               icon: "calendar.badge.plus", tint: tint,
                                               busy: addingID == m.id)
                    }
                    .buttonStyle(.plain)
                    .disabled(addingID != nil)
                }
                Button { bragMilestone = m } label: {
                    StudentSecondaryButton(title: "记一条", icon: "pencil.line", tint: PP.textMid)
                }
                .buttonStyle(.plain)
                Spacer()
            }
        }
        .padding(13)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background((m.isSchoolActivity ? PP.violet.opacity(0.07) : PP.bgCard)
            .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous)
            .stroke(m.isSchoolActivity ? PP.violet.opacity(0.4) : PP.bgCardHi, lineWidth: 1))
    }

    // MARK: 课程/活动参考

    @ViewBuilder
    private func extras(_ path: StudentPathBox) -> some View {
        if !path.courses.isEmpty || !path.activities.isEmpty {
            StudentCard(title: "这条路上的常见选择", kicker: "REFERENCE") {
                if !path.courses.isEmpty {
                    VStack(alignment: .leading, spacing: 5) {
                        Text("相关课程").font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                        Text(path.courses.prefix(6).joined(separator: " · "))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                if !path.activities.isEmpty {
                    VStack(alignment: .leading, spacing: 5) {
                        Text("相关活动").font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                        Text(path.activities.prefix(6).joined(separator: " · "))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                StudentInlineNote(text: "来自专业预设 / 学校聚合；不是硬性要求，挑 1–2 个就够。")
            }
        }
    }

    // MARK: 已加入的计划

    private var planSection: some View {
        StudentCard(title: "我的计划", kicker: "MY PLAN") {
            VStack(alignment: .leading, spacing: 9) {
                ForEach(plans) { item in
                    VStack(alignment: .leading, spacing: 3) {
                        Text(item.title)
                            .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                            .fixedSize(horizontal: false, vertical: true)
                        HStack(spacing: 8) {
                            if !item.direction.isEmpty {
                                Text(item.direction).font(PP.font(10)).foregroundColor(PP.textLow)
                            }
                            if !item.deadline.isEmpty {
                                Text("· \(item.deadline)").font(PP.font(10)).foregroundColor(PP.textLow)
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(10)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                }
            }
        }
    }

    // MARK: 数据

    private func load() async {
        loading = true
        defer { loading = false }
        let direction = app.studentProfile?.targetDirection ?? ""
        let r = await student.path(direction: direction)
        if case .ok(let box) = r {
            path = box
            errorText = nil
        } else if case .fail(let e) = r {
            errorText = e.code == "PROFILE_MISSING" ? "先完成学生资料，才能生成学期路径。" : e.message
        }
        let pr = await student.plans()
        if case .ok(let box) = pr { plans = box.items }
    }

    private func addPlan(_ m: StudentMilestone) async {
        guard addingID == nil else { return }
        addingID = m.id
        defer { addingID = nil }
        let r = await student.addPlan(direction: path?.direction ?? "",
                                      title: m.action,
                                      evidence: m.evidence,
                                      deadline: m.deadline,
                                      sourceKind: m.isSchoolActivity ? "school_activity" : "path",
                                      sourceRef: m.id)
        switch r {
        case .ok:
            addedIDs.insert(m.id)
            toast = "已加入我的计划"
            let pr = await student.plans()
            if case .ok(let box) = pr { plans = box.items }
        case .fail(let e):
            errorText = e.message
        }
    }
}
