// VersionDetailView.swift — v4.5 D2-3（P-22 档 C 轻改）：版本详情页。
//
// 入参 historyID（+directionID 可选——深链 versionDetail 单参时自动反查方向）。
// 数据全走现有端点（服务端冻结——不新建端点）：
//   · 版本全文/分数/时间：GET /api/resume/history（versions[].id 匹配行——full_text 逐字）
//   · 第 N 版 / 当前交付版 / 方向名：GET /api/directions/{id}（versions 倒序索引）
//   · 方向反查：directionID 缺省时 GET /api/directions 按 latest_history_id 匹配
// 操作行（SSOT 纪律——本页是重评唯一入口）：
//   · 「请评审团再看一遍」：复用 rtDirectionStart/rtDirectionStatus 同款调用链（4s 轮询）
//   · 「模拟面试」：切面试 Tab + InterviewLaunchRequest(directionID, resumeHistoryID)
//   · 「标记已投」：@AppStorage 本地标记（纯 UI——不建表不落数据库）
// 导出：ShareLink 纯文本（标题「简历 · 第N版」——V-3 免费口径）。
import SwiftUI

struct VersionDetailView: View {
    let historyID: String
    var directionID: String? = nil

    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    // 版本全文行（GET /api/resume/history 匹配）
    @State private var version: ResumeHistoryBox.Version?
    // 方向上下文（第 N 版 / 当前交付版 / 方向名 / 重评 title）
    @State private var direction: DirectionItem?
    @State private var genNumber: Int?
    @State private var isLatestVersion = false
    @State private var loading = true
    @State private var error: APIError?
    // 「请评审团再看一遍」重评 job（复制 1+1 页 startDirection 同款调用链）
    @State private var rereviewBusy = false
    @State private var rereviewDone = false
    // 重评轮询任务句柄（4s × 45）——离场 cancel（try? sleep 吞取消信号，循环内需显式检查）
    @State private var rereviewTask: Task<Void, Never>?
    @State private var rereviewError: APIError?
    // v5.0 W8：模板选择与预览（P50-21）
    @State private var goTemplate = false
    // 标记已投（纯 UI 本地标记——@AppStorage，不建表不落数据库）
    @AppStorage private var applied: Bool

    init(historyID: String, directionID: String? = nil) {
        self.historyID = historyID
        self.directionID = directionID
        _applied = AppStorage(wrappedValue: false, "pp.applied_\(historyID)")
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let version {
                    versionHeader
                    fullTextSection(version)
                    scoreSection(version)
                    appliedToggle
                    actionRow
                } else if loading {
                    ProgressView().tint(PP.accentText).padding(.top, 80)
                        .frame(maxWidth: .infinity)
                } else if let error {
                    PPErrorBanner(error: error) { }
                    Button {
                        Task { await load() }
                    } label: {
                        Text(L10n("Retry")).font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                            .frame(minHeight: 44)
                    }
                    .buttonStyle(.plain)
                } else {
                    notFoundCard
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Version {0}", genNumber ?? 1))
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .navigationDestination(isPresented: $goTemplate) {
            if let v = version {
                TemplatePickerView(versionID: v.id,
                                   versionName: L10n("Resume · Version {0}", genNumber ?? 1),
                                   fullText: v.full_text,
                                   direction: nil,
                                   onExported: nil)
            }
        }
        .onDisappear { rereviewTask?.cancel() }
    }

    // MARK: 1. 版本头（第 N 版 + 生成时间 + 当前交付版徽标 + 方向名）

    private var versionHeader: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(L10n("Version {0}", genNumber ?? 1))
                    .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                if isLatestVersion {
                    PPBadge(text: L10n("Current application version"), tint: PP.green)
                }
                PPBadge(text: DirectionDetailView.sourceName(version?.source), tint: DirectionDetailView.sourceTint(version?.source))
            }
            if let d = direction {
                HStack(spacing: 6) {
                    Image(systemName: "location.north.circle.fill")
                        .font(.system(size: 12)).foregroundColor(PP.accentText)
                    Text(L10n("{0} direction", d.title))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                    let familyName = RoleFamily.name(d.role_family)
                    if !familyName.isEmpty {
                        Text("· \(familyName)")
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                    }
                }
            }
            Text(L10n("Generated {0}", String((version?.created_at ?? "—").prefix(10))))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .modifier(PP.cardBG())
    }

    // MARK: 2. 全文区 + 导出（ShareLink 纯文本——V-3 免费口径）

    @ViewBuilder
    private func fullTextSection(_ v: ResumeHistoryBox.Version) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L10n("Full text")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if !v.full_text.isEmpty {
                    // v5.0 W8（P50-08 ⑦ / FR-50-92）：导出 → P50-21 模板选择与预览（PDF/DOCX 双格式；挂墙在选择器内统一处理）
                    Button {
                        goTemplate = true
                    } label: {
                        Label(L10n("Export"), systemImage: "square.and.arrow.up.fill")
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    }
                }
            }
            if v.full_text.isEmpty {
                // free 层付费交付物（resume_1/2）全文截断——对齐 1+1 页免费层口径
                Text(L10n("The full text of this edition can be exported after unlocking it."))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            } else {
                Text(v.full_text)
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                    .textSelection(.enabled)   // 只读但可选中复制
                    .lineSpacing(3)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 3. 双评分条 + 评分依据卡（复用 ScoreComponents 现成件，参数化传入）

    @ViewBuilder
    private func scoreSection(_ v: ResumeHistoryBox.Version) -> some View {
        if let scores = v.scores, scores.resume != nil || scores.ability != nil {
            VStack(alignment: .leading, spacing: 10) {
                Text(L10n("Dual scoring (snapshot at build time)")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                HStack(spacing: 14) {
                    if let resume = scores.resume {
                        ScoreChip(value: resume, name: L10n("Resume score"))
                    }
                    if let ability = scores.ability {
                        ScoreChip(value: ability, name: L10n("Capability score"))
                    }
                    if let m2 = scores.m2 {
                        ScoreChip(value: Double(m2), name: L10n("Turn to match"))
                    }
                    Spacer(minLength: 0)
                }
                // 评分依据卡（R12 快照——ResumeHistory 端点按需下发；无快照给口径说明不硬凑）
                if let card = v.score_card {
                    scoreCardLedger(card)
                } else {
                    Text(L10n("The scores for this version come from a snapshot when they were generated - after re-evaluation, the scores will be archived with the new version, and the historical rows will remain intact."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .modifier(PP.cardBG())
        } else {
            // ondemand 新行无 scores 快照（落库时未赋分）——判空降级
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("There is no rating snapshot for this version yet"))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Text(L10n("After asking the judging panel to read it again, the scores will be updated with the new version."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            .modifier(PP.cardBG())
        }
    }

    /// 评分依据卡（参数化传入 ScoreCard——复用 ScoreComponents.DimDisclosureRow 五维分解行）
    private func scoreCardLedger(_ card: ScoreCard) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Rating based on · Benchmark {0}", Int(card.total)))
                .font(PP.font(12, .bold)).foregroundColor(PP.textHi)
            ForEach(card.dimensions) { dim in
                DimDisclosureRow(dim: dim)
            }
        }
        .padding(10)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: 标记已投（纯 UI 本地标记——@AppStorage，不建表不落数据库）

    private var appliedToggle: some View {
        Toggle(isOn: $applied) {
            VStack(alignment: .leading, spacing: 2) {
                Text(L10n("Mark voted")).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                Text(L10n("Just one credit on this device - no one is notified and no score is affected."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .tint(PP.accentText)
        .modifier(PP.cardBG())
    }

    // MARK: 4. 操作行（重评唯一入口 + 模拟面试）

    private var actionRow: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                rereviewTask = Task { await startRereview() }
            } label: {
                PPPrimaryButton(title: rereviewBusy ? L10n("The panel is looking at…") : L10n("Ask the panel to read it again"), loading: rereviewBusy, height: 48)
            }
            .disabled(rereviewBusy || (direction?.title ?? "").isEmpty)
            .buttonStyle(.plain)
            if rereviewDone {
                Label(L10n("The panel has looked again - the latest comments are in the roundtable minutes"), systemImage: "checkmark.circle.fill")
                    .font(PP.font(12)).foregroundColor(PP.green)
            }
            if let rereviewError {
                PPErrorBanner(error: rereviewError) { }
            }
            Button {
                app.pendingTab = .interview
                app.pendingInterviewLaunch = AppState.InterviewLaunchRequest(
                    directionID: direction?.id ?? directionID,
                    resumeHistoryID: historyID)
            } label: {
                Text(L10n("Mock interview"))
                    .font(PP.font(15, .semibold)).foregroundColor(PP.accentText)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 44)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 15)))
            }
            .buttonStyle(.plain)
            Text(L10n("Opening will be locked in this edition for question setting and evaluation; re-evaluation will be initiated from this edition (the only entry rule for opening/re-evaluation)."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
        .modifier(PP.cardBG())
    }

    private var notFoundCard: some View {
        VStack(spacing: 10) {
            Image(systemName: "doc.questionmark")
                .font(.system(size: 36)).foregroundColor(PP.textLow)
            Text(L10n("Can't find this version")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
            Text(L10n("It may belong to an account on another device - go back to the directions page to re-enter."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 60)
    }

    // MARK: 数据加载

    private func load() async {
        loading = true
        defer { loading = false }
        // ① 版本全文行（GET /api/resume/history——现有端点，full_text 逐字）
        let rh: APIResult<ResumeHistoryBox> = await app.api.request("GET", "/api/resume/history")
        if case .ok(let box) = rh {
            version = box.versions.first { $0.id == historyID }
        } else if case .fail(let e) = rh {
            error = e
        }
        // ② 方向上下文（directionID 优先；缺省反查列表 latest_history_id 匹配）
        if let dirID = directionID, !dirID.isEmpty {
            await loadDirectionContext(dirID)
        } else if version != nil {
            let r: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
            if case .ok(let box) = r,
               let d = box.directions.first(where: { $0.latest_history_id == historyID }) {
                await loadDirectionContext(d.id)
            }
        }
        // ③ history 行兜底序号（拿不到方向 detail 时用 generation）
        if genNumber == nil, let v = version, let gen = v.generation, gen > 0 {
            genNumber = gen
        }
        if genNumber == nil { genNumber = 1 }
    }

    /// GET /api/directions/{id} → 方向名 + 版本倒序索引（第 N 版 / 当前交付版徽标）
    private func loadDirectionContext(_ dirID: String) async {
        let r: APIResult<DirectionDetailBox> = await app.api.request("GET", "/api/directions/\(dirID)")
        if case .ok(let box) = r {
            direction = box.direction
            if let idx = box.versions.firstIndex(where: { $0.id == historyID }) {
                genNumber = box.versions.count - idx
                isLatestVersion = idx == 0
            }
        }
    }

    // MARK: 「请评审团再看一遍」（复制 1+1 页 startDirection 同款调用链）

    private func startRereview() async {
        guard let title = direction?.title, !title.isEmpty else { return }
        rereviewBusy = true
        rereviewDone = false
        rereviewError = nil
        defer { rereviewBusy = false }
        app.analyticsTrack("rt_direction_create", payload: ["direction_title": title, "entry": "version_detail"])
        let r: APIResult<RTDirectionJobBox> = await app.rtDirectionStart(title: title)
        switch r {
        case .ok(let box):
            await pollRereview(box.task_id ?? "")
        case .fail(let e):
            rereviewError = e
            if e.isQuota || e.isEntitlement {
                showPaywall.wrappedValue = PaywallContext(reason: .directionRereview)
            }
        }
    }

    /// 4s × 45 轮询（与 1+1 页 pollDirection 同款间隔与上限）
    private func pollRereview(_ taskID: String) async {
        guard !taskID.isEmpty else {
            rereviewError = APIError(code: "NO_TASK", message: L10n("Reassessment task not created - click again"))
            return
        }
        for _ in 0..<45 {
            let r: APIResult<RTDirectionJobBox> = await app.rtDirectionStatus(taskID: taskID)
            if case .ok(let box) = r {
                if box.state == "done" {
                    rereviewDone = true
                    app.analyticsTrack("rt_direction_done", payload: ["entry": "version_detail"])
                    return
                }
                if box.state == "failed" {
                    rereviewError = APIError(code: "RT_DIRECTION_FAIL", message: box.error ?? L10n("Re-evaluation failed - click again"))
                    return
                }
            }
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            if Task.isCancelled { return } // 离场即停——页面销毁后不再空转请求
        }
        rereviewError = APIError(code: "RT_DIRECTION_TIMEOUT", message: L10n("Re-evaluation timed out - click again later"))
    }
}
