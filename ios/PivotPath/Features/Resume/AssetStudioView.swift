// AssetStudioView.swift — 资产工坊（v3.9.6 九槽位真接线的 App 端）。
//
// 对应服务端 POST /api/assets/run（S13 结构化/S15 编辑/S16 诊断/S17 押题/S18 JD 关键词/
// S19 速记卡/S20 英文简历/S21 打招呼/S26 投递去向）——配置台「工作流编排」资产区九个节点
// 由虚线灰置转实线后的唯一用户入口；每槽位输入表单由服务端目录下发（单一数据源）。
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

// MARK: - 模型

struct AssetSlotsReply: Decodable {
    let slots: [AssetSlot]
    let daily_limit: Int
    let daily_used: Int
}

struct AssetSlot: Decodable, Identifiable {
    let slot: String
    let name: String
    let desc: String
    let icon: String
    let inputs: [AssetSlotInput]
    var id: String { slot }
}

struct AssetSlotInput: Decodable, Identifiable {
    let key: String
    let label: String
    let required: Bool
    let max_chars: Int
    let placeholder: String
    var id: String { key }
}

struct AssetRunReply: Decodable {
    let id: String?
    let slot: String
    let name: String?
    let output: AssetJSON?
    let daily_used: Int?
    let daily_limit: Int?
}

struct AssetRunsReply: Decodable { let runs: [AssetRunItem] }

struct AssetRunItem: Decodable, Identifiable {
    let id: String
    let slot: String
    let output: AssetJSON?
    let created_at: String
}

/// 任意 JSON 节点（槽位产出结构各异，通用渲染）
enum AssetJSON: Decodable {
    case string(String)
    case number(Double)
    case bool(Bool)
    case null
    case object([String: AssetJSON])
    case array([AssetJSON])

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let b = try? c.decode(Bool.self) { self = .bool(b) }
        else if let n = try? c.decode(Double.self) { self = .number(n) }
        else if let s = try? c.decode(String.self) { self = .string(s) }
        else if let o = try? c.decode([String: AssetJSON].self) { self = .object(o) }
        else if let a = try? c.decode([AssetJSON].self) { self = .array(a) }
        else { self = .null }
    }

    /// Pretty 文本（复制用）
    func pretty() -> String {
        prettyValue(indent: 0)
    }
    private func prettyValue(indent: Int) -> String {
        let pad = String(repeating: "  ", count: indent)
        switch self {
        case .null: return "null"
        case .bool(let b): return b ? "true" : "false"
        case .number(let n): return n == n.rounded() && abs(n) < 1e15 ? String(Int(n)) : String(n)
        case .string(let s): return s
        case .array(let a):
            if a.isEmpty { return "[]" }
            return "[\n" + a.map { pad + "  " + $0.prettyValue(indent: indent + 1) }.joined(separator: ",\n") + "\n" + pad + "]"
        case .object(let o):
            if o.isEmpty { return "{}" }
            let keys = o.keys.sorted()
            return "{\n" + keys.map { k in
                pad + "  \"" + k + "\": " + o[k]!.prettyValue(indent: indent + 1)
            }.joined(separator: ",\n") + "\n" + pad + "}"
        }
    }
}

// MARK: - 九宫格主页

struct AssetStudioView: View {
    @State private var slots: [AssetSlot] = []
    @State private var dailyUsed = 0
    @State private var dailyLimit = 0
    @State private var loading = true
    @State private var loadErr: String?
    @State private var openSlot: AssetSlot?

    private let columns = Array(repeating: GridItem(.flexible(), spacing: 10), count: 3)

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                header
                if loading {
                    ProgressView().tint(PP.accentText).padding(.top, 60).frame(maxWidth: .infinity)
                } else if let loadErr {
                    Text(loadErr).font(PP.font(13)).foregroundColor(PP.red).padding(.top, 40)
                } else {
                    LazyVGrid(columns: columns, spacing: 10) {
                        ForEach(slots) { slot in
                            Button { openSlot = slot } label: { slotCard(slot) }
                                .buttonStyle(.plain)
                        }
                    }
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Toolbox·Nine handy tools"))   // v4.5 P-30：工具 Tab 家——标题随工具箱语境（原「资产工坊」）
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
        .sheet(item: $openSlot) { slot in
            AssetRunSheet(slot: slot) { await load() }
                        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("Nine weapons · ready to run"))
                .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Structured / Diagnostic / Question / Shorthand Card / English Resume / Greeting / Application Destination - the results can be copied and the history can be reviewed")
                 + (dailyLimit > 0 ? L10n(". Used {0}/{1} times today", dailyUsed, dailyLimit) : ""))
                .font(PP.font(12)).foregroundColor(PP.textMid)
        }
        .padding(.horizontal, 2)
    }

    private func slotCard(_ slot: AssetSlot) -> some View {
        VStack(spacing: 8) {
            Image(systemName: slot.icon)
                .font(.system(size: 24)).foregroundColor(PP.accentText)
                .frame(height: 30)
            Text(slot.name)
                .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                .lineLimit(1)
            Text(slot.desc)
                .font(PP.font(10)).foregroundColor(PP.textLow)
                .lineLimit(2).multilineTextAlignment(.center)
                .frame(height: 26, alignment: .top)
        }
        .padding(10)
        .frame(maxWidth: .infinity, minHeight: 112)
        .background(PP.bgCard.clipShape(PP.cardShape))
        .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous)
            .stroke(PP.accent.opacity(0.12), lineWidth: 1))
    }

    private func load() async {
        loading = slots.isEmpty
        let r: APIResult<AssetSlotsReply> = await APIClient.shared.request("GET", "/api/assets/slots", auth: false)
        switch r {
        case .ok(let v):
            slots = v.slots
            dailyUsed = v.daily_used
            dailyLimit = v.daily_limit
            loadErr = nil
        case .fail(let e):
            loadErr = e.message
        }
        loading = false
    }
}

// MARK: - 单槽位：输入表单 → 运行 → 结果

struct AssetRunSheet: View {
    let slot: AssetSlot
    var onRunDone: () async -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var values: [String: String] = [:]
    @State private var busy = false
    @State private var result: AssetRunReply?
    @State private var errMsg: String?
    @State private var history: [AssetRunItem] = []
    @State private var showHistory = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    head
                    ForEach(slot.inputs) { input in
                        inputCard(input)
                    }
                    if let errMsg {
                        Text(errMsg).font(PP.font(13)).foregroundColor(PP.red)
                    }
                    Button { Task { await run() } } label: {
                        PPPrimaryButton(title: L10n("▶ Run \"{0}\"", slot.name), loading: busy)
                    }
                    .disabled(busy || !valid)
                    .padding(.top, 4)
                    if let result {
                        resultCard(result)
                    }
                    historySection
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            // v3.9.16：键盘修复三件套（素材槽多编辑框）
            .scrollDismissesKeyboard(.interactively)
            .ppDismissKeyboardOnTap()
            .ppKeyboardDismissBar()
            .navigationTitle(slot.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button(L10n("Done")) { dismiss() } } }
            .task { await loadHistory() }
        }
    }

    private var head: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: slot.icon).font(.system(size: 20)).foregroundColor(PP.accentText)
            Text(slot.desc).font(PP.font(13)).foregroundColor(PP.textMid)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(PP.cardShape))
    }

    private func inputCard(_ input: AssetSlotInput) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(input.label + (input.required ? L10n("· Required") : L10n("· Optional")))
                    .font(PP.font(13, .semibold)).foregroundColor(input.required ? PP.textHi : PP.textMid)
                Spacer()
                Text("\(values[input.key]?.count ?? 0)/\(input.max_chars)")
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            }
            TextEditor(text: bindingFor(input)).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(13))
                .frame(minHeight: 84)
                .padding(8)
                .scrollContentBackground(.hidden)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                .overlay(alignment: .topLeading) {
                    if (values[input.key] ?? "").isEmpty {
                        Text(input.placeholder).font(PP.font(13))
                            .foregroundColor(PP.textLow.opacity(0.7))
                            .padding(12)
                            .allowsHitTesting(false)
                    }
                }
        }
        .padding(12)
        .background(PP.bgCard.clipShape(PP.cardShape))
    }

    private func bindingFor(_ input: AssetSlotInput) -> Binding<String> {
        Binding(
            get: { values[input.key] ?? "" },
            set: { v in
                // 客户端预截断（服务端仍有一道 clampRunes 闸）
                if v.count > input.max_chars {
                    values[input.key] = String(v.prefix(input.max_chars))
                } else {
                    values[input.key] = v
                }
            }
        )
    }

    private var valid: Bool {
        slot.inputs.allSatisfy { input in
            !input.required || (values[input.key] ?? "").count >= 5
        }
    }

    private func run() async {
        busy = true
        errMsg = nil
        defer { busy = false }
        let r: APIResult<AssetRunReply> = await APIClient.shared.request(
            "POST", "/api/assets/run",
            body: ["slot": slot.slot, "inputs": values])
        switch r {
        case .ok(let v):
            result = v
            await loadHistory()
            await onRunDone()
        case .fail(let e):
            errMsg = e.message
        }
    }

    private func resultCard(_ result: AssetRunReply) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Label(L10n("Output({0})", result.name ?? slot.name), systemImage: "sparkles")
                    .font(PP.font(14, .bold)).foregroundColor(PP.accentText)
                Spacer()
                #if canImport(UIKit)
                Button {
                    UIPasteboard.general.string = result.output?.pretty() ?? ""
                } label: {
                    Label(L10n("Copy JSON"), systemImage: "doc.on.doc")
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                }
                #endif
            }
            if let out = result.output {
                JSONTreeView(json: out)
            } else {
                Text(L10n("(no output)")).font(PP.font(12)).foregroundColor(PP.textLow)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(PP.cardShape))
    }

    private var historySection: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                showHistory.toggle()
                if showHistory && history.isEmpty { Task { await loadHistory() } }
            } label: {
                HStack {
                    Label(L10n("History (last 20 entries)"), systemImage: "clock.arrow.circlepath")
                        .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Image(systemName: "chevron.down")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(PP.textLow)
                        .rotationEffect(.degrees(showHistory ? 180 : 0))
                }
            }
            .buttonStyle(.plain)
            if showHistory {
                if history.isEmpty {
                    Text(L10n("No records yet")).font(PP.font(12)).foregroundColor(PP.textLow)
                } else {
                    ForEach(history) { item in
                        Button {
                            if let out = item.output {
                                result = AssetRunReply(id: item.id, slot: item.slot,
                                                        name: slot.name, output: out, daily_used: nil, daily_limit: nil)
                            }
                        } label: {
                            HStack {
                                Text(shortDate(item.created_at))
                                    .font(PP.font(12)).foregroundColor(PP.textMid)
                                Spacer()
                                Text(L10n("Look back")).font(PP.font(11)).foregroundColor(PP.accentText)
                            }
                            .padding(.vertical, 8).padding(.horizontal, 10)
                            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
        .padding(12)
        .background(PP.bgCard.clipShape(PP.cardShape))
    }

    private func loadHistory() async {
        let r: APIResult<AssetRunsReply> = await APIClient.shared.request("GET", "/api/assets/runs/\(slot.slot)")
        if case .ok(let v) = r { history = v.runs }
    }

    private func shortDate(_ s: String) -> String {
        String(s.prefix(16).replacingOccurrences(of: "T", with: " "))
    }
}

// MARK: - 通用 JSON 树渲染（对象/数组可折叠）

struct JSONTreeView: View {
    let json: AssetJSON

    var body: some View {
        node("", json, depth: 0)
    }

    /// 递归节点（v3.9.9 编译修复）：Swift 不允许 opaque return type 递归自引用
    /// （报错 "defines the opaque type in terms of itself"——节点渲染子节点时要调用自身）。
    /// 改为返回具体类型 AnyView 从类型层面断开递归；性能影响可忽略（产出 JSON 树层级浅）。
    private func node(_ key: String, _ v: AssetJSON, depth: Int) -> AnyView {
        switch v {
        case .object(let o):
            return AnyView(foldable(key: key, label: L10n("{0} items", o.count), depth: depth) {
                ForEach(o.keys.sorted(), id: \.self) { k in
                    node(k, o[k]!, depth: depth + 1)
                }
            })
        case .array(let a):
            return AnyView(foldable(key: key, label: L10n("{0} items", a.count), depth: depth) {
                ForEach(Array(a.enumerated()), id: \.offset) { i, item in
                    node("#\(i + 1)", item, depth: depth + 1)
                }
            })
        case .string(let s):
            if s.count > 60 || s.contains("\n") {
                return AnyView(row(key: key, depth: depth) {
                    Text(s).font(PP.font(12)).foregroundColor(PP.textMid)
                        .frame(maxWidth: .infinity, alignment: .leading)
                })
            } else {
                return AnyView(scalarRow(key, "“\(s)”", PP.textMid, depth))
            }
        case .number(let n):
            return AnyView(scalarRow(key, n == n.rounded() && abs(n) < 1e15 ? String(Int(n)) : String(n), PP.green, depth))
        case .bool(let b):
            return AnyView(scalarRow(key, b ? "true" : "false", PP.blue, depth))
        case .null:
            return AnyView(scalarRow(key, "null", PP.textLow, depth))
        }
    }

    // v3.9.10 编译修复：DisclosureGroup 的 content 闭包是 @escaping（存起来供展开/收起
    // 重渲染），content 参数必须标 @escaping，否则报 "Escaping closure captures
    // non-escaping parameter 'content'"；显式泛型 <C: View> 为最保守写法。
    @ViewBuilder
    private func foldable<C: View>(key: String, label: String, depth: Int,
                                   @ViewBuilder content: @escaping () -> C) -> some View {
        DisclosureGroup {
            VStack(alignment: .leading, spacing: 6) { content() }
                .padding(.leading, 10)
                .overlay(alignment: .leading) { Rectangle().fill(PP.accent.opacity(0.15)).frame(width: 1) }
        } label: {
            HStack(spacing: 6) {
                keyText(key, depth: depth)
                Text("· \(label)").font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .tint(PP.accentText)
    }

    private func scalarRow(_ key: String, _ value: String, _ tint: Color, _ depth: Int) -> some View {
        row(key: key, depth: depth) {
            Text(value).font(PP.font(12, .semibold)).foregroundColor(tint)
                .multilineTextAlignment(.trailing)
        }
    }

    private func row(key: String, depth: Int, @ViewBuilder trailing: () -> some View) -> some View {
        HStack(alignment: .top, spacing: 10) {
            keyText(key, depth: depth)
            Spacer(minLength: 8)
            trailing()
        }
    }

    private func keyText(_ key: String, depth: Int) -> some View {
        Group {
            if key.hasPrefix("#") {
                Text(key).font(PP.font(11)).foregroundColor(PP.textLow)
            } else {
                Text(key.isEmpty ? "·" : key)
                    .font(PP.font(12, .semibold))
                    .foregroundColor(PP.textHi)
            }
        }
        .padding(.leading, CGFloat(min(depth, 4) * 6))
    }
}

// MARK: - 剪贴板（复制按钮仅 iOS/Catalyst 出现；Mac target 不受影响）
