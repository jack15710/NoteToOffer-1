// StudentEntryView.swift — r121：首启模式门（三档：在校生 / 毕业 0–2 年 / 职场人士）。
//
// 纪律：
//   - 只在「accountMode == nil && studentProfile == nil」时由 RootTabView 全屏展示。
//   - 选项 1/2 都写 account_mode="student"（同一套学生流程/端点）；选项 3 写 "professional"。
//   - 本机额外记 pp.account_mode_stage（student / early_career / professional）；
//     服务端已有模式只作为默认高亮，绝不静默替用户选（r121）。
//   - 文案不再依赖 GET /api/student/entry 的两张卡；服务端只用来取已有模式/档案。
import SwiftUI

struct StudentEntryView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @StateObject private var student = StudentAPI.shared

    /// 完成回调（RootTabView 关闭全屏门；独立预览/复用时可依赖 dismiss）
    var onDone: (() -> Void)? = nil

    init(onDone: (() -> Void)? = nil) {
        self.onDone = onDone
    }

    @State private var entry: StudentEntryBox?
    @State private var loading = true
    @State private var errorText: String?
    @State private var busyStage: StudentModeStage?
    @State private var highlightedStage: StudentModeStage?
    /// r126：只有勾选后才在下次启动跳过本选择器。
    @State private var autostart = StudentModePreference.autostart

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    header

                    if let errorText {
                        StudentInlineError(text: errorText)
                    }

                    if loading && entry == nil {
                        HStack(spacing: 10) {
                            ProgressView().tint(PP.accentText)
                            Text(L10n("Preparing your mode options..."))
                                .font(PP.font(13)).foregroundColor(PP.textMid)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 40)
                    } else {
                        StudentModeStageOptions(highlighted: highlightedStage, busy: busyStage,
                                                autostart: $autostart) { stage in
                            Task { await choose(stage) }
                        }
                    }

                    Text(L10n("You can change this anytime in My → Student Mode; both student stages share the same student flow and data."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.top, 4)
                }
                .padding(20)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle("")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                // 学生档案未完成就关掉时，Home 会显示「先完成学生资料」的入口，不会卡死
                if app.accountMode != nil {
                    ToolbarItem(placement: .cancellationAction) {
                        Button(L10n("Later")) { finish() }
                            .font(PP.font(14)).foregroundColor(PP.textLow)
                    }
                }
            }
            .task { await load() }
            .onChange(of: autostart) { _, on in StudentModePreference.setAutostart(on) }
        }
                .interactiveDismissDisabled()
    }

    // MARK: 数据

    private func load() async {
        loading = true
        defer { loading = false }
        let r = await student.entry()
        switch r {
        case .ok(let box):
            entry = box
            errorText = nil
            // r121：服务端已有模式（换机/重装）只作为「默认高亮」，不静默替用户选；
            // 用户仍需在三个档位里按真实经历确认一次。
            highlightedStage = StudentModeStage.inferred(fromAccountMode: box.mode.isEmpty ? app.accountMode : box.mode)
        case .fail(let e):
            errorText = L10n("Unable to connect to server: {0}. You can enter locally first and synchronize automatically after connecting to the Internet.", e.message)
        }
    }

    // MARK: 视图

    private var header: some View {
        VStack(alignment: .leading, spacing: 8) {
            PPBadge(text: L10n("STUDENT EDITION · Choose your review standard"))
            Text(L10n("Where to start?"))
                .font(PP.font(28, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Pick the option that matches your real experience. Options 1 and 2 both use the student flow; option 3 uses the standard flow."))
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.top, 8)
    }

    // MARK: 选择

    private func choose(_ stage: StudentModeStage) async {
        guard busyStage == nil else { return }
        busyStage = stage
        errorText = nil
        defer { busyStage = nil }

        // r126：勾选状态 + 档位先落本机；模式切换本地立即生效，服务端异步同步（失败不阻断）。
        StudentModePreference.setAutostart(autostart)
        app.switchStudentModeLocally(stage)
        finish()
    }

    /// 关闭模式门（优先走父视图回调，保证 fullScreenCover 一定收起）
    private func finish() {
        if let onDone { onDone() } else { dismiss() }
    }
}
