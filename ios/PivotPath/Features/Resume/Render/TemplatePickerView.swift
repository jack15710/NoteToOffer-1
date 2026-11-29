// TemplatePickerView.swift — v5.0 W8-04/05（P50-21 / FR-50-92~97）：模板选择与预览页。
//
// 【区块】①版本名+当前模板+格式切换（PDF/DOCX）②五系 Tab+真实内容缩略图+最近使用置顶
// ③选中分页全屏预览 ④属性三行 chip（颜色 8 系/字体 5 对/密度 3 档——值域 tokens.json，改即重排）
// ⑤ATS 徽章行（A「解析友好」；B「人看优先——建议投递预演验证」）⑥导出（挂墙口径 FR-50-96，
// 无新增墙位——统一 P50-06 文案）。
// 免费口径：选模板/调属性/看预览全免费；导出点击→墙。
import SwiftUI
import PDFKit

struct TemplatePickerView: View {
    let versionID: String
    let versionName: String
    let fullText: String            // 版本正文（内容 JSON 或纯文本）
    let direction: String?          // v5.3：S57 课程建议/缓存隔离
    let onExported: ((URL) -> Void)?

    @EnvironmentObject private var app: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) private var showPaywall

    @State private var specs: [TemplateSpec] = []
    @State private var tokens: TemplateTokens?
    @State private var content: ResumeContent?
    @State private var isSample = false
    @State private var family: String = "all"
    @State private var selectedID: String = "t01"
    @State private var attrs: TemplateAttrs?
    @State private var format: String = "pdf" // pdf | docx
    @State private var showPreview = false
    @State private var exportBusy = false
    @State private var showUpgrade = false
    @State private var shareItem: ShareItem?
    @State private var toast: String?
    @State private var recentIDs: [String] = UserDefaults.standard.stringArray(forKey: "pp.template.recent") ?? []

    /// r45d 修：按界面语言取模板名（中文→name，英文→en），避免英文界面出中文。
    private func displayName(_ s: TemplateSpec) -> String {
        LocalizationManager.shared.language == .zhHans ? s.name : (s.en.isEmpty ? s.name : s.en)
    }

    /// 货架副行：中文有 audience，英文用统一的 ATS 说明（不能出中文）。
    private func audienceText(_ s: TemplateSpec) -> String {
        LocalizationManager.shared.language == .zhHans
            ? s.audience
            : L10n("Single-column · ATS-safe")
    }

    private var selected: TemplateSpec? { specs.first { $0.id == selectedID } }
    private var resolved: TemplateAttrs? {
        guard let s = selected, let t = tokens else { return nil }
        return TemplateAttrs.resolved(spec: s, override: attrs, lastUsed: TemplateAttrs.loadLastUsed())
    }

    var body: some View {
        NavigationStack {
            Group {
                if let tokens, let content, !specs.isEmpty {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 14) {
                            headerBar
                            if isSample { sampleBanner }
                            atsNotice
                            familyTabs
                            recentRow
                            templateCarousel(tokens: tokens, content: content)
                            Button { showPreview = true } label: {
                                HStack(spacing: 6) {
                                    Image(systemName: "doc.text.magnifyingglass")
                                    Text(L10n("Full screen preview · {0}", selected.map { displayName($0) } ?? L10n("Current template")))
                                }
                                .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                                .frame(maxWidth: .infinity, minHeight: 42)
                                .background(PP.accent.opacity(0.1).clipShape(RoundedRectangle(cornerRadius: 10)))
                            }
                            .buttonStyle(.plain)
                            attrChips(tokens: tokens)
                            badgeRow
                            exportBar
                        }
                        .padding(16)
                    }
                    .background(PP.bg.ignoresSafeArea())
                } else {
                    ProgressView(L10n("Load template…")).frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(PP.bg.ignoresSafeArea())
                }
            }
            .navigationTitle(L10n("Export"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .topBarLeading) { Button(L10n("Close")) { dismiss() } } }
            .sheet(isPresented: $showPreview) { previewSheet }
            .fullScreenCover(isPresented: $showUpgrade) {
                PaywallView(context: PaywallContext(reason: .resumeExport)).environmentObject(app)
            }
            .sheet(item: $shareItem) { item in
                TemplateShareSheet(url: item.url)
            }
            .task { await load() }
            .overlay(alignment: .bottom) {
                if let toast {
                    Text(toast).font(PP.font(12)).foregroundColor(PP.toastText)
                        .padding(.horizontal, 14).padding(.vertical, 8)
                        .background(Capsule().fill(PP.toastBg))
                        .padding(.bottom, 90).transition(.opacity)
                }
            }
        }
    }

    // MARK: ① 顶部：版本名 + 当前模板 + 格式切换
    private var headerBar: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(versionName).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
            if let s = selected {
                Text(L10n("Current template: {0}", displayName(s))).font(PP.font(12)).foregroundColor(PP.textMid)
            }
            Picker(L10n("Format"), selection: $format) {
                Text(L10n("Export PDF")).tag("pdf")
                Text(L10n("Export DOCX")).tag("docx")
            }
            .pickerStyle(.segmented)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var sampleBanner: some View {
        HStack(spacing: 8) {
            Image(systemName: "eye").foregroundColor(PP.accentText)
            Text(L10n("Sample preview · Use an English sample resume to display the template layout; replace it with your content after generating the resume"))
                .font(PP.font(11)).foregroundColor(PP.textMid)
        }
        .padding(10).frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.accentSoft).clipShape(RoundedRectangle(cornerRadius: 10))
    }

    // MARK: ② 五系 Tab
    private var familyTabs: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                Button {
                    family = "all"
                } label: {
                    Text(L10n("All") + " \(specs.count)")
                        .font(PP.font(13, family == "all" ? .bold : .regular))
                        .foregroundColor(family == "all" ? PP.onAccent : PP.textMid)
                        .padding(.horizontal, 14).padding(.vertical, 7)
                        .background(Capsule().fill(family == "all" ? PP.accent : PP.bgCardHi))
                }
                .buttonStyle(.plain)
                ForEach(TemplateSpec.familyTabs, id: \.key) { tab in
                    Button {
                        family = tab.key
                    } label: {
                        Text("\(tab.name) \(specs.filter { $0.family == tab.key }.count)")
                            .font(PP.font(13, family == tab.key ? .bold : .regular))
                            .foregroundColor(family == tab.key ? PP.onAccent : PP.textMid)
                            .padding(.horizontal, 14).padding(.vertical, 7)
                            .background(Capsule().fill(family == tab.key ? PP.accent : PP.bgCardHi))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    /// r45d：顶部 ATS 说明——20 个模板全部单栏、无表格/文本框/图形。
    private var atsNotice: some View {
        HStack(alignment: .top, spacing: 6) {
            Image(systemName: "checkmark.seal.fill").font(.system(size: 12)).foregroundColor(PP.green)
                .padding(.top, 1)
            Text(L10n("All templates are single-column and ATS-safe — no tables, text boxes, or graphics."))
                .font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.green.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("template.ats.notice")
    }

    /// r45d：横向卡片轮播（每张：大预览 + 名称 + 分类 + ATS-safe 徽章 + 选中态）。
    private func templateCarousel(tokens: TemplateTokens, content: ResumeContent) -> some View {
        let list = profileFirst(family == "all" ? specs : specs.filter { $0.family == family })
        return VStack(alignment: .leading, spacing: 6) {
            Text(L10n("Swipe to browse · {0} templates", list.count))
                .font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(spacing: 12) {
                    ForEach(list) { s in
                        carouselCard(s, tokens: tokens, content: content)
                    }
                }
                .scrollTargetLayout()
                .padding(.vertical, 2)
            }
            .scrollTargetBehavior(.viewAligned)
            .accessibilityIdentifier("template.carousel")
        }
    }

    private func carouselCard(_ s: TemplateSpec, tokens: TemplateTokens, content: ResumeContent) -> some View {
        let isSelected = s.id == selectedID
        let cardAttrs = (isSelected ? resolved : nil) ?? TemplateAttrs.resolved(spec: s, override: nil, lastUsed: TemplateAttrs.loadLastUsed())
        let img = thumbnail(spec: s, tokens: tokens, attrs: cardAttrs, content: content)
        return Button {
            select(s)
        } label: {
            VStack(alignment: .leading, spacing: 8) {
                ZStack {
                    RoundedRectangle(cornerRadius: 12).fill(PP.paper)
                    if let img {
                        Image(uiImage: img).resizable().aspectRatio(contentMode: .fit)
                            .clipShape(RoundedRectangle(cornerRadius: 12))
                    } else {
                        Text(s.name).font(PP.font(13)).foregroundColor(PP.paperMuted)
                    }
                }
                .frame(width: 236, height: 300)
                .overlay(RoundedRectangle(cornerRadius: 12)
                    .stroke(isSelected ? PP.accent : PP.hairline, lineWidth: isSelected ? 2.5 : 1))
                HStack(spacing: 6) {
                    Text(displayName(s)).font(PP.font(PP.bodySize, .bold)).foregroundColor(PP.textHi)
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    if isSelected {
                        Image(systemName: "checkmark.circle.fill").foregroundColor(PP.accent)
                    }
                }
                HStack(spacing: 6) {
                    Text(familyLabel(s.family))
                        .font(PP.font(PP.captionSize, .semibold)).foregroundColor(PP.textMid)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(PP.bgCardHi.clipShape(Capsule()))
                    Text("ATS-safe")
                        .font(PP.font(PP.captionSize, .bold)).foregroundColor(PP.green)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(PP.green.opacity(0.12).clipShape(Capsule()))
                    Spacer(minLength: 0)
                }
                Text(audienceText(s)).font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
                    .lineLimit(2).fixedSize(horizontal: false, vertical: true)
            }
            .frame(width: 236, alignment: .leading)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("template.card.\(s.id)")
    }

    private func familyLabel(_ key: String) -> String {
        TemplateSpec.familyTabs.first { $0.key == key }?.name ?? key
    }

    // MARK: 最近使用置顶行
    @ViewBuilder
    private var recentRow: some View {
        let recents = recentIDs.compactMap { id in specs.first { $0.id == id } }
        if recents.count > 1 {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n("Recently used")).font(PP.font(12, .semibold)).foregroundColor(PP.textLow)
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(recents) { s in
                            Button(displayName(s)) { select(s) }
                                .font(PP.font(12))
                                .padding(.horizontal, 10).padding(.vertical, 5)
                                .background(Capsule().fill(PP.bgCardHi))
                                .foregroundColor(PP.textHi)
                        }
                    }
                }
            }
        }
    }

    // MARK: 缩略图网格（真实内容第一页渲染；按资历画像排序——学生/应届档学生系置顶）
    private func thumbnailGrid(tokens: TemplateTokens, content: ResumeContent) -> some View {
        let inFamily = specs.filter { $0.family == family }
        let ordered = profileFirst(inFamily)
        return LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: 12)], spacing: 12) {
            ForEach(ordered) { s in
                thumbCard(s, tokens: tokens, content: content)
            }
        }
    }

    /// FR-50-103 ③：货架按资历画像排序（学生/实习档 → student 系置顶；高管档 → 经典/现代置顶）。
    /// 画像信号源 = stage1.profile（下钻页持久化到 pp.profile；无信号时货架原序）。
    private func profileFirst(_ list: [TemplateSpec]) -> [TemplateSpec] {
        let profile = UserDefaults.standard.string(forKey: "pp.profile") ?? "mid"
        var scored = list
        scored.sort { a, b in
            func score(_ t: TemplateSpec) -> Int {
                var s = 0
                if (profile == "intern" || profile == "entry") && t.family == "student" { s -= 2 }
                if profile == "executive" && (t.family == "ats_classic" || t.family == "modern") { s -= 1 }
                return s
            }
            return score(a) < score(b)
        }
        return scored
    }

    private func thumbCard(_ s: TemplateSpec, tokens: TemplateTokens, content: ResumeContent) -> some View {
        let isSelected = s.id == selectedID
        let cardAttrs = (s.id == selectedID ? resolved : nil) ?? TemplateAttrs.resolved(spec: s, override: nil, lastUsed: TemplateAttrs.loadLastUsed())
        let img = thumbnail(spec: s, tokens: tokens, attrs: cardAttrs, content: content)
        return Button {
            select(s)
        } label: {
            VStack(alignment: .leading, spacing: 5) {
                ZStack {
                    RoundedRectangle(cornerRadius: 10).fill(PP.paper)
                    if let img {
                        Image(uiImage: img).resizable().aspectRatio(contentMode: .fit)
                            .clipShape(RoundedRectangle(cornerRadius: 10))
                            .overlay(RoundedRectangle(cornerRadius: 10).stroke(isSelected ? PP.accent : PP.hairline, lineWidth: isSelected ? 2 : 1))
                    } else {
                        Text(s.name).font(PP.font(11)).foregroundColor(PP.paperMuted)
                    }
                }
                .frame(height: 220)
                HStack(spacing: 5) {
                    Text(displayName(s)).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                    Spacer()
                    Text(s.tier == "A" ? "A" : "B")
                        .font(PP.font(10, .bold)).foregroundColor(PP.onColor)
                        .padding(.horizontal, 5).padding(.vertical, 1)
                        .background(Capsule().fill(s.tier == "A" ? PP.green : PP.yellow))
                }
                Text(s.audience).font(PP.font(10)).foregroundColor(PP.textLow).lineLimit(1)
            }
        }
        .buttonStyle(.plain)
    }

    // MARK: ④ 属性三行 chip（颜色 8 系/字体 5 对/密度 3 档；改动即时重排）
    @ViewBuilder
    private func attrChips(tokens: TemplateTokens) -> some View {
        if let r = resolved {
            VStack(alignment: .leading, spacing: 8) {
                chipRow(L10n("Color"), values: tokens.themes.sorted { $0.key < $1.key }.map { ($0.key, $0.value.name) },
                        current: r.theme, swatch: { tokens.themes[$0]?.primary })
                chipRow(L10n("Font"), values: tokens.font_pairs.sorted { $0.key < $1.key }.map { ($0.key, $0.value.name ?? $0.value.vibe ?? $0.key) }, current: r.pair, swatch: nil)
                chipRow(L10n("Density"), values: tokens.density.sorted { $0.key < $1.key }.map { ($0.key, $0.value.name) }, current: r.density, swatch: nil)
            }
            .modifier(PP.cardBG())
            .padding(.vertical, 10)
        }
    }
    private func chipRow(_ label: String, values: [(String, String)], current: String, swatch: ((String) -> String?)?) -> some View {
        HStack(spacing: 8) {
            Text(label).font(PP.font(12)).foregroundColor(PP.textLow).frame(width: 34, alignment: .leading)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(values, id: \.0) { key, name in
                        Button {
                            attrs = TemplateAttrs(theme: label == L10n("Color") ? key : (resolved?.theme ?? ""),
                                                  pair: label == L10n("Font") ? key : (resolved?.pair ?? ""),
                                                  density: label == L10n("Density") ? key : (resolved?.density ?? ""))
                            TemplateAttrs.saveLastUsed(attrs!)
                        } label: {
                            HStack(spacing: 4) {
                                if let hex = swatch?(key) {
                                    Circle().fill(Color(hexString: hex)).frame(width: 10, height: 10)
                                }
                                Text(name).font(PP.font(11))
                            }
                            .padding(.horizontal, 9).padding(.vertical, 5)
                            .background(Capsule().fill(key == current ? PP.accent.opacity(0.22) : PP.bgCardHi))
                            .foregroundColor(key == current ? PP.accentText : PP.textMid)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
    }

    // MARK: ⑤ ATS 徽章行（A 级「解析友好」；B 级必显「人看优先——建议投递预演验证」）
    @ViewBuilder
    private var badgeRow: some View {
        if let s = selected {
            HStack(spacing: 8) {
                if s.tier == "A" {
                    Label(L10n("Parsing friendly"), systemImage: "checkmark.seal.fill")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.green)
                } else {
                    Label(L10n("People’s views are given priority – it is recommended to submit a preview for verification"), systemImage: "exclamationmark.triangle.fill")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.yellow)
                }
                Spacer()
            }
            .padding(10)
            .background(RoundedRectangle(cornerRadius: 10).fill((s.tier == "A" ? PP.green : PP.yellow).opacity(0.1)))
        }
    }

    // MARK: ⑥ 导出（挂墙口径 FR-50-96：选模板/预览免费，导出统一墙；无新增墙位）
    private var exportBar: some View {
        Button {
            exportTapped()
        } label: {
            PPPrimaryButton(title: exportBusy ? L10n("Generating…") : (format == "pdf" ? L10n("Export PDF") : L10n("Export DOCX")), loading: exportBusy, height: 48)
        }
        .buttonStyle(.plain)
        .disabled(exportBusy)
    }

    private func exportTapped() {
        // FR-50-82：统一权益检查（付费可导出；免费 → P50-06 统一墙文案「报告已完整生成——付费解锁导出与无限面试」）
        if !app.isPaid {
            // v9.15.2：sheet 内部对 environment showPaywall 的写入在部分 iOS 版本不生效
            //（实测导出无反应）；改为本视图直接呈现付费墙。
            showUpgrade = true
            return
        }
        exportNow()
    }

    private func exportNow() {
        guard let s = selected, let t = tokens, let c = content, let a = resolved else { return }
        if isSample { showToast(L10n("The sample preview cannot be exported; it can be exported after generating the resume.")); return }
        app.track("feature_used", ["feature": "resume_export", "format": format])
        exportBusy = true
        Task { @MainActor in
            defer { exportBusy = false }
            let safe = (c.name ?? versionName).replacingOccurrences(of: "/", with: "-")
            let url: URL
            if format == "pdf" {
                let data = ResumePDFRenderer(spec: s, tokens: t, attrs: a, content: c).renderPDFData()
                url = FileManager.default.temporaryDirectory.appendingPathComponent("\(safe)-\(s.slug).pdf")
                do { try data.write(to: url) } catch { showToast(L10n("Write failed: {0}", error.localizedDescription)); return }
            } else {
                let data = DocxWriter(spec: s, tokens: t, attrs: a, content: c).write()
                url = FileManager.default.temporaryDirectory.appendingPathComponent("\(safe)-\(s.slug).docx")
                do { try data.write(to: url) } catch { showToast(L10n("Write failed: {0}", error.localizedDescription)); return }
            }
            // v9.15.2：导出 PDF 必须带可解析文本层（ATS 标准）——本地 PDFKit 回读自检，失败不交付。
            if format == "pdf", let data = try? Data(contentsOf: url), let doc = PDFDocument(data: data),
               let text = doc.string, text.trimmingCharacters(in: .whitespacesAndNewlines).count > 50 {
                // 文本层存在
            } else if format == "pdf" {
                showToast(L10n("PDF text layer validation failed (export aborted)"))
                return
            }
            // 每版本模板持久化（resume_history.template_id/attrs——服务器端点见 v50_routes）
            Task { await saveTemplateChoice(spec: s, attrs: a) }
            onExported?(url)
            shareItem = ShareItem(url: url)
        }
    }

    private func saveTemplateChoice(spec: TemplateSpec, attrs: TemplateAttrs) async {
        struct SaveBox: Codable { var template_id: String? }
        let r: APIResult<SaveBox> = await app.api.request(
            "POST", "/api/resume/version/\(versionID)/template",
            body: ["template_id": spec.id,
                   "template_attrs": ["theme": attrs.theme, "pair": attrs.pair, "density": attrs.density]])
        // r45d：回执带 template_id 时回显“实际使用”；与服务端不一致要提示，不静默。
        if case .ok(let box) = r, let used = box.template_id, !used.isEmpty {
            if used == spec.id {
                showToast(L10n("Saved · using {0}", used))
            } else {
                showToast(L10n("Server used {0} instead of {1} — please check the template.", used, spec.id))
            }
        }
    }

    struct ShareItem: Identifiable { let id = UUID(); let url: URL }

    struct TemplateShareSheet: UIViewControllerRepresentable {
        let url: URL
        func makeUIViewController(context: Context) -> UIActivityViewController {
            UIActivityViewController(activityItems: [url], applicationActivities: nil)
        }
        func updateUIViewController(_ vc: UIActivityViewController, context: Context) {}
    }

    // MARK: 分页全屏预览（真实分页——PDFKit PDFView）
    private var previewSheet: some View {
        Group {
            if let s = selected, let t = tokens, let c = content, let a = resolved {
                let data = ResumePDFRenderer(spec: s, tokens: t, attrs: a, content: c).renderPDFData()
                PDFKitView(data: data).ignoresSafeArea()
            }
        }
    }
    struct PDFKitView: UIViewRepresentable {
        let data: Data
        func makeUIView(context: Context) -> PDFView {
            let v = PDFView()
            v.document = PDFDocument(data: data)
            v.autoScales = true
            return v
        }
        func updateUIView(_ uiView: PDFView, context: Context) {}
    }

    // MARK: 数据装载 + 校验（D50-W8-03：20 模板 schema 校验零错误才进货架）
    private static func firstMatch(_ pattern: String, in text: String) -> String? {
        guard let re = try? NSRegularExpression(pattern: pattern) else { return nil }
        let ns = text as NSString
        guard let m = re.firstMatch(in: text, range: NSRange(location: 0, length: ns.length)) else { return nil }
        if m.numberOfRanges > 1, m.range(at: 1).location != NSNotFound {
            return ns.substring(with: m.range(at: 1)).trimmingCharacters(in: .whitespaces)
        }
        return ns.substring(with: m.range).trimmingCharacters(in: .whitespaces)
    }

    private func load() async {
        let all = TemplateSpec.loadAll()
        guard let t = TemplateTokens.load() else { showToast(L10n("Template value field loading failed")); return }
        let errors = TemplateSpec.validate(all, tokens: t)
        if !errors.isEmpty {
            showToast(L10n("Template verification exception {0} item - bad templates have been filtered", errors.count))
        }
        specs = all.filter { s in !errors.contains(where: { $0.hasPrefix(s.id + " ") }) }
        tokens = t
        // v5.1.8：优先用 S57 结构化结果（缓存到该版本），失败回退本地规则解析
        let cacheKey = "pp.template.content.\(versionID).\(direction ?? "")"
        if let raw = UserDefaults.standard.string(forKey: cacheKey),
           let data = raw.data(using: .utf8),
           let cached = try? JSONDecoder().decode(ResumeContent.self, from: data) {
            content = cached
        } else {
            content = ResumeContent.parse(versionFullText: fullText)
            let trimmed = fullText.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.hasPrefix("{"), !trimmed.isEmpty {
                let r: APIResult<ResumeContent> = await app.api.request("POST", "/api/resume/structure",
                                                                        body: ["text": fullText, "direction": direction ?? ""])
                if case .ok(let c) = r {
                    content = c
                    if let d = try? JSONEncoder().encode(c), let raw = String(data: d, encoding: .utf8) {
                        UserDefaults.standard.set(raw, forKey: cacheKey)
                    }
                }
            }
        }
        if var c = content {
            c = ResumeTextParser.enrichEducation(c)
            // v9.15.2：S57/本地解析可能只给 name/headline/location；从版本全文兜底补
            // 邮箱/手机（标准简历必须有联系方式，否则导出 PDF 不合格）。
            var contact = c.contact ?? ResumeContent.Contact()
            if (contact.email ?? "").isEmpty, let e = Self.firstMatch(#"[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}"#, in: fullText) {
                contact.email = e
            }
            if (contact.phone ?? "").isEmpty, let p = Self.firstMatch(#"(?:\+?86[\s-]?)?1[3-9]\d{9}"#, in: fullText) {
                contact.phone = p
            }
            // 脱敏手机号（PDF/OCR 常见 137****2468）也要进标准简历头部
            if (contact.phone ?? "").isEmpty, let p = Self.firstMatch(#"1[3-9]\d{0,2}[\*＊]{2,}\d{4}"#, in: fullText) {
                contact.phone = p
            }
            if (contact.location ?? "").isEmpty, let l = Self.firstMatch(#"(?:现居|所在地)[：:]\s*([^\n|｜]{1,20})"#, in: fullText) {
                contact.location = l
            }
            c.contact = contact
            content = c
        }
        // v5.3：合并用户在「教育详情」里保存的覆盖
        struct EduBox: Codable { let education: [ResumeContent.Education]? }
        let er: APIResult<EduBox> = await app.api.request("GET", "/api/resume/version/\(versionID)/education")
        if case .ok(let eb) = er, let saved = eb.education, !saved.isEmpty {
            content?.education = saved
        }
        if content?.isEmptyContent == true {
            // 用户口径：模板页先给一个英文示例简历看版式，不要空白
            content = ResumeContent.loadSample() ?? ResumeContent.placeholderSample()
            isSample = true
            showToast(L10n("Currently a sample preview; your content will be displayed after generating the resume"))
        }
        // 恢复上次选择/该版本已保存的模板
        if let saved = UserDefaults.standard.string(forKey: "pp.template.\(versionID)"),
           specs.contains(where: { $0.id == saved }) {
            selectedID = saved
        }
        if let r = resolved { attrs = r }
        // 资历画像（FR-50-103 货架排序信号源——stage1 下发后持久化；此处读取）
        if UserDefaults.standard.string(forKey: "pp.profile") == nil {
            UserDefaults.standard.set("mid", forKey: "pp.profile")
        }
    }

    private func select(_ s: TemplateSpec) {
        selectedID = s.id
        attrs = TemplateAttrs.resolved(spec: s, override: nil, lastUsed: TemplateAttrs.loadLastUsed())
        UserDefaults.standard.set(s.id, forKey: "pp.template.\(versionID)")
        var recent = recentIDs.filter { $0 != s.id }
        recent.insert(s.id, at: 0)
        recent = Array(recent.prefix(5))
        recentIDs = recent
        UserDefaults.standard.set(recent, forKey: "pp.template.recent")
        TemplateAttrs.saveLastUsed(attrs!)
    }

    private func thumbnail(spec: TemplateSpec, tokens: TemplateTokens, attrs: TemplateAttrs, content: ResumeContent) -> UIImage? {
        ResumePDFRenderer(spec: spec, tokens: tokens, attrs: attrs, content: content).firstPageThumbnail()
    }

    private func showToast(_ t: String) {
        withAnimation { toast = t }
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 2_400_000_000)
            withAnimation { toast = nil }
        }
    }
}

// MARK: - 小工具

extension ResumeContent {
    var isEmptyContent: Bool {
        let hasAny = !(summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !(experience ?? []).isEmpty || !(education ?? []).isEmpty || !(skills ?? []).isEmpty
            || !(custom_sections ?? []).isEmpty
        return !hasAny
    }
}

extension Color {
    init(hexString hex: String) {
        var h = hex
        if h.hasPrefix("#") { h.removeFirst() }
        var v: UInt64 = 0
        Scanner(string: h).scanHexInt64(&v)
        self.init(red: Double((v >> 16) & 0xFF) / 255,
                  green: Double((v >> 8) & 0xFF) / 255,
                  blue: Double(v & 0xFF) / 255)
    }
}

extension ResumeContent {
    /// 资源缺失时的英文占位示例（只用于模板预览，不用于导出）。
    static func placeholderSample() -> ResumeContent {
        ResumeContent(
            name: "Alex Morgan",
            headline: "Product Manager | San Francisco, CA",
            contact: ResumeContent.Contact(email: "alex.morgan@example.com", phone: "(415) 555-0138", location: "San Francisco, CA"),
            summary: "Product manager with 6+ years of experience shipping B2B SaaS products. Led cross-functional teams, ran discovery, and improved activation and retention through data-informed iteration.",
            skills: ["Product Discovery", "Roadmapping", "SQL", "A/B Testing", "Stakeholder Management"],
            experience: [
                ResumeContent.Experience(company: "Northstar Labs", org: nil, title: "Senior Product Manager", location: "San Francisco, CA", dates: "2022 - Present", bullets: ["Owned the core workflow product used by 40k monthly active users.", "Shipped 3 major releases, improving activation by 18%.", "Partnered with design and engineering on quarterly roadmaps."]),
                ResumeContent.Experience(company: "Brightline SaaS", org: nil, title: "Product Manager", location: "Remote", dates: "2019 - 2022", bullets: ["Launched an onboarding redesign that cut time-to-value by 30%.", "Built a weekly metrics review adopted by the leadership team."])
            ],
            projects: [ResumeContent.Project(name: "Self-serve onboarding", detail: "Placeholder project description showing how a two-line project block looks in this template.", dates: "2023")],
            education: [ResumeContent.Education(school: "University of California, Berkeley", degree: "B.A. Economics", dates: "2013 - 2017", detail: nil, details: nil)],
            certifications: nil, languages: nil, custom_sections: nil, course_suggestion: nil
        )
    }
}
