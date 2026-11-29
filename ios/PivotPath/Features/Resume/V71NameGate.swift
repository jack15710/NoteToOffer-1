// V71NameGate.swift — r63 (#1)：姓名门禁（只在英文简历时要求英文/拼音姓名）。
//
// bug：旧逻辑 `profileName.isEmpty || (!isStudent && hasCJK(profileName))` 不区分简历语言，
// 中文简历 + 中文姓名永远点不了「开始评审」。规则应为：
//   - 姓名必填（任何语言）；
//   - 只有目标简历语言是 en 时才要求英文/拼音姓名；zh 模式只要求非空。
// 抽成纯函数便于独立脚本断言（仓库无 iOS 单测 target）。
import Foundation

enum V71NameGateIssue: Equatable {
    /// 姓名为空/全空白。
    case missing
    /// 英文简历但姓名含汉字（不自动音译，要求用户改拼音/英文）。
    case needsLatinName
}

/// 是否包含汉字（与 ReviewFlow 原 hasCJK 判定范围一致：CJK 统一表意/扩展 A/兼容表意）。
func nameContainsHan(_ s: String) -> Bool {
    s.unicodeScalars.contains { sc in
        let v = sc.value
        return (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0xF900...0xFAFF).contains(v)
    }
}

/// 姓名门禁：nil = 可继续；.missing / .needsLatinName = 拦截原因。
/// - `resumeLanguage` 取目标简历语言（en / zh，来自 inputMode.resumeLanguage）。
/// - 学生线保持旧行为：只要求非空，不因中文姓名拦截（仅提示）。
func nameGateIssue(name: String, resumeLanguage: String, isStudent: Bool) -> V71NameGateIssue? {
    let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty { return .missing }
    if !isStudent, resumeLanguage.lowercased() == "en", nameContainsHan(trimmed) {
        return .needsLatinName
    }
    return nil
}
