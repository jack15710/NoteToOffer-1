// Appearance.swift — v7.1 r32 外观（Light 默认 / Dark / System）
//
// 设计：
//   · 默认 Light：不跟随系统，不写偏好时一律浅色；
//   · Dark 保留暖炭灰（非纯黑）；
//   · System 才跟随系统；
//   · 选择持久化在 UserDefaults("pp.appearance")，根部 .preferredColorScheme 立即生效。
//   · PP 色板是 UIColor 动态色（见 Theme.swift），切换无需重建视图。
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

enum AppAppearance: String, CaseIterable, Identifiable {
    case light
    case dark
    case system

    var id: String { rawValue }

    var displayName: String {
        switch self {
        case .light: return L10n("Light")
        case .dark: return L10n("Dark")
        case .system: return L10n("System")
        }
    }

    var symbol: String {
        switch self {
        case .light: return "sun.max.fill"
        case .dark: return "moon.fill"
        case .system: return "circle.lefthalf.filled"
        }
    }

    /// nil = 跟随系统（仅 System 档）。
    var colorScheme: ColorScheme? {
        switch self {
        case .light: return .light
        case .dark: return .dark
        case .system: return nil
        }
    }
}

@MainActor
final class ThemeManager: ObservableObject {
    static let shared = ThemeManager()
    static let storageKey = "pp.appearance"
    /// 默认 Light：产品要求；首次启动不读取系统外观。
    static let defaultAppearance: AppAppearance = .light

    @Published private(set) var appearance: AppAppearance

    private init() {
        // TextEditor 默认背景是系统纯黑/纯白，会盖住卡片底色；统一透明，露出 PP.bgCardHi。
        #if canImport(UIKit)
        UITextView.appearance().backgroundColor = .clear
        #endif
        // QA/UI 测试：PP_APPEARANCE=light|dark|system 进程内强制，不写偏好；
        // PP_APPEARANCE_RESET=1 清掉持久化偏好，用于验证「首次启动默认 Light」。
        if ProcessInfo.processInfo.environment["PP_APPEARANCE_RESET"] == "1" {
            UserDefaults.standard.removeObject(forKey: Self.storageKey)
        }
        if let forced = ProcessInfo.processInfo.environment["PP_APPEARANCE"],
           let value = AppAppearance(rawValue: forced) {
            appearance = value
            return
        }
        if let saved = UserDefaults.standard.string(forKey: Self.storageKey),
           let value = AppAppearance(rawValue: saved) {
            appearance = value
            return
        }
        appearance = Self.defaultAppearance
    }

    func setAppearance(_ value: AppAppearance) {
        guard value != appearance else { return }
        appearance = value
        UserDefaults.standard.set(value.rawValue, forKey: Self.storageKey)
    }

    var colorScheme: ColorScheme? { appearance.colorScheme }
}
