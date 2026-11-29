// R43ScreenshotTests.swift — r43a 验收截图（仅测试目标，不参与 App 构建）。
//
// 覆盖本轮 4 个改动面里“需要滚动才看得到”的两屏：
//   · 面试配置：语速/难度连续滑块（0–1，默认 0.5）
//   · 评审输入：主按钮禁用态 + 具体禁用原因（“简历至少 50 字”/“请填写目标岗位”）
// 以及首页右上角模式切换菜单展开态。
//
// 运行（本机服务 127.0.0.1:18080）：
//   xcodebuild test -project ios/PivotPath.xcodeproj -scheme PivotPath \
//     -destination 'platform=iOS Simulator,name=iPhone 17e' \
//     -derivedDataPath /tmp/pp-dd-r43 -only-testing:PivotPathUITests/R43ScreenshotTests \
//     -resultBundlePath /tmp/r43a.xcresult
// 导出附件：xcrun xcresulttool export attachments --path /tmp/r43a.xcresult --output-path /tmp/r43att
import XCTest

final class R43ScreenshotTests: XCTestCase {
    private let base = "http://127.0.0.1:18080"

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launch(_ extra: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = "v71-test-1"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        for (k, v) in extra { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    /// 面试配置：滑块可见（必要时上滑），再拖到 0.9 展示语义标签变化。
    func testInterviewConfig() throws {
        let app = launch(["PP_TAB": "interview"])
        let pace = app.sliders["interview.pace"]
        for _ in 0..<6 where !pace.exists {
            app.swipeUp()
            usleep(400_000)
        }
        XCTAssertTrue(pace.waitForExistence(timeout: 20), app.debugDescription)
        sleep(1)
        snap(app, "r43a-interview-config")

        pace.adjust(toNormalizedSliderPosition: 0.9)
        let difficulty = app.sliders["interview.difficulty"]
        if difficulty.exists { difficulty.adjust(toNormalizedSliderPosition: 0.85) }
        sleep(1)
        snap(app, "r43a-interview-config-fast")
    }

    /// 评审输入：空表单 → 主 CTA 禁用 + 两行禁用原因。
    func testReviewCTADisabled() throws {
        let app = launch(["PP_V71_INPUT": "1"])
        // 输入页第一个文本框
        let tv = app.textViews.firstMatch
        XCTAssertTrue(tv.waitForExistence(timeout: 30), app.debugDescription)
        let fix = app.staticTexts["去填写"]
        for _ in 0..<6 where !fix.exists {
            app.swipeUp()
            usleep(400_000)
        }
        sleep(1)
        snap(app, "r43a-review-cta-disabled")
        XCTAssertTrue(fix.exists, "禁用原因未出现\n\(app.debugDescription)")
    }

    /// 首页右上角模式切换菜单展开态。
    func testModeSwitchMenu() throws {
        let app = launch(["PP_TAB": "start"])
        let menu = app.buttons["home.mode.menu"]
        XCTAssertTrue(menu.waitForExistence(timeout: 40), app.debugDescription)
        sleep(2)
        menu.tap()
        sleep(1)
        snap(app, "r43a-mode-switch-menu")
        XCTAssertTrue(app.buttons["学生模式"].waitForExistence(timeout: 5), app.debugDescription)
    }
}
