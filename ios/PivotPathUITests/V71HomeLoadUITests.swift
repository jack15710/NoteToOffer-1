// V71HomeLoadUITests.swift — v7.1 首页加载/降级验收（故障注入 + 正常回归），已更新到 r66 final7 首页结构。
//
// 运行前置（本机）：
//   1) 测试 stub：127.0.0.1:18140
//      python3 qa/v71/home_stub_server.py --port 18140
//      · v71-test-1 → standard + 主简历 + 3 条岗位 + 行业条
//      · 其它        → free + 0 简历 + 首场免费
//   2) 可选区挂起代理：127.0.0.1:18130
//      python3 qa/v71/home_fault_proxy.py --port 18130 --upstream http://127.0.0.1:18140 \
//        --hang /api/interview/quota --hang /api/interview/pack --hang /api/interview/sessions \
//        --hang /api/invite/status --hang /api/paywall/config --hang /api/paywall/entitlements
//   3) 核心区挂起代理：127.0.0.1:18131
//      python3 qa/v71/home_fault_proxy.py --port 18131 --upstream http://127.0.0.1:18140 \
//        --hang /api/home/status --hang /api/resume/history
//
// final7 首页结构（断言锚点）：
//   · 品牌行 home.header（邀请码 home.invite.line）
//   · 行业动态条 home.industry.ticker
//   · 主卡 home.main / 主卡标题 home.main.title / 5-seat panel kicker 五席评审
//   · Today 卡 home.today.card（标题「今天」）
//   · 岗位卡 home.jobs.card（卡内搜索 home.jobs.search + 10 条内部列表）
//   · 半高卡：变体简历 / 方向挖掘
//
// 断言重点：
//   · 可选请求全部挂起时，首页核心内容仍在 2s 内出现，页面不出现永久「正在准备首页…」；
//   · 可选分区 6s 超时显示 inlineError + 重试，核心内容保持可见；
//   · 核心请求挂起时，2s 到点拆除骨架并显示分区错误（不是永久 loading）；
//   · 正常路径检查新首页结构：主卡 / Today / 岗位卡 / 行业条 / 邀请码入口。
import XCTest

final class V71HomeLoadUITests: XCTestCase {
    private let normalBase = "http://127.0.0.1:18140"
    private let optionalHangBase = "http://127.0.0.1:18130"
    private let coreHangBase = "http://127.0.0.1:18131"

    private func launchHome(base: String, deviceID: String = "v71-test-1",
                            timing: Bool = false) -> (XCUIApplication, Date) {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "zh-Hans"  // 既有验收断言为中文，显式锁定中文包
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = deviceID
        if timing { app.launchEnvironment["PP_HOME_TIMING"] = "1" }
        // 跳过首启迁移浮层与学生模式门（NSArgumentDomain 优先于 APIClient 清理的 UserDefaults）；
        // 让测试只测首页加载，不受一次性弹层影响。
        app.launchArguments += ["-pp.account_mode", "professional", "-pp.migration_v45", "YES"]
        app.launch()

        // r66：自定义 PPTabBar（浮岛）不是系统 UITabBar，用自定义 tab 按钮等待首页。
        let homeTab = app.buttons["tab.start"].firstMatch
        XCTAssertTrue(homeTab.waitForExistence(timeout: 60), "首页 Tab 未出现：\(app.debugDescription)")
        // 计时起点 = 首页可见（HomeView.onAppear 与 TabBar 同一帧）；不含启动门/启动页耗时。
        return (app, Date())
    }

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func contains(_ app: XCUIApplication, _ text: String) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
    }

    /// 按 accessibilityIdentifier 在任意元素类型里找（卡片容器可能是 other / group）。
    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// 岗位行是 NavigationLink，整行合并成一个 button label；按 label 在任意元素里找。
    private func anyContains(_ app: XCUIApplication, _ text: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
    }

    /// App 内部「loadAll 开始 → hasLoaded=true」的毫秒数。
    /// final7：Debug-only 钩子挂在主卡 kicker（五席评审）上，identifier 前缀 home.main.reveal.
    private func appRevealMs(_ app: XCUIApplication) -> Int {
        let timed = app.staticTexts.matching(
            NSPredicate(format: "identifier BEGINSWITH %@", "home.main.reveal.")
        ).firstMatch
        XCTAssertTrue(timed.waitForExistence(timeout: 5), "未拿到 App 内部揭示耗时：\(app.debugDescription)")
        let suffix = timed.identifier.split(separator: ".").last.map(String.init) ?? ""
        let ms = Int(suffix) ?? -1
        XCTAssertGreaterThan(ms, 0, "揭示耗时 accessibilityIdentifier 异常：\(timed.identifier)")
        return ms
    }

    private func mainKicker(_ app: XCUIApplication) -> XCUIElement {
        app.staticTexts["五席评审"].firstMatch
    }

    // MARK: - 故障注入 1：可选请求全部挂起（invite/paywall/plan/interview）

    func testOptionalHangCoreContentWithin2sAndSectionErrors() {
        let (app, startedAt) = launchHome(base: optionalHangBase, timing: true)

        let mainCard = element(app, "home.main")
        let kicker = mainKicker(app)
        XCTAssertTrue(kicker.waitForExistence(timeout: 2.8), "可选请求挂起时首页骨架未被替换：\(app.debugDescription)")
        XCTAssertTrue(mainCard.waitForExistence(timeout: 1), "主卡容器未出现")
        let elapsed = Date().timeIntervalSince(startedAt)
        let appMs = appRevealMs(app)
        NSLog("PP_UI_TEST optional_hang_core_visible_ms=\(Int(elapsed * 1000)) app_reveal_ms=\(appMs)")
        XCTAssertLessThanOrEqual(appMs, 2000, "App 内首屏揭示 \(appMs)ms 超过 2s")
        XCTAssertFalse(app.staticTexts["正在准备首页…"].exists, "已出现核心内容但骨架仍在")

        // 新首页结构：主卡 / Today / 岗位卡 / 行业条都应随核心/可选分区出现。
        XCTAssertTrue(element(app, "home.today.card").waitForExistence(timeout: 3), "Today 卡未出现")
        XCTAssertTrue(contains(app, "今天").exists, "Today 标题缺失")
        XCTAssertTrue(element(app, "home.jobs.search").waitForExistence(timeout: 2), "岗位卡搜索条缺失")
        XCTAssertTrue(element(app, "home.industry.ticker").waitForExistence(timeout: 6), "行业动态条缺失")

        // 岗位预览与可选请求分属不同连接池：可选请求挂住时仍应加载出真实岗位卡。
        let jobRow = anyContains(app, "Reddit")
        XCTAssertTrue(jobRow.waitForExistence(timeout: 8), "可选请求挂起拖累了岗位预览：\(app.debugDescription)")
        XCTAssertFalse(contains(app, "岗位推荐加载失败").exists, "岗位预览不应被可选区拖垮")

        // 6s 单请求超时后：挂起分区出现 inlineError + 重试，核心内容仍在。
        let inviteErr = contains(app, "邀请状态加载失败")
        XCTAssertTrue(inviteErr.waitForExistence(timeout: 12), "邀请分区未显示超时错误：\(app.debugDescription)")
        XCTAssertTrue(app.buttons["重试"].firstMatch.exists, "分区错误缺少重试按钮")
        XCTAssertTrue(contains(app, "面试数据加载失败").waitForExistence(timeout: 4), "面试分区未显示超时错误")
        XCTAssertTrue(mainCard.exists, "可选分区报错后主卡消失")

        snap(app, "v71-home-load-fault")
    }

    // MARK: - 故障注入 2：核心请求挂起（status/history）

    func testCoreHangNoPermanentSkeletonAndSectionErrors() {
        let (app, startedAt) = launchHome(base: coreHangBase, timing: true)

        let statusErr = contains(app, "本周状态加载较慢")
        XCTAssertTrue(statusErr.waitForExistence(timeout: 3.2), "核心区挂起 2s 后未拆骨架：\(app.debugDescription)")
        let elapsed = Date().timeIntervalSince(startedAt)
        let appMs = appRevealMs(app)
        NSLog("PP_UI_TEST core_hang_error_visible_ms=\(Int(elapsed * 1000)) app_reveal_ms=\(appMs)")
        XCTAssertLessThanOrEqual(appMs, 2000, "App 内 2s 截止揭示耗时 \(appMs)ms 超出 2s")
        XCTAssertFalse(app.staticTexts["正在准备首页…"].exists, "骨架必须消失（不允许永久「正在准备首页…」）")
        XCTAssertTrue(contains(app, "简历版本加载较慢").waitForExistence(timeout: 4), "简历分区未显示超时错误")
        XCTAssertTrue(app.buttons["重试"].firstMatch.waitForExistence(timeout: 3), "核心区超时错误缺少重试按钮")
        // 骨架移除后仍应看到可操作页面（主卡/Today/变体/方向/岗位），而不是空白。
        // 核心区并发请求在慢机器上可能比状态错误晚一两帧，统一用 wait 而不是瞬时 exists。
        XCTAssertTrue(mainKicker(app).waitForExistence(timeout: 3), "核心区失败时主卡 kicker 未渲染")
        XCTAssertTrue(element(app, "home.today.card").waitForExistence(timeout: 3), "核心区失败时 Today 卡未渲染")
        XCTAssertTrue(app.staticTexts["变体简历"].firstMatch.waitForExistence(timeout: 3), "核心区失败时变体卡未渲染")
        XCTAssertTrue(app.staticTexts["方向挖掘"].firstMatch.waitForExistence(timeout: 3), "核心区失败时方向卡未渲染")
        XCTAssertTrue(element(app, "home.jobs.card").waitForExistence(timeout: 6), "岗位卡未出现")
        XCTAssertTrue(element(app, "home.jobs.search").waitForExistence(timeout: 2), "岗位卡搜索条缺失")
        XCTAssertTrue(element(app, "home.industry.ticker").waitForExistence(timeout: 6), "行业动态条未出现")

        snap(app, "v71-home-load-core-hang")
    }

    // MARK: - 正常路径回归（final7 新首页结构）

    func testNormalHomeDataAndOrderPreserved() {
        let (app, startedAt) = launchHome(base: normalBase)
        let mainTitle = app.staticTexts["home.main.title"]
        XCTAssertTrue(mainTitle.waitForExistence(timeout: 5),
                      "正常路径主卡标题未出现：\(app.debugDescription)")
        XCTAssertEqual(mainTitle.label, "主简历", "主卡标题数据缺失")
        NSLog("PP_UI_TEST normal_core_visible_ms=\(Int(Date().timeIntervalSince(startedAt) * 1000))")

        XCTAssertTrue(mainKicker(app).exists, "主卡 5-seat panel kicker 缺失")
        XCTAssertTrue(element(app, "home.today.card").exists, "Today 卡缺失")
        XCTAssertTrue(contains(app, "今天").exists, "Today 标题缺失")
        XCTAssertTrue(element(app, "home.jobs.card").exists, "岗位卡缺失")
        XCTAssertTrue(element(app, "home.jobs.search").exists, "岗位卡搜索条缺失")
        XCTAssertTrue(element(app, "home.industry.ticker").waitForExistence(timeout: 6), "行业动态条缺失")
        XCTAssertTrue(app.buttons["home.invite.line"].exists, "邀请码入口缺失")
        XCTAssertTrue(app.staticTexts["变体简历"].firstMatch.exists)
        XCTAssertTrue(app.staticTexts["方向挖掘"].firstMatch.exists)
        XCTAssertTrue(anyContains(app, "Reddit").waitForExistence(timeout: 8), "岗位预览数据缺失")
        XCTAssertFalse(contains(app, "加载失败").exists, "正常路径出现分区错误")
        XCTAssertFalse(app.staticTexts["正在准备首页…"].exists)

        snap(app, "v71-home-load-normal")
    }

    func testFreeAccountEmptyHomeCopyPreserved() {
        let (app, _) = launchHome(base: normalBase, deviceID: "deepseek-test")
        XCTAssertTrue(contains(app, "先做一次主简历评审").waitForExistence(timeout: 8),
                      "免费账号空态主卡缺失：\(app.debugDescription)")
        let startCTA = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "开始评审")).firstMatch
        XCTAssertTrue(startCTA.waitForExistence(timeout: 8),
                      "免费账号主 CTA 文案变化：\(app.debugDescription)")
        let freeCopy = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "首场免费")).firstMatch
        XCTAssertTrue(freeCopy.waitForExistence(timeout: 3), "免费首场文案缺失")
        XCTAssertTrue(app.buttons["home.invite.line"].exists, "邀请码入口缺失")
        XCTAssertTrue(element(app, "home.today.card").exists, "Today 卡缺失")
        XCTAssertFalse(contains(app, "加载失败").exists)
    }
}
