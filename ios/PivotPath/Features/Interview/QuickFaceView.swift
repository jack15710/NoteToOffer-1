// QuickFaceView.swift — v5.0 W5-07（P50-17 / FR-50-47）：3 分钟快面。
// 无简历豁免（唯一豁免——06 §2.3）：只填目标岗位；r26 四席不是四轮——由用户所选主面试官
// 一人出 4 题快问（~45s/题，flash 追问 ≤1）；开面前显示快面额度并二次确认「开始即扣、退出不退」。
// （消耗名额前二次确认逐字件「将使用你的唯一一次完整面试机会，开始？」）。
// 名额：服务端 create 即校验（QUOTA_EXCEEDED→付费墙）；幂等由 status 翻转保证。
import SwiftUI

struct QuickFaceView: View {
    var versions: [InterviewHomeV5View.VersionRow] = []
    // r26：本场主面试官（四席不是四轮——快面也由这一位出完 4 题）。
    var seat: String = "ruth"
    // r43a：语速沿用面试首页滑块（快面不改配置，但同一副嗓子/同一公式）。
    var pace: Double = InterviewParams.defaultPace

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) var showPaywall

    @State private var position = ""
    @State private var roomBox: IVCreateBox?   // v5.0.5：快面直接进入数字人面试间（不再自绘文本答题框）
    @State private var busy = false
    @State private var errorText: String?
    @State private var quota: IVQuotaBox?
    @State private var showConfirm = false

    var body: some View {
        // v5.0.5：快面不再用 sheet 包裹，而是由面试 Tab 外层 NavigationStack push——
        // 这样底部 5 Tab 全程保留，且创建 quick 场次后可直接推入数字人面试间。
        setup
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("3-minute quick interview")).navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .topBarLeading) { Button(L10n("Close")) { dismiss() } } }
            // 创建 quick 场次后，推入真正的面试间（数字人 VisemeAvatarView + 语音交互）。
            // 原实现自绘 TextEditor 文本答题页，和数字人模块完全没接线。
            .navigationDestination(item: $roomBox) { box in
                InterviewRoomView(session: box.session, first: box.first, pace: pace)
            }
            .task { await loadQuota() }
            .alert(L10n("Start quick interview"), isPresented: $showConfirm) {
                Button(L10n("Start (uses 1 credit)")) { start() }
                Button(L10n("Cancel"), role: .cancel) {}
            } message: {
                Text(L10n("After starting, you will consume 1 quick interview benefit, and you will not be refunded if you quit midway. The main interviewer of this session: {0}.", seatTitle(seat)))
            }
    }

    // MARK: 开局（唯一必填：岗位——无简历豁免）
    private var setup: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(L10n("3 minutes · 4 quick questions · No resume required"))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Lead interviewer: {0} · This seat asks all 4 questions", seatTitle(seat)))
                .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                .accessibilityIdentifier("quick.mainInterviewer")
            if let e = quota?.ent {
                Text(L10n("Quick quota: {0}/{1} · {2}",
                          InterviewParams.unitsText(e.quickRemaining),
                          InterviewParams.unitsText(e.quickLimit), e.sourceLabel))
                    .font(PP.font(11)).foregroundColor(e.canStartQuick ? PP.textMid : PP.red)
                    .accessibilityIdentifier("quick.quota")
            }
            TextField(L10n("Target position (required)"), text: $position)
                .font(PP.font(14)).padding(12)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            Button {
                if let e = quota?.ent, !e.canStartQuick {
                    showPaywall.wrappedValue = PaywallContext(reason: .interviewMonthlyCap)
                    return
                }
                showConfirm = true
            } label: {
                let noQuota = quota?.ent.map { !$0.canStartQuick } ?? false
                Text(noQuota ? L10n("The express quota has been used up · View interview package/invite code") : L10n("Start quick interview"))
                    .font(PP.font(14, .semibold)).foregroundColor(position.isEmpty || noQuota ? PP.textMid : PP.onAccent)
                    .frame(maxWidth: .infinity, minHeight: 48)
                    .background((position.isEmpty || noQuota ? PP.bgCardHi : PP.accent).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .disabled(position.isEmpty || busy)
            if let e = errorText { Text(e).font(PP.font(11)).foregroundColor(PP.red) }
            Spacer()
        }
        .padding(16)
        .onAppear {
            // 从面试首页选中简历进入时，用该版本的岗位方向预填（无简历则保持手填）
            if position.isEmpty, let p = versions.first?.position, !p.isEmpty {
                position = p
            }
        }
    }

    private func start() {
        busy = true
        errorText = nil
        Task { @MainActor in
            defer { busy = false }
            var body: [String: Any] = [
                "mode": "quick", "type": "mini", "position": position, "seat": seat,
                // r43a：数字参数 + 旧字段中文枚举（快面不改配置，按默认难度出题）。
                "pace": InterviewParams.clamp01(pace),
                "difficulty": InterviewParams.defaultDifficulty,
                "talk_speed": InterviewParams.legacyTalkSpeed(pace),
                "pressure": InterviewParams.legacyPressure(InterviewParams.defaultDifficulty),
            ]
            // 有简历同样可玩（挂最新版本——完整考察面）；无简历豁免不传 resume_id
            if let v = versions.first {
                body["resume_id"] = v.id
                body["resume_version_id"] = v.id
            }
            // text_only 不传 → 服务端默认 voice=1，进入数字人语音面试间
            let r: APIResult<IVCreateBox> = await app.api.request("POST", "/api/interview/sessions", body: body)
            switch r {
            case .ok(let box): roomBox = box
            case .fail(let e):
                if e.code == "QUOTA_EXCEEDED" || e.code == "PAYWALL_REQUIRED" {
                    showPaywall.wrappedValue = PaywallContext(reason: .interviewMonthlyCap)
                    errorText = e.message
                } else { errorText = e.message }
            }
        }
    }
    private func loadQuota() async {
        let r: APIResult<IVQuotaBox> = await app.api.request("GET", "/api/interview/quota")
        if case .ok(let q) = r { quota = q }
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

}
