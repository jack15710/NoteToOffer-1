// JobsDirectionsView.swift — r76 J1：方向卡页（每张卡独立搜索 + 10 条 + 卡底分页）。
//
// 数据：GET /api/jobs/by-direction（≤5 卡）；每卡搜索/翻页复用 GET /api/jobs?direction=…
// 已移除第三层方向详情与全部批处理入口。
import SwiftUI

struct JobsDirectionsView: View {
    @State private var cards: [JobDirectionCard] = []
    @State private var loading = false
    @State private var error: String?
    @State private var showAdd = false
    @State private var addText = ""
    @State private var addCompany = ""
    @State private var addPosition = ""
    @State private var addPush = true
    @State private var addBusy = false
    @State private var addError: String?
    @State private var replaceCard: JobDirectionCard?
    @State private var deleteCard: JobDirectionCard?
    @State private var showApplications = false

    private var remaining: Int { max(0, 5 - cards.count) }

    var body: some View {
        ScrollViewReader { proxy in
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(alignment: .firstTextBaseline) {
                    Text(L10n("Jobs")).font(PP.font(24, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Button(L10n("Applications ›")) { showApplications = true }
                        .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("jobs.applications.entry")
                }
                Text(L10n("Grouped by your directions"))
                    .font(PP.font(12)).foregroundColor(PP.textMid)

                directionResumeGuide

                if let error {
                    HStack(alignment: .top, spacing: 8) {
                        Text(error).font(PP.font(12)).foregroundColor(PP.red)
                            .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                        Button(L10n("Retry")) { Task { await load() } }
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            .buttonStyle(.plain)
                    }
                    .padding(10)
                    .background(PP.red.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
                }

                if loading && cards.isEmpty {
                    HStack(spacing: 8) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Loading directions…")).font(PP.font(12)).foregroundColor(PP.textMid)
                    }
                    .frame(maxWidth: .infinity, minHeight: 120)
                } else {
                    ForEach(cards) { card in
                        DirectionJobsCardView(card: card,
                                              onEdit: { openAdd(card) },
                                              onDelete: { deleteCard = card },
                                              onTogglePush: { Task { await togglePush(card) } })
                            .id("jobs.card.\(card.direction)")
                    }
                    addButton
                }
            }
            .padding(.horizontal, 20)
            .padding(.top, 2)
            .padding(.bottom, PPTabBar.contentInset)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
        .task {
            if ProcessInfo.processInfo.environment["PP_QA_JOBS_CARD_SCROLL"] == "1" {
                for _ in 0..<24 {
                    try? await Task.sleep(nanoseconds: 300_000_000)
                    if let first = cards.first {
                        withAnimation(.easeInOut(duration: 0.3)) {
                            proxy.scrollTo("jobs.card.\(first.direction)", anchor: .top)
                        }
                        return
                    }
                }
            }
        }
        .task {
            await load()
            if ProcessInfo.processInfo.environment["PP_QA_JOBS_APPLICATIONS"] == "1" {
                showApplications = true
            } else if ProcessInfo.processInfo.environment["PP_QA_JOBS_ADD"] == "1" {
                openAdd(nil)
            }
        }
        .refreshable { await load() }
        .sheet(isPresented: $showAdd) { addSheet }
        .alert(L10n("Delete this direction?"), isPresented: Binding(
            get: { deleteCard != nil },
            set: { if !$0 { deleteCard = nil } }
        )) {
            Button(L10n("Delete"), role: .destructive) {
                if let c = deleteCard { Task { await deleteDirection(c) } }
            }
            Button(L10n("Cancel"), role: .cancel) { deleteCard = nil }
        } message: {
            Text(L10n("The jobs stay available; only this direction card is removed. You can add it again later."))
        }
        .navigationDestination(isPresented: $showApplications) { JobApplicationsView() }
        }
    }

    /// 方向卡顶部引导：先去评审方向简历（只带方向，不带 JD）。
    private var directionResumeGuide: some View {
        NavigationLink {
            ReviewFlowV71View(prefillTargetRole: cards.first?.title ?? "",
                              prefillJD: "",
                              prefillCompany: "",
                              prefillResumeText: "")
        } label: {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "sparkles")
                    .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.accentText)
                VStack(alignment: .leading, spacing: 2) {
                    Text(L10n("Build a direction resume first, then align per JD for a higher pass rate"))
                        .font(PP.font(11.5, .semibold)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(L10n("Generate direction resume →"))
                        .font(PP.font(10.5, .semibold)).foregroundColor(PP.accentText)
                }
                Spacer(minLength: 0)
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("jobs.direction.resumeGuide")
    }

    private func openAdd(_ card: JobDirectionCard? = nil) {
        replaceCard = card
        addText = card?.title ?? ""
        addCompany = card?.company_filter ?? ""
        addPosition = card?.position_filter ?? ""
        addPush = card?.pushOn ?? true
        addError = nil
        showAdd = true
    }

    private var addButton: some View {
        Button {
            openAdd(nil)
        } label: {
            Text(remaining > 0
                 ? L10n("+ Add a direction ({0} left)", remaining)
                 : L10n("5 of 5 directions · Delete one to add another"))
                .font(PP.font(13, .semibold))
                .foregroundColor(remaining > 0 ? PP.accentText : PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 44)
                .background(Color.clear)
                .overlay(
                    RoundedRectangle(cornerRadius: 16, style: .continuous)
                        .strokeBorder((remaining > 0 ? PP.accent.opacity(0.45) : PP.textLow.opacity(0.3)),
                                      style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                )
        }
        .buttonStyle(.plain)
        .disabled(remaining == 0)
        .accessibilityIdentifier("jobs.direction.add")
    }

    private var addSheet: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    Text(replaceCard == nil ? L10n("Add a direction") : L10n("Change direction"))
                        .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
                    Text(L10n("Enter a role name or keyword. It becomes a direction card and groups matching roles."))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(L10n("Direction name")).font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                    TextField(L10n("e.g. Backend / AI Product / Marketing"), text: $addText)
                        .font(PP.font(14)).padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .accessibilityIdentifier("jobs.direction.add.field")
                    Text(L10n("Company filter (optional, comma-separated)"))
                        .font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                    TextField(L10n("e.g. Acme, Stripe"), text: $addCompany)
                        .font(PP.font(14)).padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .accessibilityIdentifier("jobs.direction.add.companies")
                    Text(L10n("Fuzzy company match; up to 10 companies."))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                    Text(L10n("Role keyword filter (optional)")).font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                    TextField(L10n("e.g. backend"), text: $addPosition)
                        .font(PP.font(14)).padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .accessibilityIdentifier("jobs.direction.add.position")
                    Toggle(L10n("Notifications (available in a later version)"), isOn: $addPush)
                        .font(PP.font(12)).tint(PP.accent)
                        .accessibilityIdentifier("jobs.direction.add.push")
                    Text(L10n("This preference is saved now; notifications will be available in a later version."))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                    if let addError {
                        Text(addError).font(PP.font(11)).foregroundColor(PP.red)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Button { Task { await saveDirection() } } label: {
                        PPPrimaryButton(title: addBusy ? L10n("Saving…") : L10n("Save direction"), loading: addBusy, height: 48)
                    }
                    .buttonStyle(.plain)
                    .disabled(addBusy || addText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityIdentifier("jobs.direction.add.save")
                }
                .padding(20)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle("")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Cancel")) { showAdd = false } } }
        }
        .presentationDetents([.large])
        .ppKeyboardDone()
    }

    private func normalizedCompanyFilter(_ raw: String) -> String {
        var seen = Set<String>(); var out: [String] = []
        for part in raw.split(whereSeparator: { $0 == "," || $0 == "，" || $0 == ";" || $0 == "、" }) {
            let t = part.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !t.isEmpty else { continue }
            if seen.insert(t.lowercased()).inserted {
                out.append(t)
                if out.count >= 10 { break }
            }
        }
        return out.joined(separator: ", ")
    }

    private func togglePush(_ card: JobDirectionCard) async {
        let newValue = !card.pushOn
        if JobsDirectionsQA.isOn {
            if let i = cards.firstIndex(where: { $0.direction == card.direction }) { cards[i].push_enabled = newValue }
            return
        }
        let r = await JobAPI.shared.addDirection(card.direction, companyFilter: card.company_filter ?? "",
                                                 positionFilter: card.position_filter ?? "", pushEnabled: newValue)
        if case .ok = r {
            if let i = cards.firstIndex(where: { $0.direction == card.direction }) { cards[i].push_enabled = newValue }
        } else if case .fail(let e) = r {
            error = L10n("Couldn't update notifications: {0}", e.message)
        }
    }

    private func load() async {
        if JobsDirectionsQA.isOn {
            cards = JobsDirectionsQA.cards()
            error = nil
            return
        }
        loading = true; error = nil
        let r = await JobAPI.shared.directionCards()
        loading = false
        switch r {
        case .ok(let list): cards = Array(list.prefix(5))
        case .fail(let e): error = L10n("Couldn't load directions: {0}", e.message)
        }
    }

    private func deleteDirection(_ card: JobDirectionCard) async {
        deleteCard = nil
        if JobsDirectionsQA.isOn { cards.removeAll { $0.direction == card.direction }; return }
        let r = await JobAPI.shared.deleteDirection(card.direction)
        switch r {
        case .ok: await load()
        case .fail(let e): error = L10n("Couldn't delete this direction: {0}", e.message)
        }
    }

    private func saveDirection() async {
        let name = addText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        if replaceCard == nil && cards.count >= 5 {
            addError = L10n("You can keep at most 5 directions. Delete one before adding another."); return
        }
        addBusy = true; addError = nil
        addCompany = normalizedCompanyFilter(addCompany)
        let keepExisting = replaceCard.map { $0.title.caseInsensitiveCompare(name) == .orderedSame } ?? false
        let apiName = keepExisting ? (replaceCard?.direction ?? name) : name
        if JobsDirectionsQA.isOn {
            if let old = replaceCard {
                if keepExisting, let i = cards.firstIndex(where: { $0.direction == old.direction }) {
                    cards[i].company_filter = addCompany; cards[i].position_filter = addPosition; cards[i].push_enabled = addPush
                } else { cards.removeAll { $0.direction == old.direction } }
            }
            if !keepExisting, !cards.contains(where: { $0.title.caseInsensitiveCompare(name) == .orderedSame }) {
                cards.append(JobDirectionCard(direction: name, label: name, count: 0, items: [], suggested: false,
                                              company_filter: addCompany, position_filter: addPosition,
                                              push_enabled: addPush, new_count: 0))
            }
            addBusy = false; showAdd = false; return
        }
        if let old = replaceCard, !keepExisting { _ = await JobAPI.shared.deleteDirection(old.direction) }
        let r = await JobAPI.shared.addDirection(apiName, companyFilter: addCompany, positionFilter: addPosition, pushEnabled: addPush)
        addBusy = false
        switch r {
        case .ok: showAdd = false; await load()
        case .fail(let e):
            if e.code == "DIRECTION_LIMIT" {
                addError = L10n("You can keep at most 5 directions. Delete one before adding another.")
            } else { addError = L10n("Couldn't add this direction: {0}", e.message) }
        }
    }
}

// MARK: - 单张方向卡（独立模型，搜索/翻页只影响本卡）

struct DirectionJobsCardView: View {
    let card: JobDirectionCard
    var showMenu: Bool = true
    let onEdit: () -> Void
    let onDelete: () -> Void
    let onTogglePush: () -> Void
    @StateObject private var model: Model

    init(card: JobDirectionCard, showMenu: Bool = true,
         onEdit: @escaping () -> Void = {},
         onDelete: @escaping () -> Void = {}, onTogglePush: @escaping () -> Void = {}) {
        self.card = card; self.showMenu = showMenu
        self.onEdit = onEdit; self.onDelete = onDelete; self.onTogglePush = onTogglePush
        _model = StateObject(wrappedValue: Model(card: card))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Text(card.title)
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    .lineLimit(1).minimumScaleFactor(0.8)
                Text(L10n("{0} jobs", card.jobCount))
                    .font(PP.font(10.5)).foregroundColor(PP.textLow)
                Spacer(minLength: 4)
                if showMenu {
                    Menu {
                        Button(L10n("Edit filters")) { onEdit() }
                        Button(card.pushOn ? L10n("Notifications on (available in a later version)") : L10n("Notifications off (available in a later version)")) { onTogglePush() }
                        Button(L10n("Delete"), role: .destructive) { onDelete() }
                    } label: {
                        Image(systemName: "ellipsis").font(.system(size: 15, weight: .semibold))
                            .foregroundColor(PP.textLow).frame(width: 36, height: 30).contentShape(Rectangle())
                    }
                    .accessibilityIdentifier("jobs.direction.menu.\(card.direction)")
                }
            }

            if !card.companyFilters.isEmpty || !card.positionFilterText.isEmpty {
                HStack(spacing: 5) {
                    ForEach(Array(card.companyFilters.prefix(2)), id: \.self) { c in
                        chip(c)
                    }
                    if card.companyFilters.count > 2 { chip("+\(card.companyFilters.count - 2)") }
                    if !card.positionFilterText.isEmpty { chip(card.positionFilterText) }
                    Spacer(minLength: 0)
                }
            }

            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textLow)
                TextField(L10n("Product manager meta Houston"), text: $model.query)
                    .font(PP.font(12)).foregroundColor(PP.textHi)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .submitLabel(.search)
                    .onSubmit { model.search() }
                    .accessibilityIdentifier("jobs.direction.search.\(card.direction)")
                if !model.query.isEmpty {
                    Button { model.clearSearch() } label: {
                        Image(systemName: "xmark.circle.fill").font(.system(size: 12)).foregroundColor(PP.textLow)
                    }.buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 9).frame(height: 34)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))

            if let error = model.error {
                Text(error).font(PP.font(10)).foregroundColor(PP.red).lineLimit(2)
            }

            if model.loading && model.items.isEmpty {
                ProgressView().tint(PP.accentText).frame(maxWidth: .infinity, minHeight: 80)
            } else if model.items.isEmpty {
                Text(L10n("No roles in this direction yet."))
                    .font(PP.font(11)).foregroundColor(PP.textLow).frame(maxWidth: .infinity, minHeight: 60, alignment: .leading)
            } else {
                VStack(spacing: 4) {
                    ForEach(model.items) { job in
                        NavigationLink {
                            JobDetailView(jobID: job.id, initial: job,
                                          context: JobSearchContext(direction: card.direction, resumeID: ""))
                        } label: {
                            jobRow(job)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            HStack(spacing: 10) {
                Spacer(minLength: 0)
                Button { model.previousPage() } label: {
                    Image(systemName: "chevron.left").font(.system(size: 12, weight: .bold))
                        .foregroundColor(model.page > 0 ? PP.accentText : PP.textLow.opacity(0.4))
                        .frame(width: 32, height: 28)
                }
                .buttonStyle(.plain).disabled(model.page <= 0 || model.loading)
                Text(L10n("{0}/{1}", model.page + 1, max(1, model.pageCount)))
                    .font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                    .accessibilityIdentifier("jobs.direction.page.\(card.direction)")
                Button { model.nextPage() } label: {
                    Image(systemName: "chevron.right").font(.system(size: 12, weight: .bold))
                        .foregroundColor(model.page + 1 < model.pageCount ? PP.accentText : PP.textLow.opacity(0.4))
                        .frame(width: 32, height: 28)
                }
                .buttonStyle(.plain).disabled(model.page + 1 >= model.pageCount || model.loading)
                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity)
        }
        .padding(11)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(PP.hairline, lineWidth: 1))
        .task { model.start() }
    }

    private func chip(_ value: String) -> some View {
        Text(value).font(PP.font(9, .semibold)).foregroundColor(PP.textMid)
            .lineLimit(1).padding(.horizontal, 7).padding(.vertical, 3)
            .background(PP.bgCardHi.clipShape(Capsule()))
            .overlay(Capsule().strokeBorder(PP.hairline, lineWidth: 1))
    }

    private func jobRow(_ job: JobCard) -> some View {
        HStack(spacing: 7) {
            Text(job.companyText).font(PP.font(12, .semibold)).foregroundColor(PP.textHi).lineLimit(1)
            Text("· " + job.titleText).font(PP.font(12)).foregroundColor(PP.textMid).lineLimit(1)
            Spacer(minLength: 4)
            Text(job.locationText).font(PP.font(9.5)).foregroundColor(PP.textLow).lineLimit(1)
        }
        .padding(.horizontal, 9).frame(minHeight: 28)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous)))
        .contentShape(Rectangle())
    }

    final class Model: ObservableObject {
        let card: JobDirectionCard
        @Published var query = ""
        @Published var items: [JobCard] = []
        @Published var loading = false
        @Published var error: String?
        @Published var page = 0
        @Published var pageCount = 1
        private var pageItems: [JobCard] = []
        private var qaAll: [JobCard] = []
        private let pageSize = 10
        private var task: Task<Void, Never>?

        private var useQA: Bool {
            JobsDirectionsQA.isOn || ProcessInfo.processInfo.environment["PP_QA_HOME_EMBED"] == "1"
        }

        init(card: JobDirectionCard) {
            self.card = card
            if useQA {
                qaAll = JobsDirectionsQA.jobs(for: card.direction)
                pageCount = max(1, Int(ceil(Double(max(card.jobCount, qaAll.count)) / Double(pageSize))))
                applyQA()
            } else {
                // A：首屏只用 by-direction 返回的 items，不再二次请求。
                pageItems = Array((card.items ?? []).prefix(pageSize))
                pageCount = max(1, Int(ceil(Double(max(card.jobCount, pageItems.count)) / Double(pageSize))))
                applyFilter()
            }
        }

        func start() {
            if useQA { applyQA() } else { applyFilter() }
        }

        func search() {
            // 卡内搜索在当前已加载的这一页上过滤；翻页仍只按方向第 N 页请求。
            applyFilter()
        }

        func clearSearch() {
            query = ""
            applyFilter()
        }

        func previousPage() {
            guard page > 0, !loading else { return }
            page -= 1
            if useQA { applyQA(); return }
            loadPage(page)
        }

        func nextPage() {
            guard page + 1 < pageCount, !loading else { return }
            page += 1
            if useQA { applyQA(); return }
            loadPage(page)
        }

        private func applyFilter() {
            let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard !q.isEmpty else { items = pageItems; return }
            items = pageItems.filter { job in
                [job.companyText, job.titleText, job.locationText]
                    .joined(separator: " ").lowercased().contains(q)
            }
        }

        private func applyQA() {
            let start = page * pageSize
            pageItems = start < qaAll.count ? Array(qaAll[start..<min(qaAll.count, start + pageSize)]) : []
            applyFilter()
        }

        private func loadPage(_ target: Int) {
            task?.cancel()
            loading = true; error = nil
            task = Task { @MainActor in
                let r = await JobAPI.shared.directionPage(card.direction, page: target + 1)
                guard !Task.isCancelled else { return }
                loading = false
                switch r {
                case .ok(let box):
                    pageItems = Array(box.allItems.prefix(pageSize))
                    let total = box.total ?? card.jobCount
                    pageCount = max(1, box.pageCount ?? Int(ceil(Double(max(total, pageItems.count)) / Double(pageSize))))
                    applyFilter()
                case .fail(let e):
                    error = e.message
                }
            }
        }
    }
}

// MARK: - QA fixtures (仅 env；正常用户不会命中)

enum JobsDirectionsQA {
    static var isOn: Bool {
        ProcessInfo.processInfo.environment["PP_QA_JOBS_DIRECTIONS"] == "1"
    }

    static func cards() -> [JobDirectionCard] {
        let backend = Array(jobs(for: "backend").prefix(5))
        let product = Array(jobs(for: "product").prefix(5))
        return [
            JobDirectionCard(direction: "backend", label: "Backend / Microservices", count: 24, items: backend,
                             suggested: false, company_filter: "Acme, Stripe, Wise", position_filter: "backend",
                             push_enabled: true, new_count: 3),
            JobDirectionCard(direction: "product", label: "AI Product", count: 11, items: product,
                             suggested: false, company_filter: "Anthropic, OpenAI, Databricks", position_filter: "product manager",
                             push_enabled: true, new_count: 1)
        ]
    }

    static func jobs(for direction: String) -> [JobCard] {
        let sets: [(String, String, String)] = direction == "product"
            ? [("Anthropic","Product Manager, API","SF"), ("OpenAI","Product Manager","SF"),
               ("Databricks","PM, AI Platform","Remote"), ("Meta","Product Manager","Houston"),
               ("Stripe","Product Manager, Payments","SF"), ("Notion","Product Lead","NY"),
               ("Linear","Product Manager","Remote"), ("Figma","Product Manager","SF"),
               ("Ramp","Product Manager","NY"), ("Airbnb","Product Manager","SF"),
               ("DoorDash","Product Manager","Austin"), ("Coinbase","Product Manager","Remote")]
            : [("Stripe","Backend Engineer","SF"), ("DoorDash","Backend Engineer","Austin"),
               ("Airbnb","Backend Engineer","SF"), ("Notion","Platform Engineer","NY"),
               ("Ramp","Software Engineer","NY"), ("Meta","Backend Engineer","Houston"),
               ("Google","Backend Engineer","SF"), ("Amazon","Software Engineer","Seattle"),
               ("Uber","Backend Engineer","SF"), ("Lyft","Backend Engineer","NY"),
               ("Instacart","Backend Engineer","Remote"), ("Pinterest","Backend Engineer","SF")]
        return sets.enumerated().map { i, s in
            let json = """
            {"id":"qa-\(direction)-\(i)","company":"\(s.0)","title":"\(s.1)","location":"\(s.2)",
             "posted_at":"2026-11-2\(i % 9)T00:00:00Z","remote":\(s.2 == "Remote")}
            """
            guard let data = json.data(using: .utf8) else { return JobCard(id: "qa-\(direction)-\(i)") }
            return (try? JSONDecoder().decode(JobCard.self, from: data)) ?? JobCard(id: "qa-\(direction)-\(i)")
        }
    }
}
