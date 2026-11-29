// JobDetailView.swift — 岗位详情（r21）。
//
// 展示：公司/岗位/地点/JD 原文 + 匹配理由 + H-1B 公开历史徽章与免责声明；
// 动作：去官网投递（openURL，不代理申请）、保存、用当前简历快速对齐 JD（主评审链路 kind=align）。
// 数据：GET /api/jobs/{id}；保存：POST /api/jobs/{id}/save。
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

private enum ResumeMode: String, CaseIterable, Identifiable {
    case quick, full
    var id: String { rawValue }
    var title: String {
        switch self {
        case .quick: return L10n("Quick align (generate variant)")
        case .full: return L10n("Full review master resume")
        }
    }
}

private struct JobResumeMatch {
    let position: String
    let hasVariant: Bool
    let variantID: String?
}

struct JobDetailView: View {
    let jobID: String
    let initial: JobCard?
    let context: JobSearchContext

    @EnvironmentObject var app: AppState
    @Environment(\.openURL) private var openURL

    @State private var detail: JobDetail?
    @State private var loading = false
    @State private var error: String?
    @State private var saving = false
    @State private var showFullJD = false
    // r22：岗位 → 已有深度评审简历 / 无匹配 → 圆桌评审钩子
    @State private var resumeMatch: JobResumeMatch?
    @State private var matchChecked = false
    @State private var reviewedResumeText = ""
    // r76：简历选择 + 投递门控 + 变体确认
    @State private var selectedResume: V71HistoryVersion?
    @State private var resumeVersions: [V71HistoryVersion] = []
    @State private var loadingResumes = false
    @State private var resumeMode: ResumeMode = .quick
    @State private var showVariantConfirm = false
    @State private var applyError: String?
    // r118：快速对齐（kind=align）走主评审链路 + 全屏进度覆盖层，结果落在主流程「确认修改」页。
    @State private var alignStarting = false
    @State private var alignOverlayVisible = false
    @State private var alignComplete = false
    @State private var alignStartedAt = Date()
    @State private var alignDoneReviewID: String?
    @State private var alignConfirmReviewID: String?
    @State private var alignTask: Task<Void, Never>?

    init(jobID: String, initial: JobCard? = nil, context: JobSearchContext = JobSearchContext()) {
        self.jobID = jobID
        self.initial = initial
        self.context = context
    }

    private var current: JobDetail? { detail }
    private var titleText: String { detail?.titleText ?? initial?.titleText ?? L10n("Roles") }
    private var companyText: String { detail?.companyText ?? initial?.companyText ?? L10n("The company is not marked") }
    private var locationText: String { detail?.locationText ?? initial?.locationText ?? L10n("Location not marked") }
    private var isRemote: Bool { detail?.isRemote ?? initial?.isRemote ?? false }
    private var postedLine: String { detail?.postedLine ?? initial?.postedLine ?? L10n("Release time unknown") }
    private var applyURL: String { (detail?.url ?? initial?.url ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    private var isSaved: Bool { detail?.isSaved ?? initial?.isSaved ?? false }
    private var savedText: String { detail?.savedStatusText ?? initial?.savedStatusText ?? L10n("Save role") }
    private var h1bLine: String? { detail?.h1bLine ?? initial?.h1bLine }
    private var jdText: String { current?.jdText ?? "" }
    private var keywords: [String] { current?.keywords ?? initial?.match_tags ?? [] }
    private var matchReason: String { current?.match_reason ?? "" }
    private var matchScore: Int { current?.match_score ?? initial?.match_score ?? 0 }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let error {
                    errorBanner(error)
                }
                headerCard
                resumePanel
                if matchChecked {
                    resumeMatchCard
                }
                if loading && detail == nil {
                    HStack(spacing: 8) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Reading job details...")).font(PP.font(11)).foregroundColor(PP.textMid)
                    }
                    .padding(12).frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
                }
                if loading || detail != nil {
                    matchCard
                    // 主 CTA 靠前：用户打开详情第一屏就能「去官网投递 / 保存 / 生成变体」。
                    actionCard
                    jdCard
                    visaCard
                }
                footer
            }
            .padding(16)
            .padding(.bottom, 90)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Job details"))
        .navigationBarTitleDisplayMode(.inline)
        .alert(L10n("This resume is not aligned to this JD"), isPresented: $showVariantConfirm) {
            Button(L10n("Generate aligned variant")) {
                startQuickAlign()
            }
            Button(L10n("Apply anyway")) { openApplyURL() }
            Button(L10n("Cancel"), role: .cancel) {}
        } message: {
            Text(L10n("ATS keyword matching may be lower. Generate a quick-aligned variant first (about 2 minutes)."))
        }
        // r118：全屏进度覆盖层（盖住整屏、拦截背后点击）；关闭后再 push 主流程确认页，
        // 避免「覆盖层关闭中又 push」的转场冲突。
        .fullScreenCover(isPresented: $alignOverlayVisible, onDismiss: {
            alignStarting = false
            if let rid = alignDoneReviewID {
                alignDoneReviewID = nil
                alignConfirmReviewID = rid
            }
        }) {
            AlignProgressOverlay(startedAt: alignStartedAt, isComplete: alignComplete)
        }
        .navigationDestination(item: $alignConfirmReviewID) { rid in
            ReviewFlowV71View(initialReviewID: rid, landOnConfirm: true)
        }
        .task {
            await load()
            await loadResumes()
            if ProcessInfo.processInfo.environment["PP_QA_JOBS_RESUME_TAB"] == "full" {
                resumeMode = .full
            }
            if ProcessInfo.processInfo.environment["PP_QA_JOBS_APPLY_CONFIRM"] == "1" {
                showVariantConfirm = true
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
    }

    // MARK: - 头部

    private var headerCard: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                Text(companyText)
                    .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                    .lineLimit(1)
                if isRemote { PPBadge(text: "Remote", tint: PP.blue) }
                if let h1bLine { PPBadge(text: h1bLine, tint: PP.green) }
                Spacer(minLength: 0)
            }
            Text(titleText)
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 6) {
                Image(systemName: "mappin.and.ellipse").font(.system(size: 10)).foregroundColor(PP.textLow)
                Text(locationText).font(PP.font(10.5)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Text(postedLine).font(PP.font(9.5)).foregroundColor(PP.textLow)
                if let src = detail?.source ?? initial?.source, !src.isEmpty {
                    Text("·").font(PP.font(9)).foregroundColor(PP.textLow)
                    Text(src == "greenhouse" ? "Greenhouse" : src == "lever" ? "Lever" : src)
                        .font(PP.font(9)).foregroundColor(PP.textLow)
                }
                Spacer(minLength: 0)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            LinearGradient(colors: [PP.bgCardHi, PP.bgCard], startPoint: .topLeading, endPoint: .bottomTrailing)
                .clipShape(RoundedRectangle(cornerRadius: 17, style: .continuous))
        )
        .overlay(RoundedRectangle(cornerRadius: 17, style: .continuous).stroke(PP.accent.opacity(0.22), lineWidth: 1))
    }

    // MARK: - r76 简历选择 / 投递门控

    private var resumePanel: some View {
        VStack(alignment: .leading, spacing: 9) {
            HStack(spacing: 8) {
                Image(systemName: selectedResume == nil ? "doc.badge.plus" : "doc.text.fill")
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundColor(selectedResume == nil ? PP.accentText : PP.green)
                VStack(alignment: .leading, spacing: 2) {
                    Text(selectedResume == nil ? L10n("Choose a resume") :
                         L10n("Resume · {0}", selectedResume?.position?.isEmpty == false
                              ? (selectedResume?.position ?? "") : (selectedResume?.sourceLabel ?? L10n("Selected"))))
                        .font(PP.font(12, .semibold)).foregroundColor(PP.textHi).lineLimit(1)
                    Text(selectedResume?.shortLabel ?? L10n("Required before applying."))
                        .font(PP.font(9)).foregroundColor(PP.textLow).lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            HStack(spacing: 6) {
                ForEach(ResumeMode.allCases) { mode in
                    Button {
                        withAnimation(.easeInOut(duration: 0.18)) { resumeMode = mode }
                    } label: {
                        Text(mode.title)
                            .font(PP.font(10.5, .semibold))
                            .foregroundColor(resumeMode == mode ? PP.onColor : PP.textMid)
                            .lineLimit(1).minimumScaleFactor(0.75)
                            .frame(maxWidth: .infinity, minHeight: 34)
                            .background((resumeMode == mode ? PP.accent : PP.bgCardHi)
                                .clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("job.resumeTab.\(mode.rawValue)")
                }
            }
            if resumeMode == .quick {
                quickResumeInline
            } else {
                fullReviewInline
            }
        }
        .padding(11)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).strokeBorder(PP.hairline, lineWidth: 1))
    }

    private var quickResumeInline: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                Text(L10n("JD ready · {0}", titleText))
                    .font(PP.font(9.5)).foregroundColor(PP.textLow).lineLimit(1)
                Spacer(minLength: 0)
                if loadingResumes { ProgressView().controlSize(.mini) }
            }
            if resumeVersions.isEmpty {
                Text(L10n("No resume versions yet. Use the full-review tab first."))
                    .font(PP.font(10)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                VStack(spacing: 4) {
                    ForEach(resumeVersions.prefix(4)) { v in
                        Button {
                            selectedResume = v
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: selectedResume?.id == v.id ? "checkmark.circle.fill" : "circle")
                                    .font(.system(size: 13)).foregroundColor(selectedResume?.id == v.id ? PP.green : PP.textLow)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(v.position?.isEmpty == false ? (v.position ?? "") : L10n("Resume version"))
                                        .font(PP.font(11, .semibold)).foregroundColor(PP.textHi).lineLimit(1)
                                    Text(v.shortLabel).font(PP.font(8.5)).foregroundColor(PP.textLow).lineLimit(1)
                                }
                                Spacer(minLength: 0)
                            }
                            .padding(.horizontal, 7).frame(minHeight: 32)
                            .background((selectedResume?.id == v.id ? PP.accentSoft : PP.bgCardHi)
                                .clipShape(RoundedRectangle(cornerRadius: 8)))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("job.resumeChoice.\(v.id)")
                    }
                }
            }
            // r118：旧「生成对齐变体」入口也改走主评审链路（kind=align）。
            Button {
                startQuickAlign()
            } label: {
                HStack(spacing: 5) {
                    if alignStarting { ProgressView().controlSize(.mini) }
                    Image(systemName: "wand.and.stars")
                    Text(L10n("Generate aligned variant"))
                }
                .font(PP.font(11, .semibold)).foregroundColor(PP.onColor)
                .frame(maxWidth: .infinity, minHeight: 38)
                .background((selectedResume == nil || alignStarting ? PP.bgCardHi : PP.accent)
                    .clipShape(RoundedRectangle(cornerRadius: 10)))
            }
            .buttonStyle(.plain)
            .disabled(selectedResume == nil || alignStarting)
            .accessibilityIdentifier("job.generateAligned")
            if let applyError {
                Text(applyError).font(PP.font(9.5)).foregroundColor(PP.red)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var fullReviewInline: some View {
        VStack(alignment: .leading, spacing: 7) {
            Text(L10n("Run the five-seat review for this job first. The direction and JD are prefilled; after confirmation this page can generate the aligned variant."))
                .font(PP.font(10)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            NavigationLink {
                ReviewFlowV71View(prefillTargetRole: titleText, prefillJD: jdText,
                                  prefillCompany: companyText, prefillResumeText: reviewedResumeText)
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "person.3.fill")
                    Text(L10n("Go to review (job/direction prefilled)"))
                }
                .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                .frame(maxWidth: .infinity, minHeight: 38)
                .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("job.reviewInline")
        }
    }

    private func loadResumes() async {
        if ProcessInfo.processInfo.environment["PP_QA_JOBS_DETAIL_QA"] == "1" {
            resumeVersions = JobDetailQA.resumeVersions()
            if ProcessInfo.processInfo.environment["PP_QA_JOBS_NO_RESUME"] == "1" {
                selectedResume = nil
            } else {
                selectedResume = resumeVersions.first
            }
            return
        }
        loadingResumes = true
        if case .ok(let box) = await V71API.shared.history() {
            resumeVersions = (box.versions ?? []).filter { $0.source != "variant" }
        }
        loadingResumes = false
        guard selectedResume == nil else { return }
        if !context.resumeID.isEmpty, let match = resumeVersions.first(where: { $0.id == context.resumeID }) {
            selectedResume = match
            return
        }
        if !context.direction.isEmpty,
           case .ok(let info) = await JobAPI.shared.directionInfo(context.direction) {
            let masterID = info.masterID
            if !masterID.isEmpty, let match = resumeVersions.first(where: { $0.id == masterID }) {
                selectedResume = match
                return
            }
        }
        selectedResume = resumeVersions.first(where: { $0.is_master == true })
            ?? resumeVersions.first(where: { $0.source == "review_rewrite" })
            ?? resumeVersions.first
    }

    private func beginApply() {
        guard selectedResume != nil else {
            applyError = L10n("Please choose a resume first")
            resumeMode = .quick
            return
        }
        if resumeMatch?.hasVariant == true {
            openApplyURL()
        } else {
            showVariantConfirm = true
        }
    }

    private func openApplyURL() {
        guard let u = URL(string: applyURL) else { return }
        openURL(u)
    }

    // MARK: - r118 快速对齐（kind=align，复用主评审链路）

    /// 目标岗位/方向：优先岗位标题（= 服务端 target_role），缺省用列表方向兜底。
    private var alignTargetRole: String {
        let title = (detail?.title ?? initial?.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !title.isEmpty { return title }
        return context.direction.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var alignCompanyName: String {
        (detail?.company ?? initial?.company ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var alignJDText: String {
        jdText.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var alignResumeText: String {
        (selectedResume?.full_text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// 行内门禁：JD / 目标岗位缺失（或选中简历正文不足 50 字）时按钮禁用并说明原因。
    private var quickAlignHint: String? {
        if alignTargetRole.isEmpty {
            return L10n("This role has no target position or direction — quick align needs one.")
        }
        if alignJDText.isEmpty {
            return L10n("This role has no JD text — quick align needs the JD.")
        }
        if selectedResume != nil, alignResumeText.count < 50 {
            return L10n("This resume has less than 50 characters — pick another resume.")
        }
        return nil
    }

    /// 入口：snapshot → POST /api/resume/reviews（kind=align）→ 轮询 review → 主流程确认页。
    /// 相似简历（200 requires_confirmation）用同一个 idempotency key 自动重发，只扣一次对齐权益。
    private func startQuickAlign() {
        guard !alignStarting else { return }
        guard selectedResume != nil else {
            applyError = L10n("Please choose a resume first")
            resumeMode = .quick
            return
        }
        guard quickAlignHint == nil else {
            applyError = quickAlignHint
            return
        }
        applyError = nil
        alignComplete = false
        alignStartedAt = Date()
        alignStarting = true
        alignOverlayVisible = true
        let resumeText = alignResumeText
        let role = alignTargetRole
        let company = alignCompanyName
        let jd = alignJDText
        alignTask?.cancel()
        alignTask = Task { @MainActor in
            await runQuickAlign(resumeText: resumeText, role: role, company: company, jd: jd)
        }
    }

    @MainActor
    private func runQuickAlign(resumeText: String, role: String, company: String, jd: String) async {
        let language = alignLanguage(resumeText)
        // 1) 简历快照：与主流程同一条创建路径（POST /api/resume/snapshots，不调模型、不扣权益）。
        let snapshotResult = await V71API.shared.createSnapshot(text: resumeText)
        guard case .ok(let snapshotBox) = snapshotResult, !snapshotBox.snapshot_id.isEmpty else {
            if case .fail(let e) = snapshotResult {
                await endQuickAlign(withError: e.message)
            } else {
                await endQuickAlign(withError: L10n("The server didn't return a resume snapshot. Please retry — no credit was used."))
            }
            return
        }
        // 2) 起评审：kind=align（服务端扣「对齐」权益，失败对称退款）。
        let key = UUID().uuidString
        var created = await createAlignReview(snapshotID: snapshotBox.snapshot_id, role: role, company: company,
                                              jd: jd, language: language, idempotencyKey: key,
                                              confirmSimilar: false)
        if case .ok(let start) = created, start.requires_confirmation == true {
            created = await createAlignReview(snapshotID: snapshotBox.snapshot_id, role: role, company: company,
                                              jd: jd, language: language, idempotencyKey: key,
                                              confirmSimilar: true)
        }
        guard case .ok(let start) = created, let reviewID = start.review_id, !reviewID.isEmpty else {
            if case .fail(let e) = created {
                await endQuickAlign(withError: e.message)
            } else {
                await endQuickAlign(withError: L10n("The server didn't return a review id. Please retry — no credit was used."))
            }
            return
        }
        // 3) 轮询：与主流程同一个 GET /api/resume/reviews/{id}（5s 一次，30 分钟上限）。
        let deadline = Date().addingTimeInterval(30 * 60)
        var pollFailStreak = 0
        while !Task.isCancelled {
            try? await Task.sleep(nanoseconds: 5_000_000_000)
            if Task.isCancelled { return }
            if Date() >= deadline {
                await endQuickAlign(withError: L10n("The review didn't finish within 30 minutes. Your credit is refunded automatically — retry or come back later."))
                return
            }
            let result = await V71API.shared.review(id: reviewID)
            switch result {
            case .ok(let review):
                pollFailStreak = 0
                if review.status == "done" {
                    await finishQuickAlign(reviewID: reviewID)
                    return
                }
                if review.status == "failed" {
                    let message = (review.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    await endQuickAlign(withError: message.isEmpty ? L10n("The review failed — retry for free") : message)
                    return
                }
            case .fail:
                pollFailStreak += 1
                if pollFailStreak >= 3 {
                    await endQuickAlign(withError: L10n("Couldn't get the align progress. The review keeps running in the background — check recent reviews later."))
                    return
                }
            }
        }
    }

    @MainActor
    private func createAlignReview(snapshotID: String, role: String, company: String, jd: String,
                                   language: String, idempotencyKey: String,
                                   confirmSimilar: Bool) async -> APIResult<V71ReviewStart> {
        await V71API.shared.createReview(snapshotID: snapshotID, targetRole: role, company: company,
                                         jd: jd, candidateContext: "", reportLanguage: language,
                                         resumeLanguage: language, confirmSimilar: confirmSimilar,
                                         idempotencyKey: idempotencyKey, kind: "align")
    }

    /// 结果就绪：至少展示 1.5s（避免秒回闪一下）→ 进度收口到 100% → 关闭覆盖层（onDismiss 再 push 确认页）。
    @MainActor
    private func finishQuickAlign(reviewID: String) async {
        let elapsed = Date().timeIntervalSince(alignStartedAt)
        if elapsed < 1.5 {
            try? await Task.sleep(nanoseconds: UInt64((1.5 - elapsed) * 1_000_000_000))
        }
        guard !Task.isCancelled else { return }
        alignDoneReviewID = reviewID
        withAnimation(.easeOut(duration: 0.35)) { alignComplete = true }
        try? await Task.sleep(nanoseconds: 700_000_000)
        alignOverlayVisible = false
    }

    /// 失败：收起覆盖层，回到岗位详情用现有行内错误提示（不新增错误面板）。
    @MainActor
    private func endQuickAlign(withError message: String) async {
        alignComplete = false
        alignDoneReviewID = nil
        alignStarting = false
        applyError = message
        // 覆盖层可能刚开始呈现：停一拍再收起，避免「呈现中又请求关闭」。
        try? await Task.sleep(nanoseconds: 250_000_000)
        alignOverlayVisible = false
    }

    /// 与主流程同口径：正文 CJK 占比 ≥30% → 中文，否则英文（服务端按同一门槛校验）。
    private func alignLanguage(_ text: String) -> String {
        let scalars = text.unicodeScalars
        guard !scalars.isEmpty else { return "en" }
        let cjk = scalars.filter { (0x4E00...0x9FFF).contains($0.value) || (0x3400...0x4DBF).contains($0.value) }.count
        return Double(cjk) / Double(scalars.count) >= 0.30 ? "zh" : "en"
    }

    // MARK: - 匹配理由

    @ViewBuilder
    private var matchCard: some View {
        if !keywords.isEmpty || !matchReason.isEmpty {
            VStack(alignment: .leading, spacing: 7) {
                HStack {
                    Text(L10n("Why match")).font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    if matchScore > 0 {
                        Text(L10n("Match score {0}", matchScore)).font(PP.font(9, .semibold)).foregroundColor(PP.accentText)
                    }
                }
                if !keywords.isEmpty {
                    HStack(spacing: 5) {
                        ForEach(keywords.prefix(6), id: \.self) { k in
                            Text(k)
                                .font(PP.font(9, .semibold)).foregroundColor(PP.accentText)
                                .padding(.horizontal, 7).padding(.vertical, 3)
                                .background(PP.accentSoft.clipShape(Capsule()))
                        }
                    }
                }
                if !matchReason.isEmpty {
                    Text(matchReason)
                        .font(PP.font(10)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Text(L10n("Matching is based on keywords (title/skills/JD/your resume skills) and does not represent the probability of hiring."))
                    .font(PP.font(8.5)).foregroundColor(PP.textLow)
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
        }
    }

    // MARK: - JD

    private var jdCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Job description")).font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if !jdText.isEmpty {
                    Button(showFullJD ? L10n("Close") : L10n("Show full text")) { showFullJD.toggle() }
                        .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                        .buttonStyle(.plain)
                }
            }
            if jdText.isEmpty {
                Text(loading ? L10n("Loading…") : L10n("The company does not provide JD text to display; please go to the official website to view the full position."))
                    .font(PP.font(10)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Text(jdText)
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                    .lineSpacing(2)
                    .lineLimit(showFullJD ? nil : 12)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                if !showFullJD && jdText.count > 420 {
                    Text(L10n("Collapsed — tap “Show full text” for the complete JD."))
                        .font(PP.font(9)).foregroundColor(PP.textLow)
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
    }

    // MARK: - H-1B

    private var visaCard: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Image(systemName: current?.isH1BHistory == true ? "checkmark.seal.fill" : "questionmark.circle")
                    .font(.system(size: 12))
                    .foregroundColor(current?.isH1BHistory == true ? PP.green : PP.textLow)
                Text(L10n("H-1B Public History")).font(PP.font(11, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if let line = h1bLine {
                    Text(line).font(PP.font(9, .semibold)).foregroundColor(PP.green)
                }
            }
            Text(current?.h1b_note ?? L10n("No public H-1B approval record was found; it does not mean that it is not a sponsor."))
                .font(PP.font(9.5)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Text(L10n("Data source: USCIS H-1B Employer Data Hub (public historical data). It only displays the historical approval numbers and does not determine whether to sponsor in the future, nor does it constitute legal advice."))
                .font(PP.font(8.5)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous)
            .stroke((current?.isH1BHistory == true ? PP.green : PP.textLow).opacity(0.14), lineWidth: 1))
    }

    // MARK: - 动作

    private var actionCard: some View {
        VStack(alignment: .leading, spacing: 9) {
            Button {
                beginApply()
            } label: {
                PPPrimaryButton(title: L10n("Go to the official website for application"), height: 46)
            }
            .buttonStyle(.plain)
            .disabled(applyURL.isEmpty || selectedResume == nil)
            .opacity(applyURL.isEmpty || selectedResume == nil ? 0.45 : 1)
            .accessibilityIdentifier("job.apply")
            if selectedResume == nil {
                Text(L10n("Please choose a resume first"))
                    .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                    .accessibilityIdentifier("job.apply.needResume")
            }
            // r118：入口保留，但改走主评审链路（kind=align），不再调变体接口生成变体简历。
            Button {
                startQuickAlign()
            } label: {
                HStack(spacing: 5) {
                    if alignStarting { ProgressView().controlSize(.mini) }
                    Image(systemName: "wand.and.stars")
                    Text(L10n("Variant resume (quick align to JD)"))
                }
                .font(PP.font(11, .semibold))
                .foregroundColor(PP.accentText)
                .frame(maxWidth: .infinity).frame(height: 38)
                .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
            }
            .buttonStyle(.plain)
            .disabled(alignStarting || selectedResume == nil || quickAlignHint != nil)
            .accessibilityIdentifier("job.generateAligned")
            if !loading, let hint = quickAlignHint {
                Text(hint)
                    .font(PP.font(10)).foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("job.quickAlign.gate")
            }
            if let applyError {
                Text(applyError).font(PP.font(10)).foregroundColor(PP.red)
            }

            HStack(spacing: 9) {
                Button {
                    Task { await save() }
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: isSaved ? "bookmark.fill" : "bookmark")
                        Text(isSaved ? savedText : (saving ? L10n("Saving…") : L10n("Save role")))
                    }
                    .font(PP.font(11, .semibold))
                    .foregroundColor(isSaved ? PP.accentText : PP.textHi)
                    .frame(maxWidth: .infinity).frame(height: 38)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                }
                .buttonStyle(.plain)
                .disabled(saving)

                // r118：旧变体入口已下线——已有变体时直接一键投递；没有匹配评审时引导去主评审。
                if resumeMatch?.hasVariant == true, resumeMatch?.variantID?.isEmpty == false {
                    Button {
                        beginApply()
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "paperplane.fill")
                            Text(L10n("Apply on the company site in one tap"))
                        }
                        .font(PP.font(11, .semibold)).foregroundColor(PP.onColor)
                        .frame(maxWidth: .infinity).frame(height: 38)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                    }
                    .buttonStyle(.plain)
                    .disabled(applyURL.isEmpty)
                }
                if resumeMatch == nil {
                    NavigationLink {
                        ReviewFlowV71View(prefillTargetRole: titleText, prefillJD: jdText,
                                           prefillCompany: companyText, prefillResumeText: reviewedResumeText)
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "person.3.fill")
                            Text(matchChecked ? L10n("First do the five-seat review for this position") : L10n("Five reviewers for this position"))
                        }
                        .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                        .frame(maxWidth: .infinity).frame(height: 38)
                        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                    }
                    .buttonStyle(.plain)
                }
            }

            if !applyURL.isEmpty {
                Text(L10n("Applications happen on the company's website. NoteToOffer doesn't apply for you or scrape LinkedIn/Indeed."))
                    .font(PP.font(9)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Text(L10n("This position lacks a public application link and the submission button has been hidden."))
                    .font(PP.font(9)).foregroundColor(PP.yellow)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
    }

    private var resumeMatchCard: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let m = resumeMatch {
                HStack(spacing: 6) {
                    Image(systemName: "checkmark.seal.fill").foregroundColor(PP.green)
                    Text(m.hasVariant ? L10n("There is already a variant resume for this position") : L10n("There is already a matching in-depth review resume"))
                        .font(PP.font(11, .bold)).foregroundColor(PP.textHi)
                    Spacer(minLength: 0)
                }
                Text(m.position).font(PP.font(10)).foregroundColor(PP.textMid).lineLimit(1)
                Text(m.hasVariant
                     ? L10n("You can submit directly to the official website; you can also regenerate a version of the job variant.")
                     : L10n("Use this reviewed resume to generate a variant for the role's JD; when it's ready, open the company site and apply in one tap."))
                    .font(PP.font(9)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                HStack(spacing: 6) {
                    Image(systemName: "person.3.fill").foregroundColor(PP.accentText)
                    Text(L10n("This position does not yet have an in-depth review resume in the corresponding direction."))
                        .font(PP.font(11, .bold)).foregroundColor(PP.textHi)
                    Spacer(minLength: 0)
                }
                Text(L10n("Start with a five-seat review against this role's JD. After you confirm the report, generate a matched variant and apply on the company site in one tap."))
                    .font(PP.font(9)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous)
            .stroke((resumeMatch == nil ? PP.accent : PP.green).opacity(0.25), lineWidth: 1))
    }

    private var footer: some View {
        Text(current?.apply_note ?? L10n("Positions come from the company's public ATS; applications are completed on the company's official website."))
            .font(PP.font(9)).foregroundColor(PP.textLow)
            .fixedSize(horizontal: false, vertical: true)
    }

    private func errorBanner(_ message: String) -> some View {
        HStack(alignment: .top, spacing: 6) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 10)).foregroundColor(PP.red).padding(.top, 1)
            Text(message).font(PP.font(10)).foregroundColor(PP.red)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 4)
            Button(L10n("Retry")) { Task { await load() } }
                .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
                .buttonStyle(.plain)
        }
        .padding(.horizontal, 10).padding(.vertical, 8)
        .background(PP.red.opacity(0.09).clipShape(RoundedRectangle(cornerRadius: 9)))
    }

    // MARK: - 网络

    @MainActor
    private func load() async {
        if ProcessInfo.processInfo.environment["PP_QA_JOBS_DETAIL_QA"] == "1" {
            detail = JobDetailQA.detail()
            matchChecked = true
            loading = false
            return
        }
        guard !loading else { return }
        loading = true
        error = nil
        let r = await JobAPI.shared.detail(id: jobID, context: context)
        switch r {
        case .ok(let d):
            detail = d
            await loadResumeMatch()
        case .fail(let e):
            error = e.code == "NOT_FOUND" ? L10n("This position no longer exists (may be offline); you can return to the list to refresh.") : L10n("Failed to load position details: {0}", e.message)
        }
        loading = false
    }

    @MainActor
    private func loadResumeMatch() async {
        guard case .ok(let box) = await V71API.shared.history() else {
            matchChecked = true
            return
        }
        let versions = box.versions ?? []
        let reviewed = versions.filter { $0.source == "review_rewrite" }
        let jobTokens = matchTokens(titleText + " " + companyText + " " + keywords.joined(separator: " "))
        var best: (V71HistoryVersion, Int)?
        for v in reviewed {
            let toks = matchTokens((v.position ?? "") + " " + String((v.full_text ?? "").prefix(1600)))
            let overlap = jobTokens.intersection(toks).count
            if overlap > (best?.1 ?? 0) {
                best = (v, overlap)
            }
        }
        if let (master, score) = best, score > 0 {
            let variant = versions.first { $0.source == "variant" && $0.variant_of == master.id }
            resumeMatch = JobResumeMatch(position: master.position?.isEmpty == false ? (master.position ?? "") : L10n("Reviewed resume"),
                                         hasVariant: variant != nil, variantID: variant?.id)
            reviewedResumeText = master.full_text ?? ""
        } else {
            resumeMatch = nil
        }
        matchChecked = true
    }

    private func matchTokens(_ s: String) -> Set<String> {
        let stop: Set<String> = ["the","and","of","for","with","remote","united","states","software","engineer","engineering","senior","staff","lead","manager","developer","intern","job"]
        let parts = s.lowercased().split { !$0.isLetter && !$0.isNumber }
        return Set(parts.map(String.init).filter { $0.count > 2 && !stop.contains($0) })
    }

    @MainActor
    private func save() async {
        guard !saving else { return }
        saving = true
        let r = await JobAPI.shared.save(id: jobID, status: "saved")
        if case .ok(let s) = r {
            if var d = detail {
                d.saved = s.saved ?? true
                d.save_status = s.status ?? "saved"
                detail = d
            }
        } else if case .fail(let e) = r {
            error = L10n("Save failed: {0}", e.message)
        }
        saving = false
    }
}


// MARK: - r76 QA fixture（仅 env）
enum JobDetailQA {
    static func detail() -> JobDetail {
        let json = """
        {"id":"qa-detail","company":"Stripe","title":"Backend Engineer","location":"San Francisco, CA",
         "url":"https://example.com/jobs/qa","summary":"Build payment infrastructure.",
         "description":"Design and build backend services for payments. Work with Go, Kubernetes and distributed systems.",
         "match_tags":["Go","Kubernetes"],"visa_signal":"history","h1b_approvals":64,"h1b_fy":2023}
        """
        guard let data = json.data(using: .utf8),
              let d = try? JSONDecoder().decode(JobDetail.self, from: data) else { return JobDetail(id: "qa-detail") }
        return d
    }

    static func resumeVersions() -> [V71HistoryVersion] {
        let json = """
        [{"id":"qa-resume-1","source":"review_rewrite","created_at":"2026-11-20T00:00:00Z",
          "position":"Backend / Microservices Engineer","is_master":true,"is_current":true,
          "full_text":"Alex Chen — Senior Backend Engineer\\nStripe (2021-present): led a 12-person platform team; cut p95 latency 38% and shipped multi-region billing used by 2.4M accounts.\\nSkills: Go, Kubernetes, PostgreSQL, Kafka."},
         {"id":"qa-resume-2","source":"review_rewrite","created_at":"2026-11-18T00:00:00Z",
          "position":"Platform Engineer",
          "full_text":"Alex Chen — Platform Engineer\\nBuilt internal developer platform on Kubernetes; reduced deploy time from 25 minutes to 4 minutes. Skills: Go, Terraform, AWS."}]
        """
        guard let data = json.data(using: .utf8),
              let v = try? JSONDecoder().decode([V71HistoryVersion].self, from: data) else { return [] }
        return v
    }
}
