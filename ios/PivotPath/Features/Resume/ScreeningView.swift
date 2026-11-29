// ScreeningView.swift — v4.2 D13 投递预演 · 对照报告页（七区 + 闸门态 + failed 复看）。
//
// 七区（自上而下）：
//   1.头部：吻合度大数字（44pt bold）+ 口径行（score_formula）+ 免责声明行（disclaimer——服务端下发
//     直接渲染，客户端不重复硬编码）+ 对照对象徽标「对照对象：{label}（used_text_hash 尾 4 位）」
//   2.AI 初筛官评语区：verdict_comment + 头像（蓝环扫描仪——复用座位条视觉）+ 署名「AI 初筛官」+ 头衔
//   3.命中区：term + class 徽标（hard=红系/core=accent/plus=textMid）+ evidence_quote 引用块（缩进+竖线）
//     + strength 标；weak 条目黄色小注「提了但浅——清单级出现」
//   4.缺失区：severity 徽标 + fix_hint；ever_did=true 高亮标「你其实做过但没写出来」
//   5.冗余区：DisclosureGroup 默认收起「冗余内容（{n}）」；条目 term + note
//   6.可解析性诊断：三项 ok/warn 清单（warn 黄点）+ notes；区底边界诚实注 11pt textLow
//   7.三处快改：quick_fixes 逐条 + 每条「去润色」→ scr_fix_tap → PolishView 预填改写任务
// 闸门态（gated=true）：头部 + 缺失关键词 chips 流（missing_terms）+ gate_line 收口行（服务端原文）+
//   主按钮「解锁完整对照」→ PaywallView(reason:.screeningFull, payload 扩展字段)；进闸门埋 scr_gate_hit。
// 整页 0.3s 渐显（无逐字动效）；Reduce Motion 直显。state=screening 复看：本页 2s 轮询 + 60s 兜底；
//   state=failed 复看：失败卡 + 重试（有参数=再 POST 同参；无参数兜底重拉）。
import SwiftUI

struct ScreeningView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// GET /screening?screening_id=（nil = 取最近一条）
    var screeningID: String? = nil
    /// 等待页完成直推时的在手状态（复看/轮询兜底仍以服务端拉取为准）
    var preload: ScreeningStatusBox? = nil

    @State private var box: ScreeningStatusBox?
    @State private var loadFailedMsg: String?
    @State private var timeoutMsg: String?
    @State private var sourceLabel: String?
    @State private var busy = false
    @State private var goPolish = false
    @State private var redundantExpanded = false

    // 埋点状态
    @State private var appeared = false
    @State private var viewStart = Date()
    @State private var trackedFirstView = false
    @State private var gateTracked = false
    @State private var pollStart = Date()
    @State private var firedDone = false

    private var report: ScreeningReport? { box?.report }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let box {
                    switch box.state {
                    case "reported":
                        if box.gated == true {
                            gateLayout(box)
                        } else {
                            fullReport(box)
                        }
                    case "screening":
                        inlineWaitCard
                    default: // failed
                        failureCard(box.error, fallback: loadFailedMsg)
                    }
                } else if let timeoutMsg {
                    failureCard(timeoutMsg, fallback: nil)
                } else if let loadFailedMsg {
                    failureCard(nil, fallback: loadFailedMsg)
                } else {
                    ProgressView().tint(PP.accentText).padding(.top, 80)
                }
            }
            .padding(16)
            // 整页渐显 0.3s（无逐字动效）；Reduce Motion 直显
            .opacity(appeared ? 1 : 0)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Comparison report"))
        .navigationBarTitleDisplayMode(.inline)
        .task {
            await load()
            if box?.state == "screening" { await pollLoop() }   // 复看进行中单（轮询至终态）
        }
        .onAppear {
            viewStart = Date()
            trackFirstRender()
            if reduceMotion {
                appeared = true
            } else {
                withAnimation(.easeIn(duration: 0.3)) { appeared = true }
            }
        }
        .onDisappear {
            sendDwell()
        }
        // 购买成功（tier 变更）→ 立即重拉（闸门态即时解除——「解锁后本轮立即呈现」）
        .onReceive(app.tierChanged) { _ in
            Task { await load() }
        }
        .navigationDestination(isPresented: $goPolish) {
            PolishView()
        }
    }

    // MARK: 1. 头部（吻合度大数字 + 口径 + 免责声明 + 对照对象徽标）

    private func headerSection(_ box: ScreeningStatusBox) -> some View {
        let score = box.score ?? report?.score ?? 0
        let tint: Color = score >= 70 ? PP.green : (score >= 45 ? PP.accentText : PP.red)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text("\(score)")
                    .font(PP.font(44, .bold)).foregroundColor(tint)
                Text(L10n("Degree of agreement"))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
            }
            if let f = report?.score_formula, !f.isEmpty {
                Text(f)
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let l = sourceLabel ?? preloadLabel(box), let h4 = box.hash4 {
                PPBadge(text: L10n("Comparison object: {0} ({1})", l, h4), tint: PP.blue)
            }
            // 免责声明行：服务端 disclaimer 下发直接渲染（客户端不重复硬编码该句）
            if let d = report?.disclaimer, !d.isEmpty {
                Text(d)
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .modifier(PP.cardBG())
    }

    /// 头部对照对象 label：在手状态视图先反查 /screening/resumes 缓存（按 used_text_hash 精确匹配）
    private func preloadLabel(_ box: ScreeningStatusBox) -> String? {
        guard let h = box.used_text_hash else { return nil }
        return app.screeningResumesCache?.resumes.first(where: { $0.text_hash == h })?.label
    }

    // MARK: 2. AI 初筛官评语区（座位条视觉——蓝环 + 头衔「AI 初筛 · 关键词扫描」）

    @ViewBuilder
    private func verdictCard(_ box: ScreeningStatusBox) -> some View {
        if let c = report?.verdict_comment, !c.isEmpty {
            HStack(alignment: .top, spacing: 10) {
                RTRoleAvatar(role: "ai_screen", size: 40)
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("AI preliminary screener"))
                        .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                    Text(RTRole.titles["ai_screen"] ?? L10n("AI preliminary screening · keyword scanning"))
                        .font(PP.font(10)).foregroundColor(PP.blue)
                    Text(c)
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                        .lineSpacing(3)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 14).fill(PP.bgCard))
        }
    }

    // MARK: 3. 命中区

    private func matchSection() -> some View {
        let matches = report?.matches ?? []
        return VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Hit({0})", matches.count))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            if matches.isEmpty {
                Text(L10n("This version does not meet any of the requirements for JD - first look at the missing area below and press Quick Change to fill it in."))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            }
            ForEach(matches) { m in
                matchRow(m)
            }
        }
        .modifier(PP.cardBG())
    }

    private func matchRow(_ m: ScreeningReport.Match) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text(m.term)
                    .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                classChip(classFor(m.term))
                strengthChip(m.strength)
            }
            // 证据引用块：缩进 + 竖线（简历原文证据）
            if let q = m.evidence_quote, !q.isEmpty {
                HStack(alignment: .top, spacing: 8) {
                    RoundedRectangle(cornerRadius: 2)
                        .fill(PP.green.opacity(0.85))
                        .frame(width: 3)
                    Text(L10nPunct.quoted(q))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(.leading, 10)
            }
            // weak 条目黄色小注（逐字）
            if m.strength == "weak" {
                Text(L10n("Mentioned but superficial - list-level appearance"))
                    .font(PP.font(11)).foregroundColor(PP.yellow)
                    .padding(.leading, 10)
            }
        }
        .padding(11)
        .background(RoundedRectangle(cornerRadius: 11).fill(PP.bgCardHi))
    }

    /// 命中条目的 class：matches 不带 class——从 jd_requirements 按 term 反查
    private func classFor(_ term: String) -> String? {
        report?.jd_requirements?.first(where: { $0.term == term })?.reqClass
    }

    // MARK: 4. 缺失区

    private func missingSection() -> some View {
        let items = report?.missing ?? []
        return VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Missing({0})", items.count))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            if items.isEmpty {
                Text(L10n("There is nothing missing in JD's requirements - the comparison is very complete."))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            }
            ForEach(items) { item in
                missingRow(item)
            }
        }
        .modifier(PP.cardBG())
    }

    private func missingRow(_ item: ScreeningReport.Missing) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Text(item.term)
                    .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                severityChip(item.severity)
            }
            if item.ever_did == true {
                // 高亮标（逐字）：做过但没写出来——快改收益最大的一类
                Label(L10n("You actually did it but didn’t write it down"), systemImage: "lightbulb.fill")
                    .font(PP.font(11, .bold)).foregroundColor(PP.accentText)
            }
            if let hint = item.fix_hint, !hint.isEmpty {
                Text(L10n("How to add: {0}", hint))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 11).fill(PP.bgCardHi))
    }

    // MARK: 5. 冗余区（DisclosureGroup 默认收起）

    @ViewBuilder
    private func redundantSection() -> some View {
        let items = report?.redundant ?? []
        if !items.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                DisclosureGroup(isExpanded: $redundantExpanded) {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(items) { item in
                            HStack(alignment: .top, spacing: 8) {
                                Text(item.term)
                                    .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                                Text(item.note ?? "")
                                    .font(PP.font(12)).foregroundColor(PP.textMid)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .padding(9)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(RoundedRectangle(cornerRadius: 9).fill(PP.bgCardHi))
                        }
                    }
                    .padding(.top, 6)
                } label: {
                    Text(L10n("Redundant content ({0})", items.count))
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                }
                .tint(PP.accentText)
            }
            .modifier(PP.cardBG())
        }
    }

    // MARK: 6. 可解析性诊断（三项 ok/warn + notes + 边界诚实注）

    @ViewBuilder
    private func parseSection() -> some View {
        if let pc = report?.parse_check {
            VStack(alignment: .leading, spacing: 10) {
                Text(L10n("Text parsability"))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                parseRow(L10n("Date format"), pc.date_format)
                parseRow(L10n("Contact information"), pc.contact)
                parseRow(L10n("Structure"), pc.structure)
                if let notes = pc.notes, !notes.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(notes, id: \.self) { n in
                            Label(n, systemImage: "info.circle")
                                .font(PP.font(11)).foregroundColor(PP.textMid)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .padding(.top, 2)
                }
                // 区底边界诚实注（逐字）
                Text(L10n("Based on the text content you submitted, excluding the original file layout"))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            .modifier(PP.cardBG())
        }
    }

    private func parseRow(_ name: String, _ status: String?) -> some View {
        let warn = status == "warn"
        return HStack(spacing: 8) {
            Circle()
                .fill(warn ? PP.yellow : PP.green)
                .frame(width: 7, height: 7)
            Text(name).font(PP.font(13)).foregroundColor(PP.textMid)
            Spacer()
            Text(warn ? L10n("Need to pay attention") : L10n("Normal"))
                .font(PP.font(11)).foregroundColor(warn ? PP.yellow : PP.textLow)
        }
        .padding(.vertical, 2)
    }

    // MARK: 7. 三处快改（quick_fixes ≤3 条 + 每条「去润色」→ PolishView 预填）

    @ViewBuilder
    private func quickFixSection() -> some View {
        let fixes = report?.quick_fixes ?? []
        if !fixes.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                Text(L10n("Quick change (at {0})", fixes.count))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Text(L10n("Sort by impact – make up for the most valuable first."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                ForEach(fixes) { fix in
                    quickFixRow(fix)
                }
            }
            .modifier(PP.cardBG())
        }
    }

    private func quickFixRow(_ fix: ScreeningReport.QuickFix) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Text(fix.term)
                    .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                severityChip(fix.severity)
                classChip(fix.reqClass)
            }
            if fix.ever_did == true {
                Label(L10n("You actually did it but didn’t write it down"), systemImage: "lightbulb.fill")
                    .font(PP.font(11, .bold)).foregroundColor(PP.accentText)
            }
            if let hint = fix.fix_hint, !hint.isEmpty {
                Text(hint)
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            // 去润色：scr_fix_tap 埋点 → AppState 预填 → PolishView 顶部快改任务卡
            Button {
                app.analyticsTrack("scr_fix_tap",
                                    payload: ["term": fix.term, "severity": fix.severity ?? ""])
                app.pendingPolishPrefill = PolishPrefillTask(term: fix.term, fixHint: fix.fix_hint ?? "")
                goPolish = true
            } label: {
                Label(L10n("To polish"), systemImage: "pencil.and.outline")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    .frame(minHeight: 44, alignment: .leading)   // 命中区 ≥44pt
            }
            .buttonStyle(.plain)
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 11).fill(PP.bgCardHi))
    }

    // MARK: 闸门态（gated=true——只渲染 头部 + 缺失词 chips + gate_line + 解锁主按钮）

    private func gateLayout(_ box: ScreeningStatusBox) -> some View {
        VStack(alignment: .leading, spacing: 16) {
            headerSection(box)
            gateBody(box)
        }
        .onAppear { fireGateHit(box) }
    }

    @ViewBuilder
    private func gateBody(_ box: ScreeningStatusBox) -> some View {
        let terms = report?.missing_terms ?? report?.paywall_payload?.missing_terms ?? []
        let counts = report?.counts
        let gp = report?.paywall_payload
        VStack(alignment: .leading, spacing: 14) {
            if !terms.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text(L10n("Missing keyword ({0})", terms.count))
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    // 纯词 chips 流（severity 降序——服务端已排）
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 86), spacing: 8)], alignment: .leading, spacing: 8) {
                        ForEach(terms, id: \.self) { t in
                            PPBadge(text: t, tint: PP.yellow)
                        }
                    }
                }
                .modifier(PP.cardBG())
            }
            // gate_line 收口行：服务端原文直渲染
            if let line = report?.gate_line, !line.isEmpty {
                Text(line)
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
                    .background(RoundedRectangle(cornerRadius: 12).fill(PP.bgCard))
            }
            Button {
                showPaywall.wrappedValue = PaywallContext(
                    reason: .screeningFull,
                    payload: PaywallPayload(
                        entry: "screening_full",
                        hits: counts?.hits ?? gp?.hits,
                        misses: counts?.misses ?? gp?.misses,
                        redundant: counts?.redundant ?? gp?.redundant,
                        missingTerms: terms.isEmpty ? nil : terms,
                        fixHintTeaser: gp?.fix_hint_teaser))
            } label: {
                PPPrimaryButton(title: L10n("Unlock full comparison"))
            }
            .buttonStyle(.plain)
        }
    }

    /// scr_gate_hit{fingerprint, screenings_count}——进闸门只发一次；计数异步拉取，永不阻塞渲染
    private func fireGateHit(_ box: ScreeningStatusBox) {
        guard !gateTracked else { return }
        gateTracked = true
        let fp = box.fingerprint8
        Task {
            let r: APIResult<ScreeningListBox> = await app.screeningList()
            var payload: [String: Any] = ["screenings_count": -1]
            if case .ok(let b) = r { payload["screenings_count"] = b.items.count }
            if let fp { payload["fingerprint"] = fp }
            app.analyticsTrack("scr_gate_hit", payload: payload)
        }
    }

    // MARK: 进行中复看（本页 2s 轮询 + 60s 兜底——紧凑等待卡，非圆桌剧场）

    private var inlineWaitCard: some View {
        VStack(spacing: 12) {
            RTRoleAvatar(role: "ai_screen", size: 56)
            Text(L10n("Comparing - Waiting"))
                .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
            ProgressView().tint(PP.accentText)
            Text(L10n("About 20 seconds·After completion, this page will automatically turn into a comparison report"))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 28)
        .modifier(PP.cardBG())
    }

    // MARK: 失败卡（state=failed 复看 / 60s 兜底 / 拉取失败——重试 + 返回）

    private func failureCard(_ serverError: String?, fallback: String?) -> some View {
        let msg = serverError ?? fallback ?? L10n("Unknown error, please try again")
        return VStack(spacing: 12) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 28)).foregroundColor(PP.red)
            Text(L10n("Rehearsal failed to complete"))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(msg)
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                Task { await retry() }
            } label: {
                PPPrimaryButton(title: L10n("Retry"), loading: busy, height: 44)
            }
            .buttonStyle(.plain)
            .disabled(busy)
            Button(L10n("Return")) { dismiss() }
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                .frame(minHeight: 44)
                .buttonStyle(.plain)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
        .modifier(PP.cardBG())
    }

    /// 重试：有上次提交参数 → 再 POST 同参（服务端自动重启该单）后轮询；
    /// 无参数（跨会话复看）→ 兜底重拉状态。scr_fail 只在真实失败终态时埋。
    private func retry() async {
        busy = true
        defer { busy = false }
        timeoutMsg = nil
        loadFailedMsg = nil
        if let p = app.lastScreeningParams {
            let r: APIResult<ScreeningStatusBox> = await app.screeningStart(
                digID: p.digID, historyID: p.historyID, jdText: p.jdText, intent: p.intent)
            if case .ok(let b) = r {
                if b.reused == true {
                    app.analyticsTrack("scr_reuse", payload: ["screening_id": b.screening_id ?? ""])
                }
                box = b
                if b.state == "screening" { await pollLoop() }
                return
            }
            if case .fail(let e) = r {
                app.analyticsTrack("scr_fail", payload: ["error_code": e.code])
                loadFailedMsg = e.message
                return
            }
        }
        await load()
    }

    // MARK: 全量报告（七区装配）

    private func fullReport(_ box: ScreeningStatusBox) -> some View {
        VStack(alignment: .leading, spacing: 16) {
            headerSection(box)
            verdictCard(box)
            matchSection()
            missingSection()
            redundantSection()
            parseSection()
            quickFixSection()
        }
    }

    // MARK: 徽标（class / severity / strength 小 chip）

    /// class 徽标：hard=红系 / core=accent / plus=textMid
    private func classChip(_ value: String?) -> some View {
        Group {
            switch value {
            case "hard":
                PPBadge(text: L10n("Rigid"), tint: PP.red)
            case "core":
                PPBadge(text: L10n("Core"), tint: PP.accentText)
            case "plus":
                PPBadge(text: L10n("Extra points"), tint: PP.textMid)
            default:
                EmptyView()
            }
        }
    }

    /// severity 徽标：high=红 / mid=黄 / low=灰
    private func severityChip(_ value: String?) -> some View {
        Group {
            switch value {
            case "high":
                PPBadge(text: L10n("High"), tint: PP.red)
            case "mid":
                PPBadge(text: L10n("Middle"), tint: PP.yellow)
            case "low":
                PPBadge(text: L10n("Low"), tint: PP.textMid)
            default:
                EmptyView()
            }
        }
    }

    /// strength 标：strong=绿 / weak=黄
    private func strengthChip(_ value: String?) -> some View {
        Group {
            switch value {
            case "strong":
                PPBadge(text: L10n("Solid"), tint: PP.green)
            case "weak":
                PPBadge(text: L10n("Shallow"), tint: PP.yellow)
            default:
                EmptyView()
            }
        }
    }

    // MARK: 数据与轮询

    private func load() async {
        let r: APIResult<ScreeningStatusBox> = await app.screeningStatus(id: screeningID)
        switch r {
        case .ok(let b):
            box = b
            loadFailedMsg = nil
        case .fail(let e):
            // 拉取失败但有在手状态（等待页直推）→ 按在手状态渲染，不出失败卡
            if let p = preload, box == nil { box = p } else if box == nil { loadFailedMsg = e.message }
        }
        await resolveLabel()
    }

    /// 对照对象 label：按 used_text_hash 反查 /screening/resumes 行（缓存优先，缺失时拉一次）
    private func resolveLabel() async {
        guard let h = box?.used_text_hash, sourceLabel == nil else { return }
        if let m = app.screeningResumesCache?.resumes.first(where: { $0.text_hash == h }) {
            sourceLabel = m.label
            return
        }
        let r: APIResult<ScreeningResumesBox> = await app.screeningResumes()
        if case .ok(let b) = r {
            sourceLabel = b.resumes.first(where: { $0.text_hash == h })?.label
        }
    }

    /// 本页轮询（复看进行中单）：2s × 30 = 60s 兜底；终态埋 scr_done / scr_fail
    private func pollLoop() async {
        pollStart = Date()
        var netErr: String?
        for _ in 0..<30 {
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            guard !Task.isCancelled else { return }
            let r: APIResult<ScreeningStatusBox> = await app.screeningStatus(id: screeningID ?? box?.screening_id)
            if case .ok(let b) = r {
                box = b
                if b.state == "reported" {
                    fireScrDone(b)
                    return
                }
                if b.state == "failed" {
                    app.analyticsTrack("scr_fail", payload: ["error_code": b.error ?? "SCREENING_FAILED"])
                    return
                }
            } else if case .fail(let e) = r {
                netErr = e.message   // 网络抖动静默继续（埋点纪律：永不阻塞）
            }
        }
        app.analyticsTrack("scr_fail", payload: ["error_code": "TIMEOUT"])
        timeoutMsg = netErr ?? L10n("Waiting for timeout - clicking Retry will automatically restart the order")
    }

    /// scr_done（本页轮询路径——elapsed 从本页起算）
    private func fireScrDone(_ b: ScreeningStatusBox) {
        guard !firedDone else { return }
        firedDone = true
        let ms = Int(Date().timeIntervalSince(pollStart) * 1000)
        var payload: [String: Any] = ["elapsed_ms": ms]
        if let c = b.report?.counts {
            if let h = c.hits { payload["hits"] = h }
            if let m = c.misses { payload["misses"] = m }
            if let r = c.redundant { payload["redundant"] = r }
        }
        if let s = b.score { payload["score"] = s }
        app.analyticsTrack("scr_done", payload: payload)
    }

    // MARK: 埋点（scr_report_view——首次渲染即发 screening_id；onDisappear 补发 dwell_ms）

    private var currentScreeningID: String? {
        screeningID ?? box?.screening_id
    }

    private func trackFirstRender() {
        guard !trackedFirstView, let id = currentScreeningID else { return }
        trackedFirstView = true
        app.analyticsTrack("scr_report_view", payload: ["screening_id": id])
    }

    private func sendDwell() {
        guard trackedFirstView, let id = currentScreeningID else { return }
        let ms = Int(Date().timeIntervalSince(viewStart) * 1000)
        app.analyticsTrack("scr_report_view", payload: ["screening_id": id, "dwell_ms": ms])
    }
}
