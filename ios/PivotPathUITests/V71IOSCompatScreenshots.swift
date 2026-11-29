// V71IOSCompatScreenshots.swift — temporary r19 iOS 兼容/分享截图测试（跑完即删）。
// 依赖本机临时服务 127.0.0.1:18145（/tmp/pp-ios-compat），不跑 LLM。
import XCTest

final class V71IOSCompatScreenshots: XCTestCase {
    private let base = "http://127.0.0.1:18145"

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launch(_ extra: [String: String] = [:], device: String = "v71-test-1") -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        for (k, v) in extra { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    private func enterProfessionalIfNeeded(_ app: XCUIApplication) {
        if app.staticTexts["主简历评审优化"].waitForExistence(timeout: 3) { return }
        let know = app.buttons["我知道了"]
        if know.waitForExistence(timeout: 8) { know.tap() }
        let pro = app.buttons["进入职场模式"]
        if pro.waitForExistence(timeout: 20) { pro.tap() }
    }

    func testHomeSmall() throws {
        let app = launch()
        enterProfessionalIfNeeded(app)
        XCTAssertTrue(app.staticTexts["主简历评审优化"].waitForExistence(timeout: 40), app.debugDescription)
        sleep(4)
        snap(app, "v71-home-se3")
        // 滚到底：确认「最近简历」最后一块完整可见（Tab 安全区）。
        app.swipeUp()
        app.swipeUp()
        sleep(1)
        snap(app, "v71-home-se3-bottom")
        XCTAssertTrue(app.staticTexts["最近简历"].exists, app.debugDescription)
    }

    func testHomeLargeType() throws {
        let app = launch()
        enterProfessionalIfNeeded(app)
        XCTAssertTrue(app.staticTexts["主简历评审优化"].waitForExistence(timeout: 40), app.debugDescription)
        sleep(3)
        snap(app, "v71-home-se3-xxxl")
    }

    func testReviewFlowKeyboard() throws {
        let app = launch(["PP_V71_INPUT": "1"])
        let tv = app.textViews.firstMatch
        XCTAssertTrue(tv.waitForExistence(timeout: 30), app.debugDescription)
        tv.tap()
        sleep(2)
        snap(app, "v71-review-keyboard")
        XCTAssertTrue(app.buttons["完成"].exists, "缺少键盘「完成」工具栏\n\(app.debugDescription)")
        app.swipeUp()
        app.swipeUp()
        sleep(1)
        snap(app, "v71-review-keyboard-cta")
    }

    func testBragShareCard() throws {
        let app = launch([
            "PP_BRAG_ORGANIZE": "1",
            "PP_BRAG_ORGANIZE_FIXTURE": "1"
        ])
        let title = app.staticTexts["分享证据卡"].firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 30), app.debugDescription)
        for _ in 0..<20 where !(title.exists && title.isHittable) {
            app.swipeUp()
        }
        XCTAssertTrue(title.isHittable, app.debugDescription)
        snap(app, "v71-brag-share")
        // 下半张卡：显示姓名开关 + 分享/复制按钮。
        app.swipeUp()
        sleep(1)
        snap(app, "v71-brag-share-actions")
        let share = app.buttons["brag.share.button"]
        XCTAssertTrue(share.waitForExistence(timeout: 10), app.debugDescription)
        if share.isHittable {
            share.tap()
            sleep(3)
            snap(app, "v71-brag-share-sheet")
        }
    }
}
