// V71TailorView.swift — r45e 投递版 1+1 结果页组件。
//
// 口径（R45-IMPLEMENTATION-SPEC §5）：
//   - 完整版（master）始终完整；投递版是独立槽位/独立表（tailor_runs）的 1 页精简版；
//   - 只删/合并/调序/缩短措辞，不新增事实；dropped 是服务端审计列表，客户端原样展示；
//   - 导出走服务端 `GET /api/resume/tailor/{id}/export?format=docx|pdf`，模板为生成时的 template_id；
//   - 两个 tab（完整版 / 投递版）都留在结果页，不是把完整版替换掉。
import SwiftUI

// MARK: - 生成输入卡（未生成 / 生成中 / 失败重试）

struct V71TailorStartCard: View {
    @Binding var jd: String
    @Binding var company: String
    @Binding var position: String

    let tailor: V71Tailor?
    let starting: Bool
    let error: String?
    let note: String?
    let historyReady: Bool
    let templateName: String
    let onStart: () -> Void
    var onChooseTemplate: () -> Void = {}

    private var jdCount: Int {
        jd.trimmingCharacters(in: .whitespacesAndNewlines).count
    }
    private var running: Bool { starting || (tailor?.isRunning ?? false) }
    private var failed: Bool { tailor?.status == "failed" }
    private var canStart: Bool { historyReady && jdCount >= 20 && !running }

    private var statusTitle: String {
        if starting { return L10n("Submitting…") }
        if tailor?.status == "queued" { return L10n("Queued") }
        return L10n("Generating the delivery version…")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            header
            if running {
                runningBlock
            } else {
                inputBlock
            }
            if let error, !error.isEmpty {
                errorBlock(error)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard)
        .clipShape(RoundedRectangle(cornerRadius: 16))
        .id("v71.tailor.card")
        .accessibilityIdentifier("v71.tailor.card")
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Full version (master) / Delivery version (1 page)"))
                    .font(.system(size: 15, weight: .bold))
                    .foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("1 page target"))
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(PP.accentText)
                    .padding(.horizontal, 7).padding(.vertical, 3)
                    .background(PP.accentSoft)
                    .clipShape(Capsule())
            }
            Text(L10n("The master resume stays complete. The delivery version is trimmed for this JD by deleting, merging and reordering only — no new facts."))
                .font(.system(size: 11))
                .foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var runningBlock: some View {
        HStack(alignment: .top, spacing: 10) {
            ProgressView().scaleEffect(0.9).padding(.top, 2)
            VStack(alignment: .leading, spacing: 4) {
                Text(statusTitle)
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundColor(PP.textHi)
                    .accessibilityIdentifier("v71.tailor.running")
                Text(L10n("Usually 1–2 minutes. You can leave this page — generation continues on the server and the result is restored when you come back."))
                    .font(.system(size: 11))
                    .foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                if let note, !note.isEmpty {
                    Text(note)
                        .font(.system(size: 10))
                        .foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.accentSoft)
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }

    private var inputBlock: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                labeledField(L10n("Company (optional)"), text: $company)
                labeledField(L10n("Position (optional)"), text: $position)
            }

            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Job description (required, at least 20 characters)"))
                    .font(.system(size: 11))
                    .foregroundColor(PP.textMid)
                Spacer()
                Text("\(jdCount) / 20+")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(jdCount >= 20 ? PP.green : PP.textLow)
            }

            TextEditor(text: $jd)
                .scrollContentBackground(.hidden)
                .foregroundColor(PP.textHi)
                .font(.system(size: 12))
                .frame(height: 132)
                .padding(6)
                .background(PP.bgCardHi)
                .clipShape(RoundedRectangle(cornerRadius: 10))
                .overlay(alignment: .topLeading) {
                    if jd.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text(L10n("Paste the job description here — the delivery version keeps only what this role needs."))
                            .font(.system(size: 11))
                            .foregroundColor(PP.textLow)
                            .padding(12)
                            .allowsHitTesting(false)
                    }
                }
                .accessibilityIdentifier("v71.tailor.jd")

            HStack(spacing: 6) {
                Image(systemName: "doc.text")
                    .font(.system(size: 10))
                    .foregroundColor(PP.textLow)
                Text(L10n("Template: {0}", templateName))
                    .font(.system(size: 10))
                    .foregroundColor(PP.textLow)
                    .lineLimit(1)
                Spacer(minLength: 4)
                Button(action: onChooseTemplate) {
                    HStack(spacing: 4) {
                        Image(systemName: "square.grid.2x2")
                        Text(L10n("Choose template ({0})", V71TemplateCatalog.choices.count))
                    }
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(PP.accentText)
                    .padding(.horizontal, 8).padding(.vertical, 5)
                    .background(PP.accentSoft)
                    .clipShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("v71.tailor.chooseTemplate")
            }

            if !historyReady {
                Text(L10n("The master resume must finish generating before you can create a delivery version."))
                    .font(.system(size: 11))
                    .foregroundColor(PP.yellow)
            }

            Button(action: onStart) {
                HStack(spacing: 6) {
                    if running {
                        ProgressView().scaleEffect(0.8).tint(PP.onAccent)
                    } else {
                        Image(systemName: "wand.and.stars")
                    }
                    Text(failed ? L10n("Retry delivery version (1 credit)") : L10n("Generate delivery version (1 credit)"))
                }
                .font(.system(size: 13, weight: .semibold))
                .foregroundColor(PP.onAccent)
                .frame(maxWidth: .infinity, minHeight: 44)
                .background(PP.accent.opacity(canStart ? 1 : 0.45))
                .clipShape(RoundedRectangle(cornerRadius: 10))
            }
            .buttonStyle(.plain)
            .disabled(!canStart)
            .accessibilityIdentifier("v71.tailor.generate")

            Text(L10n("Each generation uses 1 delivery-version credit; a failed generation is refunded automatically. Your master resume is never modified."))
                .font(.system(size: 10))
                .foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func labeledField(_ label: String, text: Binding<String>) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label).font(.system(size: 10)).foregroundColor(PP.textLow)
            TextField("", text: text)
                .font(.system(size: 12))
                .foregroundColor(PP.textHi)
                .textFieldStyle(.plain)
                .padding(.horizontal, 8).padding(.vertical, 7)
                .background(PP.bgCardHi)
                .clipShape(RoundedRectangle(cornerRadius: 8))
        }
    }

    private func errorBlock(_ text: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 12))
                .foregroundColor(PP.red)
            Text(text)
                .font(.system(size: 11))
                .foregroundColor(PP.red)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.red.opacity(0.10))
        .clipShape(RoundedRectangle(cornerRadius: 8))
    }
}

// MARK: - 1+1 结果卡（完整版 / 投递版两个 tab）

struct V71OnePlusOneCard: View {
    let tailor: V71Tailor
    let fullText: String
    let rewriteID: String
    @Binding var selectedTemplateID: String
    let templateName: String

    @State private var tab: Tab = .tailor
    @State private var showAllDropped = false
    @State private var showPreview = false
    @State private var exporting: String?
    @State private var exportError: String?
    @State private var exported: ExportedFile?
    @State private var exportMissing: [String] = []
    @State private var shareItem: V71ShareItem?

    private enum Tab { case full, tailor }
    private static let droppedPreviewLimit = 3

    private var dropped: [V71TailorDropped] { tailor.resolvedDropped }
    private var visibleDropped: [V71TailorDropped] {
        showAllDropped ? dropped : Array(dropped.prefix(Self.droppedPreviewLimit))
    }
    private var pageLabel: String {
        let p = tailor.resolvedPageEstimate
        return p == 1 ? L10n("1 page") : L10n("{0} pages", p)
    }
    private var removedLabel: String {
        // 英文单复数：1 section removed / N sections removed（中文都写作「删除 N 段」）。
        dropped.count == 1 ? L10n("1 section removed") : L10n("{0} sections removed", dropped.count)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            header
            tabs
            if tab == .full {
                fullTab
            } else {
                tailorTab
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard)
        .clipShape(RoundedRectangle(cornerRadius: 16))
        .id("v71.tailor.card")
        .sheet(item: $shareItem) { item in
            V71ShareSheet(url: item.url)
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Full version (master) / Delivery version (1 page)"))
                    .font(.system(size: 15, weight: .bold))
                    .foregroundColor(PP.textHi)
                Spacer()
            }
            HStack(spacing: 6) {
                Label(pageLabel, systemImage: "doc.text")
                Text("·")
                Text(removedLabel)
            }
            .font(.system(size: 11, weight: .semibold))
            .foregroundColor(PP.textHi)
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(PP.green.opacity(0.12))
            .clipShape(Capsule())
            .accessibilityIdentifier("v71.tailor.summary")
            Text(L10n("The master resume stays complete. The delivery version is trimmed for this JD by deleting, merging and reordering only — no new facts."))
                .font(.system(size: 11))
                .foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var tabs: some View {
        HStack(spacing: 0) {
            tabButton(L10n("Full version"), .full, id: "full")
            tabButton(L10n("Delivery version (1 page)"), .tailor, id: "tailor")
        }
        .padding(3)
        .background(PP.bgCardHi)
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }

    private func tabButton(_ title: String, _ target: Tab, id: String) -> some View {
        Button {
            withAnimation(.easeInOut(duration: 0.15)) { tab = target }
        } label: {
            Text(title)
                .font(.system(size: 12, weight: tab == target ? .semibold : .regular))
                .foregroundColor(tab == target ? PP.onAccent : PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 34)
                .background(
                    RoundedRectangle(cornerRadius: 8)
                        .fill(tab == target ? PP.accent : Color.clear)
                )
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("v71.tailor.tab.\(id)")
    }

    // MARK: 完整版 tab（保留原有全文 + 导出/换模板）

    private var fullTab: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Full resume"))
                .font(.system(size: 15, weight: .bold))
                .foregroundColor(PP.textHi)
            Text(L10n("This is the master resume used as the source. It is not modified by the delivery version."))
                .font(.system(size: 10))
                .foregroundColor(PP.textLow)
            Text(fullText)
                .font(.system(size: 12))
                .foregroundColor(PP.textHi)
                .textSelection(.enabled)
            if !rewriteID.isEmpty {
                V71ExportPanel(rewriteID: rewriteID, selectedTemplateID: $selectedTemplateID)
            }
        }
        .padding(.top, 2)
    }

    // MARK: 投递版 tab（dropped 摘要 + 导出 + 只读预览）

    private var tailorTab: some View {
        VStack(alignment: .leading, spacing: 12) {
            droppedSection
            exportSection
            previewSection
            Text(L10n("Exported with template {0}. The delivery version is a separate copy: the master resume, history and review are unchanged.", templateName))
                .font(.system(size: 10))
                .foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.top, 2)
    }

    private var droppedSection: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Removed / merged ({0})", dropped.count))
                    .font(.system(size: 13, weight: .bold))
                    .foregroundColor(PP.textHi)
                Spacer()
                if dropped.count > Self.droppedPreviewLimit {
                    Button {
                        withAnimation(.easeInOut(duration: 0.15)) { showAllDropped.toggle() }
                    } label: {
                        Text(showAllDropped ? L10n("Show less") : L10n("Show all ({0})", dropped.count))
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundColor(PP.accentText)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("v71.tailor.dropped.expand")
                }
            }
            if dropped.isEmpty {
                Text(L10n("Nothing was removed — the master already fits 1 page for this JD."))
                    .font(.system(size: 11))
                    .foregroundColor(PP.textMid)
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
            } else {
                ForEach(visibleDropped) { item in
                    droppedRow(item)
                }
            }
        }
    }

    private func droppedRow(_ item: V71TailorDropped) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                if !item.sectionLabel.isEmpty {
                    Text(item.sectionLabel)
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundColor(PP.accentText)
                }
                if !item.reasonLabel.isEmpty {
                    Text(item.reasonLabel)
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundColor(PP.yellow)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(PP.yellow.opacity(0.14))
                        .clipShape(Capsule())
                }
                Spacer(minLength: 0)
            }
            let text = (item.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !text.isEmpty {
                Text(text)
                    .font(.system(size: 11))
                    .foregroundColor(PP.textHi)
                    .lineLimit(showAllDropped ? nil : 2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let entry = item.entry?.trimmingCharacters(in: .whitespacesAndNewlines), !entry.isEmpty {
                Text(entry)
                    .font(.system(size: 9))
                    .foregroundColor(PP.textLow)
                    .lineLimit(1)
            }
        }
        .padding(8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi)
        .clipShape(RoundedRectangle(cornerRadius: 8))
    }

    private var exportSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                exportButton(L10n("Export DOCX"), format: "docx")
                exportButton(L10n("Export PDF"), format: "pdf")
            }
            if let file = exported {
                HStack(spacing: 8) {
                    Image(systemName: "checkmark.circle.fill").foregroundColor(PP.green)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L10n("Generated {0}", file.name))
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundColor(PP.textHi)
                        Text(L10n("{0} KB · Can be shared again or saved to Files", max(1, file.bytes / 1024)))
                            .font(.system(size: 10))
                            .foregroundColor(PP.textLow)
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
            if !exportMissing.isEmpty {
                Text(L10n("Missing on the master: {0}. DOCX leaves a fill-in line; PDF omits it.", exportMissing.map(fieldLabel).joined(separator: ", ")))
                    .font(.system(size: 10))
                    .foregroundColor(PP.yellow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let exportError, !exportError.isEmpty {
                Text(exportError)
                    .font(.system(size: 11))
                    .foregroundColor(PP.red)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.red.opacity(0.10))
                    .clipShape(RoundedRectangle(cornerRadius: 8))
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
        .accessibilityIdentifier("v71.tailor.export.\(format)")
    }

    private var previewSection: some View {
        let lines = tailor.output?.resume?.previewLines ?? []
        return Group {
            if !lines.isEmpty {
                DisclosureGroup(isExpanded: $showPreview) {
                    Text(lines.joined(separator: "\n"))
                        .font(.system(size: 11))
                        .foregroundColor(PP.textHi)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.top, 6)
                } label: {
                    Text(L10n("View delivery version content"))
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(PP.accentText)
                }
                .padding(8)
                .background(PP.bgCardHi)
                .clipShape(RoundedRectangle(cornerRadius: 8))
                .accessibilityIdentifier("v71.tailor.preview")
            }
        }
    }

    private func fieldLabel(_ key: String) -> String {
        switch key.lowercased() {
        case "email": return L10n("Email")
        case "phone": return L10n("Phone")
        case "linkedin": return "LinkedIn"
        case "github": return "GitHub"
        default: return key
        }
    }

    private func export(_ format: String) {
        guard exporting == nil else { return }
        exporting = format
        exportError = nil
        Task { @MainActor in
            defer { exporting = nil }
            let r = await V71API.shared.downloadTailorExport(id: tailor.tailor_id, format: format)
            switch r {
            case .ok(let file):
                let url = FileManager.default.temporaryDirectory.appendingPathComponent(file.filename)
                do {
                    try file.data.write(to: url)
                    exported = ExportedFile(name: file.filename, url: url, bytes: file.data.count)
                    exportMissing = file.missingFields
                } catch {
                    exportError = L10n("Write failed: {0}", error.localizedDescription)
                }
            case .fail(let e):
                exportError = e.message
            }
        }
    }
}

// MARK: - 投递版 resume JSON → 只读文本预览（服务端才是导出的唯一来源）

extension V71TailorResume {
    var previewLines: [String] {
        var out: [String] = []
        let name = (header?.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { out.append(name) }
        let headline = (header?.headline?.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !headline.isEmpty { out.append(headline) }
        let contacts = (header?.contacts ?? []).compactMap { c -> String? in
            let v = (c.value ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return v.isEmpty ? nil : v
        }
        if !contacts.isEmpty { out.append(contacts.joined(separator: " · ")) }
        let links = (header?.links ?? []).compactMap { l -> String? in
            let u = (l.url ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !u.isEmpty else { return nil }
            let label = (l.label ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return label.isEmpty ? u : label + ": " + u
        }
        if !links.isEmpty { out.append(links.joined(separator: " · ")) }

        for section in sections ?? [] {
            let title = (section.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !title.isEmpty {
                if !out.isEmpty { out.append("") }
                out.append(title.uppercased())
            }
            for item in section.items ?? [] {
                let t = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
                if !t.isEmpty { out.append(t) }
            }
            for group in section.groups ?? [] {
                let items = (group.items ?? []).map {
                    $0.text.trimmingCharacters(in: .whitespacesAndNewlines)
                }.filter { !$0.isEmpty }
                guard !items.isEmpty else { continue }
                let label = (group.label ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                out.append(label.isEmpty ? items.joined(separator: " · ") : label + ": " + items.joined(separator: " · "))
            }
            for entry in section.entries ?? [] {
                var head: [String] = []
                for part in [entry.organization, entry.role, entry.institution, entry.credential, entry.period] {
                    let t = (part ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    if !t.isEmpty { head.append(t) }
                }
                if !head.isEmpty { out.append(head.joined(separator: " · ")) }
                for item in entry.summary ?? [] {
                    let t = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !t.isEmpty { out.append(t) }
                }
                for item in entry.bullets ?? [] {
                    let t = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !t.isEmpty { out.append("• " + t) }
                }
                for item in entry.details ?? [] {
                    let t = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !t.isEmpty { out.append(t) }
                }
            }
        }
        return out
    }
}
