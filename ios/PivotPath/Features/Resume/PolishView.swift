// PolishView.swift — v4.0 第四幕之一 · 轻量润色（§6.4；pro 权益）
//
// 定位：秘书，不是代笔——润色只做文字与格式整理，不新增事实（服务端数字实体守卫 + S31 提示词双防线）。
// 页面：段落清单（已编辑落地段落，每段开关，默认关）→ 开始润色 → diff 卡（原文红删 → 绿增 + 每处理由）
// → 逐段「采用/保留原样」→ 进入 1+1 生成。
// 空态（尚无落地段落）：文案 + 「回到纪要」主按钮（免费用户不被留在死路）。
import SwiftUI

struct PolishView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall
    @Environment(\.dismiss) private var dismiss

    @State private var minutes: RTMinutesBox?
    @State private var selected: Set<String> = []       // 选中润色的段落 ID（默认关）
    @State private var jobID: String?
    @State private var jobState: String?
    @State private var jobError: String?
    @State private var result: RTPolishJobBox.RTPolishResult?
    @State private var adopted: Set<String> = []        // 已「采用」的段落
    @State private var busy = false
    // 润色轮询任务句柄（4s × 45 ≈ 3 分钟）——离场 cancel（try? sleep 吞取消信号，循环内需显式检查）
    @State private var polishTask: Task<Void, Never>?
    // v4.2 D13：快改任务预填卡（对照报告「去润色」经 AppState 跨页传递；提示性预填不动 scope 逻辑）
    @State private var prefillTask: PolishPrefillTask?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                // v4.2 D13：快改任务卡置顶（来自投递预演对照报告——落地修改后即完成闭环）
                if let pre = prefillTask {
                    prefillCard(pre)
                }
                header
                if let result {
                    diffList(result)
                } else if jobState == "running" {
                    waitingCard
                } else {
                    sectionList
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Light touch up"))
        .navigationBarTitleDisplayMode(.inline)
        .task {
            consumePrefill()   // v4.2 D13：接住跨页预填（消费即清——不串入后续到访）
            await load()
        }
        .onDisappear { polishTask?.cancel() }
    }

    // MARK: v4.2 D13：快改任务预填（提示卡——不新增事实纪律同源：只把已有事实写进对应段落）

    /// 接住 AppState.pendingPolishPrefill（消费即清）；卡片可手动关——润色 scope 逻辑不动
    private func consumePrefill() {
        if let p = app.pendingPolishPrefill {
            prefillTask = p
            app.pendingPolishPrefill = nil
        }
    }

    private func prefillCard(_ pre: PolishPrefillTask) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "target")
                .font(.system(size: 15)).foregroundColor(PP.accentText)
                .padding(.top, 2)
            VStack(alignment: .leading, spacing: 3) {
                Text(L10n("Quick change task: write \"{0}\" into your resume — {1}", pre.term, pre.fixHint))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                    .fixedSize(horizontal: false, vertical: true)
                Text(L10n("From the application screening comparison report - after the modification below, the closed loop will be completed (only write the facts you have done)"))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            Button {
                prefillTask = nil
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: 12)).foregroundColor(PP.textLow)
                    .frame(minWidth: 44, minHeight: 44)   // 命中区 ≥44pt
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Text(L10n("Close the quick change task card")))
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("Secretary, not ghostwriter"))
                .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
            Text(L10n("The polishing only involves editing the text and formatting - every change is accompanied by a reason, and no new facts are added."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
        }
    }

    /// 段落清单（已编辑落地的段落；每段右侧开关默认关）
    private var sectionList: some View {
        VStack(alignment: .leading, spacing: 10) {
            if landedSections.isEmpty {
                // 空态：免费用户不被留在死路
                VStack(spacing: 12) {
                    Image(systemName: "text.badge.checkmark")
                        .font(.system(size: 34)).foregroundColor(PP.textLow)
                    Text(L10n("First make a few modifications in the minutes, and we will help you polish them here."))
                        .font(PP.font(14)).foregroundColor(PP.textMid)
                    Button(L10n("Back to minutes")) { dismiss() }
                        .font(PP.font(14, .semibold)).foregroundColor(PP.accentText)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 40)
            } else {
                Text(L10n("Edited paragraphs that are practical (check the ones you want to polish)"))
                    .font(PP.font(13, .bold)).foregroundColor(PP.textHi)
                ForEach(landedSections, id: \.0) { ref, text in
                    HStack(alignment: .top, spacing: 10) {
                        Toggle("", isOn: Binding(
                            get: { selected.contains(ref) },
                            set: { v in
                                if v { selected.insert(ref) } else { selected.remove(ref) }
                            }))
                            .labelsHidden()
                            .tint(PP.accentText)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(ref)
                                .font(PP.font(10)).foregroundColor(PP.textLow)
                            Text(text)
                                .font(PP.font(12)).foregroundColor(PP.textMid)
                                .lineLimit(3)
                        }
                    }
                    .padding(10)
                    .background(RoundedRectangle(cornerRadius: 10).fill(PP.bgCard))
                }
                Button {
                    polishTask = Task { await startPolish() }
                } label: {
                    PPPrimaryButton(title: L10n("Start polishing ({0} paragraph)", selected.count), loading: busy)
                }
                .buttonStyle(.plain)
                .disabled(selected.isEmpty || busy)   // v4.2 F12.2：scope 为空 → 按钮置灰
                // v4.2 F12.2：非空守卫提示（逐字——与服务端 INVALID_SCOPE 文案一致）
                if selected.isEmpty {
                    Text(L10n("First implement at least one paragraph of modification in the minutes"))
                        .font(PP.font(12)).foregroundColor(PP.textLow)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    /// 等待卡（轮询 4s）
    private var waitingCard: some View {
        VStack(spacing: 10) {
            ProgressView().tint(PP.accentText)
            Text(L10n("The secretary is sorting out your wording paragraph by paragraph..."))
                .font(PP.font(13)).foregroundColor(PP.textMid)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 40)
        .modifier(PP.cardBG())
    }

    /// 结果列表：每段 diff 卡（原文红删 → 润色后绿增 + 每处改动一句理由）
    private func diffList(_ result: RTPolishJobBox.RTPolishResult) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            if let polished = result.polished, !polished.isEmpty {
                ForEach(polished) { sec in
                    diffCard(sec)
                }
            } else {
                Text(L10n("There are no changes that need polishing this round"))
                    .font(PP.font(13)).foregroundColor(PP.textMid)
                    .padding(.vertical, 24)
                    .frame(maxWidth: .infinity)
            }
        }
    }

    private func diffCard(_ sec: RTPolishJobBox.PolishedSection) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(sec.section_id)
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                Spacer()
                if adopted.contains(sec.section_id) {
                    Label(L10n("Adopted"), systemImage: "checkmark.circle.fill")
                        .font(PP.font(10, .bold)).foregroundColor(PP.green)
                }
            }
            // 原文（红删）→ 润色后（绿增）
            Text(sec.polished_text)
                .font(PP.font(13)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            // 每处改动附一句理由
            if let changes = sec.changes {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(Array(changes.enumerated()), id: \.offset) { _, ch in
                        HStack(alignment: .top, spacing: 6) {
                            Text(changeTypeBadge(ch.type))
                                .font(PP.font(9, .bold)).foregroundColor(PP.accentText)
                            VStack(alignment: .leading, spacing: 1) {
                                Text("\(ch.before ?? "") → \(ch.after ?? "")")
                                    .font(PP.font(11)).foregroundColor(PP.textMid)
                                Text(ch.reason ?? "")
                                    .font(PP.font(10)).foregroundColor(PP.textLow)
                            }
                        }
                    }
                }
                .padding(8)
                .background(RoundedRectangle(cornerRadius: 8).fill(PP.bgCard))
            }
            // 逐段可选（不搞一键全替）
            if !adopted.contains(sec.section_id) {
                HStack(spacing: 8) {
                    Button {
                        adopted.insert(sec.section_id)
                        Task { await adopt(sec) }
                    } label: {
                        Text(L10n("Use"))
                            .font(PP.font(12, .semibold)).foregroundColor(PP.green)
                            .padding(.horizontal, 14).padding(.vertical, 7)
                            .background(RoundedRectangle(cornerRadius: 9).fill(PP.green.opacity(0.14)))
                    }
                    .buttonStyle(.plain)
                    Button(L10n("Leave it as is")) { }
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                        .padding(.horizontal, 14).padding(.vertical, 7)
                        .background(RoundedRectangle(cornerRadius: 9).fill(PP.bgCard))
                        .buttonStyle(.plain)
                }
            }
        }
        .padding(12)
        .background(RoundedRectangle(cornerRadius: 12).fill(PP.bgCard))
    }

    private func changeTypeBadge(_ t: String?) -> String {
        switch t {
        case "merge": return L10n("Merge")
        case "verb": return L10n("Verb")
        case "format": return L10n("Format")
        case "dedup": return L10n("Remove duplicates")
        default: return L10n("Tidy")
        }
    }

    // MARK: 数据与动作

    private var landedSections: [(String, String)] {
        guard let m = minutes else { return [] }
        var out: [(String, String)] = []
        for role in m.roles {
            for op in role.opinions ?? [] {
                if let st = op.status, st == "accepted" || st == "edited",
                   let text = op.edited_text, !text.isEmpty {
                    out.append((op.resume_line_ref ?? op.id, text))
                }
            }
        }
        return out
    }

    private func load() async {
        let r: APIResult<RTMinutesBox> = await app.rtMinutes()
        if case .ok(let box) = r { minutes = box }
    }

    private func startPolish() async {
        guard !selected.isEmpty else { return }   // v4.2 F12.2：空 scope 提交被拦（服务端 INVALID_SCOPE 同款口径，双保险）
        busy = true
        defer { busy = false }
        let r: APIResult<RTPolishJobBox> = await app.rtPolishStart(scope: Array(selected))
        switch r {
        case .ok(let box):
            jobID = box.task_id
            jobState = "running"
            await poll()
        case .fail(let e):
            jobError = e.message
            jobState = "failed"
        }
    }

    private func poll() async {
        guard let id = jobID else { return }
        for _ in 0..<45 {   // 4s × 45 ≈ 3 分钟
            let r: APIResult<RTPolishJobBox> = await app.rtPolishStatus(taskID: id)
            if case .ok(let box) = r {
                jobState = box.state
                jobError = box.error
                result = box.result
                if box.state == "done" || box.state == "failed" { return }
            }
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            if Task.isCancelled { return } // 离场即停——页面销毁后不再空转请求
        }
    }

    /// 采用：润色后文本作为该意见的 edited 落地（进 FreezeSnapshot 参与后续 1+1）
    private func adopt(_ sec: RTPolishJobBox.PolishedSection) async {
        // 从 minutes 找该段落对应的意见 id，重提交 edited_text = polished_text
        guard let m = minutes else { return }
        for role in m.roles {
            for op in role.opinions ?? [] {
                if op.resume_line_ref == sec.section_id,
                   let st = op.status, st == "accepted" || st == "edited" {
                    let update = RTInteractUpdate(id: op.id, status: st, editedText: sec.polished_text)
                    let _: APIResult<RTInteractStateBox> = await app.rtSubmitOpinion(update)
                    return
                }
            }
        }
    }
}
