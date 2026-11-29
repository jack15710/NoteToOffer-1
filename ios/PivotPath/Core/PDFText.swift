// PDFText.swift — PDF 文本提取（v9.15.2）
// 原则：标准 PDF 直接读文本层（保留原字符）；不默认 OCR。
// 腾讯文档等工具导出的 PDF 文本层是内容流顺序（技术栈/数字被拆到独立行），
// 检测到这种「乱序文本层」时返回 issue，由 UI 要求用户粘贴纯文本（或换标准 PDF），
// 避免 OCR 转写污染简历原文。
import Foundation
import PDFKit

struct PDFExtractResult {
    var text: String
    var issue: String? // 非空=文本层不可用，需粘贴纯文本
}

enum PPPDFText {
    static func extract(_ url: URL) -> PDFExtractResult {
        guard let doc = PDFDocument(url: url) else {
            return PDFExtractResult(text: "", issue: L10n("Couldn't read this PDF. Please paste the text instead."))
        }
        var pages: [String] = []
        for i in 0..<doc.pageCount {
            if let page = doc.page(at: i), let s = page.string, !s.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                pages.append(s)
            }
        }
        let text = pages.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        if text.count < 80 {
            return PDFExtractResult(text: text, issue: L10n("This PDF has no readable text layer (it may be a scan). Please paste the text or try a standard PDF."))
        }
        if isJumbled(text) {
            return PDFExtractResult(text: text, issue: L10n("This PDF's text layer is out of order (common with Tencent Docs exports: skills and numbers get split onto separate lines). To keep your resume exact, please paste the text or use a standard PDF."))
        }
        return PDFExtractResult(text: normalize(text), issue: nil)
    }

    /// 乱序检测（v9.15.3 加强）：腾讯/WPS 导出常见「字段名一行、值一行」「技术栈/数字被拆成独立行」。
    /// 此前只看「上一行以 、/约/由约/在/使用 结尾」——真实腾讯 PDF 一例都没命中，乱序文本被静默填入。
    /// 现按多个强信号累计（≥2 判乱序），正常单栏简历（联系方式整行、时间与学校同行）不会误报：
    ///   ① 上一行以「：/」结尾，下一行是纯数字/纯 ASCII；② 上一行含 约/降至/万条/使用 等断口；
    ///   ③ 出现「、 、 、」这种被空格拆开的并列；④ 纯 ASCII 技术栈行紧邻中文行。
    private static func isJumbled(_ text: String) -> Bool {
        let lines = text.components(separatedBy: .newlines).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        guard lines.count >= 6 else { return false }
        let digitLine = try! NSRegularExpression(pattern: #"^[0-9][0-9\.\-\/％%a-zA-Z*+× ]*$"#)
        func isDigits(_ s: String) -> Bool {
            let r = NSRange(s.startIndex..., in: s)
            return digitLine.firstMatch(in: s, options: [], range: r) != nil
        }
        func isASCII(_ s: String) -> Bool { s.allSatisfy { $0.isASCII && !$0.isNumber } }
        func isCJK(_ s: String) -> Bool { s.contains { $0.unicodeScalars.contains { (0x4E00...0x9FFF).contains($0.value) } } }
        var score = 0
        for i in 0..<lines.count {
            let line = lines[i]
            let prev = i > 0 ? lines[i - 1] : ""
            let prevColon = prev.hasSuffix("：") || prev.hasSuffix(":")
            let prevBroken = prev.hasSuffix("、") || prev.hasSuffix("约") || prev.hasSuffix("由约")
                || prev.hasSuffix("在") || prev.hasSuffix("使用")
                || prev.contains("降至") || prev.contains("万条") || prev.contains("约 万") || prev.contains("、 、")
            if i > 0 && prevColon && (isDigits(line) || isASCII(line)) { score += 1 }
            if i > 0 && prevBroken && (isDigits(line) || isASCII(line)) { score += 1 }
            if line.contains("、 、") || line.contains("、  、") { score += 1 }
            // 纯 ASCII 技术栈行 + 相邻中文行（同一段被打断）
            if isASCII(line), line.contains(" "), isCJK(prev) || (i + 1 < lines.count && isCJK(lines[i + 1])) { score += 1 }
        }
        return score >= 2
    }

    /// 仅做换行/行尾空格清理，不改写字符内容。
    private static func normalize(_ text: String) -> String {
        text.components(separatedBy: .newlines)
            .map { $0.replacingOccurrences(of: "\u{00a0}", with: " ").trimmingCharacters(in: .whitespaces) }
            .joined(separator: "\n")
    }
}
