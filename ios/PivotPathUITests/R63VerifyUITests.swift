// R63VerifyUITests.swift — r63 三处改动的模拟器复验：
//   A. brag digest 勾选 → Save as direction version → 评审输入页导入 context（追加 + 分隔行）
//   B. 个人信息卡只改 Email → 保存后其它字段不变
//   C. 英文简历 → S51 方向卡为英文
//
// 运行前：127.0.0.1:18082 = r63 源码构建的隔离测试服（/tmp/pp-r61/data，DeepSeek 真实调用）。
import XCTest
import UIKit

final class R63VerifyUITests: XCTestCase {
    private let base = "http://127.0.0.1:18082"

    // 与 R61ResumeFlowUITests 相同的 Shovon 英文简历（B 用真实解析进个人信息卡）。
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

    // MARK: - helpers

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

    private func shot(_ app: XCUIApplication, _ name: String) {
        let a = XCTAttachment(screenshot: app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        let png = XCUIScreen.main.screenshot().pngRepresentation
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(name + ".png")
        try? png.write(to: url)
        print("SHOT_PATH=\(url.path)")
    }

    private func byID(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    private func prefix(_ app: XCUIApplication, _ p: String) -> XCUIElementQuery {
        app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", p))
    }

    private func textValue(_ el: XCUIElement) -> String {
        (el.value as? String) ?? ""
    }

    // MARK: - B2 查库断言用：直接读账号 profile 行
    // UI 测试进程不能直接读宿主机的 sqlite 文件，这里走服务端 GET /api/resume/profile
    // （服务端读的就是 resume_profiles 同一行），用于保存前后逐字段对比。

    private func syncJSON(_ request: URLRequest) -> [String: Any]? {
        let sem = DispatchSemaphore(value: 0)
        var result: [String: Any]?
        URLSession.shared.dataTask(with: request) { data, _, _ in
            if let data,
               let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
                result = obj
            }
            sem.signal()
        }.resume()
        _ = sem.wait(timeout: .now() + 20)
        return result
    }

    /// 设备号直连拿账号 token（只在本进程内使用，不打印）。
    private func apiToken() -> String? {
        guard let url = URL(string: base + "/api/auth/device") else { return nil }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try? JSONSerialization.data(withJSONObject: ["device_id": "r61-std-1", "device": "ios"])
        guard let r = syncJSON(req),
              let data = r["data"] as? [String: Any],
              let tokens = data["tokens"] as? [String: Any] else { return nil }
        return tokens["access_token"] as? String
    }

    /// 账号 profile 当前行（服务端 GET 读 resume_profiles）。
    private func profileRow(_ token: String) -> [String: Any] {
        guard let url = URL(string: base + "/api/resume/profile") else { return [:] }
        var req = URLRequest(url: url)
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        guard let r = syncJSON(req) else { return [:] }
        return (r["data"] as? [String: Any]) ?? [:]
    }

    private func prettyJSON(_ obj: Any) -> String {
        guard let d = try? JSONSerialization.data(withJSONObject: obj,
                                                  options: [.prettyPrinted, .sortedKeys]) else {
            return "\(obj)"
        }
        return String(data: d, encoding: .utf8) ?? "\(obj)"
    }

    private func linkURLs(_ p: [String: Any]) -> [String] {
        ((p["links"] as? [[String: Any]]) ?? []).compactMap { $0["url"] as? String }
    }

    /// contacts 按库内顺序展开成 ["type","value"]，用于逐条比对（含顺序）。
    private func contactPairs(_ p: [String: Any]) -> [[String]] {
        ((p["contacts"] as? [[String: Any]]) ?? []).map {
            [((($0["type"] as? String) ?? "").lowercased()), (($0["value"] as? String) ?? "")]
        }
    }

    private func locationContact(_ p: [String: Any]) -> String {
        let contacts = (p["contacts"] as? [[String: Any]]) ?? []
        return contacts.first { (($0["type"] as? String) ?? "").lowercased() == "location" }
            .flatMap { $0["value"] as? String } ?? ""
    }

    @discardableResult
    private func scrollUntil(_ app: XCUIApplication, _ el: XCUIElement,
                             _ tries: Int = 40) -> Bool {
        if el.exists && el.isHittable { return true }
        for _ in 0..<tries {
            app.swipeUp(velocity: .slow)
            if el.exists && el.isHittable { return true }
        }
        return el.exists && el.isHittable
    }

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

    private func dismissKeyboard(_ app: XCUIApplication) {
        let done = byID(app, "v71.keyboard.done")
        if done.exists && done.isHittable { done.tap(); return }
        let doneText = app.buttons["Done"].firstMatch
        if doneText.exists && doneText.isHittable { doneText.tap(); return }
        app.swipeDown()
    }

    private func forceEnglish(_ app: XCUIApplication) {
        let mode = byID(app, "v71.input.mode")
        guard mode.waitForExistence(timeout: 20) else { return }
        if mode.label.contains("English") { return }
        mode.tap()
        let en = app.buttons["English"].firstMatch
        if en.waitForExistence(timeout: 8) { en.tap() }
        sleep(1)
    }

    /// 底部「Selected N/15」里的 N（-1 = 还没渲染）。
    private func selectedCount(_ app: XCUIApplication) -> Int {
        let label = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Selected ")).firstMatch
        guard label.exists else { return -1 }
        let parts = label.label.split(separator: " ")
        guard let last = parts.last else { return -1 }
        return Int(last.split(separator: "/").first.map(String.init) ?? "") ?? -1
    }

    // MARK: - A. digest → 方向版本 → 评审 context

    func testA_BragDigestSavedVersionAndReviewImport() throws {
        var app = launch(["PP_BRAG_DIGEST": "1"])
        XCTAssertTrue(app.navigationBars["Organize into resume"].waitForExistence(timeout: 120),
                      String(app.debugDescription.prefix(3000)))
        let rows = prefix(app, "bragdigest.row.")
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 120), String(app.debugDescription.prefix(3000)))
        print("DIGEST_ROWS=\(rows.count)")
        rows.element(boundBy: 0).tap()

        let hint = app.staticTexts["Select up to 15 notes to merge into a review."].firstMatch
        XCTAssertTrue(hint.waitForExistence(timeout: 90), String(app.debugDescription.prefix(3000)))
        let notes = prefix(app, "bragdigest.note.")
        XCTAssertTrue(notes.firstMatch.waitForExistence(timeout: 60), String(app.debugDescription.prefix(3000)))
        print("NOTE_COUNT=\(notes.count)")

        // 选 5 条（≤15；避开底部安全区）
        var tapped = Set<String>()
        var sweeps = 0
        while selectedCount(app) < 5 && sweeps < 12 {
            sweeps += 1
            let cards = prefix(app, "bragdigest.note.")
            let n = cards.count
            for i in 0..<n {
                let c = cards.element(boundBy: i)
                guard c.exists, c.isHittable else { continue }
                let f = c.frame
                guard f.maxY < app.frame.height - 230, f.minY > 110 else { continue }
                let cid = c.identifier
                guard !cid.isEmpty, !tapped.contains(cid) else { continue }
                c.tap()
                tapped.insert(cid)
                if selectedCount(app) >= 5 { break }
            }
            if selectedCount(app) >= 5 { break }
            app.swipeUp(velocity: .slow)
        }
        XCTAssertEqual(selectedCount(app), 5, "没有选中 5 条\n" + String(app.debugDescription.prefix(4000)))

        let dirField = byID(app, "bragdigest.direction")
        XCTAssertTrue(dirField.waitForExistence(timeout: 30), String(app.debugDescription.prefix(3000)))
        let defaultDir = textValue(dirField)
        print("DEFAULT_DIRECTION=\(defaultDir)")
        XCTAssertFalse(defaultDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                       "方向默认值没有从 digest 带出")

        let save = byID(app, "bragdigest.saveversion")
        XCTAssertTrue(save.exists, "保存按钮不存在\n" + String(app.debugDescription.prefix(3000)))
        XCTAssertTrue(save.isEnabled, "保存按钮禁用（selected=\(selectedCount(app))）")
        save.tap()
        let saved = byID(app, "bragdigest.savedversion")
        XCTAssertTrue(saved.waitForExistence(timeout: 60), "没有保存成功提示\n" + String(app.debugDescription.prefix(4000)))
        print("SAVE_NOTE=\(saved.label)")
        sleep(1)
        shot(app, "r63-A1-save-version")

        // 重开评审输入页 → 导入卡片
        app.terminate()
        app = launch(["PP_V71_INPUT": "1", "PP_V71_FORCE_INPUT": "1"])
        XCTAssertTrue(app.staticTexts["Resume text (paste)"].firstMatch.waitForExistence(timeout: 120),
                      String(app.debugDescription.prefix(3000)))
        let cardTitle = app.staticTexts["Import saved brag materials"].firstMatch
        for _ in 0..<14 where !(cardTitle.exists && cardTitle.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(cardTitle.waitForExistence(timeout: 30), "导入卡片没出现\n" + String(app.debugDescription.prefix(4000)))

        let importBtn = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "v71.input.bragimport.")).firstMatch
        XCTAssertTrue(importBtn.waitForExistence(timeout: 30), "没有可导入的素材按钮\n" + String(app.debugDescription.prefix(4000)))
        importBtn.tap()
        let note = byID(app, "v71.input.bragimport.note")
        XCTAssertTrue(note.waitForExistence(timeout: 30), "没有导入提示\n" + String(app.debugDescription.prefix(4000)))
        sleep(1)
        let ctx = app.textViews.element(boundBy: 4)
        let ctx1 = textValue(ctx)
        print("CONTEXT_AFTER_FIRST_LEN=\(ctx1.count)")
        XCTAssertTrue(ctx1.contains("Selected brag materials"), "context 没有素材全文\n\(ctx1.prefix(600))")
        XCTAssertTrue(ctx1.lowercased().contains("backend engineering"), "context 没有方向\n\(ctx1.prefix(300))")
        shot(app, "r63-A2-import-context")

        // 再点一次：追加 + 分隔行，旧内容保留
        importBtn.tap()
        sleep(1)
        let ctx2 = textValue(ctx)
        let sep = "--- Imported from saved brag materials ---"
        print("CONTEXT_AFTER_SECOND_LEN=\(ctx2.count)")
        XCTAssertTrue(ctx2.contains(sep), "第二次导入没有分隔行\n\(ctx2.prefix(600))")
        XCTAssertTrue(ctx2.count > ctx1.count, "第二次导入没追加（\(ctx1.count) → \(ctx2.count)）")
        XCTAssertTrue(ctx2.hasPrefix(ctx1), "第二次导入覆盖了旧内容")
        shot(app, "r63-A3-import-append")
        print("A_DONE")
    }

    // MARK: - B. 个人信息卡只改 Email

    func testB_ProfileEmailOnlyPatch() throws {
        let app = launch(["PP_V71_INPUT": "1", "PP_V71_FORCE_INPUT": "1"])
        XCTAssertTrue(app.staticTexts["Resume text (paste)"].firstMatch.waitForExistence(timeout: 120),
                      String(app.debugDescription.prefix(3000)))
        fillResume(app)
        forceEnglish(app)
        sleep(1)
        dismissKeyboard(app)

        for _ in 0..<8 where !(app.staticTexts["Target role *"].firstMatch.isHittable) { app.swipeUp() }
        let roleField = app.textViews.element(boundBy: 1)
        XCTAssertTrue(roleField.waitForExistence(timeout: 20), String(app.debugDescription.prefix(2500)))
        roleField.tap()
        roleField.typeText("Software Engineer")
        sleep(1)
        dismissKeyboard(app)

        let parse = app.buttons["Continue to parse"].firstMatch
        XCTAssertTrue(scrollUntil(app, parse, 25), "找不到 Continue to parse\n" + String(app.debugDescription.prefix(3000)))
        parse.tap()
        XCTAssertTrue(app.staticTexts["Check the parsed modules"].firstMatch.waitForExistence(timeout: 180),
                      String(app.debugDescription.prefix(3000)))

        let email = byID(app, "v71.info.email")
        for _ in 0..<15 where !(email.exists && email.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(email.waitForExistence(timeout: 60), "个人信息卡没出现\n" + String(app.debugDescription.prefix(4000)))
        let beforeEmail = textValue(email)
        let phone = byID(app, "v71.info.phone")
        let beforePhone = textValue(phone)
        let linkedin = byID(app, "v71.info.linkedin")
        let beforeLinkedIn = textValue(linkedin)
        print("BEFORE_EMAIL=\(beforeEmail) BEFORE_PHONE=\(beforePhone) BEFORE_LINKEDIN=\(beforeLinkedIn)")

        // 保存前读一次库（GET profile = resume_profiles 当前行）
        guard let token = apiToken() else {
            XCTFail("无法获取账号 token（/api/auth/device），B2 查库断言无法执行")
            return
        }
        let beforeProfile = profileRow(token)
        let beforeJSON = prettyJSON(beforeProfile)
        print("B2_BEFORE_JSON=\(beforeJSON)")
        XCTAssertFalse(beforeProfile.isEmpty, "BEFORE profile 为空，无法做前后对比")

        // 前置自检（失败说明测试数据没按约定预置，结果不可信）
        let beforeLinks = linkURLs(beforeProfile)
        let beforeContacts = contactPairs(beforeProfile)
        XCTAssertEqual(beforeLinks.count, 4, "前置不满足：BEFORE links 应为 4 条\n\(beforeJSON)")
        for u in ["https://github.com/Shovon004/micro",
                  "https://github.com/Shovon004",
                  "https://www.linkedin.com/in/shovon-halder-5ab775266",
                  "https://adhyayan-ai.vercel.app"] {
            XCTAssertTrue(beforeLinks.contains(u), "前置不满足：BEFORE links 缺 \(u)\n\(beforeJSON)")
        }
        XCTAssertEqual(beforeProfile["location"] as? String ?? "", "Kolkata, West Bengal, India",
                       "前置不满足：BEFORE location\n\(beforeJSON)")
        XCTAssertEqual(beforeContacts.count, 3, "前置不满足：BEFORE contacts 应为 3 条\n\(beforeJSON)")
        XCTAssertEqual(beforeProfile["headline_override"] as? String ?? "", "Backend Engineer (QA)",
                       "前置不满足：BEFORE headline_override\n\(beforeJSON)")
        XCTAssertEqual(beforeProfile["work_authorization"] as? String ?? "", "f1_opt",
                       "前置不满足：BEFORE work_authorization\n\(beforeJSON)")

        email.tap()
        email.typeKey("a", modifierFlags: .command)
        email.typeText(XCUIKeyboardKey.delete.rawValue)
        email.typeText("r63.mergepatch@example.com")
        dismissKeyboard(app)

        let save = byID(app, "v71.info.save")
        for _ in 0..<12 where !(save.exists && save.isHittable) { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(save.waitForExistence(timeout: 30), "保存按钮没出现\n" + String(app.debugDescription.prefix(4000)))
        save.tap()
        let saved = app.staticTexts["Saved"].firstMatch
        XCTAssertTrue(saved.waitForExistence(timeout: 60), "没有 Saved 提示\n" + String(app.debugDescription.prefix(4000)))
        sleep(1)

        let afterEmail = textValue(byID(app, "v71.info.email"))
        let afterPhone = textValue(byID(app, "v71.info.phone"))
        let afterLinkedIn = textValue(byID(app, "v71.info.linkedin"))
        print("AFTER_EMAIL=\(afterEmail) AFTER_PHONE=\(afterPhone) AFTER_LINKEDIN=\(afterLinkedIn)")
        XCTAssertEqual(afterEmail, "r63.mergepatch@example.com")
        XCTAssertEqual(afterPhone, beforePhone, "Phone 被改动了")
        XCTAssertEqual(afterLinkedIn, beforeLinkedIn, "LinkedIn 被改动了")
        shot(app, "r63-B1-profile-saved")
        print("B_UI_DONE")

        // ---- B2 查库断言：保存后逐字段对比 ----
        // 1 email 新值；2 links 4 条且 URL 不变；3 contacts 仅 email 更新、顺序/其它内容不变；
        // 4 location 精确等于 Kolkata, West Bengal, India；5 name/headline_override/work_authorization 不变。
        // 任一不符都打印 BEFORE/AFTER 全字段。
        let afterProfile = profileRow(token)
        let afterJSON = prettyJSON(afterProfile)
        print("B2_AFTER_JSON=\(afterJSON)")
        let ctx = "BEFORE:\n\(beforeJSON)\nAFTER:\n\(afterJSON)"

        XCTAssertEqual(afterProfile["email"] as? String ?? "", "r63.mergepatch@example.com",
                       "DB email 未更新\n\(ctx)")
        XCTAssertEqual(afterProfile["phone"] as? String ?? "", beforeProfile["phone"] as? String ?? "",
                       "DB phone 被改动\n\(ctx)")

        let afterLinks = linkURLs(afterProfile)
        XCTAssertEqual(afterLinks.count, 4, "DB links 条数应为 4，实际 \(afterLinks.count)\n\(ctx)")
        XCTAssertEqual(afterLinks.count, beforeLinks.count,
                       "DB links 条数变化 \(beforeLinks.count) → \(afterLinks.count)\n\(ctx)")
        for u in ["https://github.com/Shovon004/micro",
                  "https://github.com/Shovon004",
                  "https://www.linkedin.com/in/shovon-halder-5ab775266",
                  "https://adhyayan-ai.vercel.app"] {
            XCTAssertTrue(afterLinks.contains(u),
                          "DB links 缺 \(u)\nBEFORE_URLS=\(beforeLinks.sorted())\nAFTER_URLS=\(afterLinks.sorted())\n\(ctx)")
        }
        XCTAssertEqual(Set(afterLinks), Set(beforeLinks),
                       "DB links URL 变化（丢/换）\nBEFORE_URLS=\(beforeLinks.sorted())\nAFTER_URLS=\(afterLinks.sorted())\n\(ctx)")

        let afterContacts = contactPairs(afterProfile)
        XCTAssertEqual(afterContacts.count, beforeContacts.count,
                       "DB contacts 条数变化 \(beforeContacts.count) → \(afterContacts.count)\n\(ctx)")
        if afterContacts.count == beforeContacts.count {
            for i in 0..<afterContacts.count {
                let b = beforeContacts[i]
                let a = afterContacts[i]
                if b[0] == "email" {
                    XCTAssertEqual(a[0], "email", "DB contacts[\(i)] 类型变化\n\(ctx)")
                    XCTAssertEqual(a[1], "r63.mergepatch@example.com", "DB contacts[\(i)] email 未更新\n\(ctx)")
                } else {
                    XCTAssertEqual(a, b, "DB contacts[\(i)] 顺序/内容变化\n\(ctx)")
                }
            }
        }
        XCTAssertEqual(afterProfile["location"] as? String ?? "", "Kolkata, West Bengal, India",
                       "DB location 列不等于 Kolkata, West Bengal, India\n\(ctx)")
        XCTAssertEqual(afterProfile["location"] as? String ?? "", beforeProfile["location"] as? String ?? "",
                       "DB location 列变化\n\(ctx)")
        XCTAssertEqual(afterProfile["name"] as? String ?? "", beforeProfile["name"] as? String ?? "",
                       "DB name 被改动\n\(ctx)")
        XCTAssertEqual(afterProfile["headline_override"] as? String ?? "",
                       beforeProfile["headline_override"] as? String ?? "",
                       "DB headline_override 被改动\n\(ctx)")
        XCTAssertEqual(afterProfile["work_authorization"] as? String ?? "",
                       beforeProfile["work_authorization"] as? String ?? "",
                       "DB work_authorization 被改动\n\(ctx)")
        print("B2_DB_ASSERT_DONE")
    }

    // MARK: - C. 英文简历 → 英文方向卡（S51_EN）

    func testC_EnglishDirectionCards() throws {
        let app = launch(["PP_TAB": "me"])
        let rescan = app.buttons["Re-scan"].firstMatch
        XCTAssertTrue(rescan.waitForExistence(timeout: 120), String(app.debugDescription.prefix(3000)))
        rescan.tap()
        sleep(3)
        let startChat = app.buttons["Start chatting"].firstMatch
        XCTAssertTrue(startChat.waitForExistence(timeout: 60), "没有 Start chatting\n" + String(app.debugDescription.prefix(4000)))
        startChat.tap()

        let intro = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@",
                                                          "These directions come from your resume")).firstMatch
        XCTAssertTrue(intro.waitForExistence(timeout: 180), "方向卡没出现\n" + String(app.debugDescription.prefix(5000)))
        sleep(2)

        var labels: [String] = []
        let total = min(app.staticTexts.count, 140)
        for i in 0..<total {
            let e = app.staticTexts.element(boundBy: i)
            if e.exists { labels.append(e.label) }
        }
        let cjk = labels.filter { $0.range(of: "\\p{Han}", options: .regularExpression) != nil }
        let pct = labels.filter { $0.hasSuffix("%") }
        print("C_STATIC_COUNT=\(labels.count) CJK_COUNT=\(cjk.count) PCT_COUNT=\(pct.count)")
        for l in labels.prefix(25) { print("C_TEXT: \(l.prefix(140))") }
        XCTAssertGreaterThanOrEqual(pct.count, 2, "方向卡数量不足（没有匹配度百分比）\n" + String(app.debugDescription.prefix(5000)))
        XCTAssertTrue(cjk.isEmpty, "英文界面出现中文方向卡文案：\(cjk.prefix(5))")
        shot(app, "r63-C1-english-directions")
        print("C_DONE")
    }
}
