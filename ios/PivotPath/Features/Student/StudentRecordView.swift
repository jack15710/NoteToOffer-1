// StudentRecordView.swift — Career Record（时间线 + 导出 + 分享卡 + 删除数据）。
//
// 纪律：
//   - 导出走 GET /api/student/record/export?format=json|md（裸文件）→ 写临时文件 → ShareLink。
//   - 分享卡只展示 badge / 方向 / 数量 / 连续天数；不展示也不拼接任何 brag 原文。
//   - 删除数据 = 二次确认（系统 alert 仅此处允许）→ DELETE /api/student/data {confirm:true}。
import SwiftUI

struct StudentRecordView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var student = StudentAPI.shared

    @State private var record: StudentRecordBox?
    @State private var loading = true
    @State private var errorText: String?
    @State private var toast: String?

    // 导出
    @State private var exportURL: URL?
    @State private var exportName = ""
    @State private var exportingFormat: String?
    // 分享卡
    @State private var shareCard: StudentShareCard?
    @State private var sharingCard = false
    // 删除
    @State private var showDeleteConfirm = false
    @State private var deleting = false
    @State private var deletedNote: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header
                if let errorText { StudentInlineError(text: errorText) }
                if let deletedNote {
                    StudentInlineNote(text: deletedNote, icon: "checkmark.circle")
                }

                if loading && record == nil {
                    HStack(spacing: 10) {
                        ProgressView().tint(PP.accentText)
                        Text("正在整理你的 Career Record…").font(PP.font(13)).foregroundColor(PP.textMid)
                    }
                    .frame(maxWidth: .infinity).padding(.vertical, 30)
                } else if record == nil {
                    StudentCard {
                        StudentEmptyState(icon: "wifi.exclamationmark",
                                          title: "暂时拉不到记录",
                                          message: "检查网络后下拉刷新；你的数据在服务端，不会丢。")
                        Button { Task { await load() } } label: {
                            StudentSecondaryButton(title: "重试", icon: "arrow.clockwise")
                        }
                        .buttonStyle(.plain)
                    }
                } else {
                    timelineCard
                    exportCard
                    shareCardSection
                    deleteCard
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle("Career Record")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .studentToast($toast)
        .alert("确认删除全部学生记录？", isPresented: $showDeleteConfirm) {
            Button("取消", role: .cancel) {}
            Button("删除", role: .destructive) {
                Task { await deleteAll() }
            }
        } message: {
            Text("随记原文、简历内容、计划与分享卡都会被删除，只保留匿名计数；删除后无法恢复。")
        }
    }

    // MARK: 顶部

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("你的记录，你可以带走。")
                .font(PP.font(19, .bold)).foregroundColor(PP.textHi)
            Text("导出 JSON/Markdown 或删除全部明细；学校永远拿不到你的随记原文。")
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 6) {
                if let p = record?.profile {
                    PPBadge(text: p.major, tint: PP.accentText)
                    if !p.targetDirection.isEmpty { PPBadge(text: p.targetDirection, tint: PP.green) }
                } else if let p = app.studentProfile {
                    PPBadge(text: p.major, tint: PP.accentText)
                    if !p.targetDirection.isEmpty { PPBadge(text: p.targetDirection, tint: PP.green) }
                }
                if let schema = record?.schemaVersion, !schema.isEmpty {
                    PPBadge(text: schema, tint: PP.textMid)
                }
            }
            if let at = record?.exportedAt, !at.isEmpty {
                Text("快照时间：\(StudentFmt.stamp(at))")
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
        }
    }

    // MARK: 时间线

    private var timelineCard: some View {
        StudentCard(title: "时间线", kicker: "TIMELINE") {
            if let events = record?.events, !events.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(events.indices, id: \.self) { idx in
                        let ev = events[idx]
                        HStack(alignment: .top, spacing: 10) {
                            VStack(spacing: 0) {
                                Image(systemName: ev.kindIcon)
                                    .font(.system(size: 10))
                                    .foregroundColor(PP.accentText)
                                    .frame(width: 22, height: 22)
                                    .background(PP.accentSoft.clipShape(Circle()))
                                if idx < events.count - 1 {
                                    Rectangle().fill(PP.bgCardHi).frame(width: 1.5, height: 30)
                                }
                            }
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(StudentFmt.stamp(ev.at))
                                        .font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                                    Text(ev.title)
                                        .font(PP.font(10)).foregroundColor(PP.textLow)
                                }
                                Text(ev.summary)
                                    .font(PP.font(12)).foregroundColor(PP.textHi)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            Spacer(minLength: 0)
                        }
                        .padding(.bottom, idx < events.count - 1 ? 2 : 0)
                    }
                }
            } else {
                StudentEmptyState(icon: "clock",
                                  title: "还没有事件",
                                  message: "记一条 brag、选一个方向或保存一次简历，这里就会出现时间线。")
            }
            HStack(spacing: 8) {
                if let n = record?.brags.count {
                    PPBadge(text: "brag \(n)", tint: PP.accentText)
                }
                if let n = record?.plans.count {
                    PPBadge(text: "计划 \(n)", tint: PP.violet)
                }
                if let n = record?.outcomes.count {
                    PPBadge(text: "结果 \(n)", tint: PP.green)
                }
                Spacer()
            }
        }
    }

    // MARK: 导出

    private var exportCard: some View {
        StudentCard(title: "导出", kicker: "EXPORT") {
            VStack(alignment: .leading, spacing: 9) {
                Text("导出 JSON 或 Markdown 文件（含教育、Activities、时间线）；在系统分享面板里保存或发送。")
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 10) {
                    Button {
                        Task { await export("json") }
                    } label: {
                        StudentSecondaryButton(title: exportingFormat == "json" ? "导出中…" : "导出 JSON",
                                               icon: "curlybraces", busy: exportingFormat == "json")
                    }
                    .buttonStyle(.plain)
                    .disabled(exportingFormat != nil)
                    Button {
                        Task { await export("md") }
                    } label: {
                        StudentSecondaryButton(title: exportingFormat == "md" ? "导出中…" : "导出 Markdown",
                                               icon: "doc.text", busy: exportingFormat == "md")
                    }
                    .buttonStyle(.plain)
                    .disabled(exportingFormat != nil)
                    Spacer()
                }
                if let url = exportURL {
                    HStack(spacing: 10) {
                        ShareLink(item: url) {
                            StudentSecondaryButton(title: "分享 \(exportName)", icon: "square.and.arrow.up",
                                                   tint: PP.green)
                        }
                        Button {
                            exportURL = nil
                            exportName = ""
                        } label: {
                            StudentSecondaryButton(title: "清除", tint: PP.textMid)
                        }
                        .buttonStyle(.plain)
                    }
                    StudentInlineNote(text: "文件已写到 App 临时目录；分享后面板会自动清理。")
                }
            }
        }
    }

    // MARK: 分享卡

    @ViewBuilder
    private var shareCardSection: some View {
        StudentCard(title: "分享卡", kicker: "SHARE") {
            VStack(alignment: .leading, spacing: 10) {
                if let card = shareCard, let payload = card.payload {
                    HStack(spacing: 8) {
                        PPBadge(text: payload.badge, tint: PP.accentText)
                        if !payload.direction.isEmpty {
                            PPBadge(text: payload.direction, tint: PP.green)
                        }
                        Spacer()
                    }
                    HStack(spacing: 14) {
                        metric("证据", "\(payload.bragCount)")
                        metric("连续", "\(payload.streakDays) 天")
                        metric("面试", "\(payload.interviewCount)")
                    }
                    if !payload.major.isEmpty {
                        Text("\(payload.major) · \(payload.gradYear > 0 ? "\(payload.gradYear) 届" : "")")
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                    HStack(spacing: 8) {
                        Text(card.referralCode.isEmpty ? "推荐码生成中" : card.referralCode)
                            .font(PP.font(14, .bold)).foregroundColor(PP.accentText)
                        Button {
                            StudentPaste.copy(card.referralCode)
                            toast = "已复制推荐码"
                        } label: {
                            StudentSecondaryButton(title: "复制推荐码", icon: "doc.on.doc")
                        }
                        .buttonStyle(.plain)
                        .disabled(card.referralCode.isEmpty)
                        ShareLink(item: shareText(card)) {
                            StudentSecondaryButton(title: "分享", icon: "square.and.arrow.up", tint: PP.green)
                        }
                    }
                    StudentInlineNote(text: card.note.isEmpty
                                      ? "分享卡只包含方向/数量/连续天数，不含你的随记原文和简历全文。"
                                      : card.note)
                } else {
                    Text("生成一张只含方向、数量与 badge 的分享卡；不含随记原文、不含简历全文。")
                        .font(PP.font(11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    Button {
                        Task { await makeShareCard() }
                    } label: {
                        StudentSecondaryButton(title: sharingCard ? "生成中…" : "生成分享卡",
                                               icon: "square.and.arrow.up", busy: sharingCard)
                    }
                    .buttonStyle(.plain)
                    .disabled(sharingCard)
                }
            }
        }
    }

    private func metric(_ label: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(value).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
            Text(label).font(PP.font(9)).foregroundColor(PP.textLow)
        }
    }

    /// 分享文案：只拼聚合字段（不含 brag 原文/简历全文）
    private func shareText(_ card: StudentShareCard) -> String {
        let p = card.payload
        var parts: [String] = []
        parts.append("我在用 NoteToOffer 学生模式攒第一条证据。")
        if let p {
            if !p.badge.isEmpty { parts.append("badge：\(p.badge)") }
            if !p.direction.isEmpty { parts.append("方向：\(p.direction)") }
            parts.append("证据 \(p.bragCount) 条 · 连续 \(p.streakDays) 天")
        }
        if !card.referralCode.isEmpty { parts.append("推荐码：\(card.referralCode)") }
        return parts.joined(separator: "\n")
    }

    // MARK: 删除

    private var deleteCard: some View {
        StudentCard(title: "删除数据", kicker: "DANGER") {
            VStack(alignment: .leading, spacing: 9) {
                Text("删除全部随记原文、简历内容、计划、分享卡与自报结果；只保留匿名计数。删除后无法恢复。")
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                Button {
                    showDeleteConfirm = true
                } label: {
                    HStack(spacing: 6) {
                        if deleting { ProgressView().tint(PP.red) }
                        Image(systemName: "trash").font(.system(size: 12, weight: .semibold))
                        Text(deleting ? "删除中…" : "删除全部学生数据")
                            .font(PP.font(13, .semibold))
                    }
                    .foregroundColor(PP.red)
                    .padding(.horizontal, 14).padding(.vertical, 10)
                    .background(PP.red.opacity(0.10).clipShape(Capsule()))
                    .overlay(Capsule().stroke(PP.red.opacity(0.35), lineWidth: 1))
                }
                .buttonStyle(.plain)
                .disabled(deleting)
            }
        }
    }

    // MARK: 数据

    private func load() async {
        loading = true
        defer { loading = false }
        let r = await student.record()
        switch r {
        case .ok(let box):
            record = box
            errorText = nil
        case .fail(let e):
            if e.code == "PROFILE_MISSING" {
                errorText = "还没有学生档案：先在「我的 → 学生模式」完成 onboarding。"
            } else {
                errorText = e.message
            }
        }
    }

    private func export(_ format: String) async {
        guard exportingFormat == nil else { return }
        exportingFormat = format
        errorText = nil
        defer { exportingFormat = nil }
        let r = await student.downloadRecord(format: format)
        switch r {
        case .ok(let file):
            let raw = file.filename.isEmpty ? "career-record.\(format)" : file.filename
            // 只取文件名本身（服务端 Content-Disposition 不可信，防路径穿越）
            let safeName = (raw as NSString).lastPathComponent
            let url = FileManager.default.temporaryDirectory
                .appendingPathComponent("NoteToOffer-" + safeName)
            do {
                try? FileManager.default.removeItem(at: url)
                try file.data.write(to: url, options: .atomic)
                exportURL = url
                exportName = safeName
                toast = "导出文件已就绪"
            } catch {
                errorText = "写入临时文件失败：\(error.localizedDescription)"
            }
        case .fail(let e):
            errorText = e.message
        }
    }

    private func makeShareCard() async {
        guard !sharingCard else { return }
        sharingCard = true
        errorText = nil
        defer { sharingCard = false }
        let r = await student.shareCard(kind: "direction")
        switch r {
        case .ok(let card):
            shareCard = card
            toast = "分享卡已生成"
        case .fail(let e):
            errorText = e.message
        }
    }

    private func deleteAll() async {
        guard !deleting else { return }
        deleting = true
        errorText = nil
        defer { deleting = false }
        let r = await student.deleteData(reason: "")
        switch r {
        case .ok(let box):
            let brags = box.deleted?.brags ?? 0
            let resumes = box.deleted?.resumes ?? 0
            deletedNote = box.note.isEmpty
                ? "已删除：随记 \(brags) 条 · 简历 \(resumes) 份（只保留匿名计数）"
                : box.note
            shareCard = nil
            exportURL = nil
            await load()
            await app.loadStudentProfile()
            toast = "学生数据已删除"
        case .fail(let e):
            errorText = e.message
        }
    }
}
