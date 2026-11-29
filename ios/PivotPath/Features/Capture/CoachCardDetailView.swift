// CoachCardDetailView.swift — r77 教练卡（读 GET /api/coach/card?note_id=，与行内教练同一线程）。
//
// 卡片：价值判断 / 改写建议 / 待补证据+下一步（勾选）
// 操作：单项补进记录 / 应用改写建议 / 保存为新版本（PUT /api/brag/{id}/coach）
import SwiftUI

extension Notification.Name {
    static let ppCoachUpdated = Notification.Name("pp.coach.updated")
}

struct CoachCardPayload: Codable {
    var note_id: String?
    var attention: String?
    var approach: String?
    var editable_note: String?
    var evidence_items: [String]?
    var next_actions: [String]?
    var done_flags: [String: Bool]?
    var version: Int?
    var current_version: Int?
}

struct CoachCardEnvelope: Codable {
    var card: CoachCardPayload?
}

struct CoachDetailCardView: View {
    let noteID: String
    var bragText: String = ""
    // r89：合并记录页嵌入态——页面拥有「问/继续问」按钮与底部保存，卡内 Ask 钮隐藏，
    // 草稿保存由 saveToken 触发；卡状态（是否已有教练卡）经 onCardStateChanged 回报页面。
    var hideAskButton = false
    var hideSaveButton = false
    var saveToken = 0
    var onCardStateChanged: ((Bool) -> Void)? = nil

    @State private var payload: CoachCardPayload?
    @State private var draft = ""
    @State private var done: [String: Bool] = [:]
    @State private var version: Int?
    @State private var loading = false
    @State private var saving = false
    @State private var asking = false
    @State private var errorText: String?
    @State private var notice: String?

    // r89：QA 数据注入改用独立键——PP_QA_COACH_CARD 只留给 App 级路由（开教练卡演示页），
    // 避免合并记录页截图时被路由劫持。
    private var isQA: Bool { ProcessInfo.processInfo.environment["PP_QA_COACH_PAYLOAD"] == "1" }
    private var evidence: [String] { payload?.evidence_items ?? [] }
    private var rewrite: String { payload?.approach ?? payload?.editable_note ?? "" }
    private var value: String { payload?.attention ?? "" }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 7) {
                Image(systemName: "sparkles").font(.system(size: 14, weight: .semibold)).foregroundColor(PP.violet)
                Text(L10n("Ava Coach Card")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                if let v = version {
                    Text(L10n("v{0}", v)).font(PP.font(9, .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(PP.accentSoft.clipShape(Capsule()))
                        .accessibilityIdentifier("coach.card.version")
                }
                Spacer(minLength: 0)
                if loading { ProgressView().controlSize(.mini) }
            }

            if loading && payload == nil {
                HStack(spacing: 7) { ProgressView().controlSize(.mini); Text(L10n("Loading coach card…")).font(PP.font(11)).foregroundColor(PP.textMid) }
            } else if let errorText {
                Text(errorText).font(PP.font(10)).foregroundColor(PP.red)
                Button(L10n("Retry")) { Task { await load(force: true) } }
                    .font(PP.font(10, .semibold)).foregroundColor(PP.accentText).buttonStyle(.plain)
            } else if payload == nil {
                // r91：嵌入态无内容 → 整卡不渲染（消灭“两张空卡”）；独立使用时保留引导按钮。
                if !hideAskButton {
                VStack(alignment: .leading, spacing: 7) {
                    Text(L10n("No coach card yet.")).font(PP.font(11)).foregroundColor(PP.textMid)
                    Button {
                        Task { await askCoach() }
                    } label: {
                        HStack(spacing: 5) {
                            if asking { ProgressView().controlSize(.mini) }
                            Image(systemName: "sparkles")
                            Text(L10n("Ask coach"))
                        }
                        .font(PP.font(11, .semibold)).foregroundColor(PP.onColor)
                        .frame(maxWidth: .infinity, minHeight: 40)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 10)))
                    }
                    .buttonStyle(.plain)
                    .disabled(asking)
                    .accessibilityIdentifier("coach.card.ask")
                }
                }
            } else {
                if !value.isEmpty { section(title: L10n("Value judgment"), body: value, tint: PP.violet) }
                if !rewrite.isEmpty {
                    VStack(alignment: .leading, spacing: 5) {
                        Text(L10n("Rewrite suggestion")).font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                        Text(rewrite).font(PP.font(11)).foregroundColor(PP.textHi)
                            .fixedSize(horizontal: false, vertical: true)
                        Button {
                            draft = rewrite
                            notice = L10n("Rewrite applied to the editor")
                        } label: {
                            Label(L10n("Apply rewrite suggestion"), systemImage: "arrow.down.doc")
                                .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                                .padding(.horizontal, 8).frame(minHeight: 30)
                                .background(PP.accentSoft.clipShape(Capsule()))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("coach.applyRewrite")
                    }
                    .padding(9).frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                if !evidence.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(L10n("Evidence to add + next step")).font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                        ForEach(Array(evidence.enumerated()), id: \.offset) { i, item in
                            HStack(alignment: .top, spacing: 7) {
                                Button {
                                    let next = !(done["\(i)"] ?? false)
                                    done["\(i)"] = next
                                    Task { await check(i, next) }
                                } label: {
                                    Image(systemName: (done["\(i)"] ?? false) ? "checkmark.square.fill" : "square")
                                        .font(.system(size: 15)).foregroundColor(PP.accentText)
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("coach.check.\(i)")
                                Text(item).font(PP.font(11)).foregroundColor(PP.textHi)
                                    .fixedSize(horizontal: false, vertical: true)
                                Spacer(minLength: 3)
                                Button(L10n("Add to note")) {
                                    let line = "· " + item
                                    if !draft.contains(line) {          // 幂等：重复点击不再堆重复内容
                                        if !draft.isEmpty { draft += "\n" }
                                        draft += line
                                    }
                                    notice = L10n("Added to the note")
                                    Task { await consumeSuggestion(item) }  // r89：加入记录后该条建议从卡上删除
                                }
                                .font(PP.font(9, .semibold)).foregroundColor(PP.accentText)
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("coach.add.\(i)")
                            }
                        }
                    }
                    .padding(9).frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("Editable note")).font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                    TextEditor(text: $draft)
                        .scrollContentBackground(.hidden)
                        .font(PP.font(11)).foregroundColor(PP.textHi)
                        .frame(minHeight: 260)
                        .padding(7)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                        .accessibilityIdentifier("coach.card.editor")
                }
                if !hideSaveButton {
                Button {
                    Task { await save() }
                } label: {
                    HStack(spacing: 5) {
                        if saving { ProgressView().controlSize(.mini) }
                        Image(systemName: "square.and.arrow.down")
                        Text(saving ? L10n("Saving…") : L10n("Save as new version"))
                    }
                    .font(PP.font(11, .semibold)).foregroundColor(PP.onColor)
                    .frame(maxWidth: .infinity, minHeight: 40)
                    .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
                .buttonStyle(.plain)
                .disabled(saving)
                .accessibilityIdentifier("coach.card.save")
                if let notice { Text(notice).font(PP.font(9.5)).foregroundColor(PP.green) }
                }
            }
        }
        .padding(12)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 15, style: .continuous).strokeBorder(PP.violet.opacity(0.18), lineWidth: 1))
        .task {
            await load()
            #if DEBUG
            if isQA, ProcessInfo.processInfo.environment["PP_QA_COACH_SAVED"] == "1" {
                await save()
            }
            #endif
        }
        .onReceive(NotificationCenter.default.publisher(for: .ppCoachUpdated)) { n in
            guard (n.object as? String) == noteID else { return }
            Task { await load(force: true) }
        }
        .onChange(of: saveToken) { _, token in
            if token > 0, payload != nil { Task { await save() } }  // r89：页面底部保存联动草稿
        }
    }

    private func section(title: String, body: String, tint: Color) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(title).font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
            Text(body).font(PP.font(11)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(9).frame(maxWidth: .infinity, alignment: .leading)
        .background(tint.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 9)))
    }

    /// r89：把该条建议从教练卡上删除并持久化（服务端 brag coach consume）。
    private func consumeSuggestion(_ item: String) async {
        if isQA {
            payload?.evidence_items = evidence.filter { $0 != item }
            return
        }
        let _: APIResult<CoachGenBox> = await APIClient.shared.request(
            "POST", "/api/brag/\(noteID)/coach/consume", body: ["text": item])
        await load(force: true)
    }

    private func askCoach() async {
        guard !asking else { return }
        asking = true
        errorText = nil
        if isQA {
            asking = false
            applyQA()
            return
        }
        let _: APIResult<CoachGenBox> = await APIClient.shared.request(
            "POST", "/api/coach/generate", body: ["note_id": noteID], timeout: 120)
        asking = false
        await load(force: true)
    }

    private func load(force: Bool = false) async {
        if loading && !force { return }
        loading = true; errorText = nil
        if isQA {
            applyQA()
            loading = false
            return
        }
        let env: APIResult<CoachCardEnvelope> = await APIClient.shared.request("GET", "/api/coach/card?note_id=\(noteID)")
        if case .ok(let box) = env, let card = box.card {
            payload = card
            done = card.done_flags ?? [:]
            version = card.version ?? card.current_version
            if draft.isEmpty { draft = card.approach ?? card.editable_note ?? "" }
        } else if case .fail(let e) = env {
            errorText = e.message
        }
        // 同一线程版本号（卡片投影不强制下发 version）
        if case .ok(let st) = await BragCoachAPI.shared.get(noteID: noteID) {
            if let latest = st.latest {
                version = latest.version
                if draft.isEmpty { draft = latest.draftText }
            }
            if payload == nil {
                payload = CoachCardPayload(note_id: noteID, attention: st.latest?.career_contribution,
                                            approach: st.latest?.draftText,
                                            editable_note: st.latest?.editable_note,
                                            evidence_items: (st.latest?.metrics_to_track ?? []) + (st.latest?.next_actions ?? []),
                                            done_flags: [:], version: st.latest?.version)
            }
        }
        loading = false
        onCardStateChanged?(payload != nil)
    }

    private func check(_ index: Int, _ value: Bool) async {
        if isQA { return }
        let _: APIResult<CoachGenBox> = await APIClient.shared.request("POST", "/api/coach/check",
                                           body: ["note_id": noteID, "index": index, "done": value])
    }

    private func save() async {
        saving = true; errorText = nil; notice = nil
        if isQA {
            version = (version ?? 3) + 1
            notice = L10n("Saved as v{0}", version ?? 0)
            saving = false
            NotificationCenter.default.post(name: .ppCoachUpdated, object: noteID)
            return
        }
        let r = await BragCoachAPI.shared.save(noteID: noteID, editedText: draft)
        saving = false
        switch r {
        case .ok(let st):
            if let latest = st.latest {
                version = latest.version
                draft = latest.draftText
            }
            notice = L10n("Saved as v{0}", version ?? 0)
            NotificationCenter.default.post(name: .ppCoachUpdated, object: noteID)
        case .fail(let e):
            errorText = e.message
        }
    }

    private func applyQA() {
        payload = CoachCardPayload(note_id: noteID,
            attention: L10n("This note shows ownership: you led the migration, not just participated."),
            approach: L10n("Rewrite the opening around the measurable outcome: cut payment failures by 38% in one quarter."),
            editable_note: nil,
            evidence_items: [L10n("Add the launch scope (merchants / regions)"),
                             L10n("Add the guardrail metric you watched during rollout")],
            next_actions: nil, done_flags: ["0": true], version: 3, current_version: 3)
        done = ["0": true]
        version = 3
        draft = L10n("I led the checkout payment migration to Go microservices. p95 dropped 420→260ms and failed captures fell 38%.")
    }
}

// QA 直开页（仅环境变量）
struct CoachCardQADemoView: View {
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                Text(L10n("Coach card")).font(PP.font(24, .bold)).foregroundColor(PP.textHi)
                Text(L10n("Q3 payments migration · note")).font(PP.font(12)).foregroundColor(PP.textMid)
                CoachDetailCardView(noteID: "qa-note", bragText: "")
            }
            .padding(20)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
    }
}
