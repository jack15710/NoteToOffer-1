// RoundtableKit.swift — v4.0 圆桌评审组件族（§6.1/§6.2 + 设计规格七件套的组件层落位）
//
// 组件清单（§8 视觉与动效框架 + 交互设计规格回填）：
//   RTRoleColorRing   L3 头像色环（圆形 + 角色色环 + 道具 SF Symbol；无脸——禁止脸谱 casting）
//   RTSeatChip        L2 座位条 chip（头像 + 色环 + 短头衔；纪要页 Tab / GrowthView 入口卡）
//   RTSeatView        L1 座位（空座/入座/评议中/已表态四态；直播页主场景）
//   RTSpeechBar       发言条（头像+头衔+意见文本 + 打字机逐字浮现 + 优劣势色条）
//   RTMinutesStack    纪要堆（已播意见缩为单行 chip，最新 3 条可见）
//   RTRoleIntroSheet  角色介绍卡 bottom sheet（§3.1 五要素逐字 + 轻披露；左右滑动切角色）
//   RTTypewriter      打字机文本（28-40ms 随机抖动 + 中文标点停 120ms；Reduce Motion → 300ms 渐显）
//   RTVerdictBadge    「已表态」徽章（pro 带认领维度迷你分；free 纯状态标——§5.4 裁剪镜像）
//   RTAILiveBadge     直播页左上常驻微标「AI 圆桌」（11pt chip——诚实披露不进场景破坏隐喻）
import SwiftUI

// MARK: - 打字机（§8.4：逐字 28-40ms 随机抖动、中文标点停 120ms；Reduce Motion → 整句渐显 300ms）

struct RTTypewriter: View {
    let text: String
    /// v4.2 F9/D11：灰度降级态（rt_live_enabled=false）与 F10 catch-up 快放——整句 300ms 渐显，无打字机
    var staticMode: Bool = false
    /// 打完回调（客户端动画完成时长 ≤ 服务端 dwell 的对齐点）
    var onDone: (() -> Void)? = nil
    @State private var shown = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: 0) {
            // v5.0.2 崩溃修复（2026-11-08 实机 Xcode 栈）：原 `Array(text)[min(shown, count)]`
            // 在打到最后一位 shown==count 时 fatalError（数组越界），AI 初筛发言到句尾必崩。
            // 用 prefix 天然 clamp 0...count，空文本/超长/事件切换全安全。
            Text(String(text.prefix(max(0, shown))))
            if shown < count {
                Text("▍")
            }
        }
            .font(PP.font(15))
            .foregroundColor(PP.textHi)
            .lineSpacing(4)
            // v4.2 F9/F8：静态降级/catch-up 与 Reduce Motion 同款「整句 300ms 渐显」——
            // 0.2 → 1 透明度由 .animation(easeIn 0.3, value: shown) 真实承担
            .opacity(shown == 0 ? 0.2 : 1)
            .animation((reduceMotion || staticMode) ? .easeIn(duration: 0.3) : nil, value: shown)
            // v4.2 F8 冻结复验：.task 挂稳定 id（text）——事件切换即重启；配合 RTSpeechBar 内
            // .id(content) 视图身份变化，shown 计数重置，不再冻结在旧事件半途
            .task(id: text) {
                shown = 0
                if staticMode || reduceMotion {
                    shown = count // 整句一次到位；渐显由 animation 修饰符 0.3s 播完
                    onDone?()
                    return
                }
                let chars = Array(text)
                for i in 0..<chars.count {
                    guard !Task.isCancelled else { return }
                    try? await Task.sleep(nanoseconds: UInt64.random(in: 28_000_000...40_000_000))
                    withAnimation { shown = i + 1 }
                }
                onDone?()
            }
    }
    private var count: Int { Array(text).count }
}

// MARK: - L3 头像色环（无脸；道具剪影 + 角色色环）

struct RTRoleAvatar: View {
    let role: String
    var size: CGFloat = 40
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ZStack {
            Circle()
                .stroke(PP.rtRoleColor(role), lineWidth: size > 32 ? 3 : 2.5)
                .background(Circle().fill(PP.bgCardHi))
            Image(systemName: propSymbol)
                .font(.system(size: size * 0.42))
                .foregroundColor(PP.rtRoleColor(role))
        }
        .frame(width: size, height: size)
        .accessibilityLabel(Text(RTRole.shorts[role] ?? role))
    }

    /// 道具 SF Symbol（§3.1：扫描仪/工牌/终端屏/白板/落地窗——靠道具与构图说话）
    private var propSymbol: String {
        switch role {
        case "ai_screen": return "doc.text.magnifyingglass"     // 扫描仪
        case "hr": return "rectangle.badge.person.crop"          // 工牌
        case "junior_interviewer": return "terminal"             // 终端屏
        case "hiring_manager": return "chart.rectangle"          // 白板（组织架构）
        case "executive": return "building.2"                    // 落地窗（办公室）
        default: return "person.crop.circle"
        }
    }
}

// MARK: - L2 座位条 chip（纪要页 Tab / GrowthView 入口卡）

struct RTSeatChip: View {
    let role: String
    var locked: Bool = false       // free 态付费座位锁标（纪要页 §6.3）
    var selected: Bool = false
    var onTap: (() -> Void)? = nil

    var body: some View {
        Button {
            onTap?()
        } label: {
            HStack(spacing: 7) {
                RTRoleAvatar(role: role, size: 26)
                VStack(alignment: .leading, spacing: 1) {
                    Text(RTRole.shorts[role] ?? role)
                        .font(PP.font(11, .semibold))
                        .foregroundColor(locked ? PP.textLow : PP.textHi)
                }
                if locked {
                    Image(systemName: "lock.fill")
                        .font(.system(size: 10))
                        .foregroundColor(PP.textLow)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(
                RoundedRectangle(cornerRadius: 12)
                    .fill(selected ? PP.rtRoleColor(role).opacity(0.18) : PP.bgCard)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 12)
                    .strokeBorder(selected ? PP.rtRoleColor(role) : Color.clear, lineWidth: 1.5)
            )
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(locked ? L10n("{0}, locked", RTRole.shorts[role] ?? role) : RTRole.shorts[role] ?? role))
    }
}

// MARK: - L1 座位（四态：空座灰 / 入座色环亮 / 评议中色圈呼吸+发言条指向 / 已表态徽章）

struct RTSeatView: View {
    let role: String
    let state: String        // empty | seated | speaking | verdict_done
    var locked: Bool = false // free 态付费座位（不直接弹墙——先看角色是谁 §6.2）
    var onTap: (() -> Void)? = nil
    @State private var breathe = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(spacing: 5) {
            ZStack {
                // 色圈呼吸（评议中；Reduce Motion → 静态色环）
                Circle()
                    .stroke(PP.rtRoleColor(role).opacity(state == "speaking" && !reduceMotion ? (breathe ? 0.9 : 0.35) : 0.7),
                            lineWidth: 3)
                    .frame(width: 52, height: 52)
                    .scaleEffect(state == "speaking" && !reduceMotion ? (breathe ? 1.06 : 0.97) : 1)
                    .animation(state == "speaking" && !reduceMotion ? .easeInOut(duration: 1.1).repeatForever(autoreverses: true) : nil,
                               value: breathe)
                RTRoleAvatar(role: role, size: 44)
                    .opacity(state == "empty" ? 0.35 : 1)
                if state == "verdict_done" {
                    // 已表态徽章（右下角小 ✓；pro 维度分在座位条摘要层呈现）
                    Image(systemName: "checkmark.circle.fill")
                        .font(.system(size: 15))
                        .foregroundColor(PP.green)
                        .background(Circle().fill(PP.bg).padding(-2))
                        .offset(x: 18, y: 18)
                }
            }
            Text(RTRole.shorts[role] ?? role)
                .font(PP.font(10, .medium))
                .foregroundColor(state == "empty" ? PP.textLow : PP.textMid)
        }
        .onAppear {
            if state == "speaking" { breathe = true }
        }
        .contentShape(Rectangle())
        .onTapGesture { onTap?() }
        .accessibilityLabel(Text("\(RTRole.shorts[role] ?? role)\(L10nPunct.comma)\(seatStateText)"))
    }

    private var seatStateText: String {
        switch state {
        case "empty": return L10n("Empty seats")
        case "seated": return L10n("Already seated")
        case "speaking": return L10n("Under review")
        case "verdict_done": return L10n("Has expressed its position")
        default: return ""
        }
    }
}

// MARK: - 发言条（直播页第二层；advantage 绿色条 / disadvantage 红色条）

struct RTSpeechBar: View {
    let role: String
    let type: String           // advantage | disadvantage | count（count 无色条）
    let content: String
    var truncated: Bool = false // 截断条（右上小锁标 + tap 付费墙）
    var staticReveal: Bool = false // v4.2 F9/F10：降级态/catch-up 快放——整句 300ms 渐显（无打字机）
    var onLockTap: (() -> Void)? = nil
    var onDone: (() -> Void)? = nil

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            RoundedRectangle(cornerRadius: 2)
                .fill(type == "advantage" ? PP.green : type == "disadvantage" ? PP.red : PP.textLow)
                .frame(width: 3.5)
                .padding(.vertical, 2)
            RTRoleAvatar(role: role, size: 34)
            VStack(alignment: .leading, spacing: 4) {
                Text(RTRole.titles[role] ?? role)
                    .font(PP.font(11, .semibold))
                    .foregroundColor(PP.rtRoleColor(role))
                // v4.2 F8：.id(content) 事件切换 → 视图身份变化（shown 归零重播，不冻结）
                RTTypewriter(text: content, staticMode: staticReveal, onDone: onDone)
                    .id(content)
            }
            Spacer(minLength: 0)
            if truncated {
                // 截断条锁标（§6.2：纯主动点击不违反触发纪律——好奇心峰值给出口）
                // v4.2 F3：rt_truncated_tap_paywall 触点——命中区扩到 ≥44pt（透明扩边不改视觉）
                Button {
                    onLockTap?()
                } label: {
                    Image(systemName: "lock.fill")
                        .font(.system(size: 13))
                        .foregroundColor(PP.textLow)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(L10n("Unlock{0}'s full opinion", RTRole.shorts[role] ?? "")))
            }
        }
        .padding(12)
        .background(RoundedRectangle(cornerRadius: 14).fill(PP.bgCard))
        .accessibilityElement(children: .combine)
    }
}

// MARK: - 纪要堆（已播意见单行 chip；最新 3 条可见旧的淡出）

struct RTMinutesStack: View {
    let chips: [RTEvent]      // 已播 reveal/truncated（最新在尾）
    var onChipTap: ((RTEvent) -> Void)? = nil

    private var visibleChips: [RTEvent] {
        Array(chips.suffix(3))
    }

    var body: some View {
        VStack(spacing: 6) {
            ForEach(Array(visibleChips.enumerated()), id: \.element.seq) { i, ev in
                Button {
                    onChipTap?(ev)
                } label: {
                    HStack(spacing: 8) {
                        Circle()
                            .fill(PP.rtRoleColor(ev.role ?? ""))
                            .frame(width: 6, height: 6)
                        Text(oneLine(ev))
                            .font(PP.font(11))
                            .foregroundColor(PP.textMid)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 5)
                    .background(RoundedRectangle(cornerRadius: 9).fill(PP.bgCard))
                    .opacity(0.45 + 0.275 * Double(i)) // 最新最亮、旧的淡出
                }
                .buttonStyle(.plain)
            }
        }
    }

    private func oneLine(_ ev: RTEvent) -> String {
        let who = RTRole.shorts[ev.role ?? ""] ?? ""
        let c = ev.content ?? ""
        return "\(who)\(L10nPunct.colon)\(c)"
    }
}

// MARK: - 角色介绍卡 bottom sheet（§3.1 五要素逐字 + 轻披露；左右滑动切换）

struct RTRoleIntroSheet: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) var showPaywall
    let roles: [RTRoleIntroBox.RTRoleCard]
    @State private var index = 0

    var body: some View {
        VStack(spacing: 0) {
            caps
            if !roles.isEmpty {
                TabView(selection: $index) {
                    ForEach(Array(roles.enumerated()), id: \.element.id) { i, card in
                        roleCard(card)
                            .padding(20)
                            .tag(i)
                    }
                }
                .tabViewStyle(.page(indexDisplayMode: .always))
                .frame(height: 430)
            } else {
                Text(L10n("AI review roles modeled after real recruiting processes"))
                    .font(PP.font(13))
                    .foregroundColor(PP.textLow)
                    .padding(40)
            }
            Button(L10n("Know who they are")) { dismiss() }
                .font(PP.font(15, .semibold))
                .foregroundColor(PP.accentText)
                .padding(.bottom, 24)
        }
        .background(PP.bg.ignoresSafeArea())
    }

    private var caps: some View {
        Capsule()
            .fill(PP.textLow.opacity(0.4))
            .frame(width: 40, height: 5)
            .padding(.top, 10)
    }

    private func roleCard(_ card: RTRoleIntroBox.RTRoleCard) -> some View {
        let role = card.role
        return ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(spacing: 14) {
                    RTRoleAvatar(role: role, size: 56)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(card.title ?? RTRole.titles[role] ?? role)
                            .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                        Text(card.manifesto ?? "")
                            .font(PP.font(13).italic()).foregroundColor(PP.textMid)
                    }
                    Spacer(minLength: 0)
                }
                divider
                labeled(L10n("Claim Dimension"), dimsText(card))
                labeled(L10n("Grading philosophy"), L10nPunct.quoted(card.philosophy ?? ""))
                labeled(L10n("Sample review"), L10nPunct.quoted(card.sample ?? ""))
                // 付费座位（free）→ 角色卡内解锁入口（不直接弹墙——先看角色是谁 §6.2）
                if let free = card.free, free == false, app.tier == "free" {
                    Button {
                        showPaywall.wrappedValue = PaywallContext(
                            reason: .roundtableRole,
                            payload: PaywallPayload(role: role,
                                                    opinionCount: nil,
                                                    teaser: nil,
                                                    dimensions: card.dimensions,
                                                    entry: "seat_lock")) // v4.2 F3：rt_paywall_show entry
                        dismiss()
                    } label: {
                        HStack {
                            Image(systemName: "lock.open.fill")
                            Text(L10n("Unlock the judging seat for {0}", RTRole.shorts[role] ?? ""))
                        }
                        .font(PP.font(14, .semibold))
                        .foregroundColor(PP.accentText)
                        .padding(.vertical, 10)
                        .frame(maxWidth: .infinity)
                        .background(RoundedRectangle(cornerRadius: 12).fill(PP.accent.opacity(0.14)))
                    }
                    .buttonStyle(.plain)
                }
                // 场景内轻披露（§6.7：披露不等于破坏隐喻，藏起来才是风险）
                Text(card.disclosure ?? L10n("AI review roles modeled after real recruiting processes"))
                    .font(PP.font(11))
                    .foregroundColor(PP.textLow)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.top, 4)
            }
        }
    }

    private var divider: some View {
        Rectangle().fill(PP.bgCardHi).frame(height: 1)
    }

    private func labeled(_ label: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(PP.font(11, .bold)).foregroundColor(PP.textLow)
            Text(value)
                .font(PP.font(14)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func dimsText(_ card: RTRoleIntroBox.RTRoleCard) -> String {
        let names = (card.dimension_names ?? []).joined(separator: L10nPunct.list)
        return names.isEmpty ? L10n("All 8 dimensions") : names
    }
}

// MARK: - 直播页左上常驻微标「AI 圆桌」（§6.7 双层披露的场景侧）

struct RTAILiveBadge: View {
    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: "sparkles")
                .font(.system(size: 9))
            Text(L10n("AI Roundtable"))
                .font(PP.font(11))
        }
        .foregroundColor(PP.textLow)
        .padding(.horizontal, 8)
        .padding(.vertical, 3)
        .background(Capsule().fill(PP.bgCard))
    }
}

// MARK: - 首页空桌 hero（§6.1：静态圆桌插画——SF Symbol + Shape 组合，插画资源后补）

struct RTRoundtableHeroView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall
    var onTapSeat: ((String) -> Void)? = nil

    /// 座位可点：点击任一座位 → 角色介绍卡 sheet（首次 coach mark 由宿主控制）
    var body: some View {
        VStack(spacing: 12) {
            tableScene
            HStack(spacing: 6) {
                Text(L10n("Roundtable review"))
                    .font(PP.font(24, .bold)).foregroundColor(PP.textHi)
            }
            Text(L10n("5 reviewers are in place and they will discuss your resume just like a real hiring process."))
                .font(PP.font(13))
                .foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
        }
        .padding(.vertical, 18)
        .modifier(PP.cardBG())
    }

    /// 30° 俯视椭圆桌：五座位沿桌沿排列（流水线序）+ 第六席「你」在画面下方
    private var tableScene: some View {
        GeometryReader { geo in
            let w = geo.size.width
            let h: CGFloat = 200
            let cx = w / 2
            let cy = h * 0.52
            ZStack {
                // 椭圆桌（俯视）
                Ellipse()
                    .fill(PP.bgCardHi)
                    .frame(width: w * 0.62, height: h * 0.42)
                    .position(x: cx, y: cy)
                Ellipse()
                    .stroke(PP.textLow.opacity(0.25), lineWidth: 1)
                    .frame(width: w * 0.62, height: h * 0.42)
                    .position(x: cx, y: cy)
                // 桌面中央：简历文档卡（隐喻锚点——他们在讨论这个）
                RoundedRectangle(cornerRadius: 4)
                    .fill(PP.bg)
                    .frame(width: 34, height: 44)
                    .overlay(
                        VStack(spacing: 3) {
                            ForEach(0..<4, id: \.self) { _ in
                                Rectangle().fill(PP.textLow.opacity(0.5)).frame(height: 1.5).padding(.horizontal, 5)
                            }
                        }
                    )
                    .position(x: cx, y: cy)
                // 五座位（逆时针=流水线序视觉；AI 初筛 12 点位起始）
                ForEach(Array(RTRole.order.enumerated()), id: \.element) { i, role in
                    let angle = Double(i) / 5.0 * 2 * .pi - .pi / 2
                    let rx = w * 0.62 / 2 + 24
                    let ry = h * 0.42 / 2 + 18
                    RTSeatView(role: role, state: "seated", locked: RTRole.isPaid(role)) {
                        onTapSeat?(role)
                    }
                    .position(x: cx + rx * CGFloat(cos(angle)) * 0.86,
                              y: cy + ry * CGFloat(sin(angle)) * 0.86)
                }
                // 第六席「你」（画面下方；免费层你的座位永远亮着——白描边）
                VStack(spacing: 2) {
                    ZStack {
                        RoundedRectangle(cornerRadius: 6)
                            .stroke(PP.textLow.opacity(0.9), lineWidth: 1.5)
                            .frame(width: 34, height: 34)
                            .background(RoundedRectangle(cornerRadius: 6).fill(PP.bgCard).opacity(0.6))
                        Text(L10n("You"))
                            .font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                    }
                    Text(L10n("Your seat is always on"))
                        .font(PP.font(9)).foregroundColor(PP.textLow)
                }
                .position(x: cx, y: h * 0.52 + h * 0.36)
            }
        }
        .frame(height: 200)
    }
}

// MARK: - GrowthView 深挖入口卡 L2 迷你座位条（§6.1 联动）

struct RTMiniSeatBar: View {
    var body: some View {
        HStack(spacing: 4) {
            ForEach(RTRole.order, id: \.self) { role in
                Circle()
                    .strokeBorder(PP.rtRoleColor(role), lineWidth: 1.5)
                    .frame(width: 14, height: 14)
                    .overlay(Circle().fill(PP.rtRoleColor(role).opacity(RTRole.isPaid(role) ? 0.25 : 0.6)))
            }
            RoundedRectangle(cornerRadius: 4)
                .strokeBorder(PP.textLow.opacity(0.9), lineWidth: 1)
                .frame(width: 16, height: 14)
                .overlay(Text(L10n("You")).font(PP.font(8, .bold)).foregroundColor(PP.textHi))
        }
        .accessibilityLabel(Text(L10n("Five-role roundtable review and your seat")))
    }
}
