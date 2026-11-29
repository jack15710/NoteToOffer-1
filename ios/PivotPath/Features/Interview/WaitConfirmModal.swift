// WaitConfirmModal.swift — r93：面试「等你开口」三选一确认弹窗
//
// 用户要求：不要贴着底部浮动岛放，弹在主屏正中间、盖在所有页面之上；
// 弹窗出现时整条流程暂停（面试时钟已 stopClock），必须点一个按钮才继续，不能自动跳过。
// 背景点击 = 结束面试（等价"不选就结束"）。
import SwiftUI

/// 一次确认请求。闭包在 AppState 里持有（房间注入），弹窗只负责渲染与回调。
struct WaitConfirmRequest: Identifiable {
    let id = UUID()
    var silenceSeconds: Int
    var canContinue: Bool
    var onEnd: () -> Void
    var onContinue: () -> Void
    var onSkip: () -> Void
}

struct WaitConfirmModal: View {
    let request: WaitConfirmRequest

    var body: some View {
        ZStack {
            // 全屏遮罩：挡住下面的一切交互（流程已暂停）
            Color.black.opacity(0.45)
                .ignoresSafeArea()
                .onTapGesture { request.onEnd() }
                .accessibilityIdentifier("interview.modal.backdrop")

            VStack(spacing: 14) {
                HStack(spacing: 8) {
                    Image(systemName: "questionmark.circle.fill")
                        .font(.system(size: 18, weight: .semibold))
                        .foregroundColor(PP.yellow)
                    Text(L10n("End this interview?"))
                        .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
                    Spacer(minLength: 0)
                }
                Text(L10n("You've been quiet for {0}s. Choose what's next — the interview is paused.",
                         String(request.silenceSeconds)))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)

                VStack(spacing: 8) {
                    Button {
                        request.onContinue()
                    } label: {
                        Text(L10n("Continue this question"))
                            .font(PP.font(14, .semibold)).foregroundColor(PP.onColor)
                            .frame(maxWidth: .infinity, minHeight: 46)
                            .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("interview.modal.continue")

                    Button {
                        request.onSkip()
                    } label: {
                        Text(L10n("Skip this question"))
                            .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity, minHeight: 46)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("interview.modal.skip")

                    Button {
                        request.onEnd()
                    } label: {
                        Text(L10n("End interview"))
                            .font(PP.font(14, .semibold)).foregroundColor(PP.onColor)
                            .frame(maxWidth: .infinity, minHeight: 46)
                            .background(PP.red.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("interview.modal.end")
                }
                .padding(.top, 2)
            }
            .padding(20)
            .frame(maxWidth: 340)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous)))
            .overlay(RoundedRectangle(cornerRadius: 20, style: .continuous)
                .strokeBorder(PP.hairline, lineWidth: 1))
            .shadow(color: .black.opacity(0.25), radius: 24, y: 12)
            .padding(.horizontal, 24)
            .accessibilityIdentifier("interview.confirmModal")
        }
        .transition(.opacity)
    }
}
