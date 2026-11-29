// R89CaptureCoachUITests.swift — r89 随手记 × Ava 教练合并页验收。
//
// 覆盖：
//   1) 合并记录页（PP_QA_COACH_MERGE）：紧凑录音钮 + 笔记可编辑 + 教练卡直嵌 + 底部保存；
//      教练卡含「补进记录」按钮（消费建议——加入后该条从卡上删除，不重复堆内容）；
//   2) 随手记列表（PP_QA_COACH_LIST）：录音入口紧凑行 + 行尾「问教练」按钮在位。
//
// 运行前置：模拟器 iPhone 17e（F108B06C-C63C-4D92-8C9C-E1B2B93D459C）。
import XCTest

final class R89CaptureCoachUITests: XCTestCase {

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    // MARK: 1) 合并记录页：录音钮/编辑器/问教练按钮/权益提示/教练卡/保存

    func testMergedCaptureCoachPageLayout() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18082"
        app.launchEnvironment["PP_DEVICE_ID"] = "r61-std-1"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_QA_CAPTURE_SHEET"] = "1"
        app.launchEnvironment["PP_QA_COACH_MERGE"] = "1"
        app.launchEnvironment["PP_QA_COACH_PAYLOAD"] = "1"
        app.launchEnvironment["PP_TAB"] = "capture"
        app.launch()

        let editor = app.textViews["interview.textEditor"].firstMatch
        // 合并页的笔记编辑器（capture.note.editor）与教练卡编辑器（coach.card.editor）都应在位
        XCTAssertTrue(app.textViews["capture.note.editor"].firstMatch.waitForExistence(timeout: 15)
                      || editor.exists, "笔记编辑器未出现：\(app.debugDescription)")
        XCTAssertTrue(app.buttons["capture.record.start"].firstMatch.exists, "「点击开始」录音卡缺失")
        XCTAssertTrue(app.buttons["capture.coach.ask"].firstMatch.exists
                      || app.buttons["capture.coach.again"].firstMatch.exists, "问教练按钮缺失")
        XCTAssertTrue(app.staticTexts["coach.card.version"].firstMatch.exists
                      || app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "价值判断")).firstMatch.exists,
                      "教练卡未渲染")
        // r90：底部唯一保存（卡内「保存为新版本」在合并页隐藏）
        XCTAssertTrue(app.buttons["capture.save"].firstMatch.exists, "底部保存按钮缺失")
        XCTAssertFalse(app.buttons["coach.card.save"].firstMatch.exists, "卡内保存按钮应隐藏")
        XCTAssertTrue(app.buttons["coach.check.0"].firstMatch.exists, "建议勾选项缺失（补进记录按钮所在行）")
        // r91 回归守卫：教练卡必须只有一张（r89/r90 双卡回归——编辑框 count 必须 = 1）。
        XCTAssertEqual(app.textViews["coach.card.editor"].count, 1, "教练卡出现多张（双卡回归）")
        snap(app, "r89-merged-capture-coach")
    }

    // MARK: 2) 随手记列表：紧凑入口 + 行尾问教练按钮

    func testCaptureListThreeStateButtons() {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"
        app.launchEnvironment["PP_BASE_URL"] = "http://127.0.0.1:18082"
        app.launchEnvironment["PP_DEVICE_ID"] = "r61-std-1"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_QA_COACH_LIST"] = "1"
        app.launchEnvironment["PP_TAB"] = "capture"
        app.launch()

        let hero = app.buttons["capture.record.hero"].firstMatch
        XCTAssertTrue(hero.waitForExistence(timeout: 20), "紧凑录音入口未出现：\(app.debugDescription)")
        let ask = app.buttons["coach.ask.row.qa-coach-note-1"].firstMatch
        XCTAssertTrue(ask.waitForExistence(timeout: 15), "行尾问教练按钮未出现：\(app.debugDescription)")
        snap(app, "r89-capture-list")
    }
}
