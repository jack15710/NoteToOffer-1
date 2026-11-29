// StudentRoundtableView.swift — 学生报告页「学生圆桌」（v7.1 r40）
//
// 可恢复：进入报告页 GET 最近一次成功结果（不扣额度）；404 = 无结果。
// 首次开始 / 重新生成才 POST；重新生成需确认，明确消耗 1 次 student_roundtable。
// 结果只展示后端成功响应；failed 不展示半截。429/失败退款走学生独立文案。
import SwiftUI

struct StudentRoundtableView: View {
    let reviewID: String

    @State private var result: StudentV2RoundtableResult?
    @State private var quota: StudentV2Quota?
    @State private var loadingLatest = true
    @State private var running = false
    @State private var loadError: String?
    @State private var actionError: String?
    @State private var quotaBlocked = false
    @State private var showUpgrade = false
    @State private var confirmRegenerate = false

    private var hasResult: Bool { result?.status == "done" }
    private var remaining: Int { quota?.remaining ?? 0 }
    private var limit: Int { quota?.limit ?? 0 }
    private var canRun: Bool { !running && (quota == nil || remaining > 0) }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            header
            if loadingLatest {
                HStack(spacing: 8) {
                    ProgressView().scaleEffect(0.8).tint(PP.accentText)
                    Text(L10n("Checking your latest student roundtable…"))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                }
            } else if hasResult, let result {
                resultView(result)
                if !running {
                    Button {
                        confirmRegenerate = true
                    } label: {
                        Text(L10n("Regenerate student roundtable"))
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundColor(PP.accentText)
                    }
                    .disabled(!canRun)
                    .accessibilityIdentifier("student.roundtable.regenerate")
                }
            } else {
                emptyView
            }

            if running {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("The student roundtable is thinking…"))
                        .font(.system(size: 11)).foregroundColor(PP.textMid)
                }
                .accessibilityIdentifier("student.roundtable.running")
            }

            if let loadError {
                HStack(spacing: 8) {
                    Text(loadError).font(.system(size: 11)).foregroundColor(PP.yellow)
                    Spacer()
                    Button(L10n("Retry")) { Task { await loadLatest() } }
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
                }
            }

            if let actionError {
                VStack(alignment: .leading, spacing: 6) {
                    Text(actionError).font(.system(size: 11)).foregroundColor(PP.red)
                    if quotaBlocked {
                        Button(L10n("View student plan")) { showUpgrade = true }
                            .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
                    }
                }
                .padding(8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(PP.red.opacity(0.10))
                .clipShape(RoundedRectangle(cornerRadius: 8))
                .accessibilityIdentifier("student.roundtable.error")
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard)
        .clipShape(RoundedRectangle(cornerRadius: 16))
        .overlay(RoundedRectangle(cornerRadius: 16).stroke(PP.hairline, lineWidth: 1))
        .task { await loadLatest() }
        .sheet(isPresented: $showUpgrade) { StudentUpgradeView() }
        .alert(L10n("Regenerate the student roundtable?"), isPresented: $confirmRegenerate) {
            Button(L10n("Cancel"), role: .cancel) {}
            Button(L10n("Regenerate · uses 1 credit")) { Task { await runRoundtable() } }
        } message: {
            Text(L10n("This will use 1 student roundtable credit. The previous result stays until the new one succeeds."))
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .firstTextBaseline) {
                Text(L10n("Student roundtable"))
                    .font(.system(size: 15, weight: .bold)).foregroundColor(PP.textHi)
                Spacer()
                if quota != nil {
                    Text(L10n("Student roundtable credits: {0}/{1} left", remaining, limit))
                        .font(.system(size: 10, weight: .semibold)).foregroundColor(PP.accentText)
                        .accessibilityIdentifier("student.roundtable.quota")
                }
            }
            Text(L10n("A student-focused roundtable on this report. It uses the independent student roundtable quota, never the normal review quota."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var emptyView: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("No student roundtable has been generated for this report yet."))
                .font(.system(size: 11)).foregroundColor(PP.textMid)
            if remaining == 0 && quota != nil {
                Text(L10n("No student roundtable credits left this period."))
                    .font(.system(size: 11)).foregroundColor(PP.yellow)
                Button(L10n("View student plan")) { showUpgrade = true }
                    .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.accentText)
            } else {
                Button {
                    Task { await runRoundtable() }
                } label: {
                    Text(running ? L10n("Starting…") : L10n("Start student roundtable · uses 1 credit"))
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundColor(PP.onAccent)
                        .frame(maxWidth: .infinity, minHeight: 40)
                        .background(PP.accent.opacity(canRun ? 1 : 0.5))
                        .clipShape(RoundedRectangle(cornerRadius: 10))
                }
                .buttonStyle(.plain)
                .disabled(!canRun)
                .accessibilityIdentifier("student.roundtable.start")
                Text(L10n("If the roundtable fails, the student roundtable credit is refunded automatically."))
                    .font(.system(size: 10)).foregroundColor(PP.textLow)
            }
        }
    }

    @ViewBuilder
    private func resultView(_ r: StudentV2RoundtableResult) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Latest student roundtable"))
                .font(.system(size: 12, weight: .semibold)).foregroundColor(PP.green)
                .accessibilityIdentifier("student.roundtable.result")

            if let panel = r.panel, !panel.isEmpty {
                entrySection(L10n("Roundtable panel"), panel, tint: PP.accentText)
            }
            if let opinions = r.opinions, !opinions.isEmpty {
                entrySection(L10n("Opinions"), opinions, tint: PP.textHi)
            }
            if let findings = r.findings, !findings.isEmpty {
                entrySection(L10n("Roundtable findings"), findings, tint: PP.yellow)
            }
            if let risks = r.risks, !risks.isEmpty {
                entrySection(L10n("Risks"), risks, tint: PP.red)
            }

            if remaining == 0 {
                Text(L10n("No student roundtable credits left this period."))
                    .font(.system(size: 10)).foregroundColor(PP.yellow)
                Button(L10n("View student plan")) { showUpgrade = true }
                    .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.accentText)
            }
        }
    }

    private func entrySection(_ title: String, _ entries: [StudentV2RoundtableEntry], tint: Color) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(title).font(.system(size: 11, weight: .bold)).foregroundColor(tint)
            ForEach(Array(entries.enumerated()), id: \.offset) { _, entry in
                VStack(alignment: .leading, spacing: 1) {
                    Text(entry.displayTitle).font(.system(size: 11.5, weight: .semibold)).foregroundColor(PP.textHi)
                    if let detail = entry.displayDetail {
                        Text(detail).font(.system(size: 11)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(7)
                .background(PP.bgCardHi)
                .clipShape(RoundedRectangle(cornerRadius: 8))
            }
        }
    }

    private func loadLatest() async {
        loadingLatest = true
        loadError = nil
        actionError = nil
        quotaBlocked = false
        await loadQuota()
        let r = await StudentResumeV2API.shared.latestRoundtable(reviewID: reviewID)
        await MainActor.run {
            loadingLatest = false
            switch r {
            case .ok(let d):
                // 只接受成功结果；failed/空状态不展示半截。
                if d.status == "done" {
                    result = d
                } else {
                    result = nil
                }
            case .fail(let e):
                if e.code == "NOT_FOUND" {
                    result = nil
                } else {
                    loadError = L10n("Could not load the latest student roundtable.")
                }
            }
        }
    }

    private func loadQuota() async {
        if case .ok(let b) = await StudentResumeV2API.shared.quota() {
            await MainActor.run { quota = b.roundtable }
        }
    }

    private func runRoundtable() async {
        guard !running else { return }
        running = true
        actionError = nil
        loadError = nil
        quotaBlocked = false
        let r = await StudentResumeV2API.shared.roundtable(reviewID: reviewID)
        await MainActor.run {
            running = false
            switch r {
            case .ok(let d):
                if d.status == "done" {
                    result = d
                } else {
                    actionError = L10n("The student roundtable did not return a completed result.")
                }
            case .fail(let e):
                if StudentV2ErrorCopy.isQuota(e) {
                    quotaBlocked = true
                    actionError = StudentV2ErrorCopy.display(e, feature: "student_roundtable")
                } else if e.code == "INTERNAL" {
                    actionError = L10n("The student roundtable failed. The roundtable credit was refunded automatically.")
                } else {
                    actionError = e.message
                }
            }
            Task { await loadQuota() }
        }
    }
}
