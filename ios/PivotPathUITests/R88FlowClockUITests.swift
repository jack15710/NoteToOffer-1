// R88FlowClockUITests.swift — r88 面试单时钟重写验收。
//
// 覆盖：
//   1) QA 时钟：真实 FlowEngine（r88 单时钟）连续注入 20s 声音活动 → 停 6s → 自动提交
//      （页面 QA 徽标翻转为 "submitted"）——验证单时钟 answering 6s 静音提交链路；
//   2) 文本输入面试房（PP_QA_INTERVIEW_TEXT）：编辑框 + 提交条布局截图；
//   3) 首页开始入口拆双按钮（语音/文本）——真实 18082 本地服务 + r61-std-1。
//
// 运行前置：
//   · 模拟器 iPhone 17e（F108B06C-C63C-4D92-8C9C-E1B2B93D459C）；
//   · 测试 3）需本地服务 127.0.0.1:18082 在跑且账号 r61-std-1 可 device login。
import XCTest

final class R88FlowClockUITests: XCTestCase {

    // MARK: 1) QA 时钟——真实引擎 20s 注入 + 6s 静音 → 提交

    func testQAClockContinuousAnswerThenSixSecondSilenceSubmits() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18082"
        app.launchEnvironment["PP_DEVICE_ID"] = "r61-std-1"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_QA_R72_ROOM"] = "1"
        app.launchEnvironment["PP_QA_R84_CLOCK"] = "1"
        app.launch()

        let clockText = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@ OR label CONTAINS %@",
                                                             "QA 时钟", "QA clock")).firstMatch
        XCTAssertTrue(clockText.waitForExistence(timeout: 20), "QA 时钟徽标未出现：\(app.debugDescription)")

        // 20s 注入 + 6s 静音 + tick 余量 → 徽标翻转为已提交（真实引擎 submitAnswer→onConclude）
        let submitted = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@ OR label CONTAINS %@",
                                                             "已提交", "submitted")).firstMatch
        XCTAssertTrue(submitted.waitForExistence(timeout: 45), "6s 静音未提交：\(app.debugDescription)")
        let snap = XCTAttachment(screenshot: app.screenshot())
        snap.name = "r88-qa-clock-submitted"
        snap.lifetime = .keepAlways
        add(snap)
    }

    // MARK: 2) 文本输入面试房

    func testTextRoomEditorLayout() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"
        app.launchEnvironment["PP_QA_INTERVIEW_TEXT"] = "1"
        app.launch()

        let editor = app.textViews["interview.textEditor"].firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 15), "文本房编辑框未出现：\(app.debugDescription)")
        XCTAssertTrue(app.buttons["interview.textSubmit"].firstMatch.exists, "提交按钮缺失")
        XCTAssertTrue(app.buttons["interview.textSkip"].firstMatch.exists, "跳过按钮缺失")
        let snap = XCTAttachment(screenshot: app.screenshot())
        snap.name = "r88-text-room"
        snap.lifetime = .keepAlways
        add(snap)
    }

    // MARK: 3) 首页开始入口拆双按钮（本地服务 + r61-std-1）

    func testHomeStartButtonsVoiceAndText() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18082"
        app.launchEnvironment["PP_DEVICE_ID"] = "r61-std-1"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_TAB"] = "interview"
        app.launch()

        // PP_TAB=interview 直落面试 Tab；等任一主界面元素出现
        let anyHome = app.buttons["interview.start.voice"].firstMatch
        XCTAssertTrue(anyHome.waitForExistence(timeout: 30) || app.tabBars.firstMatch.waitForExistence(timeout: 30),
                      "面试首页未加载：\(app.debugDescription)")

        let voice = app.buttons["interview.start.voice"].firstMatch
        XCTAssertTrue(scrollToVisible(voice, app), "语音面试按钮未出现：\(app.debugDescription)")
        let text = app.buttons["interview.start.text"].firstMatch
        XCTAssertTrue(scrollToVisible(text, app), "文本面试按钮未出现：\(app.debugDescription)")
        let snap = XCTAttachment(screenshot: app.screenshot())
        snap.name = "r88-home-start-buttons"
        snap.lifetime = .keepAlways
        add(snap)
    }

    @discardableResult
    private func scrollToVisible(_ e: XCUIElement, _ app: XCUIApplication, max: Int = 16) -> Bool {
        for _ in 0..<max {
            if e.exists && e.isHittable { return true }
            app.swipeUp()
        }
        return e.exists && e.isHittable
    }
}
