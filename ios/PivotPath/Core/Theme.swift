// Theme.swift — 视觉系统（index-4.html 同源：暖黑底 + 琥珀强调 + 单色层级）。
import SwiftUI
#if canImport(UIKit)
import UIKit // v3.9.16：键盘收起（UIApplication.sendAction resignFirstResponder）
#endif

enum PP {
    // MARK: 语义色板（v7.1 r32）
    //
    // 所有颜色都是 UIColor 动态色：Light → 暖白纸感；Dark → 暖炭灰（非纯黑）。
    // 业务视图只引用语义 token，不再直接写 .white / .black / 固定 RGB。
    // 对比度按 WCAG AA（正文 4.5:1 / 大字 3:1）选值；accent 仅用于填充，
    // 文字/图标用 accentText（浅色 #C2410C 对暖白 ≥ 4.9:1）。

    #if canImport(UIKit)
    private static func adaptive(_ light: UInt32, _ dark: UInt32) -> Color {
        Color(uiColor: UIColor { trait in
            UIColor(ppHex: trait.userInterfaceStyle == .dark ? dark : light)
        })
    }
    #else
    private static func adaptive(_ light: UInt32, _ dark: UInt32) -> Color {
        Color(ppHex: light)
    }
    #endif

    // 背景 / 卡片
    static let bg = adaptive(0xFAF8F5, 0x1C1917)          // 暖白 / 暖炭灰
    static let bgCard = adaptive(0xFFFFFF, 0x262220)      // 卡片白 / 炭灰卡
    static let bgCardHi = adaptive(0xF3EEE7, 0x312B27)    // 输入/次卡
    static let bgElevated = adaptive(0xFFFFFF, 0x3A332E)

    // 分隔 / 填充
    static let hairline = adaptive(0xE7E1D9, 0x3A332E)
    static let fillSubtle = adaptive(0xEFE9E1, 0xFFFFFF).opacity(0.06)
    static let fillStrong = adaptive(0xE2DBD2, 0xFFFFFF).opacity(0.12)

    // 文字
    static let textHi = adaptive(0x1C1917, 0xFAF8F5)      // 16.5:1 / 16.5:1
    static let textMid = adaptive(0x57534E, 0xC9C0B8)     // 7.2:1 / 9.7:1
    static let textLow = adaptive(0x6B645E, 0xA79D94)     // 4.5:1 / 5.6:1

    // 主色：珊瑚橙
    static let accent = adaptive(0xE85D2A, 0xED7838)      // 填充（按钮/选中）
    static let accentText = adaptive(0xB23A12, 0xF08050)  // 文字/图标（AA）
    static let accentSoft = accent.opacity(0.14)
    static let onAccent = Color(ppHex: 0x1C1917)          // 珊瑚底上的深字（5.0:1）
    /// 彩色实心块上的字：Light 用白，Dark 用深色（Dark 的绿/蓝/紫更亮）。
    static let onColor = adaptive(0xFFFFFF, 0x1C1917)
    static let toastBg = Color(ppHex: 0x1C1917).opacity(0.88)
    static let toastText = Color(ppHex: 0xFAF8F5)

    // 状态色
    static let green = adaptive(0x116932, 0x4ADE80)       // 成功
    static let red = adaptive(0xB42318, 0xF87171)         // 错误
    static let yellow = adaptive(0x854D0E, 0xFACC15)      // 暖金高亮
    static let blue = adaptive(0x1D4ED8, 0x60A5FA)
    static let violet = adaptive(0x6D28D9, 0xA78BFA)

    // 模板预览 / PDF 纸张：不随主题变化（导出物保持纸白）
    static let paper = Color(ppHex: 0xFFFFFF)
    static let paperHi = Color(ppHex: 0xF7F5F1)
    static let paperText = Color(ppHex: 0x1C1917)
    static let paperMuted = Color(ppHex: 0x57534E)
    static let paperRule = Color(ppHex: 0xE4DFD7)

    /// v4.0 角色色环取色（RTRole.colors token → Color；未知 token 回落 textMid）
    static func rtRoleColor(_ role: String) -> Color {
        switch RTRole.colors[role] {
        case "blue": return PP.blue
        case "yellow": return PP.yellow
        case "green": return PP.green
        case "accent": return PP.accent
        case "violet": return PP.violet
        default: return PP.textMid
        }
    }
    // 字阶（r44：页面不再出现 8.5/9/9.5/10.5）
    static let displaySize: CGFloat = 31   // 问候
    static let titleSize: CGFloat = 24     // Hero 标题
    static let sectionSize: CGFloat = 19   // 区块标题
    static let cardTitleSize: CGFloat = 17 // 卡片标题
    static let bodySize: CGFloat = 15      // 正文
    static let bodySmSize: CGFloat = 13    // 次正文/按钮小字
    static let metaSize: CGFloat = 12      // 元信息
    static let captionSize: CGFloat = 11   // 下限（标签/法律句）

    // 间距 / 圆角（r44）
    static let gapXS: CGFloat = 6
    static let gapS: CGFloat = 10
    static let gapM: CGFloat = 14
    static let gapL: CGFloat = 18
    static let gapXL: CGFloat = 24
    static let radiusHero: CGFloat = 22
    static let radiusCard: CGFloat = 18
    static let radiusTile: CGFloat = 12

    static func font(_ size: CGFloat, _ weight: Font.Weight = .regular) -> Font {
        .system(size: size, weight: weight, design: .default)
    }

    // 卡片
    static let cardShape = RoundedRectangle(cornerRadius: 18, style: .continuous)

    static func cardBG(_ level: Int = 0) -> some ViewModifier {
        CardBG(level: level)
    }

    struct CardBG: ViewModifier {
        let level: Int
        func body(content: Content) -> some View {
            content
                .padding(16)
                .background((level == 0 ? PP.bgCard : PP.bgCardHi).clipShape(PP.cardShape))
        }
    }
}

// MARK: - r45f：输入页键盘回收三件套（点空白收起 + 键盘上方 Done + 滚动收起）

extension View {
    /// 一行接入：点击空白收键盘 + 统一 Done 工具栏 + 滚动收键盘。
    /// 输入页只加这个，不再各自写 ToolbarItemGroup。
    func ppKeyboardHandling() -> some View {
        self
            .ppDismissKeyboardOnTap()
            .ppKeyboardDone()
            .scrollDismissesKeyboard(.interactively)
    }
}

// MARK: - 键盘收起（v3.9.16 修复：简历编辑框键盘弹出后无法收起、盖住下方内容）

/// 统一收起键盘入口（全局函数）。
/// v3.10.3 编译修复：原实现是 `extension View` 里的 static——但协议名 View 不能当元类型用，
/// `View.ppHideKeyboard()` 会被推导成 `(any View).Type`，静态成员挂不上去（真机构建报错）。
/// 迁移为全局函数后，两处调用（点空白手势 / 键盘条按钮）都直接按名字解析，行为不变。
func ppHideKeyboard() {
    UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder),
                                     to: nil, from: nil, for: nil)
}

extension View {
    /// 点击任意非编辑区域自动收起键盘。
    /// 原理：onTapGesture 挂在容器上——按钮/输入框等交互控件自带手势优先级更高，
    /// 点击它们不会触发本手势（输入框内点击仍正常聚焦/挪光标），点空白处才收起。
    func ppDismissKeyboardOnTap() -> some View {
        onTapGesture { ppHideKeyboard() }
    }

    /// 统一键盘工具栏：右侧 Done / 完成。
    func ppKeyboardDone() -> some View {
        modifier(PPKeyboardDoneBar())
    }

    /// 兼容旧调用名（全 App 已统一为 Done 文案，不再用「收起键盘」）。
    func ppKeyboardDismissBar() -> some View {
        ppKeyboardDone()
    }

    /// 可滚动页面末尾的浮岛留白：让最后一个元素能滚到岛上方，但不缩小根容器。
    func ppTabBarContentInset() -> some View {
        contentMargins(.bottom, PPTabBar.contentInset, for: .scrollContent)
    }
}

/// 键盘附件条：右侧「Done / 完成」；现有 v71.keyboard.done 复用同一 identifier。
struct PPKeyboardDoneBar: ViewModifier {
    func body(content: Content) -> some View {
        content.toolbar {
            ToolbarItemGroup(placement: .keyboard) {
                Spacer()
                Button {
                    ppHideKeyboard()
                } label: {
                    Text(L10n("Done"))
                        .font(PP.font(15, .semibold))
                        .foregroundColor(PP.accentText)
                }
                .accessibilityIdentifier("v71.keyboard.done")
            }
        }
    }
}

// MARK: - 通用组件

struct PPSectionTitle: View {
    let kicker: String
    let title: String
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(kicker)
                .font(PP.font(11, .semibold))
                .foregroundColor(PP.accentText)
                .tracking(1.5)
                .textCase(.uppercase)
            Text(title)
                .font(PP.font(24, .bold))
                .foregroundColor(PP.textHi)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// r44：区块标题（19 bold + 13 textMid 副标题 + 右侧 trailing）。
struct PPSectionHeader<Trailing: View>: View {
    let title: String
    var subtitle: String?
    let trailing: Trailing

    init(_ title: String, subtitle: String? = nil, @ViewBuilder trailing: () -> Trailing) {
        self.title = title
        self.subtitle = subtitle
        self.trailing = trailing()
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: PP.gapS) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(PP.font(PP.sectionSize, .bold))
                    .foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(PP.font(PP.bodySmSize))
                        .foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 8)
            trailing
        }
    }
}

extension PPSectionHeader where Trailing == EmptyView {
    init(_ title: String, subtitle: String? = nil) {
        self.init(title, subtitle: subtitle) { EmptyView() }
    }
}

/// r44：状态 pill（图标 15 / 文字 13 semibold / 高 36 / 水平 10 垂直 8 / tint 12%）。
struct PPStatPill: View {
    let icon: String
    let text: String
    var tint: Color = PP.accentText
    var action: (() -> Void)? = nil

    var body: some View {
        Button { action?() } label: {
            HStack(spacing: 6) {
                Image(systemName: icon).font(.system(size: 15, weight: .semibold))
                Text(text).font(PP.font(PP.bodySmSize, .semibold)).lineLimit(1)
            }
            .foregroundColor(tint)
            .padding(.horizontal, 10).padding(.vertical, 8)
            .frame(minHeight: 36)
            .background(tint.opacity(0.12).clipShape(Capsule()))
        }
        .buttonStyle(.plain)
        .disabled(action == nil)
        .accessibilityLabel(Text(text))
    }
}

/// r44：图标块（40×40 / 图标 20 / 圆角 12 / tint 13%）。
struct PPIconTile: View {
    let symbol: String
    var tint: Color = PP.accentText
    var size: CGFloat = 40

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.5, weight: .semibold))
            .foregroundColor(tint)
            .frame(width: size, height: size)
            .background(tint.opacity(0.13)
                .clipShape(RoundedRectangle(cornerRadius: PP.radiusTile, style: .continuous)))
    }
}

struct PPBadge: View {
    let text: String
    var tint: Color = PP.accentText
    var body: some View {
        Text(text)
            .font(PP.font(12, .semibold))
            .foregroundColor(tint)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(tint.opacity(0.14).clipShape(Capsule()))
    }
}

/// r43a（P0）：主按钮三态。禁用态必须“看得见”——旧实现只有实心 accent，
/// `.disabled(...)` 在视图上零变化，造成「彩色按钮点不动」的假死观感（r43 审计 AREA 1）。
/// 正常：accent 实心 + onAccent 字；禁用：降饱和 + 30% 透明 + 描边 + textMid 字；
/// loading：保留 spinner（禁用期间也显示，颜色随字色降级）。
struct PPPrimaryButton: View {
    let title: String
    var loading = false
    var height: CGFloat = 52 // v3.12.0 FR-B：可指定高度（面试开局面板紧凑化传 44；缺省不变）
    @Environment(\.isEnabled) private var isEnabled

    var body: some View {
        HStack(spacing: 8) {
            if loading {
                ProgressView()
                    .tint(isEnabled ? PP.onAccent : PP.textMid)
                    .scaleEffect(0.9)
            }
            Text(title)
                .font(PP.font(17, .semibold))
                .lineLimit(2)
                .minimumScaleFactor(0.82)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .frame(height: height)
        .foregroundColor(isEnabled ? PP.onAccent : PP.textMid)
        .background(
            RoundedRectangle(cornerRadius: 15, style: .continuous)
                .fill(isEnabled ? PP.accent : PP.bgCardHi)
        )
        .overlay(
            RoundedRectangle(cornerRadius: 15, style: .continuous)
                .stroke(isEnabled ? Color.clear : PP.textLow.opacity(0.45), lineWidth: 1)
        )
        .saturation(isEnabled ? 1 : 0.15)
        .opacity(isEnabled ? 1 : 0.70)   // 禁用 = 降饱和 + 30% 透明
        .animation(.easeOut(duration: 0.15), value: isEnabled)
    }
}

/// r43a：主按钮按下态（轻微缩放 + 变暗）。`PPPrimaryButton` 自身不是 Button、读不到
/// `isPressed`，调用方把 `.buttonStyle(.plain)` 换成这个样式即可拿到按压反馈。
struct PPPrimaryButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(configuration.isPressed ? 0.98 : 1)
            .brightness(configuration.isPressed ? -0.07 : 0)
            .animation(.easeOut(duration: 0.12), value: configuration.isPressed)
    }
}

struct PPErrorBanner: View {
    let error: APIError
    var onUpgrade: (() -> Void)? = nil
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Label(error.message, systemImage: "exclamationmark.triangle.fill")
                .font(PP.font(14, .medium))
                .foregroundColor(PP.textHi)
            if (error.isQuota || error.isEntitlement) && onUpgrade != nil {
                Button(action: onUpgrade!) {
                    PPBadge(text: L10n("View subscription →"), tint: PP.accentText)
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.red.opacity(0.16).clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
    }
}

struct HeatDot: View {
    let heat: String
    var body: some View {
        Circle()
            .fill(heat == "green" ? PP.green : heat == "yellow" ? PP.yellow : PP.red)
            .frame(width: 8, height: 8)
    }
}

struct LevelPill: View {
    let level: String
    var body: some View {
        Text(level == "not_evaluated" ? L10n("Not evaluated") : level)
            .font(PP.font(11, .bold))
            .foregroundColor(color)
            .padding(.horizontal, 7)
            .padding(.vertical, 2)
            .background(color.opacity(0.15).clipShape(Capsule()))
    }
    private var color: Color {
        switch level {
        case "L4", "L3": return PP.green
        case "L2": return PP.yellow
        case "L1", "L0": return PP.red
        default: return PP.textLow
        }
    }
}


// MARK: - Hex helpers

#if canImport(UIKit)
private extension UIColor {
    convenience init(ppHex: UInt32) {
        self.init(red: CGFloat((ppHex >> 16) & 0xFF) / 255,
                  green: CGFloat((ppHex >> 8) & 0xFF) / 255,
                  blue: CGFloat(ppHex & 0xFF) / 255,
                  alpha: 1)
    }
}
#endif

private extension Color {
    init(ppHex: UInt32) {
        self.init(red: Double((ppHex >> 16) & 0xFF) / 255,
                  green: Double((ppHex >> 8) & 0xFF) / 255,
                  blue: Double(ppHex & 0xFF) / 255)
    }
}
