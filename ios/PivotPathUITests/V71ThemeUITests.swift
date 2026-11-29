// V71ThemeUITests.swift — v7.1 r32 外观验收（Light 默认 / 切 Dark / System / 重启持久化）。
//
// 运行前：qa/v71/home_stub_server.py --port 18120 已启动。
// PP_APPEARANCE_RESET=1 仅测试用：清掉持久化偏好，验证首次启动默认 Light。
import XCTest

final class V71ThemeUITests: XCTestCase {
    private let base = "http://127.0.0.1:18120"
    private let device = "v71-test-1"

    private func launch(env: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "en"
        app.launchEnvironment["PP_TAB"] = "me"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        for (k, v) in env { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    private func openAppearance(_ app: XCUIApplication) {
        let row = app.descendants(matching: .any)["me-appearance"].firstMatch
        for _ in 0..<6 where !(row.exists && row.isHittable) { app.swipeUp() }
        XCTAssertTrue(row.waitForExistence(timeout: 40), app.debugDescription)
        row.tap()
        XCTAssertTrue(app.navigationBars["Appearance"].firstMatch.waitForExistence(timeout: 10),
                      app.debugDescription)
    }

    private func selectedValue(_ app: XCUIApplication, _ id: String) -> String {
        let row = app.descendants(matching: .any)[id].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 8), app.debugDescription)
        return (row.value as? String) ?? ""
    }

    // MARK: - ① 首次启动默认 Light

    func testA_DefaultLightOnFreshLaunch() throws {
        let app = launch(env: ["PP_APPEARANCE_RESET": "1"])
        XCTAssertTrue(app.staticTexts["Appearance"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        openAppearance(app)

        XCTAssertEqual(selectedValue(app, "appearance-row-light"), "Selected", app.debugDescription)
        XCTAssertEqual(selectedValue(app, "appearance-row-dark"), "Not selected", app.debugDescription)

        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "v71-theme-settings-light"
        shot.lifetime = .keepAlways
        add(shot)
    }

    // MARK: - ② 切 Dark → 重启持久化 → 切 System

    func testB_SwitchDarkPersistsAndSystem() throws {
        let app = launch(env: ["PP_APPEARANCE_RESET": "1"])
        XCTAssertTrue(app.staticTexts["Appearance"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        openAppearance(app)

        let dark = app.descendants(matching: .any)["appearance-row-dark"].firstMatch
        XCTAssertTrue(dark.waitForExistence(timeout: 8), app.debugDescription)
        dark.tap()
        XCTAssertTrue(app.navigationBars["Appearance"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertEqual(selectedValue(app, "appearance-row-dark"), "Selected", app.debugDescription)

        let darkShot = XCTAttachment(screenshot: app.screenshot())
        darkShot.name = "v71-theme-settings-dark"
        darkShot.lifetime = .keepAlways
        add(darkShot)

        // 重启：不 reset、不强制 appearance —— 应保持 Dark
        app.terminate()
        let relaunched = launch()
        XCTAssertTrue(relaunched.navigationBars["Me"].firstMatch.waitForExistence(timeout: 40), relaunched.debugDescription)
        openAppearance(relaunched)
        XCTAssertEqual(selectedValue(relaunched, "appearance-row-dark"), "Selected", relaunched.debugDescription)

        // 再切 System：选择持久化，界面交由系统
        let system = relaunched.descendants(matching: .any)["appearance-row-system"].firstMatch
        XCTAssertTrue(system.waitForExistence(timeout: 8), relaunched.debugDescription)
        system.tap()
        XCTAssertEqual(selectedValue(relaunched, "appearance-row-system"), "Selected", relaunched.debugDescription)
        XCTAssertEqual(selectedValue(relaunched, "appearance-row-dark"), "Not selected", relaunched.debugDescription)
    }
}
