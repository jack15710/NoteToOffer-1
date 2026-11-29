// StudentIAPTests.swift — Apple 内购自动化（StoreKit Testing）。
//
// 覆盖：本地 StoreKit 商品加载 → 升级页出现「通过 App Store 开通」→ SKTestSession 模拟购买
// → 客户端把 JWS 上报服务端 → 套餐变为「投递季通行证」。
//
// 前置：服务端以 APPLE_IAP_ALLOW_UNVERIFIED=1（以及 STUDENT_VERIFY_DEV=1）启动在
// App 默认地址（http://192.168.1.42:18080）或本机可达地址。
// 运行：xcodebuild test -project PivotPath.xcodeproj -scheme PivotPath \
//        -destination 'platform=iOS Simulator,id=<UDID>' -only-testing:PivotPathUITests
import XCTest
import StoreKitTest

final class StudentIAPTests: XCTestCase {
    var session: SKTestSession!

    override func setUpWithError() throws {
        continueAfterFailure = false
        session = try SKTestSession(configurationFileNamed: "PivotPath")
        session.resetToDefaultState()
        session.disableDialogs = true       // 不弹系统确认框，直接走成功路径
        session.clearTransactions()
    }

    func testSeasonPurchaseUnlocksPlan() throws {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // i18n：既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_DEVICE_ID"] = "uitest-" + UUID().uuidString.lowercased()
        app.launchEnvironment["PP_BASE_URL"] = "http://192.168.1.42:18080"
        app.launch()
        func tapLabel(_ text: String, timeout: TimeInterval = 20) {
            let pred = NSPredicate(format: "label CONTAINS %@", text)
            let candidates = [app.buttons.matching(pred).firstMatch,
                              app.staticTexts.matching(pred).firstMatch,
                              app.otherElements.matching(pred).firstMatch,
                              app.cells.matching(pred).firstMatch]
            for c in candidates where c.waitForExistence(timeout: timeout) {
                c.tap()
                return
            }
            print("=== UI DUMP ===\n" + app.debugDescription)
            let shot = XCTAttachment(screenshot: app.screenshot())
            shot.lifetime = .keepAlways
            add(shot)
            XCTFail("找不到可点击元素：\(text)")
        }
        func tapIfExists(_ text: String) {
            let pred = NSPredicate(format: "label CONTAINS %@", text)
            for c in [app.buttons.matching(pred).firstMatch, app.staticTexts.matching(pred).firstMatch]
            where c.exists {
                c.tap()
                return
            }
        }

        // 1) 冷启动 → 两卡 → onboarding（学生）
        // 首启可能有迁移浮层
        tapIfExists("我知道了")
        tapLabel("我是学生")
        tapLabel("进入学生模式")
        tapLabel("暂时没有学校")
        tapLabel("下一步")
        tapLabel("Information Systems")
        tapLabel("选择年份")
        tapLabel("2027")
        tapLabel("下一步")
        tapLabel("我还不知道")
        tapLabel("下一步")
        tapLabel("完成，进入学生模式")
        XCTAssertTrue(app.staticTexts["学生模式"].waitForExistence(timeout: 20), "未进入学生 Home")

        // 2) 验证学校邮箱（学生价闸门默认开）
        app.tabBars.buttons.element(boundBy: 4).tap()
        let verifyEntry = app.staticTexts["学生身份验证（学校邮箱）"]
        var guardCount = 0
        while !verifyEntry.isHittable && guardCount < 8 {
            app.swipeUp()
            guardCount += 1
        }
        verifyEntry.tap()
        let emailField = app.textFields["you@school.edu"]
        XCTAssertTrue(emailField.waitForExistence(timeout: 15), "验证页未打开")
        emailField.tap()
        emailField.typeText("student@demo.edu")
        app.buttons["发送验证码"].tap()
        let confirm = app.buttons["确认验证"]
        XCTAssertTrue(confirm.waitForExistence(timeout: 15))
        confirm.tap()
        XCTAssertTrue(app.staticTexts["已验证（学校邮箱）"].waitForExistence(timeout: 20), "验证未通过")

        // 3) 回首页 → 升级 → 选季卡 → App Store 开通
        app.navigationBars.buttons.element(boundBy: 0).tap()
        app.tabBars.buttons.element(boundBy: 0).tap()
        let upgrade = app.staticTexts["升级投递季"]
        guardCount = 0
        while !upgrade.isHittable && guardCount < 8 {
            app.swipeUp()
            guardCount += 1
        }
        upgrade.tap()

        let seasonCard = app.staticTexts["投递季通行证"]
        XCTAssertTrue(seasonCard.waitForExistence(timeout: 20), "升级页未出现")
        seasonCard.tap()

        let buy = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "App Store")).firstMatch
        XCTAssertTrue(buy.waitForExistence(timeout: 20), "未加载到 StoreKit 商品（检查 scheme 的 StoreKit 配置）")
        buy.tap()

        // 4) 服务端验签 + 发权益后，当前套餐应变成投递季
        let unlocked = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "投递季通行证")).firstMatch
        XCTAssertTrue(unlocked.waitForExistence(timeout: 30), "购买后套餐未生效")
    }
}
