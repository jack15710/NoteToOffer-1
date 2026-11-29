// ResumeTextParser.swift — v5.1.7：把纯文本简历解析成结构化 ResumeContent。
// 目的：模板引擎按 summary/skills/experience/projects/education 排，而不是整段 blob。
// 规则保守：只认标准节标题 + 空行/日期分块；解析不了的内容保留为项目/经历 bullet，不丢。
import Foundation

enum ResumeTextParser {
    static func parse(_ raw: String) -> ResumeContent {
        let lines = raw.components(separatedBy: .newlines).map { $0.trimmingCharacters(in: .whitespaces) }
        var prefix: [String] = []
        var sections: [(key: String, lines: [String])] = []
        var curKey: String?
        var curLines: [String] = []

        func flush() {
            if let k = curKey { sections.append((k, curLines)) }
            curKey = nil; curLines = []
        }

        for line in lines {
            if line.isEmpty {
                if curKey != nil { curLines.append("") }
                continue
            }
            if let key = headingKey(line) {
                flush()
                curKey = key
            } else if curKey != nil {
                curLines.append(line)
            } else if prefix.count < 6 {
                prefix.append(line)
            } else {
                // 没有标题的长文本：保留为 summary 的续行
                prefix.append(line)
            }
        }
        flush()

        var c = ResumeContent(name: nil, headline: nil, contact: nil, summary: nil,
                              skills: nil, experience: nil, projects: nil, education: nil,
                              certifications: nil, languages: nil, custom_sections: nil,
                              course_suggestion: nil)
        if sections.isEmpty {
            if let first = prefix.first, first.count <= 40, !first.contains("方向探索") {
                c.name = first
                c.headline = prefix.dropFirst().first
                c.summary = prefix.dropFirst(2).joined(separator: " ")
            } else {
                c.summary = prefix.joined(separator: " ")
            }
            return c
        }

        // 标题前的短行 = 姓名/标题
        if let first = prefix.first, first.count <= 40, !first.contains("方向探索") {
            c.name = first
            c.headline = prefix.dropFirst().first
        } else if !prefix.isEmpty {
            c.summary = prefix.joined(separator: " ")
        }

        for (key, body) in sections {
            let nonEmpty = body.filter { !$0.isEmpty }
            switch key {
            case "summary":
                c.summary = nonEmpty.joined(separator: " ")
            case "skills":
                c.skills = splitSkills(nonEmpty)
            case "experience":
                c.experience = blocks(body).map { b in
                    let head = b.first ?? ""
                    let rest = Array(b.dropFirst()).map(stripBullet).filter { !$0.isEmpty }
                    return ResumeContent.Experience(company: nil, org: nil, title: cleanHead(head), location: nil,
                                                    dates: dates(in: head), bullets: rest)
                }.filter { $0.title != nil || !($0.bullets ?? []).isEmpty }
            case "projects":
                c.projects = blocks(body).map { b in
                    let head = b.first ?? ""
                    let rest = Array(b.dropFirst()).map(stripBullet).filter { !$0.isEmpty }
                    return ResumeContent.Project(name: cleanHead(head), detail: rest.joined(separator: " "), dates: dates(in: head))
                }.filter { $0.name != nil || !($0.detail ?? "").isEmpty }
            case "education":
                c.education = blocks(body).map { b in
                    parseEducation(b)
                }.filter { $0.school != nil || $0.degree != nil }
            case "certifications":
                c.certifications = nonEmpty.map(stripBullet).filter { !$0.isEmpty }
            case "languages":
                c.languages = nonEmpty.map(stripBullet).filter { !$0.isEmpty }
            default:
                break
            }
        }
        return c
    }

    private static func headingKey(_ line: String) -> String? {
        var s = line.lowercased()
        s = s.replacingOccurrences(of: "：", with: "").replacingOccurrences(of: ":", with: "")
        s = s.replacingOccurrences(of: "#", with: "").trimmingCharacters(in: .whitespaces)
        s = s.replacingOccurrences(of: " ", with: "")
        let map: [String: String] = [
            "个人简介":"summary","个人概述":"summary","职业概述":"summary","职业摘要":"summary","简介":"summary","总结":"summary","summary":"summary","profile":"summary","objective":"summary","about":"summary",
            "技能":"skills","核心技能":"skills","专业技能":"skills","技能清单":"skills","skills":"skills","technicalskills":"skills","corecompetencies":"skills",
            "工作经历":"experience","工作经验":"experience","职业经历":"experience","工作履历":"experience","experience":"experience","workexperience":"experience","professionalexperience":"experience","employment":"experience",
            "项目经历":"projects","项目经验":"projects","项目":"projects","projects":"projects","projectexperience":"projects",
            "教育经历":"education","教育背景":"education","学历":"education","education":"education",
            "证书":"certifications","资质":"certifications","认证":"certifications","certifications":"certifications","certificates":"certifications",
            "语言":"languages","languages":"languages"
        ]
        return map[s]
    }

    private static func splitSkills(_ lines: [String]) -> [String] {
        let joined = lines.joined(separator: "、")
        let parts = joined.split(whereSeparator: { "、,，/|·•；;".contains($0) })
            .map { stripBullet(String($0)).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        return parts.isEmpty ? lines.map(stripBullet) : parts
    }

    private static func blocks(_ lines: [String]) -> [[String]] {
        var out: [[String]] = []
        var cur: [String] = []
        for l in lines {
            if l.isEmpty {
                if !cur.isEmpty { out.append(cur); cur = [] }
            } else { cur.append(l) }
        }
        if !cur.isEmpty { out.append(cur) }
        return out
    }

    private static func stripBullet(_ s: String) -> String {
        var t = s.trimmingCharacters(in: .whitespaces)
        for p in ["- ", "• ", "* ", "· ", "– ", "— "] where t.hasPrefix(p) {
            t = String(t.dropFirst(p.count)); break
        }
        return t.trimmingCharacters(in: .whitespaces)
    }

    private static func cleanHead(_ s: String) -> String? {
        let t = stripBullet(s)
        return t.isEmpty ? nil : t
    }

    private static func dates(in s: String) -> String? {
        let pattern = #"((19|20)\d{2}\s*[-–—]\s*((19|20)\d{2}|至今|present|now)|(19|20)\d{2}\s*[–—]\s*(至今|present|now)|(至今|present))"#
        guard let re = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]) else { return nil }
        let ns = s as NSString
        guard let m = re.firstMatch(in: s, range: NSRange(location: 0, length: ns.length)) else { return nil }
        return ns.substring(with: m.range)
    }
    // 教育详情：GPA / 相关课程 / 荣誉必须从正文读进 details（不是只塞 detail）
    private static func parseEducation(_ block: [String]) -> ResumeContent.Education {
        let head = block.first ?? ""
        var rest = Array(block.dropFirst()).map(stripBullet).filter { !$0.isEmpty }
        var gpa: String?
        var courses: [String] = []
        var honors: [String] = []
        var consumed = Set<Int>()
        for (i, line) in rest.enumerated() {
            let low = line.lowercased()
            if low.contains("gpa") {
                gpa = firstMatch(line, pattern: #"GPA\s*[:：]?\s*([0-9.]+(?:\s*/\s*[0-9.]+)?)"#)
                consumed.insert(i)
            } else if low.contains("coursework") || low.contains("courses") || line.contains("课程") {
                courses = splitList(afterColon(line))
                consumed.insert(i)
            } else if low.contains("honor") || low.contains("award") || line.contains("荣誉") || line.contains("获奖") {
                honors = splitList(afterColon(line))
                consumed.insert(i)
            }
        }
        let remaining = rest.enumerated().filter { !consumed.contains($0.offset) }.map { $0.element }
        let degree = remaining.first
        let detail = remaining.dropFirst().joined(separator: " ")
        let details: ResumeContent.EducationDetail? = (gpa != nil || !courses.isEmpty || !honors.isEmpty)
            ? .init(gpa: gpa, relevant_coursework: courses.isEmpty ? nil : courses, honors: honors.isEmpty ? nil : honors)
            : nil
        return .init(school: cleanHead(head), degree: degree, dates: dates(in: head), detail: detail, details: details)
    }
    private static func afterColon(_ s: String) -> String {
        if let r = s.range(of: ":") { return String(s[r.upperBound...]).trimmingCharacters(in: .whitespaces) }
        if let r = s.range(of: "：") { return String(s[r.upperBound...]).trimmingCharacters(in: .whitespaces) }
        return s
    }
    private static func splitList(_ s: String) -> [String] {
        s.split(whereSeparator: { ",，、;；/•·".contains($0) })
            .map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
    private static func firstMatch(_ s: String, pattern: String) -> String? {
        guard let re = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]) else { return nil }
        let ns = s as NSString
        guard let m = re.firstMatch(in: s, range: NSRange(location: 0, length: ns.length)), m.numberOfRanges > 1 else { return nil }
        let v = ns.substring(with: m.range(at: 1)).trimmingCharacters(in: .whitespaces)
        return v.isEmpty ? nil : v
    }

    /// 交付前兜底：模型常把 GPA/Coursework/Honors 塞在 education.detail 一行。
    /// 这里确定性拆到 details，并删掉重复文本，保证渲染/导出不重复、不丢。
    static func enrichEducation(_ c: ResumeContent) -> ResumeContent {
        var out = c
        out.education = c.education?.map { e in
            var e = e
            guard e.details == nil, let detail = e.detail, !detail.isEmpty else { return e }
            let gpa = firstMatch(detail, pattern: #"GPA\s*[:：]?\s*([0-9.]+(?:\s*/\s*[0-9.]+)?)"#)
            let cw = section(detail, labels: ["Relevant Coursework", "Coursework", "Courses", "相关课程", "课程"])
            let hn = section(detail, labels: ["Honors", "Honours", "Awards", "荣誉", "获奖"])
            let courses = splitList(cw)
            let honors = splitList(hn)
            guard gpa != nil || !courses.isEmpty || !honors.isEmpty else { return e }
            e.details = .init(gpa: gpa, relevant_coursework: courses.isEmpty ? nil : courses, honors: honors.isEmpty ? nil : honors)
            // 只保留 details 之前的剩余描述（通常为空；有 thesis/方向等则保留）
            var cut = detail
            for label in ["GPA", "Relevant Coursework", "Coursework", "Courses", "Honors", "Honours", "Awards", "相关课程", "课程", "荣誉", "获奖"] {
                if let r = cut.range(of: label, options: [.caseInsensitive]) { cut = String(cut[..<r.lowerBound]) }
            }
            e.detail = cut.trimmingCharacters(in: .whitespacesAndNewlines.union(.punctuationCharacters))
            return e
        }
        return out
    }
    private static func section(_ text: String, labels: [String]) -> String {
        let low = text.lowercased()
        for label in labels {
            if let r = low.range(of: label.lowercased()) {
                var s = String(text[r.upperBound...])
                s = s.trimmingCharacters(in: CharacterSet(charactersIn: " :："))
                for next in ["Honors", "Honours", "Awards", "相关课程", "课程", "荣誉", "获奖"] {
                    if let nr = s.range(of: next, options: [.caseInsensitive]) { s = String(s[..<nr.lowerBound]) }
                }
                return s.trimmingCharacters(in: .whitespacesAndNewlines.union(.punctuationCharacters))
            }
        }
        return ""
    }

}
