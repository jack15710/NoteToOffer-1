// V71HomeUITests.swift — v7.1 首页验收（真实 18120 测试服务 + 既有测试账号 v71-test-1）。
//
// 覆盖：
//   · 首页有当前版本 / 权益（STANDARD + 评审剩余）
//   · 当前版本 CTA → 再次修改 → ReviewFlowV71View（上传或粘贴简历）
//   · 工具入口 → 方向探索页
// 运行前：127.0.0.1:18120 必须是 v7.1 服务（既有测试账号 v71-test-1 拥有真实简历/评审数据）。
import XCTest

final class V71HomeUITests: XCTestCase {
    private func launchHome(deviceID: String = "v71-test-1") -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18120"
        app.launchEnvironment["PP_DEVICE_ID"] = deviceID
        app.launch()

        // 首次安装会有迁移提示 / 学生模式入口；依次关掉（已写 UserDefaults 时直接跳过）。
        let migration = app.buttons["我知道了"].firstMatch
        if migration.waitForExistence(timeout: 6) { migration.tap() }
        let professional = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "进入职场模式")).firstMatch
        if professional.waitForExistence(timeout: 8) { professional.tap() }

        XCTAssertTrue(app.staticTexts["当前简历"].firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        return app
    }

    func testHomeCurrentResumeAndQuotaVisible() {
        let app = launchHome()
        XCTAssertTrue(app.staticTexts["你的完整简历已就绪"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "STANDARD")).firstMatch.exists,
                      app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "评审剩余")).firstMatch.exists,
                      app.debugDescription)

        let top = XCTAttachment(screenshot: app.screenshot())
        top.name = "v71-home-top"
        top.lifetime = .keepAlways
        add(top)

        for _ in 0..<8 {
            if app.staticTexts["权益与额度"].firstMatch.isHittable { break }
            app.swipeUp()
        }
        XCTAssertTrue(app.staticTexts["权益与额度"].firstMatch.waitForExistence(timeout: 6), app.debugDescription)
        XCTAssertTrue(app.staticTexts["权益与额度"].firstMatch.isHittable, app.debugDescription)
        XCTAssertTrue(app.staticTexts["完整评审"].firstMatch.isHittable, app.debugDescription)

        let quota = XCTAttachment(screenshot: app.screenshot())
        quota.name = "v71-home-quota"
        quota.lifetime = .keepAlways
        add(quota)
    }

    func testHomeCTAOpensReviewFlow() {
        let app = launchHome()
        let again = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "再次修改")).firstMatch
        XCTAssertTrue(again.waitForExistence(timeout: 8), app.debugDescription)
        for _ in 0..<3 where !again.isHittable { app.swipeUp() }
        again.tap()
        XCTAssertTrue(app.staticTexts["上传或粘贴简历"].firstMatch.waitForExistence(timeout: 12), app.debugDescription)
    }

    func testHomeCurrentVersionCTAOpensVersionDetail() {
        let app = launchHome()
        let view = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "查看当前简历")).firstMatch
        XCTAssertTrue(view.waitForExistence(timeout: 8), app.debugDescription)
        view.tap()
        XCTAssertTrue(app.staticTexts["全文"].firstMatch.waitForExistence(timeout: 25), app.debugDescription)
    }

    func testHomeEmptyMainCTAOpensReviewFlow() {
        // 既有空账号 deepseek-test（0 份简历、free 终身 1 次评审）——验证「无简历」主 CTA。
        let app = launchHome(deviceID: "deepseek-test")
        let start = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "上传/粘贴简历，开始评审")).firstMatch
        XCTAssertTrue(start.waitForExistence(timeout: 15), app.debugDescription)
        start.tap()
        XCTAssertTrue(app.staticTexts["上传或粘贴简历"].firstMatch.waitForExistence(timeout: 12), app.debugDescription)
    }

    func testToolsOpenDirection() {
        let app = launchHome()
        let direction = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "方向探索")).firstMatch
        for _ in 0..<10 {
            if direction.exists && direction.isHittable { break }
            app.swipeUp()
        }
        XCTAssertTrue(direction.exists && direction.isHittable, app.debugDescription)
        direction.tap()
        XCTAssertTrue(app.navigationBars["方向探索"].firstMatch.waitForExistence(timeout: 8), app.debugDescription)
    }
}
