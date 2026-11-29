// V71I18nUITests.swift — v7.1 r31 多语言验收（英文默认 / 切中文并持久化）。
//
// 运行前：qa/v71/home_stub_server.py --port 18120 已启动（确定性首页/权益/面试数据）。
// 说明：PP_LANGUAGE 只在进程内强制语言、不写偏好；语言设置页的切换会写 UserDefaults("pp.language")。
import XCTest

final class V71I18nUITests: XCTestCase {
    private let base = "http://127.0.0.1:18120"
    private let device = "v71-test-1"

    private func launch(env: [String: String], language: String? = "en") -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        if let language { app.launchEnvironment["PP_LANGUAGE"] = language }
        for (k, v) in env { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    private func waitForHome(_ app: XCUIApplication, timeout: TimeInterval = 40) {
        XCTAssertTrue(app.tabBars.buttons["Home"].firstMatch.waitForExistence(timeout: timeout), app.debugDescription)
    }

    private func chineseLabels(in app: XCUIApplication) -> [String] {
        let cjk = try? NSRegularExpression(pattern: "[\\u4e00-\\u9fa5]")
        return app.staticTexts.allElementsBoundByIndex.prefix(120).compactMap { el in
            let label = el.label
            guard !label.isEmpty, let cjk else { return nil }
            let range = NSRange(label.startIndex..<label.endIndex, in: label)
            return cjk.firstMatch(in: label, range: range) != nil ? label : nil
        }
    }

    private func assertNoChinese(_ app: XCUIApplication, _ screen: String) {
        let leftover = chineseLabels(in: app)
        XCTAssertTrue(leftover.isEmpty, "\(screen) 仍有中文残留：\(leftover)\n\(app.debugDescription)")
    }

    private func openMe(_ app: XCUIApplication) {
        app.tabBars.buttons["Me"].firstMatch.tap()
        XCTAssertTrue(app.navigationBars["Me"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
    }

    private func openLanguage(_ app: XCUIApplication) {
        let row = app.descendants(matching: .any)["me-language"].firstMatch
        for _ in 0..<6 where !(row.exists && row.isHittable) { app.swipeUp() }
        XCTAssertTrue(row.waitForExistence(timeout: 8), app.debugDescription)
        row.tap()
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] %@", "App language")).firstMatch.waitForExistence(timeout: 10), app.debugDescription)
    }

    // MARK: - ① 默认英文：首页/面试/我的/评审入口无中文残留

    func testDefaultEnglishCoreScreensHaveNoChinese() throws {
        let app = launch(env: ["PP_TAB": "start"], language: "en")
        waitForHome(app)

        XCTAssertTrue(app.staticTexts["Current resume"].firstMatch.waitForExistence(timeout: 25), app.debugDescription)
        XCTAssertTrue(app.staticTexts["Move your resume forward"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] %@", "v7.1")).firstMatch.exists,
                       "用户可见文案不应含内部版本号 v7.1\n\(app.debugDescription)")
        assertNoChinese(app, "英文首页")

        app.tabBars.buttons["Interview"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Interview lineup"].firstMatch.waitForExistence(timeout: 25), app.debugDescription)
        assertNoChinese(app, "英文面试")

        openMe(app)
        XCTAssertTrue(app.staticTexts["Language"].firstMatch.exists, app.debugDescription)
        assertNoChinese(app, "英文我的")

        // 评审输入入口（QA 深链；同一进程重启检测）
        app.terminate()
        let review = launch(env: ["PP_V71_INPUT": "1"], language: "en")
        XCTAssertTrue(review.staticTexts["Upload or paste your resume"].firstMatch.waitForExistence(timeout: 40),
                      review.debugDescription)
        XCTAssertTrue(review.buttons["Chinese resume"].firstMatch.exists, review.debugDescription)
        XCTAssertTrue(review.buttons["English resume"].firstMatch.exists, review.debugDescription)
        XCTAssertFalse(review.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] %@", "for US roles")).firstMatch.exists,
                       "英文默认不应出现 US roles 文案\n\(review.debugDescription)")
        XCTAssertFalse(review.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] %@", "v7.1")).firstMatch.exists,
                       "Review 不应出现 v7.1\n\(review.debugDescription)")
        XCTAssertTrue(review.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Report language: English")).firstMatch.exists,
                      "英文默认应为 Report language: English\n\(review.debugDescription)")
        assertNoChinese(review, "英文评审输入")

        let shot = XCTAttachment(screenshot: review.screenshot())
        shot.name = "v71-i18n-review-en"
        shot.lifetime = .keepAlways
        add(shot)

        // Auth / 邀请入口（QA 深链）同样默认英文
        review.terminate()
        let auth = launch(env: ["PP_AUTH": "1"], language: "en")
        XCTAssertTrue(auth.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "already in your resume")).firstMatch
            .waitForExistence(timeout: 40), auth.debugDescription)
        assertNoChinese(auth, "英文 Auth")

        auth.terminate()
        let invite = launch(env: ["PP_INVITE": "1"], language: "en")
        XCTAssertTrue(invite.staticTexts["Invite-only beta"].firstMatch.waitForExistence(timeout: 40), invite.debugDescription)
        assertNoChinese(invite, "英文邀请")
    }

    // MARK: - ② 切中文：立即生效 + 重启后仍为中文

    func testSwitchToChinesePersistsAcrossLaunch() throws {
        let app = launch(env: ["PP_TAB": "start"], language: "en")
        waitForHome(app)

        openMe(app)
        openLanguage(app)
        let zhRow = app.descendants(matching: .any)["language-row-zh-Hans"].firstMatch
        XCTAssertTrue(zhRow.waitForExistence(timeout: 8), app.debugDescription)
        zhRow.tap()

        // 立即生效（根部按 language 重建；Tab 仍停在「我的」）
        XCTAssertTrue(app.tabBars.buttons["我的"].firstMatch.waitForExistence(timeout: 12), app.debugDescription)
        XCTAssertTrue(app.navigationBars["语言"].firstMatch.exists || app.staticTexts["语言"].firstMatch.exists, app.debugDescription)

        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "v71-i18n-me-zh"
        shot.lifetime = .keepAlways
        add(shot)

        // 重启（不带 PP_LANGUAGE）→ 偏好持久化
        app.terminate()
        let relaunched = launch(env: [:], language: nil)
        XCTAssertTrue(relaunched.tabBars.buttons["首页"].firstMatch.waitForExistence(timeout: 40), relaunched.debugDescription)
        XCTAssertTrue(relaunched.tabBars.buttons["简历"].firstMatch.exists, relaunched.debugDescription)
        XCTAssertTrue(relaunched.tabBars.buttons["随手记"].firstMatch.exists, relaunched.debugDescription)
        XCTAssertTrue(relaunched.tabBars.buttons["我的"].firstMatch.exists, relaunched.debugDescription)
    }
}
