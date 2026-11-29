// ReviewDrillView.swift — v5.0 W2-05（P50-04 / FR-50-24/25）：深挖编辑下钻页。
//
// 【区块】①角色筛选器行（AI 筛选官 disabled + 四评审头像胶囊可复选——点选过滤卡片并默认编辑模式）
// ②八维雷达双图（改以前快照 vs 预计改后客户端估算——FR-50-25，未确认标「预计」）
// ③编辑模块卡片流（P50-09 宿主——EditCardsFlowView）④底部「确认修改，生成简历」（≥1 张进场可用）
//
// 数据：GET /api/review/report/{id}（stage1+stage2）；确认 POST .../confirm {adoptions} →
// 落新版本（origin=review_edit）→ P50-05 方向页（ReviewDirectionView）。
// 段二流式进场（FR-50-21）：stage2 未就绪时轮询（2s×60），进场后已进场卡可操作。
import SwiftUI

struct ReviewDrillView: View {
    let reportID: String
    var resumeDigID: String? = nil   // 段一锚（雷达「改以前」分数兜底）

    @EnvironmentObject var app: AppState
    @State private var stage1: Stage1?
    @State private var session: EditSession?
    @State private var stage2Status = "pending"
    @State private var selectedRoles: Set<String> = []
    @State private var fullText = ""
    @State private var goDirection = false
    @State private var confirmedVersionID: String?
    @State private var confirmBusy = false
    @State private var errorText: String?
    @State private var pollTask: Task<Void, Never>?
    @State private var loadFailed = false // v5.0 hotfix：加载失败可见化（此前只设 errorText 不渲染不重试 → 无限转圈）

    // 角色筛选器（FR-50-24：AI 筛选官不可选；角色可复选；点选过滤卡片）
    private let filterRoles = [L10n("AI screener"), L10n("HR manager"), L10n("Technical aspect"), L10n("Hiring manager"), L10n("Executive")]

    var body: some View {
        Group {
            if let session {
                content(session)
            } else {
                VStack(spacing: 10) {
                    ProgressView()
                    Text(stage2Status == "pending" || stage2Status == "streaming"
                         ? L10n("The modification suggestions are being refined...")
                         : (stage2Status == "failed" ? L10n("Recommendation generation failed - try again later and the first paragraph report will be fully available.")
                            : (stage2Status == "timeout" ? L10n("It takes a long time to generate - the report has been retained and can be reentered later.")
                               : L10n("Load review report…"))))
                        .font(PP.font(13)).foregroundColor(PP.textLow)
                    // v5.0 hotfix（2026-11-08 真机走查）：锁屏解锁后 Wi-Fi 重连窗口内首请求失败 →
                    // errorText 从不渲染、无重试 → 「修改建议正在细化」无限转圈。错误可见 + 重试出口。
                    if let errorText {
                        Text(errorText)
                            .font(PP.font(12)).foregroundColor(PP.red)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal, 24)
                    }
                    if loadFailed {
                        Button(L10n("Retry")) {
                            loadFailed = false
                            errorText = nil
                            stage2Status = "pending"
                            pollTask = Task { await load() }
                        }
                        .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(PP.bg.ignoresSafeArea())
            }
        }
        .navigationTitle(L10n("Panel · Restoration")).navigationBarTitleDisplayMode(.inline)
        .background(PP.bg.ignoresSafeArea())
        .task { await load() }
        .onDisappear { pollTask?.cancel() }
        .navigationDestination(isPresented: $goDirection) {
            if let v = confirmedVersionID {
                ReviewDirectionView(versionID: v, reportID: reportID)
            }
        }
    }

    @ViewBuilder
    private func content(_ session: EditSession) -> some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    roleFilterRow
                    radarDual(session)
                    EditCardsFlowView(session: session, fullText: fullText)
                }
                .padding(.vertical, 10)
            }
            confirmBar(session)
        }
    }

    // MARK: ① 角色筛选器（AI 位 disabled + 复选过滤）
    private var roleFilterRow: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                roleChip(L10n("AI screener"), disabled: true, note: L10n("Keyword optimization"))
                ForEach(filterRoles.dropFirst(), id: \.self) { r in
                    roleChip(r, disabled: false, note: nil)
                }
                if !selectedRoles.isEmpty {
                    Button(L10n("Clear")) { selectedRoles = [] }
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                }
            }
            .padding(.horizontal, 16)
        }
    }
    private func roleChip(_ name: String, disabled: Bool, note: String?) -> some View {
        let selected = selectedRoles.contains(name)
        return Button {
            guard !disabled else { return }
            if selected { selectedRoles.remove(name) } else { selectedRoles.insert(name) }
        } label: {
            VStack(spacing: 1) {
                Text(name).font(PP.font(12, selected ? .bold : .regular))
                if let n = note { Text(n).font(PP.font(9)).foregroundColor(PP.textLow) }
            }
            .padding(.horizontal, 12).padding(.vertical, 6)
            .background(RoundedRectangle(cornerRadius: 16)
                .fill(selected ? PP.accent.opacity(0.18) : PP.bgCardHi))
            .foregroundColor(disabled ? PP.textLow : (selected ? PP.accentText : PP.textMid))
            .overlay(RoundedRectangle(cornerRadius: 16).stroke(disabled ? Color.clear : (selected ? PP.accent : Color.clear), lineWidth: 1.2))
            .opacity(disabled ? 0.55 : 1)
        }
        .buttonStyle(.plain)
    }
    private func visibleCards(_ session: EditSession) -> [ReviewCard] {
        guard !selectedRoles.isEmpty else { return session.cards }
        return session.cards.filter { c in (c.advisors ?? []).contains(where: selectedRoles.contains) }
    }

    // MARK: ② 八维雷达双图（改以前 = 段一快照分；预计改后 = 客户端估算口径——FR-50-25）
    private func radarDual(_ session: EditSession) -> some View {
        let before = radarDims(base: session.baseScore)
        let after = radarDims(base: session.estimatedScore, projected: true)
        return HStack(spacing: 10) {
            radarCard(L10n("Eight-dimensional matching radar chart and total score (before change)"), dims: before, score: session.baseScore, projected: false)
            radarCard(L10n("Eight-dimensional matching radar chart and total score (expected to be revised later)"), dims: after,
                      score: session.estimatedScore, projected: true)
        }
        .padding(.horizontal, 16)
    }
    /// 雷达维度估算：总分 → 按八维权重拆分（客户端估算口径；真分维度数据在段一 score_cards——W7 走查以段一为源，此处预演口径）
    private func radarDims(base: Double, projected: Bool = false) -> [(String, Double)] {
        let dims = ["summary", "skills", "experience", "projects", "education", "certifications", "languages", "keywords"]
        let w: [String: Double] = ["summary": 0.10, "skills": 0.12, "experience": 0.18, "projects": 0.10,
                                   "education": 0.10, "certifications": 0.10, "languages": 0.10, "keywords": 0.20]
        // 已采纳卡的维度增益加到对应维（预计改后——未确认标「预计」）
        var gains: [String: Double] = [:]
        if projected {
            for c in session?.adoptedCards ?? [] {
                for (k, v) in (c.gains ?? [:]) { gains[k, default: 0] += v }
            }
        }
        return dims.map { d in
            let g = (gains[d] ?? 0) * 2.2
            return (d, min(100, base * (w[d] ?? 0.1) * 10 + g))
        }
    }
    private func radarCard(_ title: String, dims: [(String, Double)], score: Double, projected: Bool) -> some View {
        VStack(spacing: 6) {
            Text(title).font(PP.font(10, .semibold)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center).lineLimit(2)
            RadarShape(values: dims.map(\.1)).stroke(PP.accent.opacity(projected ? 0.6 : 1), lineWidth: 1.5)
                .background(RadarShape(values: dims.map(\.1)).fill(PP.accent.opacity(projected ? 0.08 : 0.14)))
                .frame(width: 120, height: 120)
            HStack(spacing: 3) {
                Text("\(Int(score))").font(PP.font(16, .bold)).foregroundColor(projected ? PP.accentText : PP.textHi)
                if projected { Text(L10n("After")).font(PP.font(10)).foregroundColor(PP.accentText) }
            }
        }
        .frame(maxWidth: .infinity)
        .padding(10)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: ③ 底部「确认修改，生成简历」（≥1 张进场即可用；0 采纳=原样定稿——P50-04 验收两态）
    private func confirmBar(_ session: EditSession) -> some View {
        VStack(spacing: 6) {
            if let e = errorText {
                Text(e).font(PP.font(11)).foregroundColor(PP.red).frame(maxWidth: .infinity, alignment: .leading)
            }
            Button {
                confirm(session)
            } label: {
                HStack {
                    if confirmBusy { ProgressView().tint(PP.onAccent) }
                    Text(confirmBusy ? L10n("Published...") : L10n("Confirm changes and generate resume")) // 逐字件（06 §4）
                }
                .frame(maxWidth: .infinity)
                .frame(height: 50)
                .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 15)))
                .foregroundColor(PP.onAccent)
            }
            .disabled(confirmBusy)
            Text(L10n("Adopt {0}/{1} · Generate a new version after decommissioning, and link the page to the file", session.adoptedCount, session.cards.count))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .padding(.horizontal, 16).padding(.vertical, 10)
        .background(PP.bgCard.opacity(0.6))
    }
    private func confirm(_ session: EditSession) {
        confirmBusy = true
        errorText = nil
        Task { @MainActor in
            defer { confirmBusy = false }
            struct ConfirmBox: Codable {
                let version_id: String
                let scores: ScoresBox
                let score_source: String
                let adopted: Int
                let total: Int
                struct ScoresBox: Codable { let resume: Double; let ability: Double? }
            }
            let adoptions = session.adoptedCards.map { c -> [String: String] in
                ["card_id": c.id,
                 "metric_value": session.decision(of: c.id)?.metricValue ?? ""]
            }
            let r: APIResult<ConfirmBox> = await app.api.request(
                "POST", "/api/review/report/\(reportID)/confirm", body: ["adoptions": adoptions])
            switch r {
            case .ok(let b):
                confirmedVersionID = b.version_id
                goDirection = true
            case .fail(let e):
                errorText = e.message
            }
        }
    }

    // MARK: 装载 + 段二流式轮询
    private func load() async {
        struct ReportBox: Codable {
            let stage1: Stage1?
            let stage2: Stage2Payload?
            let stage2_status: String
        }

        // v5.0 hotfix：首请求失败自动重试 3 次（锁屏解锁 Wi-Fi 重连窗口 ~10-20s 内请求必败），
        // 全败才落「重试」按钮出口——不再无限转圈
        var r: APIResult<ReportBox>?
        for attempt in 0..<3 {
            r = await app.api.request("GET", "/api/review/report/\(reportID)")
            if case .ok = r { break }
            if attempt < 2 { try? await Task.sleep(nanoseconds: 2_000_000_000) }
        }
        guard case .ok(let b) = r else {
            if case .fail(let e) = r { errorText = e.message.isEmpty ? L10n("Unable to connect to the server, please check the network and try again") : e.message }
            else { errorText = L10n("Unable to connect to the server, please check the network and try again") }
            loadFailed = true
            return
        }
        stage1 = b.stage1
        stage2Status = b.stage2_status
        // v5.0.3 死锁修复（2026-11-08 实机走查）：baseResumeText 原实现用 DispatchSemaphore
        // 在 MainActor 上同步等待一个 @MainActor Task → 主线程自锁，后续 session/轮询永远不执行，
        // UI 永久停在「修改建议正在细化……」。改为 async/await。
        fullText = await baseResumeText()
        let base = b.stage1?.scores?.resume ?? 60
        let profile = b.stage1?.profile ?? "mid"
        if let cards = b.stage2?.cards, b.stage2_status == "ready" {
            session = EditSession(reportID: reportID, cards: cards,
                                  overflowCount: b.stage2?.more_count ?? 0,
                                  baseScore: base, profile: profile,
                                  strength: b.stage2?.strength ?? "standard",
                                  draftText: b.stage2?.draft_text ?? "")
            persistProfile(profile)
        } else if b.stage2_status == "pending" || b.stage2_status == "streaming" {
            pollTask = Task { @MainActor in
                for i in 0..<60 {
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                    if Task.isCancelled { return }
                    let rr: APIResult<ReportBox> = await app.api.request("GET", "/api/review/report/\(reportID)")
                    if case .ok(let rb) = rr, rb.stage2_status == "ready", let cards = rb.stage2?.cards {
                        self.session = EditSession(reportID: reportID, cards: cards,
                                                   overflowCount: rb.stage2?.more_count ?? 0,
                                                   baseScore: base, profile: profile,
                                  strength: b.stage2?.strength ?? "standard",
                                  draftText: b.stage2?.draft_text ?? "")
                        persistProfile(profile)
                        return
                    }
                    if case .ok(let rb) = rr, rb.stage2_status == "failed" {
                        stage2Status = "failed"
                        return
                    }
                    // v5.0 hotfix：轮询超时给出口（此前 120s 后静默停在转圈）
                    if i == 59 {
                        stage2Status = "timeout"
                        errorText = L10n("It is recommended that the generation time is long - the report has been retained and can be viewed by re-entering later.")
                    }
                }
            }
        }
    }
    /// 资历画像持久化（P50-21 货架排序信号——FR-50-103）
    private func persistProfile(_ p: String) {
        UserDefaults.standard.set(p, forKey: "pp.profile")
    }
    /// 底稿全文（全文预览模式数据源）：state 端点 inputs.resume_text（用户原始简历——零泄漏口径内回传）
    /// v5.0.3：async 化，禁止在 MainActor 上同步等待（原 DispatchSemaphore 自锁）。
    private func baseResumeText() async -> String {
        struct StBox: Codable { let inputs: Inputs?; struct Inputs: Codable { let resume_text: String? } }
        let r: APIResult<StBox> = await app.api.request("GET", "/api/deepdig/state")
        if case .ok(let b) = r { return b.inputs?.resume_text ?? "" }
        return ""
    }
}

// MARK: - stage1/stage2 载荷（文件作用域——@State 引用）

struct Stage1: Codable {
    struct Dir: Codable { let title: String?; let match_score: Double?; let primary: Bool? }
    struct FB: Codable { let role: String?; let type: String?; let content: String? }
    let scores: Scores?
    let directions: [Dir]?
    let role_feedback: [FB]?
    let degrade: String?
    let profile: String?
    struct Scores: Codable { let resume: Double?; let ability: Double? }
}
struct Stage2Payload: Codable { let cards: [ReviewCard]?; let more_count: Int?; let strength: String?; let draft_text: String? }

// MARK: - 雷达图形（八维——SwiftUI Path 直绘；仅预演口径展示用）

struct RadarShape: Shape {
    let values: [Double]
    func path(in rect: CGRect) -> Path {
        var p = Path()
        let c = CGPoint(x: rect.midX, y: rect.midY)
        let r = min(rect.width, rect.height) / 2 - 6
        let n = max(3, values.count)
        for (i, v) in values.enumerated() {
            let angle = -CGFloat.pi / 2 + CGFloat(i) * 2 * .pi / CGFloat(n)
            let radius = r * CGFloat(max(0.08, min(1, v / 100)))
            let pt = CGPoint(x: c.x + cos(angle) * radius, y: c.y + sin(angle) * radius)
            if i == 0 { p.move(to: pt) } else { p.addLine(to: pt) }
        }
        p.closeSubpath()
        return p
    }
}
