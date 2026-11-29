// R61BragDigestUITests.swift — r61 P0-1：Brag digest 端到端真实 UI 证据（非空态）。
//
// 运行前：127.0.0.1:18082 = /tmp/pp-r61 隔离测试服（dev 源码构建，DeepSeek 真实调用）。
//   - r61-std-1：standard 账号，150 条真实 brag / 5 个 done digest（每 30 条自动一次，扣 organize）；
//   - r61-free-1：免费账号（digest 402 PAYWALL_REQUIRED，页面显示 0/0 + 升级入口）。
// 本测试只点「Organize now」以外的既有数据：不新增 LLM 调用（digest 已由 capture 的量触发生成），
// 只走「Capture 入口 → digest 列表 → 30 条摘要 → 选 15 条 → merge → ReviewFlow 输入页」。
import XCTest

final class R61BragDigestUITests: XCTestCase {
    private let base = "http://127.0.0.1:18082"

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

    private func byIDPrefix(_ app: XCUIApplication, _ prefix: String) -> XCUIElementQuery {
        app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier BEGINSWITH %@", prefix))
    }

    /// 底部「Selected N/15」里的 N（-1 = 还没渲染）。
    private func selectedCount(_ app: XCUIApplication) -> Int {
        let label = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Selected ")).firstMatch
        guard label.exists else { return -1 }
        // "Selected 9/15" → 9
        let parts = label.label.split(separator: " ")
        guard let last = parts.last else { return -1 }
        return Int(last.split(separator: "/").first.map(String.init) ?? "") ?? -1
    }

    /// P0-1 主证据：Capture 入口 → 5 个 digest 摘要 → 30 条摘要详情 → 选 15 条 → merge → ReviewFlow。
    func testPaidBragDigestFlowEndToEnd() throws {
        let app = launch("r61-std-1", ["PP_TAB": "capture"])

        // ① Capture 页入口（r60 起只在这里，不在已退役的 tools）
        let entry = byID(app, "capture.bragdigest")
        XCTAssertTrue(entry.waitForExistence(timeout: 90), app.debugDescription)
        XCTAssertTrue(app.staticTexts["Merge Brag into resume"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts["Digest 30 Brag notes → pick materials → merge into a review"].firstMatch.exists)
        snap(app, "r61-01-capture-entry")

        entry.tap()

        // ② digest 列表（真实数据：5 个 done，每个 30 条）
        let rows = byIDPrefix(app, "bragdigest.row.")
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 120), app.debugDescription)
        XCTAssertTrue(app.navigationBars["Organize into resume"].waitForExistence(timeout: 30), app.debugDescription)
        let rowCount = rows.count
        XCTAssertGreaterThanOrEqual(rowCount, 5, "顶层列表应展示最近 5 个 digest，实际 \(rowCount)\n\(app.debugDescription)")
        // 权益卡显示真实剩余次数（不是 0/0 的免费态）
        let credits = app.staticTexts.matching(NSPredicate(format: "label MATCHES %@", "^[0-9]+/[0-9]+$")).firstMatch
        XCTAssertTrue(credits.exists, "Organize credits 未显示数字\n\(app.debugDescription)")
        snap(app, "r61-02-digest-list")

        // ③ 详情：30 条 note 摘要
        rows.element(boundBy: 0).tap()
        let hint = app.staticTexts["Select up to 15 notes to merge into a review."].firstMatch
        XCTAssertTrue(hint.waitForExistence(timeout: 90), app.debugDescription)
        let notes = byIDPrefix(app, "bragdigest.note.")
        XCTAssertTrue(notes.firstMatch.waitForExistence(timeout: 60), app.debugDescription)
        XCTAssertEqual(notes.count, 30, "一个 digest 应展开 30 条摘要，实际 \(notes.count)")
        snap(app, "r61-03-digest-detail-30-notes")

        // ④ 勾选 15 条（上限）：按卡片 id 去重，只点「合并栏之上」的安全区，
        //    每轮扫完再滚一屏；不逐次查树（查树太慢会把测试拖到几十分钟）。
        let screenH = app.frame.height
        var tapped = Set<String>()
        var sweeps = 0
        while selectedCount(app) < 15 && sweeps < 20 {
            sweeps += 1
            let cards = byIDPrefix(app, "bragdigest.note.")
            for i in 0..<cards.count {
                let c = cards.element(boundBy: i)
                guard c.exists, c.isHittable else { continue }
                guard c.frame.maxY < screenH - 170, c.frame.minY > 120 else { continue }
                let cid = c.identifier
                guard !cid.isEmpty, !tapped.contains(cid) else { continue }
                c.tap()
                tapped.insert(cid)
            }
            if selectedCount(app) >= 15 { break }
            app.swipeUp(velocity: .slow)
        }
        XCTAssertEqual(selectedCount(app), 15, "勾选数没停在 15/15（点了 \(tapped.count) 张卡）\n\(app.debugDescription)")
        XCTAssertTrue(app.staticTexts["Selected 15/15"].firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        snap(app, "r61-04-selected-15")

        // ⑤ merge → ReviewFlow（B001 注入 P1 的入口页）；合并条数必须是 15，证明选中的 15 条都进了 B001
        byID(app, "bragdigest.merge").tap()
        XCTAssertTrue(app.navigationBars["Master resume review"].waitForExistence(timeout: 120), app.debugDescription)
        let merged = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "15 evidence items merged")).firstMatch
        XCTAssertTrue(merged.waitForExistence(timeout: 60), app.debugDescription)
        // 滚到合并卡（B001：15 条证据 / token 数）再截图——这是 merge 真的进了 ReviewFlow 的物证
        for _ in 0..<8 where !merged.isHittable { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(merged.isHittable, "合并卡没滚到可截位置\n\(app.debugDescription)")
        snap(app, "r61-05-merge-into-review")
    }

    /// P0-1 付费墙证据：免费账号 0/0 + 升级入口，Organize now 不可点。
    func testFreeTierSeesUpgradeInsteadOfDigest() throws {
        let app = launch("r61-free-1", ["PP_BRAG_DIGEST": "1"])
        XCTAssertTrue(app.navigationBars["Organize into resume"].waitForExistence(timeout: 90), app.debugDescription)

        let upgrade = byID(app, "bragdigest.upgrade")
        XCTAssertTrue(upgrade.waitForExistence(timeout: 90), app.debugDescription)
        let organize = byID(app, "bragdigest.organize")
        XCTAssertTrue(organize.exists)
        XCTAssertFalse(organize.isEnabled, "免费账号不应能点 Organize now\n\(app.debugDescription)")
        let zero = app.staticTexts["0/0"].firstMatch
        XCTAssertTrue(zero.exists, app.debugDescription)
        snap(app, "r61-06-free-upgrade")
    }

    /// P0-2 回归护栏：v7.1 tools 入口保持退役（简历 Tab 不再有 tools 卡）。
    func testToolsEntryStaysRetired() throws {
        let app = launch("r61-std-1", ["PP_TAB": "resume"])
        // 先确认简历 Tab 真的渲染出来了（否则「不存在」是假通过）
        XCTAssertTrue(app.navigationBars["Resume"].waitForExistence(timeout: 90), app.debugDescription)
        XCTAssertFalse(app.staticTexts["v7.1 tools"].firstMatch.exists)
        XCTAssertFalse(app.buttons["v7.1 tools"].firstMatch.exists)
        snap(app, "r61-07-resume-no-tools")
    }
}
