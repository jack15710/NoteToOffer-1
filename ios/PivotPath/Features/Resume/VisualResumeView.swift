// VisualResumeView.swift — r70 视觉版简历（打印/面试用）。
//
// 数据同源：服务端 `GET /api/resume/rewrites/{id}/visual?template=&paper=` 直接返回
// 与 ATS PDF 同一份结构化 resume 的 HTML（内联 CSS、无 JS/外部资源）。
// 本页只做预览与导出：6 模板横向切换 + WKWebView 实时预览 + 导出 PDF / 打印；不做购买限制。
import SwiftUI
import WebKit
import UIKit

struct VisualTemplateInfo: Identifiable, Equatable {
    let id: String
    let nameEN: String
    let nameZH: String

    var displayName: String {
        LocalizationManager.shared.isChinese ? nameZH : nameEN
    }
}

enum VisualTemplateCatalog {
    /// 服务器不可达时的兜底；服务端 /api/resume/visuals 返回完整 20 个（含 Kimi 风）。
    static let all: [VisualTemplateInfo] = [
        .init(id: "classic_serif", nameEN: "Classic Serif", nameZH: "经典衬线"),
        .init(id: "executive_sidebar", nameEN: "Executive Sidebar", nameZH: "高管侧栏"),
        .init(id: "editorial", nameEN: "Editorial", nameZH: "杂志双栏"),
        .init(id: "timeline", nameEN: "Timeline", nameZH: "竖向时间轴"),
        .init(id: "bold_header", nameEN: "Bold Header", nameZH: "大标题"),
        .init(id: "modern_grid", nameEN: "Modern Grid", nameZH: "现代网格"),
        .init(id: "classic_serif_navy", nameEN: "Classic Serif · Navy", nameZH: "经典衬线 · 藏青"),
        .init(id: "executive_sidebar_burgundy", nameEN: "Executive Sidebar · Burgundy", nameZH: "高管侧栏 · 勃艮第"),
        .init(id: "bold_header_burgundy", nameEN: "Bold Header · Burgundy", nameZH: "大标题 · 勃艮第"),
        .init(id: "modern_grid_navy", nameEN: "Modern Grid · Navy", nameZH: "现代网格 · 藏青"),
        .init(id: "kimi_teal_sidebar", nameEN: "Teal Sidebar", nameZH: "青绿侧栏"),
        .init(id: "kimi_indigo_sidebar", nameEN: "Indigo Sidebar", nameZH: "靛蓝侧栏"),
        .init(id: "kimi_warmgray_sidebar", nameEN: "Warm Gray Sidebar", nameZH: "暖灰侧栏"),
        .init(id: "kimi_orange_sidebar", nameEN: "Warm Orange Sidebar", nameZH: "暖橙侧栏"),
        .init(id: "kimi_turquoise_sidebar", nameEN: "Turquoise Sidebar", nameZH: "绿松石侧栏"),
        .init(id: "kimi_rose_block", nameEN: "Rose Block", nameZH: "玫瑰色块"),
        .init(id: "kimi_navy_copper_sidebar", nameEN: "Navy Copper Sidebar", nameZH: "藏青铜色侧栏"),
        .init(id: "kimi_plum_band", nameEN: "Plum Band", nameZH: "梅紫色带"),
        .init(id: "kimi_coral_lines", nameEN: "Coral Lines", nameZH: "珊瑚线条"),
        .init(id: "kimi_brown_gold", nameEN: "Brown & Gold", nameZH: "棕金"),
    ]
}

struct VisualResumeView: View {
    let rewriteID: String
    /// r116：从「1+1 预览」进入时指定打印模板。
    var initialTemplateID: String? = nil

    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var app: AppState

    @State private var templateID = "classic_serif"
    @State private var templates: [VisualTemplateInfo] = VisualTemplateCatalog.all
    @State private var paper = "letter"   // 北美默认 Letter；A4 仍可选
    @State private var webView = WKWebView(frame: .zero)
    @State private var loading = true
    @State private var exporting = false
    @State private var error: String?
    @State private var shareItem: V71ShareItem?

    private var selectedTemplate: VisualTemplateInfo {
        templates.first(where: { $0.id == templateID }) ?? templates.first ?? VisualTemplateCatalog.all[0]
    }

    var body: some View {
        VStack(spacing: 0) {
            templateStrip
            Divider()
            paperBar
            Divider()
            ZStack {
                VisualResumeWebView(webView: webView, loading: $loading)
                if loading {
                    ProgressView().tint(PP.accentText)
                }
            }
            .background(Color.white)
            Divider()
            bottomBar
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Visual resume"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                Button(L10n("Done")) { dismiss() }
            }
        }
        .onAppear {
            if let t = initialTemplateID, !t.isEmpty { templateID = t }
            reload()
            Task { await loadTemplates() }
        }
        .onChange(of: templateID) { _, _ in reload() }
        .onChange(of: paper) { _, _ in reload() }
        .sheet(item: $shareItem) { item in
            V71ShareSheet(url: item.url)
        }
    }

    // 20 模板横向卡片（缩略预览用纯 SwiftUI 示意图，不加载网络图片）
    private var templateStrip: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 10) {
                ForEach(templates) { tpl in
                    Button {
                        templateID = tpl.id
                    } label: {
                        VStack(spacing: 6) {
                            VisualTemplateThumb(templateID: tpl.id, selected: tpl.id == templateID)
                                .frame(width: 108, height: 66)
                            Text(tpl.displayName)
                                .font(.system(size: 10, weight: tpl.id == templateID ? .semibold : .regular))
                                .foregroundColor(tpl.id == templateID ? PP.accentText : PP.textMid)
                                .lineLimit(1)
                        }
                        .padding(7)
                        .background(tpl.id == templateID ? PP.accentSoft : PP.bgCard)
                        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .stroke(tpl.id == templateID ? PP.accentText.opacity(0.65) : PP.hairline, lineWidth: 1)
                        )
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("visual.template.\(tpl.id)")
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
        }
        .background(PP.bg)
    }

    private var paperBar: some View {
        HStack(spacing: 10) {
            Text(L10n("Paper")).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textMid)
            Picker(L10n("Paper"), selection: $paper) {
                Text("A4").tag("a4")
                Text("Letter").tag("letter")
            }
            .pickerStyle(.segmented)
            .frame(maxWidth: 190)
            Spacer()
            Text(L10n("1–2 pages · print-ready"))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .background(PP.bg)
    }

    private var bottomBar: some View {
        VStack(spacing: 7) {
            if let error {
                Text(error).font(.system(size: 11)).foregroundColor(PP.red)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            HStack(spacing: 10) {
                Button {
                    exportPDF()
                } label: {
                    Label(exporting ? L10n("Generating…") : L10n("Export PDF"),
                          systemImage: "square.and.arrow.down")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .background(PP.accent.opacity(loading || exporting ? 0.5 : 1))
                        .clipShape(RoundedRectangle(cornerRadius: 11))
                }
                .buttonStyle(.plain)
                .disabled(loading || exporting)
                Button {
                    printPage()
                } label: {
                    Label(L10n("Print"), systemImage: "printer")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundColor(PP.textHi)
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .background(PP.bgCard)
                        .clipShape(RoundedRectangle(cornerRadius: 11))
                        .overlay(RoundedRectangle(cornerRadius: 11).stroke(PP.hairline, lineWidth: 1))
                }
                .buttonStyle(.plain)
                .disabled(loading || exporting)
            }
            Text(L10n("Same content as your ATS resume; this visual version is for printing and interviews."))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(PP.bg)
    }

    /// 服务端注册表：6 基础 + 4 配色变体 + 10 Kimi（若已上线）= 20。
    private func loadTemplates() async {
        let r: APIResult<VisualTemplateListBox> = await app.api.request("GET", "/api/resume/visuals")
        guard case .ok(let box) = r, !box.templates.isEmpty else { return }
        let mapped = box.templates.map {
            VisualTemplateInfo(id: $0.id, nameEN: $0.name_en ?? $0.name, nameZH: $0.name_zh ?? $0.name)
        }
        templates = mapped
        if !mapped.contains(where: { $0.id == templateID }) {
            templateID = mapped[0].id
        }
    }

    private func reload() {
        guard let token = app.api.accessToken, !token.isEmpty else {
            error = L10n("Please sign in again to preview the visual resume.")
            loading = false
            return
        }
        var components = URLComponents(url: app.api.baseURL, resolvingAgainstBaseURL: false)
        components?.path = "/api/resume/rewrites/\(rewriteID)/visual"
        components?.queryItems = [
            URLQueryItem(name: "template", value: templateID),
            URLQueryItem(name: "paper", value: paper),
        ]
        guard let url = components?.url else {
            error = L10n("Could not build the preview URL.")
            loading = false
            return
        }
        var req = URLRequest(url: url)
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.cachePolicy = .reloadIgnoringLocalCacheData
        error = nil
        loading = true
        webView.load(req)
    }

    private func exportPDF() {
        guard !loading else { return }
        exporting = true
        error = nil
        // UIPrintPageRenderer 走 print media，A4/Letter 纸张与 @page 一致；
        // 比直接 createPDF 更可靠地遵守所选纸张（仍是 WebKit 的打印渲染）。
        guard let data = renderPrintPDF() else {
            exporting = false
            error = L10n("Could not export the visual resume. Try again.")
            return
        }
        let name = "resume-visual-\(templateID)-\(paper).pdf"
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
        do {
            try data.write(to: url, options: .atomic)
            exporting = false
            shareItem = V71ShareItem(url: url)
        } catch {
            exporting = false
            self.error = L10n("Could not write the PDF file.")
        }
    }

    private func renderPrintPDF() -> Data? {
        let pointsPerInch: CGFloat = 72
        let mm: CGFloat = pointsPerInch / 25.4
        let paperSize = paper == "letter"
            ? CGSize(width: 8.5 * pointsPerInch, height: 11 * pointsPerInch)
            : CGSize(width: 210 * mm, height: 297 * mm)
        let margin = 12 * mm
        let paperRect = CGRect(origin: .zero, size: paperSize)
        let printableRect = paperRect.insetBy(dx: margin, dy: margin)
        let renderer = UIPrintPageRenderer()
        renderer.addPrintFormatter(webView.viewPrintFormatter(), startingAtPageAt: 0)
        renderer.setValue(NSValue(cgRect: paperRect), forKey: "paperRect")
        renderer.setValue(NSValue(cgRect: printableRect), forKey: "printableRect")
        renderer.prepare(forDrawingPages: NSRange(location: 0, length: renderer.numberOfPages))
        guard renderer.numberOfPages > 0 else { return nil }
        let data = NSMutableData()
        UIGraphicsBeginPDFContextToData(data, paperRect, nil)
        defer { UIGraphicsEndPDFContext() }
        for page in 0..<renderer.numberOfPages {
            UIGraphicsBeginPDFPage()
            renderer.drawPage(at: page, in: paperRect)
        }
        return data as Data
    }

    private func printPage() {
        guard !loading else { return }
        let info = UIPrintInfo.printInfo()
        info.outputType = .general
        info.jobName = "NoteToOffer Visual Resume"
        let controller = UIPrintInteractionController.shared
        controller.printInfo = info
        controller.printFormatter = webView.viewPrintFormatter()
        controller.present(animated: true, completionHandler: nil)
    }
}

// MARK: - WKWebView wrapper

struct VisualResumeWebView: UIViewRepresentable {
    let webView: WKWebView
    @Binding var loading: Bool

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> WKWebView {
        webView.navigationDelegate = context.coordinator
        webView.isOpaque = false
        webView.backgroundColor = .white
        webView.scrollView.backgroundColor = .white
        return webView
    }

    func updateUIView(_ uiView: WKWebView, context: Context) {
        // r118：页面默认 Letter（216mm ≈ 816px @96dpi），按容器宽度缩放到可见宽度。
        guard !loading, uiView.bounds.width > 1 else { return }
        let target = min(1.0, uiView.bounds.width / 816.0)
        if target < 0.999, abs(uiView.scrollView.zoomScale - target) > 0.01 {
            uiView.scrollView.minimumZoomScale = 0.2
            uiView.scrollView.setZoomScale(target, animated: false)
        }
    }

    final class Coordinator: NSObject, WKNavigationDelegate {
        var parent: VisualResumeWebView
        init(_ parent: VisualResumeWebView) { self.parent = parent }

        private var fitAttempts = 0

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            parent.loading = false
            fitAttempts = 0
            fitToWidth(webView)
        }

        /// r116：A4 页面默认 1:1 会超出手机宽度（只看到一角）。按容器宽度缩放到整页宽。
        private func fitToWidth(_ webView: WKWebView) {
            guard webView.bounds.width > 1 else {
                // SwiftUI 布局尚未完成：等一帧再试（最多 ~1s）。
                if fitAttempts < 6 {
                    fitAttempts += 1
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [weak self, weak webView] in
                        guard let self, let webView else { return }
                        self.fitToWidth(webView)
                    }
                }
                return
            }
            webView.evaluateJavaScript("Math.max(document.documentElement.scrollWidth, document.body.scrollWidth)") { value, _ in
                guard let width = value as? Double, width > 0 else { return }
                let scale = min(1.0, webView.bounds.width / CGFloat(width))
                if scale < 0.999 {
                    webView.pageZoom = scale
                }
            }
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            parent.loading = false
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            parent.loading = false
        }
    }
}

// MARK: - 缩略示意（非网络图片；足够区分 6 个版式）

struct VisualTemplateThumb: View {
    let templateID: String
    let selected: Bool

    var body: some View {
        GeometryReader { geo in
            let w = geo.size.width
            let h = geo.size.height
            ZStack(alignment: .topLeading) {
                RoundedRectangle(cornerRadius: 4).fill(Color.white)
                switch templateID {
                case "executive_sidebar":
                    HStack(spacing: 0) {
                        Rectangle().fill(Color(white: 0.91)).frame(width: w * 0.34)
                        VStack(alignment: .leading, spacing: 3) {
                            thumbLine(w * 0.55, h: 3, dark: true)
                            thumbLine(w * 0.72, h: 2)
                            thumbLine(w * 0.62, h: 2)
                            thumbLine(w * 0.7, h: 2)
                        }
                        .padding(5)
                    }
                case "editorial":
                    VStack(alignment: .leading, spacing: 3) {
                        thumbLine(w * 0.66, h: 5, dark: true)
                        HStack(alignment: .top, spacing: 5) {
                            VStack(alignment: .leading, spacing: 3) {
                                thumbLine(w * 0.25, h: 2)
                                thumbLine(w * 0.25, h: 2)
                                thumbLine(w * 0.2, h: 2)
                            }
                            Rectangle().fill(Color(white: 0.88)).frame(width: 1)
                            VStack(alignment: .leading, spacing: 3) {
                                thumbLine(w * 0.35, h: 2)
                                thumbLine(w * 0.35, h: 2)
                                thumbLine(w * 0.3, h: 2)
                                thumbLine(w * 0.35, h: 2)
                            }
                        }
                    }
                    .padding(6)
                case "timeline":
                    VStack(alignment: .leading, spacing: 4) {
                        thumbLine(w * 0.55, h: 4, dark: true)
                        ForEach(0..<3, id: \.self) { i in
                            HStack(alignment: .top, spacing: 4) {
                                Circle().fill(Color(white: 0.45)).frame(width: 4, height: 4)
                                VStack(alignment: .leading, spacing: 2) {
                                    thumbLine(w * 0.44, h: 2, dark: i == 0)
                                    thumbLine(w * 0.35, h: 2)
                                }
                            }
                            .padding(.leading, 2)
                        }
                    }
                    .padding(6)
                case "bold_header":
                    VStack(alignment: .leading, spacing: 4) {
                        Rectangle().fill(Color(white: 0.89)).frame(height: h * 0.36)
                            .overlay(alignment: .leading) {
                                thumbLine(w * 0.58, h: 5, dark: true).padding(.leading, 6)
                            }
                        thumbLine(w * 0.6, h: 2)
                        thumbLine(w * 0.5, h: 2)
                        thumbLine(w * 0.55, h: 2)
                    }
                case "modern_grid":
                    VStack(alignment: .leading, spacing: 4) {
                        thumbLine(w * 0.58, h: 4, dark: true)
                        LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 3) {
                            ForEach(0..<4, id: \.self) { _ in
                                RoundedRectangle(cornerRadius: 2).fill(Color(white: 0.93)).frame(height: h * 0.2)
                            }
                        }
                    }
                    .padding(6)
                default:
                    VStack(spacing: 3) {
                        thumbLine(w * 0.5, h: 5, dark: true)
                        thumbLine(w * 0.36, h: 2)
                        thumbLine(w * 0.72, h: 2)
                        thumbLine(w * 0.62, h: 2)
                        thumbLine(w * 0.74, h: 2)
                        thumbLine(w * 0.55, h: 2)
                    }
                    .padding(7)
                }
            }
            .overlay(
                RoundedRectangle(cornerRadius: 4)
                    .stroke(selected ? PP.accentText.opacity(0.5) : Color(white: 0.82), lineWidth: 0.8)
            )
        }
    }

    private func thumbLine(_ width: CGFloat, h: CGFloat, dark: Bool = false) -> some View {
        RoundedRectangle(cornerRadius: h / 2)
            .fill(dark ? Color(white: 0.25) : Color(white: 0.72))
            .frame(width: max(4, width), height: max(1, h))
    }
}


struct VisualTemplateDTO: Decodable {
    let id: String
    let name: String
    let name_en: String?
    let name_zh: String?
}

struct VisualTemplateListBox: Decodable {
    let templates: [VisualTemplateDTO]
    let count: Int?
}
