// StudentComponents.swift — 学生模式共用小组件（避免各页重复造轮子；全部沿用 PP.* 视觉系统）。
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

// MARK: - 文本/日期

enum StudentFmt {
    /// "2026-11-10" / RFC3339 → "11月10日"
    static func shortDate(_ iso: String) -> String {
        guard let d = parse(iso) else { return String(iso.prefix(10)) }
        let out = DateFormatter()
        if LocalizationManager.shared.isChinese {
            out.locale = Locale(identifier: "zh_CN")
            out.dateFormat = "M月d日"
        } else {
            out.locale = Locale(identifier: "en_US_POSIX")
            out.dateFormat = "MMM d"
        }
        return out.string(from: d)
    }

    /// 完整时间戳 → "11月10日 18:05"
    static func stamp(_ iso: String) -> String {
        guard let d = parse(iso) else { return String(iso.prefix(16)) }
        let out = DateFormatter()
        if LocalizationManager.shared.isChinese {
            out.locale = Locale(identifier: "zh_CN")
            out.dateFormat = "M月d日 HH:mm"
        } else {
            out.locale = Locale(identifier: "en_US_POSIX")
            out.dateFormat = "MMM d, HH:mm"
        }
        return out.string(from: d)
    }

    static func parse(_ iso: String) -> Date? {
        if iso.isEmpty { return nil }
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f.date(from: iso) { return d }
        let f2 = ISO8601DateFormatter()
        if let d = f2.date(from: iso) { return d }
        let day = DateFormatter()
        day.locale = Locale(identifier: "en_US_POSIX")
        day.dateFormat = "yyyy-MM-dd"
        return day.date(from: String(iso.prefix(10)))
    }
}

// MARK: - Toast（行内提示，不用系统 alert）

struct StudentToastModifier: ViewModifier {
    @Binding var text: String?

    func body(content: Content) -> some View {
        content.overlay(alignment: .bottom) {
            if let t = text, !t.isEmpty {
                Text(t)
                    .font(PP.font(13, .semibold))
                    .foregroundColor(PP.onAccent)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 11)
                    .background(PP.accent.clipShape(Capsule()))
                    .padding(.bottom, 26)
                    .padding(.horizontal, 24)
                    .transition(.opacity.combined(with: .move(edge: .bottom)))
                    .task(id: t) {
                        try? await Task.sleep(nanoseconds: 2_200_000_000)
                        if text == t { withAnimation { text = nil } }
                    }
            }
        }
        .animation(.easeInOut(duration: 0.2), value: text)
    }
}

extension View {
    /// 底部 toast（自动 2.2s 消失；文案为空不显示）
    func studentToast(_ text: Binding<String?>) -> some View {
        modifier(StudentToastModifier(text: text))
    }
}

// MARK: - 基础组件

struct StudentInlineError: View {
    let text: String
    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 12))
                .foregroundColor(PP.red)
            Text(text)
                .font(PP.font(12, .medium))
                .foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.red.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
    }
}

struct StudentInlineNote: View {
    let text: String
    var icon = "info.circle"
    var body: some View {
        HStack(alignment: .top, spacing: 7) {
            Image(systemName: icon).font(.system(size: 11)).foregroundColor(PP.textLow)
            Text(text).font(PP.font(11)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

struct StudentChip: View {
    let title: String
    var selected = false
    var tint: Color = PP.accent
    var body: some View {
        Text(title)
            .font(PP.font(12, .semibold))
            .foregroundColor(selected ? PP.onAccent : PP.textMid)
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .background((selected ? tint : PP.bgCardHi).clipShape(Capsule()))
            .overlay(Capsule().stroke(selected ? tint : PP.bgCardHi, lineWidth: 1))
    }
}

/// 次级按钮（描边胶囊）——学生端除 Home 主 CTA 外都用它，避免多个「主按钮」抢视线
struct StudentSecondaryButton: View {
    let title: String
    var icon: String? = nil
    var tint: Color = PP.accent
    var busy = false
    var body: some View {
        HStack(spacing: 6) {
            if busy { ProgressView().tint(tint) }
            if let icon { Image(systemName: icon).font(.system(size: 12, weight: .semibold)) }
            Text(title).font(PP.font(13, .semibold))
        }
        .foregroundColor(tint)
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(tint.opacity(0.10).clipShape(Capsule()))
        .overlay(Capsule().stroke(tint.opacity(0.35), lineWidth: 1))
    }
}

struct StudentReadinessRow: View {
    let title: String
    let value: String
    let done: Bool
    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: done ? "checkmark.circle.fill" : "circle.dashed")
                .font(.system(size: 13))
                .foregroundColor(done ? PP.green : PP.textLow)
            Text(title).font(PP.font(13)).foregroundColor(PP.textMid)
            Spacer()
            Text(value)
                .font(PP.font(12, .semibold))
                .foregroundColor(done ? PP.green : PP.textLow)
        }
    }
}

struct StudentEmptyState: View {
    let icon: String
    let title: String
    let message: String
    var body: some View {
        VStack(spacing: 8) {
            Image(systemName: icon)
                .font(.system(size: 26))
                .foregroundColor(PP.textLow)
            Text(title).font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
            Text(message)
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 22)
    }
}

/// 主 CTA 大卡（唯一主按钮；Home 只用这一个）
struct StudentPrimaryCTACard: View {
    let title: String
    let detail: String
    let cta: String
    var busy = false
    var action: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title)
                .font(PP.font(17, .bold))
                .foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            if !detail.isEmpty {
                Text(detail)
                    .font(PP.font(12))
                    .foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button(action: action) {
                HStack(spacing: 8) {
                    if busy { ProgressView().tint(PP.onAccent) }
                    Text(cta).font(PP.font(15, .semibold))
                    Image(systemName: "arrow.right").font(.system(size: 13, weight: .bold))
                }
                .frame(maxWidth: .infinity)
                .frame(height: 46)
                .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous)))
                .foregroundColor(PP.onAccent)
            }
            .disabled(busy)
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            LinearGradient(colors: [PP.accent.opacity(0.20), PP.bgCard],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
                .clipShape(PP.cardShape)
        )
        .overlay(PP.cardShape.stroke(PP.accent.opacity(0.35), lineWidth: 1))
    }
}

// MARK: - 卡片外框（统一 padding + 圆角 + 背景）

struct StudentCard<Content: View>: View {
    var title: String?
    var kicker: String?
    let content: Content

    init(title: String? = nil, kicker: String? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.kicker = kicker
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if kicker != nil || title != nil {
                VStack(alignment: .leading, spacing: 3) {
                    if let kicker {
                        Text(kicker)
                            .font(PP.font(10, .semibold))
                            .foregroundColor(PP.accentText)
                            .tracking(1.2)
                            .textCase(.uppercase)
                    }
                    if let title {
                        Text(title).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    }
                }
            }
            content
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(PP.cardShape))
    }
}

// MARK: - 权益/额度提示（429 QUOTA_EXCEEDED）

struct StudentQuotaHint: View {
    let message: String
    var onUpgrade: (() -> Void)? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "sparkles").font(.system(size: 12)).foregroundColor(PP.yellow)
                Text(message)
                    .font(PP.font(12, .medium))
                    .foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let onUpgrade {
                Button(action: onUpgrade) {
                    StudentSecondaryButton(title: "查看订阅", icon: "crown.fill", tint: PP.yellow)
                }
                .buttonStyle(.plain)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
    }
}

// MARK: - 学校/专业只读摘要（Me / Onboarding 共用）

struct StudentProfileSummaryCard: View {
    let summary: StudentProfileSummary
    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Image(systemName: "graduationcap.fill")
                    .font(.system(size: 13)).foregroundColor(PP.accentText)
                Text(summary.major.isEmpty ? "未填写专业" : summary.major)
                    .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                Spacer()
                PPBadge(text: summary.accountMode == "student" ? "学生模式" : "职场模式",
                        tint: summary.accountMode == "student" ? PP.accentText : PP.blue)
            }
            Text(summary.schoolDisplay)
                .font(PP.font(12)).foregroundColor(PP.textMid)
            HStack(spacing: 10) {
                Text("毕业：\(summary.graduationDisplay)")
                if !summary.targetDirection.isEmpty {
                    Text("方向：\(summary.targetDirection)")
                }
            }
            .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// MARK: - 复制到剪贴板（referral code）

enum StudentPaste {
    @MainActor
    static func copy(_ text: String) {
        #if canImport(UIKit)
        UIPasteboard.general.string = text
        #endif
    }
}
