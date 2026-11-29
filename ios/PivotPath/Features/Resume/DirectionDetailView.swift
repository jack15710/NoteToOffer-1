// DirectionDetailView.swift — v4.5 D2-2（P-21）：方向详情页（版本时间线 + 场次聚合）。
//
// 入参 directionID（Hub 方向卡 NavigationLink / 深链 .directionDetail）；
// item 为 Hub 卡携带的聚合行（版本数/场数/投递预演计数齐全——深链路径 nil 用 detail 兜底）。
// 数据：GET /api/directions/{id} → data{direction, versions[], sessions[]}（SSOT §6.3 聚合唯一口）。
// 纪律：版本行分数读快照（API 已保证）——禁止读实时分；重评唯一入口在版本详情页。
import SwiftUI

struct DirectionDetailView: View {
    let directionID: String
    var item: DirectionListItem? = nil   // Hub 方向卡传入（计数直读免二次拉取）

    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    @State private var detail: DirectionDetailBox?
    @State private var error: APIError?
    @State private var loading = true
    // 新建版本（POST /api/directions/{id}/versions → 轮询 detail 直到 versions 增员）
    @State private var newVersionBusy = false
    // 新建版本轮询任务句柄（2s × 30）——离场 cancel（try? sleep 吞取消信号，循环内需显式检查）
    @State private var newVersionTask: Task<Void, Never>?
    @State private var newVersionGenerating = false
    @State private var newVersionError: APIError?
    // 生成完成 → 栈内推入版本详情
    @State private var goVersion: HistoryIDBox?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let error, detail == nil {
                    PPErrorBanner(error: error) { }
                    Button {
                        Task { await load() }
                    } label: {
                        Text(L10n("Retry")).font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                            .frame(minHeight: 44)
                    }
                    .buttonStyle(.plain)
                } else if let detail {
                    headerCard(detail)
                    versionTimeline(detail)
                    sessionsSection(detail)
                    bottomActions
                } else if loading {
                    ProgressView().tint(PP.accentText).padding(.top, 80)
                        .frame(maxWidth: .infinity)
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(item?.title ?? detail?.direction.title ?? L10n("Direction"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .onDisappear { newVersionTask?.cancel() }
        .navigationDestination(item: $goVersion) { box in
            VersionDetailView(historyID: box.id, directionID: directionID)
        }
    }

    // MARK: 头卡（方向名 + 总分环 + 聚合条）

    private func headerCard(_ d: DirectionDetailBox) -> some View {
        HStack(spacing: 14) {
            scoreRing(d)
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 8) {
                    Text(d.direction.title)
                        .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
                    let familyName = RoleFamily.name(d.direction.role_family)
                    if !familyName.isEmpty {
                        PPBadge(text: familyName, tint: PP.blue)
                    }
                }
                Text(aggregateLine(d))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                // 第一版生成中（latest_history_id 未回填——转正/新建后 1 分钟窗口）
                if (d.direction.latest_history_id ?? "").isEmpty {
                    Text(L10n("Generating your first version · About 1 minute"))
                        .font(PP.font(11)).foregroundColor(PP.accentText)
                }
            }
            Spacer(minLength: 0)
        }
        .modifier(PP.cardBG())
    }

    /// 总分环（最新版简历分快照——item.latest_score 优先，detail.versions 首行兜底）
    private func scoreRing(_ d: DirectionDetailBox) -> some View {
        let value = item?.latest_score ?? d.versions.first?.score ?? 0
        return ZStack {
            Circle().stroke(PP.accent.opacity(0.15), lineWidth: 6)
            Circle().trim(from: 0, to: max(0, min(value, 100)) / 100)
                .stroke(PP.accent, style: StrokeStyle(lineWidth: 6, lineCap: .round))
                .rotationEffect(.degrees(-90))
            Text(value > 0 ? "\(Int(value))" : "—")
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
        }
        .frame(width: 58, height: 58)
    }

    /// 聚合条「N 个版本 · M 场面试 · 投递预演 K 次」（item 计数优先；深链兜底 detail 两计数）
    private func aggregateLine(_ d: DirectionDetailBox) -> String {
        let versions = item?.version_count ?? d.versions.count
        let sessions = item?.interview_count ?? d.sessions.count
        if let apply = item?.apply_count {
            return L10n("{0} versions · {1} interviews · {2} application screenings", versions, sessions, apply)
        }
        return L10n("{0} versions · {1} interviews", versions, sessions)
    }

    // MARK: 版本时间线（倒序 = 最新在前；「第 N 版」按列表倒序编号）

    private func versionTimeline(_ d: DirectionDetailBox) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L10n("Version timeline")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("Version {0}", d.versions.count)).font(PP.font(11)).foregroundColor(PP.textLow)
            }
            if d.versions.isEmpty {
                Text(L10n("No version yet - the first version will appear here after it is generated."))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            } else {
                ForEach(Array(d.versions.enumerated()), id: \.element.id) { idx, v in
                    NavigationLink {
                        VersionDetailView(historyID: v.id, directionID: directionID)
                    } label: {
                        versionRow(v, gen: d.versions.count - idx, isLatest: idx == 0)
                    }
                    .buttonStyle(.plain)
                }
            }
            if newVersionGenerating {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Generating new version - about 1 minute"))
                        .font(PP.font(12)).foregroundColor(PP.accentText)
                }
                .padding(11)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            if let newVersionError {
                PPErrorBanner(error: newVersionError) { }
            }
        }
        .modifier(PP.cardBG())
    }

    private func versionRow(_ v: DirectionVersionRow, gen: Int, isLatest: Bool) -> some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(L10n("Version {0}", gen))
                        .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                    if isLatest {
                        PPBadge(text: L10n("Current application version"), tint: PP.green)
                    }
                    PPBadge(text: Self.sourceName(v.source), tint: Self.sourceTint(v.source))
                }
                HStack(spacing: 8) {
                    if let chars = v.chars, chars > 0 {
                        Text(L10n("{0} words", chars))
                    }
                    Text(Self.agoText(v.created_at ?? ""))
                    if let score = v.score, score > 0 {
                        Text(L10n("Resume {0}", Int(score)))
                            .font(PP.font(11, .bold)).foregroundColor(PP.accentText)
                    }
                }
                .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            Spacer()
            Image(systemName: "chevron.right").font(.system(size: 12)).foregroundColor(PP.textLow)
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: 面试记录聚合区

    private func sessionsSection(_ d: DirectionDetailBox) -> some View {
        Group {
            if !d.sessions.isEmpty {
                VStack(alignment: .leading, spacing: 10) {
                    Text(L10n("Interview record")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    ForEach(d.sessions) { s in
                        NavigationLink {
                            InterviewReportView(sessionID: s.id)
                        } label: {
                            sessionRow(s)
                        }
                        .buttonStyle(.plain)
                    }
                }
                .modifier(PP.cardBG())
            }
        }
    }

    private func sessionRow(_ s: DirectionSessionRow) -> some View {
        HStack(spacing: 10) {
            Image(systemName: s.state == "reported" ? "checkmark.circle.fill" : "circle.dashed")
                .foregroundColor(s.state == "reported" ? PP.green : PP.textLow)
            VStack(alignment: .leading, spacing: 2) {
                Text("\(s.role ?? L10n("Interview")) · \(s.state == "reported" ? L10n("Report issued") : s.state ?? L10n("In progress"))")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                Text(String((s.created_at ?? "—").prefix(10)))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
            Spacer()
            if let sc = s.score, sc > 0 {
                Text("\(sc)").font(PP.font(13, .bold)).foregroundColor(PP.accentText)
            }
        }
        .padding(9)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    // MARK: 底部两按钮（同方向卡：模拟面试 / 新建版本）

    private var bottomActions: some View {
        HStack(spacing: 10) {
            Button {
                app.pendingTab = .interview
                app.pendingInterviewLaunch = AppState.InterviewLaunchRequest(directionID: directionID)
            } label: {
                PPPrimaryButton(title: L10n("Mock interview"), height: 44)
            }
            .buttonStyle(.plain)
            Button {
                newVersionTask = Task { await startNewVersion() }
            } label: {
                Text(L10n("New version"))
                    .font(PP.font(15, .semibold)).foregroundColor(PP.accentText)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 44)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 15)))
            }
            .buttonStyle(.plain)
            .disabled(newVersionBusy || newVersionGenerating)
        }
    }

    // MARK: 数据与动作

    private func load() async {
        loading = true
        defer { loading = false }
        let r: APIResult<DirectionDetailBox> = await app.api.request("GET", "/api/directions/\(directionID)")
        switch r {
        case .ok(let box): detail = box
        case .fail(let e): error = e
        }
    }

    /// POST /api/directions/{id}/versions → 轮询 detail 直到 versions 增员（2s × 30）→ 推入新版本详情
    private func startNewVersion() async {
        newVersionBusy = true
        newVersionError = nil
        defer { newVersionBusy = false }
        let before = detail?.versions.count ?? 0
        let r: APIResult<DirectionVersionJobBox> = await app.api.request("POST", "/api/directions/\(directionID)/versions", body: [:])
        switch r {
        case .ok:
            newVersionGenerating = true
            for _ in 0..<30 {
                try? await Task.sleep(nanoseconds: 2_000_000_000)
                if Task.isCancelled { return } // 离场即停——页面销毁后不再空转请求
                let rr: APIResult<DirectionDetailBox> = await app.api.request("GET", "/api/directions/\(directionID)")
                if case .ok(let box) = rr {
                    detail = box
                    if box.versions.count > before, let latest = box.versions.first?.id {
                        newVersionGenerating = false
                        goVersion = HistoryIDBox(id: latest)
                        return
                    }
                }
            }
            // 超时：留在生成中态（回列表下拉刷新可见结果；服务端 job 幂等可重试）
            newVersionGenerating = false
            newVersionError = APIError(code: "GEN_TIMEOUT", message: L10n("This version timed out — pull to refresh later, or start a new version."))
        case .fail(let e):
            newVersionError = e
            if e.code == "DIRECTION_QUOTA" {
                showPaywall.wrappedValue = PaywallContext(reason: .directionQuota)
            }
        }
    }

    // MARK: 版本来源中文名（D2-2 逐字口径）

    static func sourceName(_ source: String?) -> String {
        switch source ?? "" {
        case "ondemand": return L10n("New Directions First Edition")
        case "original": return L10n("Original version")
        case "resume_1": return L10n("1+1 enhanced version of current direction")
        case "resume_2": return L10n("1+1 to customized version")
        case "user_import": return L10n("Import")
        default: return L10n("Version")
        }
    }

    static func sourceTint(_ source: String?) -> Color {
        switch source ?? "" {
        case "ondemand": return PP.accent
        case "original": return PP.blue
        case "resume_1": return PP.green
        case "resume_2": return PP.yellow
        default: return PP.textMid
        }
    }

    /// ISO 时间 → 「X 天前 / X 小时前 / 刚刚 / 日期」
    static func agoText(_ iso: String) -> String {
        guard !iso.isEmpty else { return "" }
        let f = ISO8601DateFormatter()
        guard let d = f.date(from: iso) else { return String(iso.prefix(10)) }
        let sec = Date().timeIntervalSince(d)
        if sec < 3600 { return L10n("Just now") }
        if sec < 86400 { return L10n("{0} hr ago", Int(sec / 3600)) }
        if sec < 30 * 86400 { return L10n("{0} days ago", Int(sec / 86400)) }
        return String(iso.prefix(10))
    }
}
