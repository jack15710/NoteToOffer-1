#!/usr/bin/env python3
"""v5.1 F17/F18 可自动化断言（API 级）。用法：BASE=http://127.0.0.1:18998 python3 scripts/qa_v510_full.py"""
import json, os, time, urllib.error, urllib.parse, urllib.request

BASE = os.environ.get("BASE", "http://127.0.0.1:18080").rstrip("/")

def call(method, path, body=None, token=None, expect=None):
    data = json.dumps(body or {}).encode() if method != "GET" else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token: req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req) as r:
            code, raw = r.status, r.read().decode()
    except urllib.error.HTTPError as e:
        code, raw = e.code, e.read().decode()
    if expect is not None and code != expect:
        raise SystemExit(f"FAIL {path} HTTP {code} != {expect}: {raw[:200]}")
    return code, json.loads(raw) if raw else {}

def ok(name, cond, detail=""):
    if not cond: raise SystemExit(f"FAIL {name} {detail}")
    print(f"PASS {name}")

dev = "qa_v510_full_" + os.urandom(6).hex()
_, auth = call("POST", "/api/auth/device", {"device_id": dev}, expect=200)
tok = auth["data"]["tokens"]["access_token"]

# F17 discovery
_, s = call("POST", "/api/discovery/start", {}, tok, 200)
qs = s["data"]["questions"]
ok("F17 questions == 3", len(qs) == 3)
ok("F17 anchors all", all(q.get("anchor") for q in qs))
ok("F17 standard all", all(q.get("standard") for q in qs))
ok("F17 speed hint all", all("模拟面试" in (q.get("speed_hint") or "") for q in qs))
sid = s["data"]["session_id"]
for q in qs:
    call("POST", "/api/discovery/answer", {"session_id": sid, "question_id": q["id"], "answer": "做过数据分析和产品项目，留存提升 20%", "skipped": False}, tok, 200)
_, d = call("POST", "/api/discovery/directions", {"session_id": sid}, tok, 200)
ok("F17 directions >=1", len(d["data"]["directions"]) >= 1)
ok("F17 directions evidence", any(x.get("evidence") for x in d["data"]["directions"]))
_, s2 = call("POST", "/api/discovery/start", {}, tok, 200)
_, d2 = call("POST", "/api/discovery/directions", {"session_id": s2["data"]["session_id"]}, tok, 200)
ok("F17 48h dedup", d2["data"].get("cached_48h") is True)

_, p = call("GET", "/api/role-profile?direction=" + urllib.parse.quote("数据分析") + "&tier=mid", None, tok, 200)
pd = p["data"]
kw = (pd.get("keywords") or {}).get("base") or []
ok("F18 profile requirements>=5", len(pd.get("requirements") or []) >= 5)
ok("F18 keywords SQL/Python", any("SQL" in x for x in kw) and any("Python" in x for x in kw))

_, m = call("POST", "/api/discovery/mirror-input", {"session_id": sid, "requirement_id": "r1", "state": "have", "text": "用 SQL 做过留存分析"}, tok, 200)
ok("F18 mirror material", m["data"].get("saved") is True and m["data"].get("count", 0) >= 1)
_, a = call("POST", "/api/discovery/assemble", {"session_id": sid, "direction": "数据分析"}, tok, 200)
ok("F17 manifest no new version", a["data"].get("no_new_version") is True)
ok("F17 manifest answers", len((a["data"].get("manifest") or {}).get("answers") or []) >= 1)

# F18 mining gates: create 7 related captures
for i in range(7):
    call("POST", "/api/captures", {"transcript_text": f"项目 {i}：用 SQL 做数据分析，留存提升 {10+i}% 指标", "occurred_at": "2026-11-09T10:00:00Z"}, tok, 200)
    time.sleep(3.1)
_, mp = call("GET", "/api/mining/progress", None, tok, 200)
ok("F18 mining gate keys", all(k in mp["data"] for k in ["relevant_hits", "cooldown_days", "month_used"]))
ok("F18 mining ready", mp["data"].get("ready") is True)
_, mr = call("POST", "/api/mining/run", {}, tok, 200)
ok("F18 mining cards", mr["data"].get("ready") is True and len(mr["data"].get("cards") or []) >= 1)
_, ma = call("GET", "/api/mining/market-alert", None, tok, 200)
ok("F18 market zero LLM", ma["data"].get("zero_llm") is True)
_, ci = call("POST", "/api/coach/generate", {"text": "今天心情不好"}, tok, 200)
ok("F18 coach irrelevant zero card", ci["data"].get("generated") is False and ci["data"].get("reason") == "irrelevant")
call("POST", "/api/mining/attach", {}, tok, 402)
ok("F18 attach free 402", True)
print("v5.1 F17/F18 API assertions OK")
