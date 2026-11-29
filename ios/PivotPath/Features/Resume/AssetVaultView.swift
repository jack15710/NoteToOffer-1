// AssetVaultView.swift — 评审资产（v9.15.2 更名；资产工坊下线，只保留评审产物，不提供 9 槽位工坊入口）。
// 九槽 = ①五维雷达 ②薪资对比 ③薪资估算 ④证据链 ⑤方向卡 ⑥差距对账 ⑦低估资产 ⑧简历弹药 ⑨投递线索。
// v3.11.0 PRD v1.5 FR-A：槽位②「钱途档位」重定位为「薪资对比」——P1-P5 梯子全线下线，改为首选方向薪资 + 各方向横向对比。
// 设计意图：Schema 大改后的每一样产物（五维/证据/薪资/对账/投递词）都必须「看得见、点得开、查得了账」。
import SwiftUI

struct AssetVaultView: View {
    let dig: DigReport
    // v3.14.0 FR-A A3/D2 热修：routeSlot 入口卡需切 Tab（pendingTab）——注入 AppState
    // （EnvironmentObject 自动注入，所有构造点零改动；同族 InterviewReportView/DigAnimationView 同模式）。
    @EnvironmentObject var app: AppState
    @State private var openSlot: VaultSlot?
    @State private var goOnePlus1 = false   // v3.14.0：槽⑧简历弹药 → 1+1 页

    // MARK: 九槽位定义

    enum VaultSlot: String, Identifiable, CaseIterable {
        case radar, ladder, salary, evidence, directions, gaps, underrated, resumes, apply

        var id: String { rawValue }

        var title: String {
            switch self {
            case .radar: return L10n("Five-dimensional radar")
            case .ladder: return L10n("Salary comparison")   // v3.11.0 PRD v1.5 FR-A：槽位②重定位（原「钱途档位」下线）
            case .salary: return L10n("Salary estimate")
            case .evidence: return L10n("Chain of evidence")
            case .directions: return L10n("Direction card")
            case .gaps: return L10n("Gap reconciliation")
            case .underrated: return L10n("Underrated assets")
            case .resumes: return L10n("Resume ammunition")
            case .apply: return L10n("Application leads")
            }
        }

        var icon: String {
            switch self {
            case .radar: return "hexagon.righthalf.filled"
            case .ladder: return "dollarsign.circle.fill"
            case .salary: return "chart.bar.doc.horizontal.fill"
            case .evidence: return "quote.opening"
            case .directions: return "location.north.circle.fill"
            case .gaps: return "checklist"
            case .underrated: return "sparkles"
            case .resumes: return "doc.on.doc.fill"
            case .apply: return "paperplane.fill"
            }
        }

        var tint: Color {
            switch self {
            case .radar: return PP.accent
            case .ladder: return PP.green
            case .salary: return PP.yellow
            case .evidence: return PP.blue
            case .directions: return PP.accent
            case .gaps: return PP.red
            case .underrated: return PP.yellow
            case .resumes: return PP.green
            case .apply: return PP.blue
            }
        }

        /// 一句话摘要（报告在手即拼装）
        func subtitle(dig: DigReport) -> String {
            switch self {
            case .radar:
                let withDim = dig.directions.filter { $0.dimension_scores != nil }.count
                return withDim > 0 ? L10n("Preferred direction five dimensions · {0}/5 directions divided", withDim) : L10n("The old report does not have the fifth dimension · Just dig it again and you will have it")
            case .ladder:
                // v3.11.0 PRD v1.5 FR-A：槽位值 = 首选方向薪资（无 estimate 时提示重挖点亮）
                if let est = dig.directions.first?.salary_estimate {
                    return L10n("Entry {0} · Median {1}", est.entry, est.median)
                }
                return L10n("Re-evaluation lights up")
            case .salary:
                let n = dig.directions.filter { $0.salary_estimate != nil }.count
                return n > 0 ? L10n("{0} entry/median intervals in directions", n) : L10n("Entry / median range by direction")
            case .evidence:
                let n = dig.directions.flatMap { $0.evidence ?? [] }.count
                return n > 0 ? L10n("{0} pieces of verbatim evidence · passed the hard gate", n) : L10n("Verbatim evidence of the original resume")
            case .directions:
                return L10n("{0} directions · Contains reachable subcommitments", dig.directions.count)
            case .gaps:
                return L10n("{0} gaps · How many points will be added if each statement is clear?", dig.gap_items.count)
            case .underrated:
                return L10n("{0} assets you don’t know about", dig.underrated_things.count)
            case .resumes:
                // v3.14.0：槽⑧改指 1+1（A/B 旧代词汇退役）
                return L10n("Resume 1 · Current direction enhanced version + Resume 2 · Switch to customized version")
            case .apply:
                let n = dig.directions.flatMap { $0.job_keywords ?? [] }.count
                return n > 0 ? L10n("{0} job search terms · Direct access to job list", n) : L10n("Search terms lead directly to the recruitment website")
            }
        }
    }

    // MARK: 主体（3×3 宫格）

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 10), count: 3), spacing: 10) {
                    ForEach(VaultSlot.allCases.filter { $0 != .resumes }) { slot in
                        Button {
                            routeSlot(slot)
                        } label: {
                            slotCard(slot)
                        }
                        .buttonStyle(.plain)
                    }
                }
                footnote
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Review assets"))
        .navigationBarTitleDisplayMode(.inline)
        .sheet(item: $openSlot) { slot in
            VaultSlotDetail(dig: dig, slot: slot)
                        }
    }

    /// v3.14.0 FR-A A3/D2：入口路由——重复最重的展示槽改「入口卡」（标题+状态摘要+跳转）；
    /// 方向类资产的家 = 简历 Tab；差距对账的家 = 开始页；简历弹药改指 1+1（旧 A/B 代退役）。
    /// underrated/apply 保留详情 sheet（数据唯一 / 功能性选择器）。
    /// v4.5 D2（Wave B 升级）：五槽 .directionDetail 深链——转正后的方向实体直接推方向详情；
    /// 无实体时（雷达/薪资/证据属报告维度——转正逻辑未跑）.newDirection 预填承接；无推荐卡仅切 Tab。
    private func routeSlot(_ slot: VaultSlot) {
        switch slot {
        case .radar, .ladder, .salary, .evidence, .directions:
            Task { await routeToDirectionHome() }
        case .gaps:
            app.pendingTab = .start  // v4.4.1 D0-3：growth→start
        case .resumes:
            goOnePlus1 = true   // 槽⑧改指 1+1（ResumeFullView 旧代不可达化）
        case .underrated, .apply:
            openSlot = slot
        }
    }

    /// 五槽 → 简历 Tab 方向深链（Wave A 遗留点接线）：
    /// ① 推荐卡已转正（title 命中方向列表）→ pendingResumeRoute = .directionDetail(id) 栈内推入；
    /// ② 末转正且 latestDig 有 direction_cards → .newDirection 预填（roleFamily 空 + titleHint=首卡 title）；
    /// ③ 无推荐卡 → 仅切 .resume（保持原行为）。
    private func routeToDirectionHome() async {
        app.pendingTab = .resume
        let cards = dig.directions
        guard let first = cards.first else { return }
        let r: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        guard case .ok(let box) = r else { return }
        if let match = box.directions.first(where: { $0.title == first.title }) {
            app.pendingResumeRoute = .directionDetail(id: match.id)
        } else {
            app.pendingResumeRoute = .newDirection(roleFamily: "", titleHint: first.title)
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("A roundtable review·Nine assets"))
                .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Every score has a provenance, and every asset can be reviewed—this is your job search arsenal, not a one-time report."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .lineSpacing(2)
        }
    }

    private func slotCard(_ slot: VaultSlot) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            Image(systemName: slot.icon)
                .font(.system(size: 20)).foregroundColor(slot.tint)
                .frame(width: 38, height: 38)
                .background(slot.tint.opacity(0.14).clipShape(RoundedRectangle(cornerRadius: 11)))
            Text(slot.title)
                .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
            Text(slot.subtitle(dig: dig))
                .font(PP.font(11)).foregroundColor(PP.textLow)   // v3.11.0 PRD v1.5 FR-A：槽位②薪资文案 11pt（九槽统一）
                .lineLimit(2)
                .multilineTextAlignment(.leading)
                .frame(minHeight: 24, alignment: .top)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
    }

    private var footnote: some View {
        Text(L10n("Old reports (reviewed before v3.6) do not have 5D/evidence/search term assets - re-review and all will be lit."))
            .font(PP.font(10)).foregroundColor(PP.textLow)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// MARK: - 槽位详情

struct VaultSlotDetail: View {
    let dig: DigReport
    let slot: AssetVaultView.VaultSlot
    @Environment(\.dismiss) private var dismiss
    @State private var showApply = false

    private var primaryDir: DigReport.DirectionCard? { dig.directions.first }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    content
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(slot.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } } }
            .sheet(isPresented: $showApply) {
                ApplyBoardView(dig: dig)
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        // v3.14.0 FR-A A3/D2：方向类/差距/简历弹药槽已改入口卡（routeSlot 直达各自的家）；
        // 本 sheet 仅承载保留槽（underrated 数据唯一 / apply 功能性选择器）。
        switch slot {
        case .underrated:   underratedDetail
        case .apply:        applyDetail
        case .radar, .ladder, .salary, .evidence, .directions, .gaps, .resumes:
            vaultEmpty(L10n("This asset has been moved to a dedicated page"), L10n("Directional assets are on the \"Direction\" tab, gap reconciliation is on the \"Growth\" tab, and review assets are on the review result page."))
        }
    }

    // ① 五维雷达（首选方向；可换方向）

    @ViewBuilder
    private var otherDirectionsRadar: some View {
        let others = dig.directions.dropFirst().filter { $0.dimension_scores != nil }
        if !others.isEmpty {
            VStack(alignment: .leading, spacing: 12) {
                Text(L10n("Five dimensions in other directions (horizontal bar comparison)")).font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                ForEach(Array(others.enumerated()), id: \.offset) { _, d in
                    VStack(alignment: .leading, spacing: 6) {
                        Text("#\(dig.directions.firstIndex(where: { $0.id == d.id }).map { $0 + 1 } ?? 0) \(d.title)")
                            .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                        if let dims = d.dimension_scores {
                            DimBarList(scores: dims, tint: PP.blue)
                        }
                    }
                    .padding(11)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                }
            }
            .modifier(PP.cardBG())
        }
    }

    // ② 薪资对比（v3.11.0 PRD v1.5 FR-A：槽位②重定位——P1-P5 钱途档梯子下线，改为方向薪资横向对比）

    // ③ 薪资估算（逐方向）

    private func salaryCell(_ label: String, _ value: String, tint: Color) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label).font(PP.font(10)).foregroundColor(PP.textLow)
            Text(value).font(PP.font(15, .bold)).foregroundColor(tint)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // ④ 证据链（全部方向的逐字证据）

    // ⑤ 方向卡（可达分对账）

    // ⑥ 差距对账

    // ⑦ 低估资产
    private var underratedDetail: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Transferable assets you didn’t realize you had—ready-made materials for interview introductions and “why you?”"))
                .font(PP.font(12)).foregroundColor(PP.textMid).lineSpacing(2)
            ForEach(dig.underrated_things, id: \.self) { thing in
                Label(thing, systemImage: "sparkles")
                    .font(PP.font(13)).foregroundColor(PP.textHi)
                    .lineSpacing(3)
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
            }
        }
        .modifier(PP.cardBG())
    }

    // ⑧ 简历弹药

    private func resumeStat(_ name: String, _ sub: String, tint: Color, locked: Bool) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 5) {
                Text(name).font(PP.font(15, .bold)).foregroundColor(tint)
                if locked { Image(systemName: "lock.fill").font(.system(size: 10)).foregroundColor(PP.textLow) }
            }
            Text(sub).font(PP.font(11)).foregroundColor(PP.textMid)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(tint.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // ⑨ 投递线索
    private var applyDetail: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(L10n("The roundtable review generates \"job search words\" for each direction based on your resume - take the words directly to the job list on the recruitment website, and upload the exported resume to submit."))
                .font(PP.font(12)).foregroundColor(PP.textMid).lineSpacing(2)
            ForEach(Array(dig.directions.enumerated()), id: \.offset) { i, d in
                VStack(alignment: .leading, spacing: 6) {
                    Text("#\(i + 1) \(d.title)")
                        .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                    if let kws = d.job_keywords, !kws.isEmpty {
                        HStack(spacing: 6) {
                            ForEach(kws, id: \.self) { kw in
                                PPBadge(text: kw, tint: PP.blue)
                            }
                        }
                    } else {
                        Text(L10n("The old report has no search terms (generated after re-review)"))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                }
                .padding(11)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            Button {
                showApply = true
            } label: {
                Label(L10n("Open the submission panel (word selection → go directly to the job list)"), systemImage: "paperplane.fill")
                    .font(PP.font(14, .semibold)).foregroundColor(PP.onAccent)
                    .frame(maxWidth: .infinity)
                    .padding(12)
                    .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            // 押题线索
            if let qs = dig.first_batch_questions, !qs.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text(L10n("There is a high probability that you will be asked after application (question)")).font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                    ForEach(qs.prefix(5), id: \.self) { q in
                        Label(q, systemImage: "questionmark.circle")
                            .font(PP.font(12)).foregroundColor(PP.textMid)
                            .lineSpacing(2)
                    }
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 空态

    private func vaultEmpty(_ title: String, _ hint: String) -> some View {
        VStack(spacing: 10) {
            Image(systemName: "archivebox")
                .font(.system(size: 36)).foregroundColor(PP.textLow)
            Text(title).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(hint).font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center).lineSpacing(3)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 30)
        .modifier(PP.cardBG())
    }
}
