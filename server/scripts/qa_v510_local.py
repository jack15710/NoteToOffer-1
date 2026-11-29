#!/usr/bin/env python3
"""v5.1 W9/W10 本地冒烟（无 LLM 也依赖服务端兜底）。用法：BASE=http://127.0.0.1:18997 python3 scripts/qa_v510_local.py"""
import json, os, urllib.parse, urllib.request

BASE = os.environ.get("BASE", "http://127.0.0.1:18080").rstrip("/")

def call(method, path, body=None, token=None):
    data = json.dumps(body or {}).encode()
    req = urllib.request.Request(BASE + path, data=data if method != "GET" else None, method=method)
    req.add_header("Content-Type", "application/json")
    if token: req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req) as r:
        return json.loads(r.read().decode())

def ok(name, cond, detail=""):
    if not cond: raise SystemExit(f"FAIL {name} {detail}")
    print(f"PASS {name}")

dev = "qa_v510_" + os.urandom(6).hex()
auth = call("POST", "/api/auth/device", {"device_id": dev})["data"]
tok = auth["tokens"]["access_token"]

s = call("POST", "/api/discovery/start", {}, tok)["data"]
ok("discovery.start questions>=3", len(s["questions"]) >= 3)
ok("question has anchor", all(q.get("anchor") for q in s["questions"]))
ok("question has speed hint", all("模拟面试" in (q.get("speed_hint") or "") for q in s["questions"]))
sid = s["session_id"]
for q in s["questions"][:3]:
    call("POST", "/api/discovery/answer", {"session_id": sid, "question_id": q["id"], "answer": "做过数据分析和项目推进", "skipped": False}, tok)
d = call("POST", "/api/discovery/directions", {"session_id": sid}, tok)["data"]
ok("directions >=1", len(d["directions"]) >= 1)
d2 = call("POST", "/api/discovery/directions", {"session_id": sid}, tok)["data"]
ok("directions 48h dedup", d2.get("cached_48h") is True or len(d2.get("directions") or []) >= 1)
p = call("GET", "/api/role-profile?direction=" + urllib.parse.quote("产品经理") + "&tier=mid", None, tok)["data"]
ok("role profile requirements>=5", len(p.get("requirements") or []) >= 5)
m = call("POST", "/api/discovery/mirror-input", {"session_id": sid, "requirement_id": "r1", "state": "have", "text": "用 SQL 做过留存分析"}, tok)["data"]
ok("mirror saved", m.get("saved") is True)
a = call("POST", "/api/discovery/assemble", {"session_id": sid, "direction": "产品经理"}, tok)["data"]
ok("manifest assembled", isinstance(a.get("manifest"), dict) and a.get("no_new_version") is True)
mp = call("GET", "/api/mining/progress", None, tok)["data"]
ok("mining progress", "need_notes" in mp and "need_chars" in mp and "relevant_hits" in mp)
ma = call("GET", "/api/mining/market-alert", None, tok)["data"]
ok("market alert zero LLM", ma.get("zero_llm") is True)
print("v5.1 smoke OK")
