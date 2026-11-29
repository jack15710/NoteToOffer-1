// ResumePDFPreview.swift — r110：A4 PDF 预览（PDFKit）。
//
// 预览必须与导出同源：直接显示服务端 `/preview.pdf` 返回的同一份 PDF，
// 不再走 visual HTML（那是另一套模板，预览会与成品不一致）。
import SwiftUI
import PDFKit

/// 只读 A4 PDF 预览（纵向连续翻页、自动缩放、可捏合）。
struct ResumePDFPreview: UIViewRepresentable {
    let document: PDFDocument?

    func makeUIView(context: Context) -> PDFView {
        let v = PDFView()
        v.autoScales = true
        v.displayMode = .singlePageContinuous
        v.displayDirection = .vertical
        v.backgroundColor = .white
        v.document = document
        return v
    }

    func updateUIView(_ uiView: PDFView, context: Context) {
        if uiView.document !== document {
            uiView.document = document
        }
    }
}

/// 加载预览 PDF：带 Bearer 拉数据 → PDFDocument。
@MainActor
final class ResumePDFLoader: ObservableObject {
    @Published var document: PDFDocument?
    @Published var loading = false
    @Published var error: String?

    private var task: URLSessionDataTask?

    func load(baseURL: URL, rewriteID: String, templateID: String, token: String) {
        task?.cancel()
        guard var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else { return }
        components.path = "/api/resume/rewrites/\(rewriteID)/preview.pdf"
        components.queryItems = [
            URLQueryItem(name: "template_id", value: templateID),
            URLQueryItem(name: "paper", value: "a4"),
        ]
        guard let url = components.url else { return }
        var req = URLRequest(url: url)
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.cachePolicy = .reloadIgnoringLocalCacheData
        loading = true
        error = nil
        task = URLSession.shared.dataTask(with: req) { [weak self] data, resp, err in
            Task { @MainActor in
                guard let self else { return }
                self.loading = false
                if let err {
                    self.error = err.localizedDescription
                    return
                }
                guard let data, let doc = PDFDocument(data: data) else {
                    let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
                    self.error = "PDF 预览加载失败（HTTP \(code)）"
                    return
                }
                self.document = doc
            }
        }
        task?.resume()
    }
}
