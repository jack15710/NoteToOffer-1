// ModeSwitchMenu.swift — r43a（P1）：职场 / 学生模式切换的唯一实现。
//
// 为什么抽组件：切换入口必须同时出现在「职场首页」和「学生首页」——否则切到学生模式后
// 学生首页没有回程入口，用户被困（只能去「我的」）。两处各写一套会漂移，所以这里一份实现、
// 两种外观：
//   · .toolbar：右上角 toolbar（图标 + 当前模式）
//   · .badge  ：问候行里的 PPBadge（复用旧静态徽标外观 + chevron，表明可点）
//
// 行为：调 app.setAccountMode（POST /api/student/mode + UserDefaults("pp.account_mode")）。
// RootTabView 监听 accountMode → 首页/简历/随手记三 Tab 换版；切学生且无档案时由
// r126：切换本地立即生效，服务端异步同步；失败只在「我的」提示「稍后重试同步」，不阻断。
import SwiftUI

struct ModeSwitchMenu: View {
    enum Style { case toolbar, badge }
    var style: Style = .toolbar

    @EnvironmentObject var app: AppState

    private var isStudent: Bool { app.accountMode == "student" }

    var body: some View {
        Menu {
            // r121/126：三档（1/2 同为学生流程，3 为标准流程）；本地立即切换，服务端异步同步。
            ForEach(StudentModeStage.allCases) { stage in
                Button {
                    guard app.studentStage != stage else { return }
                    app.switchStudentModeLocally(stage)
                } label: {
                    Label(stage.title, systemImage: stage.icon)
                }
                .disabled(app.studentStage == stage)
            }
        } label: {
            label
        }
        .accessibilityIdentifier(style == .toolbar ? "home.mode.menu" : "home.mode.badge")
        .accessibilityLabel(L10n("Switch mode"))
    }

    @ViewBuilder private var label: some View {
        switch style {
        case .toolbar:
            HStack(spacing: 3) {
                Image(systemName: isStudent ? "graduationcap.fill" : "briefcase.fill")
                    .font(.system(size: 12, weight: .semibold))
                Text(isStudent ? L10n("Student") : L10n("Career"))
                    .font(.system(size: 12, weight: .semibold))
            }
            .foregroundColor(PP.accentText)
        case .badge:
            HStack(spacing: 3) {
                PPBadge(text: isStudent ? L10n("Student mode") : L10n("Professional"), tint: PP.blue)
                Image(systemName: "chevron.down")
                    .font(.system(size: 8, weight: .bold)).foregroundColor(PP.textLow)
            }
        }
    }
}
