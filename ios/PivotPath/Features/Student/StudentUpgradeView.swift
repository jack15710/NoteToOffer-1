// StudentUpgradeView.swift — 学生订阅（投递季/年卡/面试包）：报价 → 优惠券 → 下单。
//
// 纪律：
//   - 价格来自服务端报价（配置中心下发），客户端不写死价格；
//   - 下单必须带幂等键（UUID），重复点击不会重复扣费；
//   - 当前环境是开发支付通道（mock）：真实 Stripe / Apple IAP 需服务端配置密钥，
//     未配置时服务端返回 provider_error，不会假装成功。
import SwiftUI

struct StudentUpgradeView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var student = StudentAPI.shared
    @StateObject private var store = StoreKitManager.shared
    @Environment(\.dismiss) private var dismiss

    @State private var entitlements: StudentEntitlementsBox?
    @State private var coupon = ""
    @State private var orgCode = ""
    @State private var redeemingCode = false
    @State private var quotes: [String: StudentQuote] = [:]
    @State private var selectedPlan = "student_season"
    @State private var quoting = false
    @State private var buying = false
    @State private var message: String?
    @State private var errorText: String?
    @State private var lastOrder: StudentPaymentOrder?

    /// r48a：SKU 全部来自服务端 entitlements.plans；缺失时只保留「季/年」两项占位（不再写死 60/6）。
    private struct PlanVM {
        let id: String
        let title: String
        let subtitle: String
        let badge: String
        let priceText: String
    }

    private var plans: [PlanVM] {
        if let list = entitlements?.plans, !list.isEmpty {
            return list.map { p in
                PlanVM(id: p.id,
                       title: p.displayName,
                       subtitle: planSubtitle(p),
                       badge: p.id.contains("annual") ? L10n("Best value") : L10n("Recommended"),
                       priceText: p.priceUSD.map { usd($0) } ?? "")
            }
        }
        // 兜底：仅两项学生 SKU（无 grants 时只显示天数与价格，不编造权益数字）
        return [
            PlanVM(id: "student_season", title: L10n("Student season pass"),
                   subtitle: L10n("90 days"), badge: L10n("Recommended"),
                   priceText: priceFallback("student_season")),
            PlanVM(id: "student_annual", title: L10n("Student annual pass"),
                   subtitle: L10n("12 months"), badge: L10n("Best value"),
                   priceText: priceFallback("student_annual")),
        ]
    }

    private func priceFallback(_ id: String) -> String {
        if let p = entitlements?.prices[id] { return usd(p) }
        return ""
    }

    /// r48a：14.99 不能显示成 $15——整数才省略小数。
    private func usd(_ v: Double) -> String {
        v.rounded() == v ? String(format: "$%.0f", v) : String(format: "$%.2f", v)
    }

    private func planSubtitle(_ p: StudentPlan) -> String {
        var parts: [String] = []
        if let d = p.days, d > 0 { parts.append(L10n("{0} days", d)) }
        let g = grantsSummary(p.grants)
        if !g.isEmpty { parts.append(g) }
        return parts.joined(separator: " · ")
    }

    /// 权益摘要：按 plan.grants 实际值拼（键缺失不显示），不写死数字。
    private func grantsSummary(_ grants: [String: Int]) -> String {
        let order: [(String, String)] = [
            ("review", L10n("Review")), ("generate", L10n("Generate")),
            ("roundtable", L10n("Roundtable")), ("align", L10n("Align")),
            ("coach", L10n("Coach")), ("tailor", L10n("Delivery version")),
            ("direction", L10n("Directions")),
        ]
        var seen = Set<String>()
        return order.compactMap { key, label in
            // 学生 SKU 同时有 review=3 与 student_review=3 → 只显示一组，不重复。
            let value = grants[key] ?? grants["student_" + key]
            guard let n = value, n > 0, !seen.contains(label) else { return nil }
            seen.insert(label)
            return "\(label) \(n)"
        }.joined(separator: " · ")
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    currentPlanCard
                    ForEach(plans, id: \.id) { p in
                        planCard(p)
                    }
                    // 面试包单独加购（不混进学生 SKU）
                    interviewPackCard
                    couponCard
                    if let errorText { StudentInlineError(text: errorText) }
                    if let message {
                        StudentInlineNote(text: message, icon: "checkmark.seal")
                    }
                    if store.available {
                        StudentInlineNote(text: L10n("Purchases are handled by the App Store; access is granted after server verification."), icon: "apple.logo")
                        Button {
                            Task { await store.restore() }
                        } label: {
                            StudentSecondaryButton(title: L10n("Restore purchases"), icon: "arrow.clockwise", tint: PP.textMid)
                        }
                        .buttonStyle(.plain)
                    } else {
                        StudentInlineNote(text: L10n("No App Store products loaded (create them in App Store Connect or a StoreKit configuration). The developer channel below is for demos only and never charges."))
                    }
                    if let e = store.lastError {
                        StudentInlineNote(text: e, icon: "exclamationmark.circle")
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("Upgrade"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
            }
            .task {
                await store.load()
                await load()
                // v9.15.3 §10.3：学生升级页就是付费墙（季卡/年卡/面试包），进入即记 paywall_viewed。
                app.track("paywall_viewed", ["feature": "student_upgrade"])
            }
            .studentToast($message)
        }
            }

    // MARK: - 当前套餐

    private var currentPlanCard: some View {
        StudentCard(title: L10n("Current plan"), kicker: "PLAN") {
            VStack(alignment: .leading, spacing: 6) {
                Text(planLabel(entitlements?.plan ?? "free"))
                    .font(PP.font(18, .bold)).foregroundColor(PP.accentText)
                ForEach(entitlements?.quotas ?? [], id: \.feature) { q in
                    HStack {
                        Text(featureLabel(q.feature)).font(PP.font(11.5)).foregroundColor(PP.textMid)
                        Spacer()
                        Text(q.limit < 0 ? L10n("Unlimited") : "\(q.remaining)/\(q.limit)")
                            .font(PP.font(11.5, .semibold)).foregroundColor(PP.textHi)
                    }
                }
            }
        }
    }

    /// r48a：面试包独立加购卡（student_interview_pack，不混进学生 SKU 列表）。
    private var interviewPackCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Interview pack · 5 sessions"))
                    .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                Text(L10n("Add-on"))
                    .font(PP.font(9.5, .bold)).foregroundColor(PP.textMid)
                    .padding(.horizontal, 7).padding(.vertical, 2)
                    .background(PP.bgCardHi.clipShape(Capsule()))
                Spacer()
                Text(priceFallback("student_interview_pack").isEmpty ? defaultPrice("student_interview_pack") : priceFallback("student_interview_pack"))
                    .font(PP.font(16, .bold)).foregroundColor(PP.accentText)
            }
            Text(L10n("Interview practice only · 5 sessions · separate from the student pass"))
                .font(PP.font(11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                selectedPlan = "student_interview_pack"
                Task { await quote("student_interview_pack") }
            } label: {
                Text(L10n("Select"))
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    .padding(.horizontal, 12).frame(minHeight: 40)
                    .background(PP.accent.opacity(0.12).clipShape(Capsule()))
            }
            .buttonStyle(.plain)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14)))
    }

    // MARK: - 套餐卡

    private func planCard(_ p: PlanVM) -> some View {
        let q = quotes[p.id]
        let selected = selectedPlan == p.id
        return VStack(alignment: .leading, spacing: 8) {
            Button {
                selectedPlan = p.id
                Task { await quote(p.id) }
            } label: {
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text(p.title).font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                        Text(p.badge).font(PP.font(9.5, .bold)).foregroundColor(PP.accentText)
                            .padding(.horizontal, 7).padding(.vertical, 2)
                            .background(PP.accent.opacity(0.14).clipShape(Capsule()))
                        Spacer()
                        Text(q?.priceText ?? (p.priceText.isEmpty ? defaultPrice(p.id) : p.priceText))
                            .font(PP.font(16, .bold)).foregroundColor(PP.accentText)
                    }
                    Text(p.subtitle).font(PP.font(11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                    if let q, q.discountCents > 0 {
                        Text("原价 \(q.listText) · 优惠 \(q.couponNote)")
                            .font(PP.font(10)).foregroundColor(PP.green)
                    }
                    if q?.grandfathered == true {
                        Text(L10n("Price locked for existing users — increases won't affect you")).font(PP.font(10)).foregroundColor(PP.yellow)
                    }
                }
            }
            .buttonStyle(.plain)

            if selected {
                if let applePrice = store.displayPrice(sku: p.id) {
                    // 真内购：StoreKit 2 → 服务端验签 → 发权益
                    Button {
                        Task { await appleBuy(p.id) }
                    } label: {
                        HStack(spacing: 6) {
                            Spacer()
                            Image(systemName: "apple.logo").font(.system(size: 13))
                            Text(buying ? L10n("Purchasing…") : "Activate via the App Store \(applePrice)")
                                .font(PP.font(13, .semibold)).foregroundColor(PP.onColor)
                            Spacer()
                        }
                        .padding(.vertical, 10)
                        .background((buying ? PP.accent.opacity(0.6) : PP.accent).clipShape(Capsule()))
                    }
                    .buttonStyle(.plain)
                    .disabled(buying)
                } else {
                    // 开发通道（mock）：没有 StoreKit 商品时用于演示，界面明确标注
                    Button {
                        Task { await buy(p.id) }
                    } label: {
                        HStack {
                            Spacer()
                            Text(buying ? L10n("Activating…") : L10n("Activate via developer channel {0}", q?.priceText ?? defaultPrice(p.id)))
                                .font(PP.font(13, .semibold)).foregroundColor(PP.onColor)
                                .padding(.horizontal, 22).padding(.vertical, 9)
                                .background((buying ? PP.accent.opacity(0.6) : PP.accent).clipShape(Capsule()))
                            Spacer()
                        }
                    }
                    .buttonStyle(.plain)
                    .disabled(buying)
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background((selected ? PP.bgCardHi : PP.bgCard).clipShape(PP.cardShape))
        .overlay(
            RoundedRectangle(cornerRadius: 18, style: .continuous)
                .stroke(selected ? PP.accent.opacity(0.5) : Color.clear, lineWidth: 1)
        )
    }

    // MARK: - 优惠券

    private var couponCard: some View {
        StudentCard(title: L10n("Coupon"), kicker: "COUPON") {
            HStack(spacing: 8) {
                TextField(L10n("Club / campus code (e.g. DATACLUB30)"), text: $orgCode)
                    .font(PP.font(13))
                    .textInputAutocapitalization(.characters)
                    .padding(9)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                Button {
                    Task { await redeemOrgCode() }
                } label: {
                    StudentSecondaryButton(title: redeemingCode ? L10n("Redeeming…") : L10n("Redeem"), icon: "ticket")
                }
                .disabled(redeemingCode || orgCode.trimmingCharacters(in: .whitespaces).isEmpty)
            }
            HStack(spacing: 8) {
                TextField(L10n("Enter coupon code (optional)"), text: $coupon)
                    .font(PP.font(13))
                    .textInputAutocapitalization(.characters)
                    .padding(9)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                Button {
                    Task { await quote(selectedPlan) }
                } label: {
                    StudentSecondaryButton(title: quoting ? L10n("Calculating…") : L10n("Calculate"), icon: "tag")
                }
                .disabled(quoting)
            }
        }
    }

    // MARK: - 数据

    private func load() async {
        switch await student.entitlements() {
        case .ok(let box): entitlements = box
        case .fail(let e): errorText = e.message
        }
        await quote(selectedPlan)
    }

    private func quote(_ sku: String) async {
        quoting = true
        defer { quoting = false }
        switch await student.paymentQuote(sku: sku, coupon: coupon.trimmingCharacters(in: .whitespaces)) {
        case .ok(let box):
            if let q = box.quote { quotes[sku] = q }
        case .fail(let e):
            errorText = e.message
            quotes[sku] = nil
        }
    }

    private func buy(_ sku: String) async {
        buying = true
        errorText = nil
        defer { buying = false }
        let key = UUID().uuidString.lowercased()
        switch await student.createPaymentOrder(sku: sku, coupon: coupon.trimmingCharacters(in: .whitespaces),
                                                idempotencyKey: key) {
        case .ok(let box):
            if let o = box.order {
                lastOrder = o
                if o.paid {
                    message = "Activated (\(o.amountCents) cents)"
                    if let e = try? await refreshEntitlements() { entitlements = e }
                    if let e = entitlements, e.plan != "free" {
                        app.accountMode = app.accountMode ?? "student"
                    }
                } else if !box.providerError.isEmpty {
                    errorText = box.providerError
                } else {
                    message = "Order created: \(o.status)"
                }
            } else if !box.providerError.isEmpty {
                errorText = box.providerError
            }
        case .fail(let e):
            errorText = e.message
        }
    }

    /// 社团/校园 code：直达学生模式 + 发放 Pro 天数（不产生扣款）。
    private func redeemOrgCode() async {
        redeemingCode = true
        errorText = nil
        defer { redeemingCode = false }
        let code = orgCode.trimmingCharacters(in: .whitespaces)
        switch await student.redeemOrgCode(code) {
        case .ok(let box):
            message = "Redeemed: \(box.kind == "campus_crew" ? L10n("Campus squad") : L10n("Club")) \(box.proDays) 天 Pro（至 \(String(box.expiresAt.prefix(10)))）"
            orgCode = ""
            if let e = try? await refreshEntitlements() { entitlements = e }
        case .fail(let e):
            errorText = e.message
        }
    }

    /// Apple 内购：StoreKit 2 完成支付 → 服务端验签发权益。
    private func appleBuy(_ sku: String) async {
        buying = true
        errorText = nil
        defer { buying = false }
        let ok = await store.purchase(sku: sku)
        if ok {
            if let e = try? await refreshEntitlements() { entitlements = e }
            message = "Activated via the App Store"
        } else if let err = store.lastError {
            errorText = err
        }
    }

    private func refreshEntitlements() async throws -> StudentEntitlementsBox? {
        let ent = await student.entitlements()
        if case .ok(let box) = ent { return box }
        return nil
    }

    // MARK: - 文案

    private func planLabel(_ p: String) -> String {
        switch p {
        case "season": return L10n("Student season pass")
        case "annual": return L10n("Student annual pass")
        default: return "Free"
        }
    }

    private func featureLabel(_ f: String) -> String {
        switch f {
        case "ai_actions": return L10n("AI coach")
        case "direction_match": return L10n("Direction re-match")
        case "resume_export": return L10n("Resume export")
        case "interview": return L10n("Mock interview")
        default: return f
        }
    }

    private func defaultPrice(_ sku: String) -> String {
        switch sku {
        case "student_season": return "$14.99"
        case "student_annual": return "$29.99"
        case "student_interview_pack": return "$9.99"
        default: return "—"
        }
    }
}
