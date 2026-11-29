// BragLedgerInsights.swift — v7.1 Brag 可用性 P0（零 LLM / 零新表）：
//   P0-1 检索筛选（/api/ledger/entries）· P0-2 待补全队列 + 证据补全（PUT .../evidence）·
//   P0-3 活动热力图（/api/ledger/activity）。
// 口径：只渲染后端真实数据；证据字段没有就留空，不编造数字；空态/加载/错误都可见。
import SwiftUI
import UIKit

// MARK: - Models（与 /api/ledger/entries、/api/ledger/activity 逐字段对齐，snake_case 显式映射）

struct LedgerEvidence: Codable, Hashable {
    var role: String
    var scale: String
    var action: String
    var result: String
    var number: String
    var artifact: String
    var tags: [String]

    enum CodingKeys: String, CodingKey { case role, scale, action, result, number, artifact, tags }

    init(role: String = "", scale: String = "", action: String = "", result: String = "",
         number: String = "", artifact: String = "", tags: [String] = []) {
        self.role = role; self.scale = scale; self.action = action; self.result = result
        self.number = number; self.artifact = artifact; self.tags = tags
    }

    // 容忍字段缺失/类型漂移：任一字段坏了不能拖垮整个账本列表。
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        role = (try? c.decodeIfPresent(String.self, forKey: .role)) ?? ""
        scale = (try? c.decodeIfPresent(String.self, forKey: .scale)) ?? ""
        action = (try? c.decodeIfPresent(String.self, forKey: .action)) ?? ""
        result = (try? c.decodeIfPresent(String.self, forKey: .result)) ?? ""
        number = (try? c.decodeIfPresent(String.self, forKey: .number)) ?? ""
        artifact = (try? c.decodeIfPresent(String.self, forKey: .artifact)) ?? ""
        tags = (try? c.decodeIfPresent([String].self, forKey: .tags)) ?? []
    }

    /// 六字段有效证据（tags 不计——与后端 Evidence.HasEvidence 同口径）。
    var hasEvidence: Bool {
        [role, scale, action, result, number, artifact].contains { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    var hasNumber: Bool {
        number.rangeOfCharacter(from: .decimalDigits) != nil
    }

    var asBody: [String: Any] {
        ["role": role, "scale": scale, "action": action, "result": result,
         "number": number, "artifact": artifact, "tags": tags]
    }
}

struct LedgerEntry: Codable, Identifiable, Hashable {
    var id: String
    var text: String
    var kind: String
    var occurredAt: String
    var tags: [String]
    var evidence: LedgerEvidence
    var missing: [String]
    var createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, text, kind, tags, evidence, missing
        case occurredAt = "occurred_at"
        case createdAt = "created_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decode(String.self, forKey: .id)) ?? ""
        text = (try? c.decodeIfPresent(String.self, forKey: .text)) ?? ""
        kind = (try? c.decodeIfPresent(String.self, forKey: .kind)) ?? "capture"
        occurredAt = (try? c.decodeIfPresent(String.self, forKey: .occurredAt)) ?? ""
        tags = (try? c.decodeIfPresent([String].self, forKey: .tags)) ?? []
        evidence = (try? c.decodeIfPresent(LedgerEvidence.self, forKey: .evidence)) ?? LedgerEvidence()
        missing = (try? c.decodeIfPresent([String].self, forKey: .missing)) ?? []
        createdAt = (try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? ""
    }

    var isBrag: Bool { kind == "brag" }
    var kindLabel: String { isBrag ? "Brag" : L10n("Journal") }
    var dateLabel: String { String(occurredAt.prefix(10)) }
    var missingEvidence: Bool { missing.contains("evidence") }
    var missingNumber: Bool { missing.contains("number") }
    var isComplete: Bool { missing.isEmpty }
}

struct LedgerEntriesBox: Decodable {
    var items: [LedgerEntry]
    var next_cursor: String?
    var total_estimate: Int?

    enum CodingKeys: String, CodingKey { case items, next_cursor, total_estimate }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = (try? c.decodeIfPresent([LedgerEntry].self, forKey: .items)) ?? []
        next_cursor = try? c.decodeIfPresent(String.self, forKey: .next_cursor)
        total_estimate = try? c.decodeIfPresent(Int.self, forKey: .total_estimate)
    }
}

struct LedgerEntryBox: Decodable { var entry: LedgerEntry }

struct LedgerActivityDay: Codable, Hashable {
    var date: String
    var count: Int

    enum CodingKeys: String, CodingKey { case date, count }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        date = (try? c.decodeIfPresent(String.self, forKey: .date)) ?? ""
        count = (try? c.decodeIfPresent(Int.self, forKey: .count)) ?? 0
    }
}

struct LedgerActivityBox: Decodable {
    var days: Int?
    var series: [LedgerActivityDay]?
    var streak: Int?
    var total: Int?

    enum CodingKeys: String, CodingKey { case days, series, streak, total }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        days = try? c.decodeIfPresent(Int.self, forKey: .days)
        series = try? c.decodeIfPresent([LedgerActivityDay].self, forKey: .series)
        streak = try? c.decodeIfPresent(Int.self, forKey: .streak)
        total = try? c.decodeIfPresent(Int.self, forKey: .total)
    }
}

// MARK: - API（只读检索 + 用户主动补全证据；不触发 LLM、不计配额）

extension LedgerAPI {
    /// GET /api/ledger/entries?q=&kind=&tag=&from=&to=&missing=&cursor=&limit=
    func entries(q: String, kind: String, tag: String, from: String, to: String,
                 missing: String, cursor: String?, limit: Int = 20) async -> APIResult<LedgerEntriesBox> {
        var parts: [String] = []
        func add(_ k: String, _ v: String) {
            guard !v.isEmpty else { return }
            parts.append("\(k)=\(Self.queryEscape(v))")
        }
        add("q", q.trimmingCharacters(in: .whitespacesAndNewlines))
        add("kind", kind)
        add("tag", tag)
        add("from", from)
        add("to", to)
        add("missing", missing)
        if let cursor, !cursor.isEmpty { add("cursor", cursor) }
        parts.append("limit=\(max(1, min(50, limit)))")
        return await APIClient.shared.request("GET", "/api/ledger/entries?" + parts.joined(separator: "&"))
    }

    /// GET /api/ledger/activity?days=90
    func activity(days: Int = 90) async -> APIResult<LedgerActivityBox> {
        await APIClient.shared.request("GET", "/api/ledger/activity?days=\(max(1, min(366, days)))")
    }

    /// PUT /api/ledger/entries/{id}/evidence —— 只保存用户自己填的证据字段。
    func saveEvidence(id: String, evidence: LedgerEvidence) async -> APIResult<LedgerEntryBox> {
        await APIClient.shared.request("PUT", "/api/ledger/entries/\(id)/evidence", body: evidence.asBody)
    }

    /// APIClient 会先解码再交给 URLQueryItem 统一编码；这里只防止 &/= 破坏参数分隔。
    static func queryEscape(_ s: String) -> String {
        var allowed = CharacterSet.urlQueryAllowed
        allowed.remove(charactersIn: "&=+?#")
        return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? s
    }
}

// MARK: - 日期口径（UTC，与后端 date(occurred_at) 一致）

enum LedgerDateFmt {
    static let utc: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC") ?? .current
        c.locale = Locale(identifier: "en_US_POSIX")
        return c
    }()

    static let day: DateFormatter = {
        let f = DateFormatter()
        f.calendar = utc
        f.timeZone = TimeZone(identifier: "UTC")
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        return f
    }()

    static func string(_ d: Date) -> String { day.string(from: d) }

    static func todayStart() -> Date {
        utc.startOfDay(for: Date())
    }

    /// 最近 N 天（含今天）的起始日期字符串。
    static func daysAgoStart(_ days: Int) -> String {
        let start = utc.date(byAdding: .day, value: -(max(1, days) - 1), to: todayStart()) ?? todayStart()
        return string(start)
    }

    static func addDays(_ d: Date, _ n: Int) -> Date {
        utc.date(byAdding: .day, value: n, to: d) ?? d
    }
}

enum LedgerRangePreset: String, CaseIterable, Identifiable {
    case d7, d30, d90, all
    var id: String { rawValue }
    var title: String {
        switch self {
        case .d7: return L10n("7 days")
        case .d30: return L10n("30 days")
        case .d90: return L10n("90 days")
        case .all: return L10n("All")
        }
    }
    var from: String {
        switch self {
        case .d7: return LedgerDateFmt.daysAgoStart(7)
        case .d30: return LedgerDateFmt.daysAgoStart(30)
        case .d90: return LedgerDateFmt.daysAgoStart(90)
        case .all: return ""
        }
    }
}

// MARK: - 待补全 Sheet（两类队列；点一条直接补证据）

struct LedgerPendingSheet: View {
    let evidenceItems: [LedgerEntry]
    let numberItems: [LedgerEntry]
    let loading: Bool
    var onChanged: () -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var localEvidence: [LedgerEntry] = []
    @State private var localNumbers: [LedgerEntry] = []
    @State private var editTarget: LedgerEntry?
    @State private var savedNote: String?

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if let savedNote {
                        Text(savedNote).font(.system(size: 12)).foregroundColor(PP.green)
                    }
                    if loading {
                        HStack(spacing: 8) {
                            ProgressView().tint(PP.accentText)
                            Text(L10n("Retrieving records to be completed...")).font(.system(size: 12)).foregroundColor(PP.textLow)
                        }.padding(.vertical, 20)
                    } else if localEvidence.isEmpty && localNumbers.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(L10n("There are no records to be completed 🎉")).font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                            Text(L10n("The evidence for every record is complete. Continue to record new little things, and they will automatically appear here when you need to make up for them."))
                                .font(.system(size: 12)).foregroundColor(PP.textMid)
                                .fixedSize(horizontal: false, vertical: true)
                        }.padding(.vertical, 18)
                    } else {
                        pendingSection(title: L10n("Lack of evidence"), hint: L10n("Six sessions are still empty - role/scale/action/result/number/output. Fill in one and you will have evidence."),
                                       items: localEvidence, tint: PP.yellow)
                        pendingSection(title: L10n("Missing number"), hint: L10n("There is evidence, but there are no numbers in Number. The number must come from your own; if not, leave it blank."),
                                       items: localNumbers, tint: PP.accentText)
                    }
                    Text(L10n("Completion only saves the content you fill in, and does not call the model or generate numbers."))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("To be completed"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
            }
            .onAppear {
                localEvidence = evidenceItems
                localNumbers = numberItems
            }
            .onChange(of: evidenceItems) { _, v in localEvidence = v }
            .onChange(of: numberItems) { _, v in localNumbers = v }
            .sheet(item: $editTarget) { entry in
                LedgerEvidenceEditor(entry: entry) { updated in
                    applyUpdate(updated)
                }
            }
            .accessibilityIdentifier("ledger.pending.sheet")
        }
            }

    private func pendingSection(title: String, hint: String, items: [LedgerEntry], tint: Color) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(title).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                Text(L10n("{0} items", items.count)).font(.system(size: 11)).foregroundColor(tint)
            }
            Text(hint).font(.system(size: 11)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
            if items.isEmpty {
                Text(L10n("There are already 0 items in this category.")).font(.system(size: 12)).foregroundColor(PP.textMid)
            }
            ForEach(items) { e in
                Button { editTarget = e } label: {
                    LedgerPendingRow(entry: e, tint: tint)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("ledger.pending.row.\(e.id)")
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14)))
    }

    private func applyUpdate(_ updated: LedgerEntry) {
        localEvidence.removeAll { $0.id == updated.id }
        localNumbers.removeAll { $0.id == updated.id }
        if updated.missingEvidence {
            localEvidence.append(updated)
        } else if updated.missingNumber {
            localNumbers.append(updated)
        }
        savedNote = L10n("Saved: {0}…", String(updated.text.prefix(18)))
        onChanged()
    }
}

private struct LedgerPendingRow: View {
    let entry: LedgerEntry
    let tint: Color

    var body: some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                Text(entry.text.isEmpty ? L10n("(no original text)") : entry.text)
                    .font(.system(size: 13)).foregroundColor(PP.textHi).lineLimit(2)
                    .multilineTextAlignment(.leading)
                HStack(spacing: 6) {
                    Text(entry.dateLabel).font(.system(size: 10)).foregroundColor(PP.textLow)
                    Text(entry.kindLabel).font(.system(size: 10)).foregroundColor(entry.isBrag ? PP.violet : PP.blue)
                    if entry.missingEvidence {
                        Text(L10n("Lack of evidence")).font(.system(size: 10)).foregroundColor(PP.yellow)
                    } else if entry.missingNumber {
                        Text(L10n("Missing number")).font(.system(size: 10)).foregroundColor(PP.accentText)
                    }
                }
            }
            Spacer()
            Text(L10n("Complete")).font(.system(size: 11, weight: .semibold)).foregroundColor(tint)
            Image(systemName: "chevron.right").font(.system(size: 10)).foregroundColor(PP.textLow)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }
}

// MARK: - 证据补全编辑器（复用现有六字段口径；只保存用户输入）

struct LedgerEvidenceEditor: View {
    let entry: LedgerEntry
    var onSaved: (LedgerEntry) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var ev: LedgerEvidence
    @State private var saving = false
    @State private var error: String?

    init(entry: LedgerEntry, onSaved: @escaping (LedgerEntry) -> Void) {
        self.entry = entry
        self.onSaved = onSaved
        _ev = State(initialValue: entry.evidence)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) {
                            PPBadge(text: entry.kindLabel, tint: entry.isBrag ? PP.violet : PP.blue)
                            if entry.missingEvidence {
                                PPBadge(text: L10n("Lack of evidence"), tint: PP.yellow)
                            } else if entry.missingNumber {
                                PPBadge(text: L10n("Missing number"), tint: PP.accentText)
                            } else {
                                PPBadge(text: L10n("The evidence is complete"), tint: PP.green)
                            }
                            Spacer()
                            Text(entry.dateLabel).font(.system(size: 11)).foregroundColor(PP.textLow)
                        }
                        Text(entry.text.isEmpty ? L10n("(no original text)") : entry.text)
                            .font(.system(size: 14)).foregroundColor(PP.textHi)
                            .textSelection(.enabled)
                            .lineSpacing(3)
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14)))

                    V7Card {
                        Text(L10n("Complete the evidence (can be left blank)")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                        Text(L10n("Only fill in what really happened; leave it blank if there is no number, and the ledger will continue to put it in the \"missing number\" and will not compile it for you."))
                            .font(.system(size: 11)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        field(L10n("My role"), L10n("For example Lead/Backend/Organizer"), $ev.role, "ledger.evidence.role")
                        field(L10n("Size/number of people"), L10n("For example, a team of 12"), $ev.scale, "ledger.evidence.scale")
                        field(L10n("Actions i make"), L10n("Which step are you specifically responsible for?"), $ev.action, "ledger.evidence.action")
                        field(L10n("Result"), L10n("For example, sign up +40% / launch 3 services"), $ev.result, "ledger.evidence.result")
                        field(L10n("Number (must be real)"), L10n("If you are not sure, leave it blank."), $ev.number, "ledger.evidence.number", keyboard: .numbersAndPunctuation)
                        field(L10n("Output link"), L10n("GitHub / Documentation / Screenshot link"), $ev.artifact, "ledger.evidence.artifact", keyboard: .URL)
                        if !ev.tags.isEmpty {
                            Text(L10n("Ability tag:") + ev.tags.joined(separator: " · "))
                                .font(.system(size: 11)).foregroundColor(PP.textLow)
                        }
                    }

                    if let error {
                        Text(error).font(.system(size: 12)).foregroundColor(PP.red)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    Button {
                        Task { await save() }
                    } label: {
                        HStack(spacing: 8) {
                            if saving { ProgressView().tint(PP.onAccent) }
                            Text(saving ? L10n("Saving…") : L10n("Preserve evidence"))
                                .font(.system(size: 15, weight: .semibold)).foregroundColor(PP.onAccent)
                        }
                        .frame(maxWidth: .infinity).frame(height: 50)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 14)))
                    }
                    .buttonStyle(.plain)
                    .disabled(saving)
                    .accessibilityIdentifier("ledger.evidence.save")

                    Text(L10n("Save only updates the evidence field of this record; the original text is not changed, the record is not deleted, and the event table is not written."))
                        .font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Complete evidence"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
            }
            .accessibilityIdentifier("ledger.evidence.editor")
        }
            }

    private func field(_ label: String, _ placeholder: String, _ text: Binding<String>,
                       _ id: String, keyboard: UIKeyboardType = .default) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label).font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textMid)
            TextField(placeholder, text: text)
                .textFieldStyle(.roundedBorder)
                .font(.system(size: 13))
                .keyboardType(keyboard)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .accessibilityIdentifier(id)
        }
    }

    private func save() async {
        saving = true; error = nil
        switch await LedgerAPI.shared.saveEvidence(id: entry.id, evidence: ev) {
        case .ok(let box):
            onSaved(box.entry)
            dismiss()
        case .fail(let e):
            error = e.message.isEmpty ? L10n("Failed to save - try again") : e.message
        }
        saving = false
    }
}

// MARK: - 活动热力图（13×7，最近 90 天，UTC）

struct LedgerHeatmapCard: View {
    let activity: LedgerActivityBox?
    let weekEntries: Int
    let loading: Bool
    let error: String?
    var onRetry: (() -> Void)? = nil

    private let columns = 13
    private let rows = 7
    private let cell: CGFloat = 14
    private let spacing: CGFloat = 3
    private static let weekSymbols = [L10n("One"), L10n("Two"), L10n("Three"), L10n("Four"), L10n("Five"), L10n("Six"), L10n("Day")]

    private var counts: [String: Int] {
        var m: [String: Int] = [:]
        for d in activity?.series ?? [] where !d.date.isEmpty {
            m[d.date] = d.count
        }
        return m
    }

    private var todayStart: Date { LedgerDateFmt.todayStart() }
    /// 13×7 = 91 格：最早一格 = 89 天前，最后一格 = 明天（未来格留空，GitHub 同款）。
    private var gridStart: Date { LedgerDateFmt.addDays(todayStart, -89) }

    private var startWeekday: Int {
        let w = LedgerDateFmt.utc.component(.weekday, from: gridStart) // 1=周日
        return (w + 5) % 7 // 周一=0 … 周日=6
    }

    var body: some View {
        V7Card {
            HStack {
                Text(L10n("Record popularity")).font(.system(size: 14, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
                Text(L10n("Last 90 days · UTC")).font(.system(size: 10)).foregroundColor(PP.textLow)
            }
            if let a = activity {
                grid(a)
                HStack(spacing: 14) {
                    stat(L10n("🔥 {0} days in a row", a.streak ?? 0), PP.accent)
                    stat(L10n("{0} items this week", weekEntries), PP.blue)
                    stat(L10n("{0} total", a.total ?? 0), PP.green)
                }
                if (a.total ?? 0) == 0 {
                    Text(L10n("It’s not hot yet – write down the first stroke and the grid will light up."))
                        .font(.system(size: 12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 4) {
                    Text(L10n("Few")).font(.system(size: 10)).foregroundColor(PP.textLow)
                    ForEach(0..<4, id: \.self) { i in
                        RoundedRectangle(cornerRadius: 2)
                            .fill(levelColor(i + 1)).frame(width: 10, height: 10)
                    }
                    Text(L10n("Many")).font(.system(size: 10)).foregroundColor(PP.textLow)
                    Spacer()
                    Text(L10n("Each grid = one day")).font(.system(size: 10)).foregroundColor(PP.textLow)
                }
            } else if let error {
                Text(error).font(.system(size: 12)).foregroundColor(PP.red)
                Button(L10n("Retry")) { onRetry?() }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    .frame(minHeight: 36)
            } else if loading {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Calculating heat…")).font(.system(size: 12)).foregroundColor(PP.textLow)
                }
            } else {
                Text(L10n("It’s not hot yet – write down the first stroke and the grid will light up."))
                    .font(.system(size: 12)).foregroundColor(PP.textMid)
            }
        }
        .accessibilityIdentifier("ledger.heatmap")
    }

    private func grid(_ a: LedgerActivityBox) -> some View {
        let map = counts
        return HStack(alignment: .top, spacing: 4) {
            VStack(alignment: .trailing, spacing: spacing) {
                ForEach(0..<rows, id: \.self) { r in
                    Text(Self.weekSymbols[(startWeekday + r) % 7])
                        .font(.system(size: 8))
                        .foregroundColor(PP.textLow)
                        .frame(width: 10, height: cell)
                }
            }
            HStack(spacing: spacing) {
                ForEach(0..<columns, id: \.self) { col in
                    VStack(spacing: spacing) {
                        ForEach(0..<rows, id: \.self) { row in
                            let idx = col * rows + row
                            let date = LedgerDateFmt.addDays(gridStart, idx)
                            let key = LedgerDateFmt.string(date)
                            let future = date > todayStart
                            RoundedRectangle(cornerRadius: 3)
                                .fill(future ? PP.bgCardHi.opacity(0.25) : levelColor(map[key] ?? 0))
                                .frame(width: cell, height: cell)
                                .overlay(RoundedRectangle(cornerRadius: 3)
                                    .stroke(PP.bg.opacity(0.35), lineWidth: 0.5))
                                .accessibilityLabel(L10n("{0} {1} items", key, map[key] ?? 0))
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// 0 → 暗格；1–2 / 3–4 / 5+ 逐级加深（与 bloomly/tenure 的热力图同款直觉）。
    private func levelColor(_ count: Int) -> Color {
        switch count {
        case 0: return PP.bgCardHi
        case 1...2: return PP.green.opacity(0.30)
        case 3...4: return PP.green.opacity(0.55)
        case 5...7: return PP.green.opacity(0.75)
        default: return PP.green
        }
    }

    private func stat(_ text: String, _ tint: Color) -> some View {
        Text(text).font(.system(size: 11, weight: .semibold)).foregroundColor(tint)
    }
}

// MARK: - 检索结果行（关键词命中高亮 + 待补全徽标）

struct LedgerEntryRow: View {
    let entry: LedgerEntry
    let query: String

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 5) {
                Text(highlight(entry.text.isEmpty ? L10n("(no original text)") : entry.text, query))
                    .font(.system(size: 13)).foregroundColor(PP.textHi)
                    .lineLimit(3)
                    .multilineTextAlignment(.leading)
                HStack(spacing: 6) {
                    Text(entry.dateLabel).font(.system(size: 10)).foregroundColor(PP.textLow)
                    Text(entry.kindLabel).font(.system(size: 10)).foregroundColor(entry.isBrag ? PP.violet : PP.blue)
                    if entry.missingEvidence {
                        Text(L10n("Lack of evidence")).font(.system(size: 10)).foregroundColor(PP.yellow)
                    } else if entry.missingNumber {
                        Text(L10n("Missing number")).font(.system(size: 10)).foregroundColor(PP.accentText)
                    }
                }
                if !entry.tags.isEmpty {
                    HStack(spacing: 5) {
                        ForEach(entry.tags.prefix(4), id: \.self) { t in
                            Text("#\(t)").font(.system(size: 10)).foregroundColor(PP.textMid)
                                .padding(.horizontal, 6).padding(.vertical, 2)
                                .background(PP.bgCardHi.clipShape(Capsule()))
                        }
                    }
                }
            }
            Spacer()
            Image(systemName: "chevron.right").font(.system(size: 10)).foregroundColor(PP.textLow)
                .padding(.top, 4)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    /// 命中词高亮：大小写不敏感，全部命中都标（不只是第一个）。
    private func highlight(_ text: String, _ query: String) -> AttributedString {
        var attr = AttributedString(text)
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty else { return attr }
        var search = attr.startIndex..<attr.endIndex
        while let r = attr[search].range(of: q, options: .caseInsensitive) {
            attr[r].backgroundColor = PP.accent.opacity(0.35)
            attr[r].foregroundColor = PP.textHi
            if r.upperBound == attr.endIndex { break }
            search = r.upperBound..<attr.endIndex
        }
        return attr
    }
}
