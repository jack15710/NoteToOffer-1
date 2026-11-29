// EditCardsFlowView.swift — v5.0 W3-02~05（规格 v2 §3-§6 / QA-F07/F08）：
// 意见卡片流 UI（卡面快捷层三按钮 + 已完成堆栈 chip 撤销 + 采纳全部二段确认 + 已跳过折叠找回
// + 全文预览模式（高亮段↔卡片双跳）+ 详情层 sheet（完整意见/上下文 diff/标记依据/追问输入））。
//
// 双宿主共用（P50-09 验收）：P50-04 深挖下钻页（带角色筛选器）与 P50-08 版本详情（无筛选器）
// 都嵌本视图；面试报告深链（P50-16）进入时预开指定卡片（preopenCardID）。
import SwiftUI

struct EditCardsFlowView: View {
    @ObservedObject var session: EditSession
    var fullText: String                       // 底稿全文（全文预览模式用）
    var preopenCardID: String? = nil           // 深链预开（pendingTab 消费一次）
    var showsModeToggle: Bool = true           // P50-08 宿主可关掉模式切换

    @State private var mode: String = "cards"  // cards | full（v5.1：默认随强度档）
    @State private var modeTouched = false
    @State private var detailCard: ReviewCard?
    @State private var metricSheetCard: ReviewCard?
    @State private var toast: String?
    @State private var scrollToCardID: String?

    var body: some View {
        VStack(spacing: 0) {
            header
            if mode == "cards" {
                cardList
            } else {
                FullTextPreview(session: session, baseText: fullText, onJumpToCard: { c in
                    mode = "cards"
                    detailCard = c
                })
            }
        }
        .sheet(item: $detailCard) { c in
            DetailSheet(session: session, card: c,
                        onMetric: { metricSheetCard = c })
            .presentationDetents([.medium, .large])
        }
        .sheet(item: $metricSheetCard) { c in
            MetricSheet(session: session, card: c)
            .presentationDetents([.height(320)])
        }
        .overlay(alignment: .bottom) {
            if let toast {
                Text(toast).font(PP.font(12)).foregroundColor(PP.toastText)
                    .padding(.horizontal, 14).padding(.vertical, 8)
                    .background(Capsule().fill(PP.toastBg))
                    .padding(.bottom, 96).transition(.opacity)
            }
        }
        .task {
            if !modeTouched { mode = session.defaultMode }
            if let id = preopenCardID, let c = session.cards.first(where: { $0.id == id }) {
                detailCard = c // 深链预开指定卡片（消费一次由调用方管理）
            }
        }
        .onChange(of: mode) { _, _ in modeTouched = true }
    }

    // MARK: 头部（分数预览胶囊「72 → 84 预估」+ 卡片/全文切换——规格 §3）
    private var header: some View {
        HStack(spacing: 10) {
            if showsModeToggle {
                Picker(L10n("Model"), selection: $mode) {
                    Text(L10n("Card")).tag("cards")
                    Text(L10n("Full text")).tag("full")
                }
                .pickerStyle(.segmented)
                .frame(width: 150)
            }
            Spacer()
            scoreCapsule
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
    }
    private var scoreCapsule: some View {
        HStack(spacing: 4) {
            Text("\(Int(session.baseScore))").font(PP.font(15, .bold)).foregroundColor(PP.textMid)
            Image(systemName: "arrow.right").font(.system(size: 11)).foregroundColor(PP.textLow)
            Text(L10n("{0} Estimate", Int(session.estimatedScore))).font(PP.font(15, .bold)).foregroundColor(PP.accentText)
        }
        .padding(.horizontal, 12).padding(.vertical, 6)
        .background(Capsule().fill(PP.accent.opacity(0.1)))
    }

    // MARK: 卡片流（默认影响降序；>8 卡按 section_title 粘性分区——规格 §9-9）
    private var cardList: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(spacing: 10) {
                    if session.cards.isEmpty {
                        emptyState
                    }
                    let groups = Dictionary(grouping: session.cards, by: \.section_title)
                    let orderedTitles = session.cards.map(\.section_title).deduped()
                    ForEach(orderedTitles, id: \.self) { title in
                        if session.cards.count > 8 {
                            stickyHeader(title)
                        }
                        ForEach(groups[title] ?? []) { c in
                            cardFace(c).id(c.id)
                        }
                    }
                    // 溢出组（规格 §2.2：还有 N 条次要建议）
                    if session.overflowCount > 0 {
                        Text(L10n("There are {0} minor suggestions - all will be overridden if adopted", session.overflowCount))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 16)
                    }
                    doneStack
                    skippedFold
                    bottomBar
                    Color.clear.frame(height: 30)
                }
                .padding(.vertical, 6)
            }
            .onChange(of: scrollToCardID) { _, id in
                if let id { proxy.scrollTo(id, anchor: .center) }
            }
        }
    }
    private var emptyState: some View {
        Text(L10n("Comment cards are still on the way - the panel is breaking down the suggestions into actionable cards")).font(PP.font(13)).foregroundColor(PP.textLow)
            .frame(maxWidth: .infinity).padding(.vertical, 40)
    }
    private func stickyHeader(_ title: String) -> some View {
        Text(title).font(PP.font(12, .bold)).foregroundColor(PP.textMid)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 16).padding(.top, 8)
            .background(PP.bg)
            .ppKeyboardHandling()
    }

    // MARK: 卡面（快捷层：op 徽章 + 意见引用两行 + 原句划掉 + 改写句 + 标记 chips + 三按钮——规格 §4）
    private func cardFace(_ c: ReviewCard) -> some View {
        let st = session.state(of: c.id)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Label(c.opKind.label, systemImage: c.opKind.symbol)
                    .font(PP.font(10, .bold)).foregroundColor(opTint(c))
                Text(c.section_title).font(PP.font(11)).foregroundColor(PP.textLow).lineLimit(1)
                Spacer()
                ForEach(c.advisors.prefix(2), id: \.self) { a in
                    Text(a).font(PP.font(10)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(Capsule().fill(PP.accent.opacity(0.1)))
                }
            }
            if c.opKind != .add && c.opKind != .ask {
                Text(c.original)
                    .font(PP.font(12)).foregroundColor(PP.textLow)
                    .strikethrough(st == .adopted, color: PP.red)
                    .lineLimit(2)
            }
            if c.opKind == .drop {
                Text(L10n("This advice will not be included on this resume - your original record will not be affected")) // 逐字件（规格 v2/03 增补）
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            } else {
                Text(displayRevised(c))
                    .font(PP.font(13)).foregroundColor(PP.textHi)
                    .lineLimit(4)
            }
            if let dc = c.decision_changed, !dc.isEmpty {
                Text(L10n("What judgments have changed:") + dc).font(PP.font(10)).foregroundColor(PP.textLow).lineLimit(2)
            }
            if let prov = c.provenance, !prov.isEmpty {
                Text(L10n("Source:") + prov.joined(separator: " · ")).font(PP.font(9)).foregroundColor(PP.violet).lineLimit(1)
            }
            markChips(c)
            HStack(spacing: 8) {
                if st != .adopted {
                    Button {
                        session.adopt(c)
                        bump()
                    } label: {
                        Text(L10n("Adoption")).font(PP.font(12, .semibold)).foregroundColor(PP.onAccent)
                            .frame(maxWidth: .infinity, minHeight: 32)
                            .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                    Button {
                        metricSheetCard = c
                    } label: {
                        Text(L10n("Change the indicator")).font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity, minHeight: 32)
                            .background(PP.accent.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                }
                if st == .adopted {
                    Button {
                        session.undo(c)
                    } label: {
                        Text(L10n("Undo")).font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                            .frame(maxWidth: .infinity, minHeight: 32)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                } else if st != .skipped {
                    Button {
                        session.skip(c)
                    } label: {
                        Text(L10n("Skip")).font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                            .frame(maxWidth: .infinity, minHeight: 32)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                } else {
                    Button {
                        session.unskip(c)
                    } label: {
                        Text(L10n("Retrieve")).font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity, minHeight: 32)
                            .background(PP.accent.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(bgFor(st).clipShape(RoundedRectangle(cornerRadius: 12)))
        .overlay(RoundedRectangle(cornerRadius: 12)
            .stroke(st == .adopted ? PP.accent.opacity(0.5) : Color.clear, lineWidth: 1.2))
        .contentShape(Rectangle())
        .onTapGesture { detailCard = c } // 点卡主体 = 详情层（规格 §9-4）
    }
    private func opTint(_ c: ReviewCard) -> Color {
        switch c.opKind {
        case .rewrite: return PP.accent
        case .reorganize: return PP.blue
        case .add: return PP.green
        case .drop: return PP.textLow
        case .ask: return PP.violet
        }
    }
    private func bgFor(_ st: CardState) -> Color {
        switch st {
        case .adopted: return PP.accent.opacity(0.07)
        case .skipped: return PP.bgCardHi.opacity(0.5)
        case .pending: return PP.bgCard
        }
    }
    /// 改写句展示（采纳态回显用户改的指标数值——改完数字回卡面，规格 §5.4）
    private func displayRevised(_ c: ReviewCard) -> String {
        guard let d = session.decision(of: c.id), let mv = d.metricValue, !(mv.isEmpty),
              let orig = c.metric_value, !orig.isEmpty, c.revised.contains(orig) else { return c.revised }
        return c.revised.replacingOccurrences(of: orig, with: mv)
    }
    /// 标记 chips（指标三级来源 + AI 补齐 + JD 关键词——规格 §2.3/§8）
    @ViewBuilder
    private func markChips(_ c: ReviewCard) -> some View {
        if c.metric_source != "blank" || c.ai_filled || !(c.keywords ?? []).isEmpty {
            HStack(spacing: 5) {
                if c.metric_source == "real" {
                    Label(c.metric_value.map { L10n("Notes from you: {0}{1}", $0, c.metric_unit ?? "") } ?? L10n("Notes from you"),
                          systemImage: "checkmark.circle.fill")
                        .font(PP.font(10)).foregroundColor(PP.green)
                } else if c.metric_source == "mean" {
                    Label(L10n("Industry average·It is recommended to replace it with your real number"), systemImage: "exclamationmark.circle")
                        .font(PP.font(10)).foregroundColor(PP.yellow)
                }
                if c.ai_filled {
                    Text(L10n("AI completion·entire sentences can be deleted")).font(PP.font(10)).foregroundColor(PP.violet)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(Capsule().fill(PP.violet.opacity(0.1)))
                }
                ForEach((c.keywords ?? []).prefix(3), id: \.self) { kw in
                    Text("JD·\(kw)").font(PP.font(10)).foregroundColor(PP.blue)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(Capsule().fill(PP.blue.opacity(0.1)))
                }
            }
        }
    }

    // MARK: 已完成堆栈 chip（规格 §5.1：点 chip 撤销）
    @ViewBuilder
    private var doneStack: some View {
        if !session.adoptedCards.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Adopted {0}", session.adoptedCount)).font(PP.font(12, .bold)).foregroundColor(PP.accentText)
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(session.adoptedCards) { c in
                            Button {
                                session.undo(c)
                                showToast(L10n("Canceled - Estimated points dropped"))
                            } label: {
                                HStack(spacing: 4) {
                                    Image(systemName: "xmark.circle.fill").font(.system(size: 11))
                                    Text(shortTitle(c)).font(PP.font(11)).lineLimit(1)
                                }
                                .padding(.horizontal, 9).padding(.vertical, 5)
                                .background(Capsule().fill(PP.accent.opacity(0.12)))
                                .foregroundColor(PP.accentText)
                            }
                        }
                    }
                }
            }
            .padding(.horizontal, 16).padding(.top, 6)
        }
    }
    // 已跳过折叠（规格 §5.5：可找回再采纳）
    @ViewBuilder
    private var skippedFold: some View {
        if !session.skippedCards.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("{0} items skipped", session.skippedCards.count)).font(PP.font(12, .bold)).foregroundColor(PP.textLow)
                ForEach(session.skippedCards) { c in
                    Button {
                        session.unskip(c)
                    } label: {
                        HStack {
                            Text(shortTitle(c)).font(PP.font(12)).foregroundColor(PP.textMid).lineLimit(1)
                            Spacer()
                            Text(L10n("Retrieve")).font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                        }
                        .padding(8).background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                    }
                }
            }
            .padding(.horizontal, 16).padding(.top, 6)
        }
    }
    private func shortTitle(_ c: ReviewCard) -> String {
        (c.opKind == .add ? c.revised : c.original).prefix(18).description
    }

    // MARK: 底部（采纳全部 N 条 · 预览 X 分（预估）二段确认 + 微字——规格 §3/§5.3）
    private var bottomBar: some View {
        VStack(spacing: 6) {
            if session.adoptAllArmed {
                Button {
                    session.adoptAll()
                    bump()
                    showToast(L10n("All adopted (skipped ones remain skipped)"))
                } label: {
                    Text(L10n("Confirmed applications {0} items · Estimated {1} points", session.pendingCards.count, Int(session.estimatedScore)))
                        .font(PP.font(14, .bold)).foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 48)
                        .background(PP.green.clipShape(RoundedRectangle(cornerRadius: 14)))
                }
            } else {
                Button {
                    session.adoptAllArmed = true // 二段确认首点展开（不碰已跳过——红线 2.8）
                } label: {
                    Text(session.pendingCards.isEmpty ? L10n("No pending items") : L10n("Adopt all {0} items · Preview {1} points (estimated)", session.pendingCards.count, Int(session.estimatedScore)))
                        .font(PP.font(14, .semibold)).foregroundColor(session.pendingCards.isEmpty ? PP.textLow : PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 48)
                        .background((session.pendingCards.isEmpty ? PP.bgCardHi : PP.accent).clipShape(RoundedRectangle(cornerRadius: 14)))
                }
                .disabled(session.pendingCards.isEmpty)
            }
            Text(L10n("After confirmation, save it as a new version, and the original version can be restored at any time."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .padding(.horizontal, 16).padding(.top, 10)
    }

    // MARK: 全文预览模式（规格 §6：应用全部已采纳改动的连续预览；改动绿底/占位黄底/AI 角标；点高亮段跳回卡片）
    struct FullTextPreview: View {
        @ObservedObject var session: EditSession
        let baseText: String
        let onJumpToCard: (ReviewCard) -> Void

        var body: some View {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    if !session.draftText.isEmpty {
                        // v5.1：成稿=重写稿为底；未处理项在下方灰态列出，点卡回到决策
                        Text(L10n("Rewrite draft")).font(PP.font(12, .bold)).foregroundColor(PP.accentText)
                        Text(session.draftText)
                            .font(PP.font(13)).foregroundColor(PP.textHi)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(10)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                        if !session.pendingCards.isEmpty {
                            Text(L10n("{0} undecided", session.pendingCards.count)).font(PP.font(11, .semibold)).foregroundColor(PP.yellow)
                            ForEach(session.pendingCards) { c in
                                Button { onJumpToCard(c) } label: {
                                    HStack {
                                        Text(c.section_title).font(PP.font(11)).foregroundColor(PP.textLow)
                                        Text(L10n("To be determined")).font(PP.font(10, .bold)).foregroundColor(PP.yellow)
                                        Spacer()
                                    }
                                    .padding(8)
                                    .background(PP.yellow.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 8)))
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    } else {
                    let blocks = composedBlocks()
                    ForEach(blocks) { b in
                        Group {
                            if let c = b.card {
                                Button { onJumpToCard(c) } label: {
                                    b.view
                                        .padding(8)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .background(bg(for: c).clipShape(RoundedRectangle(cornerRadius: 8)))
                                }
                                .buttonStyle(.plain)
                            } else {
                                b.view
                            }
                        }
                    }
                    }
                    Color.clear.frame(height: 40)
                }
                .padding(16)
            }
        }
        private struct Block: Identifiable {
            let id = UUID()
            let view: AnyView
            let card: ReviewCard?
        }
        private func bg(for c: ReviewCard) -> Color {
            guard session.state(of: c.id) == .adopted else { return .clear }
            if c.metric_source == "mean" || c.metric_source == "blank" { return PP.yellow.opacity(0.16) }
            return PP.green.opacity(0.12)
        }
        /// 全文 = 底稿按行切 → 命中已采纳卡 original 的行替换为 revised（AI 补齐段带「AI」角标）
        private func composedBlocks() -> [Block] {
            var out: [Block] = []
            let adopted = session.adoptedCards
            var lines = baseText.components(separatedBy: "\n")
            // 应用采纳替换（原句→改写；逐卡首现替换）
            var marks: [Int: ReviewCard] = [:]
            for c in adopted where c.opKind != .drop && !c.original.isEmpty {
                if let idx = lines.firstIndex(where: { $0.contains(c.original) }) {
                    lines[idx] = c.revised
                    marks[idx] = c
                } else {
                    // add 卡：追加到对应段落区（简化：追加至文末分区前）
                    lines.append("[\(c.section_title)] " + c.revised)
                    marks[lines.count - 1] = c
                }
            }
            for (i, line) in lines.enumerated() {
                if let c = marks[i] {
                    let v = VStack(alignment: .leading, spacing: 4) {
                        if c.ai_filled {
                            Text("AI").font(.system(size: 9, weight: .bold)).foregroundColor(PP.onColor)
                                .padding(.horizontal, 5).padding(.vertical, 1)
                                .background(Capsule().fill(PP.violet))
                        }
                        Text(line).font(PP.font(13)).foregroundColor(PP.textHi)
                    }
                    out.append(Block(view: AnyView(v), card: c))
                } else if !line.trimmingCharacters(in: .whitespaces).isEmpty {
                    out.append(Block(view: AnyView(Text(line).font(PP.font(13)).foregroundColor(PP.textMid)), card: nil))
                }
            }
            return out
        }
    }

    // MARK: 详情层 sheet（完整意见 + 上下文 diff + 标记依据 + 追问输入 + 同款三按钮——规格 §4）
    struct DetailSheet: View {
        @ObservedObject var session: EditSession
        let card: ReviewCard
        var onMetric: () -> Void
        @EnvironmentObject var app: AppState
        @Environment(\.dismiss) private var dismiss
        @State private var followup = ""
        @State private var followupBusy = false
        @State private var followupReply: String?
        @State private var askAnswer = ""
        @State private var askBusy = false
        struct AskBox: Codable { let card: ReviewCard? }

        var body: some View {
            NavigationStack {
                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        HStack {
                            Label(card.opKind.label, systemImage: card.opKind.symbol)
                                .font(PP.font(12, .bold)).foregroundColor(PP.accentText)
                            Spacer()
                            Text(L10n("Severity {0}", card.severity)).font(PP.font(11)).foregroundColor(PP.textLow)
                        }
                        if card.opKind == .ask {
                            VStack(alignment: .leading, spacing: 8) {
                                Text(L10n("This piece of information is missing for you - the qualification criteria are here, say a few words and I will help you write it into resume language."))
                                    .font(PP.font(12)).foregroundColor(PP.textHi)
                                if let dc = card.decision_changed, !dc.isEmpty {
                                    Text(L10n("Eligibility criteria:") + dc).font(PP.font(11)).foregroundColor(PP.accentText)
                                }
                                TextField(L10n("Say a few words in your own words"), text: $askAnswer)
                                    .font(PP.font(12)).padding(10)
                                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                                Button {
                                    submitAsk()
                                } label: {
                                    Text(askBusy ? L10n("Under preparation…") : L10n("Adopt this paragraph"))
                                        .font(PP.font(13, .semibold)).foregroundColor(PP.onAccent)
                                        .frame(maxWidth: .infinity, minHeight: 42)
                                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 10)))
                                }
                                .disabled(askAnswer.trimmingCharacters(in: .whitespaces).isEmpty || askBusy)
                            }
                            .padding(10)
                            .background(PP.violet.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
                        }
                        if let r = card.reason, !r.isEmpty {
                            Text(r).font(PP.font(13)).foregroundColor(PP.textMid)
                        }
                        if card.opKind != .add {
                            VStack(alignment: .leading, spacing: 6) {
                                Text(L10n("Original")).font(PP.font(11, .bold)).foregroundColor(PP.textLow)
                                Text(card.original).font(PP.font(12)).foregroundColor(PP.red)
                                if let cb = card.context_before, !cb.isEmpty {
                                    Text("…\(cb)").font(PP.font(11)).foregroundColor(PP.textLow)
                                }
                                if let ca = card.context_after, !ca.isEmpty {
                                    Text("…\(ca)").font(PP.font(11)).foregroundColor(PP.textLow)
                                }
                            }
                            .padding(10).frame(maxWidth: .infinity, alignment: .leading)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                        }
                        if card.opKind != .drop {
                            VStack(alignment: .leading, spacing: 6) {
                                Text(L10n("Change to")).font(PP.font(11, .bold)).foregroundColor(PP.textLow)
                                Text(displayRevised()).font(PP.font(13)).foregroundColor(PP.textHi)
                            }
                            .padding(10).frame(maxWidth: .infinity, alignment: .leading)
                            .background(PP.green.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
                        }
                        // 追问输入（预设 + 自由输入——走轻量模型；请求体仅该卡上下文——规格 v2 §10-12）
                        VStack(alignment: .leading, spacing: 6) {
                            Text(L10n("Ask")).font(PP.font(11, .bold)).foregroundColor(PP.textLow)
                            HStack(spacing: 6) {
                                ForEach([L10n("Shorter"), L10n("More colloquial"), L10n("To put it another way")], id: \.self) { p in
                                    Button(p) { followup = p }
                                        .font(PP.font(11)).foregroundColor(PP.accentText)
                                        .padding(.horizontal, 8).padding(.vertical, 4)
                                        .background(Capsule().fill(PP.accent.opacity(0.1)))
                                }
                            }
                            HStack {
                                TextField(L10n("Or tell me how to change it"), text: $followup)
                                    .font(PP.font(12))
                                Button {
                                    sendFollowup()
                                } label: {
                                    if followupBusy { ProgressView() } else { Image(systemName: "arrow.up.circle.fill") }
                                }
                                .disabled(followup.isEmpty || followupBusy)
                            }
                            .padding(8)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                            if let reply = followupReply {
                                Text(reply).font(PP.font(12)).foregroundColor(PP.textHi)
                                    .padding(10).frame(maxWidth: .infinity, alignment: .leading)
                                    .background(PP.accent.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
                            }
                        }
                        actions
                    }
                    .padding(16)
                }
                .background(PP.bg)
                .navigationTitle(L10n("Comment details")).navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .topBarLeading) { Button(L10n("Close")) { dismiss() } } }
            }
        }
        private func displayRevised() -> String {
            guard let d = session.decision(of: card.id), let mv = d.metricValue, !mv.isEmpty,
                  let orig = card.metric_value, !orig.isEmpty, card.revised.contains(orig) else { return card.revised }
            return card.revised.replacingOccurrences(of: orig, with: mv)
        }
        /// 追问：轻量模型改写（v5.0 端点 = /api/review/card/followup——服务端仅收卡上下文，隐私+成本双断言）
        private func submitAsk() {
            askBusy = true
            Task { @MainActor in
                defer { askBusy = false }
                let r: APIResult<AskBox> = await app.api.request(
                    "POST", "/api/review/card/ask",
                    body: ["report_id": session.reportID, "card_id": card.id, "answer": askAnswer])
                if case .ok(let b) = r, let c = b.card {
                    session.replaceCard(c)
                    session.adopt(c)
                    dismiss()
                }
            }
        }

        private func sendFollowup() {
            followupBusy = true
            followupReply = nil
            Task { @MainActor in
                defer { followupBusy = false }
                struct ReplyBox: Codable { let revised: String }
                let r: APIResult<ReplyBox> = await AppState.shared.api.request(
                    "POST", "/api/review/card/followup",
                    body: ["section_title": card.section_title,
                           "original": card.opKind == .add ? "" : card.original,
                           "revised": card.revised,
                           "instruction": followup])
                if case .ok(let b) = r { followupReply = b.revised }
                else if case .fail(let e) = r { followupReply = e.message }
            }
        }
        private var actions: some View {
            let st = session.state(of: card.id)
            return HStack(spacing: 8) {
                if st != .adopted {
                    Button { session.adopt(card); dismiss() } label: {
                        Text(L10n("Adoption")).font(PP.font(14, .semibold)).foregroundColor(PP.onAccent)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    Button { onMetric() } label: {
                        Text(L10n("Change the indicator")).font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .background(PP.accent.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                } else {
                    Button { session.undo(card) } label: {
                        Text(L10n("Withdraw adoption")).font(PP.font(14, .semibold)).foregroundColor(PP.textMid)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                }
                if st != .skipped {
                    Button { session.skip(card); dismiss() } label: {
                        Text(L10n("Skip")).font(PP.font(14, .semibold)).foregroundColor(PP.textMid)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                }
            }
        }
    }

    // MARK: 改指标 sheet（数字键盘 + 「用行业均值」快捷——规格 §5.4）
    struct MetricSheet: View {
        @ObservedObject var session: EditSession
        let card: ReviewCard
        @Environment(\.dismiss) private var dismiss

        var body: some View {
            VStack(alignment: .leading, spacing: 14) {
                Text(L10n("Change the indicator")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                Text(card.original).font(PP.font(12)).foregroundColor(PP.textLow).lineLimit(2)
                TextField(L10n("Fill in your real numbers"), text: $session.metricDraft)
                    .keyboardType(.decimalPad)
                    .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                    .padding(12)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                if let mv = card.metric_value, !mv.isEmpty {
                    Button(L10n("Use the industry average ({0}{1})·The yellow monogram reminds you to replace it with real numbers", mv, card.metric_unit ?? "")) {
                        session.metricDraft = mv
                    }
                    .font(PP.font(12)).foregroundColor(PP.yellow)
                }
                Text(L10n("Red line: The panel will not make up numbers for you - fill in the actual amount you have done, and the report will be credible."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                Button {
                    session.decisions[card.id] = CardDecision(cardID: card.id, state: .adopted, metricValue: session.metricDraft)
                    dismiss()
                } label: {
                    Text(L10n("Filled out, accepted")).font(PP.font(14, .semibold)).foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 46)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 12)))
                }
                Spacer()
            }
            .padding(16)
            .background(PP.bg)
            .task { session.metricDraft = session.decision(of: card.id)?.metricValue ?? "" }
        }
    }

    // MARK: 工具
    @State private var bumpTick = 0
    private func bump() { bumpTick += 1 }
    private func showToast(_ t: String) {
        withAnimation { toast = t }
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            withAnimation { toast = nil }
        }
    }
}

extension Array where Element == String {
    func deduped() -> [String] {
        var seen = Set<String>()
        return filter { seen.insert($0).inserted }
    }
}
