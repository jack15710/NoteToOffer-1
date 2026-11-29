// V71BragLedgerP0UITests.swift — v7.1 Brag 可用性 P0 截图/验收：
//   ① 账本检索筛选（关键词高亮 + kind/tag/待补全/时间 chips）
//   ② 待补全队列（N 条 → 点进去补 evidence）
//   ③ 13×7 活动热力图（连续/本周/累计）
//
// 依赖本机临时服务 127.0.0.1:18155（/tmp/v71bragdata，不跑 LLM）；账号 v71-brag-p0 已有真实 brag/capture 数据。
// 截图从 xcresult 导出：xcrun xcresulttool export attachments --path <xcresult> --output-path <dir>
import XCTest

final class V71BragLedgerP0UITests: XCTestCase {
    private let base = "http://127.0.0.1:18155"

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launch(query: String? = nil) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = "v71-brag-p0"
        app.launchEnvironment["PP_LEDGER"] = "1"
        if let query { app.launchEnvironment["PP_LEDGER_Q"] = query }
        app.launch()
        XCTAssertTrue(app.staticTexts["记录热度"].waitForExistence(timeout: 60), app.debugDescription)
        return app
    }

    private func reveal(_ app: XCUIApplication, _ element: XCUIElement, maxSwipes: Int = 12) {
        for _ in 0..<maxSwipes where !(element.exists && element.isHittable) {
            app.swipeUp()
        }
    }

    /// 小步滚动（swipeUp 一次会滚近一整屏，截图容易把卡片顶出屏幕）；用坐标拖拽控制距离。
    private func scrollUpSmall(_ app: XCUIApplication, fraction: CGFloat = 0.26) {
        let start = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.72))
        let end = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.72 - fraction))
        start.press(forDuration: 0.05, thenDragTo: end)
    }

    /// ③ 热力图：13×7 网格 + 连续/本周/累计。
    func testHeatmap() throws {
        let app = launch()
        let heat = app.staticTexts["记录热度"]
        reveal(app, heat, maxSwipes: 6)
        XCTAssertTrue(heat.exists, app.debugDescription)
        // 小步上滑，让 13×7 网格与「连续/本周/累计」统计条完整入镜（不把卡片顶出屏幕）。
        scrollUpSmall(app)
        sleep(2)
        let streak = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "连续")).firstMatch
        XCTAssertTrue(streak.waitForExistence(timeout: 10), app.debugDescription)
        snap(app, "v71-brag-heatmap")
    }

    /// ① 检索：q=团建（中文）→ 高亮命中；再点 kind=Brag 验证筛选条可用。
    func testSearchAndFilters() throws {
        let app = launch(query: "团建")
        XCTAssertTrue(app.textFields["ledger.search"].waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.staticTexts["找到 3 条"].waitForExistence(timeout: 30), app.debugDescription)
        let hit = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "团建活动组织")).firstMatch
        XCTAssertTrue(hit.waitForExistence(timeout: 20), app.debugDescription)

        // kind 筛选：点 Brag → 命中收敛到 2 条（筛选条与服务端过滤都生效）。
        let bragChip = app.buttons["ledger.kind.brag"]
        XCTAssertTrue(bragChip.waitForExistence(timeout: 10), app.debugDescription)
        bragChip.tap()
        XCTAssertTrue(app.staticTexts["找到 2 条"].waitForExistence(timeout: 20), app.debugDescription)
        sleep(1)
        snap(app, "v71-brag-search")

        // 清空筛选回到全部（保证后续人工验证不留在筛选态）。
        let clear = app.buttons["ledger.filters.clear"]
        if clear.exists && clear.isHittable { clear.tap(); sleep(1) }
    }

    /// ② 待补全：卡片显示 N 条 → 打开队列 → 点一条进入证据补全编辑器。
    func testPendingQueueAndEvidenceEditor() throws {
        let app = launch()
        let open = app.buttons["ledger.pending.open"]
        reveal(app, open, maxSwipes: 8)
        XCTAssertTrue(open.waitForExistence(timeout: 20), app.debugDescription)
        open.tap()
        XCTAssertTrue(app.navigationBars["待补全"].waitForExistence(timeout: 20), app.debugDescription)
        sleep(2)
        snap(app, "v71-brag-pending")

        // 点第一条 → 补全证据编辑器（复用六字段；保存走 PUT /api/ledger/entries/{id}/evidence）。
        let row = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "ledger.pending.row.")).firstMatch
        if row.waitForExistence(timeout: 8) {
            row.tap()
            XCTAssertTrue(app.navigationBars["补全证据"].waitForExistence(timeout: 20), app.debugDescription)
            sleep(1)
            snap(app, "v71-brag-evidence-editor")
            let close = app.buttons["关闭"].firstMatch
            if close.exists && close.isHittable { close.tap() }
        }
    }
}
