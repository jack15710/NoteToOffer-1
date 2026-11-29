// BragCoachInline.swift — r45a（§1）随手记「教练笔记」v2 行内折叠区。
//
// 接口（后端已实现）：
//   GET  /api/brag/{note_id}/coach           → {note_id,current_version,latest,versions[]}
//   POST /api/brag/{note_id}/coach           {previous_note?, user_update?, idempotency_key?}
//                                            → {generated,quota,latest,versions[]}（扣 1 次 coach）
//   PUT  /api/brag/{note_id}/coach           {edited_text} → {saved,latest,versions[]}（不扣权益）
//
// UI：默认收起；展开才 GET。四段（跟踪/怎么完成/对方向/下一步）+ 可编辑正文 + 保存/问教练
// + 最多 3 版胶囊切换。加载/失败/额度用尽都有文案。
import SwiftUI

// MARK: - 模型

struct BragCoachVersion: Codable, Identifiable, Hashable {
    var version_id: String
    var version: Int
    var source: String?          // ai | user | legacy
    var status: String?
    var metrics_to_track: [String]?
    var how_to_complete: [String]?
    var career_contribution: String?
    var next_actions: [String]?
    var editable_note: String?
    var edited_text: String?
    var created_at: String?
    var id: String { version_id }

    /// 编辑框初值：用户改过就用 edited_text，否则 AI 正文。
    var draftText: String {
        if let e = edited_text, !e.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return e }
        return editable_note ?? ""
    }
}

struct BragCoachState: Codable {
    var note_id: String?
    var current_version: Int?
    var latest: BragCoachVersion?
    var versions: [BragCoachVersion]?
}

struct BragCoachQuota: Codable {
    var limit: Int?
    var used: Int?
    var remaining: Int?
    var feature: String?
}

struct BragCoachAskResult: Codable {
    var generated: Bool?
    var quota: BragCoachQuota?
    var latest: BragCoachVersion?
    var versions: [BragCoachVersion]?
    var note_id: String?
    var current_version: Int?
}

// MARK: - API

@MainActor
final class BragCoachAPI {
    static let shared = BragCoachAPI()
    private let api = APIClient.shared

    func get(noteID: String) async -> APIResult<BragCoachState> {
        await api.request("GET", "/api/brag/\(noteID)/coach")
    }

    // r89：user_update = 当前编辑后的内容（继续问教练时作为提示词内容部分）。
    func ask(noteID: String, previousNote: String = "", userUpdate: String = "") async -> APIResult<BragCoachAskResult> {
        await api.request("POST", "/api/brag/\(noteID)/coach", body: [
            "previous_note": previousNote,
            "user_update": userUpdate,
            "idempotency_key": UUID().uuidString
        ], timeout: 120)
    }

    func save(noteID: String, editedText: String) async -> APIResult<BragCoachState> {
        await api.request("PUT", "/api/brag/\(noteID)/coach", body: ["edited_text": editedText])
    }
}

// MARK: - 行内折叠区

struct BragCoachInlineSection: View {
    let noteID: String
    let bragText: String

    // QA（仅环境变量）：PP_COACH_OPEN=1 时默认展开，便于逐屏截图；正常用户零影响。
    @State private var expanded: Bool

    init(noteID: String, bragText: String, forceExpanded: Bool = false) {
        self.noteID = noteID
        self.bragText = bragText
        _expanded = State(initialValue: forceExpanded || ProcessInfo.processInfo.environment["PP_COACH_OPEN"] == "1")
    }
    @State private var loaded = false
    @State private var loading = false
    @State private var asking = false
    @State private var saving = false
    @State private var state: BragCoachState?
    @State private var draft = ""
    @State private var selectedID: String?
    @State private var errorText: String?
    @State private var notice: String?
    @State private var remaining: Int?

    private var versions: [BragCoachVersion] { state?.versions ?? [] }
    private var selected: BragCoachVersion? {
        if let id = selectedID, let v = versions.first(where: { $0.version_id == id }) { return v }
        // 后端 versions 是「最新在前」（desc）：不能取 last（那是 v1 原始版），
        // 默认展示 latest，其次第一条。
        return state?.latest ?? versions.first
    }
    private var hasNote: Bool { !versions.isEmpty }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                withAnimation(.easeInOut(duration: 0.18)) { expanded.toggle() }
                if expanded, !loaded { Task { await load() } }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: "sparkles").font(.system(size: 12)).foregroundColor(PP.violet)
                    Text(L10n("Coach note")).font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.accentText)
                    if hasNote {
                        // 角标显示「当前第几版 / 共几版」，避免 v3 被误读成当前版本。
                        Text(L10n("{0} versions", versions.count))
                            .font(PP.font(PP.captionSize, .semibold)).foregroundColor(PP.textLow)
                    }
                    Spacer(minLength: 0)
                    Image(systemName: expanded ? "chevron.up" : "chevron.down")
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textLow)
                }
                .frame(minHeight: 40)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("coach.toggle.\(noteID)")

            if expanded { expandedBody }
        }
        .padding(.horizontal, 10)
        .padding(.bottom, 8)   // 悬浮 TabBar 清位
        // 覆盖「默认展开」（QA 预置或状态恢复）路径：进入即拉一次，不必再点一下。
        .task {
            if expanded, !loaded { await load() }
        }
        .onReceive(NotificationCenter.default.publisher(for: .ppCoachUpdated)) { n in
            guard (n.object as? String) == noteID else { return }
            Task { await load(force: true) }
        }
    }

    // MARK: 展开区

    @ViewBuilder private var expandedBody: some View {
        VStack(alignment: .leading, spacing: 10) {
            if loading {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Loading coach note…")).font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                }
            } else if let errorText {
                Text(errorText)
                    .font(PP.font(PP.metaSize)).foregroundColor(PP.red)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 10) {
                    Button(L10n("Retry")) { Task { await load(force: true) } }
                        .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.accentText)
                    Button(L10n("Ask coach")) { Task { await ask() } }
                        .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.accentText)
                        .disabled(asking)
                }
            } else if !hasNote {
                Text(L10n("No coach note yet. Ask the coach to turn this entry into trackable evidence."))
                    .font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
                askButton
            } else {
                if versions.count > 1 { versionPills }
                if let v = selected {
                    sectionList(L10n("To track"), v.metrics_to_track)
                    sectionList(L10n("How to complete"), v.how_to_complete)
                    if let c = v.career_contribution, !c.isEmpty {
                        labeledText(L10n("How it helps your direction"), c)
                    }
                    sectionList(L10n("Next actions"), v.next_actions)
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("Editable note"))
                        .font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.textMid)
                    TextEditor(text: $draft)
                        .scrollContentBackground(.hidden)
                        .foregroundColor(PP.textHi)
                        .font(PP.font(PP.bodySmSize))
                        .frame(minHeight: 96)
                        .padding(6)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 8)))
                        .accessibilityIdentifier("coach.editor.\(noteID)")
                }
                HStack(spacing: 10) {
                    Button { Task { await save() } } label: {
                        Text(saving ? L10n("Saving…") : L10n("Save"))
                            .font(PP.font(PP.metaSize, .semibold))
                            .foregroundColor(PP.accentText)
                            .padding(.horizontal, 12).frame(minHeight: 40)
                            .background(PP.accent.opacity(0.12).clipShape(Capsule()))
                    }
                    .buttonStyle(.plain)
                    .disabled(saving)
                    askButton
                    Spacer(minLength: 0)
                }
                if let remaining {
                    Text(L10n("{0} coach credits left this month", remaining))
                        .font(PP.font(PP.captionSize)).foregroundColor(PP.textLow)
                }
            }
            if let notice {
                Text(notice).font(PP.font(PP.captionSize)).foregroundColor(PP.green)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: PP.radiusTile)))
    }

    private var askButton: some View {
        Button { Task { await ask() } } label: {
            Text(asking ? L10n("Asking…") : L10n("Ask coach"))
                .font(PP.font(PP.metaSize, .semibold))
                .foregroundColor(PP.onAccent)
                .padding(.horizontal, 12).frame(minHeight: 40)
                .background((asking ? PP.bgCardHi : PP.accent).clipShape(Capsule()))
        }
        .buttonStyle(.plain)
        .disabled(asking)
        .accessibilityIdentifier("coach.ask.\(noteID)")
    }

    private var versionPills: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                ForEach(versions.sorted { $0.version < $1.version }) { v in
                    let on = selected?.version_id == v.version_id
                    Button {
                        selectedID = v.version_id
                        draft = v.draftText
                    } label: {
                        Text(versionLabel(v))
                            .font(PP.font(PP.captionSize, .semibold))
                            .foregroundColor(on ? PP.onAccent : PP.textMid)
                            .padding(.horizontal, 10).padding(.vertical, 5)
                            .background((on ? PP.accent : PP.bgCard).clipShape(Capsule()))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    /// 胶囊文案：v{n} + 来源语义（最新 / 编辑 / 原始），让三版看得懂。
    private func versionLabel(_ v: BragCoachVersion) -> String {
        let isLatest = state?.latest?.version_id == v.version_id
        if isLatest { return L10n("v{0} · latest", v.version) }
        if v.source == "user" { return L10n("v{0} · edited", v.version) }
        return L10n("v{0} · original", v.version)
    }

    @ViewBuilder private func sectionList(_ title: String, _ items: [String]?) -> some View {
        let list = (items ?? []).filter { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        if !list.isEmpty {
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.textMid)
                ForEach(Array(list.enumerated()), id: \.offset) { _, item in
                    Text("· " + item)
                        .font(PP.font(PP.bodySmSize)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    private func labeledText(_ title: String, _ body: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(title).font(PP.font(PP.metaSize, .semibold)).foregroundColor(PP.textMid)
            Text(body).font(PP.font(PP.bodySmSize)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: 动作

    private func load(force: Bool = false) async {
        if loaded && !force { return }
        loading = true; errorText = nil
        let r = await BragCoachAPI.shared.get(noteID: noteID)
        loading = false; loaded = true
        switch r {
        case .ok(let s):
            apply(s)
        case .fail(let e):
            errorText = e.message.isEmpty ? L10n("Couldn't load the coach note.") : e.message
        }
    }

    private func ask() async {
        asking = true; errorText = nil; notice = nil
        let previous = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        let r = await BragCoachAPI.shared.ask(noteID: noteID, previousNote: previous)
        asking = false
        switch r {
        case .ok(let box):
            var s = BragCoachState(note_id: box.note_id, current_version: box.current_version,
                                   latest: box.latest, versions: box.versions)
            if s.versions == nil { s.versions = box.latest.map { [$0] } }
            apply(s)
            remaining = box.quota?.remaining
            notice = L10n("Coach note updated")
            NotificationCenter.default.post(name: .ppCoachUpdated, object: noteID)
            selectedID = nil
            draft = box.latest?.draftText ?? draft
        case .fail(let e):
            errorText = e.message.isEmpty ? L10n("The coach couldn't answer. Try again later.") : e.message
        }
    }

    private func save() async {
        saving = true; errorText = nil; notice = nil
        let r = await BragCoachAPI.shared.save(noteID: noteID, editedText: draft)
        saving = false
        switch r {
        case .ok(let s):
            apply(s)
            notice = L10n("Saved")
            NotificationCenter.default.post(name: .ppCoachUpdated, object: noteID)
        case .fail(let e):
            errorText = e.message.isEmpty ? L10n("Couldn't save. Try again.") : e.message
        }
    }

    private func apply(_ s: BragCoachState) {
        state = s
        // 3 版裁剪后，之前选中的版本可能已被删掉 → 必须清空，否则会回退到错误版本。
        if let id = selectedID, !(s.versions ?? []).contains(where: { $0.version_id == id }) {
            selectedID = nil
        }
        if selectedID == nil, let latest = s.latest {
            draft = latest.draftText
        }
        if s.latest == nil { draft = "" }
        // QA（仅环境变量）：PP_COACH_VERSION=1 展开后自动选中最早一版，用于拍“版本切换”截图。
        if ProcessInfo.processInfo.environment["PP_COACH_VERSION"] == "1",
           let oldest = (s.versions ?? []).min(by: { $0.version < $1.version }) {
            selectedID = oldest.version_id
            draft = oldest.draftText
        }
    }
}
