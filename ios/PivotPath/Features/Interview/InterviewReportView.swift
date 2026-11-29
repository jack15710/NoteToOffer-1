// InterviewReportView.swift — 本场报告（v3.10.0 PRD v1.4 FR6.6 增补）。
// 装配（R0–R11，D3 顺序）：R0 总评 / R1 本场分数卡★ / R2 抗压 / R3 雷达 / R4 分数曲线卡★ /
// R5 主张核验地图卡★ / R6 8维全量(Pro) / R7 逐题(Pro) / R8 建议(Pro) / R9 参考答案(Pro) /
// R10 覆盖度 / R11 历史场次列表★ / 升级卡。（★=v3.10.0 新增，全部免费——审计与复访动机，
// 不是教学内容；R6-R9 Pro 门控原样不动，不得把任何现有 Pro 内容挪到免费层。）
// v3.11.0 PRD v1.5 FR-E：升级卡/错误横幅触发点带情境（generic）。
import SwiftUI

struct InterviewReportView: View {
    let sessionID: String
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    @State private var report: IVReport?
    @State private var error: APIError?
    @State private var busy = false
    // v3.10.0：R4 曲线 / R5 地图数据 + R11 历史 + R1 档位依据折叠
    @State private var curve: AbilityCurveBox?
    @State private var tierDetailOpen = false
    // v4.5 D3（Wave B 两处小改）：本场锁定的方向/版本回链数据（GET /api/interview/sessions
    // 列表行含 direction_id/resume_history_id——报告端点本体不下发，列表反查同源；旧服务端 nil 判空降级）
    @State private var sessionDirectionTitle: String?
    @State private var sessionHistoryID: String?
    // v4.5 P-10（Wave C）：offer 申报轻量入口——面试报告终点接「有好消息？」→ OfferReportSheet
    //（Wave B 改本文件「回到这版简历」回链——本区块独立于 tailActions 结构之外，不冲突）
    @State private var showOffer = false
    @State private var expandedAnswerIDs: Set<String> = []

    /// 后端权威：report_unlocked / unlocked / paid。旧报告缺字段按已解锁处理（不追锁历史报告）。
    private var isReportUnlocked: Bool {
        report?.report_unlocked ?? report?.unlocked ?? report?.paid ?? true
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                // v3.11.0 PRD v1.5 FR-E：触发点带情境（报告完整版兜底）
                if let error {
                    PPErrorBanner(error: error) { Task { await load() } }
                    // v3.14.1 FR-D1（iOS 半边·面试侧）：报告页错误态真重试——房间页 finish 失败/
                    // 报告未生成时，旧版只有错误横幅（房间页注释声称“报告页有重试”实为断链）。
                    // POST finish 幂等（已报告直接回包）→ 重新拉报告；点了真有反应。
                    if report == nil {
                        Button {
                            Task { await retryFinish() }
                        } label: {
                            PPPrimaryButton(title: busy ? L10n("Generating…") : L10n("Regenerate report"), height: 44)
                        }
                        .buttonStyle(.plain)
                        .disabled(busy)
                    }
                }
                if let report {
                    if let reason = report.ended_reason?.trimmingCharacters(in: .whitespacesAndNewlines), !reason.isEmpty {
                        endedReasonCard(reason)
                    }
                    if let warnings = report.warnings, !warnings.isEmpty {
                        reportWarningsCard(warnings)
                    }
                    if ProcessInfo.processInfo.environment["PP_QA_REPORT_ONLY_ANSWERS"] == "1",
                       let answers = report.answers, !answers.isEmpty {
                        answersList(answers, groups: report.difficulty_groups)
                    } else {
                    // r26：本场主面试官（报告只署名单席，不出现四席各一轮）
                    mainInterviewerCard(report)
                    // R0 总评（免费）
                    verdictCard(report)
                    // R1 本场分数卡（v3.10.0 新增 · 免费）
                    if let led = report.ability_ledger { sessionScoreCard(led) }
                    // R2 抗压指数（免费铁律）
                    if let pi = report.pressure_index { pressureCard(pi) }
                    // R3 能力雷达（免费：仅档位）
                    if let dims = report.dimensions_light { dimLightGrid(dims) }
                    // R4 分数曲线卡（v3.10.0 新增 · 免费）
                    curveCard
                    // R5 主张核验地图卡（v3.10.0 新增 · 免费）
                    if let updates = report.claim_updates { claimMapCard(updates) }
                    // R10 覆盖度（免费）
                    if let cov = report.coverage { coverageCard(cov) }
                    // R6–R9 为权益内容：仅 report_unlocked=true 时渲染；false 只出现付费墙。
                    if isReportUnlocked {
                        if let dims = report.dimensions { dimFullList(dims) }
                        if let answers = report.answers { answersList(answers, groups: report.difficulty_groups) }
                        if let sugs = report.suggestions { suggestionsList(sugs) }
                        if let bests = report.best_answers { bestAnswersList(bests) }
                    } else {
                        upgradeCard
                    }
                    // v3.14.0 FR-A：报告尾部动线（主线断链修复——面试侧终点接回主线）
                    tailActions
                    // v4.5 P-10（Wave C）：offer 申报入口（终点时刻——拿到 offer 回来报喜）
                    offerEntryCard
                    }
                } else if busy {
                    ProgressView().tint(PP.accentText).padding(.top, 80)
                }
            }
            .padding(16)
        }
        .ppTabBarContentInset()
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Report"))
        .navigationBarTitleDisplayMode(.inline)
        // v4.5 P-10（Wave C）：offer 申报 sheet（复用 GrowthView 的 OfferReportSheet——
        // 方向 Picker（GET /api/directions）+ 公司名可选 + POST /api/me/offer + 认证卡 + ShareLink）
        .sheet(isPresented: $showOffer) {
            OfferReportSheet()
        }
        .onReceive(NotificationCenter.default.publisher(for: .ppEntitlementsChanged)) { _ in
            #if DEBUG
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_REPORT"] == "1" { return }
            #endif
            // 邀请码兑换/权益变更后立即刷新报告权限，不要求用户退出重进。
            Task {
                await load()
                await loadCurveAndHistory()
                await loadSessionMeta()
            }
        }
        .task {
            #if DEBUG
            if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_REPORT"] == "1" {
                if let data = Self.qaReportJSON.data(using: .utf8),
                   let r = try? JSONDecoder().decode(IVReport.self, from: data) {
                    report = r
                    expandedAnswerIDs = Set((r.answers ?? []).map(\.qid))
                    return
                }
            }
            #endif
            await load()
            await loadCurveAndHistory()
            await loadSessionMeta()   // v4.5 D3：锁定的方向/版本回链数据（两处小改）
        }
    }

    /// r26：主面试官署名卡（房间/报告/历史一致：“主面试官：X”）。
    private func mainInterviewerCard(_ report: IVReport) -> some View {
        HStack(spacing: 10) {
            Image(systemName: "person.crop.circle.badge.checkmark")
                .font(.system(size: 18)).foregroundColor(PP.violet)
            VStack(alignment: .leading, spacing: 2) {
                Text(L10n("Main interviewer: {0}", report.main_interviewer ?? report.seat_name ?? L10n("Panel")))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                Text(L10n("All questions in this session will be answered by this seat - four seats are not four rounds"))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                // r28：报告回链本次出题复用的简历版本评审资产（问题数可与报告逐题对照）
                if let n = report.review_findings_count, n > 0 {
                    Text(L10n("This session is based on {0} review questions for this resume version.", n))
                        .font(PP.font(10)).foregroundColor(PP.textMid)
                        .accessibilityIdentifier("report.reviewFindings")
                }
            }
            Spacer(minLength: 0)
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.violet.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 11)))
        .accessibilityIdentifier("report.mainInterviewer")
    }

    // MARK: v3.14.0 FR-A：报告尾部动线
    //
    // v7.1 r25（IV-P1-03）：三个出口必须到真实目标——报告页是面试栈里的一层，
    // dismiss() 只会回到已结束的面试间（审计截图 report-drill-pops-room）。
    // 现在统一交给面试 Tab 根消费 pendingInterviewRoute：
    //   · 去练下一题 → pop 到 Tab 根（面试首页/练题入口）；
    //   · 回历史复盘 → pop 到根后推入历史列表（含中断场次/报告回看）；
    //   · 再来一场   → pop 到根并重置开面状态（新的空场，不继承上一场 state）。
    private var tailActions: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                app.pendingInterviewRoute = .newSession
            } label: {
                PPPrimaryButton(title: L10n("One more time"), height: 48)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("report.tail.again")
            HStack(spacing: 16) {
                if let hid = sessionHistoryID, !hid.isEmpty {
                    Button {
                        app.pendingTab = .resume
                        app.pendingResumeRoute = .versionDetail(historyID: hid)
                    } label: {
                        Label(L10n("Return to this resume"), systemImage: "doc.text.magnifyingglass")
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                }
                Button {
                    app.pendingInterviewRoute = .root
                } label: {
                    Label(L10n("Gap exposed in this session → Practice the next question"), systemImage: "target")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("report.tail.next")
                Button {
                    app.pendingInterviewRoute = .history
                } label: {
                    Label(L10n("Return to history"), systemImage: "clock.arrow.circlepath")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("report.tail.history")
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: v4.5 P-10（Wave C）：offer 申报轻量入口卡——底部「有好消息？」
    //（sheet 复用 OfferReportSheet：方向 Picker + 公司名可选 + 确认 → 认证卡 + ShareLink 分享）

    private var offerEntryCard: some View {
        Button {
            showOffer = true
        } label: {
            HStack(spacing: 10) {
                Image(systemName: "party.popper.fill")
                    .font(.system(size: 18))
                    .foregroundColor(PP.green)
                VStack(alignment: .leading, spacing: 3) {
                    Text(L10n("Any good news?"))
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Text(L10n("Once you get the offer, apply—sprint archive, and the certification can be shared at any time."))
                        .font(PP.font(11)).foregroundColor(PP.textMid)
                }
                Spacer()
                Image(systemName: "chevron.right")
                    .font(.system(size: 12)).foregroundColor(PP.textLow)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.green.opacity(0.10)
                .clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
        }
        .buttonStyle(.plain)
        .frame(minHeight: 44)
    }

    // MARK: 总评（免费）

    private func verdictCard(_ r: IVReport) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                // v3.13.0 FR-A：报告总分平滑展示（服务端 score_display 优先；nil=旧报告回退镜像 n=answers_count；
                // 逐题分/8 维/抗压指数为证据本身，保持 raw）
                Text("\(Int(r.score_display ?? (r.score.map { Double(InteractMath.smoothInt($0, n: r.answers_count ?? 1)) } ?? 0)))")
                    .font(PP.font(46, .bold)).foregroundColor(PP.accentText)
                Text(r.verdict ?? "")
                    .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
            }
            Text(r.summary ?? "")
                .font(PP.font(13)).foregroundColor(PP.textMid)
            HStack(spacing: 8) {
                if let sc = r.scene, !sc.isEmpty {
                    PPBadge(text: L10n("Scene · {0}", sc), tint: PP.accentText)
                }
                // v4.5 D3：版本徽标（session 锁定方向时——「X 方向 · 版本简历」；旧场次无锁定不渲染）
                if let title = sessionDirectionTitle {
                    PPBadge(text: L10n("{0} Direction · Version Resume", title), tint: PP.blue)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 压力指数（免费铁律）

    private func pressureCard(_ pi: IVReport.PressureIndex) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Stress tolerance index")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(pi.score < 0 ? L10n("No points") : "\(pi.score)")
                    .font(PP.font(22, .bold))
                    .foregroundColor(pi.score < 0 ? PP.textLow : pi.score >= 75 ? PP.green : pi.score >= 55 ? PP.yellow : PP.red)
            }
            Text(pi.note).font(PP.font(12)).foregroundColor(PP.textMid)
            HStack(spacing: 8) {
                PPBadge(text: L10n("Pressure {0}/{1}", pi.escalated_units, pi.total_units), tint: PP.red)
                LevelPill(level: pi.composure_level)
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 轻量雷达（免费：仅档位）

    private func dimLightGrid(_ dims: [IVReport.DimLight]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Ability radar · 8-dimensional gears")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 8) {
                ForEach(dims) { d in
                    HStack {
                        Text(d.name).font(PP.font(12)).foregroundColor(PP.textMid)
                        Spacer()
                        LevelPill(level: d.level)
                    }
                    .padding(10)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 全量维度（pro）

    private func dimFullList(_ dims: [IVReport.DimFull]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("8-dimensional full quantity · rubric_v1 anchor")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            ForEach(dims) { d in
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(d.name).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                        Spacer()
                        LevelPill(level: d.level)
                        if let s = d.score {
                            Text("\(Int(s))").font(PP.font(14, .bold)).foregroundColor(PP.accentText)
                        }
                    }
                    Text(d.evidence ?? "").font(PP.font(11)).foregroundColor(PP.textMid)
                }
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 逐题（pro）

    private func endedReasonCard(_ raw: String) -> some View {
        HStack(spacing: 8) {
            Image(systemName: "flag.checkered")
                .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textLow)
            Text(endedReasonText(raw))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("report.endedReason")
    }

    private func endedReasonText(_ raw: String) -> String {
        switch raw {
        case "idle_abandoned", "idle_timeout":
            return L10n("Ended after a long silence.")
        case "completed", "finished", "user_finished":
            return L10n("Completed.")
        default:
            return raw
        }
    }

    private func reportWarningsCard(_ warnings: [String]) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(L10n("Report warnings"))
                .font(PP.font(11, .semibold)).foregroundColor(PP.yellow)
            ForEach(warnings, id: \.self) { w in
                Text("· " + w).font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("report.warnings")
    }

    private func answersList(_ answers: [IVReport.AnswerDetail],
                            groups: [String: IVReport.DifficultyGroup]? = nil) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(answers.count == 1 ? L10n("Comments on each question · 1 answer")
                 : L10n("Comments on each question · {0} answers", answers.count))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            difficultyOverview(answers, groups: groups)
            ForEach(answers) { a in
                answerDetailCard(a)
            }
        }
        .modifier(PP.cardBG())
    }

    /// r72 §10：按难度分组的得分概览（优先后端 difficulty_groups；无则按逐题分回退）。
    @ViewBuilder private func difficultyOverview(_ answers: [IVReport.AnswerDetail],
                                                  groups: [String: IVReport.DifficultyGroup]? = nil) -> some View {
        let scored = answers.compactMap { a -> (Double, Double)? in
            guard let d = a.difficulty_score else { return nil }
            return (d, a.score)
        }
        if groups != nil || !scored.isEmpty {
            HStack(spacing: 8) {
                ForEach([("High", "high", 0.68, 1.01), ("Medium", "medium", 0.4, 0.68), ("Low", "low", 0.0, 0.4)], id: \.0) { bucket in
                    let stat = groups?[bucket.1]
                    let items = scored.filter { $0.0 >= bucket.2 && $0.0 < bucket.3 }
                    let avg100: Double? = stat?.count.flatMap { $0 > 0 ? (stat?.avg_score ?? 0) : nil }
                        ?? (items.isEmpty ? nil : items.map { $0.1 * 10 }.reduce(0, +) / Double(items.count))
                    let count = stat?.count ?? items.count
                    VStack(alignment: .leading, spacing: 3) {
                        Text(difficultyBucketTitle(bucket.0))
                            .font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
                        if let avg100, count > 0 {
                            Text(String(format: "%.1f", avg100 / 10))
                                .font(PP.font(16, .bold)).foregroundColor(PP.accentText)
                            Text(count == 1 ? L10n("1 question") : L10n("{0} questions", count))
                                .font(PP.font(9)).foregroundColor(PP.textLow)
                        } else {
                            Text("—").font(PP.font(13, .semibold)).foregroundColor(PP.textLow)
                        }
                    }
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
            }
            .accessibilityIdentifier("report.difficultyOverview")
        }
    }

    private func difficultyBucketTitle(_ key: String) -> String {
        switch key {
        case "High": return L10n("High difficulty")
        case "Medium": return L10n("Medium")
        default: return L10n("Low difficulty")
        }
    }

    private func difficultyLabel(_ v: Double) -> String {
        if v >= 0.68 { return L10n("Hard") }
        if v >= 0.4 { return L10n("Medium") }
        return L10n("Easy")
    }

    private func difficultyLabel(_ raw: String?) -> String? {
        guard let raw = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }
        switch raw.lowercased() {
        case "stretch", "hard", "困难": return L10n("Hard")
        case "standard", "medium", "中等": return L10n("Medium")
        case "basic", "easy", "简单": return L10n("Easy")
        default: return raw
        }
    }

    private func answerDetailCard(_ a: IVReport.AnswerDetail) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                PPBadge(text: a.kind == "followup" ? L10n("Ask") : a.qid,
                        tint: a.kind == "followup" ? PP.red : PP.accentText)
                Spacer()
            }
            Text(a.question)
                .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)

            if let answer = a.answer?.trimmingCharacters(in: .whitespacesAndNewlines), !answer.isEmpty {
                DisclosureGroup(isExpanded: answerExpanded(a.qid)) {
                    Text(answer)
                        .font(PP.font(12)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.top, 4)
                } label: {
                    Text(L10n("My answer"))
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                }
                .tint(PP.accentText)
                .accessibilityIdentifier("report.answer.\(a.qid)")
            }

            HStack(spacing: 6) {
                Text(L10n("Question score"))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                Text(String(format: "%.1f", a.score))
                    .font(PP.font(16, .bold))
                    .foregroundColor(a.score >= 8 ? PP.green : a.score >= 6 ? PP.yellow : PP.red)
            }

            if !a.comment.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                blockTitle(L10n("Score rationale"))
                Text(a.comment)
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("report.comment.\(a.qid)")
            }

            if let label = a.difficulty_score.map({ difficultyLabel($0) }) ?? difficultyLabel(a.difficulty) {
                HStack(spacing: 5) {
                    Text(L10n("Difficulty")).font(PP.font(10)).foregroundColor(PP.textLow)
                    Text(label).font(PP.font(10, .semibold)).foregroundColor(PP.textMid)
                }
                .accessibilityIdentifier("report.difficulty.\(a.qid)")
            }

            if let dimension = a.dimension?.trimmingCharacters(in: .whitespacesAndNewlines), !dimension.isEmpty {
                HStack(spacing: 5) {
                    Text(L10n("Dimension")).font(PP.font(10)).foregroundColor(PP.textLow)
                    Text(dimension).font(PP.font(10, .semibold)).foregroundColor(PP.textMid)
                }
                .accessibilityIdentifier("report.dimension.\(a.qid)")
            }

            if let ref = a.reference_answer?.trimmingCharacters(in: .whitespacesAndNewlines), !ref.isEmpty {
                blockTitle(L10n("Reference answer"))
                Text(ref)
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let growth = a.growth_advice, !growth.isEmpty {
                blockTitle(L10n("Growth advice"))
                if growth.skill.isEmpty && growth.project.isEmpty, !growth.knowledge.isEmpty {
                    // 后端 r72 下发的是 1–2 句字符串（可能点名知识/技能/项目），不强行分类。
                    Text(growth.knowledge.joined(separator: " "))
                        .font(PP.font(11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    if !growth.knowledge.isEmpty { growthSection(L10n("Knowledge"), growth.knowledge) }
                    if !growth.skill.isEmpty { growthSection(L10n("Skills"), growth.skill) }
                    if !growth.project.isEmpty { growthSection(L10n("Projects"), growth.project) }
                }
            }
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
    }

    private func answerExpanded(_ qid: String) -> Binding<Bool> {
        Binding(
            get: { expandedAnswerIDs.contains(qid) },
            set: { if $0 { expandedAnswerIDs.insert(qid) } else { expandedAnswerIDs.remove(qid) } }
        )
    }

    private func blockTitle(_ text: String) -> some View {
        Text(text)
            .font(PP.font(10, .semibold)).foregroundColor(PP.textLow)
            .padding(.top, 2)
    }

    private func growthSection(_ title: String, _ items: [String]) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(title).font(PP.font(10, .semibold)).foregroundColor(PP.textMid)
            ForEach(items, id: \.self) { item in
                Text("· " + item).font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: 建议（pro）

    private func suggestionsList(_ sugs: [IVReport.Suggestion]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Suggestion card · points to resume placement points")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            ForEach(sugs) { s in
                VStack(alignment: .leading, spacing: 5) {
                    PPBadge(text: s.target_hint, tint: PP.yellow)
                    Text(s.advice).font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                    Text(s.rationale).font(PP.font(11)).foregroundColor(PP.textMid)
                }
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 参考答案（pro）

    private func bestAnswersList(_ bests: [IVReport.BestAnswer]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Reference answer skeleton·Weakest three questions")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            ForEach(bests) { b in
                VStack(alignment: .leading, spacing: 5) {
                    Text(b.question).font(PP.font(12)).foregroundColor(PP.textLow).lineLimit(2)
                    Text(b.skeleton).font(PP.font(13)).foregroundColor(PP.textHi)
                    PPBadge(text: L10n("Add: {0}", b.missing), tint: PP.red)
                }
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
        }
        .modifier(PP.cardBG())
    }

    private func coverageCard(_ cov: IVReport.Coverage) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Coverage")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text("\(cov.session_coverage)%")
                    .font(PP.font(18, .bold)).foregroundColor(cov.session_coverage >= 70 ? PP.green : PP.yellow)
            }
            if let untested = cov.untested_points, !untested.isEmpty {
                Text(L10n("Not reached: {0}", untested.joined(separator: L10nPunct.clause)))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
            }
        }
        .modifier(PP.cardBG())
    }

    private var upgradeCard: some View {
        Button {
            // v3.11.0 PRD v1.5 FR-E：触发点带情境（报告完整版兜底）
            showPaywall.wrappedValue = PaywallContext(reason: .generic)
        } label: {
            VStack(spacing: 8) {
                Image(systemName: "lock.open.fill").font(.system(size: 24)).foregroundColor(PP.accentText)
                Text(L10n("Unlock the full report"))
                    .font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                Text(report?.upgrade_note ?? "")
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                    .multilineTextAlignment(.center)
            }
            .frame(maxWidth: .infinity)
            .padding(20)
            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 16)))
        }
        .buttonStyle(.plain)
    }

    // MARK: R1 本场分数卡（v3.10.0 · 免费：实测分 + 三档 + 官方分 + 档位依据折叠区）

    private func sessionScoreCard(_ led: IVReport.AbilityLedger) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L10n("Actual measurement in this field")).font(PP.font(13)).foregroundColor(PP.textMid)
                Spacer()
                Text("\(Int(led.session_score))")
                    .font(PP.font(28, .bold)).foregroundColor(PP.accentText)
            }
            // 档位行
            HStack(spacing: 0) {
                Text(L10n("Better {0}", led.tier_counts.good)).font(PP.font(12)).foregroundColor(PP.green)
                Text(" · ").font(PP.font(12)).foregroundColor(PP.textLow)
                Text(L10n("General {0}", led.tier_counts.fair)).font(PP.font(12)).foregroundColor(PP.textMid)
                Text(" · ").font(PP.font(12)).foregroundColor(PP.textLow)
                Text(L10n("Poor {0}", led.tier_counts.poor)).font(PP.font(12)).foregroundColor(PP.red)
            }
            // 官方分行（↑绿 / ↓红）
            HStack(spacing: 6) {
                Text(L10n("Official ability score {0} → {1}", Int(led.official_before), Int(led.official_after)))
                    .font(PP.font(14)).foregroundColor(PP.textHi)
                Image(systemName: led.official_after >= led.official_before ? "arrow.up" : "arrow.down")
                    .font(.system(size: 12))
                    .foregroundColor(led.official_after >= led.official_before ? PP.green : PP.red)
            }
            if led.official_after < led.official_before {
                Text(L10n("One session varies; your official score uses the average."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            // 档位依据折叠区（防放水①的 UI 落点：逐字引用 + 为什么不是上一档）
            if let perQ = led.per_question, !perQ.isEmpty {
                Divider()
                Button {
                    withAnimation(.spring(response: 0.3)) { tierDetailOpen.toggle() }
                } label: {
                    Text(L10n("Every time I ask why this file is {0}", tierDetailOpen ? "▴" : "▾"))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                }
                .buttonStyle(.plain)
                if tierDetailOpen {
                    ForEach(perQ) { q in
                        VStack(alignment: .leading, spacing: 3) {
                            HStack {
                                Text(q.question_summary).font(PP.font(12)).foregroundColor(PP.textHi).lineLimit(1)
                                Spacer()
                                tierPill(q.tier)
                            }
                            if let eq = q.evidence_quote, !eq.isEmpty {
                                Text(L10n("Answer: \"{0}\"", eq)).font(PP.font(11)).foregroundColor(PP.textMid)
                            }
                            if let w = q.why_not_next, !w.isEmpty {
                                Text(L10n("Why not the previous gear: {0}", w)).font(PP.font(11)).foregroundColor(PP.textLow)
                            }
                        }
                        .padding(9)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                    }
                }
            }
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder
    private func tierPill(_ tier: String) -> some View {
        switch tier {
        case "good": PPBadge(text: L10n("Better"), tint: PP.green)
        case "poor": PPBadge(text: L10n("Poor"), tint: PP.red)
        default: PPBadge(text: L10n("Generally"), tint: PP.textMid)
        }
    }

    // MARK: R4 分数曲线卡（v3.10.0 · 免费）

    private var curveCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L10n("Ability score curve")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("Last 5 sessions")).font(PP.font(11)).foregroundColor(PP.textMid)
            }
            if let curve {
                if curve.points.isEmpty {
                    // 空态：基准虚线 + 本场单点
                    VStack(spacing: 6) {
                        Sparkline(curve: curve).frame(height: 60)
                        Text(L10n("If you meet again, you can see the convergence trajectory"))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                } else {
                    Sparkline(curve: curve).frame(height: 60)
                }
            } else {
                Text(L10n("No historical data yet")).font(PP.font(11)).foregroundColor(PP.textLow)
            }
            NavigationLink {
                ScoreCurveView()
            } label: {
                Text(L10n("View full curve →")).font(PP.font(13)).foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .modifier(PP.cardBG())
    }

    // MARK: R5 主张核验地图卡（v3.10.0 · 免费）

    private func claimMapCard(_ updates: [IVReport.ClaimUpdateItem]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L10n("Claim Verification Map")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer()
                // verified/total 由地图端点回读（本卡只展示本场更新 + 入口）
            }
            let good = updates.filter { $0.tier == "good" }.count
            let fair = updates.filter { $0.tier == "fair" }.count
            let poor = updates.filter { $0.tier == "poor" }.count
            Text(L10n("New verification {0} claims in this field: Better {1} · Average {2} · Poor {3}", updates.count, good, fair, poor))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            if poor > 0 {
                Text(L10n("{0} propositions are to be retested - they will be drawn first in the end", poor))
                    .font(PP.font(12)).foregroundColor(PP.red)
            }
            NavigationLink {
                ClaimMapView()
            } label: {
                Text(L10n("View full map →")).font(PP.font(13)).foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .modifier(PP.cardBG())
    }

    // MARK: R11 历史场次列表（v3.10.0 · 免费：默认 10 场 + 查看全部同页展开）

    
    
    // MARK: 数据加载（v3.14.0 FR-A 清理：R11 历史列表与 loadHistory/loadCurve 死函数已随迁移删除——
    // 本页只保留 loadCurveAndHistory（曲线）与 load（报告主体））
    private func loadCurveAndHistory() async {
        // v3.14.0：历史复盘区已迁至面试 Tab（R11 递归 push 终止）——本页只载曲线
        let r: APIResult<AbilityCurveBox> = await app.api.request("GET", "/api/score/ability/curve")
        if case .ok(let v) = r { curve = v }
    }

    private func load() async {
        #if DEBUG
        if ProcessInfo.processInfo.environment["PP_QA_INTERVIEW_REPORT"] == "1", report != nil { return }
        #endif
        busy = true
        defer { busy = false }
        let r: APIResult<IVReport> = await app.api.request("GET", "/api/interview/sessions/\(sessionID)/report")
        switch r {
        case .ok(let v): report = v
        case .fail(let e): error = e
        }
    }

    /// v3.14.1 FR-D1：错误态重试——POST finish（服务端幂等：已报告直接回包，未报告补生成）
    /// 后重新拉报告。报告未生成的场次（房间页 finish 失败/旧僵尸 finished 单）由此恢复终态。
    private func retryFinish() async {
        busy = true
        defer { busy = false }
        error = nil
        let _: APIResult<IVReport> = await app.api.request("POST", "/api/interview/sessions/\(sessionID)/finish")
        await load()
    }

    // MARK: v4.5 D3（Wave B 两处小改）：本场锁定方向/版本回链数据

    /// GET /api/interview/sessions 列表反查本场的 direction_id/resume_history_id（列表行已含两键——
    /// 旧服务端不下发=nil 判空降级不渲染回链）；GET /api/directions 拿方向名映射。
    private func loadSessionMeta() async {
        let r: APIResult<IVSessionList> = await app.api.request("GET", "/api/interview/sessions")
        guard case .ok(let box) = r,
              let row = box.sessions.first(where: { $0.id == sessionID }) else { return }
        if let hid = row.resume_history_id, !hid.isEmpty {
            sessionHistoryID = hid
        }
        if let did = row.direction_id, !did.isEmpty {
            let dr: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
            if case .ok(let db) = dr {
                sessionDirectionTitle = db.directions.first { $0.id == did }?.title
            }
        }
    }
    #if DEBUG
    private static let qaReportJSON = """
    {"ended_reason":"completed","warnings":["One follow-up question was skipped without an answer."],"answers":[{"qid":"q1","kind":"main","question":"Walk me through a backend system you designed end to end.","score":8.5,"comment":"Strong structure and concrete metrics; tighten the trade-off discussion next time.","answer":"I led the migration of our checkout payment service from a monolith to Go microservices. I split authorization, capture and settlement into separate services, introduced idempotent Kafka events, and ran a dual-write migration with reconciliation. The rollout reduced p95 latency from 420 ms to 260 ms and cut failed captures by 38%. I also mentored two engineers on on-call ownership.","reference_answer":"State the business goal, the specific decisions you owned, the migration strategy, observability, rollback plan and the measured outcome.","growth_advice":{"knowledge":["Payment authorization and settlement lifecycle","Kafka idempotency and exactly-once patterns"],"skill":["Trade-off narration","Incident review facilitation"],"project":["A reconciliation dashboard for migration cutover"]},"difficulty":"stretch","difficulty_score":0.82,"dimension":"System design"},{"qid":"q2","kind":"followup","question":"What was the hardest trade-off in that migration?","score":6.5,"comment":"Good ownership; quantify the risk you accepted.","answer":"We chose dual writes over a big-bang cutover to protect checkout availability. I capped the blast radius with per-merchant rollout and a reconciliation job.","reference_answer":"Name the options, the risk you accepted, and the guardrails.","growth_advice":{"knowledge":["Dual-write consistency limits"],"skill":["Risk framing"],"project":["A failover drill"]},"difficulty":"standard","difficulty_score":0.48,"dimension":"Trade-offs"},{"qid":"q3","kind":"main","question":"How did you keep the team aligned during the rollout?","score":7.2,"comment":"Clear cadence; add a concrete conflict example.","answer":"I ran a weekly migration review with platform, payments and support, and published a one-page runbook with owners and rollback triggers.","reference_answer":"Describe the cadence, the conflict, and how you resolved it.","growth_advice":{"knowledge":["Stakeholder mapping"],"skill":["Conflict resolution"],"project":["A rollout readiness checklist"]},"difficulty":"basic","difficulty_score":0.22,"dimension":"Collaboration"}],"difficulty_groups":{"high":{"count":1,"avg_score":85},"medium":{"count":1,"avg_score":65},"low":{"count":1,"avg_score":72}}}
    """
    #endif

}
