// DirectionGateSheet.swift — r119 方向门禁（主流程 / 学生流程共用）。
//
// 服务端口径（POST /api/resume/direction-check）：
//   · kind=single → normalized_title 是标准英文岗位名，可直接当 target_role（调用方不弹本 sheet）；
//   · multiple / unclear / invalid → needs_choice=true：必须选一个可行方向，或重新描述再校验。
//     没有「按原文继续」的出口，所以本 sheet 用 .interactiveDismissDisabled(true) 锁死，
//     只能通过 onResolve(normalized_title) 收口。
import SwiftUI

/// 一次方向门禁请求（sheet item；每次重新打开都是新实例，sheet 内部状态随之重置）。
struct DirectionGateRequest: Identifiable {
    let id = UUID()
    let rawText: String
    let check: DirectionCheckResult
}

struct DirectionGateSheet: View {
    let request: DirectionGateRequest
    /// 门禁通过：返回可直接作为 target_role 的标准英文岗位名；宿主负责创建评审并关闭 sheet。
    let onResolve: (String) -> Void

    @State private var check: DirectionCheckResult
    @State private var redraft: String
    /// 没有候选方向时直接进入「重新描述」；有候选时先让用户选。
    @State private var editing: Bool
    @State private var checking = false
    @State private var checkError: String?

    init(request: DirectionGateRequest, onResolve: @escaping (String) -> Void) {
        self.request = request
        self.onResolve = onResolve
        _check = State(initialValue: request.check)
        _redraft = State(initialValue: request.rawText)
        _editing = State(initialValue: request.check.candidates.isEmpty)
    }

    private var isMultiple: Bool { check.kind == "multiple" }

    private var redraftText: String {
        redraft.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(L10nPunct.quoted(request.rawText))
                            .font(PP.font(12)).foregroundColor(PP.textLow)
                            .lineLimit(3)
                        Text(isMultiple
                             ? L10n("A review serves one direction at a time. Bundling several directions means none of them lands, and all of them get rejected more easily.")
                             : L10n("We need one clear direction before the review can start."))
                            .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    if !check.candidates.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            Text(L10n("Choose the direction to optimize for this review"))
                                .font(PP.font(13, .bold)).foregroundColor(PP.textMid)
                            ForEach(check.candidates) { candidate in
                                candidateRow(candidate)
                            }
                        }
                    }

                    if let note = check.note?.trimmingCharacters(in: .whitespacesAndNewlines), !note.isEmpty {
                        Text(note)
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    if let checkError {
                        Text(checkError)
                            .font(PP.font(12)).foregroundColor(PP.red)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    if editing {
                        redraftEditor
                    } else {
                        Button {
                            withAnimation(.easeInOut(duration: 0.18)) { editing = true }
                        } label: {
                            Text(L10n("Re-describe"))
                                .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                                .frame(maxWidth: .infinity, minHeight: 44)
                                .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("v71.directionGate.redescribe")
                    }
                }
                .padding(18)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Target direction"))
            .navigationBarTitleDisplayMode(.inline)
        }
        .interactiveDismissDisabled(true)
        .presentationDetents([.large])
        .presentationDragIndicator(.hidden)
        .accessibilityIdentifier("v71.directionGate.sheet")
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
    }

    private func candidateRow(_ candidate: DirectionCheckCandidate) -> some View {
        Button {
            onResolve(candidate.normalized_title)
        } label: {
            HStack(alignment: .center, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(candidate.normalized_title)
                        .font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)
                    if candidate.raw != candidate.normalized_title, !candidate.raw.isEmpty {
                        Text(candidate.raw)
                            .font(PP.font(11)).foregroundColor(PP.textLow)
                            .lineLimit(2)
                    }
                }
                Spacer(minLength: 8)
                Image(systemName: "chevron.right")
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous)
                .strokeBorder(PP.accent.opacity(0.22), lineWidth: 1))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("v71.directionGate.candidate.\(candidate.id)")
    }

    private var redraftEditor: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Describe one target role, e.g. backend engineer."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            TextEditor(text: $redraft)
                .scrollContentBackground(.hidden)
                .foregroundColor(PP.textHi)
                .font(PP.font(14))
                .frame(minHeight: 84)
                .padding(8)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                .accessibilityIdentifier("v71.directionGate.input")
            Button {
                recheck()
            } label: {
                HStack(spacing: 6) {
                    if checking { ProgressView().controlSize(.mini) }
                    Text(checking ? L10n("Checking…") : L10n("Check again"))
                }
                .font(PP.font(14, .semibold)).foregroundColor(PP.onColor)
                .frame(maxWidth: .infinity, minHeight: 46)
                .background((checking || redraftText.isEmpty ? PP.bgCardHi : PP.accent)
                    .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
            }
            .buttonStyle(.plain)
            .disabled(checking || redraftText.isEmpty)
            .accessibilityIdentifier("v71.directionGate.recheck")
        }
    }

    /// 重新描述后再校验：single → 直接收口；否则刷新候选/说明，仍留在本 sheet（不能取消）。
    private func recheck() {
        let text = redraftText
        guard !text.isEmpty, !checking else { return }
        checking = true
        checkError = nil
        Task {
            do {
                let result = try await V71API.shared.directionCheck(text: text)
                await MainActor.run {
                    checking = false
                    if let title = result.resolvedTitle {
                        onResolve(title)
                    } else {
                        check = result
                    }
                }
            } catch let failure {
                await MainActor.run {
                    checking = false
                    checkError = (failure as? APIError)?.message ?? L10n("Direction check failed. Please retry.")
                }
            }
        }
    }
}
