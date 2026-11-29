// BragDigestView.swift — r54：Brag 批量整理（digest）主入口。
//
// 一批 brag/随手记（默认 30 条）→ 一次 digest（消耗 1 次 organize 权益）→
// 勾选最多 15 条 → createMergeSession → 进入评审（initialMergeSessionID）。
// 旧 BragOrganizeView 保留为 legacy，不再作主入口。
import SwiftUI

// MARK: - API 模型（按 r54 契约；后端未上线时优雅降级为错误态）

struct BragDigestQuota: Codable {
    var tier: String
    var limit: Int
    var remaining: Int
    var period: String?
}

struct BragDigestOverall: Codable {
    var summary: String
    var themes: [String]?
    var fit_directions: [String]?
    var evidence_ids: [String]?
    var gaps: [String]?
}

struct BragDigestNote: Codable, Identifiable {
    var note_id: String
    var title: String?
    var summary: String?
    var star: [String: String]?
    var metrics: [String]?
    var skills: [String]?
    var fit_directions: [String]?

    var id: String { note_id }
}

struct BragDigest: Codable, Identifiable {
    var id: String
    var seq: Int?
    var status: String?
    var note_count: Int?
    var overall: BragDigestOverall?
    var summary: String?
    var created_at: String?
    var error: String?
    var notes: [BragDigestNote]?
}

struct BragDigestList: Codable {
    var items: [BragDigest]?
    var count: Int?
}

struct BragDigestBox: Codable { var digest: BragDigest? }

/// r63：POST /api/brag/digests/{id}/save-version 的响应（选中的材料 → 方向版本）。
struct BragDigestVersionSaved: Codable {
    var version_id: String
    var chars: Int
    var line_count: Int
}

// MARK: - API

// 后端未上线时 404/网络错误的友好文案（避免把 "404 page not found" 直接抛给用户）。
func bragDigestErrorText(_ e: APIError) -> String {
    if e.code == "NOT_FOUND" || e.message.contains("404") {
        return L10n("Brag digest isn't available yet — please try again later.")
    }
    // r63：save-version / digest 的会员 gate（402 PAYWALL_REQUIRED）——文案不走服务端中文。
    if e.isPaywall {
        return L10n("This is a paid feature. Upgrade to Brag or Standard to continue.")
    }
    if e.isQuota {
        return L10n("No organize credits left this month. Upgrade to organize brag materials.")
    }
    return e.message
}

@MainActor
extension V71API {
    func bragDigestQuota() async -> APIResult<BragDigestQuota> {
        await APIClient.shared.request("GET", "/api/brag/digests/quota")
    }

    func bragDigests(direction: String = "", limit: Int = 5) async -> APIResult<BragDigestList> {
        var path = "/api/brag/digests?limit=\(limit)"
        if !direction.isEmpty, let d = direction.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) {
            path += "&direction=\(d)"
        }
        return await APIClient.shared.request("GET", path)
    }

    func bragDigest(id: String) async -> APIResult<BragDigestBox> {
        await APIClient.shared.request("GET", "/api/brag/digests/detail/\(id)")
    }

    func createBragDigest(direction: String = "", jd: String = "") async -> APIResult<BragDigestBox> {
        var body: [String: Any] = [:]
        if !direction.isEmpty { body["direction"] = direction }
        if !jd.isEmpty { body["jd"] = jd }
        return await APIClient.shared.request("POST", "/api/brag/digests", body: body, timeout: 180)
    }

    /// r63：把选中的 digest 材料确定性聚合后保存成「方向版本」（不调模型、不扣权益）。
    /// 服务端写 resume_history(source='brag_digest', position=direction)，响应含行数/字符数。
    func saveBragDigestVersion(digestID: String, noteIDs: [String],
                               direction: String) async -> APIResult<BragDigestVersionSaved> {
        await APIClient.shared.request("POST", "/api/brag/digests/\(digestID)/save-version",
                                       body: ["note_ids": noteIDs, "direction": direction])
    }
}

// MARK: - 页面

struct BragDigestView: View {
    /// 从工具页/账本进入时可选预置方向。
    var initialDirection: String = ""

    @EnvironmentObject private var app: AppState
    @State private var quota: BragDigestQuota?
    @State private var digests: [BragDigest] = []
    @State private var direction = ""
    @State private var loading = true
    @State private var organizing = false
    @State private var error: String?
    @State private var showUpgrade = false

    private var canOrganize: Bool { (quota?.remaining ?? 0) > 0 }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                quotaCard
                directionCard
                organizeButton
                if loading {
                    HStack(spacing: 8) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Loading digests…")).font(.system(size: 13)).foregroundColor(PP.textMid)
                    }.padding(.vertical, 20)
                } else if let error {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(error).font(.system(size: 12)).foregroundColor(PP.yellow)
                            .fixedSize(horizontal: false, vertical: true)
                        Button(L10n("Retry")) { Task { await load() } }
                            .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    }
                    .padding(12).frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
                } else if digests.isEmpty {
                    emptyCard
                } else {
                    ForEach(digests) { d in
                        NavigationLink {
                            BragDigestDetailView(digestID: d.id, fallback: d)
                                .environmentObject(app)
                        } label: {
                            digestRow(d)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Organize into resume"))
        .navigationBarTitleDisplayMode(.inline)
        .task {
            if direction.isEmpty { direction = initialDirection }
            await load()
        }
        .sheet(isPresented: $showUpgrade) {
            PaywallView(context: PaywallContext(reason: .generic)).environmentObject(app)
        }
        .ppKeyboardDone()
    }

    // MARK: 权益

    private var quotaCard: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(L10n("Organize credits"))
                    .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                Spacer()
                if let q = quota {
                    Text("\(q.remaining)/\(q.limit)")
                        .font(.system(size: 14, weight: .bold))
                        .foregroundColor(q.remaining > 0 ? PP.green : PP.textLow)
                } else {
                    Text("—").font(.system(size: 14)).foregroundColor(PP.textLow)
                }
            }
            Text(L10n("30 notes are organized automatically; each manual organize uses 1 credit."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            if let q = quota, q.remaining <= 0 {
                Button(L10n("Upgrade to organize more")) { showUpgrade = true }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    .accessibilityIdentifier("bragdigest.upgrade")
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: 方向

    private var directionCard: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("Target direction (optional)"))
                .font(.system(size: 12)).foregroundColor(PP.textMid)
            TextField(L10n("e.g. Backend Engineer"), text: $direction)
                .textFieldStyle(.plain)
                .padding(10).background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 8))
                .onSubmit { Task { await load() } }
                .accessibilityIdentifier("bragdigest.direction")
            Text(L10n("Used to order brag materials; we don't recommend directions for you."))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
        }
        .padding(12).frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: 手动整理

    private var organizeButton: some View {
        VStack(spacing: 6) {
            Button {
                Task { await organize() }
            } label: {
                HStack(spacing: 6) {
                    if organizing { ProgressView().tint(PP.onColor) }
                    Text(organizing ? L10n("Organizing…") : L10n("Organize now"))
                        .font(.system(size: 15, weight: .semibold))
                }
                .foregroundColor(PP.onColor)
                .frame(maxWidth: .infinity, minHeight: 48)
                .background((canOrganize ? PP.accent : PP.textLow.opacity(0.35))
                    .clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            .disabled(!canOrganize || organizing)
            .accessibilityIdentifier("bragdigest.organize")
            if !canOrganize {
                Text(L10n("No organize credits left this month. Upgrade to organize brag materials."))
                    .font(.system(size: 11)).foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var emptyCard: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("No digests yet")).font(.system(size: 15, weight: .semibold)).foregroundColor(PP.textHi)
            Text(L10n("Write a few brag entries first; 30 notes are organized automatically. You can also organize now with 1 credit."))
                .font(.system(size: 12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(12).frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
        .accessibilityIdentifier("bragdigest.empty")
    }

    private func digestRow(_ d: BragDigest) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("#\(d.seq ?? 0)").font(.system(size: 12, weight: .bold)).foregroundColor(PP.accentText)
                Text(String((d.created_at ?? "").prefix(10)))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
                if let n = d.note_count {
                    Text(L10n("{0} notes", n)).font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                Spacer()
                Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
            }
            Text(d.overall?.summary ?? d.summary ?? "")
                .font(.system(size: 12)).foregroundColor(PP.textHi)
                .lineLimit(3).fixedSize(horizontal: false, vertical: true)
            let themes = d.overall?.themes ?? []
            if !themes.isEmpty {
                Text(themes.prefix(4).joined(separator: " · "))
                    .font(.system(size: 10)).foregroundColor(PP.accentText).lineLimit(2)
            }
            let dirs = d.overall?.fit_directions ?? []
            if !dirs.isEmpty {
                Text(L10n("Fits: {0}", dirs.prefix(3).joined(separator: ", ")))
                    .font(.system(size: 10)).foregroundColor(PP.textMid).lineLimit(1)
            }
        }
        .padding(12).frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
        .accessibilityIdentifier("bragdigest.row.\(d.id)")
    }

    // MARK: 数据

    private func load() async {
        loading = true; error = nil
        defer { loading = false }
        if case .ok(let q) = await V71API.shared.bragDigestQuota() { quota = q }
        switch await V71API.shared.bragDigests(direction: direction.trimmingCharacters(in: .whitespacesAndNewlines)) {
        case .ok(let box):
            digests = box.items ?? []
        case .fail(let e):
            error = bragDigestErrorText(e)
        }
    }

    private func organize() async {
        guard canOrganize else { showUpgrade = true; return }
        organizing = true; error = nil
        defer { organizing = false }
        switch await V71API.shared.createBragDigest(direction: direction.trimmingCharacters(in: .whitespacesAndNewlines)) {
        case .ok:
            await load()
        case .fail(let e):
            error = bragDigestErrorText(e)
        }
    }
}

// MARK: - 详情

struct BragDigestDetailView: View {
    let digestID: String
    var fallback: BragDigest?

    @EnvironmentObject private var app: AppState
    @State private var digest: BragDigest?
    @State private var selected: Set<String> = []
    @State private var loading = true
    @State private var merging = false
    @State private var error: String?
    @State private var mergeSessionID: String?
    // r63：保存成方向版本（确定性聚合，不扣权益）——方向可改，默认取 digest 的适配方向。
    @State private var direction = ""
    @State private var savingVersion = false
    @State private var saveVersionNote: String?
    // r63：402 PAYWALL_REQUIRED（free / 降级）→ 展示升级页。
    @State private var showUpgrade = false

    private let maxSelect = 15

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if loading {
                    ProgressView().tint(PP.accentText).frame(maxWidth: .infinity).padding(.vertical, 24)
                } else if let d = digest {
                    header(d)
                    ForEach(d.notes ?? []) { n in
                        noteCard(n)
                    }
                } else if let error {
                    Text(error).font(.system(size: 12)).foregroundColor(PP.yellow)
                }
                if let error, digest != nil {
                    Text(error).font(.system(size: 12)).foregroundColor(PP.yellow)
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Digest #{0}", digest?.seq ?? 0))
        .navigationBarTitleDisplayMode(.inline)
        .safeAreaInset(edge: .bottom) {
            mergeBar
        }
        .task { await load() }
        .sheet(isPresented: $showUpgrade) {
            PaywallView(context: PaywallContext(reason: .generic)).environmentObject(app)
        }
        .navigationDestination(isPresented: Binding(
            get: { mergeSessionID != nil },
            set: { if !$0 { mergeSessionID = nil } }
        )) {
            if let sid = mergeSessionID {
                ReviewFlowV71View(initialMergeSessionID: sid)
            }
        }
    }

    private func header(_ d: BragDigest) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(d.overall?.summary ?? d.summary ?? "")
                .font(.system(size: 13)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            let themes = d.overall?.themes ?? []
            if !themes.isEmpty {
                Text(themes.joined(separator: " · ")).font(.system(size: 11)).foregroundColor(PP.accentText)
            }
            let dirs = d.overall?.fit_directions ?? []
            if !dirs.isEmpty {
                Text(L10n("Fits: {0}", dirs.joined(separator: ", ")))
                    .font(.system(size: 11)).foregroundColor(PP.textMid)
            }
            Text(L10n("Select up to 15 notes to merge into a review."))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
        }
        .padding(12).frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    private func noteCard(_ n: BragDigestNote) -> some View {
        let isOn = selected.contains(n.note_id)
        return Button {
            if isOn { selected.remove(n.note_id) }
            else if selected.count < maxSelect { selected.insert(n.note_id) }
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: isOn ? "checkmark.square.fill" : "square")
                    .font(.system(size: 16))
                    .foregroundColor(isOn ? PP.accent : PP.textLow)
                VStack(alignment: .leading, spacing: 4) {
                    Text(n.title ?? L10n("Brag note"))
                        .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                    if let s = n.summary, !s.isEmpty {
                        Text(s).font(.system(size: 12)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let star = n.star, !star.isEmpty {
                        Text(star.sorted { $0.key < $1.key }.map { "\($0.key): \($0.value)" }.joined(separator: " · "))
                            .font(.system(size: 10)).foregroundColor(PP.textLow).lineLimit(2)
                    }
                    let metrics = n.metrics ?? []
                    if !metrics.isEmpty {
                        Text(metrics.joined(separator: " · ")).font(.system(size: 10)).foregroundColor(PP.green).lineLimit(1)
                    }
                    let skills = n.skills ?? []
                    if !skills.isEmpty {
                        Text(skills.joined(separator: " · ")).font(.system(size: 10)).foregroundColor(PP.accentText).lineLimit(1)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(11).frame(maxWidth: .infinity, alignment: .leading)
            .background((isOn ? PP.accentSoft : PP.bgCard).clipShape(RoundedRectangle(cornerRadius: 11)))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("bragdigest.note.\(n.note_id)")
    }

    private var mergeBar: some View {
        VStack(spacing: 6) {
            Text(L10n("Selected {0}/15", selected.count))
                .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textMid)
            // r63：方向版本——选中的材料确定性聚合后写 resume_history，评审输入页可导入 context。
            HStack(spacing: 8) {
                TextField(L10n("Direction (e.g. Backend Engineer)"), text: $direction)
                    .textFieldStyle(.plain)
                    .font(.system(size: 12))
                    .padding(.horizontal, 10).frame(height: 34)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                    .autocorrectionDisabled()
                    .accessibilityIdentifier("bragdigest.direction")
                Button {
                    Task { await saveVersion() }
                } label: {
                    HStack(spacing: 4) {
                        if savingVersion { ProgressView().tint(PP.accentText) }
                        Text(savingVersion ? L10n("Saving…") : L10n("Save as direction version"))
                            .font(.system(size: 12, weight: .semibold))
                    }
                    .foregroundColor(PP.accentText)
                    .padding(.horizontal, 10).frame(minHeight: 34)
                    .background(PP.accent.opacity(selected.isEmpty ? 0.06 : 0.12).clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                .buttonStyle(.plain)
                .disabled(selected.isEmpty || savingVersion)
                .accessibilityIdentifier("bragdigest.saveversion")
            }
            if let note = saveVersionNote {
                Text(note).font(.system(size: 11)).foregroundColor(PP.green)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("bragdigest.savedversion")
            }
            Button {
                Task { await merge() }
            } label: {
                HStack(spacing: 6) {
                    if merging { ProgressView().tint(PP.onColor) }
                    Text(merging ? L10n("Merging…") : L10n("Merge selected into review"))
                        .font(.system(size: 15, weight: .semibold))
                }
                .foregroundColor(PP.onColor)
                .frame(maxWidth: .infinity, minHeight: 46)
                .background((selected.isEmpty ? PP.textLow.opacity(0.35) : PP.accent)
                    .clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            .disabled(selected.isEmpty || merging)
            .accessibilityIdentifier("bragdigest.merge")
        }
        .padding(.horizontal, 16).padding(.top, 8).padding(.bottom, 10)
        .background(PP.bg)
    }

    private func load() async {
        loading = true
        defer { loading = false }
        switch await V71API.shared.bragDigest(id: digestID) {
        case .ok(let box):
            digest = box.digest ?? fallback
            if direction.isEmpty {
                // 默认方向：digest 适配方向 → 首条材料的适配方向（都为空则留空由用户填）。
                direction = digest?.overall?.fit_directions?.first
                    ?? digest?.notes?.first?.fit_directions?.first ?? ""
            }
        case .fail(let e):
            digest = fallback
            error = bragDigestErrorText(e)
        }
    }

    /// r63：保存选中材料为方向版本（服务端确定性聚合；成功后提示行数/字符数）。
    private func saveVersion() async {
        savingVersion = true; error = nil; saveVersionNote = nil
        defer { savingVersion = false }
        let dir = direction.trimmingCharacters(in: .whitespacesAndNewlines)
        switch await V71API.shared.saveBragDigestVersion(digestID: digestID,
                                                         noteIDs: Array(selected), direction: dir) {
        case .ok(let saved):
            saveVersionNote = L10n("Saved as direction version · {0} lines · {1} characters",
                                   saved.line_count, saved.chars)
        case .fail(let e):
            error = bragDigestErrorText(e)
            if e.isPaywall { showUpgrade = true }
        }
    }

    private func merge() async {
        merging = true; error = nil
        defer { merging = false }
        switch await V71API.shared.createMergeSession(captureIDs: Array(selected)) {
        case .ok(let box):
            if let sid = box.merge_session?.id {
                mergeSessionID = sid
            } else {
                error = L10n("The merge session couldn't be created. Please try again.")
            }
        case .fail(let e):
            error = bragDigestErrorText(e)
        }
    }
}
