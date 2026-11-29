// StudentModeStage.swift — r121：三档模式选择（在校生 / 毕业 0–2 年 / 职场人士）。
//
// 后端模式枚举仍然只有两个值（不改服务端）：
//   · 选项 1、2 → account_mode = "student"（同一套学生流程 / 同一批端点，服务端提示词已更新）
//   · 选项 3   → account_mode = "professional"
// 本机额外持久化 pp.account_mode_stage = "student" | "early_career" | "professional"，
// 用于在「我的」和首启门里记住用户选的是哪一档；旧账号没有这个 key 时按 account_mode 推断高亮，
// 只作为默认高亮，绝不替用户静默决定。
import SwiftUI

enum StudentModeStage: String, CaseIterable, Identifiable {
    case student
    case earlyCareer = "early_career"
    case professional

    static let storageKey = "pp.account_mode_stage"

    var id: String { rawValue }

    /// 服务端 account_mode（只有 student / professional 两值，保持兼容）。
    var accountMode: String { self == .professional ? "professional" : "student" }
    var isStudentFlow: Bool { accountMode == "student" }

    var title: String {
        switch self {
        case .student: return L10n("Student / new grad (no full-time work yet)")
        case .earlyCareer: return L10n("Graduated 0–2 years / short work history")
        case .professional: return L10n("Professional (2+ years of full-time work)")
        }
    }

    var detail: String {
        switch self {
        case .student: return L10n("Resume is mainly coursework, course projects, competitions and clubs.")
        case .earlyCareer: return L10n("Has internships or 1–2 full-time roles, possibly alongside coursework.")
        case .professional: return L10n("Resume is mainly work experience and business outcomes.")
        }
    }

    /// 「我的」/ 菜单里的短标签。
    var shortTitle: String {
        switch self {
        case .student: return L10n("Student / new grad")
        case .earlyCareer: return L10n("0–2 years out")
        case .professional: return L10n("Professional")
        }
    }

    var icon: String {
        switch self {
        case .student: return "graduationcap.fill"
        case .earlyCareer: return "person.text.rectangle"
        case .professional: return "briefcase.fill"
        }
    }

    // MARK: - 本机持久化（account_mode 之外的子档位）

    static var stored: StudentModeStage? {
        guard let raw = UserDefaults.standard.string(forKey: storageKey) else { return nil }
        return StudentModeStage(rawValue: raw)
    }

    static func store(_ stage: StudentModeStage) {
        UserDefaults.standard.set(stage.rawValue, forKey: storageKey)
    }

    static func clear() {
        UserDefaults.standard.removeObject(forKey: storageKey)
    }

    /// 已有账号 / 服务端模式 → 默认高亮（仅高亮，不代表已经替用户选择）。
    static func inferred(fromAccountMode mode: String?) -> StudentModeStage? {
        switch mode {
        case "student":
            if let stored, stored.isStudentFlow { return stored }
            return .student
        case "professional":
            return .professional
        default:
            return stored
        }
    }
}

/// r126：启动偏好——只有用户勾选「以后默认进入这个模式」才跳过启动选择器。
/// 服务端 account_mode 只用于默认高亮，不参与启动路由。
enum StudentModePreference {
    static let autostartKey = "pp.mode_autostart"

    static var autostart: Bool {
        UserDefaults.standard.bool(forKey: autostartKey)
    }

    static func setAutostart(_ on: Bool) {
        UserDefaults.standard.set(on, forKey: autostartKey)
    }
}

/// 三档选项（醒目警告 + 3 张卡 + 1/2 说明）。
/// StudentEntryView 首启门与「我的 → 学生模式」的修改 sheet 共用这一份。
struct StudentModeStageOptions: View {
    var highlighted: StudentModeStage? = nil
    var busy: StudentModeStage? = nil
    /// 非 nil 时在选项下方显示「以后默认进入这个模式」勾选（启动选择器和「我的」共用）。
    var autostart: Binding<Bool>? = nil
    var onSelect: (StudentModeStage) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            warning
            ForEach(StudentModeStage.allCases) { stage in
                optionCard(stage)
                if stage == .earlyCareer {
                    StudentInlineNote(
                        text: L10n("Both use the new-grad review standard; option 2 treats full-time roles as the main evidence."),
                        icon: "info.circle")
                        .padding(.horizontal, 2)
                }
            }
            if let autostart {
                Toggle(isOn: autostart) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L10n("Enter this mode by default next time"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                        Text(L10n("Next launch skips this chooser; you can change it again in My."))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .tint(PP.accentText)
                .padding(.top, 2)
                .accessibilityIdentifier("student.mode.autostart")
            }
        }
    }

    /// 醒目但不阻塞：粗体黄色提示条。
    private var warning: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 13)).foregroundColor(PP.yellow).padding(.top, 1)
            Text(L10n("This choice decides which review standard is used. Picking the wrong one makes the whole review inaccurate. Choose based on your real experience."))
                .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.yellow.opacity(0.13).clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous)
            .stroke(PP.yellow.opacity(0.35), lineWidth: 1))
        .accessibilityIdentifier("student.mode.warning")
    }

    private func optionCard(_ stage: StudentModeStage) -> some View {
        let selected = highlighted == stage
        let running = busy == stage
        return Button {
            onSelect(stage)
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: stage.icon)
                    .font(.system(size: 16))
                    .foregroundColor(selected ? PP.accentText : PP.textMid)
                    .frame(width: 36, height: 36)
                    .background((selected ? PP.accentSoft : PP.bgCardHi)
                        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(stage.title)
                            .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                            .fixedSize(horizontal: false, vertical: true)
                        if selected {
                            Text(L10n("Current"))
                                .font(.system(size: 9, weight: .bold))
                                .foregroundColor(PP.onAccent)
                                .padding(.horizontal, 6).padding(.vertical, 2)
                                .background(PP.accent.clipShape(Capsule()))
                        }
                    }
                    Text(stage.detail)
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 6)
                if running {
                    ProgressView().controlSize(.mini)
                } else {
                    Image(systemName: selected ? "checkmark.circle.fill" : "circle")
                        .font(.system(size: 16))
                        .foregroundColor(selected ? PP.accentText : PP.textLow)
                }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background((selected ? PP.accentSoft : PP.bgCard)
                .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous)
                .strokeBorder(selected ? PP.accent.opacity(0.45) : PP.hairline, lineWidth: 1))
        }
        .buttonStyle(.plain)
        .disabled(busy != nil)
        .accessibilityIdentifier("student.mode.stage.\(stage.rawValue)")
    }
}

/// 「我的 → 学生模式」里修改档位的 sheet（与首启门共用选项组件）。
struct StudentModeStageSheet: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss

    @State private var autostart = StudentModePreference.autostart

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Text(L10n("How much work experience do you have?"))
                        .font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                    StudentModeStageOptions(highlighted: app.studentStage, autostart: $autostart) { stage in
                        // r126：本地立即生效，服务端异步同步；失败只标记「稍后重试同步」，不阻断。
                        StudentModePreference.setAutostart(autostart)
                        app.switchStudentModeLocally(stage)
                        dismiss()
                    }
                }
                .padding(18)
                .onChange(of: autostart) { _, on in StudentModePreference.setAutostart(on) }
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Student mode stage"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L10n("Close")) { dismiss() }
                        .font(PP.font(14)).foregroundColor(PP.textLow)
                }
            }
        }
    }
}
