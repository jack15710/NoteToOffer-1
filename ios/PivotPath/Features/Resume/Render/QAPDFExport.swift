// QAPDFExport.swift — DEBUG-only：验证中文 PDF 渲染链路（不进生产逻辑）。
#if DEBUG
import Foundation

enum QAPDFExport {
    static func renderIfRequested() {
        guard ProcessInfo.processInfo.environment["PP_QA_ZH_PDF"] == "1" else { return }
        guard let tokens = TemplateTokens.load(),
              let spec = TemplateSpec.loadAll().first(where: { $0.id == "t01" }) else { return }
        let attrs = TemplateAttrs.resolved(spec: spec, override: nil, lastUsed: nil)
        let content = ResumeContent(
            name: "陈晨",
            headline: "后端工程师",
            contact: ResumeContent.Contact(email: "chen@example.com", phone: "", location: "杭州"),
            summary: "后端工程师，专注对账与数据校验服务开发，具备 Go、SQL、Redis、Kubernetes 技术背景。",
            skills: ["Go", "SQL", "Redis", "Kubernetes"],
            experience: [ResumeContent.Experience(company: "某某公司", org: nil, title: "软件工程师", location: "杭州", dates: "2022.06 — 至今", bullets: ["负责对账服务，日均处理 5 万条，失败率从 2% 降到 0.5%。", "设计自动化校验流程，减少人工复核 30%。"])],
            education: [ResumeContent.Education(school: "某大学", degree: "计算机科学 本科", dates: "2018 — 2022", detail: nil, details: nil)],
            certifications: nil, languages: nil, custom_sections: nil, course_suggestion: nil
        )
        let data = ResumePDFRenderer(spec: spec, tokens: tokens, attrs: attrs, content: content).renderPDFData()
        let dir = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
        let url = dir.appendingPathComponent("qa-zh.pdf")
        try? data.write(to: url)
        print("[QA] Chinese PDF written: \(url.path) bytes=\(data.count)")
    }
}
#endif
