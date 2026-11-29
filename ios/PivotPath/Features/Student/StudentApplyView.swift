// StudentApplyView.swift — 学生投递板（W1-03 apply_checklist）：选岗 → 定制简历 → 投递 → 跟进。
//
// 纪律：
//   - 只记录学生自己的投递；不自动投递、不登录招聘平台、不代发消息；
//   - 状态由学生自己改（saved→applied→interviewing→offer/rejected/withdrawn）；
//   - 跟进日期只是本地提醒文案，不触发营销。
import SwiftUI

struct StudentApplyView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var student = StudentAPI.shared
    @Environment(\.dismiss) private var dismiss

    @State private var box: StudentApplicationBox?
    @State private var checklist: StudentApplyChecklist?
    @State private var loading = true
    @State private var errorText: String?
    @State private var toast: String?
    @State private var showAdd = false
    @State private var busyID: String?

    // 新岗位表单
    @State private var newCompany = ""
    @State private var newRole = ""
    @State private var newURL = ""
    @State private var newSource = "job_board"
    @State private var newStatus = "saved"
    @State private var newNextAction = ""
    @State private var newNextAt = ""
    @State private var creating = false

    private let sources = ["job_board", "referral", "campus_fair", "company_site", "other"]
    private let statuses = ["saved", "applied", "interviewing", "offer", "rejected", "withdrawn"]

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                headerCard
                checklistCard
                if loading && box == nil {
                    ProgressView().tint(PP.accentText).frame(maxWidth: .infinity).padding(.vertical, 30)
                } else if let apps = box?.applications, !apps.isEmpty {
                    ForEach(apps) { a in
                        applicationRow(a)
                    }
                } else {
                    StudentCard {
                        StudentEmptyState(icon: "paperplane",
                                          title: "还没有投递记录",
                                          message: "先从「选 3 个岗位」开始：写上公司 + 角色，其他信息可以后补。")
                    }
                }
                if let errorText { StudentInlineError(text: errorText) }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle("投递板")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    resetForm()
                    showAdd = true
                } label: {
                    Image(systemName: "plus.circle.fill").foregroundColor(PP.accentText)
                }
                .accessibilityLabel("新增投递")
            }
        }
        .refreshable { await load() }
        .task { await load() }
        .sheet(isPresented: $showAdd) { addSheet }
        .studentToast($toast)
    }

    // MARK: - 顶部

    private var headerCard: some View {
        StudentCard(title: "投递季", kicker: "APPLY") {
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 10) {
                    stat("\(checklist?.total ?? 0)", "岗位")
                    stat("\(checklist?.applied ?? 0)", "已投递")
                    stat("\(checklist?.interviewing ?? 0)", "面试中")
                    stat("\(checklist?.offers ?? 0)", "Offer")
                }
                if let hint = checklist?.nextHint, !hint.isEmpty {
                    Text(hint).font(PP.font(12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                StudentInlineNote(text: checklist?.note ?? "只记录你自己的投递；不会自动投递、不会登录招聘平台。")
            }
        }
    }

    private func stat(_ v: String, _ l: String) -> some View {
        VStack(spacing: 2) {
            Text(v).font(PP.font(20, .bold)).foregroundColor(PP.accentText)
            Text(l).font(PP.font(10)).foregroundColor(PP.textLow)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 8)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
    }

    // MARK: - checklist

    private var checklistCard: some View {
        StudentCard(title: "checklist", kicker: "4 STEPS") {
            VStack(alignment: .leading, spacing: 9) {
                ForEach(checklist?.items ?? []) { item in
                    HStack(alignment: .top, spacing: 9) {
                        Image(systemName: item.done ? "checkmark.circle.fill" : "circle")
                            .font(.system(size: 14))
                            .foregroundColor(item.done ? PP.green : PP.textLow)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(item.title)
                                .font(PP.font(12.5, .semibold))
                                .foregroundColor(item.done ? PP.textMid : PP.textHi)
                            if !item.done {
                                Text(item.hint).font(PP.font(10.5)).foregroundColor(PP.textLow)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                        Spacer()
                    }
                }
                if let cl = checklist, !cl.items.isEmpty {
                    Text("\(cl.doneCount)/\(cl.items.count) 完成").font(PP.font(10)).foregroundColor(PP.textLow)
                }
            }
        }
    }

    // MARK: - 行

    private func applicationRow(_ a: StudentApplication) -> some View {
        StudentCard {
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .top, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(a.company).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                        if !a.role.isEmpty {
                            Text(a.role).font(PP.font(11.5)).foregroundColor(PP.textMid)
                        }
                    }
                    Spacer()
                    statusChip(a.status)
                }
                HStack(spacing: 8) {
                    if !a.appliedAt.isEmpty {
                        meta("投于 \(String(a.appliedAt.prefix(10)))")
                    }
                    if !a.nextActionAt.isEmpty {
                        meta("跟进 \(String(a.nextActionAt.prefix(10)))")
                    }
                    if !a.source.isEmpty { meta(sourceLabel(a.source)) }
                    Spacer()
                }
                if !a.nextAction.isEmpty {
                    Text("下一步：\(a.nextAction)").font(PP.font(11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 8) {
                    Menu {
                        ForEach(statuses, id: \.self) { st in
                            Button(statusLabel(st)) { Task { await changeStatus(a, st) } }
                        }
                    } label: {
                        StudentSecondaryButton(title: busyID == a.id ? "更新中…" : "改状态", icon: "arrow.triangle.2.circlepath")
                    }
                    .accessibilityLabel("改状态")
                    .disabled(busyID == a.id)

                    if !a.url.isEmpty, let u = URL(string: a.url) {
                        Link(destination: u) {
                            StudentSecondaryButton(title: "打开岗位", icon: "link", tint: PP.green)
                        }
                    }
                    Spacer()
                    Button(role: .destructive) {
                        Task { await remove(a) }
                    } label: {
                        Image(systemName: "trash").font(.system(size: 13)).foregroundColor(PP.red)
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private func statusChip(_ status: String) -> some View {
        Text(statusLabel(status))
            .font(PP.font(10.5, .semibold))
            .foregroundColor(color(status))
            .padding(.horizontal, 9).padding(.vertical, 3)
            .background(color(status).opacity(0.14).clipShape(Capsule()))
    }

    private func color(_ status: String) -> Color {
        switch status {
        case "offer": return PP.green
        case "rejected", "withdrawn": return PP.textLow
        case "interviewing": return PP.violet
        case "applied": return PP.accent
        default: return PP.yellow
        }
    }

    private func statusLabel(_ s: String) -> String {
        switch s {
        case "saved": return "待投"
        case "applied": return "已投"
        case "interviewing": return "面试中"
        case "offer": return "Offer"
        case "rejected": return "未通过"
        case "withdrawn": return "已撤回"
        default: return s
        }
    }

    private func sourceLabel(_ s: String) -> String {
        switch s {
        case "job_board": return "招聘网站"
        case "referral": return "内推"
        case "campus_fair": return "校招/招聘会"
        case "company_site": return "官网"
        default: return "其他"
        }
    }

    private func meta(_ s: String) -> some View {
        Text(s).font(PP.font(10)).foregroundColor(PP.textLow)
    }

    // MARK: - 新建

    private var addSheet: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    field("公司（必填）", text: $newCompany, placeholder: "例如：Acme")
                    field("角色", text: $newRole, placeholder: "例如：Data Analyst Intern")
                    field("岗位链接", text: $newURL, placeholder: "https://")
                    HStack {
                        Text("来源").font(PP.font(11)).foregroundColor(PP.textLow)
                        Picker("", selection: $newSource) {
                            ForEach(sources, id: \.self) { Text(sourceLabel($0)).tag($0) }
                        }.pickerStyle(.menu).tint(PP.accentText)
                        Spacer()
                        Text("状态").font(PP.font(11)).foregroundColor(PP.textLow)
                        Picker("", selection: $newStatus) {
                            ForEach(statuses, id: \.self) { Text(statusLabel($0)).tag($0) }
                        }.pickerStyle(.menu).tint(PP.accentText)
                    }
                    field("下一步动作（可选）", text: $newNextAction, placeholder: "例如：5 天后发邮件跟进")
                    field("跟进日期（可选）", text: $newNextAt, placeholder: "2026-11-20")
                    StudentInlineNote(text: "岗位信息只存在你自己的账户里；不会上传到学校 Console。")
                    if let errorText { StudentInlineError(text: errorText) }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle("新增投递")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { showAdd = false }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(creating ? "保存中…" : "保存") { Task { await create() } }
                        .disabled(creating || newCompany.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
        }
            }

    private func field(_ title: String, text: Binding<String>, placeholder: String) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(title).font(PP.font(11)).foregroundColor(PP.textLow)
            TextField(placeholder, text: text)
                .font(PP.font(13))
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
        }
    }

    // MARK: - 动作

    private func resetForm() {
        newCompany = ""; newRole = ""; newURL = ""; newSource = "job_board"
        newStatus = "saved"; newNextAction = ""; newNextAt = ""
    }

    private func create() async {
        creating = true
        errorText = nil
        defer { creating = false }
        var body: [String: Any] = ["company": newCompany.trimmingCharacters(in: .whitespaces),
                                   "role": newRole, "url": newURL, "source": newSource,
                                   "status": newStatus, "next_action": newNextAction, "next_action_at": newNextAt]
        body["direction"] = app.studentProfile?.major ?? ""
        switch await student.createApplication(body) {
        case .ok:
            showAdd = false
            toast = "已加入投递板"
            await load()
        case .fail(let e):
            errorText = e.message
        }
    }

    private func changeStatus(_ a: StudentApplication, _ status: String) async {
        busyID = a.id
        defer { busyID = nil }
        switch await student.updateApplication(id: a.id, ["status": status]) {
        case .ok:
            toast = "状态已更新为 \(statusLabel(status))"
            await load()
        case .fail(let e):
            errorText = e.message
        }
    }

    private func remove(_ a: StudentApplication) async {
        switch await student.deleteApplication(id: a.id) {
        case .ok:
            toast = "已删除"
            await load()
        case .fail(let e):
            errorText = e.message
        }
    }

    private func load() async {
        loading = true
        errorText = nil
        defer { loading = false }
        switch await student.applications() {
        case .ok(let b):
            box = b
            checklist = b.checklist
        case .fail(let e):
            errorText = e.message
        }
    }
}
