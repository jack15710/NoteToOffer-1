// OnePlusOneResumeView.swift — 1+1 简历页（v3.10.0 PRD v1.4 FR6.3 新建）。
//
// 唯一入口 = 深挖结果页主按钮 P3（或「跳过，直接生成」，同流水线）。
// 页面结构（自上而下）：页头 → 分数条（随 tab 切换，两把尺子分开标注）→ 生成等待区（轮询）
// → 双 tab → 预览区（免费：定位摘要+每节首 1 条锁定）→ 付费墙卡（免费）→
// 全量交付区（订阅：三件套+导出+去投递；R7 对账差异逐条标注）→ 按需生成区（订阅）。
//
// 状态机：免费未出稿→等待；免费已出稿→预览+付费墙；订阅→全量+按需生成；付费成功即时刷新。
import SwiftUI

struct OnePlusOneResumeView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    @State private var status: OnePlus1StatusBox?
    @State private var error: APIError?
    @State private var notStarted = false   // 还没有生成任务（引导回深挖结果页主按钮）
    @State private var tab = 0            // 0 = 简历 1 · 现方向；1 = 简历 2 · 转向
    @State private var pollTask: Task<Void, Never>?
    @State private var busyOnDemand = false
    @State private var onDemandDirection = ""
    @State private var onDemandJD = ""
    // v3.13.0 FR-C：付费墙配置（CTA 价格与 founding 行数据源；一次拉取随轮询）
    @State private var paywall: OPOPaywallBox?

    // v3.14.0 FR-B：对照开关（交付版 / 对照原文；paid 且有 diff 时可用）
    @State private var compareMode = false
    @State private var goApply = false
    // v4.2 D13 E2 主锚点：两份简历就绪处 → 投递预演（预绑定当前 tab 的 1+1 产物版本）
    @State private var goScreening = false

    // 分数气泡
    @State private var bubbleKind: ScoreBubbleKind?

    private var paid: Bool { app.isPaid }
    private var currentDoc: OnePlus1StatusBox.OnePlus1Doc? {
        tab == 0 ? status?.resume_1 : status?.resume_2
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let error { PPErrorBanner(error: error) { } }

                // v3.13.0 FR-C2 页面守卫：无 reported 深挖（简历 Tab 直达且从未完成分析）⇒ 全页引导态，
                // 不再展示空分数条/灰锁带；已有生成任务（从深挖结果页主按钮/跳过路径进来）不拦。
                if needsDigGuard {
                    digGuardCard
                } else {
                    // ① 页头（FR6.5：1+1 命名规范）
                    header

                    if let st = status, st.state == "done" {
                        // v3.14.0 FR-B B4-1 第一屏顺序：版本卡 → 分数条 → 改动摘要卡（diff 前置）→ 正文
                        versionCard(st)
                        scoreBar(st)
                        diffSummaryCard(st)

                        // 差异过小引导（B4-4：把「看不出差别」变成行动指引）
                        smallDiffGuide(st)

                        // v4.2 D13 E2 主锚点：两份简历就绪处——次级行卡片（同文案；tap 预绑定该产物版本；
                        // 产物 history_id 经 /screening/resumes 的 source 行解析（resume_1 / resume_2）；
                        // 特性灰度关时隐藏，scr_entry_tap{entry:"minutes_exit"}）
                        if app.screeningAvailable != false { // v5.0 FR-50-34 开闸：仅服务端 404(false) 隐藏
                            screeningExitRow
                        }
                    }

                    // ③ 生成等待区 / 失败态 / 未发起空态
                    if notStarted {
                        notStartedCard
                    } else if let st = status, st.state != "done" {
                        waitingCard(st)
                    }

                    // ④⑤ 双 tab + 纪律/思路卡 + 预览/全量（含对照开关）
                    if let st = status, st.state == "done" {
                        tabPicker
                        if tab == 0 { disciplineLine } else { rebuildThesisCard(st) }
                        compareToggle(st)
                        if compareMode, let d = currentDiff(st) {
                            diffCompareView(d)
                        } else if let doc = currentDoc {
                            resumeDoc(doc, st: st)
                        }

                        // ⑥ 订阅墙 CTA（免费；v3.13.0 FR-C：全页唯一红色解锁入口）
                        if !paid {
                            paywallCard
                        }

                        // ⑦ 全量交付区（订阅）：三件套 + 导出 + 去投递 + R7 对账差异
                        if paid {
                            deliveryExtras(st)
                        }

                        // ⑧ 尾部主线 CTA（v3.14.0 P3 断链修复；v3.14.1 FR-D4 诚实化：去开模拟面试 / 去投递）
                        tailCTAs
                    }
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("1+1 can send resume"))
        .navigationBarTitleDisplayMode(.inline)
        .task {
            await ensureDigState()
            if paywall == nil { await loadPaywallOnce() }
            await probeScreening()   // v4.2 D13 E2：就绪处出口可用性探测（结果缓存 AppState）
            await startPolling()
        }
        // v4.0 §6.5：方向白盒确认卡 sheet
        .sheet(isPresented: $showDirectionConfirm) {
            directionConfirmSheet
                .environmentObject(app)
        }
        .onDisappear { pollTask?.cancel() }
        .sheet(item: $bubbleKind) { kind in
            ScoreBubbleSheet(kind: kind,
                             segments: app.latestDig?.interact?.segments,
                             s0: app.latestDig?.score_cards?.resume?.total ?? 0)
        }
        // 付费成功即时刷新（付费墙关闭后重拉——免费层升订阅态立即全量）
        .onReceive(app.$tier) { _ in
            Task { await refreshOnce() }
        }
        // v3.14.0：尾部「去投递」（ApplyBoard 为功能性选择器——sheet 呈现）
        .sheet(isPresented: $goApply) {
            if let dig = app.latestDig {
                ApplyBoardView(dig: dig)
            }
        }
        // v4.2 D13 E2：就绪处出口 → 投递预演入口页（预绑定当前 tab 的 1+1 产物版本）
        .navigationDestination(isPresented: $goScreening) {
            ScreeningEntryView(
                prebound: ScreeningSourceRef(
                    label: tab == 0 ? L10n("Resume 1 · Enhanced version of current direction") : L10n("Resume 2 · Moving to a customized version"),
                    sourceHint: tab == 0 ? "resume_1" : "resume_2"),
                entry: "minutes_exit")
        }
    }

    // MARK: v3.14.0 FR-B B4 辅助

    /// 当前 tab 的 diff（tab0→diff_1，tab1→diff_2）
    private func currentDiff(_ st: OnePlus1StatusBox) -> DiffBox? {
        tab == 0 ? st.diff_1 : st.diff_2
    }

    /// 「X 天前」
    private static func agoText(_ iso: String) -> String {
        let f = ISO8601DateFormatter()
        guard let d = f.date(from: iso) else { return String(iso.prefix(10)) }
        let sec = Date().timeIntervalSince(d)
        if sec < 3600 { return L10n("Just now") }
        if sec < 86400 { return L10n("{0} hr ago", Int(sec / 3600)) }
        if sec < 30 * 86400 { return L10n("{0} days ago", Int(sec / 86400)) }
        return String(iso.prefix(10))
    }

    // MARK: ① 页头

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Text(L10n("1+1 can send resume")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                PPBadge(text: "1+1", tint: PP.accentText)
            }
            // v4.0 §6.5：首次出现处的内嵌解释（逐字）
            Text(L10n("The same material can be used to generate two resumes, the targeted version and the overseas investment version."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(PP.cardBG())
    }

    // MARK: v3.14.0 FR-B B4：版本卡（渲染存量 snapshot_version + created_at + N 处改动——数据已在手）
    private func versionCard(_ st: OnePlus1StatusBox) -> some View {
        var parts: [String] = []
        if let v = st.snapshot_version { parts.append(L10n("Snapshot v{0}", v)) }
        if let created = st.created_at, !created.isEmpty {
            parts.append(L10n("Generated {0}", Self.agoText(created)))
        }
        if let stats = (st.diff_1 ?? st.diff_2)?.stats {
            let n = stats.added + stats.rewritten
            if n > 0 { parts.append(L10n("{0} changes", n)) }
        }
        return HStack(spacing: 8) {
            Image(systemName: "doc.badge.clock").font(.system(size: 14)).foregroundColor(PP.accentText)
            Text(parts.isEmpty ? L10n("1 piece of broad-application base + 1 piece of pivot version") : parts.joined(separator: " · "))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            Spacer()
            if let kind = st.job_kind, kind == "ondemand" {
                PPBadge(text: L10n("Customized version on demand"), tint: PP.yellow)
            }
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.accentSoft.opacity(0.5).clipShape(RoundedRectangle(cornerRadius: 11)))
    }

    /// 改动摘要卡（diff 前置；免费=数字+前3条标题，订阅=数字+进入正文对照入口）
    @ViewBuilder
    private func diffSummaryCard(_ st: OnePlus1StatusBox) -> some View {
        if let d = currentDiff(st) {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(L10n("Summary of changes · Check against your original manuscript")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    if let stats = d.stats {
                        Text(L10n("Change {0} · Delete {1} · Leave {2} lines", stats.added + stats.rewritten, stats.removed, stats.kept))
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                    }
                }
                if let titles = d.titles, !titles.isEmpty {
                    ForEach(titles, id: \.self) { t in
                        Label(t, systemImage: "pencil.and.outline")
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                    }
                }
                if paid, d.blocks != nil {
                    Text(L10n("Use the \"Contrast original text\" switch below to view line by line (delete red strikethrough · add/rewrite green background · keep gray, click on the line to see the reason)"))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                } else {
                    Button {
                        showPaywall.wrappedValue = PaywallContext(reason: .onePlusOne)
                    } label: {
                        Text(L10n("Subscribe to unlock line-by-line comparisons · Reasons for each change →"))
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                }
            }
            .modifier(PP.cardBG())
        }
    }

    /// 差异过小引导（B4-4：added+rewritten < 5 时出现——把「看不出差别」变成行动指引）
    @ViewBuilder
    private func smallDiffGuide(_ st: OnePlus1StatusBox) -> some View {
        if let stats = st.diff_1?.stats, stats.added + stats.rewritten < 5,
           let processed = app.latestDig?.interact {
            let confirmed = processed.segments.filter { $0.status == "adopted" || $0.status == "edited" }.count
            VStack(alignment: .leading, spacing: 8) {
                Label(L10n("There are only {0} changes this time - there are only {1} additions you have confirmed", stats.added + stats.rewritten, confirmed), systemImage: "info.circle.fill")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.yellow)
                Text(L10n("If you want to make the difference bigger: implement more modifications to the minutes (under the zero-new fact rule, the size of the difference is determined by the amount of confirmation - this is a characteristic, but it must be stated)."))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                NavigationLink {
                    DirectionReportView(dig: app.latestDig)
                } label: {
                    Text(L10n("More implementation of the minutes →")).font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            }
            .modifier(PP.cardBG())
        }
    }

    /// 简历 1 顶部纪律一行（B4-2）
    private var disciplineLine: some View {
        Text(L10n("Resume 1: Only add, don’t modify or delete - green is your confirmation, supplement and expression upgrade, and no line of the original text has been deleted."))
            .font(PP.font(11)).foregroundColor(PP.textLow)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(9)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    /// 简历 2 重构思路卡（B4-3：rebuild_thesis + structure_2 五项 + focus_2 占比条）
    @ViewBuilder
    private func rebuildThesisCard(_ st: OnePlus1StatusBox) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Refactoring ideas · Why reorganize like this")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            if let thesis = st.resume_2?.rebuild_thesis, !thesis.isEmpty {
                Text(thesis)
                    .font(PP.font(12)).foregroundColor(PP.textHi)
                    .lineSpacing(3)
            } else {
                Text(L10n("The old version of the product does not have a reconstruction idea field - it can be regenerated once."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            if let checks = st.structure_2?.checks {
                let names = [L10n("Directional perspective summary pinned to top"), L10n("Relevant experience prerequisite"), L10n("Term alignment"), L10n("Transferable skill segments"), L10n("Metric language")]
                HStack(spacing: 6) {
                    ForEach(Array(checks.prefix(5).enumerated()), id: \.offset) { i, hit in
                        Label(names[min(i, 4)], systemImage: hit ? "checkmark.circle.fill" : "circle.dashed")
                            .font(PP.font(9))
                            .foregroundColor(hit ? PP.green : PP.textLow)
                            .lineLimit(1)
                    }
                }
            }
            if let ratio = st.focus_2?.related_ratio {
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("Related content proportion {0}%", Int(ratio * 100)))
                        .font(PP.font(11)).foregroundColor(PP.textMid)
                    GeometryReader { g in
                        ZStack(alignment: .leading) {
                            Capsule().fill(PP.bgCardHi).frame(height: 6)
                            Capsule().fill(PP.green).frame(width: g.size.width * ratio, height: 6)
                        }
                    }
                    .frame(height: 6)
                    if let note = st.focus_2?.removed_note, !note.isEmpty {
                        Text(L10n("Deletion instructions: {0}", note)).font(PP.font(10)).foregroundColor(PP.textLow)
                    }
                }
            }
        }
        .modifier(PP.cardBG())
    }

    /// 对照开关（B4-1：交付版 / 对照原文；订阅且有 diff 时可用——免费置灰引导升级）
    @ViewBuilder
    private func compareToggle(_ st: OnePlus1StatusBox) -> some View {
        let canCompare = paid && currentDiff(st)?.blocks != nil
        HStack(spacing: 10) {
            Picker(L10n("Present"), selection: $compareMode) {
                Text(L10n("Application version")).tag(false)
                Text(canCompare ? L10n("Check the original text") : L10n("Check (Subscribe)")).tag(true)
            }
            .pickerStyle(.segmented)
            .disabled(!canCompare)
        }
        .padding(.horizontal, 2)
    }

    /// 对照视图（删除行红删线 / 新增改写绿底 / 保留灰显；点行展开 reason——B4-1 视觉口径）
    private func diffCompareView(_ d: DiffBox) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if let stats = d.stats {
                Text(L10n("Change {0} · Delete {1} · Keep {2} lines · Original {3} lines → Deliver {4} lines", stats.added + stats.rewritten, stats.removed, stats.kept, stats.orig_lines, stats.new_lines))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            }
            ForEach(d.blocks ?? []) { b in
                diffRow(b)
            }
            if d.blocks == nil || d.blocks?.isEmpty == true {
                Text(L10n("The old version of the product does not have a line-by-line diff field - just regenerate it once."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder
    private func diffRow(_ b: DiffBlockBox) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            if b.op == "rewrite" {
                Text(b.before ?? "").font(PP.font(12)).foregroundColor(PP.red).strikethrough()
                HStack(spacing: 4) {
                    Image(systemName: "arrow.down").font(.system(size: 9)).foregroundColor(PP.green)
                    Text(b.after ?? "").font(PP.font(13)).foregroundColor(PP.textHi)
                }
            } else if b.op == "add" {
                HStack(spacing: 4) {
                    Image(systemName: "plus").font(.system(size: 10)).foregroundColor(PP.green)
                    Text(b.after ?? "").font(PP.font(13)).foregroundColor(PP.textHi)
                }
            } else if b.op == "remove" {
                Text(b.before ?? "").font(PP.font(12)).foregroundColor(PP.textLow).strikethrough()
            } else {
                Text(b.after ?? "").font(PP.font(12)).foregroundColor(PP.textLow)
            }
            if let reason = b.reason, !reason.isEmpty {
                Text("· \(reason)").font(PP.font(10)).foregroundColor(PP.accentText)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(rowBg(b).opacity(rowBgOpacity(b)).clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    private func rowBg(_ b: DiffBlockBox) -> Color {
        switch b.op {
        case "add", "rewrite": return PP.green
        case "remove": return PP.red
        default: return PP.bgCardHi
        }
    }

    private func rowBgOpacity(_ b: DiffBlockBox) -> Double {
        switch b.op {
        case "add", "rewrite": return 0.10
        case "remove": return 0.08
        default: return 0.6
        }
    }

    /// 尾部主线 CTA（P3 断链修复；FR-D4 诚实化）：去开一场模拟面试（切 Tab + 自动开舱）+ 去投递
    private var tailCTAs: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                // v3.14.1 FR-D4：尾部 CTA 止血——旧版只切 Tab 不推舱，用户切过去还要再找
                // 「开一场」入口（断链半程）。复用深链中枢 pendingInterviewLaunch（与成长页
                // 入口卡同动线）：切面试 Tab + 自动推入面试舱开局面板，一步到位。
                // 门禁安全：能走到 1+1 页 = 必然完成过深挖 = 简历在场，hasResume 门禁必过。
                app.pendingTab = .interview        // 铁律 5：切 Tab
                app.pendingInterviewLaunch = AppState.InterviewLaunchRequest()  // v4.5（03 §0.1）：请求载荷化——面试 Tab onReceive 消费 → 自动推入面试舱
            } label: {
                // v3.14.1 FR-D4：文案诚实化（决策 #18-B）——旧版新简历话术双重虚假
                //（出题用的是深挖时旧简历；真接通是 v3.15 FR-G1）；本版止血 = 诚实 + 自动开舱。
                PPPrimaryButton(title: L10n("Go have a mock interview →"), height: 48)
            }
            .buttonStyle(.plain)
            Button {
                goApply = true
            } label: {
                Label(L10n("Go to application → (select direction and position search terms)"), systemImage: "paperplane.fill")
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .modifier(PP.cardBG())
    }

    // MARK: ② 分数条

    private func scoreBar(_ st: OnePlus1StatusBox) -> some View {
        // v3.13.0 FR-A：分数条改用平滑展示口径（A7-1）——服务端 _display 优先（出分口权威），
        // nil（旧服务端/老结果）回退客户端镜像（同公式，A7-2）。
        // 过渡与增量保留一位小数（78.6 → 95.3 · 已确认 +16.8）；分数本体取整（转向匹配/海投通用）。
        let s0Raw = app.latestDig?.score_cards?.resume?.total ?? app.latestDig?.scores.resume ?? 0
        let processed = app.latestDig?.interact.map { InteractMath.processedCount($0.segments) } ?? 0
        let mirror = InteractMath.onePlus1Display(s0Raw: s0Raw,
                                                 finalRaw: st.resume_1_final ?? 0,
                                                 processed: processed)
        let s0d = st.s0_display ?? mirror.s0
        let fd = st.resume_1_final_display ?? mirror.final
        let delta = st.confirmed_bonus_display ?? mirror.delta
        let m2d = st.m2_display.map { Int($0.rounded()) } ?? InteractMath.smoothInt(Double(st.m2 ?? 0), n: 5)
        return Group {
            if tab == 0 {
                Button {
                    if let card = app.latestDig?.score_cards?.resume {
                        bubbleKind = .resumeBaseline(card)
                    }
                } label: {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text("\(s0d, specifier: "%.1f") → \(fd, specifier: "%.1f")").font(PP.font(22, .bold)).foregroundColor(PP.textHi)
                        Text(L10n("· Confirmed +{0}", String(format: "%.1f", delta))).font(PP.font(12)).foregroundColor(PP.textMid)
                        Spacer()
                        Image(systemName: "info.circle").font(.system(size: 13)).foregroundColor(PP.textLow)
                    }
                }
                .buttonStyle(.plain)
            } else {
                Button {
                    if let mf = st.match_factors {
                        bubbleKind = .match(mf, m2: st.m2 ?? 0)
                    }
                } label: {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(L10n("Pivot match {0}", m2d)).font(PP.font(22, .bold)).foregroundColor(PP.textHi)
                        Text(L10n("· Broad-application {0}", Int(s0d.rounded()))).font(PP.font(12)).foregroundColor(PP.textMid)
                        Spacer()
                        Image(systemName: "info.circle").font(.system(size: 13)).foregroundColor(PP.textLow)
                    }
                }
                .buttonStyle(.plain)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: ③ 未发起空态（从简历 Tab 直达且从未生成过——唯一入口在深挖结果页主按钮）

    private var notStartedCard: some View {
        VStack(spacing: 12) {
            Image(systemName: "doc.badge.plus")
                .font(.system(size: 30)).foregroundColor(PP.accentText)
            Text(L10n("Please complete a roundtable review first")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
            // v3.13.0 FR-C2：与全页守卫同族文案（有 reported 深挖但无生成任务——先纪要落地再生成；
            // v4.2 F13.1：管线名统一圆桌语境）
            Text(L10n("The more modifications that are implemented in the minutes, the higher the quality of the generation - go back to the report page to make the modifications, and then click \"Generate 1+1 resume that can be posted\""))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
            NavigationLink {
                DirectionReportView(dig: app.latestDig)
            } label: {
                // v3.14.1 FR-D5：话术收敛——notStarted 卡两套话术
                //（有 reported 报告 → 去纪要落地修改；确无 → 开始第一场圆桌评审；
                //（旧版引导话术退役）
                Text(app.latestDig == nil ? L10n("Start your first roundtable review") : L10n("Go to the minutes and make changes →"))   // v4.2 F13.1/F13.2：深挖术语退役
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .frame(maxWidth: .infinity)
        .padding(24)
        .modifier(PP.cardBG())
    }

    // MARK: ③ 等待区（异步轮询 + 阶段文案，不阻塞）

    private func waitingCard(_ st: OnePlus1StatusBox) -> some View {
        VStack(spacing: 12) {
            if st.state == "failed" {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 30)).foregroundColor(PP.red)
                Text(L10n("Build failed to complete")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                Text(st.error ?? L10n("Unknown error")).font(PP.font(12)).foregroundColor(PP.textMid)
                Button {
                    // v3.14.1 FR-D1（1+1 半边）：重试真重启——旧版只 startPolling（failed 是终态
                    // 永远查不出新结果，「点了没反应」）；改 POST oneplus1 新 job（DirectionReportView
                    // startPipeline 同款幂等发起）后再轮询。
                    Task { await retryOnePlus1() }
                } label: {
                    Text(L10n("Retry")).font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            } else {
                ProgressView().tint(PP.accentText)
                // v4.2 术语红线：「正在生成」机器词族退役→出稿语境；F6.3：旧不实时长口径清零（诚实：一两分钟）
                Text(L10n("Two resumes are being published...")).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                Text(L10n("Two resumes + three-piece package (change notes/coverage report/interview defense cards) – usually one or two minutes"))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .multilineTextAlignment(.center)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(24)
        .modifier(PP.cardBG())
    }

    // MARK: ④ 双 tab

    private var tabPicker: some View {
        // v3.14.0 A6：版本词汇统一（简历 1 · 现方向增强版 / 简历 2 · 转向定制版——「版本 A/B」退役）
        Picker(L10n("Version"), selection: $tab) {
            Text(L10n("Resume 1 · Enhanced version of current direction")).tag(0)
            Text(L10n("Resume 2 · Moving to a customized version")).tag(1)
        }
        .pickerStyle(.segmented)
    }

    // MARK: ⑤ 预览区（免费）/ 全量（订阅）

    private func resumeDoc(_ doc: OnePlus1StatusBox.OnePlus1Doc, st: OnePlus1StatusBox) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            // 定位摘要（免费可见）
            if let pos = doc.positioning, !pos.isEmpty {
                Text(pos)
                    .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                    .padding(11)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
            // 各节（免费：首 1 条可见，其余锁定；订阅：全量）
            ForEach(doc.sections) { sec in
                VStack(alignment: .leading, spacing: 8) {
                    Text(sec.heading).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                    ForEach(Array(sec.items.enumerated()), id: \.offset) { idx, item in
                        if item.locked == true {
                            // v3.13.0 FR-C1：锁定条目 = 紧凑模糊占位行（30pt、错落宽度、ultraThin 毛玻璃、
                            // 无文字无锁图标）——只保留「下面还有内容」的视觉暗示；不再是点不动的灰字长条
                            // （每节首 1 条真实内容照旧免费可见）。
                            // v3.14.0-hotfix4：width 参数是 CGFloat，原「字面量 + Int 变量(idx)」混合
                            // 表达式使类型求解器组合爆炸（unable to type-check in reasonable time）——
                            // 拆为显式标注的 Int 子表达式 + 单点 CGFloat 转换；数值与错落节奏不变。
                            let stagger: Int = 96 + (idx * 37) % 128
                            LockedPlaceholderRow(width: CGFloat(stagger))
                        } else {
                            Text(item.text ?? "")
                                .font(PP.font(13)).foregroundColor(PP.textHi)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(10)
                                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                        }
                    }
                }
                .padding(12)
                .background(PP.bgCard.opacity(0.5).clipShape(RoundedRectangle(cornerRadius: 13)))
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: ⑥ 订阅墙 CTA（免费；v3.13.0 FR-C1：全页唯一解锁入口——红色加大主按钮真跳转，
    // 替代旧「灰长条点不动」；下方 founding 稀缺行（>0 才显示，置 0 整行隐藏——v1.5 FR-E 口径不变）；
    // 免费层说明不回流本页（保持在 MeView）。

    private var ctaPrice: String {
        // P-04 换价：服务端 pro 条目 price 为旧季卡口径——退役不读，固定四数字口径（$12.99/月起）
        L10n("Starting from $12.99/month")
    }

    private var foundingRemaining: Int? {
        guard let r = paywall?.founding_remaining, r > 0 else { return nil }
        return r
    }

    private var paywallCard: some View {
        VStack(spacing: 12) {
            Image(systemName: "lock.fill")
                .font(.system(size: 30))
                .foregroundColor(PP.red)
            Text(L10n("Subscribe to unlock full volume"))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            // 红色加大主按钮（48pt、红底白字）——点击真跳转付费墙（reason=onePlusOne）
            Button {
                showPaywall.wrappedValue = PaywallContext(reason: .onePlusOne)
            } label: {
                Text(L10n("Subscribe to unlock full volume · {0}", ctaPrice))
                    .font(PP.font(17, .semibold))
                    .foregroundColor(PP.onColor)
                    .frame(maxWidth: .infinity)
                    .frame(height: 48)
                    .background(PP.red.clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
            }
            .buttonStyle(.plain)
            // founding 稀缺行（founding_remaining>0 显示；置 0 整行隐藏）
            if let n = foundingRemaining {
                Text(L10n("Founding There are {0} spots left · First month $6.99", n))   // P-04：旧锁价话术退役 → 订阅 intro 价口径
                    .font(PP.font(11)).foregroundColor(PP.yellow)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(20)
        .modifier(PP.cardBG())
    }

    // MARK: v3.13.0 FR-C2 页面守卫（无 reported 深挖——简历 Tab 直达引导态）

    /// 无 reported 深挖：digState 在场优先（isReported 权威），未拉到按 latestDig 判；
    /// 已有 reported 深挖（含从深挖结果页主按钮/跳过路径进来）不拦。
    private var needsDigGuard: Bool {
        // v3.14.1 FR-A4：守卫尊重报告在场——latestDig 在场 = 有 reported 深挖的铁证，放行。
        //（修复形态：digState 旧值未回写时 + latestDig 在场，旧逻辑会误拦「请完成简历分析」。）
        if let s = app.digState { return !s.isReported && app.latestDig == nil }
        return app.latestDig == nil
    }

    private var digGuardCard: some View {
        VStack(spacing: 14) {
            Image(systemName: "doc.text.magnifyingglass")
                .font(.system(size: 40)).foregroundColor(PP.accent.opacity(0.7))
            Text(L10n("Please complete a roundtable review first"))   // v4.2 F13.1：管线名统一圆桌语境（「请完成简历分析」退役）
                .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
            Text(L10n("The content on this page comes from roundtable review results. Complete a roundtable review first, then come back to generate a 1+1 pitchable resume"))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
            // v3.14.1 FR-D5：话术收敛两套——latestDig 在场（有 reported 深挖）时按钮改
            //「查看最新报告」（守卫误拦时不引导重新开挖，去报告页继续主线路）；
            // 确无深挖才显示「开始第一次深挖」（旧版短话术退役）。
            if app.latestDig != nil {
                NavigationLink {
                    DirectionReportView(dig: app.latestDig)
                } label: {
                    PPPrimaryButton(title: L10n("View the latest report →"), height: 48)
                        .padding(.horizontal, 26)
                }
                .buttonStyle(.plain)
            } else {
                NavigationLink {
                    ReviewFlowV71View()
                } label: {
                    PPPrimaryButton(title: L10n("Start your first roundtable review"), height: 48)   // v4.2 F13.2：「开始第一次深挖」→「开始第一场圆桌评审」
                        .padding(.horizontal, 26)
                }
                .buttonStyle(.plain)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 60)
    }

    /// 守卫判定前置（v3.14.1 FR-A2：无条件刷新状态源——digState 非 nil（旧值）即跳过拉取，
    /// 会让守卫永远拿旧值误判；QA-1 死循环场景：成长 Tab 已拉过 → 深挖完成 → 此处不拉 → 误拦）
    private func ensureDigState() async {
        await app.loadDigState()
        if app.latestDig == nil, app.digState?.isReported == true {
            await app.loadLatestDig()
        }
    }

    // MARK: v4.2 D13 E2：投递预演出口（两份简历就绪处——次级行，与纪要收尾处同文案）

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

    /// 付费墙配置一次拉取（CTA 价格 + founding 行；支付通道状态同步缓存不在此页用）
    private func loadPaywallOnce() async {
        let r: APIResult<OPOPaywallBox> = await app.api.request("GET", "/api/paywall/config", auth: false)
        if case .ok(let v) = r { paywall = v }
    }

    // MARK: ⑦ 全量交付区（订阅）：三件套 + 导出 + R7 对账差异

    @ViewBuilder
    private func deliveryExtras(_ st: OnePlus1StatusBox) -> some View {
        // R7 对账差异（预计≠实得逐条标注——预计分与实得分不允许悄悄不一致）
        if let misses = st.r7_misses, !misses.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text(L10n("Differences in manuscript reconciliation · {0} confirmations are not weaved in", misses.count)).font(PP.font(14, .bold)).foregroundColor(PP.yellow)
                    Spacer()
                }
                Text(L10n("The following confirmed supplementary writings could not be incorporated into the main body of resume 1, and the corresponding points have been deducted (the estimated points are consistent with the actual points):"))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                ForEach(misses) { miss in
                    HStack(alignment: .top, spacing: 8) {
                        Text(miss.text).font(PP.font(12)).foregroundColor(PP.textMid).lineLimit(2)
                        Spacer()
                        PPBadge(text: "-\(Int(miss.points))", tint: PP.red)
                    }
                    .padding(9)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
            }
            .modifier(PP.cardBG())
        }

        // 三件套：改动说明
        if let doc = currentDoc, let logs = doc.change_log, !logs.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text(L10n("Change description · Every change has a basis")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                ForEach(logs) { log in
                    VStack(alignment: .leading, spacing: 3) {
                        Text(log.before).font(PP.font(11)).foregroundColor(PP.textLow)
                        HStack(spacing: 4) {
                            Image(systemName: "arrow.down").font(.system(size: 9)).foregroundColor(PP.accentText)
                            Text(log.after).font(PP.font(13)).foregroundColor(PP.textHi)
                        }
                        Text(log.reason).font(PP.font(11)).foregroundColor(PP.textMid)
                    }
                    .padding(10)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
            }
            .modifier(PP.cardBG())
        }

        // 三件套：覆盖报告（当前 tab 对应）
        if let cov = tab == 0 ? st.coverage_1 : st.coverage_2 {
            VStack(alignment: .leading, spacing: 8) {
                Text(L10n("Coverage report · Only include keywords if there is evidence")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                if let woven = cov.woven_keywords, !woven.isEmpty {
                    Text(L10n("Woven in: {0}", woven.joined(separator: L10nPunct.list)))
                        .font(PP.font(12)).foregroundColor(PP.green)
                }
                ForEach(cov.missing ?? []) { m in
                    HStack(alignment: .top, spacing: 6) {
                        PPBadge(text: m.keyword, tint: PP.yellow)
                        Text(m.note ?? L10n("The material has no evidence and is not hard-written.")).font(PP.font(11)).foregroundColor(PP.textMid)
                    }
                }
            }
            .modifier(PP.cardBG())
        }

        // 三件套：面试防守卡（两份简历合并展示）
        if let defs = st.defense_card, !defs.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text(L10n("Interview Defense Card · Every proposition has an answer")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                ForEach(defs) { d in
                    VStack(alignment: .leading, spacing: 4) {
                        HStack {
                            Text(d.claim).font(PP.font(13, .semibold)).foregroundColor(PP.textHi).lineLimit(1)
                            Spacer()
                            HeatDot(heat: d.risk == "green" ? "green" : d.risk == "yellow" ? "yellow" : "red")
                        }
                        Text(L10n("Your interviewer may ask: {0}", d.question)).font(PP.font(12)).foregroundColor(PP.textMid)
                        Text(d.answer_skeleton).font(PP.font(12)).foregroundColor(PP.textHi)
                    }
                    .padding(10)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
            }
            .modifier(PP.cardBG())
        }

        // M2 硬保证标注（转向 tab 且触发持平时）
        if tab == 1 && (st.m2_enforced ?? false) {
            Label(L10n("The thickness of the material in this direction is insufficient - the customized version follows the hard rule of \"only high, not low\" and is the same as the current version."), systemImage: "info.circle.fill")
                .font(PP.font(11)).foregroundColor(PP.yellow)
                .frame(maxWidth: .infinity, alignment: .leading)
                .modifier(PP.cardBG())
        }

        // 按需生成区（FR4：两个入口）
        directionSection   // v4.0 §6.5 方向区（主方向卡 + 新方向重评 + 双方向对比）
        onDemandSection
    }

    // MARK: v4.0 方向区（§6.5：主方向卡 + 新方向重评（pro）+ 白盒确认 + 双方向对比教育）

    @State private var showDirectionSheet = false
    @State private var directionTitle = ""
    @State private var directionJob: RTDirectionJobBox?
    @State private var directionBusy = false
    @State private var showDirectionConfirm = false
    @State private var priorDirectionResult: RTDirectionJobBox.RTDirectionResult?

    private var directionSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(L10n("Direction")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Spacer()
                // + 新方向按钮（pro；§6.5）
                Button {
                    if app.tier == "free" {
                        showPaywall.wrappedValue = PaywallContext(reason: .directionRereview)
                    } else {
                        showDirectionSheet = true
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "plus")
                        Text(L10n("New direction"))
                    }
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            }
            // 主方向卡
            if let dirs = app.latestDig?.directions, let main = dirs.first {
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L10n("Primary direction")).font(PP.font(10)).foregroundColor(PP.textLow)
                        Text(main.title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                    }
                    Spacer()
                    PPBadge(text: L10n("Current"), tint: PP.green)
                }
                .padding(11)
                .background(RoundedRectangle(cornerRadius: 11).fill(PP.bgCardHi))
            }
            // 方向重评结果（增量意见 + 加权雷达）
            if let res = directionJob?.result, directionJob?.state == "done" {
                directionResultCard(res)
            } else if directionJob?.state == "running" {
                // 等待态文案（术语表：禁「处理中/生成中」）
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("The panel is re-scoring in a new direction"))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                }
                .padding(10)
            } else if directionJob?.state == "failed" {
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("The re-evaluation of this direction is still in progress"))
                        .font(PP.font(12)).foregroundColor(PP.yellow)
                    if let e = directionJob?.error, !e.isEmpty {
                        Text(e).font(PP.font(10)).foregroundColor(PP.textLow)
                    }
                }
                .padding(10)
            }
            // 双方向对比教育卡（两方向以上时展示 §6.5-3）
            if let prev = priorDirectionResult, let cur = directionJob?.result,
               directionJob?.state == "done" {
                directionCompareCard(prev, cur)
            }
        }
        .modifier(PP.cardBG())
        .sheet(isPresented: $showDirectionSheet) {
            directionPickerSheet
        }
    }

    /// 方向选择 sheet（从 latestDig.directions 五卡选，或自定义输入）
    private var directionPickerSheet: some View {
        VStack(spacing: 12) {
            Capsule().fill(PP.textLow.opacity(0.4)).frame(width: 40, height: 5).padding(.top, 10)
            Text(L10n("Choose a new direction")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
            if let dirs = app.latestDig?.directions {
                ForEach(dirs.prefix(5)) { d in
                    Button {
                        directionTitle = d.title
                        showDirectionSheet = false
                        showDirectionConfirm = true
                    } label: {
                        HStack {
                            Text(d.title).font(PP.font(14)).foregroundColor(PP.textHi)
                            Spacer()
                            Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
                        }
                        .padding(12)
                        .background(RoundedRectangle(cornerRadius: 11).fill(PP.bgCard))
                    }
                    .buttonStyle(.plain)
                }
            }
            TextField(L10n("Or customize the input direction name"), text: $directionTitle)
                .font(PP.font(13))
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
            Button {
                guard !directionTitle.isEmpty else { return }
                showDirectionSheet = false
                showDirectionConfirm = true
            } label: {
                PPPrimaryButton(title: L10n("Next step"), loading: false)
            }
            .buttonStyle(.plain)
            .disabled(directionTitle.isEmpty)
            Spacer(minLength: 10)
        }
        .padding(.horizontal, 18)
        .background(PP.bg.ignoresSafeArea())
    }

    /// 生成前白盒确认卡（§6.5 逐字）
    private var directionConfirmSheet: some View {
        VStack(spacing: 14) {
            Capsule().fill(PP.textLow.opacity(0.4)).frame(width: 40, height: 5).padding(.top, 10)
            Text(L10n("Confirm before generating")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
            VStack(alignment: .leading, spacing: 8) {
                Text(L10n("The \"{0}\" direction version will be generated soon: all the content you have modified will be inherited; the three decision-making reviewers (interviewer, hiring manager, senior management) will re-evaluate according to this direction, and the AI ​​preliminary screening and HR dimension scores will also be recalculated according to the new direction - compared with the primary direction, this time they will focus on: {1}.", directionTitle, topFocusText))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                Text(L10n("Direction re-evaluation 30 copies per month (fair use) · Covers any real job search plan"))   // v4.2 F13.3：真实口径分列（禁「无限」进 UI）
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            .padding(12)
            .background(RoundedRectangle(cornerRadius: 12).fill(PP.bgCard))
            Button {
                showDirectionConfirm = false
                Task { await startDirection() }
            } label: {
                PPPrimaryButton(title: L10n("Start reevaluating"), loading: directionBusy)
            }
            .buttonStyle(.plain)
            .disabled(directionBusy)
            Button(L10n("Return")) { showDirectionConfirm = false }
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .padding(.bottom, 10)
        }
        .padding(.horizontal, 18)
        .background(PP.bg.ignoresSafeArea())
    }

    private var topFocusText: String {
        let focus = directionJob?.result?.top_focus ?? []
        return focus.compactMap { RTDimension.names[$0] }.joined(separator: L10nPunct.list).isEmpty
            ? L10n("The two heaviest dimensions in this direction") : focus.compactMap { RTDimension.names[$0] }.joined(separator: L10nPunct.list)
    }

    /// 方向重评结果卡（delta 意见 + 方向加权雷达 + 反转意见标记）
    private func directionResultCard(_ res: RTDirectionJobBox.RTDirectionResult) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("\"{0}\" direction · Review differences", directionTitle))
                .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
            if let rationale = res.weight_rationale {
                Text(rationale).font(PP.font(11)).foregroundColor(PP.textLow)
            }
            // 方向加权雷达（全 8 维重算）
            if let dims = res.dimension_scores {
                RTDimensionRadar(axes: RTDimension.order.map { d in
                    RTDimPoint(dim: d, value: dims[d], locked: false)
                })
                .frame(height: 190)
            }
            // delta 意见（relation 标记）
            ForEach(res.delta_opinions ?? []) { dop in
                VStack(alignment: .leading, spacing: 5) {
                    HStack(spacing: 6) {
                        Circle().fill(PP.rtRoleColor(dop.role ?? "")).frame(width: 6, height: 6)
                        Text(relationBadge(dop.relation))
                            .font(PP.font(9, .bold)).foregroundColor(relationColor(dop.relation))
                        Text(dop.vs_main ?? "")
                            .font(PP.font(10)).foregroundColor(PP.textMid)
                    }
                    Text(dop.content ?? "")
                        .font(PP.font(13)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(10)
                .background(RoundedRectangle(cornerRadius: 10).fill(PP.bgCard))
            }
        }
    }

    /// 双方向对比教育卡（§6.5-3 逐字模板）
    private func directionCompareCard(_ a: RTDirectionJobBox.RTDirectionResult, _ b: RTDirectionJobBox.RTDirectionResult) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("If you change the direction, the admission criteria will change."))
                .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
            let sa = weightedScore(a), sb = weightedScore(b)
            let top3 = top3Dims(a, b)
            Text(L10n("Your primary direction is {0} minutes, {1} direction is {2} minutes - the difference is {3}.", String(format: "%.0f", sa), directionTitle, String(format: "%.0f", sb), top3))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(11)
        .background(RoundedRectangle(cornerRadius: 11).fill(PP.bgCard))
    }

    /// D9 定案：方向加权分 = Σ(w_i × dim_i) / Σ(w_i)（客户端镜像；服务端为权威）
    private func weightedScore(_ res: RTDirectionJobBox.RTDirectionResult) -> Double {
        guard let w = res.direction_weights, let d = res.dimension_scores else { return 0 }
        var sum = 0.0, wsum = 0.0
        for dim in RTDimension.order {
            if let wi = w[dim], let di = d[dim] {
                sum += wi * di
                wsum += wi
            }
        }
        return wsum > 0 ? sum / wsum : 0
    }

    /// Top3 差异维度（两方向维度分差绝对值降序）
    private func top3Dims(_ a: RTDirectionJobBox.RTDirectionResult, _ b: RTDirectionJobBox.RTDirectionResult) -> String {
        guard let da = a.dimension_scores, let db = b.dimension_scores else { return L10n("Dimension weight") }
        let diffs = RTDimension.order.compactMap { d -> (String, Double)? in
            guard let va = da[d], let vb = db[d] else { return nil }
            return (d, abs(va - vb))
        }.sorted { $0.1 > $1.1 }.prefix(3)
        return diffs.compactMap { RTDimension.names[$0.0] }.joined(separator: L10nPunct.list)
    }

    private func relationBadge(_ r: String?) -> String {
        switch r {
        case "reversed": return L10n("Reverse")
        case "new": return L10n("New")
        case "stronger": return L10n("More important")
        case "weaker": return L10n("Weaken")
        default: return L10n("Difference")
        }
    }
    private func relationColor(_ r: String?) -> Color {
        switch r {
        case "reversed": return PP.green
        case "stronger": return PP.accent
        case "new": return PP.blue
        default: return PP.textLow
        }
    }

    private func startDirection() async {
        directionBusy = true
        defer { directionBusy = false }
        let r: APIResult<RTDirectionJobBox> = await app.rtDirectionStart(title: directionTitle)
        switch r {
        case .ok(let box):
            priorDirectionResult = directionJob?.result   // 双方向对比素材
            directionJob = box
            app.analyticsTrack("rt_direction_create", payload: ["direction_title": directionTitle])
            await pollDirection()
        case .fail(let e):
            error = e
        }
    }

    private func pollDirection() async {
        guard let id = directionJob?.task_id else { return }
        for _ in 0..<45 {   // 4s × 45
            let r: APIResult<RTDirectionJobBox> = await app.rtDirectionStatus(taskID: id)
            if case .ok(let box) = r {
                directionJob = box
                if box.state == "done" || box.state == "failed" { return }
            }
            try? await Task.sleep(nanoseconds: 4_000_000_000)
        }
    }

    // MARK: ⑧ 按需生成（订阅：选任意方向或贴 JD；额度 10 次/日）

    private var onDemandSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(L10n("Generated on demand · 10 times per day")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)   // v4.2 F13.3：「无限次（每日 10 次）」按真实口径改写——禁「无限」字样进 UI
                Spacer()
            }
            Text(L10n("Quote your latest confirmed version of the fact base - choose any direction or paste JD to generate a precise customized version"))
                .font(PP.font(11)).foregroundColor(PP.textMid)
            TextField(L10n("Direction (e.g.: Data Product Manager)"), text: $onDemandDirection)
                .font(PP.font(13))
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
            TextField(L10n("Or paste the target JD (optional)"), text: $onDemandJD, axis: .vertical)
                .font(PP.font(13))
                .lineLimit(2...4)
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
            Button {
                Task { await startOnDemand() }
            } label: {
                // v3.14.0 FR-B B3：死文案「回列表查看进度」退役——状态端点已覆盖 ondemand，
                // 发起后本页轮询至 done 自动刷新正文与 diff
                PPPrimaryButton(title: busyOnDemand ? L10n("Initiated, this page will be updated automatically...") : L10n("Generate customized version"), loading: busyOnDemand)
            }
            .buttonStyle(.plain)
            .disabled(busyOnDemand || (onDemandDirection.isEmpty && onDemandJD.isEmpty))
        }
        .modifier(PP.cardBG())
    }

    private func startOnDemand() async {
        busyOnDemand = true
        defer { busyOnDemand = false }
        var body: [String: Any] = [:]
        if !onDemandDirection.isEmpty { body["direction"] = onDemandDirection }
        if !onDemandJD.isEmpty { body["jd_text"] = onDemandJD }
        let r: APIResult<OnePlus1StartBox> = await app.api.request("POST", "/api/deepdig/ondemand", body: body)
        switch r {
        case .ok:
            // v3.14.0：发起后本页轮询至 done（OnePlus1Status 已认领 ondemand 任务——不再死等不存在的列表）
            notStarted = false
            await startPolling()
        case .fail(let e):
            error = e
        }
    }

    // MARK: 轮询（FR7：异步 + 阶段文案 + 进度感；禁止长转圈无反馈）

    private func startPolling() async {
        pollTask?.cancel()
        pollTask = Task {
            while !Task.isCancelled {
                let done = await refreshOnce()
                if done { break }
                try? await Task.sleep(nanoseconds: 4_000_000_000) // 4s 轮询
            }
        }
    }

    /// v3.14.1 FR-D1（1+1 半边）：failed 重试 = 真重启（新 job）——POST oneplus1 幂等发起
    /// （服务端冻结快照 + Round 2 任务；DirectionReportView startPipeline 同款）后进轮询。
    private func retryOnePlus1() async {
        let _: APIResult<OnePlus1StartBox> = await app.api.request("POST", "/api/deepdig/oneplus1", body: [:])
        await startPolling()
    }

    @discardableResult
    private func refreshOnce() async -> Bool {
        let r: APIResult<OnePlus1StatusBox> = await app.api.request("GET", "/api/deepdig/oneplus1/status")
        switch r {
        case .ok(let v):
            status = v
            return v.state == "done" || v.state == "failed"
        case .fail(let e):
            if e.code == "NOT_FOUND" {
                notStarted = true   // 空态引导（不是错误——用户还没点过主按钮）
                return true
            }
            error = e
            return true // 出错停止轮询（用户重试）
        }
    }
}


// MARK: - /api/paywall/config 本地解码（v3.13.0 FR-C：CTA 价格与 founding 行数据源；
// PaywallView 的 PaywallConfigBox 为文件私有，此处同款本地解码——table 复用 Models 的 PricingItem）
struct OPOPaywallBox: Codable {
    let table: [PricingConfig.PricingItem]
    let founding_remaining: Int?
    let payment_channel: String?
}

/// v3.13.0 FR-C1：锁定条目紧凑模糊占位行（30pt 高、错落宽度、ultraThinMaterial 毛玻璃、
/// 无文字无锁图标）——只保留「下面还有内容」的视觉暗示；每节首 1 条真实内容照旧免费可见。
struct LockedPlaceholderRow: View {
    let width: CGFloat
    var body: some View {
        RoundedRectangle(cornerRadius: 8)
            .fill(.ultraThinMaterial)
            .opacity(0.55)
            .frame(width: width, height: 30)
            .overlay(
                RoundedRectangle(cornerRadius: 8)
                    .fill(PP.bgCardHi.opacity(0.35))
            )
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityLabel(L10n("Lock content placeholder"))
    }
}
