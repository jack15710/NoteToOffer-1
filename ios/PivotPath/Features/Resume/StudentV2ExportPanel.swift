// StudentV2ExportPanel.swift — 学生 v2 结果/历史导出（v7.1 r40）
//
// 学生 PDF/DOCX 由服务端用 student_resume_history 渲染，不读普通 resume_history；
// JSON/text 保持兼容。下载后写临时文件并走系统 ShareSheet，不复制普通导出 UI。
import SwiftUI
import UIKit

enum StudentV2ExportFile {
    static func save(_ file: DownloadedFile, format: String, template: String) throws -> ExportedFile {
        let ext = format.lowercased()
        var name = URL(fileURLWithPath: file.filename).lastPathComponent
        if name.isEmpty || name == "." || name == "/" {
            name = "student-resume-\(template).\(ext)"
        }
        if ext == "json" && !name.lowercased().hasSuffix(".json") {
            name = "student-resume.json"
        } else if ext == "txt" && !name.lowercased().hasSuffix(".txt") {
            name = "student-resume.txt"
        }
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
        try file.data.write(to: url)
        return ExportedFile(name: name, url: url, bytes: file.data.count)
    }
}

struct StudentV2ExportPanel: View {
    let rewriteID: String
    var historyID: String?

    // r47a：学生导出也用 20 个模板（t01…t20），不再只有 3 个。
    @State private var templateID = StudentV2ExportPanel.allTemplates.first?.id ?? "t01"

    static let allTemplates: [(id: String, name: String, en: String, family: String)] = {
        let specs = TemplateSpec.loadAll()
        if specs.isEmpty {
            return [("t01", "哈佛经典", "ATS Classic", "ats_classic")]
        }
        return specs.map { ($0.id, $0.name, $0.en, $0.family) }
    }()
    @State private var exporting: String?
    @State private var error: String?
    @State private var shareItem: V71ShareItem?
    @State private var exported: ExportedFile?
    @State private var showHistory = false


    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Export student resume"))
                    .font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
            }
            Text(L10n("Student version · PDF / DOCX / JSON / text · 20 single-column ATS-safe templates"))
                .font(.system(size: 10)).foregroundColor(PP.textLow)
            Text(L10n("PDF and DOCX are rendered from this student version only; JSON and text remain available. This is not the normal resume export."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(StudentV2ExportPanel.allTemplates, id: \.id) { t in
                        let zh = LocalizationManager.shared.language == .zhHans
                        Button { templateID = t.id } label: {
                            HStack(spacing: 5) {
                                Text(zh ? t.name : (t.en.isEmpty ? t.name : t.en))
                                    .font(.system(size: 11, weight: templateID == t.id ? .bold : .regular))
                                Text("ATS-safe")
                                    .font(.system(size: 9, weight: .bold))
                                    .foregroundColor(templateID == t.id ? PP.onAccent : PP.green)
                            }
                            .foregroundColor(templateID == t.id ? PP.onAccent : PP.textMid)
                            .padding(.horizontal, 10).padding(.vertical, 6)
                            .background(Capsule().fill(templateID == t.id ? PP.accent : PP.bgCardHi))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("student.export.template.\(t.id)")
                    }
                }
            }

            LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 8) {
                exportButton(L10n("Export PDF"), format: "pdf", icon: "doc.richtext")
                exportButton(L10n("Export DOCX"), format: "docx", icon: "doc.text")
                exportButton(L10n("Export JSON"), format: "json", icon: "curlybraces")
                exportButton(L10n("Export text"), format: "txt", icon: "doc.plaintext")
            }

            Button { showHistory = true } label: {
                HStack(spacing: 4) {
                    Image(systemName: "clock.arrow.circlepath")
                    Text(L10n("Version history and export"))
                }
                .font(.system(size: 12, weight: .semibold))
                .foregroundColor(PP.accentText)
            }
            .accessibilityIdentifier("student.export.history")

            if let file = exported {
                HStack(spacing: 8) {
                    Image(systemName: "checkmark.circle.fill").foregroundColor(PP.green)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L10n("Generated {0}", file.name)).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                        Text(L10n("{0} KB · Can be shared or saved to Files", max(1, file.bytes / 1024)))
                            .font(.system(size: 10)).foregroundColor(PP.textLow)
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
                Text(error).font(.system(size: 11)).foregroundColor(PP.red)
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.red.opacity(0.10))
                    .clipShape(RoundedRectangle(cornerRadius: 8))
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard)
        .clipShape(RoundedRectangle(cornerRadius: 16))
        .sheet(item: $shareItem) { item in
            V71ShareSheet(url: item.url)
        }
        .sheet(isPresented: $showHistory) {
            StudentV2HistoryExportSheet()
        }
    }

    private func exportButton(_ title: String, format: String, icon: String) -> some View {
        Button { export(format) } label: {
            HStack(spacing: 6) {
                if exporting == format {
                    ProgressView().scaleEffect(0.8).tint(PP.onAccent)
                } else {
                    Image(systemName: icon)
                }
                Text(exporting == format ? L10n("Generating…") : title)
                    .lineLimit(1).minimumScaleFactor(0.8)
            }
            .font(.system(size: 12.5, weight: .semibold))
            .foregroundColor(PP.onAccent)
            .frame(maxWidth: .infinity, minHeight: 40)
            .background(PP.accent.opacity(exporting == nil ? 1 : 0.55))
            .clipShape(RoundedRectangle(cornerRadius: 10))
        }
        .buttonStyle(.plain)
        .disabled(exporting != nil)
        .accessibilityIdentifier("student.export.\(format)")
    }

    private func export(_ format: String) {
        guard exporting == nil else { return }
        exporting = format
        error = nil
        Task { @MainActor in
            defer { exporting = nil }
            let r = await StudentResumeV2API.shared.export(rewriteID: rewriteID, historyID: historyID,
                                                           format: format, template: templateID)
            switch r {
            case .ok(let file):
                do {
                    exported = try StudentV2ExportFile.save(file, format: format, template: templateID)
                } catch {
                    self.error = L10n("Write failed: {0}", error.localizedDescription)
                }
            case .fail(let e):
                self.error = StudentV2ErrorCopy.isQuota(e)
                    ? StudentV2ErrorCopy.display(e, feature: "student_generate")
                    : e.message
            }
        }
    }
}

struct StudentV2HistoryExportSheet: View {
    @Environment(\.dismiss) private var dismiss

    @State private var versions: [V71HistoryVersion] = []
    @State private var loading = true
    @State private var error: String?
    @State private var templateID = "ats_classic"
    @State private var exporting: String?
    @State private var shareItem: V71ShareItem?
    @State private var exported: ExportedFile?

    private let templates: [(id: String, name: String)] = [
        ("ats_classic", "ATS Classic"),
        ("modern", "Modern"),
        ("executive", "Executive"),
    ]

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    Text(L10n("Every version is rendered from your student resume history. PDF/DOCX stay on the student line."))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)

                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(templates, id: \.id) { t in
                                Button { templateID = t.id } label: {
                                    Text(t.name)
                                        .font(.system(size: 11, weight: templateID == t.id ? .bold : .regular))
                                        .foregroundColor(templateID == t.id ? PP.onAccent : PP.textMid)
                                        .padding(.horizontal, 10).padding(.vertical, 6)
                                        .background(Capsule().fill(templateID == t.id ? PP.accent : PP.bgCardHi))
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }

                    if loading {
                        ProgressView(L10n("Loading versions…")).tint(PP.accentText)
                    } else if let error {
                        Text(error).font(.system(size: 11)).foregroundColor(PP.red)
                    } else if versions.isEmpty {
                        Text(L10n("No student resume versions yet.")).font(.system(size: 12)).foregroundColor(PP.textMid)
                    } else {
                        ForEach(Array(versions.enumerated()), id: \.element.id) { index, v in
                            versionCard(v, number: versions.count - index)
                        }
                    }

                    if let file = exported {
                        HStack(spacing: 8) {
                            Image(systemName: "checkmark.circle.fill").foregroundColor(PP.green)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(L10n("Generated {0}", file.name)).font(.system(size: 12, weight: .semibold)).foregroundColor(PP.textHi)
                                Text(L10n("{0} KB · Can be shared or saved to Files", max(1, file.bytes / 1024)))
                                    .font(.system(size: 10)).foregroundColor(PP.textLow)
                            }
                            Spacer()
                            Button(L10n("Share")) { shareItem = V71ShareItem(url: file.url) }
                                .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                        }
                        .padding(8).background(PP.green.opacity(0.10)).clipShape(RoundedRectangle(cornerRadius: 8))
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Version history"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
            }
            .task { await load() }
            .sheet(item: $shareItem) { item in V71ShareSheet(url: item.url) }
        }
    }

    private func versionCard(_ v: V71HistoryVersion, number: Int) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(L10n("Version v{0}", number)).font(.system(size: 13, weight: .bold)).foregroundColor(PP.textHi)
                Text(String(v.created_at.prefix(10))).font(.system(size: 10)).foregroundColor(PP.textLow)
                Spacer()
                Text(v.sourceLabel).font(.system(size: 10)).foregroundColor(PP.textMid)
            }
            HStack(spacing: 6) {
                historyButton(v, "pdf", L10n("PDF"), icon: "doc.richtext")
                historyButton(v, "docx", L10n("DOCX"), icon: "doc.text")
                historyButton(v, "json", L10n("JSON"), icon: "curlybraces")
                historyButton(v, "txt", L10n("Text"), icon: "doc.plaintext")
            }
        }
        .padding(10)
        .background(PP.bgCard)
        .clipShape(RoundedRectangle(cornerRadius: 12))
    }

    private func historyButton(_ v: V71HistoryVersion, _ format: String, _ title: String, icon: String) -> some View {
        Button { export(v, format) } label: {
            HStack(spacing: 3) {
                if exporting == "\(v.id)|\(format)" {
                    ProgressView().scaleEffect(0.6).tint(PP.accentText)
                } else {
                    Image(systemName: icon)
                }
                Text(title).lineLimit(1)
            }
            .font(.system(size: 10, weight: .semibold))
            .foregroundColor(PP.accentText)
            .frame(maxWidth: .infinity, minHeight: 30)
            .background(PP.bgCardHi)
            .clipShape(RoundedRectangle(cornerRadius: 7))
        }
        .buttonStyle(.plain)
        .disabled(exporting != nil)
        .accessibilityIdentifier("student.history.export.\(format).\(v.id)")
    }

    private func load() async {
        loading = true
        error = nil
        if case .ok(let box) = await StudentResumeV2API.shared.history() {
            versions = box.versions ?? []
        } else {
            error = L10n("Could not load student resume versions.")
        }
        loading = false
    }

    private func export(_ v: V71HistoryVersion, _ format: String) {
        guard exporting == nil else { return }
        exporting = "\(v.id)|\(format)"
        error = nil
        Task { @MainActor in
            defer { exporting = nil }
            let r = await StudentResumeV2API.shared.export(historyID: v.id, format: format, template: templateID)
            switch r {
            case .ok(let file):
                do {
                    exported = try StudentV2ExportFile.save(file, format: format, template: templateID)
                } catch {
                    self.error = L10n("Write failed: {0}", error.localizedDescription)
                }
            case .fail(let e):
                self.error = e.message
            }
        }
    }
}
