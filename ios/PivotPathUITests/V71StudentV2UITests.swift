// V71StudentV2UITests.swift — v7.1 r38 学生评审 v2 全链路（确定性 stub + 真实 HTTP 编码）。
//
// 运行前：qa/v71/student_v2_stub.py --port 18160 已启动。
// 覆盖：学生首页入口 → 输入（英/中选项/额度）→ 评审报告（五席）→ 确认 → 生成 → 结果 JSON/text 导出。
import XCTest

final class V71StudentV2UITests: XCTestCase {
    private let base = "http://127.0.0.1:18160"
    private let device = "student-v2-ui"
    private let resume = """
    Alex Chen
    SUMMARY
    Computer science student interested in backend systems.
    EDUCATION
    State University — B.S. Computer Science, expected 2027
    PROJECTS
    - Built a Go course-planning API used by 1,200 students.
    - Wrote integration tests for registration and waitlist flows.
    SKILLS
    Go, SQL, Git
    """

    private func launch(env: [String: String]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_DEVICE_ID"] = device
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_LANGUAGE"] = "en"
        app.launchEnvironment["PP_APPEARANCE"] = "light"
        for (k, v) in env { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    private func attach(_ app: XCUIApplication, _ name: String) {
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }

    /// Scroll until the element is hittable (SwiftUI ScrollView content can be far below).
    private func scrollTo(_ app: XCUIApplication, _ element: XCUIElement, maxSwipes: Int = 24) -> Bool {
        for _ in 0..<maxSwipes {
            if element.exists && element.isHittable { return true }
            app.swipeUp()
        }
        return element.exists && element.isHittable
    }

    private func waitAndTap(_ app: XCUIApplication, _ element: XCUIElement, timeout: TimeInterval = 20) {
        XCTAssertTrue(element.waitForExistence(timeout: timeout), app.debugDescription)
        if !element.isHittable { _ = scrollTo(app, element) }
        XCTAssertTrue(element.isHittable, "not hittable: \(element)\n\(app.debugDescription)")
        element.tap()
    }

    // MARK: - 学生首页入口

    func testStudentReviewEntryVisible() {
        let app = launch(env: ["PP_STUDENT_HOME": "1", "PP_TAB": "start"])
        let entry = app.descendants(matching: .any)["student.review.entry"].firstMatch
        XCTAssertTrue(entry.waitForExistence(timeout: 40), app.debugDescription)
        attach(app, "v71-student-entry")
        XCTAssertTrue(app.staticTexts["AI 学生简历评审"].firstMatch.exists, app.debugDescription)
    }




    // MARK: - 中文输入选项：报告/最终简历仍固定英文

    func testChineseResumeInputKeepsEnglishReport() {
        let app = launch(env: [
            "PP_STUDENT_REVIEW": "1",
            "PP_V71_PREFILL_ROLE": "Software Engineer Intern",
            "PP_V71_PREFILL_TEXT": resume,
        ])
        XCTAssertTrue(app.staticTexts["Student resume review"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        app.buttons["Chinese resume"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Input language only. The report and final resume will be in English."].firstMatch
            .waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertTrue(app.staticTexts["Report language: English · Final resume: English"].firstMatch.exists, app.debugDescription)
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] %@", "Report in Chinese")).firstMatch.exists,
                       "学生模式不承诺中文报告")
        attach(app, "v71-student-review-zh-input")
    }

    // MARK: - 学生 429 额度兜底（stub 按目标岗位触发；不依赖普通会员文案）

    func testStudentQuotaExceededFallback() {
        let app = launch(env: [
            "PP_STUDENT_REVIEW": "1",
            "PP_V71_PREFILL_ROLE": "QUOTA_TEST",
            "PP_V71_PREFILL_TEXT": resume,
        ])
        XCTAssertTrue(app.staticTexts["Student resume review"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        waitAndTap(app, app.buttons["Create resume snapshot"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Review the cleaned text"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        waitAndTap(app, app.buttons["Start review"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Your student resume review credits are used up for this period."].firstMatch
            .waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.buttons["View student plan"].firstMatch.exists, app.debugDescription)
        XCTAssertFalse(app.buttons["Open the plans page to upgrade"].firstMatch.exists,
                       "学生额度不应复用普通会员升级入口")
    }

    // MARK: - 普通线回归（同一 stub 的普通 /api/resume/* 路由；不触碰学生入口）

    func testNormalReviewRegression() {
        let app = launch(env: [
            "PP_V71_INPUT": "1",
            "PP_V71_PREFILL_ROLE": "Software Engineer Intern",
            "PP_V71_PREFILL_TEXT": resume,
        ])
        XCTAssertTrue(app.staticTexts["Master resume review"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        XCTAssertTrue(app.staticTexts["Your first full report is free"].firstMatch.exists, app.debugDescription)
        waitAndTap(app, app.buttons["Create resume snapshot"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Review the cleaned text"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        waitAndTap(app, app.buttons["Start review"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Review report"].firstMatch.waitForExistence(timeout: 35), app.debugDescription)
        XCTAssertTrue(app.staticTexts["AI filtering"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        waitAndTap(app, app.buttons["Start editing · Answer questions / approve edits"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Confirm edits"].firstMatch.waitForExistence(timeout: 15), app.debugDescription)
        waitAndTap(app, app.buttons["Confirm modifications and select template"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Choose a template"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.staticTexts["ATS Classic"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts["5 reviewers · 3 questions · 2 edits · 2 approved"].firstMatch.exists,
                      app.debugDescription)
    }

    // MARK: - 全链路

    func testStudentReviewFullChain() {
        let app = launch(env: [
            "PP_STUDENT_REVIEW": "1",
            "PP_V71_PREFILL_ROLE": "Software Engineer Intern",
            "PP_V71_PREFILL_TEXT": resume,
        ])
        XCTAssertTrue(app.staticTexts["Student resume review"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Student review credits")).firstMatch.exists,
                      app.debugDescription)
        XCTAssertTrue(app.buttons["Chinese resume"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.buttons["English resume"].firstMatch.exists, app.debugDescription)
        attach(app, "v71-student-review")

        waitAndTap(app, app.buttons["Create resume snapshot"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Review the cleaned text"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        waitAndTap(app, app.buttons["Start review"].firstMatch, timeout: 20)

        // 学生 stub 立即 done；ReviewFlow 首次轮询有 10s 间隔。
        XCTAssertTrue(app.staticTexts["Review report"].firstMatch.waitForExistence(timeout: 35), app.debugDescription)
        XCTAssertTrue(app.staticTexts["AI filtering"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        attach(app, "v71-student-report")

        waitAndTap(app, app.buttons["Start editing · Answer questions / approve edits"].firstMatch, timeout: 20)
        XCTAssertTrue(app.staticTexts["Confirm edits"].firstMatch.waitForExistence(timeout: 15), app.debugDescription)
        waitAndTap(app, app.buttons["Confirm modifications"].firstMatch, timeout: 20)

        XCTAssertTrue(app.staticTexts["Generate student resume"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Student generation credits")).firstMatch.exists,
                      app.debugDescription)
        attach(app, "v71-student-generate")

        waitAndTap(app, app.buttons["Confirm & generate"].firstMatch, timeout: 20)
        let cont = app.buttons["Continue"].firstMatch
        XCTAssertTrue(cont.waitForExistence(timeout: 10), app.debugDescription)
        cont.tap()

        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Your full resume is ready")).firstMatch
            .waitForExistence(timeout: 35), app.debugDescription)
        XCTAssertTrue(app.staticTexts["Final resume: English"].firstMatch.exists, app.debugDescription)
        let exportJSON = app.descendants(matching: .any)["student.export.json"].firstMatch
        XCTAssertTrue(scrollTo(app, exportJSON), app.debugDescription)
        XCTAssertTrue(app.descendants(matching: .any)["student.export.txt"].firstMatch.exists, app.debugDescription)
        attach(app, "v71-student-result")

        if exportJSON.isHittable {
            exportJSON.tap()
            XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Generated student-resume.json"))
                .firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        }
    }
}
