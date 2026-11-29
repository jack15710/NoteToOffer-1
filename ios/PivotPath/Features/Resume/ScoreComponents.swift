// ScoreComponents.swift — v3.10.0 PRD v1.4 FR6.6-C / FR8.6 全局共享组件（D5：各处使用同一实现）。
//
//   · ScoreChip        分数 chip（数值 + 名称 + ⓘ；整 chip 可点 → 分数气泡）
//   · ScoreBubbleSheet 分数气泡（"为什么是这个分数？"——基准依据 + 变化账本两段齐全）
//   · Sparkline        迷你曲线（最近 5 场：实测散点 + 官方分折线 + 基准虚线）
//   · ScoreCurveView   完整能力分曲线（全屏 push）
//   · ClaimMapView     主张核验地图（全屏 push）
import SwiftUI

// MARK: - ScoreChip（FR6.1B-P0 分数带 / D5 共享）

struct ScoreChip: View {
    let value: Double
    let name: String
    var badge: String? = nil          // 能力分角标（如「未经面试验证」）
    var onTap: (() -> Void)? = nil    // nil = 不可点（现状钱途档语义）

    var body: some View {
        if let onTap {
            Button(action: onTap) {
                chipContent
            }
            .buttonStyle(.plain)
        } else {
            chipContent
        }
    }

    private var chipContent: some View {
        HStack(spacing: 5) {
            Text("\(Int(value))").font(PP.font(17, .bold)).foregroundColor(PP.accentText)
            Text(name).font(PP.font(11)).foregroundColor(PP.textMid)
            if let onTap {
                Image(systemName: "info.circle").font(.system(size: 13)).foregroundColor(PP.textLow)
            }
            if let badge {
                Text(badge)
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                    .padding(.horizontal, 5).padding(.vertical, 1)
                    .background(PP.bgCardHi.clipShape(Capsule()))
            }
        }
    }
}

// MARK: - 分数气泡（FR6.6-C1：三类型账单，依据链两段齐全）

/// 气泡数据源（三种分数类型）
enum ScoreBubbleKind: Identifiable {
    var id: String {
        switch self {
        case .resumeBaseline(let c): return "resume-\(Int(c.total))"
        case .abilityBaseline(let c, let n, _): return "ability-\(Int(c.total))-\(n)"
        case .match(_, let m2): return "match-\(m2)"
        }
    }

    case resumeBaseline(ScoreCard)                                  // 简历分账单（P0 chip1 / P2-0 预计可达条）
    case abilityBaseline(ScoreCard, n: Int, official: Double)       // 能力分账单（P0 chip2 / R1）
    case match(MatchFactorsBox, m2: Int)                            // 转向匹配分账单（1+1 页 tab2）
}

struct ScoreBubbleSheet: View {
    let kind: ScoreBubbleKind
    // 简历分第二段（变化账本）：确认记录
    var segments: [InteractSegment]? = nil
    var s0: Double = 0
    // 能力分第二段（一票一票）：曲线数据
    var curve: AbilityCurveBox? = nil
    var claims: ClaimsBox? = nil
    // v3.14.0 FR-A：goInterview 死 CTA 删除（v3.12.0 起恒 nil 永不渲染；面试入口=面试 Tab）

    @Environment(\.dismiss) var dismiss

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header
                switch kind {
                case .resumeBaseline(let card): resumeLedger(card)
                case .abilityBaseline(let card, let n, let official): abilityLedger(card, n: n, official: official)
                case .match(let factors, let m2): matchLedger(factors, m2: m2)
                }
            }
            .padding(16)
        }
        .background(PP.bgCard.ignoresSafeArea())
        .presentationDetents([.medium, .large])
    }

    private var header: some View {
        HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: 3) {
                Text(L10n("Why this score?")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                Text(subtitle).font(PP.font(12)).foregroundColor(PP.textMid)
            }
            Spacer()
            Button(L10n("Close")) { dismiss() }
                .font(PP.font(13)).foregroundColor(PP.textMid)
        }
    }

    private var subtitle: String {
        switch kind {
        case .resumeBaseline: return L10n("Broad-application score")
        case .abilityBaseline: return L10n("Ability points (resume inference → interview convergence)")
        case .match: return L10n("Steering matching points")
        }
    }

    // MARK: 简历分账单：基准依据 + +20 的账本

    private func resumeLedger(_ card: ScoreCard) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            dimBreakdown(card, title: L10n("Basis for benchmark {0}", Int(card.total)))
            if let segs = segments, !segs.isEmpty {
                confirmLedger(segs)
            } else {
                Text(L10n("You stayed the same, the score didn't change"))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            }
            Text(L10n("Scores are ledgers, not re-evaluations - each score can point to a basis or confirmation."))
                .font(PP.font(10)).foregroundColor(PP.textLow)
        }
    }

    /// 五维分解条（每维可展开 items：quote 逐字 + 得/扣分徽标 + reason）
    private func dimBreakdown(_ card: ScoreCard, title: String) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
            ForEach(card.dimensions) { dim in
                DimDisclosureRow(dim: dim)
            }
        }
        .modifier(PP.cardBG())
    }

    /// 确认账本（逐条：原文片段 → 采纳建议 +2 徽标 / 编辑落地 +1 / 拒绝 0）
    private func confirmLedger(_ segs: [InteractSegment]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            let bonus = InteractMath.bonus(segments: segs)
            HStack(spacing: 8) {
                Text(L10n("{0} → {1} · Confirmed +{2}", Int(s0), Int(InteractMath.final(s0: s0, bonus: bonus)), Int(bonus.rounded())))
                    .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Spacer()
            }
            let safe = segs.filter { $0.isSafe }
            let gaps = segs.filter { !$0.isSafe }
            ForEach(Array(safe.enumerated()), id: \.element.id) { _, seg in
                ledgerLine(seg)
            }
            if !gaps.isEmpty {
                Text(L10n("Complete the path · No points scored")).font(PP.font(11, .semibold)).foregroundColor(PP.yellow)
                ForEach(gaps) { seg in
                    ledgerLine(seg)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder
    private func ledgerLine(_ seg: InteractSegment) -> some View {
        let safeCount = segments?.filter { $0.isSafe }.count ?? 10
        let pts = InteractMath.points(status: seg.status, safeCount: max(safeCount, 1))
        HStack(alignment: .top, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(seg.quote).font(PP.font(12)).foregroundColor(PP.textMid).lineLimit(1)
                Text(seg.status == "edited" ? (seg.edited_text ?? seg.suggestion) : seg.suggestion)
                    .font(PP.font(12)).foregroundColor(PP.textHi).lineLimit(1)
            }
            Spacer()
            if seg.isSafe {
                PPBadge(text: seg.status == "adopted" ? "+2" : seg.status == "edited" ? "+1" : "0",
                        tint: seg.status == "adopted" ? PP.green : seg.status == "edited" ? PP.accentText : PP.textLow)
            }
        }
        .padding(9)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    // MARK: 能力分账本：基准依据 + 一票一票

    private func abilityLedger(_ card: ScoreCard, n: Int, official: Double) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            dimBreakdown(card, title: L10n("Basis for benchmark {0}", Int(card.total)))
            VStack(alignment: .leading, spacing: 10) {
                Text(L10n("One vote one vote")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                if n == 0 {
                    // v3.14.0：未面试空态（死 CTA 已删——面试入口=面试 Tab；文案引导保留）
                    Text(L10n("This is divided into resume inferences. If you want a more accurate ability score, let the AI ​​interviewer define it."))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                }
            }
            .modifier(PP.cardBG())
        }
    }

    private var voteText: String {
        guard let curve else { return "" }
        return curve.points.suffix(5).map { L10n("+ No. {0} actual measurement", Int($0.m)) }.joined(separator: " ")
    }

    // MARK: 转向匹配分账单：三因子分解

    private func matchLedger(_ factors: MatchFactorsBox, m2: Int) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Steering matching {0} = coverage {1}/{2} + focus {3}/{4} + structural alignment {5}/{6}", m2, factors.coverage.score, factors.coverage.max, factors.focus.score, factors.focus.max, factors.structure.score, factors.structure.max))
                .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
            factorRows(L10n("Coverage"), factors.coverage)
            factorRows(L10n("Focus"), factors.focus)
            factorRows(L10n("Structural alignment"), factors.structure)
            Text(L10n("Two rulers: the broad-application component (“is it well written?”) and the pivot-match component (“does it fit this direction?”). Different rubrics — never compared on the same chart."))
                .font(PP.font(10)).foregroundColor(PP.textLow)
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder
    private func factorRows(_ name: String, _ f: MatchFactorsBox.Factor) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(name).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                Text("\(f.score)/\(f.max)").font(PP.font(13, .bold)).foregroundColor(PP.accentText)
            }
            ForEach(f.detail ?? [], id: \.self) { d in
                Text("· " + d).font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .padding(10)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }
}

/// 单维展开行（点开看 items：quote 逐字 + 扣分徽标 + reason）
struct DimDisclosureRow: View {
    let dim: ScoreCard.Dim
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.spring(response: 0.3)) { open.toggle() }
            } label: {
                HStack(spacing: 8) {
                    Text(dim.name).font(PP.font(13)).foregroundColor(PP.textHi)
                    Spacer()
                    Text("\(dim.score)/\(dim.max)").font(PP.font(13, .bold)).foregroundColor(PP.accentText)
                    Image(systemName: "chevron.down")
                        .font(.system(size: 10)).foregroundColor(PP.textLow)
                        .rotationEffect(.degrees(open ? 180 : 0))
                }
            }
            .buttonStyle(.plain)
            GeometryReader { g in
                ZStack(alignment: .leading) {
                    Capsule().fill(PP.bgCardHi).frame(height: 4)
                    Capsule().fill(PP.accent)
                        .frame(width: g.size.width * CGFloat(dim.score) / CGFloat(max(dim.max, 1)), height: 4)
                }
            }
            .frame(height: 4)
            if open {
                ForEach(dim.items ?? []) { item in
                    VStack(alignment: .leading, spacing: 2) {
                        if let q = item.quote, !q.isEmpty {
                            Text("“\(q)”").font(PP.font(12)).foregroundColor(PP.textMid)
                        }
                        HStack(alignment: .top, spacing: 6) {
                            PPBadge(text: item.type == "deduction" ? "\(item.points)" : L10n("Advantages"),
                                    tint: item.type == "deduction" ? PP.red : PP.green)
                            Text(item.reason).font(PP.font(11)).foregroundColor(PP.textLow)
                        }
                    }
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                }
            }
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
    }
}

// MARK: - Sparkline（FR6.6-R4 迷你曲线：最近 5 场）

struct Sparkline: View {
    let curve: AbilityCurveBox
    var showAll: Bool = false   // ScoreCurveView 全量模式

    var body: some View {
        let pts = showAll ? curve.points : Array(curve.points.suffix(5))
        let minV = 40.0
        let maxV = 100.0
        VStack(alignment: .leading, spacing: 4) {
            GeometryReader { g in
                let w = g.size.width
                let h = g.size.height
                let n = max(pts.count - 1, 1)
                ZStack {
                    // 基准 A0 水平虚线
                    let y0 = h * (1 - CGFloat((curve.baseline - minV) / (maxV - minV)))
                    Path { p in
                        var x: CGFloat = 0
                        while x < w {
                            p.move(to: CGPoint(x: x, y: y0))
                            p.addLine(to: CGPoint(x: min(x + 5, w), y: y0))
                            x += 9
                        }
                    }
                    .stroke(PP.textLow.opacity(0.7), lineWidth: 1)
                    // 官方能力分折线
                    if pts.count >= 2 {
                        Path { p in
                            for (i, pt) in pts.enumerated() {
                                let x = w * CGFloat(i) / CGFloat(n)
                                let y = h * (1 - CGFloat((pt.official_after - minV) / (maxV - minV)))
                                if i == 0 { p.move(to: CGPoint(x: x, y: y)) } else { p.addLine(to: CGPoint(x: x, y: y)) }
                            }
                        }
                        .stroke(PP.green, lineWidth: 1.5)
                    }
                    // 各场实测散点
                    ForEach(Array(pts.enumerated()), id: \.element.id) { i, pt in
                        let x = w * CGFloat(i) / CGFloat(n)
                        let y = h * (1 - CGFloat((pt.m - minV) / (maxV - minV)))
                        Circle().fill(PP.accent).frame(width: 5, height: 5).position(x: x, y: y)
                    }
                }
            }
            HStack {
                Text(L10n("Resume inference")).font(PP.font(9)).foregroundColor(PP.textLow)
                Spacer()
                Text(L10n("● Actual test score - official ability score")).font(PP.font(9)).foregroundColor(PP.textLow)
            }
        }
    }
}

// MARK: - ScoreCurveView（FR6.6-C2 完整曲线，全屏 push）

struct ScoreCurveView: View {
    @EnvironmentObject var app: AppState
    @State private var curve: AbilityCurveBox?
    @State private var error: APIError?
    @State private var selected: AbilityCurveBox.Point?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let error { PPErrorBanner(error: error) { } }
                if let curve {
                    VStack(alignment: .leading, spacing: 10) {
                        HStack {
                            Text(L10n("Ability score curve")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                            Spacer()
                            Text(L10n("Official ability score {0}", Int(curve.points.last?.official_after ?? curve.baseline)))
                                .font(PP.font(13, .bold)).foregroundColor(PP.green)
                        }
                        Sparkline(curve: curve, showAll: true)
                            .frame(height: 180)
                    }
                    .modifier(PP.cardBG())

                    // 逐场时间线（点散点等效入口：每场一行）
                    VStack(alignment: .leading, spacing: 10) {
                        Text(L10n("Play-by-play")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                        ForEach(Array(curve.points.enumerated()), id: \.element.id) { i, pt in
                            Button { selected = pt } label: {
                                HStack(spacing: 10) {
                                    Text(L10n("Session {0}", i + 1))
                                        .font(PP.font(12)).foregroundColor(PP.textMid)
                                    Text(pt.ts.prefix(10))
                                        .font(PP.font(11)).foregroundColor(PP.textLow)
                                    Spacer()
                                    if let tc = pt.tier_counts {
                                        Text(L10n("Better{0}/Average{1}/Poor{2}", tc.good, tc.fair, tc.poor))
                                            .font(PP.font(10)).foregroundColor(PP.textLow)
                                    }
                                    Text("\(Int(pt.m))")
                                        .font(PP.font(14, .bold)).foregroundColor(PP.accentText)
                                }
                                .padding(11)
                                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .modifier(PP.cardBG())

                    Text(L10n("A single session will fluctuate, just like a real interview; average talent counts - the only upward path is to continue practicing"))
                        .font(PP.font(11)).foregroundColor(PP.textMid)
                        .frame(maxWidth: .infinity)
                } else {
                    ProgressView().tint(PP.accentText).padding(.top, 80)
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Ability score curve"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .sheet(item: $selected) { pt in
            SessionPointSheet(point: pt)
                .presentationDetents([.medium])
        }
    }

    private func load() async {
        let r: APIResult<AbilityCurveBox> = await app.api.request("GET", "/api/score/ability/curve")
        switch r {
        case .ok(let v): curve = v
        case .fail(let e): error = e
        }
    }
}

/// 散点摘要 sheet（C2：日期/实测分/官方分/三档 + 查看完整报告）
private struct SessionPointSheet: View {
    let point: AbilityCurveBox.Point
    @Environment(\.dismiss) var dismiss
    @State private var goReport = false

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 14) {
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(point.ts.prefix(10)).font(PP.font(11)).foregroundColor(PP.textLow)
                        Text(L10n("Actual measurement {0}", Int(point.m))).font(PP.font(28, .bold)).foregroundColor(PP.accentText)
                    }
                    Spacer()
                    VStack(alignment: .trailing, spacing: 2) {
                        Text(L10n("Official points after settlement")).font(PP.font(10)).foregroundColor(PP.textLow)
                        Text("\(Int(point.official_after))").font(PP.font(20, .bold)).foregroundColor(PP.green)
                    }
                }
                if let tc = point.tier_counts {
                    HStack(spacing: 8) {
                        PPBadge(text: L10n("Better {0}", tc.good), tint: PP.green)
                        PPBadge(text: L10n("General {0}", tc.fair), tint: PP.textMid)
                        PPBadge(text: L10n("Poor {0}", tc.poor), tint: PP.red)
                    }
                }
                Spacer()
                Button { goReport = true } label: {
                    PPPrimaryButton(title: L10n("View full report"), loading: false)
                }
                .buttonStyle(.plain)
            }
            .padding(16)
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Actual measurement in this field"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } } }
            .navigationDestination(isPresented: $goReport) {
                InterviewReportView(sessionID: point.session_id)
            }
        }
            }
}

// MARK: - ClaimMapView（FR6.6-C3 主张核验地图，全屏 push）

struct ClaimMapView: View {
    @EnvironmentObject var app: AppState
    @State private var box: ClaimsBox?
    @State private var error: APIError?
    @State private var filter = L10n("All")
    @State private var expandedPoor: ClaimsBox.Claim?

    private let abilityDims = [L10n("Skills Demonstration"), L10n("Project depth"), L10n("Scale of results"), L10n("Span of responsibilities"), L10n("Growth trajectory")]

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let error { PPErrorBanner(error: error) { } }
                if let box {
                    // 头部：进度 + 筛选
                    VStack(alignment: .leading, spacing: 10) {
                        HStack {
                            Text(L10n("{0}/{1} claims verified", box.verified, box.total))
                                .font(PP.font(13)).foregroundColor(PP.textMid)
                            Spacer()
                        }
                        ProgressView(value: box.total > 0 ? Double(box.verified) / Double(box.total) : 0)
                            .tint(PP.accentText)
                        HStack(spacing: 8) {
                            ForEach([L10n("All"), L10n("To be retested"), L10n("Untested"), L10n("Better")], id: \.self) { f in
                                Button { filter = f } label: {
                                    Text(f)
                                        .font(PP.font(11, .semibold))
                                        .foregroundColor(filter == f ? PP.onAccent : PP.textMid)
                                        .padding(.horizontal, 10).padding(.vertical, 5)
                                        .background((filter == f ? PP.accent : PP.bgCardHi).clipShape(Capsule()))
                                }
                                .buttonStyle(.plain)
                            }
                            Spacer()
                        }
                    }
                    .modifier(PP.cardBG())

                    // 按能力五维分组
                    ForEach(abilityDims, id: \.self) { dim in
                        let group = box.claims.filter { $0.dimension == dim && passesFilter($0) }
                        if !group.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                Text(dim).font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                                ForEach(group) { claim in
                                    claimRow(claim)
                                }
                            }
                            .modifier(PP.cardBG())
                        }
                    }

                    // 尾部 CTA（存在未经考验主张时）
                    if box.counts.untested > 0 {
                        VStack(spacing: 10) {
                            Text(L10n("{0} claims are still untested — start another session and draw them first.", box.counts.untested))
                                .font(PP.font(12)).foregroundColor(PP.textMid)
                                .frame(maxWidth: .infinity)
                            Button {
                                app.pendingTab = .interview   // v3.14.0 A5-4：切面试 Tab（优先抽 untested 主张由服务端既有能力承担）
                            } label: {
                                PPPrimaryButton(title: L10n("Start interview"), loading: false)
                            }
                            .buttonStyle(.plain)
                        }
                        .modifier(PP.cardBG())
                    }
                } else {
                    ProgressView().tint(PP.accentText).padding(.top, 80)
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Claim Verification Map"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
    }

    private func passesFilter(_ c: ClaimsBox.Claim) -> Bool {
        switch filter {
        case "待复测": return c.status == "poor"
        case "未经考验": return c.status == "untested"
        case "较好": return c.status == "good"
        default: return true
        }
    }

    @ViewBuilder
    private func claimRow(_ claim: ClaimsBox.Claim) -> some View {
        Button {
            if claim.status == "poor" { expandedPoor = expandedPoor?.id == claim.id ? nil : claim }
        } label: {
            HStack(spacing: 8) {
                Text(claim.text).font(PP.font(13)).foregroundColor(PP.textHi).lineLimit(1)
                Spacer()
                statusPill(claim.status)
                if let ts = claim.last_ts, !ts.isEmpty {
                    Text(ts.prefix(10)).font(PP.font(11)).foregroundColor(PP.textLow)
                }
            }
            .padding(10)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private func statusPill(_ status: String) -> some View {
        switch status {
        case "good": PPBadge(text: L10n("Better"), tint: PP.green)
        case "fair": PPBadge(text: L10n("Generally"), tint: PP.textMid)
        case "poor": PPBadge(text: L10n("Poor · To be retested"), tint: PP.red)
        default: PPBadge(text: L10n("Untested"), tint: PP.textLow)
        }
    }

    private func load() async {
        let r: APIResult<ClaimsBox> = await app.api.request("GET", "/api/score/claims")
        switch r {
        case .ok(let v): box = v
        case .fail(let e): error = e
        }
    }
}

// MARK: - ScoreCalibNotice（v3.13.0 FR-A A7-3：一次性口径说明卡）
//
// 评分口径升级说明：分数引入证据平滑——证据越少越保守，100 分成为渐近线；历史分数可能微调 3-5 分。
// 展示位置：深挖结果页（DirectionReportView）/ 成长页（GrowthView）顶部；可关闭；
// UserDefaults 记忆（pp.calib_notice_v3130）——仅本次口径变更期间展示，用户看过一次即不再出现。

struct ScoreCalibNotice: View {
    @State private var dismissed = UserDefaults.standard.bool(forKey: "pp.calib_notice_v3130")

    var body: some View {
        if !dismissed {
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 8) {
                    Image(systemName: "scalemass.fill")
                        .font(.system(size: 15))
                        .foregroundColor(PP.accentText)
                    Text(L10n("Scoring rubric upgrade"))
                        .font(PP.font(14, .bold))
                        .foregroundColor(PP.textHi)
                    Spacer()
                    Button {
                        dismissed = true
                        UserDefaults.standard.set(true, forKey: "pp.calib_notice_v3130")
                    } label: {
                        Image(systemName: "xmark")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundColor(PP.textLow)
                    }
                    .buttonStyle(.plain)
                }
                Text(L10n("The score introduces evidence smoothing - the less evidence, the more conservative, and 100 points becomes the asymptote; historical scores may be fine-tuned by 3-5 points."))
                    .font(PP.font(12))
                    .foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(13)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 13)))
        }
    }
}
