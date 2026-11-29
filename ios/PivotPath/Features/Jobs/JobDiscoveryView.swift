// JobDiscoveryView.swift — 岗位发现列表（r21）。
//
// 能力：搜索（title/公司/技能/JD 关键词）、方向 chips、地点、仅远程、H-1B 历史筛选、
// 分页、空态/错误/重试、收藏；卡片展示 match 标签与 H-1B 历史徽章（附免责声明）。
// 数据只来自 GET /api/jobs；不抓第三方、不代投。
import SwiftUI

struct JobDiscoveryView: View {
    @EnvironmentObject var app: AppState

    @State private var q = ""
    @State private var location = "United States"
    @State private var remoteOnly = false
    @State private var visaHistory = false
    @State private var direction = ""
    @State private var resumeID = ""

    @State private var items: [JobCard] = []
    @State private var nextCursor: String?
    @State private var total = 0
    @State private var resumeSkills: [String] = []
    @State private var note = ""

    @State private var loading = false
    @State private var loadingMore = false
    @State private var error: String?
    @State private var didBootstrap = false
    @State private var searchTask: Task<Void, Never>?
    @State private var saveBusy: Set<String> = []
    @State private var requestSeq = 0

    private let directions: [(String, String)] = [
        (L10n("All"), ""), (L10n("Project"), "backend"), (L10n("Data"), "data"), (L10n("Product"), "product"),
        (L10n("Design"), "design"), (L10n("Market"), "marketing"), (L10n("Operations"), "operations")
    ]

    private var context: JobSearchContext {
        JobSearchContext(q: q, direction: direction, resumeID: resumeID)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let error {
                    errorBanner(error)
                }
                searchCard
                directionChips
                content
                footer
            }
            .padding(16)
            .padding(.bottom, 90)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("Job discovery"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await bootstrap() }
        .refreshable { await reload() }
        .onDisappear { searchTask?.cancel() }
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
    }

    // MARK: - 搜索与筛选

    private var searchCard: some View {
        VStack(alignment: .leading, spacing: 9) {
            HStack(spacing: 7) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textLow)
                TextField(L10n("Search jobs/skills/companies"), text: $q)
                    .font(PP.font(13)).foregroundColor(PP.textHi)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .submitLabel(.search)
                    .onSubmit { schedule(immediate: true) }
                    .onChange(of: q) { _ in schedule() }
                if !q.isEmpty {
                    Button { q = ""; schedule(immediate: true) } label: {
                        Image(systemName: "xmark.circle.fill").font(.system(size: 13)).foregroundColor(PP.textLow)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 11).frame(height: 40)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))

            HStack(spacing: 7) {
                Image(systemName: "mappin.and.ellipse")
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textLow)
                TextField(L10n("Location, such as United States / Remote"), text: $location)
                    .font(PP.font(12)).foregroundColor(PP.textHi)
                    .autocorrectionDisabled()
                    .submitLabel(.search)
                    .onSubmit { schedule(immediate: true) }
                    .onChange(of: location) { _ in schedule() }
                if !location.isEmpty {
                    Button { location = ""; schedule(immediate: true) } label: {
                        Image(systemName: "xmark.circle.fill").font(.system(size: 12)).foregroundColor(PP.textLow)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 11).frame(height: 36)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous)))

            HStack(spacing: 7) {
                filterChip(L10n("Remote only"), active: remoteOnly) {
                    remoteOnly.toggle()
                    schedule(immediate: true)
                }
                filterChip(L10n("Have H-1B history"), active: visaHistory) {
                    visaHistory.toggle()
                    schedule(immediate: true)
                }
                Spacer(minLength: 0)
                if !q.isEmpty || !location.isEmpty || remoteOnly || visaHistory || !direction.isEmpty {
                    Button(L10n("Clear")) { clearFilters() }
                        .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                        .buttonStyle(.plain)
                }
            }
        }
        .padding(12)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
    }

    private func filterChip(_ title: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 4) {
                if active { Image(systemName: "checkmark").font(.system(size: 8, weight: .bold)) }
                Text(title).font(PP.font(10, .semibold))
            }
            .foregroundColor(active ? PP.accentText : PP.textMid)
            .padding(.horizontal, 9).padding(.vertical, 5)
            .background((active ? PP.accentSoft : PP.bgCardHi).clipShape(Capsule()))
            .overlay(Capsule().stroke(active ? PP.accent.opacity(0.5) : Color.clear, lineWidth: 1))
        }
        .buttonStyle(.plain)
    }

    private var directionChips: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 7) {
                ForEach(directions, id: \.1) { item in
                    Button {
                        direction = item.1
                        schedule(immediate: true)
                    } label: {
                        Text(item.0)
                            .font(PP.font(11, .semibold))
                            .foregroundColor(direction == item.1 ? PP.accentText : PP.textMid)
                            .padding(.horizontal, 11).padding(.vertical, 6)
                            .background((direction == item.1 ? PP.accentSoft : PP.bgCard).clipShape(Capsule()))
                            .overlay(Capsule().stroke(direction == item.1 ? PP.accent.opacity(0.45) : PP.textLow.opacity(0.12), lineWidth: 1))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    // MARK: - 内容

    @ViewBuilder
    private var content: some View {
        if loading && items.isEmpty {
            loadingCards
        } else if items.isEmpty {
            emptyState
        } else {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("{0} jobs found", total))
                    .font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if !resumeSkills.isEmpty {
                    Text(L10n("Weighted by resume skills"))
                        .font(PP.font(9)).foregroundColor(PP.green)
                }
            }
            if !resumeSkills.isEmpty {
                Text(L10n("Current resume skills read:") + resumeSkills.prefix(6).joined(separator: L10nPunct.list))
                    .font(PP.font(9.5)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            LazyVStack(spacing: 10) {
                ForEach(items) { job in
                    jobCard(job)
                }
            }
            if nextCursor != nil {
                Button {
                    Task { await loadMore() }
                } label: {
                    HStack(spacing: 6) {
                        if loadingMore { ProgressView().tint(PP.accentText) }
                        Text(loadingMore ? L10n("Loading…") : L10n("Load more"))
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    }
                    .frame(maxWidth: .infinity).frame(height: 42)
                    .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                }
                .buttonStyle(.plain)
                .disabled(loadingMore)
            }
        }
    }

    private var loadingCards: some View {
        VStack(spacing: 10) {
            ForEach(0..<3, id: \.self) { _ in
                VStack(alignment: .leading, spacing: 8) {
                    RoundedRectangle(cornerRadius: 5).fill(PP.bgCardHi).frame(height: 16)
                    RoundedRectangle(cornerRadius: 5).fill(PP.bgCardHi).frame(width: 160, height: 11)
                    RoundedRectangle(cornerRadius: 5).fill(PP.bgCardHi).frame(width: 220, height: 11)
                }
                .padding(13)
                .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
            }
        }
    }

    private var emptyState: some View {
        VStack(spacing: 9) {
            Image(systemName: "briefcase")
                .font(.system(size: 28)).foregroundColor(PP.textLow)
            Text(L10n("No matching positions found")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Change the keyword, or clear the location/remote/H-1B filter. The job pool comes from the company's public ATS and will only appear after being crawled."))
                .font(PP.font(10.5)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Button(L10n("Clear filter")) { clearFilters() }
                .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                .buttonStyle(.plain)
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
    }

    private func jobCard(_ job: JobCard) -> some View {
        HStack(alignment: .top, spacing: 8) {
            NavigationLink {
                JobDetailView(jobID: job.id, initial: job, context: context)
            } label: {
                VStack(alignment: .leading, spacing: 6) {
                    Text(job.titleText)
                        .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(job.companyText)
                        .font(PP.font(11.5, .semibold)).foregroundColor(PP.textMid)
                        .lineLimit(1)
                    HStack(spacing: 6) {
                        Text(job.locationText)
                            .font(PP.font(9.5)).foregroundColor(PP.textLow)
                            .lineLimit(1)
                        if job.isRemote {
                            PPBadge(text: "Remote", tint: PP.blue)
                        }
                    }
                    HStack(spacing: 6) {
                        Text(job.postedLine).font(PP.font(9)).foregroundColor(PP.textLow)
                        if let line = job.matchLine {
                            PPBadge(text: line, tint: PP.accentText)
                        }
                    }
                    if let h1b = job.h1bLine {
                        PPBadge(text: h1b, tint: PP.green)
                    }
                    if !job.skillTags.isEmpty {
                        HStack(spacing: 4) {
                            ForEach(job.skillTags.prefix(3), id: \.self) { s in
                                Text(s)
                                    .font(PP.font(9))
                                    .foregroundColor(PP.textMid)
                                    .padding(.horizontal, 6).padding(.vertical, 2)
                                    .background(PP.bgCardHi.clipShape(Capsule()))
                            }
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            Button {
                Task { await toggleSave(job) }
            } label: {
                Image(systemName: job.isSaved ? "bookmark.fill" : "bookmark")
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundColor(job.isSaved ? PP.accentText : PP.textLow)
                    .frame(width: 30, height: 30)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
            }
            .buttonStyle(.plain)
            .disabled(saveBusy.contains(job.id))
            .accessibilityLabel(job.isSaved ? L10n("Job saved") : L10n("Save role"))
        }
        .padding(12)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
        .overlay(
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .stroke(job.isH1BHistory ? PP.green.opacity(0.18) : PP.textLow.opacity(0.08), lineWidth: 1)
        )
    }

    private var footer: some View {
        VStack(alignment: .leading, spacing: 4) {
            if !note.isEmpty {
                Text(note).font(PP.font(9)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(L10n("H-1B discloses historical approval data for USCIS, which does not represent a guarantee of sponsorship, nor does it constitute legal advice."))
                .font(PP.font(9)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.top, 4)
    }

    private func errorBanner(_ message: String) -> some View {
        HStack(alignment: .top, spacing: 6) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 10)).foregroundColor(PP.red).padding(.top, 1)
            Text(message).font(PP.font(10)).foregroundColor(PP.red)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 4)
            Button(L10n("Retry")) { Task { await reload() } }
                .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                .buttonStyle(.plain)
        }
        .padding(.horizontal, 10).padding(.vertical, 8)
        .background(PP.red.opacity(0.09).clipShape(RoundedRectangle(cornerRadius: 9)))
    }

    // MARK: - 加载

    private func bootstrap() async {
        guard !didBootstrap else { return }
        didBootstrap = true
        let env = ProcessInfo.processInfo.environment
        if let v = env["PP_JOBS_Q"] { q = v }
        if let v = env["PP_JOBS_LOCATION"] { location = v }
        if env["PP_JOBS_REMOTE"] == "1" { remoteOnly = true }
        let r: APIResult<V71HomeHistory> = await app.api.request("GET", "/api/resume/history")
        if case .ok(let h) = r {
            let versions = h.versions
            if let master = versions.first(where: { $0.isMaster }) {
                resumeID = master.id
            } else if let current = versions.first(where: { $0.isCurrent }) {
                resumeID = current.id
            } else if let first = versions.first {
                resumeID = first.id
            }
        }
        await reload()
    }

    private func schedule(immediate: Bool = false) {
        searchTask?.cancel()
        searchTask = Task {
            if !immediate {
                try? await Task.sleep(nanoseconds: 350_000_000)
            }
            if Task.isCancelled { return }
            await reload()
        }
    }

    @MainActor
    private func reload() async {
        // 每次筛选变化发一个新请求；只应用最后一次的结果，避免打字时旧响应覆盖新结果。
        requestSeq += 1
        let seq = requestSeq
        loading = true
        error = nil
        nextCursor = nil
        await fetch(cursor: "", append: false, seq: seq)
    }

    @MainActor
    private func loadMore() async {
        guard !loadingMore, let cursor = nextCursor else { return }
        loadingMore = true
        await fetch(cursor: cursor, append: true, seq: requestSeq)
        loadingMore = false
    }

    @MainActor
    private func fetch(cursor: String, append: Bool, seq: Int) async {
        let r = await JobAPI.shared.list(q: q, direction: direction, location: location,
                                         remote: remoteOnly, visa: visaHistory ? "history" : "",
                                         limit: 20, cursor: cursor, resumeID: resumeID)
        guard seq == requestSeq else { return }
        switch r {
        case .ok(let res):
            let list = res.items ?? []
            if append {
                let old = Set(items.map { $0.id })
                items.append(contentsOf: list.filter { !old.contains($0.id) })
            } else {
                items = list
            }
            nextCursor = res.next_cursor
            total = res.total ?? items.count
            resumeSkills = res.resume_skills ?? []
            note = res.note ?? ""
            error = nil
        case .fail(let e):
            error = L10n("Position loading failed: {0}", e.message)
            if !append { items = [] }
        }
        loading = false
    }

    @MainActor
    private func toggleSave(_ job: JobCard) async {
        guard !saveBusy.contains(job.id) else { return }
        saveBusy.insert(job.id)
        defer { saveBusy.remove(job.id) }
        let r = await JobAPI.shared.save(id: job.id, status: "saved")
        switch r {
        case .ok(let s):
            if let i = items.firstIndex(where: { $0.id == job.id }) {
                items[i].saved = s.saved ?? true
                items[i].save_status = s.status ?? "saved"
            }
        case .fail(let e):
            error = L10n("Save failed: {0}", e.message)
        }
    }

    private func clearFilters() {
        q = ""
        location = "United States"
        remoteOnly = false
        visaHistory = false
        direction = ""
        schedule(immediate: true)
    }
}
