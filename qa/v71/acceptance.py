#!/usr/bin/env python3
"""v7.1 主简历链路验收：snapshot → review(P1) → submit → generate(P2) → rewrite。
用法：python3 acceptance.py --base http://127.0.0.1:18120 --token TOKEN --text resume.txt
真实模型；轮询等待，打印 P1 报告关键字段与 P2 结果摘要。"""
import argparse, json, time, urllib.request, urllib.error, sys, os

def req(base, tok, method, path, body=None, timeout=60):
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(base + path, data=data, method=method,
                               headers={"Content-Type": "application/json", "Authorization": "Bearer " + tok})
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            return resp.status, json.load(resp)
    except urllib.error.HTTPError as e:
        try: return e.code, json.loads(e.read().decode())
        except Exception: return e.code, {}

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:18120")
    ap.add_argument("--token", required=True)
    ap.add_argument("--text", required=True)
    ap.add_argument("--role", default="Java 后端开发工程师")
    ap.add_argument("--out", default="/tmp/v71_acceptance")
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    text = open(a.text, encoding="utf-8").read()
    c, d = req(a.base, a.token, "POST", "/api/resume/snapshots", {"source":"paste","text":text})
    if c != 200: print("SNAPSHOT FAIL", c, d); sys.exit(1)
    sn = d["data"]; print("SNAPSHOT", sn["snapshot_id"], "units", len(sn["units"]), "name", sn["profile"]["name"])
    json.dump(sn, open(a.out+"/snapshot.json","w"), ensure_ascii=False, indent=1)
    c, d = req(a.base, a.token, "POST", "/api/resume/reviews", {"snapshot_id":sn["snapshot_id"],"target_role":a.role,
        "company_name":"","jd_text":"","candidate_context":"突出稳定性与性能优化","output_language":"zh","kind":"full"})
    if c != 202: print("REVIEW START FAIL", c, d); sys.exit(1)
    rid = d["data"]["review_id"]; print("REVIEW", rid)
    rev = None
    for i in range(90):
        time.sleep(20)
        c, d = req(a.base, a.token, "GET", f"/api/resume/reviews/{rid}")
        st = d.get("data",{}).get("status")
        print(" poll", i, st, flush=True)
        if st in ("done","failed"):
            rev = d.get("data",{}); break
    if not rev or rev.get("status") != "done":
        print("REVIEW FAILED", rev and rev.get("error")); sys.exit(2)
    json.dump(rev, open(a.out+"/review.json","w"), ensure_ascii=False, indent=1)
    print("REPORT panel", len(rev.get("panel") or []), "experts", len(rev.get("expert_assessments") or []),
          "findings", len(rev.get("findings") or []), "ops", len(rev.get("revision_operations") or []),
          "questions", len(rev.get("questions") or []))
    sc = rev.get("scorecard") or {}
    print("SCORES", sc.get("original_overall"), "->", sc.get("projected_overall"), "cond", sc.get("conditional_overall"))
    for e in (rev.get("expert_assessments") or [])[:5]:
        print(" EXPERT", e.get("expert_id"), e.get("decision"), str(e.get("decision_rationale"))[:60])
    ops = [o for o in (rev.get("revision_operations") or []) if not o.get("hidden")]
    approved = [o["revision_id"] for o in ops if o.get("application_status") == "ready_to_apply"]
    print("APPROVE", len(approved), "/", len(ops))
    # 回答问题（占位符）
    answers = []
    for q in rev.get("questions") or []:
        answers.append({"question_id": q["question_id"], "question": q.get("question",""), "answer": "5 人团队，负责后端模块"})
    c, d = req(a.base, a.token, "POST", f"/api/resume/reviews/{rid}/submit",
               {"approved_revision_ids": approved, "confirmations": answers, "user_text": {}})
    if c != 200: print("SUBMIT FAIL", c, d); sys.exit(3)
    sid = d["data"]["submission_id"]; print("SUBMIT", sid)
    c, d = req(a.base, a.token, "POST", f"/api/resume/reviews/{rid}/generate",
               {"submission_id": sid, "template_id":"student_01", "output_language":"zh"})
    print("GENERATE", c, d.get("error_code"), d.get("message",""))
    if c != 202:
        print("PAYWALL/Failed (expected if not standard):", d); return
    rw = d["data"]["rewrite_id"]
    for i in range(90):
        time.sleep(15)
        c, d = req(a.base, a.token, "GET", f"/api/resume/rewrites/{rw}")
        st = d.get("data",{}).get("status")
        print(" rewrite poll", i, st, flush=True)
        if st in ("done","needs_attention","failed"):
            json.dump(d.get("data",{}), open(a.out+"/rewrite.json","w"), ensure_ascii=False, indent=1)
            r = d.get("data",{})
            print("REWRITE", st, "history", r.get("new_history_id"), "changes", len(r.get("changes_summary") or []),
                  "warnings", len(r.get("warnings") or []), "chars", len(r.get("full_text") or ""))
            print((r.get("full_text") or "")[:800])
            return
    print("REWRITE TIMEOUT")

if __name__ == "__main__":
    main()
