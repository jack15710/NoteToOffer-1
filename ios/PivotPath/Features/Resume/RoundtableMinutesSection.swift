// RoundtableMinutesSection.swift — v4.0 第三幕 · 圆桌纪要区（§6.3：DirectionReportView P2 位置演进）
//
// 结构（自上而下）：
//   1.本次圆桌结论卡（常驻顶部：headline + 高层 closing_statement + 「评议完成」徽标）
//   2.座位条 Tab（L2：全选 + 五角色 chips；免费态付费座位带锁标；单选角色 → 只显示认领维度雷达与意见）
//   3.八维雷达（RadarChartView 扩展 8 轴 + 参考多边形=行业大致中位；免费态 D4-D8 灰 + 锁 + tap 付费墙）
//   4.本次最狠的三条（跨角色高 impact disadvantage Top3；free 态付费条锁概要）
//   5.意见列表（编辑主战场：角色分组 + 五 status 交互 + 编辑器【】槽位拦截 + 维度涨幅浮标）
//   6.评议实录（折叠 DisclosureGroup，默认收起；回看直播事件）
//   7.完成时刻卡（主触发 D1-D3 全处理 / 次级 2/3 + 90s 停顿——互斥只弹一次）
//   8.素材核对分区（原 P2 Safe/Gap 卡下沉至此——宿主 DirectionReportView 原样保留）
// v4.2 F2：顶部重评状态条（续评横幅/常驻入口/失败卡）+ 第二回合分区（second_round）+
//   F10-2 当前简历只读视图（雷达图下方入口，意见落点钉标记）。
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

struct RoundtableMinutesSection: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    @State private var minutes: RTMinutesBox?
    @State private var selectedRole: String? = nil    // nil = 全选
    @State private var ledgers: [RTDimensionLedger] = []
    @State private var editingOpinion: RTOpinion?
    @State private var editText = ""
    @State private var editReason = ""
    @State private var rejectOpinion: RTOpinion?
    @State private var rejectText = ""
    @State private var opError: APIError?
    @State private var showReplay = false
    @State private var replayEvents: [RTEvent] = []
    // 完成时刻卡（主/次级互斥只弹一次）
    @State private var completionCardShown = false
    @State private var completionSecondaryShown = false
    @State private var lastProcessAt = Date()
    // v4.2 F3：单卡处理时长（编辑开始→提交）rt_card_dwell 计时起点（opinion_id → 开始时刻）
    @State private var cardDwellStart: [String: Date] = [:]
    // v4.2 F2-3：重评 done（角色解锁来源）→ 自动重拉 + 滚到第二回合分区（一次性）
    @State private var didAutoScrollSecondRound = false
    @State private var scrollToSecondRoundTrigger = 0
    // v4.2 F10-2：当前简历只读视图（雷达图下方入口；sheet 内意见落点钉标记）
    @State private var showResumeSheet = false
    @State private var resumeLines: [String] = []
    @State private var resumePins: [[String]] = []
    @State private var resumeSheetLoading = false
    // v4.2 D13 E2 辅锚点：投递预演出口（纪要区收尾——P3 主按钮区正上方，预绑定当前 dig 织入修订稿）
    @State private var goScreening = false

    var body: some View {
        // v4.2 F2-3：ScrollViewReader 借宿主 ScrollView 滚动定位（重评完成后滚到第二回合分区）
        ScrollViewReader { proxy in
            VStack(alignment: .leading, spacing: 14) {
                rereviewStatusBar          // v4.2 F2-3/F2-4：续评横幅/常驻入口/失败卡（纪要页顶部常驻）
                if let m = minutes {
                    conclusionCard(m)
                    seatTabBar(m)
                    radarCard(m)
                    resumeReadonlyEntry     // v4.2 F10-2：「当前简历 · 只读」入口（雷达图下方）
                    hottestCard(m)
                    opinionList(m)
                    secondRoundCard(m)      // v4.2 F2-2：第二回合分区（组头角标「基于你的修改稿」）
                    replayDisclosure(m)
                    if completionCardVisible(m) { completionCard }
                    // v4.2 D13 E2 辅锚点：纪要收尾出口（P3 润色/方向按钮附近——同文案次级行；
                    // 特性灰度关时隐藏，scr_entry_tap{entry:"minutes_exit"}）
                    if app.screeningAvailable != false { // v5.0 FR-50-34 开闸：仅服务端 404(false) 隐藏
                        screeningExitRow
                    }
                } else {
                    ProgressView().tint(PP.accentText)
                }
            }
            .task {
                await load()
                await probeScreening()   // v4.2 D13：E2 出口可用性探测（结果缓存 AppState，一次拉取）
            }
            // v4.2 F2-1：tier 变更（购买成功 free→pro）→ 立即重拉 minutes（≤3s 断言
            // post_purchase_visibility_within_3s；专用 publisher——其它 @Published 变更不误触发）
            .onReceive(app.tierChanged) { _ in
                Task { await load() }
            }
            // v4.2 F2-3：重评 done → 角色解锁来源自动重拉 + 滚到第二回合（其它来源走常驻入口按钮）
            .onChange(of: app.rereviewPhase) { _, phase in
                if phase == .done, app.rereviewFromRoleUnlock, !didAutoScrollSecondRound {
                    didAutoScrollSecondRound = true
                    Task {
                        await load()
                        scrollToSecondRoundTrigger += 1
                    }
                }
            }
            .onChange(of: scrollToSecondRoundTrigger) { _, _ in
                proxy.scrollTo("rt_second_round", anchor: .top)
            }
            .sheet(item: $editingOpinion) { op in
                opinionEditor(op)
            }
            .sheet(item: $rejectOpinion) { op in
                rejectSheet(op)
            }
            .sheet(isPresented: $showResumeSheet) {
                resumeReadonlySheet
            }
            // v4.2 D13 E2：纪要收尾出口 → 投递预演入口页（预绑定当前 dig 织入修订稿 dig_id）
            .navigationDestination(isPresented: $goScreening) {
                ScreeningEntryView(prebound: ScreeningSourceRef(digID: minutes?.dig_id, label: L10n("Roundtable weaving into revised manuscript")),
                                   entry: "minutes_exit")
            }
        }
    }

    // MARK: 数据加载

    private func load() async {
        let r: APIResult<RTMinutesBox> = await app.rtMinutes()
        if case .ok(let box) = r {
            minutes = box
            ledgers = box.dimension_ledgers ?? []
            checkCompletionTriggers(box)
            if !resumeLines.isEmpty { recomputePins() } // v4.2 F10：钉标记随最新意见集重算
        }
        lastProcessAt = Date()
    }

    // MARK: 1. 结论卡（常驻顶部——全场最重要的一句话永远找得到）

    private func conclusionCard(_ m: RTMinutesBox) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Conclusion of this roundtable"))
                    .font(PP.font(12, .bold)).foregroundColor(PP.accentText).tracking(1.2)
                Spacer()
                Text(L10n("Review completed"))
                    .font(PP.font(10, .bold)).foregroundColor(PP.green)
                    .padding(.horizontal, 8).padding(.vertical, 3)
                    .background(Capsule().fill(PP.green.opacity(0.14)))
            }
            Text(m.headline ?? "")
                .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            if let c = m.closing_statement, !c.isEmpty {
                Text(L10n("High level bandana: {0}", c))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 2. 座位条 Tab（L2：全选 + 五角色；免费态付费座位锁标）

    private func seatTabBar(_ m: RTMinutesBox) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                // 全选格 = 你的总览位（第六席隐喻——L2 不重复画椅子）
                Button {
                    selectedRole = nil
                } label: {
                    HStack(spacing: 6) {
                        Text(L10n("Select all"))
                            .font(PP.font(11, .semibold))
                            .foregroundColor(selectedRole == nil ? PP.textHi : PP.textMid)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 7)
                    .background(RoundedRectangle(cornerRadius: 12)
                        .fill(selectedRole == nil ? PP.accent.opacity(0.2) : PP.bgCard))
                }
                .buttonStyle(.plain)
                ForEach(m.roles) { role in
                    RTSeatChip(role: role.id,
                               locked: role.free != true && app.tier == "free",
                               selected: selectedRole == role.id) {
                        if role.free != true && app.tier == "free" {
                            // 点付费角色（免费账号）→ 直接弹付费墙（白盒情境：N 条意见 + 认领维度 + teaser）
                            showPaywall.wrappedValue = PaywallContext(
                                reason: .roundtableRole,
                                payload: PaywallPayload(role: role.id,
                                                        opinionCount: role.count,
                                                        teaser: role.teaser,
                                                        dimensions: role.dimensions,
                                                        entry: "seat_lock")) // v4.2 F3：rt_paywall_show entry
                        } else {
                            selectedRole = role.id
                        }
                    }
                }
            }
            .padding(.horizontal, 2)
        }
    }

    // MARK: 3. 八维雷达（全选态 8 轴；单选角色态 = 只画认领维度；free 态 D4-D8 灰 + 锁）

    private func radarCard(_ m: RTMinutesBox) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(selectedRole == nil ? L10n("Eight-dimensional radar") : L10n("Claim dimensions of {0}", RTRole.shorts[selectedRole ?? ""] ?? ""))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("Industry median as a reference"))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
            // 雷达数据：全选态用维度账本 display；单选态只画认领维度
            let axes = radarAxes(m)
            if !axes.isEmpty {
                RTDimensionRadar(axes: axes)
                    .frame(height: 230)
            }
            // 图例行（L4 色点 + 维度名 + 该维 industry_band 文案）
            VStack(spacing: 5) {
                ForEach(axes) { ax in
                    radarLegendRow(ax, m)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    private func radarAxes(_ m: RTMinutesBox) -> [RTDimPoint] {
        var dims: [String] = []
        if let role = selectedRole {
            dims = RTRole.dimensions[role] ?? []
        } else {
            dims = RTDimension.order
        }
        var out: [RTDimPoint] = []
        for d in dims {
            let ledger = ledgers.first(where: { $0.dimension == d })
            let locked = RTDimension.isFree(d) == false && app.tier == "free"
            out.append(RTDimPoint(dim: d,
                                  value: locked ? nil : (ledger?.display ?? ledger?.raw),
                                  locked: locked))
        }
        return out
    }

    private func radarLegendRow(_ ax: RTDimPoint, _ m: RTMinutesBox) -> some View {
        HStack(spacing: 7) {
            Circle().fill(axColor(ax)).frame(width: 6, height: 6)
            Text(RTDimension.names[ax.dim] ?? ax.dim)
                .font(PP.font(11)).foregroundColor(PP.textMid)
            Spacer()
            if ax.locked {
                Button {
                    showPaywall.wrappedValue = PaywallContext(
                        reason: .roundtableRole,
                        payload: PaywallPayload(role: selectedRole, dimensions: [ax.dim], entry: "radar_lock")) // v4.2 F3
                } label: {
                    HStack(spacing: 3) {
                        Image(systemName: "lock.fill").font(.system(size: 9))
                        Text(L10n("Unlock")).font(PP.font(10))
                    }
                    .foregroundColor(PP.textLow)
                }
                .buttonStyle(.plain)
            } else if let band = m.industry_bands?[ax.dim] {
                Text(L10n("Industry roughly{0}", band.band ?? L10n("Median")))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
        }
    }

    private func axColor(_ ax: RTDimPoint) -> Color {
        if ax.locked { return PP.textLow }
        if let role = selectedRole { return PP.rtRoleColor(role) }
        return RTDimension.isFree(ax.dim) ? PP.accentText : PP.violet
    }

    // MARK: v4.2 F10-2：当前简历只读视图（入口挂雷达图下方；sheet 内意见落点钉标记）

    private var resumeReadonlyEntry: some View {
        Button {
            Task { await loadResumeReadonly() }
            showResumeSheet = true
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "doc.text.magnifyingglass")
                    .font(.system(size: 13))
                    .foregroundColor(PP.accentText)
                Text(L10n("Current resume · Read only"))
                    .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                if pinCount > 0 {
                    Text(L10n("{0} comments", pinCount))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                }
                Image(systemName: "chevron.right").font(.system(size: 10)).foregroundColor(PP.textLow)
            }
            .padding(.horizontal, 12)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading) // 命中区 ≥44pt
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
        }
        .buttonStyle(.plain)
    }

    private var pinCount: Int {
        resumePins.filter { !$0.isEmpty }.count
    }

    /// 只读 sheet：ScrollView + 等宽排版（复用「版本全文」展示模式）；命中行行首钉标记（角色色环色小圆点并排）
    private var resumeReadonlySheet: some View {
        NavigationStack {
            Group {
                if resumeSheetLoading, resumeLines.isEmpty {
                    ProgressView().tint(PP.accentText).padding(.top, 60)
                } else if resumeLines.isEmpty {
                    Text(L10n("The full text of your resume has not been saved yet"))
                        .font(PP.font(13)).foregroundColor(PP.textLow).padding(.top, 60)
                } else {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 2) {
                            ForEach(Array(resumeLines.enumerated()), id: \.offset) { idx, line in
                                resumeLineRow(idx: idx, line: line)
                            }
                        }
                        .padding(16)
                    }
                }
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("Current resume · Read only"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { showResumeSheet = false } } }
        }
    }

    private func resumeLineRow(idx: Int, line: String) -> some View {
        let pins = idx < resumePins.count ? resumePins[idx] : []
        return HStack(alignment: .top, spacing: 6) {
            HStack(spacing: 3) {
                ForEach(pins, id: \.self) { role in
                    Circle().fill(PP.rtRoleColor(role)).frame(width: 5, height: 5) // 意见落点钉（角色色环色）
                }
            }
            .frame(width: 24, alignment: .leading)
            Text(line.isEmpty ? " " : line)
                .font(.system(size: 11, design: .monospaced)) // 等宽排版
                .foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    /// 拉取当前简历草稿全文（GET /api/resume/draft）+ 计算意见落点钉
    private func loadResumeReadonly() async {
        guard resumeLines.isEmpty else { return } // 已载入（minutes 重拉后 recomputePins 重算）
        resumeSheetLoading = true
        defer { resumeSheetLoading = false }
        let r: APIResult<ResumeDraftBox> = await app.api.request("GET", "/api/resume/draft")
        if case .ok(let box) = r {
            resumeLines = box.text.components(separatedBy: "\n")
            recomputePins()
        }
    }

    /// 钉标记重算（第一回合 + 第二回合全部意见的 evidence_quote 落点）
    private func recomputePins() {
        var pins = Array(repeating: [String](), count: resumeLines.count)
        guard let m = minutes else { resumePins = pins; return }
        for op in allOpinionsForPins(m) {
            guard let q = op.evidence_quote, !q.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  let role = op.role else { continue }
            if let idx = firstPinLine(quote: q), idx < pins.count {
                if !pins[idx].contains(role) { pins[idx].append(role) }
            }
        }
        resumePins = pins
    }

    private func allOpinionsForPins(_ m: RTMinutesBox) -> [RTOpinion] {
        var ops: [RTOpinion] = []
        for role in m.roles { ops.append(contentsOf: role.opinions ?? []) }
        ops.append(contentsOf: m.second_round?.items ?? []) // v4.2 F2：第二回合意见同样落钉
        return ops
    }

    /// evidence_quote → 行命中（引用是行内子串 / 引用跨行包含整行 / 前缀模糊兜底）
    private func firstPinLine(quote: String) -> Int? {
        let q = quote.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty else { return nil }
        for (i, line) in resumeLines.enumerated() {
            let l = line.trimmingCharacters(in: .whitespaces)
            guard !l.isEmpty else { continue }
            if l.contains(q) { return i } // 单行引用：行含引用
            if q.contains(l) { return i } // 跨行引用：引用含行
        }
        let head = String(q.prefix(10))
        if !head.isEmpty {
            for (i, line) in resumeLines.enumerated() {
                if line.contains(head) { return i } // 前缀模糊兜底
            }
        }
        return nil
    }

    // MARK: 4. 本次最狠的三条（跨角色高 impact disadvantage Top3）

    @ViewBuilder
    private func hottestCard(_ m: RTMinutesBox) -> some View {
        if let hot = m.hottest, !hot.isEmpty, selectedRole == nil {
            VStack(alignment: .leading, spacing: 9) {
                Text(L10n("The three most ruthless ones this time"))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                ForEach(hot.prefix(3)) { h in
                    Button {
                        if h.locked == true {
                            // 决策层的意见往往最狠——明写不藏（最强付费钩子）
                            showPaywall.wrappedValue = PaywallContext(
                                reason: .roundtableRole,
                                payload: PaywallPayload(role: h.role,
                                                        opinionCount: nil,
                                                        teaser: h.teaser,
                                                        dimensions: h.dimension.map { [$0] },
                                                        entry: "seat_lock")) // v4.2 F3：锁定意见条按 seat_lock 计
                        }
                        // 解锁态：tap 滚动定位（意见列表分组渲染，本版以单选过滤代替滚动定位）
                        else if let r = h.role { selectedRole = r }
                    } label: {
                        HStack(spacing: 8) {
                            Circle().fill(h.locked == true ? PP.textLow : PP.rtRoleColor(h.role ?? "")).frame(width: 6, height: 6)
                            Text(h.teaser ?? "")
                                .font(PP.font(12))
                                .foregroundColor(h.locked == true ? PP.textLow : PP.textMid)
                                .lineLimit(1)
                                .truncationMode(.tail)
                            Spacer()
                            if h.locked == true {
                                Image(systemName: "lock.fill").font(.system(size: 10)).foregroundColor(PP.textLow)
                            }
                        }
                        .padding(9)
                        .background(RoundedRectangle(cornerRadius: 10).fill(PP.bgCardHi))
                    }
                    .buttonStyle(.plain)
                }
            }
            .modifier(PP.cardBG())
        }
    }

    // MARK: 5. 意见列表（编辑主战场：角色分组 + 五 status 交互）

    private func opinionList(_ m: RTMinutesBox) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text(L10n("Review report")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("Process {0} / {1}", processedOf(m), totalOf(m)))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            }
            ForEach(m.roles.filter { selectedRole == nil || $0.id == selectedRole }) { role in
                roleGroup(role)
            }
        }
        .modifier(PP.cardBG())
    }

    private func roleGroup(_ role: RTRoleEntry) -> some View {
        VStack(alignment: .leading, spacing: 9) {
            // 组头：L3 头像 + 色环 + 头衔 + 意见计数 + 行业基准带徽标
            // v4.2 F2-2：第一回合存量组头角标「基于你修改前的版本」（依据 entry.based_on=="original"，逐字）
            HStack(spacing: 10) {
                RTRoleAvatar(role: role.id, size: 32)
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 6) {
                        Text(role.title ?? role.id)
                            .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                        if role.based_on == "original" {
                            PPBadge(text: L10n("Based on the version before you modified it"), tint: PP.textLow)
                        }
                    }
                    Text(L10n("{0} comments · Processed {1}", role.count ?? 0, role.processed ?? 0))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                }
                Spacer()
            }
            // v4.2 F4 grandfather 混合态：已 reveal 的意见（revealed_persist）全量渲染，
            // 未见的以 locked_count 计数 + 锁概要（已看过的到期不再锁回）
            if role.free != true && app.tier == "free" {
                if let ops = role.opinions, !ops.isEmpty {
                    ForEach(sortedOpinionList(ops)) { op in
                        OpinionCard(opinion: op,
                                    onTapEdit: { beginEdit(op) },
                                    onTapAdopt: { Task { await submit(op, "accepted", edited: nil) } },
                                    onTapReject: { markDwellStart(op); rejectOpinion = op },
                                    onTapDefer: { Task { await submit(op, "deferred", reason: L10n("Materials to be replenished")) } },
                                    onTapConvert: { markDwellStart(op); rejectOpinion = op },
                                    riseDelta: riseDelta(op))
                    }
                }
                if (role.opinions ?? []).isEmpty || (role.locked_count ?? 0) > 0 {
                    lockedRoleSummary(role)
                }
            } else {
                ForEach(sortedOpinions(role)) { op in
                    OpinionCard(opinion: op,
                                onTapEdit: { beginEdit(op) },
                                onTapAdopt: { Task { await submit(op, "accepted", edited: nil) } },
                                onTapReject: { markDwellStart(op); rejectOpinion = op },
                                onTapDefer: { Task { await submit(op, "deferred", reason: L10n("Materials to be replenished")) } },
                                onTapConvert: { markDwellStart(op); rejectOpinion = op },
                                riseDelta: riseDelta(op))
                }
            }
        }
        .padding(.top, 4)
        .overlay(alignment: .top) { Rectangle().fill(PP.bgCardHi).frame(height: 1) }
    }

    /// 组内排序：impact 降序、disadvantage 优先（§6.3-7；v4.2：列表函数化——grandfather 子集同排序复用）
    private func sortedOpinions(_ role: RTRoleEntry) -> [RTOpinion] {
        sortedOpinionList(role.opinions ?? [])
    }

    private func sortedOpinionList(_ ops: [RTOpinion]) -> [RTOpinion] {
        func rank(_ o: RTOpinion) -> Int {
            switch o.impact { case "high": return 0; case "mid": return 1; default: return 2 }
        }
        return ops.sorted {
            let ra = rank($0), rb = rank($1)
            if ra != rb { return ra < rb }
            let ta = $0.type == "disadvantage" ? 0 : 1
            let tb = $1.type == "disadvantage" ? 0 : 1
            if ta != tb { return ta < tb }
            return ($0.seq ?? 0) < ($1.seq ?? 0)
        }
    }

    /// 处理后该维涨幅浮标（§6.3-7：实际雷达涨幅 = 本次 B_dim 增量 × n/(n+m)，一位小数）
    private func riseDelta(_ op: RTOpinion) -> String? {
        guard let w = op.weight, w > 0, let st = op.status, st == "accepted" || st == "edited" else { return nil }
        let n = (ledgers.first(where: { $0.dimension == op.dimension })?.n ?? 1)
        let delta = Double(w) * Double(n) / Double(n + 2)
        return String(format: "+%.1f", delta)
    }

    private func lockedRoleSummary(_ role: RTRoleEntry) -> some View {
        Button {
            showPaywall.wrappedValue = PaywallContext(
                reason: .roundtableRole,
                payload: PaywallPayload(role: role.id,
                                        opinionCount: role.locked_count ?? role.count,
                                        teaser: role.teaser,
                                        dimensions: role.dimensions,
                                        entry: "seat_lock")) // v4.2 F3：rt_paywall_show entry
        } label: {
            VStack(alignment: .leading, spacing: 6) {
                Text(role.teaser ?? L10n("After unlocking, view all comments of this character"))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
                    .lineLimit(2)
                HStack(spacing: 5) {
                    Image(systemName: "lock.fill").font(.system(size: 10))
                    Text(lockedSummaryLine(role))
                        .font(PP.font(10))
                }
                .foregroundColor(PP.textLow)
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 10).fill(PP.bgCard))
        }
        .buttonStyle(.plain)
    }

    /// v4.2 F4：grandfather 混合态锁行（已 reveal 之外的 locked_count；纯锁态回退 count 全量计数）
    private func lockedSummaryLine(_ role: RTRoleEntry) -> String {
        if !(role.opinions ?? []).isEmpty {
            let n = role.locked_count ?? max(0, (role.count ?? 0) - (role.opinions ?? []).count)
            return L10n("There are still {0} comments to be unlocked · Re-review based on your latest modifications after unlocking", n)
        }
        return L10n("{0} comments · Re-evaluate based on your latest changes after unlocking", role.count ?? 0)
    }

    private func processedOf(_ m: RTMinutesBox) -> Int {
        let roles = m.roles.filter { selectedRole == nil || $0.id == selectedRole }
        return roles.compactMap { $0.processed }.reduce(0, +)
    }
    private func totalOf(_ m: RTMinutesBox) -> Int {
        let roles = m.roles.filter { selectedRole == nil || $0.id == selectedRole }
        return roles.compactMap { $0.count }.reduce(0, +)
    }

    // MARK: 5b. v4.2 F2-2 第二回合分区（dop_ 续评存货；组头角标「基于你的修改稿」+ 每条「较上一回合」徽标）

    @ViewBuilder
    private func secondRoundCard(_ m: RTMinutesBox) -> some View {
        if let sr = m.second_round, sr.exists == true {
            let items = sr.items ?? []
            if !items.isEmpty || (sr.locked_count ?? 0) > 0 {
                VStack(alignment: .leading, spacing: 9) {
                    HStack(spacing: 8) {
                        Text(L10n("Round 2 · Continuing Comments"))
                            .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                        // v4.2 F2-2：组头角标（依据 second_round.based_on=="snapshot"——逐字文案）
                        PPBadge(text: L10n("Based on your revised manuscript"), tint: PP.accentText)
                        Spacer()
                    }
                    if items.isEmpty {
                        // free 层：全部锁起（teaser + locked_count → 付费墙）
                        secondRoundLockedRow(sr)
                    } else {
                        ForEach(sortedOpinionList(items)) { op in
                            OpinionCard(opinion: op,
                                        onTapEdit: { beginEdit(op) },
                                        onTapAdopt: { Task { await submit(op, "accepted", edited: nil) } },
                                        onTapReject: { markDwellStart(op); rejectOpinion = op },
                                        onTapDefer: { Task { await submit(op, "deferred", reason: L10n("Materials to be replenished")) } },
                                        onTapConvert: { markDwellStart(op); rejectOpinion = op },
                                        riseDelta: riseDelta(op),
                                        deltaVsFirst: op.delta_vs_first == true) // v4.2 F2-2：差值徽标
                        }
                        // v4.2 F4 grandfather 混合态：已 reveal 之外的续评意见计数
                        if app.tier == "free", (sr.locked_count ?? 0) > 0 {
                            secondRoundLockedRow(sr)
                        }
                    }
                }
                .padding(.top, 4)
                .overlay(alignment: .top) { Rectangle().fill(PP.bgCardHi).frame(height: 1) }
                .id("rt_second_round") // v4.2 F2-3：重评完成后滚动锚点（proxy.scrollTo）
            }
        }
    }

    private func secondRoundLockedRow(_ sr: RTSecondRound) -> some View {
        Button {
            showPaywall.wrappedValue = PaywallContext(
                reason: .roundtableRole,
                payload: PaywallPayload(opinionCount: sr.locked_count,
                                        teaser: sr.teaser,
                                        entry: "seat_lock")) // v4.2 F3：锁定意见条按 seat_lock 计
        } label: {
            HStack(spacing: 5) {
                Image(systemName: "lock.fill").font(.system(size: 10))
                Text(L10n("{0} continuation comments to be unlocked · View all second round comments after unlocking", sr.locked_count ?? 0))
                    .font(PP.font(10))
                Spacer()
            }
            .foregroundColor(PP.textLow)
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 10).fill(PP.bgCard))
        }
        .buttonStyle(.plain)
    }

    // MARK: v4.2 F2-3/F2-4：重评状态条（横幅 / 常驻入口 / 失败卡——纪要页顶部常驻）

    @ViewBuilder
    private var rereviewStatusBar: some View {
        switch app.rereviewPhase {
        case .running:
            // 轮询期间轻横幅（逐字）：续评进行中——他们正在看你的修改稿
            HStack(spacing: 8) {
                ProgressView().tint(PP.accentText).controlSize(.small)
                Text(L10n("Continuation of review in progress - they are looking at your revised draft"))
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                Spacer()
            }
            .padding(.horizontal, 12).padding(.vertical, 8)
            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
        case .done:
            // 其它购买来源：纪要页常驻入口「听听他们的续评」（tap → 重拉 minutes + 滚到第二回合分区）
            if !app.rereviewFromRoleUnlock {
                Button {
                    Task { await openSecondRound() }
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "arrow.triangle.2.circlepath.circle.fill")
                            .font(.system(size: 14))
                        Text(L10n("Listen to their continued comments"))
                            .font(PP.font(13, .semibold))
                        Spacer()
                        Image(systemName: "chevron.right").font(.system(size: 11))
                    }
                    .foregroundColor(PP.accentText)
                    .padding(.horizontal, 12)
                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading) // 命中区 ≥44pt
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
                }
                .buttonStyle(.plain)
            }
        case .failed:
            rereviewFailedCard
        case .idle:
            EmptyView()
        }
    }

    /// v4.2 F2-4 失败态：纪要页顶部常驻卡「续评未完成，点击重试」+ 客服入口「联系支持」
    private var rereviewFailedCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                app.retryRereview() // 点击重拉 rereview 端点（服务端重启语义）
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.system(size: 13)).foregroundColor(PP.yellow)
                    Text(L10n("The review continuation is not completed, click to try again"))
                        .font(PP.font(13, .bold)).foregroundColor(PP.yellow)
                    Spacer()
                    Image(systemName: "arrow.clockwise").font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                .frame(minHeight: 44, alignment: .leading) // 命中区 ≥44pt
            }
            .buttonStyle(.plain)
            if let err = app.rereviewError, !err.isEmpty {
                Text(err)
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button(L10n("Contact support")) { openSupportMail() }
                .font(PP.font(11)).foregroundColor(PP.textLow)
                .padding(.top, 2)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.yellow.opacity(0.1).clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    /// 客服入口（邮件兑底——真实支持渠道随后续波次接入）
    private func openSupportMail() {
        guard let url = URL(string: "mailto:support@notetooffer.com") else { return }
        #if canImport(UIKit)
        UIApplication.shared.open(url)
        #endif
    }

    /// v4.2 F2-3：常驻入口 tap → 重拉 minutes + 滚到第二回合分区
    private func openSecondRound() async {
        await load()
        scrollToSecondRoundTrigger += 1
    }

    // MARK: 6. 评议实录（折叠；回看直播事件流）
    private func replayDisclosure(_ m: RTMinutesBox) -> some View {
        DisclosureGroup(isExpanded: $showReplay) {
            VStack(spacing: 6) {
                if replayEvents.isEmpty {
                    Text(L10n("Watch the live broadcast"))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                }
                ForEach(replayEvents.filter { $0.isReveal || $0.isTruncated || $0.isVerdict }) { ev in
                    HStack(alignment: .top, spacing: 8) {
                        Circle().fill(PP.rtRoleColor(ev.role ?? "")).frame(width: 5, height: 5).padding(.top, 5)
                        if ev.isVerdict {
                            Text(L10n("Review completed: {0}", ev.headline ?? ""))
                                .font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                        } else {
                            Text("\(RTRole.shorts[ev.role ?? ""] ?? "")\(L10nPunct.colon)\(ev.content ?? "")")
                                .font(PP.font(12)).foregroundColor(PP.textMid)
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 4)
                }
            }
            .padding(.top, 8)
        } label: {
            HStack {
                Text(L10n("Comment record ({0} items)", m.events_total ?? 0))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                Text(L10n("Watch the live broadcast"))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .modifier(PP.cardBG())
        .task {
            if replayEvents.isEmpty {
                var cursor = 0
                var all: [RTEvent] = []
                for _ in 0..<50 {
                    let r: APIResult<RTLiveBox> = await app.rtLive(cursor: cursor)
                    if case .ok(let box) = r {
                        all.append(contentsOf: box.events)
                        if box.events.isEmpty || box.cursor_max <= cursor { break }
                        cursor = box.cursor_max
                    } else { break }
                }
                replayEvents = all
            }
        }
    }

    // MARK: 7. 完成时刻卡（主/次级触发互斥只弹一次）

    private func completionCardVisible(_ m: RTMinutesBox) -> Bool {
        // 主触发：D1-D3 全部意见处理完（免费维度轮完）
        let freeRoles = m.roles.filter { $0.free == true }
        let allProcessed = !freeRoles.isEmpty && freeRoles.allSatisfy { ($0.processed ?? 0) >= ($0.count ?? 0) }
        if allProcessed && !completionCardShown { return true }
        // 次级触发：处理率 ≥ 2/3 且 90s 无新处理（一次性）
        let total = totalOf(m), processed = processedOf(m)
        if total > 0, Double(processed) / Double(total) >= 2.0 / 3.0,
           Date().timeIntervalSince(lastProcessAt) >= 90, !completionSecondaryShown {
            return true
        }
        return false
    }

    private func checkCompletionTriggers(_ m: RTMinutesBox) {
        if completionCardVisible(m) {
            let freeRoles = m.roles.filter { $0.free == true }
            let allProcessed = !freeRoles.isEmpty && freeRoles.allSatisfy { ($0.processed ?? 0) >= ($0.count ?? 0) }
            if allProcessed { completionCardShown = true } else { completionSecondaryShown = true }
        }
    }

    private var completionCard: some View {
        VStack(spacing: 10) {
            Image(systemName: "checkmark.seal.fill")
                .font(.system(size: 28)).foregroundColor(PP.green)
            Text(L10n("Machine and HR wheel revision completed. The next round is with the interviewer, hiring manager, and senior management."))
                .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                .multilineTextAlignment(.center)
            Button {
                showPaywall.wrappedValue = PaywallContext(
                    reason: .roundtableRole,
                    payload: PaywallPayload(entry: "complete_card")) // v4.2 F3：rt_paywall_show entry
            } label: {
                Text(L10n("See what they say"))
                    .font(PP.font(14, .semibold)).foregroundColor(PP.green)
                    .padding(.horizontal, 18).padding(.vertical, 9)
                    .background(RoundedRectangle(cornerRadius: 12).fill(PP.green.opacity(0.14)))
            }
            .buttonStyle(.plain)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 16)
        .modifier(PP.cardBG())
    }

    // MARK: 意见交互（op_ 前缀五 status；乐观更新 + 失败回滚由 reload 兜底）

    /// v4.2 F3：rt_card_dwell 计时起点（编辑开始——编辑器/拒绝申辩 sheet 打开都算处理开始）
    private func markDwellStart(_ op: RTOpinion) {
        cardDwellStart[op.id] = Date()
    }

    private func beginEdit(_ op: RTOpinion) {
        markDwellStart(op)
        editText = op.template?.pattern ?? ""
        editingOpinion = op
    }

    private func submit(_ op: RTOpinion, _ status: String, edited: String? = nil, reason: String? = nil) async {
        // v4.2 F3：单卡处理时长（编辑开始→提交）——rt_card_dwell {opinion_id, dwell_ms}
        if let started = cardDwellStart.removeValue(forKey: op.id) {
            let dwellMS = Int(Date().timeIntervalSince(started) * 1000)
            app.analyticsTrack("rt_card_dwell", payload: ["opinion_id": op.id, "dwell_ms": dwellMS])
        }
        let update = RTInteractUpdate(id: op.id, status: status, editedText: edited, reason: reason)
        let r: APIResult<RTInteractStateBox> = await app.rtSubmitOpinion(update)
        switch r {
        case .ok(let box):
            app.analyticsTrack("rt_opinion_process", role: op.role,
                               payload: ["action": status, "dimension": op.dimension])
            if let led = box.roundtable { ledgers = led }
            await load()
            lastProcessAt = Date()
        case .fail(let e):
            opError = e
        }
    }

    // MARK: 编辑器（§6.3-7：TextEditor 预填 pattern；【】槽位高亮下方提示；残留拦截）

    private func opinionEditor(_ op: RTOpinion) -> some View {
        VStack(spacing: 14) {
            Capsule().fill(PP.textLow.opacity(0.4)).frame(width: 40, height: 5).padding(.top, 10)
            HStack {
                RTRoleAvatar(role: op.role ?? "", size: 34)
                VStack(alignment: .leading, spacing: 2) {
                    Text(RTRole.titles[op.role ?? ""] ?? "").font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                    Text("\(RTDimension.names[op.dimension] ?? op.dimension) · \(op.type == "disadvantage" ? L10n("Disadvantages") : L10n("Advantages"))")
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                }
                Spacer()
            }
            // 原意见 + 证据引用
            Text(op.content).font(PP.font(12)).foregroundColor(PP.textMid)
            if let q = op.evidence_quote, !q.isEmpty {
                Text(L10n("Original resume text: \"{0}\"", q))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(RoundedRectangle(cornerRadius: 8).fill(PP.bgCard))
            }
            // 编辑器
            VStack(alignment: .leading, spacing: 6) {
                TextEditor(text: $editText).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                    .font(PP.font(14))
                    .foregroundColor(PP.textHi)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 110)
                    .padding(8)
                    .background(RoundedRectangle(cornerRadius: 10).fill(PP.bgCard))
                if let hints = op.template?.slots_hint, !hints.isEmpty {
                    Text(L10n("Fill in the blank prompt: {0}", hints.joined(separator: L10nPunct.list)))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                }
                Text(L10n("Example: {0}", op.template?.example_filled ?? ""))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                if let n = remainingSlots {
                    Text(L10n("There are {0} blanks left: delete this paragraph or fill it in", n))
                        .font(PP.font(11, .bold)).foregroundColor(PP.red)
                }
            }
            // 双提交路径：填槽提交（+2，accepted）/ 改写落地（+1，edited）
            Button {
                Task { await submit(op, "accepted", edited: editText) }
                editingOpinion = nil
            } label: {
                PPPrimaryButton(title: L10n("Slot-filling submission (+2)"), loading: false)
            }
            .buttonStyle(.plain)
            .disabled(remainingSlots != nil)
            Button {
                Task { await submit(op, "edited", edited: editText) }
                editingOpinion = nil
            } label: {
                Text(L10n("Rewrite the template structure and implement it (+1)"))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
            Button(L10n("Not processed yet")) { editingOpinion = nil }
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .padding(.bottom, 10)
        }
        .padding(.horizontal, 18)
        .background(PP.bg.ignoresSafeArea())
    }

    /// 【】残留计数（残留 → 拦截填槽提交）
    private var remainingSlots: Int? {
        let n = editText.components(separatedBy: "【").count - 1
        return n > 0 ? n : nil
    }

    // MARK: 拒绝/转换 sheet（reason 必填——「说不通」申辩留档 / 「其实没那么稳」转劣势）

    private func rejectSheet(_ op: RTOpinion) -> some View {
        VStack(spacing: 14) {
            Capsule().fill(PP.textLow.opacity(0.4)).frame(width: 40, height: 5).padding(.top, 10)
            Text(op.type == "advantage" ? L10n("Not that stable?") : L10n("This opinion doesn’t make sense?"))
                .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Write a reason - it has been recorded in your defense and kept in the minutes."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            TextEditor(text: $rejectText).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(14))
                .foregroundColor(PP.textHi)
                .scrollContentBackground(.hidden)
                .frame(minHeight: 80)
                .padding(8)
                .background(RoundedRectangle(cornerRadius: 10).fill(PP.bgCard))
            Button {
                let status = op.type == "advantage" ? "converted" : "rejected"
                Task { await submit(op, status, edited: nil, reason: rejectText) }
                rejectOpinion = nil
                rejectText = ""
            } label: {
                PPPrimaryButton(title: L10n("Submit a plea"), loading: false)
            }
            .buttonStyle(.plain)
            .disabled(rejectText.trimmingCharacters(in: .whitespaces).isEmpty)
            Button(L10n("Return")) { rejectOpinion = nil; rejectText = "" }
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .padding(.bottom, 10)
        }
        .padding(.horizontal, 18)
        .background(PP.bg.ignoresSafeArea())
    }

    // MARK: v4.2 D13 E2：投递预演出口（次级行——与 1+1 就绪处同文案）

    /// P3 主按钮区附近次级行：拿着这份简历去投？先预演一遍 →（预绑定当前 dig 织入修订稿）
    private var screeningExitRow: some View {
        Button {
            app.analyticsTrack("scr_entry_tap", payload: ["entry": "minutes_exit"])
            goScreening = true
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "doc.text.magnifyingglass")
                    .font(.system(size: 13))
                    .foregroundColor(PP.blue)
                Text(L10n("Submit with this resume? Rehearse it first →"))
                    .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                Image(systemName: "chevron.right").font(.system(size: 10)).foregroundColor(PP.textLow)
            }
            .padding(.horizontal, 12)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading) // 命中区 ≥44pt
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
        }
        .buttonStyle(.plain)
    }

    /// 特性可用性探测（nil 时拉一次 /screening/resumes——结果缓存 AppState 全局单源）
    private func probeScreening() async {
        if app.screeningAvailable == nil {
            await app.screeningResumes()
        }
    }
}

// MARK: - 意见卡（§6.3-7 结构：上半类型标签+content+证据引用+行业带小字；下半操作行五键）
// v4.2 F2-2：deltaVsFirst——第二回合意见「较上一回合」差值小徽标；
// v4.2 F3：维度涨幅浮标出场上升动画（Reduce Motion 直显），动画播完埋 rt_score_rise_shown。

struct OpinionCard: View {
    @EnvironmentObject var app: AppState // v4.2 F3：rt_score_rise_shown 埋点
    let opinion: RTOpinion
    var onTapEdit: () -> Void
    var onTapAdopt: () -> Void
    var onTapReject: () -> Void
    var onTapDefer: () -> Void
    var onTapConvert: () -> Void
    var riseDelta: String?
    var deltaVsFirst: Bool = false // v4.2 F2-2：第二回合意见「较上一回合」差值徽标（delta_vs_first）
    @State private var riseVisible = false
    @State private var riseFired = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            // 上半
            HStack(spacing: 6) {
                Text(opinion.type == "disadvantage" ? L10n("[Disadvantage]") : L10n("[Advantage]"))
                    .font(PP.font(10, .bold))
                    .foregroundColor(opinion.type == "disadvantage" ? PP.red : PP.green)
                Text(L10n("{0} · Industry overview {1}", RTDimension.names[opinion.dimension] ?? opinion.dimension, opinion.industry_band ?? L10n("Median")))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                if deltaVsFirst {
                    // v4.2 F2-2：「较上一回合」差值小徽标（依据 delta_vs_first——逐字文案）
                    PPBadge(text: L10n("Compared to the previous round"), tint: PP.violet)
                }
                Spacer()
                if let d = riseDelta {
                    // 维度涨幅浮标（实际雷达涨幅，一位小数；出场上升渐显——Reduce Motion 直显）
                    Text(d)
                        .font(PP.font(11, .bold)).foregroundColor(PP.green)
                        .opacity(riseVisible ? 1 : 0)
                        .offset(y: riseVisible ? 0 : 6)
                }
            }
            Text(opinion.content)
                .font(PP.font(14)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            if let q = opinion.evidence_quote, !q.isEmpty {
                Text(L10n("Original resume text: \"{0}\"", q))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .padding(6)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(RoundedRectangle(cornerRadius: 7).fill(PP.bgCard))
            }
            if let st = opinion.status, st != "pending" {
                statusMark(st)
            }
            // 下半操作行（interact 语义）
            if opinion.status == nil || opinion.status == "pending" {
                if opinion.type == "advantage" {
                    HStack(spacing: 8) {
                        opButton(L10n("Very confident"), PP.green, onTapAdopt)      // 确认优势不加记（w=0，仅计处理率）
                        opButton(L10n("Actually not that stable"), PP.yellow, onTapConvert) // converted（reason 必填）
                    }
                } else {
                    VStack(spacing: 7) {
                        HStack(spacing: 8) {
                            // 0 槽模板显「采纳」直落 +2；≥1 槽点击进编辑态预填模板
                            opButton(slotCount == 0 ? L10n("Adopt(+2)") : L10n("Follow the template and land (+2)"), PP.green, slotCount == 0 ? onTapAdopt : onTapEdit)
                            opButton(L10n("Landed after editing (+1)"), PP.accent, onTapEdit)
                        }
                        HStack(spacing: 8) {
                            opButton(L10n("Doesn't make sense"), PP.textLow, onTapReject)
                            opButton(L10n("Materials to be replenished"), PP.textLow, onTapDefer)
                        }
                    }
                }
            }
        }
        .padding(11)
        .background(RoundedRectangle(cornerRadius: 12).fill(PP.bgCard))
        .onAppear { fireRiseIfNeeded() }
        .onChange(of: riseDelta) { _, _ in fireRiseIfNeeded() }
    }

    /// v4.2 F3：分数上升动画播完 → rt_score_rise_shown {dimension, delta}
    /// （维度涨幅浮标 0.4s 上升渐显；Reduce Motion → 直显直埋；每张卡只埋一次）
    private func fireRiseIfNeeded() {
        guard let d = riseDelta, !riseFired else { return }
        riseFired = true
        let delta = Double(d.replacingOccurrences(of: "+", with: "")) ?? 0
        if reduceMotion {
            riseVisible = true
            app.analyticsTrack("rt_score_rise_shown", payload: ["dimension": opinion.dimension, "delta": delta])
            return
        }
        withAnimation(.easeOut(duration: 0.4)) { riseVisible = true }
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 400_000_000) // 动画播完再上报
            app.analyticsTrack("rt_score_rise_shown", payload: ["dimension": opinion.dimension, "delta": delta])
        }
    }

    private var slotCount: Int {
        opinion.template?.pattern?.components(separatedBy: "【").count ?? 1
    }

    private func opButton(_ title: String, _ tint: Color, _ action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(PP.font(12, .semibold)) // v4.2 F11.3：操作行 11pt → 12pt（命中区 ≥44pt 由外层卡承担）
                .foregroundColor(tint)
                .padding(.horizontal, 10).padding(.vertical, 8) // 行高 +4（6→8 上下各 +2）
                .background(RoundedRectangle(cornerRadius: 8).fill(tint.opacity(0.12)))
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private func statusMark(_ st: String) -> some View {
        HStack(spacing: 5) {
            switch st {
            case "accepted":
                Label(slotCount == 0 ? L10n("Confirmed") : L10n("Has landed"), systemImage: "checkmark.circle.fill")
                    .foregroundColor(PP.green)
            case "edited":
                Label(L10n("Rewritten and implemented"), systemImage: "pencil.circle.fill")
                    .foregroundColor(PP.accentText)
            case "rejected":
                Label(L10n("Credited to your defense"), systemImage: "bubble.left.circle.fill")
                    .foregroundColor(PP.textMid)
            case "deferred":
                Label(L10n("Materials to be replenished"), systemImage: "clock.circle.fill")
                    .foregroundColor(PP.yellow)
            case "converted":
                Label(L10n("Marked as a disadvantage"), systemImage: "arrow.triangle.2.circlepath.circle.fill")
                    .foregroundColor(PP.yellow)
            default:
                EmptyView()
            }
            if let reason = opinion.reason, !reason.isEmpty {
                Text(L10nPunct.quoted(reason))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                    .lineLimit(1)
            }
        }
        .font(PP.font(10, .semibold))
    }
}

// MARK: - 八维雷达（Charts.swift RadarChartView 的 8 轴扩展形态；顶点正上顺时针 D1→D8）

struct RTDimPoint: Identifiable {
    let dim: String
    let value: Double?      // nil = 锁定（free 态 D4-D8）
    var locked: Bool = false
    var id: String { dim }
}

struct RTDimensionRadar: View {
    let axes: [RTDimPoint]
    @State private var progress: CGFloat = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        GeometryReader { geo in
            let c = CGPoint(x: geo.size.width / 2, y: geo.size.height / 2)
            let r = min(geo.size.width, geo.size.height) / 2 - 28
            ZStack {
                // 4 圈网格
                ForEach(1...4, id: \.self) { ring in
                    Polygon(points: axisPoints(c, r * CGFloat(ring) / 4))
                        .stroke(PP.textLow.opacity(0.18), lineWidth: 0.8)
                }
                // 轴线 + 轴标签
                ForEach(Array(axes.enumerated()), id: \.element.dim) { i, ax in
                    let p = point(c, r, i, count: axes.count)
                    Path { $0.move(to: c); $0.addLine(to: p) }
                        .stroke(PP.textLow.opacity(0.15), lineWidth: 0.7)
                    Text(ax.dim)
                        .font(PP.font(9, .semibold))
                        .foregroundColor(axColor(ax))
                        .position(labelPos(c, r, i, count: axes.count))
                }
                // 数据多边形（锁定轴不画值——free 态 D4-D8 灰锁）
                let valuePoints = axes.enumerated().compactMap { i, ax -> CGPoint? in
                    guard let v = ax.value else { return nil }
                    return point(c, r * CGFloat(max(min(v, 100), 0)) / 100, i, count: axes.count)
                }
                if valuePoints.count >= 3 {
                    Polygon(points: valuePoints)
                        .fill(radarTint.opacity(0.25 * progress))
                        .overlay(Polygon(points: valuePoints).stroke(radarTint, lineWidth: 1.6))
                }
                // 锁定轴角标
                ForEach(Array(axes.enumerated()), id: \.element.dim) { i, ax in
                    if ax.locked {
                        Image(systemName: "lock.fill")
                            .font(.system(size: 9))
                            .foregroundColor(PP.textLow)
                            .position(point(c, r * 0.6, i, count: axes.count))
                    }
                }
            }
            .task {
                if reduceMotion { progress = 1 } else {
                    withAnimation(.easeInOut(duration: 0.5)) { progress = 1 }
                }
            }
        }
    }

    private var radarTint: Color {
        axes.first { !$0.locked }.map { axColor($0) } ?? PP.accent
    }

    private func axColor(_ ax: RTDimPoint) -> Color {
        ax.locked ? PP.textLow : (RTDimension.isFree(ax.dim) ? PP.accentText : PP.violet)
    }

    private func point(_ c: CGPoint, _ radius: CGFloat, _ index: Int, count: Int) -> CGPoint {
        // 顶点正上（-90°）顺时针
        let angle = -Double.pi / 2 + (Double(index) / Double(count)) * 2 * .pi
        return CGPoint(x: c.x + radius * CGFloat(cos(angle)),
                       y: c.y + radius * CGFloat(sin(angle)))
    }

    private func labelPos(_ c: CGPoint, _ r: CGFloat, _ index: Int, count: Int) -> CGPoint {
        let p = point(c, r + 14, index, count: count)
        return p
    }

    private func axisPoints(_ c: CGPoint, _ radius: CGFloat) -> [CGPoint] {
        (0..<axes.count).map { point(c, radius, $0, count: axes.count) }
    }
}

/// 正多边形 Shape
struct Polygon: Shape {
    let points: [CGPoint]
    func path(in rect: CGRect) -> Path {
        guard points.count >= 3 else { return Path() }
        var path = Path()
        path.move(to: points[0])
        for p in points.dropFirst() { path.addLine(to: p) }
        path.closeSubpath()
        return path
    }
}
