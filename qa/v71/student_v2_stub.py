#!/usr/bin/env python3
"""student_v2_stub.py — 仅 QA：学生 v2 iOS UI/截图用确定性后端（不参与产品/部署）。

用法：python3 qa/v71/student_v2_stub.py --port 18160
覆盖：登录/学生 profile/home、v2 snapshot→review→submit→generate→rewrite→history/export、
quota/asset/variants。普通线端点只给最小响应；真实 HTTP 契约由 r37 Go 测试/真实服务验证。
"""
import argparse
import io
import json
import re
import http.server
import urllib.parse
import zipfile

ACCOUNT = {"id": "acct_student_demo", "email": "student.demo@example.com",
           "display_name": "Alex Chen", "tier": "free", "is_device": False}
STUDENT_PROFILE = {
    "account_id": "acct_student_demo", "school_id": "school_demo", "school_name": "State University",
    "cohort_id": "cohort_2027", "major": "Computer Science", "degree": "BS",
    "grad_term": "Spring", "grad_year": 2027, "is_international": True,
    "target_direction": "Software Engineer Intern", "visibility": "private",
    "account_mode": "student", "consent_version": "v1",
    "onboarded_at": "2026-09-01T00:00:00Z", "created_at": "2026-09-01T00:00:00Z",
    "updated_at": "2026-11-01T00:00:00Z",
}
HOME = {
    "mode": "student", "major": "Computer Science", "grad_year": 2027,
    "greeting": "Alex，今天先把实习简历的骨架搭起来。",
    "week_line": "第 4 周 · 已有 2 条 brag",
    "next_action": {"kind": "buildResume", "title": "先做一份可投的实习简历",
                    "body": "课程项目也能写成证据；AI 评审会指出缺什么。",
                    "cta": "开始", "deep_link": "student://resume", "rationale": "还没有可投版本"},
    "timeline": [], "streak": {"days": 4, "this_week": 2}, "readiness": {},
    "school_activities": [], "plan": "free", "apply": None,
}
REVIEW_ID = "srv_stub_review_1"
REWRITE_ID = "srw_stub_rewrite_1"
HISTORY_ID = "srh_stub_history_1"
FULL_TEXT = """Alex Chen
Computer Science Student · State University · Expected 2027

SUMMARY
Computer science student focused on backend systems, with course projects in Go and SQL.

EDUCATION
State University — B.S. Computer Science · Expected 2027
GPA 3.8/4.0 · Relevant coursework: Data Structures, Databases, Operating Systems

PROJECTS
Campus Course Planner — Go, PostgreSQL
- Built a course-planning API for 1,200 students; reduced schedule conflicts by 30%.
- Wrote integration tests covering registration and waitlist flows.

SKILLS
Go, SQL, Git, REST APIs, Data Structures
"""

REPORT = {
    "review_id": REVIEW_ID, "status": "done", "target_role": "Software Engineer Intern",
    "company_name": "State University", "prompt_version": "student-v1",
    "error": "", "input_language": "en", "report_language": "en", "resume_language": "en",
    "findings": [
        {"finding_id": "F1", "type": "strength", "priority": "high", "title": "Clear project evidence",
         "explanation": "The course-planner project has a concrete scale and outcome.",
         "practical_impact": "Good for internship screening", "recommendation": "Keep the 1,200-student number.",
         "expert_ids": ["AI_SCREENING_EXPERT"]},
        {"finding_id": "F2", "type": "evidence_gap", "priority": "high", "title": "Missing testing depth",
         "explanation": "Only one testing sentence; interviewers may probe further.",
         "practical_impact": "Could look shallow on quality", "recommendation": "Add what you tested and why.",
         "expert_ids": ["INITIAL_INTERVIEWER"]},
        {"finding_id": "F3", "type": "presentation_issue", "priority": "medium", "title": "Summary is generic",
         "explanation": "The summary repeats the headline instead of showing a direction.",
         "practical_impact": "Recruiters may not see a focus", "recommendation": "Lead with backend + course projects.",
         "expert_ids": ["HR_EXPERT"]},
    ],
    "questions": [
        {"question_id": "Q1", "question": "How many students used the course planner?",
         "why_it_matters": "Scale makes the project credible.", "related_revision_ids": []},
        {"question_id": "Q2", "question": "What did you test and how?",
         "why_it_matters": "Quality signal for backend internships.", "related_revision_ids": []},
    ],
    "operations": [
        {"revision_id": "E1", "operation": "replace", "target_text_head": "Built a course-planning API",
         "original_text": "Built a course-planning API for 1,200 students; reduced schedule conflicts by 30%.",
         "replacement_text": "Built a course-planning API used by 1,200 students; cut schedule conflicts by 30%.",
         "reason": "Make the scale and outcome explicit.", "application_status": "ready_to_apply",
         "priority": "high", "finding_ids": ["F1"], "question_ids": [], "hidden": False},
        {"revision_id": "E2", "operation": "replace", "target_text_head": "Wrote integration tests",
         "original_text": "Wrote integration tests covering registration and waitlist flows.",
         "replacement_text": "Wrote integration tests for registration, waitlist, and retry paths; caught 3 race conditions.",
         "reason": "Show engineering rigor.", "application_status": "ready_to_apply",
         "priority": "high", "finding_ids": ["F2"], "question_ids": [], "hidden": False},
    ],
    "scorecard": {
        "original_overall": 61.0, "projected_overall": 72.0, "conditional_overall": 68.0,
        "overall_delta": 11.0, "comparison_summary": "Clear course-project evidence; testing depth is the main gap.",
        "score_disclaimer": "Student scoring is relative to internship benchmarks, not full-time roles.",
        "dimensions": [
            {"dimension_id": "JOB_ALIGNMENT", "original_score": 62, "projected_score": 74},
            {"dimension_id": "EVIDENCE_AND_CREDIBILITY", "original_score": 58, "projected_score": 70},
            {"dimension_id": "ACHIEVEMENT_AND_BUSINESS_IMPACT", "original_score": 55, "projected_score": 68},
            {"dimension_id": "SCREENING_READINESS", "original_score": 68, "projected_score": 78},
            {"dimension_id": "CLARITY_AND_POSITIONING", "original_score": 60, "projected_score": 72},
        ],
    },
    "panel": [
        {"expert_id": "AI_SCREENING_EXPERT", "simulated_professional_title": "AI screening reviewer",
         "expertise": "Campus recruiting screen", "selection_rationale": "First filter for internships."},
        {"expert_id": "HR_EXPERT", "simulated_professional_title": "University recruiting HR",
         "expertise": "Student resumes", "selection_rationale": "Reads hundreds of intern resumes."},
        {"expert_id": "INITIAL_INTERVIEWER", "simulated_professional_title": "Backend engineer",
         "expertise": "Go and databases", "selection_rationale": "Would run the technical screen."},
        {"expert_id": "HIRING_MANAGER", "simulated_professional_title": "Engineering manager",
         "expertise": "Intern hiring", "selection_rationale": "Owns the internship headcount."},
        {"expert_id": "COMPANY_EXECUTIVE", "simulated_professional_title": "Director of Engineering",
         "expertise": "Org-level hiring", "selection_rationale": "Final calibration."},
    ],
    "expert_assessments": [
        {"expert_id": "AI_SCREENING_EXPERT", "decision": "advance_with_reservations",
         "observations": ["Course planner is a strong keyword match.", "Testing details are thin."],
         "decision_rationale": "Worth a screen after the testing edit."},
        {"expert_id": "HR_EXPERT", "decision": "advance_with_reservations",
         "observations": ["Education-first layout is appropriate.", "Summary needs a direction."],
         "decision_rationale": "Student resume is readable; tighten the summary."},
        {"expert_id": "INITIAL_INTERVIEWER", "decision": "request_clarification",
         "observations": ["Ask what was tested.", "Ask how the 30% was measured."],
         "decision_rationale": "Need one more round of evidence."},
        {"expert_id": "HIRING_MANAGER", "decision": "advance",
         "observations": ["Project ownership is visible.", "Scale is appropriate for an intern."],
         "decision_rationale": "Would interview."},
        {"expert_id": "COMPANY_EXECUTIVE", "decision": "advance",
         "observations": ["Clear trajectory from coursework to project."],
         "decision_rationale": "No executive blocker."},
    ],
    "synthesis": {
        "overall_recommendation": "advance_with_reservations",
        "recommendation_rationale": "Strong course project; add testing depth before applying.",
        "interview_preparation": [
            {"topic": "Project testing", "preparation_action": "Prepare one concrete bug your tests caught."},
            {"topic": "Scale", "preparation_action": "Explain how 1,200 students and 30% were measured."},
        ],
        "top_strength_finding_ids": ["F1"],
        "main_blocker_or_uncertainty_finding_ids": ["F2"],
    },
    "keyword_plan": {
        "terms_to_add_or_strengthen": [{"term": "unit testing"}, {"term": "distributed systems"}],
        "terms_not_to_claim_without_evidence": ["Kubernetes in production"],
    },
    "limitations": [
        {"limitation": "No internship experience on the resume",
         "effect_on_assessment": "Internship benchmarks are estimated from course projects.",
         "information_needed": "Add any part-time, research, or open-source work."}
    ],
}

NORMAL_SNAPSHOT = {"snapshot_id": "rs_normal_1", "cleaned_text": FULL_TEXT,
                   "preprocessing_notes": "No changes needed.", "units": [],
                   "profile": {"name": "Alex Chen", "headline_override": "", "contacts": [],
                               "links": [], "location": "United States"},
                   "source_history_id": ""}
NORMAL_PROFILE = {"name": "Alex Chen", "headline_override": "", "contacts": [],
                  "links": [], "location": "United States"}
NORMAL_REVIEW = dict(REPORT)
NORMAL_REVIEW.update({"kind": "full", "jd_source": "pasted", "report_language": "en",
                      "resume_language": "en", "output_language": "en",
                      "revision_operations": REPORT["operations"]})

STATE = {"snapshot": None, "review": None, "submitted": False, "rewrite_done": False}

# 圆桌：按设备隔离（UI 测试各自独立）；limit 2，足够验证「首次 + 重新生成」。
ROUNDTABLE_LIMIT = 2
ROUNDTABLE_USED = {}
ROUNDTABLE_RESULTS = {}


def _device(handler):
    return handler.headers.get("X-Device-ID") or "anon"


def _roundtable_result(device, review_id):
    return ROUNDTABLE_RESULTS.get((device, review_id))


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        pass

    def _send(self, data, status=200, raw=False, content_type="application/json",
              filename=None):
        if raw:
            body = data if isinstance(data, bytes) else str(data).encode()
        else:
            body = json.dumps({"ok": True, "data": data}, ensure_ascii=False,
                              separators=(",", ":")).encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        if filename:
            self.send_header("Content-Disposition", f'attachment; filename="{filename}"')
        self.end_headers()
        self.wfile.write(body)

    def _error(self, status, code, message):
        body = json.dumps({"ok": False, "error_code": code, "message": message},
                          ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _body(self):
        n = int(self.headers.get("Content-Length") or 0)
        if not n:
            return {}
        try:
            return json.loads(self.rfile.read(n).decode())
        except Exception:
            return {}

    def do_GET(self):
        path = urllib.parse.urlsplit(self.path).path
        if path == "/api/health":
            return self._send({"ok": True, "service": "student-v2-ios-stub"})
        if path in ("/api/auth/device", "/api/me"):
            return self._send(ACCOUNT if path == "/api/me" else
                              {"tokens": {"access_token": "student-stub-access",
                                          "refresh_token": "student-stub-refresh"},
                               "account": ACCOUNT})
        if path == "/api/student/profile":
            return self._send({"profile": STUDENT_PROFILE, "mode": "student", "exists": True, "plan": "free"})
        if path == "/api/student/home":
            return self._send(HOME)
        if path == "/api/student/entitlements":
            return self._send({"plan": "free", "quotas": [], "prices": {}, "notes": []})
        if path == "/api/student/resume":
            return self._send({"education": {}, "activities": [], "courses": [], "honors": [],
                               "gpa_visible": True, "quota": {}})
        if path == "/api/paywall/entitlements":
            return self._send({"tier": "free", "v71_tier": "free", "entitlements": [],
                               "subscription": None})
        if path == "/api/paywall/config":
            return self._send({"v71_skus": [], "payments_enabled": False})
        if path == "/api/invite/status":
            return self._send({"payments_enabled": False, "tier": "free",
                               "invite": {"active": False, "days_remaining": 0}})
        if path == "/api/student/resume/v2/quota":
            dev = _device(self)
            rtu = min(ROUNDTABLE_LIMIT, ROUNDTABLE_USED.get(dev, 0))
            return self._send({"quotas": {
                "student_review": {"limit": 3, "used": 1, "remaining": 2, "period": "month"},
                "student_generate": {"limit": 3, "used": 1, "remaining": 2, "period": "month"},
                "student_roundtable": {"limit": ROUNDTABLE_LIMIT, "used": rtu,
                                        "remaining": max(0, ROUNDTABLE_LIMIT - rtu), "period": "month"},
                "student_align": {"limit": 1, "used": 0, "remaining": 1, "period": "month"},
            }, "note": "QA stub quota"})
        m = re.fullmatch(r"/api/student/resume/v2/reviews/([^/]+)/roundtable", path)
        if m:
            rid = m.group(1)
            rt = _roundtable_result(_device(self), rid)
            if rt is None:
                return self._error(404, "NOT_FOUND", "学生圆桌不存在")
            return self._send(rt)
        m = re.fullmatch(r"/api/student/resume/v2/reviews/([^/]+)", path)
        if m:
            rid = m.group(1)
            rep = dict(REPORT)
            rep["review_id"] = rid
            return self._send(rep)
        if path == f"/api/student/resume/v2/rewrites/{REWRITE_ID}":
            return self._send({"rewrite_id": REWRITE_ID, "status": "done",
                               "template_id": "ats_classic", "new_history_id": HISTORY_ID,
                               "applied_count": 2, "skipped_count": 0, "prompt_version": "student-v1",
                               "error": "", "quota_counted": True,
                               "resume": {}, "warnings": [], "full_text": FULL_TEXT})
        if path == "/api/student/resume/v2/history":
            return self._send({"versions": [{"history_id": HISTORY_ID, "source": "review_rewrite",
                                             "template_id": "ats_classic", "text_hash": "stub",
                                             "created_at": "2026-11-18T12:00:00Z",
                                             "full_text": FULL_TEXT}]})
        if path.startswith("/api/student/resume/v2/history/") and "/export" in path:
            return self._export(path)
        if path.startswith("/api/student/resume/v2/rewrites/") and "/export" in path:
            return self._export(path)
        if path == f"/api/student/resume/v2/reviews/{REVIEW_ID}/review-asset":
            return self._send({"id": "sra_stub", "review_id": REVIEW_ID, "history_id": HISTORY_ID,
                               "findings": REPORT["findings"], "panel": REPORT["panel"],
                               "score": REPORT["scorecard"], "source": "student_review",
                               "created_at": "2026-11-18T12:00:00Z"})
        if path == "/api/resume/profile":
            return self._send(NORMAL_PROFILE)
        if path == "/api/resume/reviews/rv_normal":
            return self._send(NORMAL_REVIEW)
        if path == "/api/resume/rewrites/rw_normal":
            return self._send({"rewrite_id": "rw_normal", "status": "done",
                               "new_history_id": "rh_normal_1", "full_text": FULL_TEXT,
                               "warnings": [], "number_warnings": [],
                               "changes_summary": ["Clarified project scale."]})
        if path == "/api/resume/generate/quota":
            return self._send({"tier": "standard", "generate_remaining": 2,
                               "consumes_per_new_version": 1, "free_retry_same_submission": True})
        if path == "/api/resume/history":
            return self._send({"versions": [{"id": "rh_normal_1", "source": "review_rewrite",
                                             "created_at": "2026-11-18T12:00:00Z",
                                             "full_text": FULL_TEXT, "is_current": True}]})
        if path == "/api/config/public":
            return self._send({"score_calib": None})
        return self._send({})

    def _export(self, path):
        q = urllib.parse.parse_qs(urllib.parse.urlsplit(self.path).query)
        fmt = (q.get("format") or ["txt"])[0].lower()
        if fmt == "json":
            return self._send({"history_id": HISTORY_ID, "template_id": "ats_classic", "text": FULL_TEXT})
        if fmt in ("pdf", "docx"):
            template = re.sub(r"[^a-z0-9_-]", "", (q.get("template") or ["ats_classic"])[0].lower()) or "ats_classic"
            filename = f"student-resume-{template}.{fmt}"
            if fmt == "pdf":
                data = (b"%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\n"
                        b"trailer<</Root 1 0 R>>\n%%EOF\n")
                return self._send(data, raw=True, content_type="application/pdf", filename=filename)
            buf = io.BytesIO()
            with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
                z.writestr("[Content_Types].xml", '<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>')
                z.writestr("word/document.xml", '<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body/></w:document>')
            return self._send(buf.getvalue(), raw=True,
                              content_type="application/vnd.openxmlformats-officedocument.wordprocessingml.document",
                              filename=filename)
        return self._send(FULL_TEXT, raw=True, content_type="text/plain; charset=utf-8",
                          filename="student-resume.txt")

    def do_PUT(self):
        path = urllib.parse.urlsplit(self.path).path
        if path == "/api/resume/profile":
            # 必须消费请求体，否则 keep-alive 下一条请求会串包（普通线 saveProfile 回归依赖）。
            _ = self._body()
            return self._send(NORMAL_PROFILE)
        return self._send({})

    def do_POST(self):
        path = urllib.parse.urlsplit(self.path).path
        body = self._body()
        if path == "/api/auth/device":
            return self._send({"tokens": {"access_token": "student-stub-access",
                                          "refresh_token": "student-stub-refresh"},
                               "account": ACCOUNT})
        if path == "/api/resume/snapshots":
            return self._send(NORMAL_SNAPSHOT)
        if path == "/api/resume/reviews":
            return self._send({"review_id": "rv_normal", "status": "queued",
                               "estimated_seconds": 1}, status=202)
        if path == "/api/resume/reviews/rv_normal/submit":
            return self._send({"submission_id": "sub_normal_1",
                               "approved_count": len(body.get("approved_revision_ids") or []),
                               "needs_info_count": 0})
        if path == "/api/resume/reviews/rv_normal/generate":
            return self._send({"rewrite_id": "rw_normal", "status": "queued"}, status=202)
        if path == "/api/resume/rewrites/rw_normal/template":
            return self._send({"rewrite_id": "rw_normal", "template_id": body.get("template_id"),
                               "requires_llm": False})
        if path == "/api/student/resume/v2/snapshots":
            text = (body.get("text") or "").strip()
            lines = [x.strip() for x in text.splitlines() if x.strip()]
            units = [{"id": f"u{i+1}", "seq": i + 1, "section": "resume", "kind": "bullet",
                      "text": line, "parent_id": ""} for i, line in enumerate(lines[:30])]
            name = next((re.sub(r"^(姓名|Name)\s*[:：]\s*", "", x) for x in lines
                         if re.match(r"^(姓名|Name)\s*[:：]", x)), "Alex Chen")
            snap = {"snapshot_id": "srs_stub_1", "source": body.get("source") or "pasted",
                    "cleaned_text": text, "preprocessing_notes": [],
                    "profile": {"name": name, "headline_override": "", "contacts": [],
                                "links": [], "location": "United States"},
                    "units": units, "created_at": "2026-11-18T12:00:00Z"}
            STATE["snapshot"] = snap
            return self._send({"snapshot": snap, "snapshot_id": snap["snapshot_id"]})
        if path == "/api/student/resume/v2/reviews":
            if (body.get("target_role") or "") == "QUOTA_TEST":
                return self._error(429, "QUOTA_EXCEEDED", "学生额度已用完（student_review）")
            STATE["review"] = body
            return self._send({"review_id": REVIEW_ID, "status": "queued",
                               "estimated_seconds": 1, "input_language": body.get("input_language") or "en",
                               "report_language": "en", "resume_language": "en"}, status=202)
        m = re.fullmatch(r"/api/student/resume/v2/reviews/([^/]+)/roundtable", path)
        if m:
            rid = m.group(1)
            dev = _device(self)
            if "quota" in rid:
                return self._error(429, "QUOTA_EXCEEDED", "学生圆桌额度已用完（student_roundtable）")
            if "fail" in rid:
                return self._error(500, "INTERNAL", "roundtable JSON invalid")
            used = ROUNDTABLE_USED.get(dev, 0)
            if used >= ROUNDTABLE_LIMIT:
                return self._error(429, "QUOTA_EXCEEDED", "学生圆桌额度已用完（student_roundtable）")
            ROUNDTABLE_USED[dev] = used + 1
            rt = {
                "roundtable_id": f"srt_{rid}_{used + 1}",
                "review_id": rid,
                "status": "done",
                "prompt_version": "student-roundtable-v1",
                "report_language": "en",
                "resume_language": "en",
                "panel": [
                    {"seat": "recruiter", "view": "Lead with the campus course-planner project."},
                    {"seat": "technical_interviewer", "view": "Explain the database design and test coverage."},
                    {"seat": "career_coach", "view": "Add one line about what you learned from the testing work."},
                ],
                "opinions": [
                    "The project scale is credible for an internship.",
                    "Add testing depth before applying.",
                ],
                "findings": [
                    {"finding_id": "RF1", "title": "Testing evidence is thin", "explanation": "Add what you tested and why."},
                ],
                "risks": [
                    {"risk_id": "RR1", "text": "No internship experience", "severity": "medium"},
                ],
                "cost_usd": 0.002,
                "tokens_in": 1200,
                "tokens_out": 320,
            }
            ROUNDTABLE_RESULTS[(dev, rid)] = rt
            return self._send(rt)
        if path.endswith("/submit"):
            STATE["submitted"] = True
            return self._send({"submission_id": "srsb_stub_1",
                               "approved_count": len(body.get("approved_revision_ids") or [])})
        if path.endswith("/generate"):
            return self._send({"rewrite_id": REWRITE_ID, "status": "queued",
                               "quota_counted": True}, status=202)
        if path.startswith("/api/student/resume/v2/rewrites/") and path.endswith("/template"):
            return self._send({"rewrite_id": REWRITE_ID, "template_id": body.get("template_id"),
                               "requires_llm": False})
        if path == "/api/student/resume/v2/variants":
            return self._send({"variant_id": "sva_stub_1", "status": "done",
                               "new_history_id": HISTORY_ID, "quota_counted": True})
        return self._send({})


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=18160)
    args = ap.parse_args()
    print(f"student v2 iOS stub on http://127.0.0.1:{args.port}")
    http.server.ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()
