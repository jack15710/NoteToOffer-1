// PaywallView.swift — v7.1 会员/付费墙。
//
// 口径（02 §7 / 01 §9 / 10-QA-FIX §3 P1-2 + P0 回归口径）：
//   - 全部产品（订阅 / 单次包 / 邀请制）只读 `GET /api/paywall/config.v71_skus`
//     （服务端实时读 config_items catalog.skus，Admin 可增/改/复制/停用/排序）；
//   - 前端不写死 SKU 数量/价格：kind=subscription 按 tier 分组；kind=one_off 显示「单次包」；
//     kind=invite 显示「邀请制」且不售卖；payments=false 仍走邀请码兑换模式；
//   - 旧 pro 通行证 / 冲刺包 / 旧价格卡全部下线：前端不写任何价格数字；
//   - 生成/导出 402 情境只出标准订阅（Brag 不能解锁生成）；「我的 → 会员」出全部 active SKU；
//   - 购买仍走 mock 通道（StoreKit 2 接线位保留在 buy()）；恢复购买 = 权益刷新（幂等）。
import SwiftUI

struct PaywallView: View {
    /// 情境参数（决定文案与展示哪几档；价格永远来自服务端）。
    let context: PaywallContext

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) var dismiss

    @State private var pricing: PaywallConfigBox?
    @State private var busySKU: String?
    @State private var error: APIError?
    @State private var bought = false
    // r26：面试墙情境显示当前 SKU 的面试额度（完整/快面/面试包），不再写“解锁无限面试”。
    @State private var interviewQuota: IVQuotaBox?
    // r43a：已激活态下「换码续期」独立入口（输入框不在第一屏出现）。
    @State private var showRenewSheet = false

    init(context: PaywallContext = PaywallContext(reason: .generic)) {
        self.context = context
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let error { PPErrorBanner(error: error) }

                    // ① 当前 v7.1 层级（已购者 / 邀请制已激活）。r43a：inviteTierCard 之前被
                    //    `if !inviteMode` + 自身 `if inviteMode` 双重条件夹死（死代码），现在放到正确位置。
                    if !inviteMode { currentTierCard } else { inviteTierCard }

                    // ② 情境标题 + 价值清单（v7.1 产品语义）
                    v71IntroCard

                    // ②b r26：面试墙——当前 SKU 的面试额度（完整/快面/面试包）
                    if context.reason == .interviewMonthlyCap || context.reason == .interviewQuota {
                        interviewQuotaCard
                    }

                    if inviteMode {
                        // ③ r17：邀请制灰度（feature.payments=false）——不出购买按钮/价格。
                        //    r43a（P0）：已激活 → 只显示激活态摘要，不再显示兑换输入；
                        //    未激活（free / 已过期）才出兑换卡。兑换成功后 app.inviteStatus 刷新，
                        //    由 @Published 驱动本视图立即切到激活态（返回首页/简历页也已是解锁态）。
                        if !inviteActive {
                            InviteRedeemCard(compact: true)
                        }
                    } else if pricing != nil {
                        // ③ v7.1 两档 SKU（价格/文案全部服务端下发：config_items pricing.*）
                        v71Section
                    } else {
                        ProgressView().tint(PP.accentText).padding(.top, 40)
                    }

                    // ④ 信任行（付费模式：恢复购买；邀请制：不收费说明）
                    if inviteMode {
                        inviteModeFooter
                    } else {
                        trustRow
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Membership"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } } }
        }
                .task {
            app.track("paywall_viewed", ["feature": "paywall", "reason": context.reason.rawValue])
            await load()
            await trackPaywallShow()
            if context.reason == .interviewMonthlyCap || context.reason == .interviewQuota {
                await loadInterviewQuota()
            }
        }
        .onReceive(app.$tier) { _ in
            Task { await app.loadPaywall() }
        }
        // r43a：邀请权益变化（含兑换成功）由 @Published app.inviteStatus 驱动本页立即重绘（无需重进）。
        .sheet(isPresented: $showRenewSheet) {
            NavigationStack {
                InviteV71View()
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button(L10n("Close")) { showRenewSheet = false }
                        }
                    }
            }
        }
        .alert(L10n("Activated"), isPresented: $bought) {
            Button(L10n("OK")) { dismiss() }
        } message: {
            Text(L10n("Access is applied instantly (mock channel)"))
        }
        .alert(L10n("No purchases to restore"), isPresented: $restoreNone) {
            Button(L10n("Got it")) { }
        } message: {
            Text(L10n("This account has no purchased access. If you just paid on another device, make sure you're signed in with the same email. Contact support if the issue persists."))
        }
    }

    // MARK: ① 当前层级（只用 v71_tier；旧 pro 订阅价不再展示）

    /// r17：邀请制灰度（服务端 /api/paywall/config.payments_enabled=false）。
    /// 未取到配置时保持付费墙原样（不误伤已开付费的环境）。
    private var inviteMode: Bool {
        if let p = pricing?.payments_enabled { return p == false }
        if let p = app.inviteStatus?.payments_enabled { return p == false }
        return false
    }

    /// r43a：邀请权益是否已激活（决定「已激活摘要」vs「兑换输入」）。
    private var inviteActive: Bool { app.inviteStatus?.invite?.active == true }

    @ViewBuilder private var currentTierCard: some View {
        if let label = v71TierLabel {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: "checkmark.seal.fill")
                    .font(.system(size: 22)).foregroundColor(PP.green)
                VStack(alignment: .leading, spacing: 4) {
                    Text(label).font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                    Text(L10n("Prices and entitlements come live from the admin catalog and apply immediately after renewal or upgrade."))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.green.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 16)))
        }
    }

    /// 邀请制：当前内测权益（层级/剩余天数/本月剩余次数），不展示价格与购买。
    /// r43a（P0）：active 态改为「Standard 已激活 · 剩 N 天 · 本月剩余 X 次」；兑换输入由 body 侧
    /// `!inviteActive` 控制（已激活不再显示输入框）。
    @ViewBuilder private var inviteTierCard: some View {
        let inv = app.inviteStatus?.invite
        if inv?.active == true {
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "checkmark.seal.fill")
                        .font(.system(size: 22)).foregroundColor(PP.green)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(L10n("Standard is active"))
                            .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                            .accessibilityIdentifier("paywall.invite.active")
                        Text(inviteActiveDetail(inv))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        Text(L10n("Returns to Free automatically at expiry. No auto-renewal."))
                            .font(PP.font(13)).foregroundColor(PP.textLow)
                    }
                    Spacer(minLength: 0)
                }
                // 已激活后仍允许换码续期（入口收在次按钮里，不再占用主视线）。
                Button {
                    showRenewSheet = true
                } label: {
                    Text(L10n("Got a new invite code? Renew"))
                        .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.green.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 16)))
        } else if inv?.expired == true {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: "hourglass.bottomhalf.filled")
                    .font(.system(size: 22)).foregroundColor(PP.yellow)
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("Beta ended. Apply for a new invite code."))
                        .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                    Text(L10n("Previous access doesn't auto-renew. Enter a new invite code to continue."))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                }
                Spacer(minLength: 0)
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 16)))
        }
    }

    /// 「剩 N 天 · 本月剩余 X 次」——次数取服务端 quotas（review 优先，缺失时退回 generate），
    /// 全部服务端下发，客户端不臆造。
    private func inviteActiveDetail(_ inv: V71InviteState?) -> String {
        let days = inv?.days_remaining ?? 0
        let quotas = app.inviteStatus?.quotas
        if let review = quotas?["review"]?.remaining {
            return L10n("Standard is active · {0} days left · {1} reviews left this month", days, review)
        }
        if let gen = quotas?["generate"]?.remaining {
            return L10n("Standard is active · {0} days left · {1} generations left this month", days, gen)
        }
        return L10n("Standard is active · {0} days left", days)
    }

    private var inviteModeFooter: some View {
        VStack(spacing: 6) {
            Text(L10n("Free during the invite-only beta · No purchase needed"))
                .font(PP.font(13, .semibold)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
            Text(L10n("Access returns to Free at expiry. New invite codes come from the team and are never sold in the app."))
                .font(PP.font(13)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
    }

    // MARK: ② 情境标题 + v7.1 价值清单（不写价格/不写旧 pro 权益）

    private var v71IntroCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Image(systemName: showsBrag ? "person.2.badge.gearshape" : "doc.badge.ellipsis")
                .font(.system(size: 24)).foregroundColor(PP.accentText)
            Text(introTitle)
                .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            Text(introSubtitle)
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(introBullets, id: \.self) { item in
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "checkmark")
                        .font(.system(size: 12, weight: .bold)).foregroundColor(PP.green)
                        .padding(.top, 1)
                    Text(item).font(PP.font(13)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 16)))
    }

    private var showsBrag: Bool {
        // 生成/导出墙只出标准三档：Brag 不含完整评审/生成/导出。
        switch context.reason {
        case .resumeGenerate, .resumeExport: return false
        default: return true
        }
    }

    private var introTitle: String {
        if inviteMode { return L10n("Invite-only beta · Standard free with an invite code") }
        switch context.reason {
        case .resumeGenerate: return L10n("Generate your full master resume")
        case .resumeExport: return L10n("Export to PDF / DOCX")
        case .interviewMonthlyCap, .interviewQuota: return L10n("Interview credits · Counted by SKU")
        default: return showsBrag ? L10n("Record, align, and finalize, layer by layer") : L10n("Upgrade to Standard to finish your master resume")
        }
    }

    private var introSubtitle: String {
        if inviteMode { return L10n("Free during the beta. Enter an invite code to activate; access returns to Free at expiry and doesn't auto-renew.") }
        switch context.reason {
        case .resumeGenerate: return L10n("Your report, edits and template are saved. After upgrading, return to the template page and tap “Confirm & generate”.")
        case .resumeExport: return L10n("Generated versions are yours. Export is part of Standard, and switching templates re-renders without re-running the model.")
        case .interviewMonthlyCap, .interviewQuota:
            return L10n("Full and quick interviews are counted separately by the current SKU's grants. Interview packs only cover full interviews. Starting uses 1 credit; leaving early doesn't refund it.")
        default: return L10n("Brag covers journaling and alignment; Standard covers full reviews and final resumes. Prices come from the admin catalog.")
        }
    }

    private var introBullets: [String] {
        if inviteMode {
            return [
                L10n("Standard: Five-seat review + full resume rewrite + templates / PDF / DOCX"),
                L10n("Invite codes are issued by the team. They aren't sold in the app and have no price."),
                L10n("Remaining credits and expiry date are shown live, with a reminder 3 days before expiry."),
            ]
        }
        if context.reason == .interviewMonthlyCap || context.reason == .interviewQuota {
            return [
                L10n("Full and quick interviews are counted separately (interview_full / interview_quick)"),
                L10n("Interview packs only cover full interviews, not quick ones. You can buy more when they run out."),
                L10n("No credits? Use an invite code. Prices and counts all come from the admin SKU catalog."),
            ]
        }
        if showsBrag {
            return [
                L10n("Standard: Five-seat review + full resume rewrite + templates / PDF / DOCX"),
                L10n("Brag: evidence and wins, role alignment, resume checks"),
                L10n("All prices, quotas and entitlements come from config_items — none are hard-coded in the app."),
            ]
        }
        return [
            L10n("Five-seat review included"),
            L10n("Full resume rewrite"),
            L10n("Templates, PDF & DOCX export"),
            L10n("Switching templates re-renders only — no model re-run"),
        ]
    }

    // MARK: ③ 统一 SKU（订阅/单次包/邀请制；价格来自 /api/paywall/config.v71_skus）

    private var v71Tier: String { app.paywall?.v71_tier ?? "free" }

    private var v71TierLabel: String? {
        switch v71Tier {
        case "brag": return L10n("Current: Brag Member")
        case "standard": return L10n("Current: Standard Member")
        default: return nil
        }
    }

    @ViewBuilder private var v71Section: some View {
        let all = pricing?.v71_skus ?? []
        if !all.isEmpty {
            let subscriptions = all.filter { ($0.kind ?? "subscription") == "subscription" }
            let oneOffs = all.filter { $0.kind == "one_off" }
            let invites = all.filter { $0.kind == "invite" }
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .firstTextBaseline) {
                    Text(showsBrag ? L10n("Select product") : L10n("Standard"))
                        .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Text(L10n("SKU, price and entitlements are delivered live from the admin catalog"))
                        .font(PP.font(13)).foregroundColor(PP.textLow)
                }
                if let label = v71TierLabel {
                    Text(label)
                        .font(PP.font(13, .semibold)).foregroundColor(PP.green)
                }
                if showsBrag, !subscriptions.filter({ $0.tier == "brag" }).isEmpty {
                    v71SkuGroup(L10n("Brag · Journal / alignment / checks"), list: subscriptions.filter { $0.tier == "brag" }, sellable: true)
                    Divider().overlay(PP.textLow.opacity(0.3))
                }
                let standard = subscriptions.filter { $0.tier == "standard" }
                if !standard.isEmpty {
                    v71SkuGroup(L10n("Standard · Full review / final resume"), list: standard, sellable: true)
                }
                if !oneOffs.isEmpty {
                    if !standard.isEmpty { Divider().overlay(PP.textLow.opacity(0.3)) }
                    v71SkuGroup(L10n("One-off pack · Pay as you go"), list: oneOffs, sellable: true)
                }
                if !invites.isEmpty {
                    Divider().overlay(PP.textLow.opacity(0.3))
                    v71SkuGroup(L10n("Invite-only · Not for sale"), list: invites, sellable: false)
                }
            }
            .modifier(PP.cardBG())
        }
    }

    /// 一个分组：订阅/单次包可购买；邀请制只展示不发购买按钮（kind=invite 不售卖）。
    @ViewBuilder private func v71SkuGroup(_ title: String, list: [PaywallV71SKU], sellable: Bool) -> some View {
        if !list.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text(title)
                    .font(PP.font(12, .bold)).foregroundColor(PP.accentText)
                ForEach(list) { sku in
                    HStack(alignment: .center, spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 6) {
                                Text(sku.name)
                                    .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                                if let badge = sku.badge, !badge.isEmpty {
                                    Text(badge)
                                        .font(PP.font(9, .semibold)).foregroundColor(PP.accentText)
                                        .padding(.horizontal, 5).padding(.vertical, 1)
                                        .background(PP.accentSoft.clipShape(Capsule()))
                                }
                            }
                            if let desc = sku.description, !desc.isEmpty {
                                Text(desc)
                                    .font(PP.font(13)).foregroundColor(PP.textLow)
                                    .lineLimit(2)
                            }
                            if let inc = sku.includes, !inc.isEmpty {
                                Text(inc)
                                    .font(PP.font(13)).foregroundColor(PP.textLow)
                                    .lineLimit(2)
                            }
                        }
                        Spacer(minLength: 4)
                        if sellable {
                            Text(sku.price)
                                .font(PP.font(14, .bold)).foregroundColor(PP.accentText)
                            Button {
                                Task { await buy(sku: sku.id) }
                            } label: {
                                Text(busySKU == sku.id ? L10n("Buying…") : (sku.kind == "one_off" ? L10n("Buy single package") : L10n("Continue")))
                                    .font(PP.font(13, .semibold))
                                    .foregroundColor(channelOff ? PP.textLow : PP.onAccent)
                                    .padding(.horizontal, 12).padding(.vertical, 7)
                                    .background((channelOff ? PP.bgCard : PP.accent).clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous)))
                            }
                            .buttonStyle(.plain)
                            .disabled(busySKU != nil || channelOff)
                        } else {
                            Text(L10n("Invite-only"))
                                .font(PP.font(13, .semibold)).foregroundColor(PP.textLow)
                        }
                    }
                }
            }
        }
    }

    /// r26：面试额度卡（完整/快面/面试包；数字全部来自服务端，不写死）。
    @ViewBuilder
    private var interviewQuotaCard: some View {
        if let q = interviewQuota, let e = q.ent {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text(L10n("Current interview credits")).font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Text(e.sourceLabel).font(PP.font(13)).foregroundColor(PP.textLow)
                }
                HStack(spacing: 14) {
                    quotaPill(L10n("Full interview"), remaining: e.fullRemaining, limit: e.fullLimit)
                    quotaPill(L10n("Quick interview"), remaining: e.quickRemaining, limit: e.quickLimit)
                    quotaPill(L10n("Interview pack"), remaining: e.packLeft, limit: e.packLeft)
                }
                Text(L10n("Interview packs only cover full interviews; quick interviews never use pack credits."))
                    .font(PP.font(13)).foregroundColor(PP.textLow)
                if inviteMode {
                    Text(L10n("Not for sale during the invite-only beta — use an invite code to redeem interview credits."))
                        .font(PP.font(13, .semibold)).foregroundColor(PP.yellow)
                } else {
                    Text(L10n("Choose an interview pack or a subscription. SKU grant changes apply to your next interview."))
                        .font(PP.font(13)).foregroundColor(PP.textLow)
                }
                if let sku = e.sku, !sku.isEmpty {
                    Text(L10n("Active SKU: {0}", sku)).font(PP.font(13)).foregroundColor(PP.textLow)
                }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 14)))
            .accessibilityIdentifier("paywall.interviewQuota")
        }
    }

    private func quotaPill(_ label: String, remaining: Int, limit: Int) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label).font(PP.font(13)).foregroundColor(PP.textLow)
            Text(limit == 0 ? L10n("Does not contain") : "×\(remaining)/\(limit)")
                .font(PP.font(15, .bold)).foregroundColor(remaining > 0 ? PP.accentText : PP.red)
        }
    }

    private func loadInterviewQuota() async {
        let r: APIResult<IVQuotaBox> = await app.api.request("GET", "/api/interview/quota")
        if case .ok(let q) = r { interviewQuota = q }
    }

    // MARK: ④ 信任行（恢复购买 / 渠道说明）

    private var trustRow: some View {
        VStack(spacing: 6) {
            Text(L10n("Cancel anytime · Cancelling doesn't affect paid time"))
                .font(PP.font(13)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
            Button(L10n("Restore purchases")) {
                Task { await restore() }
            }
            .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
            Text(L10n("Mock channel = entitlement refresh (server idempotent). Once StoreKit 2 is live, this button restores from the App Store sandbox."))
                .font(PP.font(13)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
    }

    /// v3.13.0 FR-D：支付通道关闭（payment_channel == "off"；旧服务端缺省=nil → 视为 mock 一切照旧）
    private var channelOff: Bool {
        pricing?.payment_channel == "off"
    }

    // MARK: 动作（数据拉取/购买/恢复——原动线保留；购买函数与旧价格卡同源）

    /// v4.2 F3：rt_paywall_show 的 entry 枚举映射（§5.10：payload.entry 显式携带 > reason 缺省映射；
    /// 非圆桌触发点不在 rt_* 漏斗枚举内——返回空串不埋）
    private func rtEntry(for reason: PaywallReason) -> String {
        if let e = context.payload?.entry { return e }
        switch reason {
        case .roundtableRole: return "seat_lock"
        case .roundtablePolish: return "polish_btn"
        case .directionRereview: return "direction_btn"
        case .roundtableNewDig, .digQuota: return "new_dig"
        case .screeningFull: return "screening_full" // v4.2 D13 预埋（下一波接线）
        default: return ""
        }
    }

    /// v4.2 F3：付费墙呈现埋点 + 撞额度埋点（new_dig 来源 → rt_quota_hit {month_count}）
    private func trackPaywallShow() async {
        let entry = rtEntry(for: context.reason)
        guard !entry.isEmpty else { return } // 非圆桌触发点（1+1/面试/成长等）不在 rt_* 漏斗内
        var payload: [String: Any] = ["reason": context.reason.rawValue, "entry": entry]
        if let role = context.payload?.role { payload["role"] = role }
        app.analyticsTrack("rt_paywall_show", role: context.payload?.role, payload: payload)
        if context.reason == .roundtableNewDig || context.reason == .digQuota {
            // 撞额度：当月免费圆桌已用尽 → 先刷 digState 拿 free_digs_remaining 单源读数再算已用月数
            await app.loadDigState()
            let monthCount = max(0, 3 - app.freeDigsRemaining)
            app.analyticsTrack("rt_quota_hit", payload: ["month_count": monthCount])
        }
    }

    private func load() async {
        let r: APIResult<PaywallConfigBox> = await app.api.request("GET", "/api/paywall/config", auth: false)
        if case .ok(let v) = r { pricing = v }
        // 邀请制：同时刷新邀请权益状态（到期/剩余天数/次数）。
        if inviteMode { await app.loadInviteStatus() }
    }

    private func buy(sku: String) async {
        busySKU = sku
        defer { busySKU = nil }
        // StoreKit 2 接线位（上架前启用）：
        //   let products = try await Product.products(for: [sku])
        //   let result = try await products[0].purchase()
        //   case .success(let v): 服务端 /api/purchase/verify 校验 v.transaction.jwsRepresentation
        // v3.13.0 FR-D：错误透传——真实原因直出（PAYMENT_DISABLED/SKU_UNKNOWN/网络错各自展示服务端文案）
        if let e = await app.purchaseMock(sku: sku) {
            error = e
        } else {
            // v4.2 F2：购买成功 → rt_paywall_purchase + rereview job 已由服务端自动起跑
            // （无需客户端再 POST）——立即开 2s 轮询（90s 兜底）；纪要页横幅/常驻入口/失败卡
            // 由 app.rereviewPhase 驱动；角色解锁来源（PaywallReason.roundtableRole）→ 完成后
            // 自动重拉 minutes 并滚到第二回合分区，其它来源完成后给纪要页常驻入口。
            app.analyticsTrack("rt_paywall_purchase", payload: ["reason": context.reason.rawValue])
            app.startRereviewPolling(fromRoleUnlock: context.reason == .roundtableRole)
            bought = true
        }
    }

    @State private var restoreNone = false // v3.14.1 FR-B4：无可恢复购买分叉弹窗

    private func restore() async {
        // v3.14.1 FR-B4：恢复购买真实分叉——刷新权益后按真实 tier 判定，不再无脑「已到账」假成功：
        //   有权益（pro/basic，mock 渠道 = 服务端即 source of truth，幂等）→ 已到账弹窗（与购买成功同 dismiss 动线）；
        //   无权益（free）→ 明确告知没有可恢复的购买（旧版无脑成功弹窗是资金语义假象）。
        await app.loadPaywall()
        // v7.1：旧 isPaid 只看 pro/basic；brag_/std_ 走 v71_tier
        let hasV71 = (app.paywall?.v71_tier ?? "free") != "free"
        if app.isPaid || hasV71 {
            bought = true
        } else {
            restoreNone = true
        }
    }
}

// MARK: - /api/paywall/config 本地解码（v7.1：只读 v71_skus + 支付通道）
private struct PaywallConfigBox: Codable {
    /// v7.1 两档 SKU（服务端读 config_items pricing.*；旧服务端缺省=nil → 不显示该区）
    let v71_skus: [PaywallV71SKU]?
    // v3.13.0 FR-D：支付通道状态（mock|off；旧服务端缺省=nil → 视为 mock 一切照旧）
    let payment_channel: String?
    // r17：付费模式开关（false=邀请制灰度；旧服务端缺省=nil → 保持原付费墙）
    let payments_enabled: Bool?
}

/// v7.1 SKU（/api/paywall/config → v71_skus）
struct PaywallV71SKU: Codable, Identifiable {
    let id: String
    let name: String
    let price: String
    let price_num: Double?
    let kind: String?
    let period: String?
    let period_days: Int?
    let tier: String?
    let includes: String?
    let description: String?
    let badge: String?
    let grants: [String: Int]?
    let active: Bool?
    let sort: Int?
    let config_key: String?
}


// MARK: - v4.0 空椅子插图（§6.6-2：三把带锁空椅 + 你的亮席——空椅子即欲望）

struct EmptyChairsIllustration: View {
    var body: some View {
        HStack(spacing: 18) {
            // 三把带锁空椅（面试官/经理/高层——色环同源）
            ForEach(["junior_interviewer", "hiring_manager", "executive"], id: \.self) { role in
                VStack(spacing: 3) {
                    ZStack {
                        RoundedRectangle(cornerRadius: 8)
                            .stroke(PP.rtRoleColor(role).opacity(0.75), lineWidth: 1.5)
                            .frame(width: 36, height: 40)
                            .background(RoundedRectangle(cornerRadius: 8).fill(PP.bgCard))
                        Image(systemName: "lock.fill")
                            .font(.system(size: 12))
                            .foregroundColor(PP.rtRoleColor(role).opacity(0.8))
                    }
                    Text(RTRole.shorts[role] ?? "")
                        .font(PP.font(8)).foregroundColor(PP.textLow)
                }
            }
            // 你的亮席
            VStack(spacing: 3) {
                ZStack {
                    RoundedRectangle(cornerRadius: 8)
                        .stroke(PP.textLow.opacity(0.9), lineWidth: 1.5)
                        .frame(width: 36, height: 40)
                        .background(RoundedRectangle(cornerRadius: 8).fill(PP.bgCard))
                    Text(L10n("You"))
                        .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                }
                Text(L10n("Always on"))
                    .font(PP.font(8)).foregroundColor(PP.textLow)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 10)
    }
}
