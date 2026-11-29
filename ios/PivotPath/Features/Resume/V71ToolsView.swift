// V71ToolsView.swift — v7.1 工具：岗位对齐（light）、方向探索、简历体检。
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

struct V71ToolsView: View {
    var body: some View {
        ScrollView {
            VStack(spacing: 12) {
                NavigationLink { VariantV71View() } label: {
                    // 不在前端写价格：实际价/额度由 /api/paywall/config 与会员页下发。
                    toolCard(icon: "target", title: L10n("Position Alignment · JD Customization"), sub: L10n("Price at current configuration · Align target JD with same truth"))
                }.buttonStyle(.plain)
                NavigationLink { DirectionV71View() } label: {
                    toolCard(icon: "safari", title: L10n("Direction exploration"), sub: L10n("3–5 verifiable directions + resume evidence + gaps"))
                }.buttonStyle(.plain)
                NavigationLink { DiagnosticV71View() } label: {
                    toolCard(icon: "stethoscope", title: L10n("Resume check"), sub: L10n("Only diagnosis, no modification · Standard/Brag 1 time per month"))
                }.buttonStyle(.plain)
                NavigationLink { BragDigestView() } label: {
                    toolCard(icon: "wand.and.stars", title: L10n("Organize into resume · Brag material organization"),
                             sub: L10n("Digest 30 brag notes into one summary · Pick up to 15 to merge into a review"))
                }.buttonStyle(.plain)
                NavigationLink { BragLedgerView() } label: {
                    toolCard(icon: "book.closed", title: L10n("Growth Ledger · Brag Ledger"), sub: L10n("Experience/weekly summary/growth actions · All from real records"))
                }.buttonStyle(.plain)
                Text(L10n("The core content is in English (US market); the interface is temporarily in Chinese."))
                    .font(.system(size: 11)).foregroundColor(PP.textLow).padding(.top, 6)
            }.padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("v7.1 tools"))
    }

    private func toolCard(icon: String, title: String, sub: String) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon).font(.system(size: 20)).foregroundColor(PP.accentText)
                .frame(width: 42, height: 42).background(PP.accentSoft).clipShape(RoundedRectangle(cornerRadius: 12))
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                Text(sub).font(.system(size: 11)).foregroundColor(PP.textMid)
            }
            Spacer()
            Image(systemName: "chevron.right").foregroundColor(PP.textLow)
        }
        .padding(14).frame(maxWidth: .infinity).background(PP.bgCard).clipShape(RoundedRectangle(cornerRadius: 16))
    }
}

// MARK: - 岗位对齐（standard 选主简历版本 / light 粘贴；P0-E）
struct VariantV71View: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) private var showPaywall
    @Environment(\.openURL) private var openURL

    @State private var text = ""
    @State private var jd = ""
    @State private var company = ""
    @State private var history: [V71HistoryVersion] = []
    @State private var historyLoaded = false
    @State private var selectedHistoryID = ""
    @State private var mode = "light"       // standard | light
    @State private var variant: V71Variant?
    @State private var id = ""
    @State private var busy = false
    @State private var error: String?
    @State private var task: Task<Void, Never>?

    /// r21：从岗位详情进入时预填 JD / 公司（不自动提交、不写简历；用户仍可编辑）。
    /// r22：可指定已匹配的深度评审版本；生成完可直接打开官网投递。
    var preferredHistoryID: String = ""
    var applyURL: String = ""
    var jobTitle: String = ""
    init(prefilledJD: String = "", prefilledCompany: String = "",
         preferredHistoryID: String = "", applyURL: String = "", jobTitle: String = "") {
        _jd = State(initialValue: prefilledJD)
        _company = State(initialValue: prefilledCompany)
        self.preferredHistoryID = preferredHistoryID
        self.applyURL = applyURL
        self.jobTitle = jobTitle
    }

    private var tier: String { app.paywall?.v71_tier ?? "free" }
    private var isStandard: Bool { tier == "standard" }
    /// r53：不再让用户理解 Standard/Lightweight 两套模式——有 master 走 standard，否则 light。
    private var effectiveMode: String { (isStandard && hasMasters) ? "standard" : "light" }
    private var isBrag: Bool { tier == "brag" }
    private var masters: [V71HistoryVersion] {
        history.filter { $0.isMasterLike }
    }
    private var hasMasters: Bool { !masters.isEmpty }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let error { Text(error).font(.system(size: 12)).foregroundColor(PP.red) }
                if variant == nil {
                    if tier == "free" {
                        upgradeCard(L10n("Position Alignment belongs to Brag / Standard Membership"),
                                    L10n("Brag performs light alignment once a month; standard 10 times a month, and optional main resume version for full alignment."))
                    } else {
                        modeCard
                        if effectiveMode == "standard" {
                            versionPicker
                            editor(L10n("Original JD *"), $jd, 120)
                            editor(L10n("Company (optional)"), $company, 44)
                            Button { start() } label: {
                                PPPrimaryButton(title: busy ? L10n("Generating variant…") : L10n("Generate variant resume"))
                            }
                            .disabled(busy || jd.isEmpty || selectedHistoryID.isEmpty || !historyLoaded)
                        } else {
                            editor(L10n("Original resume text (lightweight alignment)"), $text, 200)
                            editor(L10n("Original JD *"), $jd, 120)
                            editor(L10n("Company (optional)"), $company, 44)
                            Button { start() } label: {
                                PPPrimaryButton(title: busy ? L10n("Generating variant…") : L10n("Generate variant resume"))
                            }
                            .disabled(busy || text.count < 50 || jd.isEmpty)
                        }
                    }
                } else if let v = variant {
                    V71Card {
                        Text(v.status == "done" ? L10n("Alignment completed") : L10n("Aligning…")).font(.system(size: 16, weight: .bold)).foregroundColor(PP.textHi)
                        Text(v.mode == "standard" ? L10n("Complete alignment · Based on the main resume version (no re-running P1)") : L10n("Lightweight alignment · Paste text"))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                        if let err = v.error, !err.isEmpty { Text(err).font(.system(size: 12)).foregroundColor(PP.red) }
                        ForEach(Array((v.changes_summary ?? []).enumerated()), id: \.offset) { _, c in
                            Text("· " + c).font(.system(size: 12)).foregroundColor(PP.textMid)
                        }
                    }
                    if let t = v.full_text, !t.isEmpty {
                        V71Card {
                            Text(L10n("Aligned resume")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                            Text(t).font(.system(size: 12)).foregroundColor(PP.textHi).textSelection(.enabled)
                            Button(L10n("Copy full text")) { UIPasteboard.general.string = t }.buttonStyle(.bordered)
                        }
                    }
                    if v.status == "done" {
                        Text(L10n("The complete alignment will be written into the resume version line (variation source), which can be viewed/exported by changing the template in the \"Resume\" tab."))
                            .font(.system(size: 10)).foregroundColor(PP.textLow)
                        if !applyURL.isEmpty {
                            Button {
                                if let u = URL(string: applyURL) { openURL(u) }
                            } label: {
                                HStack(spacing: 5) {
                                    Image(systemName: "paperplane.fill")
                                    Text(L10n("Apply on the company site in one tap"))
                                }
                                .font(.system(size: 13, weight: .semibold))
                                .foregroundColor(PP.onAccent)
                                .frame(maxWidth: .infinity).frame(height: 42)
                                .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 11)))
                            }
                            .buttonStyle(.plain)
                            Text(L10n("Applications happen on the company's website; NoteToOffer doesn't apply for you."))
                                .font(.system(size: 9)).foregroundColor(PP.textLow)
                        }
                    }
                    Button(L10n("Align it again")) { variant = nil; id = "" }.buttonStyle(.bordered)
                }
            }.padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Position alignment"))
        .task {
            await app.loadPaywall()
            await loadHistory()
        }
        .onDisappear { task?.cancel() }
    }

    // MARK: 模式/版本选择

    private var modeCard: some View {
        V71Card {
            Text(L10n("Alignment")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
            Text(L10n("Generate a role variant; it is saved as a Variant and never overwrites the master."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            if hasMasters && isBrag {
                Text(L10n("You have {0} master resume versions available; full alignment is available for Standard membership, Brag is available for lightweight alignment.", masters.count))
                    .font(.system(size: 11)).foregroundColor(PP.textMid)
                Button(L10n("Upgrade to standard membership")) {
                    showPaywall.wrappedValue = PaywallContext(reason: .generic)
                }.font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
            } else if !hasMasters {
                Text(L10n("There is no main resume yet: use lightweight alignment first; after completing the main resume review and generation, version selection and full alignment will appear here."))
                    .font(.system(size: 11)).foregroundColor(PP.textMid)
            }
            if isBrag {
                Text(L10n("Brag light alignments are available once a month; full alignments are available to standard members."))
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
            }
        }
    }

    private var versionPicker: some View {
        V71Card {
            Text(L10n("Select main resume version")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
            if masters.isEmpty {
                Text(L10n("No master resume version available; switch to lightweight alignment."))
                    .font(.system(size: 11)).foregroundColor(PP.yellow)
            } else {
                ForEach(history.prefix(8)) { v in
                    Button {
                        selectedHistoryID = v.id
                    } label: {
                        HStack(alignment: .top, spacing: 8) {
                            Image(systemName: selectedHistoryID == v.id ? "checkmark.circle.fill" : "circle")
                                .foregroundColor(selectedHistoryID == v.id ? PP.accentText : PP.textLow)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(v.shortLabel).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                                if let p = v.position, !p.isEmpty {
                                    Text(p).font(.system(size: 10)).foregroundColor(PP.textLow)
                                }
                            }
                            Spacer()
                            if v.is_master == true {
                                Text(L10n("Master")).font(.system(size: 9, weight: .bold)).foregroundColor(PP.green)
                            } else if v.source == "variant" {
                                // r53：变体显式标记 standard/light
                                Text(v.variant_mode == "standard" ? L10n("Variant · standard") : L10n("Variant · light"))
                                    .font(.system(size: 9, weight: .semibold))
                                    .foregroundColor(PP.accentText)
                                    .padding(.horizontal, 5).padding(.vertical, 1)
                                    .background(PP.accent.opacity(0.12).clipShape(Capsule()))
                            }
                        }
                        .padding(7)
                        .background((selectedHistoryID == v.id ? PP.accentSoft : PP.bgCardHi)
                            .clipShape(RoundedRectangle(cornerRadius: 8)))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private func upgradeCard(_ title: String, _ sub: String) -> some View {
        V71Card {
            Text(title).font(.system(size: 16, weight: .bold)).foregroundColor(PP.textHi)
            Text(sub).font(.system(size: 12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Button(L10n("View members")) {
                showPaywall.wrappedValue = PaywallContext(reason: .generic)
            }.buttonStyle(.borderedProminent).tint(PP.accentText)
        }
    }

    // MARK: 网络

    private func loadHistory() async {
        let r = await V71API.shared.history()
        await MainActor.run {
            historyLoaded = true
            if case .ok(let box) = r {
                history = box.versions ?? []
                if selectedHistoryID.isEmpty {
                    if !preferredHistoryID.isEmpty, history.contains(where: { $0.id == preferredHistoryID }) {
                        selectedHistoryID = preferredHistoryID
                        mode = effectiveMode
                    } else {
                        selectedHistoryID = masters.first?.id ?? history.first?.id ?? ""
                    }
                }
                if isStandard && !masters.isEmpty { mode = "standard" }
            }
        }
    }

    private func start() {
        guard jd.trimmingCharacters(in: .whitespacesAndNewlines).count >= 1 else {
            error = L10n("Please fill in JD original text"); return
        }
        // r53：UI 只有一个入口，模式由 effectiveMode 决定（有 master+standard=standard，否则 light）。
        let useStandard = effectiveMode == "standard" && !selectedHistoryID.isEmpty
        if !useStandard && text.trimmingCharacters(in: .whitespacesAndNewlines).count < 50 {
            error = L10n("Lightweight alignment requires pasting resume text (≥50 words)"); return
        }
        busy = true; error = nil
        Task {
            let sourceText = useStandard
                ? (history.first(where: { $0.id == selectedHistoryID })?.full_text ?? "")
                : text
            let outputLanguage = sourceText.unicodeScalars.contains(where: { (0x4E00...0x9FFF).contains($0.value) }) ? "zh" : "en"
            let r = await V71API.shared.createVariant(
                mode: useStandard ? "standard" : "light",
                historyID: useStandard ? selectedHistoryID : "",
                resumeText: useStandard ? "" : text,
                jd: jd, company: company, position: jobTitle, language: outputLanguage)
            await MainActor.run {
                busy = false
                switch r {
                case .ok(let s): id = s.variant_id; poll()
                case .fail(let e): error = e.message
                }
            }
        }
    }
    private func poll() {
        task?.cancel()
        task = Task {
            for _ in 0..<60 {
                try? await Task.sleep(nanoseconds: 4_000_000_000)
                if Task.isCancelled { return }
                let r = await V71API.shared.variant(id: id)
                if case .ok(let v) = r {
                    await MainActor.run { variant = v }
                    if v.status == "done" || v.status == "failed" { return }
                }
            }
        }
    }
}

// MARK: - 方向探索
struct DirectionV71View: View {
    @EnvironmentObject private var app: AppState
    @State private var text = ""
    @State private var context = ""
    @State private var box: V71DirectionBox?
    @State private var id = ""
    @State private var busy = false
    @State private var error: String?
    @State private var task: Task<Void, Never>?
    // r66：首页移除额度提醒后，方向探索首屏显示本月方向额度（现有 /api/paywall/config）。
    @State private var quotaLine: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let error { Text(error).font(.system(size: 12)).foregroundColor(PP.red) }
                if box == nil {
                    if let quotaLine {
                        HStack(spacing: 6) {
                            Image(systemName: "info.circle")
                                .font(.system(size: 12))
                                .foregroundColor(PP.textLow)
                            Text(quotaLine)
                                .font(.system(size: 13))
                                .foregroundColor(PP.textMid)
                            Spacer(minLength: 0)
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                        .accessibilityIdentifier("direction.quota")
                    }
                    editor(L10n("Original resume *"), $text, 200)
                    editor(L10n("Target/Context (optional)"), $context, 80)
                    Button { start() } label: { PPPrimaryButton(title: busy ? L10n("Analyzing…") : L10n("Explore directions")) }
                        .disabled(busy || text.count < 50)
                } else if let b = box {
                    if b.status != "done" {
                        V71Card { ProgressView().tint(PP.accentText); Text(L10n("Analyzing direction...")).foregroundColor(PP.textMid) }
                    }
                    ForEach(b.output?.directions ?? []) { d in
                        V71Card {
                            HStack {
                                Text(d.title).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                                Spacer()
                                Text("\(Int(d.match ?? 0))%").foregroundColor(PP.accentText).font(.system(size: 13, weight: .bold))
                            }
                            if let why = d.why { Text(why).font(.system(size: 12)).foregroundColor(PP.textMid) }
                            if let ev = d.evidence, !ev.isEmpty {
                                Text(L10n("Evidence")).font(.system(size: 11, weight: .bold)).foregroundColor(PP.green)
                                ForEach(ev, id: \.self) { Text("· " + $0).font(.system(size: 11)).foregroundColor(PP.textMid) }
                            }
                            if let gaps = d.gaps, !gaps.isEmpty {
                                Text(L10n("Gap")).font(.system(size: 11, weight: .bold)).foregroundColor(PP.yellow)
                                ForEach(gaps, id: \.self) { Text("· " + $0).font(.system(size: 11)).foregroundColor(PP.textMid) }
                            }
                            if let kw = d.keywords, !kw.isEmpty {
                                Text(kw.joined(separator: " · ")).font(.system(size: 11)).foregroundColor(PP.accentText)
                            }
                        }
                    }
                    Button(L10n("Explore again")) { box = nil; id = "" }.buttonStyle(.bordered)
                }
            }.padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Direction exploration"))
        .task { await loadQuotaHint() }
        .onDisappear { task?.cancel() }
    }

    /// 现有数据：paywall config 的 v71_skus[].includes → 方向探索 N 次/月（不新增接口）。
    @MainActor
    private func loadQuotaHint() async {
        // 先确保 tier 已加载（直接深链进入时 paywall 可能还没到），再用现有 config 解析方向额度。
        _ = await app.loadPaywall(timeout: 6, lane: .optional)
        var tier = currentTier
        let statusResult: APIResult<V71HomeStatus> = await app.api.request("GET", "/api/home/status",
                                                                          timeout: 6, lane: .optional)
        if case .ok(let s) = statusResult, let t = s.tier?.lowercased(), !t.isEmpty { tier = t }
        let r: APIResult<V71HomePaywallConfig> = await app.api.request("GET", "/api/paywall/config",
                                                                       timeout: 6, lane: .optional)
        guard case .ok(let c) = r else { return }
        let limits = V71HomePlanLimits.from(skus: c.v71_skus, tier: tier)
        if let n = limits.direction {
            quotaLine = L10n("Direction exploration · {0} this month", n)
        }
    }

    private var currentTier: String {
        if let t = app.paywall?.v71_tier?.lowercased(), !t.isEmpty { return t }
        switch app.tier {
        case "pro": return "standard"
        case "basic": return "brag"
        default: return app.tier.lowercased()
        }
    }
    private func start() {
        busy = true; error = nil
        Task {
            let r = await V71API.shared.exploreDirections(resumeText: text, context: context, language: "en")
            await MainActor.run {
                busy = false
                switch r {
                case .ok(let s): id = s.direction_id; poll()
                case .fail(let e): error = e.message
                }
            }
        }
    }
    private func poll() {
        task?.cancel()
        task = Task {
            for _ in 0..<60 {
                try? await Task.sleep(nanoseconds: 4_000_000_000)
                if Task.isCancelled { return }
                let r = await V71API.shared.direction(id: id)
                if case .ok(let b) = r {
                    await MainActor.run { box = b }
                    if b.status == "done" || b.status == "failed" { return }
                }
            }
        }
    }
}

// MARK: - 简历体检
struct DiagnosticV71View: View {
    @State private var text = ""
    @State private var role = "Backend Engineer"
    @State private var review: V71Review?
    @State private var id = ""
    @State private var busy = false
    @State private var error: String?
    @State private var task: Task<Void, Never>?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let error { Text(error).font(.system(size: 12)).foregroundColor(PP.red) }
                if review == nil {
                    editor(L10n("Original resume *"), $text, 200)
                    editor(L10n("Target role *"), $role, 44)
                    Button { start() } label: { PPPrimaryButton(title: busy ? L10n("Under resume check...") : L10n("Start resume check (no modification)")) }
                        .disabled(busy || text.count < 50 || role.isEmpty)
                } else if let r = review {
                    if r.status != "done" {
                        V71Card { ProgressView().tint(PP.accentText); Text(L10n("Undergoing resume check...")).foregroundColor(PP.textMid) }
                    }
                    if let sc = r.scorecard {
                        V71Card {
                            HStack { Text(L10n("Raw score")).foregroundColor(PP.textMid); Spacer(); Text(String(format: "%.1f", sc.original_overall ?? 0)).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi) }
                            if let s = sc.overall_delta { Text(L10n("Estimated +{0} after editing", String(format: "%.1f", s))).font(.system(size: 12)).foregroundColor(PP.green) }
                        }
                    }
                    ForEach(r.findings ?? []) { f in
                        V71Card {
                            Text(f.priority ?? "").font(.system(size: 10, weight: .bold)).foregroundColor(PP.red)
                            Text(f.title ?? "").font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                            if let e = f.explanation { Text(e).font(.system(size: 12)).foregroundColor(PP.textMid) }
                            if let rec = f.recommendation { Text(L10n("Suggestion:") + rec).font(.system(size: 11)).foregroundColor(PP.green) }
                        }
                    }
                    Button(L10n("Do it again")) { review = nil; id = "" }.buttonStyle(.bordered)
                }
            }.padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Resume check"))
        .onDisappear { task?.cancel() }
    }
    private func start() {
        busy = true; error = nil
        Task {
            let snap = await V71API.shared.createSnapshot(text: text)
            guard case .ok(let sn) = snap else {
                await MainActor.run { busy = false; if case .fail(let e) = snap { error = e.message } }
                return
            }
            let r = await V71API.shared.createDiagnostic(snapshotID: sn.snapshot_id, role: role, company: "", jd: "", context: "", language: "en")
            await MainActor.run {
                busy = false
                switch r {
                case .ok(let s): id = s.review_id ?? ""; if id.isEmpty { error = L10n("The server didn't return a check id."); return }; poll()
                case .fail(let e): error = e.message
                }
            }
        }
    }
    private func poll() {
        task?.cancel()
        task = Task {
            for _ in 0..<80 {
                try? await Task.sleep(nanoseconds: 6_000_000_000)
                if Task.isCancelled { return }
                let r = await V71API.shared.diagnostic(id: id)
                if case .ok(let rev) = r {
                    await MainActor.run { review = rev }
                    if rev.status == "done" || rev.status == "failed" { return }
                }
            }
        }
    }
}

private func editor(_ label: String, _ binding: Binding<String>, _ height: CGFloat) -> some View {
    VStack(alignment: .leading, spacing: 4) {
        Text(label).font(.system(size: 12)).foregroundColor(PP.textMid)
        TextEditor(text: binding).scrollContentBackground(.hidden).foregroundColor(PP.textHi).frame(height: height).padding(6)
            .background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 10))
    }
}
