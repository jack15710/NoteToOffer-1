import XCTest

final class InterviewSkipA1UITests: XCTestCase {
    func testFourthQuestionSkipAboveTabBar() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18082"
        app.launchEnvironment["PP_DEVICE_ID"] = "r61-std-1"
        app.launchEnvironment["PP_TAB"] = "interview"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_APPEARANCE"] = "light"
        app.launchArguments += ["-pp.account_mode", "professional", "-pp.migration_v45", "YES"]
        addUIInterruptionMonitor(withDescription: "mic permission") { alert in
            for label in ["Allow", "OK", "允许", "好"] {
                let b = alert.buttons.matching(NSPredicate(format: "label == %@", label)).firstMatch
                if b.exists { b.tap(); return true }
            }
            return false
        }
        app.launch()

        let quick = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "3-minute quick interview")).firstMatch
        XCTAssertTrue(quick.waitForExistence(timeout: 25), "quick entry missing: \(app.debugDescription)")
        scrollTo(quick, app)
        quick.tap()

        let start = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Start quick interview")).firstMatch
        XCTAssertTrue(start.waitForExistence(timeout: 12), "quick setup missing: \(app.debugDescription)")
        if !start.isEnabled {
            let field = app.textFields.firstMatch
            if field.exists {
                field.tap()
                field.typeText("Backend Engineer")
            }
        }
        start.tap()
        let confirm = app.alerts.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Start")).firstMatch
        if confirm.waitForExistence(timeout: 5) { confirm.tap() }
        app.tap() // trigger permission interruption monitor

        let skip = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Skip this question")).firstMatch
        XCTAssertTrue(skip.waitForExistence(timeout: 40), "room/skip missing: \(app.debugDescription)")

        for i in 1...3 {
            scrollTo(skip, app)
            if skip.isEnabled { skip.tap() }
            sleep(4)
            expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: skip)
            waitForExpectations(timeout: 30)
            NSLog("PP_A1_SKIP_DONE \(i)")
        }

        scrollTo(skip, app)
        sleep(1)
        addAttachment(app, name: "A1-fourth-question-skip")
        NSLog("PP_A1_FOURTH_READY")
        sleep(18) // external screenshot window
        scrollTo(skip, app)
        XCTAssertTrue(skip.isHittable, "skip not hittable after scroll: \(app.debugDescription)")
        skip.tap()
        sleep(6)
        XCTAssertFalse(skip.exists, "skip button still present after fourth skip")
        addAttachment(app, name: "A1-after-skip")
    }

    private func scrollTo(_ element: XCUIElement, _ app: XCUIApplication) {
        var tries = 0
        while !element.isHittable && tries < 8 {
            app.swipeUp()
            tries += 1
        }
    }

    private func addAttachment(_ app: XCUIApplication, name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }
}
