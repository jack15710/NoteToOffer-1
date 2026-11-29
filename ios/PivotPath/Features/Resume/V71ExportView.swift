// V71ExportView.swift — v7.1 r12：结果页「导出 PDF / 导出 DOCX / 换模板」面板。
//
// 口径（用户可感知交付物）：
//   - 导出走服务端 `GET /api/resume/rewrites/{id}/export`（带 Bearer 头下载原始文件）；
//   - 换模板走 `POST .../template`，只改 rewrite_runs.template_id，再导出按新模板重渲染，
//     **不重跑 LLM**（服务端响应 requires_llm=false）；
//   - 下载后用系统 ShareSheet 分享；文件名为服务端 Content-Disposition 下发的英文名；
//   - 免费/brag → 402 PAYWALL_REQUIRED，面板给出会员页入口。
//   - r45e：模板选择改为「20 个模板」选择器（templates.json），选中的 id 由父视图持有，
//     同一份选择同时用于完整版导出与投递版生成，英文界面显示 TemplateSpec.en。
import SwiftUI
import UIKit

struct V71ExportPanel: View {
    let rewriteID: String
    /// r45e：与结果页共享当前模板（完整版导出 / 投递版生成都用它）。
    @Binding var selectedTemplateID: String
    var onExported: ((URL) -> Void)?

    @Environment(\.showPaywall) private var showPaywall

    @State private var templates: [V71TemplateInfo] = V71TemplateCatalog.infos
    @State private var exporting: String? // "pdf" / "docx"
    @State private var error: String?
    @State private var paywalled = false
    @State private var shareItem: V71ShareItem?
    @State private var exported: ExportedFile?
    @State private var loaded = false
    @State private var showChooser = false
    @State private var showVisual = false

    private var selectedName: String {
        // r63 (#3)：与模板步骤共用 20 模板目录；旧 id 先归一化到目录内有效 id。
        if let c = V71TemplateCatalog.choice(selectedTemplateID) { return c.displayName }
        if let t = templates.first(where: { $0.id == selectedTemplateID }) {
            return t.displayName
        }
        return selectedTemplateID
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Export and templates")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("Server-side rendering · No re-running of models")).font(.system(size: 10)).foregroundColor(PP.textLow)
            }
            Text(L10n("Changing the template only changes the font size/margin/title line/color; the content is still the generated resume."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)

            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(L10n("Template"))
                        .font(.system(size: 9))
                        .foregroundColor(PP.textLow)
                    Text(selectedName)
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(PP.textHi)
                        .lineLimit(1)
                    Text(L10n("20 ATS-safe templates"))
                        .font(.system(size: 9))
                        .foregroundColor(PP.textLow)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                // r63 (#3)：导出页不再让用户重新选列表——只展示当前模板 + 「更换」入口，
                // 打开与模板步骤同一个全屏选择器（同一 selectedTemplateID / 同一目录）。
                Button { showChooser = true } label: {
                    Label(L10n("Change template"),
                          systemImage: "square.grid.2x2")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(PP.onAccent)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                        .padding(.horizontal, 10).padding(.vertical, 8)
                        .background(PP.accent)
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("v71.template.choose")
            }

            Text(L10n("ATS version (for applications)")).font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textMid)
            HStack(spacing: 10) {
                exportButton(L10n("Export PDF"), format: "pdf")
                exportButton(L10n("Export DOCX"), format: "docx")
            }
            Button {
                showVisual = true
            } label: {
                HStack(spacing: 7) {
                    Image(systemName: "doc.richtext")
                    Text(L10n("Visual version (print / interview)"))
                    Spacer()
                    Image(systemName: "arrow.up.right.square")
                        .font(.system(size: 11, weight: .semibold))
                }
                .font(.system(size: 13, weight: .semibold))
                .foregroundColor(PP.accentText)
                .frame(maxWidth: .infinity, minHeight: 42)
                .padding(.horizontal, 10)
                .background(PP.accentSoft)
                .clipShape(RoundedRectangle(cornerRadius: 10))
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("v71.visual.open")

            if let file = exported {
                HStack(spacing: 8) {
                    Image(systemName: "checkmark.circle.fill").foregroundColor(PP.green)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L10n("Generated {0}", file.name)).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                        Text(L10n("{0} KB · Can be shared again or saved to Files", max(1, file.bytes / 1024))).font(.system(size: 10)).foregroundColor(PP.textLow)
                    }
                    Spacer()
                    Button(L10n("Share")) { shareItem = V71ShareItem(url: file.url) }
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(PP.accentText)
                }
                .padding(8)
                .background(PP.green.opacity(0.10))
                .clipShape(RoundedRectangle(cornerRadius: 8))
            }

            if let error {
                VStack(alignment: .leading, spacing: 6) {
                    Text(error).font(.system(size: 11)).foregroundColor(PP.red)
                    if paywalled {
                        Button(L10n("Open the plans page to upgrade")) {
                            showPaywall.wrappedValue = PaywallContext(reason: .resumeExport)
                        }
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(PP.accentText)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(8)
                .background(PP.red.opacity(0.10))
                .clipShape(RoundedRectangle(cornerRadius: 8))
            }
            Text(L10n("Current template: {0} · PDF with parsable text layer (ATS), DOCX can be opened directly with Word, and the file name is in English.", selectedName))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard)
        .clipShape(RoundedRectangle(cornerRadius: 16))
        .task { await loadTemplate() }
        .sheet(item: $shareItem) { item in
            V71ShareSheet(url: item.url)
        }
        .sheet(isPresented: $showChooser) {
            V71TemplateChooserSheet(selected: selectedTemplateID) { id in
                selectedTemplateID = id
            }
        }
        .sheet(isPresented: $showVisual) {
            NavigationStack {
                VisualResumeView(rewriteID: rewriteID)
            }
        }
    }

    private func exportButton(_ title: String, format: String) -> some View {
        Button { export(format) } label: {
            HStack(spacing: 6) {
                if exporting == format {
                    ProgressView().scaleEffect(0.8).tint(PP.onAccent)
                } else {
                    Image(systemName: format == "pdf" ? "doc.richtext" : "doc.text")
                }
                Text(exporting == format ? L10n("Generating…") : title)
            }
            .font(.system(size: 13, weight: .semibold))
            .foregroundColor(PP.onAccent)
            .frame(maxWidth: .infinity, minHeight: 42)
            .background(PP.accent.opacity(exporting == nil ? 1 : 0.55))
            .clipShape(RoundedRectangle(cornerRadius: 10))
        }
        .buttonStyle(.plain)
        .disabled(exporting != nil)
    }

    /// r61：正文汉字占比（决定用本地 CJK 渲染器还是服务端拉丁渲染器）；空白不计入。
    private func cjkRatio(_ s: String) -> Double {
        var total = 0, cjk = 0
        for u in s.unicodeScalars {
            if u == " " || u == "\n" || u == "\t" || u == "\r" { continue }
            total += 1
            if (0x4E00...0x9FFF).contains(u.value) || (0x3400...0x4DBF).contains(u.value) || (0xF900...0xFAFF).contains(u.value) {
                cjk += 1
            }
        }
        return total == 0 ? 0 : Double(cjk) / Double(total)
    }

    /// r52a：中文 PDF 本地渲染。服务端 PDF 只支持拉丁字符；客户端渲染器已内置 Noto CJK/PingFang。
    private func localChinesePDF(text: String, templateID: String) -> ExportedFile? {
        guard let tokens = TemplateTokens.load(), let spec = TemplateSpec.loadAll().first(where: { $0.id == templateID }) else {
            return nil
        }
        let attrs = TemplateAttrs.resolved(spec: spec, override: nil, lastUsed: TemplateAttrs.loadLastUsed())
        let content = ResumeContent.parse(versionFullText: text)
        let data = ResumePDFRenderer(spec: spec, tokens: tokens, attrs: attrs, content: content).renderPDFData()
        let name = "resume-zh-zh.pdf"
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
        do {
            try data.write(to: url)
            return ExportedFile(name: name, url: url, bytes: data.count)
        } catch { return nil }
    }

    private func loadTemplate() async {
        guard !loaded else { return }
        loaded = true
        let r = await V71API.shared.resumeDetail(id: rewriteID)
        if case .ok(let d) = r {
            if let list = d.templates, !list.isEmpty { templates = list }
            if let t = d.template_id, !t.isEmpty {
                let normalized = V71TemplateCatalog.normalize(t)
                if normalized != selectedTemplateID { selectedTemplateID = normalized }
            }
        }
    }

    private func export(_ format: String) {
        guard exporting == nil else { return }
        exporting = format
        error = nil
        paywalled = false
        Task { @MainActor in
            defer { exporting = nil }
            // 1) 记录模板选择（只改 DB 字段，不调模型；失败也不阻断导出）
            _ = await V71API.shared.setRewriteTemplate(rewriteID: rewriteID, templateID: selectedTemplateID)
            // r52a：中文 PDF 服务端 Helvetica 无法渲染 CJK → 客户端原生排版（真文本层、PingFang）。
            // r61：判定改为「正文内容 + 本次生成声明的语言」两个信号取并集，不再只看模型自报的
            // language——模型把中文简历写成英文（或反之）时，language 与真实正文可能不一致；
            // 只要有中文正文就必须走本地渲染器，否则服务端 Helvetica 会把汉字渲成缺字/方框。
            if format == "pdf",
               case .ok(let d) = await V71API.shared.resumeDetail(id: rewriteID),
               let text = d.full_text, !text.isEmpty {
                let cjk = cjkRatio(text)
                let chineseContent = cjk > 0.30 || d.language == "zh"
                if chineseContent {
                    if let file = localChinesePDF(text: text, templateID: selectedTemplateID) {
                        exported = file
                        onExported?(file.url)
                    } else {
                        self.error = L10n("Chinese PDF rendering failed. Please try the DOCX export.")
                    }
                    return
                }
            }
            // 2) 服务端渲染并下载原始文件
            let r = await V71API.shared.exportRewrite(id: rewriteID, format: format, templateID: selectedTemplateID)
            switch r {
            case .ok(let file):
                let url = FileManager.default.temporaryDirectory.appendingPathComponent(file.filename)
                do {
                    try file.data.write(to: url)
                    exported = ExportedFile(name: file.filename, url: url, bytes: file.data.count)
                    onExported?(url)
                } catch {
                    self.error = L10n("Write failed: {0}", error.localizedDescription)
                }
            case .fail(let e):
                if e.code == "PAYWALL_REQUIRED" {
                    paywalled = true
                    error = L10n("Exporting is a standard membership benefit ({0})", e.message)
                } else {
                    error = e.message
                }
            }
        }
    }
}

// MARK: - r45e：20 个模板目录与选择器（templates.json 单一来源）

struct V71TemplateChoice: Identifiable, Hashable {
    let id: String
    let name: String
    let en: String
    let tier: String
    let family: String

    var displayName: String {
        LocalizationManager.shared.isChinese ? name : (en.isEmpty ? name : en)
    }
    var isATS: Bool { tier.uppercased() == "A" }
}

enum V71TemplateCatalog {
    /// 旧 3 个 id → 新目录 id（沿用既有显示映射：ats_classic=t01、modern=t05、executive=t09）。
    static let aliasMap: [String: String] = ["ats_classic": "t01", "modern": "t05", "executive": "t09"]

    /// 把任意来源的 template id 折到当前目录里的有效 id：
    /// 目录内原样；旧 alias 映射（仅当目标在目录里）；其它/空 → 目录第一个。
    /// 保证「选择器里的 id 一定能渲染」且不会把旧 alias 传给选择器导致无选中。
    static func normalize(_ id: String) -> String {
        let key = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if choices.contains(where: { $0.id == key }) { return key }
        if let alias = aliasMap[key], choices.contains(where: { $0.id == alias }) { return alias }
        return choices.first?.id ?? "t01"
    }

    static func choice(_ id: String) -> V71TemplateChoice? {
        let key = normalize(id)
        return choices.first { $0.id == key }
    }

    /// 20 个模板（t01…t20）；templates.json 缺失时退回旧 3 个，选择器不空。
    static let choices: [V71TemplateChoice] = {
        let specs = TemplateSpec.loadAll()
        if !specs.isEmpty {
            return specs.map {
                V71TemplateChoice(id: $0.id, name: $0.name, en: $0.en, tier: $0.tier, family: $0.family)
            }
        }
        return V71TemplateInfo.defaults.map {
            V71TemplateChoice(id: $0.id, name: $0.name, en: $0.name, tier: "A", family: "ats_classic")
        }
    }()

    static let infos: [V71TemplateInfo] = choices.map {
        V71TemplateInfo(id: $0.id, name: $0.name, name_en: $0.en)
    }
}

/// 20 个模板的选择 sheet：两列自适应卡片 + 中英文名 + ATS 徽章 + 分类。
struct V71TemplateChooserSheet: View {
    let selected: String
    let onPick: (String) -> Void

    @Environment(\.dismiss) private var dismiss
    private let columns = [GridItem(.adaptive(minimum: 150), spacing: 10)]

    var body: some View {
        NavigationStack {
            ScrollView {
                LazyVGrid(columns: columns, spacing: 10) {
                    ForEach(V71TemplateCatalog.choices) { c in
                        Button {
                            onPick(c.id)
                            dismiss()
                        } label: {
                            VStack(alignment: .leading, spacing: 5) {
                                HStack(alignment: .top, spacing: 4) {
                                    Text(c.displayName)
                                        .font(.system(size: 12, weight: .semibold))
                                        .foregroundColor(PP.textHi)
                                        .lineLimit(2)
                                        .multilineTextAlignment(.leading)
                                    Spacer(minLength: 2)
                                    if selected == c.id {
                                        Image(systemName: "checkmark.circle.fill")
                                            .font(.system(size: 12))
                                            .foregroundColor(PP.accentText)
                                    }
                                }
                                Text(c.id.uppercased())
                                    .font(.system(size: 9))
                                    .foregroundColor(PP.textLow)
                                HStack(spacing: 4) {
                                    Text(c.isATS ? L10n("ATS-safe") : L10n("Human-first"))
                                        .font(.system(size: 8, weight: .semibold))
                                        .foregroundColor(c.isATS ? PP.green : PP.yellow)
                                        .padding(.horizontal, 4).padding(.vertical, 2)
                                        .background((c.isATS ? PP.green : PP.yellow).opacity(0.12))
                                        .clipShape(Capsule())
                                    Text(c.family)
                                        .font(.system(size: 8))
                                        .foregroundColor(PP.textLow)
                                        .lineLimit(1)
                                }
                            }
                            .padding(10)
                            .frame(maxWidth: .infinity, minHeight: 88, alignment: .leading)
                            .background(selected == c.id ? PP.accentSoft : PP.bgCardHi)
                            .clipShape(RoundedRectangle(cornerRadius: 10))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("v71.template.\(c.id)")
                    }
                }
                .padding(14)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Choose a template ({0})", V71TemplateCatalog.choices.count))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button(L10n("Close")) { dismiss() }
                }
            }
        }
        .presentationDetents([.large]) // r63 (#3)：全屏选择器
    }
}

/// ShareSheet 包装（可分享 PDF/DOCX 文件 URL）。
struct V71ShareSheet: UIViewControllerRepresentable {
    let url: URL
    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: [url], applicationActivities: nil)
    }
    func updateUIViewController(_ vc: UIActivityViewController, context: Context) {}
}

struct V71ShareItem: Identifiable {
    let id = UUID()
    let url: URL
}

/// 已生成文件（面板内展示 + 手动分享）。
struct ExportedFile: Identifiable {
    let id = UUID()
    let name: String
    let url: URL
    let bytes: Int
}
