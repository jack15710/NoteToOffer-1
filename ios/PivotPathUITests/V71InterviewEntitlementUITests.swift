// V71InterviewEntitlementUITests.swift — v7.1 r26 面试权益/主面试官验收。
//
// 覆盖（真实本机 r26 服务 + 种子账号）：
//   1) 开面前显示本场主面试官 + 开始二次确认「开始后消耗 1 次，中途退出不退」→ 房间 header 显示主面试官；
//   2) 无完整面试额度时 CTA 导向付费墙，付费墙显示当前 SKU 面试额度（完整/快面/面试包），不写“无限”；
//   3) 报告/历史显示「主面试官：X」。
//
// 运行前置（本机测试库，不入包）：
//   · 127.0.0.1:18170 是 r26 源码构建 + /tmp/r26-http-data 数据；
//   · r26uidev01：std_monthly（full 5 / quick 5）+ ver_r26uidev01（Backend Engineer）；
//   · r26uibrag01：brag_monthly（full 0 / quick 1）+ ver_r26uibrag01；
//   · r26stddev01：已有一场 reported（Vera）可供报告/历史验证。
import XCTest

final class V71InterviewEntitlementUITests: XCTestCase {
    private let base = "http://127.0.0.1:18170"

    private func launch(device: String) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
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
    private func scrollTo(_ e: XCUIElement, _ app: XCUIApplication, max: Int = 16) -> Bool {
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

    // MARK: 1) 主面试官 + 开始确认 + 房间 header

    func testStartConfirmAndRoomMainInterviewer() {
        let app = launch(device: "r26uidev01")
        let seatLabel = app.staticTexts["interview.mainInterviewer"].firstMatch
        XCTAssertTrue(scrollTo(seatLabel, app), "开面前没有主面试官标识：\(app.debugDescription)")
        XCTAssertTrue(seatLabel.label.contains("主面试官"), seatLabel.label)

        let banner = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "面试额度")).firstMatch
        XCTAssertTrue(banner.waitForExistence(timeout: 8), "开面前没有面试额度显示：\(app.debugDescription)")
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "无限")).firstMatch.exists,
                       "首页仍出现“无限面试”文案")
        snap(app, "v71-r26-interview-start-quota")

        let start = app.buttons["interview.start"].firstMatch
        XCTAssertTrue(scrollTo(start, app), "未找到开面 CTA：\(app.debugDescription)")
        start.tap()

        let alert = app.alerts["开始面试"].firstMatch
        XCTAssertTrue(alert.waitForExistence(timeout: 6), "开面前没有二次确认：\(app.debugDescription)")
        let msg = alert.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "中途退出不退")).firstMatch
        XCTAssertTrue(msg.exists, "确认框未提示中途退出不退：\(alert.debugDescription)")
        snap(app, "v71-r26-interview-start-confirm")
        alert.buttons["开始（消耗 1 次）"].firstMatch.tap()

        let roomMain = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "主面试官：")).firstMatch
        XCTAssertTrue(roomMain.waitForExistence(timeout: 25), "房间 header 未显示主面试官：\(app.debugDescription)")
        snap(app, "v71-r26-interview-room-main-interviewer")
    }

    // MARK: 2) 无额度 → 付费墙面试额度

    func testPaywallShowsInterviewQuota() {
        let app = launch(device: "r26uibrag01")
        let start = app.buttons["interview.start"].firstMatch
        XCTAssertTrue(scrollTo(start, app), app.debugDescription)
        XCTAssertTrue(start.label.contains("面试额度已用完"), "无完整额度时 CTA 未提示：\(start.label)")
        snap(app, "v71-r26-interview-quota-exhausted")
        start.tap()

        let quotaCard = app.otherElements["paywall.interviewQuota"].firstMatch
        if !quotaCard.waitForExistence(timeout: 10) {
            XCTAssertTrue(app.staticTexts["当前面试额度"].firstMatch.waitForExistence(timeout: 10),
                          "付费墙没有面试额度卡：\(app.debugDescription)")
        }
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "完整面试")).firstMatch.exists,
                      "付费墙未显示完整面试额度")
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "无限")).firstMatch.exists,
                       "付费墙仍写“无限面试”")
        snap(app, "v71-r26-interview-paywall-quota")
    }

    // MARK: 3) 报告/历史主面试官

    func testReportAndHistoryMainInterviewer() {
        let app = launch(device: "r26stddev01")
        let row = app.staticTexts["recent.row.reported"].firstMatch
        XCTAssertTrue(scrollTo(row, app, max: 20), "最近十次未渲染 reported 行：\(app.debugDescription)")
        row.tap()
        XCTAssertTrue(app.navigationBars["本场报告"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        let main = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "主面试官：")).firstMatch
        XCTAssertTrue(main.waitForExistence(timeout: 10), "报告未显示主面试官：\(app.debugDescription)")
        snap(app, "v71-r26-interview-report-main-interviewer")

        let historyBtn = app.buttons["report.tail.history"].firstMatch
        XCTAssertTrue(scrollTo(historyBtn, app, max: 22), "报告尾部未找到回历史复盘：\(app.debugDescription)")
        historyBtn.tap()
        XCTAssertTrue(app.navigationBars["历史复盘"].firstMatch.waitForExistence(timeout: 15), app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "主面试官：")).firstMatch.waitForExistence(timeout: 10),
                      "历史列表未显示主面试官：\(app.debugDescription)")
        snap(app, "v71-r26-interview-history-main-interviewer")
    }
}
