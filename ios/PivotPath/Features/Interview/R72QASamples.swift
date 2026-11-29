// R72QASamples.swift — 仅 DEBUG QA 截图用的面试间样例（不参与正常业务流程）。
import Foundation

enum R72QASamples {
    struct Room {
        let session: IVSession
        let question: IVQuestion
    }

    static func room() -> Room? {
        let sessionJSON = """
        {"id":"qa-r72-room","mode":"live","type":"standard","scene":{"key":"universal","name":"Universal mix"},"persona":"vera","interviewer":"Vera","state":"asking","voice":true,"q_total":10,"q_index":5,"followup_count":1,"followup_max":4,"remaining_sec":1200,"seat":"vera","seat_name":"Vera · Truth detector","main_interviewer":"Vera · Truth detector","review_findings_count":18,"jd_text":null,"avg_score":null,"position":"Backend Engineer","company":"Acme","report_pending":false,"round":"r1","followup_tier":"gentle","planned_questions":14,"credits_units":3}
        """
        let questionJSON = """
        {"qid":"qa-r72-followup-1","kind":"followup","question":"You mentioned cutting checkout latency by 38%. Walk me through the exact metric definition and the trade-offs you made.","intent":"Probe metric rigor and trade-offs","test_points":["metric definition","trade-off"],"source":"qa","audio":null,"difficulty":0.82,"dimension":"Technical depth","followup_hint":null}
        """
        guard let sd = sessionJSON.data(using: .utf8),
              let qd = questionJSON.data(using: .utf8),
              let session = try? JSONDecoder().decode(IVSession.self, from: sd),
              let question = try? JSONDecoder().decode(IVQuestion.self, from: qd) else { return nil }
        return Room(session: session, question: question)
    }
}
