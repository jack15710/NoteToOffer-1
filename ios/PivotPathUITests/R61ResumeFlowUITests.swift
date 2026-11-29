// R61ResumeFlowUITests.swift — 用真实简历在模拟器里走完整链路（挖掘方向 → 评审 → 生成 → 导出 PDF）。
import XCTest
import UIKit

final class R61ResumeFlowUITests: XCTestCase {
    private let base = "http://127.0.0.1:18082"

    // 用户提供的英文简历（/Users/hejie/Documents/NewWorld/英文简历.txt）
    private let resume = """
Shovon Halder
Kolkata, West Bengal, India
+91-9800567487 — shovonhalder00@gmail.com
LinkedIn - https://www.linkedin.com/in/shovon-halder-5ab775266
Github - https://github.com/Shovon004 — Portfolio - https://www.shovon.tech

PROFILE SUMMARY
Final-year Computer Science Engineering student skilled in Java, Python, Spring Boot, Node.js, REST APIs, SQL, and AI/LLM integration. Experienced in building full-stack applications, microservices, AI-powered platforms. Strong problem-solving skills with 500+ DSA problems solved and hands-on experience through software projects, internships, and hackathons.

EDUCATION
B.Tech in Computer Science and Engineering, Adamas University, 2027, 8.2 CGPA
Higher Secondary (WBCHSE), Chakdaha Ramlal Academy, 2022, 87%

EXPERIENCE
Software Development Intern — Roy Infosoft Private Limited, Kolkata, March 2026
Worked with the Software Development Group on web application projects during a one-month internship.
Worked on application development, API integration, database operations, testing, and debugging as part of project development.
Used Git, Slack, Jira and development tools to manage code and work with the development team.

PROJECTS
Adhyayan AI — Live Link-https://adhyayan-ai.vercel.app
Developed an AI-powered learning platform that converts syllabus PDFs into mind maps, flashcards, quizzes, and podcasts.
Integrated Gemini API for AI-generated educational content and ElevenLabs API for automated text-to-speech generation.
Microservice Quiz Application — GitHub-https://github.com/Shovon004/micro
Designed a distributed quiz application using Spring Boot microservices architecture.
Implemented service discovery and inter-service communication using Eureka Server and OpenFeign.
"""

    private func launch(_ extra: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_LANGUAGE"] = "en"
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = "r61-std-1"
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        for (k, v) in extra { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    private func snap(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func byID(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    /// 清空输入框后粘贴整份简历（逐字打字太长）。
    private func fillResume(_ app: XCUIApplication) {
        UIPasteboard.general.string = resume
        let view = app.textViews.firstMatch
        XCTAssertTrue(view.waitForExistence(timeout: 60), String(app.debugDescription.prefix(2500)))
        view.tap()
        view.typeKey("a", modifierFlags: .command)
        view.typeText(XCUIKeyboardKey.delete.rawValue)
        view.press(forDuration: 1.2)
        let paste = app.menuItems["Paste"].firstMatch
        if paste.waitForExistence(timeout: 8) { paste.tap() } else { app.typeText(resume) }
        sleep(1)
        dismissKeyboard(app)
    }

    /// 收起键盘（输入页右上角 Done）。
    private func dismissKeyboard(_ app: XCUIApplication) {
        let done = byID(app, "v71.keyboard.done")
        if done.exists && done.isHittable { done.tap(); return }
        let doneText = app.buttons["Done"].firstMatch
        if doneText.exists && doneText.isHittable { doneText.tap(); return }
        app.swipeDown()
    }

    /// 语言下拉切到 English（残留草稿可能把语言带成中文）。
    private func forceEnglish(_ app: XCUIApplication) {
        let mode = byID(app, "v71.input.mode")
        guard mode.waitForExistence(timeout: 20) else { return }
        if mode.label.contains("English") { return }
        mode.tap()
        let en = app.buttons["English"].firstMatch
        if en.waitForExistence(timeout: 8) { en.tap() }
        sleep(1)
    }

    /// 第一步：把这份简历喂进评审（产生快照/版本），供后续方向挖掘与评审复用。
    func testA_ParseResumeThenMineDirections() throws {
        let app = launch(["PP_V71_INPUT": "1", "PP_V71_FORCE_INPUT": "1"])
        let label = app.staticTexts["Resume text (paste)"].firstMatch
        XCTAssertTrue(label.waitForExistence(timeout: 120), String(app.debugDescription.prefix(2500)))
        fillResume(app)
        forceEnglish(app)
        snap(app, "r61-e2e-01-resume-pasted")

        // 目标岗位（解析前必填）：先写一个中性占位，真正评审用挖掘出来的方向
        dismissKeyboard(app)
        for _ in 0..<6 where !(app.staticTexts["Target role *"].firstMatch.isHittable) { app.swipeUp() }
        let roleLabel = app.staticTexts["Target role *"].firstMatch
        XCTAssertTrue(roleLabel.waitForExistence(timeout: 20), String(app.debugDescription.prefix(2500)))
        let roleField = app.textViews.element(boundBy: 1)
        if roleField.exists {
            roleField.tap()                                  // 先聚焦，否则 typeText 报无键盘焦点
            roleField.typeText("Software Engineer")
        } else {
            roleLabel.tap()
            app.typeText("Software Engineer")
        }
        sleep(1)
        dismissKeyboard(app)

        let parse = app.buttons["Continue to parse"].firstMatch
        XCTAssertTrue(parse.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertTrue(parse.isEnabled, "解析按钮仍禁用：简历/岗位没填进去")
        parse.tap()
        XCTAssertTrue(app.staticTexts["Check the parsed modules"].firstMatch.waitForExistence(timeout: 180),
                      String(app.debugDescription.prefix(2500)))
        snap(app, "r61-e2e-02-parsed")

        print("PARSE_OK")
    }

    /// 第二步：我的 → Re-scan → 方向挖掘（服务端用最新简历），抓第一张方向卡。
    func testB_MineDirections() throws {
        let app = launch(["PP_TAB": "me"])
        let rescan = app.buttons["Re-scan"].firstMatch
        XCTAssertTrue(rescan.waitForExistence(timeout: 120), String(app.debugDescription.prefix(2500)))
        rescan.tap()
        sleep(4)
        snap(app, "r61-e2e-03-discovery-intro")
        print("=== DISCOVERY INTRO TREE ===")
        print(String(app.debugDescription.prefix(5000)))

        // 前瞻按钮（开始对话）
        let startChat = app.buttons["Start chatting"].firstMatch
        XCTAssertTrue(startChat.waitForExistence(timeout: 60), String(app.debugDescription.prefix(3000)))
        startChat.tap()
        sleep(5)
        sleep(6)
        snap(app, "r61-e2e-04-discovery-after-start")
        print("=== AFTER START CHAT TREE ===")
        print(String(app.debugDescription.prefix(5000)))
        // 等方向卡出现（LLM 生成，最多 4 分钟）
        let card = app.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] %@", "engineer")).firstMatch
        _ = card.waitForExistence(timeout: 240)
        sleep(2)
        snap(app, "r61-e2e-05-discovery-directions")
        print("=== DIRECTIONS TREE ===")
        print(String(app.debugDescription.prefix(7000)))
    }

    func testE1_FillPersonalInfo() throws {
        let app = launch(["PP_V71_INPUT": "1", "PP_V71_FORCE_INPUT": "1"])
        XCTAssertTrue(app.staticTexts["Resume text (paste)"].firstMatch.waitForExistence(timeout: 180),
                      String(app.debugDescription.prefix(2500)))
        let email = byID(app, "v71.info.email")
        for _ in 0..<12 where !(email.exists && email.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(email.waitForExistence(timeout: 60), String(app.debugDescription.prefix(3000)))

        func fill(_ id: String, _ text: String) {
            let f = byID(app, id)
            guard f.exists else { return }
            f.tap()
            f.typeText(text)
        }
        fill("v71.info.email", "shovonhalder00@gmail.com")
        fill("v71.info.phone", "+91-9800567487")
        fill("v71.info.linkedin", "linkedin.com/in/shovon-halder-5ab775266")
        fill("v71.info.github", "github.com/Shovon004")
        dismissKeyboard(app)

        let save = byID(app, "v71.info.save")
        for _ in 0..<8 where !(save.exists && save.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(save.waitForExistence(timeout: 30), String(app.debugDescription.prefix(3000)))
        save.tap()
        sleep(3)
        snap(app, "r61-e2e-21-personal-info")
    }

    /// 从**已完成的评审**重新确认并生成（新 submission → 新 P2，用刚补好的 profile），再导出 PDF。
    func testE2_RegenerateAndExportPDF() throws {
        let reviewID = ProcessInfo.processInfo.environment["R61_REVIEW_ID"] ?? "rv_6e5c7d184b6007f2"
        let app = launch(["PP_V71_REVIEW_ID": reviewID])
        let seats = app.staticTexts["Roundtable opinions"].firstMatch
        let report = app.staticTexts["Review report"].firstMatch
        XCTAssertTrue(seats.waitForExistence(timeout: 300) || report.waitForExistence(timeout: 60),
                      String(app.debugDescription.prefix(3000)))
        if seats.exists {
            let toReport = byID(app, "v71.seats.toReport")
            for _ in 0..<40 where !(toReport.exists && toReport.isHittable) { app.swipeUp() }
            if toReport.exists { toReport.tap() }
            _ = report.waitForExistence(timeout: 120)
        }
        let startEdit = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Start editing")).firstMatch
        for _ in 0..<40 where !(startEdit.exists && startEdit.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(startEdit.waitForExistence(timeout: 90), String(app.debugDescription.prefix(3000)))
        startEdit.tap()
        sleep(3)

        let confirm = app.buttons["Confirm modifications and select template"].firstMatch
        for _ in 0..<25 where !(confirm.exists && confirm.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(confirm.waitForExistence(timeout: 90), "确认按钮缺失\n" + String(app.debugDescription.prefix(3000)))
        confirm.tap()
        sleep(3)
        snap(app, "r61-e2e-22-confirm")

        let toTemplates = app.buttons["Continue to templates"].firstMatch
        for _ in 0..<20 where !(toTemplates.exists && toTemplates.isHittable) { app.swipeUp(velocity: .slow) }
        if toTemplates.exists { toTemplates.tap(); sleep(3) }

        let gen = app.buttons["Confirm & generate"].firstMatch
        for _ in 0..<20 where !(gen.exists && gen.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(gen.waitForExistence(timeout: 90), "模板页缺生成按钮\n" + String(app.debugDescription.prefix(3000)))
        gen.tap()
        let alertContinue = app.alerts.buttons["Continue"].firstMatch
        if alertContinue.waitForExistence(timeout: 10) { alertContinue.tap() }

        let exportPDF = app.buttons.matching(NSPredicate(format: "label == %@", "Export PDF")).firstMatch
        for _ in 0..<60 where !(exportPDF.exists && exportPDF.isHittable) {
            sleep(3)
            app.swipeUp(velocity: .slow)
        }
        XCTAssertTrue(exportPDF.waitForExistence(timeout: 600), "结果页没有导出面板\n" + String(app.debugDescription.prefix(3000)))
        exportPDF.tap()
        let done = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", ".pdf")).firstMatch
        XCTAssertTrue(done.waitForExistence(timeout: 300), "PDF 未生成\n" + String(app.debugDescription.prefix(3000)))
        snap(app, "r61-e2e-23-pdf-generated")
        print("PDF_STEP_DONE")
        sleep(150)
    }

    // MARK: - r61：联系方式自动回填 → 最终 PDF 闭环

    /// 截图同时写进 xcresult 附件和 runner 沙盒 tmp（便于从宿主机直接拷出 PNG）。
    private func shot(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        let png = XCUIScreen.main.screenshot().pngRepresentation
        let dir = FileManager.default.temporaryDirectory
        let url = dir.appendingPathComponent(name + ".png")
        try? png.write(to: url)
        print("SHOT_PATH=\(url.path)")
    }

    /// 向上滚动直到元素可点（找不到就返回 false，交给断言打印树）。
    @discardableResult
    private func scrollUntil(_ app: XCUIApplication, _ el: XCUIElement,
                             _ tries: Int = 40, slow: Bool = true) -> Bool {
        if el.exists && el.isHittable { return true }
        for _ in 0..<tries {
            if slow { app.swipeUp(velocity: .slow) } else { app.swipeUp() }
            if el.exists && el.isHittable { return true }
        }
        return el.exists && el.isHittable
    }

    /// 完整链路：粘贴简历 → 解析（复用快照也要回填）→ 评审 → 五席 → 报告 → 确认 → 模板
    /// → 生成 → 结果页导出 PDF，最后 sleep 留窗口把 PDF 从容器拷出。
    func testF_ContactsAutoFillIntoPDF() throws {
        let app = launch(["PP_V71_INPUT": "1", "PP_V71_FORCE_INPUT": "1"])
        XCTAssertTrue(app.staticTexts["Resume text (paste)"].firstMatch.waitForExistence(timeout: 120),
                      String(app.debugDescription.prefix(2500)))
        fillResume(app)
        forceEnglish(app)
        sleep(1)
        dismissKeyboard(app)

        // 目标岗位（解析必填）
        for _ in 0..<8 where !(app.staticTexts["Target role *"].firstMatch.isHittable) { app.swipeUp() }
        XCTAssertTrue(app.staticTexts["Target role *"].firstMatch.waitForExistence(timeout: 20),
                      String(app.debugDescription.prefix(2500)))
        let roleField = app.textViews.element(boundBy: 1)
        if roleField.exists {
            roleField.tap()
            roleField.typeText("Software Engineer")
        }
        sleep(1)
        dismissKeyboard(app)

        let parse = app.buttons["Continue to parse"].firstMatch
        XCTAssertTrue(parse.waitForExistence(timeout: 30), String(app.debugDescription.prefix(2500)))
        XCTAssertTrue(parse.isEnabled, "解析按钮禁用：简历/岗位没填进去")
        parse.tap()
        XCTAssertTrue(app.staticTexts["Check the parsed modules"].firstMatch.waitForExistence(timeout: 180),
                      String(app.debugDescription.prefix(3000)))
        sleep(2)
        shot(app, "r61-autofill-01-parse")
        print("PARSE_OK")

        // 开始评审
        let start = app.buttons["Start review"].firstMatch
        XCTAssertTrue(scrollUntil(app, start, 60), "找不到 Start review\n" + String(app.debugDescription.prefix(3000)))
        start.tap()

        // 相似确认（复用同一份简历再评时会弹「Review again (uses 1 credit)」）
        let again = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Review again")).firstMatch
        for _ in 0..<30 {
            if again.exists && again.isHittable { again.tap(); print("SIMILAR_CONFIRMED"); break }
            if app.staticTexts["Five reviewers are reading"].firstMatch.exists { break }
            if app.staticTexts["Roundtable opinions"].firstMatch.exists { break }
            sleep(1)
        }
        print("REVIEW_STARTED")

        // 五席（P1 真实模型调用，最多 10 分钟）
        let seats = app.staticTexts["Roundtable opinions"].firstMatch
        let report = app.staticTexts["Review report"].firstMatch
        XCTAssertTrue(seats.waitForExistence(timeout: 600) || report.waitForExistence(timeout: 120),
                      "评审未完成\n" + String(app.debugDescription.prefix(4000)))
        if seats.exists {
            sleep(8)
            let expand = byID(app, "v71.seats.expandAll")
            if expand.exists && expand.isHittable { expand.tap(); sleep(2) }
            shot(app, "r61-autofill-02-seats")
            let toReport = byID(app, "v71.seats.toReport")
            XCTAssertTrue(scrollUntil(app, toReport, 60), "找不到 v71.seats.toReport\n" + String(app.debugDescription.prefix(4000)))
            toReport.tap()
            XCTAssertTrue(app.staticTexts["Review report"].firstMatch.waitForExistence(timeout: 120),
                          "没进报告页\n" + String(app.debugDescription.prefix(4000)))
        } else {
            print("WARN: no seats step, went straight to report")
        }
        sleep(2)
        shot(app, "r61-autofill-03-report")

        // 报告底部 → 确认
        let startEdit = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Start editing")).firstMatch
        XCTAssertTrue(scrollUntil(app, startEdit, 80), "报告页没有 Start editing\n" + String(app.debugDescription.prefix(4000)))
        startEdit.tap()
        sleep(3)

        // 确认页：把所有 ready 改动都勾上，再提交
        let selectAll = app.buttons["Select all ready-to-apply edits"].firstMatch
        if scrollUntil(app, selectAll, 15) { selectAll.tap(); sleep(1) }
        let confirm = app.buttons["Confirm modifications and select template"].firstMatch
        XCTAssertTrue(scrollUntil(app, confirm, 40), "确认按钮缺失\n" + String(app.debugDescription.prefix(4000)))
        sleep(1)
        XCTAssertTrue(confirm.isEnabled, "确认按钮禁用：" + String(app.debugDescription.prefix(4000)))
        confirm.tap()

        // 模板页
        let gen = app.buttons["Confirm & generate"].firstMatch
        if !gen.waitForExistence(timeout: 90) {
            print("CONFIRM_DID_NOT_ADVANCE_TREE")
            print(String(app.debugDescription.prefix(8000)))
        }
        XCTAssertTrue(gen.waitForExistence(timeout: 30), "确认后未进入模板页\n" + String(app.debugDescription.prefix(4000)))
        sleep(2)
        shot(app, "r61-autofill-04-template")
        XCTAssertTrue(scrollUntil(app, gen, 30), "模板页生成按钮不可点\n" + String(app.debugDescription.prefix(3000)))
        gen.tap()
        let alertContinue = app.alerts.buttons["Continue"].firstMatch
        if alertContinue.waitForExistence(timeout: 10) { alertContinue.tap() }
        print("GENERATE_STARTED")

        // 结果页：P2 真实模型调用
        let generated = byID(app, "v71.result.generated")
        XCTAssertTrue(generated.waitForExistence(timeout: 600), "P2 未完成\n" + String(app.debugDescription.prefix(4000)))
        let exportPDF = app.buttons.matching(NSPredicate(format: "label == %@", "Export PDF")).firstMatch
        var exportVisible = false
        for _ in 0..<90 {
            if exportPDF.exists && exportPDF.isHittable { exportVisible = true; break }
            sleep(2)
            app.swipeUp(velocity: .slow)
        }
        XCTAssertTrue(exportVisible, "结果页没有导出面板\n" + String(app.debugDescription.prefix(4000)))
        sleep(1)
        shot(app, "r61-autofill-05-result-export")
        exportPDF.tap()
        let pdfText = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", ".pdf")).firstMatch
        XCTAssertTrue(pdfText.waitForExistence(timeout: 300), "PDF 未生成\n" + String(app.debugDescription.prefix(4000)))
        sleep(1)
        shot(app, "r61-autofill-06-exported")
        print("PDF_LABEL=\(pdfText.label)")
        print("PDF_STEP_DONE")
        sleep(150)
    }
}
