import XCTest

final class V71TemplateDemoTests: XCTestCase {
    func testTemplateSamplePreview() throws {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_TEMPLATE_DEMO"] = "1"
        app.launch()
        let preview = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "全屏预览")).firstMatch
        XCTAssertTrue(preview.waitForExistence(timeout: 30), app.debugDescription)
        sleep(25)
    }
}
