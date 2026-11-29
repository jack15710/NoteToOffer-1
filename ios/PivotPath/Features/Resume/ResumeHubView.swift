// ResumeHubView.swift — 简历 Tab 本体（v4.5 D2-1 P-20 重排：方向分组列表主体 + 深链消费中枢）。
// 结构（自上而下）：副行 → 方向卡列表（GET /api/directions 聚合口——SSOT §6.3，禁止拿评审推荐拼分组）
// → 评审推荐承接区（显式转正按钮，不是冒充分组）→ 深挖交付物轻排（下移 Section）
// → 投递预演记录 → 工具箱入口 → 底部「＋ 新建方向」；空态（无方向且无圆桌）PasteResumeView 直达。
import SwiftUI

struct ResumeHubView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    // v3.11.0 PRD v1.5 FR-D：版本史（GET /api/resume/history；服务端倒序；空态不渲染区块）
    // r13：本文件用本地 Codable 解码版本线新增字段（is_master/variant_of/variant_mode/template_id），
    // 不改 Core/Models.swift，避免与首页/主流程 agent 的共享模型改动冲突。
    @State private var history: ResumeLineBox?
    @State private var viewingVersion: ResumeLineBox.Version?
    @State private var viewingPrev: ResumeLineBox.Version?
    // r13：生成权益剩余（GET /api/resume/generate/quota；生成前提示“将消耗 1 次”）。
    @State private var generateRemaining: Int?
    // v3.14.0 FR-B：1+1 新鲜度副标题数据源（N 处改动 · 生成于 X 天前）
    @State private var opoSummary: OnePlus1StatusBox?
    // v4.2 D13 E3：投递预演记录（常驻分区——调 /screening/list 渲染；灰度关时整块隐藏）
    @State private var screeningItems: [ScreeningListItem]?
    @State private var goNewScreening = false
    // v4.5 D2-1：方向分组列表（GET /api/directions——SSOT 聚合口；nil=未拉取）
    @State private var directions: [DirectionListItem]?
    // 推荐承接区转正中（卡 id 去重防双击）
    @State private var promotingIDs: [String] = []
    @State private var promoteError: APIError?
    // Hub 卡「新建版本」生成中（2s×30 轮询窗口内标记）
    @State private var generatingIDs: [String] = []
    // 新建版本轮询任务句柄（2s × 30）——离场 cancel（try? sleep 吞取消信号，循环内需显式检查）
    @State private var newVersionTask: Task<Void, Never>?
    // v4.5 D2 深链消费中枢：pendingResumeRoute → 栈内路由（消费即置 nil）
    @State private var pushedRoute: AppState.ResumeRoute?

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    Text(L10n("Your directions and versions live here"))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                    // r59：v7.1 tools 入口整体下线（岗位对齐/方向探索/简历体检/Brag 工具暂时退役）。
                    historySection // r13：版本线常驻（不依赖是否已有圆桌；当前版本/历史版本随时可查）
                    if showEmptyState {
                        emptyState
                    } else {
                        directionListSection
                        digRecommendSection   // 评审推荐承接（显式转正动作——不冒充分组）
                        deliverablesSection   // 深挖交付物轻排（现有内容下移）
                    }
                    screeningRecordsSection   // ④ 投递预演记录（v5.0 开闸——服务端 404 灰态仍安全降级）
                    editModuleEntry      // ② v5.0 FR-50-31：简历编辑模块入口（「根据最新评审修复简历」；无评审时隐藏）
                    // v7.1 P0：整合随手记入口下线（02 §11.2 / 01 §7.2）；后端 merge API 保留，用户面不可达。
                    deepAssetFold        // ⑥ v5.0：深挖资产折叠区（AssetVault 九宫格——默认收起；工具页退役承接）
                    newDirectionEntry   // 底部「＋ 新建方向」
                }
                .padding(16)
                // 底部 Tab 安全区：最后一块（新建方向等）不被 Tab 遮挡；按页面显式加。
                .padding(.bottom, 90)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Resume"))
            .refreshable {
                await app.loadLatestDig()
                await loadDirections() // v4.5 D2-1：方向列表一并刷新（新建版本后返回刷新同口）
                await loadHistory() // v3.11.0 PRD v1.5 FR-D：版本史一并刷新
                await loadScreeningRecords() // v4.2 D13：预演记录一并刷新
            }
            // v3.11.0 PRD v1.5 FR-D：版本史加载（失败静默——空态不渲染区块）
            .task {
                await loadDirections()
                await loadHistory()
                await loadScreeningRecords() // v4.2 D13 E3：可用性探测 + 记录列表
            }
            // v4.5 D2-1：onAppear 重拉方向列表（新建版本/转正后返回刷新）
            .onAppear { Task { await loadDirections() } }
            .onDisappear { newVersionTask?.cancel() } // 新建版本轮询离场即停
            // v4.5 D2 深链消费中枢（Wave A 遗留点：pendingResumeRoute 栈内路由——消费即置 nil）
            .onReceive(app.$pendingResumeRoute) { route in
                if let route {
                    pushedRoute = route
                    app.pendingResumeRoute = nil
                }
            }
            // 栈内路由（newDirection / directionDetail / versionDetail——navigationDestination(item:) 模式）
            .navigationDestination(item: $pushedRoute) { route in
                switch route {
                case .newDirection(let family, let hint):
                    NewDirectionView(roleFamilyHint: family, titleHint: hint)
                case .directionDetail(let id):
                    DirectionDetailView(directionID: id)
                case .versionDetail(let historyID):
                    VersionDetailView(historyID: historyID)
                }
            }
            // v4.2 D13 E3：「新预演」→ 入口页（nil 预绑定 = 打开选择器）
            .navigationDestination(isPresented: $goNewScreening) {
                ScreeningEntryView(prebound: nil, entry: "resume_hub")
            }
        }
    }

    // MARK: v4.5 D2-1：方向分组列表（主体——GET /api/directions 聚合唯一口）

    /// 空态门：无方向且无圆桌报告（有其一即非空态——推荐承接区负责引导）
    private var showEmptyState: Bool {
        (directions ?? []).isEmpty && app.latestDig == nil && !app.latestDigLoading
    }


    private var directionListSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("My directions"))
                .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
            if let dirs = directions {
                if dirs.isEmpty {
                    // 有圆桌无方向：引导新建（不是空态屏——评审推荐承接区在下方接力）
                    Text(L10n("No directions yet. Start a roundtable review to get recommendations, or create one manually."))
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    ForEach(dirs) { d in
                        directionCard(d)
                    }
                }
            } else {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Loading directions…")).font(PP.font(11)).foregroundColor(PP.textLow)
                }
                .padding(.vertical, 4)
            }
        }
        .modifier(PP.cardBG())
    }

    /// 方向卡：名 + 族徽标 + 总分环 + 计数行 + 模拟面试/新建版本两按钮；卡头点击 → 方向详情
    private func directionCard(_ d: DirectionListItem) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            NavigationLink {
                DirectionDetailView(directionID: d.id, item: d)
            } label: {
                HStack(spacing: 10) {
                    directionScoreRing(d)
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text(d.title)
                                .font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                                .lineLimit(1).truncationMode(.tail)
                            let familyName = RoleFamily.name(d.role_family)
                            if !familyName.isEmpty {
                                PPBadge(text: familyName, tint: PP.blue)
                            }
                        }
                        Text(L10n("{0} versions · {1} interviews · {2} application screenings", d.version_count ?? 0, d.interview_count ?? 0, d.apply_count ?? 0))
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: 0)
                    Image(systemName: "chevron.right").font(.system(size: 12)).foregroundColor(PP.textLow)
                }
            }
            .buttonStyle(.plain)
            // 第一版生成中（转正/新建后 1 分钟窗口）or 新建版本生成中
            if generatingIDs.contains(d.id) || (d.latest_history_id ?? "").isEmpty {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Generating your first version · About 1 minute"))
                        .font(PP.font(11)).foregroundColor(PP.accentText)
                }
                .padding(.vertical, 2)
            } else {
                HStack(spacing: 10) {
                    Button {
                        app.pendingTab = .interview
                        app.pendingInterviewLaunch = AppState.InterviewLaunchRequest(directionID: d.id)
                    } label: {
                        Text(L10n("Mock interview"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.onAccent)
                            .frame(maxWidth: .infinity)
                            .frame(minHeight: 40)
                            .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 11)))
                    }
                    .buttonStyle(.plain)
                    Button {
                        newVersionTask = Task { await startNewVersion(d) }
                    } label: {
                        Text(L10n("New version"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity)
                            .frame(minHeight: 40)
                            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 11)))
                    }
                    .buttonStyle(.plain)
                    .disabled(generatingIDs.contains(d.id))
                }
            }
        }
        .padding(12)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 14)))
    }

    /// 总分环（latest_score 快照——小圆环 + 分数文字）
    private func directionScoreRing(_ d: DirectionListItem) -> some View {
        let value = d.latest_score ?? 0
        return ZStack {
            Circle().stroke(PP.accent.opacity(0.15), lineWidth: 5)
            Circle().trim(from: 0, to: max(0, min(value, 100)) / 100)
                .stroke(PP.accent, style: StrokeStyle(lineWidth: 5, lineCap: .round))
                .rotationEffect(.degrees(-90))
            Text(value > 0 ? "\(Int(value))" : "—")
                .font(PP.font(12, .bold)).foregroundColor(PP.textHi)
        }
        .frame(width: 44, height: 44)
    }

    /// GET /api/directions（SSOT 聚合口——失败静默保持旧值）
    private func loadDirections() async {
        let r: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        if case .ok(let box) = r {
            directions = box.directions
            // 生成中标记清退（latest_history_id 已回填的移出）
            generatingIDs = generatingIDs.filter { gid in
                box.directions.first { $0.id == gid }?.latest_history_id?.isEmpty ?? true
            }
        }
    }

    /// Hub 卡「新建版本」：POST → 轮询列表直到该方向 latest_history_id 变化（2s × 30）→ 刷新
    private func startNewVersion(_ d: DirectionListItem) async {
        guard !generatingIDs.contains(d.id) else { return }
        generatingIDs.append(d.id)
        defer { Task { await loadDirections() } }
        let before = d.latest_history_id ?? ""
        let r: APIResult<DirectionVersionJobBox> = await app.api.request("POST", "/api/directions/\(d.id)/versions", body: [:])
        guard case .ok = r else { return }
        for _ in 0..<30 {
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            if Task.isCancelled { return } // 离场即停——页面销毁后不再空转请求
            let rr: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
            if case .ok(let box) = rr,
               let row = box.directions.first(where: { $0.id == d.id }),
               let hid = row.latest_history_id, !hid.isEmpty, hid != before {
                directions = box.directions
                return
            }
        }
    }

    // MARK: v4.5 D2-1：评审推荐承接区（显式动作按钮——SSOT §6.3 禁止拼装方向分组）

    @ViewBuilder
    private var digRecommendSection: some View {
        if let cards = app.latestDig?.directions, !cards.isEmpty, let dirs = directions {
            let existing = Set(dirs.map { $0.title })
            // 未全部转正的推荐卡（本地简单判断：title 未在方向列表中）
            let pending = cards.filter { !existing.contains($0.title) }.prefix(3)
            if !pending.isEmpty {
                VStack(alignment: .leading, spacing: 10) {
                    Text(L10n("The panel also suggested these directions"))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                    if let promoteError { PPErrorBanner(error: promoteError) { } }
                    ForEach(Array(pending), id: \.title) { card in
                        recommendRow(card)
                    }
                }
                .modifier(PP.cardBG())
            }
        }
    }

    private func recommendRow(_ card: DigReport.DirectionCard) -> some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                Text(card.title)
                    .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                    .lineLimit(1).truncationMode(.tail)
                Text("\(card.why)")
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .lineLimit(1).truncationMode(.tail)
            }
            Spacer(minLength: 0)
            Button {
                Task { await promote(card) }
            } label: {
                Text(promotingIDs.contains(card.title) ? "转正中…" : "保存为我的求职方向")
                    .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(minHeight: 44)
                    .padding(.horizontal, 4)
            }
            .buttonStyle(.plain)
            .disabled(promotingIDs.contains(card.title))
        }
        .padding(10)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    /// 推荐转正：POST /api/directions/{card_id}（body {card_id, title, role_family}）→ 转正后刷新方向列表
    private func promote(_ card: DigReport.DirectionCard) async {
        promotingIDs.append(card.title)
        defer { promotingIDs.removeAll { $0 == card.title } }
        var body: [String: Any] = ["card_id": card.title, "title": card.title]
        let family = guessRoleFamily(card.title)
        if !family.isEmpty { body["role_family"] = family }
        // v9.15.2：不要手动 percent-encode（APIClient 会再编码一次 → 服务端收到 %25E4… 404）。
        let r: APIResult<DirectionCreateBox> = await app.api.request("POST", "/api/directions/promote", body: body)
        switch r {
        case .ok:
            app.analyticsTrack("direction_promote", payload: ["title": card.title])
            await loadDirections()   // 转正后刷新（新方向卡出现——第一版生成中态由 latest_history_id 空标记）
        case .fail(let e):
            promoteError = e
            if e.code == "DIRECTION_QUOTA" {
                showPaywall.wrappedValue = PaywallContext(reason: .directionQuota)
            }
        }
    }

    /// 推荐卡 role_family 本地推断（title 关键词 → 三族；无命中返回空交服务端缺省）
    private func guessRoleFamily(_ title: String) -> String {
        if title.contains("数据") || title.contains("分析") { return "data-analyst" }
        if title.contains("后端") || title.contains("Java") { return "java-backend" }
        if title.contains("产品") || title.contains("经理") { return "product-manager" }
        return ""
    }

    // MARK: v4.5 D2-1：深挖交付物轻排（现有内容下移到列表下方 Section）

    @ViewBuilder
    private var deliverablesSection: some View {
        if let dig = app.latestDig {
            scoreCard(dig)
            deliverables(dig)
            gapPreview(dig)
        } else if app.latestDigLoading {
            ProgressView().tint(PP.accentText).padding(.top, 40)
                .frame(maxWidth: .infinity)
        } else {
            // 有方向无圆桌：轻引导（不是空态屏——方向列表/新建入口已在上）
            VStack(alignment: .leading, spacing: 8) {
                Text(L10n("Nine assets from this review"))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                NavigationLink {
                    ReviewFlowV71View()
                } label: {
                    Text(L10n("Run a roundtable review to unlock your review assets"))
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            }
            .modifier(PP.cardBG())
        }
    }

    // MARK: v4.5 D2-1：底部「＋ 新建方向」

    private var newDirectionEntry: some View {
        Button {
            pushedRoute = .newDirection(roleFamily: "", titleHint: nil)
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "plus.circle.fill")
                    .font(.system(size: 16)).foregroundColor(PP.accentText)
                Text(L10n("+ New direction"))
                    .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                Spacer()
            }
            .frame(minHeight: 48)
            .padding(.horizontal, 14)
            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 13)))
        }
        .buttonStyle(.plain)
    }

    // v3.9.6 资产工坊入口：九件武器不依赖深挖即可跑（结构化/诊断/押题/速记卡/英文简历/打招呼/投递去向）
    // MARK: ② 编辑模块入口（「根据最新评审修复简历」——无评审时隐藏，P50-07 ②）
    @State private var goEditDrill = false
    private var editModuleEntry: some View {
        Group {
            if app.digState?.isReported == true || app.latestDig != nil {
                Button {
                    Task { @MainActor in
                        struct StBox: Codable { let review_report_id: String? }
                        let r: APIResult<StBox> = await app.api.request("GET", "/api/deepdig/state")
                        if case .ok(let b) = r, let rid = b.review_report_id, !rid.isEmpty {
                            editReportID = rid
                            goEditDrill = true
                        }
                    }
                } label: {
                    hubRow(icon: "pencil.and.list.clipboard", tint: PP.accentText,
                           title: L10n("Fix your resume from the latest review"),
                           sub: L10n("Review comments become step-by-step edit cards"))
                }
                .navigationDestination(isPresented: $goEditDrill) {
                    if let rid = editReportID { ReviewDrillView(reportID: rid) }
                }
            }
        }
    }
    @State private var editReportID: String?

    // MARK: ⑥ 深挖资产折叠区（AssetVault 九宫格——默认收起；工具页退役承接，P50-07 ⑥）
    @State private var assetFoldOpen = false
    private var deepAssetFold: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                withAnimation { assetFoldOpen.toggle() }
            } label: {
                HStack {
                    Text(L10n("Deep-dive assets")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Image(systemName: assetFoldOpen ? "chevron.up" : "chevron.down")
                        .font(.system(size: 12)).foregroundColor(PP.textLow)
                }
            }
            .buttonStyle(.plain)
            if assetFoldOpen {
                if let dig = app.latestDig { AssetVaultView(dig: dig) }
                else { Text(L10n("Deep-dive assets appear here after your first review")).font(PP.font(12)).foregroundColor(PP.textLow) }
            }
        }
        .padding(12)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14)))
    }

    private func hubRow(icon: String, tint: Color, title: String, sub: String) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon).font(.system(size: 16)).foregroundColor(tint)
                .frame(width: 36, height: 36)
                .background(tint.opacity(0.13).clipShape(RoundedRectangle(cornerRadius: 9)))
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                Text(sub).font(PP.font(11)).foregroundColor(PP.textMid)
            }
            Spacer()
            Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // v9.15.2：资产工坊入口已下线（ADMIN-CONSOLE-FINAL-REQUIREMENT §2）；评审资产保留在「评审资产」区。

    private var emptyState: some View {
        VStack(spacing: 14) {
            Image(systemName: "doc.text.magnifyingglass")
                .font(.system(size: 44)).foregroundColor(PP.accent.opacity(0.6))
            Text(L10n("No roundtable reviews yet"))   // v4.2 F13.2：两态占位（无已完成圆桌）——「本体还没挖过」挖字术语言退役
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Paste your resume for an open five-reviewer panel (about 6–10 minutes): dual scores · positioning · 5 directions · gap list · two resume versions"))   // v4.2 F6.3：旧不实时长口径清零——改诚实口径
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
            NavigationLink {
                ReviewFlowV71View()
            } label: {
                PPPrimaryButton(title: L10n("Start your first roundtable review"))   // v4.2 F13.2：「开始第一次深挖」→「开始第一场圆桌评审」
                    .padding(.horizontal, 30)
            }
            .buttonStyle(.plain)
        }
        .padding(.top, 60)
    }

    // MARK: 交付物（轻排——「这场评审给你的九样资产」资产库入口 + 1+1 入口）

    private func deliverables(_ dig: DigReport) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Assets from this review"))   // v9.15.2：资产工坊下线；这里只保留评审资产 + 1+1
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            NavigationLink { AssetVaultView(dig: dig) } label: {
                deliverRow(icon: "shippingbox.fill", tint: PP.blue,
                           title: L10n("Review assets"),   // v9.15.2：资产工坊下线，保留评审资产
                           sub: L10n("Five-axis radar · Salary comparison · Evidence chain · Gap reconciliation · Application leads")) // v3.11.0 PRD v1.5 FR-A：钱途档位 → 薪资对比
            }
            NavigationLink { DirectionReportView(dig: dig) } label: {
                deliverRow(icon: "map.fill", tint: PP.accentText, title: L10n("Direction report · 5 directions"), sub: L10n("Five-axis radar · Three things you underestimate · Full gap list"))
            }
            if dig.jd_decode != nil, let jd = dig.jd_decode, (jd.real?.count ?? 0) > 0 {
                NavigationLink { JDDecodeView(dig: dig) } label: {
                    deliverRow(icon: "key.fill", tint: PP.yellow, title: L10n("JD demand decode"), sub: L10n("What they ask for vs. what they want · Likely questions"))
                }
            }
        }
        .modifier(PP.cardBG())
        .buttonStyle(.plain)
    }

    // MARK: 双评分（深挖交付物轻排——保留）

    private func scoreCard(_ dig: DigReport) -> some View {
        VStack(spacing: 14) {
            HStack(spacing: 12) {
                // v3.13.0 FR-A：双评分表盘改用平滑镜像 n=5（位置分位=排名语义不平滑，保持原样）
                // v3.14.0 A6：三分数统一口径（写得出/接得住 退役——定义处一次注释：简历分=纸面表达，能力分=面试验证）
                scoreDial(value: Double(InteractMath.smoothInt(dig.scores.resume, n: 5)), label: L10n("Resume score"), note: L10n("On-paper clarity (one of the two roundtable scores)"))   // v4.2 F13.1：管线名统一圆桌语境
                scoreDial(value: Double(InteractMath.smoothInt(dig.scores.ability, n: 5)), label: L10n("Capability score"), note: L10n("Interview-verified ability (one of the two roundtable scores)"), tint: PP.green)
                scoreDial(value: dig.position.percentile, label: L10n("Positioning"), note: dig.position.wording, tint: PP.yellow)
            }
            Text(dig.position.pool)
                .font(PP.font(12)).foregroundColor(PP.textLow)
            // v3.11.0 PRD v1.5 FR-A：钱途档位条全线下线（salary_band 不再展示），该位置不补新内容
        }
        .modifier(PP.cardBG())
    }

    private func scoreDial(value: Double, label: String, note: String, tint: Color = PP.accent) -> some View {
        VStack(spacing: 4) {
            ZStack {
                Circle().stroke(tint.opacity(0.15), lineWidth: 7)
                Circle().trim(from: 0, to: value / 100)
                    .stroke(tint, style: StrokeStyle(lineWidth: 7, lineCap: .round))
                    .rotationEffect(.degrees(-90))
                Text("\(Int(value))")
                    .font(PP.font(19, .bold)).foregroundColor(PP.textHi)
            }
            .frame(width: 68, height: 68)
            Text(label).font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
            Text(note).font(PP.font(10)).foregroundColor(PP.textLow)
        }
        .frame(maxWidth: .infinity)
    }

    private func deliverRow(icon: String, tint: Color, title: String, sub: String) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon).font(.system(size: 17)).foregroundColor(tint)
                .frame(width: 38, height: 38)
                .background(tint.opacity(0.13).clipShape(RoundedRectangle(cornerRadius: 10)))
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                Text(sub).font(PP.font(12)).foregroundColor(PP.textMid)
            }
            Spacer()
            Image(systemName: "chevron.right").font(.system(size: 12)).foregroundColor(PP.textLow)
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: 待补强

    private func gapPreview(_ dig: DigReport) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L10n("To strengthen")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                Spacer()
                // v3.14.0-hotfix2：tab 是 RootTabView 私有状态，本页作用域不可达（原行编译错误）——改走铁律 5 深链：pendingTab 消费即切 Tab
                Button(L10n("View growth →")) { app.pendingTab = .start }  // v4.4.1 D0-3：growth→start（文案 v4.5 随开始页重排统一）
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
            }
            ForEach(dig.gap_items.prefix(3)) { gap in
                HStack(spacing: 10) {
                    HeatDot(heat: gap.confidence >= 70 ? "green" : gap.confidence >= 40 ? "yellow" : "red")
                    Text(gap.title).font(PP.font(14)).foregroundColor(PP.textHi)
                    Spacer()
                    Text("\(Int(gap.confidence))")
                        .font(PP.font(12, .bold)).foregroundColor(PP.textMid)
                }
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: v3.11.0 PRD v1.5 FR-D：版本线（常驻；当前版本 / 历史版本）

    /// 版本线区块：当前/历史 + 来源 + 时间 + 模板 + 分数 + 查看全文/导出。
    /// 生成权益先查剩余：再次生成（新 submission）消耗 1 次；同一确认重试/换模板不扣。
    @ViewBuilder
    private var historySection: some View {
        let versions = history?.versions ?? []
        if !versions.isEmpty {
            let currentCount = versions.filter { $0.is_current == true }.count
            let historyCount = versions.count - currentCount
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 8) {
                    Text(L10n("Version history")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                    PPBadge(text: L10n("Current {0} · History {1}", currentCount, historyCount), tint: PP.textMid)
                    Spacer()
                }
                generateQuotaHint
                ForEach(Array(versions.enumerated()), id: \.element.id) { i, v in
                    historyRow(v, prev: i > 0 ? versions[i - 1] : nil)
                }
            }
            .modifier(PP.cardBG())
            .sheet(item: $viewingVersion) { v in
                VersionFullTextSheet(version: v, prev: viewingPrev)
            }
        } else if history != nil {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Version history")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                Text(L10n("No versions yet. Each version appears here after you finish a full review and generate it."))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            }
            .modifier(PP.cardBG())
        }
    }

    /// 生成权益剩余（服务端 /api/resume/generate/quota；本地无数据时只给规则提示，不阻断）。
    @ViewBuilder
    private var generateQuotaHint: some View {
        if let remaining = generateRemaining {
            if remaining > 0 {
                Text(L10n("Generating again uses 1 generation credit ({0} left this month). Retrying the same confirmation, switching templates and exporting are free.", remaining))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
            } else {
                Text(L10n("No generation credits left this month. Upgrade or wait for the quota to reset; retrying the same confirmation is free."))
                    .font(PP.font(11)).foregroundColor(PP.yellow)
            }
        } else {
            Text(L10n("Generating again uses 1 generation credit. Retrying the same confirmation, switching templates and exporting are free."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
    }

    private func historyRow(_ v: ResumeLineBox.Version, prev: ResumeLineBox.Version?) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 8) {
                PPBadge(text: versionSourceName(v.source), tint: versionSourceTint(v.source))
                if v.is_current == true {
                    PPBadge(text: L10n("Current version"), tint: PP.green)
                } else {
                    PPBadge(text: L10n("History"), tint: PP.textLow)
                }
                if v.source == "variant", let mode = v.variant_mode, !mode.isEmpty {
                    PPBadge(text: mode == "light" ? L10n("Lightweight variant") : L10n("Standard variant"), tint: PP.accentText)
                }
                if let gen = v.generation, gen > 1 {
                    Text(L10n("Version {0}", gen)).font(PP.font(11)).foregroundColor(PP.accentText)
                }
                Spacer()
                Button {
                    viewingVersion = v
                    viewingPrev = prev
                } label: {
                    Text(L10n("View")).font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                        .frame(minHeight: 32)
                }
                .buttonStyle(.plain)
            }
            HStack(spacing: 10) {
                Text(String(v.created_at.prefix(10)))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                Text(L10n("Template {0}", versionTemplateName(v.template_id)))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                if let score = versionScoreLine(v) {
                    Text(score).font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                }
                Spacer()
            }
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    /// 「简历 {resume}」+ 有 m2 时「· 转向匹配 {m2}」（缺分不硬凑，返回 nil 不渲染）
    private func versionScoreLine(_ v: ResumeLineBox.Version) -> String? {
        guard let s = v.scores else { return nil }
        var parts: [String] = []
        if let r = s.resume { parts.append(L10n("Resume {0}", Int(r))) }
        if let m2 = s.m2 { parts.append(L10n("Pivot match {0}", m2)) }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// GET /api/resume/history（服务端倒序；失败静默——区块不渲染）
    private func loadHistory() async {
        let r: APIResult<ResumeLineBox> = await app.api.request("GET", "/api/resume/history")
        if case .ok(let box) = r { history = box }
        let q: APIResult<GenerateQuotaBox> = await app.api.request("GET", "/api/resume/generate/quota")
        if case .ok(let box) = q { generateRemaining = box.generate_remaining }
    }

    /// GET /api/deepdig/oneplus1/status 摘要（v3.14.0 FR-B：1+1 交付行新鲜度数据源；
    /// 状态端点已覆盖 ondemand 任务——B3 幻影链路修复后按需生成同样进这里）
    private func loadOpoSummary() async {
        let r: APIResult<OnePlus1StatusBox> = await app.api.request("GET", "/api/deepdig/oneplus1/status")
        if case .ok(let v) = r { opoSummary = v }
    }

    // MARK: v4.2 D13 E3：投递预演记录（常驻分区——最近 50 条；报告永久可见不随权益回收）

    @ViewBuilder
    private var screeningRecordsSection: some View {
        // 特性灰度关（/screening/resumes 404）→ 三入口之一整块隐藏
        if app.screeningAvailable != false { // v5.0 FR-50-34 开闸：仅服务端 404(false) 隐藏
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(L10n("Application screenings")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Button {
                        app.analyticsTrack("scr_entry_tap", payload: ["entry": "resume_hub"])
                        goNewScreening = true
                    } label: {
                        Text(L10n("New screening →")).font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            .frame(minHeight: 44)   // 命中区 ≥44pt
                    }
                    .buttonStyle(.plain)
                }
                if let items = screeningItems {
                    if items.isEmpty {
                        // 空态引导（逐字）
                        Text(L10n("No screenings yet. Run one before applying to a new JD."))
                            .font(PP.font(12)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                    } else {
                        ForEach(items) { item in
                            NavigationLink {
                                ScreeningView(screeningID: item.screening_id)
                            } label: {
                                screeningRow(item)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                } else {
                    HStack(spacing: 8) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Loading screenings…")).font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                    .padding(.vertical, 4)
                }
            }
            .modifier(PP.cardBG())
        }
    }

    /// 记录行：JD 摘要一行 + 吻合度徽标 + 日期（tap 复看 ScreeningView）
    private func screeningRow(_ item: ScreeningListItem) -> some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                Text(item.jd_digest ?? L10n("Role JD"))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                    .lineLimit(1).truncationMode(.tail)
                Text(String((item.created_at ?? "—").prefix(10)))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
            Spacer()
            screeningScoreBadge(item)
            Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    /// 吻合度徽标（score=-1 未完成 / failed 失败 / 有分即吻合 N）
    @ViewBuilder
    private func screeningScoreBadge(_ item: ScreeningListItem) -> some View {
        if item.status == "failed" {
            PPBadge(text: L10n("Failed"), tint: PP.red)
        } else if let s = item.score {
            if s >= 0 {
                PPBadge(text: L10n("Match {0}", s), tint: s >= 70 ? PP.green : (s >= 45 ? PP.accentText : PP.red))
            } else {
                PPBadge(text: L10n("Incomplete"), tint: PP.textMid)
            }
        } else {
            PPBadge(text: L10n("Incomplete"), tint: PP.textMid)
        }
    }

    /// 可用性探测 + 记录列表（GET /api/deepdig/screening/list；失败静默——分区保持空态）
    private func loadScreeningRecords() async {
        if app.screeningAvailable == nil {
            await app.screeningResumes()
        }
        guard app.screeningAvailable != false else { return } // v5.0 FR-50-34 开闸
        let r: APIResult<ScreeningListBox> = await app.screeningList()
        if case .ok(let box) = r { screeningItems = box.items }
    }

    /// 「N 处改动 · 生成于 X 天前」（无任务 → 引导语；旧产物无 diff → 只有时间）
    private var opoFreshness: String {
        guard let s = opoSummary, s.state == "done" else {
            // v4.2 F13.1：管线名统一圆桌语境（「先深挖一次」退役）
            return app.latestDig == nil ? L10n("Start a roundtable review and then generate 1+1") : L10n("Generate & export · 1 broad-application base + 1 pivot version")
        }
        var parts: [String] = []
        if let st = (s.diff_1 ?? s.diff_2)?.stats {
            let n = st.added + st.rewritten
            parts.append(n > 0 ? L10n("{0} changes", n) : L10n("Matches original"))
        }
        if let gen = s.generated_at, !gen.isEmpty {
            parts.append(L10n("Generated {0}", Self.agoText(gen)))
        }
        if parts.isEmpty { return L10n("1 broad-application base + 1 pivot version · Every line backed by evidence") }
        return parts.joined(separator: " · ")
    }

    /// ISO 时间 → 「X 天前 / X 小时前 / 刚刚」
    private static func agoText(_ iso: String) -> String {
        let f = ISO8601DateFormatter()
        guard let d = f.date(from: iso) else { return String(iso.prefix(10)) }
        let sec = Date().timeIntervalSince(d)
        if sec < 3600 { return L10n("Just now") }
        if sec < 86400 { return L10n("{0} hr ago", Int(sec / 3600)) }
        if sec < 30 * 86400 { return L10n("{0} days ago", Int(sec / 86400)) }
        return String(iso.prefix(10))
    }
}

// MARK: - v3.11.0 PRD v1.5 FR-D：版本来源中文名与徽标配色（列表行与全文 sheet 标题共用）

private func versionSourceName(_ source: String) -> String {
    switch source {
    case "original": return L10n("Your original manuscript")     // v3.14.0 A3：简历原文唯一展示 = 版本史原稿行
    case "resume_1": return L10n("Resume 1")      // 现方向增强版（词汇统一 A6：增强 1 退役）
    case "resume_2": return L10n("Resume 2")      // 转向定制版（转向 2 退役）
    case "user_import": return L10n("Import")     // 用户手动导入
    case "upload": return L10n("Upload")          // v7.1 快照上传
    case "review_rewrite": return L10n("Review generation") // v7.1 P2 主简历
    case "variant": return L10n("Variants")          // v7.1 岗位对齐变体
    default: return source                // 未知来源按原值展示（防御旧数据）
    }
}

private func versionSourceTint(_ source: String) -> Color {
    switch source {
    case "original": return PP.blue
    case "resume_1": return PP.accent
    case "resume_2": return PP.green
    case "upload": return PP.textMid
    case "review_rewrite": return PP.accent
    case "variant": return PP.yellow
    default: return PP.textMid
    }
}

/// 模板 ID → 展示名（服务端导出会把未知/旧模板归一化为 ats_classic；这里只做可读映射）。
private func versionTemplateName(_ id: String?) -> String {
    switch (id ?? "").lowercased() {
    case "ats_classic", "": return L10n("ATS Classic")
    case "modern": return L10n("Modern")
    case "executive": return L10n("Executive")
    case "professional_01": return L10n("Professional classic")
    case "student_01": return L10n("Student classics")
    default: return id ?? L10n("Default")
    }
}

// MARK: - r13 版本线本地解码模型（只读；不改 Core/Models.swift，避免共享模型冲突）

private struct ResumeLineBox: Codable {
    let versions: [Version]
    struct Version: Codable, Identifiable {
        let id: String
        let source: String
        let dig_id: String?
        let created_at: String
        let scores: ScoresSnap?
        let text_hash: String?
        let full_text: String
        let position: String?
        let generation: Int?
        // r13：版本线语义
        let is_current: Bool?
        let is_master: Bool?
        let variant_of: String?
        let variant_mode: String?
        let template_id: String?
    }
    struct ScoresSnap: Codable {
        let resume: Double?
        let ability: Double?
        let m2: Int?
    }
}

private struct GenerateQuotaBox: Codable {
    let tier: String?
    let generate_remaining: Int?
    let consumes_per_new_version: Int?
    let free_retry_same_submission: Bool?
}

// MARK: - v3.11.0 PRD v1.5 FR-D：版本全文 sheet（只读 · 可选中复制）

private struct VersionFullTextSheet: View {
    let version: ResumeLineBox.Version
    var prev: ResumeLineBox.Version?   // v3.14.0 FR-B B6-3：相邻两版本「对照查看」
    @EnvironmentObject private var app: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var shareURL: URL?
    @State private var goTemplate = false
    @State private var diff: DiffBox?
    @State private var diffBusy = false
    @State private var showEducation = false

    var body: some View {
        NavigationStack {
            mainContent
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Full version · {0}", versionSourceName(version.source)))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
                ToolbarItem(placement: .primaryAction) { Button(L10n("Export")) { goTemplate = true } }
            }
            .sheet(isPresented: $showEducation) { educationSheet }
            .navigationDestination(isPresented: $goTemplate) { templateDestination }
            .sheet(item: Binding(get: { shareURL.map { ShareURLBox(url: $0) } },
                                 set: { shareURL = $0?.url })) { box in
                ShareSheet(items: [box.url])
            }
        }
            }

    private var versionTitle: String { L10n("Resume · {0}", String(version.created_at.prefix(10))) }
    private var versionDirection: String { version.position ?? "" }

    @ViewBuilder private var educationSheet: some View {
        EducationEditorView(versionID: version.id, fullText: version.full_text, direction: versionDirection)
            .environmentObject(app)
    }

    private var templateDestination: some View {
        TemplatePickerView(versionID: version.id, versionName: versionTitle,
                           fullText: version.full_text, direction: versionDirection, onExported: nil)
    }

    @ViewBuilder private var mainContent: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(spacing: 8) {
                    if version.is_current == true {
                        PPBadge(text: L10n("Current version"), tint: PP.green)
                    } else {
                        PPBadge(text: L10n("History"), tint: PP.textLow)
                    }
                    PPBadge(text: versionSourceName(version.source), tint: versionSourceTint(version.source))
                    Text(L10n("Template {0}", versionTemplateName(version.template_id)))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                    Spacer()
                }
                Button { showEducation = true } label: {
                    Label(L10n("Education details (GPA, courses, honors)"), systemImage: "graduationcap.fill")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }.buttonStyle(.plain)
                if let diff {
                    diffBlocks(diff)
                } else {
                    if let prev { compareWithPrevButton(prev) }
                    Text(version.full_text)
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                        .textSelection(.enabled)
                        .lineSpacing(3)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .padding(16)
        }
    }

    /// v3.14.0 FR-B B6-3：导出 = 本地临时 .txt + 系统分享（full_text 已在手，零服务端往返）
    private func exportText() {
        let name = "notetooffer-resume-\(version.source ?? "version").txt"
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
        try? version.full_text.data(using: .utf8)?.write(to: url)
        shareURL = url
    }

    /// 与上一版对照（复用服务端行级 diff 纯函数；POST /api/deepdig/history-diff）
    /// 按需触发（首次进入不自动加载——正文优先）
    @ViewBuilder
    private func compareWithPrevButton(_ prev: ResumeLineBox.Version) -> some View {
        Button {
            Task { await loadDiff(prev) }
        } label: {
            Label(L10n("Compare with previous version ({0}) →", String(prev.created_at.prefix(10))), systemImage: "arrow.left.arrow.right")
                .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
        }
        .buttonStyle(.plain)
        .disabled(diffBusy)
    }

    private func loadDiff(_ prev: ResumeLineBox.Version) async {
        diffBusy = true
        defer { diffBusy = false }
        struct Body: Codable { let left_id: String; let right_id: String }
        let r: APIResult<DiffBox> = await AppState.shared.api.request("POST", "/api/deepdig/history-diff", body: [
            "left_id": prev.id, "right_id": version.id])
        if case .ok(let d) = r { diff = d }
    }

    @ViewBuilder
    private func diffBlocks(_ d: DiffBox) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if let st = d.stats {
                Text(L10n("{0} changes · {1} lines kept · {2} lines removed", st.added + st.rewritten, st.kept, st.removed))
                    .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
            }
            ForEach(d.blocks ?? []) { b in
                diffBlock(b)
            }
        }
    }

    @ViewBuilder
    private func diffBlock(_ b: DiffBlockBox) -> some View {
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
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }
}

// MARK: - v3.14.0：分享载荷（URL Identifiable 包装）+ ShareSheet（自 ResumeFullView 退役迁入）

private struct ShareURLBox: Identifiable {
    let url: URL
    var id: String { url.absoluteString }
}

struct ShareSheet: UIViewControllerRepresentable {
    let items: [Any]
    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: items, applicationActivities: nil)
    }
    func updateUIViewController(_ vc: UIActivityViewController, context: Context) {}
}
