// StudentDirectionsView.swift — 专业常见方向（4 张卡 + major preset 条 + cohort 区块 + 自填方向）。
//
// 硬约束（09 §3/§4）：
//   cohort_baseline.available == false 或 sample_size < 10 时，页面任何位置都不出现「本校 X%」；
//   客户端不自己拼百分比，只显示「本校样本不足，先看专业常见方向」。
import SwiftUI

struct StudentDirectionsView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.showPaywall) private var showPaywall
    @StateObject private var student = StudentAPI.shared

    /// 选中回调（Home 用它重拉首页，保证新 CTA 立刻可见）
    var onSelected: (() -> Void)? = nil

    init(onSelected: (() -> Void)? = nil) {
        self.onSelected = onSelected
    }

    @State private var data: StudentDirectionsBox?
    @State private var loading = true
    @State private var errorText: String?
    @State private var quotaMessage: String?
    @State private var busyTitle: String?
    @State private var customDirection = ""
    @State private var toast: String?
    @State private var needOnboarding = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header

                if let errorText {
                    StudentInlineError(text: errorText)
                }
                if let quotaMessage {
                    StudentQuotaHint(message: quotaMessage) {
                        showPaywall.wrappedValue = PaywallContext(reason: .generic)
                    }
                }

                if loading && data == nil {
                    HStack(spacing: 10) {
                        ProgressView().tint(PP.accentText)
                        Text("正在整理你专业常见的方向…").font(PP.font(13)).foregroundColor(PP.textMid)
                    }
                    .frame(maxWidth: .infinity).padding(.vertical, 30)
                } else if needOnboarding {
                    onboardingPrompt
                } else if let data {
                    if !data.majorPreset.isEmpty {
                        presetStrip(data)
                    }
                    cohortBlock(data)
                    if !data.cards.isEmpty {
                        ForEach(data.cards) { card in
                            directionCard(card, selected: data.selected == card.title)
                        }
                    } else {
                        StudentCard {
                            StudentEmptyState(icon: "safari",
                                              title: "还没有方向卡",
                                              message: "先完成学生资料（专业 + 毕业年份），方向卡会自动生成。")
                        }
                    }
                    customDirectionBlock
                    if !data.note.isEmpty {
                        StudentInlineNote(text: data.note)
                    }
                } else {
                    StudentCard {
                        StudentEmptyState(icon: "wifi.exclamationmark",
                                          title: "方向卡拉不到",
                                          message: "检查网络后下拉刷新；或者先回首页记一条。")
                        Button { Task { await load() } } label: {
                            StudentSecondaryButton(title: "重试", icon: "arrow.clockwise")
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle("方向")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        .task { await load() }
        .studentToast($toast)
        .ppDismissKeyboardOnTap()
        .ppKeyboardDismissBar()
    }

    // MARK: 顶部

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(data?.prompt.isEmpty == false ? (data?.prompt ?? "") : "先选一个主方向，之后可以换；不确定也没关系。")
                .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            if let d = data, !d.selected.isEmpty {
                HStack(spacing: 6) {
                    Text("当前主方向").font(PP.font(11)).foregroundColor(PP.textLow)
                    PPBadge(text: d.selected, tint: PP.green)
                }
            } else if let p = app.studentProfile, !p.targetDirection.isEmpty {
                HStack(spacing: 6) {
                    Text("当前主方向").font(PP.font(11)).foregroundColor(PP.textLow)
                    PPBadge(text: p.targetDirection, tint: PP.green)
                }
            }
        }
    }

    // MARK: major preset 条

    private func presetStrip(_ data: StudentDirectionsBox) -> some View {
        StudentCard(title: "专业常见方向", kicker: data.major.isEmpty ? "MAJOR PRESET" : data.major) {
            VStack(alignment: .leading, spacing: 8) {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(data.majorPreset, id: \.self) { title in
                            Button {
                                customDirection = title
                            } label: {
                                StudentChip(title: title,
                                            selected: data.selected == title || customDirection == title)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                StudentInlineNote(text: "专业预设（非本校数据）；点一下填入下方输入框，再确认。")
            }
        }
    }

    // MARK: cohort 区块（样本 <10 绝不展示百分比）

    @ViewBuilder
    private func cohortBlock(_ data: StudentDirectionsBox) -> some View {
        let cb = data.cohortBaseline
        if let cb, cb.canShowPercent {
            StudentCard(title: "本校样本", kicker: "COHORT") {
                VStack(alignment: .leading, spacing: 9) {
                    ForEach(cb.distribution) { row in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text(row.direction)
                                    .font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                                Spacer()
                                Text("\(row.pct)% · \(row.count) 人")
                                    .font(PP.font(11)).foregroundColor(PP.textMid)
                            }
                            ProgressView(value: Double(max(0, min(100, row.pct))), total: 100)
                                .tint(PP.accentText)
                        }
                    }
                    if !cb.note.isEmpty {
                        StudentInlineNote(text: cb.note)
                    }
                    if cb.demo {
                        StudentInlineNote(text: "当前为 demo 数据，非真实统计。", icon: "exclamationmark.circle")
                    }
                }
            }
        } else {
            StudentCard(title: "本校样本", kicker: "COHORT") {
                VStack(alignment: .leading, spacing: 6) {
                    Text("本校样本不足，先看专业常见方向")
                        .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                    Text(cohortFallbackText(cb))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    private func cohortFallbackText(_ cb: StudentCohortBaseline?) -> String {
        guard let cb else { return "还没有本校聚合数据；下方方向卡标注为「专业预设」，不是本校统计。" }
        if cb.sampleSize > 0 {
            return "本校样本 \(cb.sampleSize) 人（少于 10 不展示百分比）。方向卡按专业常见路径给出，仅供参考。"
        }
        return "你还没有绑定学校；方向卡使用专业预设，不是本校统计。"
    }

    // MARK: 方向卡

    private func directionCard(_ card: StudentDirectionCard, selected: Bool) -> some View {
        // 双重保险：样本不足时，即使服务端误下发 cohort_note 也不渲染
        let allowCohortNote = data?.cohortCanShowPercent == true
        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(card.title)
                        .font(PP.font(17, .bold)).foregroundColor(PP.textHi)
                    if !card.typicalRoles.isEmpty {
                        Text(card.typicalRoles.joined(separator: " · "))
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer()
                VStack(spacing: 2) {
                    Text("\(card.match)%")
                        .font(PP.font(18, .bold)).foregroundColor(PP.accentText)
                    Text("匹配").font(PP.font(9)).foregroundColor(PP.textLow)
                }
            }

            if !card.reasons.isEmpty {
                VStack(alignment: .leading, spacing: 5) {
                    ForEach(card.reasons) { reason in
                        HStack(alignment: .top, spacing: 6) {
                            Image(systemName: "quote.opening")
                                .font(.system(size: 9)).foregroundColor(PP.accentText).padding(.top, 2)
                            Text(reason.quote)
                                .font(PP.font(11)).foregroundColor(PP.textMid)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
            }

            if allowCohortNote, !card.cohortNote.isEmpty {
                Text(card.cohortNote)
                    .font(PP.font(11)).foregroundColor(PP.textMid)
            }
            if !card.majorNote.isEmpty {
                StudentInlineNote(text: card.majorNote)
            }
            if !card.sponsorshipNote.isEmpty {
                StudentInlineNote(text: card.sponsorshipNote, icon: "globe")
            }

            HStack(spacing: 10) {
                if selected {
                    PPBadge(text: "当前主方向", tint: PP.green)
                    Spacer()
                } else {
                    Spacer()
                    Button {
                        Task { await select(card.title) }
                    } label: {
                        StudentSecondaryButton(title: "选这个方向",
                                               icon: "checkmark",
                                               tint: PP.accentText,
                                               busy: busyTitle == card.title)
                    }
                    .buttonStyle(.plain)
                    .disabled(busyTitle != nil)
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(PP.cardShape))
        .overlay(PP.cardShape.stroke(selected ? PP.green.opacity(0.55) : PP.bgCardHi, lineWidth: 1))
    }

    // MARK: 自填方向

    private var customDirectionBlock: some View {
        StudentCard(title: "你的方向不在上面？", kicker: "CUSTOM") {
            VStack(alignment: .leading, spacing: 9) {
                HStack(spacing: 8) {
                    TextField("比如 Product Operations", text: $customDirection)
                        .font(PP.font(14))
                        .padding(11)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
                        .autocorrectionDisabled()
                    Button {
                        Task { await select(customDirection) }
                    } label: {
                        StudentSecondaryButton(title: "用这个方向",
                                               icon: "arrow.right",
                                               busy: busyTitle == customDirection)
                    }
                    .buttonStyle(.plain)
                    .disabled(busyTitle != nil || customDirection.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                StudentInlineNote(text: "自填方向也会成为主方向；服务端会给出最接近的专业方向作参考，不强制。")
            }
        }
    }

    // MARK: 空态

    /// r126：不再收集学生档案——旧方向卡需要历史档案，新用户直接去「粘贴简历 → 评审」。
    private var onboardingPrompt: some View {
        StudentCard {
            StudentEmptyState(icon: "doc.text.magnifyingglass",
                              title: L10n("Paste your resume to start the review"),
                              message: L10n("Student mode no longer asks for a student profile. Paste or import your resume, then run the review."))
            NavigationLink {
                ReviewFlowV71View(service: .student)
            } label: {
                PPPrimaryButton(title: L10n("Paste resume & start review"), height: 46)
            }
            .buttonStyle(.plain)
        }
    }

    // MARK: 数据

    private func load() async {
        loading = true
        defer { loading = false }
        let r = await student.directions()
        switch r {
        case .ok(let box):
            data = box
            errorText = nil
            needOnboarding = false
        case .fail(let e):
            if e.code == "PROFILE_MISSING" {
                needOnboarding = true
                errorText = nil
            } else {
                errorText = e.message
            }
        }
    }

    private func select(_ direction: String) async {
        let target = direction.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !target.isEmpty, busyTitle == nil else { return }
        // 已经是当前主方向 → 不再打服务端（避免无意义的方向重匹配额度消耗）
        if let current = data?.selected, !current.isEmpty, current == target {
            toast = "已经是你的主方向"
            return
        }
        busyTitle = target
        errorText = nil
        quotaMessage = nil
        defer { busyTitle = nil }

        let r = await student.resolveDirection(target)
        switch r {
        case .ok(let box):
            // 服务端已把 target_direction 写进 profile；同步本地摘要
            await app.loadStudentProfile()
            var msg = "已选为主方向：\(box.direction)"
            if !box.matched { msg += "（自定义方向）" }
            toast = msg
            onSelected?()
            dismiss()
        case .fail(let e):
            if e.isQuota {
                quotaMessage = "方向重匹配额度已用完（\(e.message)）。你可以先沿用当前方向，或查看订阅。"
            } else {
                errorText = e.message
            }
        }
    }
}
