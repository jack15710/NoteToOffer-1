// BragOrganizeView.swift — v7.1 r16「整理进简历」（Brag 素材整理）。
//
// 产品口径（用户拍板）：
//   - 免费：点「整理进简历」→ 服务端 402 PAYWALL_REQUIRED（不跑 LLM）→ 付费墙；
//   - Brag（3.99）：填目标方向/岗位（可选 JD / 公司）→ 模型只从 brag / capture 里挑素材：
//     materials[]（brag_id / 建议 section / 建议 bullet / why_fit / strength / missing_facts）
//     + not_recommended[] + fit_summary（方向匹配 / 缺口）；不生成简历、不出五席、不出分；
//   - 标准：同样结果；勾选素材 → 一键 merge 预览（B001）→ 确认 → 进评审主流程（不自动写）；
//   - 不虚构：服务端对 brag_id / why_fit grounding / 无来源数字做校验并下发 warnings；
//   - 升级续接：Brag 点「升级 Standard，合并选中的材料」→ 会员页购买成功返回后，
//     若 tier=standard 自动进入 merge 预览（不丢已选素材与方向）。
// 所有价格/额度文案由服务端下发，本页不写死数字。
import SwiftUI
import UIKit

// MARK: - Models（与 /api/brag/organize 响应逐字段对齐）

struct BragOrganizeMaterial: Codable, Identifiable, Hashable {
    var brag_id: String
    var section: String
    var bullet: String
    var why_fit: String
    var strength: String
    var missing_facts: [String]?
    var occurred_at: String?
    var origin: String?
    var grounded: Bool?
    var number_issues: [String]?
    var id: String { brag_id }

    var strengthLabel: String {
        switch strength {
        case "high": return L10n("Powerful")
        case "low": return L10n("Weak")
        default: return L10n("Middle")
        }
    }
    var sectionLabel: String {
        switch section {
        case "summary": return "Summary"
        case "experience": return "Experience"
        case "projects": return "Projects"
        case "skills": return "Skills"
        case "education": return "Education"
        case "certifications": return "Certifications"
        default: return section.isEmpty ? "Other" : section
        }
    }
}

struct BragOrganizeRejected: Codable, Identifiable, Hashable {
    var brag_id: String
    var reason: String
    var occurred_at: String?
    var origin: String?
    var id: String { brag_id }
}

struct BragOrganizeFit: Codable, Hashable {
    var overall: String
    var direction_fit: String
    var gaps: [String]
    var overallLabel: String {
        switch overall {
        case "strong": return L10n("Strong direction matching")
        case "weak": return L10n("Weak direction matching")
        default: return L10n("Orientation matching is average")
        }
    }
}

struct BragOrganizeQuota: Codable, Hashable {
    var feature: String?
    var tier: String?
    var allowed: Bool?
    var limit: Int?
    var used: Int?
    var remaining: Int?
    var period: String?
}

struct BragOrganizeResult: Codable {
    var organize_id: String
    var tier: String?
    var target_direction: String
    var fit_summary: BragOrganizeFit
    var materials: [BragOrganizeMaterial]
    var not_recommended: [BragOrganizeRejected]
    var warnings: [String]
    var entries_used: Int
    var quota: BragOrganizeQuota?
    var prompt_source: String?
    var created_at: String?
}

// MARK: - API

@MainActor
final class BragOrganizeAPI {
    static let shared = BragOrganizeAPI()
    private let api = APIClient.shared

    func organize(targetDirection: String, role: String, company: String, jd: String) async -> APIResult<BragOrganizeResult> {
        var body: [String: Any] = ["target_direction": targetDirection]
        if !role.isEmpty { body["role"] = role }
        if !company.isEmpty { body["company"] = company }
        if !jd.isEmpty { body["jd_text"] = jd }
        return await api.request("POST", "/api/brag/organize", body: body)
    }
}

// MARK: - View

struct BragOrganizeView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) private var showPaywall

    @State private var target = ""
    @State private var role = ""
    @State private var company = ""
    @State private var jd = ""
    @State private var showOptional = false
    @State private var result: BragOrganizeResult?
    @State private var selected: Set<String> = []
    @State private var busy = false
    @State private var error: String?
    @State private var paywallRequired = false
    @State private var quotaExhausted = false
    @State private var pendingUpgrade = false
    @State private var upgradeNote: String?
    @State private var mergePreview: V71MergeSession?
    @State private var mergeSession: V71MergeSession?
    @State private var showMergeConfirm = false
    @State private var mergeBusy = false
    @State private var mergeError: String?
    @State private var showReviewFlow = false
    @State private var reviewTarget = ""

    // 证据卡分享（r19）：默认匿名；无公开链接/服务器写入/扣权益。
    @State private var profileName = ""
    @State private var showShareName = false
    @State private var showShareSheet = false
    @State private var shareCopied = false

    private var tier: String { app.paywall?.v71_tier ?? "free" }
    private var isStandard: Bool { tier == "standard" }
    private var isBrag: Bool { tier == "brag" }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if let error { errorCard }
                if let n = upgradeNote {
                    Text(n).font(.system(size: 12)).foregroundColor(PP.green)
                }
                if result == nil {
                    inputCard
                } else {
                    resultView
                }
            }.padding(16)
                // 底部 Tab 安全区：分享卡/下一步不被 Tab 遮挡。
                .padding(.bottom, 90)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("Organize into resume"))
        .navigationBarTitleDisplayMode(.inline)
        // 关键页限制 Dynamic Type 上限（超大字号下卡片文字换行不截断）。
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .navigationDestination(isPresented: $showReviewFlow) {
            ReviewFlowV71View(initialMergeSessionID: mergeSession?.id, prefillTargetRole: reviewTarget)
                .environmentObject(app)
        }
        // 系统 ShareSheet（纯文本，不含公开链接/服务器上传）。
        .sheet(isPresented: $showShareSheet) {
            ShareSheet(items: [shareText])
        }
        .sheet(isPresented: $showMergeConfirm) {
            if let ms = mergePreview {
                V71MergeConfirmSheet(session: ms, title: L10n("Confirm to merge selected materials")) {
                    mergeSession = ms
                    reviewTarget = result?.target_direction ?? target
                    mergePreview = nil
                    showMergeConfirm = false
                    showReviewFlow = true          // 只进评审主流程；不自动生成、不写简历
                } onCancel: {
                    mergePreview = nil
                    showMergeConfirm = false
                }
            }
        }
        // 升级续接：Brag 点升级 → 会员页购买/返回后 tier=standard → 自动进入 merge 预览。
        // iOS 17 两参闭包是 (oldValue, newValue)。
        .onChange(of: app.paywall?.v71_tier) { _, newTier in
            guard pendingUpgrade, newTier == "standard", result != nil else { return }
            pendingUpgrade = false
            upgradeNote = L10n("Upgrade successful, continue to merge the selected {0} materials", selected.count)
            // 会员页/到账弹窗还占着 presentation：先“自动生成预览”（不弹 sheet），
            // 结果页「下一步」出现「继续合并预览（N 条）」一键进入；不丢已选素材与方向。
            Task {
                try? await Task.sleep(nanoseconds: 600_000_000)
                await MainActor.run { previewMerge(present: false) }
            }
        }
        .task {
            #if DEBUG
            // 截图/验收入口（仅 Debug，不跑 LLM）：PP_BRAG_ORGANIZE_FIXTURE=1 直接展示一份
            // 本地样例整理结果，用于验证证据卡分享与匿名开关；正常导航不受影响。
            if ProcessInfo.processInfo.environment["PP_BRAG_ORGANIZE_FIXTURE"] == "1", result == nil {
                let fixture = BragOrganizeResult.qaFixture
                result = fixture
                selected = Set(fixture.materials.map { $0.brag_id })
            }
            #endif
            await loadProfileNameForShare()
        }
    }

    // MARK: 输入（目标方向必填；JD/公司可选）

    private var inputCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            V71Card {
                Text(L10n("Organize into resume")).font(.system(size: 18, weight: .bold)).foregroundColor(PP.textHi)
                Text(L10n("AI picks out materials from your brag/notes that are useful in the target direction, and gives suggested paragraphs, bullets, and reasons why you can go in this direction. It only organizes materials, does not generate resumes, and does not issue scores."))
                    .font(.system(size: 11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            V71Card {
                Text(L10n("Target direction/position*")).font(.system(size: 12)).foregroundColor(PP.textMid)
                TextField(L10n("For example, Backend Engineer / growth marketing"), text: $target)
                    .textFieldStyle(.plain)
                    .padding(10).background(PP.bgCardHi).clipShape(RoundedRectangle(cornerRadius: 8))
                Button(showOptional ? L10n("Hide JD/Company (optional)") : L10n("Fill in JD/Company (optional)")) {
                    showOptional.toggle()
                }
                .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                if showOptional {
                    field(L10n("Position name (optional, default is target direction)"), $role, 40)
                    field(L10n("Company (optional)"), $company, 40)
                    field(L10n("JD original text (optional; JD matching will be more accurate)"), $jd, 120)
                }
                Button { Task { await organize() } } label: {
                    PPPrimaryButton(title: busy ? L10n("Under preparation…") : L10n("Organize into resume"), loading: busy)
                }
                .disabled(busy || target.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                Text(L10n("It will consume 1 material sorting quota (backend configuration); this function is not included for free. Failure will automatically refund the amount."))
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
            }
            if tier == "free" {
                V71Card {
                    Text(L10n("The free version does not include material organization")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                    Text(L10n("Brag members can organize it once a month; standard members can organize it and merge it directly into the main review process. Please see the membership page for prices and quotas (issued by the backend configuration)."))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(L10n("View membership plans")) {
                        // 整理素材属于 Brag 能力 → 会员页同时展示 Brag / 标准两档（价格服务端下发）
                        showPaywall.wrappedValue = PaywallContext(reason: .generic)
                    }
                    .buttonStyle(.bordered)
                }
            }
        }
    }

    private var errorCard: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(error ?? "").font(.system(size: 13)).foregroundColor(PP.red)
            if paywallRequired {
                Button(L10n("Open the plans page to upgrade")) {
                    showPaywall.wrappedValue = PaywallContext(reason: .generic)
                }
                .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.accentText)
            }
            if quotaExhausted {
                Text(L10n("The number of times of sorting this month has been used up; it will be reset next month. You can also manually write the materials into your resume first."))
                    .font(.system(size: 11)).foregroundColor(PP.textLow)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(10).background(PP.red.opacity(0.12)).clipShape(RoundedRectangle(cornerRadius: 10))
    }

    // MARK: 结果（fit_summary + 可勾选素材 + not_recommended + 下一步）

    private var resultView: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let r = result {
                V71Card {
                    HStack(alignment: .firstTextBaseline) {
                        Text(L10n("Direction matching")).font(.system(size: 12)).foregroundColor(PP.textMid)
                        Spacer()
                        Text(r.fit_summary.overallLabel)
                            .font(.system(size: 12, weight: .bold))
                            .foregroundColor(r.fit_summary.overall == "strong" ? PP.green : (r.fit_summary.overall == "weak" ? PP.red : PP.yellow))
                    }
                    Text(r.target_direction).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                    Text(r.fit_summary.direction_fit).font(.system(size: 12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    if !r.fit_summary.gaps.isEmpty {
                        Text(L10n("Gap")).font(.system(size: 11, weight: .bold)).foregroundColor(PP.yellow)
                        ForEach(r.fit_summary.gaps, id: \.self) { g in
                            Text("· " + g).font(.system(size: 11)).foregroundColor(PP.textMid)
                        }
                    }
                    Text(L10n("Total {0} available materials · Entered not_recommended {1} items · Source records {2} items", r.materials.count, r.not_recommended.count, r.entries_used))
                        .font(.system(size: 10)).foregroundColor(PP.textLow)
                    if let q = r.quota, let rem = q.remaining {
                        Text(L10n("Remaining sorted {0} times this month", rem)).font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                }

                HStack {
                    Text(L10n("Check the items to be merged")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Button(selected.count == r.materials.count ? L10n("Select none") : L10n("Select all")) {
                        if selected.count == r.materials.count { selected = [] }
                        else { selected = Set(r.materials.map { $0.brag_id }) }
                    }
                    .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                }
                if r.materials.isEmpty {
                    V71Card {
                        Text(L10n("No material suitable for this direction was found this time. Change the direction, or write down a few more real experiences before sorting them out."))
                            .font(.system(size: 12)).foregroundColor(PP.textMid)
                    }
                }
                ForEach(r.materials) { m in
                    materialCard(m)
                }
                if !r.not_recommended.isEmpty {
                    notRecommendedCard(r.not_recommended)
                }
                if !r.warnings.isEmpty {
                    warningsCard(r.warnings)
                }

                shareCard

                // 下一步：标准直接 merge 预览；Brag 升级后续接；免费看墙。
                V71Card {
                    Text(L10n("Next step")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                    if let ms = mergePreview {
                        Text(L10n("Merged preview generated: {0} materials (B001, model not run)", ms.capture_count ?? selected.count))
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.green)
                        Button {
                            showMergeConfirm = true
                        } label: {
                            PPPrimaryButton(title: L10n("Continue merging previews ({0} items)", ms.capture_count ?? selected.count))
                        }
                    } else if let ms = mergeSession {
                        Text(L10n("The merger of {0} materials has been confirmed; continuing the review will inject this P1.", ms.capture_count ?? selected.count))
                            .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.green)
                        Button {
                            reviewTarget = result?.target_direction ?? target
                            showReviewFlow = true
                        } label: {
                            PPPrimaryButton(title: L10n("Enter the main review process"))
                        }
                    } else if isStandard {
                        Text(L10n("Merge the selected materials into B001 evidence summary (deterministic aggregation, no model running), and enter the main review process after confirmation; resumes will not be automatically written."))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        Button { previewMerge() } label: {
                            PPPrimaryButton(title: mergeBusy ? L10n("Merging preview...") : L10n("One-click merge preview ({0} items)", selected.count), loading: mergeBusy)
                        }
                        .disabled(mergeBusy || selected.isEmpty)
                    } else if isBrag {
                        Text(L10n("After upgrading to standard membership, you can merge the selected materials into the main review process with one click (retaining the currently selected materials and directions)."))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        Button { upgradeAndContinue() } label: {
                            PPPrimaryButton(title: pendingUpgrade ? L10n("Upgrading...(continues automatically after completion)") : L10n("Upgrade Standard, merge selected materials ({0} items)", selected.count))
                        }
                        .disabled(pendingUpgrade || selected.isEmpty)
                        if pendingUpgrade {
                            Button(L10n("Already upgraded? continue merging")) { previewMerge() }
                                .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                        }
                    } else {
                        Button(L10n("View membership plans")) {
                            showPaywall.wrappedValue = PaywallContext(reason: .generic)
                        }
                        .buttonStyle(.bordered)
                    }
                    if let mergeError { Text(mergeError).font(.system(size: 11)).foregroundColor(PP.yellow) }
                }

                Button(L10n("Reorganize in another direction")) {
                    result = nil
                    selected = []
                    upgradeNote = nil
                }
                .buttonStyle(.bordered)
                Text(L10n("The materials are just suggestions: please check each bullet and number yourself before sending, and fill in missing facts using missing_facts."))
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
            }
        }
    }

    // MARK: - 证据卡分享（r19：纯文本 + 系统 ShareSheet；默认匿名，不上传/不发帖/不扣权益）

    private var selectedMaterials: [BragOrganizeMaterial] {
        guard let r = result else { return [] }
        return r.materials.filter { selected.contains($0.brag_id) }
    }

    private var shareText: String {
        guard let r = result else { return "" }
        return buildEvidenceCard(r, selectedMaterials)
    }

    private var sharePreview: String {
        let t = shareText
        return t.count > 1200 ? String(t.prefix(1200)) + "\n…" : t
    }

    private var shareCard: some View {
        V71Card {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Share evidence card")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("{0} items selected", selectedMaterials.count)).font(.system(size: 10)).foregroundColor(PP.textLow)
            }
            Text(L10n("Generate English Evidence Card from the selected materials: target direction/what was done/technology stack or method/results/skills. Anonymous by default; use system share panel or copy text."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Toggle(isOn: $showShareName) {
                Text(profileName.isEmpty ? L10n("Display name (resume name not read)") : L10n("Display name ({0})", profileName))
                    .font(.system(size: 12)).foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .tint(PP.accentText)
            .disabled(profileName.isEmpty)
            .accessibilityIdentifier("brag.share.showName")
            Text(L10n("Phone numbers, email addresses, and company specific names are always removed; anonymous organizations remain general."))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)

            if shareText.isEmpty {
                Text(L10n("Before you can generate/share an evidence card, you must check at least one piece of material above."))
                    .font(.system(size: 11)).foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("brag.share.empty")
            } else {
                Text(sharePreview)
                    .font(.system(size: 10, design: .monospaced)).foregroundColor(PP.textMid)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                    .accessibilityIdentifier("brag.share.preview")
            }

            HStack(spacing: 8) {
                Button {
                    showShareSheet = true
                } label: {
                    Label(L10n("Share"), systemImage: "square.and.arrow.up")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 12)))
                }
                .buttonStyle(.plain)
                .disabled(shareText.isEmpty)
                .opacity(shareText.isEmpty ? 0.45 : 1)
                .accessibilityIdentifier("brag.share.button")

                Button {
                    copyShareText()
                } label: {
                    Label(shareCopied ? L10n("Copied") : L10n("Copy text"), systemImage: shareCopied ? "checkmark" : "doc.on.doc")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundColor(PP.accentText)
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
                }
                .buttonStyle(.plain)
                .disabled(shareText.isEmpty)
                .opacity(shareText.isEmpty ? 0.45 : 1)
                .accessibilityIdentifier("brag.share.copy")
            }

            Text(L10n("Please confirm that it does not contain company confidential/customer information; it is recommended to read it thoroughly before sending."))
                .font(.system(size: 10)).foregroundColor(PP.yellow)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    @MainActor
    private func loadProfileNameForShare() async {
        guard profileName.isEmpty else { return }
        if case .ok(let p) = await V71API.shared.profile() {
            profileName = p.name.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }

    private func copyShareText() {
        guard !shareText.isEmpty else { return }
        UIPasteboard.general.string = shareText
        shareCopied = true
        Task {
            try? await Task.sleep(nanoseconds: 1_800_000_000)
            await MainActor.run { shareCopied = false }
        }
    }

    /// 英文证据卡：只用已勾选素材里的原文/why_fit/数字，不编造未提供的事实。
    private func buildEvidenceCard(_ r: BragOrganizeResult, _ mats: [BragOrganizeMaterial]) -> String {
        guard !mats.isEmpty else { return "" }
        let bullets = mats.map { shareClean($0.bullet) }.filter { !$0.isEmpty }
        let why = mats.map { shareClean($0.why_fit) }.filter { !$0.isEmpty }
        let allText = bullets.joined(separator: " ")
        let tech = matchedShareKeywords(in: allText, from: Self.techKeywords)
        let methods = matchedShareKeywords(in: allText, from: Self.methodKeywords)
        let results = quantifiedShareLines(from: bullets)

        var lines: [String] = []
        lines.append("NOTETOOFFER · EVIDENCE CARD")
        lines.append("")
        if showShareName, !profileName.isEmpty {
            lines.append("Candidate: \(profileName)")
        }
        lines.append("TARGET DIRECTION")
        lines.append(shareClean(r.target_direction))
        lines.append("")
        lines.append("WHAT I DID")
        lines.append(contentsOf: bullets.map { "• " + $0 })
        lines.append("")
        lines.append("TECH STACK / METHODS")
        if tech.isEmpty && methods.isEmpty {
            lines.append("• Not stated in the selected evidence.")
        } else {
            if !tech.isEmpty { lines.append("• Tech: " + tech.joined(separator: " · ")) }
            if !methods.isEmpty { lines.append("• Methods: " + methods.joined(separator: " · ")) }
        }
        lines.append("")
        lines.append("RESULTS (AS RECORDED)")
        if results.isEmpty {
            lines.append("• No quantified result in the selected evidence — add one if you have it.")
        } else {
            lines.append(contentsOf: results.map { "• " + $0 })
        }
        lines.append("")
        lines.append("SKILLS / WHY IT MATTERS")
        if why.isEmpty {
            lines.append("• See the selected evidence above.")
        } else {
            lines.append(contentsOf: why.map { "• " + $0 })
        }
        lines.append("")
        lines.append("Generated with NoteToOffer · \(mats.count) selected evidence item(s).")
        return lines.joined(separator: "\n")
    }

    /// 默认匿名：移除链接/邮箱/电话/用户填写的公司名；姓名仅在「显示姓名」打开时保留。
    private func shareClean(_ raw: String) -> String {
        var t = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty else { return "" }
        t = t.replacingOccurrences(of: #"https?://\S+"#, with: "[link removed]", options: .regularExpression)
        t = t.replacingOccurrences(of: #"[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}"#, with: "[email removed]", options: .regularExpression)
        t = t.replacingOccurrences(of: #"\+\d[\d\s().-]{7,}\d"#, with: "[phone removed]", options: .regularExpression)
        t = t.replacingOccurrences(of: #"(?<!\d)\d{10,}(?!\d)"#, with: "[phone removed]", options: .regularExpression)
        let org = company.trimmingCharacters(in: .whitespacesAndNewlines)
        if org.count >= 2 {
            t = t.replacingOccurrences(of: org, with: "a company", options: [.caseInsensitive])
        }
        if !showShareName, profileName.count >= 2 {
            t = t.replacingOccurrences(of: profileName, with: "the candidate", options: [.caseInsensitive])
        }
        return t.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// 只抽取 bullet 里已有的数字片段（不改写/不推导）。
    private func quantifiedShareLines(from bullets: [String]) -> [String] {
        var out: [String] = []
        for b in bullets {
            let sentences = b
                .replacingOccurrences(of: ";", with: ". ")
                .replacingOccurrences(of: "；", with: "。")
                .components(separatedBy: ". ")
                .flatMap { $0.components(separatedBy: "。") }
            for s in sentences {
                let t = s.trimmingCharacters(in: CharacterSet(charactersIn: " .。"))
                if t.rangeOfCharacter(from: .decimalDigits) != nil, !out.contains(t) {
                    out.append(t)
                }
            }
        }
        return Array(out.prefix(6))
    }

    /// 关键词只做确定性匹配（词边界）；不猜技术栈。
    private func matchedShareKeywords(in text: String, from list: [String]) -> [String] {
        guard !text.isEmpty else { return [] }
        var out: [String] = []
        for k in list {
            let escaped = NSRegularExpression.escapedPattern(for: k)
            let pattern = "(?i)(?<![A-Za-z0-9])\(escaped)(?![A-Za-z0-9])"
            if text.range(of: pattern, options: .regularExpression) != nil,
               !out.contains(where: { $0.caseInsensitiveCompare(k) == .orderedSame }) {
                out.append(k)
            }
        }
        return out
    }

    private static let techKeywords: [String] = [
        "Python", "Java", "Go", "Golang", "JavaScript", "TypeScript", "React", "Vue", "Angular",
        "Node.js", "Swift", "Kotlin", "SQL", "MySQL", "PostgreSQL", "Redis", "Kafka", "RabbitMQ",
        "Docker", "Kubernetes", "AWS", "GCP", "Azure", "Spring Boot", "Django", "Flask", "FastAPI",
        "Spark", "Hadoop", "Hive", "Tableau", "Power BI", "Excel", "Figma", "Git", "Linux",
        "REST", "GraphQL", "gRPC", "PyTorch", "TensorFlow", "Machine Learning", "NLP", "LLM",
        "HTML", "CSS", "Tailwind"
    ]

    private static let methodKeywords: [String] = [
        "A/B testing", "user research", "data analysis", "agile", "scrum",
        "stakeholder management", "project management", "experimentation", "automation",
        "ETL", "data pipeline", "dashboard", "forecasting", "segmentation", "cross-functional"
    ]

    private func materialCard(_ m: BragOrganizeMaterial) -> some View {
        let isOn = selected.contains(m.brag_id)
        return Button {
            if isOn { selected.remove(m.brag_id) } else { selected.insert(m.brag_id) }
        } label: {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 8) {
                    Image(systemName: isOn ? "checkmark.square.fill" : "square")
                        .font(.system(size: 16)).foregroundColor(isOn ? PP.accentText : PP.textLow)
                    Text(m.sectionLabel)
                        .font(.system(size: 10, weight: .bold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(PP.accent.opacity(0.14).clipShape(Capsule()))
                    Text(L10n("Strength") + m.strengthLabel).font(.system(size: 10)).foregroundColor(PP.textLow)
                    if m.grounded == false {
                        Text(L10n("Facts not cited"))
                            .font(.system(size: 10, weight: .semibold)).foregroundColor(PP.yellow)
                    }
                    Spacer()
                    if let at = m.occurred_at, !at.isEmpty {
                        Text(String(at.prefix(10))).font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                }
                Text(m.bullet).font(.system(size: 13, weight: .semibold)).foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
                Text(L10n("Why you can go in this direction:") + m.why_fit).font(.system(size: 11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                if let mf = m.missing_facts, !mf.isEmpty {
                    Text(L10n("Still missing:") + mf.joined(separator: L10nPunct.clause)).font(.system(size: 10)).foregroundColor(PP.yellow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let ni = m.number_issues, !ni.isEmpty {
                    Text(L10n("The source of the numbers was not found in the original article:") + ni.joined(separator: L10nPunct.list)).font(.system(size: 10)).foregroundColor(PP.red)
                }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard)
            .overlay(RoundedRectangle(cornerRadius: 16).stroke(isOn ? PP.accent.opacity(0.55) : Color.clear, lineWidth: 1))
            .clipShape(RoundedRectangle(cornerRadius: 16))
        }
        .buttonStyle(.plain)
    }

    private func notRecommendedCard(_ list: [BragOrganizeRejected]) -> some View {
        V71Card {
            Text(L10n("There is no resume material this time ({0})", list.count)).font(.system(size: 13, weight: .bold)).foregroundColor(PP.textHi)
            ForEach(list) { r in
                VStack(alignment: .leading, spacing: 1) {
                    Text(r.brag_id).font(.system(size: 10, design: .monospaced)).foregroundColor(PP.textLow)
                    Text(r.reason.isEmpty ? L10n("No reason given") : r.reason).font(.system(size: 11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }.padding(.vertical, 2)
            }
        }
    }

    private func warningsCard(_ ws: [String]) -> some View {
        V71Card {
            Text(L10n("Organizing Tips")).font(.system(size: 13, weight: .bold)).foregroundColor(PP.yellow)
            ForEach(ws, id: \.self) { w in
                Text("· " + w).font(.system(size: 11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: actions

    private func organize() async {
        let t = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty else { error = L10n("Write down the target direction/position first"); return }
        busy = true; error = nil; paywallRequired = false; quotaExhausted = false
        let r = await BragOrganizeAPI.shared.organize(
            targetDirection: t,
            role: role.trimmingCharacters(in: .whitespacesAndNewlines),
            company: company.trimmingCharacters(in: .whitespacesAndNewlines),
            jd: jd.trimmingCharacters(in: .whitespacesAndNewlines))
        busy = false
        switch r {
        case .ok(let out):
            result = out
            // 默认全选服务端已通过校验的素材；用户可再取消。
            selected = Set(out.materials.map { $0.brag_id })
            upgradeNote = nil
        case .fail(let e):
            error = e.message
            paywallRequired = e.isPaywall
            quotaExhausted = e.isQuota
            if e.isPaywall {
                showPaywall.wrappedValue = PaywallContext(reason: .generic)
            }
        }
    }

    private func upgradeAndContinue() {
        guard !selected.isEmpty else { return }
        pendingUpgrade = true
        upgradeNote = L10n("After purchasing Standard, selected materials will automatically continue to be merged.")
        showPaywall.wrappedValue = PaywallContext(reason: .generic)
    }

    /// 用已选素材创建 B001 预览（不跑模型、不写简历；确认后才把 merge_session_id 交给评审）。
    /// present=false：只生成预览到状态里（升级续接等会员页关闭后再让用户一键弹出，避免 sheet 抢展示）。
    private func previewMerge(present: Bool = true) {
        guard !selected.isEmpty else { mergeError = L10n("Please select at least one material first"); return }
        mergeBusy = true; mergeError = nil
        let ids = Array(selected)
        Task {
            let r = await V71API.shared.createMergeSession(captureIDs: ids)
            await MainActor.run {
                mergeBusy = false
                switch r {
                case .ok(let box):
                    if let ms = box.merge_session {
                        mergePreview = ms
                        if present { showMergeConfirm = true }
                    } else {
                        mergeError = box.note ?? L10n("No assets to merge")
                    }
                case .fail(let e):
                    mergeError = e.message
                    if e.isPaywall { showPaywall.wrappedValue = PaywallContext(reason: .generic) }
                }
            }
        }
    }

    private func field(_ label: String, _ text: Binding<String>, _ height: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(.system(size: 11)).foregroundColor(PP.textMid)
            TextEditor(text: text).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .frame(height: height)
                .padding(6)
                .background(PP.bgCardHi)
                .clipShape(RoundedRectangle(cornerRadius: 8))
        }
    }
}

#if DEBUG
// MARK: - QA 截图样例（仅 Debug；PP_BRAG_ORGANIZE_FIXTURE=1）
//
// 证据卡分享截图不需要跑 LLM：启动时把这份本地样例塞进结果态即可。
// 样例故意包含可提取的技术词/数字，用来验证「技术栈方法 / 结果」抽取；
// 正常导航、Release 包都不包含该入口。
extension BragOrganizeResult {
    static var qaFixture: BragOrganizeResult {
        BragOrganizeResult(
            organize_id: "org_qa_fixture",
            tier: "standard",
            target_direction: "Backend Engineer",
            fit_summary: BragOrganizeFit(
                overall: "strong",
                direction_fit: "Selected evidence maps to backend reliability, automation, and measurable delivery impact.",
                gaps: ["Add one example of cross-team leadership if you have it."]
            ),
            materials: [
                BragOrganizeMaterial(
                    brag_id: "brag_qa_1",
                    section: "experience",
                    bullet: "Built an inventory sync service with Go, PostgreSQL, and Redis; cut P95 latency from 800ms to 300ms and reduced manual reconciliation by 90%.",
                    why_fit: "Shows backend depth, reliability ownership, and measurable performance impact.",
                    strength: "high",
                    missing_facts: ["team size"],
                    occurred_at: "2026-10-12",
                    origin: "qa_fixture",
                    grounded: true,
                    number_issues: nil
                ),
                BragOrganizeMaterial(
                    brag_id: "brag_qa_2",
                    section: "projects",
                    bullet: "Automated weekly operations reporting with Python and SQL; replaced 12 manual reports and saved about 6 hours per week.",
                    why_fit: "Demonstrates automation, data analysis, and cross-functional delivery.",
                    strength: "high",
                    missing_facts: nil,
                    occurred_at: "2026-10-20",
                    origin: "qa_fixture",
                    grounded: true,
                    number_issues: nil
                ),
                BragOrganizeMaterial(
                    brag_id: "brag_qa_3",
                    section: "skills",
                    bullet: "Comfortable with Docker, Kubernetes, and REST API design; used A/B testing to validate an internal workflow change.",
                    why_fit: "Evidence of production tooling, API design, and experiment-driven decisions.",
                    strength: "medium",
                    missing_facts: nil,
                    occurred_at: "2026-11-02",
                    origin: "qa_fixture",
                    grounded: true,
                    number_issues: nil
                )
            ],
            not_recommended: [
                BragOrganizeRejected(
                    brag_id: "brag_qa_old",
                    reason: "A generic team update without a clear action or result.",
                    occurred_at: "2026-09-01",
                    origin: "qa_fixture"
                )
            ],
            warnings: [L10n("QA sample: only used for Debug screenshots, not actual finishing results.")],
            entries_used: 3,
            quota: BragOrganizeQuota(
                feature: "brag_organize",
                tier: "standard",
                allowed: true,
                limit: 3,
                used: 1,
                remaining: 2,
                period: "2026-11"
            ),
            prompt_source: "qa_fixture",
            created_at: "2026-11-17T00:00:00Z"
        )
    }
}
#endif

/// QA 截图根（仅 `PP_BRAG_ORGANIZE=1`）：正常导航下会员页 sheet 由 RootTabView 提供，
/// 这里自带一份，保证 402 付费墙与「升级后续接」在截图入口里行为一致。
struct BragOrganizeQARoot: View {
    @State private var paywallContext: PaywallContext?
    var body: some View {
        NavigationStack { BragOrganizeView() }
            .sheet(item: $paywallContext) { ctx in
                PaywallView(context: ctx)
            }
            .environment(\.showPaywall, $paywallContext)
    }
}
