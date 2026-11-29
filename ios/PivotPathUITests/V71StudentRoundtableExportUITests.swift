// V71StudentRoundtableExportUITests.swift — v7.1 r40 学生圆桌恢复/额度 + PDF/DOCX/history 导出。
//
// 运行前：qa/v71/student_v2_stub.py --port 18160 已启动。
// 学生报告用 PP_STUDENT_REPORT_ID 直达（含圆桌 GET）；结果用 PP_STUDENT_REWRITE_ID 直达。
import XCTest

final class V71StudentRoundtableExportUITests: XCTestCase {
    private let base = "http://127.0.0.1:18160"

    private func launch(env: [String: String]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment["PP_BASE_URL"] = base
        app.launchEnvironment["PP_SKIP_ONBOARDING"] = "1"
        app.launchEnvironment["PP_LANGUAGE"] = "en"
        app.launchEnvironment["PP_APPEARANCE"] = "light"
        for (k, v) in env { app.launchEnvironment[k] = v }
        app.launch()
        return app
    }

    private func reportApp(_ reviewID: String, device: String) -> XCUIApplication {
        launch(env: ["PP_STUDENT_REPORT_ID": reviewID, "PP_DEVICE_ID": device])
    }

    private func attach(_ app: XCUIApplication, _ name: String) {
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }

    private func scrollTo(_ app: XCUIApplication, _ element: XCUIElement, maxSwipes: Int = 24) -> Bool {
        for _ in 0..<maxSwipes {
            if element.exists && element.isHittable { return true }
            app.swipeUp()
        }
        return element.exists && element.isHittable
    }

    private func tap(_ app: XCUIApplication, _ element: XCUIElement, timeout: TimeInterval = 20) {
        XCTAssertTrue(element.waitForExistence(timeout: timeout), app.debugDescription)
        if !element.isHittable { _ = scrollTo(app, element) }
        XCTAssertTrue(element.isHittable, "not hittable: \(element)\n\(app.debugDescription)")
        element.tap()
    }

    private func openRoundtable(_ app: XCUIApplication) {
        XCTAssertTrue(app.staticTexts["Review report"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        let start = app.descendants(matching: .any)["student.roundtable.start"].firstMatch
        XCTAssertTrue(start.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertTrue(scrollTo(app, start), app.debugDescription)
        start.tap()
        XCTAssertTrue(app.staticTexts["Latest student roundtable"].firstMatch.waitForExistence(timeout: 30), app.debugDescription)
    }

    func testRoundtableSuccessRestoreAndRegenerate() {
        let device = "student-rt-restore-\(UUID().uuidString)"
        let app = reportApp("srv_rt_success", device: device)
        openRoundtable(app)
        XCTAssertTrue(app.staticTexts["Roundtable panel"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts["Testing evidence is thin"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts["No internship experience"].firstMatch.exists, app.debugDescription)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "1/2 left")).firstMatch.exists,
                      app.debugDescription)
        attach(app, "v71-student-roundtable")

        // 离开重进：GET 最近成功结果，不再 POST，不重复扣额度。
        app.terminate()
        let reopened = reportApp("srv_rt_success", device: device)
        XCTAssertTrue(reopened.staticTexts["Review report"].firstMatch.waitForExistence(timeout: 40), reopened.debugDescription)
        XCTAssertTrue(reopened.staticTexts["Latest student roundtable"].firstMatch.waitForExistence(timeout: 30),
                      reopened.debugDescription)
        XCTAssertFalse(reopened.descendants(matching: .any)["student.roundtable.start"].firstMatch.exists,
                       "恢复已有结果时不应显示开始按钮")
        XCTAssertTrue(reopened.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "1/2 left")).firstMatch.exists,
                      "恢复不应扣额度")
        _ = scrollTo(reopened, reopened.staticTexts["Latest student roundtable"].firstMatch)
        attach(reopened, "v71-student-roundtable-restored")

        // 重新生成明确消耗 1 次；成功后额度 0/2。
        let regenerate = reopened.descendants(matching: .any)["student.roundtable.regenerate"].firstMatch
        XCTAssertTrue(regenerate.waitForExistence(timeout: 10), reopened.debugDescription)
        _ = scrollTo(reopened, regenerate)
        regenerate.tap()
        let confirm = reopened.buttons["Regenerate · uses 1 credit"].firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 10), reopened.debugDescription)
        confirm.tap()
        XCTAssertTrue(reopened.staticTexts["Latest student roundtable"].firstMatch.waitForExistence(timeout: 30),
                      reopened.debugDescription)
        XCTAssertTrue(reopened.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "0/2 left")).firstMatch.exists,
                      reopened.debugDescription)
    }

    func testRoundtableNoQuota() {
        let app = reportApp("srv_rt_quota", device: "student-rt-quota-\(UUID().uuidString)")
        XCTAssertTrue(app.staticTexts["Review report"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        let start = app.descendants(matching: .any)["student.roundtable.start"].firstMatch
        XCTAssertTrue(start.waitForExistence(timeout: 30), app.debugDescription)
        _ = scrollTo(app, start)
        start.tap()
        XCTAssertTrue(app.staticTexts["Your student roundtable credits are used up for this period."].firstMatch
            .waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.buttons["View student plan"].firstMatch.exists, app.debugDescription)
        XCTAssertFalse(app.staticTexts["Latest student roundtable"].firstMatch.exists, "429 不应展示圆桌结果")
        attach(app, "v71-student-roundtable-no-quota")
    }

    func testRoundtableFailureRefund() {
        let app = reportApp("srv_rt_fail", device: "student-rt-fail-\(UUID().uuidString)")
        XCTAssertTrue(app.staticTexts["Review report"].firstMatch.waitForExistence(timeout: 40), app.debugDescription)
        let start = app.descendants(matching: .any)["student.roundtable.start"].firstMatch
        XCTAssertTrue(start.waitForExistence(timeout: 30), app.debugDescription)
        _ = scrollTo(app, start)
        start.tap()
        XCTAssertTrue(app.staticTexts["The student roundtable failed. The roundtable credit was refunded automatically."].firstMatch
            .waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertFalse(app.staticTexts["Latest student roundtable"].firstMatch.exists, "失败不应展示半截结果")
        attach(app, "v71-student-roundtable-failure")
    }

    func testStudentPDFDOCXAndHistoryExport() {
        let app = launch(env: ["PP_STUDENT_REWRITE_ID": "srw_stub_rewrite_1",
                               "PP_DEVICE_ID": "student-export"])
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Your full resume is ready"))
            .firstMatch.waitForExistence(timeout: 40), app.debugDescription)

        let pdf2 = app.descendants(matching: .any)["student.export.pdf"].firstMatch
        XCTAssertTrue(pdf2.waitForExistence(timeout: 20), app.debugDescription)
        _ = scrollTo(app, pdf2)
        pdf2.tap()
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Generated student-resume-ats_classic.pdf"))
            .firstMatch.waitForExistence(timeout: 30), app.debugDescription)

        let docx = app.descendants(matching: .any)["student.export.docx"].firstMatch
        _ = scrollTo(app, docx)
        docx.tap()
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Generated student-resume-ats_classic.docx"))
            .firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        app.swipeUp()
        attach(app, "v71-student-export-pdf-docx")

        let history = app.descendants(matching: .any)["student.export.history"].firstMatch
        _ = scrollTo(app, history)
        history.tap()
        XCTAssertTrue(app.navigationBars["Version history"].firstMatch.waitForExistence(timeout: 20), app.debugDescription)
        XCTAssertTrue(app.staticTexts["Version v1"].firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        let historyPDF = app.descendants(matching: .any)["student.history.export.pdf.srh_stub_history_1"].firstMatch
        XCTAssertTrue(historyPDF.waitForExistence(timeout: 10), app.debugDescription)
        historyPDF.tap()
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Generated student-resume-ats_classic.pdf"))
            .firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        attach(app, "v71-student-history-export")
    }
}
