// V71ZhToEnUITests.swift — r18 中文简历 → 英文简历模式截图/验收。
//
// 运行前：127.0.0.1:18140 = /tmp/v71r18run 副本（新二进制，schema 56）。
//   设备号 v71-r18-chenyu 的账号拥有：
//     - 中文报告 review（4 份样本之一，DeepSeek 真实 P1；report_language=zh / resume_language=en）
//     - 英文 rewrite（同一份真实 P2；full_text 英文，含 50,000 / Sep 2023）
//   QA 深链（仅 env）：PP_V71_INPUT=1 输入页；PP_V71_REVIEW_ID 报告页；PP_V71_REWRITE_ID 结果页。
//   本测试不调用模型、不改数据，只截图 + 断言。
import XCTest

final class V71ZhToEnUITests: XCTestCase {
    private let base = "http://127.0.0.1:18140"
    private let device = "v71-r18-chenyu"
    // 由 qa/v71/r18-*.json 生成后填入（真实 E2E 产物；只用于 QA 深链）。
    private let reviewID = "rv_ac6940516656f9f2"
    private let rewriteID = "rw_408dad1e5a2f2d9a"

    private let zhText = """
    姓名：陈宇
    求职意向：Java后端工程师
    工作经历
    2023.09—至今 上海北辰供应链科技有限公司 中级Java开发工程师
    - 参与库存同步系统开发，日均处理库存变更消息约5万条。
    - 优化库存查询接口，P95响应时间由约800ms降至300ms左右。
    """

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launch(env: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        for (k, v) in env { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    /// ① 中文输入：输入页默认「中文简历 → 英文简历」，显示报告中文/简历英文与中文粘贴提示。
    func testChineseInputMode() throws {
        let app = launch(env: [
            "PP_V71_INPUT": "1",
            "PP_V71_PREFILL_TEXT": zhText,
            "PP_V71_PREFILL_ROLE": "Java Backend Engineer",
        ])
        let mode = app.segmentedControls["v71.input.mode"].firstMatch
        XCTAssertTrue(mode.waitForExistence(timeout: 40), app.debugDescription)
        // 分段控件的两个选项在无障碍树里是 Button（不是 StaticText）。
        XCTAssertTrue(app.buttons["中文简历"].exists, app.debugDescription)
        XCTAssertTrue(app.buttons["英文简历"].exists, app.debugDescription)
        // r32b：默认 English 模式；切到中文输入后再断言中文报告口径。
        app.buttons["中文简历"].tap()
        let summary = app.staticTexts["v71.input.language.summary"].firstMatch
        XCTAssertTrue(summary.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertTrue(summary.label.contains("报告语言：中文"), summary.label)
        XCTAssertTrue(summary.label.contains("最终简历：English"), summary.label)
        snap(app, "v71-zh-input")
    }

    /// ② 中文报告：真实 P1 报告页（中文），有「报告中文 · 最终简历英文」标记与五席卡片。
    func testChineseReport() throws {
        let app = launch(env: ["PP_V71_REVIEW_ID": reviewID])
        XCTAssertTrue(app.staticTexts["评审意见"].firstMatch.waitForExistence(timeout: 60), app.debugDescription)
        let badge = app.staticTexts["v71.report.language"].firstMatch
        XCTAssertTrue(badge.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertTrue(badge.label.contains("报告中文"), badge.label)
        XCTAssertTrue(app.staticTexts["综合推荐"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "AI 筛选")).firstMatch.exists,
                      app.debugDescription)
        snap(app, "v71-zh-report")
    }

    /// ③ 英文结果：真实 P2 简历（英文），结果页标注最终简历 English，正文含 50,000 / Sep 2023。
    func testEnglishResult() throws {
        let app = launch(env: ["PP_V71_REWRITE_ID": rewriteID])
        XCTAssertTrue(app.staticTexts["完整简历"].firstMatch.waitForExistence(timeout: 60), app.debugDescription)
        let badge = app.staticTexts["v71.result.resume.language"].firstMatch
        XCTAssertTrue(badge.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertTrue(badge.label.contains("English"), badge.label)
        // r18b：用户面不出现内部 ver_...；显示「完整简历已生成 / 新版本 vN」。
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "ver_")).firstMatch.exists,
                       "内部 ver_ ID 不应出现在结果页\n\(app.debugDescription)")
        let generated = app.staticTexts["v71.result.generated"].firstMatch
        XCTAssertTrue(generated.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertTrue(generated.label.contains("完整简历已生成"), generated.label)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "50,000")).firstMatch.exists,
                      "期望英文简历含 50,000（5万→50,000）\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Sep 2023")).firstMatch.exists,
                      "期望英文简历含 Sep 2023\n\(app.debugDescription)")
        snap(app, "v71-en-result")
    }
}
