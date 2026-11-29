// InterviewHistoryView.swift — v7.1 r25（IV-P1-02/03/10）：历史复盘与续场加载器。
//
// 背景：v5 首页重构时把历史复盘区整体移出 Tab，`InterruptedSessionView` 变成不可达；
// 报告尾部「回历史复盘」只能 dismiss 回已结束面试间。本文件提供：
//   ① InterviewHistoryView：面试 Tab 可见的历史列表（按简历版本分组；reported/finished→报告，
//      asking→面试间续场，abandoned→中断卡查看/作废）；
//   ② InterviewResumeLoaderView：从历史行恢复未完成场次时先拉 session+question 再进面试间
//      （旧实现直接 pop 回已结束房间，reported 行因缺 question 解码失败静默无导航）。
import SwiftUI

// MARK: - 单行（历史列表 / 最近十次共用样式）

struct InterviewSessionLink: View {
    let session: IVSessionList.IVSessionRow
    var onVoided: () -> Void = {}

    var body: some View {
        NavigationLink {
            destination
        } label: {
            InterviewSessionRowView(session: session)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("history.row.\(session.state)")
    }

    @ViewBuilder
    private var destination: some View {
        switch session.state {
        case "reported", "finished":
            InterviewReportView(sessionID: session.id)
        case "asking", "in_progress":
            InterviewResumeLoaderView(sessionID: session.id)
        default:
            InterruptedSessionView(session: session, onVoided: onVoided)
        }
    }
}

struct InterviewSessionRowView: View {
    let session: IVSessionList.IVSessionRow

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: icon)
                .foregroundColor(tint)
            VStack(alignment: .leading, spacing: 2) {
                Text("\(session.scene.isEmpty ? L10n("Universal") : session.scene) · \(session.persona)")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                if let main = session.main_interviewer ?? session.seat_name, !main.isEmpty {
                    Text(L10n("Main interviewer: {0}", main))
                        .font(PP.font(10)).foregroundColor(PP.violet)
                        .accessibilityIdentifier("history.mainInterviewer")
                }
                if let n = session.review_findings_count, n > 0 {
                    Text(L10n("Questions for {0} review questions for this version", n))
                        .font(PP.font(10)).foregroundColor(PP.textMid)
                        .accessibilityIdentifier("history.reviewFindings")
                }
                Text(String(session.created_at.prefix(10)))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                    .accessibilityIdentifier("history.row.\(session.state)")
            }
            Spacer()
            if session.state == "finished" {
                PPBadge(text: L10n("Report pending"), tint: PP.yellow)
            } else if session.state != "reported" {
                PPBadge(text: stateLabel, tint: tint)
            }
            if session.state == "reported",
               let sc = session.avg_score_display ?? session.avg_score.map({ $0 }) {
                Text(String(format: "%.1f", sc)).font(PP.font(13, .bold)).foregroundColor(PP.accentText)
            }
            Image(systemName: "chevron.right").font(.system(size: 10)).foregroundColor(PP.textLow)
        }
        .padding(9)
        .contentShape(Rectangle())
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    private var stateLabel: String {
        switch session.state {
        case "reported": return L10n("Report issued")
        case "asking", "in_progress": return L10n("Ongoing · Can be continued")
        case "abandoned": return L10n("Interrupted · View")
        default: return session.state
        }
    }
    private var icon: String {
        switch session.state {
        case "reported": return "checkmark.circle.fill"
        case "finished": return "doc.text.magnifyingglass"
        case "asking", "in_progress": return "play.circle.fill"
        default: return "clock.badge.exclamationmark"
        }
    }
    private var tint: Color {
        switch session.state {
        case "reported": return PP.green
        case "finished": return PP.yellow
        case "asking", "in_progress": return PP.accent
        default: return PP.textLow
        }
    }
}

// MARK: - 历史复盘列表（按简历版本分组）

struct InterviewHistoryView: View {
    @EnvironmentObject var app: AppState
    @State private var history: IVSessionList?
    @State private var directions: [DirectionListItem] = []
    @State private var error: String?
    @State private var busy = false

    private struct SessionGroup: Identifiable {
        let key: String
        let title: String
        let sessions: [IVSessionList.IVSessionRow]
        var id: String { key }
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if let error {
                    Text(error).font(PP.font(12)).foregroundColor(PP.red)
                    Button(L10n("Retry")) { Task { await load() } }
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }
                if busy && history == nil {
                    ProgressView().tint(PP.accentText).frame(maxWidth: .infinity).padding(.top, 60)
                } else if let h = history, h.sessions.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(L10n("No interview record yet")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                        Text(L10n("Go back to the interview homepage for the first interview - a full interview or a 3-minute quick interview."))
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                    }
                    .modifier(PP.cardBG())
                } else if let h = history {
                    Text(L10n("Interview history · {0}", h.sessions.count))
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    ForEach(grouped(h.sessions)) { group in
                        VStack(alignment: .leading, spacing: 8) {
                            Text(group.title)
                                .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            ForEach(group.sessions) { s in
                                InterviewSessionLink(session: s) {
                                    Task { await load() }
                                }
                            }
                        }
                        .modifier(PP.cardBG())
                    }
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Interview history"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        busy = true
        defer { busy = false }
        error = nil
        let sl: APIResult<IVSessionList> = await app.api.request("GET", "/api/interview/sessions?history=1")
        switch sl {
        case .ok(let box): history = box
        case .fail(let e): error = e.message
        }
        let dr: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        if case .ok(let box) = dr { directions = box.directions }
    }

    private func grouped(_ sessions: [IVSessionList.IVSessionRow]) -> [SessionGroup] {
        var order: [String] = []
        var buckets: [String: [IVSessionList.IVSessionRow]] = [:]
        var titles: [String: String] = [:]
        for s in sessions {
            let hid = s.resume_history_id ?? ""
            let did = s.direction_id ?? ""
            if hid.isEmpty {
                if buckets["legacy"] == nil {
                    order.append("legacy")
                    titles["legacy"] = L10n("Earlier interviews")
                }
                buckets["legacy", default: []].append(s)
            } else {
                let key = "\(did)|\(hid)"
                if buckets[key] == nil {
                    order.append(key)
                    let dTitle = directions.first { $0.id == did }?.title ?? ""
                    let isLatest = directions.first { $0.id == did }?.latest_history_id == hid
                    titles[key] = dTitle.isEmpty ? L10n("Version resume") : L10n("{0} direction · {1}", dTitle, isLatest ? L10n("Current application version") : L10n("Version resume"))
                }
                buckets[key, default: []].append(s)
            }
        }
        if let idx = order.firstIndex(of: "legacy") {
            order.remove(at: idx)
            order.append("legacy")
        }
        return order.map { SessionGroup(key: $0, title: titles[$0] ?? "", sessions: buckets[$0] ?? []) }
    }
}

// MARK: - 续场加载器（asking 行 → 拉详情 → 面试间）

struct InterviewResumeLoaderView: View {
    let sessionID: String
    @EnvironmentObject var app: AppState
    @State private var box: ResumeBox?
    @State private var error: String?
    @State private var busy = false

    private struct ResumeBox: Codable {
        let session: IVSession
        let question: IVQuestion?
    }

    var body: some View {
        Group {
            if let box, let q = box.question {
                InterviewRoomView(session: box.session, first: q)
            } else if let box {
                // 已无当前题（finished/reported 的旧行）——不假装进房间，给报告/历史真实出口。
                VStack(spacing: 12) {
                    Text(L10n("This session has ended, there are no questions to answer")).font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                    NavigationLink {
                        InterviewReportView(sessionID: box.session.id)
                    } label: {
                        PPPrimaryButton(title: L10n("View this report"), height: 44)
                    }
                    .buttonStyle(.plain)
                }
                .padding(16)
            } else if let error {
                VStack(spacing: 12) {
                    Text(error).font(PP.font(13)).foregroundColor(PP.red)
                    Button(L10n("Retry")) { Task { await load() } }
                        .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                }
                .padding(16)
            } else {
                ProgressView().tint(PP.accentText).padding(.top, 80)
            }
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Continue this session"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
    }

    private func load() async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        error = nil
        let r: APIResult<ResumeBox> = await app.api.request("GET", "/api/interview/sessions/\(sessionID)")
        switch r {
        case .ok(let b): box = b
        case .fail(let e): error = e.message
        }
    }
}
