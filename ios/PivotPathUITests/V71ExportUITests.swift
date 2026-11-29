// V71ExportUITests.swift — r12：结果页导出面板（真实服务端渲染，不重跑模型）。
//
// 运行前：临时副本服务在 127.0.0.1:18122，账号 v71-test-1 拥有英文 rewrite rw_r12_english。
import XCTest

final class V71ExportUITests: XCTestCase {
    private func launchToResult() -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18122"
        app.launchEnvironment["PP_DEVICE_ID"] = "v71-test-1"
        app.launchEnvironment["PP_V71_REWRITE_ID"] = "rw_r12_english"
        app.launch()
        let pro = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "进入职场模式")).firstMatch
        if pro.waitForExistence(timeout: 8) { pro.tap() }
        XCTAssertTrue(app.staticTexts["完整简历"].firstMatch.waitForExistence(timeout: 45), app.debugDescription)
        return app
    }

    private func scrollToPanel(_ app: XCUIApplication) {
        let panel = app.staticTexts["导出与模板"].firstMatch
        let exportButton = app.buttons["导出 PDF"].firstMatch
        for _ in 0..<20 {
            if panel.exists, exportButton.exists, exportButton.isHittable { break }
            app.swipeUp()
        }
        XCTAssertTrue(panel.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertTrue(exportButton.isHittable, "导出 PDF 按钮不可点击 \(app.debugDescription)")
    }

    func testExportPanelVisible() throws {
        let app = launchToResult()
        scrollToPanel(app)
        for name in ["ATS Classic", "Modern", "Executive", "导出 PDF", "导出 DOCX"] {
            XCTAssertTrue(app.staticTexts[name].exists || app.buttons[name].exists, "missing \(name)\n\(app.debugDescription)")
        }
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "v71-export-panel"
        shot.lifetime = .keepAlways
        add(shot)
    }

    func testExportPDFOpensShareSheet() throws {
        let app = launchToResult()
        scrollToPanel(app)
        app.buttons["导出 PDF"].firstMatch.tap()
        // 真实下载断言：面板出现「已生成 Alex-Chen-<template>.pdf」且可分享（文件名来自
        // 服务端 Content-Disposition，证明 iOS 确实拿到了导出的 Data 并写入临时文件）。
        let done = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "已生成 Alex-Chen-")).firstMatch
        XCTAssertTrue(done.waitForExistence(timeout: 45), "export did not finish\n\(app.debugDescription)")
        XCTAssertTrue(app.buttons["分享"].exists, "share button missing\n\(app.debugDescription)")
        XCTAssertFalse(app.staticTexts["导出属于标准会员权益"].exists, "unexpected paywall")
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "v71-export-done"
        shot.lifetime = .keepAlways
        add(shot)
        // 再点「分享」→ 系统 ShareSheet（截图留证；其内容由系统远程视图承载，不作 UI 断言）。
        app.buttons["分享"].tap()
        sleep(2)
        let sheetShot = XCTAttachment(screenshot: app.screenshot())
        sheetShot.name = "v71-export-share-sheet"
        sheetShot.lifetime = .keepAlways
        add(sheetShot)
    }
}
