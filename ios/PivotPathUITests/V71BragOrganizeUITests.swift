// V71BragOrganizeUITests.swift — r16 截图/验收（整理进简历 + 数字 inline 修改）。
//
// 运行前：127.0.0.1:18125 = /tmp/v71r16run 副本（新二进制）。
//   - v71-r16-free：免费账号，有 1 条 brag → 点整理应 402 → 会员页（不跑 LLM）；
//   - v71-test-1：标准账号，有 5 条真实 brag；本测试会真实调用 1 次 DeepSeek（organize）；
//   - rw_c89f8cd593130cab：已完成 P2，正文含一个无来源数字（93%），用于验证 inline 修改端点。
// 本测试不点“生成完整简历”，不产生真实 P2 调用。
import XCTest

final class V71BragOrganizeUITests: XCTestCase {
    private let base = "http://127.0.0.1:18125"

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launchOrganize(device: String) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        app.launchEnvironment["PP_BRAG_ORGANIZE"] = "1"
        app.launch()
        XCTAssertTrue(app.staticTexts["整理进简历"].firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        return app
    }

    private func fillTarget(_ app: XCUIApplication, _ text: String) {
        let tf = app.textFields.firstMatch
        XCTAssertTrue(tf.waitForExistence(timeout: 10), app.debugDescription)
        tf.tap()
        tf.typeText(text)
    }

    /// 免费：点「整理进简历」→ 服务端 402（不跑 LLM）→ 会员墙。
    func testFreeOrganizeHitsPaywall() throws {
        let app = launchOrganize(device: "v71-r16-free")
        fillTarget(app, "Backend Engineer")
        app.buttons["整理进简历"].firstMatch.tap()
        // 402 → app 自动打开会员页（价格/权益全部服务端下发）
        XCTAssertTrue(app.navigationBars["会员"].waitForExistence(timeout: 30), app.debugDescription)
        snap(app, "v71-brag-wall")
        app.buttons["关闭"].firstMatch.tap()
        // 关掉会员页后错误卡仍在：明确文案 + 升级入口（服务端真闸，不是前端假墙）
        let err = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "不含「素材整理」")).firstMatch
        XCTAssertTrue(err.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertTrue(app.buttons["打开会员页升级"].firstMatch.exists)
        snap(app, "v71-brag-free-402")
    }

    /// 标准：真实 organize（1 次 DeepSeek）→ fit_summary + 可勾选素材（why_fit）。
    func testStandardOrganizeMaterials() throws {
        let app = launchOrganize(device: "v71-test-1")
        fillTarget(app, "Backend Engineer")
        app.buttons["整理进简历"].firstMatch.tap()
        let fit = app.staticTexts["方向匹配"].firstMatch
        XCTAssertTrue(fit.waitForExistence(timeout: 300), "organize 未返回\n\(app.debugDescription)")
        snap(app, "v71-brag-fit")
        let why = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "为什么能进这个方向")).firstMatch
        for _ in 0..<12 where !(why.exists && why.isHittable) { app.swipeUp() }
        XCTAssertTrue(why.waitForExistence(timeout: 10), app.debugDescription)
        snap(app, "v71-brag-materials")
        // 标准会员下一步：一键 merge 预览（不自动写简历）
        let merge = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "一键合并预览")).firstMatch
        for _ in 0..<14 where !(merge.exists && merge.isHittable) { app.swipeUp() }
        XCTAssertTrue(merge.waitForExistence(timeout: 10), app.debugDescription)
    }

    /// C：Brag 整理出素材 → 升级 Standard → 返回后自动生成合并预览 → 一键进入 merge 确认 → 评审主流程。
    func testBragUpgradeAutoContinues() throws {
        let app = launchOrganize(device: "v71-r16-brag")
        fillTarget(app, "Backend Engineer")
        app.buttons["整理进简历"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["方向匹配"].firstMatch.waitForExistence(timeout: 300), app.debugDescription)
        let upgrade = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "升级 Standard")).firstMatch
        for _ in 0..<30 where !(upgrade.exists && upgrade.isHittable) { app.swipeUp() }
        XCTAssertTrue(upgrade.waitForExistence(timeout: 10), app.debugDescription)
        upgrade.tap()
        XCTAssertTrue(app.navigationBars["会员"].waitForExistence(timeout: 20), app.debugDescription)
        // 标准档第一个「购买」：按「标准 · 完整评审/成稿」标题的纵向位置筛（Brag 档在它上面）。
        let stdLabel = app.staticTexts["标准 · 完整评审/成稿"].firstMatch
        for _ in 0..<8 where !(stdLabel.exists && stdLabel.isHittable) { app.swipeUp() }
        XCTAssertTrue(stdLabel.waitForExistence(timeout: 10), app.debugDescription)
        let y = stdLabel.frame.maxY
        let buys = app.buttons.matching(NSPredicate(format: "label == %@", "购买")).allElementsBoundByIndex
        let target = buys.first { $0.frame.minY > y } ?? (buys.count > 3 ? buys[3] : nil)
        XCTAssertNotNil(target, "找不到标准档购买按钮\n\(app.debugDescription)")
        target?.tap()
        let ok = app.alerts.buttons["好"].firstMatch
        XCTAssertTrue(ok.waitForExistence(timeout: 90), app.debugDescription)
        ok.tap()
        XCTAssertTrue(app.navigationBars["会员"].waitForNonExistence(timeout: 30), app.debugDescription)
        // 升级返回：自动生成 merge 预览（B001，不跑模型），一键继续。
        let preview = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "已生成合并预览")).firstMatch
        for _ in 0..<8 where !preview.exists { app.swipeUp() }
        XCTAssertTrue(preview.waitForExistence(timeout: 60), app.debugDescription)
        snap(app, "v71-brag-upgrade-preview")
        let cont = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "继续合并预览")).firstMatch
        for _ in 0..<6 where !(cont.exists && cont.isHittable) { app.swipeUp() }
        XCTAssertTrue(cont.waitForExistence(timeout: 10), app.debugDescription)
        cont.tap()
        XCTAssertTrue(app.staticTexts["确认合并选中的素材"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        snap(app, "v71-brag-upgrade-merge")
        app.buttons["确认合并"].firstMatch.tap()
        // 只进入评审主流程（不自动生成简历）：输入页显示已合并的证据摘要。
        let merged = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "已合并")).firstMatch
        for _ in 0..<12 where !merged.exists { app.swipeUp() }
        XCTAssertTrue(merged.waitForExistence(timeout: 45), "未进入评审主流程\n\(app.debugDescription)")
        snap(app, "v71-brag-upgrade-continue")
    }

    /// 数字 warning：结果页「修改」→ 替换值 → 保存（服务端无模型编辑）→ 页面刷新。
    func testNumberWarningInlineEdit() throws {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = "v71-test-1"
        app.launchEnvironment["PP_V71_REWRITE_ID"] = "rw_c89f8cd593130cab"
        app.launch()
        let title = app.staticTexts["以下数字没有来源，建议修改"].firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 60), app.debugDescription)
        snap(app, "v71-number-warning")
        app.buttons["修改"].firstMatch.tap()
        XCTAssertTrue(app.navigationBars["修改数字"].waitForExistence(timeout: 10), app.debugDescription)
        let tf = app.textFields.firstMatch
        XCTAssertTrue(tf.waitForExistence(timeout: 10), app.debugDescription)
        tf.tap()
        tf.typeText("90%")
        snap(app, "v71-number-edit-sheet")
        app.buttons["保存替换"].firstMatch.tap()
        let note = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "已修改：93%")).firstMatch
        XCTAssertTrue(note.waitForExistence(timeout: 45), app.debugDescription)
        // 重算后该数字有来源 → warning 卡消失。
        XCTAssertFalse(app.staticTexts["以下数字没有来源，建议修改"].firstMatch.exists)
        snap(app, "v71-number-edit-done")
    }
}
