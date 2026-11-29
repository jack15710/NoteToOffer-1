// V71ReviewAssetUITests.swift — v7.1 r28 评审资产复用验收（真实本机 18180 服务 + 种子账号）。
//
// 覆盖：
//   1) 面试首页/最近十次回链所选简历版本的评审资产（review_asset_id / findings_count）；
//   2) 报告顶部显示「本场针对该简历版本的 N 条评审问题出题」；
//   3) 开面后第一题来自该版本评审资产（题目文本引用资产里的版本标记，不是最近 reported）。
//
// 运行前置（本机测试库，不入包）：
//   · 127.0.0.1:18180 是 r28 源码构建 + /tmp/r28-http-data；
//   · device r28http01 = acct_r28http，ver_A / ver_B 各有一条 review_assets；
//   · fake LLM（18200）让 S14 题面引用 A/B-ASSET-MARKER（无真实模型费用）。
import XCTest

final class V71ReviewAssetUITests: XCTestCase {
    private let base = "http://127.0.0.1:18180"

    private func launch(device: String) -> XCUIApplication {
        // 系统权限弹窗（麦克风/语音识别）：测试里直接允许，避免挡住面试动线。
        addUIInterruptionMonitor(withDescription: "permissions") { alert in
            for label in ["允许", "好", "OK", "Allow"] {
                if alert.buttons[label].exists {
                    alert.buttons[label].tap()
                    return true
                }
            }
            return false
        }
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        app.launchArguments += ["-pp.account_mode", "professional", "-pp.migration_v45", "YES"]
        app.launch()
        app.tap() // 触发权限弹窗 interruption monitor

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
    private func scrollTo(_ e: XCUIElement, _ app: XCUIApplication, max: Int = 24) -> Bool {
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

    // 1) 报告回链本场评审资产
    func testReportShowsSelectedVersionReviewAsset() {
        let app = launch(device: "r28http01")
        let row = app.staticTexts["recent.row.reported"].firstMatch
        XCTAssertTrue(scrollTo(row, app), "最近十次未渲染 reported 行：\(app.debugDescription)")
        row.tap()
        XCTAssertTrue(app.navigationBars["本场报告"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        let main = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "主面试官：")).firstMatch
        XCTAssertTrue(main.waitForExistence(timeout: 10), "报告未显示主面试官：\(app.debugDescription)")
        let assetLine = app.staticTexts["report.reviewFindings"].firstMatch
        XCTAssertTrue(assetLine.waitForExistence(timeout: 10), "报告未显示评审资产回链：\(app.debugDescription)")
        XCTAssertTrue(assetLine.label.contains("评审问题"), assetLine.label)
        snap(app, "v71-r28-interview-report-review-asset")
    }

    // 2) 开面第一题来自所选版本评审资产（而不是最近 reported）
    func testRoomQuestionUsesSelectedVersionAsset() {
        let app = launch(device: "r28http01")
        let start = app.buttons["interview.start"].firstMatch
        XCTAssertTrue(scrollTo(start, app), "未找到开面 CTA：\(app.debugDescription)")
        start.tap()
        let alert = app.alerts["开始面试"].firstMatch
        XCTAssertTrue(alert.waitForExistence(timeout: 8), "开面前没有二次确认：\(app.debugDescription)")
        alert.buttons["开始（消耗 1 次）"].firstMatch.tap()

        let assetLine = app.staticTexts["room.reviewFindings"].firstMatch
        XCTAssertTrue(assetLine.waitForExistence(timeout: 30), "房间未显示本场评审资产：\(app.debugDescription)")
        XCTAssertTrue(assetLine.label.contains("评审问题"), assetLine.label)
        let question = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "ASSET-MARKER")).firstMatch
        XCTAssertTrue(question.waitForExistence(timeout: 20), "首题未引用所选版本评审资产：\(app.debugDescription)")
        XCTAssertFalse(question.label.contains("C-REPORTED-MARKER"), "题目引用了最近 reported 的旧观点")
        snap(app, "v71-r28-interview-room-question-from-asset")
    }
}
