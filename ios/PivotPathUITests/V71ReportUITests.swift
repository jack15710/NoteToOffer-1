import XCTest

final class V71ReportUITests: XCTestCase {
    func testOpenRealReport() throws {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18120"
        app.launchEnvironment["PP_DEVICE_ID"] = "v71-test-1"
        app.launchEnvironment["PP_V71_REVIEW_ID"] = "rv_6110f0174e989aa0"
        app.launch()
        // 若仍在模式选择页，进入职场模式
        let pro = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "进入职场模式")).firstMatch
        if pro.waitForExistence(timeout: 8) { pro.tap() }
        let expert = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "AI 筛选")).firstMatch
        XCTAssertTrue(expert.waitForExistence(timeout: 40), app.debugDescription)
        sleep(25)
    }
}
