// DocxWriter.swift — v5.0 W8-02（FR-50-94）：DOCX（OOXML）写入器。
// 契约（TEMPLATES-README §5 总则）：A 级映射 Word 标准样式；B 级双栏=无边框表格（Word 双栏
// 简历通行做法）；装饰按降级映射表近似；所有降级**保序保语义**（节顺序/标题词/bullet 结构不变）；
// 禁止文本框/艺术字/图片化文字。zip 容器 = 无压缩 STORED 条目（OOXML 读取器兼容）。
import Foundation

final class DocxWriter {
    let spec: TemplateSpec
    let tokens: TemplateTokens
    let attrs: TemplateAttrs
    let content: ResumeContent

    init(spec: TemplateSpec, tokens: TemplateTokens, attrs: TemplateAttrs, content: ResumeContent) {
        self.spec = spec; self.tokens = tokens; self.attrs = attrs; self.content = content
    }

    private var theme: TemplateTokens.Theme { tokens.themes[attrs.theme] ?? tokens.themes.values.first! }
    private var isCJK: Bool {
        let probe = content.summary ?? content.skills?.first ?? ""
        return probe.unicodeScalars.contains { $0.value >= 0x4e00 && $0.value <= 0x9fff }
    }
    // 标准标题词（与 PDF 引擎同表——契约 §2.2）
    private func title(for key: String) -> String {
        let en = ["summary": "Summary", "skills": "Skills", "experience": "Experience", "projects": "Projects",
                  "education": "Education", "certifications": "Certifications", "languages": "Languages"]
        let cn = ["summary": "个人简介", "skills": "技能", "experience": "工作经历", "projects": "项目",
                  "education": "教育经历", "certifications": "证书", "languages": "语言"]
        return (isCJK ? cn : en)[key] ?? key.capitalized
    }
    private func has(_ s: String?) -> Bool { !(s ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    // MARK: 生成 .docx（zip 容器）
    func write() -> Data {
        let files: [(String, String)] = [
            ("[Content_Types].xml", contentTypesXML),
            ("_rels/.rels", rootRelsXML),
            ("word/document.xml", documentXML),
            ("word/styles.xml", stylesXML),
        ]
        var zip = ZipBuilder()
        for (name, xml) in files { zip.add(name: name, data: Data(xml.utf8)) }
        return zip.finish()
    }

    // MARK: document.xml（B 级双栏 = 无边框表格；全部降级保序保语义）
    private var documentXML: String {
        var p: [String] = []
        let band = spec.layout.header == "band"
        let sidebarFill = spec.decor.contains("sidebar_fill")
        let twoCol = spec.layout.type == "two_col"

        // 头部
        if band { // header_band 降级：单格无边框表格 + primary 底纹白字
            p.append(shadedCell(paragraphs: [
                titleP(content.name ?? "", style: "Title", color: "FFFFFF", align: "center"),
                has(content.headline) ? textP(content.headline!, style: "Subtitle", color: "FFFFFF") : "",
            ].filter { !$0.isEmpty }.joined(), fillHex: hexNoHash(theme.primary)))
        } else {
            let align = spec.layout.header == "left" || spec.layout.header == "side_band" ? "left" : "center"
            p.append(titleP(content.name ?? "", style: "Title", color: hexNoHash(theme.primary), align: align))
            if has(content.headline) { p.append(textP(content.headline!, style: "Subtitle", align: align)) }
        }
        // 联系方式缺失段整段跳过（禁 N/A）
        var ct: [String] = []
        if has(content.contact?.email) { ct.append(content.contact!.email!) }
        if has(content.contact?.phone) { ct.append(content.contact!.phone!) }
        if has(content.contact?.location) { ct.append(content.contact!.location!) }
        if let ls = content.contact?.links { ct.append(contentsOf: ls.filter(has)) }
        if !ct.isEmpty { p.append(textP(ct.joined(separator: "  ·  "), style: "Contact")) }
        if spec.decor.contains("double_rules") { p.append(doubleRuleP()) }

        // 节序列（order 权威 + custom_sections 插位 education 后 certifications 前）
        var secs: [(String, String)] = [] // (key, xml)
        if has(content.summary) { secs.append(("summary", textP(content.summary!))) }
        if let sk = content.skills, !sk.isEmpty {
            if spec.decor.contains("dot_skills") { secs.append(("skills", textP(sk.joined(separator: "  ·  ")))) }
            else if spec.decor.contains("skill_bars") { secs.append(("skills", sk.map { textP($0 + "  " + String(repeating: "●", count: 4) + "○") }.joined())) } // skill_bars 降级：●●●●○
            else { secs.append(("skills", sk.map { bulletP($0) }.joined())) }
        }
        if let ex = content.experience, !ex.isEmpty { secs.append(("experience", entriesXML(ex.map(Self.e)))) }
        if let ed = content.education, !ed.isEmpty {
            var xml = ""
            for e in ed {
                let head = [e.school, e.degree].compactMap { $0 }.filter { has($0) }.joined(separator: " — ")
                var bullets: [String] = []
                if has(e.detail) { bullets.append(e.detail!) }
                if let d = e.details {
                    if has(d.gpa) { bullets.append("GPA: " + d.gpa!) }
                    if let cw = d.relevant_coursework, !cw.isEmpty { bullets.append("Coursework: " + cw.joined(separator: " · ")) }
                    if let hn = d.honors, !hn.isEmpty { bullets.append("Honors: " + hn.joined(separator: " · ")) }
                }
                xml += entryP(head: head, dates: e.dates, bullets: bullets, timeline: spec.decor.contains("timeline_dots"))
            }
            secs.append(("education", xml))
        }
        for cs in content.custom_sections ?? [] {
            var xml = ""
            switch cs.kind {
            case "blob": xml = has(cs.text) ? textP(cs.text!) : ""
            case "list": xml = (cs.items ?? []).compactMap { $0.value ?? $0.title }.map { bulletP($0) }.joined()
            case "chips": xml = textP((cs.items ?? []).compactMap { $0.value ?? $0.title }.joined(separator: "  ·  "))
            case "dated_entries":
                let entries = (cs.items ?? []).map { ResumeContent.Experience(company: $0.org, org: $0.org, title: $0.title, location: $0.location, dates: $0.dates, bullets: $0.bullets) }
                xml = entriesXML(entries.map(Self.e))
            default: xml = has(cs.text) ? textP(cs.text!) : ""
            }
            if !xml.isEmpty { secs.append(("cs_" + cs.title, xml)) }
        }
        if let pj = content.projects, !pj.isEmpty {
            var xml = ""
            for j in pj {
                let bullets = has(j.detail) ? [j.detail!] : []
                xml += entryP(head: j.name ?? "", dates: j.dates, bullets: bullets, timeline: false)
            }
            secs.append(("projects", xml))
        }
        if let c = content.certifications, !c.isEmpty { secs.append(("certifications", c.map { bulletP($0) }.joined())) }
        if let l = content.languages, !l.isEmpty { secs.append(("languages", textP(l.joined(separator: "  ·  ")))) }

        // order 排序 + custom 插位
        var ordered: [(String, String)] = []
        for key in spec.layout.order ?? [] {
            if let idx = secs.firstIndex(where: { $0.0 == key }) { ordered.append(secs.remove(at: idx)) }
        }
        for s in secs {
            if s.0.hasPrefix("cs_"), let ci = ordered.firstIndex(where: { $0.0 == "certifications" }) { ordered.insert(s, at: ci) }
            else { ordered.append(s) }
        }

        // 双栏：无边框两格表格（main | side；side 按 layout.side 分配，重节强制主栏）
        if twoCol {
            let sideKeys = Set(spec.layout.side ?? [])
            let side = ordered.filter { sideKeys.contains($0.0) }
            let main = ordered.filter { !sideKeys.contains($0.0) }
            func body(_ list: [(String, String)]) -> String {
                list.map { k, xml in sectionXML(key: k, body: xml) }.joined()
            }
            p.append("<w:tbl><w:tblPr><w:tblBorders>" + borders(none: true) + "</w:tblBorders><w:tblW w:w=\"5000\" w:type=\"pct\"/></w:tblPr><w:tr>" +
                "<w:tc><w:tcPr><w:tcW w:w=\"\(Int((spec.layout.main_ratio ?? 0.62) * 5000))\" w:type=\"pct\"/></w:tcPr>" + body(main) + "</w:tc>" +
                (sidebarFill
                    ? "<w:tc><w:tcPr><w:tcW w:w=\"\(5000 - Int((spec.layout.main_ratio ?? 0.62) * 5000))\" w:type=\"pct\"/><w:shd w:val=\"clear\" w:fill=\"\(hexNoHash(theme.primary))\"/></w:tcPr>" + body(side) + "</w:tc>"
                    : "<w:tc><w:tcPr><w:tcW w:w=\"\(5000 - Int((spec.layout.main_ratio ?? 0.62) * 5000))\" w:type=\"pct\"/>" + borders(none: true, cell: true) + "</w:tcPr>" + body(side) + "</w:tc>") +
                "</w:tr></w:tbl>")
        } else {
            p.append(contentsOf: ordered.map { sectionXML(key: $0.0, body: $0.1) })
        }
        return docWrap(p.joined())
    }

    private static func e(_ x: ResumeContent.Experience) -> (String, String?, String?, [String]) {
        let org = x.company ?? x.org ?? ""
        let head = x.title == nil ? org : (org.isEmpty ? x.title! : org + " — " + x.title!)
        return (head, x.title == nil ? nil : org, x.dates, x.bullets ?? [])
    }

    private func entriesXML(_ entries: [(String, String?, String?, [String])]) -> String {
        entries.map { entryP(head: $0.0, dates: $0.2, bullets: $0.3, timeline: spec.decor.contains("timeline_dots")) }.joined()
    }

    // section_cards 降级：单格无边框表格 + 8% 底纹（保序保语义）
    private func sectionXML(key: String, body: String) -> String {
        var title = key.hasPrefix("cs_") ? String(key.dropFirst(3)) : title(for: key)
        if spec.decor.contains("caps_rules") && !isCJK { title = title.uppercased() }
        let h = "<w:p><w:pPr><w:pStyle w:val=\"Heading2\"/>\(spec.decor.contains("caps_rules") || spec.decor.contains("grid_rules") || spec.decor.contains("section_rules") ? bottomBorder() : "")</w:pPr>\(run(title, color: hexNoHash(theme.primary)))</w:p>"
        if spec.decor.contains("section_cards") {
            let fill = hexNoHash(theme.rule)
            return "<w:tbl><w:tblPr><w:tblBorders>" + borders(none: true) + "</w:tblBorders></w:tblPr><w:tr><w:tc><w:tcPr><w:shd w:val=\"clear\" w:fill=\"\(fill)\"/></w:tcPr>\(h)\(body)</w:tc></w:tr></w:tbl>"
        }
        return h + body
    }

    private func entryP(head: String, dates: String?, bullets: [String], timeline: Bool) -> String {
        var xml = ""
        if timeline, has(dates) {
            // timeline_dots 降级：日期右对齐缩进列表（保序保语义）
            xml += "<w:p><w:pPr><w:tabs><w:tab w:val=\"right\" w:pos=\"9000\"/></w:tabs></w:pPr>\(boldRun(head))\(tabRun())\(run(dates!, color: "666666"))</w:p>"
        } else {
            var h = "<w:p><w:pPr><w:pStyle w:val=\"Heading3\"/></w:pPr>\(boldRun(head))"
            if has(dates) { h += tabRun() + run(dates!, color: "666666") }
            xml += h + "</w:p>"
        }
        xml += bullets.map { bulletP($0) }.joined()
        return xml
    }

    // MARK: XML 片段工具
    private func esc(_ s: String) -> String {
        s.replacingOccurrences(of: "&", with: "&amp;")
            .replacingOccurrences(of: "<", with: "&lt;").replacingOccurrences(of: ">", with: "&gt;")
    }
    private func run(_ t: String, color: String? = nil, bold: Bool = false, size: Int? = nil) -> String {
        var rpr = ""
        if bold { rpr += "<w:b/>" }
        if let c = color { rpr += "<w:color w:val=\"\(c)\"/>" }
        if let s = size { rpr += "<w:sz w:val=\"\(s * 2)\"/>" }
        return "<w:r>\(rpr.isEmpty ? "" : "<w:rPr>\(rpr)</w:rPr>")<w:t xml:space=\"preserve\">\(esc(t))</w:t></w:r>"
    }
    private func boldRun(_ t: String) -> String { run(t, bold: true) }
    private func tabRun() -> String { "<w:r><w:tab/></w:r>" }
    private func textP(_ t: String, style: String? = nil, color: String? = nil, align: String? = nil) -> String {
        var ppr = ""
        if let s = style { ppr += "<w:pStyle w:val=\"\(s)\"/>" }
        if let a = align { ppr += "<w:jc w:val=\"\(a)\"/>" }
        return "<w:p>\(ppr.isEmpty ? "" : "<w:pPr>\(ppr)</w:pPr>")\(run(t, color: color))</w:p>"
    }
    private func bulletP(_ t: String) -> String {
        "<w:p><w:pPr><w:ind w:left=\"240\"/><w:numPr><w:ilvl w:val=\"0\"/><w:numId w:val=\"1\"/></w:numPr></w:pPr>\(run(t))</w:p>"
    }
    private func titleP(_ t: String, style: String, color: String?, align: String) -> String {
        var ppr = "<w:pStyle w:val=\"\(style)\"/><w:jc w:val=\"\(align)\"/>"
        _ = ppr
        return "<w:p><w:pPr>\(ppr)</w:pPr>\(run(t, color: color))</w:p>"
    }
    private func shadedCell(paragraphs: String, fillHex: String) -> String {
        "<w:tbl><w:tblPr><w:tblBorders>\(borders(none: true))</w:tblBorders></w:tblPr><w:tr><w:tc><w:tcPr><w:shd w:val=\"clear\" w:fill=\"\(fillHex)\"/></w:tcPr>\(paragraphs)</w:tc></w:tr></w:tbl>"
    }
    private func bottomBorder() -> String {
        "<w:pBdr><w:bottom w:val=\"single\" w:sz=\"6\" w:space=\"1\" w:color=\"auto\"/></w:pBdr>"
    }
    private func doubleRuleP() -> String {
        "<w:p><w:pPr><w:pBdr><w:top w:val=\"thick\" w:sz=\"18\" w:space=\"1\" w:color=\"\(hexNoHash(theme.primary))\"/><w:bottom w:val=\"single\" w:sz=\"6\" w:space=\"1\" w:color=\"\(hexNoHash(theme.primary))\"/></w:pBdr></w:pPr></w:p>"
    }
    private func borders(none: Bool, cell: Bool = false) -> String {
        let sides = cell ? ["top", "left", "bottom", "right", "insideH", "insideV"] : ["top", "left", "bottom", "right"]
        return sides.map { "<w:\($0) w:val=\"none\" w:sz=\"0\" w:space=\"0\"/>" }.joined()
    }
    private func hexNoHash(_ hex: String) -> String { hex.hasPrefix("#") ? String(hex.dropFirst()) : hex }

    private func docWrap(_ body: String) -> String {
        "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<w:document xmlns:w=\"http://schemas.openxmlformats.org/wordprocessingml/2006/main\"><w:body>\(body)<w:sectPr><w:pgSz w:w=\"11906\" w:h=\"16838\"/><w:pgMar w:top=\"1080\" w:right=\"1080\" w:bottom=\"1080\" w:left=\"1080\"/></w:sectPr></w:body></w:document>"
    }

    // MARK: styles.xml（A 级 Word 标准样式映射）
    private var stylesXML: String {
        let primary = hexNoHash(theme.primary)
        return """
        <?xml version="1.0" encoding="UTF-8" standalone="yes"?>
        <w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
        <w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="21"/></w:rPr></w:rPrDefault></w:docDefaults>
        <w:style w:type="paragraph" w:styleId="Title" w:default="0"><w:name w:val="Title"/><w:pPr><w:spacing w:after="60"/></w:pPr><w:rPr><w:b/><w:sz w:val="\(Int(spec.name_size) * 2)"/><w:color w:val="\(primary)"/></w:rPr></w:style>
        <w:style w:type="paragraph" w:styleId="Subtitle" w:default="0"><w:name w:val="Subtitle"/><w:pPr><w:spacing w:after="40"/></w:pPr><w:rPr><w:sz w:val="23"/></w:rPr></w:style>
        <w:style w:type="paragraph" w:styleId="Heading2" w:default="0"><w:name w:val="heading 2"/><w:pPr><w:spacing w:before="160" w:after="40"/></w:pPr><w:rPr><w:b/><w:color w:val="\(primary)"/><w:sz w:val="24"/></w:rPr></w:style>
        <w:style w:type="paragraph" w:styleId="Heading3" w:default="0"><w:name w:val="heading 3"/><w:pPr><w:spacing w:before="80" w:after="20"/></w:pPr><w:rPr><w:b/><w:sz w:val="22"/></w:rPr></w:style>
        <w:style w:type="paragraph" w:styleId="Contact" w:default="0"><w:name w:val="Contact"/><w:pPr><w:spacing w:after="80"/></w:pPr><w:rPr><w:sz w:val="18"/><w:color w:val="666666"/></w:rPr></w:style>
        <w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:name w:val="Normal"/></w:style>
        </w:styles>
        """
    }
    private var contentTypesXML: String {
        """
        <?xml version="1.0" encoding="UTF-8" standalone="yes"?>
        <Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
        <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
        <Default Extension="xml" ContentType="application/xml"/>
        <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
        <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
        </Types>
        """
    }
    private var rootRelsXML: String {
        """
        <?xml version="1.0" encoding="UTF-8" standalone="yes"?>
        <Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
        </Relationships>
        """
    }
}

// MARK: - 极简 ZIP（STORED 无压缩；OOXML 兼容；零第三方依赖）
final class ZipBuilder {
    private var entries: [(name: String, data: Data, crc: UInt32)] = []

    func add(name: String, data: Data) {
        entries.append((name, data, crc32(data)))
    }

    func finish() -> Data {
        var out = Data()
        var central = Data()
        var offset: UInt32 = 0
        for e in entries {
            let nameBytes = Array(e.name.utf8)
            let localHead: [UInt8] = [0x50, 0x4B, 0x03, 0x04, 20, 0, 0, 0, 0, 0, 0, 0, 0, 0,
                                      UInt8(truncatingIfNeeded: e.crc), UInt8(truncatingIfNeeded: e.crc >> 8),
                                      UInt8(truncatingIfNeeded: e.crc >> 16), UInt8(truncatingIfNeeded: e.crc >> 24),
                                      UInt8(truncatingIfNeeded: e.data.count), UInt8(truncatingIfNeeded: e.data.count >> 8),
                                      UInt8(truncatingIfNeeded: e.data.count >> 16), UInt8(truncatingIfNeeded: e.data.count >> 24),
                                      UInt8(truncatingIfNeeded: e.data.count), UInt8(truncatingIfNeeded: e.data.count >> 8),
                                      UInt8(truncatingIfNeeded: e.data.count >> 16), UInt8(truncatingIfNeeded: e.data.count >> 24),
                                      UInt8(nameBytes.count), 0, 0, 0]
            out.append(contentsOf: localHead)
            out.append(contentsOf: nameBytes.map { UInt8($0) })
            out.append(e.data)

            let cHead: [UInt8] = [0x50, 0x4B, 0x01, 0x02, 20, 0, 20, 0, 0, 0, 0, 0, 0, 0, 0, 0,
                                  UInt8(truncatingIfNeeded: e.crc), UInt8(truncatingIfNeeded: e.crc >> 8),
                                  UInt8(truncatingIfNeeded: e.crc >> 16), UInt8(truncatingIfNeeded: e.crc >> 24),
                                  UInt8(truncatingIfNeeded: e.data.count), UInt8(truncatingIfNeeded: e.data.count >> 8),
                                  UInt8(truncatingIfNeeded: e.data.count >> 16), UInt8(truncatingIfNeeded: e.data.count >> 24),
                                  UInt8(truncatingIfNeeded: e.data.count), UInt8(truncatingIfNeeded: e.data.count >> 8),
                                  UInt8(truncatingIfNeeded: e.data.count >> 16), UInt8(truncatingIfNeeded: e.data.count >> 24),
                                  // name len(2) + extra len(2) + comment len(2) + disk(2) + internal attr(2) + external attr(4)
                                  UInt8(nameBytes.count), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
                                  UInt8(truncatingIfNeeded: offset), UInt8(truncatingIfNeeded: offset >> 8),
                                  UInt8(truncatingIfNeeded: offset >> 16), UInt8(truncatingIfNeeded: offset >> 24)]
            central.append(contentsOf: cHead)
            central.append(contentsOf: nameBytes.map { UInt8($0) })
            offset += UInt32(localHead.count) + UInt32(nameBytes.count) + UInt32(e.data.count)
        }
        let n = UInt16(entries.count)
        let end: [UInt8] = [0x50, 0x4B, 0x05, 0x06, 0, 0, 0, 0,
                            UInt8(truncatingIfNeeded: n), UInt8(truncatingIfNeeded: n >> 8),
                            UInt8(truncatingIfNeeded: n), UInt8(truncatingIfNeeded: n >> 8),
                            UInt8(truncatingIfNeeded: central.count), UInt8(truncatingIfNeeded: central.count >> 8),
                            UInt8(truncatingIfNeeded: central.count >> 16), UInt8(truncatingIfNeeded: central.count >> 24),
                            UInt8(truncatingIfNeeded: offset), UInt8(truncatingIfNeeded: offset >> 8),
                            UInt8(truncatingIfNeeded: offset >> 16), UInt8(truncatingIfNeeded: offset >> 24), 0, 0]
        out.append(central)
        out.append(contentsOf: end)
        return out
    }

    private func crc32(_ data: Data) -> UInt32 {
        var crc: UInt32 = 0xFFFFFFFF
        let table: [UInt32] = (0..<256).map { i -> UInt32 in
            var c = UInt32(i)
            for _ in 0..<8 { c = (c & 1) != 0 ? (0xEDB88320 ^ (c >> 1)) : (c >> 1) }
            return c
        }
        for byte in data { crc = table[Int((crc ^ UInt32(byte)) & 0xFF)] ^ (crc >> 8) }
        return crc ^ 0xFFFFFFFF
    }
}
