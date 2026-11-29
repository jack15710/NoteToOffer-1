// DirectionReportView.swift — 方向报告屏（v3.10.0 PRD v1.4 FR6.1 大改版）。
//
// 装配图（FR6.1A，D3 顺序 = 页面自上而下）：
//   P0 位置横幅（保留 + 分数带双 ScoreChip；能力分双态：未面试/已面试）
//   P1 5 张方向卡（原样保留，一行视觉代码不改）
//   P2 交互确认层（新增：P2-0 预计可达分条 / P2-1 进度条 / P2-2 safe 卡 / P2-3 gap 卡 / P2-4 一键操作）
//   P3 主按钮「生成 1+1 可投放简历」（新增：常驻吸底，唯一提交流水线）
//   P4 低估三件事 / P5 差距清单 / P6 旧简历入口（隐藏不删除——远端开关 direction_report_legacy_blocks）
//
// 页面状态机：旧报告（无 interact/score_cards）P2/P3 不渲染，尾部提示重新深挖。
// v3.8 遗产：DirectionDetailSheet 五维雷达/证据链/薪资/对账/去投递全部保留。
// v3.11.0 PRD v1.5：FR-A P0 分数带钱途档 chip 下线（回归双 chip）；FR-D 方向详情可达分尺标注（防「简历 90 → 可达 82-84」误读）。
import SwiftUI

struct DirectionReportView: View {
    let dig: DigReport?
    @EnvironmentObject var app: AppState

    @State private var selectedDir: DigReport.DirectionCard?

    // v3.10.0 P2 交互确认层状态（segments = 服务端权威 + 客户端乐观更新）
    @State private var segments: [InteractSegment] = []
    @State private var interactError: APIError?
    @State private var expandedQuote: String? = nil
    @State private var editingSegment: InteractSegment? = nil
    @State private var editText = ""

    // P3 主按钮状态机：空闲 → 提交中 → push；失败停留 + 错误横幅
    @State private var submitting = false
    @State private var goOnePlus1 = false
    @State private var startError: APIError?

    // 分数气泡
    @State private var bubbleKind: ScoreBubbleKind?

    // v4.2 F11.1：旧体检层（v3 逐条体检/1+1 双分/能力层卡片）整块下沉为折叠存档区
    // 「历史体检（v3 存档）」——默认收起、不参与本期分数叙事（纪要页双编辑系统收敛：
    // 唯一编辑主战场 = 圆桌纪要；本层仅作 1+1 取材来源与历史回看）
    @State private var legacyCheckupExpanded = false


    // 能力分双态数据（已面试：官方分 + 场次 n——R1/曲线联动；curve 供气泡迷你曲线）
    @State private var officialAbility: Double = 0
    @State private var interviewCount = 0
    @State private var abilityCurve: AbilityCurveBox?

    private var s0: Double { dig?.score_cards?.resume?.total ?? dig?.scores.resume ?? 0 }
    /// 预计可达分（客户端同公式 FR8.8；每采纳/编辑/拒绝即时重算）
    private var projectedBonus: Double { InteractMath.bonus(segments: segments) }
    private var projected: Double { InteractMath.final(s0: s0, bonus: projectedBonus) }
    private var processedCount: Int { InteractMath.processedCount(segments) }
    private var hasNewReport: Bool { dig?.interact != nil && !(dig?.interact?.segments.isEmpty ?? true) }
    private var safeSegments: [InteractSegment] { segments.filter { $0.isSafe } }
    private var gapSegments: [InteractSegment] { segments.filter { !$0.isSafe } }

    var body: some View {
        Group {
            if let dig {
                content(dig)
                    // v3.14.0 A3：DirectionDetailSheet 双呈现统一为 push（原 sheet 呈现退役；
                    // 方向详情唯一入口=方向 Tab 下钻——本入口随之删除，selectedDir 仅留兼容）
                    .navigationDestination(item: $selectedDir) { dir in
                        DirectionDetailSheet(dig: dig, dir: dir)
                    }
                    .sheet(item: $bubbleKind) { kind in
                        ScoreBubbleSheet(kind: kind,
                                         segments: hasNewReport ? segments : nil,
                                         s0: s0,
                                         curve: abilityCurve)
                    }
            } else {
                ProgressView().tint(PP.accentText).padding(.top, 100)
            }
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("Direction report"))
        .navigationBarTitleDisplayMode(.inline)
        // 报告页限制 Dynamic Type 上限：五维/长文本在超大字号下不截断。
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .refreshable {
            await app.loadLatestDig()
            await loadInteractState()
            await loadOfficialAbility()
        }
        .task {
            if let d = dig, hasNewReport {
                segments = d.interact?.segments ?? []
                await loadOfficialAbility()
            }
        }
        .onDisappear { bubbleKind = nil }
    }

    private func content(_ dig: DigReport) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                // P3 流水线失败横幅（提交失败停留本页）
                if let startError { PPErrorBanner(error: startError) { } }

                // v3.13.0 FR-A A7-3：一次性评分口径说明卡（UserDefaults 记忆；可关闭）
                ScoreCalibNotice()

                // ── P0 位置横幅（保留 + 分数带） ──
                positionBanner(dig)

                // ── P1 方向排序摘要（v3.14.0 A3：一物一位——详情唯一入口=方向 Tab；
                //    本页只留排序摘要 + 跳转，不再复制五张方向卡正文） ──
                VStack(alignment: .leading, spacing: 10) {
                    Text(L10n("Five Directions · Sorted by Achievability")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                    ForEach(Array(dig.directions.prefix(5).enumerated()), id: \.offset) { i, dir in
                        HStack(spacing: 8) {
                            Text("#\(i + 1)").font(PP.font(13, .bold)).foregroundColor(PP.accentText)
                            Text(dir.title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                            if i == 0 { PPBadge(text: L10n("Most reachable"), tint: PP.green) }
                            Spacer()
                            if let ds = dir.dimension_scores {
                                Text(L10n("Five dimensions {0}", Int(InteractMath.smoothInt(ds.average, n: 5))))
                                    .font(PP.font(11)).foregroundColor(PP.textMid)
                            }
                        }
                        .padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                    }
                    Button {
                        // v4.5 D2（Wave B 升级）：.directionDetail 优先——转正实体直接推方向详情；
                        // 无实体时 .newDirection 预填承接（首卡 title）；无推荐卡仅切简历 Tab
                        Task { await routeToDirectionHome() }
                    } label: {
                        Label(L10n("Five-dimensional radar/evidence chain/salary/available points—go to resume Tab to view direction grouping →"), systemImage: "location.north.circle.fill")
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .buttonStyle(.plain)
                }
                .modifier(PP.cardBG())

                // ── P2 交互确认层（新增；旧报告不渲染） ──
                if hasNewReport {
                    // v4.0 §6.3：P2 区演进为圆桌纪要区（结论卡/座位Tab/八维雷达/最狠三条/意见列表/实录/完成时刻卡）
                    RoundtableMinutesSection()
                    // v4.2 F11.1：原 P2 Safe/Gap 体检层（v3 的 1+1 双分/能力层卡片）整块下沉为折叠区
                    // 「历史体检（v3 存档）」——默认收起（DisclosureGroup），不参与本期分数叙事；
                    // 折叠区标题 13pt textMid；交互逻辑不动（1+1 取材来源）
                    DisclosureGroup(isExpanded: $legacyCheckupExpanded) {
                        interactLayer   // §6.3-8：原 P2 Safe/Gap 卡下沉至此（逻辑不动）
                    } label: {
                        Text(L10n("Historical resume check (v3 archive)"))
                            .font(PP.font(13)).foregroundColor(PP.textMid)
                    }
                }




                // 旧报告提示（无新字段时）：再开一场圆桌评审可获得 1+1 生成流程
                if !hasNewReport {
                    Text(L10n("Old version of the report: open another roundtable review to refresh it."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                        .frame(maxWidth: .infinity)
                }
            }
            .padding(16)
            .padding(.bottom, hasNewReport ? 90 : 16) // P3 吸底让位
        }
        // ── P3 主按钮（常驻吸底；旧报告不渲染） ──
        .safeAreaInset(edge: .bottom) {
        }
    }

    // MARK: P0 位置横幅（分数带双 chip；v3.11.0 PRD v1.5 FR-A 钱途档 chip3 已下线）

    /// v4.5 D2（Wave B 升级）：方向入口深链（同 AssetVaultView 五槽同款三级策略）：
    /// ① 推荐卡已转正（title 命中方向列表）→ .directionDetail(id) 栈内推入；
    /// ② 未转正且有 direction_cards → .newDirection 预填（首卡 title）；③ 无推荐卡仅切简历 Tab。
    private func routeToDirectionHome() async {
        app.pendingTab = .resume
        guard let d = dig else { return }
        let cards = d.directions
        guard let first = cards.first else { return }
        let r: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        guard case .ok(let box) = r else { return }
        if let match = box.directions.first(where: { $0.title == first.title }) {
            app.pendingResumeRoute = .directionDetail(id: match.id)
        } else {
            app.pendingResumeRoute = .newDirection(roleFamily: "", titleHint: first.title)
        }
    }

    private func positionBanner(_ dig: DigReport) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Your current location"))
                .font(PP.font(12, .semibold)).foregroundColor(PP.accentText).tracking(1.5)
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(dig.position.wording)
                    .font(PP.font(32, .bold)).foregroundColor(PP.textHi)
                Text(dig.position.pool)
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            }
            // 分数带（v3.11.0 PRD v1.5 FR-A：双 ScoreChip——钱途档 chip3 全线下线，salary_band 不再展示）
            // v3.13.0 FR-A：chip 值改用平滑镜像（n=5；分数本体取整显示）——s0/能力分是估计量，A4；
            // 分数气泡（R12 依据卡/账本）保持 raw（证据本身不平滑）。
            HStack(spacing: 16) {
                ScoreChip(value: Double(InteractMath.smoothInt(s0, n: 5)), name: L10n("Resume score")) {
                    if let card = dig.score_cards?.resume {
                        bubbleKind = .resumeBaseline(card)
                    }
                }
                abilityChip(dig)
            }
            // 能力分 caption（双态）
            if hasNewReport {
                abilityCaption(dig)
            }
        }
        .modifier(PP.cardBG())
    }

    /// chip2 能力分：未面试（n=0）显示 A0 + 角标；已面试显示官方分、无角标
    @ViewBuilder
    private func abilityChip(_ dig: DigReport) -> some View {
        if interviewCount > 0 {
            ScoreChip(value: officialAbility, name: L10n("Capability score")) {
                if let card = dig.score_cards?.ability {
                    bubbleKind = .abilityBaseline(card, n: interviewCount, official: officialAbility)
                }
            }
        } else {
            // v3.13.0 FR-A：未面试能力分（A0 估计量）平滑镜像 n=5；已面试官方分不在平滑出口清单（保持 raw）
            ScoreChip(value: Double(InteractMath.smoothInt(dig.score_cards?.ability?.total ?? dig.scores.ability, n: 5)),
                      name: L10n("Capability score"),
                      badge: hasNewReport ? L10n("Not verified by interview") : nil) {
                if let card = dig.score_cards?.ability {
                    bubbleKind = .abilityBaseline(card, n: 0, official: card.total)
                }
            }
        }
    }

    @ViewBuilder
    private func abilityCaption(_ dig: DigReport) -> some View {
        if interviewCount > 0 {
            Button {
                if let card = dig.score_cards?.ability {
                    bubbleKind = .abilityBaseline(card, n: interviewCount, official: officialAbility)
                }
            } label: {
                Text(L10n("Defined by {0} field interview · Why this score →", interviewCount))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
            }
            .buttonStyle(.plain)
        } else {
            Button {
                app.pendingTab = .interview   // v3.14.0 A5-4：切面试 Tab（铁律 5，不跨栈 push）
            } label: {
                Text(L10n("If you want a more accurate ability score, let the AI ​​interviewer define it →"))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
            }
            .buttonStyle(.plain)
        }
    }

    // MARK: P2 交互确认层

    private var interactLayer: some View {
        VStack(alignment: .leading, spacing: 14) {
            // P2-0 头部 · 预计可达分条
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(L10n("Resume check one by one · Points will increase if you adopt it")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Text(L10n("Processed {0} / {1}", processedCount, segments.count))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                }
                Button {
                    if let card = dig?.score_cards?.resume {
                        bubbleKind = .resumeBaseline(card)
                    }
                } label: {
                    // v3.13.0 FR-A：预计可达投影改用平滑镜像（n=5+已处理；A7-2 体检页「预计可达」）
                    // v3.14.1 FR-C4：分数条 1 位小数（对齐 1+1 分数条样式；整数位退役）
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text("\(InteractMath.smooth1(s0, n: 5), specifier: "%.1f")").font(PP.font(28, .bold)).foregroundColor(PP.textHi)
                        Text("→").font(PP.font(14)).foregroundColor(PP.textLow)
                        Text("\(InteractMath.smooth1(projected, n: 5 + processedCount), specifier: "%.1f")").font(PP.font(28, .bold)).foregroundColor(PP.green)
                        Spacer()
                        Image(systemName: "info.circle").font(.system(size: 13)).foregroundColor(PP.textLow)
                    }
                }
                .buttonStyle(.plain)
                Text(projectedCaption)
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            }
            .modifier(PP.cardBG())

            // P2-1 进度条
            ProgressView(value: segments.isEmpty ? 0 : Double(processedCount) / Double(segments.count))
                .tint(PP.accentText)

            if let interactError {
                PPErrorBanner(error: interactError) { }
            }

            // P2-2 safe 体检卡（顺序 = 服务端 segments 顺序，客户端不得重排）
            ForEach(segments) { seg in
                if seg.isSafe {
                    SafeSegmentCard(seg: seg,
                                    safeCount: safeSegments.count,
                                    expanded: expandedQuote == seg.id,
                                    editing: editingSegment?.id == seg.id,
                                    editText: $editText,
                                    onExpand: { expandedQuote = expandedQuote == seg.id ? nil : seg.id },
                                    onAction: { action in
                                        handleAction(seg, action)
                                    })
                }
            }

            // P2-3 gap 体检卡（无任何操作按钮）
            ForEach(gapSegments) { seg in
                GapSegmentCard(seg: seg)
            }

            // P2-4 一键操作行
            if !allProcessed {
                HStack(spacing: 10) {
                    Button {
                        adoptAllSafe()
                    } label: {
                        Text(L10n("Adopt all (security category only)"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 11)
                            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private var projectedCaption: String {
        // v3.14.1 FR-C3：增量展示吸底（floor，不虚报）——0.9 分边显示 +0 而非四舍五入虚报 +1；
        // 平滑基准 s0 同步对齐（smoothInt 镜像，与上方分数条同尺子）。
        let n = Int(projectedBonus) // 吸底：正数 Int 截断即 floor
        let s0d = InteractMath.smoothInt(s0, n: 5)
        if n == 0 {
            return L10n("Expected to reach · You stayed the same")
        }
        var text = L10n("Estimated arrival · Confirmed +{0} · Estimated {1}+{2}", n, s0d, n)
        let safeCount = safeSegments.count
        if safeCount > 10 {
            let w = InteractMath.weight(safeCount: safeCount)
            text += L10n("(More entries, +{0} points for each entry)", String(format: "%.1f", w))
        }
        if projectedBonus >= 20 {
            text += L10n("(Capped +20)")
        }
        return text
    }

    private var allProcessed: Bool {
        !segments.isEmpty && segments.allSatisfy { $0.status != "pending" }
    }

    // MARK: P2 操作处理（乐观更新 + 增量提交，失败回滚）

    private func handleAction(_ seg: InteractSegment, _ action: SegAction) {
        // 编辑取消：只收起编辑器（无提交、无状态变化）
        if action == .cancel {
            editingSegment = nil
            return
        }
        if action == .beginEdit {
            editingSegment = seg
            editText = seg.suggestion
            return
        }
        guard let idx = segments.firstIndex(where: { $0.id == seg.id }) else { return }
        let before = segments[idx]
        let status: String
        let edited: String
        switch action {
        case .adopt:
            status = "adopted"; edited = ""
            segments[idx].status = "adopted"
        case .edit:
            status = "edited"; edited = editText
            segments[idx].status = "edited"; segments[idx].edited_text = editText
        case .reject:
            status = "rejected"; edited = ""
            segments[idx].status = "rejected"
        case .undo:
            status = "pending"; edited = ""
            segments[idx].status = "pending"; segments[idx].edited_text = nil
        default:
            return
        }
        editingSegment = nil
        Task {
            let ok = await submitUpdates([InteractUpdatePayload(id: seg.id, status: status, edited_text: edited)])
            if !ok {
                // 失败回滚 + 错误横幅
                if let i = segments.firstIndex(where: { $0.id == seg.id }) {
                    segments[i] = before
                }
                interactError = APIError(code: "SUBMIT_FAIL", message: L10n("The operation could not be saved (network fluctuation) - rolled back, please try again"))
            }
        }
    }

    private func adoptAllSafe() {
        let pending = safeSegments.filter { $0.status == "pending" }
        guard !pending.isEmpty else { return }
        let before = segments
        // 乐观更新：全部未处理 safe → adopted（逐卡触发与单卡相同动画）
        for p in pending {
            if let i = segments.firstIndex(where: { $0.id == p.id }) {
                segments[i].status = "adopted"
            }
        }
        Task {
            let updates = pending.map { InteractUpdatePayload(id: $0.id, status: "adopted", edited_text: "") }
            let ok = await submitUpdates(updates)
            if !ok {
                segments = before
                interactError = APIError(code: "SUBMIT_FAIL", message: L10n("Batch adoption failed to save (network fluctuation) - rolled back, please try again"))
            }
        }
    }

    /// 增量提交（POST /api/deepdig/interact；服务端权威，回包对账——公式同源必然相等）
    private func submitUpdates(_ updates: [InteractUpdatePayload]) async -> Bool {
        let payload: [[String: Any]] = updates.map { ["id": $0.id, "status": $0.status, "edited_text": $0.edited_text] }
        let r: APIResult<InteractReplyBox> = await app.api.request("POST", "/api/deepdig/interact", body: ["updates": payload])
        if case .ok = r { return true }
        return false
    }

    // MARK: P3 主按钮（唯一提交流水线）

    private var pipelineCaption: String {
        // v3.14.1 FR-C3：吸底 + 平滑基准（与 projectedCaption 同尺子——吸底不虚报，s0 用 smoothInt 镜像）
        let n = Int(projectedBonus) // 吸底：正数 Int 截断即 floor
        let s0d = InteractMath.smoothInt(s0, n: 5)
        return n > 0 ? L10n("Confirmed +{0} · Expected {1}+{2}", n, s0d, n) : L10n("First make the modifications in the minutes and then generate them")   // v4.2 F11：体检叙事→纪要语境
    }

    /// P3 点击时序（唯一提交流水线，「跳过，直接生成」共用）：
    /// ① 增量提交全部未同步操作 → ② 服务端冻结快照（版本+1）→ ③ 异步发起 Round 2
    /// → ④ 立即 push 1+1 简历页 → ⑤ 任一步失败停留本页 + 错误横幅（不产生半完成快照）
    private func startPipeline(skip: Bool = false) async {
        guard !submitting else { return } // 幂等：提交中防连点
        submitting = true
        defer { submitting = false }
        // ① 增量提交未同步操作（跳过语义：未处理 safe 由服务端按 default_action 计入）
        let pending = segments.filter { $0.status == "pending" && $0.isSafe }
        if !pending.isEmpty && !skip {
            let updates = pending.map { InteractUpdatePayload(id: $0.id, status: "adopted", edited_text: "") }
            _ = await submitUpdates(updates)
        }
        // ②+③ 幂等发起（服务端冻结快照 + Round 2 任务）
        let r: APIResult<OnePlus1StartBox> = await app.api.request("POST", "/api/deepdig/oneplus1", body: [:])
        switch r {
        case .ok:
            goOnePlus1 = true // ④ 立即 push（等待/预览/付费墙由 1+1 页接管）
        case .fail(let e):
            startError = e // ⑤ 失败停留本页 + 错误横幅，按钮恢复空闲态（不产生半完成快照）
        }
    }

    /// 「跳过，直接生成」：未处理 safe 按 default_action（adopted）一次性计入 →
    /// 进度拉满、分数条同步 → 立即执行与主按钮完全相同的提交时序（同一代码路径）
    private func skipAndGenerate() async {
        // 本地进度拉满（视觉同步）
        for i in segments.indices where segments[i].isSafe && segments[i].status == "pending" {
            segments[i].status = "adopted"
        }
        await startPipeline(skip: true)
    }

    // MARK: 数据加载

    private func loadInteractState() async {
        guard let dig, hasNewReport else { return }
        segments = dig.interact?.segments ?? []
    }

    private func loadOfficialAbility() async {
        struct Box: Codable { let baseline: Double }
        // 官方能力分（有面试历史时由曲线端点尾部读数；失败静默——降级用基准分）
        let r: APIResult<AbilityCurveBox> = await app.api.request("GET", "/api/score/ability/curve")
        if case .ok(let v) = r {
            abilityCurve = v
            interviewCount = v.points.count
            officialAbility = v.points.last?.official_after ?? v.baseline
        }
    }

    // MARK: v3.8 方向卡（原样保留）

    }

/// 交互确认提交载荷（轻量 struct——序列化字段与 InteractUpdate 一致）
struct InteractUpdatePayload: Codable {
    let id: String
    let status: String
    let edited_text: String
}

// MARK: - P2-2 safe 体检卡

private struct SafeSegmentCard: View {
    let seg: InteractSegment
    let safeCount: Int
    let expanded: Bool
    let editing: Bool
    @Binding var editText: String
    let onExpand: () -> Void
    let onAction: (SegAction) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            // 1 头行：「可修复 · +2」徽标 + 处理态标记
            HStack {
                PPBadge(text: L10n("Repairable · +2"), tint: PP.green)
                Spacer()
                statusMark
            }
            // 2 原文区（lineLimit(4)；截断时尾接「展开」——点原文切换全文）
            // v3.10.3 编译修复：lineLimit 返回 some View 不能进 Text 拼接——移到拼接之后
            label(L10n("Original"))
            (Text(seg.quote)
             + (expanded || seg.quote.count <= 90 ? Text("") : Text(L10n("Expand")).foregroundColor(PP.accentText)))
                .lineLimit(expanded ? nil : 4)
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .frame(maxWidth: .infinity, alignment: .leading)
                .onTapGesture { onExpand() }
            // 3 问题区
            if let issues = seg.issues, !issues.isEmpty {
                label(L10n("Question"))
                VStack(alignment: .leading, spacing: 3) {
                    ForEach(issues, id: \.self) { issue in
                        HStack(alignment: .top, spacing: 6) {
                            Circle().fill(PP.red).frame(width: 4, height: 4).padding(.top, 5)
                            Text(issue).font(PP.font(13)).foregroundColor(PP.textHi)
                        }
                    }
                }
            }
            // 4 建议区 + 确认问句
            label(L10n("Suggested expression"))
            Text(seg.suggestion)
                .font(PP.font(14)).foregroundColor(PP.textHi)
                .padding(11)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 11)))
            Text(seg.question)
                .font(PP.font(12)).foregroundColor(PP.textMid)
            // 6 编辑态：TextEditor 预填建议
            if editing {
                TextEditor(text: $editText).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                    .font(PP.font(13))
                    .frame(height: 120)
                    .scrollContentBackground(.hidden)
                    .padding(8)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                HStack {
                    Button { onAction(.edit) } label: {
                        Text(L10n("Landing · +1")).font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                    Spacer()
                    Button { onAction(.cancel) } label: {
                        Text(L10n("Cancel")).font(PP.font(13)).foregroundColor(PP.textMid)
                    }
                    .buttonStyle(.plain)
                }
            }
            // 5 操作行（未处理态）——v4.2 F11.3：字号 11→12pt + 行高 +4pt（垂直内边距 9→11 + lineSpacing 4）
            else if seg.status == "pending" {
                HStack(spacing: 10) {
                    Button { onAction(.adopt) } label: {
                        Text(L10n("Adopt · +2"))
                            .font(PP.font(12, .semibold)).foregroundColor(PP.green)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 11)
                            .lineSpacing(4)
                            .background(PP.green.opacity(0.15).clipShape(RoundedRectangle(cornerRadius: 11)))
                    }
                    .buttonStyle(.plain)
                    Button { onAction(.beginEdit) } label: {
                        Text(L10n("Edit"))
                            .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 11)
                            .lineSpacing(4)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                    }
                    .buttonStyle(.plain)
                    Button { onAction(.reject) } label: {
                        Text(L10n("Reject"))
                            .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 11)
                            .lineSpacing(4)
                    }
                    .buttonStyle(.plain)
                }
            }
            // 已处理：撤销（v4.2 F11.3：11→12pt）
            else {
                Button { onAction(.undo) } label: {
                    Text(L10n("Undo")).font(PP.font(12)).foregroundColor(PP.textMid)
                }
                .buttonStyle(.plain)
            }
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
        .opacity(seg.status == "rejected" ? 0.5 : 1)
    }

    @ViewBuilder
    private var statusMark: some View {
        switch seg.status {
        case "adopted": Text(L10n("✓ Adopted")).font(PP.font(12)).foregroundColor(PP.green)
        case "edited": Text(L10n("✎ Edited +1")).font(PP.font(12)).foregroundColor(PP.accentText)
        case "rejected": Text(L10n("✕ Rejected")).font(PP.font(12)).foregroundColor(PP.textLow)
        default: EmptyView()
        }
    }

    private func label(_ text: String) -> some View {
        Text(text).font(PP.font(10)).foregroundColor(PP.textLow)
    }
}

// MARK: - P2-3 gap 体检卡（无任何操作按钮）

private struct GapSegmentCard: View {
    let seg: InteractSegment

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                PPBadge(text: L10n("Complete the path · No points scored"), tint: PP.yellow)
                Spacer()
            }
            if !seg.quote.isEmpty {
                // v3.10.2 锚点语义：gap 卡的 quote 是锚点不是证据——展示简历现状，缺口在其后
                Text(L10n("Anchor · Current status of resume (gap follows)")).font(PP.font(10)).foregroundColor(PP.textLow)
                Text(seg.quote).font(PP.font(13)).foregroundColor(PP.textMid)
            }
            if let issues = seg.issues, !issues.isEmpty {
                Text(L10n("Question")).font(PP.font(10)).foregroundColor(PP.textLow)
                ForEach(issues, id: \.self) { issue in
                    HStack(alignment: .top, spacing: 6) {
                        Circle().fill(PP.red).frame(width: 4, height: 4).padding(.top, 5)
                        Text(issue).font(PP.font(13)).foregroundColor(PP.textHi)
                    }
                }
            }
            // 正文 = 补齐路径文本
            Text(seg.suggestion).font(PP.font(13)).foregroundColor(PP.textMid)
            Text(L10n("I really need a ghostwriter - I'll come back after completing it, and my resume will never be compiled."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
    }
}

// SegAction：P2 体检卡操作（顶层枚举——SafeSegmentCard 回调用）
enum SegAction {
    case adopt, beginEdit, edit, cancel, reject, undo
}

// MARK: - v3.8 方向卡详情 sheet（原样保留）

struct DirectionDetailSheet: View {
    let dig: DigReport
    let dir: DigReport.DirectionCard
    @Environment(\.dismiss) var dismiss
    @State private var showApply = false

    // v4.2 F11.2：雷达/维度分数数值变化 500ms easeInOut 平滑（具名常量——QA radar_smooth 断言 grep radarAnimMs）
    private let radarAnimMs: Double = 0.5
    // 雷达起播读数（从 0 → 真实五维；onChange 时同样平滑过渡）
    @State private var radarShown = DimensionScores(skill_transfer: 0, market_demand: 0,
                                                    entry_ease: 0, growth_ceiling: 0, salary_fit: 0)

    private var dirIndex: Int {
        dig.directions.firstIndex(where: { $0.id == dir.id }) ?? 0
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    // ① 五维雷达（有分才显示；v4.2 F11.2：数值变化 500ms easeInOut 平滑——起播从 0 拉到真实读数）
                    if let dims = dir.dimension_scores {
                        VStack(alignment: .leading, spacing: 12) {
                            Text(L10n("Five Dimensions of Ability · Where do you stand in this direction?"))
                                .font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                            RadarChartView(scores: radarShown)
                                .frame(maxWidth: .infinity)
                            DimBarList(scores: radarShown)
                        }
                        .modifier(PP.cardBG())
                        .onAppear {
                            withAnimation(.easeInOut(duration: radarAnimMs)) { radarShown = dims }
                        }
                        .onChange(of: dims) { _, new in
                            withAnimation(.easeInOut(duration: radarAnimMs)) { radarShown = new }
                        }
                    }

                    // ② 薪资估算 + 可达分对账
                    if let est = dir.salary_estimate {
                        VStack(alignment: .leading, spacing: 8) {
                            Text(L10n("Qiantu · How much is this direction worth?")).font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                            HStack(spacing: 14) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(L10n("Entry period")).font(PP.font(10)).foregroundColor(PP.textLow)
                                    Text(est.entry).font(PP.font(16, .bold)).foregroundColor(PP.accentText)
                                }
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(L10n("Median")).font(PP.font(10)).foregroundColor(PP.textLow)
                                    Text(est.median).font(PP.font(16, .bold)).foregroundColor(PP.green)
                                }
                                Spacer()
                            }
                            Text(est.note).font(PP.font(10)).foregroundColor(PP.textLow)
                        }
                        .modifier(PP.cardBG())
                    }
                    if let range = dir.expected_score_range, range.count == 2 {
                        // v3.11.0 PRD v1.5 FR-D：尺子标注——可达分是「能力分尺」，与 P0 简历分不同尺
                        // （根治「简历 90 → 可达 82-84」误读：82-84 是补齐差距后的能力分，不是简历分回退）
                        VStack(alignment: .leading, spacing: 6) {
                            Text(L10n("Reachable · Ability scale (after filling the gap)"))
                                .font(PP.font(11)).foregroundColor(PP.textLow)
                            ScoreRangeBar(current: Double(dig.abilityDisplay), range: range)
                        }
                        .modifier(PP.cardBG())
                    }

                    // ③ 证据链（逐字核验）
                    if let evs = dir.evidence, !evs.isEmpty {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 6) {
                                Text(L10n("Chain of evidence·Every item can be found in your resume"))
                                    .font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                                PPBadge(text: L10n("Verify {0} items word by word", evs.count), tint: PP.green)
                            }
                            ForEach(evs) { ev in
                                EvidenceCard(evidence: ev)
                            }
                        }
                        .modifier(PP.cardBG())
                    }

                    // ④ 为什么是你 / 池子位置 / 差距 / 被低估
                    section(L10n("Why you"), dir.why)
                    section(L10n("Pool location"), dir.pool_position)
                    VStack(alignment: .leading, spacing: 8) {
                        Text(L10n("Gap to be filled")).font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                        ForEach(dir.gaps, id: \.self) { g in
                            Label(g, systemImage: "circle.dotted")
                                .font(PP.font(13)).foregroundColor(PP.textHi)
                        }
                    }
                    .modifier(PP.cardBG())
                    section(L10n("Underrated assets"), dir.underrated, tint: PP.yellow)

                    // ⑤ 去投递（该方向锁定）
                    Button {
                        showApply = true
                    } label: {
                        HStack(spacing: 8) {
                            Image(systemName: "paperplane.fill")
                            Text(dir.job_keywords?.isEmpty == false
                                 ? L10n("Go apply · Search: {0}", (dir.job_keywords ?? []).prefix(2).joined(separator: L10nPunct.list))
                                 : L10n("Submit · Directly to job listings on recruitment websites"))
                                .lineLimit(1)
                        }
                        .font(PP.font(14, .semibold))
                        .foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity)
                        .padding(13)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 13)))
                    }
                    .buttonStyle(.plain)
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(dir.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } } }
            .sheet(isPresented: $showApply) {
                ApplyBoardView(dig: dig, preselect: dirIndex)
            }
        }
            }

    @ViewBuilder
    private func section(_ title: String, _ body: String, tint: Color = PP.accent) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).font(PP.font(13, .bold)).foregroundColor(tint)
            Text(body).font(PP.font(14)).foregroundColor(PP.textHi)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(PP.cardBG())
    }
}
