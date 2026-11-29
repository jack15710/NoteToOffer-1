// BragLedgerView.swift — v7.1 最小「成长账本」（r10）：episodes / 周整理 / 成长动作。
// 数据全部来自后端 /api/ledger/*（真实 brag/capture 聚合；前端不造数据）。
import SwiftUI

// MARK: - Models（与 /api/ledger 响应逐字段对齐；接口用 snake_case，不走自动转换）

struct LedgerSummary: Codable {
    var captures_total: Int
    var week_entries: Int
    var by_origin: [String: Int]
    var episodes: Int
    var open_actions: Int
    var done_actions: Int
    var weekly_digests: Int
    var last_captured_at: String?
    var latest_digest_id: String?
}

struct LedgerSummaryBox: Codable {
    var summary: LedgerSummary
    var tier: String?
}

struct LedgerEpisode: Codable, Identifiable, Hashable {
    var id: String
    var title: String
    var kind: String
    var org: String
    var role: String
    var started_at: String
    var ended_at: String
    var status: String
    var created_at: String
    var capture_count: Int
    var last_captured_at: String?
}

struct LedgerEpisodesBox: Codable {
    var episodes: [LedgerEpisode]
    var count: Int
}

struct LedgerEpisodeBox: Codable { var episode: LedgerEpisode }

struct LedgerEpisodeUpdate: Codable, Hashable {
    var episode_id: String
    var title: String
    var count: Int
}

struct LedgerDigest: Codable, Identifiable, Hashable {
    var id: String
    var week_start: String
    var week_end: String
    var tier: String
    var summary_text: String
    var keywords: [String]
    var entry_ids: [String]
    var episode_updates: [LedgerEpisodeUpdate]
    var organized_at: String
    var entry_count: Int
    var by_origin: [String: Int]
}

struct LedgerDigestsBox: Codable {
    var digests: [LedgerDigest]
    var count: Int
}

struct LedgerDigestBox: Codable { var digest: LedgerDigest }

struct LedgerGrowthAction: Codable, Identifiable, Hashable {
    var id: String
    var title: String
    var rationale: String
    var source: String
    var direction_id: String?
    var source_review_id: String?
    var status: String
    var linked_brag_ids: [String]
    var created_at: String
    var completed_at: String?
}

struct LedgerActionsBox: Codable {
    var growth_actions: [LedgerGrowthAction]
    var count: Int
}

struct LedgerActionBox: Codable { var growth_action: LedgerGrowthAction }

// MARK: - API

@MainActor
final class LedgerAPI {
    static let shared = LedgerAPI()
    private let api = APIClient.shared

    func summary() async -> APIResult<LedgerSummaryBox> {
        await api.request("GET", "/api/ledger")
    }

    func episodes() async -> APIResult<LedgerEpisodesBox> {
        await api.request("GET", "/api/ledger/episodes")
    }

    func createEpisode(title: String, org: String) async -> APIResult<LedgerEpisodeBox> {
        await api.request("POST", "/api/ledger/episodes", body: ["title": title, "kind": "project", "org": org])
    }

    func digests() async -> APIResult<LedgerDigestsBox> {
        await api.request("GET", "/api/ledger/weekly-digests?limit=12")
    }

    func generateDigest() async -> APIResult<LedgerDigestBox> {
        await api.request("POST", "/api/ledger/weekly-digests", body: [String: Any]())
    }

    func actions(status: String = "all") async -> APIResult<LedgerActionsBox> {
        await api.request("GET", "/api/ledger/growth-actions?status=\(status)&limit=50")
    }

    func createAction(title: String) async -> APIResult<LedgerActionBox> {
        await api.request("POST", "/api/ledger/growth-actions",
                          body: ["title": title, "source": "weekly", "rationale": L10n("Manual accounting from growth ledger")])
    }

    func completeAction(id: String) async -> APIResult<LedgerActionBox> {
        await api.request("POST", "/api/ledger/growth-actions/\(id)/complete", body: [String: Any]())
    }
}

// MARK: - View

struct BragLedgerView: View {
    @State private var summary: LedgerSummary?
    @State private var digest: LedgerDigest?
    @State private var episodes: [LedgerEpisode] = []
    @State private var actions: [LedgerGrowthAction] = []
    @State private var newEpisode = ""
    @State private var newAction = ""
    @State private var busy = false
    @State private var error: String?
    @State private var note: String?

    // v7.1 Brag 可用性 P0：检索/筛选（P0-1）、待补全（P0-2）、热力图（P0-3）。
    @State private var activity: LedgerActivityBox?
    @State private var activityLoading = false
    @State private var activityError: String?
    @State private var query = ""
    @State private var kindFilter = "all"
    @State private var missingFilter = "all"
    @State private var rangeFilter: LedgerRangePreset = .all
    @State private var tagFilter: String?
    @State private var knownTags: [String] = []
    @State private var entries: [LedgerEntry] = []
    @State private var entriesNext: String?
    @State private var entriesTotal = 0
    @State private var entriesLoading = false
    @State private var entriesLoaded = false
    @State private var entriesError: String?
    @State private var loadingMore = false
    @State private var searchToken = UUID()
    @State private var debounceTask: Task<Void, Never>?
    @State private var pendingEvidenceCount = 0
    @State private var pendingNumberCount = 0
    @State private var pendingLoading = false
    @State private var pendingEvidenceItems: [LedgerEntry] = []
    @State private var pendingNumberItems: [LedgerEntry] = []
    @State private var activeSheet: LedgerSheet?

    private enum LedgerSheet: Identifiable {
        case pending
        case edit(LedgerEntry)
        var id: String {
            switch self {
            case .pending: return "pending"
            case .edit(let e): return "edit-\(e.id)"
            }
        }
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let error { Text(error).font(.system(size: 12)).foregroundColor(PP.red) }
                if let note { Text(note).font(.system(size: 12)).foregroundColor(PP.green) }

                organizeCard
                searchCard
                // 检索时结果紧跟筛选条（一屏内能同时看到关键词/高亮/命中数）；
                // 未筛选时先给「待补全 + 热力图」面板，再给最近记录。
                if hasActiveFilters {
                    resultsCard
                    pendingCard
                    heatmapCard
                } else {
                    pendingCard
                    heatmapCard
                    resultsCard
                }
                overviewCard
                digestCard
                episodeSection
                actionSection

                Text(L10n("Data comes from real brag/random records in the backend; weekly aggregation is done as deterministic aggregation (no model calls)."))
                    .font(.system(size: 11)).foregroundColor(PP.textLow).padding(.top, 4)
            }.padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("Growth ledger"))
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button { Task { await load() } } label: { Image(systemName: "arrow.clockwise") }
            }
        }
        .refreshable { await load() }
        .task {
            #if DEBUG
            // QA 截图入口（仅环境变量，不改变正常导航）：预置检索词，用于验证中文搜索/高亮。
            if let q = ProcessInfo.processInfo.environment["PP_LEDGER_Q"], !q.isEmpty { query = q }
            #endif
            await load()
        }
        .sheet(item: $activeSheet) { sheet in
            switch sheet {
            case .pending:
                LedgerPendingSheet(evidenceItems: pendingEvidenceItems,
                                   numberItems: pendingNumberItems,
                                   loading: pendingLoading) {
                    Task { await refreshAfterEvidenceChange() }
                }
            case .edit(let entry):
                LedgerEvidenceEditor(entry: entry) { _ in
                    note = L10n("Evidence saved")
                    Task { await refreshAfterEvidenceChange() }
                }
            }
        }
    }

    /// r16：「整理进简历」钩子（Brag 素材整理）。免费点开会收到 402 付费墙（服务端真闸）。
    private var organizeCard: some View {
        V7Card {
            Text(L10n("Organize into resume")).font(.system(size: 16, weight: .bold)).foregroundColor(PP.textHi)
            Text(L10n("Organize the brag/random notes into materials that can be included in the resume: paragraphs of suggestions, English bullets, why they match the target direction, and what facts are still missing. It only organizes materials, does not generate resumes, and does not issue scores."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            NavigationLink { BragDigestView() } label: {
                HStack(spacing: 6) {
                    Image(systemName: "wand.and.stars").font(.system(size: 13))
                    Text(L10n("Start organizing")).font(.system(size: 13, weight: .semibold))
                    Spacer()
                    Image(systemName: "chevron.right").font(.system(size: 11))
                }
                .foregroundColor(PP.accentText)
                .padding(.horizontal, 12).frame(height: 40)
                .background(PP.accent.opacity(0.1).clipShape(RoundedRectangle(cornerRadius: 10)))
            }
            .buttonStyle(.plain)
        }
    }

    // MARK: P0-1 检索 + 筛选条（kind / tag / 待补全 / 时间预设；不做页面重做）

    private var hasActiveFilters: Bool {
        !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || kindFilter != "all" || missingFilter != "all"
            || rangeFilter != .all || tagFilter != nil
    }

    private var searchCard: some View {
        V7Card {
            HStack {
                Text(L10n("Find a record")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
                if hasActiveFilters {
                    Button(L10n("Clear filter")) { clearFilters() }
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        .accessibilityIdentifier("ledger.filters.clear")
                }
            }
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 12)).foregroundColor(PP.textLow)
                TextField(L10n("Search original words / title / tag (such as team building)"), text: $query)
                    .font(.system(size: 13)).foregroundColor(PP.textHi)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.search)
                    .onSubmit { debounceTask?.cancel(); Task { await searchEntries(reset: true) } }
                    .accessibilityIdentifier("ledger.search")
                if !query.isEmpty {
                    Button { query = "" } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.system(size: 13)).foregroundColor(PP.textLow)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 10).padding(.vertical, 9)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
            .onChange(of: query) { _, _ in scheduleSearch() }

            filterRow(L10n("Type"), options: [(L10n("All"), "all"), (L10n("Journal"), "capture"), ("Brag", "brag")],
                      selected: kindFilter, idPrefix: "ledger.kind") { v in
                kindFilter = v
                Task { await searchEntries(reset: true) }
            }
            filterRow(L10n("Complete"), options: [(L10n("All"), "all"), (L10n("Evidence to be supplemented"), "evidence"), (L10n("Number to be filled"), "number")],
                      selected: missingFilter, idPrefix: "ledger.missing") { v in
                missingFilter = v
                Task { await searchEntries(reset: true) }
            }
            rangeRow
            if !knownTags.isEmpty { tagRow }
            Text(entriesLoaded ? resultSummary : L10n("You can search for keywords and filter by type/tag/to be completed/time."))
                .font(.system(size: 11)).foregroundColor(PP.textLow)
        }
    }

    private func filterRow(_ label: String, options: [(String, String)], selected: String,
                           idPrefix: String, onTap: @escaping (String) -> Void) -> some View {
        HStack(spacing: 6) {
            Text(label).font(.system(size: 10)).foregroundColor(PP.textLow)
                .frame(width: 26, alignment: .leading)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(options, id: \.1) { opt in
                        chip(opt.0, selected: selected == opt.1, id: "\(idPrefix).\(opt.1)") {
                            onTap(opt.1)
                        }
                    }
                }
            }
        }
    }

    private var rangeRow: some View {
        HStack(spacing: 6) {
            Text(L10n("Time")).font(.system(size: 10)).foregroundColor(PP.textLow)
                .frame(width: 26, alignment: .leading)
            ForEach(LedgerRangePreset.allCases) { preset in
                chip(preset.title, selected: rangeFilter == preset, id: "ledger.range.\(preset.rawValue)") {
                    rangeFilter = preset
                    Task { await searchEntries(reset: true) }
                }
            }
            Spacer()
        }
    }

    private var tagRow: some View {
        HStack(spacing: 6) {
            Text(L10n("Label")).font(.system(size: 10)).foregroundColor(PP.textLow)
                .frame(width: 26, alignment: .leading)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(knownTags, id: \.self) { tag in
                        chip("#\(tag)", selected: tagFilter == tag, id: "ledger.tag.\(tag)") {
                            tagFilter = (tagFilter == tag) ? nil : tag
                            Task { await searchEntries(reset: true) }
                        }
                    }
                }
            }
        }
    }

    private func chip(_ title: String, selected: Bool, id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 11, weight: selected ? .semibold : .regular))
                .foregroundColor(selected ? PP.accentText : PP.textMid)
                .padding(.horizontal, 9).padding(.vertical, 5)
                .background((selected ? PP.accent.opacity(0.16) : PP.bgCardHi).clipShape(Capsule()))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(id)
    }

    private var resultSummary: String {
        if hasActiveFilters {
            return L10n("Found {0} items", entriesTotal) + (entriesTotal > entries.count ? L10n("· {0} items displayed", entries.count) : "")
        }
        return L10n("Recent records · Total {0}", entriesTotal)
    }

    // MARK: P0-2 待补全卡片（N 条；两类缺口分开；点进去补 evidence）

    private var pendingCard: some View {
        V7Card {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(pendingEvidenceCount + pendingNumberCount > 0
                         ? L10n("{0} items to be completed", pendingEvidenceCount + pendingNumberCount)
                         : L10n("No records to be completed"))
                        .font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                    Text(L10n("Missing evidence {0} · Missing numbers {1}", pendingEvidenceCount, pendingNumberCount))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                Spacer()
                if pendingEvidenceCount + pendingNumberCount > 0 {
                    Button { openPending() } label: {
                        Text(L10n("To complete"))
                            .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                            .padding(.horizontal, 12).frame(height: 34)
                            .background(PP.accent.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 10)))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("ledger.pending.open")
                }
            }
            Text(L10n("Write it down first and fill in the details later: click one to fill in the role/scale/action/result/number/output, and the queue will be reduced in real time."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: 检索结果（加载/错误/空态可见；命中高亮；游标分页）

    private var resultsCard: some View {
        V7Card {
            HStack {
                Text(L10n("Record")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
                if entriesLoaded {
                    Text(resultSummary).font(.system(size: 10)).foregroundColor(PP.textLow)
                }
            }
            if let entriesError {
                Text(entriesError).font(.system(size: 12)).foregroundColor(PP.red)
                    .fixedSize(horizontal: false, vertical: true)
                Button(L10n("Retry")) { Task { await searchEntries(reset: true) } }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    .frame(minHeight: 36)
            } else if entriesLoading && entries.isEmpty {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Retrieving…")).font(.system(size: 12)).foregroundColor(PP.textLow)
                }.padding(.vertical, 8)
            } else if entries.isEmpty {
                Text(hasActiveFilters
                     ? L10n("No matching records - change the keyword, or relax the type/tag/time filter.")
                     : L10n("The ledger is still empty - write down the first entry and it will appear here."))
                    .font(.system(size: 12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.vertical, 6)
            } else {
                ForEach(entries) { e in
                    Button { activeSheet = .edit(e) } label: {
                        LedgerEntryRow(entry: e, query: query)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("ledger.result.\(e.id)")
                }
                if let next = entriesNext, !next.isEmpty {
                    Button { Task { await loadMoreEntries() } } label: {
                        HStack(spacing: 8) {
                            if loadingMore { ProgressView().tint(PP.accentText) }
                            Text(loadingMore ? L10n("Turning the next page...") : L10n("Scroll further down ↓"))
                                .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                        }
                        .frame(maxWidth: .infinity).frame(minHeight: 44)
                    }
                    .buttonStyle(.plain)
                    .disabled(loadingMore)
                    .accessibilityIdentifier("ledger.results.more")
                } else {
                    Text(L10n("Already finished - only show your own records"))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                        .frame(maxWidth: .infinity).padding(.vertical, 8)
                }
            }
        }
        .accessibilityIdentifier("ledger.results")
    }

    // MARK: P0-3 活动热力图（13×7；连续/本周/累计，组件见 BragLedgerInsights.swift）

    private var heatmapCard: some View {
        LedgerHeatmapCard(activity: activity, weekEntries: summary?.week_entries ?? 0,
                          loading: activityLoading, error: activityError) {
            Task { await loadActivity() }
        }
    }

    // MARK: 概览（原有 r10 统计卡；热力图组件见 LedgerHeatmapCard）

    private var overviewCard: some View {
        V7Card {
            Text(L10n("Growth ledger")).font(.system(size: 16, weight: .bold)).foregroundColor(PP.textHi)
            if let s = summary {
                HStack(spacing: 18) {
                    stat("\(s.captures_total)", L10n("Record"))
                    stat("\(s.week_entries)", L10n("This week"))
                    stat("\(s.episodes)", L10n("Experience"))
                    stat("\(s.open_actions)", L10n("To-do"))
                }
                if !s.by_origin.isEmpty {
                    Text(L10n("Source:") + s.by_origin.sorted { $0.key < $1.key }
                        .map { "\($0.key) \($0.value)" }.joined(separator: " · "))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                }
                if let last = s.last_captured_at, !last.isEmpty {
                    Text(L10n("Latest entry: {0}", last.prefix(10))).font(.system(size: 11)).foregroundColor(PP.textLow)
                }
            } else {
                Text(L10n("Loading…")).font(.system(size: 12)).foregroundColor(PP.textLow)
            }
        }
    }

    private var digestCard: some View {
        V7Card {
            HStack {
                Text(L10n("Finishing this week")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
                Button(busy ? L10n("Generating…") : L10n("Generate/refresh")) { Task { await generateDigest() } }
                    .buttonStyle(.bordered).disabled(busy)
            }
            if let d = digest {
                Text("Week of \(d.week_start) → \(d.week_end) · \(d.entry_count) entries")
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
                Text(d.summary_text).font(.system(size: 12)).foregroundColor(PP.textHi).textSelection(.enabled)
                if !d.keywords.isEmpty {
                    Text(L10n("Label:") + d.keywords.joined(separator: " · "))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                }
            } else {
                Text(L10n("There is no weekly arrangement yet. Click \"Generate/Refresh\" to aggregate this week based on real records (if there are no records, it will be stated truthfully)."))
                    .font(.system(size: 12)).foregroundColor(PP.textMid)
            }
        }
    }

    private var episodeSection: some View {
        V7Card {
            Text(L10n("Experience episodes")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
            if episodes.isEmpty {
                Text(L10n("Group scattered records into a period of experience (project/internship/club), and summarize them by experience on a weekly basis."))
                    .font(.system(size: 12)).foregroundColor(PP.textMid)
            }
            ForEach(episodes) { e in
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(e.title).font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                        Text([e.kind, e.org, e.status].filter { !$0.isEmpty }.joined(separator: " · ") + L10n("· Evidence {0}", e.capture_count))
                            .font(.system(size: 11)).foregroundColor(PP.textLow)
                    }
                    Spacer()
                }.padding(.vertical, 2)
            }
            HStack(spacing: 8) {
                TextField(L10n("New experience title (such as Billing migration)"), text: $newEpisode)
                    .textFieldStyle(.roundedBorder).font(.system(size: 12))
                Button(L10n("Add to")) { Task { await addEpisode() } }
                    .buttonStyle(.bordered).disabled(newEpisode.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
    }

    private var actionSection: some View {
        V7Card {
            Text(L10n("Growth action")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
            if actions.isEmpty {
                Text(L10n("No growth moves. You can write a specific, verifiable action.")).font(.system(size: 12)).foregroundColor(PP.textMid)
            }
            ForEach(actions) { a in
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(a.title).font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                        Text([a.source, a.status == "done" ? L10n("Completed") : L10n("In progress")].joined(separator: " · "))
                            .font(.system(size: 11)).foregroundColor(a.status == "done" ? PP.green : PP.textLow)
                    }
                    Spacer()
                    if a.status != "done" {
                        Button(L10n("Done")) { Task { await complete(a) } }.buttonStyle(.bordered).font(.system(size: 12))
                    }
                }.padding(.vertical, 2)
            }
            HStack(spacing: 8) {
                TextField(L10n("New growth actions (specific, verifiable)"), text: $newAction)
                    .textFieldStyle(.roundedBorder).font(.system(size: 12))
                Button(L10n("Add to")) { Task { await addAction() } }
                    .buttonStyle(.bordered).disabled(newAction.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
    }

    private func stat(_ v: String, _ label: String) -> some View {
        VStack(spacing: 2) {
            Text(v).font(.system(size: 18, weight: .bold)).foregroundColor(PP.textHi)
            Text(label).font(.system(size: 10)).foregroundColor(PP.textLow)
        }
    }

    // MARK: actions

    private func load() async {
        if case .ok(let b) = await LedgerAPI.shared.summary() { summary = b.summary }
        if case .ok(let b) = await LedgerAPI.shared.episodes() { episodes = b.episodes }
        if case .ok(let b) = await LedgerAPI.shared.digests() { digest = b.digests.first }
        if case .ok(let b) = await LedgerAPI.shared.actions() { actions = b.growth_actions }
        await searchEntries(reset: true)
        await loadActivity()
        await loadPendingCounts()
    }

    // MARK: P0-1 数据

    private func scheduleSearch() {
        debounceTask?.cancel()
        debounceTask = Task {
            try? await Task.sleep(nanoseconds: 350_000_000)
            guard !Task.isCancelled else { return }
            await searchEntries(reset: true)
        }
    }

    private func searchEntries(reset: Bool) async {
        let token = UUID()
        searchToken = token
        entriesError = nil
        if reset {
            entriesLoading = true
            entriesLoaded = false
        }
        let box = await LedgerAPI.shared.entries(
            q: query,
            kind: kindFilter == "all" ? "" : kindFilter,
            tag: tagFilter ?? "",
            from: rangeFilter.from,
            to: "",
            missing: missingFilter == "all" ? "" : missingFilter,
            cursor: reset ? nil : entriesNext,
            limit: 20)
        guard token == searchToken else { return }
        switch box {
        case .ok(let b):
            if reset {
                entries = b.items
            } else {
                let existing = Set(entries.map(\.id))
                entries.append(contentsOf: b.items.filter { !existing.contains($0.id) })
            }
            entriesNext = b.next_cursor
            entriesTotal = b.total_estimate ?? entries.count
            entriesLoaded = true
            if reset { mergeTags(b.items) }
        case .fail(let e):
            entriesError = e.message.isEmpty ? L10n("Retrieval failed - try again") : e.message
            entriesLoaded = true
        }
        if reset { entriesLoading = false }
    }

    private func loadMoreEntries() async {
        guard !loadingMore, let next = entriesNext, !next.isEmpty else { return }
        loadingMore = true
        await searchEntries(reset: false)
        loadingMore = false
    }

    /// 标签筛选候选项：只从真实结果里累积（不造标签）；按出现频次取前 10。
    private func mergeTags(_ items: [LedgerEntry]) {
        var freq: [String: Int] = [:]
        for e in items { for t in e.tags where !t.isEmpty { freq[t, default: 0] += 1 } }
        var merged = Set(knownTags)
        merged.formUnion(freq.keys)
        let sorted = merged.sorted { a, b in
            let fa = freq[a] ?? 0, fb = freq[b] ?? 0
            return fa == fb ? a < b : fa > fb
        }
        knownTags = Array(sorted.prefix(10))
    }

    private func clearFilters() {
        debounceTask?.cancel()
        query = ""
        kindFilter = "all"
        missingFilter = "all"
        rangeFilter = .all
        tagFilter = nil
        Task { await searchEntries(reset: true) }
    }

    // MARK: P0-2 数据

    private func loadPendingCounts() async {
        if case .ok(let b) = await LedgerAPI.shared.entries(q: "", kind: "", tag: "", from: "", to: "",
                                                           missing: "evidence", cursor: nil, limit: 1) {
            pendingEvidenceCount = b.total_estimate ?? b.items.count
        }
        if case .ok(let b) = await LedgerAPI.shared.entries(q: "", kind: "", tag: "", from: "", to: "",
                                                           missing: "number", cursor: nil, limit: 1) {
            pendingNumberCount = b.total_estimate ?? b.items.count
        }
    }

    private func openPending() {
        activeSheet = .pending
        pendingLoading = true
        pendingEvidenceItems = []
        pendingNumberItems = []
        Task {
            if case .ok(let b) = await LedgerAPI.shared.entries(q: "", kind: "", tag: "", from: "", to: "",
                                                               missing: "evidence", cursor: nil, limit: 50) {
                pendingEvidenceItems = b.items
            }
            if case .ok(let b) = await LedgerAPI.shared.entries(q: "", kind: "", tag: "", from: "", to: "",
                                                               missing: "number", cursor: nil, limit: 50) {
                pendingNumberItems = b.items
            }
            pendingLoading = false
        }
    }

    private func refreshAfterEvidenceChange() async {
        await loadPendingCounts()
        await searchEntries(reset: true)
    }

    // MARK: P0-3 数据

    private func loadActivity() async {
        activityLoading = true
        activityError = nil
        switch await LedgerAPI.shared.activity(days: 90) {
        case .ok(let b):
            activity = b
        case .fail(let e):
            activityError = e.message.isEmpty ? L10n("Heat map loading failed") : e.message
        }
        activityLoading = false
    }

    private func generateDigest() async {
        busy = true; error = nil; note = nil
        switch await LedgerAPI.shared.generateDigest() {
        case .ok(let b):
            digest = b.digest
            note = L10n("{0} Weekly summary generated", b.digest.week_start)
        case .fail(let e):
            error = e.message
        }
        busy = false
        await load()
    }

    private func addEpisode() async {
        let title = newEpisode.trimmingCharacters(in: .whitespaces)
        guard !title.isEmpty else { return }
        switch await LedgerAPI.shared.createEpisode(title: title, org: "") {
        case .ok: newEpisode = ""; note = L10n("Experience added")
        case .fail(let e): error = e.message
        }
        await load()
    }

    private func addAction() async {
        let title = newAction.trimmingCharacters(in: .whitespaces)
        guard !title.isEmpty else { return }
        switch await LedgerAPI.shared.createAction(title: title) {
        case .ok: newAction = ""; note = L10n("Growth action added")
        case .fail(let e): error = e.message
        }
        await load()
    }

    private func complete(_ a: LedgerGrowthAction) async {
        switch await LedgerAPI.shared.completeAction(id: a.id) {
        case .ok: note = L10n("Completed: {0}", a.title)
        case .fail(let e): error = e.message
        }
        await load()
    }
}

// 轻量卡片（与 V71Card 同视觉；单独命名避免与评审流程耦合）
struct V7Card<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 8) { content }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard)
            .clipShape(RoundedRectangle(cornerRadius: 16))
    }
}
