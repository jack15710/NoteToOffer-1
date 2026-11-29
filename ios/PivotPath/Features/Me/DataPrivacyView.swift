// DataPrivacyView.swift — 数据与隐私页（v4.5 P-03）：随记原文导出 / 全部数据导出 / 删除账号。
//
// 信任契约（04 §6.6/§10）：导出 = 原文逐字（JSON 落临时文件 → 系统分享）；删除 = 服务端单事务级联全删。
// 「我的」页入口（订阅区之后）；删除成功本地清 token/缓存并强制回登录（服务端 sessions 随级联删除失效）。
import SwiftUI

struct DataPrivacyView: View {
    @EnvironmentObject var app: AppState
    @State private var shareURL: URL?
    @State private var busyExport = 0        // 0=闲 1=随记 2=全部（防双击）
    @State private var exportErr: String?
    @State private var showDeleteConfirm = false
    @State private var deleting = false
    @State private var legalDoc: LegalDocument?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let exportErr {
                    Label(exportErr, systemImage: "exclamationmark.triangle.fill")
                        .font(PP.font(12)).foregroundColor(PP.red)
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(PP.red.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 10)))
                }

                legalCard
                captureExportCard
                allExportCard
                deleteAccountCard

                Text(L10n("Exported content = the original text you see; server-side auxiliary data such as summary and confidence are not exported."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Data & privacy"))
        .navigationBarTitleDisplayMode(.inline)
        .sheet(item: Binding(get: { shareURL.map { ShareFileBox(url: $0) } },
                             set: { shareURL = $0?.url })) { box in
            ShareSheet(items: [box.url])
        }
        // 删除账号确认 sheet（V-4 逐字文案）
        .sheet(isPresented: $showDeleteConfirm) { deleteConfirmSheet }
        // r70：隐私政策 / 服务条款（SFSafariViewController，内置浏览器）
        .sheet(item: $legalDoc) { doc in
            LegalWebView(url: legalURL(doc))
                .ignoresSafeArea()
        }
    }

    // MARK: ⓪ 法律文档（App Store 5.1.1）
    private var legalCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label(L10n("Privacy Policy · Terms of Service"), systemImage: "lock.doc.fill")
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(L10n("How we collect, use, and protect your data, and the rules for using NoteToOffer."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            HStack(spacing: 14) {
                Button(L10n("Privacy Policy")) { legalDoc = .privacy }
                    .font(PP.font(13, .semibold)).foregroundColor(PP.blue)
                Text("·").foregroundColor(PP.textLow)
                Button(L10n("Terms of Service")) { legalDoc = .terms }
                    .font(PP.font(13, .semibold)).foregroundColor(PP.blue)
            }
            .buttonStyle(.plain)
            .frame(minHeight: 40)
        }
        .modifier(PP.cardBG())
    }

    private func legalURL(_ doc: LegalDocument) -> URL {
        var u = app.api.baseURL
        u.appendPathComponent("legal")
        u.appendPathComponent(doc.rawValue)
        return u
    }

    // MARK: ① 随记原文导出

    private var captureExportCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label(L10n("Export the original text of the notes"), systemImage: "square.and.arrow.down.fill")
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Take away at any time: your original note (verbatim) and full resume version (PDF/DOCX). The organized content belongs to your data, and exporting is always free."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .lineSpacing(2)
            Button {
                Task { await exportCaptures() }
            } label: {
                Label(busyExport == 1 ? L10n("Exporting…") : L10n("Export the original text of my notes"),
                      systemImage: "doc.text.fill")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 44)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            .disabled(busyExport != 0)
        }
        .modifier(PP.cardBG())
    }

    // MARK: ② 全部数据导出

    private var allExportCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label(L10n("Export all data"), systemImage: "shippingbox.fill")
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Original text of accompanying notes + full text of all resume versions (JSON file, including server-side export instructions)."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            Button {
                Task { await exportAll() }
            } label: {
                Label(busyExport == 2 ? L10n("Exporting…") : L10n("Export all data"),
                      systemImage: "arrow.down.doc.fill")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.blue)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 44)
                    .background(PP.blue.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            .disabled(busyExport != 0)
        }
        .modifier(PP.cardBG())
    }

    // MARK: ③ 删除账号

    private var deleteAccountCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label(L10n("Delete account"), systemImage: "trash.fill")
                .font(PP.font(15, .bold)).foregroundColor(PP.red)
            Text(L10n("Deleting your account removes your resume versions, notes, interview recordings and transcripts, and profile data. Export your data first if you want a copy. Backups will be purged within 30 days."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .lineSpacing(2)
            Button {
                showDeleteConfirm = true
            } label: {
                Label(L10n("Delete account"), systemImage: "trash.circle.fill")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.red)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 44)
                    .background(PP.red.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
        }
        .modifier(PP.cardBG())
    }

    /// 确认 sheet（文案逐字 V-4 删号版）
    private var deleteConfirmSheet: some View {
        VStack(spacing: 14) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 36)).foregroundColor(PP.red)
            Text(L10n("After deletion, your account, resume version, and notes will all be deleted and cannot be restored. Files that have been exported to the phone are not affected."))
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Text(L10n("Before deleting, export your data if you want a copy. Exported files stay on your device and are not affected by deletion."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Text(L10n("Backups will be purged within 30 days."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
                .multilineTextAlignment(.center)
            Button {
                showDeleteConfirm = false
                Task { await exportAll() }
            } label: {
                Label(L10n("Export all data first"), systemImage: "arrow.down.doc.fill")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.blue)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 44)
                    .background(PP.blue.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            .disabled(deleting)
            Button {
                Task { await deleteAccount() }
            } label: {
                HStack(spacing: 8) {
                    if deleting { ProgressView().tint(PP.red) }
                    Text(deleting ? L10n("Deleting…") : L10n("Delete account"))
                        .font(PP.font(16, .semibold))
                }
                .frame(maxWidth: .infinity)
                .frame(height: 52)
                .background(PP.red.clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
                .foregroundColor(PP.onAccent)
            }
            .disabled(deleting)
            .buttonStyle(.plain)
            Button(L10n("Cancel")) { showDeleteConfirm = false }
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                .frame(minHeight: 44)
        }
        .padding(24)
        .frame(maxWidth: 460)
        .frame(maxWidth: .infinity)
        .background(PP.bg.ignoresSafeArea())
                .presentationDetents([.medium])
    }

    // MARK: 导出动作（GET /api/me/export/* → JSON 临时文件 → 系统分享）

    /// GET /api/me/export/captures → data{captures[], count}
    private func exportCaptures() async {
        busyExport = 1
        defer { busyExport = 0 }
        exportErr = nil
        let r: APIResult<ExportCapturesBox> = await app.api.request("GET", "/api/me/export/captures")
        switch r {
        case .ok(let box):
            shareURL = Self.writeJSON(Self.prettyJSON(box), name: "notetooffer-captures.json")
        case .fail(let e):
            exportErr = e.message.isEmpty ? L10n("Export not successful - try again") : e.message
        }
    }

    /// GET /api/me/export/all → data{captures[], resume_versions[], note}
    private func exportAll() async {
        busyExport = 2
        defer { busyExport = 0 }
        exportErr = nil
        let r: APIResult<ExportAllBox> = await app.api.request("GET", "/api/me/export/all")
        switch r {
        case .ok(let box):
            shareURL = Self.writeJSON(Self.prettyJSON(box), name: "notetooffer-all-data.json")
        case .fail(let e):
            exportErr = e.message.isEmpty ? L10n("Export not successful - try again") : e.message
        }
    }

    /// r126：统一走 DELETE /api/account（AppState.deleteAccount）→ 成功后清 token/作用域回登录页。
    private func deleteAccount() async {
        deleting = true
        defer { deleting = false }
        let r = await app.deleteAccount()
        switch r {
        case .ok:
            showDeleteConfirm = false
            // 账号已删除，不再调用 /api/auth/logout（token 已随会话级联失效）。
            app.completeAccountDeletion()
        case .fail(let e):
            exportErr = e.message.isEmpty ? L10n("Deletion not completed - try again later") : e.message
            showDeleteConfirm = false
        }
    }

    // MARK: 文件工具

    private static func prettyJSON<T: Encodable>(_ v: T) -> Data {
        let enc = JSONEncoder()
        enc.outputFormatting = [.prettyPrinted, .sortedKeys]
        return (try? enc.encode(v)) ?? Data()
    }

    private static func writeJSON(_ data: Data, name: String) -> URL? {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
        do {
            try data.write(to: url)
            return url
        } catch {
            return nil
        }
    }
}

/// 分享载荷（URL Identifiable 包装——ResumeHubView ShareURLBox 同模式）
private struct ShareFileBox: Identifiable {
    let url: URL
    var id: String { url.absoluteString }
}


/// r70 法律文档类型（App 内浏览器打开对应服务端页面）。
enum LegalDocument: String, Identifiable {
    case privacy
    case terms

    var id: String { rawValue }
}
