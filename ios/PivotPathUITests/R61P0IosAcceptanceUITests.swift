// R61P0IosAcceptanceUITests.swift — r61 P0-3：iOS 模拟器验收（版本选择 / 语言校验 / 中文 PDF 导出）。
//
// 运行前：127.0.0.1:18082 = /tmp/pp-r61 隔离测试服。
//   - r61-std-1：标准账号，已有 3 个已保存版本（英文 / 中文 / 英文平台向）；
//   - 中文 P2：rw_e82aeae8d59a775d（run 声明 resume_language=zh，模型自报 language=en，
//     正好覆盖 r61 修复：中文判定必须以 run 的 resume_language 为准 → 走本地渲染器）。
import XCTest

final class R61P0IosAcceptanceUITests: XCTestCase {
    private let base = "http://127.0.0.1:18082"
    private let zhRewriteID = "rw_r61zhfixture"

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launch(_ device: String, _ extra: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "en"
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        for (k, v) in extra { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    private func byID(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// ④ 版本选择：输入页「Choose from saved versions」列出真实历史版本，选中后语言跟随文本。
    func testSavedVersionPickerListsRealVersions() throws {
        let app = launch("r61-std-1", ["PP_V71_INPUT": "1"])
        let picker = byID(app, "v71.input.savedversions")
        XCTAssertTrue(picker.waitForExistence(timeout: 120), app.debugDescription)
        picker.tap()

        // 菜单项标签形如 "2026-11-21 · upload"；用「·」分隔符认出历史版本条目
        let items = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", " · "))
        XCTAssertTrue(items.firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertGreaterThanOrEqual(items.count, 3, "应列出 3 个已保存版本，实际 \(items.count)\n\(app.debugDescription)")
        snap(app, "r61-08-saved-versions")

        // 中文版本用 position 标记成唯一标签（"… · upload · 产品经理"），不靠数组下标猜
        let zhItem = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "产品经理")).firstMatch
        XCTAssertTrue(zhItem.waitForExistence(timeout: 20), app.debugDescription)
        zhItem.tap()
        XCTAssertTrue(byID(app, "v71.input.usingversion").waitForExistence(timeout: 30), app.debugDescription)
        let summary = byID(app, "v71.input.language.summary")
        XCTAssertTrue(summary.waitForExistence(timeout: 20))
        XCTAssertTrue(summary.label.contains("Chinese"), "选中中文版本后报告语言应跟随为中文，实际：\(summary.label)")
        snap(app, "r61-09-using-saved-version")
    }

    /// ⑤ 语言校验：中文正文 + 语言选英文 → 明确拦截（不翻译、不放行）。
    func testLanguageMismatchBlocksInput() throws {
        let app = launch("r61-std-1", ["PP_V71_INPUT": "1"])
        let picker = byID(app, "v71.input.savedversions")
        XCTAssertTrue(picker.waitForExistence(timeout: 120), app.debugDescription)
        picker.tap()
        let items = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", " · "))
        XCTAssertTrue(items.firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        let zhItem = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "产品经理")).firstMatch
        XCTAssertTrue(zhItem.waitForExistence(timeout: 20), app.debugDescription)
        zhItem.tap() // 中文版本 → 语言自动变中文
        let summary = byID(app, "v71.input.language.summary")
        XCTAssertTrue(summary.waitForExistence(timeout: 20))
        XCTAssertTrue(summary.label.contains("Chinese"), "前置条件：先要选到中文版本，实际：\(summary.label)")

        // 把语言改回英文 → 中文正文与英文契约冲突，应出现拦截提示
        byID(app, "v71.input.mode").tap()
        let english = app.buttons["English"].firstMatch
        if english.waitForExistence(timeout: 10) { english.tap() }

        let mismatch = byID(app, "v71.language.mismatch")
        XCTAssertTrue(mismatch.waitForExistence(timeout: 30), app.debugDescription)
        let cta = app.buttons["Continue to parse"].firstMatch
        XCTAssertTrue(cta.exists, app.debugDescription)
        XCTAssertFalse(cta.isEnabled, "语言不匹配时不应允许继续（客户端已拦）\n\(app.debugDescription)")
        snap(app, "r61-10-language-mismatch")
    }

    /// ⑥ 中文 PDF：run 声明 zh（模型自报 en）时，导出必须走本地渲染器（文件名 resume-zh-zh.pdf）。
    func testChinesePdfUsesLocalRenderer() throws {
        let app = launch("r61-std-1", ["PP_V71_REWRITE_ID": zhRewriteID])
        let pdfButton = app.buttons.matching(NSPredicate(format: "label == %@", "Export PDF")).firstMatch
        for _ in 0..<20 where !(pdfButton.exists && pdfButton.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(pdfButton.waitForExistence(timeout: 60), app.debugDescription)

        pdfButton.tap()
        let generated = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "resume-zh-zh.pdf")).firstMatch
        XCTAssertTrue(generated.waitForExistence(timeout: 120), app.debugDescription)
        snap(app, "r61-11-chinese-pdf-export")
    }
}
