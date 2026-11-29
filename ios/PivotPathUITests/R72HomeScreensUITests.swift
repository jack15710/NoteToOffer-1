import XCTest

final class R72HomeScreensUITests: XCTestCase {
    func testScrollToFollowupTier() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18082"
        app.launchEnvironment["PP_DEVICE_ID"] = "r61-std-1"
        app.launchEnvironment["PP_TAB"] = "interview"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_APPEARANCE"] = "light"
        app.launchEnvironment["PP_QA_R72_HOME"] = "1"
        app.launchEnvironment["PP_QA_R72_SOURCE"] = "paste"
        app.launchEnvironment["PP_QA_R72_TIER"] = "gentle"
        app.launchEnvironment["PP_QA_R72_UNITS"] = "3"
        app.launchEnvironment["PP_QA_R72_UNIT_LIMIT"] = "4"
        app.launchArguments += ["-pp.account_mode", "professional", "-pp.migration_v45", "YES"]
        app.launch()

        let rounds = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Four rounds")).firstMatch
        XCTAssertTrue(rounds.waitForExistence(timeout: 30), app.debugDescription)

        app.swipeUp()
        sleep(1)
        app.swipeUp()
        sleep(1)
        app.swipeUp()
        sleep(1)
        NSLog("R72_HOME_SETTINGS_READY")
        sleep(25)
    }
}
