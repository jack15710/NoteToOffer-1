// V71InterviewP0UITests.swift — v7.1 r25 面试 P0 验收（真实 18140 测试服务 + 种子账号 v71-iv-p0）。
//
// 覆盖：
//   1) IV-P0-02 绑定岗位/方向卡：v7.1 无岗位版本 → 点修复卡 → 选方向保存 → CTA 可用；
//   2) IV-P0-01 拒绝麦克风 → 真正切文字模式（TextEditor + 提交回答）并可推进一题；
//   3) IV-P1-02 最近十次 reported → 报告（不是「进行中」死行）；
//   4) IV-P1-03 报告尾部「回历史复盘」→ 历史列表，不是 dismiss 回已结束房间；
//   5) 报告尾部「再来一场」→ pop 到面试 Tab 根并重置开面。
//
// 运行前置：
//   · 127.0.0.1:18140 是 r25 二进制 + /tmp/r25-iv 数据；账号 v71-iv-p0 已有
//     ver_unbound（无岗位）/ver_bound（Backend Engineer + dir_p0）/reported+abandoned+asking 场次；
//   · 麦克风拒绝：xcrun simctl privacy <device> revoke microphone com.notetooffer.app（运行脚本已做）。
import XCTest

final class V71InterviewP0UITests: XCTestCase {
    private let base = "http://127.0.0.1:18140"
    private let deviceID = "v71-iv-p0"

    private func launch() -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = deviceID
        app.launchArguments += ["-pp.account_mode", "professional", "-pp.migration_v45", "YES"]
        app.launch()

        let migration = app.buttons["我知道了"].firstMatch
        if migration.waitForExistence(timeout: 6) { migration.tap() }
        let professional = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "进入职场模式")).firstMatch
        if professional.waitForExistence(timeout: 6) { professional.tap() }

        let interviewTab = app.tabBars.buttons["面试"].firstMatch
        XCTAssertTrue(interviewTab.waitForExistence(timeout: 60), app.debugDescription)
        interviewTab.tap()
        XCTAssertTrue(app.navigationBars["面试阵容"].firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        return app
    }

    @discardableResult
    private func scrollTo(_ e: XCUIElement, _ app: XCUIApplication, max: Int = 14) -> Bool {
        for _ in 0..<max {
            if e.exists && e.isHittable { return true }
            app.swipeUp()
        }
        return e.exists && e.isHittable
    }

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    // MARK: 1) 绑定岗位/方向卡 → CTA 可用

    func testBindDirectionCardEnablesCTA() {
        let app = launch()
        let card = app.buttons["interview.bindCard"].firstMatch
        XCTAssertTrue(scrollTo(card, app), "未找到绑定岗位/方向修复卡：\(app.debugDescription)")
        snap(app, "v71-r25-interview-bind-card")
        card.tap()

        XCTAssertTrue(app.staticTexts["interview.bind.title"].firstMatch.waitForExistence(timeout: 8), app.debugDescription)
        let direction = app.buttons["interview.bind.direction.dir_p0"].firstMatch
        XCTAssertTrue(direction.waitForExistence(timeout: 8), app.debugDescription)
        direction.tap()
        let save = app.buttons["interview.bind.save"].firstMatch
        XCTAssertTrue(save.waitForExistence(timeout: 4))
        save.tap()

        XCTAssertFalse(app.staticTexts["interview.bind.title"].firstMatch.waitForExistence(timeout: 5),
                       "保存后绑定 sheet 未关闭：\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["Backend Engineer"].firstMatch.waitForExistence(timeout: 8),
                      "绑定后首页未显示岗位：\(app.debugDescription)")
        XCTAssertTrue(app.buttons["interview.start"].firstMatch.exists, "绑定后 CTA 不存在")
        snap(app, "v71-r25-interview-bind-done")
    }

    // MARK: 2) 拒绝麦克风 → 文字模式 → 提交回答

    func testMicDeniedFallsBackToTextAndSubmits() {
        let app = launch()
        let quick = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "3 分钟快面")).firstMatch
        XCTAssertTrue(scrollTo(quick, app), "未找到 3 分钟快面入口：\(app.debugDescription)")
        quick.tap()

        let position = app.textFields.firstMatch
        XCTAssertTrue(position.waitForExistence(timeout: 8), app.debugDescription)
        position.tap()
        position.typeText("Backend Engineer")
        let start = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "开始快面")).firstMatch
        XCTAssertTrue(start.waitForExistence(timeout: 4))
        start.tap()
        // r26：开面前新增“开始即扣、中途退出不退”二次确认（快面同样确认）。
        let confirm = app.alerts["开始快面"].firstMatch
        if confirm.waitForExistence(timeout: 5) {
            confirm.buttons["开始（消耗 1 次）"].firstMatch.tap()
        }

        let banner = app.otherElements["interview.textModeBanner"].firstMatch
        if !banner.waitForExistence(timeout: 10) {
            // SwiftUI 可能把它暴露为 staticText 容器；退化为文案断言。
            XCTAssertTrue(app.staticTexts["已切文字模式"].firstMatch.waitForExistence(timeout: 10),
                          "拒绝麦克风后没有切文字模式：\(app.debugDescription)")
        }
        snap(app, "v71-r25-interview-textmode")

        let editor = app.textViews["interview.textEditor"].firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 8), "文字模式没有 TextEditor：\(app.debugDescription)")
        editor.tap()
        editor.typeText("I built reliable backend services for checkout.")
        let submit = app.buttons["interview.textSubmit"].firstMatch
        XCTAssertTrue(submit.waitForExistence(timeout: 4), app.debugDescription)
        submit.tap()

        XCTAssertTrue(app.staticTexts["1/4 题"].firstMatch.waitForExistence(timeout: 20),
                      "文字提交后进度未推进：\(app.debugDescription)")
        snap(app, "v71-r25-interview-textmode-submitted")
    }

    // MARK: 3) 最近十次 reported → 报告

    func testRecentReportedOpensReport() {
        let app = launch()
        let row = app.staticTexts["recent.row.reported"].firstMatch
        XCTAssertTrue(scrollTo(row, app, max: 18), "最近十次未渲染 reported 行：\(app.debugDescription)")
        snap(app, "v71-r25-interview-recent-report")
        row.tap()
        XCTAssertTrue(app.navigationBars["本场报告"].firstMatch.waitForExistence(timeout: 20),
                      "reported 行未进入报告：\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "稳")).firstMatch.exists ||
                      app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "82")).firstMatch.exists,
                      "报告未渲染总评：\(app.debugDescription)")
        snap(app, "v71-r25-interview-report-top")
    }

    // MARK: 4) 报告尾部「回历史复盘」→ 历史列表

    func testReportTailHistoryOpensHistoryList() {
        let app = launch()
        let row = app.staticTexts["recent.row.reported"].firstMatch
        XCTAssertTrue(scrollTo(row, app, max: 18), app.debugDescription)
        row.tap()
        XCTAssertTrue(app.navigationBars["本场报告"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)

        let historyBtn = app.buttons["report.tail.history"].firstMatch
        XCTAssertTrue(scrollTo(historyBtn, app, max: 20), "报告尾部未找到「回历史复盘」：\(app.debugDescription)")
        snap(app, "v71-r25-interview-report-tail")
        historyBtn.tap()
        XCTAssertTrue(app.navigationBars["历史复盘"].firstMatch.waitForExistence(timeout: 15),
                      "「回历史复盘」未到历史列表：\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["history.row.abandoned"].firstMatch.waitForExistence(timeout: 10) ||
                      app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "已中断")).firstMatch.waitForExistence(timeout: 10),
                      "历史列表缺少中断场次入口：\(app.debugDescription)")
        snap(app, "v71-r25-interview-history")
    }

    // MARK: 5) 报告尾部「再来一场」→ 回面试 Tab 根

    func testReportTailAgainPopsToRoot() {
        let app = launch()
        let row = app.staticTexts["recent.row.reported"].firstMatch
        XCTAssertTrue(scrollTo(row, app, max: 18), app.debugDescription)
        row.tap()
        XCTAssertTrue(app.navigationBars["本场报告"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        let again = app.buttons["report.tail.again"].firstMatch
        XCTAssertTrue(scrollTo(again, app, max: 20), "报告尾部未找到「再来一场」：\(app.debugDescription)")
        again.tap()
        XCTAssertTrue(app.navigationBars["面试阵容"].firstMatch.waitForExistence(timeout: 12),
                      "「再来一场」没有 pop 到面试 Tab 根：\(app.debugDescription)")
        XCTAssertTrue(app.buttons["interview.start"].firstMatch.exists, "重置后首页 CTA 不存在")
    }
}
