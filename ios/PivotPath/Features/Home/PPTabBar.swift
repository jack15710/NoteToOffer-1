// PPTabBar.swift — r63：半透明浮动岛 TabBar（用户拍板方案；替换 r47b 不透明底栏）。
//
// 形态：Capsule 浮岛，左右 16pt、距安全区底 10pt、岛高 58pt（含 padding）。
// 材质：.ultraThinMaterial + 轻微 PP.bg 叠色 + 1px PP.hairline 描边 + 轻阴影；
//       系统「降低透明度」开启时退化为实色 PP.bg（不做半透明）。
// 选中：PP.accentText + 轻微 accent 胶囊底，切换用 spring 滑动（matchedGeometryEffect）。
// 无障碍：保留 accessibilityIdentifier("tab.<rawValue>") + label；命中区域 46pt（≥44）。
// 5 个 Tab 的顺序/图标/文案/深链（app.pendingTab → $tab）保持不变。
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// r74：浮岛实际 frame（首页 A7 自适应布局读取，保证最后一区块距岛 8pt）。
final class PPTabBarMetrics: ObservableObject {
    static let shared = PPTabBarMetrics()
    @Published var frameInWindow: CGRect = .zero
    private init() {}
}

struct PPTabBar: View {
    @Binding var selection: RootTabView.Tab
    // r66-qa：TabBar 必须自己观察语言。此前只靠 RootTabView 重建，SwiftUI 会复用
    // 未依赖 loc 的 PPTabBar，导致语言切回英文后底部仍显示旧语言标签。
    @ObservedObject private var loc = LocalizationManager.shared
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Namespace private var selectedCapsule

    /// 浮岛实际覆盖高度 = 岛高 58 + 距安全区底 10。RootTabView 用同一常量给内容留白，
    /// 保证内容（导出/结果/报告页底部 CTA）永远滚不到岛下面。
    static let contentInset: CGFloat = 68
    private static let islandHeight: CGFloat = 58
    private static let horizontalMargin: CGFloat = 16
    private static let bottomGap: CGFloat = 10

    private struct Item {
        let tab: RootTabView.Tab
        let title: String
        let icon: String
    }

    private var items: [Item] {
        // 读取 loc.language 建立依赖：切语言 → body 重算 → 标签立即更新。
        _ = loc.language
        return [
            Item(tab: .start, title: L10n("Home"), icon: "flame.fill"),
            Item(tab: .resume, title: L10n("Resume"), icon: "doc.text.fill"),
            Item(tab: .interview, title: L10n("Interview"), icon: "person.wave.2.fill"),
            Item(tab: .capture, title: L10n("Journal"), icon: "pencil.line"),
            Item(tab: .me, title: L10n("Me"), icon: "person.crop.circle.fill"),
        ]
    }

    var body: some View {
        HStack(spacing: 2) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                tabButton(item)
            }
        }
        .padding(.horizontal, 6)
        .frame(maxWidth: .infinity)
        .frame(height: Self.islandHeight)
        .background { islandBackground }
        .clipShape(Capsule())
        .overlay(Capsule().strokeBorder(PP.hairline, lineWidth: 1))
        .shadow(color: Color.black.opacity(colorScheme == .dark ? 0.42 : 0.10),
                radius: 12, x: 0, y: 4)
        .padding(.horizontal, Self.horizontalMargin)
        .padding(.bottom, Self.bottomGap)
        .animation(.spring(response: 0.3, dampingFraction: 0.8), value: selection)
        .ignoresSafeArea(.keyboard, edges: .bottom)
        .background(PPTabBarFrameProbe())
        .accessibilityElement(children: .contain)
    }

    /// 半透明材质 + 可读性叠色；降低透明度时实色。
    @ViewBuilder private var islandBackground: some View {
        if reduceTransparency {
            Capsule().fill(PP.bg)
        } else {
            Capsule()
                .fill(.ultraThinMaterial)
                // 浅色底上略微提高不透明度，深色只加极薄一层避免 PP.bg 把材质染灰发脏。
                .overlay(Capsule().fill(PP.bg.opacity(colorScheme == .dark ? 0.12 : 0.38)))
        }
    }

    private func tabButton(_ item: Item) -> some View {
        let selected = selection == item.tab
        return Button {
            guard selection != item.tab else { return }
            withAnimation(.spring(response: 0.3, dampingFraction: 0.8)) {
                selection = item.tab
            }
        } label: {
            VStack(spacing: 2) {
                Image(systemName: item.icon)
                    .font(.system(size: 20, weight: .regular))
                Text(item.title)
                    .font(.system(size: 10.5, weight: selected ? .semibold : .regular))
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
            }
            .foregroundColor(selected ? PP.accentText : PP.textLow)
            .frame(maxWidth: .infinity)
            .frame(height: 46) // 命中区域 ≥ 44pt
            .contentShape(Rectangle())
            .background {
                if selected {
                    Capsule()
                        .fill(PP.accent.opacity(colorScheme == .dark ? 0.22 : 0.14))
                        .matchedGeometryEffect(id: "tab.selected.capsule", in: selectedCapsule)
                }
            }
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("tab.\(item.tab.rawValue)")
        .accessibilityLabel(Text(item.title))
        .accessibilityAddTraits(selected ? .isSelected : AccessibilityTraits())
    }
}


/// QA：键盘弹出时打印浮岛 frame（仅 PP_TAB_GEOM=1；不影响布局）。
private struct PPTabBarFrameProbe: View {
    @State private var frame: CGRect = .zero

    var body: some View {
        GeometryReader { geo in
            Color.clear
                .onAppear {
                    frame = geo.frame(in: .global)
                    PPTabBarMetrics.shared.frameInWindow = frame
                    log("appear")
                }
                .onChange(of: geo.frame(in: .global)) { _, f in
                    frame = f
                    PPTabBarMetrics.shared.frameInWindow = f
                    log("layout")
                }
        }
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillChangeFrameNotification)) { _ in
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) { log("keyboard") }
        }
    }

    private func log(_ event: String) {
        guard ProcessInfo.processInfo.environment["PP_TAB_GEOM"] == "1" else { return }
        NSLog("PP_TAB_FRAME event=%@ y=%.1f h=%.1f bottom=%.1f", event, frame.minY, frame.height, frame.maxY)
    }
}
