// V71P0UITests.swift — v7.1 P0 回归截图（模板页 / 生成前 checklist / 新付费墙 / role_specific）。
//
// 运行前：127.0.0.1:18124 必须是新二进制（/tmp/v71r15run 副本，含 v71-test-1 的真实评审与
// deepseek-test 免费账号）。本测试不点“确认，生成简历”，不会调用真实 LLM。
import XCTest

final class V71P0UITests: XCTestCase {
    private let base = "http://127.0.0.1:18124"

    private func launchReview() -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = "v71-test-1"
        app.launchEnvironment["PP_V71_REVIEW_ID"] = "rv_f14cf7cbf1cdb673"
        app.launch()
        let migration = app.buttons["我知道了"].firstMatch
        if migration.waitForExistence(timeout: 5) { migration.tap() }
        let professional = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "进入职场模式")).firstMatch
        if professional.waitForExistence(timeout: 8) { professional.tap() }
        XCTAssertTrue(app.staticTexts["评审意见"].firstMatch.waitForExistence(timeout: 45), app.debugDescription)
        return app
    }

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func scrollTo(_ element: XCUIElement, _ app: XCUIApplication, max: Int = 14) {
        for _ in 0..<max {
            if element.exists && element.isHittable { return }
            app.swipeUp()
        }
    }

    func testReportRoleSpecific() {
        let app = launchReview()
        // 记分卡下方就是第一席；向下滚到 AI 筛选卡出现 role_specific 摘要。
        let keyword = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "关键词命中")).firstMatch
        for _ in 0..<6 where !keyword.exists {
            app.swipeUp()
        }
        XCTAssertTrue(keyword.waitForExistence(timeout: 10), app.debugDescription)
        snap(app, "v71-role-specific")
    }

    func testChecklistThenTemplate() {
        let app = launchReview()
        let start = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "开始修改")).firstMatch
        scrollTo(start, app)
        XCTAssertTrue(start.exists, app.debugDescription)
        start.tap()

        XCTAssertTrue(app.staticTexts["确认修改"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        let checklist = app.staticTexts["生成前检查"].firstMatch
        XCTAssertTrue(checklist.waitForExistence(timeout: 10), app.debugDescription)
        snap(app, "v71-checklist")

        // 已默认批准 2 个 ready 修改、姓名已存在；滚到底部提交并进入模板页。
        let submit = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "确认修改，选择模板")).firstMatch
        scrollTo(submit, app, max: 22)
        XCTAssertTrue(submit.exists && submit.isHittable, app.debugDescription)
        submit.tap()

        XCTAssertTrue(app.staticTexts["选择模板"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.staticTexts["ATS Classic"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        snap(app, "v71-template")
    }

    func testNewPaywall() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = "deepseek-test"
        app.launch()
        let migration = app.buttons["我知道了"].firstMatch
        if migration.waitForExistence(timeout: 5) { migration.tap() }
        let professional = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "进入职场模式")).firstMatch
        if professional.waitForExistence(timeout: 8) { professional.tap() }

        let me = app.tabBars.buttons["我的"].firstMatch
        XCTAssertTrue(me.waitForExistence(timeout: 30), app.debugDescription)
        me.tap()
        let upgrade = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "查看订阅 / 升级")).firstMatch
        for _ in 0..<10 where !(upgrade.exists && upgrade.isHittable) {
            app.swipeUp()
        }
        XCTAssertTrue(upgrade.waitForExistence(timeout: 15), app.debugDescription)
        upgrade.tap()

        XCTAssertTrue(app.navigationBars["会员"].firstMatch.waitForExistence(timeout: 15), app.debugDescription)
        let brag = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Brag · 记录/对齐/体检")).firstMatch
        XCTAssertTrue(brag.waitForExistence(timeout: 15), app.debugDescription)
        // 等价格行从 /api/paywall/config 下发后截图。
        sleep(2)
        snap(app, "v71-paywall")
    }
    func testMergeConfirm() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = "v71-test-1"
        app.launch()
        let migration = app.buttons["我知道了"].firstMatch
        if migration.waitForExistence(timeout: 5) { migration.tap() }
        let professional = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "进入职场模式")).firstMatch
        if professional.waitForExistence(timeout: 8) { professional.tap() }

        let again = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "再改一版")).firstMatch
        if !again.waitForExistence(timeout: 30) {
            // 无最近评审时的主 CTA 文案。
            let primary = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "把简历往前推一步")).firstMatch
            XCTAssertTrue(primary.waitForExistence(timeout: 10), app.debugDescription)
            scrollTo(primary, app)
            primary.tap()
        } else {
            scrollTo(again, app)
            again.tap()
        }
        XCTAssertTrue(app.staticTexts["上传或粘贴简历"].firstMatch.waitForExistence(timeout: 12), app.debugDescription)

        let merge = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "合并最近 brag 记录")).firstMatch
        for _ in 0..<8 where !(merge.exists && merge.isHittable) { app.swipeUp() }
        XCTAssertTrue(merge.waitForExistence(timeout: 12), app.debugDescription)
        merge.tap()
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "确认合并最近 brag 证据")).firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        sleep(1)
        snap(app, "v71-merge-confirm")
    }


}
