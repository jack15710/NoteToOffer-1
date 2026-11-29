// InviteV71View.swift — r17 邀请制灰度：邀请码兑换 + 权益到期/剩余展示。
//
// 口径（用户 2026-11-16 拍板）：
//   - 灰度不收费：付费墙/我的 → 输入邀请码 → 兑换标准权益（天数/次数来自服务端
//     catalog.gray_sku，不在客户端写死 30 天/3 次）；
//   - 一码一账号；重复兑换幂等返回已激活；过期/已用/撤销由服务端给明确错误码；
//   - 到期前 3 天提示；到期后显示「内测已结束，可申请新的邀请码」；
//   - 所有数字（剩余次数/到期日）只读服务端 /api/invite/status 与兑换回执，不臆造。
import SwiftUI

// MARK: - 服务端模型（GET /api/invite/status、POST /api/invite/redeem）

struct V71GraySKU: Codable {
    var id: String?
    var name: String?
    var kind: String?
    var tier: String?
    var period_days: Int?
    var price: Double?
    var grants: [String: Int]?
    var active: Bool?
    var description: String?
}

struct V71InviteState: Codable {
    var active: Bool?
    var sku: String?
    var source: String?
    var expires_at: String?
    var days_remaining: Int?
    var expiring_soon: Bool?
    var expired: Bool?
}

struct V71InviteQuota: Codable {
    var feature: String?
    var label: String?
    var limit: Int?
    var used: Int?
    var remaining: Int?
    var period: String?
}

struct V71InviteStatus: Codable {
    var payments_enabled: Bool?
    var tier: String?
    var invite: V71InviteState?
    var gray_sku: V71GraySKU?
    var quotas: [String: V71InviteQuota]?
}

struct V71InviteRedeemResult: Codable {
    var code: String?
    var already_active: Bool?
    var grant_days: Int?
    var sku: String?
    var tier: String?
    var expires_at: String?
    var days_remaining: Int?
    var gray_sku: V71GraySKU?
    var quotas: [String: V71InviteQuota]?
}

// MARK: - 展示顺序（与服务端 inviteFeatures() 一致）

private let inviteFeatureOrder = ["review", "generate", "align", "diag", "direction", "coach", "organize"]

private func inviteQuotaLabel(_ key: String, _ q: V71InviteQuota?) -> String {
    if let l = q?.label, !l.isEmpty { return l }
    switch key {
    case "review": return L10n("Full review")
    case "generate": return L10n("Complete generation")
    case "align": return L10n("Position alignment")
    case "diag": return L10n("Resume check")
    case "direction": return L10n("Direction exploration")
    case "coach": return L10n("Coach card")
    case "organize": return L10n("Material sorting")
    default: return key
    }
}

// MARK: - 可复用兑换卡（付费墙内嵌 / 我的页入口共用）

struct InviteRedeemCard: View {
    /// true = 付费墙内嵌（标题更克制、不重复大标题）
    var compact = false

    @EnvironmentObject var app: AppState
    @State private var status: V71InviteStatus?
    @State private var code = ""
    @State private var busy = false
    @State private var error: APIError?
    @State private var success: V71InviteRedeemResult?
    /// r43a（P0）：已激活时输入框默认折叠——第一屏不出现「要码」输入。
    /// 未激活/已过期默认展开（新用户直接能输码）。
    @State private var showInput = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let error { PPErrorBanner(error: error) }

            statusCard

            if isActive {
                // 已激活：输入框折叠到「有新码？续期」后面（默认收起）
                if showInput {
                    inputCard
                    Button {
                        withAnimation(.easeInOut(duration: 0.2)) { showInput = false }
                    } label: {
                        Text(L10n("Hide the code field"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.textLow)
                    }
                    .buttonStyle(.plain)
                } else {
                    Button {
                        withAnimation(.easeInOut(duration: 0.2)) { showInput = true }
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "ticket.fill").font(.system(size: 11))
                            Text(L10n("Got a new invite code? Renew"))
                                .font(PP.font(13, .semibold))
                        }
                        .foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("invite.renew.toggle")
                }
            } else {
                // 未激活/已过期：直接给输入（不用多点一步）
                inputCard
            }

            if let s = success {
                // r48b：显示叠加后的账户总额——兑换回执没带 quotas 时用最新 inviteStatus。
                successCard(s, quotas: s.quotas ?? app.inviteStatus?.quotas)
            }
            if let st = status, st.invite?.active == true {
                quotaGrid(st.quotas)
            }
        }
        .modifier(PP.cardBG())
        .onReceive(NotificationCenter.default.publisher(for: .ppEntitlementsChanged)) { _ in
            Task {
                status = app.inviteStatus
                await load()
            }
        }
        .task { await load() }
        // 外部（付费墙/其它页）兑换成功 → 本卡状态同步，输入框立即折叠。
        .onReceive(app.$inviteStatus) { st in
            if let st { status = st }
        }
        .onChange(of: isActive) { _, active in
            if !active { showInput = true } else { showInput = false }
        }
    }

    private var isActive: Bool { invite?.active == true }
    private var invite: V71InviteState? { status?.invite }
    private var gray: V71GraySKU? { status?.gray_sku }

    // ① 当前状态：生效（含剩余/到期/临期提示）/ 已结束 / 未开通
    @ViewBuilder private var statusCard: some View {
        if invite?.active == true {
            VStack(alignment: .leading, spacing: 5) {
                HStack(spacing: 8) {
                    Image(systemName: "checkmark.seal.fill")
                        .font(.system(size: 20)).foregroundColor(PP.green)
                    Text(L10n("Standard access · {0} days", invite?.days_remaining ?? 0))
                        .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                        .accessibilityIdentifier("invite.status")
                    Spacer(minLength: 0)
                    PPBadge(text: L10n("Invite-only beta"), tint: PP.green)
                }
                Text(quotaSummary(status?.quotas))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                if let exp = invite?.expires_at, exp.count >= 10 {
                    Text(L10n("Expires {0} · Returns to Free automatically. No auto-renewal.", exp.prefix(10)))
                        .font(PP.font(13)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if invite?.expiring_soon == true {
                    HStack(alignment: .top, spacing: 5) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(.system(size: 11)).foregroundColor(PP.yellow).padding(.top, 1)
                        Text(L10n("{0} days of beta access left · Apply for a new invite code before it expires.", invite?.days_remaining ?? 0))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.yellow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        } else if invite?.expired == true {
            VStack(alignment: .leading, spacing: 5) {
                HStack(spacing: 8) {
                    Image(systemName: "hourglass.bottomhalf.filled")
                        .font(.system(size: 20)).foregroundColor(PP.yellow)
                    Text(L10n("Beta ended. Apply for a new invite code."))
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                        .accessibilityIdentifier("invite.status")
                }
                if let exp = invite?.expires_at, exp.count >= 10 {
                    Text(L10n("Previous access expired on {0}. It won't auto-renew.", exp.prefix(10)))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                }
            }
        } else {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 8) {
                    Image(systemName: "envelope.badge.fill")
                        .font(.system(size: 20)).foregroundColor(PP.accentText)
                    Text(compact ? L10n("Invite-only beta · Free activation") : L10n("Invite-only beta"))
                        .font(PP.font(compact ? 15 : 18, .bold)).foregroundColor(PP.textHi)
                        .accessibilityIdentifier("invite.title")
                }
                Text(gray?.description ?? L10n("Free during the beta. An invite code unlocks Standard access; it returns to Free at expiry and doesn't auto-renew."))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                if let grants = gray?.grants {
                    Text(L10n("Entitlements: Reviews {0} · Generations {1} · Alignment {2} · Resume checks {3} · Directions {4} · Coaching {5} · Organizing {6}", grants["review"] ?? 0, grants["generate"] ?? 0, grants["align"] ?? 0, grants["diag"] ?? 0, grants["direction"] ?? 0, grants["coach"] ?? 0, grants["organize"] ?? 0))
                        .font(PP.font(13)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    // ② 兑换输入（始终可用：到期后换新码即续期）
    private var inputCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(invite?.active == true ? L10n("Got a new invite code? Renewal from current expiration date after entry") : L10n("Enter invite code"))
                .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
            HStack(spacing: 8) {
                TextField("PP-XXXX-XXXX", text: $code)
                    .textInputAutocapitalization(.characters)
                    .autocorrectionDisabled()
                    .font(PP.font(14, .semibold))
                    .foregroundColor(PP.textHi)
                    .padding(.horizontal, 10).padding(.vertical, 10)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                    .accessibilityIdentifier("invite.code")
                Button {
                    Task { await redeem() }
                } label: {
                    let disabled = busy || code.trimmingCharacters(in: .whitespaces).isEmpty
                    Text(busy ? L10n("Redeeming…") : L10n("Redeem"))
                        .font(PP.font(13, .semibold)).foregroundColor(disabled ? PP.textLow : PP.onAccent)
                        .padding(.horizontal, 16).padding(.vertical, 10)
                        .background((disabled ? PP.bgCardHi : PP.accent)
                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                }
                .buttonStyle(.plain)
                .disabled(busy || code.trimmingCharacters(in: .whitespaces).isEmpty)
                .accessibilityIdentifier("invite.redeem")
            }
            Text(L10n("Invite codes are free · One code per account · Redeeming only unlocks access; there's no purchase or charge."))
                .font(PP.font(13)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // ③ 兑换成功：标准权益 · N 天 · 评审剩余 R/生成 G
    private func successCard(_ s: V71InviteRedeemResult, quotas: [String: V71InviteQuota]?) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 7) {
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 16)).foregroundColor(PP.green)
                Text(s.already_active == true ? L10n("Already activated · No need to redeem again") : L10n("Redeemed"))
                    .font(PP.font(13, .bold)).foregroundColor(PP.green)
            }
            Text(L10n("Standard access · {0} days · Reviews left {1} / generations {2}", s.grant_days ?? s.days_remaining ?? 0, quotas?["review"]?.remaining ?? 0, quotas?["generate"]?.remaining ?? 0))
                .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                .accessibilityIdentifier("invite.success")
                .fixedSize(horizontal: false, vertical: true)
            if let exp = s.expires_at, exp.count >= 10 {
                Text(L10n("Expires {0}", exp.prefix(10)))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.green.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
    }

    // ④ 七项剩余次数
    @ViewBuilder private func quotaGrid(_ quotas: [String: V71InviteQuota]?) -> some View {
        if let quotas, !quotas.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Remaining this month")).font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                LazyVGrid(columns: [GridItem(.flexible(), spacing: 8), GridItem(.flexible(), spacing: 8)], spacing: 6) {
                    ForEach(inviteFeatureOrder, id: \.self) { key in
                        let q = quotas[key]
                        HStack(spacing: 4) {
                            Text(inviteQuotaLabel(key, q)).font(PP.font(13)).foregroundColor(PP.textMid)
                            Spacer(minLength: 2)
                            Text("\(q?.remaining ?? 0)/\(q?.limit ?? 0)")
                                .font(PP.font(13, .semibold)).foregroundColor((q?.remaining ?? 0) > 0 ? PP.textHi : PP.textLow)
                        }
                        .padding(.horizontal, 8).padding(.vertical, 6)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous)))
                    }
                }
            }
        }
    }

    private func quotaSummary(_ quotas: [String: V71InviteQuota]?) -> String {
        guard let quotas else { return L10n("Loading remaining credits…") }
        let review = quotas["review"]?.remaining ?? 0
        let generate = quotas["generate"]?.remaining ?? 0
        return L10n("Reviews left {0} / generations {1}", review, generate)
    }

    private func load() async {
        await app.loadInviteStatus()
        status = app.inviteStatus
        // r43a：已激活默认收起输入（第一屏不出现「要码」）；未激活/已过期默认展开。
        showInput = !(status?.invite?.active == true)
    }

    private func redeem() async {
        guard !busy else { return }
        busy = true
        error = nil
        defer { busy = false }
        let raw = code.trimmingCharacters(in: .whitespacesAndNewlines)
        switch await app.redeemInvite(code: raw) {
        case .ok(let r):
            success = r
            code = ""
            // r43a：兑换成功 → 就地刷新全局状态（邀请权益 + 会员权益）。
            // app.redeemInvite 内部已刷过一次；这里再显式拉一次，保证打开的付费墙/首页同帧开锁。
            await app.loadInviteStatus()
            await app.loadPaywall()
            status = app.inviteStatus
            withAnimation(.easeInOut(duration: 0.2)) { showInput = false }
        case .fail(let e):
            error = e
        }
    }
}

// MARK: - 我的 / 首页入口页（导航栈内使用）

struct InviteV71View: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                InviteRedeemCard()
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("Invite-only beta"))
        .navigationBarTitleDisplayMode(.inline)
    }
}
