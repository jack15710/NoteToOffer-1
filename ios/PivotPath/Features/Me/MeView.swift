// MeView.swift — 我的 Tab（index-4 屏 12）：账号/权益/订阅管理/设置。
import SwiftUI

struct MeView: View {
    @EnvironmentObject var app: AppState
    // v7.1 r32 外观
    @ObservedObject private var theme = ThemeManager.shared
    @State private var showAccountUpgrade = false
    @State private var accountUpgradeMode: AccountUpgradeMode = .bind
    @State private var showAuthSheet = false
    // v4.5 P-50：设置区新增（音频保留默认 false；每周小结 v4.5.x 生效——UI 先落位）
    @AppStorage("pp.keep_audio") private var keepAudio = false
    @AppStorage("pp.weekly_digest") private var weeklyDigest = false
    @State private var packLeft = 0            // v5.2 面试包余额
    // v6.0 学生模式（只加这一段；其它区块与付费逻辑不动）
    // r121：模式选择从两档改为三档（在校生 / 毕业 0–2 年 / 职场人士），在本页用 sheet 修改。
    @State private var showModeStageSheet = false
    // r126：App Store 账号删除（DELETE /api/account；独立的危险操作区块 + 输入确认）。
    @State private var showDeleteAccount = false
    @State private var deleteConfirmText = ""
    @State private var deleteError: String?
    @State private var deletingAccount = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack(spacing: 14) {
                        ZStack {
                            Circle().fill(PP.accentSoft).frame(width: 56, height: 56)
                            Text(String((app.account?.email ?? "?").prefix(1)).uppercased())
                                .font(PP.font(22, .bold)).foregroundColor(PP.accentText)
                        }
                        VStack(alignment: .leading, spacing: 3) {
                            Text(app.account?.email ?? L10n("Not signed in"))
                                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                            HStack(spacing: 6) {
                                PPBadge(text: tierName, tint: tierTint)
                                if app.account?.is_device == true {
                                    PPBadge(text: L10n("Device account · No email linked"), tint: PP.yellow)
                                } else if app.account?.email_verified == true {
                                    PPBadge(text: L10n("Email verified"), tint: PP.green)
                                }
                            }
                            if let username = app.account?.username, !username.isEmpty {
                                Text("@" + username)
                                    .font(PP.font(11)).foregroundColor(PP.textLow)
                            }
                        }
                    }
                    .padding(.vertical, 4)
                }

                // v7.1 r31 i18n：语言设置（English 默认 / 中文第二包；立即生效并持久化）
                Section(L10n("Language")) {
                    NavigationLink {
                        LanguageSettingsView()
                    } label: {
                        HStack {
                            Label(L10n("Language"), systemImage: "globe")
                            Spacer()
                            Text(LocalizationManager.shared.language.displayName)
                                .font(PP.font(12))
                                .foregroundColor(PP.textLow)
                        }
                    }
                    .accessibilityIdentifier("me-language")
                }

                // v7.1 r32：外观（Light 默认 / Dark / System；即时生效并持久化）
                Section(L10n("Appearance")) {
                    NavigationLink {
                        AppearanceSettingsView()
                    } label: {
                        HStack {
                            Label(L10n("Appearance"), systemImage: "circle.lefthalf.filled")
                            Spacer()
                            Text(theme.appearance.displayName)
                                .font(PP.font(12))
                                .foregroundColor(PP.textLow)
                        }
                    }
                    .accessibilityIdentifier("me-appearance")
                }

                Section(L10n("Account")) {
                    // 注册/绑定统一入口：设备匿名账号走 bind；没有账号的新设备走 register。
                    if app.account?.is_device == true || app.account == nil || app.account?.email_verified == false {
                        Button {
                            accountUpgradeMode = app.account?.is_device == true ? .bind : .register
                            showAccountUpgrade = true
                        } label: {
                            Label(L10n("Register / link email to upgrade your account"), systemImage: "envelope.badge.fill")
                        }
                        .accessibilityIdentifier("me-account-upgrade")
                    }
                    Button { showAuthSheet = true } label: {
                        Label(app.account?.is_device == true ? L10n("Already have an email account? Log in to switch") : L10n("Switch account (log in / sign up)"),
                              systemImage: "arrow.triangle.2.circlepath")
                    }
                }

                // r126：学生模式区块只保留「当前模式/档位切换 + 学生邮箱验证」；
                // 学生档案字段/Career Record 已下线（Career Record 迁到学生首页「更多」）。
                Section(L10n("Student mode")) {
                    HStack {
                        Label(L10n("Current mode"), systemImage: "person.crop.rectangle")
                        Spacer()
                        Text(app.studentStage?.shortTitle ?? studentModeName)
                            .font(PP.font(14, .semibold))
                            .foregroundColor(app.accountMode == "student" ? PP.accentText : PP.textMid)
                    }

                    Button {
                        showModeStageSheet = true
                    } label: {
                        Label(L10n("Change mode and stage"), systemImage: "arrow.triangle.2.circlepath")
                    }

                    // 模式切换本地立即生效；服务端同步失败时只提示，不阻断使用。
                    if app.modeSyncNeeded {
                        Button {
                            Task { await app.retryModeSync() }
                        } label: {
                            Label(L10n("Will retry sync later"), systemImage: "arrow.clockwise")
                                .font(PP.font(12)).foregroundColor(PP.yellow)
                        }
                        .accessibilityIdentifier("me.mode.syncPending")
                    }

                    // r126：学生邮箱验证是学生模式唯一保留的资料入口（复用现有 StudentVerifyView）。
                    // TODO(r126): 验证通过后的权益发放 hook 接在 StudentVerifyView.confirm() 成功分支
                    //（服务端 grant 是后续任务，本 pass 不实现）。
                    NavigationLink { StudentVerifyView() } label: {
                        Label(L10n("Verify student status (school email)"), systemImage: "checkmark.seal.fill")
                    }
                }

                Section(L10n("Subscription & entitlements")) {
                    // r17：邀请制灰度（feature.payments=false）不引导购买，只出邀请码入口与到期/剩余。
                    if inviteMode {
                        NavigationLink { InviteV71View() } label: {
                            Label(app.inviteStatus?.invite?.active == true ? L10n("Invite code / beta access") : L10n("Enter an invite code for beta access"),
                                  systemImage: "ticket.fill")
                        }
                        LabeledRow(L10n("Beta access"), inviteTierText)
                        if let exp = app.inviteStatus?.invite?.expires_at, exp.count >= 10 {
                            LabeledRow(L10n("Expires"), String(exp.prefix(10)))
                        }
                        LabeledRow(L10n("Billing"), L10n("Invite-only beta · Free"))
                    } else if app.iapEnabled {
                        // v7.1 P0：旧 pro/冲刺包/面试包价格卡下线，价格统一在会员页由 config_items 下发。
                        // r71：只有后台 iap_enabled 打开后才出现购买入口（当前默认关闭 → 不显示付费墙）。
                        NavigationLink { PaywallView(context: PaywallContext(reason: .generic)) } label: {
                            Label(L10n("View plan / upgrade"), systemImage: "crown.fill")
                        }
                    }
                    LabeledRow(L10n("Current plan"), v71TierName)
                    if packLeft > 0 {
                        LabeledRow(L10n("Interview pack credits"), L10n("{0}", packLeft))
                    }
                    if let sub = app.paywall?.subscription {
                        LabeledRow(L10n("Current subscription"), sub.sku == "pro_quarterly" ? L10n("Pro · Quarterly") : L10n("Pro · Annual"))
                        LabeledRow(L10n("Valid until"), String(sub.period_end.prefix(10)))
                        LabeledRow(L10n("Auto-renew"), sub.auto_renew ? L10n("On") : L10n("Off"))
                    }
                    ForEach(app.paywall?.entitlements ?? []) { e in
                        LabeledRow(e.sku, e.source)
                    }
                    #if DEBUG
                    // r71 IAP：不新增购买入口；只在 DEBUG 下暴露 StoreKit 2 调试页。
                    NavigationLink {
                        IAPDebugView()
                    } label: {
                        Label(L10n("IAP (debug)"), systemImage: "creditcard")
                    }
                    #endif
                }

                // v4.5 P-03：数据与隐私入口（订阅区之后——导出/删除的家）
                Section {
                    NavigationLink { DataPrivacyView() } label: {
                        Label(L10n("Data & privacy"), systemImage: "lock.shield.fill")
                    }
                }

                // v3.11.0 PRD v1.5 FR-E：免费层说明静态卡（内容从付费墙迁移；PPD 同款卡片）——仅免费层显示
                if app.tier == "free" {
                    Section {
                        VStack(alignment: .leading, spacing: 8) {
                            Text(L10n("Free tier · Always available"))
                                .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                            // v4.2 F13.3：免费口径读服务端单源（digState 下发 free_digs_remaining /
                            // free_interviews_remaining；随包兑底 3=AppState 缺省）。
                            // 口径源：server.json deepdig.free_monthly
                            Text(L10n("{0} free roundtable reviews left this month · {1} free practice sessions today · All daily questions — enough to see whether this is worth it.", app.freeDigsRemaining, app.freeInterviewsRemaining))
                                .font(PP.font(12)).foregroundColor(PP.textMid)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .modifier(PP.cardBG())
                        .listRowInsets(EdgeInsets(top: 4, leading: 16, bottom: 4, trailing: 16))
                        .listRowBackground(Color.clear)
                    }
                }

                Section(L10n("Settings")) {
                    #if DEBUG
                    // 生产包地址只来自 Info.plist 的 PPAPIBaseURL，不暴露手动改地址入口。
                    NavigationLink { ServerSettingsSheetInner() } label: {
                        Label(L10n("Backend server"), systemImage: "server.rack")
                    }
                    #endif
                    // v4.5 P-50：音频保留开关（默认 false——转写成功后不保留音频原件）
                    Toggle(isOn: $keepAudio) {
                        Label(L10n("Keep original audio after transcription"), systemImage: "waveform.circle.fill")
                    }
                    // v4.5 P-50：每周小结推送开关（v4.5.x 生效——UI 先落位）
                    Toggle(isOn: $weeklyDigest) {
                        Label(L10n("Weekly digest"), systemImage: "bell.badge.fill")
                    }
                    Button(role: .destructive) {
                        Task { await app.signOut() }
                    } label: {
                        Label(L10n("Sign out"), systemImage: "rectangle.portrait.and.arrow.right")
                    }
                }

                // r127：推广中心——邀请码 / 社区发帖领权益（放在危险操作之前）。
                Section {
                    NavigationLink { PromoCenterView() } label: {
                        HStack(spacing: 10) {
                            Image(systemName: "gift.fill")
                                .font(.system(size: 16)).foregroundColor(PP.accentText)
                                .frame(width: 34, height: 34)
                                .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous)))
                            VStack(alignment: .leading, spacing: 2) {
                                Text(L10n("Promotion center"))
                                    .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                                Text(L10n("Invite friends · post to earn quick align / direction / coach credits"))
                                    .font(PP.font(11)).foregroundColor(PP.textLow)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            Spacer(minLength: 0)
                        }
                        .padding(.vertical, 4)
                    }
                    .accessibilityIdentifier("me.promo")
                } header: {
                    Text(L10n("Earn credits"))
                }

                // r126：账号删除——独立危险操作区，不与普通设置混排；两种模式都可见。
                Section {
                    Button(role: .destructive) {
                        deleteConfirmText = ""
                        deleteError = nil
                        showDeleteAccount = true
                    } label: {
                        Label(L10n("Delete account"), systemImage: "trash")
                            .font(PP.font(14, .semibold))
                            .foregroundColor(PP.red)
                    }
                    .accessibilityIdentifier("me.deleteAccount")
                } header: {
                    Text(L10n("Danger zone"))
                }

                Section {
                    // r29 品牌：用户可见显示名统一为 NoteToOffer
                    Text(L10n("NoteToOffer · You say it. We log it."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                    // v4.0 §6.7 双层披露之设置页完整披露（12pt textLow 逐字）
                    Text(L10n("Your review panel is AI-driven and modeled on real hiring workflows."))
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                    // v4.2 D13：投递预演披露（11pt textLow 逐字）——全 App「机器初筛」白名单两处之一
                    //（另一处为预演报告免责声明，下一波接线）
                    Text(L10n("Application screening is a simulated machine-screen comparison, not the result of any real hiring system."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                }
            }
            .scrollContentBackground(.hidden)
            .background(PP.bg)
            .navigationTitle(L10n("Me"))
                        // v5.0 P50-19 ⑦：footer 逐字件
            VStack(spacing: 4) {
                Text(L10n("NoteToOffer · You say it. We log it."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
            .frame(maxWidth: .infinity)
            .padding(.bottom, 20)
.task {
                await app.loadPaywall()
                await app.loadDigState()   // v4.2 F13.3：免费额度单源读数（digState 下发，进页刷新）
                await loadPack()
                await app.loadStudentProfile() // v6.0：学生模式区块（模式 + 只读档案）
            }
            .onAppear {
                Task { await loadPack() }
                #if DEBUG
                if ProcessInfo.processInfo.environment["PP_QA_ACCOUNT_SHEET"] == "1" {
                    accountUpgradeMode = .bind
                    showAccountUpgrade = true
                }
                #endif
            }
            .sheet(isPresented: $showAccountUpgrade) {
                AccountUpgradeSheet(mode: accountUpgradeMode,
                                    prefillEmail: app.account?.is_device == true ? "" : (app.account?.email ?? ""))
            }
            .sheet(isPresented: $showAuthSheet) { AuthView(asSheet: true) }
            // r121/126：三档模式（在校生 / 毕业 0–2 年 / 职场人士）——本地立即切换，服务端异步同步。
            .sheet(isPresented: $showModeStageSheet) {
                StudentModeStageSheet()
            }
            .sheet(isPresented: $showDeleteAccount) { deleteAccountSheet }
        }
            }

    // MARK: - r126 删除账号（危险操作）

    private var deleteAccountSheet: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 8) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 18)).foregroundColor(PP.red)
                Text(L10n("Delete account"))
                    .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
            }
            Text(L10n("This permanently deletes your account and all resumes, reviews and reports. It cannot be undone."))
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Text(L10n("Type DELETE or 删除 to confirm"))
                .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
            TextField(L10n("Type DELETE or 删除 to confirm"), text: $deleteConfirmText)
                .textInputAutocapitalization(.characters)
                .autocorrectionDisabled()
                .font(PP.font(15))
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                .accessibilityIdentifier("me.deleteAccount.input")
            if let deleteError {
                Text(deleteError)
                    .font(PP.font(12)).foregroundColor(PP.red)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button {
                Task { await performAccountDeletion() }
            } label: {
                HStack(spacing: 8) {
                    if deletingAccount { ProgressView().tint(PP.onAccent) }
                    Text(deletingAccount ? L10n("Deleting…") : L10n("Permanently delete account"))
                        .font(PP.font(15, .semibold))
                }
                .frame(maxWidth: .infinity).frame(height: 48)
                .foregroundColor(PP.onAccent)
                .background((deleteConfirmed && !deletingAccount ? PP.red : PP.red.opacity(0.35))
                    .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous)))
            }
            .buttonStyle(.plain)
            .disabled(!deleteConfirmed || deletingAccount)
            .accessibilityIdentifier("me.deleteAccount.confirm")
            Button(L10n("Cancel")) { showDeleteAccount = false }
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 40)
                .disabled(deletingAccount)
        }
        .padding(22)
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    /// 输入「删除」或 DELETE（大小写不敏感）才算确认。
    private var deleteConfirmed: Bool {
        let t = deleteConfirmText.trimmingCharacters(in: .whitespacesAndNewlines)
        return t == "删除" || t.uppercased() == "DELETE"
    }

    @MainActor
    private func performAccountDeletion() async {
        guard deleteConfirmed, !deletingAccount else { return }
        deletingAccount = true
        deleteError = nil
        defer { deletingAccount = false }
        let r = await app.deleteAccount()
        switch r {
        case .ok:
            showDeleteAccount = false
            // r126：清本地 token/作用域并回到首启/登录（forceAuth）。
            app.completeAccountDeletion()
        case .fail(let e):
            // 失败保留账号与登录态，只在 sheet 内联报错。
            deleteError = e.message.isEmpty ? L10n("Deletion not completed - try again later") : e.message
        }
    }

    // MARK: v6.0 学生模式（我的 → 学生模式区块）

    private func loadPack() async {
        struct PackBox: Codable { let left: Int? }
        let pk: APIResult<PackBox> = await app.api.request("GET", "/api/interview/pack")
        if case .ok(let p) = pk { packLeft = p.left ?? 0 }
    }

    private var tierName: String {
        switch app.paywall?.v71_tier ?? "free" {
        case "brag": return L10n("Brag Member")
        case "standard": return L10n("Standard")
        default:
            switch app.tier {
            case "pro": return L10n("Premium version PRO")
            case "basic": return L10n("Basic BASIC")
            default: return L10n("FREE TIER")
            }
        }
    }

    /// r17：邀请制灰度（服务端 feature.payments=false）。
    private var inviteMode: Bool { app.inviteStatus?.payments_enabled == false }

    /// 内测权益一句话：标准 · 剩余 N 天（到期/未开通分别给明确文案）。
    private var inviteTierText: String {
        guard let inv = app.inviteStatus?.invite else { return L10n("Loading…") }
        if inv.active == true { return L10n("Standard · {0} days left", inv.days_remaining ?? 0) }
        if inv.expired == true { return L10n("Beta ended · Apply for a new invite code") }
        return L10n("Not active · Enter an invite code to unlock free")
    }

    private var v71TierName: String {
        switch app.paywall?.v71_tier ?? "free" {
        case "brag": return "Brag"
        case "standard": return L10n("Standard")
        default: return L10n("Free")
        }
    }

    private var tierTint: Color {
        switch app.paywall?.v71_tier ?? "free" {
        case "brag": return PP.yellow
        case "standard": return PP.green
        default:
            switch app.tier {
            case "pro": return PP.green
            case "basic": return PP.yellow
            default: return PP.textMid
            }
        }
    }

    // MARK: v6.0 学生模式（我的 → 学生模式区块）

    private var studentModeName: String {
        switch app.accountMode {
        case "student": return L10n("Student")
        case "professional": return L10n("Workplace")
        default: return L10n("Not selected")
        }
    }

    // MARK: - 设置
}

struct LabeledRow: View {
    let label: String
    let value: String
    init(_ label: String, _ value: String) {
        self.label = label
        self.value = value
    }
    var body: some View {
        HStack {
            Text(label).foregroundColor(PP.textMid)
            Spacer()
            Text(value).foregroundColor(PP.textHi)
        }
        .font(PP.font(14))
    }
}

// MARK: - 绑邮箱（v3.9.6：本机账户原地升级，同 account_id 资产全保留）

struct BindEmailSheet: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var email = ""
    @State private var password = ""
    @State private var busy = false
    @State private var errMsg: String?
    @State private var done = false

    var body: some View {
        NavigationStack {
            Form {
                Section(L10n("Link email + set a password (8+ characters)")) {
                    TextField(L10n("Email"), text: $email)
                        .keyboardType(.emailAddress)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    SecureField(L10n("Password (8+ characters)"), text: $password)
                }
                Section {
                    Text(L10n("Your account stays the same after upgrading: roundtable reports, interview history and entitlements are all kept. Sign in with your email and password on a new phone to recover everything."))   // v4.2 F13.1：管线名统一圆桌语境
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                } footer: {
                    Text(L10n("Tip: already used this email for another account? Sign out, then log in with it to return to that account."))
                }
                if let errMsg {
                    Text(errMsg).font(PP.font(13)).foregroundColor(PP.red)
                }
            }
            .navigationTitle(L10n("Upgrade account"))
            .navigationBarTitleDisplayMode(.inline)
            // v3.9.16：键盘修复——点非编辑区域收起 + 键盘上沿「收起」条
            .ppDismissKeyboardOnTap()
            .ppKeyboardDismissBar()
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    if done { Label(L10n("Linked"), systemImage: "checkmark.circle.fill").foregroundColor(PP.green) }
                    else { Button(L10n("Bind")) { Task { await submit() } }.disabled(busy || email.isEmpty || password.count < 8) }
                }
            }
        }
            }

    private func submit() async {
        busy = true
        defer { busy = false }
        if let msg = await APIClient.shared.bindEmail(email: email, password: password) {
            errMsg = msg
            return
        }
        done = true
        await app.reloadAccount()
        try? await Task.sleep(nanoseconds: 600_000_000)
        dismiss()
    }
}

// Me Tab 内嵌的设置入口（复用 sheet）
struct ServerSettingsSheetInner: View {
    var body: some View {
        ServerSettingsSheet()
    }
}

// v5.0 W6-02（P50-19 ⑦/footer 逐字件）：成长档案入口 + footer
struct MeViewV5Footer: ViewModifier {
    func body(content: Content) -> some View { content }
}
