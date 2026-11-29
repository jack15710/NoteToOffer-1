// IntegrationWizardView.swift — v5.0 W4-05（P50-12 / FR-50-37/38 / QA-F09）：整合随手记向导。
//
// 三步：①选简历版本（默认最新定稿）②选随记范围（默认上次整合以来的新记录，显示 N 条+亮点）
// ③目标岗位/JD（岗位必填）→ 确认 → 演出「正在把 N 条记录对照岗位……」（无评审团演出）→
// 产出复用编辑模块卡片流（建议者=来自随记，add/rewrite 增量形态）→「确认修改，生成简历」
// → 新版本挂「整合自 N 条随记」→ 回版本详情。
// 信任红线（06 §1）：40 条上限路径零付费提示；随记可跳过可采纳。
import SwiftUI

struct IntegrationWizardView: View {
    var preselectedNotes: [TimelineEvent] = []   // 随手记 Tab「整合进简历」带入选中随记（P50-18 ④）

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var step = 1
    @State private var versions: [VersionRow] = []
    @State private var selectedVersion: VersionRow?
    @State private var notes: [NoteRow] = []
    @State private var selectedNotes: Set<String> = []
    @State private var position = ""
    @State private var jd = ""
    @State private var integrationID: String?
    @State private var integrationStatus = ""
    @State private var cards: [ReviewCard]?
    @State private var noteCount = 0
    @State private var session: EditSession?
    @State private var goDone = false
    @State private var doneVersionID: String?
    @State private var busy = false
    @State private var errorText: String?

    struct VersionRow: Codable, Identifiable {
        let id: String
        let created_at: String
        let full_text: String?
        var label: String { L10n("Version · {0}", String((created_at.prefix(10)))) }
    }
    struct NoteRow: Identifiable {
        let id: String
        let title: String
        let summary: String
        let occurredAt: String
    }

    var body: some View {
        NavigationStack {
            Group {
                if let session {
                    cardsPhase(session)
                } else if integrationID != nil {
                    performing
                } else {
                    wizard
                }
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("Integrate into resume")).navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .topBarLeading) { Button(L10n("Close")) { dismiss() } } }
        }
    }

    // MARK: 向导三步
    private var wizard: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                stepHeader
                if step == 1 { stepVersions }
                if step == 2 { stepNotes }
                if step == 3 { stepPosition }
                errorBar
            }
            .padding(16)
        }
        .task { await load() }
    }
    private var stepHeader: some View {
        HStack(spacing: 8) {
            ForEach(1...3, id: \.self) { i in
                Circle().fill(i <= step ? PP.accent : PP.bgCardHi).frame(width: 10, height: 10)
            }
            Text([L10n("Choose resume version"), L10n("Select random range"), L10n("Target position")][step - 1])
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            Spacer()
        }
    }
    private var stepVersions: some View {
        VStack(spacing: 8) {
            ForEach(versions) { v in
                Button {
                    selectedVersion = v
                    withAnimation { step = 2 }
                } label: {
                    HStack {
                        Text(v.label).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                        Spacer()
                        Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
                    }
                    .padding(12).background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
                .buttonStyle(.plain)
            }
            if versions.isEmpty {
                Text(L10n("There is no resume version yet – complete a review first")).font(PP.font(13)).foregroundColor(PP.textLow)
            }
        }
    }
    private var stepNotes: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("New records since the last integration are selected by default (up to 40 records)")).font(PP.font(12)).foregroundColor(PP.textLow)
            ForEach(notes) { n in
                Button {
                    if selectedNotes.contains(n.id) { selectedNotes.remove(n.id) } else { selectedNotes.insert(n.id) }
                } label: {
                    HStack {
                        Image(systemName: selectedNotes.contains(n.id) ? "checkmark.circle.fill" : "circle")
                            .foregroundColor(selectedNotes.contains(n.id) ? PP.accentText : PP.textLow)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(n.title).font(PP.font(13, .semibold)).foregroundColor(PP.textHi).lineLimit(1)
                            Text(n.summary ?? "").font(PP.font(11)).foregroundColor(PP.textLow).lineLimit(1)
                        }
                        Spacer()
                    }
                    .padding(10).background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
                .buttonStyle(.plain)
            }
            Button {
                withAnimation { step = 3 }
            } label: {
                Text(L10n("Use this {0} to continue", selectedNotes.count))
                    .font(PP.font(14, .semibold)).foregroundColor(PP.onAccent)
                    .frame(maxWidth: .infinity, minHeight: 46)
                    .background((selectedNotes.isEmpty ? PP.bgCardHi : PP.accent).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .disabled(selectedNotes.isEmpty)
        }
    }
    private var stepPosition: some View {
        VStack(alignment: .leading, spacing: 10) {
            TextField(L10n("Target position (required)"), text: $position)
                .font(PP.font(14)).padding(12)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            TextField(L10n("JD (optional - more accurate if posted)"), text: $jd, axis: .vertical)
                .font(PP.font(13)).padding(12)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            Button {
                startIntegration()
            } label: {
                Text(L10n("Start comparing")).font(PP.font(14, .semibold)).foregroundColor(PP.onAccent)
                    .frame(maxWidth: .infinity, minHeight: 48)
                    .background((position.isEmpty ? PP.bgCardHi : PP.accent).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .disabled(position.isEmpty || busy)
        }
    }
    private var errorBar: some View {
        Group {
            if let e = errorText {
                Text(e).font(PP.font(11)).foregroundColor(PP.red)
            }
            if busy { ProgressView().centerXY() }
        }
    }

    // MARK: 演出（逐字件「正在把 N 条记录对照岗位……」——无评审团）
    private var performing: some View {
        VStack(spacing: 14) {
            ProgressView()
            Text(L10n("Comparing {0} records to positions...", noteCount))
                .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
            Text(L10n("After the comparison is completed, it will turn into advice cards that can be followed.")).font(PP.font(12)).foregroundColor(PP.textLow)
        }.frame(maxWidth: .infinity, maxHeight: .infinity)
        .task { await pollIntegration() }
    }

    // MARK: 卡片流复用（P50-12 产出——建议者=来自随记）
    private func cardsPhase(_ session: EditSession) -> some View {
        VStack(spacing: 0) {
            EditCardsFlowView(session: session, fullText: selectedVersion?.full_text ?? "")
            confirmBar(session)
        }
        .navigationDestination(isPresented: $goDone) {
            if let v = doneVersionID {
                VersionDetailView(historyID: v, directionID: nil)
            }
        }
    }
    private func confirmBar(_ session: EditSession) -> some View {
        Button {
            confirmIntegration(session)
        } label: {
            Text(L10n("Confirm changes and generate resume"))
                .font(PP.font(14, .semibold)).foregroundColor(PP.onAccent)
                .frame(maxWidth: .infinity, minHeight: 48)
                .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 14)))
        }
        .padding(16)
        .background(PP.bgCard.opacity(0.6))
    }

    // MARK: 数据
    private func load() async {
        struct HistBox: Codable { let versions: [VersionRow] }
        let h: APIResult<HistBox> = await app.api.request("GET", "/api/resume/history")
        if case .ok(let hb) = h { versions = hb.versions; selectedVersion = versions.first }
        await app.loadTimeline()
        let fromTimeline = app.timelineEvents.filter { $0.kind == "capture" }
        notes = fromTimeline.map { NoteRow(id: $0.id, title: $0.title, summary: $0.sub ?? "", occurredAt: $0.at) }
        if !preselectedNotes.isEmpty {
            notes = preselectedNotes.map { NoteRow(id: $0.id, title: $0.title, summary: $0.sub ?? "", occurredAt: $0.at) }
        }
        selectedNotes = Set(notes.prefix(min(40, notes.count)).map(\.id)) // 默认范围（≤40——信任红线零付费提示）
    }
    private func startIntegration() {
        busy = true
        errorText = nil
        Task { @MainActor in
            defer { busy = false }
            struct StartBox: Codable { let integration_id: String; let note_count: Int }
            let ids = notes.filter { selectedNotes.contains($0.id) }.map(\.id)
            let r: APIResult<StartBox> = await app.api.request("POST", "/api/integration/start",
                body: ["resume_version_id": selectedVersion?.id ?? "", "note_ids": ids,
                       "jd_text": jd, "position": position])
            switch r {
            case .ok(let b):
                integrationID = b.integration_id
                noteCount = b.note_count
            case .fail(let e):
                errorText = e.message
            }
        }
    }
    private func pollIntegration() async {
        guard let id = integrationID else { return }
        for _ in 0..<60 {
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            struct GetBox: Codable { let status: String; let cards: [ReviewCard]?; let more_count: Int? }
            let r: APIResult<GetBox> = await app.api.request("GET", "/api/integration/\(id)")
            if case .ok(let b) = r {
                if b.status == "ready", let c = b.cards {
                    cards = c
                    session = EditSession(reportID: "integration:" + id, cards: c,
                                          overflowCount: b.more_count ?? 0, baseScore: 0, profile: "mid")
                    return
                }
                if b.status == "failed" {
                    errorText = L10n("Comparison failed - try again later")
                    integrationID = nil
                    return
                }
            }
        }
        errorText = L10n("Comparison timeout - try again later")
        integrationID = nil
    }
    private func confirmIntegration(_ session: EditSession) {
        busy = true
        Task { @MainActor in
            defer { busy = false }
            struct ConfirmBox: Codable { let version_id: String }
            let adoptions = session.adoptedCards.map { c -> [String: String] in
                ["card_id": c.id, "metric_value": session.decision(of: c.id)?.metricValue ?? ""]
            }
            let r: APIResult<ConfirmBox> = await app.api.request("POST", "/api/integration/\(integrationID ?? "")/confirm",
                body: ["adoptions": adoptions])
            switch r {
            case .ok(let b):
                doneVersionID = b.version_id
                goDone = true
            case .fail(let e):
                errorText = e.message
            }
        }
    }
}

extension View {
    func centerXY() -> some View { frame(maxWidth: .infinity, maxHeight: .infinity) }
}
