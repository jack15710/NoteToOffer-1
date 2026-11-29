// PromoIntroView.swift — r127 推广中心首次介绍（每个账号一次）。
//
// 只做「说明 + 两个出口」，不阻塞任何主流程：稍后再说 / 关闭都直接 dismiss；
// 「去推广中心」在同一 sheet 的 NavigationStack 里打开 PromoCenterView。
import SwiftUI

struct PromoIntroView: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    HStack {
                        ZStack {
                            Circle().fill(PP.accentSoft).frame(width: 58, height: 58)
                            Image(systemName: "gift.fill")
                                .font(.system(size: 24)).foregroundColor(PP.accentText)
                        }
                        Spacer()
                    }
                    Text(L10n("Invite friends. Post about PivotPath. Earn credits."))
                        .font(PP.font(24, .bold)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(L10n("Share your invite code: the first install gets 5 quick align, 5 direction mining and 10 coach credits. You can also post a real screenshot in the community — we OCR and dedupe it, then credit the reward."))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                        .lineSpacing(2)
                        .fixedSize(horizontal: false, vertical: true)

                    VStack(alignment: .leading, spacing: 10) {
                        introRow(icon: "link", text: L10n("Your invite code is on the promotion page — copy or share it in one tap."))
                        introRow(icon: "photo.on.rectangle.angled", text: L10n("Post a real screenshot: 1–6 images, and we handle the rest."))
                        introRow(icon: "checkmark.seal", text: L10n("Credits go to your quick align, direction mining and coach quotas."))
                    }
                    .padding(14)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous)))

                    NavigationLink {
                        PromoCenterView()
                    } label: {
                        PPPrimaryButton(title: L10n("Go to Promotion center"), height: 50)
                    }
                    .buttonStyle(.plain)

                    Button(L10n("Maybe later")) { dismiss() }
                        .font(PP.font(14, .semibold)).foregroundColor(PP.textMid)
                        .frame(maxWidth: .infinity, minHeight: 44)
                }
                .padding(22)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle("")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L10n("Close")) { dismiss() }
                        .font(PP.font(14)).foregroundColor(PP.textLow)
                }
            }
        }
        .presentationDetents([.large])
    }

    private func introRow(icon: String, text: String) -> some View {
        HStack(alignment: .top, spacing: 9) {
            Image(systemName: icon)
                .font(.system(size: 13, weight: .semibold)).foregroundColor(PP.accentText)
                .frame(width: 22)
            Text(text).font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
