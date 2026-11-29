// StudentResumeExport.swift — 学生简历导出：把学生数据映射到既有 ResumeContent，
// 复用 20 套 ATS 模板引擎（ResumeRenderer / DocxWriter）产 PDF / DOCX（真文本层）。
//
// 为什么独立成文件：StudentResumeView 只负责表单；渲染/映射在这里，M0 之后接「模板选择器」时只改这里。
import Foundation

/// 导出输入（与 StudentResumeView 的表单状态一一对应；不依赖视图类型）。
struct StudentResumeExportInput {
    var name: String
    var school: String
    var degree: String
    var major: String
    var gradDate: String
    var location: String
    var gpa: String
    var majorGPA: String
    var showGPA: Bool
    var courses: [String]
    var honors: [String]
    var activities: [StudentResumeActivity]
}

enum StudentResumeExport {

    /// 组装 ResumeContent（教育在前；Activities 走 custom_sections dated_entries；无 experience 合法）。
    static func content(_ input: StudentResumeExportInput) -> ResumeContent {
        var c = ResumeContent()
        c.name = input.name.isEmpty ? nil : input.name
        let degreeMajor = [input.degree, input.major].filter { !$0.isEmpty }.joined(separator: " · ")
        c.headline = degreeMajor.isEmpty ? nil : degreeMajor
        // 逐字段赋值（memberwise init 参数顺序随模型演进，避免踩坑）
        c.contact = contact(input)

        // 教育（含 GPA 双字段/课程/荣誉）
        var details = ResumeContent.EducationDetail()
        if input.showGPA {
            var gpaLine: String? = nil
            if !input.gpa.isEmpty { gpaLine = "GPA \(input.gpa)" }
            if !input.majorGPA.isEmpty {
                let m = "Major GPA \(input.majorGPA)"
                gpaLine = gpaLine == nil ? m : gpaLine! + " · " + m
            }
            details.gpa = gpaLine
        }
        details.relevant_coursework = input.courses.isEmpty ? nil : input.courses
        details.honors = input.honors.isEmpty ? nil : input.honors
        var edu = ResumeContent.Education()
        edu.school = input.school.isEmpty ? nil : input.school
        edu.degree = degreeMajor.isEmpty ? nil : degreeMajor
        edu.dates = input.gradDate.isEmpty ? nil : input.gradDate
        edu.details = details
        c.education = [edu]

        // Activities & Leadership → 自定义 dated_entries 节（模板引擎原生支持）
        let items: [ResumeContent.CustomItem] = input.activities
            .filter { !($0.organization.isEmpty && $0.role.isEmpty && $0.impact.isEmpty) }
            .map { a in
                var it = ResumeContent.CustomItem()
                it.org = a.organization.isEmpty ? nil : a.organization
                it.title = a.role.isEmpty ? nil : a.role
                it.dates = a.dates.isEmpty ? nil : a.dates
                it.bullets = a.impact.isEmpty ? nil : [a.impact]
                return it
            }
        if !items.isEmpty {
            var sec = ResumeContent.CustomSection(id: "activities", title: "Activities & Leadership",
                                                 kind: "dated_entries", items: items, text: nil)
            sec.items = items
            c.custom_sections = [sec]
        }
        return c
    }

    private static func contact(_ input: StudentResumeExportInput) -> ResumeContent.Contact {
        var ct = ResumeContent.Contact()
        ct.name = input.name.isEmpty ? nil : input.name
        ct.location = input.location.isEmpty ? nil : input.location
        return ct
    }

    /// 选模板：优先 templates.json 里的 student 家族 A 档单栏；否则第一个 A 档单栏。
    static func template() -> (TemplateSpec, TemplateTokens, TemplateAttrs)? {
        let all = TemplateSpec.loadAll()
        guard let tokens = TemplateTokens.load(), !all.isEmpty else { return nil }
        let spec = all.first { $0.family == "student" && $0.tier == "A" && $0.layout.type == "single" }
            ?? all.first { $0.tier == "A" && $0.layout.type == "single" }
            ?? all[0]
        let attrs = TemplateAttrs.resolved(spec: spec, override: nil, lastUsed: TemplateAttrs.loadLastUsed())
        return (spec, tokens, attrs)
    }

    /// PDF（ATS 文本层，复用 ResumeRenderer）。
    static func pdf(_ input: StudentResumeExportInput) -> Data? {
        guard let (spec, tokens, attrs) = template() else { return nil }
        let content = content(input)
        return ResumePDFRenderer(spec: spec, tokens: tokens, attrs: attrs, content: content).renderPDFData()
    }

    /// DOCX（复用 DocxWriter）。
    static func docx(_ input: StudentResumeExportInput) -> Data? {
        guard let (spec, tokens, attrs) = template() else { return nil }
        let content = content(input)
        return DocxWriter(spec: spec, tokens: tokens, attrs: attrs, content: content).write()
    }

    /// 写临时文件供 ShareLink。
    static func tempFile(_ data: Data, name: String) -> URL? {
        let dir = FileManager.default.temporaryDirectory
        let url = dir.appendingPathComponent(name)
        do {
            try data.write(to: url, options: .atomic)
            return url
        } catch {
            return nil
        }
    }
}
