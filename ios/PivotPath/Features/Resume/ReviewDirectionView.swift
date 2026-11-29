// ReviewDirectionView.swift — v5.0 W2-06（P50-05 / FR-50-28/29）：方向页。
//
// 【区块】①四方向卡 2×2（方向名+匹配分；卡1=主方向「主方向 · 已定稿」标+「查看简历」）
// ②每卡「降级润色导出」按钮 ③免费：主方向导出可用 + 第 2 方向一次降级润色可用 + 3/4 挂墙
// （墙文案逐字件「第一个方向已包含——解锁无限方向润色与导出」）；付费全部可用且全走降级模型
// （全功能模型只在首跑用一次——服务端已按此编排）。
// W8-05 遗留接线：润色导出 → P50-21 TemplatePickerView（PDF/DOCX 双格式，挂墙口径不变）。
import SwiftUI

struct ReviewDirectionView: View {
    let versionID: String    // 确认落版生成的新版本
    let reportID: String

    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall
    @State private var directions: [Dir] = []
    @State private var goTemplate: Dir?
    @State private var polishingKey: String?
    @State private var polishedTexts: [String: String] = [:]
    @State private var toast: String?
    @State private var busy = false

    struct Dir: Identifiable, Codable {
        let title: String
        let match_score: Double
        let primary: Bool
        var id: String { title }
    }
    private let polishUsedKey = "pp.direction_polish_used" // 免费：每账号一次降级润色方向（FR-50-29）

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text(L10n("Four directions for you to choose - the primary direction has been finalized")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                Text(L10n("The matching score is calculated based on your resume and target position; other directions can be downgraded, polished and exported."))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
                LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 12) {
                    ForEach(directions) { d in
                        directionCard(d)
                    }
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Direction")).navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .overlay(alignment: .bottom) {
            if let toast {
                Text(toast).font(PP.font(12)).foregroundColor(PP.toastText)
                    .padding(.horizontal, 14).padding(.vertical, 8)
                    .background(Capsule().fill(PP.toastBg)).padding(.bottom, 30)
            }
        }
        .sheet(item: $goTemplate) { d in
            TemplatePickerView(versionID: versionID,
                               versionName: d.primary ? L10n("Primary direction · Finalized") : L10n("Direction · {0}", d.title),
                               fullText: currentFullText(for: d),
                               direction: nil, onExported: nil)
        }
    }

    private func directionCard(_ d: Dir) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(d.title).font(PP.font(13, .bold)).foregroundColor(PP.textHi).lineLimit(2)
                Spacer()
                if d.primary {
                    Text(L10n("Primary direction · Finalized")).font(PP.font(9, .bold)).foregroundColor(PP.onColor)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(Capsule().fill(PP.green))
                }
            }
            HStack(alignment: .firstTextBaseline, spacing: 3) {
                Text("\(Int(d.match_score))").font(PP.font(22, .bold)).foregroundColor(PP.accentText)
                Text(L10n("Match points")).font(PP.font(10)).foregroundColor(PP.textLow)
            }
            if d.primary {
                Button {
                    goTemplate = d
                } label: {
                    Text(L10n("View resume")).font(PP.font(12, .semibold)).foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 34)
                        .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
            } else {
                Button {
                    polishTapped(d)
                } label: {
                    HStack {
                        if polishingKey == d.id { ProgressView().tint(PP.onAccent) }
                        Text(polishedTexts[d.id] != nil ? L10n("Polish export") : L10n("Downgrade polish"))
                    }
                    .font(PP.font(12, .semibold)).foregroundColor(PP.onAccent)
                    .frame(maxWidth: .infinity, minHeight: 34)
                    .background(PP.blue.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                .disabled(polishingKey == d.id)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
        .overlay(RoundedRectangle(cornerRadius: 12)
            .stroke(d.primary ? PP.green.opacity(0.5) : Color.clear, lineWidth: 1.2))
    }

    private func load() async {
        struct Box: Codable { let stage1: Stage1?; struct Stage1: Codable { let directions: [Dir]? } }
        let r: APIResult<Box> = await app.api.request("GET", "/api/review/report/\(reportID)")
        if case .ok(let b) = r {
            directions = (b.stage1?.directions ?? []).sorted { ($0.primary ? 0 : 1) < ($1.primary ? 0 : 1) }
        }
        // 落版版本全文（主方向「查看简历」→ P50-21 渲染源）
        struct HistBox: Codable { let versions: [V]?; struct V: Codable { let id: String; let full_text: String? } }
        let h: APIResult<HistBox> = await app.api.request("GET", "/api/resume/history")
        if case .ok(let hb) = h, let v = (hb.versions ?? []).first(where: { $0.id == versionID }) {
            versionFullText = v.full_text ?? ""
        }
        // v9.15.2：free 层历史列表会截断 full_text（导出交付物付费墙），但模板预览需要全文。
        // 列表为空时拉所有者预览接口（不截断；导出仍由 exportTapped 的付费墙把闸）。
        if versionFullText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            struct PreviewBox: Codable { let full_text: String? }
            let pv: APIResult<PreviewBox> = await app.api.request("GET", "/api/resume/version/\(versionID)/preview")
            if case .ok(let pb) = pv, let t = pb.full_text, !t.isEmpty { versionFullText = t }
        }
    }

    private func polishTapped(_ d: Dir) {
        let paid = app.isPaid
        let used = UserDefaults.standard.bool(forKey: polishUsedKey)
        // FR-50-29：免费=主方向导出 + 第 2 方向一次降级润色；3/4 挂墙（逐字件）
        if !paid && used {
            showPaywall.wrappedValue = PaywallContext(reason: .directionPolish)
            return
        }
        polishingKey = d.id
        Task { @MainActor in
            defer { polishingKey = nil }
            // 降级润色（轻量模型轨——服务端 rtPolishStart 即润色 job；pro 通道按权益放开）
            let r: APIResult<RTPolishJobBox> = await app.rtPolishStart(scope: [d.title])
            switch r {
            case .ok(let box):
                var done = false
                let taskID = box.task_id ?? ""
                for _ in 0..<45 {
                    try? await Task.sleep(nanoseconds: 4_000_000_000)
                    let st: APIResult<RTPolishJobBox> = await app.rtPolishStatus(taskID: taskID)
                    if case .ok(let sb) = st, sb.state == "done" {
                        let text = sb.result?.polished?.first?.polished_text ?? ""
                        polishedTexts[d.id] = text
                        UserDefaults.standard.set(true, forKey: polishUsedKey)
                        showToast(L10n("Polished - Exportable (downgraded model track)"))
                        done = true
                        break
                    }
                    if case .ok(let sb) = st, sb.state == "failed" { break }
                }
                if !done { showToast(L10n("The polish is still running - come back later to export")) }
            case .fail(let e):
                showToast(e.message)
            }
        }
    }
    private func showToast(_ t: String) {
        withAnimation { toast = t }
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 2_400_000_000)
            withAnimation { toast = nil }
        }
    }
    /// 该方向当前导出的正文：已润色用润色文本（降级产物），未润色用落版版本全文
    private func currentFullText(for d: Dir) -> String {
        if let t = polishedTexts[d.id], !t.isEmpty { return t }
        return versionFullText ?? ""
    }
    @State private var versionFullText: String = ""
}

// PaywallReason 追加方向润色墙（枚举只加 case 纪律）
