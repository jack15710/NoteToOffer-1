// ReviewFlowV71View.swift — v7.1 主简历链路：粘贴 → 清洗确认 → 评审（五席意见）→ 确认 → 模板 → 生成 → 结果。
import SwiftUI
import UIKit
import WebKit

/// r18 简历模式：中文简历 → 英文简历（报告中文）/ English resume（报告英文）。
/// 只影响本次评审的两个语言字段，不影响既有英文模式的数据/接口。
/// r52a：简历语言 = 报告语言 = 输出语言（不再有「中文输入→英文输出」）。
enum ResumeLanguage: String, CaseIterable, Identifiable {
    case en
    case zh

    var id: String { rawValue }
    var title: String { self == .en ? "English" : "中文" }
    var reportLanguage: String { rawValue }
    var resumeLanguage: String { rawValue }
    var isChinese: Bool { self == .zh }
    var hint: String {
        self == .zh
            ? L10n("Chinese resume in — review report and final resume are both in Chinese.")
            : L10n("English resume in — review report and final resume are both in English.")
    }
}

struct ReviewFlowV71View: View {
    /// 从首页「最近评审」进入时携带 review_id：加载已有评审（done→报告 / running→进度 / failed→错误）。
    /// 不传时保持原来的新流程；env `PP_V71_REVIEW_ID` 的 QA 直达路径不变。
    var initialReviewID: String? = nil
    /// r16：从「整理进简历」→ merge 预览 → 继续评审时带入已确认的 merge session（B001 已生成）。
    /// 只注入本次 P1；不自动生成简历、不扣生成配额。
    var initialMergeSessionID: String? = nil
    /// r16：整理时填的目标方向（预填主流程「目标岗位」，用户仍可改）。
    var prefillTargetRole: String? = nil
    /// r22：从岗位详情带 JD/公司/当前简历进来，用户仍可改。
    var prefillJD: String? = nil
    var prefillCompany: String? = nil
    var prefillResumeText: String? = nil
    /// r38：后端服务；默认普通线，学生线显式传 .student（普通调用方零改动）。
    var service: ReviewFlowService = .standard
    /// r40 QA：直达学生结果页（仅截图/验收；正常流程不传）。
    var initialRewriteID: String? = nil
    /// r118：快速对齐（kind=align）从岗位详情进来时，评审完成直接落在「确认修改」页——
    /// 这条链路不展示评审报告，只复用主流程的确认/生成页。
    var landOnConfirm: Bool = false

    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) private var showPaywall
    @EnvironmentObject var app: AppState
    // 0 输入 1 清洗 2 评审中 3 报告 4 确认 5 模板 6 结果
    @State private var step: ReviewStep = .input
    @State private var text = ""
    @State private var targetRole = ""
    @State private var company = ""
    @State private var jd = ""
    @State private var context = ""
    @State private var inputMode: ResumeLanguage = .en
    @State private var snapshot: V71Snapshot?
    @State private var review: V71Review?
    @State private var rewrite: V71Rewrite?
    @State private var reviewID = ""
    @State private var rewriteID = ""
    @State private var submissionID = ""
    @State private var error: String?
    @State private var busy = false
    @State private var pollTask: Task<Void, Never>?
    @State private var profileName = ""
    @State private var showGenerateConfirm = false
    // P0-B：模板选择（默认 ATS Classic；id 与服务端 3 模板一致，不再硬编码 student_01）
    @State private var selectedTemplateID = "t01"
    @State private var previewTemplate: V71TemplateInfo?
    // P0-A：402 时区分“生成墙”（只出标准三档）与普通会员页
    @State private var paywallRequired = false
    // P0-C：修改卡批准/跳过 + 事实问题回答
    @Environment(\.scenePhase) private var scenePhase
    @State private var answers: [String: String] = [:]
    /// r100：用户主动「弃用」的 AI 建议（默认全不弃用 = 全部采用）
    @State private var discardedSuggestions: Set<String> = []
    @State private var approved: Set<String> = []
    // P0-D：每席完整意见展开
    @State private var expandedExperts: Set<String> = []
    @State private var generateQuota: V71GenerateQuota?
    // r66：首页移除额度提醒后，评审开始页首屏显示本月剩余评审次数（现有 /api/home/status）。
    @State private var reviewQuotaLine: String?
    // r16：数字 warning 的 inline 修改（无模型编辑；成功后原地刷新 full_text/warnings）
    @State private var editingWarning: V71NumberWarning?
    @State private var editValue = ""
    @State private var editBusy = false
    @State private var editNote: String?
    @State private var numberEditNote: String?
    // 追加 2：一键 B001 merge 预览/确认（标准会员；确认后才传给 /reviews）
    @State private var mergeSession: V71MergeSession?
    @State private var mergePreview: V71MergeSession?
    @State private var showMergeConfirm = false
    @State private var mergeBusy = false
    @State private var mergeError: String?
    // r18b：结果页只显示「新版本 vN」，不展示内部 ver_... ID（版本数来自 /api/resume/history）。
    @State private var versionCount: Int?
    // r45e：投递版 1+1（独立权益 tailor；只读 master，不写 rewrite/history）。
    @State private var tailor: V71Tailor?
    @State private var tailorJD = ""
    @State private var tailorCompany = ""
    @State private var tailorPosition = ""
    @State private var tailorStarting = false
    @State private var tailorError: String?
    @State private var tailorNote: String?
    @State private var tailorPollTask: Task<Void, Never>?
    @State private var qaTailorStarted = false
    // r45e：结果页模板名（服务端 20 个模板；t01…t20 用于投递版导出）。
    // r63：补齐 JD 关键词缺口（报告之后、确认之前）。默认全部采用，只允许改措辞/补经历。
    @State private var noEvidenceMaterials: [String: String] = [:]
    /// r101：项目锚点关键词（term → 草稿文本 / 是否弃用）
    @State private var keywordDrafts: [String: String] = [:]
    @State private var keywordDiscarded: Set<String> = []
    /// r102：用户为每个关键词选的项目单元 ID（"__none__" = 简历里没有的项目）
    @State private var keywordProjectID: [String: String] = [:]
    /// r103：换项目后自动改名的结果提示
    @State private var keywordProjectNote: [String: String] = [:]
    /// r108：草稿默认展示（建议数字标红），点「编辑」才切换为纯文本编辑器
    @State private var keywordEditing: Set<String> = []
    // r110：1+1（ATS / 打印）——模板用**导出模板**（t01…t20），预览用同源 PDF。
    @State private var exportTemplates: [V71TemplateInfo] = [
        V71TemplateInfo(id: "t01", name: "哈佛经典", name_en: "Harvard Classic", category: "ATS", ats_safe: true),
        V71TemplateInfo(id: "t07", name: "编辑杂志", name_en: "Editorial", category: "Modern", ats_safe: true),
    ]
    @State private var atsTemplateID = "t01"
    @State private var printTemplateID = "executive_sidebar"
    @StateObject private var atsPDF = ResumePDFLoader()
    // 打印版走 WKWebView 的 HTML 版式（侧栏/时间线等），预览与导出一致。
    @State private var printWebView = WKWebView(frame: .zero)
    @State private var printLoading = true
    @State private var visualTemplates: [VisualTemplateInfo] = VisualTemplateCatalog.all
    @State private var showPrintPreview = false
    @State private var previewExporting = false
    @State private var previewShare: V71ShareItem?
    @State private var previewError: String?
    @State private var gapStatements: [String: String] = [:]
    @State private var gapMaterials: [String: String] = [:]
    /// 后端补句是异步的（review 先 done，keyword_gap_status=pending）：pending 时每 5s 轮询。
    @State private var gapPollTask: Task<Void, Never>?
    @State private var expandedGapTerms: Set<String> = []
    @State private var gapsSaving = false
    @State private var gapsSaveError: String?
    @State private var resultTemplates: [V71TemplateInfo] = []
    @State private var showTemplateChooser = false
    @State private var persistedTemplateID = ""
    @State private var templateReady = false
    // r38 学生 v2：独立额度/生成扣次/退款提示；普通线不生效。
    @State private var studentQuota: StudentV2QuotaBox?
    @State private var studentGenerateCharged = false
    @State private var studentQuotaBlocked = false
    @State private var showStudentUpgrade = false
    // r43a（P0）：错误条内联化 + 自动滚到可见；轮询连续失败 3 次转可见网络错误。
    @State private var errorNeedsUpgrade = false
    @State private var pollFailStreak = 0
    @State private var pollNetworkError = false
    // r43a（P0）：禁用原因可点 → 聚焦到对应输入框。
    @FocusState private var focusedField: InputField?
    private enum InputField: Hashable { case resumeText, targetRole, company, jd, context, profileName }
    // r43b：解析结果 / 圆桌视图 / 相似确认 / 草稿 / 幂等键
    @State private var parseResult: V71ParseBox?
    @State private var roundtableView: V71RoundtableViewBox?
    @State private var showSimilarSheet = false
    @State private var similarInfo: V71SimilarInfo?
    @State private var similarMessage: String?
    @State private var idempotencyKey = UUID().uuidString
    @State private var draftDetected = false
    @State private var draftAvailable = false
    @State private var draftTask: Task<Void, Never>?
    @State private var expandedSeats = false
    // r45b（A）：确认卡——编辑措辞（写 userText）+ 关联问题内联回答 + 拦截提示 + 不可用折叠区
    @State private var userText: [String: String] = [:]
    @State private var editingRevisionID: String?
    @State private var revisionDraft = ""
    @State private var opNotice: String?
    // r53：已保存版本（作为评审输入）
    @State private var savedVersions: [V71HistoryVersion] = []
    @State private var usingSavedVersionLabel: String?
    @State private var scrollTarget: String?
    // r63：从已保存的 brag 素材（source='brag_digest'）导入到 candidate_context
    @State private var bragImportNote: String?
    // r46a：P2 生成失败/超时（不假装成功）
    @State private var rewriteFailed = false
    @State private var rewriteTimedOut = false
    @FocusState private var focusedQuestionID: String?
    // r45b（B）：个人信息（全部可选，解析预填，保存走 /api/resume/profile）
    @State private var pEmail = ""
    @State private var pPhone = ""
    @State private var pCity = ""
    @State private var pState = ""
    @State private var pLinkedIn = ""
    @State private var pGitHub = ""
    @State private var pWorkAuth = ""
    @State private var profileSaveNote: String?
    @State private var profileSaving = false
    @State private var revealCount = 0
    @State private var seatRevealTask: Task<Void, Never>?
    @State private var roundtableStartedAt: Date?
    @State private var roundtableElapsed = 0
    @State private var roundtablePulse = false
    // r119：方向门禁——评审前必须先确定一个明确方向（主流程 / 学生流程共用同一个 sheet）。
    // 已校验过的原文 → 标准化岗位名 缓存：相似确认重发 / 失败重试时不再重复调模型。
    @State private var directionGate: DirectionGateRequest?
    @State private var directionGateConfirmSimilar = false
    @State private var resolvedDirectionRaw = ""
    @State private var resolvedDirectionTitle = ""
    static let errorAnchorID = "v71.flow.error"
    /// r45e：t01…t20 的本地中英文名（templates.json；英文界面不能显示中文 name）。
    private static let templateSpecs: [TemplateSpec] = TemplateSpec.loadAll()
    private var isStudent: Bool { service == .student }

    /// v3：简历语言自动判断——中文字符占比 ≥30% → 中文，否则英文。
    private var detectedLanguage: ResumeLanguage {
        cjkRatio(text) >= 0.30 ? .zh : .en
    }

    /// r46c：报告语言以「已加载评审」的真实字段为准（续看/QA 直达时 inputMode 默认是英文，
    /// 直接读 inputMode 会把中文报告显示成英文提示）。
    private var effectiveReportLanguage: String {
        if let rl = review?.report_language, !rl.isEmpty { return rl }
        return detectedLanguage.reportLanguage
    }



    /// r43b：8 步合并动线（贴入即解析 → P1 → 圆桌 → 报告 → 确认 → 生成 → 结果）。
    enum ReviewStep: Int, CaseIterable {
        case input = 0        // 贴入/上传 + 目标岗位 + JD
        case parse = 1        // 解析结果（模块 + 行号 + 可编辑原文）
        case roundtable = 2   // 评审中：五席入座/进度
        case seats = 3        // 圆桌意见：逐席揭示
        case report = 4       // 完整报告
        case keywordGaps = 5  // r63：补齐 JD 关键词缺口（报告 → 缺口 → 确认）
        case confirm = 6      // 勾选修改 + 回答
        case generate = 7     // 模板/生成
        case result = 8       // 完整简历（内容 + 两套模板）
        case preview = 9      // r109：A4 预览（ATS / 打印）+ 导出打印
    }

    var body: some View {
        ZStack {
            PP.bg.ignoresSafeArea()
            // r43a：错误条不再钉在滚动区顶部（长页会被屏幕裁掉——旧版“点了没反应”假象）。
            // 错误条移入各步 CTA 上方，并在 error 变化时自动滚到可见。
            flowScroll
        }
        .navigationTitle(isStudent ? L10n("Student resume review") : L10n("Master resume review"))
        .navigationBarTitleDisplayMode(.inline)
        // 关键页面限制 Dynamic Type 上限（超大字号不截断固定字阶标题/CTA）。
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .ppKeyboardDone()
        .onDisappear { pollTask?.cancel(); draftTask?.cancel(); seatRevealTask?.cancel(); tailorPollTask?.cancel(); gapPollTask?.cancel() }
        .onAppear {
            // r107：回到评审中页面时恢复轮询（旧实现只在开始那一刻启动，切走/后台回来就再也不动了）。
            if step == .roundtable { pollReview() }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active, step == .roundtable { pollReview() }
        }
        // r43b：Step0/1 输入变化 → 防抖 1s 落草稿（离开重进可恢复；24h 有效）。
        .onChange(of: text) { _, _ in
            inputMode = detectedLanguage
            onDraftInputChanged()
        }
        .onChange(of: targetRole) { _, _ in onDraftInputChanged() }
        .onChange(of: company) { _, _ in onDraftInputChanged() }
        .onChange(of: jd) { _, _ in onDraftInputChanged() }
        .sheet(item: $previewTemplate) { t in
            V71TemplatePreviewSheet(template: t)
        }
        // r43b：相似简历二次确认（取消留在 Step1、不扣额；确认用同一个 idempotency_key 重发）。
        .sheet(isPresented: $showSimilarSheet) { similarSheet }
        // r119：方向门禁 sheet（不可取消）——选定方向 / 重新描述通过后才会真正创建评审。
        .sheet(item: $directionGate) { req in
            DirectionGateSheet(request: req) { title in
                directionGate = nil
                resolvedDirectionRaw = req.rawText
                resolvedDirectionTitle = title
                startReviewRun(role: title, confirmSimilar: directionGateConfirmSimilar)
            }
        }
        .sheet(item: $editingWarning) { w in
            numberEditSheet(w)
        }
        .sheet(isPresented: $showStudentUpgrade) {
            StudentUpgradeView()
        }
        .sheet(isPresented: $showMergeConfirm) {
            if let ms = mergePreview {
                V71MergeConfirmSheet(session: ms) {
                    mergeSession = ms
                    mergePreview = nil
                    showMergeConfirm = false
                } onCancel: {
                    mergePreview = nil
                    showMergeConfirm = false
                }
            }
        }
        .alert(L10n("Generating uses 1 generation credit."), isPresented: $showGenerateConfirm) {
            Button(L10n("Cancel"), role: .cancel) {}
            Button(L10n("Continue")) { generate() }
        } message: {
            Text(L10n("Retrying the same submission, retrying after a failure, or switching templates won't charge again. A failed generation is refunded automatically."))
        }
        .task { await bootstrap() }
        .task { await loadReviewQuotaHint() }
        .task {
            guard ProcessInfo.processInfo.environment["PP_QA_FOCUS_INPUT"] == "1" else { return }
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            if step == .input { focusedField = .resumeText }
        }

    }

    /// r52a：把 onChange 闭包里的复合条件抽出来（否则 Swift 类型检查超时）。
    private func onDraftInputChanged() {
        if step == .input || step == .parse { saveDraftDebounced() }
    }

    /// r52a：把巨大的 body 拆出一层（否则 Swift 类型检查超时）。
    private var flowScroll: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    header
                    switch step {
                    case .input: AnyView(inputStep)
                    case .parse: AnyView(parseStep)
                    case .roundtable: AnyView(roundtableStep)
                    case .seats: AnyView(seatsStep)
                    case .report: AnyView(reportStep)
                    case .keywordGaps: AnyView(keywordGapsStep.onAppear {
                        prefillKeywordDrafts(review?.no_evidence_terms ?? [])
                    })
                    case .confirm: AnyView(confirmStep.onAppear {
                        prefillSuggestedAnswers()
                        if nameGate != nil, nameFixInput.isEmpty { nameFixInput = profileName }
                    })
                    case .generate: AnyView(templateStep)
                    case .result: AnyView(resultStep.task { await loadExportTemplates(); await loadVisualTemplates() })
                    case .preview: AnyView(previewStep)
                    }
                }.padding(18)
                    // 底部 Tab 安全区：报告/结果最后一块可完整滚出 Tab 上方。
                    .padding(.bottom, 90)
            }
            .id(step)   // 每一步从顶部开始（确认页滚到底提交后，模板页不再继承旧偏移）
            .scrollDismissesKeyboard(.interactively)
            .onChange(of: scrollTarget) { _, target in
                guard let target else { return }
                withAnimation(.easeInOut(duration: 0.3)) { proxy.scrollTo(target, anchor: .top) }
            }
            .onChange(of: error) { _, newValue in
                guard newValue?.isEmpty == false else { return }
                withAnimation(.easeInOut(duration: 0.25)) {
                    proxy.scrollTo(Self.errorAnchorID, anchor: .center)
                }
            }
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(isStudent
                 ? (effectiveReportLanguage == "zh"
                    ? L10n("Student resume review · report in Chinese · final resume in English")
                    : L10n("Student resume review · report and final resume in English"))
                 : L10n("Your first full report is free"))
                .font(.system(size: 12)).foregroundColor(PP.textMid)
            switch step {
            case .input: Text(L10n("Upload or paste your resume")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .parse: Text(L10n("Check the parsed modules")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .roundtable: Text(review?.status == "failed" ? L10n("Review not completed") : (isStudent ? L10n("Student review is running") : L10n("Five reviewers are reading"))).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .seats: Text(L10n("Roundtable opinions")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .report: Text(L10n("Review report")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .keywordGaps: Text(L10n("No-evidence keywords")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .confirm: Text(L10n("Confirm edits")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .generate: Text(isStudent ? L10n("Generate student resume") : L10n("Choose a template")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .result: Text(L10n("Full resume")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            case .preview: Text(L10n("Preview & export")).font(.system(size: 22, weight: .bold)).foregroundColor(PP.textHi)
            }
        }
    }

    // MARK: - 0 输入

    /// r66：评审开始前的一行额度提示（数据来自现有 /api/home/status，不新增接口）。
    @MainActor
    private func loadReviewQuotaHint() async {
        guard !isStudent else { return }
        let r: APIResult<V71HomeStatus> = await app.api.request("GET", "/api/home/status",
                                                                timeout: 6, lane: .optional)
        guard case .ok(let s) = r else { return }
        guard let remaining = s.review_remaining ?? s.review_quota?.remaining else { return }
        if remaining <= 0 {
            reviewQuotaLine = L10n("No reviews left this month · Resets on the 1st")
        } else if remaining == 1 {
            reviewQuotaLine = L10n("1 review left this month")
        } else {
            reviewQuotaLine = L10n("{0} reviews left this month", remaining)
        }
    }

    @ViewBuilder
    private var reviewQuotaHint: some View {
        if let line = reviewQuotaLine {
            let exhausted = line == L10n("No reviews left this month · Resets on the 1st")
            HStack(spacing: 6) {
                Image(systemName: "info.circle")
                    .font(.system(size: 12))
                    .foregroundColor(exhausted ? PP.yellow : PP.textLow)
                Text(line)
                    .font(.system(size: 13))
                    .foregroundColor(exhausted ? PP.yellow : PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            .accessibilityIdentifier("review.quota")
        }
    }

    /// r52a：把巨大的 .task 闭包抽成方法（否则 Swift 类型检查超时）。
    @MainActor
    private func bootstrap() async {

                await app.loadPaywall()
                // r45b：个人信息回填——GET profile 的 email/phone/work_authorization（重进页面也能看到保存值）。
                // r126：学生评审不依赖简历档案字段（姓名/邮箱/电话/工作身份），学生线不再读取 profile。
                if !isStudent, case .ok(let pr) = await V71API.shared.profile() {
                    if profileName.isEmpty { profileName = pr.name }
                    if pEmail.isEmpty { pEmail = pr.email }
                    if pPhone.isEmpty { pPhone = pr.phone }
                    if pWorkAuth.isEmpty { pWorkAuth = pr.work_authorization }
                    // r63：City/State 都回填，避免「Save personal info」把 location 的州名裁掉。
                    let locParts = pr.location.split(separator: ",")
                        .map { String($0).trimmingCharacters(in: .whitespaces) }
                    if pCity.isEmpty, let city = locParts.first { pCity = city }
                    if pState.isEmpty, locParts.count > 1 { pState = locParts[1] }
                    // r63：LinkedIn/GitHub 也从 profile.links 回填——否则「Save personal info」
                    // 时页面为空会把已保存的链接删掉（read-modify-write 必须先把现状显示出来）。
                    // 只回填「账号主页」形态：github.com/<user>、linkedin.com/in/<user>；
                    // github.com/<user>/<repo> 等项目链接不会被误选，也不会在保存时被删。
                    if pLinkedIn.isEmpty, let url = profileAccountHomeURL(in: pr.links, kind: .linkedin) {
                        pLinkedIn = url
                    }
                    if pGitHub.isEmpty, let url = profileAccountHomeURL(in: pr.links, kind: .github) {
                        pGitHub = url
                    }
                }
                // r43b / r66-v3：进入只探测 24h 内是否有草稿；不自动填文本，用户点「恢复」才填。
                detectDraftIfNeeded()
                let historyResult = isStudent
                    ? await StudentResumeV2API.shared.history()
                    : await V71API.shared.history()
                if case .ok(let box) = historyResult {
                    savedVersions = (box.versions ?? []).filter { ($0.full_text ?? "").isEmpty == false }
                }
                if isStudent {
                    await loadStudentQuota()
                    if let tr = prefillTargetRole, !tr.isEmpty, targetRole.isEmpty { targetRole = tr }
                }
                // r18 QA：PP_V71_INPUT=1 直接停在输入页；可选预填模式/文本/岗位（仅截图/验收用）。
                let env = ProcessInfo.processInfo.environment
                if let mode = env["PP_V71_MODE"], mode == "en" { inputMode = .en }
                if let t = env["PP_V71_PREFILL_TEXT"], text.isEmpty { text = t }
                if let tr = env["PP_V71_PREFILL_ROLE"], targetRole.isEmpty { targetRole = tr }
                if let jd0 = prefillJD, !jd0.isEmpty, jd.isEmpty { jd = jd0 }
                if let co = prefillCompany, !co.isEmpty, company.isEmpty { company = co }
                if let rt = prefillResumeText, !rt.isEmpty, text.isEmpty { text = rt }
                // r45b QA（仅 env）：注入一份 parse 结果直接进 Step1（不依赖真实 parse 网络）。
                if env["PP_V71_QA_PARSE_FIXTURE"] == "1", parseResult == nil {
                    let units = [
                        V71ParseUnit(id: "R001", seq: 1, section: "summary", kind: "heading", text: "# SUMMARY", parent_id: nil, source_start_line: nil, source_end_line: nil),
                        V71ParseUnit(id: "R002", seq: 2, section: "summary", kind: "summary", text: "Backend engineer with 8 years building payments and platform services.", parent_id: nil, source_start_line: 3, source_end_line: 3),
                        V71ParseUnit(id: "R003", seq: 3, section: "experience", kind: "heading", text: "# EXPERIENCE", parent_id: nil, source_start_line: nil, source_end_line: nil),
                        V71ParseUnit(id: "R004", seq: 4, section: "experience", kind: "entry_heading", text: "Stripe — Senior Backend Engineer (2021-03 - present)", parent_id: nil, source_start_line: 6, source_end_line: 6),
                        V71ParseUnit(id: "R005", seq: 5, section: "experience", kind: "bullet", text: "Led a 12-person platform team; cut p95 latency 38%.", parent_id: "R004", source_start_line: 7, source_end_line: 7),
                        V71ParseUnit(id: "R006", seq: 6, section: "experience", kind: "bullet", text: "Shipped multi-region billing used by 2.4M accounts.", parent_id: "R004", source_start_line: 8, source_end_line: 8)
                    ]
                    let contact = V71ParseContact(
                        full_name: "Alex Chen", name_en: "Alex Chen", headline: "Senior Backend Engineer",
                        email: "alex.chen@example.com", phone: "+1 415 555 0100",
                        location: V71ParseLocation(city: "San Francisco", state: "CA", country: "US"),
                        links: [V71ParseLink(type: "linkedin", url: "linkedin.com/in/alexchen", label: "LinkedIn"),
                                V71ParseLink(type: "github", url: "github.com/alexchen", label: "GitHub")],
                        work_authorization: V71ParseWorkAuth(status: "f1_opt", requires_sponsorship: false, note: ""))
                    parseResult = V71ParseBox(snapshot_id: "snap_qa_fixture", parse: V71ParseDoc(
                        schema_version: "us_resume_1.0", language: "en", contact: contact, warnings: [], completeness: nil),
                        units: units, display: nil, warnings: [], fallback: false,
                        parse_version: "us_resume_1.0", prompt_version: nil, reused: false)
                    profileName = "Alex Chen"
                    pEmail = "alex.chen@example.com"; pPhone = "+1 415 555 0100"
                    pCity = "San Francisco"; pState = "CA"
                    pLinkedIn = "linkedin.com/in/alexchen"; pGitHub = "github.com/alexchen"
                    pWorkAuth = "f1_opt"
                    step = .parse
                    return
                }
                // r43b QA（仅 DEBUG + 环境变量，正常导航不受影响）：自动走 parse/review 供逐屏截图。
                #if DEBUG
                let qaParse = env["PP_V71_QA_PARSE"] == "1"
                let qaReview = env["PP_V71_QA_AUTOREVIEW"] == "1"
                if (qaParse || qaReview), !text.isEmpty, parseResult == nil {
                    if targetRole.isEmpty { targetRole = env["PP_V71_PREFILL_ROLE"] ?? "Senior Backend Engineer" }
                    parseResume()
                    if qaReview {
                        for _ in 0..<90 {
                            try? await Task.sleep(nanoseconds: 1_000_000_000)
                            if parseResult != nil { break }
                        }
                        if parseResult != nil, reviewID.isEmpty { startReview(confirmSimilar: true) }
                    }
                    return
                }
                #endif
                // r16：从「整理进简历」进来时带入已确认的 merge session（只注入 P1，不自动写）。
                if let msid = initialMergeSessionID, !msid.isEmpty, mergeSession == nil {
                    if let tr = prefillTargetRole, !tr.isEmpty, targetRole.isEmpty { targetRole = tr }
                    if case .ok(let box) = await V71API.shared.mergeSession(id: msid) {
                        mergeSession = box.merge_session
                    }
                }
                // r12 QA：PP_V71_REWRITE_ID 直达结果页（导出/换模板面板截图用；不影响正常导航）。
                let envWid = initialRewriteID ?? ProcessInfo.processInfo.environment["PP_V71_REWRITE_ID"] ?? ""
                if !envWid.isEmpty, rewriteID.isEmpty {
                    rewriteID = envWid
                    step = .result
                    let rw: APIResult<V71Rewrite> = isStudent
                        ? await StudentResumeV2API.shared.rewrite(id: envWid)
                        : await V71API.shared.rewrite(id: envWid)
                    if case .ok(let value) = rw { rewrite = value }
                    #if DEBUG
                    // r109 QA：直达 A4 预览页（ATS / 打印双预览截图用）。
                    if ProcessInfo.processInfo.environment["PP_V71_QA_STEP"] == "preview" { step = .preview }
                    #endif
                    return
                }
                // r61 QA（仅 DEBUG + env）：强制停在输入页并清掉「上次评审」记忆。
                // 否则 PP_V71_INPUT 会被 pp.debug_review_id 带飞到报告/圆桌页，UI 验收不稳定。
                #if DEBUG
                if env["PP_V71_FORCE_INPUT"] == "1" {
                    V71LocalState.clearLastReviewID()
                    step = .input
                    return
                }
                #endif
                let envRid = initialReviewID ?? ProcessInfo.processInfo.environment["PP_V71_REVIEW_ID"] ?? UserDefaults.standard.string(forKey: "pp.debug_review_id") ?? ""
                guard !envRid.isEmpty, reviewID.isEmpty else { return }
                let rid = envRid
                reviewID = rid
                V71LocalState.setLastReviewID(rid)
                for _ in 0..<8 {
                    let r: APIResult<V71Review> = isStudent
                        ? await StudentResumeV2API.shared.review(id: rid)
                        : await V71API.shared.review(id: rid)
                    if case .ok(let rev) = r {
                        review = rev
                        #if DEBUG
                        if ProcessInfo.processInfo.environment["PP_V71_QA_NO_EVIDENCE"] == "1",
                           (review?.no_evidence_terms ?? []).isEmpty {
                            review?.no_evidence_terms = ["Kubernetes", "REST APIs", "Terraform"]
                        }
                        #endif
                        profileName = rev.profile?.name ?? ""
                        // r63 (#1)：续看已有评审时按评审的真实简历语言恢复语言选择，
                        // 否则中文评审会被默认 en 的姓名门禁误拦（同类英文假设）。
                        if let rl = rev.resume_language, rl == "zh" {
                            inputMode = .zh
                        } else if let rl = rev.resume_language, rl == "en" {
                            inputMode = .en
                        }
                        if rev.status == "done" {
                            // r118：快速对齐只在主流程确认页收口，不进圆桌/报告。
                            if landOnConfirm {
                                step = .confirm
                            } else {
                                // r43b QA（仅 env）：PP_V71_QA_STEP=seats|confirm 直接落到对应步做截图；
                                // 正常路径仍然是 done → 拉 roundtable-view → seats（取不到退回 report）。
                                switch env["PP_V71_QA_STEP"] ?? "" {
                                case "confirm":
                                    step = .confirm
                                    applyQAFillBlocked(rev)
                                case "report": step = .report
                                case "keywordGaps": proceedAfterReport()
                                default: await loadSeatsAndGo()
                                }
                            }
                        } else if rev.status == "failed" {
                            if let err = rev.error, !err.isEmpty {
                                error = err
                            } else {
                                error = L10n("Your last review failed. Return to Home to start a new one.")
                            }
                            step = .roundtable
                        } else {
                            step = .roundtable
                            pollReview()
                        }
                        return
                    }
                    if case .fail(let e) = r { error = L10n("Couldn't load the review: {0} {1}", e.code, e.message) }
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                }
        
    }

    /// 可当作简历正文使用的版本（brag 素材只能进 context，不能当 resume text）。
    private var resumeTextVersions: [V71HistoryVersion] {
        savedVersions.filter { $0.source != "brag_digest" }
    }

    /// r53：从已保存版本选一段文本作为本次评审输入（不新建 history，直到 P2/变体生成）。
    private var savedVersionPicker: some View {
        VStack(alignment: .leading, spacing: 4) {
            Menu {
                if resumeTextVersions.isEmpty {
                    Text(L10n("No saved versions with text yet"))
                }
                ForEach(resumeTextVersions) { v in
                    Button(versionLabel(v)) { useSavedVersion(v) }
                }
            } label: {
                HStack {
                    Image(systemName: "clock.arrow.circlepath").font(.system(size: 12))
                    Text(L10n("Choose from saved versions"))
                        .font(.system(size: 13, weight: .semibold))
                    Spacer()
                    Image(systemName: "chevron.down").font(.system(size: 10, weight: .semibold))
                }
                .foregroundColor(PP.accentText)
                .padding(.horizontal, 12).frame(height: 42)
                .background(PP.accent.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 10)))
            }
            .accessibilityIdentifier("v71.input.savedversions")
            if let using = usingSavedVersionLabel {
                Text(L10n("Using saved version: {0}", using))
                    .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.green)
                    .accessibilityIdentifier("v71.input.usingversion")
            }
        }
    }

    private func versionLabel(_ v: V71HistoryVersion) -> String {
        let date = String(v.created_at.prefix(10))
        let src: String = {
            switch v.source {
            case "variant": return L10n("Variant")
            case "master", "resume_1", "resume_2": return L10n("Master")
            default: return v.source
            }
        }()
        var parts = [date, src]
        if let m = v.variant_mode, !m.isEmpty { parts.append(m == "standard" ? L10n("standard") : L10n("light")) }
        if let pos = v.position, !pos.isEmpty { parts.append(pos) }
        if v.is_master == true || v.is_current == true { parts.append(L10n("master")) }
        return parts.joined(separator: " · ")
    }

    private func useSavedVersion(_ v: V71HistoryVersion) {
        guard let full = v.full_text, !full.isEmpty else { return }
        text = full
        parseResult = nil
        selectedTemplateID = "t01"
        error = nil
        usingSavedVersionLabel = versionLabel(v)
        // 语言：按整篇正文自动判断（≥30% 中文 → 中文，否则英文）。
        inputMode = detectedLanguage
    }

    // MARK: - r63 从已保存 brag 素材导入（写入 candidate_context，不新建评审）

    /// 已保存的 brag 方向版本（服务端 resume_history.source='brag_digest'）。
    /// bootstrap 已加载 resume/history，这里只过滤，不额外请求。
    private var bragMaterialVersions: [V71HistoryVersion] {
        guard !isStudent else { return [] }
        return savedVersions.filter { $0.source == "brag_digest" && !($0.full_text ?? "").isEmpty }
    }

    private func bragVersionTitle(_ v: V71HistoryVersion) -> String {
        let pos = (v.position ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return pos.isEmpty ? L10n("Saved brag materials") : pos
    }

    /// 用户选中一条已保存素材：把全文写进「你的偏好」(candidate_context)。
    /// 已填内容不覆盖——非空时追加，并加一行分隔说明（语言跟随 inputMode）。
    private func importBragMaterial(_ v: V71HistoryVersion) {
        guard let body = v.full_text?.trimmingCharacters(in: .whitespacesAndNewlines), !body.isEmpty else { return }
        if context.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            context = body
        } else {
            let separator = inputMode == .zh
                ? "—— 以下为已保存的成果素材 ——"
                : "--- Imported from saved brag materials ---"
            context = context + "\n\n" + separator + "\n" + body
        }
        bragImportNote = inputMode == .zh ? "已追加到「你的偏好」" : "Added to your preferences"
    }

    private var bragMaterialsImportCard: some View {
        let versions = bragMaterialVersions
        return Group {
            if !versions.isEmpty {
                V71Card {
                    Text(inputMode == .zh ? "从已保存素材导入" : "Import saved brag materials")
                        .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                    Text(inputMode == .zh
                         ? "把整理好的成果追加到「你的偏好」，只用于本次评审；不会新建评审，也不会覆盖你已填内容。"
                         : "Appends organized brag materials to your preferences for this review only. It never starts a review or overwrites what you've written.")
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    ForEach(versions) { v in
                        Button { importBragMaterial(v) } label: {
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: "square.and.arrow.down")
                                    .font(.system(size: 12)).foregroundColor(PP.accentText)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(bragVersionTitle(v))
                                        .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                                        .lineLimit(1)
                                    Text("\(String(v.created_at.prefix(10))) · \(L10n("{0} characters", (v.full_text ?? "").count))")
                                        .font(.system(size: 10)).foregroundColor(PP.textLow)
                                }
                                Spacer(minLength: 0)
                                Text(L10n("Import"))
                                    .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                            }
                            .padding(9).frame(maxWidth: .infinity, alignment: .leading)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("v71.input.bragimport.\(v.id)")
                    }
                    if let note = bragImportNote {
                        Text(note).font(.system(size: 11, weight: .semibold)).foregroundColor(PP.green)
                            .accessibilityIdentifier("v71.input.bragimport.note")
                    }
                }
            }
        }
    }

    private var inputStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            reviewQuotaHint
            if draftAvailable {
                Button { restoreDraft() } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "clock.arrow.circlepath")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundColor(PP.accentText)
                        Text(L10n("Last draft available · Restore"))
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundColor(PP.accentText)
                            .lineLimit(1)
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 10)
                    .frame(height: 30)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 9)))
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("v71.draft.restore")
            }
            savedVersionPicker
            field(L10n("Resume text (paste)"), text: $text, height: 220,
                  placeholder: inputMode == .zh
                    ? L10n("Paste your resume here. Photos, gender, date of birth, marital status and political affiliation are removed automatically.")
                    : L10n("Paste the full resume here; if PDF parsing fails, paste the text"),
                  focus: .resumeText)
            if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                HStack(spacing: 6) {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(PP.green)
                    Text(L10n("Detected {0} resume — review and output will use that language.",
                              detectedLanguage == .zh ? L10n("Chinese") : L10n("English")))
                        .font(.system(size: 11))
                        .foregroundColor(PP.textMid)
                        .lineLimit(1)
                        .minimumScaleFactor(0.75)
                }
                .accessibilityIdentifier("v71.input.language.detected")
            }
            if isStudent, let q = studentQuota?.review {
                Text(L10n("Student review credits: {0}/{1} left", q.remaining, q.limit))
                    .font(.system(size: 11)).foregroundColor(PP.textMid)
                    .accessibilityIdentifier("student.quota.review")
            }
            field(L10n("Target role *"), text: $targetRole, height: 44, focus: .targetRole)
            field(L10n("Company (optional)"), text: $company, height: 44, focus: .company)
            field(L10n("JD (optional; without it we review against the role's general benchmark)"), text: $jd, height: 120, focus: .jd)
            if !isStudent {
                field(L10n("Your preferences (optional)"), text: $context, height: 80, focus: .context)
                bragMaterialsImportCard
                mergeCard
            }
            // r43a（P0）：禁用原因常显 + 可点聚焦——不再“彩色按钮点不动”。
            snapshotGateHints
            errorInline
            // r43b：「继续」= 贴入即解析（POST /api/resume/parse）。不再单独建快照。
            Button { parseResume() } label: { PPPrimaryButton(title: busy ? L10n("Parsing…") : L10n("Continue to parse")) }
                .buttonStyle(PPPrimaryButtonStyle())
                .disabled(busy || !snapshotGatePassed)
            Text(L10n("Paste and continue: the resume is parsed into modules with line numbers. No credit is used until the review starts."))
                .font(.system(size: 11)).foregroundColor(PP.textLow)
        }
    }

    // MARK: - r43a 禁用原因 / 内联错误条（各步 CTA 上方）

    /// r52a：CJK 字符占比（用于输出语言校验）。
    private func cjkRatio(_ s: String) -> Double {
        let scalars = s.unicodeScalars
        guard !scalars.isEmpty else { return 0 }
        let cjk = scalars.filter { (0x4E00...0x9FFF).contains($0.value) || (0x3400...0x4DBF).contains($0.value) }.count
        return Double(cjk) / Double(scalars.count)
    }

    /// 「建快照」门禁：简历 ≥50 字 + 目标岗位非空（与服务端 request 校验同源，不放宽）。
    private var snapshotGatePassed: Bool {
        text.trimmingCharacters(in: .whitespacesAndNewlines).count >= 50
            && !targetRole.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    @ViewBuilder private var snapshotGateHints: some View {
        let chars = text.trimmingCharacters(in: .whitespacesAndNewlines).count
        let needRole = targetRole.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let hasInput = chars > 0 || !needRole
        // 空白态不显示任何校验/门禁提示；用户开始输入后才提示还差什么。
        if hasInput && (chars < 50 || needRole) {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Before we can clean and structure it:"))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
                if chars < 50 {
                    gateRow(L10n("Paste at least {0} characters (currently {1}).", 50, chars), field: .resumeText)
                }
                if needRole {
                    gateRow(L10n("Add a target role — it drives the whole review."), field: .targetRole)
                }
            }
            .accessibilityIdentifier("v71.gate.input")
        }
    }

    /// r63 (#1)：姓名门禁——中文简历只要求非空；英文简历才要求英文/拼音。
    private var nameGate: V71NameGateIssue? {
        // r126：学生评审不再依赖档案字段，姓名缺失也不拦「开始评审」（姓名可解析预填/后续确认页补齐）。
        guard !isStudent else { return nil }
        // r105：已有评审时以「该评审实际的简历语言」为准。
        // 旧实现用本地 detectedLanguage，中文评审被误判成 en 时会被英文名门禁卡死。
        let lang = (review?.resume_language?.isEmpty == false ? review?.resume_language : nil)
            ?? detectedLanguage.resumeLanguage
        return nameGateIssue(name: profileName, resumeLanguage: lang, isStudent: isStudent)
    }

    /// 「开始评审」门禁：按目标简历语言给提示（中文模式不出现英文名要求）。
    @ViewBuilder private var reviewGateHints: some View {
        switch nameGate {
        case .some(.missing):
            gateRow(L10n("Enter your name — it goes on the final resume."), field: .profileName)
        case .some(.needsLatinName):
            gateRow(L10n("Use an English or pinyin name for an English resume."), field: .profileName)
        case .none:
            EmptyView()
        }
    }

    private func gateRow(_ text: String, field: InputField) -> some View {
        Button {
            focusedField = field
        } label: {
            HStack(alignment: .top, spacing: 6) {
                Image(systemName: "info.circle.fill").font(.system(size: 11)).padding(.top, 1)
                Text(text)
                    .font(.system(size: 12, weight: .semibold))
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 4)
                Text(L10n("Fix")).font(.system(size: 12, weight: .bold))
            }
            .foregroundColor(PP.yellow)
            .padding(.horizontal, 10).padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 9)))
        }
        .buttonStyle(.plain)
    }

    /// r43a：错误条内联在 CTA 上方（不再钉在滚动区顶部），并在 error 变化时自动滚到可见。
    @ViewBuilder private var errorInline: some View {
        if let error, !error.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Label(error, systemImage: "exclamationmark.triangle.fill")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundColor(PP.red)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 12) {
                    if errorNeedsUpgrade {
                        // 402 生成墙 / 额度：直达标准会员页（普通线）
                        if !isStudent {
                            Button(L10n("Open the plans page to upgrade")) {
                                showPaywall.wrappedValue = PaywallContext(reason: .resumeGenerate)
                            }
                            .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.accentText)
                        }
                        // 学生独立额度：不去普通会员页，打开学生升级
                        if isStudent && studentQuotaBlocked {
                            Button(L10n("View student plan")) { showStudentUpgrade = true }
                                .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.accentText)
                        }
                    }
                    Spacer(minLength: 0)
                    Button(L10n("Dismiss")) { self.error = nil }
                        .font(.system(size: 12)).foregroundColor(PP.textLow)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(11)
            .background(PP.red.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 10)))
            .id(Self.errorAnchorID)
        }
    }

    /// r43b 相似确认 sheet：文案按 spec §2.2（有 similar_to 就带日期/标题/相似度）。
    private var similarSheet: some View {
        VStack(alignment: .leading, spacing: 14) {
            Capsule().fill(PP.textLow.opacity(0.4)).frame(width: 40, height: 5)
                .frame(maxWidth: .infinity).padding(.top, 10)
            Text(L10n("This resume has been reviewed before"))
                .font(.system(size: 18, weight: .bold)).foregroundColor(PP.textHi)
                .accessibilityIdentifier("v71.similar.title")
            Text(similarCopy)
                .font(.system(size: 13)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            errorInline
            Button {
                showSimilarSheet = false
                startReview(confirmSimilar: true)
            } label: {
                PPPrimaryButton(title: L10n("Review again (uses 1 credit)"), loading: busy)
            }
            .buttonStyle(PPPrimaryButtonStyle())
            .disabled(busy)
            .accessibilityIdentifier("v71.similar.confirm")
            Button(L10n("Cancel")) { showSimilarSheet = false }
                .font(.system(size: 14, weight: .semibold)).foregroundColor(PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 44)
            Spacer(minLength: 8)
        }
        .padding(.horizontal, 20)
        .background(PP.bg.ignoresSafeArea())
        .presentationDetents([.height(380)])
    }

    private var similarCopy: String {
        let base = similarMessage?.isEmpty == false
            ? similarMessage!
            : L10n("This resume looks very similar to one you already reviewed. Reviewing again uses 1 review credit and the result may be similar.")
        guard let s = similarInfo else { return base + "\n\n" + L10n("Review again, or go back and edit the resume first.") }
        let date = String((s.created_at ?? "").prefix(10))
        let title = (s.title?.isEmpty == false) ? s.title! : L10n("previous review")
        var pct = ""
        if let v = s.similarity { pct = String(format: "%.0f%%", v <= 1 ? v * 100 : v) }
        let detail = L10n("Similar to “{0}” from {1}{2}. Reviewing again uses 1 review credit and the result may be similar.", title, date, pct.isEmpty ? "" : " · " + pct)
        return detail + "\n\n" + L10n("Review again, or go back and edit the resume first.")
    }

    /// 追加 2：标准会员一键 B001（默认自动合并最近 brag；确认 Sheet 才注入评审）。
    @ViewBuilder private var mergeCard: some View {
        if (app.paywall?.v71_tier ?? "free") == "standard" {
            V71Card {
                Text(L10n("Add from Journal (optional)")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                Text(L10n("Turn recent journal wins into a B001 evidence summary in one tap (deterministic, no model call). It's only added to this review after you confirm."))
                    .font(.system(size: 11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                if let ms = mergeSession {
                    Text(L10n("{0} evidence items merged · {1} tokens{2}", ms.capture_count ?? ms.facts?.count ?? 0, ms.context_tokens_estimated ?? 0, ms.truncated == true ? L10n("· Truncated") : ""))
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.green)
                    if initialMergeSessionID != nil {
                        Text(L10n("Selected materials from “Organize into resume”. They're only added to this review once you confirm."))
                            .font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                    HStack(spacing: 8) {
                        Button(L10n("Preview again")) { createMergePreview() }
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        Button(L10n("Remove")) { mergeSession = nil }
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.red)
                    }
                } else {
                    Button { createMergePreview() } label: {
                        Text(mergeBusy ? L10n("Under preparation…") : L10n("Merge recent journal wins"))
                            .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    }
                    .disabled(mergeBusy)
                }
                if let mergeError {
                    Text(mergeError).font(.system(size: 11)).foregroundColor(PP.yellow)
                }
            }
        }
    }

    private func createMergePreview() {
        mergeBusy = true; mergeError = nil
        Task {
            let r = await V71API.shared.createMergeSession()
            await MainActor.run {
                mergeBusy = false
                switch r {
                case .ok(let box):
                    if let ms = box.merge_session {
                        mergePreview = ms
                        showMergeConfirm = true
                    } else {
                        mergeError = box.note ?? L10n("No journal wins to merge — you can skip this step.")
                    }
                case .fail(let e):
                    mergeError = e.message
                }
            }
        }
    }

    // MARK: - 1 解析（r43b：模块 + 行号 + 可编辑原文）
    private var parseStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let p = parseResult {
                parseSummaryCard(p)
                if let w = p.allWarnings.first, !(w.message ?? "").isEmpty || p.fallback == true {
                    parseWarningCard(p)
                }
                // r120：学生姓名统一在「我的档案」；仅当档案里还没有名字时保留输入框，避免姓名门禁无解。
                if !isStudent || profileName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    V71Card {
                        Text(inputMode == .zh
                             ? L10n("Name (required before generating)")
                             : L10n("Name (English or pinyin, required before generating)"))
                            .font(.system(size: 12)).foregroundColor(PP.textMid)
                        TextField(L10n("e.g. Yu Chen"), text: $profileName).textFieldStyle(.plain)
                            .focused($focusedField, equals: .profileName)
                            .padding(10).background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 8))
                            .accessibilityIdentifier("v71.input.name")
                        if profileName.isEmpty {
                            Text(L10n("A name is required to generate your full resume.")).font(.system(size: 11)).foregroundColor(PP.yellow)
                        } else if inputMode == .en && hasCJK(profileName) {
                            Text(isStudent
                                 ? L10n("An English or pinyin name is recommended for the final resume; you can still submit with your Chinese name.")
                                 : L10n("English resumes need an English or pinyin name (e.g. Yu Chen). We won't translate your Chinese name automatically — please enter a pinyin or English name."))
                                .font(.system(size: 11)).foregroundColor(PP.yellow)
                                .fixedSize(horizontal: false, vertical: true)
                                .accessibilityIdentifier("v71.name.cjk.warning")
                        }
                    }
                }
                // r120：学生基本信息/工作身份统一在「我的档案」维护，评审页不再重复输入。
                if !isStudent { personalInfoCard }
                parseModuleCard(p)
                V71Card {
                    Text(L10n("Source text (editable — re-parse after fixing)"))
                        .font(.system(size: 12)).foregroundColor(PP.textMid)
                    TextEditor(text: $text).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                        .frame(minHeight: 160)
                        .padding(6).background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 8))
                        .focused($focusedField, equals: .resumeText)
                }
                let startBlocked = busy || nameGate != nil
                reviewGateHints
                errorInline
                HStack(spacing: 10) {
                    Button(L10n("Re-parse")) { parseResume() }.buttonStyle(.bordered)
                    Button { startReview() } label: { PPPrimaryButton(title: busy ? L10n("Starting…") : L10n("Start review")) }
                        .buttonStyle(PPPrimaryButtonStyle())
                        .disabled(startBlocked)
                }
            } else {
                V71Card {
                    HStack(spacing: 8) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Preparing the parsed view…")).font(.system(size: 13)).foregroundColor(PP.textMid)
                    }
                }
            }
        }
    }

    /// 顶部统计：N 个模块 · M 条要点 · 解析版本（+ 复用快照标记）。
    private func parseSummaryCard(_ p: V71ParseBox) -> some View {
        let units = p.resolvedUnits
        let sections = Set(units.compactMap { $0.section }).count
        let bullets = units.filter { $0.kind == "bullet" }.count
        return V71Card {
            HStack(spacing: 8) {
                Text(L10n("{0} modules · {1} points", max(sections, 1), bullets))
                    .font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                Spacer(minLength: 0)
                Text(p.parse_version ?? "us_resume_1.0")
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
                if p.reused == true {
                    PPBadge(text: L10n("Reused"), tint: PP.green)
                }
            }
            if let c = p.parse?.completeness, let missing = c.missing, !missing.isEmpty {
                Text(L10n("Missing: {0}", missing.joined(separator: ", ")))
                    .font(.system(size: 11)).foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    /// warnings / fallback：黄色条（最多 3 条 + 展开）。
    @ViewBuilder private func parseWarningCard(_ p: V71ParseBox) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if p.fallback == true {
                Label(L10n("Basic split only — please check the modules below."), systemImage: "exclamationmark.triangle.fill")
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            let warns = p.allWarnings.filter { !($0.message ?? "").isEmpty }
            ForEach(Array(warns.prefix(3).enumerated()), id: \.offset) { _, w in
                Text("· " + (w.message ?? ""))
                    .font(.system(size: 11)).foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if warns.count > 3 {
                Text(L10n("+{0} more warnings", warns.count - 3))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("v71.parse.warnings")
    }

    /// 模块列表：按 units **原始顺序**分组渲染（heading → entry_heading → bullet 缩进），
    /// 每行左侧「第 N 行」（heading 不显示行号）。不再过滤 heading——否则只剩一列条目、看不出模块。
    private func parseModuleCard(_ p: V71ParseBox) -> some View {
        let units = p.resolvedUnits
        return V71Card {
            Text(L10n("Parsed modules")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
            Text(L10n("Line numbers refer to your pasted text — tap a row to jump to the source."))
                .font(.system(size: 11)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(units) { u in
                parseUnitRow(u)
            }
            if units.isEmpty {
                Text(L10n("No modules detected — edit the text and re-parse."))
                    .font(.system(size: 12)).foregroundColor(PP.textMid)
            }
        }
        .accessibilityIdentifier("v71.parse.modules")
    }

    @ViewBuilder
    private func parseUnitRow(_ u: V71ParseUnit) -> some View {
        let kind = u.kind ?? "paragraph"
        if kind == "heading" {
            // 模块标题行：去掉 Markdown 前缀，大一号 + 上方分隔线。
            VStack(alignment: .leading, spacing: 6) {
                Divider().overlay(PP.textLow.opacity(0.22))
                Text(cleanHeading(u.text))
                    .font(.system(size: 14, weight: .bold))
                    .foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.top, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
        } else if kind == "entry_heading" {
            HStack(alignment: .top, spacing: 8) {
                Text(lineText(u.source_start_line ?? 0))
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(PP.textLow)
                    .frame(width: 54, alignment: .leading)
                Text(u.text)
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .padding(.vertical, 3)
            .contentShape(Rectangle())
            .onTapGesture { focusedField = .resumeText }
        } else if kind == "bullet" {
            HStack(alignment: .top, spacing: 8) {
                Text(lineText(u.source_start_line ?? 0))
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(PP.textLow)
                    .frame(width: 54, alignment: .leading)
                Text("• " + u.text)
                    .font(.system(size: 12))
                    .foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, 10)
                Spacer(minLength: 0)
            }
            .padding(.vertical, 2)
            // parent_id 存在的 bullet 缩进一层（挂在其 entry 下）
            .padding(.leading, (u.parent_id ?? "").isEmpty ? 0 : 8)
            .contentShape(Rectangle())
            .onTapGesture { focusedField = .resumeText }
        } else {
            // summary / skills / entry / paragraph：普通行
            HStack(alignment: .top, spacing: 8) {
                Text(lineText(u.source_start_line ?? 0))
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(PP.textLow)
                    .frame(width: 54, alignment: .leading)
                Text(u.text)
                    .font(.system(size: 12))
                    .foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .padding(.vertical, 3)
            .contentShape(Rectangle())
            .onTapGesture { focusedField = .resumeText }
        }
    }

    /// heading 可能带 `# ` / `## ` 前缀（服务端保留原文兼容 P1 识别）；展示时去掉。
    private func cleanHeading(_ s: String) -> String {
        var t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        while t.hasPrefix("#") { t.removeFirst() }
        return t.trimmingCharacters(in: .whitespaces)
    }

    /// r45b（B）：「个人信息」卡——全部非强制，空字段给占位提示（DOCX 会留空位）。
    private var personalInfoCard: some View {
        V71Card {
            HStack {
                Text(L10n("Personal info (optional)")).font(PP.font(PP.bodySize, .bold)).foregroundColor(PP.textHi)
                Spacer(minLength: 0)
                Text(L10n("All fields optional"))
                    .font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
            }
            Text(L10n("Leave blank if you don't have it — the exported DOCX keeps a placeholder line."))
                .font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            infoField(L10n("Email"), $pEmail, "you@example.com", "v71.info.email")
            infoField(L10n("Phone"), $pPhone, "+1 415 555 0100", "v71.info.phone")
            HStack(spacing: 8) {
                infoField(L10n("City"), $pCity, "San Francisco", "v71.info.city")
                infoField(L10n("State"), $pState, "CA", "v71.info.state")
            }
            infoField("LinkedIn", $pLinkedIn, "linkedin.com/in/…", "v71.info.linkedin")
            infoField("GitHub", $pGitHub, "github.com/…", "v71.info.github")
            VStack(alignment: .leading, spacing: 4) {
                Text(L10n("Work authorization")).font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                // 明确显示当前值（Picker 只出 chevron 会让用户不知道选了什么）
                Menu {
                    workAuthOption("", L10n("Prefer not to say"))
                    workAuthOption("citizen", L10n("US citizen"))
                    workAuthOption("permanent_resident", L10n("Permanent resident"))
                    workAuthOption("f1_opt", L10n("F-1 OPT / CPT"))
                    workAuthOption("h1b", L10n("H-1B"))
                    workAuthOption("need_sponsorship", L10n("Need sponsorship"))
                } label: {
                    HStack(spacing: 4) {
                        Text(workAuthLabel).font(PP.font(PP.metaSize)).foregroundColor(PP.textHi)
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.up.chevron.down")
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textLow)
                    }
                    .padding(9)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                }
                .accessibilityIdentifier("v71.info.workauth")
            }
            let missing = missingPersonalCount
            HStack(spacing: 8) {
                Button {
                    Task { await savePersonalInfo() }
                } label: {
                    Text(profileSaving ? L10n("Saving…") : L10n("Save personal info"))
                        .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 12).frame(minHeight: 40)
                        .background(PP.accent.opacity(0.12).clipShape(Capsule()))
                }
                .buttonStyle(.plain)
                .disabled(profileSaving)
                .accessibilityIdentifier("v71.info.save")
                if missing > 0 {
                    Text(L10n("{0} fields empty · DOCX keeps placeholders", missing))
                        .font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
                }
                Spacer(minLength: 0)
            }
            if let profileSaveNote {
                Text(profileSaveNote).font(PP.font(PP.captionSize)).foregroundColor(PP.green)
            }
        }
    }

    private func infoField(_ label: String, _ binding: Binding<String>,
                           _ placeholder: String, _ id: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
            TextField(placeholder, text: binding)
                .textFieldStyle(.plain)
                .font(PP.font(PP.metaSize))
                .padding(9)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .accessibilityIdentifier(id)
        }
    }

    private func workAuthOption(_ value: String, _ label: String) -> some View {
        Button {
            pWorkAuth = value
        } label: {
            if pWorkAuth == value { Label(label, systemImage: "checkmark") } else { Text(label) }
        }
    }

    private var workAuthLabel: String {
        switch pWorkAuth {
        case "citizen": return L10n("US citizen")
        case "permanent_resident": return L10n("Permanent resident")
        case "f1_opt": return L10n("F-1 OPT / CPT")
        case "h1b": return L10n("H-1B")
        case "need_sponsorship": return L10n("Need sponsorship")
        default: return L10n("Prefer not to say")
        }
    }

    private var missingPersonalCount: Int {
        [pEmail, pPhone, pCity, pLinkedIn].filter {
            $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }.count
    }

    private func savePersonalInfo() async {
        profileSaving = true
        profileSaveNote = nil
        // r63：read-modify-write——先读账号现有 profile，只覆盖用户在卡片里改的字段。
        // 旧 saveProfileExtended 会发 headline_override:"" 且只带 linkedin/github links，
        // 整行 upsert 会把 headline 和手工加的 contacts/links 清掉。
        var base = V71Profile()
        if case .ok(let existing) = await V71API.shared.profile() {
            base = existing
        } else if let cached = snapshot?.profile, !isProfileEmpty(cached) {
            // 读失败时退回解析响应的账号 profile，但仍不整对象覆盖（不拿空对象写）。
            base = cached
        }
        let r = await V71API.shared.saveProfile(profileWithPersonalInfo(base))
        profileSaving = false
        switch r {
        case .ok:
            // r45b：保存后再 GET 一次，确认真实落库（后端字段缺失时这里会暴露）。
            if case .ok(let pr) = await V71API.shared.profile() {
                pEmail = pr.email; pPhone = pr.phone; pWorkAuth = pr.work_authorization
                profileSaveNote = L10n("Saved")
            } else {
                profileSaveNote = L10n("Saved, but re-reading the profile failed — reopen this step to verify.")
            }
        case .fail(let e):
            profileSaveNote = e.message.isEmpty ? L10n("Couldn't save. Try again.") : e.message
        }
    }

    /// r63：把个人信息卡的当前值合进账号 profile（保留 headline_override / 其它 contacts / links）。
    private func profileWithPersonalInfo(_ base: V71Profile) -> V71Profile {
        var p = base
        // 名字卡与简历正文共用；页面为空时不拿空串清掉账号里已有的姓名。
        if !personalInfoValue(profileName).isEmpty { p.name = profileName }
        p.email = personalInfoValue(pEmail)
        p.phone = personalInfoValue(pPhone)
        p.work_authorization = personalInfoValue(pWorkAuth)
        // location 以账号原值为底：没改 City/State 就逐字保留（含国家）；只改一部分时保留其它片段。
        p.location = mergeProfileLocation(baseLocation: base.location, city: pCity, state: pState)
        p.contacts = mergeProfileContacts(existing: base.contacts, email: p.email, phone: p.phone)
        // links 只替换「账号主页」形态，项目仓库/作品集等原样保留。
        p.links = mergeProfileLinks(existing: base.links, linkedIn: pLinkedIn, github: pGitHub)
        return p
    }

    private func personalInfoValue(_ s: String) -> String {
        s.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func lineText(_ n: Int) -> String {
        n > 0 ? L10n("Line {0}", n) : "—"
    }

    /// 入座纯视觉：按 revealCount 依次 seated（服务端真实状态不参与；失败/网络异常时不动）。
    private func seatVisualState(_ role: String) -> String {
        guard let idx = RTRole.order.firstIndex(of: role) else { return "empty" }
        if review?.status == "failed" || pollNetworkError { return "empty" }
        return idx < revealCount ? "seated" : "empty"
    }

    // MARK: - 2 评审中（圆桌视觉 + 五段进度 + 真实用时）
    private var roundtableStep: some View {
        VStack(alignment: .leading, spacing: 14) {
            // r47a：失败时只渲染失败卡——不再叠「正在读 / 1–3 分钟 / 进度条 / 可离开 / 底部错误条」。
            if review?.status == "failed" {
                reviewFailedCard
            } else {
            roundtableStage
            V71Card {
                // r44：五段进度不再“入座动画一跑就全满”。按真实用时递增（0/5 → 最多 4/5，
                // 只有 done 才到 5/5，而 done 会立刻跳 Step3）——当前段用呼吸动画表示“在跑”。
                HStack(spacing: 6) {
                    ForEach(0..<5, id: \.self) { i in
                        let done = i < progressSegments
                        let running = i == progressSegments
                        Capsule()
                            .fill(done ? PP.accent : (running ? PP.accent.opacity(0.45) : PP.bgCardHi))
                            .frame(height: 6)
                            .opacity(running ? 0.55 : 1)
                            .animation(running ? .easeInOut(duration: 1.1).repeatForever(autoreverses: true) : .default,
                                       value: running)
                    }
                }
                // r108：进度块 —— 大号数字 + 呼吸点，让用户一眼看到「评审团正在讨论」。
                HStack(alignment: .center, spacing: 12) {
                    ZStack {
                        Circle().fill(PP.accent.opacity(0.22)).frame(width: 22, height: 22)
                            .scaleEffect(roundtablePulse ? 1.35 : 0.9)
                            .opacity(roundtablePulse ? 0.35 : 0.9)
                            .animation(.easeInOut(duration: 1.1).repeatForever(autoreverses: true), value: roundtablePulse)
                        Circle().fill(PP.accent).frame(width: 9, height: 9)
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        Text(isStudent ? L10n("Student review is running…") : L10n("The review panel is discussing"))
                            .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.textHi)
                            .accessibilityIdentifier("v71.roundtable.title")
                        HStack(alignment: .firstTextBaseline, spacing: 4) {
                            Text(progressCharsText)
                                .font(.system(size: 34, weight: .bold, design: .rounded))
                                .foregroundColor(PP.accentText).monospacedDigit()
                                .contentTransition(.numericText())
                                .accessibilityIdentifier("v71.roundtable.chars")
                            Text(L10n("characters"))
                                .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.textLow)
                        }
                    }
                    Spacer(minLength: 0)
                    VStack(alignment: .trailing, spacing: 2) {
                        Text(String(format: "%02d:%02d", roundtableElapsed / 60, roundtableElapsed % 60))
                            .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.textLow).monospacedDigit()
                        Button(L10n("Refresh")) { pollReview() }
                            .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.accentText)
                            .accessibilityIdentifier("v71.roundtable.refresh")
                    }
                }
                .onAppear { roundtablePulse = true }
                Text(L10n("A review usually takes 1–3 minutes."))
                    .font(PP.font(PP.metaSize)).foregroundColor(PP.textLow)
                Text("review_id: \(reviewID)").font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
            }

            if review?.status == "failed" {
                reviewFailedCard
            } else if pollNetworkError {
                // r43a：轮询连续 3 次失败 → 可见网络错误（不再静默干等）。
                V71Card {
                    HStack(spacing: 8) {
                        Image(systemName: "wifi.exclamationmark").font(.system(size: 16)).foregroundColor(PP.yellow)
                        Text(L10n("Can't reach the review service"))
                            .font(PP.font(PP.bodySize, .bold)).foregroundColor(PP.textHi)
                    }
                    Text(L10n("Your review keeps running on the server — nothing is lost. Check your connection and retry, or come back from Home later."))
                        .font(PP.font(PP.bodySmSize)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: 10) {
                        Button { pollReview() } label: { PPPrimaryButton(title: L10n("Retry"), height: 44) }
                            .buttonStyle(PPPrimaryButtonStyle())
                        Button(L10n("Back to Home")) { dismiss() }.buttonStyle(.bordered)
                    }
                }
            }

            // 底部「可以先离开」卡：填满剩余高度，避免大块空白。
            V71Card {
                Text(L10n("You can leave now"))
                    .font(PP.font(PP.bodySize, .bold)).foregroundColor(PP.textHi)
                Text(L10n("The review keeps running on the server. Come back from Home → your latest task to continue."))
                    .font(PP.font(PP.bodySmSize)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                Button(L10n("Back to Home")) { dismiss() }
                    .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.accentText)
                    .frame(maxWidth: .infinity, minHeight: 40)
            }
            errorInline
            }
        }
    }

    /// 真实进度：0 起步，按已用时分段（每 45s 一段），最多 4/5——第 5 段留给“done”。
    private var progressSegments: Int {
        if review?.status == "done" { return 5 }
        let steps = 1 + max(0, roundtableElapsed) / 45
        return min(4, steps)
    }

    /// 圆桌视觉：桌面椭圆 + 5 席围绕（260–300 高，复用 RoundtableKit 座位）。
    private var roundtableStage: some View {
        GeometryReader { geo in
            let w = geo.size.width
            let h = geo.size.height
            ZStack {
                Ellipse().fill(PP.bgCardHi)
                    .frame(width: w * 0.74, height: h * 0.46)
                    .position(x: w / 2, y: h * 0.5)
                Ellipse().stroke(PP.textLow.opacity(0.18), lineWidth: 1)
                    .frame(width: w * 0.74, height: h * 0.46)
                    .position(x: w / 2, y: h * 0.5)
                RoundedRectangle(cornerRadius: 4).fill(PP.bg)
                    .frame(width: 42, height: 54)
                    .overlay(VStack(spacing: 3) {
                        ForEach(0..<4, id: \.self) { _ in
                            Rectangle().fill(PP.textLow.opacity(0.45)).frame(height: 2).padding(.horizontal, 7)
                        }
                    })
                    .shadow(color: PP.accent.opacity(0.2), radius: 6, y: 2)
                    .position(x: w / 2, y: h * 0.5)
                ForEach(Array(RTRole.order.enumerated()), id: \.element) { i, role in
                    let angle = Double(i) / 5.0 * 2 * .pi - .pi / 2
                    RTSeatView(role: role, state: seatVisualState(role), locked: RTRole.isPaid(role)) { }
                        .position(x: w / 2 + (w * 0.33) * CGFloat(cos(angle)),
                                  y: h * 0.5 + (h * 0.30) * CGFloat(sin(angle)))
                }
            }
        }
        .frame(height: 280)
        .accessibilityIdentifier("v71.roundtable.stage")
    }

    /// 失败卡：人类可读主文案 + 重试（不重复扣费）+ 技术详情折叠（不默认展示原始 JSON）。
    private var reviewFailedCard: some View {
        V71Card {
            Text(L10n("The review didn't finish"))
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Your credit was refunded — you can retry."))
                .font(PP.font(PP.bodySmSize)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Text(L10n("Reference: {0}", reviewID))
                .font(PP.font(PP.captionSize, .semibold)).foregroundColor(PP.textLow)
                .textSelection(.enabled)
                .accessibilityIdentifier("v71.review.reference")
            if isReviewRetryable {
                Button {
                    retryReview()
                } label: {
                    PPPrimaryButton(title: busy ? L10n("Retrying…") : L10n("Retry (no extra credit)"))
                }
                .buttonStyle(PPPrimaryButtonStyle())
                .disabled(busy)
                .accessibilityIdentifier("v71.review.retry")
            } else {
                Text(L10n("This failure can't be retried automatically — contact support with the reference above."))
                    .font(PP.font(PP.metaSize)).foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button(L10n("Back to Home")) { dismiss() }
                .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 40)
            DisclosureGroup(L10n("Details")) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(error ?? review?.error ?? L10n("The server didn't return a reason."))
                        .font(.system(size: 11, design: .monospaced))
                        .foregroundColor(PP.textLow)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                    if let code = review?.error_code, !code.isEmpty {
                        Text(L10n("Error code: {0}", code))
                            .font(.system(size: 11, design: .monospaced)).foregroundColor(PP.textLow)
                            .textSelection(.enabled)
                    }
                }
            }
            .font(PP.font(PP.metaSize)).foregroundColor(PP.textLow)
            .accessibilityIdentifier("v71.review.details")
        }
    }

    /// retryable 缺省视为可重试（后端刚加字段，兼容 nil）。
    private var isReviewRetryable: Bool { review?.retryable ?? true }

    /// 失败重试：同一 snapshot + 新 idempotency key（服务端退款语义下不会重复扣费）。
    private func retryReview() {
        idempotencyKey = UUID().uuidString
        error = nil
        review = nil
        pollNetworkError = false
        pollFailStreak = 0
        startReview(confirmSimilar: true)
    }

    // MARK: - 3 圆桌意见（逐席揭示）
    private var seatsStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let box = roundtableView, let seats = box.seats, !seats.isEmpty {
                if let syn = cleanServerText(box.synthesis) {
                    V71Card {
                        Text(L10n("Panel synthesis")).font(.system(size: 12, weight: .bold)).foregroundColor(PP.textMid)
                        Text(syn).font(.system(size: 13)).foregroundColor(PP.textHi)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                ForEach(Array(seats.enumerated()), id: \.element.id) { idx, seat in
                    seatOpinionCard(seat, index: idx)
                }
                HStack(spacing: 10) {
                    Button(L10n("Expand all")) {
                        expandedSeats = true
                        revealCount = seats.count
                    }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    .accessibilityIdentifier("v71.seats.expandAll")
                    Spacer(minLength: 0)
                    Text(L10n("{0}/{1} seats", min(revealCount, seats.count), seats.count))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                Button { step = .report } label: {
                    PPPrimaryButton(title: L10n("View the full report"))
                }
                .buttonStyle(PPPrimaryButtonStyle())
                .accessibilityIdentifier("v71.seats.toReport")
                Button(L10n("Fix the resume first (no extra credit)")) { step = .parse }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textMid)
                    .frame(maxWidth: .infinity, minHeight: 40)
            } else {
                V71Card {
                    HStack(spacing: 8) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Loading the roundtable opinions…")).font(.system(size: 13)).foregroundColor(PP.textMid)
                    }
                    Button(L10n("Retry")) { Task { await loadSeatsAndGo() } }
                        .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                }
            }
            errorInline
        }
        .task { startSeatReveal() }
    }

    @ViewBuilder
    private func seatOpinionCard(_ seat: V71SeatOpinion, index: Int) -> some View {
        let visible = expandedSeats || index < revealCount
        V71Card {
            HStack(spacing: 8) {
                Text(seatTitle(seat.seat))
                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                Spacer(minLength: 0)
                if let v = seat.verdict, !v.isEmpty {
                    PPBadge(text: verdictText(v), tint: verdictTint(v))
                }
            }
            HStack(spacing: 6) {
                if let n = seat.name, !n.isEmpty {
                    Text(n).font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                if let c = seat.confidence, !c.isEmpty {
                    Text(L10n("Confidence {0}", c)).font(PP.font(PP.metaSize)).foregroundColor(PP.textLow)
                }
            }
            if visible, let op = cleanServerText(seat.opinion) {
                Text(op).font(PP.font(PP.bodySmSize)).foregroundColor(PP.textMid)
                    .lineLimit(4).fixedSize(horizontal: false, vertical: true)
                // r43b：P1 的 observations（最多 3 条）——真实证据观察，独立小标题。
                if let obs = seat.observations?.compactMap({ cleanServerText($0) }), !obs.isEmpty {
                    Text(L10n("Observations"))
                        .font(PP.font(PP.metaSize, .bold)).foregroundColor(PP.textLow)
                        .padding(.top, 2)
                    ForEach(Array(obs.prefix(3).enumerated()), id: \.offset) { _, o in
                        Text("· " + o).font(PP.font(PP.bodySmSize)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                // highlights / concerns：有才显示，没有不占位。
                if let hs = seat.highlights?.compactMap({ cleanServerText($0) }), !hs.isEmpty {
                    ForEach(Array(hs.prefix(2).enumerated()), id: \.offset) { _, h in
                        Text("+ " + h).font(PP.font(PP.bodySmSize)).foregroundColor(PP.green)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                if let cs = seat.concerns?.compactMap({ cleanServerText($0) }), !cs.isEmpty {
                    ForEach(Array(cs.prefix(2).enumerated()), id: \.offset) { _, c in
                        Text("− " + c).font(PP.font(PP.bodySmSize)).foregroundColor(PP.yellow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            } else if !visible {
                Text(L10n("Waiting for this seat…")).font(.system(size: 12)).foregroundColor(PP.textLow)
            }
        }
        .opacity(visible ? 1 : 0.55)
        .animation(.easeInOut(duration: 0.6), value: revealCount)
        .accessibilityIdentifier("v71.seat.\(seat.seat)")
    }

    /// P1 decision 的真实取值：advance / advance_with_reservations / request_clarification /
    /// do_not_advance_on_current_evidence（+ 兼容 pass/flag/reject/mixed）。
    private func verdictText(_ v: String) -> String {
        switch v {
        case "pass", "advance": return L10n("Advance")
        case "flag", "advance_with_reservations": return L10n("Advance with reservations")
        case "request_clarification": return L10n("Needs clarity")
        case "reject", "do_not_advance_on_current_evidence": return L10n("Hold")
        case "mixed": return L10n("Mixed")
        default:
            // 未知值：下划线换空格 + 首字母大写（不裸露原始枚举）。
            let t = v.replacingOccurrences(of: "_", with: " ")
            return t.prefix(1).uppercased() + t.dropFirst()
        }
    }
    private func verdictTint(_ v: String) -> Color {
        switch v {
        case "pass", "advance": return PP.green
        case "flag", "advance_with_reservations", "request_clarification": return PP.yellow
        case "reject", "do_not_advance_on_current_evidence": return PP.red
        default: return PP.textMid
        }
    }

    /// 席位名：用中性、可本地化的岗位名（**不要**复用 RTRole.shorts——那里的 executive
    /// 英文源串是 "High-rise"，是历史误写，显示出来就是 bug）。
    private func seatTitle(_ seat: String) -> String {
        switch seat {
        case "AI_SCREENING_EXPERT": return L10n("AI preliminary screening")
        case "HR_EXPERT": return L10n("HR manager")
        case "INITIAL_INTERVIEWER": return L10n("First interview")
        case "HIRING_MANAGER": return L10n("Hiring manager")
        case "COMPANY_EXECUTIVE": return L10n("Executive")
        default: return seat
        }
    }

    // MARK: - 3 报告
    private var reportStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let r = review {
                if isStudent {
                    Text(effectiveReportLanguage == "zh"
                         ? L10n("Student review · Report in Chinese · Final resume in English")
                         : L10n("Student review · Report and final resume in English"))
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 8).padding(.vertical, 4)
                        .background(PP.accentSoft.clipShape(Capsule()))
                        .accessibilityIdentifier("v71.report.language")
                } else if r.report_language == "zh" {
                    Text(L10n("Report in Chinese · Final resume in English"))
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 8).padding(.vertical, 4)
                        .background(PP.accentSoft.clipShape(Capsule()))
                        .accessibilityIdentifier("v71.report.language")
                }
                Button {
                    step = .seats
                } label: {
                    HStack(spacing: 4) {
                        Text(L10n("Roundtable opinions →")).font(.system(size: 12, weight: .semibold))
                        Spacer(minLength: 0)
                    }
                    .foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("v71.report.toSeats")
                scorecardCard(r)
                ForEach(r.panel ?? []) { p in
                    expertCard(p, r.expert_assessments?.first(where: { $0.expert_id == p.expert_id }))
                }
                findingsCard(r)
                if let prep = r.synthesis?.interview_preparation, !prep.isEmpty {
                    V71Card {
                        Text(L10n("Interview prep")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                        ForEach(prep) { p in
                            VStack(alignment: .leading, spacing: 2) {
                                Text(p.topic).font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                                if let a = p.preparation_action { Text(a).font(.system(size: 12)).foregroundColor(PP.textMid) }
                            }
                        }
                    }
                }
                keywordCard(r)
                limitationsCard(r)
                // r53：学生圆桌已下线（报告仍展示 P1 五席 panel；不再新建学生圆桌入口）。
                // r63：报告后先进入「补齐缺口」；keyword_gap 为空（老评审/学生线）自动跳过。
                Button { proceedAfterReport() } label: { PPPrimaryButton(title: L10n("Start editing · Answer questions / approve edits")) }
                Text(isStudent
                     ? L10n("① Report → ② Confirm → ③ Generate. Report and edit confirmation are free.")
                     : L10n("① Report → ② Close gaps → ③ Confirm → ④ Template → ⑤ Generate. The report, gap fill, confirmation and template preview are free."))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
            }
        }
    }

    @ViewBuilder
    private func limitationsCard(_ r: V71Review) -> some View {
        if let lims = r.limitations, !lims.isEmpty {
            V71Card {
                Text(L10n("Limitations")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                ForEach(Array(lims.enumerated()), id: \.offset) { _, l in
                    VStack(alignment: .leading, spacing: 2) {
                        if let text = l.limitation, !text.isEmpty {
                            Text(text).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                        }
                        if let effect = l.effect_on_assessment, !effect.isEmpty {
                            Text(effect).font(.system(size: 11)).foregroundColor(PP.textMid)
                        }
                        if let needed = l.information_needed, !needed.isEmpty {
                            Text(L10n("Needed: {0}", needed)).font(.system(size: 10)).foregroundColor(PP.textLow)
                        }
                    }
                }
            }
        }
    }

    private func scorecardCard(_ r: V71Review) -> some View {
        V71Card {
            if !isStudent || r.synthesis?.overall_recommendation != nil {
                HStack(alignment: .firstTextBaseline) {
                    Text(L10n("Overall recommendation")).font(.system(size: 12)).foregroundColor(PP.textMid)
                    Spacer()
                    Text(overallLabel(r.synthesis?.overall_recommendation)).font(.system(size: 13, weight: .bold)).foregroundColor(PP.accentText)
                }
            }
            if let sc = r.scorecard {
                HStack(spacing: 16) {
                    scorePill(L10n("Before"), sc.original_overall)
                    scorePill(L10n("After"), sc.projected_overall)
                    scorePill(L10n("Conditions"), sc.conditional_overall)
                }
                ForEach(sc.dimensions ?? []) { d in
                    HStack {
                        Text(d.label).font(.system(size: 12)).foregroundColor(PP.textMid).frame(width: 80, alignment: .leading)
                        Text(fmt(d.original_score) + " → " + fmt(d.projected_score))
                            .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                        Spacer()
                    }
                }
                if let s = sc.score_disclaimer, !s.isEmpty {
                    Text(s).font(.system(size: 10)).foregroundColor(PP.textLow)
                }
            }
        }
    }

    private func expertCard(_ p: V71Panel, _ e: V71Expert?) -> some View {
        let expanded = expandedExperts.contains(p.expert_id)
        let observations = e?.observations ?? []
        let shown = expanded ? observations : Array(observations.prefix(3))
        let hasMore = observations.count > 3 || !(e?.decision_conditions ?? []).isEmpty
        return V71Card {
            HStack(spacing: 8) {
                Image(systemName: p.icon).foregroundColor(PP.accentText)
                VStack(alignment: .leading, spacing: 1) {
                    Text(p.roleShort).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                    Text(p.simulated_professional_title ?? p.expertise ?? "").font(.system(size: 11)).foregroundColor(PP.textLow)
                        .lineLimit(2)
                        .minimumScaleFactor(0.8)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer()
                Text(e?.decisionLabel ?? "—")
                    .font(.system(size: 11, weight: .semibold))
                    .padding(.horizontal, 8).padding(.vertical, 4)
                    .background(decisionColor(e?.decisionColor).opacity(0.16))
                    .foregroundColor(decisionColor(e?.decisionColor))
                    .clipShape(Capsule())
            }
            if let rationale = e?.decision_rationale, !rationale.isEmpty {
                Text(cleanObs(rationale)).font(.system(size: 12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let scores = e?.criterion_scores, !scores.isEmpty {
                HStack(spacing: 6) {
                    ForEach(Array(scores.enumerated()), id: \.offset) { _, v in
                        VStack(spacing: 2) {
                            Text(v.map(String.init) ?? "—").font(.system(size: 11, weight: .bold)).foregroundColor(PP.textHi)
                            Rectangle().fill(PP.accent.opacity(0.5)).frame(width: 26, height: CGFloat(v ?? 0) * 3 + 2)
                        }
                    }
                    Spacer()
                }.frame(height: 34, alignment: .bottom)
            }
            // P0-D：每席 role_specific 摘要（没有字段则不渲染，不编造）
            if let rs = e?.role_specific?[p.expert_id] ?? nil {
                roleSpecificSummary(p.expert_id, rs)
            }
            ForEach(Array(shown.enumerated()), id: \.offset) { _, o in
                Text("· " + cleanObs(o)).font(.system(size: 12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if expanded, let conditions = e?.decision_conditions, !conditions.isEmpty {
                Text(L10n("What moves it forward")).font(.system(size: 11, weight: .bold)).foregroundColor(PP.textMid)
                ForEach(conditions, id: \.self) { c in
                    Text("· " + cleanObs(c)).font(.system(size: 11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if let basis = e?.score_basis, !basis.isEmpty {
                Text(cleanObs(basis)).font(.system(size: 11)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if hasMore {
                Button(expanded ? L10n("Collapse full opinion") : L10n("Show the full report ({0} observations)", observations.count)) {
                    if expanded { expandedExperts.remove(p.expert_id) } else { expandedExperts.insert(p.expert_id) }
                }
                .font(.system(size: 11, weight: .semibold))
                .foregroundColor(PP.accentText)
            }
        }
    }

    /// P0-D：按 P1 实际 role_specific 字段渲染；单一角色只展示自己的键，不跨席编造。
    @ViewBuilder
    private func roleSpecificSummary(_ expertID: String, _ rs: V71RoleSpecific) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            switch expertID {
            case "AI_SCREENING_EXPERT":
                if let total = rs.must_have_terms_total, total > 0 {
                    Text(L10n("Keywords matched {0}/{1}", rs.must_have_terms_found ?? 0, total))
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                }
                if let terms = rs.matched_terms, !terms.isEmpty {
                    Text(L10n("Covered:") + terms.compactMap { $0.term }.prefix(4).joined(separator: L10nPunct.list))
                        .font(.system(size: 11)).foregroundColor(PP.green)
                }
                if let terms = rs.missing_or_weak_terms, !terms.isEmpty {
                    Text(L10n("Gaps:") + terms.compactMap { $0.term }.prefix(4).joined(separator: L10nPunct.list))
                        .font(.system(size: 11)).foregroundColor(PP.yellow)
                }
                if let risks = rs.hard_filter_risks, !risks.isEmpty {
                    Text(L10n("Hard risks:") + cleanObs(risks.prefix(2).joined(separator: L10nPunct.clause)))
                        .font(.system(size: 11)).foregroundColor(PP.red)
                }
            case "HR_EXPERT":
                if let s = rs.scan_summary, !s.isEmpty {
                    Text(L10n("HR scan:") + cleanObs(s)).font(.system(size: 11)).foregroundColor(PP.textMid)
                }
                if let notes = rs.narrative_and_progression_notes, !notes.isEmpty {
                    Text(L10n("Narrative:") + cleanObs(notes.prefix(2).joined(separator: L10nPunct.clause)))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                }
            case "INITIAL_INTERVIEWER":
                if let qs = rs.likely_questions, !qs.isEmpty {
                    Text(L10n("Likely follow-ups")).font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                    ForEach(Array(qs.prefix(3).enumerated()), id: \.offset) { _, q in
                        if let qq = q.question, !qq.isEmpty {
                            Text("· " + cleanObs(qq)).font(.system(size: 11)).foregroundColor(PP.textMid)
                        }
                    }
                }
                if let needs = rs.clarification_needs, !needs.isEmpty {
                    Text(L10n("{0} to clarify", needs.count)).font(.system(size: 11)).foregroundColor(PP.yellow)
                }
            case "HIRING_MANAGER":
                let gaps = rs.gap_classification ?? []
                if !gaps.isEmpty {
                    let qual = gaps.filter { $0.gap_type == "qualification_gap" }.count
                    let miss = gaps.filter { $0.gap_type == "missing_evidence" }.count
                    Text(L10n("Gaps: qualification gap {0} · missing evidence {1}", qual, miss))
                        .font(.system(size: 11)).foregroundColor(PP.yellow)
                    ForEach(Array(gaps.prefix(2).enumerated()), id: \.offset) { _, g in
                        if let note = g.note, !note.isEmpty {
                            Text("· " + cleanObs(note)).font(.system(size: 11)).foregroundColor(PP.textMid)
                        }
                    }
                }
                if let n = rs.emphasize_source_ids?.count, n > 0 {
                    Text(L10n("{0} passages to emphasize", n)).font(.system(size: 11)).foregroundColor(PP.green)
                }
                if let n = rs.deemphasize_source_ids?.count, n > 0 {
                    Text(L10n("{0} passages to soften", n)).font(.system(size: 11)).foregroundColor(PP.textLow)
                }
            case "COMPANY_EXECUTIVE":
                if let risks = rs.biggest_risks, !risks.isEmpty {
                    Text(L10n("Executive risk")).font(.system(size: 11, weight: .semibold)).foregroundColor(PP.red)
                    ForEach(Array(risks.prefix(2).enumerated()), id: \.offset) { _, r in
                        Text("· " + cleanObs(r)).font(.system(size: 11)).foregroundColor(PP.textMid)
                    }
                }
                if let factors = rs.deciding_factors, !factors.isEmpty {
                    Text(L10n("Decision factors:") + cleanObs(factors.prefix(2).joined(separator: L10nPunct.clause)))
                        .font(.system(size: 11)).foregroundColor(PP.green)
                }
            default:
                EmptyView()
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(8)
        .background(PP.bgCardHi.opacity(0.7).clipShape(RoundedRectangle(cornerRadius: 8)))
    }

    private func findingsCard(_ r: V71Review) -> some View {
        V71Card {
            Text(L10n("Questions ({0})", r.findings?.count ?? 0)).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
            ForEach(r.findings ?? []) { f in
                VStack(alignment: .leading, spacing: 3) {
                    HStack {
                        Text(f.priority ?? "").font(.system(size: 10, weight: .bold)).foregroundColor(PP.red)
                        Text(f.typeLabel).font(.system(size: 10)).foregroundColor(PP.textLow)
                        Spacer()
                    }
                    Text(f.title ?? "").font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                    if let e = f.explanation {
                        Text(e).font(.system(size: 12)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let i = f.practical_impact {
                        Text(L10n("Impact:") + i).font(.system(size: 11)).foregroundColor(PP.yellow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let rec = f.recommendation {
                        Text(L10n("Suggestion:") + rec).font(.system(size: 11)).foregroundColor(PP.green)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(.vertical, 6)
            }
        }
    }

    private func keywordCard(_ r: V71Review) -> some View {
        V71Card {
            Text(L10n("Keyword plan")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
            if let k = r.keyword_plan?.terms_to_add_or_strengthen, !k.isEmpty {
                Text(L10n("Can strengthen:") + k.map(\.term).joined(separator: L10nPunct.list)).font(.system(size: 12)).foregroundColor(PP.green)
            }
            // r98：不可声称词从报告页移走，统一放到「增补证据」页最下面（用户反馈两处重复很困惑）。
        }
    }

    // MARK: - v3 无证据关键词（报告 → 无证据关键词 → 确认）

    /// 报告页 CTA：有 no_evidence_terms 才进入该页；为空（老评审/学生线）自动跳过。
    private func proceedAfterReport() {
        if (review?.no_evidence_terms ?? []).isEmpty {
            step = .confirm
        } else {
            step = .keywordGaps
        }
    }

    /// 补句 pending：每 5s 拉一次评审，直到 keyword_gap_status != pending（后端不设总超时，最多轮询 5 分钟）。
    private func pollKeywordGaps() {
        gapPollTask?.cancel()
        guard review?.keyword_gap_status == "pending" else { return }
        gapPollTask = Task { @MainActor in
            for _ in 0..<60 {  // 最多 5 分钟（后端不设总超时，只按断流判定）
                try? await Task.sleep(nanoseconds: 5_000_000_000)
                if Task.isCancelled { return }
                let r: APIResult<V71Review> = isStudent
                    ? await StudentResumeV2API.shared.review(id: reviewID)
                    : await V71API.shared.review(id: reviewID)
                guard case .ok(let rev) = r else { continue }
                review = rev
                if rev.keyword_gap_status != "pending" {
                    seedGapDrafts()
                    return
                }
            }
        }
    }

    private func seedGapDrafts() {
        for gap in review?.keyword_gap ?? [] {
            if gapStatements[gap.term] == nil { gapStatements[gap.term] = gap.gap_statement ?? "" }
        }
    }

    private var keywordGapsStep: some View {
        let terms = review?.no_evidence_terms ?? []
        return VStack(alignment: .leading, spacing: 12) {
            if terms.isEmpty {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("No keywords without evidence — continuing…"))
                        .font(.system(size: 13)).foregroundColor(PP.textMid)
                }
            } else {
                V71Card {
                    Text(L10n("These keywords are required by the JD but your resume has no evidence."))
                        .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                    if let warning = try? AttributedString(markdown: L10n("**Adding real experience is best**; if you leave only a generic description with no evidence, ATS will likely mark it as lacking evidence and deduct points.")) {
                        Text(warning)
                            .font(.system(size: 12)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                HStack(spacing: 10) {
                    Button(L10n("Adopt all suggestions")) { adoptAllKeywordSuggestions(terms) }
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                    Button(L10n("Discard all suggestions")) { discardAllKeywordSuggestions(terms) }
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textMid)
                }
                Text(L10n("We drafted each keyword into one of your real projects. Adopt, edit, or switch the project — discarded keywords still enter the resume as a generic skill (ATS would deduct points otherwise), so plan to learn them before the interview."))
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
                ForEach(terms, id: \.self) { term in
                    keywordSuggestionCard(term)
                }
                if let message = gapsSaveError {
                    Text(L10n("Couldn't save the no-evidence keywords: {0}", message))
                        .font(.system(size: 11)).foregroundColor(PP.yellow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Button { submitNoEvidenceTerms() } label: {
                    PPPrimaryButton(title: gapsSaving ? L10n("Saving…") : L10n("Continue to confirm edits"))
                }
                .buttonStyle(PPPrimaryButtonStyle())
                .disabled(gapsSaving)
                .accessibilityIdentifier("v71.noevidence.continue")
                Text(L10n("You can continue without filling these in — the review will use a generic capability description."))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
                // r98：不可声称词统一放这里（原在报告页另起一块，用户觉得两处重复）
                bannedTermsCard
                Button(L10n("Back to the report")) { step = .report }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textMid)
                    .frame(maxWidth: .infinity, minHeight: 40)
            }
        }
        .onAppear {
            if (review?.no_evidence_terms ?? []).isEmpty { step = .confirm }
        }
    }

    /// r98：不可声称词清单（原报告页的「Don't claim」块，合并到增补证据页最下面）。
    @ViewBuilder
    private var bannedTermsCard: some View {
        let banned = review?.keyword_plan?.terms_not_to_claim_without_evidence ?? []
        if !banned.isEmpty {
            V71Card {
                Text(L10n("Don't claim:"))
                    .font(.system(size: 13, weight: .bold)).foregroundColor(PP.red)
                Text(banned.map { keywordDisplayParts($0).title }.joined(separator: L10nPunct.list))
                    .font(.system(size: 12)).foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
                Text(L10n("These JD terms have no evidence in your resume yet. Add real material above to use them; otherwise the resume only gets a generic capability line."))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityIdentifier("v71.keyword.banned")
        }
    }

    // MARK: - r108 建议数字标红

    /// 「[建议: 3]」/「[suggest: 3]」——草稿里的建议数字标记。
    private static let suggestionMarkerPattern = #"\[(?:建议|suggest)\s*[:：]\s*([^\]]+)\]"#

    private func cleanSuggestionMarkers(_ text: String) -> String {
        guard let re = try? NSRegularExpression(pattern: Self.suggestionMarkerPattern) else { return text }
        let ns = text as NSString
        return re.stringByReplacingMatches(in: text, range: NSRange(location: 0, length: ns.length), withTemplate: "$1")
    }

    /// 草稿预览：标记里的数字标红，其余正常；不显示方括号与「建议」字样。
    private func styledSuggestion(_ text: String) -> AttributedString {
        var out = AttributedString()
        guard let re = try? NSRegularExpression(pattern: Self.suggestionMarkerPattern) else {
            return AttributedString(text)
        }
        let ns = text as NSString
        var cursor = 0
        let matches = re.matches(in: text, range: NSRange(location: 0, length: ns.length))
        for m in matches {
            if m.range.location > cursor {
                out += AttributedString(ns.substring(with: NSRange(location: cursor, length: m.range.location - cursor)))
            }
            let num = ns.substring(with: m.range(at: 1))
            var red = AttributedString(num)
            red.foregroundColor = PP.red
            red.font = .system(size: 12, weight: .bold)
            out += red
            cursor = m.range.location + m.range.length
        }
        if cursor < ns.length {
            out += AttributedString(ns.substring(from: cursor))
        }
        return out
    }

    // MARK: - r101 项目锚点（无证据关键词）

    /// 去掉 P1 词后面的括号注解，用于和 keyword_suggestions 对齐。
    private func keywordShort(_ raw: String) -> String {
        let pattern = "[（(][^）)]*[）)]"
        var out = raw
        if let re = try? NSRegularExpression(pattern: pattern) {
            let ns = raw as NSString
            out = re.stringByReplacingMatches(in: raw, range: NSRange(location: 0, length: ns.length), withTemplate: "")
        }
        // r106：P1 也常用「产品路线图：简历未明确…」的形式——冒号后是注解，不是词本身。
        if let i = out.firstIndex(where: { $0 == "：" || $0 == ":" }) {
            let head = String(out[out.startIndex..<i]).trimmingCharacters(in: .whitespacesAndNewlines)
            if !head.isEmpty { out = head }
        }
        return out.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func keywordSuggestion(for term: String) -> V71KeywordSuggestion? {
        let short = keywordShort(term)
        let all = review?.keyword_suggestions ?? []
        if let exact = all.first(where: { keywordShort($0.term ?? "") == short }) { return exact }
        // 兜底：模型偶尔多/少几个字（如「产品路线图」vs「AI产品路线图」），用包含关系认领。
        return all.first { sug in
            let st = keywordShort(sug.term ?? "")
            return !st.isEmpty && (short.contains(st) || st.contains(short))
        }
    }

    private func keywordBullet(for term: String) -> V71KeywordBullet? {
        let key = keywordShort(term)
        let all = review?.no_evidence_bullets ?? [:]
        if let b = all[key] { return b }
        return all.first { keywordShort($0.key) == key }?.value
    }

    /// r103：取项目的“短名”（优先最后一个分隔符后的部分），用于正文里的替换。
    private func projectShortName(_ label: String) -> String {
        var s = label.trimmingCharacters(in: .whitespacesAndNewlines)
        for sep in ["—", "–", "·", "|", "-"] {
            if let r = s.range(of: sep, options: .backwards) {
                s = String(s[r.upperBound...])
                break
            }
        }
        return s.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// r103：切换项目——自动把草稿里的旧项目名替换成新项目名（找不到就提示手改）。
    private func switchProject(_ term: String, to id: String, sug: V71KeywordSuggestion?) {
        let oldLabel = currentProjectLabel(term, sug: sug)
        keywordProjectID[term] = id
        keywordDiscarded.remove(term)
        guard id != "__none__" else {
            keywordProjectNote[term] = L10n("Picked a project not on the resume — update the name in the text.")
            return
        }
        let newLabel = (review?.anchor_units ?? []).first { $0.id == id }?.label ?? id
        let oldName = projectShortName(oldLabel)
        let newName = projectShortName(newLabel)
        var text = keywordDrafts[term] ?? sug?.draft_bullet ?? ""
        if !oldName.isEmpty, !newName.isEmpty, oldName != newName, text.contains(oldName) {
            // 目标是「职位」而不是「项目」时，把「在X项目中」改写成「在X任职期间」，避免「总监项目」这种病句。
            let roleWords = ["总监", "经理", "负责人", "主管", "组长", "工程师", "VP", "Head", "Director", "Manager", "Lead"]
            let isRole = roleWords.contains { newLabel.localizedCaseInsensitiveContains($0) }
            if isRole {
                let oldPhrase = "在" + oldName + "项目中"
                let newPhrase = "在" + newName + "任职期间"
                if text.contains(oldPhrase) {
                    text = text.replacingOccurrences(of: oldPhrase, with: newPhrase)
                } else {
                    text = text.replacingOccurrences(of: oldName, with: newName)
                }
            } else {
                text = text.replacingOccurrences(of: oldName, with: newName)
            }
            keywordDrafts[term] = text
            keywordProjectNote[term] = L10n("Replaced “{0}” with “{1}” in the text.", oldName, newName)
        } else if oldName == newName {
            keywordProjectNote[term] = nil
        } else {
            keywordProjectNote[term] = L10n("Couldn't find the old project name in the text — please check it.")
        }
    }

    /// r102：当前选中的项目单元 ID（空 = 未指定/自定义项目）。
    private func currentProjectLabel(_ term: String, sug: V71KeywordSuggestion?) -> String {
        let sel = selectedProjectID(term)
        if sel == "__none__" { return L10n("Other (not on the resume)") }
        if sel.isEmpty { return sug?.project_title ?? L10n("Project") }
        if let u = (review?.anchor_units ?? []).first(where: { $0.id == sel }) {
            return u.label ?? sel
        }
        return sug?.project_title ?? sel
    }

    private func selectedProjectID(_ term: String) -> String {
        if let v = keywordProjectID[term] { return v }
        if let b = keywordBullet(for: term), let pid = b.project_source_id { return pid }
        return keywordSuggestion(for: term)?.project_source_id ?? ""
    }

    private func isKeywordDiscarded(_ term: String) -> Bool {
        if keywordDiscarded.contains(term) { return true }
        if let b = keywordBullet(for: term), b.discarded == true { return true }
        return false
    }

    /// 进入页面时预填：用户之前确认的 > P1 建议（默认采用）。
    private func prefillKeywordDrafts(_ terms: [String]) {
        for term in terms where !isKeywordDiscarded(term) {
            if !(keywordDrafts[term] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { continue }
            if let b = keywordBullet(for: term), let t = b.text, !t.isEmpty {
                keywordDrafts[term] = t
            } else if let sug = keywordSuggestion(for: term), let d = sug.draft_bullet, !d.isEmpty {
                keywordDrafts[term] = d
            }
        }
    }

    private func adoptAllKeywordSuggestions(_ terms: [String]) {
        keywordDiscarded.removeAll()
        prefillKeywordDrafts(terms)
    }

    private func discardAllKeywordSuggestions(_ terms: [String]) {
        for term in terms { keywordDiscarded.insert(term) }
        for term in terms { keywordDrafts[term] = "" }
    }

    /// r101：一个关键词一张卡——推荐项目 + 推荐理由 + 可编辑草稿 + 弃用。
    @ViewBuilder
    private func keywordSuggestionCard(_ term: String) -> some View {
        let sug = keywordSuggestion(for: term)
        let discarded = isKeywordDiscarded(term)
        let parts = keywordDisplayParts(term)
        V71Card {
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(parts.title).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                    if !parts.note.isEmpty {
                        Text(parts.note).font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                }
                Spacer()
                if sug?.draft_bullet != nil {
                    Button(discarded ? L10n("Restore") : L10n("Discard")) {
                        if discarded {
                            keywordDiscarded.remove(term)
                            if let d = sug?.draft_bullet { keywordDrafts[term] = d }
                        } else {
                            keywordDiscarded.insert(term)
                            keywordDrafts[term] = ""
                        }
                    }
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundColor(discarded ? PP.accentText : PP.red)
                    .accessibilityIdentifier("v71.keyword.toggle.\(term)")
                }
            }
            if let sug, let draft = sug.draft_bullet, !draft.isEmpty {
                HStack(spacing: 6) {
                    Text(discarded ? L10n("Suggestion discarded") : L10n("AI suggestion · adopted"))
                        .font(.system(size: 9, weight: .bold))
                        .foregroundColor(discarded ? PP.textLow : PP.onAccent)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background((discarded ? PP.bgCardHi : PP.green).clipShape(Capsule()))
                    Spacer()
                }
                // r102：项目选择器——默认推荐项目；可换成简历里的其它项目，或「其他（简历里没有的项目）」。
                if let units = review?.anchor_units, !units.isEmpty {
                    // r102：用 Menu 做项目下拉，避免 Picker(.menu) 在卡片里撑开压住文案。
                    Menu {
                        Button(L10n("Recommended: {0}", sug.project_title ?? "-")) {
                            switchProject(term, to: sug.project_source_id ?? "", sug: sug)
                        }
                        Divider()
                        ForEach(units) { u in
                            Button(u.label ?? u.id) {
                                switchProject(term, to: u.id, sug: sug)
                            }
                        }
                        Divider()
                        Button(L10n("Other (not on the resume)")) { switchProject(term, to: "__none__", sug: sug) }
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "folder").font(.system(size: 10))
                            Text(currentProjectLabel(term, sug: sug))
                                .font(.system(size: 11, weight: .semibold))
                                .lineLimit(1).truncationMode(.middle)
                            Image(systemName: "chevron.down").font(.system(size: 9, weight: .bold))
                        }
                        .foregroundColor(PP.accentText)
                        .padding(.horizontal, 8).padding(.vertical, 5)
                        .background(PP.bgCardHi.clipShape(Capsule()))
                    }
                    .accessibilityIdentifier("v71.keyword.project.\(term)")
                    if let note = keywordProjectNote[term], !note.isEmpty {
                        Text(note).font(.system(size: 9)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if selectedProjectID(term) == "__none__" {
                        Text(L10n("You picked a project that is not on the resume — make sure the description matches reality."))
                            .font(.system(size: 9)).foregroundColor(PP.yellow)
                            .fixedSize(horizontal: false, vertical: true)
                    } else if selectedProjectID(term) != (sug.project_source_id ?? "") {
                        Text(L10n("Project changed — update the project name inside the text."))
                            .font(.system(size: 9)).foregroundColor(PP.textLow)
                    }
                } else {
                    Text(L10n("Recommended project: {0}", sug.project_title ?? L10n("from your resume")))
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textHi)
                }
                if let why = sug.rationale, !why.isEmpty {
                    Text(why).font(.system(size: 10)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                let currentDraft = keywordDrafts[term] ?? draft
                if keywordEditing.contains(term) {
                    TextEditor(text: Binding(
                        get: { cleanSuggestionMarkers(keywordDrafts[term] ?? draft) },
                        set: { keywordDrafts[term] = $0 }))
                        .font(.system(size: 12))
                        .scrollContentBackground(.hidden)
                        .foregroundColor(PP.textHi)
                        .frame(minHeight: 84)
                        .padding(4)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                        .accessibilityIdentifier("v71.keyword.draft.\(term)")
                } else {
                    Text(styledSuggestion(currentDraft))
                        .font(.system(size: 12)).foregroundColor(PP.textHi)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("v71.keyword.preview.\(term)")
                }
                HStack(spacing: 10) {
                    Button(keywordEditing.contains(term) ? L10n("Done") : L10n("Edit")) {
                        if keywordEditing.contains(term) { keywordEditing.remove(term) }
                        else { keywordEditing.insert(term) }
                    }
                    .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                    .disabled(discarded)
                    if sug.source == "template" {
                        Text(L10n("Template draft — no exact project match; adjust to reality."))
                            .font(.system(size: 9)).foregroundColor(PP.yellow)
                    }
                    Spacer()
                }
                .opacity(discarded ? 0.5 : 1)
                if discarded {
                    Text(L10n("This keyword will still be added as a generic skill line (otherwise ATS deducts points). Please learn it before the interview."))
                        .font(.system(size: 10)).foregroundColor(PP.yellow)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    Text(L10n("Red numbers are AI suggestions — please change them to your real figures."))
                        .font(.system(size: 9)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if sug?.draft_bullet == nil {
                Text(L10n("No project suggestion for this keyword — add real experience, or it will enter the resume as a generic skill."))
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            // 用户补充的真实素材（保留原能力：有材料时优先用材料）
            Text(L10n("Add your real experience (optional)"))
                .font(.system(size: 10)).foregroundColor(PP.textMid)
            ZStack(alignment: .topLeading) {
                if (noEvidenceMaterials[term] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text(L10n("Describe the project, what you did, and the result."))
                        .font(.system(size: 12)).foregroundColor(PP.textLow)
                        .padding(.horizontal, 8).padding(.vertical, 9)
                }
                TextEditor(text: noEvidenceBinding(term))
                    .font(.system(size: 12))
                    .scrollContentBackground(.hidden)
                    .foregroundColor(PP.textHi)
                    .frame(minHeight: 64)
                    .padding(4)
                    .accessibilityIdentifier("v71.noevidence.material.\(term)")
            }
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
        }
        .accessibilityIdentifier("v71.keyword.card.\(term)")
    }

    /// r98：标题只显示裸词；P1 的内部注解缩成小字说明（不再把「（简历未提供…证据）」当标题）。
    private func keywordDisplayParts(_ raw: String) -> (title: String, note: String) {
        var text = raw
        var note = ""
        // 「产品路线图：简历未明确…」→ 标题「产品路线图」，注解进小字
        if let i = text.firstIndex(where: { $0 == "：" || $0 == ":" }) {
            note = String(text[text.index(after: i)...]).trimmingCharacters(in: .whitespacesAndNewlines)
            text = String(text[text.startIndex..<i])
        }
        // 「（简历未提供…）」同样进小字
        let pattern = "[（(][^）)]*[）)]"
        if let re = try? NSRegularExpression(pattern: pattern) {
            let ns = text as NSString
            let range = NSRange(location: 0, length: ns.length)
            if let m = re.firstMatch(in: text, range: range) {
                let paren = ns.substring(with: m.range)
                let cleaned = paren.trimmingCharacters(in: CharacterSet(charactersIn: "（）()"))
                note = note.isEmpty ? cleaned : note + " · " + cleaned
            }
            text = re.stringByReplacingMatches(in: text, range: range, withTemplate: "")
        }
        let title = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return (title.isEmpty ? raw : title, note)
    }

    private func noEvidenceCard(_ term: String) -> some View {
        let parts = keywordDisplayParts(term)
        return V71Card {
            Text(parts.title)
                .font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            if !parts.note.isEmpty {
                Text(parts.note)
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(L10n("Add your real experience (optional)"))
                .font(.system(size: 10)).foregroundColor(PP.textMid)
            ZStack(alignment: .topLeading) {
                if (noEvidenceMaterials[term] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text(L10n("Describe the project, what you did, and the result."))
                        .font(.system(size: 12)).foregroundColor(PP.textLow)
                        .padding(.horizontal, 8).padding(.vertical, 9)
                }
                TextEditor(text: noEvidenceBinding(term))
                    .font(.system(size: 12))
                    .scrollContentBackground(.hidden)
                    .foregroundColor(PP.textHi)
                    .frame(minHeight: 74)
                    .padding(4)
                    .accessibilityIdentifier("v71.noevidence.material.\(term)")
            }
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
        }
        .accessibilityIdentifier("v71.noevidence.card.\(term)")
    }

    private func noEvidenceBinding(_ term: String) -> Binding<String> {
        Binding(
            get: { noEvidenceMaterials[term] ?? "" },
            set: { noEvidenceMaterials[term] = $0 }
        )
    }

    /// 保存 no_evidence_terms 的真实经历；不填也可继续（后端通用描述兜底）。
    private func submitNoEvidenceTerms() {
        let terms = review?.no_evidence_terms ?? []
        if terms.isEmpty { step = .confirm; return }
        guard !gapsSaving else { return }
        gapsSaving = true
        gapsSaveError = nil
        let items: [[String: String]] = terms.map { term in
            {
                let sug = keywordSuggestion(for: term)
                let draft = (keywordDrafts[term] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let fromSuggestion = !draft.isEmpty && draft == (sug?.draft_bullet ?? "")
                return [
                    "term": term,
                    "user_material": (noEvidenceMaterials[term] ?? "")
                        .trimmingCharacters(in: .whitespacesAndNewlines),
                    "draft_bullet": draft,
                    "project_source_id": {
                        let sel = selectedProjectID(term)
                        return sel == "__none__" ? "" : sel
                    }(),
                    "discarded": isKeywordDiscarded(term) ? "true" : "",
                    "source": fromSuggestion ? "ai_suggestion_default" : (draft.isEmpty ? "" : "user"),
                ]
            }()
        }
        let rid = reviewID
        Task {
            let result = await V71API.shared.saveKeywordGaps(reviewID: rid, items: items)
            await MainActor.run {
                gapsSaving = false
                switch result {
                case .ok:
                    gapsSaveError = nil
                    step = .confirm
                case .fail(let e):
                    gapsSaveError = e.message.isEmpty ? L10n("Please try again.") : e.message
                }
            }
        }
    }

    /// 「must 3/10 已覆盖 · 补齐后 10/10」——补齐后按全部缺口都采用计算。
    private var gapCoverageBar: some View {
        let gaps = review?.keyword_gap ?? []
        let cov = review?.keyword_coverage
        let mustGaps = gaps.filter { ($0.priority ?? "").lowercased() == "must" }
        let total = cov?.must_total ?? mustGaps.count
        let covered = min(cov?.must_covered ?? 0, total)
        let after = min(total, covered + mustGaps.count)
        let currentRatio = total > 0 ? min(1, Double(covered) / Double(total)) : 1
        let afterRatio = total > 0 ? min(1, Double(after) / Double(total)) : 1
        return VStack(alignment: .leading, spacing: 6) {
            Text(L10n("Must-have keywords: {0}/{1} covered · after closing gaps: {2}/{1}", covered, total, after))
                .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textHi)
            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(PP.bgCardHi)
                    Capsule().fill(PP.green.opacity(0.35)).frame(width: geo.size.width * CGFloat(afterRatio))
                    Capsule().fill(PP.green).frame(width: geo.size.width * CGFloat(currentRatio))
                }
            }
            .frame(height: 7)
            .accessibilityIdentifier("v71.kwgap.coverage")
        }
    }

    private func gapCard(_ gap: V71KeywordGap) -> some View {
        let risk = (gap.ats_risk ?? "").lowercased()
        let must = (gap.priority ?? "").lowercased() == "must"
        let expanded = expandedGapTerms.contains(gap.term)
        return V71Card {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(gap.term)
                    .font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                gapRiskBadge(risk)
                Text(must ? L10n("Must-have") : L10n("Nice to have"))
                    .font(.system(size: 8, weight: .semibold))
                    .foregroundColor(must ? PP.accentText : PP.textLow)
                    .padding(.horizontal, 5).padding(.vertical, 2)
                    .background((must ? PP.accent : PP.textLow).opacity(0.12).clipShape(Capsule()))
                Spacer(minLength: 4)
            }
            if let evidence = gap.jd_evidence?.trimmingCharacters(in: .whitespacesAndNewlines), !evidence.isEmpty {
                Text(L10n("JD: {0}", evidence))
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(L10n("Gap statement (editable)"))
                .font(.system(size: 10)).foregroundColor(PP.textMid)
            ZStack(alignment: .topLeading) {
                if (gapStatements[gap.term] ?? gap.gap_statement ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text(L10n("Write the sentence you want to use…"))
                        .font(.system(size: 12)).foregroundColor(PP.textLow)
                        .padding(.horizontal, 8).padding(.vertical, 9)
                }
                TextEditor(text: gapStatementBinding(gap))
                    .font(.system(size: 12))
                    .scrollContentBackground(.hidden)
                    .foregroundColor(PP.textHi)
                    .frame(minHeight: 74)
                    .padding(4)
                    .accessibilityIdentifier("v71.kwgap.statement.\(gap.term)")
            }
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
            if let prompt = gap.user_prompt?.trimmingCharacters(in: .whitespacesAndNewlines), !prompt.isEmpty {
                Text(prompt).font(.system(size: 11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button {
                if expanded { expandedGapTerms.remove(gap.term) } else { expandedGapTerms.insert(gap.term) }
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: expanded ? "chevron.up" : "plus.circle")
                        .font(.system(size: 11, weight: .semibold))
                    Text(expanded ? L10n("Hide my experience") : L10n("Add my experience"))
                        .font(.system(size: 12, weight: .semibold))
                }
                .foregroundColor(PP.accentText)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("v71.kwgap.addmaterial.\(gap.term)")
            if expanded {
                Text(L10n("Your experience (optional)")).font(.system(size: 10)).foregroundColor(PP.textMid)
                ZStack(alignment: .topLeading) {
                    if (gapMaterials[gap.term] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text(L10n("Which project did you use {0} in? What did you do, and what was the result?", gap.term))
                            .font(.system(size: 12)).foregroundColor(PP.textLow)
                            .padding(.horizontal, 8).padding(.vertical, 9)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    TextEditor(text: gapMaterialBinding(gap))
                        .font(.system(size: 12))
                        .scrollContentBackground(.hidden)
                        .foregroundColor(PP.textHi)
                        .frame(minHeight: 74)
                        .padding(4)
                        .accessibilityIdentifier("v71.kwgap.material.\(gap.term)")
                }
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
            }
        }
        .accessibilityIdentifier("v71.kwgap.card.\(gap.term)")
    }

    private func gapRiskBadge(_ risk: String) -> some View {
        let label: String
        let color: Color
        switch risk {
        case "high": label = L10n("High risk"); color = PP.red
        case "medium": label = L10n("Medium risk"); color = PP.yellow
        default: label = L10n("Low risk"); color = PP.textLow
        }
        return Text(label)
            .font(.system(size: 8, weight: .semibold))
            .foregroundColor(color)
            .padding(.horizontal, 5).padding(.vertical, 2)
            .background(color.opacity(0.12).clipShape(Capsule()))
    }

    private func gapStatementBinding(_ gap: V71KeywordGap) -> Binding<String> {
        Binding(
            get: { gapStatements[gap.term] ?? gap.gap_statement ?? "" },
            set: { gapStatements[gap.term] = $0 }
        )
    }

    private func gapMaterialBinding(_ gap: V71KeywordGap) -> Binding<String> {
        Binding(
            get: { gapMaterials[gap.term] ?? "" },
            set: { gapMaterials[gap.term] = $0 }
        )
    }

    /// 保存全部缺口（默认全部采用）；失败只提示、不阻塞——用户可重试或「稍后再说」继续。
    private func submitKeywordGaps() {
        let gaps = review?.keyword_gap ?? []
        if gaps.isEmpty { step = .confirm; return }
        guard !gapsSaving else { return }
        gapsSaving = true
        gapsSaveError = nil
        let items: [[String: String]] = gaps.map { gap in
            [
                "term": gap.term,
                "gap_statement": (gapStatements[gap.term] ?? gap.gap_statement ?? "")
                    .trimmingCharacters(in: .whitespacesAndNewlines),
                "placement": gap.placement ?? "",
                "user_material": (gapMaterials[gap.term] ?? "")
                    .trimmingCharacters(in: .whitespacesAndNewlines),
            ]
        }
        let rid = reviewID
        Task {
            let result = await V71API.shared.saveKeywordGaps(reviewID: rid, items: items)
            await MainActor.run {
                gapsSaving = false
                switch result {
                case .ok(let box):
                    if let updated = box.keyword_gap, !updated.isEmpty {
                        review?.keyword_gap = updated
                    }
                    gapsSaveError = nil
                    step = .confirm
                case .fail(let e):
                    // 不阻塞确认：留在本页显示可重试提示，另给「稍后再说」入口。
                    // 后端保存接口尚未上线时（404）也给人类可读文案，而不是原始 404。
                    if e.message.isEmpty || e.code == "NOT_FOUND" || e.message.contains("404") {
                        gapsSaveError = L10n("Gap saving isn't available right now. You can retry, or continue and save later.")
                    } else {
                        gapsSaveError = e.message
                    }
                }
            }
        }
    }

    // MARK: - 4 确认（P0-C：全选/单卡批准/跳过 + 生成前 checklist）
    private var confirmStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let r = review {
                // QA（仅 env）：只渲染修改卡列表，把 blocked 卡放到首屏截图。
                if !Self.qaOnlyOps {
                summaryCard(r)
                checklistCard
                warningCard
                if let qs = r.questions, !qs.isEmpty {
                    V71Card {
                        HStack {
                            Text(L10n("Facts we need from you")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                            Spacer()
                            Text("\(answeredQuestionCount)/\(qs.count)")
                                .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textMid)
                        }
                        Text(L10n("AI drafted these answers for you — they are adopted by default. Only tap Discard if one is wrong; whatever you keep counts as your confirmation."))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        Text(L10n("You are responsible for the facts in your resume. Edit any number before submitting."))
                            .font(.system(size: 10)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                        HStack(spacing: 10) {
                            Button(L10n("Adopt all suggestions")) { adoptAllSuggestions(qs) }
                                .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                                .accessibilityIdentifier("v71.suggest.adoptAll")
                            Button(L10n("Discard all suggestions")) { discardAllSuggestions(qs) }
                                .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textMid)
                                .accessibilityIdentifier("v71.suggest.discardAll")
                        }
                        ForEach(qs) { q in
                            VStack(alignment: .leading, spacing: 3) {
                                HStack(alignment: .top, spacing: 6) {
                                    Image(systemName: isAnswered(q) ? "checkmark.circle.fill" : "circle")
                                        .font(.system(size: 12))
                                        .foregroundColor(isAnswered(q) ? PP.green : PP.textLow)
                                    Text(cleanObs(q.question ?? q.question_id))
                                        .font(.system(size: 13)).foregroundColor(PP.textHi)
                                    if necessaryQuestionIDs.contains(q.question_id) && !isAnswered(q) {
                                        Text(L10n("Required"))
                                            .font(.system(size: 9, weight: .bold)).foregroundColor(PP.onAccent)
                                            .padding(.horizontal, 5).padding(.vertical, 2)
                                            .background(PP.yellow.clipShape(Capsule()))
                                    }
                                }
                                if let w = q.why_it_matters, !w.isEmpty {
                                    Text(cleanObs(w)).font(.system(size: 11)).foregroundColor(PP.textLow)
                                }
                                if let sug = q.suggested_answer, !sug.isEmpty {
                                    HStack(spacing: 6) {
                                        Text(discardedSuggestions.contains(q.question_id)
                                             ? L10n("Suggestion discarded")
                                             : L10n("AI suggestion · adopted"))
                                            .font(.system(size: 9, weight: .bold))
                                            .foregroundColor(discardedSuggestions.contains(q.question_id) ? PP.textLow : PP.onAccent)
                                            .padding(.horizontal, 6).padding(.vertical, 2)
                                            .background((discardedSuggestions.contains(q.question_id) ? PP.bgCardHi : PP.green)
                                                .clipShape(Capsule()))
                                        Spacer()
                                        Button(discardedSuggestions.contains(q.question_id)
                                               ? L10n("Restore") : L10n("Discard")) {
                                            toggleSuggestion(q)
                                        }
                                        .font(.system(size: 10, weight: .semibold))
                                        .foregroundColor(discardedSuggestions.contains(q.question_id) ? PP.accentText : PP.red)
                                        .accessibilityIdentifier("v71.suggest.toggle.\(q.question_id)")
                                    }
                                    if !discardedSuggestions.contains(q.question_id), let note = q.suggestion_note, !note.isEmpty {
                                        Text(note).font(.system(size: 9)).foregroundColor(PP.textLow)
                                            .fixedSize(horizontal: false, vertical: true)
                                    }
                                }
                                TextField(L10n("Facts only, not wording"), text: Binding(
                                    get: { answers[q.question_id] ?? "" },
                                    set: { answers[q.question_id] = $0 }),
                                    axis: .vertical)
                                    .textFieldStyle(.plain).padding(8)
                                    .background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 8))
                                    .disabled(discardedSuggestions.contains(q.question_id))
                                    .opacity(discardedSuggestions.contains(q.question_id) ? 0.5 : 1)
                            }.padding(.vertical, 4)
                        }
                    }
                }
                }
                if nameGate != nil {
                    nameFixCard
                }
                V71Card {
                    HStack {
                        Text(L10n("Edit cards (approve / skip)")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                        Spacer()
                        Text(L10n("Approved {0}/{1}", approvedVisibleCount, visibleOps.count))
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textMid)
                    }
                    HStack(spacing: 8) {
                        Button(L10n("Select all ready-to-apply edits")) { approveAllReady() }
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        Button(L10n("Skip all")) { approved.removeAll() }
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.red)
                        Spacer()
                    }
                    ForEach(actionableOps) { op in
                        revisionCard(op)
                    }
                    if !unavailableOps.isEmpty {
                        unavailableOpsSection
                    }
                    if let opNotice {
                        Text(opNotice)
                            .font(PP.font(PP.metaSize)).foregroundColor(PP.yellow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                errorInline
                Button { submitAndGenerate() } label: {
                    PPPrimaryButton(title: busy ? L10n("Submitting…") : L10n("Confirm modifications and generate"))
                }
                .buttonStyle(PPPrimaryButtonStyle())
                .disabled(busy || !canSubmit)
                if !canSubmit {
                    Text(blockingReason)
                        .font(.system(size: 11)).foregroundColor(PP.yellow)
                }
            }
        }
        .onAppear {
            guard approved.isEmpty, let ops = review?.revision_operations else { return }
            for op in ops where op.application_status == "ready_to_apply" && op.hidden != true {
                approved.insert(op.revision_id)
            }
            // QA（仅 env）：证明 blocked 卡「回答后即可批准」不再永久灰——自动答第一个 blocked 卡并批准。
            #if DEBUG
            if ProcessInfo.processInfo.environment["PP_V71_QA_FILL_BLOCKED"] == "1",
               let op = ops.first(where: { $0.application_status == "blocked_pending_information" }) {
                for qid in op.question_ids ?? [] { answers[qid] = "QA fixture answer" }
                if (op.question_ids ?? []).isEmpty { userText[op.revision_id] = "QA fixture wording" }
                if canApprove(op) { approved.insert(op.revision_id) }
            }
            #endif
        }
    }

    // MARK: - 5 模板（P0-B：确认后、付费墙前；免费预览，选中 template_id 传给 /generate）
    private var templateStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            if needsLatinNameForReview {
                nameFixCard
            }
            if let r = review {
                summaryCard(r)
                if isStudent {
                    V71Card {
                        Text(L10n("Generate student resume")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                        if let q = studentQuota?.generate {
                            Text(L10n("Student generation credits: {0}/{1} left", q.remaining, q.limit))
                                .font(.system(size: 12)).foregroundColor(PP.textMid)
                                .accessibilityIdentifier("student.quota.generate")
                        } else {
                            Text(L10n("Student generation quota is checked when you generate."))
                                .font(.system(size: 12)).foregroundColor(PP.textMid)
                        }
                        Text(L10n("This uses 1 student generation credit. Retrying the same submission won't charge again; a failed generation is refunded automatically."))
                            .font(.system(size: 12)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        Text(L10n("Report and final resume are in English; Chinese is an input option only."))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                        errorInline
                        Button(L10n("Confirm & generate")) {
                            guard !submissionID.isEmpty else {
                                error = L10n("Confirm and save your edits before generating the full resume.")
                                return
                            }
                            showGenerateConfirm = true
                        }
                        .buttonStyle(.borderedProminent).tint(PP.accentText)
                        .disabled(busy || submissionID.isEmpty)
                        Button(L10n("Back to edits")) { step = .confirm }.buttonStyle(.bordered)
                    }
                } else {
                V71Card {
                    HStack(alignment: .firstTextBaseline) {
                        Text(L10n("Choose a template")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                        Spacer()
                        Text(L10n("{0} ATS-safe templates", V71TemplateCatalog.choices.count))
                            .font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                    Text(L10n("All {0} templates render on the server. Previewing and switching are free; generation credits are only checked when you tap “Confirm & generate”.", V71TemplateCatalog.choices.count))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    // r63 (#3)：前面 3 个旧模板已并入 20 模板目录（与导出页同一份 templates.json），
                    // 横向可滚动；点「Choose template」打开与导出页同一个全屏选择器。
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 10) {
                            ForEach(V71TemplateCatalog.choices) { c in
                                Button { selectedTemplateID = c.id } label: {
                                    VStack(alignment: .leading, spacing: 4) {
                                        V71TemplateMini(templateID: c.id)
                                        Text(c.displayName)
                                            .font(.system(size: 11, weight: .semibold))
                                            .foregroundColor(PP.textHi)
                                            .lineLimit(1)
                                        Text(c.isATS ? L10n("ATS-safe") : L10n("Human-first"))
                                            .font(.system(size: 8, weight: .semibold))
                                            .foregroundColor(c.isATS ? PP.green : PP.yellow)
                                    }
                                    .padding(8)
                                    .frame(width: 104, alignment: .leading)
                                    .background((selectedTemplateID == c.id ? PP.accentSoft : PP.bgCardHi)
                                        .clipShape(RoundedRectangle(cornerRadius: 10)))
                                    .overlay(RoundedRectangle(cornerRadius: 10)
                                        .stroke(selectedTemplateID == c.id ? PP.accent.opacity(0.6) : Color.clear, lineWidth: 1))
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("v71.template.\(c.id)")
                            }
                        }
                        .padding(.vertical, 2)
                    }
                    HStack(spacing: 8) {
                        Text(L10n("Current template: {0}", selectedTemplateName))
                            .font(.system(size: 11)).foregroundColor(PP.textLow)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        Button(L10n("Free preview")) {
                            previewTemplate = V71TemplateInfo(id: selectedTemplateID, name: selectedTemplateName)
                        }
                        .font(.system(size: 10, weight: .semibold)).foregroundColor(PP.accentText)
                        Button(L10n("Choose template ({0})", V71TemplateCatalog.choices.count)) {
                            showTemplateChooser = true
                        }
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                    }
                }
                V71Card {
                    Text(L10n("Confirm before generating")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                    if let q = generateQuota, let left = q.generate_remaining {
                        Text(L10n("{0} generation credits left this month", left)).font(.system(size: 12)).foregroundColor(PP.textMid)
                    }
                    Text(L10n("This uses 1 generation credit. Retrying the same submission, retrying after failure, or switching templates won't charge again; a failed generation is refunded automatically."))
                        .font(.system(size: 12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(inputMode == .zh
                         ? L10n("Final resume language: Chinese (name, company and school stay in Chinese; report language doesn't affect the resume)")
                         : L10n("Final resume language: English (name, company and school in English; report language doesn't affect the resume)"))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                        .accessibilityIdentifier("v71.template.resume.language")
                    Text(L10n("Current template: {0}", selectedTemplateName)).font(.system(size: 11)).foregroundColor(PP.textLow)
                    errorInline
                    Button(L10n("Confirm & generate")) {
                        guard !submissionID.isEmpty else {
                            error = L10n("Confirm and save your edits before generating the full resume.")
                            return
                        }
                        showGenerateConfirm = true
                    }
                    .buttonStyle(.borderedProminent).tint(PP.accentText)
                    .disabled(busy || submissionID.isEmpty)
                    Button(L10n("Back to edits")) { step = .confirm }.buttonStyle(.bordered)
                }
                }
            }
        }
        .onAppear { Task { await loadGenerateQuota(); if isStudent { await loadStudentQuota() } } }
    }

    private func summaryCard(_ r: V71Review) -> some View {
        V71Card {
            Text(isStudent
                 ? L10n("Student review · {0} findings · {1} questions · {2} edits", r.findings?.count ?? 0, r.questions?.count ?? 0, visibleOps.count)
                 : L10n("5 reviewers · {0} questions · {1} edits · {2} approved", r.findings?.count ?? 0, visibleOps.count, approvedVisibleCount))
                .font(.system(size: 13, weight: .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 8) {
                countPill(L10n("Ready to apply"), readyCount, PP.green)
                countPill(L10n("Needs review"), requiresCount, PP.yellow)
                countPill(L10n("Blocked"), blockedCount, PP.red)
                countPill(L10n("Skipped"), skippedOps.count, PP.textMid)
            }
            if !submissionID.isEmpty {
                Text(isStudent ? L10n("Edits saved · Continue to generate") : L10n("Edits saved · Continue to templates"))
                    .font(.system(size: 11)).foregroundColor(PP.green)
            }
        }
    }

    private func countPill(_ label: String, _ n: Int, _ color: Color) -> some View {
        VStack(spacing: 1) {
            Text("\(n)").font(.system(size: 15, weight: .bold)).foregroundColor(color)
            Text(label).font(.system(size: 9)).foregroundColor(PP.textLow)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 5)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
    }

    /// P0-C：生成前 checklist（姓名 / 至少 1 批准 / 必要答案 / 冲突 / 阻塞）。
    private var checklistCard: some View {
        V71Card {
            Text(L10n("Pre-generation check")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
            checklistRow(nameGate == nil,
                         L10n("Name confirmed"), nameGate != nil ? L10n("Needs an English or pinyin name") : L10n("Added"))
            checklistRow(!approved.isEmpty, L10n("Approve at least 1 edit"), L10n("{0} approved", approvedVisibleCount))
            checklistRow(unansweredNecessaryQuestions.isEmpty, L10n("Required facts answered"),
                         L10n("{0} missing", unansweredNecessaryQuestions.count))
            checklistRow(conflictCount == 0, L10n("No conflicting edits"), L10n("{0} conflicts", conflictCount))
            checklistRow(blockedCount == 0 || blockedOps.allSatisfy { !approved.contains($0.revision_id) },
                         L10n("Blocked edits unapproved"), L10n("{0} blocked", blockedCount))
        }
    }

    private func checklistRow(_ ok: Bool, _ title: String, _ detail: String) -> some View {
        HStack(spacing: 8) {
            Image(systemName: ok ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                .font(.system(size: 13)).foregroundColor(ok ? PP.green : PP.yellow)
            Text(title).font(.system(size: 12)).foregroundColor(PP.textHi)
            Spacer()
            Text(detail).font(.system(size: 10)).foregroundColor(ok ? PP.textLow : PP.yellow)
        }
    }

    @ViewBuilder private var warningCard: some View {
        let allUnanswered = unansweredQuestions.count
        if allUnanswered > 0 || blockedCount > 0 || conflictCount > 0 || !skippedOps.isEmpty || !unansweredNecessaryQuestions.isEmpty {
            V71Card {
                Text(L10n("Heads-up")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                HStack(spacing: 6) {
                    if allUnanswered > 0 { warningBadge(L10n("{0} unanswered questions", allUnanswered), PP.yellow) }
                    if !unansweredNecessaryQuestions.isEmpty { warningBadge(L10n("{0} required answers missing", unansweredNecessaryQuestions.count), PP.red) }
                    if blockedCount > 0 { warningBadge(L10n("{0} blocked", blockedCount), PP.red) }
                    if conflictCount > 0 { warningBadge(L10n("{0} conflicts", conflictCount), PP.red) }
                    if !skippedOps.isEmpty { warningBadge(L10n("{0} skipped", skippedOps.count), PP.textMid) }
                }
                if !blockedOps.isEmpty {
                    Text(L10n("Blocked (missing facts — can't approve yet)")).font(.system(size: 11, weight: .semibold)).foregroundColor(PP.red)
                    ForEach(blockedOps) { op in
                        Text("· " + cleanObs(op.original_text ?? op.reason ?? op.revision_id))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                    }
                }
                if !skippedOps.isEmpty {
                    DisclosureGroup(L10n("{0} skipped", skippedOps.count)) {
                        ForEach(skippedOps) { op in
                            Text("· " + cleanObs(op.original_text ?? op.reason ?? op.revision_id))
                                .font(.system(size: 11)).foregroundColor(PP.textLow)
                        }
                    }
                    .font(.system(size: 11)).foregroundColor(PP.textMid)
                }
            }
        }
    }

    private func warningBadge(_ text: String, _ color: Color) -> some View {
        Text(text)
            .font(.system(size: 10, weight: .semibold)).foregroundColor(color)
            .padding(.horizontal, 7).padding(.vertical, 3)
            .background(color.opacity(0.12).clipShape(Capsule()))
    }

    private func revisionCard(_ op: V71Operation) -> some View {
        let isApproved = approved.contains(op.revision_id)
        let canApproveNow = canApprove(op)
        let replacement = userText[op.revision_id] ?? op.replacement_text ?? ""
        let editing = editingRevisionID == op.revision_id
        let qids = op.question_ids ?? []
        return VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(op.priority ?? "").font(PP.font(PP.captionSize, .bold)).foregroundColor(PP.red)
                Text(op.statusLabel)
                    .font(PP.font(PP.captionSize, .semibold))
                    .foregroundColor(statusColor(op.application_status))
                Spacer()
                if isApproved { PPBadge(text: L10n("Approved"), tint: PP.green) }
            }
            if let o = op.original_text, !o.isEmpty {
                Text(cleanObs(o)).font(PP.font(PP.metaSize)).foregroundColor(PP.textLow).strikethrough()
            }
            if editing {
                // r45b：编辑措辞 → 保存写 userText[revision_id]（submit 已有该通道，后端不用改）
                TextEditor(text: $revisionDraft)
                    .scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                    .font(PP.font(PP.bodySmSize))
                    .frame(minHeight: 88)
                    .padding(6)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                    .accessibilityIdentifier("revision.edit.\(op.revision_id)")
                HStack(spacing: 10) {
                    Button {
                        userText[op.revision_id] = revisionDraft
                        editingRevisionID = nil
                        opNotice = L10n("Wording saved — you can approve this edit.")
                    } label: {
                        Text(L10n("Save wording"))
                            .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.onAccent)
                            .padding(.horizontal, 12).frame(minHeight: 40)
                            .background(PP.accent.clipShape(Capsule()))
                    }
                    .buttonStyle(.plain)
                    Button(L10n("Cancel")) { editingRevisionID = nil }
                        .font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                        .frame(minHeight: 40)
                }
            } else if !replacement.isEmpty {
                Text(cleanObs(replacement)).font(PP.font(PP.bodySmSize)).foregroundColor(PP.green)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let reason = op.reason, !reason.isEmpty {
                Text(cleanObs(reason)).font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let tokens = op.placeholder_tokens, !tokens.isEmpty {
                Text(L10n("Contains {0} placeholders to confirm: {1}", tokens.count,
                         tokens.prefix(2).map { cleanObs($0.token) }.joined(separator: L10nPunct.list)))
                    .font(PP.font(PP.captionSize)).foregroundColor(PP.yellow)
            }
            // r45b：卡内直接回答关联事实问题（回答后 canApprove 立即为真）
            if !qids.isEmpty && !isApproved {
                VStack(alignment: .leading, spacing: 6) {
                    Text(op.application_status == "blocked_pending_information"
                         ? L10n("Blocked — the resume doesn't contain these facts yet:")
                         : L10n("Confirm these facts before approving:"))
                        .font(PP.font(PP.metaSize, .semibold))
                        .foregroundColor(op.application_status == "blocked_pending_information" ? PP.red : PP.yellow)
                    ForEach(qids, id: \.self) { qid in
                        VStack(alignment: .leading, spacing: 3) {
                            Text(questionText(qid))
                                .font(PP.font(PP.metaSize)).foregroundColor(PP.textHi)
                                .fixedSize(horizontal: false, vertical: true)
                            TextField(L10n("Facts only, not wording"), text: Binding(
                                get: { answers[qid] ?? "" },
                                set: { answers[qid] = $0 }))
                                .textFieldStyle(.plain)
                                .font(PP.font(PP.metaSize))
                                .padding(8)
                                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                                .focused($focusedQuestionID, equals: qid)
                                .accessibilityIdentifier("revision.answer.\(qid)")
                        }
                    }
                }
                .padding(8)
                .background(PP.yellow.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 8)))
            }
            HStack(spacing: 10) {
                Button {
                    // 不 disable：点了才给原因（避免“灰按钮点不动”）
                    guard canApprove(op) else { opNotice = blockingReasonForOp(op); return }
                    toggleApprove(op, true)
                    opNotice = nil
                } label: {
                    Text(L10n("Approve"))
                        .font(PP.font(PP.metaSize, .semibold))
                        .foregroundColor(isApproved ? PP.onColor : (canApproveNow ? PP.green : PP.textLow))
                        .padding(.horizontal, 12).frame(minHeight: 40)
                        .background((isApproved ? PP.green : (canApproveNow ? PP.green.opacity(0.12) : PP.bgCardHi))
                            .clipShape(Capsule()))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("revision.approve.\(op.revision_id)")
                Button {
                    editingRevisionID = editing ? nil : op.revision_id
                    revisionDraft = replacement
                } label: {
                    Text(editing ? L10n("Editing…") : L10n("Edit wording"))
                        .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 12).frame(minHeight: 40)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("revision.editBtn.\(op.revision_id)")
                Button {
                    toggleApprove(op, false)
                } label: {
                    Text(L10n("Skip"))
                        .font(PP.font(PP.metaSize, .semibold))
                        .foregroundColor(!isApproved ? PP.textHi : PP.textLow)
                        .padding(.horizontal, 12).frame(minHeight: 40)
                        .background((!isApproved ? PP.bgCardHi : Color.clear).clipShape(Capsule()))
                }
                .buttonStyle(.plain)
                Spacer(minLength: 0)
            }
        }
        .padding(.vertical, 6)
        .id("op.\(op.revision_id)")
    }

    private func numberWarningCard(_ warnings: [V71NumberWarning]) -> some View {
        V71Card {
            Text(L10n("These numbers have no source — please fix them")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.yellow)
            Text(L10n("Your resume was generated as usual, but these numbers weren't found in your original resume, your answers, or the rewrite evidence, and can't be derived from them. Export uses your edits."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(warnings) { w in
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline) {
                        Text("· " + (w.number ?? "?")).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                        Spacer()
                        Button(L10n("Edit")) {
                            editValue = ""
                            editNote = nil
                            editingWarning = w
                        }
                        .font(.system(size: 11, weight: .semibold))
                        .buttonStyle(.bordered)
                    }
                    if let r = w.reason, !r.isEmpty {
                        Text(r).font(.system(size: 10)).foregroundColor(PP.yellow)
                    }
                    if let c = w.context, !c.isEmpty {
                        Text(L10n("Context:") + c).font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                }
                .padding(.vertical, 2)
            }
            Button(L10n("Copy edit guide")) {
                let lines = warnings.map { w in
                    "- \(w.number ?? "?"): \(w.reason ?? "") \(w.context.map { "｜\($0)" } ?? "")"
                }
                UIPasteboard.general.string = L10n("These numbers have no source — please fix them:\n") + lines.joined(separator: "\n")
            }
            .buttonStyle(.bordered)
        }
    }

    /// r16：单条数字的修改 sheet（替换值或删除；留空=删除）。
    @ViewBuilder
    private func numberEditSheet(_ w: V71NumberWarning) -> some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    V71Card {
                        Text(L10n("Edit this number")).font(.system(size: 18, weight: .bold)).foregroundColor(PP.textHi)
                        Text(L10nPunct.quoted(w.number ?? "?")).font(.system(size: 20, weight: .bold)).foregroundColor(PP.yellow)
                        if let c = w.context, !c.isEmpty {
                            Text(L10n("Context:") + c).font(.system(size: 12)).foregroundColor(PP.textMid)
                        }
                        if let r = w.reason, !r.isEmpty {
                            Text(r).font(.system(size: 11)).foregroundColor(PP.textLow)
                        }
                    }
                    V71Card {
                        Text(L10n("Replace with (leave blank to remove)")).font(.system(size: 12)).foregroundColor(PP.textMid)
                        TextField(L10n("e.g. 42% / 120 people / leave blank to remove"), text: $editValue)
                            .textFieldStyle(.plain)
                            .padding(10).background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 8))
                        Text(L10n("Only replaces the exact text “{0}” in the resume. No model call and no generation credit used.", w.number ?? ""))
                            .font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                    if let editNote {
                        Text(editNote).font(.system(size: 12)).foregroundColor(PP.red)
                    }
                    Button {
                        applyNumberEdit(w, to: editValue)
                    } label: {
                        PPPrimaryButton(title: editBusy ? L10n("Saving…") : L10n("Save replacement"))
                    }
                    .disabled(editBusy)
                    Button {
                        applyNumberEdit(w, to: "")
                    } label: {
                        Text(L10n("Remove this number")).font(.system(size: 13, weight: .semibold)).foregroundColor(PP.red)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .background(PP.red.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                    .disabled(editBusy)
                    Button(L10n("Cancel")) { editingWarning = nil }.buttonStyle(.bordered)
                }.padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Fix numbers"))
            .navigationBarTitleDisplayMode(.inline)
            .ppKeyboardDone()
        }
            }

    private func applyNumberEdit(_ w: V71NumberWarning, to value: String) {
        guard let num = w.number, !num.isEmpty else { return }
        let to = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if !to.isEmpty && to == num { editNote = L10n("The replacement is identical to the original — no change needed."); return }
        editBusy = true; editNote = nil
        Task {
            let r = await V71API.shared.editRewrite(id: rewriteID, edits: [["from": num, "to": to]])
            await MainActor.run {
                editBusy = false
                switch r {
                case .ok(let e):
                    rewrite?.full_text = e.full_text
                    rewrite?.number_warnings = e.number_warnings
                    numberEditNote = L10n("Updated: {0} → {1} (export uses the new text)", num, to.isEmpty ? L10n("Delete") : to)
                    editingWarning = nil
                    editValue = ""
                case .fail(let err):
                    editNote = err.message
                }
            }
        }
    }

    /// r98：真正的"已生成"= 状态 done 且版本 id 已落库。
    private var rewriteReady: Bool {
        guard let rw = rewrite else { return false }
        guard rw.status == "done" else { return false }
        return !(rw.new_history_id ?? "").isEmpty
    }

    // MARK: - r109 1+1 模板与预览

    private var templatePairCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            V71Card {
                Text(L10n("Pick templates for both versions"))
                    .font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                Text(L10n("Same content, two renders: an ATS-friendly resume for online applications, and a designed one for printing/interviews."))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
                templateStrip(title: L10n("① ATS resume (online)"), selection: $atsTemplateID, items: atsTemplates)
                Divider().padding(.vertical, 2)
                templateStrip(title: L10n("② Print resume (offline)"), selection: $printTemplateID, items: visualTemplateItems)
                Button { step = .preview } label: {
                    PPPrimaryButton(title: L10n("Preview both resumes"), height: 46)
                }
                .buttonStyle(PPPrimaryButtonStyle())
                .accessibilityIdentifier("v71.templates.preview")
            }
        }
    }

    private func templateStrip(title: String, selection: Binding<String>, items: [V71TemplateInfo]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textMid)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(items) { tpl in
                        Button { selection.wrappedValue = tpl.id } label: {
                            VStack(spacing: 4) {
                                Image(systemName: "doc.text")
                                    .font(.system(size: 18))
                                    .foregroundColor(tpl.id == selection.wrappedValue ? PP.accentText : PP.textLow)
                                Text(tpl.displayName)
                                    .font(.system(size: 9, weight: tpl.id == selection.wrappedValue ? .semibold : .regular))
                                    .foregroundColor(tpl.id == selection.wrappedValue ? PP.accentText : PP.textMid)
                                    .lineLimit(1)
                                    .frame(width: 76)
                            }
                            .padding(.vertical, 8)
                            .background(tpl.id == selection.wrappedValue ? PP.accentSoft : PP.bgCardHi)
                            .clipShape(RoundedRectangle(cornerRadius: 9))
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
    }

    /// 打印版模板：视觉版式（侧栏/时间线/杂志等），与 HTML 预览同源。
    private var visualTemplateItems: [V71TemplateInfo] {
        visualTemplates.map { V71TemplateInfo(id: $0.id, name: $0.nameZH, name_en: $0.nameEN) }
    }

    /// ATS 主简历：只列 ATS 安全模板（单栏、无图形）。
    private var atsTemplates: [V71TemplateInfo] {
        let ats = exportTemplates.filter { ($0.category ?? "").uppercased() == "ATS" || $0.ats_safe == true }
        return ats.isEmpty ? exportTemplates : ats
    }

    private var previewStep: some View {
        VStack(alignment: .leading, spacing: 14) {
            V71Card {
                HStack {
                    Text(L10n("① ATS resume")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Button(L10n("Export PDF")) { exportPreviewPDF(templateID: atsTemplateID, name: "resume-ats") }
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        .disabled(previewExporting)
                }
                ResumePDFPreview(document: atsPDF.document)
                    .frame(height: 460)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
                if atsPDF.loading { ProgressView().tint(PP.accentText) }
                if let e = atsPDF.error { Text(e).font(.system(size: 10)).foregroundColor(PP.red) }
            }
            V71Card {
                HStack {
                    Text(L10n("② Print resume")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Button(L10n("Export PDF")) { exportPrintPDF() }
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        .disabled(previewExporting)
                }
                // r116：打印版用整套视觉模板（侧栏/时间线/杂志），全屏预览与导出同一 DOM。
                Button {
                    showPrintPreview = true
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "doc.richtext")
                        Text(L10n("Open full-screen print preview"))
                        Spacer()
                        Image(systemName: "chevron.right").font(.system(size: 10))
                    }
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundColor(PP.accentText)
                    .padding(12)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("v71.print.fullscreen")
            }
            if let e = previewError {
                Text(e).font(.system(size: 11)).foregroundColor(PP.red)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(L10n("Preview is free. Export / print requires a standard membership."))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
            Button(L10n("Back to full resume")) { step = .result }
                .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 40)
        }
        .onAppear { loadPreviewPages() }
        .onChange(of: atsTemplateID) { _, _ in loadPreviewPages() }
        .onChange(of: printTemplateID) { _, _ in loadPreviewPages() }
        .sheet(item: $previewShare) { item in V71ShareSheet(url: item.url) }
        .sheet(isPresented: $showPrintPreview) {
            NavigationStack {
                VisualResumeView(rewriteID: rewriteID, initialTemplateID: printTemplateID)
            }
        }
    }

    /// r110：预览 = 与导出完全同源的 PDF（同一 renderer + 同一模板 id）。
    private func loadPreviewPages() {
        guard let token = app.api.accessToken, !token.isEmpty else {
            previewError = L10n("Please sign in again to preview.")
            return
        }
        previewError = nil
        atsPDF.load(baseURL: app.api.baseURL, rewriteID: rewriteID, templateID: atsTemplateID, token: token)
        // 打印版：同一份内容的 visual HTML（侧栏/时间线等），预览与导出使用同一 DOM。
        var comps = URLComponents(url: app.api.baseURL, resolvingAgainstBaseURL: false)
        comps?.path = "/api/resume/rewrites/\(rewriteID)/visual"
        comps?.queryItems = [
            URLQueryItem(name: "template", value: printTemplateID),
            URLQueryItem(name: "paper", value: "a4"),
        ]
        if let url = comps?.url {
            var req = URLRequest(url: url)
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
            req.cachePolicy = .reloadIgnoringLocalCacheData
            printLoading = true
            printWebView.load(req)
        }
    }

    /// 打印版导出：与预览同一个 WKWebView 的 print formatter → A4 PDF。
    private func exportPrintPDF() {
        guard !previewExporting, !printLoading else { return }
        previewExporting = true; previewError = nil
        guard let data = renderPrintPDF(webView: printWebView) else {
            previewExporting = false
            previewError = L10n("Export failed.")
            return
        }
        let name = "resume-print-\(printTemplateID).pdf"
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
        do {
            try data.write(to: url, options: .atomic)
            previewExporting = false
            previewShare = V71ShareItem(url: url)
        } catch {
            previewExporting = false
            previewError = L10n("Could not write the PDF file.")
        }
    }

    /// A4 PDF（72dpi，A4 210×297mm），与 VisualResumeView 的打印导出口径一致。
    private func renderPrintPDF(webView: WKWebView) -> Data? {
        let pt: CGFloat = 72
        let mm = pt / 25.4
        let paper = CGSize(width: 210 * mm, height: 297 * mm)
        let margin = 12 * mm
        let paperRect = CGRect(origin: .zero, size: paper)
        let printable = paperRect.insetBy(dx: margin, dy: margin)
        let renderer = UIPrintPageRenderer()
        renderer.addPrintFormatter(webView.viewPrintFormatter(), startingAtPageAt: 0)
        renderer.setValue(NSValue(cgRect: paperRect), forKey: "paperRect")
        renderer.setValue(NSValue(cgRect: printable), forKey: "printableRect")
        renderer.prepare(forDrawingPages: NSRange(location: 0, length: renderer.numberOfPages))
        guard renderer.numberOfPages > 0 else { return nil }
        let data = NSMutableData()
        UIGraphicsBeginPDFContextToData(data, paperRect, nil)
        defer { UIGraphicsEndPDFContext() }
        for page in 0..<renderer.numberOfPages {
            UIGraphicsBeginPDFPage()
            renderer.drawPage(at: page, in: paperRect)
        }
        return data as Data
    }

    private func exportPreviewPDF(templateID: String, name: String) {
        guard !previewExporting else { return }
        previewExporting = true; previewError = nil
        Task {
            let r = await V71API.shared.exportRewrite(id: rewriteID, format: "pdf", templateID: templateID)
            await MainActor.run {
                previewExporting = false
                switch r {
                case .ok(let file):
                    let url = FileManager.default.temporaryDirectory.appendingPathComponent("\(name)-\(templateID).pdf")
                    do {
                        try file.data.write(to: url, options: .atomic)
                        previewShare = V71ShareItem(url: url)
                    } catch {
                        previewError = L10n("Could not write the PDF file.")
                    }
                case .fail(let e):
                    previewError = e.message.isEmpty ? L10n("Export failed.") : e.message
                }
            }
        }
    }

    private func loadVisualTemplates() async {
        let r: APIResult<VisualTemplateListBox> = await app.api.request("GET", "/api/resume/visuals")
        guard case .ok(let box) = r, !box.templates.isEmpty else { return }
        visualTemplates = box.templates.map {
            VisualTemplateInfo(id: $0.id, nameEN: $0.name_en ?? $0.name, nameZH: $0.name_zh ?? $0.name)
        }
    }

    /// r110：模板列表来自导出接口（与导出同一个模板族），不再用 visual 模板。
    private func loadExportTemplates() async {
        let r = await V71API.shared.resumeDetail(id: rewriteID)
        guard case .ok(let detail) = r, let list = detail.templates, !list.isEmpty else { return }
        exportTemplates = list
        if !list.contains(where: { $0.id == atsTemplateID }) { atsTemplateID = list[0].id }
        if !list.contains(where: { $0.id == printTemplateID }) {
            printTemplateID = list.first(where: { ($0.category ?? "") != "ATS" })?.id ?? list[0].id
        }
    }

    // MARK: - 6 结果
    private var resultStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            if rewriteFailed {
                generationFailedCard
            } else if rewriteTimedOut && (rewrite?.status == "queued" || rewrite?.status == "running") {
                generationTimeoutCard
            }
            // r98：只有真正落盘（status=done 且有 history_id）才显示"已生成"。
            // 旧实现只要 status != failed 就展示成功卡，排队/生成中/失败前一瞬间都会骗用户。
            if !rewriteReady && !rewriteFailed {
                V71Card {
                    HStack(spacing: 8) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Generating your full resume…"))
                            .font(.system(size: 14, weight: .semibold)).foregroundColor(PP.textHi)
                    }
                    Text(L10n("This usually takes 1–3 minutes. You can leave this screen and come back — the version will appear under Resume."))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityIdentifier("v71.result.generating")
            }
            if rewriteReady {
                templatePairCard
            }
            if rewriteReady, let rw = rewrite {
                if let n = numberEditNote {
                    Text(n).font(.system(size: 12)).foregroundColor(PP.green)
                }
                if let nw = rw.number_warnings, !nw.isEmpty {
                    numberWarningCard(nw)
                }
                V71Card {
                    // r18b：内部 ver_... 不出现在用户面；用版本线计数给出「新版本 vN」。
                    Text(versionCount.map { L10n("Your full resume is ready · Version v{0}", $0) } ?? L10n("Your full resume is ready"))
                        .font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                        .accessibilityIdentifier("v71.result.generated")
                    Text(isStudent
                         ? L10n("Final resume: English")
                         : (inputMode == .zh ? L10n("Final resume: Chinese") : L10n("Final resume: English (US roles)")))
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        .accessibilityIdentifier("v71.result.resume.language")
                    if let cs = rw.changes_summary, !cs.isEmpty {
                        Text(L10n("Change summary")).font(.system(size: 12, weight: .bold)).foregroundColor(PP.textMid)
                        ForEach(cs, id: \.self) { Text("· " + $0).font(.system(size: 12)).foregroundColor(PP.textHi) }
                    }
                    if let ws = rw.warnings, !ws.isEmpty {
                        ForEach(ws, id: \.self) { w in
                            Text("⚠️ " + warningText(w)).font(.system(size: 11)).foregroundColor(PP.yellow)
                        }
                    }
                }
                if isStudent && ProcessInfo.processInfo.environment["PP_V71_QA_HIDE_FULLTEXT"] == "1" {
                    // QA（仅 env）：隐藏完整版长正文，让学生导出面板进入首屏（1+1 入口已移除）。
                    if rw.status == "done" || rw.status == "needs_attention" {
                        StudentV2ExportPanel(rewriteID: rewriteID)
                    }
                } else if isStudent {
                    V71Card {
                        Text(L10n("Full resume")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                        Text(rw.full_text ?? "").font(.system(size: 12)).foregroundColor(PP.textHi).textSelection(.enabled)
                    }
                    if rw.status == "done" || rw.status == "needs_attention" {
                        // 学生 v2 当前只支持 JSON/text；PDF/DOCX 后续接入。
                        StudentV2ExportPanel(rewriteID: rewriteID)
                    }
                } else {
                    V71Card {
                        Text(L10n("Full resume")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                        Text(rw.full_text ?? "").font(.system(size: 12)).foregroundColor(PP.textHi).textSelection(.enabled)
                    }
                    if rw.status == "done" || rw.status == "needs_attention" {
                        // v7.1 r12：真实可用的交付路径——服务端渲染 PDF/DOCX + 换模板（不重跑模型）。
                        V71ExportPanel(rewriteID: rewriteID, selectedTemplateID: $selectedTemplateID)
                    }
                }
                if rw.status == "failed" && isStudent && studentGenerateCharged {
                    Text(L10n("Student generation failed; the generation credit was refunded automatically."))
                        .font(.system(size: 11)).foregroundColor(PP.yellow)
                        .padding(8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(PP.yellow.opacity(0.10))
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                }
                Button(L10n("Copy full text")) {
                    UIPasteboard.general.string = rw.full_text ?? ""
                }.buttonStyle(.bordered)
                // r43b：再评一次 → 回 Step0，换新 idempotency_key（旧 key 的服务端幂等记录不串）。
                Button(L10n("Review again")) { startNewRound() }.buttonStyle(.bordered)
                Button(L10n("Done")) { dismiss() }.buttonStyle(.bordered)
            } else {
                ProgressView(L10n("Generating…")).foregroundColor(PP.textMid)
            }
        }
        .task {
            await loadVersionCount()
            await loadResultTemplateIfNeeded()
            #if DEBUG
            if ProcessInfo.processInfo.environment["PP_V71_QA_TEMPLATE_CHOOSER"] == "1" {
                // QA（仅 DEBUG）：打开 20 模板选择器供截图验证；不改变用户选择/不写偏好。
                Task { @MainActor in
                    try? await Task.sleep(nanoseconds: 1_000_000_000)
                    showTemplateChooser = true
                }
            }
            #endif
        }
        .sheet(isPresented: $showTemplateChooser) {
            V71TemplateChooserSheet(selected: selectedTemplateID) { id in
                selectedTemplateID = id
            }
        }
        .onChange(of: selectedTemplateID) { _, newValue in
            persistTemplateSelection(newValue)
        }
    }

    // MARK: - r45e 投递版 1+1（只读 master；独立权益/独立表）

    /// 完整版 P2 的 history 是投递版唯一事实源；没有 history 就不能生成。
    private var tailorHistoryID: String { rewrite?.new_history_id ?? "" }
    private var isTailorDone: Bool { tailor?.status == "done" }

    private func templateName(for id: String) -> String {
        // r63 (#3)：20 模板目录优先（同一份 templates.json），旧 id 由 catalog 统一归一化。
        if let c = V71TemplateCatalog.choice(id) { return c.displayName }
        // r47a：别名映射——旧 3 个 id（服务端/历史数据）统一折到本地 t01/t05/t09，
        // 再取 TemplateSpec（中文 name / 英文 en），避免英文界面出现「哈佛经典」。
        let alias = ["ats_classic": "t01", "modern": "t05", "executive": "t09"][id] ?? id
        if let spec = Self.templateSpecs.first(where: { $0.id == alias }) {
            let en = spec.en.isEmpty ? spec.name : spec.en
            return LocalizationManager.shared.isChinese ? spec.name : en
        }
        // 服务端模板列表（带 name_en）兜底；localized 版本优先。
        if let t = resultTemplates.first(where: { $0.id == id }) { return t.displayName }
        if let t = V71TemplateInfo.defaults.first(where: { $0.id == id }) { return t.displayName }
        return id
    }

    /// 模板选择统一在结果页落库（只改 rewrite_runs.template_id，不调模型）；失败不阻断导出。
    private func persistTemplateSelection(_ id: String) {
        guard !id.isEmpty, !rewriteID.isEmpty, id != persistedTemplateID else { return }
        persistedTemplateID = id
        Task { _ = await V71API.shared.setRewriteTemplate(rewriteID: rewriteID, templateID: id) }
    }

    /// 结果页模板以服务端 rewrite_runs.template_id 为准（含 t01…t20），投递版生成时随请求带上。
    private func loadResultTemplateIfNeeded() async {
        guard !isStudent, !rewriteID.isEmpty else { return }
        defer { templateReady = true }
        if case .ok(let d) = await V71API.shared.resumeDetail(id: rewriteID) {
            if let list = d.templates, !list.isEmpty { resultTemplates = list }
            if let t = d.template_id, !t.isEmpty {
                // r63 (#3)：服务端历史 id（ats_classic/modern/executive/空）折到 20 模板目录中的有效 id。
                let normalized = V71TemplateCatalog.normalize(t)
                selectedTemplateID = normalized
                persistedTemplateID = normalized
            }
        }
    }

    /// 模板选择在结果页装载完成前（QA 直达/自动生成时）用服务端当前模板兜底，避免 race 落到 ats_classic。
    private func resolveTemplateForTailor() async -> String {
        if templateReady { return selectedTemplateID }
        if !rewriteID.isEmpty,
           case .ok(let d) = await V71API.shared.resumeDetail(id: rewriteID),
           let t = d.template_id, !t.isEmpty {
            let normalized = V71TemplateCatalog.normalize(t)
            selectedTemplateID = normalized
            persistedTemplateID = normalized
            templateReady = true
            return normalized
        }
        return selectedTemplateID
    }

    /// 公司/岗位从本次评审预填（用户仍可改）；QA 可用 env 在直达结果页时补齐。
    private func seedTailorInputs() {
        guard !isStudent else { return }
        #if DEBUG
        // QA 直达结果页时草稿可能带旧岗位；env 显式值优先（仅 DEBUG，正常用户无这些变量）。
        let env = ProcessInfo.processInfo.environment
        if let v = env["PP_V71_TAILOR_COMPANY"], !v.isEmpty {
            tailorCompany = v
        } else if tailorCompany.isEmpty {
            tailorCompany = company
        }
        if let v = env["PP_V71_TAILOR_POSITION"], !v.isEmpty {
            tailorPosition = v
        } else if tailorPosition.isEmpty {
            tailorPosition = targetRole
        }
        if let v = env["PP_V71_TAILOR_JD"], !v.isEmpty { tailorJD = v }
        #else
        if tailorCompany.isEmpty { tailorCompany = company }
        if tailorPosition.isEmpty { tailorPosition = targetRole }
        #endif
    }

    /// QA 钩子（仅 DEBUG + 环境变量）：真实调用 POST /api/resume/tailor，不写偏好、不影响正常用户。
    private func maybeAutoStartTailor() {
        #if DEBUG
        let env = ProcessInfo.processInfo.environment
        guard env["PP_V71_QA_TAILOR_AUTOSTART"] == "1", !qaTailorStarted else { return }
        guard !tailorHistoryID.isEmpty, tailor == nil, !tailorStarting else { return }
        seedTailorInputs()
        guard tailorJD.trimmingCharacters(in: .whitespacesAndNewlines).count >= 20 else { return }
        qaTailorStarted = true
        startTailor()
        #endif
    }

    /// 离开结果页再回来：恢复最近一次投递版（服务端已生成完的直接进 1+1；进行中继续轮询）。
    private func restoreTailorIfNeeded() async {
        // QA（仅 env）：跳过恢复，用于拍「未生成投递版」的初始态。
        if ProcessInfo.processInfo.environment["PP_V71_QA_SKIP_TAILOR_RESTORE"] == "1" { return }
        guard tailor == nil, !tailorStarting, !tailorHistoryID.isEmpty else { return }
        guard case .ok(let box) = await V71API.shared.tailors(historyID: tailorHistoryID) else { return }
        guard let latest = (box.tailors ?? []).first else { return }
        guard tailor == nil else { return }
        tailor = latest
        if latest.isRunning {
            pollTailor(latest.tailor_id)
        } else if latest.status == "failed" {
            tailorError = tailorFailureMessage(latest)
        } else if latest.status == "done" {
            focusTailorForQA()
        }
    }

    /// QA（仅 DEBUG）：`PP_V71_TAILOR_ID` 直接 GET 一条真实投递版，用于确定性截图（不伪造结果）。
    private func loadTailorForQAIfNeeded() async {
        #if DEBUG
        guard !isStudent, tailor == nil, !tailorStarting else { return }
        let id = ProcessInfo.processInfo.environment["PP_V71_TAILOR_ID"] ?? ""
        guard !id.isEmpty else { return }
        guard case .ok(let t) = await V71API.shared.tailor(id: id) else { return }
        tailor = t
        if t.isRunning {
            pollTailor(t.tailor_id)
        } else if t.status == "failed" {
            tailorError = tailorFailureMessage(t)
        }
        focusTailorForQA(delay: 1.0)
        #endif
    }

    private func startTailor() {
        guard !tailorStarting else { return }
        guard !tailorHistoryID.isEmpty else {
            tailorError = L10n("The master resume must finish generating before you can create a delivery version.")
            return
        }
        let jdText = tailorJD.trimmingCharacters(in: .whitespacesAndNewlines)
        guard jdText.count >= 20 else {
            tailorError = L10n("Paste at least 20 characters of the job description.")
            return
        }
        tailorStarting = true
        tailorError = nil
        tailorNote = nil
        tailor = nil
        let history = tailorHistoryID
        let rid = reviewID
        let companyText = tailorCompany.trimmingCharacters(in: .whitespacesAndNewlines)
        let positionText = tailorPosition.trimmingCharacters(in: .whitespacesAndNewlines)
        Task {
            let template = await resolveTemplateForTailor()
            let r = await V71API.shared.createTailor(historyID: history, reviewID: rid, jd: jdText,
                                                     company: companyText, position: positionText,
                                                     templateID: template,
                                                     line: isStudent ? "student" : "professional")
            await MainActor.run {
                tailorStarting = false
                switch r {
                case .ok(let s):
                    selectedTemplateID = template
                    tailor = V71Tailor(tailor_id: s.tailor_id, status: s.status, template_id: template)
                            pollTailor(s.tailor_id)
                    focusTailorForQA(delay: 1.5)
                case .fail(let e):
                    tailorError = tailorErrorMessage(e)
                    if e.code == "QUOTA_EXCEEDED" || e.code == "PAYWALL_REQUIRED" {
                        // 与完整版生成同一个人工付费墙入口（价格/权益由 config 下发，不写死）。
                        showPaywall.wrappedValue = PaywallContext(reason: .resumeGenerate)
                    }
                }
            }
        }
    }

    private func tailorErrorMessage(_ e: APIError) -> String {
        switch e.code {
        case "QUOTA_EXCEEDED":
            return L10n("This month's delivery-version credits are used up. Upgrade to Standard for more, or try again next month. A failed generation is refunded automatically.")
        case "PAYWALL_REQUIRED":
            return L10n("Delivery versions are a Standard feature. Upgrade to generate one; your master resume is unchanged.")
        default:
            return e.message.isEmpty ? L10n("Could not start the delivery version. Please retry.") : e.message
        }
    }

    private func tailorFailureMessage(_ t: V71Tailor) -> String {
        #if DEBUG
        if let detail = t.error, !detail.isEmpty {
            print("[r45e] tailor \(t.tailor_id) failed: \(detail)")
        }
        #endif
        return L10n("The delivery version could not be generated. The credit was refunded automatically — retry below; your master resume is unchanged.")
    }

    /// 2–5 秒轮询，最多 3 分钟；done 切 1+1，failed 退款并给重试。
    private func pollTailor(_ id: String) {
        tailorPollTask?.cancel()
        tailorPollTask = Task {
            for _ in 0..<60 {
                try? await Task.sleep(nanoseconds: 3_000_000_000)
                if Task.isCancelled { return }
                let r = await V71API.shared.tailor(id: id)
                let terminal = await MainActor.run { () -> Bool in
                    switch r {
                    case .ok(let t):
                        tailor = t
                        if t.status == "done" {
                            tailorError = nil
                            tailorNote = nil
                            focusTailorForQA(delay: 1.2)
                            return true
                        }
                        if t.status == "failed" {
                            tailorError = tailorFailureMessage(t)
                            tailorNote = nil
                            return true
                        }
                                    return false
                    case .fail:
                        tailorNote = L10n("Network hiccup — still checking. Generation continues on the server.")
                        return false
                    }
                }
                if terminal { return }
            }
            await MainActor.run {
                if tailor?.isRunning == true {
                    tailorNote = L10n("Still working after 3 minutes. You can leave this page and come back — the credit is only used once.")
                }
            }
        }
    }

    /// QA（仅 DEBUG + env）：把结果页滚到投递版卡，便于截图输入/生成中/1+1 三种状态。
    /// delay 用于等布局从“输入卡”换成“生成中/1+1 卡”后再滚，避免滚到旧位置。
    private func focusTailorForQA(delay: Double = 0.8) {
        #if DEBUG
        let env = ProcessInfo.processInfo.environment
        guard env["PP_V71_QA_TAILOR_SCROLL"] == "1" || env["PP_V71_QA_TAILOR_AUTOSTART"] == "1" else { return }
        Task { @MainActor in
            scrollTarget = nil
            try? await Task.sleep(nanoseconds: UInt64(delay * 1_000_000_000))
            scrollTarget = "v71.tailor.card"
        }
        #endif
    }

    /// r43b：重置一次新评审（保留简历原文便于改；清掉评审/生成/确认状态与幂等键）。
    private func startNewRound() {
        pollTask?.cancel()
        seatRevealTask?.cancel()
        idempotencyKey = UUID().uuidString
        review = nil; rewrite = nil; parseResult = nil; roundtableView = nil
        snapshot = nil; reviewID = ""; rewriteID = ""; submissionID = ""
        answers = [:]; approved = []; expandedSeats = false; revealCount = 0
        error = nil; errorNeedsUpgrade = false; pollNetworkError = false; pollFailStreak = 0
        step = .input
        saveDraftNow()
    }

    /// r46a：P2 失败卡——人话主文案 + 参考号 + 重试说明 + 技术详情折叠。
    private var generationFailedCard: some View {
        V71Card {
            Text(L10n("Generation didn't finish"))
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Your credit was refunded — you can retry. Retrying charges 1 generation credit only if it succeeds."))
                .font(PP.font(PP.bodySmSize)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Text(L10n("Reference: {0}", rewriteID))
                .font(PP.font(PP.captionSize, .semibold)).foregroundColor(PP.textLow)
                .textSelection(.enabled)
            Button { showGenerateConfirm = true } label: {
                PPPrimaryButton(title: L10n("Retry generation"))
            }
            .buttonStyle(PPPrimaryButtonStyle())
            .disabled(busy || submissionID.isEmpty)
            Button(L10n("Back to edits")) { step = .confirm }
                .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 40)
            DisclosureGroup(L10n("Details")) {
                Text(rewrite?.error ?? L10n("The server didn't return a reason."))
                    .font(.system(size: 11, design: .monospaced)).foregroundColor(PP.textLow)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .font(PP.font(PP.metaSize)).foregroundColor(PP.textLow)
        }
        .accessibilityIdentifier("v71.generate.failed")
    }

    /// r46a：15 分钟仍无终态——诚实告知「还在生成」，可离开。
    private var generationTimeoutCard: some View {
        V71Card {
            Text(L10n("Still generating — come back later"))
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            Text(L10n("This is taking longer than usual. The generation keeps running on the server; open this version again later from Resume → Version history."))
                .font(PP.font(PP.bodySmSize)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Text(L10n("Reference: {0}", rewriteID))
                .font(PP.font(PP.captionSize, .semibold)).foregroundColor(PP.textLow)
                .textSelection(.enabled)
            HStack(spacing: 10) {
                Button { pollRewrite() } label: {
                    Text(L10n("Check again")).font(PP.font(PP.metaSize, .semibold))
                        .foregroundColor(PP.accentText)
                        .padding(.horizontal, 12).frame(minHeight: 40)
                        .background(PP.accent.opacity(0.12).clipShape(Capsule()))
                }
                .buttonStyle(.plain)
                Button(L10n("Back to Home")) { dismiss() }
                    .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.textMid)
            }
        }
        .accessibilityIdentifier("v71.generate.timeout")
    }

    /// 结果页版本标签：只数 review_rewrite 版本，不展示内部 ID（历史接口失败则退化为“完整简历已生成”）。
    private func loadVersionCount() async {
        guard !rewriteID.isEmpty else { return }
        let r: APIResult<V71HistoryBox> = isStudent
            ? await StudentResumeV2API.shared.history()
            : await V71API.shared.history()
        if case .ok(let box) = r {
            let n = (box.versions ?? []).filter { $0.source == "review_rewrite" }.count
            if n > 0 { versionCount = n }
        }
    }

    // MARK: - 确认/模板计算（P0-B/C）

    /// 中文名不能直接进英文简历；不自动音译（r18）。
    private func hasCJK(_ s: String) -> Bool {
        s.unicodeScalars.contains { sc in
            let v = sc.value
            return (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0xF900...0xFAFF).contains(v)
        }
    }

    private var visibleOps: [V71Operation] {
        (review?.revision_operations ?? []).filter { $0.hidden != true }
    }

    /// QA：PP_V71_QA_ONLY_OPS=1 时确认页只渲染修改卡列表（截图用，正常路径不变）。
    static var qaOnlyOps: Bool {
        ProcessInfo.processInfo.environment["PP_V71_QA_ONLY_OPS"] == "1"
    }

    /// r45b：能处理的卡（有原文/改写/关联问题/已知状态之一）。
    private var actionableOps: [V71Operation] {
        let ops = visibleOps.filter { isActionable($0) }
        // QA（仅 env）：把第一个 blocked 卡排到最前，截图不用滚动。
        guard ProcessInfo.processInfo.environment["PP_V71_QA_BLOCKED_FIRST"] == "1" else { return ops }
        return ops.sorted { a, b in
            let ab = a.application_status == "blocked_pending_information"
            let bb = b.application_status == "blocked_pending_information"
            return ab && !bb
        }
    }

    /// 真无法处理（无 target、无 replacement、无 question、未知 status）→ 收进折叠区，不占主列表。
    private var unavailableOps: [V71Operation] {
        visibleOps.filter { !isActionable($0) }
    }

    private func isActionable(_ op: V71Operation) -> Bool {
        let hasText = !(op.replacement_text ?? "").isEmpty || !(op.original_text ?? "").isEmpty
        let hasQuestions = !(op.question_ids ?? []).isEmpty
        let known = ["ready_to_apply", "requires_confirmation", "blocked_pending_information"]
            .contains(op.application_status ?? "")
        return hasQuestions || (known && hasText)
    }

    private func unavailableReason(_ op: V71Operation) -> String {
        if (op.question_ids ?? []).isEmpty && (op.replacement_text ?? "").isEmpty {
            return L10n("No replacement text or linked question — nothing to confirm")
        }
        if !["ready_to_apply", "requires_confirmation", "blocked_pending_information"].contains(op.application_status ?? "") {
            return L10n("Unknown status: {0}", op.application_status ?? "—")
        }
        return L10n("Not actionable")
    }

    @ViewBuilder private var unavailableOpsSection: some View {
        DisclosureGroup {
            ForEach(unavailableOps) { op in
                HStack(alignment: .top, spacing: 6) {
                    Text("·").foregroundColor(PP.textLow)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(cleanObs(op.original_text ?? op.revision_id))
                            .font(PP.font(PP.metaSize)).foregroundColor(PP.textMid).lineLimit(2)
                        Text(unavailableReason(op))
                            .font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
                    }
                }
                .padding(.vertical, 3)
            }
        } label: {
            Text(L10n("Skipped / not available ({0})", unavailableOps.count))
                .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.textLow)
        }
        .padding(.top, 4)
    }

    /// 卡内关联问题（用于内联回答）：question_id → question 文案。
    private func questionText(_ qid: String) -> String {
        (review?.questions ?? []).first { $0.question_id == qid }.map { cleanObs($0.question ?? qid) } ?? qid
    }

    /// 拦截原因（Approve 被拒时 toast，不静默）。
    private func blockingReasonForOp(_ op: V71Operation) -> String {
        if op.application_status == "blocked_pending_information" {
            return L10n("Answer the questions in this card, or edit the wording, then approve.")
        }
        if op.application_status == "requires_confirmation" {
            let missing = (op.question_ids ?? []).filter {
                (answers[$0] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            }
            return L10n("{0} required question(s) still unanswered.", missing.count)
        }
        return L10n("This edit can't be approved yet.")
    }
    private var approvedOps: [V71Operation] {
        visibleOps.filter { approved.contains($0.revision_id) }
    }
    private var approvedVisibleCount: Int { approvedOps.count }
    private var readyCount: Int { visibleOps.filter { $0.application_status == "ready_to_apply" }.count }
    private var requiresCount: Int { visibleOps.filter { $0.application_status == "requires_confirmation" }.count }
    private var blockedCount: Int { visibleOps.filter { $0.application_status == "blocked_pending_information" }.count }
    private var blockedOps: [V71Operation] {
        visibleOps.filter { $0.application_status == "blocked_pending_information" }
    }
    private var skippedOps: [V71Operation] {
        visibleOps.filter { !approved.contains($0.revision_id) }
    }
    private var answeredQuestionCount: Int {
        (review?.questions ?? []).filter { isAnswered($0) }.count
    }
    private var unansweredQuestions: [V71Question] {
        (review?.questions ?? []).filter { !isAnswered($0) }
    }
    /// 必要答案 = 已批准修改所关联的事实问题（没批准就不强制回答）。
    private var necessaryQuestionIDs: Set<String> {
        Set(approvedOps.flatMap { $0.question_ids ?? [] })
    }
    private var unansweredNecessaryQuestions: [V71Question] {
        let needed = necessaryQuestionIDs
        return (review?.questions ?? []).filter {
            needed.contains($0.question_id) && !isAnswered($0)
        }
    }
    /// 同段冲突：多个已批准修改指向同一个 target_source_id（不建复杂依赖图）。
    private var conflictCount: Int {
        let groups = Dictionary(grouping: approvedOps.compactMap { op -> String? in
            let s = op.target_source_id ?? ""
            return s.isEmpty ? nil : s
        }, by: { $0 })
        return groups.values.filter { $0.count > 1 }.count
    }
    private var canSubmit: Bool {
        nameGate == nil
            && !approved.isEmpty
            && unansweredNecessaryQuestions.isEmpty
    }
    private var blockingReason: String {
        switch nameGate {
        case .some(.missing):
            return L10n("Confirm your name first (required on the cleaning screen).")
        case .some(.needsLatinName):
            return L10n("English resumes need an English or pinyin name. Change your Chinese name to pinyin or an English name — we won't translate it automatically.")
        case .none:
            break
        }
        if approved.isEmpty {
            return L10n("Approve at least 1 edit before generating.")
        }
        if !unansweredNecessaryQuestions.isEmpty {
            return L10n("{0} required fact questions are still unanswered.", unansweredNecessaryQuestions.count)
        }
        return ""
    }
    private func isAnswered(_ q: V71Question) -> Bool {
        if discardedSuggestions.contains(q.question_id) { return false }
        return !(answers[q.question_id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// r107：该评审是英文简历 + 当前姓名含中文 → 需要就地改拼音/英文。
    private var needsLatinNameForReview: Bool {
        guard let lang = review?.resume_language, lang == "en" else { return false }
        return profileName.contains { $0.unicodeScalars.contains { $0.value >= 0x4E00 && $0.value <= 0x9FFF } }
    }

    /// r105：确认页就地改姓名（英文简历要求英文/拼音名），不用退回上一步。
    @ViewBuilder
    private var nameFixCard: some View {
        V71Card {
            Text(L10n("Name on the final resume"))
                .font(.system(size: 13, weight: .bold)).foregroundColor(PP.textHi)
            Text(L10n("English resumes need an English or pinyin name. Enter it here to keep going — we won't translate it automatically."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 8) {
                TextField(L10n("e.g. Yu Chen"), text: $nameFixInput)
                    .textFieldStyle(.plain).padding(9)
                    .background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 8))
                    .accessibilityIdentifier("v71.confirm.nameFix")
                Button(L10n("Save name")) { saveNameFix() }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    .disabled(nameFixInput.trimmingCharacters(in: .whitespaces).isEmpty || nameFixing)
            }
            if let e = nameFixError, !e.isEmpty {
                Text(e).font(.system(size: 10)).foregroundColor(PP.red)
            }
        }
    }

    @State private var nameFixInput = ""
    @State private var nameFixing = false
    @State private var nameFixError: String?

    private func saveNameFix() {
        let newName = nameFixInput.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !newName.isEmpty else { return }
        nameFixing = true; nameFixError = nil
        Task {
            var base = snapshot?.profile ?? V71Profile()
            if isProfileEmpty(base), case .ok(let existing) = await V71API.shared.profile() { base = existing }
            base.name = newName
            let r = await V71API.shared.saveProfile(base)
            await MainActor.run {
                nameFixing = false
                switch r {
                case .ok:
                    profileName = newName
                    snapshot?.profile.name = newName
                    nameFixInput = ""
                case .fail(let e):
                    nameFixError = e.message
                }
            }
        }
    }

    /// r100：AI 建议默认采用——进入确认页时自动填进答案框（不覆盖用户已写的）。
    private func prefillSuggestedAnswers() {
        guard let qs = review?.questions else { return }
        for q in qs where !discardedSuggestions.contains(q.question_id) {
            guard let sug = q.suggested_answer, !sug.isEmpty else { continue }
            if (answers[q.question_id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                answers[q.question_id] = sug
            }
        }
    }

    private func toggleSuggestion(_ q: V71Question) {
        if discardedSuggestions.contains(q.question_id) {
            discardedSuggestions.remove(q.question_id)
            if let sug = q.suggested_answer, !sug.isEmpty,
               (answers[q.question_id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                answers[q.question_id] = sug
            }
        } else {
            discardedSuggestions.insert(q.question_id)
            answers[q.question_id] = ""
        }
    }

    private func adoptAllSuggestions(_ qs: [V71Question]) {
        discardedSuggestions.removeAll()
        prefillSuggestedAnswers()
    }

    private func discardAllSuggestions(_ qs: [V71Question]) {
        for q in qs { discardedSuggestions.insert(q.question_id) }
        for q in qs { answers[q.question_id] = "" }
    }
    private func canApprove(_ op: V71Operation) -> Bool {
        // r45b：blocked 不再永久 false —— 卡内回答问题或编辑措辞即可确认。
        let qids = op.question_ids ?? []
        let answered = qids.allSatisfy {
            !(answers[$0] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        let edited = !(userText[op.revision_id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        switch op.application_status ?? "" {
        case "blocked_pending_information":
            return (qids.isEmpty ? edited : answered) || edited
        case "requires_confirmation":
            return qids.isEmpty ? true : (answered || edited)
        default:
            return true
        }
    }
    private func toggleApprove(_ op: V71Operation, _ on: Bool) {
        if on {
            guard canApprove(op) else { return }
            approved.insert(op.revision_id)
        } else {
            approved.remove(op.revision_id)
        }
    }
    private func approveAllReady() {
        for op in visibleOps where op.application_status == "ready_to_apply" && op.hidden != true {
            approved.insert(op.revision_id)
        }
    }
    private func statusColor(_ status: String?) -> Color {
        switch status ?? "" {
        case "ready_to_apply": return PP.green
        case "requires_confirmation": return PP.yellow
        case "blocked_pending_information": return PP.red
        default: return PP.textLow
        }
    }
    private var selectedTemplateName: String { templateName(for: selectedTemplateID) }
    private func loadGenerateQuota() async {
        if isStudent {
            await loadStudentQuota()
            return
        }
        if case .ok(let q) = await V71API.shared.generateQuota() { generateQuota = q }
    }

    private func loadStudentQuota() async {
        if case .ok(let b) = await StudentResumeV2API.shared.quota() { studentQuota = b }
    }
    private func submitAndChooseTemplate() {
        guard canSubmit else { return }
        if !submissionID.isEmpty { step = .generate; return }
        submit()
    }

    /// r109：确认页直接提交并生成（跳过"选择模板"页）——生成后进「完整简历」，
    /// 在那里选 ATS / 打印两套模板，再去预览页导出/打印。
    private func submitAndGenerate() {
        guard canSubmit else { return }
        if submissionID.isEmpty { submit(thenGenerate: true) } else { generate() }
    }

    // MARK: - 动作（r43b：parse → review → roundtable-view）

    /// Step0 CTA：贴入即解析。成功进 Step1（模块/行号/姓名预填），失败内联可见。
    private func parseResume() {
        busy = true; error = nil; errorNeedsUpgrade = false; studentQuotaBlocked = false
        let body = text
        Task {
            let r: APIResult<V71ParseBox>
            if isStudent {
                r = await StudentResumeV2API.shared.parseResume(text: body, language: detectedLanguage.rawValue)
            } else {
                r = await V71API.shared.parseResume(text: body, language: detectedLanguage.rawValue)
            }
            await MainActor.run {
                busy = false
                switch r {
                case .ok(let box):
                    parseResult = box
                    if profileName.isEmpty {
                        profileName = box.parse?.contact?.full_name ?? box.parse?.contact?.name_en ?? ""
                    }
                    // r45b：个人信息预填（只在为空时填，避免覆盖用户已输入）
                    if let c = box.parse?.contact {
                        if pEmail.isEmpty { pEmail = c.email ?? "" }
                        if pPhone.isEmpty { pPhone = c.phone ?? "" }
                        if pCity.isEmpty { pCity = c.location?.city ?? "" }
                        if pState.isEmpty { pState = c.location?.state ?? "" }
                        if pLinkedIn.isEmpty { pLinkedIn = c.linkedInURL ?? "" }
                        if pGitHub.isEmpty { pGitHub = c.githubURL ?? "" }
                        if pWorkAuth.isEmpty { pWorkAuth = c.work_authorization?.status ?? "" }
                    }
                    if let sn = box.snapshot_id.isEmpty ? nil : box.snapshot_id {
                        snapshot = V71Snapshot(snapshot_id: sn, cleaned_text: box.parse?.contact?.headline ?? "",
                                               preprocessing_notes: "", units: [], profile: box.profile ?? V71Profile(),
                                               source_history_id: nil)
                    }
                    saveDraftNow()
                    step = .parse
                case .fail(let e):
                    studentQuotaBlocked = isStudent && StudentV2ErrorCopy.isQuota(e)
                    if e.code == "NOT_A_RESUME" {
                        error = L10n("This doesn't look like a resume — please check what you pasted.")
                    } else {
                        error = isStudent ? StudentV2ErrorCopy.display(e, feature: "student_review") : e.message
                    }
                    errorNeedsUpgrade = e.isPaywall || e.isQuota || e.isEntitlement
                }
            }
        }
    }

    /// r119：评审前先过方向门禁——single 直接用标准化岗位名；multiple/unclear/invalid 必须
    /// 选一个候选或重新描述（sheet 不可取消），绝不带着原始多方向文本创建评审。
    private func startReview(confirmSimilar: Bool = false) {
        let rawRole = targetRole.trimmingCharacters(in: .whitespacesAndNewlines)
        // 已放行过的同一方向（相似确认重发 / 失败重试）直接复用，不重复调模型。
        if !rawRole.isEmpty, resolvedDirectionRaw == rawRole, !resolvedDirectionTitle.isEmpty {
            startReviewRun(role: resolvedDirectionTitle, confirmSimilar: confirmSimilar)
            return
        }
        // 续看老评审的失败重试没有输入框（targetRole 为空）：保持原有行为，不额外拦截。
        guard !rawRole.isEmpty else {
            startReviewRun(role: targetRole, confirmSimilar: confirmSimilar)
            return
        }
        busy = true; error = nil; errorNeedsUpgrade = false; studentQuotaBlocked = false
        Task {
            do {
                let check = try await V71API.shared.directionCheck(text: rawRole)
                await MainActor.run {
                    if let title = check.resolvedTitle {
                        resolvedDirectionRaw = rawRole
                        resolvedDirectionTitle = title
                        startReviewRun(role: title, confirmSimilar: confirmSimilar)
                    } else {
                        // 多方向 / 不清晰 / 非法（含模型失败的降级结果）：必须选一个或重新描述。
                        busy = false
                        directionGateConfirmSimilar = confirmSimilar
                        directionGate = DirectionGateRequest(rawText: rawRole, check: check)
                    }
                }
            } catch let failure {
                await MainActor.run {
                    busy = false
                    error = (failure as? APIError)?.message ?? L10n("Direction check failed. Please retry.")
                    errorNeedsUpgrade = false
                }
            }
        }
    }

    /// Step1 CTA：真正创建评审（P1）。idempotency_key 全程复用（相似确认重发不重复扣费）。
    /// r119：`role` 必须是方向门禁放行后的标准岗位名（主流程 / 学生流程共用这一处）。
    private func startReviewRun(role: String, confirmSimilar: Bool) {
        busy = true; error = nil; errorNeedsUpgrade = false; studentQuotaBlocked = false
        let snapshotID = snapshot?.snapshot_id ?? ""
        let key = idempotencyKey
        // r62：页面输入在主线程捕获（用户刚改的值），Task 里只做纯合并 + 网络。
        let pageInputs = V71ProfilePageInputs(name: profileName, email: pEmail,
                                              phone: pPhone, workAuthorization: pWorkAuth)
        let parsedContact = parseResult?.parse?.contact
        let snapshotProfile = snapshot?.profile
        Task {
            let r: APIResult<V71ReviewStart>
            if isStudent {
                r = await StudentResumeV2API.shared.createReview(
                    snapshotID: snapshotID,
                    targetRole: role, company: company, jd: jd,
                    inputLanguage: detectedLanguage.rawValue,
                    reportLanguage: detectedLanguage.reportLanguage,
                    resumeLanguage: detectedLanguage.resumeLanguage,
                    confirmSimilar: confirmSimilar, idempotencyKey: key)
            } else {
                // r62（P1-1/P1-2）：PUT /api/resume/profile 是整行 upsert，**不能**再整对象覆盖。
                // 底座 = 服务端返回的账号当前 profile（parse 响应已按 fill-only 合并解析值）；
                // 只有草稿恢复/旧缓存导致 profile 全空时，才再 GET 一次兜底。
                var base = snapshotProfile ?? V71Profile()
                if isProfileEmpty(base) {
                    if case .ok(let existing) = await V71API.shared.profile() { base = existing }
                }
                // 解析值只补空；页面里的 name/email/phone/work_authorization 以用户刚改的为准。
                let prof = mergedProfile(base: base, parsed: parsedContact, pageInputs: pageInputs)
                _ = await V71API.shared.saveProfile(prof)
                r = await V71API.shared.createReview(snapshotID: snapshotID, targetRole: role,
                                                     company: company, jd: jd, candidateContext: context,
                                                     reportLanguage: detectedLanguage.reportLanguage,
                                                     resumeLanguage: detectedLanguage.resumeLanguage,
                                                     mergeSessionID: mergeSession?.id ?? "",
                                                     confirmSimilar: confirmSimilar,
                                                     idempotencyKey: key)
            }
            await MainActor.run {
                busy = false
                switch r {
                case .ok(let s) where s.requires_confirmation == true:
                    // 相似确认（200 + requires_confirmation 形态）
                    similarInfo = s.similar_to
                    similarMessage = s.message
                    showSimilarSheet = true
                case .ok(let s):
                    guard let rid = s.review_id, !rid.isEmpty else {
                        // 既没有 review_id 也没要求确认 → 明确报错，绝不静默。
                        error = L10n("The server didn't return a review id. Please retry — no credit was used.")
                        return
                    }
                    showSimilarSheet = false
                    beginRoundtable(reviewID: rid)
                case .fail(let e):
                    if isSimilarRequirement(e) {
                        // 409 形态：服务端用 error_code 表达相似确认；没有 similar_to 明细也能弹。
                        similarInfo = nil
                        similarMessage = e.message
                        showSimilarSheet = true
                        return
                    }
                    studentQuotaBlocked = isStudent && StudentV2ErrorCopy.isQuota(e)
                    error = isStudent ? StudentV2ErrorCopy.display(e, feature: "student_review") : e.message
                    errorNeedsUpgrade = e.isPaywall || e.isQuota || e.isEntitlement
                    if errorNeedsUpgrade && !isStudent {
                        showPaywall.wrappedValue = PaywallContext(reason: .resumeReview)
                    }
                }
            }
        }
    }

    /// QA（仅 env）：证明 blocked 卡「回答/编辑后即可批准」——填第一个 blocked 卡并批准。
    private func applyQAFillBlocked(_ rev: V71Review) {
        let env = ProcessInfo.processInfo.environment
        guard env["PP_V71_QA_FILL_BLOCKED"] == "1" || env["PP_V71_QA_BLOCKED_FIRST"] == "1" else { return }
        guard let op = (rev.revision_operations ?? []).first(where: { $0.application_status == "blocked_pending_information" }) else { return }
        for qid in op.question_ids ?? [] { answers[qid] = "QA fixture answer" }
        if (op.question_ids ?? []).isEmpty { userText[op.revision_id] = "QA fixture wording" }
        // blocked 卡已排到首位（PP_V71_QA_BLOCKED_FIRST），无需滚动。
    }

    /// 相似确认判定：服务端可能用 409 + SIMILAR 类 error_code（契约里 409 不建 run、不扣额）。
    private func isSimilarRequirement(_ e: APIError) -> Bool {
        let code = e.code.uppercased()
        if code.contains("SIMILAR") || code == "REVIEW_DUPLICATE" { return true }
        let msg = e.message.lowercased()
        return msg.contains("similar") || e.message.contains("类似")
    }

    private func beginRoundtable(reviewID: String) {
        self.reviewID = reviewID
        V71LocalState.markReviewStarted(id: reviewID)
        V71LocalState.clearDraft()
        pollFailStreak = 0
        pollNetworkError = false
        roundtableStartedAt = Date()
        roundtableElapsed = 0
        revealCount = 1
        startSeatStagger()
        step = .roundtable
        pollReview()
    }

    /// 入座视觉：每 1.2s 点亮一个座位（最多 5 个）。
    private func startSeatStagger() {
        seatRevealTask?.cancel()
        seatRevealTask = Task { @MainActor in
            for i in 1...5 {
                if Task.isCancelled { return }
                try? await Task.sleep(nanoseconds: 1_200_000_000)
                revealCount = i
            }
        }
    }

    /// 轮询评审：5s 一次；done → 拉圆桌视图 → Step3；failed / 连续 3 次网络失败 / 30 分钟 → 可见失败卡。
    /// 大号进度数字：千分位；没有数据时显示占位。
    private var progressCharsText: String {
        let n = review?.progress_chars ?? 0
        if n <= 0 { return "—" }
        let f = NumberFormatter()
        f.numberStyle = .decimal
        return f.string(from: NSNumber(value: n)) ?? "\(n)"
    }

    private func pollReview() {
        pollTask?.cancel()
        pollFailStreak = 0
        pollNetworkError = false
        pollTask = Task {
            // 30 分钟 / 5s = 360 轮
            for _ in 0..<360 {
                try? await Task.sleep(nanoseconds: 5_000_000_000)
                if Task.isCancelled { return }
                let elapsed = await MainActor.run { () -> Int in
                    roundtableElapsed = Int(Date().timeIntervalSince(roundtableStartedAt ?? Date()))
                    return roundtableElapsed
                }
                if elapsed >= 30 * 60 {
                    await MainActor.run {
                        error = L10n("The review didn't finish within 30 minutes. Your credit is refunded automatically — retry or come back later.")
                        pollNetworkError = false
                        review = review.map { r in var c = r; c.status = "failed"; return c }
                    }
                    return
                }
                let r: APIResult<V71Review> = isStudent
                    ? await StudentResumeV2API.shared.review(id: reviewID)
                    : await V71API.shared.review(id: reviewID)
                if case .ok(let rev) = r {
                    await MainActor.run {
                        pollFailStreak = 0
                        pollNetworkError = false
                        review = rev
                        if rev.status == "failed" { error = rev.error ?? L10n("The review failed — retry for free") }
                    }
                    if rev.status == "done" {
                        await loadSeatsAndGo()
                        return
                    }
                    if rev.status == "failed" { return }
                } else {
                    let stop = await MainActor.run { () -> Bool in
                        pollFailStreak += 1
                        if pollFailStreak >= 3 { pollNetworkError = true }
                        return pollNetworkError
                    }
                    if stop { return }
                }
            }
        }
    }

    /// done → 拉圆桌视图 → Step3；取不到就退回报告（不挡用户）。
    private func loadSeatsAndGo() async {
        let r: APIResult<V71RoundtableViewBox> = isStudent
            ? await StudentResumeV2API.shared.roundtableView(reviewID: reviewID)
            : await V71API.shared.roundtableView(reviewID: reviewID)
        await MainActor.run {
            switch r {
            case .ok(let box) where !(box.seats ?? []).isEmpty:
                roundtableView = box
                revealCount = 0
                step = .seats
            case .ok:
                roundtableView = nil
                step = .report
            case .fail(let e):
                // 圆桌视图还没上线/失败：不拦主流程，直接给完整报告。
                error = L10n("Couldn't load the roundtable view: {0}. The full report is still available.", e.message)
                step = .report
            }
        }
    }

    /// Step3 揭示动画：每席 600ms。
    private func startSeatReveal() {
        seatRevealTask?.cancel()
        let total = roundtableView?.seats?.count ?? 0
        guard total > 0 else { return }
        revealCount = 0
        seatRevealTask = Task { @MainActor in
            for i in 1...total {
                if Task.isCancelled { return }
                try? await Task.sleep(nanoseconds: 600_000_000)
                revealCount = i
            }
        }
    }

    // MARK: - r43b 草稿（Step0/1 防抖 1s；24h 有效）

    private func detectDraftIfNeeded() {
        guard !draftDetected else { return }
        draftDetected = true
        guard parseResult == nil, text.isEmpty, let d = V71LocalState.draft else { return }
        let hasContent = !d.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !d.targetRole.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !d.company.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !d.jd.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        draftAvailable = hasContent
    }

    /// 用户显式点「有上次草稿 · 恢复」才回填；启动进入绝不自动带出旧简历。
    private func restoreDraft() {
        guard let d = V71LocalState.draft else { draftAvailable = false; return }
        text = d.text
        if targetRole.isEmpty { targetRole = d.targetRole }
        if company.isEmpty { company = d.company }
        if jd.isEmpty { jd = d.jd }
        inputMode = detectedLanguage
        if snapshot == nil, !d.snapshotID.isEmpty {
            snapshot = V71Snapshot(snapshot_id: d.snapshotID, cleaned_text: "", preprocessing_notes: "",
                                   units: [], profile: V71Profile(), source_history_id: nil)
        }
        draftAvailable = false
        error = nil
    }

    /// 防抖 1s 落草稿（Step0 输入、Step1 改原文都会调）。
    private func saveDraftDebounced() {
        draftTask?.cancel()
        let d = V71LocalState.Draft(text: text, targetRole: targetRole, company: company, jd: jd,
                                    inputMode: inputMode.rawValue,
                                    snapshotID: snapshot?.snapshot_id ?? "", savedAt: 0)
        draftTask = Task {
            try? await Task.sleep(nanoseconds: 1_000_000_000)
            if Task.isCancelled { return }
            V71LocalState.saveDraft(d)
        }
    }

    private func saveDraftNow() {
        V71LocalState.saveDraft(V71LocalState.Draft(
            text: text, targetRole: targetRole, company: company, jd: jd,
            inputMode: inputMode.rawValue, snapshotID: snapshot?.snapshot_id ?? "", savedAt: 0))
    }

    private func submit(thenGenerate: Bool = false) {
        guard canSubmit else { error = blockingReason; return }
        busy = true; error = nil
        // r100：弃用的建议必须显式告诉服务端（否则服务端会按"不弃用=采用"兜底）。
        var answersArr: [[String: String]] = answers.map { qid, text in
            let q = (review?.questions ?? []).first { $0.question_id == qid }
            let fromSuggestion = !discardedSuggestions.contains(qid) && (q?.suggested_answer ?? "") == text
            return ["question_id": qid, "answer": text,
                    "source": fromSuggestion ? "ai_suggestion_default" : "user"]
        }
        for qid in discardedSuggestions {
            answersArr.append(["question_id": qid, "answer": "", "discarded": "true"])
        }
        Task {
            let r: APIResult<V71SubmitResult> = isStudent
                ? await StudentResumeV2API.shared.submit(reviewID: reviewID, approved: Array(approved), answers: answersArr, userText: userText)
                : await V71API.shared.submit(reviewID: reviewID, approved: Array(approved), answers: answersArr, userText: userText)
            await MainActor.run {
                busy = false
                switch r {
                case .ok(let s):
                    submissionID = s.submission_id
                    Task { await loadGenerateQuota(); await loadStudentQuota() }
                    if thenGenerate { generate() } else { step = .generate }
                case .fail(let e):
                    studentQuotaBlocked = isStudent && StudentV2ErrorCopy.isQuota(e)
                    error = isStudent ? StudentV2ErrorCopy.display(e, feature: "student_review") : e.message
                    errorNeedsUpgrade = e.isPaywall || e.isQuota || e.isEntitlement
                }
            }
        }
    }

    private func generate() {
        guard !submissionID.isEmpty else {
            error = L10n("Confirm and save your edits before generating the full resume.")
            return
        }
        busy = true; error = nil; paywallRequired = false; errorNeedsUpgrade = false; studentQuotaBlocked = false
        Task {
            if isStudent {
                let r = await StudentResumeV2API.shared.generate(reviewID: reviewID, submissionID: submissionID,
                                                                 templateID: selectedTemplateID)
                await MainActor.run {
                    busy = false
                    switch r {
                    case .ok(let d):
                        rewriteID = d.rewriteID
                        studentGenerateCharged = d.quotaCounted
                        V71LocalState.markGenerated(reviewID: reviewID, rewriteID: rewriteID, historyID: nil)
                        step = .result
                        pollRewrite()
                    case .fail(let e):
                        studentQuotaBlocked = StudentV2ErrorCopy.isQuota(e)
                        error = StudentV2ErrorCopy.display(e, feature: "student_generate")
                        errorNeedsUpgrade = e.isPaywall || e.isQuota || e.isEntitlement
                    }
                }
                return
            }
            // 普通线：行为保持不变
            // r107：生成语言以「该评审的 resume_language」为准。
            // 旧实现用本地检测，中文评审被检测成 en 时会被服务端姓名规则拦下（真实故障）。
            let r = await V71API.shared.generate(reviewID: reviewID, submissionID: submissionID,
                                                 templateID: selectedTemplateID,
                                                 resumeLanguage: review?.resume_language ?? detectedLanguage.resumeLanguage)
            await MainActor.run {
                busy = false
                switch r {
                case .ok(let d):
                    rewriteID = d["rewrite_id"] ?? ""
                    V71LocalState.markGenerated(reviewID: reviewID, rewriteID: rewriteID, historyID: nil)
                    step = .result
                    pollRewrite()
                case .fail(let e):
                    paywallRequired = e.isPaywall
                    errorNeedsUpgrade = e.isPaywall || e.isQuota || e.isEntitlement
                    if e.isPaywall {
                        // 不写价格：价格与权益在会员页由 config_items 下发。
                        error = L10n("Standard is required to generate the full resume. Your report, edits and template are all saved.")
                        showPaywall.wrappedValue = PaywallContext(reason: .resumeGenerate)
                    } else {
                        error = e.message
                    }
                }
            }
        }
    }

    private func pollRewrite() {
        rewriteFailed = false
        rewriteTimedOut = false
        Task {
            // 15 分钟（5s × 180）；到期仍无终态 → 显示「仍在生成」而不是假装成功。
            for _ in 0..<180 {
                try? await Task.sleep(nanoseconds: 5_000_000_000)
                let r: APIResult<V71Rewrite> = isStudent
                    ? await StudentResumeV2API.shared.rewrite(id: rewriteID)
                    : await V71API.shared.rewrite(id: rewriteID)
                if case .ok(let rw) = r {
                    await MainActor.run {
                        rewrite = rw
                        if let hid = rw.new_history_id, !hid.isEmpty {
                            V71LocalState.markGenerated(reviewID: reviewID, rewriteID: rewriteID, historyID: hid)
                        }
                        if rw.status == "failed" { rewriteFailed = true }
                    }
                    if rw.status != "queued" && rw.status != "running" { return }
                }
            }
            // 循环结束 = 15 分钟仍在跑
            await MainActor.run { rewriteTimedOut = true }
        }
    }

    // MARK: - 小组件
    // r43a：加 focus —— 禁用原因可点，直接聚焦到对应输入框。
    private func field(_ label: String, text: Binding<String>, height: CGFloat,
                       placeholder: String = "", focus: InputField? = nil) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(.system(size: 12)).foregroundColor(PP.textMid)
            TextEditor(text: text).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .focused($focusedField, equals: focus)
                .frame(height: height)
                .padding(6)
                .background(PP.bgCardHi)
                .clipShape(RoundedRectangle(cornerRadius: 10))
                .overlay(alignment: .topLeading) {
                    if text.wrappedValue.isEmpty && !placeholder.isEmpty {
                        Text(placeholder).font(.system(size: 12)).foregroundColor(PP.textLow).padding(12).allowsHitTesting(false)
                    }
                }
        }
    }

    /// r18b：匿名机构泛化的 warning 只显示动作，不回显被替换的具体校名/公司名。
    private func warningText(_ w: V71Warning) -> String {
        if w.code == "anonymized_entity_genericized" {
            return L10n("Anonymous organizations were kept generic — no school or company names were invented")
        }
        return w.detail ?? w.code ?? ""
    }

    private func overallLabel(_ v: String?) -> String {
        switch v ?? "" {
        case "advance": return L10n("Recommended promotion")
        case "advance_with_reservations": return L10n("Advance with reservations")
        case "request_clarification": return L10n("Need clarification")
        case "do_not_advance_on_current_evidence": return L10n("There is currently insufficient evidence")
        default: return v ?? "—"
        }
    }

    /// r45f：服务端长文本清理——过滤空项、`,,`→`,`、`//`→`/`、多余空格；
    /// 空标签（"Highest:  Lowest:"）直接丢弃。报告/席位/观察统一走这里。
    private func cleanServerText(_ s: String?) -> String? {
        guard var t = s?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty else { return nil }
        for _ in 0..<3 { t = t.replacingOccurrences(of: ",,", with: ",") }
        for _ in 0..<3 { t = t.replacingOccurrences(of: "//", with: "/") }
        t = t.replacingOccurrences(of: ", ,", with: ",")
             .replacingOccurrences(of: "、 、", with: "、")
             .replacingOccurrences(of: "  ", with: " ")
             .trimmingCharacters(in: .whitespacesAndNewlines)
        // 去掉「标签:」后面没内容的碎片（如 "Highest:"）
        t = t.replacingOccurrences(of: #"\b[A-Z][A-Za-z ]{1,18}:\s*(?=,|/|$)"#, with: "", options: .regularExpression)
        t = t.replacingOccurrences(of: ",,", with: ",").trimmingCharacters(in: CharacterSet(charactersIn: " ,、/"))
        return t.isEmpty ? nil : t
    }

    private func cleanObs(_ s: String) -> String {
        let patterns = [#"\b[RJMFEQ]\d{3}(?:\.\d+)?\b"#]
        var t = s
        for p in patterns {
            if let re = try? NSRegularExpression(pattern: p) {
                t = re.stringByReplacingMatches(in: t, range: NSRange(t.startIndex..., in: t), withTemplate: "")
            }
        }
        t = t.replacingOccurrences(of: "  ", with: " ").trimmingCharacters(in: .whitespaces)
        t = t.trimmingCharacters(in: CharacterSet(charactersIn: "/、，,:：;；·-–— "))
        t = t.replacingOccurrences(of: " ,", with: ",").replacingOccurrences(of: " .", with: ".")
        if let re = try? NSRegularExpression(pattern: #"\(\s*[,;、，]?\s*\)"#) {
            t = re.stringByReplacingMatches(in: t, range: NSRange(t.startIndex..., in: t), withTemplate: "")
        }
        t = t.replacingOccurrences(of: "  ", with: " ").trimmingCharacters(in: .whitespaces)
        return t
    }

    private func scorePill(_ label: String, _ v: Double?) -> some View {
        VStack(spacing: 1) {
            Text(fmt(v)).font(.system(size: 20, weight: .bold)).foregroundColor(PP.textHi)
            Text(label).font(.system(size: 10)).foregroundColor(PP.textLow)
        }
    }

    private func fmt(_ v: Double?) -> String {
        guard let v else { return "—" }
        return String(format: "%.1f", v)
    }

    private func decisionColor(_ name: String?) -> Color {
        switch name ?? "" {
        case "green": return PP.green
        case "amber": return PP.yellow
        case "red": return PP.red
        default: return PP.textMid
        }
    }
}

struct V71Card<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 8) { content }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard)
            .clipShape(RoundedRectangle(cornerRadius: 16))
    }
}

// MARK: - 模板缩略图 / 免费预览（P0-B）
//
// 3 个模板 id 与服务端 internal/resumeexport/templates.go 一致：
// ats_classic / modern / executive。这里只做版式示意（不写价格、不编造真实简历内容）。

struct V71TemplateMini: View {
    let templateID: String
    private var accent: Color {
        switch templateID {
        case "modern": return Color(red: 0.106, green: 0.310, blue: 0.541)
        case "executive": return Color(white: 0.22)
        default: return Color(white: 0.05)
        }
    }
    private var serif: Bool { templateID == "executive" }

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            RoundedRectangle(cornerRadius: 1).fill(accent)
                .frame(width: 34, height: 5)
            if templateID != "ats_classic" {
                RoundedRectangle(cornerRadius: 0.5).fill(accent.opacity(0.65))
                    .frame(width: 46, height: 1)
            }
            ForEach(0..<4, id: \.self) { i in
                RoundedRectangle(cornerRadius: 0.5).fill(PP.paperMuted.opacity(i == 0 ? 0.55 : 0.3))
                    .frame(width: i == 3 ? 32 : 46, height: 1.5)
            }
            RoundedRectangle(cornerRadius: 1).fill(accent.opacity(0.8))
                .frame(width: 20, height: 3)
                .padding(.top, 1)
            ForEach(0..<2, id: \.self) { _ in
                RoundedRectangle(cornerRadius: 0.5).fill(PP.paperMuted.opacity(0.28))
                    .frame(width: 44, height: 1.2)
            }
        }
        .padding(7)
        .frame(width: 62, height: 70, alignment: .topLeading)
        .background(PP.paper.clipShape(RoundedRectangle(cornerRadius: 6)))
        .overlay(RoundedRectangle(cornerRadius: 6).stroke(accent.opacity(0.35), lineWidth: 0.8))
        .font(.system(size: 7, design: serif ? .serif : .default))
    }
}

/// 免费模板预览：英文示例（与口径一致；示例不可导出、不代表用户简历内容）。
struct V71TemplatePreviewSheet: View {
    let template: V71TemplateInfo
    @Environment(\.dismiss) private var dismiss

    private var accent: Color {
        switch template.id {
        case "modern": return Color(red: 0.106, green: 0.310, blue: 0.541)
        case "executive": return Color(white: 0.18)
        default: return Color(white: 0.05)
        }
    }
    private var serif: Bool { template.id == "executive" }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    Text(L10n("Sample preview · Not your resume"))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                    VStack(alignment: .leading, spacing: 10) {
                        Text("ALEX MORGAN")
                            .font(.system(size: template.id == "modern" ? 24 : 22, weight: .bold, design: serif ? .serif : .default))
                            .foregroundColor(accent)
                        Text("Backend Engineer · Seattle, WA · alex.morgan@example.com")
                            .font(.system(size: 9, design: serif ? .serif : .default))
                            .foregroundColor(PP.textMid)
                        if template.id != "ats_classic" {
                            Rectangle().fill(accent).frame(height: template.id == "executive" ? 1.5 : 1)
                        }
                        previewSection("EXPERIENCE", [
                            ("Backend Engineer — Northwind", "2023 – Present"),
                            ("• Owned inventory sync service; cut backlog 90% and P95 latency 800ms → 300ms.", ""),
                            ("• Built REST APIs with Spring Boot, MySQL, Redis, and RabbitMQ.", ""),
                        ])
                        previewSection("PROJECTS", [
                            ("Inventory Sync & Compensation", "2024 – 2025"),
                            ("• Designed idempotency, retries, and exception ledger for reliable processing.", ""),
                        ])
                        previewSection("EDUCATION", [
                            ("B.S. Computer Science — State University", "2019 – 2023"),
                        ])
                        previewSection("SKILLS", [
                            ("Languages: Java · Frameworks: Spring Boot, MyBatis", ""),
                            ("Data & Messaging: MySQL, Redis, RabbitMQ", ""),
                        ])
                    }
                    .padding(18)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.paper)
                    .clipShape(RoundedRectangle(cornerRadius: 6))
                    .shadow(color: .black.opacity(0.35), radius: 8, y: 4)
                    Text(L10n("This preview shows the template layout. Generated PDF/DOCX exports use the same server-side template settings."))
                        .font(.system(size: 10)).foregroundColor(PP.textLow)
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(template.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } } }
        }
            }

    @ViewBuilder
    private func previewSection(_ title: String, _ rows: [(String, String)]) -> some View {
        Text(title)
            .font(.system(size: 9, weight: .bold, design: serif ? .serif : .default))
            .foregroundColor(accent)
            .padding(.top, 2)
        ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
            HStack(alignment: .top) {
                Text(row.0)
                    .font(.system(size: 9, design: serif ? .serif : .default))
                    .foregroundColor(PP.paperText)
                Spacer()
                if !row.1.isEmpty {
                    Text(row.1)
                        .font(.system(size: 8, design: serif ? .serif : .default))
                        .foregroundColor(PP.paperMuted)
                }
            }
        }
    }
}

// MARK: - Merge 最终确认（追加 2：默认一键 B001，合并进入前让用户看一眼）
struct V71MergeConfirmSheet: View {
    let session: V71MergeSession
    /// r16：整理进简历路径传「确认合并选中的素材」；默认沿用主流程文案。
    var title: String = L10n("Merge journal evidence")
    var onConfirm: () -> Void
    var onCancel: () -> Void
    @Environment(\.dismiss) private var dismiss

    private var count: Int { session.capture_count ?? session.facts?.count ?? 0 }
    private var preview: String {
        let text = session.context_text ?? ""
        return text.count > 900 ? String(text.prefix(900)) + "\n…" : text
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    V71Card {
                        Text(title).font(.system(size: 18, weight: .bold)).foregroundColor(PP.textHi)
                        Text(L10n("{0} evidence items will be merged", count)).font(.system(size: 13, weight: .semibold)).foregroundColor(PP.accentText)
                        Text(L10n("Truncated: {0}", session.truncated == true ? L10n("Yes (B001 exceeds the upper limit and has been truncated)") : L10n("No")))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                        Text(L10n("The B001 summary is about {0} tokens. It's only added to this review; no resume version is created and your original text isn't changed.", session.context_tokens_estimated ?? 0))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    V71Card {
                        Text(L10n("B001 summary preview")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                        Text(preview)
                            .font(.system(size: 10, design: .monospaced)).foregroundColor(PP.textMid)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Button(L10n("Merge")) {
                        onConfirm()
                        dismiss()
                    }
                    .buttonStyle(.borderedProminent).tint(PP.accentText)
                    Button(L10n("Cancel without merging")) {
                        onCancel()
                        dismiss()
                    }
                    .buttonStyle(.bordered)
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Merge evidence"))
            .navigationBarTitleDisplayMode(.inline)
        }
            }
}
