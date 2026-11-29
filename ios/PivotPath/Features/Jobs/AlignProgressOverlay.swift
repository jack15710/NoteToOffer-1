// AlignProgressOverlay.swift — 快速对齐 JD 的全屏进度层（r118）。
//
// 产品口径：快速对齐走主评审链路（kind=align），预计约 2 分钟；进度只做视觉反馈——
// 按时间估算 p(t) = 0.95 * (1 - exp(-t / 40))，自己永远到不了 100%。
// 评审结果就绪后由父视图把 isComplete 置 true（收口到 100%）、等动画走完再关闭覆盖层。
// 覆盖层用 fullScreenCover 呈现：盖住整屏 + interactiveDismissDisabled，背后内容不可点。
import Foundation
import SwiftUI

struct AlignProgressOverlay: View {
    /// 开始时间：进度按 p(t) 计算（t = 秒）。
    let startedAt: Date
    /// 结果已就绪：进度收口到 100%，文案切换为「对齐完成」。
    let isComplete: Bool

    /// 时间常数（40s）：2 分钟时约 90%，之后越来越慢。
    private static let timeConstant: Double = 40
    /// 估算上限：结果未就绪时最高 95%，绝不自己到 100%。
    private static let estimateCap: Double = 0.95

    @State private var progress: Double = 0
    @State private var tickTask: Task<Void, Never>?

    var body: some View {
        ZStack {
            PP.bg.ignoresSafeArea()
            VStack(spacing: 18) {
                ZStack {
                    Circle().fill(PP.accentSoft).frame(width: 62, height: 62)
                    Image(systemName: isComplete ? "checkmark" : "wand.and.stars")
                        .font(.system(size: 25, weight: .semibold))
                        .foregroundColor(PP.accentText)
                }
                VStack(spacing: 6) {
                    Text(isComplete ? L10n("Align complete") : L10n("Aligning your resume to this JD"))
                        .font(PP.font(21, .bold)).foregroundColor(PP.textHi)
                        .multilineTextAlignment(.center)
                    Text(isComplete
                         ? L10n("Opening the confirm screen…")
                         : L10n("This usually takes about 2 minutes. Keep this screen open."))
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                }
                VStack(spacing: 8) {
                    GeometryReader { geo in
                        ZStack(alignment: .leading) {
                            Capsule().fill(PP.bgCardHi)
                            Capsule().fill(PP.accent)
                                .frame(width: max(0, geo.size.width * progress))
                        }
                    }
                    .frame(height: 8)
                    .accessibilityIdentifier("jobs.align.progress")
                    HStack(spacing: 8) {
                        Text(L10n("Estimated progress — it continues automatically."))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .lineLimit(2)
                        Spacer(minLength: 4)
                        Text("\(Int((progress * 100).rounded()))%")
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            .monospacedDigit()
                    }
                }
            }
            .padding(24)
            .frame(maxWidth: 360)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous)))
            .overlay(RoundedRectangle(cornerRadius: 20, style: .continuous).strokeBorder(PP.hairline, lineWidth: 1))
            .padding(.horizontal, 24)
        }
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .interactiveDismissDisabled(true)
        .accessibilityIdentifier("jobs.align.overlay")
        .onAppear { startTicker() }
        .onDisappear { stopTicker() }
        .onChange(of: isComplete) { _, done in
            guard done else { return }
            stopTicker()
            withAnimation(.easeOut(duration: 0.45)) { progress = 1 }
        }
    }

    /// 时间驱动：每 50ms 按 p(t) 重算一次（不依赖服务端进度，服务端只有 queued/running/done）。
    private func startTicker() {
        stopTicker()
        guard !isComplete else {
            progress = 1
            return
        }
        let start = startedAt
        tickTask = Task { @MainActor in
            while !Task.isCancelled {
                let t = Date().timeIntervalSince(start)
                progress = min(Self.estimateCap, Self.estimateCap * (1 - exp(-t / Self.timeConstant)))
                try? await Task.sleep(nanoseconds: 50_000_000)
            }
        }
    }

    private func stopTicker() {
        tickTask?.cancel()
        tickTask = nil
    }
}
