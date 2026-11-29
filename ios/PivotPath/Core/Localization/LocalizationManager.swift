// LocalizationManager.swift — NoteToOffer iOS 语言包（v7.1 r31）
//
// 架构：
//   · en 为 base（Resources/Localization/en.json；缺 key 时回退到英文源串）；
//   · zh-Hans 为第二语言包（Resources/Localization/zh-Hans.json）；
//   · 代码里的英文源串就是稳定 key（gettext 风格）——缺 key 时显示英文，绝不显示 key 本身；
//   · 新增语言：把 <lang>.json 放进 Resources/Localization，并在 AppLanguage 注册一行即可，不改主流程。
//
// 默认英文：不读取系统语言；首次启动 = en。用户选择持久化在 UserDefaults("pp.language")。
// QA/UI 测试：launchEnvironment["PP_LANGUAGE"] = "en" | "zh-Hans" 可强制语言（不写偏好）。
import Foundation
import SwiftUI

// MARK: - 语言

enum AppLanguage: String, CaseIterable, Identifiable, Codable {
    case en
    case zhHans = "zh-Hans"

    var id: String { rawValue }

    /// 语言自称——语言列表永远用该语言自己的写法（不翻译）。
    var displayName: String {
        switch self {
        case .en: return "English"
        case .zhHans: return "中文（简体）"
        }
    }

    /// 英文名（设置页副标题 / 报告里用）。
    var englishName: String {
        switch self {
        case .en: return "English"
        case .zhHans: return "Chinese (Simplified)"
        }
    }

    var locale: Locale { Locale(identifier: rawValue) }

    /// 语音识别 / 语音合成 locale（默认英文 = en-US；中文包 = zh-CN）。
    /// 面试作答与随手记的 ASR、面试官 TTS、填充音都读这一处。
    var speechLocaleID: String {
        switch self {
        case .en: return "en-US"
        case .zhHans: return "zh-CN"
        }
    }

    /// 语言前缀（筛选系统嗓音：en / zh）。
    var speechLanguagePrefix: String {
        switch self {
        case .en: return "en"
        case .zhHans: return "zh"
        }
    }
}

extension Notification.Name {
    /// 语言切换（供非 SwiftUI 的静态缓存清理；SwiftUI 根部用 .id(language) 整体刷新）。
    static let ppLanguageDidChange = Notification.Name("pp.language.didChange")
}

// MARK: - 管理器

/// 单例；@Published language 改变 → PivotPathApp 根部 .id(language) 重建整棵树，界面立即更新。
final class LocalizationManager: ObservableObject {
    static let shared = LocalizationManager()

    static let storageKey = "pp.language"
    /// base 语言。任何缺失 key 都回退到这里（英文），保证用户永远看不到内部 key。
    static let baseLanguage: AppLanguage = .en
    /// 已注册语言（新增语言只加资源 + 在这里加一行）。
    static let supported: [AppLanguage] = [.en, .zhHans]
    /// App Store 主语言 = English。
    static let appStorePrimaryLanguage: AppLanguage = .en

    @Published private(set) var language: AppLanguage

    private var tables: [AppLanguage: [String: String]] = [:]

    private init() {
        for lang in Self.supported {
            tables[lang] = Self.loadTable(lang)
        }

        // QA/UI 测试强制语言优先；正常启动只读用户偏好，不读系统语言。
        if let forced = ProcessInfo.processInfo.environment["PP_LANGUAGE"],
           let lang = AppLanguage(rawValue: forced),
           Self.supported.contains(lang) {
            language = lang
            return
        }
        if let saved = UserDefaults.standard.string(forKey: Self.storageKey),
           let lang = AppLanguage(rawValue: saved),
           Self.supported.contains(lang) {
            language = lang
            return
        }
        language = Self.baseLanguage
    }

    // MARK: 切换 / 持久化

    func setLanguage(_ new: AppLanguage) {
        guard Self.supported.contains(new), new != language else { return }
        language = new
        UserDefaults.standard.set(new.rawValue, forKey: Self.storageKey)
        NotificationCenter.default.post(name: .ppLanguageDidChange, object: new)
    }

    /// 当前是否中文包（少量按语言切换排版/字体的地方用）。
    var isChinese: Bool { language == .zhHans }

    // MARK: 取词

    /// - Parameters:
    ///   - key: 英文源串（稳定 key）
    ///   - args: 与 key 中 {0}/{1}… 对应的插值参数（任意类型，按字符串插入）
    /// - Returns: 当前语言文案；缺 key 回退英文；英文也缺则回退 key（key 本身即英文，可读）。
    func text(_ key: String, _ args: [Any] = []) -> String {
        let primary = tables[language]?[key]
        let base = tables[Self.baseLanguage]?[key]
        var value = primary ?? base ?? key
        guard !args.isEmpty else { return value }
        for (index, arg) in args.enumerated() {
            value = value.replacingOccurrences(of: "{\(index)}", with: Self.describe(arg))
        }
        return value
    }

    /// 诊断用：某 key 在当前语言是否有译文（测试/报告统计缺失 key）。
    func hasTranslation(_ key: String, in lang: AppLanguage? = nil) -> Bool {
        (tables[lang ?? language]?[key]) != nil
    }

    /// 已加载的 key 数（报告/调试）。
    func keyCount(for lang: AppLanguage) -> Int { tables[lang]?.count ?? 0 }

    private static func describe(_ value: Any) -> String {
        if let s = value as? String { return s }
        if let s = value as? CustomStringConvertible { return s.description }
        return String(describing: value)
    }

    // MARK: 资源加载

    private static func loadTable(_ lang: AppLanguage) -> [String: String] {
        let candidates: [URL?] = [
            Bundle.main.url(forResource: lang.rawValue, withExtension: "json", subdirectory: "Localization"),
            Bundle.main.url(forResource: lang.rawValue, withExtension: "json"),
            Bundle.main.url(forResource: lang.rawValue, withExtension: "json", subdirectory: "Resources/Localization")
        ]
        for case let url? in candidates {
            if let data = try? Data(contentsOf: url),
               let obj = try? JSONSerialization.jsonObject(with: data) as? [String: String] {
                return obj
            }
        }
        #if DEBUG
        print("[i18n] missing language table: \(lang.rawValue).json")
        #endif
        return [:]
    }
}

// MARK: - 全局取词入口

/// 全局取词。英文源串即 key；`{0}` 为插值占位（翻译可调整语序）。
/// 例：`L10n("Review credits left: {0}", n)`；中文包 → "剩余评审次数：{0}"。
func L10n(_ key: String, _ args: Any...) -> String {
    LocalizationManager.shared.text(key, args)
}

/// 语言相关的标点（列表分隔、引号、冒号）——英文界面不出现「、」「」」「：」。
enum L10nPunct {
    static var isChinese: Bool { LocalizationManager.shared.isChinese }
    static var list: String { isChinese ? "、" : ", " }
    static var clause: String { isChinese ? "；" : "; " }
    static var comma: String { isChinese ? "，" : ", " }
    static var colon: String { isChinese ? "：" : ": " }
    static func quoted(_ text: String) -> String {
        isChinese ? "「\(text)」" : "“\(text)”"
    }
}

/// 语言相关的数字/日期/货币格式化（不写死中文日期/¥）。
enum L10nFormat {
    static var locale: Locale { LocalizationManager.shared.language.locale }

    private static var cache: [String: DateFormatter] = [:]
    private static let cacheLock = NSLock()

    private static func formatter(key: String, _ build: (DateFormatter) -> Void) -> DateFormatter {
        cacheLock.lock()
        defer { cacheLock.unlock() }
        if let f = cache[key] { return f }
        let f = DateFormatter()
        f.locale = locale
        build(f)
        cache[key] = f
        return f
    }

    private static func date(from iso: String) -> Date? {
        if let d = ISO8601DateFormatter().date(from: iso) { return d }
        // 兼容 "2026-11-17 09:32" / "2026-11-17" 这类服务端格式
        for pattern in ["yyyy-MM-dd HH:mm:ss", "yyyy-MM-dd HH:mm", "yyyy-MM-dd"] {
            let f = DateFormatter()
            f.locale = Locale(identifier: "en_US_POSIX")
            f.timeZone = TimeZone(identifier: "UTC")
            f.dateFormat = pattern
            if let d = f.date(from: iso) { return d }
        }
        return nil
    }

    /// "Nov 17" / "11月17日"
    static func shortDate(_ iso: String) -> String {
        guard let d = date(from: iso) else { return iso }
        let f = formatter(key: "shortDate-\(locale.identifier)") { f in
            f.locale = locale
            f.setLocalizedDateFormatFromTemplate("MMMd")
        }
        return f.string(from: d)
    }

    /// "Nov 17, 2026, 9:32 AM" / "2026年11月17日 09:32"
    static func dateTime(_ iso: String) -> String {
        guard let d = date(from: iso) else { return iso }
        let f = formatter(key: "dateTime-\(locale.identifier)") { f in
            f.locale = locale
            f.dateStyle = .medium
            f.timeStyle = .short
        }
        return f.string(from: d)
    }

    /// 相对/绝对时间统一入口（首页、版本史、邀请到期等）。
    static func timeAgo(_ iso: String, now: Date = Date()) -> String {
        guard let d = date(from: iso) else { return iso }
        let sec = now.timeIntervalSince(d)
        if sec < 60 { return L10n("Just now") }
        if sec < 3600 { return L10n("{0} min ago", Int(sec / 60)) }
        if sec < 86_400 { return L10n("{0} hr ago", Int(sec / 3600)) }
        if sec < 86_400 * 7 { return L10n("{0} days ago", Int(sec / 86_400)) }
        return shortDate(iso)
    }

    /// 数字（默认 1 位小数；中文/英文都按当前 locale 的分隔符）。
    static func number(_ value: Double, digits: Int = 1) -> String {
        let f = NumberFormatter()
        f.locale = locale
        f.numberStyle = .decimal
        f.minimumFractionDigits = digits
        f.maximumFractionDigits = digits
        return f.string(from: NSNumber(value: value)) ?? String(format: "%.\(digits)f", value)
    }

    /// 整数（千分位按语言）。
    static func int(_ value: Int) -> String {
        let f = NumberFormatter()
        f.locale = locale
        f.numberStyle = .decimal
        return f.string(from: NSNumber(value: value)) ?? "\(value)"
    }

    /// 金额（分 → 语言化货币；默认 USD，与 App Store 价格配置一致）。
    static func currency(cents: Int, code: String = "USD") -> String {
        let f = NumberFormatter()
        f.locale = locale
        f.numberStyle = .currency
        f.currencyCode = code
        return f.string(from: NSNumber(value: Double(cents) / 100.0)) ?? "$\(Double(cents) / 100.0)"
    }

    /// 百分比（0.82 → "82%"）。
    static func percent(_ value: Double, digits: Int = 0) -> String {
        let f = NumberFormatter()
        f.locale = locale
        f.numberStyle = .percent
        f.minimumFractionDigits = digits
        f.maximumFractionDigits = digits
        return f.string(from: NSNumber(value: value)) ?? "\(Int(value * 100))%"
    }
}
