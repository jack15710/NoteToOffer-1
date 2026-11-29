// InterviewHomeV5View.swift — v5.0 W5-01/02/03/07（P50-13/14 / FR-50-41~43/47/48）：
// 面试 Tab 首页重构。
//
// 【区块】①四角色卡行 ②简历横滚选择（必选简历 FR-50-42；无简历空态唯一出口）
// ③公司可选/岗位必填（v7.1 r25：未绑定岗位→可点修复卡，绑定后 CTA 可用）
// ④JD 预览 ⑤名额横幅 ⑥折线图 ⑦最近十次（按 state 渲染真实目标）
// ⑧配置区（语速/压力程度/音色）⑨CTA + 3 分钟快面入口。
//
// v7.1 r26：面试额度读 SKU grants（完整/快面/面试包）；开面前显示额度 + 二次确认
// “开始后消耗 1 次，中途退出不退”；无额度禁用并导向面试包/邀请码；本场只有一位主面试官。
//
// v7.1 r25（IV-P0-02 / IV-P1-02/03/04/10）：
//   · 版本无 position 时出可点「绑定岗位/方向」卡 → PUT /api/resume/history/{id}/direction；
//   · 无简历空态不再同屏出现「无简历+未关联岗位」矛盾红字；
//   · 最近十次按 state 导航：reported/finished→报告，asking→面试间，abandoned→中断卡；
//   · 深链（pendingInterviewLaunch）真正把 direction/version/JD/role 带进本页；
//   · 历史复盘入口回到面试 Tab（报告尾部「回历史复盘」也落到这里）。
import SwiftUI
import UniformTypeIdentifiers

struct InterviewHomeV5View: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    @State private var versions: [VersionRow] = []
    @State private var selectedVersion: VersionRow?
    @State private var company = ""
    @State private var position = ""
    @State private var jd = ""
    @State private var jdExpanded = false
    @State private var timbre = L10n("Approachable")
    // r43a（P0）：语速/难度改 0–1 连续滑块（显示数值 + 语义标签），旧字段由 InterviewParams 派生。
    @State private var pace: Double = InterviewParams.defaultPace
    @State private var difficulty: Double = InterviewParams.defaultDifficulty
    @State private var quota: IVQuotaBox?
    @State private var recent: [IVSessionList.IVSessionRow] = []
    @State private var showQuick = false
    @State private var created: IVCreateBox?
    @State private var busy = false
    @State private var errorText: String?
    @State private var highlightVersion = false
    @State private var highlightPosition = false
    @State private var selectedSeat = "ruth"   // 旧 seat 兼容字段（随 round 同步）
    // r72：四轮 + 追问档位 + 三简历来源
    @State private var selectedRound: InterviewRound = .hr
    @State private var followupTier: FollowupTier = .defaultTier
    @State private var resumeSource = "version"   // version | paste | upload
    @State private var pastedResume = ""
    @State private var uploadedResumeID: String?
    @State private var uploadedPosition = ""
    @State private var uploadedLabel = ""
    @State private var uploadedDirectionID = ""
    @State private var resumeBusy = false
    @State private var resumeError: String?
    @State private var showResumeImporter = false
    @State private var directions: [DirectionListItem] = []
    // v7.1 r25：绑定岗位/方向 sheet（IV-P0-02 修复卡）
    @State private var showBindSheet = false
    @State private var pendingBindDirectionID = ""
    @State private var loadedOnce = false
    // r26：开面二次确认（开始即扣、中途退出不退）
    @State private var showStartConfirm = false
    // r88：本次开场所选输入方式（false=语音，true=文本；建场随 text_only 下发）
    @State private var pendingTextMode = false

    struct VersionRow: Codable, Identifiable {
        let id: String
        let created_at: String
        let full_text: String?
        let position: String?   // v5.0.4：服务端 resume_history.position（简历必须携带的方向岗位）
        let direction_id: String? // v7.1 r25：绑定方向后回写（出题 bank 方向过滤）
        var source: String? = nil // r72：interview_paste / interview_upload 标记（仅展示）
        var label: String {
            let date = L10nFormat.shortDate(created_at)
            let base: String
            if let p = position, !p.isEmpty { base = "\(p) · \(date)" }
            else { base = L10n("No role linked · {0}", date) }
            // r72：来源标记仅用于展示，不影响功能。
            if source == "interview_upload" { return base + " · " + L10n("From interview upload") }
            if source == "interview_paste" { return base + " · " + L10n("From pasted resume") }
            return base
        }
        var resolvedPosition: String { (position ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    }

    // MARK: - r72 catalog（真实字段；缺省回退 spec 固定值）

    private func catalogRound(_ r: InterviewRound) -> IVCatalog.CatalogRound? {
        app.catalog?.rounds?.first { $0.key == r.rawValue }
    }

    private func roundBank(_ r: InterviewRound) -> Int {
        catalogRound(r)?.bank_size ?? r.bankSize
    }

    private func roundMainline(_ r: InterviewRound) -> String {
        guard let c = catalogRound(r) else { return r.mainlineRange }
        let n = c.question_count
        return n > 0 ? String(n) : r.mainlineRange
    }

    private func catalogTier(_ t: FollowupTier) -> IVCatalog.CatalogFollowupTier? {
        app.catalog?.followup_tiers?.first { $0.key == t.rawValue }
    }

    private var selectedTierUnits: Int {
        catalogTier(followupTier)?.units ?? followupTier.units
    }

    private var selectedTierCreditText: String {
        InterviewParams.unitsText(selectedTierUnits)
    }

    private func tierFollowups(_ t: FollowupTier) -> Int {
        catalogTier(t)?.followups ?? t.followupCount
    }

    private func tierUnits(_ t: FollowupTier) -> Int {
        catalogTier(t)?.units ?? t.units
    }

    private func tierCreditText(_ t: FollowupTier) -> String {
        InterviewParams.unitsText(tierUnits(t))
    }

    private func tierDetailText(_ t: FollowupTier) -> String {
        let n = tierFollowups(t)
        if n == 1 { return L10n("1 follow-up · uses {0} credits", tierCreditText(t)) }
        return L10n("{0} follow-ups · uses {1} credits", String(n), tierCreditText(t))
    }

    private var activeDirectionID: String {
        if resumeSource == "version" { return selectedVersion?.direction_id ?? "" }
        return uploadedDirectionID
    }

    private var displayFullUnits: Int {
        #if DEBUG
        if let raw = ProcessInfo.processInfo.environment["PP_QA_R72_UNITS"], let n = Int(raw) { return n }
        #endif
        return quota?.fullUnits ?? 0
    }

    private var displayFullLimitUnits: Int {
        #if DEBUG
        if let raw = ProcessInfo.processInfo.environment["PP_QA_R72_UNIT_LIMIT"], let n = Int(raw) { return n }
        #endif
        return quota?.fullUnitsLimit ?? 0
    }

    private var displayQuickUnits: Int {
        quota?.quickUnits ?? 0
    }

    private var displayQuickLimitUnits: Int {
        quota?.quickUnitsLimit ?? 0
    }

    var body: some View {
        // v5.0.4 导航修复：本视图只作为 InterviewTabView 外层 NavigationStack + ScrollView 的内容，
        // 不再嵌套第二层 NavigationStack/ScrollView。
        VStack(alignment: .leading, spacing: 14) {
            // r66：首页不再显示面试剩余额度；把现有名额横幅放到面试首屏最上方。
            quotaBanner
            seatCards
            resumeSourcePicker
            resumeSourceContent
            companyPosition
            configSection
            startButton
            quickFaceEntry
            if let e = errorText { Text(e).font(PP.font(13)).foregroundColor(PP.red) }
            trendChart
            recentList
            historyEntry
        }
        .padding(.bottom, 84) // 底部 5 Tab 为悬浮胶囊：给英文长页留出安全距离，CTA 不被遮住
        .task {
            await load()
            consumeLaunchIfReady()
        }
        .onChange(of: app.pendingInterviewLaunch) { _, _ in
            consumeLaunchIfReady()
        }
        .navigationDestination(item: $created) { box in
            // r43a：pace 跨页传递——端侧 TTS 语速直接在面试间生效（与服务端 TTS 同公式）。
            InterviewRoomView(session: box.session, first: box.first, pace: pace)
        }
        // v5.0.5：快面改为栈内 push（保留底部 5 Tab），不再用 sheet 盖住导航
        .navigationDestination(isPresented: $showQuick) {
            // 选中简历时只传该版本：快面用它的方向岗位预填目标岗位（用户也可改）
            QuickFaceView(versions: selectedVersion.map { [$0] } ?? versions, seat: selectedSeat, pace: pace).environmentObject(app)
        }
        .alert(L10n("Start interview"), isPresented: $showStartConfirm) {
            Button(L10n("Start (uses {0} credits)", selectedTierCreditText)) { beginStart() }
            Button(L10n("Cancel"), role: .cancel) {}
        } message: {
            Text(L10n("Starting uses {0} credits. Leaving early doesn't refund them. Round: {1} · {2}.", selectedTierCreditText, selectedRound.cardTitle, selectedRound.persona))
        }
        .fileImporter(isPresented: $showResumeImporter,
                      allowedContentTypes: resumeFileTypes,
                      allowsMultipleSelection: false) { result in
            Task { await handleResumeFile(result) }
        }
        .sheet(isPresented: $showBindSheet) {
            BindDirectionSheet(
                version: selectedVersion,
                initialDirectionID: pendingBindDirectionID,
                onSaved: { row in applyBinding(row) }
            )
            .environmentObject(app)
        }
    }

    // MARK: ① r72 四轮卡（固定人格/关注点；一轮一场）
    private var seatCards: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Four rounds. Pick the round you're preparing for."))
                .font(PP.font(13)).foregroundColor(PP.textLow)
            Text(L10n("Round: {0} · {1}", selectedRound.cardTitle, selectedRound.persona))
                .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                .accessibilityIdentifier("interview.mainInterviewer")
            LazyVGrid(columns: [GridItem(.flexible(), spacing: 10), GridItem(.flexible(), spacing: 10)], spacing: 10) {
                ForEach(InterviewRound.allCases) { r in
                    Button {
                        selectedRound = r
                        selectedSeat = r.seat
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 4) {
                                Text(r.cardTitle)
                                    .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                                Text("AI").font(.system(size: 8, weight: .bold)).foregroundColor(PP.onColor)
                                    .padding(.horizontal, 4).padding(.vertical, 1)
                                    .background(Capsule().fill(PP.violet))
                                Spacer(minLength: 0)
                            }
                            Text(r.persona)
                                .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                                .lineLimit(1).minimumScaleFactor(0.8)
                            Text(r.focus)
                                .font(PP.font(10)).foregroundColor(PP.textMid)
                                .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                            Text(L10n("Bank {0} · mainline {1}", String(roundBank(r)), roundMainline(r)))
                                .font(PP.font(9)).foregroundColor(PP.textLow)
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, minHeight: 104, alignment: .topLeading)
                        .background((selectedRound == r ? PP.accent.opacity(0.12) : PP.bgCard).clipShape(RoundedRectangle(cornerRadius: 12)))
                        .overlay(RoundedRectangle(cornerRadius: 12)
                            .stroke(selectedRound == r ? PP.accent : Color.clear, lineWidth: 1.5))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("interview.round.\(r.rawValue)")
                }
            }
        }
    }

    // MARK: ② r72 简历来源三选一

    private var resumeSourcePicker: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Resume source (pick one)"))
                .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
            HStack(spacing: 8) {
                sourcePill("version", L10n("Choose a version"))
                sourcePill("paste", L10n("Paste resume"))
                sourcePill("upload", L10n("Upload file"))
            }
            if let resumeError {
                Text(resumeError).font(PP.font(11)).foregroundColor(PP.red)
            }
        }
    }

    private func sourcePill(_ key: String, _ title: String) -> some View {
        Button {
            resumeSource = key
            resumeError = nil
            if key == "version" {
                position = selectedVersion?.resolvedPosition ?? ""
            } else {
                if uploadedDirectionID.isEmpty { uploadedDirectionID = selectedVersion?.direction_id ?? "" }
                if !uploadedPosition.isEmpty {
                    position = uploadedPosition
                } else if position.isEmpty {
                    position = selectedVersion?.resolvedPosition ?? ""
                }
            }
        } label: {
            Text(title)
                .font(PP.font(11, resumeSource == key ? .bold : .regular))
                .foregroundColor(resumeSource == key ? PP.accentText : PP.textMid)
                .lineLimit(1).minimumScaleFactor(0.8)
                .frame(maxWidth: .infinity, minHeight: 38)
                .background(Capsule().fill(resumeSource == key ? PP.accent.opacity(0.15) : PP.bgCardHi))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("interview.source.\(key)")
    }

    @ViewBuilder private var resumeSourceContent: some View {
        switch resumeSource {
        case "paste": pasteResumeCard
        case "upload": uploadResumeCard
        default: versionPicker
        }
    }

    private var pasteResumeCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Paste your resume"))
                .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
            TextEditor(text: $pastedResume)
                .scrollContentBackground(.hidden)
                .font(PP.font(12)).foregroundColor(PP.textHi)
                .frame(minHeight: 88)
                .padding(6)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                .overlay(alignment: .topLeading) {
                    if pastedResume.isEmpty {
                        Text(L10n("Paste your resume text here (plain text)"))
                            .font(PP.font(12)).foregroundColor(PP.textLow)
                            .padding(11).allowsHitTesting(false)
                    }
                }
                .accessibilityIdentifier("interview.resume.paste")
            Button { Task { await usePastedResume() } } label: {
                Text(resumeBusy ? L10n("Parsing…") : L10n("Use this resume"))
                    .font(PP.font(13, .semibold)).foregroundColor(pastedResume.isEmpty ? PP.textMid : PP.accentText)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
            .buttonStyle(.plain)
            .disabled(resumeBusy || pastedResume.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            .accessibilityIdentifier("interview.resume.paste.use")
            uploadedResumeStatus
        }
        .modifier(PP.cardBG())
    }

    private var uploadResumeCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Upload a PDF or DOCX"))
                .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
            Text(L10n("Same rights as a saved version: review, apply, and start a round."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
            Button { showResumeImporter = true } label: {
                Label(resumeBusy ? L10n("Uploading…") : L10n("Choose file"), systemImage: "doc.badge.plus")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
            .buttonStyle(.plain)
            .disabled(resumeBusy)
            .accessibilityIdentifier("interview.resume.upload")
            uploadedResumeStatus
        }
        .modifier(PP.cardBG())
    }

    @ViewBuilder private var uploadedResumeStatus: some View {
        if let id = uploadedResumeID, !id.isEmpty {
            HStack(spacing: 6) {
                Image(systemName: "checkmark.circle.fill").foregroundColor(PP.green)
                Text(L10n("Resume ready{0}", uploadedLabel.isEmpty ? "" : " · " + uploadedLabel))
                    .font(PP.font(11, .semibold)).foregroundColor(PP.green)
                Spacer()
            }
        }
    }

    private var resumeFileTypes: [UTType] {
        var types: [UTType] = [.pdf, .plainText]
        if let docx = UTType(filenameExtension: "docx") { types.append(docx) }
        if let doc = UTType(filenameExtension: "doc") { types.append(doc) }
        return types
    }

    // MARK: ⑤ 名额横幅（r26：读 SKU grants 的面试额度；不再写“解锁无限面试”）
    @ViewBuilder
    private var quotaBanner: some View {
        if let q = quota {
            let ent = q.ent
            let fullUnits = displayFullUnits
            let fullLimitUnits = displayFullLimitUnits
            let quickUnits = displayQuickUnits
            let quickLimitUnits = displayQuickLimitUnits
            let packLeft = ent?.packLeft ?? q.pack_left ?? 0
            let source = ent?.sourceLabel ?? (q.source == "sku" ? L10n("SKU entitlements") : L10n("Free credits"))
            let fullText = InterviewParams.unitsText(fullUnits)
            let fullLimitText = InterviewParams.unitsText(fullLimitUnits)
            let quickText = InterviewParams.unitsText(quickUnits)
            let quickLimitText = InterviewParams.unitsText(quickLimitUnits)
            if fullUnits == 0 && quickUnits == 0 && packLeft == 0 {
                Button {
                    showPaywall.wrappedValue = PaywallContext(reason: .interviewMonthlyCap)
                } label: {
                    banner(L10n("The interview quota has been exhausted · View interview package/invitation quota →"), tint: PP.red)
                }
                .accessibilityIdentifier("interview.quotaExhausted")
            } else {
                banner(L10n("Interview credits ({0}): Full {1}/{2} · Quick {3}/{4}", source, fullText, fullLimitText, quickText, quickLimitText) + (packLeft > 0 ? L10n("· Interview package {0}", InterviewParams.unitsText(packLeft)) : ""), tint: PP.accentText)
            }
        }
    }
    private func banner(_ text: String, tint: Color) -> some View {
        Text(text).font(PP.font(13, .semibold)).foregroundColor(tint)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(10)
            .background(tint.opacity(0.1).clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    // MARK: ② 简历横滚（必选——FR-50-42；无简历空态唯一出口）
    @ViewBuilder
    private var versionPicker: some View {
        if versions.isEmpty {
            card(L10n("No saved resume versions yet"),
                 sub: L10n("Pick Paste resume or Upload file above. A saved version is optional."),
                 icon: "doc.badge.plus", tint: PP.textLow)
        } else {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(versions) { v in
                        Button {
                            selectedVersion = v
                            position = v.resolvedPosition
                            highlightVersion = false
                            highlightPosition = v.resolvedPosition.isEmpty
                            pendingBindDirectionID = v.direction_id ?? ""
                        } label: {
                            Text(v.label)
                                .font(PP.font(12, selectedVersion?.id == v.id ? .bold : .regular))
                                .foregroundColor(selectedVersion?.id == v.id ? PP.accentText : PP.textMid)
                                .padding(.horizontal, 12).padding(.vertical, 7)
                                .background(RoundedRectangle(cornerRadius: 10)
                                    .fill(selectedVersion?.id == v.id ? PP.accent.opacity(0.15) : PP.bgCardHi))
                                .overlay(RoundedRectangle(cornerRadius: 10)
                                    .stroke(highlightVersion && selectedVersion?.id == v.id ? PP.red : Color.clear, lineWidth: 1.2))
                        }
                    }
                }
            }
            if highlightVersion {
                Text(L10n("A resume is required. Choose a version.")).font(PP.font(13, .semibold)).foregroundColor(PP.red)
            }
            // v7.1 r25（IV-P0-02）：版本缺岗位/方向 → 可点修复卡（不再是死红字）。
            if let v = selectedVersion, v.resolvedPosition.isEmpty {
                Button {
                    pendingBindDirectionID = v.direction_id ?? ""
                    showBindSheet = true
                } label: {
                    HStack(spacing: 10) {
                        Image(systemName: "link.badge.plus")
                            .font(.system(size: 16)).foregroundColor(PP.red)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(L10n("This resume has no role direction."))
                                .font(PP.font(13, .semibold)).foregroundColor(PP.red)
                            Text(L10n("Tap to bind a role or direction. Then you can start a full interview."))
                                .font(PP.font(13)).foregroundColor(PP.textMid)
                        }
                        Spacer()
                        Text(L10n("Bind"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                    }
                    .padding(11)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.red.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 11)))
                    .overlay(RoundedRectangle(cornerRadius: 11).stroke(PP.red.opacity(0.45), lineWidth: 1))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("interview.bindCard")
            }
        }
    }
    private func card(_ title: String, sub: String, icon: String, tint: Color) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon).foregroundColor(tint)
                .frame(width: 36, height: 36)
                .background(tint.opacity(0.13).clipShape(RoundedRectangle(cornerRadius: 9)))
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                Text(sub).font(PP.font(13)).foregroundColor(PP.textMid)
            }
            Spacer()
        }
        .padding(12).frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: ③ 公司可选/岗位必填（r72：设置区常驻；粘贴/上传时岗位可手填）

    private var companyPosition: some View {
        VStack(spacing: 8) {
            TextField(L10n("Company (optional)"), text: $company)
                .font(PP.font(13)).padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            if resumeSource == "version" {
                HStack(spacing: 8) {
                    Image(systemName: position.isEmpty ? "link.badge.plus" : "lock.fill")
                        .font(.system(size: 11)).foregroundColor(position.isEmpty ? PP.red : PP.textLow)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L10n("Target role (from the selected resume)")).font(PP.font(13)).foregroundColor(PP.textLow)
                        Text(position.isEmpty ? L10n("Position direction not yet bound") : position)
                            .font(PP.font(13, .semibold)).foregroundColor(position.isEmpty ? PP.red : PP.textHi)
                    }
                    Spacer()
                    if position.isEmpty {
                        Button(L10n("Bind")) {
                            pendingBindDirectionID = selectedVersion?.direction_id ?? ""
                            showBindSheet = true
                        }
                        .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                        .accessibilityIdentifier("interview.bindInline")
                    }
                }
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                .overlay(RoundedRectangle(cornerRadius: 10)
                    .stroke(highlightPosition ? PP.red : Color.clear, lineWidth: 1.2))
            } else {
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("Target role (required)"))
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                    TextField(L10n("e.g. Backend Engineer / Product Manager"), text: $position)
                        .font(PP.font(13)).padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                        .overlay(RoundedRectangle(cornerRadius: 10)
                            .stroke(highlightPosition ? PP.red : Color.clear, lineWidth: 1.2))
                        .accessibilityIdentifier("interview.position.manual")
                    if position.isEmpty {
                        Text(L10n("A target role is required before starting."))
                            .font(PP.font(10)).foregroundColor(PP.textLow)
                    }
                }
                VStack(alignment: .leading, spacing: 5) {
                    Text(L10n("Direction (required)"))
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                    if directions.isEmpty {
                        Text(L10n("No direction found yet. Create or bind a direction first."))
                            .font(PP.font(10)).foregroundColor(PP.textLow)
                    } else {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 7) {
                                ForEach(directions) { d in
                                    Button {
                                        uploadedDirectionID = d.id
                                        if position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                            position = d.title
                                        }
                                    } label: {
                                        Text(d.title)
                                            .font(PP.font(11, uploadedDirectionID == d.id ? .bold : .regular))
                                            .foregroundColor(uploadedDirectionID == d.id ? PP.accentText : PP.textMid)
                                            .padding(.horizontal, 10).padding(.vertical, 5)
                                            .background(Capsule().fill(uploadedDirectionID == d.id ? PP.accent.opacity(0.15) : PP.bgCardHi))
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityIdentifier("interview.direction.\(d.id)")
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    // MARK: ④ JD 预览（部分展示展开全文）
    @ViewBuilder
    private var jdPreview: some View {
        if !jd.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                Text(jdExpanded ? jd : String(jd.prefix(120)) + (jd.count > 120 ? "…" : ""))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                Button(jdExpanded ? L10n("Close") : L10n("Show full text")) { jdExpanded.toggle() }
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
            }
            .padding(10).frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
        } else {
            TextEditor(text: $jd).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(13)).frame(minHeight: 56)
                .padding(4)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                .overlay(alignment: .topLeading) {
                    if jd.isEmpty {
                        Text(L10n("Paste the target JD (optional)")).font(PP.font(13)).foregroundColor(PP.textLow)
                            .padding(12).allowsHitTesting(false)
                    }
                }
        }
    }

    // MARK: ⑧ 配置区（r43a：语速/难度改 0–1 连续滑块；音色仍是 4 档 chip）
    private var configSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            sliderRow(L10n("Pace"), value: $pace,
                      valueText: String(format: "%.2f", pace),
                      semantic: InterviewParams.paceLabel(pace),
                      low: L10n("Slow"), high: L10n("Fast"),
                      id: "interview.pace")
            sliderRow(L10n("Interviewer difficulty"), value: $difficulty,
                      valueText: String(format: "%.2f", difficulty),
                      semantic: InterviewParams.difficultyLabel(difficulty),
                      low: L10n("Gentle"), high: L10n("Stress interview"),
                      id: "interview.difficulty")
            if InterviewParams.difficultyBucket(difficulty) == 2 {
                Text(L10n("Tougher follow-ups, more interruptions")).font(PP.font(13)).foregroundColor(PP.red)
            }
            followupTierSection
            chipRow(L10n("Voice"), [L10n("Warm"), L10n("Strict"), L10n("Calm"), L10n("Approachable")], $timbre)
        }
        .modifier(PP.cardBG())
        // r44b：最后一行 chip 与底部悬浮 Tab 之间留安全距离，避免被裁。
        .padding(.bottom, 16)
    }

    /// r43a：0–1 连续滑块（数值 + 语义标签 + 两端锚点）。值直接进请求体 pace/difficulty。
    private func sliderRow(_ label: String, value: Binding<Double>, valueText: String,
                           semantic: String, low: String, high: String, id: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(label).font(PP.font(13)).foregroundColor(PP.textLow)
                Spacer(minLength: 0)
                Text(semantic)
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                Text(valueText)
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                    .monospacedDigit()
            }
            Slider(value: value, in: 0...1, step: 0.01)
                .tint(PP.accent)
                .accessibilityIdentifier(id)
                .accessibilityLabel(Text(label))
                .accessibilityValue(Text("\(semantic) \(valueText)"))
            HStack {
                Text(low).font(PP.font(9)).foregroundColor(PP.textLow)
                Spacer(minLength: 0)
                Text(high).font(PP.font(9)).foregroundColor(PP.textLow)
            }
        }
    }
    private func chipRow(_ label: String, _ options: [String], _ binding: Binding<String>) -> some View {
        // i18n：英文标签更长——改为「标签上、选项横向滚动」，小屏不挤压/截断关键 CTA
        VStack(alignment: .leading, spacing: 6) {
            Text(label).font(PP.font(13)).foregroundColor(PP.textLow)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(options, id: \.self) { o in
                        Button(o) { binding.wrappedValue = o }
                            .font(PP.font(12, binding.wrappedValue == o ? .bold : .regular))
                            .foregroundColor(binding.wrappedValue == o ? PP.accentText : PP.textMid)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .padding(.horizontal, 12).padding(.vertical, 5)
                            .background(Capsule().fill(binding.wrappedValue == o ? PP.accent.opacity(0.15) : PP.bgCardHi))
                    }
                }
            }
        }
    }

    // MARK: r72 追问档位（N / 权益 1.0 / 1.5 / 2.0 次）

    private var followupTierSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(L10n("Follow-up depth"))
                    .font(PP.font(13)).foregroundColor(PP.textLow)
                Spacer()
                Text(L10n("Uses {0} credits", selectedTierCreditText))
                    .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
            }
            HStack(spacing: 8) {
                ForEach(FollowupTier.allCases) { tier in
                    Button { followupTier = tier } label: {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(tier.title)
                                .font(PP.font(11, .semibold))
                                .foregroundColor(followupTier == tier ? PP.accentText : PP.textHi)
                                .lineLimit(1).minimumScaleFactor(0.8)
                            Text(tierDetailText(tier))
                                .font(PP.font(9))
                                .foregroundColor(followupTier == tier ? PP.accentText : PP.textLow)
                                .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                        }
                        .padding(8)
                        .frame(maxWidth: .infinity, minHeight: 62, alignment: .topLeading)
                        .background((followupTier == tier ? PP.accent.opacity(0.12) : PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 10)))
                        .overlay(RoundedRectangle(cornerRadius: 10)
                            .stroke(followupTier == tier ? PP.accent : Color.clear, lineWidth: 1.2))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("interview.followup.\(tier.rawValue)")
                }
            }
        }
    }

    // MARK: ⑨ CTA（r72：显示本场消耗；任一简历来源都可开始）

    private var activeResumeID: String? {
        if resumeSource == "version" { return selectedVersion?.id }
        return uploadedResumeID
    }

    private var resumeIsReady: Bool {
        guard let id = activeResumeID, !id.isEmpty else { return false }
        guard !activeDirectionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        return !position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var fullUnitsAvailable: Int {
        guard quota != nil else { return .max }
        return displayFullUnits + (quota?.ent?.packLeft ?? 0)
    }

    private var hasEnoughUnits: Bool {
        fullUnitsAvailable >= selectedTierUnits
    }

    // r88：开始入口拆双按钮——语音面试（主）+ 文本输入面试（次；面试官仍语音提问，用户打字作答）。
    private var startButton: some View {
        VStack(spacing: 8) {
            startEntryButton(textMode: false, title: startButtonTitle,
                             enabledTint: PP.accent, enabledForeground: PP.onAccent,
                             a11yID: "interview.start.voice")
            startEntryButton(textMode: true,
                             title: L10n("Text-input interview"),  // r90：恒显本名（r89 曾误随语音按钮文案）
                             enabledTint: PP.bgCardHi, enabledForeground: PP.accentText,
                             a11yID: "interview.start.text")
        }
    }

    private func startEntryButton(textMode: Bool, title: String,
                                  enabledTint: Color, enabledForeground: Color,
                                  a11yID: String) -> some View {
        Button {
            guard resumeIsReady else {
                if activeResumeID == nil { highlightVersion = true }
                if activeDirectionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                   resumeSource == "version" {
                    pendingBindDirectionID = selectedVersion?.direction_id ?? ""
                    showBindSheet = true
                }
                if position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { highlightPosition = true }
                return
            }
            guard hasEnoughUnits else {
                showPaywall.wrappedValue = PaywallContext(reason: .interviewMonthlyCap)
                return
            }
            pendingTextMode = textMode
            showStartConfirm = true
        } label: {
            Text(title)
                .font(PP.font(15, .semibold))
                .foregroundColor(resumeIsReady && hasEnoughUnits ? enabledForeground : PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 48)
                .background((resumeIsReady && hasEnoughUnits ? enabledTint : PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 15)))
        }
        .disabled(busy)
        .accessibilityIdentifier(a11yID)
    }

    private var startButtonTitle: String {
        if activeResumeID == nil { return L10n("Add a resume to start") }
        if activeDirectionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return resumeSource == "version" ? L10n("Bind a direction to start") : L10n("Choose a direction to start")
        }
        if position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return L10n("Enter a target role to start")
        }
        return L10n("Voice interview · uses {0} credits", selectedTierCreditText)
    }

    private func beginStart() {
        guard let resumeID = activeResumeID, !resumeID.isEmpty else {
            highlightVersion = true
            return
        }
        guard !activeDirectionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            if resumeSource == "version" {
                pendingBindDirectionID = selectedVersion?.direction_id ?? ""
                showBindSheet = true
            } else {
                resumeError = L10n("Choose a target direction before starting.")
            }
            return
        }
        guard !position.trimmingCharacters(in: .whitespaces).isEmpty else {
            highlightPosition = true
            return
        }
        busy = true
        Task { @MainActor in
            defer { busy = false }
            var body: [String: Any] = [
                "mode": "live", "type": "standard",
                "position": position, "company": company,
                "resume_id": resumeID,
                "resume_version_id": resumeID,
                "resume_history_id": resumeID,
                "direction_id": activeDirectionID,
                "seat": selectedRound.seat,
                "round": selectedRound.rawValue,
                "followup_tier": followupTier.rawValue,
                "pace": pace, "difficulty": difficulty,
                "timbre": InterviewParams.canonicalTimbre(timbre),
                "talk_speed": InterviewParams.legacyTalkSpeed(pace),
                "pressure": InterviewParams.legacyPressure(difficulty),
            ]
            if pendingTextMode { body["text_only"] = true }
            if resumeSource != "version" {
                body["resume_source"] = resumeSource == "paste" ? "interview_paste" : "interview_upload"
            }
            if !jd.isEmpty { body["jd_text"] = jd }
            await createSession(body)
        }
    }

    private func seatTitle(_ key: String) -> String {
        switch key {
        case "ruth": return L10n("Ruth · Gatekeeper")
        case "vera": return L10n("Vera · Lie Detector")
        case "dean": return "Dean · Bar Raiser"
        case "sterling": return L10n("Sterling · Final Boss")
        default: return L10n("Ruth · Gatekeeper")
        }
    }
    private func createSession(_ body: [String: Any]) async {
        let r: APIResult<IVCreateBox> = await app.api.request("POST", "/api/interview/sessions", body: body)
        switch r {
        case .ok(let box):
            errorText = nil
            created = box
        case .fail(let e):
            if e.code == "QUOTA_EXCEEDED" || e.code == "PAYWALL_REQUIRED" {
                showPaywall.wrappedValue = PaywallContext(reason: .interviewMonthlyCap) // r26：SKU/免费面试额度用尽
                errorText = e.message
            } else if e.message.contains("未关联岗位") || e.code == "BAD_REQUEST" && e.message.contains("绑定岗位") {
                // 服务端闸兜底：不把用户丢在死红字里——直接打开绑定修复卡。
                errorText = e.message
                highlightPosition = true
                if selectedVersion != nil {
                    pendingBindDirectionID = selectedVersion?.direction_id ?? ""
                    showBindSheet = true
                }
            } else {
                errorText = e.message
            }
        }
    }

    // MARK: 3 分钟快面入口（P50-17 无简历豁免）
    private var quickFaceEntry: some View {
        Button { showQuick = true } label: {
            card(L10n("3-minute quick interview"), sub: L10n("Four rapid questions · No resume needed · One overall score"), icon: "bolt.fill", tint: PP.yellow)
        }
    }

    // MARK: ⑥ 折线图 + ⑦ 最近十次
    @ViewBuilder
    private var trendChart: some View {
        let scored = recent.compactMap { s -> Double? in
            (s.state == "reported") ? s.avg_score : nil
        }.reversed() as [Double]
        if scored.count >= 2 {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Score trend")).font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                LineChartShape(values: scored).stroke(PP.accent, lineWidth: 2)
                    .background(LineChartShape(values: scored).fill(PP.accent.opacity(0.08)))
                    .frame(height: 70)
            }
            .modifier(PP.cardBG())
        }
    }

    private var recentList: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Last 10")).font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("Jump back into a real goal")).font(PP.font(13)).foregroundColor(PP.textLow)
            }
            ForEach(recent.prefix(10)) { s in
                NavigationLink {
                    recentDestination(s)
                } label: {
                    recentRow(s)
                }
                .buttonStyle(.plain)
            }
            if recent.isEmpty { Text(L10n("No practice yet. Your first session starts today.")).font(PP.font(13)).foregroundColor(PP.textLow) }
        }
        .modifier(PP.cardBG())
    }

    /// v7.1 r25（IV-P1-02/10）：按 state 渲染目标——reported/finished→报告（finished 报告页有重试），
    /// asking→面试间（续场），其余（abandoned 等）→中断卡（题目数/已答数/作废）。
    @ViewBuilder
    private func recentDestination(_ s: IVSessionList.IVSessionRow) -> some View {
        if s.report_pending == true {
            InterviewReportView(sessionID: s.id)
        } else {
        switch s.state {
        case "reported", "finished":
            InterviewReportView(sessionID: s.id)
        case "asking", "in_progress":
            InterviewResumeLoaderView(sessionID: s.id)
        default:
            InterruptedSessionView(session: s) {
                Task { await loadRecent() }
            }
        }
        }
    }

    private func recentRow(_ s: IVSessionList.IVSessionRow) -> some View {
        HStack(spacing: 8) {
            Image(systemName: recentIcon(s.state))
                .font(.system(size: 12)).foregroundColor(recentTint(s.state))
            Text(L10nFormat.shortDate(s.created_at)).font(PP.font(13)).foregroundColor(PP.textLow)
                .accessibilityIdentifier("recent.row.\(s.state)")
            Text(s.scene.isEmpty ? L10n("Universal") : s.scene).font(PP.font(13)).foregroundColor(PP.textMid).lineLimit(1)
            Spacer()
            if s.state == "reported", let sc = s.avg_score {
                // r107：这是「该场次平均分」（10 分制），不是次数；显示一位小数，避免 3.4 被截成 3 让人误解。
                Text(String(format: "%.1f", sc)).font(PP.font(13, .bold)).foregroundColor(PP.accentText)
                    .accessibilityLabel(L10n("Session average score {0} out of 10", String(format: "%.1f", sc)))
            } else if s.report_pending == true {
                Text(L10n("Report pending")).font(PP.font(13)).foregroundColor(PP.yellow)
            } else {
                Text(recentStateText(s.state)).font(PP.font(13)).foregroundColor(recentTint(s.state))
            }
            Image(systemName: "chevron.right").font(.system(size: 10)).foregroundColor(PP.textLow)
        }
        .contentShape(Rectangle())
        .accessibilityIdentifier("recent.row.\(s.state)")
    }
    private func recentStateText(_ state: String) -> String {
        switch state {
        case "reported": return L10n("Report issued")
        case "finished": return L10n("Report pending")
        case "asking", "in_progress": return L10n("In progress")
        case "abandoned": return L10n("Interrupted")
        default: return state
        }
    }
    private func recentIcon(_ state: String) -> String {
        switch state {
        case "reported": return "checkmark.circle.fill"
        case "finished": return "doc.text.magnifyingglass"
        case "asking", "in_progress": return "play.circle.fill"
        default: return "clock.badge.exclamationmark"
        }
    }
    private func recentTint(_ state: String) -> Color {
        switch state {
        case "reported": return PP.green
        case "finished": return PP.yellow
        case "asking", "in_progress": return PP.accent
        default: return PP.textLow
        }
    }

    // MARK: 历史复盘入口（IV-P1-10：中断场次/历史报告在 Tab 内可达）
    private var historyEntry: some View {
        NavigationLink {
            InterviewHistoryView()
        } label: {
            card(L10n("Interview history"), sub: L10n("Review or discard incomplete sessions · Revisit finished reports"), icon: "clock.arrow.circlepath", tint: PP.blue)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("interview.historyEntry")
    }

    // MARK: 数据
    private func load() async {
        struct HistBox: Codable { let versions: [VersionRow] }
        let h: APIResult<HistBox> = await app.api.request("GET", "/api/resume/history")
        if case .ok(let hb) = h {
            versions = hb.versions
            if let keep = selectedVersion, let same = versions.first(where: { $0.id == keep.id }) {
                selectedVersion = same
            } else {
                selectedVersion = versions.first
            }
            position = selectedVersion?.resolvedPosition ?? ""
            highlightPosition = !(selectedVersion?.resolvedPosition.isEmpty ?? true)
            pendingBindDirectionID = selectedVersion?.direction_id ?? ""
        } else if case .fail(let e) = h {
            errorText = e.message
        }
        await loadRecent()
        let dr: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        if case .ok(let db) = dr { directions = db.directions }
        if let d = app.catalog?.default_tier, let t = FollowupTier(rawValue: d) { followupTier = t }
        let q: APIResult<IVQuotaBox> = await app.api.request("GET", "/api/interview/quota")
        if case .ok(let qb) = q { quota = qb }
        loadedOnce = true
        #if DEBUG
        if ProcessInfo.processInfo.environment["PP_QA_R72_HOME"] == "1" {
            if let round = ProcessInfo.processInfo.environment["PP_QA_R72_ROUND"],
               let r = InterviewRound(rawValue: round) { selectedRound = r; selectedSeat = r.seat }
            if let tier = ProcessInfo.processInfo.environment["PP_QA_R72_TIER"],
               let t = FollowupTier(rawValue: tier) { followupTier = t }
            resumeSource = ProcessInfo.processInfo.environment["PP_QA_R72_SOURCE"] ?? "paste"
            if position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { position = "Backend Engineer" }
            pastedResume = "Senior backend engineer with 6 years building payment systems. Led a migration to Go microservices, cut checkout latency by 38%, and mentored two engineers."
            if resumeSource != "version" {
                uploadedResumeID = "qa-interview-resume"
                uploadedPosition = position
                uploadedDirectionID = directions.first?.id ?? "qa-interview-direction"
                uploadedLabel = resumeSource == "upload" ? L10n("From interview upload") : L10n("From pasted resume")
            }
        }
        #endif
    }

    // MARK: - r72 简历来源动作

    private func usePastedResume() async {
        let text = pastedResume.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        resumeBusy = true
        resumeError = nil
        let r = await app.api.createInterviewResume(text: text, position: position, directionID: activeDirectionID)
        resumeBusy = false
        switch r {
        case .ok(let box):
            applyInterviewResume(box)
        case .fail(let e):
            resumeError = e.message
        }
    }

    private func handleResumeFile(_ result: Result<[URL], Error>) async {
        switch result {
        case .failure(let e):
            resumeError = e.localizedDescription
        case .success(let urls):
            guard let url = urls.first else { return }
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            guard let data = try? Data(contentsOf: url) else {
                resumeError = L10n("Couldn't read that file.")
                return
            }
            let ext = url.pathExtension.lowercased()
            let mime = ext == "pdf" ? "application/pdf"
                : (ext == "docx" ? "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
                   : (ext == "txt" ? "text/plain" : "application/octet-stream"))
            resumeBusy = true
            resumeError = nil
            let r = await app.api.uploadInterviewResume(fileName: url.lastPathComponent,
                                                        mimeType: mime, data: data, position: position,
                                                        directionID: activeDirectionID)
            resumeBusy = false
            switch r {
            case .ok(let box):
                applyInterviewResume(box)
            case .fail(let e):
                resumeError = e.message
            }
        }
    }

    private func applyInterviewResume(_ box: InterviewResumeBox) {
        guard let id = box.resumeID, !id.isEmpty else {
            resumeError = L10n("The server didn't return a resume id.")
            return
        }
        uploadedResumeID = id
        if let p = box.position, !p.isEmpty { uploadedPosition = p; position = p }
        if let d = box.direction_id, !d.isEmpty { uploadedDirectionID = d }
        uploadedLabel = resumeSource == "upload" ? L10n("From interview upload") : L10n("From pasted resume")
        resumeError = nil
        errorText = nil
    }

    private func loadRecent() async {
        let sl: APIResult<IVSessionList> = await app.api.request("GET", "/api/interview/sessions")
        if case .ok(let sb) = sl { recent = sb.sessions }
    }

    // MARK: v7.1 r25（IV-P1-04）：深链消费——direction/version/JD/role 真正落到本页状态
    private func consumeLaunchIfReady() {
        guard loadedOnce, let launch = app.pendingInterviewLaunch else { return }
        defer { app.pendingInterviewLaunch = nil }
        let blank = (launch.directionID ?? "").isEmpty && (launch.resumeHistoryID ?? "").isEmpty
            && (launch.jdText ?? "").isEmpty && (launch.roleHint ?? "").isEmpty
        if blank {
            // 「再来一场」：回到干净的开面状态，不继承上一场简历/JD/错误。
            selectedVersion = versions.first
            position = selectedVersion?.resolvedPosition ?? ""
            jd = ""
            company = ""
            jdExpanded = false
            errorText = nil
            highlightPosition = false
            pendingBindDirectionID = selectedVersion?.direction_id ?? ""
            return
        }
        if let hid = launch.resumeHistoryID, let v = versions.first(where: { $0.id == hid }) {
            selectedVersion = v
            position = v.resolvedPosition
            pendingBindDirectionID = v.direction_id ?? launch.directionID ?? ""
        } else if let did = launch.directionID, let v = versions.first(where: { ($0.direction_id ?? "") == did }) {
            selectedVersion = v
            position = v.resolvedPosition
            pendingBindDirectionID = did
        }
        if let jdText = launch.jdText, !jdText.isEmpty { jd = jdText }
        if let role = launch.roleHint, let key = seatKey(for: role) {
            selectedSeat = key
            if let r = InterviewRound.allCases.first(where: { $0.seat == key }) { selectedRound = r }
        }
        highlightPosition = !position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? false : true
        // 深链带方向但版本还没绑定岗位：打开修复卡并把方向预选好（不静默替用户写库）。
        if let did = launch.directionID, !did.isEmpty, !position.isEmpty {
            pendingBindDirectionID = did
        } else if let did = launch.directionID, !did.isEmpty,
                  let v = selectedVersion, v.resolvedPosition.isEmpty {
            pendingBindDirectionID = did
            showBindSheet = true
        }
    }

    private func seatKey(for hint: String) -> String? {
        let h = hint.lowercased()
        if hint.contains("Ruth") || h.contains("hr") || hint.contains("初筛") { return "ruth" }
        if hint.contains("Vera") || h.contains("一面") || h.contains("测谎") { return "vera" }
        if hint.contains("Dean") || h.contains("二面") || h.contains("bar") { return "dean" }
        if hint.contains("Sterling") || h.contains("高管") || hint.contains("boss") { return "sterling" }
        return nil
    }

    private func applyBinding(_ row: HistoryDirectionRowBox) {
        let updated = VersionRow(id: row.id, created_at: selectedVersion?.created_at ?? "",
                                 full_text: selectedVersion?.full_text,
                                 position: row.position, direction_id: row.direction_id,
                                 source: selectedVersion?.source)
        versions = versions.map { $0.id == row.id ? updated : $0 }
        selectedVersion = updated
        position = row.position
        highlightPosition = false
        errorText = nil
        pendingBindDirectionID = row.direction_id
    }
}

// MARK: - v7.1 r25：绑定岗位/方向 sheet（IV-P0-02 修复卡）

struct HistoryDirectionRowBox: Codable {
    let id: String
    let position: String
    let direction_id: String
}

struct BindDirectionSheet: View {
    let version: InterviewHomeV5View.VersionRow?
    let initialDirectionID: String
    var onSaved: (HistoryDirectionRowBox) -> Void

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var directions: [DirectionListItem] = []
    @State private var selectedDirectionID = ""
    @State private var manualPosition = ""
    @State private var busy = false
    @State private var error: String?
    @State private var loaded = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    VStack(alignment: .leading, spacing: 5) {
                        Text(L10n("Bind role / direction"))
                            .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                            .accessibilityIdentifier("interview.bind.title")
                        Text(L10n("This resume was generated without a role. Bind one once to start a full interview; future versions carry it automatically."))
                            .font(PP.font(13)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        if let v = version {
                            Text(L10n("Version: {0}", v.label)).font(PP.font(13)).foregroundColor(PP.textLow)
                        }
                    }
                    .modifier(PP.cardBG())

                    if let error { Text(error).font(PP.font(13)).foregroundColor(PP.red) }

                    if !directions.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            Text(L10n("Choose an existing direction")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                            ForEach(directions) { d in
                                Button {
                                    selectedDirectionID = d.id
                                    if manualPosition.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                        manualPosition = d.title
                                    }
                                } label: {
                                    HStack(spacing: 10) {
                                        Image(systemName: selectedDirectionID == d.id ? "checkmark.circle.fill" : "circle")
                                            .foregroundColor(selectedDirectionID == d.id ? PP.accentText : PP.textLow)
                                        Text(d.title).font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                                        Spacer()
                                        if let n = d.version_count, n > 0 {
                                            Text(L10n("Version {0}", n)).font(PP.font(13)).foregroundColor(PP.textLow)
                                        }
                                    }
                                    .padding(10)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("interview.bind.direction.\(d.id)")
                            }
                        }
                        .modifier(PP.cardBG())
                    } else if loaded {
                        Text(L10n("No existing directions. Enter the target role manually."))
                            .font(PP.font(13)).foregroundColor(PP.textLow)
                    }

                    VStack(alignment: .leading, spacing: 6) {
                        Text(L10n("Target role (manual)")).font(PP.font(13)).foregroundColor(PP.textMid)
                        TextField(L10n("e.g. Backend Engineer / Product Manager"), text: $manualPosition)
                            .font(PP.font(14)).padding(11)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .accessibilityIdentifier("interview.bind.positionField")
                        Text(L10n("This role becomes the resume's direction snapshot; an active direction with the same name is linked automatically."))
                            .font(PP.font(13)).foregroundColor(PP.textLow)
                    }
                    .modifier(PP.cardBG())
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("Bind role / direction"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(busy ? L10n("Saving…") : L10n("Save")) { Task { await save() } }
                        .disabled(busy || (selectedDirectionID.isEmpty && manualPosition.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
                        .accessibilityIdentifier("interview.bind.save")
                }
            }
            .task { await loadDirections() }
        }
            }

    private func loadDirections() async {
        let r: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
        if case .ok(let box) = r { directions = box.directions }
        if !initialDirectionID.isEmpty, directions.contains(where: { $0.id == initialDirectionID }) {
            selectedDirectionID = initialDirectionID
            if let d = directions.first(where: { $0.id == initialDirectionID }) { manualPosition = d.title }
        } else if let p = version?.position, !p.isEmpty {
            manualPosition = p
            if let d = directions.first(where: { $0.title == p }) { selectedDirectionID = d.id }
        }
        loaded = true
    }

    private func save() async {
        guard let v = version else { error = L10n("No resume version selected"); return }
        let pos = manualPosition.trimmingCharacters(in: .whitespacesAndNewlines)
        busy = true
        defer { busy = false }
        var body: [String: Any] = [:]
        if !pos.isEmpty { body["position"] = pos }
        if !selectedDirectionID.isEmpty { body["direction_id"] = selectedDirectionID }
        let r: APIResult<HistoryDirectionRowBox> = await app.api.request(
            "PUT", "/api/resume/history/\(v.id)/direction", body: body)
        switch r {
        case .ok(let row):
            onSaved(row)
            dismiss()
        case .fail(let e):
            error = e.message
        }
    }
}

// MARK: 简易折线（场次得分趋势——P50-13 ⑥）

struct LineChartShape: Shape {
    let values: [Double]
    func path(in rect: CGRect) -> Path {
        var p = Path()
        guard values.count >= 2 else { return p }
        let maxV = max(values.max() ?? 100, 1)
        for (i, v) in values.enumerated() {
            let x = rect.width * CGFloat(i) / CGFloat(values.count - 1)
            let y = rect.height * (1 - CGFloat(v / maxV))
            if i == 0 { p.move(to: CGPoint(x: x, y: y)) } else { p.addLine(to: CGPoint(x: x, y: y)) }
        }
        return p
    }
}
