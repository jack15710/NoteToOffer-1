// ResumeRenderer.swift — v5.0 W8-01（FR-50-93）：原生排版引擎。
// tokens+spec → Core Text → UIGraphicsPDFRenderer：真文本层（可选中、可被 ATS 解析，禁位图）、
// A4 分页、节标题 keep-with-next（≥2 行尾随）、bullet 不跨页断半行、qa_fields 极端值不溢出。
//
// 单一引擎吃全部模板（契约 §2.4）：layout/decor/tokens 全部数据驱动，引擎零 per-template 分支。
// 扩展节一等公民（FR-50-101）：custom_sections[] 与 education.details 默认插位 education 后、
// certifications 前；dated_entries 与 experience 同装饰；experience 空数组合法（学生档）；
// 联系方式缺失段整段跳过（禁 N/A）。
import UIKit
import CoreText

struct ResolvedStyle {
    let theme: TemplateTokens.Theme
    let pair: TemplateTokens.FontPair
    let density: TemplateTokens.Density
    let baseSize: CGFloat
    let nameSize: CGFloat

    init(spec: TemplateSpec, tokens: TemplateTokens, attrs: TemplateAttrs) {
        theme = tokens.themes[attrs.theme] ?? tokens.themes.values.first!
        pair = tokens.font_pairs[attrs.pair] ?? tokens.font_pairs.values.first!
        density = tokens.density[attrs.density] ?? tokens.density.values.first!
        baseSize = CGFloat(tokens.size_scale_pt.body)
        nameSize = CGFloat(spec.name_size)
    }

    // 颜色（hex 唯一来源 tokens.json）
    func color(_ hex: String) -> UIColor {
        var h = hex.trimmingCharacters(in: .whitespacesAndNewlines)
        if h.hasPrefix("#") { h.removeFirst() }
        guard h.count == 6, let v = UInt64(h, radix: 16) else { return .black }
        return UIColor(red: CGFloat((v >> 16) & 0xFF) / 255,
                       green: CGFloat((v >> 8) & 0xFF) / 255,
                       blue: CGFloat(v & 0xFF) / 255, alpha: 1)
    }
    var primary: UIColor { color(theme.primary) }
    var accent: UIColor { color(theme.accent) }
    var rule: UIColor { color(theme.rule) }
    var text: UIColor { color(theme.text) }
    var muted: UIColor { color(theme.muted) }

    // 字体解析：bundle OFL 优先 → 系统回退；CJK 字符 → PingFang SC（无豆腐保证，FR-50-97）
    static private var bundleFontsRegistered = false
    static func registerBundleFonts() {
        guard !bundleFontsRegistered else { return }
        bundleFontsRegistered = true
        let names = ["Lato-Regular", "Lato-Bold", "Inter-Variable", "SourceSans3-Variable",
                     "EBGaramond-Variable", "Merriweather-Variable",
                     "NotoSansCJKsc-Regular"]
        for n in names {
            // 字体既有 ttf 也有 otf（Noto CJK 是 otf）——只查 ttf 会导致 Noto 永远注册不上
            guard let url = Bundle.main.url(forResource: n, withExtension: "ttf")
                    ?? Bundle.main.url(forResource: n, withExtension: "otf") else {
                print("[font] missing bundle font: \(n)")
                continue
            }
            var err: Unmanaged<CFError>?
            let ok = CTFontManagerRegisterFontsForURL(url as CFURL, .process, &err)
            if !ok {
                print("[font] register failed: \(n) \(String(describing: err?.takeRetainedValue()))")
            }
        }
    }
    private func latin(_ family: String, weight: UIFont.Weight, size: CGFloat) -> UIFont {
        Self.registerBundleFonts()
        // tokens 的 header/body 为族名（"Lato"/"Inter"…）——按族匹配已注册字体
        let postScript: String?
        switch family.lowercased() {
        case "lato": postScript = weight == .bold ? "Lato-Bold" : "Lato-Regular"
        case "inter": postScript = "Inter-Variable"
        case "source sans 3", "sourcesans3": postScript = "SourceSans3-Variable"
        case "eb garamond", "ebgaramond": postScript = "EBGaramond-Variable"
        case "merriweather": postScript = "Merriweather-Variable"
        default: postScript = nil
        }
        if let ps = postScript, let f = UIFont(name: ps, size: size) { return f }
        return UIFont.systemFont(ofSize: size, weight: weight)
    }
    func font(_ isHeader: Bool, weight: UIFont.Weight, size: CGFloat, text: String) -> UIFont {
        Self.registerBundleFonts()
        let hasCJK = text.unicodeScalars.contains { $0.value >= 0x4e00 && $0.value <= 0x9fff }
        if hasCJK {
            // v9.15.2：使用裁剪过康熙部首/兼容区 cmap 的 Noto CJK（见 Resources/Fonts 说明）。
            // 原字体会把 人/工/高/网 与部首合并，子集 ToUnicode 反向选到 ⼈/⼯/⾼/⽹；
            // 删除部首码位后反向唯一，PDF 文本层保持标准汉字。
            if let f = UIFont(name: "NotoSansCJKsc-Regular", size: size) { return f }
            if let f = UIFont(name: "Noto Sans CJK SC", size: size) { return f }
            if let f = UIFont(name: "PingFangSC-Regular", size: size) { return f }
            if let f = UIFont(name: "PingFang SC", size: size) { return f }
        }
        return latin(isHeader ? pair.header : pair.body, weight: weight, size: size)
    }
}

// MARK: - 渲染条目（内容 → 与模板无关的中间表示）

private enum RenderBlock {
    case heading(String)                    // 节标题（keep-with-next 锚）
    case entry(head: String, sub: String?, dates: String?, bullets: [String], dated: Bool)
    case paragraph(String, CGFloat, Bool)
    case bulletList([String], CGFloat)
    case chips([String], CGFloat)
    case skillBars([String], CGFloat)  // skill_bars 装饰（无等级数据 → 视觉条 + 名称）
    case contactLine(String)
    case rule
}

final class ResumePDFRenderer {
    let spec: TemplateSpec
    let style: ResolvedStyle
    let content: ResumeContent
    private let pageSize = CGSize(width: 595.27, height: 841.89) // A4 pt
    private var margin: CGFloat { CGFloat(style.density.margin_pt) }
    private var lineHeight: CGFloat { CGFloat(style.density.line_height) }
    private var sectionGap: CGFloat { CGFloat(style.density.section_gap_pt) }
    private func has(_ s: String?) -> Bool { !(s ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    init(spec: TemplateSpec, tokens: TemplateTokens, attrs: TemplateAttrs, content: ResumeContent) {
        self.spec = spec
        self.style = ResolvedStyle(spec: spec, tokens: tokens, attrs: attrs)
        self.content = content
    }

    // MARK: 标准标题词（ATS 词典；中文版通行标题——契约 §2.2）
    private static let titlesEN = ["summary": "Summary", "skills": "Skills", "experience": "Experience",
                                   "projects": "Projects", "education": "Education", "certifications": "Certifications",
                                   "languages": "Languages"]
    private static let titlesCN = ["summary": "个人简介", "skills": "技能", "experience": "工作经历",
                                   "projects": "项目", "education": "教育经历", "certifications": "证书",
                                   "languages": "语言"]
    private var isCJK: Bool {
        let probe = content.summary ?? content.skills?.first ?? content.experience?.first?.bullets?.first ?? (content.name ?? "")
        return probe.unicodeScalars.contains { $0.value >= 0x4e00 && $0.value <= 0x9fff }
    }
    private func title(for key: String) -> String {
        let map = isCJK ? Self.titlesCN : Self.titlesEN
        return map[key] ?? key.capitalized
    }

    // MARK: 节序列（含扩展节默认插位：education 之后、certifications 之前——FR-50-101）
    private struct FlowSection { let key: String; let blocks: [RenderBlock]; let lane: String } // lane: main|side|auto
    private func sections() -> [FlowSection] {
        var out: [FlowSection] = []
        func add(_ key: String, _ blocks: [RenderBlock]) { out.append(FlowSection(key: key, blocks: blocks, lane: "auto")) }

        if has(content.summary) { add("summary", [.paragraph(content.summary!, style.baseSize, false)]) }
        if let sk = content.skills, !sk.isEmpty {
            var b: [RenderBlock] = []
            if spec.decor.contains("skill_bars") { b.append(.skillBars(sk, style.baseSize)) }
            else if spec.decor.contains("dot_skills") { b.append(.chips(sk, style.baseSize)) }
            else { b.append(.bulletList(sk, style.baseSize)) }
            add("skills", b)
        }
        if let ex = content.experience, !ex.isEmpty { add("experience", datedBlocks(ex.map(Self.entryOf))) }
        if let ed = content.education, !ed.isEmpty {
            var b: [RenderBlock] = []
            for e in ed {
                var bullets: [String] = []
                if has(e.detail) { bullets.append(e.detail!) }
                // education.details 子块（FR-50-101：GPA/相关课程/荣誉）
                if let d = e.details {
                    if has(d.gpa) { bullets.append("GPA: " + d.gpa!) }
                    if let cw = d.relevant_coursework, !cw.isEmpty { bullets.append("Coursework: " + cw.joined(separator: " · ")) }
                    if let hn = d.honors, !hn.isEmpty { bullets.append("Honors: " + hn.joined(separator: " · ")) }
                }
                b.append(.entry(head: e.school ?? "", sub: e.degree, dates: e.dates, bullets: bullets, dated: true))
            }
            add("education", b)
        }
        // 扩展节默认插位（education 之后、certifications 之前）；dated_entries 同 experience 装饰
        for cs in content.custom_sections ?? [] {
            var b: [RenderBlock] = []
            switch cs.kind {
            case "blob": if has(cs.text) { b.append(.paragraph(cs.text!, style.baseSize, false)) }
            case "list": b.append(.bulletList((cs.items ?? []).compactMap { $0.value ?? $0.title }, style.baseSize))
            case "chips": b.append(.chips((cs.items ?? []).compactMap { $0.value ?? $0.title }, style.baseSize))
            case "dated_entries":
                let entries = (cs.items ?? []).map { ResumeContent.Experience(company: $0.org, org: $0.org, title: $0.title, location: $0.location, dates: $0.dates, bullets: $0.bullets) }
                b.append(contentsOf: datedBlocks(entries.map(Self.entryOf)))
            default: if has(cs.text) { b.append(.paragraph(cs.text!, style.baseSize, false)) }
            }
            if !b.isEmpty {
                var blks: [RenderBlock] = [.heading(cs.title)]
                blks.append(contentsOf: b)
                out.append(FlowSection(key: "cs_" + cs.title, blocks: blks, lane: "auto"))
            }
        }
        if let pj = content.projects, !pj.isEmpty {
            var b: [RenderBlock] = pj.map { p in
                .entry(head: p.name ?? "", sub: nil, dates: p.dates, bullets: has(p.detail) ? [p.detail!] : [], dated: false)
            }
            if spec.decor.contains("project_cards") { /* 视觉在 draw 层按 entry 处理 */ }
            out.append(FlowSection(key: "projects", blocks: b, lane: "auto"))
        }
        if let c = content.certifications, !c.isEmpty { add("certifications", [.bulletList(c, style.baseSize)]) }
        if let l = content.languages, !l.isEmpty { add("languages", [.chips(l, style.baseSize)]) }

        // 只渲染模板 order 中声明（或有内容）的节：order 是权威序列；未列出的 custom 节保持插位
        var ordered: [FlowSection] = []
        var used = Set<String>()
        for key in spec.layout.order ?? [] {
            if let idx = out.firstIndex(where: { $0.key == key }) { ordered.append(out[idx]); used.insert(key) }
        }
        for s in out where !used.contains(s.key) {
            // custom 节插到 certifications（或末尾）前；核心节照常追加
            if s.key.hasPrefix("cs_"), let ci = ordered.firstIndex(where: { $0.key == "certifications" }) {
                ordered.insert(s, at: ci)
            } else {
                ordered.append(s)
            }
        }
        return ordered.filter { !$0.blocks.isEmpty }
    }

    private static func entryOf(_ e: ResumeContent.Experience) -> (String, String?, String?, [String]) {
        let org = e.company ?? e.org ?? ""
        var head = org
        if let t = e.title, !t.isEmpty { head = head.isEmpty ? t : org + " — " + t }
        // head 已含「公司 — 职位」；sub 不再重复公司（否则模板会多渲染一行“某某公司”）。
        return (head, nil, e.dates, e.bullets ?? [])
    }
    private func datedBlocks(_ entries: [(String, String?, String?, [String])]) -> [RenderBlock] {
        entries.map { .entry(head: $0.0, sub: $0.1, dates: $0.2, bullets: $0.3, dated: true) }
    }

    // MARK: 双栏分配（side 只接受 blob/list/chips 轻内容——dated/重节强制回主栏）
    private func twoColBuckets(_ secs: [FlowSection]) -> (main: [FlowSection], side: [FlowSection]) {
        var main: [FlowSection] = [], side: [FlowSection] = []
        for s in secs {
            let light = s.blocks.allSatisfy { b in
                switch b { case .heading, .paragraph, .bulletList, .chips, .rule, .contactLine: return true
                           case .entry(_, _, _, let blts, _): return blts.count <= 1 && !spec.decor.contains("timeline_dots")
                           case .skillBars: return true }
            }
            if (spec.layout.side ?? []).contains(where: { s.key == $0 || s.key.hasPrefix("cs_") }) && light {
                side.append(s)
            } else if (spec.layout.main ?? []).contains(s.key) || !(spec.layout.side ?? []).contains(s.key) {
                main.append(s)
            } else { main.append(s) }
        }
        return (main, side)
    }

    // MARK: 生成 PDF（真文本层）
    func renderPDFData() -> Data {
        let format = UIGraphicsPDFRendererFormat()
        format.documentInfo = [kCGPDFContextTitle as String: content.name ?? "Resume"]
        let renderer = UIGraphicsPDFRenderer(bounds: CGRect(origin: .zero, size: pageSize), format: format)
        return renderer.pdfData { ctx in
            ctx.beginPage()
            var cursor: CGFloat = margin
            let contentW = pageSize.width - margin * 2
            let sideRatio = CGFloat(spec.layout.main_ratio ?? 0.62)

            drawPageBackground(ctx.cgContext)
            // v9.15.2：不再额外画一条隐藏 ATS 头（会与可见头重复，解析出两遍姓名/头衔）。
            // 可见头本身就是文本层，ATS 可直接读。

            if spec.layout.type == "two_col" {
                let sideW = contentW * (1 - sideRatio)
                let mainW = contentW - sideW - 14
                let sideX = margin + mainW + 14
                // header（side_band = 姓名入侧栏顶）
                if spec.layout.header == "side_band" {
                    cursor = drawHeader(x: sideX, width: sideW, y: cursor, cg: ctx.cgContext)
                } else {
                    cursor = drawHeader(x: margin, width: contentW, y: cursor, cg: ctx.cgContext)
                }
                let buckets = twoColBuckets(sections())
                let mainTop = cursor
                let mainEnd = drawFlow(buckets.main, x: margin, width: mainW, top: cursor, bottom: pageSize.height - margin, ctx: ctx)
                drawFlow(buckets.side, x: sideX, width: sideW, top: mainTop, bottom: pageSize.height - margin, ctx: ctx,
                         sidebar: spec.decor.contains("sidebar_fill"))
                _ = mainEnd
            } else {
                cursor = drawHeader(x: margin, width: contentW, y: cursor, cg: ctx.cgContext)
                _ = drawFlow(sections(), x: margin, width: contentW, top: cursor, bottom: pageSize.height - margin, ctx: ctx)
            }
        }
    }

    // ATS 保底：姓名/标题/联系方式用 1pt 极低透明度真实文本再落一层。
    // 部分模板的大字号 CJK header 在 PDF 文本层会丢字（视觉正常但 ATS 读不到），此层保证解析器拿到身份字段。
    private func drawATSHeader(cg: CGContext) {
        var parts: [String] = []
        if let n = content.name, !n.isEmpty { parts.append(n) }
        if let h = content.headline, !h.isEmpty { parts.append(h) }
        if let c = content.contact {
            for v in [c.email, c.phone, c.location] where !(v ?? "").isEmpty { parts.append(v!) }
        }
        guard !parts.isEmpty else { return }
        let text = parts.joined(separator: " | ")
        let attrs: [NSAttributedString.Key: Any] = [
            .font: UIFont(name: "NotoSansCJKsc-Regular", size: 2) ?? UIFont(name: "Noto Sans CJK SC", size: 2) ?? UIFont.systemFont(ofSize: 2),
            .foregroundColor: UIColor.black.withAlphaComponent(0.05)
        ]
        NSAttributedString(string: text, attributes: attrs)
            .draw(at: CGPoint(x: margin, y: pageSize.height - margin + 2))
    }

    // MARK: 页背景装饰（accent_bar_left——通页高，不入文本流）
    private func drawPageBackground(_ cg: CGContext) {
        if spec.decor.contains("accent_bar_left") {
            style.primary.setFill()
            cg.fill(CGRect(x: 0, y: 0, width: 6, height: pageSize.height))
        }
    }

    // MARK: 头部（centered/left/band/side_band/offset）
    private func drawHeader(x: CGFloat, width: CGFloat, y: CGFloat, cg: CGContext) -> CGFloat {
        let name = content.name ?? ""
        let headline = content.headline ?? ""
        var contactParts: [String] = []
        if let e = content.contact?.email, has(e) { contactParts.append(e) }
        if let p = content.contact?.phone, has(p) { contactParts.append(p) }
        if let l = content.contact?.location, has(l) { contactParts.append(l) }
        if let ls = content.contact?.links { contactParts.append(contentsOf: ls.filter { has($0) }) }
        // 联系方式缺失段整段跳过（禁 N/A）——contactParts 为空就不画

        var cursor = y
        let nameFont = style.font(true, weight: .bold, size: style.nameSize, text: name)
        let hlFont = style.font(false, weight: .regular, size: style.baseSize + 1, text: headline)
        let ctFont = style.font(false, weight: .regular, size: style.baseSize - 1, text: contactParts.joined())

        switch spec.layout.header {
        case "band":
            let bandH: CGFloat = style.nameSize + 34
            style.primary.setFill()
            cg.fill(CGRect(x: 0, y: cursor, width: pageSize.width, height: bandH))
            drawText(name, font: nameFont, color: .white, at: CGRect(x: x, y: cursor + 10, width: width, height: style.nameSize + 8))
            var ty = cursor + 10 + style.nameSize + 8
            if has(headline) { drawText(headline, font: hlFont, color: UIColor.white.withAlphaComponent(0.92), at: CGRect(x: x, y: ty, width: width, height: 18)); ty += 20 }
            cursor += bandH + 10
            if !contactParts.isEmpty { drawText(contactParts.joined(separator: "  ·  "), font: ctFont, color: style.muted, at: CGRect(x: x, y: cursor, width: width, height: 16)); cursor += 20 }
        case "offset":
            drawText(name, font: nameFont, color: style.primary, at: CGRect(x: x + 34, y: cursor, width: width - 34, height: style.nameSize + 10))
            cursor += style.nameSize + 12
            if has(headline) { drawText(headline, font: hlFont, color: style.text, at: CGRect(x: x + 34, y: cursor, width: width - 34, height: 18)); cursor += 22 }
            if !contactParts.isEmpty { drawText(contactParts.joined(separator: "  ·  "), font: ctFont, color: style.muted, at: CGRect(x: x, y: cursor, width: width, height: 16)); cursor += 20 }
            cursor += 4
        default: // centered / left / side_band
            let isCentered = spec.layout.header != "left" && spec.layout.header != "side_band"
            let para = NSMutableParagraphStyle(); para.alignment = isCentered ? .center : .left
            drawText(name, font: nameFont, color: style.primary, at: CGRect(x: x, y: cursor, width: width, height: style.nameSize + 10), para: para)
            cursor += style.nameSize + 12
            if has(headline) { drawText(headline, font: hlFont, color: style.text, at: CGRect(x: x, y: cursor, width: width, height: 18), para: para); cursor += 22 }
            if !contactParts.isEmpty { drawText(contactParts.joined(separator: "  ·  "), font: ctFont, color: style.muted, at: CGRect(x: x, y: cursor, width: width, height: 16), para: para); cursor += 20 }
        }
        // double_rules：粗+细双线；caps_rules 头部不加线（节标题处画）
        if spec.decor.contains("double_rules") {
            style.primary.setFill(); cg.fill(CGRect(x: x, y: cursor + 2, width: width, height: 3))
            style.rule.setFill();     cg.fill(CGRect(x: x, y: cursor + 7, width: width, height: 1))
            cursor += 12
        } else {
            cursor += 6
        }
        return cursor
    }

    // MARK: 内容流（分页 + keep-with-next + 分栏）
    @discardableResult
    private func drawFlow(_ secs: [FlowSection], x: CGFloat, width: CGFloat, top: CGFloat, bottom: CGFloat,
                          ctx: UIGraphicsPDFRendererContext, sidebar: Bool = false) -> CGFloat {
        var cursor = top
        let sidebarBg = sidebar
        if sidebarBg {
            style.primary.withAlphaComponent(1).setFill()
            ctx.cgContext.fill(CGRect(x: x - 8, y: 0, width: width + 16, height: pageSize.height))
        }
        let textColor = sidebarBg ? .white : style.text
        let mutedColor = sidebarBg ? UIColor.white.withAlphaComponent(0.8) : style.muted

        for sec in secs {
            // 节标题 keep-with-next：标题 + ≥2 行尾随同页
            let headingH: CGFloat = 20
            var bodyH: CGFloat = 0
            for b in sec.blocks.prefix(2) { bodyH += measure(b, width: width, textColor: textColor, muted: mutedColor, sidebar: sidebarBg) }
            if cursor + headingH + min(bodyH, 2 * 14) > bottom && cursor > top {
                ctx.beginPage()
                if sidebarBg {
                    style.primary.setFill()
                    ctx.cgContext.fill(CGRect(x: x - 8, y: 0, width: width + 16, height: pageSize.height))
                }
                cursor = margin
            }
            // section_cards：分节浅底卡片
            var cardRect: CGRect?
            if spec.decor.contains("section_cards") && !sidebarBg {
                let est = headingH + sec.blocks.reduce(CGFloat(0)) { $0 + measure($1, width: width, textColor: textColor, muted: mutedColor, sidebar: false) }
                cardRect = CGRect(x: x - 4, y: cursor - 2, width: width + 8, height: min(est + 8, bottom - cursor + 4))
                style.rule.withAlphaComponent(0.4).setFill()
                ctx.cgContext.fill(cardRect!)
            }
            cursor = drawHeading(sec.key, x: x, width: width, y: cursor, ctx: ctx, sidebar: sidebarBg)
            for b in sec.blocks {
                cursor = drawBlock(b, x: x, width: width, y: cursor, bottom: bottom, ctx: ctx,
                                   textColor: textColor, mutedColor: mutedColor, sidebar: sidebarBg)
            }
            if spec.decor.contains("section_rules") && !sidebarBg {
                style.rule.setFill(); ctx.cgContext.fill(CGRect(x: x, y: cursor + 2, width: width, height: 1)); cursor += 5
            }
            cursor += sectionGap
            _ = cardRect
        }
        return cursor
    }

    private func drawHeading(_ key: String, x: CGFloat, width: CGFloat, y: CGFloat, ctx: UIGraphicsPDFRendererContext, sidebar: Bool) -> CGFloat {
        var title = key.hasPrefix("cs_") ? String(key.dropFirst(3)) : title(for: key)
        if spec.decor.contains("icon_titles") {
            let icons = ["summary": "◎ ", "skills": "⌘ ", "experience": "▣ ", "projects": "◈ ", "education": "◉ ", "certifications": "✓ ", "languages": "⌬ "]
            title = (icons[key] ?? "") + title
        }
        let caps = spec.decor.contains("caps_rules") && !isCJK
        let t = caps ? title.uppercased() : title
        let f = style.font(true, weight: .bold, size: style.baseSize + 2, text: t)
        drawText(t, font: f, color: sidebar ? .white : style.primary, at: CGRect(x: x, y: y, width: width, height: 18))
        // caps_rules / grid_rules 降级：节标题底边框细线
        if spec.decor.contains("caps_rules") || spec.decor.contains("grid_rules") {
            (sidebar ? UIColor.white.withAlphaComponent(0.7) : style.accent).setFill()
            ctx.cgContext.fill(CGRect(x: x, y: y + 19, width: width, height: 0.75))
        }
        return y + 24
    }

    private func drawBlock(_ b: RenderBlock, x: CGFloat, width: CGFloat, y: CGFloat, bottom: CGFloat,
                           ctx: UIGraphicsPDFRendererContext, textColor: UIColor, mutedColor: UIColor, sidebar: Bool) -> CGFloat {
        switch b {
        case .heading(let t):
            return drawHeading(t, x: x, width: width, y: y, ctx: ctx, sidebar: sidebar)
        case .paragraph(let text, let size, let isName):
            let f = isName ? style.font(true, weight: .bold, size: style.nameSize, text: text)
                           : style.font(false, weight: .regular, size: size, text: text)
            let h = textHeight(text, font: f, width: width)
            if y + h > bottom { ctx.beginPage(); return margin }
            drawText(text, font: f, color: textColor, at: CGRect(x: x, y: y, width: width, height: h + 2))
            return y + h + 6
        case .bulletList(let items, let size):
            var cy = y
            let f = style.font(false, weight: .regular, size: size, text: items.first ?? "•")
            for it in items {
                let h = textHeight("•  " + it, font: f, width: width - 12)
                if cy + h > bottom { ctx.beginPage(); cy = margin }
                drawText("•", font: f, color: sidebar ? .white : style.accent, at: CGRect(x: x, y: cy, width: 10, height: 14))
                drawText(it, font: f, color: textColor, at: CGRect(x: x + 12, y: cy, width: width - 12, height: h + 2))
                cy += h + max(2, lineHeight * 2)
            }
            return cy
        case .chips(let items, let size):
            let f = style.font(false, weight: .regular, size: size, text: items.first ?? "")
            let t = items.joined(separator: "  ·  ")
            let h = textHeight(t, font: f, width: width)
            if y + h > bottom { ctx.beginPage(); return margin }
            let para = NSMutableParagraphStyle(); para.alignment = spec.decor.contains("dot_skills") ? .center : .left
            drawText(t, font: f, color: textColor, at: CGRect(x: x, y: y, width: width, height: h + 2), para: para)
            return y + h + 6
        case .skillBars(let items, let size):
            let f = style.font(false, weight: .regular, size: size, text: items.first ?? "")
            var cy = y
            for it in items {
                if cy + 18 > bottom { ctx.beginPage(); cy = margin }
                drawText(it, font: f, color: textColor, at: CGRect(x: x, y: cy, width: width - 60, height: 14))
                // 无等级数据 → 均一视觉条（不标注等级数字——不编造）
                let barW = width - 8
                style.rule.setFill(); ctx.cgContext.fill(CGRect(x: x, y: cy + 14, width: barW, height: 3))
                style.accent.setFill(); ctx.cgContext.fill(CGRect(x: x, y: cy + 14, width: barW * 0.72, height: 3))
                cy += 22
            }
            return cy
        case .entry(let head, let sub, let dates, let bullets, let dated):
            let headF = style.font(true, weight: .semibold, size: style.baseSize + 1, text: head)
            let subF = style.font(false, weight: .regular, size: style.baseSize - 1, text: sub ?? "")
            let dateF = style.font(false, weight: .regular, size: style.baseSize - 1, text: dates ?? "")
            var cy = y
            let headH = textHeight(head, font: headF, width: width - (dated && has(dates) ? 92 : 0))
            if cy + headH + 14 > bottom { ctx.beginPage(); cy = margin }
            // timeline_dots：左栏日期 + 竖线 + 圆点
            let dateW: CGFloat = (dated && has(dates)) ? 88 : 0
            if dateW > 0 {
                drawText(dates!, font: dateF, color: mutedColor, at: CGRect(x: x + width - dateW, y: cy + 1, width: dateW, height: 14),
                         para: { let p = NSMutableParagraphStyle(); p.alignment = .right; return p }())
                if spec.decor.contains("timeline_dots") {
                    let dotX = x + 4
                    style.accent.setFill()
                    ctx.cgContext.fill(CGRect(x: dotX, y: cy + 4, width: 5, height: 5))
                    if bullets.count > 1 {
                        style.rule.setFill()
                        ctx.cgContext.fill(CGRect(x: dotX + 2, y: cy + 10, width: 1, height: CGFloat(bullets.count - 1) * 16))
                    }
                }
            }
            let tx = x + (spec.decor.contains("timeline_dots") ? 14 : 0)
            let tw = width - (spec.decor.contains("timeline_dots") ? 14 : 0) - dateW
            drawText(head, font: headF, color: textColor, at: CGRect(x: tx, y: cy, width: tw, height: headH + 2))
            cy += headH + 2
            if let s = sub, has(s) {
                let sh = textHeight(s, font: subF, width: tw)
                drawText(s, font: subF, color: mutedColor, at: CGRect(x: tx, y: cy, width: tw, height: sh + 2))
                cy += sh + 2
            }
            // bullet 字体必须按实际 bullet 文本判定 CJK；用 "•" 会误走拉丁字体导致中文豆腐块
            let bf = style.font(false, weight: .regular, size: style.baseSize - 0.5, text: bullets.first ?? "•")
            for it in bullets {
                let h = textHeight("•  " + it, font: bf, width: tw - 12)
                if cy + h > bottom { ctx.beginPage(); cy = margin }
                drawText("•", font: bf, color: sidebar ? .white : style.accent, at: CGRect(x: tx, y: cy, width: 10, height: 13))
                drawText(it, font: bf, color: textColor, at: CGRect(x: tx + 12, y: cy, width: tw - 12, height: h + 2))
                cy += h + max(2, lineHeight)
            }
            return cy + 6
        case .contactLine(let t):
            let f = style.font(false, weight: .regular, size: style.baseSize - 1, text: t)
            drawText(t, font: f, color: mutedColor, at: CGRect(x: x, y: y, width: width, height: 16))
            return y + 18
        case .rule:
            style.rule.setFill(); ctx.cgContext.fill(CGRect(x: x, y: y, width: width, height: 1))
            return y + 4
        }
    }

    // MARK: 测量
    private func attributed(_ text: String, font: UIFont, color: UIColor, para: NSParagraphStyle? = nil) -> NSAttributedString {
        let p = para ?? { let m = NSMutableParagraphStyle(); m.lineSpacing = lineHeight; return m }()
        let attr = NSMutableAttributedString(string: text, attributes: [.font: font, .foregroundColor: color, .paragraphStyle: p])
        // v9.15.2：中英混排时 ASCII（电话/邮箱/日期/数字）强制 Helvetica。
        // CJK 字体子集的 bfrange 会把连续 ASCII 码位映射成同一个 Unicode，ATS 会丢数字。
        let ns = text as NSString
        var i = 0
        while i < ns.length {
            let isASCII = ns.character(at: i) < 128
            var j = i + 1
            while j < ns.length, (ns.character(at: j) < 128) == isASCII { j += 1 }
            if isASCII {
                let latin = UIFont(name: "Helvetica", size: font.pointSize) ?? UIFont.systemFont(ofSize: font.pointSize)
                attr.addAttribute(.font, value: latin, range: NSRange(location: i, length: j - i))
            }
            i = j
        }
        return attr
    }
    private func textHeight(_ text: String, font: UIFont, width: CGFloat) -> CGFloat {
        let a = attributed(text, font: font, color: .black)
        let bounds = a.boundingRect(with: CGSize(width: width, height: .greatestFiniteMagnitude),
                                    options: [.usesLineFragmentOrigin, .usesFontLeading], context: nil)
        return ceil(bounds.height) + lineHeight
    }
    private func measure(_ b: RenderBlock, width: CGFloat, textColor: UIColor, muted: UIColor, sidebar: Bool) -> CGFloat {
        switch b {
        case .heading: return 26
        case .paragraph(let t, let s, _): return textHeight(t, font: style.font(false, weight: .regular, size: s, text: t), width: width)
        case .bulletList(let items, _): return CGFloat(items.count) * 18 + 4
        case .chips(let items, let s): return textHeight(items.joined(separator: "  ·  "), font: style.font(false, weight: .regular, size: s, text: items.first ?? ""), width: width)
        case .skillBars(let items, _): return CGFloat(items.count) * 22
        case .entry(_, _, _, let blts, _): return 22 + CGFloat(blts.count) * 18 + 6
        case .contactLine: return 18
        case .rule: return 4
        }
    }

    private func drawText(_ text: String, font: UIFont, color: UIColor, at rect: CGRect, para: NSParagraphStyle? = nil) {
        attributed(text, font: font, color: color, para: para).draw(in: rect)
    }
}

private extension String {
    var trimmedNotEmpty: Bool { !trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
}

// MARK: - 缩略图（P50-21：用用户真实内容第一页渲染，非假图）
extension ResumePDFRenderer {
    func firstPageThumbnail(width: CGFloat = 160) -> UIImage? {
        let data = renderPDFData()
        guard let doc = CGPDFDocument(CGDataProvider(data: data as CFData)!),
              let page = doc.page(at: 1) else { return nil }
        let box = page.getBoxRect(.mediaBox)
        let scale = width / box.width
        let size = CGSize(width: width, height: box.height * scale)
        let renderer = UIGraphicsImageRenderer(size: size)
        return renderer.image { imgCtx in
            // PDF 坐标原点在左下，UIImage 在左上——不翻转会把整页内容画到缩略图底部
            imgCtx.cgContext.translateBy(x: 0, y: size.height)
            imgCtx.cgContext.scaleBy(x: scale, y: -scale)
            imgCtx.cgContext.drawPDFPage(page)
        }
    }
}
