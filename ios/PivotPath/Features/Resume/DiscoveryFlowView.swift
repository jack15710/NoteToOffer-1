// DiscoveryFlowView.swift — v5.1 W9（P50-22/23/24）：方向探索前置幕。
// 探询 3 题（锚点+标准段+速成提示）→ 方向卡 → 照镜子逐条三态 → 组装 manifest 无感交接首挖。
import SwiftUI

struct DiscoveryFlowView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss

    @State private var phase = 0 // 0 intro, 1 questions, 2 directions, 3 mirror
    @State private var sessionID = ""
    @State private var questions: [DQ] = []
    @State private var answers: [String: String] = [:]
    @State private var idx = 0
    @State private var answer = ""
    @State private var directions: [DD] = []
    @State private var selected: DD?
    @State private var profile: RP?
    @State private var mirrorState: [String: String] = [:]
    @State private var mirrorText: [String: String] = [:]
    @State private var savedCount = 0
    @State private var busy = false
    @State private var errorText: String?
    @State private var goLive = false
    @State private var showDeepConfirm = false
    @State private var selfDirection = ""
    @State private var resolveBusy = false
    @State private var resolveNote: String?
    @State private var sampleWriting: String?

    struct DQ: Codable, Identifiable {
        let id: String; let text: String
        let standard: String?; let prompt: String?; let speed_hint: String?; let anchor: String?
    }
    struct DStart: Codable { let session_id: String; let questions: [DQ]; let position: String? }
    struct DDirs: Codable { let directions: [DD] }
    struct DD: Codable, Identifiable {
        var id: String { title }
        let title: String
        let typical_roles: [String]?
        let confidence: Double?
        let evidence: [String]?
        let gaps: [String]?
        let steps: [String]?
        let match: Int?
        let reasons: [Reason]?
        let default_note: String?
        struct Reason: Codable { let quote: String?; let link: String? }
    }
    struct KW: Codable { let base: [String]?; let advanced: [String]? }
    struct Req: Codable, Identifiable { let id: String; let title: String; let detail: String?; let metric: String? }
    struct RP: Codable {
        let direction: String?; let tier: String?
        let keywords: KW?; let requirements: [Req]?
        let screening_line: [String]?; let interview_focus: [String]?
        let sample_writing: String?
    }
    struct OkBox: Codable { let saved: Bool?; let count: Int? }
    struct AssembleBox: Codable {
        let manifest: [String: [String]]?
        let resume_text: String?
        let position: String?
        let answers: Int?
        let ammo: Int?
    }

    var body: some View {
        Group {
            switch phase {
            case 0: intro
            case 1: questionPage
            case 2: directionPage
            default: mirrorPage
            }
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Direction exploration"))
        .navigationBarTitleDisplayMode(.inline)
        .ppKeyboardDismissBar()
        .navigationDestination(isPresented: $goLive) {
            RoundtableLiveView(mode: "resume_only", resumeDig: true)
        }
        .alert(L10n("In-depth re-evaluation will use a complete model analysis, continue?"), isPresented: $showDeepConfirm) {
            Button(L10n("Cancel"), role: .cancel) {}
            Button(L10n("In-depth reassessment")) { deepReview() }
        } message: { Text(L10n("Only used when \"neither of them is suitable\"; free version once a month.")) }
    }

    // MARK: 开场
    private var intro: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 12) {
                ZStack {
                    Circle().fill(PP.violet.opacity(0.18)).frame(width: 54, height: 54)
                    Text("A").font(PP.font(24, .bold)).foregroundColor(PP.violet)
                }
                VStack(alignment: .leading, spacing: 3) {
                    Text(L10n("Ava · Career Coach")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Text(L10n("Let’s talk about you for three minutes. It’s easier to say than to write.")).font(PP.font(12)).foregroundColor(PP.textLow)
                }
            }
            v51Card {
                VStack(alignment: .leading, spacing: 8) {
                    Text(L10n("No need to think clearly about the direction first")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                    Text(L10n("I will look for clues from your resume and answers and give you 3-4 verifiable directions; you can click on each direction to see the evidence."))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                    Text(L10n("You can also skip it first and look directly at the direction - but the more answers you answer, the more accurate the direction will be."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                }
            }
            Button { start() } label: {
                Text(busy ? L10n("Preparing…") : L10n("Start chatting")).font(PP.font(15, .semibold)).foregroundColor(PP.onAccent)
                    .frame(maxWidth: .infinity, minHeight: 50)
                    .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 14)))
            }
            .disabled(busy)
            if let errorText { Text(errorText).font(PP.font(12)).foregroundColor(PP.red) }
            Spacer()
        }
        .padding(16)
    }

    // MARK: 探询题
    private var questionPage: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(spacing: 6) {
                    ForEach(0..<3, id: \.self) { i in
                        Circle().fill(i <= idx ? PP.accent : PP.bgCardHi).frame(width: 8, height: 8)
                    }
                    Spacer()
                    Text(L10n("Question {0} / 3", idx + 1)).font(PP.font(11)).foregroundColor(PP.textLow)
                }
                if idx < questions.count {
                    let q = questions[idx]
                    v51Card {
                        VStack(alignment: .leading, spacing: 10) {
                            if let a = q.anchor, !a.isEmpty {
                                Label(a, systemImage: "quote.opening")
                                    .font(PP.font(11)).foregroundColor(PP.violet)
                            }
                            if let s = q.standard, !s.isEmpty {
                                Text(L10n("Qualification standards")).font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                                Text(s).font(PP.font(12)).foregroundColor(PP.textMid)
                            }
                            Text(q.text).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                            if let p = q.prompt, !p.isEmpty {
                                Text(p).font(PP.font(12)).foregroundColor(PP.textMid)
                            }
                            if let tip = q.speed_hint, !tip.isEmpty {
                                Text(tip).font(PP.font(11)).foregroundColor(PP.yellow)
                            }
                        }
                    }
                    TextEditor(text: $answer).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                        .font(PP.font(14)).frame(minHeight: 150).padding(8)
                        .scrollContentBackground(.hidden)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                    HStack {
                        Button(L10n("Skip this question")) { saveAnswer(skip: true) }
                            .font(PP.font(12)).foregroundColor(PP.textLow)
                        Spacer()
                        Button { saveAnswer(skip: false) } label: {
                            Text(idx >= 2 ? L10n("Look at the direction") : L10n("Next question"))
                                .font(PP.font(13, .semibold)).foregroundColor(PP.onAccent)
                                .padding(.horizontal, 20).padding(.vertical, 11)
                                .background(PP.accent.clipShape(Capsule()))
                        }
                        .disabled(busy)
                    }
                } else {
                    ProgressView()
                }
                if let errorText { Text(errorText).font(PP.font(12)).foregroundColor(PP.red) }
            }
            .padding(16)
        }
        .scrollDismissesKeyboard(.interactively)
    }

    // MARK: 方向卡
    private var directionPage: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                Text(L10n("These directions come from your resume and the answers you just gave - you can click on each one to see the evidence."))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                ForEach(directions) { d in
                    Button { selected = d } label: {
                        VStack(alignment: .leading, spacing: 8) {
                            HStack {
                                Text(d.title).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                                Spacer()
                                if let c = d.confidence { Text("\(Int(c * 100))%").font(PP.font(10)).foregroundColor(PP.textLow) }
                                if let m = d.match { Text("\(m)%").font(PP.font(10)).foregroundColor(PP.accentText) }
                                if selected?.title == d.title { Image(systemName: "checkmark.circle.fill").foregroundColor(PP.accentText) }
                            }
                            if let roles = d.typical_roles, !roles.isEmpty {
                                Text(roles.joined(separator: " · ")).font(PP.font(11)).foregroundColor(PP.textMid)
                            }
                            if let ev = d.evidence, !ev.isEmpty {
                                Text(L10n("In accordance with:") + ev.joined(separator: L10nPunct.clause)).font(PP.font(10)).foregroundColor(PP.textLow).lineLimit(3)
                            }
                            if let gaps = d.gaps, !gaps.isEmpty {
                                Text(L10n("Gap:") + gaps.joined(separator: L10nPunct.list)).font(PP.font(10)).foregroundColor(PP.yellow).lineLimit(2)
                            }
                        }
                        .padding(12)
                        .background((selected?.title == d.title ? PP.accent.opacity(0.1) : PP.bgCard).clipShape(RoundedRectangle(cornerRadius: 14)))
                        .overlay(RoundedRectangle(cornerRadius: 14).stroke(selected?.title == d.title ? PP.accent : Color.clear, lineWidth: 1.2))
                    }
                    .buttonStyle(.plain)
                }
                HStack(spacing: 8) {
                    TextField(L10n("None? Fill in a direction yourself"), text: $selfDirection)
                        .font(PP.font(12)).padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                    Button { resolveSelf() } label: {
                        Text(resolveBusy ? L10n("Parsing…") : L10n("Parse")).font(PP.font(12, .semibold)).foregroundColor(PP.onAccent)
                            .padding(.horizontal, 14).padding(.vertical, 10)
                            .background(PP.accent.clipShape(Capsule()))
                    }
                    .disabled(resolveBusy || selfDirection.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                if let n = resolveNote { Text(n).font(PP.font(10)).foregroundColor(PP.textLow) }
                Button { showDeepConfirm = true } label: {
                    Text(L10n("None of them are suitable? Answer a few more questions, or try an in-depth reassessment")).font(PP.font(11)).foregroundColor(PP.textLow)
                }
                .disabled(busy)
                Button { selectDirection() } label: {
                    Text(busy ? L10n("In preparation…") : L10n("Dig deeper in this direction"))
                        .font(PP.font(15, .semibold)).foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 50)
                        .background((selected == nil ? PP.bgCardHi : PP.accent).clipShape(RoundedRectangle(cornerRadius: 14)))
                }
                .disabled(selected == nil || busy)
                if let errorText { Text(errorText).font(PP.font(12)).foregroundColor(PP.red) }
            }
            .padding(16)
        }
    }

    // MARK: 照镜子
    private var mirrorPage: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let p = profile {
                    v51Card {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(selected?.title ?? p.direction ?? L10n("Orientation portrait")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                            if let kw = p.keywords {
                                Text(((kw.base ?? []) + (kw.advanced ?? [])).joined(separator: " · "))
                                    .font(PP.font(11)).foregroundColor(PP.accentText)
                            }
                            if let line = p.screening_line, !line.isEmpty {
                                Text(L10n("Filter line:") + line.joined(separator: L10nPunct.list)).font(PP.font(11)).foregroundColor(PP.textMid)
                            }
                        }
                    }
                }
                if let sw = sampleWriting, !sw.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(L10n("Reference writing method (use [] placeholders for numbers)")).font(PP.font(10, .semibold)).foregroundColor(PP.violet)
                        Text(sw).font(PP.font(11)).foregroundColor(PP.textMid).lineLimit(4)
                        Button(L10n("Fill in the first item")) {
                            if let first = profile?.requirements?.first {
                                mirrorState[first.id] = "have"
                                mirrorText[first.id] = sw
                            }
                        }.font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                    }
                    .padding(10).background(PP.violet.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
                }
                Text(L10n("This direction usually requires these - check to see what you have")).font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                ForEach(profile?.requirements ?? []) { r in
                    requirementCard(r)
                }
                Text(L10n("You don’t have to make up for everything you’re missing—only write down what you really have on your resume")).font(PP.font(10)).foregroundColor(PP.textLow)
                Button { assemble() } label: {
                    Text(busy ? L10n("Assembling materials…") : L10n("The materials are ready and the panel is ready."))
                        .font(PP.font(15, .semibold)).foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 50)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 14)))
                }
                .disabled(busy)
                if let errorText { Text(errorText).font(PP.font(12)).foregroundColor(PP.red) }
            }
            .padding(16)
        }
        .scrollDismissesKeyboard(.interactively)
    }

    private func requirementCard(_ r: Req) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(r.title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
            if let d = r.detail, !d.isEmpty { Text(d).font(PP.font(11)).foregroundColor(PP.textMid) }
            if let m = r.metric, !m.isEmpty { Text(L10n("Look at these:") + m).font(PP.font(10)).foregroundColor(PP.textLow) }
            HStack(spacing: 8) {
                stateChip(r.id, "have", L10n("Relevant"))
                stateChip(r.id, "none", L10n("No"))
                stateChip(r.id, "unsure", L10n("Uncertain"))
            }
            if mirrorState[r.id] == "have" || mirrorState[r.id] == "unsure" {
                TextField(L10n("Just say whatever comes to mind, just one sentence"), text: Binding(
                    get: { mirrorText[r.id] ?? "" },
                    set: { mirrorText[r.id] = $0 }))
                    .font(PP.font(12)).padding(8)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                    .onSubmit { saveMirror(r.id) }
                Text(L10n("If you can't do it now, you can write it down first and make up for it later - mock interviews will help you cash in"))
                    .font(PP.font(10)).foregroundColor(PP.yellow)
            }
        }
        .padding(12)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    private func stateChip(_ rid: String, _ value: String, _ label: String) -> some View {
        Button {
            mirrorState[rid] = value
            saveMirror(rid)
        } label: {
            Text(label).font(PP.font(11, .semibold))
                .foregroundColor(mirrorState[rid] == value ? PP.onAccent : PP.textMid)
                .padding(.horizontal, 12).padding(.vertical, 7)
                .background((mirrorState[rid] == value ? PP.accent : PP.bgCardHi).clipShape(Capsule()))
        }
        .buttonStyle(.plain)
    }

    private func v51Card<C: View>(@ViewBuilder _ c: () -> C) -> some View {
        c().padding(12).frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14)))
    }

    // MARK: API
    private func start() {
        busy = true; errorText = nil
        Task { @MainActor in
            defer { busy = false }
            // r66-qa：入口先走 3 问探询（POST /api/discovery/start）——此前客户端直接调
            // /discovery/match，问答页变成不可达死代码。取到题就进问答；老服务端/无简历
            // 导致 start 失败时才回退到「直接出方向卡」。
            let st: APIResult<DStart> = await app.api.request("POST", "/api/discovery/start", body: [:])
            if case .ok(let b) = st, !b.questions.isEmpty {
                sessionID = b.session_id
                questions = b.questions
                idx = 0
                phase = 1
                return
            }
            let r: APIResult<MatchBox> = await app.api.request("POST", "/api/discovery/match", body: [:])
            switch r {
            case .ok(let b):
                sessionID = b.session_id ?? ""
                directions = b.cards ?? []
                phase = 2
            case .fail(let e): errorText = e.message
            }
        }
    }

    struct MatchBox: Codable { let session_id: String?; let cards: [DD]?; let budget_left: Int?; let budget_exhausted: Bool? }

    private func resolveSelf() {
        guard !selfDirection.trimmingCharacters(in: .whitespaces).isEmpty else { return }
        resolveBusy = true; resolveNote = nil
        Task { @MainActor in
            defer { resolveBusy = false }
            let r: APIResult<[String: AnyCodableValue]> = await app.api.request("POST", "/api/discovery/resolve",
                body: ["session_id": sessionID, "direction": selfDirection])
            if case .fail(let e) = r { errorText = e.message; return }
            // 简化：解析成功即用自填方向进入照镜子；细分方向以文本提示展示
            if case .ok(let d) = r {
                if d["jd_ready"]?.boolValue == true {
                    resolveNote = L10n("Already corresponded to standard positions:") + (d["canonical_role"]?.stringValue ?? selfDirection)
                    selected = DD(title: d["canonical_role"]?.stringValue ?? selfDirection,
                                  typical_roles: [], confidence: nil, evidence: nil, gaps: nil, steps: nil,
                                  match: nil, reasons: nil, default_note: nil)
                    phase = 3
                    loadProfile(direction: selected!.title)
                } else {
                    resolveNote = L10n("This direction is too broad, it is recommended to choose a subdivision:") + (d["sub_directions"]?.arrayText ?? "")
                }
            }
        }
    }

    private func saveAnswer(skip: Bool) {
        guard idx < questions.count else { return }
        busy = true; errorText = nil
        let q = questions[idx]
        let body: [String: Any] = ["session_id": sessionID, "question_id": q.id, "answer": skip ? "" : answer, "skipped": skip]
        Task { @MainActor in
            defer { busy = false }
            let r: APIResult<OkBox> = await app.api.request("POST", "/api/discovery/answer", body: body)
            if case .fail(let e) = r { errorText = e.message; return }
            answers[q.id] = skip ? L10n("[jump over]") : answer
            answer = ""
            if idx < 2 { idx += 1 } else { loadDirections() }
        }
    }

    private func loadDirections() {
        busy = true
        Task { @MainActor in
            defer { busy = false }
            let r: APIResult<DDirs> = await app.api.request("POST", "/api/discovery/directions", body: ["session_id": sessionID])
            switch r {
            case .ok(let b): directions = b.directions; phase = 2
            case .fail(let e): errorText = e.message
            }
        }
    }

    private func deepReview() {
        busy = true
        Task { @MainActor in
            defer { busy = false }
            let r: APIResult<DDirs> = await app.api.request("POST", "/api/discovery/deep", body: ["session_id": sessionID])
            switch r {
            case .ok(let b): directions = b.directions; selected = nil
            case .fail(let e): errorText = e.message
            }
        }
    }

    private func selectDirection() {
        guard let d = selected else { return }
        phase = 3
        loadProfile(direction: d.title)
    }

    private func loadProfile(direction: String) {
        busy = true
        Task { @MainActor in
            defer { busy = false }
            let r: APIResult<RP> = await app.api.request("GET", "/api/role-profile?direction=\(direction.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? "")&tier=mid")
            switch r {
            case .ok(let p): profile = p; sampleWriting = p.sample_writing
            case .fail(let e): errorText = e.message
            }
        }
    }

    private func saveMirror(_ rid: String) {
        let body: [String: Any] = ["session_id": sessionID, "requirement_id": rid,
                                   "state": mirrorState[rid] ?? "unsure", "text": mirrorText[rid] ?? ""]
        Task { @MainActor in
            let _: APIResult<OkBox> = await app.api.request("POST", "/api/discovery/mirror-input", body: body)
            savedCount = min((profile?.requirements?.count ?? 0), savedCount + 1)
        }
    }

    private func assemble() {
        busy = true; errorText = nil
        Task { @MainActor in
            defer { busy = false }
            // v5.1 walkthrough fix：先落库当前所有照镜子输入，再组装 manifest
            for r in (profile?.requirements ?? []) where mirrorState[r.id] != nil {
                let mb: [String: Any] = ["session_id": sessionID, "requirement_id": r.id,
                                         "state": mirrorState[r.id] ?? "unsure", "text": mirrorText[r.id] ?? ""]
                let _: APIResult<OkBox> = await app.api.request("POST", "/api/discovery/mirror-input", body: mb)
            }
            let body: [String: Any] = ["session_id": sessionID, "direction": selected?.title ?? ""]
            let r: APIResult<AssembleBox> = await app.api.request("POST", "/api/discovery/assemble", body: body)
            guard case .ok(let box) = r else {
                if case .fail(let e) = r { errorText = e.message }
                return
            }
            var start: [String: Any] = ["mode": "resume_only",
                                        "resume_text": box.resume_text ?? "",
                                        "positions": [box.position ?? selected?.title ?? L10n("Product manager")]]
            if let m = box.manifest { start["manifest"] = m }
            let d: APIResult<[String: AnyCodableValue]> = await app.api.request("POST", "/api/deepdig/start", body: start)
            if case .fail(let e) = d { errorText = e.message; return }
            app.pendingTab = .start
            goLive = true
        }
    }
}

// 宽松 JSON 值，避免 deepdig start 回包结构变化导致解码失败（只判断请求成败）
extension AnyCodableValue {
    var stringValue: String? { if case .string(let v) = self { return v }; return nil }
    var boolValue: Bool? { if case .bool(let v) = self { return v }; return nil }
    var arrayText: String {
        if case .array(let a) = self { return a.compactMap { $0.objectValue?["title"]?.stringValue }.joined(separator: L10nPunct.list) }
        return ""
    }
    var objectValue: [String: AnyCodableValue]? { if case .object(let v) = self { return v }; return nil }
}

enum AnyCodableValue: Codable {
    case string(String), number(Double), bool(Bool), object([String: AnyCodableValue]), array([AnyCodableValue]), null
    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let v = try? c.decode(String.self) { self = .string(v) }
        else if let v = try? c.decode(Double.self) { self = .number(v) }
        else if let v = try? c.decode(Bool.self) { self = .bool(v) }
        else if let v = try? c.decode([String: AnyCodableValue].self) { self = .object(v) }
        else { self = .array((try? c.decode([AnyCodableValue].self)) ?? []) }
    }
    func encode(to encoder: Encoder) throws {}
}
