// LegalWebView.swift — r70 上架合规：内置 Safari 打开隐私政策/服务条款（不离开 App）。
import SwiftUI
import SafariServices

struct LegalWebView: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController {
        SFSafariViewController(url: url)
    }

    func updateUIViewController(_ uiViewController: SFSafariViewController, context: Context) {}
}
