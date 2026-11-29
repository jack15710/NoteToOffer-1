// V71InviteUITests.swift — r17 邀请制灰度截图/验收。
//
// 运行前：
//   127.0.0.1:18133 = /tmp/v71ui 副本（新二进制，feature.payments=false）。
//   预置：
//     - 邀请码 PP-R17T-INV1（unused，30 天）→ 本测试第 1 个用例真实兑换；
//     - 设备号 v71-r17-expired 的账号已有一条已过期邀请权益（source=invite）；
//     - 设备号 v71-r17-invite 为干净账号（第 1 用例兑换后变标准权益）。
//   QA 深链（仅 env）：PP_INVITE=1 直接打开邀请码页；PP_PAYWALL=1 直接打开会员页。
//   本测试不调用 LLM、不产生购买；兑换只写 entitlements（source=invite）。
import XCTest

final class V71InviteUITests: XCTestCase {
    private let base = "http://127.0.0.1:18133"

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func launch(device: String, invite: Bool = false, paywall: Bool = false) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        if invite { app.launchEnvironment["PP_INVITE"] = "1" }
        if paywall { app.launchEnvironment["PP_PAYWALL"] = "1" }
        app.launch()
        return app
    }

    /// ① 邀请兑换：输入 PP-R17T-INV1 → 标准权益 · 30 天 · 评审剩余 3/生成 3。
    func testInviteRedeem() throws {
        let app = launch(device: "v71-r17-invite", invite: true)
        let tf = app.textFields["invite.code"]
        XCTAssertTrue(tf.waitForExistence(timeout: 40), app.debugDescription)
        snap(app, "v71-invite-before")
        tf.tap()
        tf.typeText("PP-R17T-INV1")
        // 收起键盘：单行 TextField 回车即提交并收起，避免成功卡被键盘遮住（无障碍树只含可见元素）。
        app.typeText("\n")
        let redeem = app.buttons["invite.redeem"]
        XCTAssertTrue(redeem.waitForExistence(timeout: 10), app.debugDescription)
        redeem.tap()
        let status = app.staticTexts["invite.status"]
        XCTAssertTrue(status.waitForExistence(timeout: 40), app.debugDescription)
        XCTAssertTrue(status.label.contains("标准权益 · 30 天"), status.label)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "评审剩余 3/生成 3")).firstMatch.exists,
                      app.debugDescription)
        snap(app, "v71-invite-redeem")
        // 兑换后页面立即显示七项剩余次数（滚动到卡片下半部再断言）。
        for _ in 0..<6 where !app.staticTexts["本月剩余次数"].exists { app.swipeUp() }
        XCTAssertTrue(app.staticTexts["本月剩余次数"].waitForExistence(timeout: 10), app.debugDescription)
    }

    /// ② 付费墙邀请模式：不出现购买按钮/价格，只出邀请码兑换与到期/剩余。
    func testPaywallInviteMode() throws {
        let app = launch(device: "v71-r17-invite", paywall: true)
        let status = app.staticTexts["invite.status"]
        XCTAssertTrue(status.waitForExistence(timeout: 40), app.debugDescription)
        XCTAssertTrue(status.label.contains("标准权益"), status.label)
        XCTAssertTrue(status.label.contains("天"), status.label)
        // 邀请制灰度不出购买按钮/价格。
        XCTAssertFalse(app.buttons["购买"].exists)
        XCTAssertFalse(app.staticTexts["恢复购买"].exists)
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "$19.99")).firstMatch.exists)
        snap(app, "v71-paywall-invite")
    }

    /// ③ 权益到期：显示「内测已结束，可申请新的邀请码」。
    func testInviteExpired() throws {
        let app = launch(device: "v71-r17-expired", invite: true)
        let status = app.staticTexts["invite.status"]
        XCTAssertTrue(status.waitForExistence(timeout: 40), app.debugDescription)
        XCTAssertTrue(status.label.contains("内测已结束"), status.label)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "不会自动续期")).firstMatch.exists)
        snap(app, "v71-invite-expired")
    }
}
