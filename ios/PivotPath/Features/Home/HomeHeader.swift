// HomeHeader.swift — r66 v3 首页品牌行（无问候语；邀请码入口在品牌行右侧）。
//
// 结构：N 标（36pt）+ NoteToOffer（18 semibold textMid）+ slogan（11 textLow）+ 右侧邀请码入口。
// 品牌名不翻译；N 标是代码绘制的 accent→violet 渐变圆角方块 + 白 N。
import SwiftUI

/// 首页字号表（用户 r66 要求整体加大一档；默认字号 = 下表数值）。
/// 390pt 宽度下所有单行文本都配 lineLimit(1) + minimumScaleFactor，禁止溢出/换行。
enum HomeType {
    static let greeting: CGFloat = 12
    static let brand: CGFloat = 19
    static let slogan: CGFloat = 13
    static let body: CGFloat = 13
    static let sectionTitle: CGFloat = 15
    static let cardTitle: CGFloat = 16
    static let mainKicker: CGFloat = 13
    static let mainTitle: CGFloat = 28
    static let jobTitle: CGFloat = 14
    static let meta: CGFloat = 11
    static let caption: CGFloat = 11
}

struct HomeHeader: View {
    @Environment(\.homeScale) private var hs
    /// r74 A7：品牌行展示问候（Good evening, Alex）；空则回退旧 slogan。
    var greeting: String = ""
    let inviteLine: String?
    let inviteActive: Bool
    var onInviteTap: () -> Void = {}

    var body: some View {
        // v3：去掉问候语；邀请码入口并入品牌行右侧，整行高度 = N 标 36pt。
        HStack(alignment: .center, spacing: 12) {
            PPBrandMark(size: hs.s(36))
            VStack(alignment: .leading, spacing: 3) {
                wordmark
                Text(greeting.isEmpty ? L10n("Your experience, translated into offers.") : greeting)
                    .font(hs.font(12))
                    .foregroundColor(PP.textMid)
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
                    .accessibilityIdentifier("home.greeting")
            }
            .layoutPriority(1)
            Spacer(minLength: 6)
            if let inviteLine, !inviteLine.isEmpty {
                inviteChip(inviteLine)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("home.header")
    }

    private var wordmark: some View {
        (Text("Note") + Text("To") + Text("Offer"))
            .font(hs.font(18, .semibold))
            .foregroundColor(PP.textMid)
            .lineLimit(1)
            .minimumScaleFactor(0.85)
            .accessibilityLabel(Text("NoteToOffer"))
    }

    private func inviteChip(_ line: String) -> some View {
        let tint = inviteActive ? PP.green : PP.accentText
        return Button(action: onInviteTap) {
            HStack(spacing: 4) {
                Image(systemName: inviteActive ? "checkmark.seal.fill" : "ticket.fill")
                    .font(hs.icon(10))
                Text(line)
                    .font(hs.font(HomeType.caption, .semibold))
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)
            }
            .foregroundColor(tint)
            .frame(minHeight: hs.s(22))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("home.invite.line")
        .accessibilityLabel(Text(line))
    }
}

/// r65 N 标（未重画）：accent→violet 渐变圆角方块 + 白色 N。
struct PPBrandMark: View {
    var size: CGFloat = 44

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.30, style: .continuous)
                .fill(LinearGradient(colors: [PP.accent, PP.violet],
                                     startPoint: .topLeading, endPoint: .bottomTrailing))
            Text("N")
                .font(.system(size: size * 0.52, weight: .heavy))
                .foregroundColor(.white)
        }
        .frame(width: size, height: size)
        .overlay(
            RoundedRectangle(cornerRadius: size * 0.30, style: .continuous)
                .strokeBorder(Color.white.opacity(0.28), lineWidth: 0.8)
        )
        .accessibilityHidden(true)
    }
}

// MARK: - 首页共用的五席色环（沿用旧版 5-seat panel 卡签名）

struct PPSeatRings: View {
    var ringSize: CGFloat = 18
    var lineWidth: CGFloat = 2.2
    var overlap: CGFloat = 3.4

    var body: some View {
        HStack(spacing: -overlap) {
            ForEach(RTRole.order, id: \.self) { role in
                Circle()
                    .fill(PP.bgCard)
                    .frame(width: ringSize, height: ringSize)
                    .overlay(Circle().stroke(PP.rtRoleColor(role), lineWidth: lineWidth))
            }
        }
        .accessibilityHidden(true)
    }
}
