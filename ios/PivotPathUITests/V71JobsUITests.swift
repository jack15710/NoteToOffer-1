// V71JobsUITests.swift — r21 岗位发现真实数据验收/截图（本机 127.0.0.1:18150）。
// 依赖临时库已 ingest 真实 Greenhouse/Lever 岗位 + USCIS H-1B；设备号 v71-r21-jobs 已有简历。
import XCTest

final class V71JobsUITests: XCTestCase {
    private let base = "http://127.0.0.1:18150"
    private let device = "v71-r21-jobs"
    private let jobID = "job_df80aff51dfc2c96" // Stripe Backend（真实抓取；H-1B history）

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launch(_ extra: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        for (k, v) in extra { app.launchEnvironment[k] = v }
        app.launch()
        enterProfessionalIfNeeded(app)
        return app
    }

    private func enterProfessionalIfNeeded(_ app: XCUIApplication) {
        if app.staticTexts["主简历评审优化"].waitForExistence(timeout: 3) { return }
        let know = app.buttons["我知道了"]
        if know.waitForExistence(timeout: 8) { know.tap() }
        let pro = app.buttons["进入职场模式"]
        if pro.waitForExistence(timeout: 20) { pro.tap() }
    }

    func testHomeJobPicks() {
        let app = launch()
        XCTAssertTrue(app.staticTexts["主简历评审优化"].waitForExistence(timeout: 40), app.debugDescription)
        let title = app.staticTexts["为你匹配的岗位"].firstMatch
        for _ in 0..<6 where !(title.exists && title.isHittable) {
            app.swipeUp()
        }
        XCTAssertTrue(title.waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.buttons["home.jobs.all"].exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "H-1B")).firstMatch.exists,
                      app.debugDescription)
        sleep(1)
        snap(app, "v71-jobs-home")
    }

    func testJobDiscovery() {
        let app = launch(["PP_JOBS": "1"])
        XCTAssertTrue(app.navigationBars["岗位发现"].waitForExistence(timeout: 40), app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "找到")).firstMatch
            .waitForExistence(timeout: 30), app.debugDescription)
        sleep(2)
        snap(app, "v71-jobs-list")
        // 滚动一屏，展示更多岗位卡/H-1B 徽章。
        app.swipeUp()
        sleep(1)
        snap(app, "v71-jobs-list-scroll")
    }

    func testJobDetail() {
        let app = launch(["PP_JOB_ID": jobID])
        XCTAssertTrue(app.navigationBars["岗位详情"].waitForExistence(timeout: 40), app.debugDescription)
        XCTAssertTrue(app.buttons["去官网投递"].waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "H-1B 历史获批")).firstMatch.exists,
                      app.debugDescription)
        sleep(2)
        snap(app, "v71-jobs-detail")
        app.swipeUp()
        sleep(1)
        snap(app, "v71-jobs-detail-bottom")
    }
}
