#!/usr/bin/env python3
# repro_delete.py — 复现 V45-37 DELETE /api/me 级联失败，保留完整 srv.log。
import json, os, shutil, sqlite3, subprocess, sys, tempfile, time
import urllib.request, urllib.error

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)            # server/
BIN = os.path.join(ROOT, "pivotpath-server")
PORT = 18697

def req(method, path, body=None, tok=""):
    h = {"Content-Type": "application/json"}
    if tok: h["Authorization"] = "Bearer " + tok
    else: h["X-Device-ID"] = "repro-device-1"
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(f"http://127.0.0.1:{PORT}{path}", data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=30) as resp:
            raw = json.loads(resp.read().decode())
            return resp.status, raw.get("data", raw), raw
    except urllib.error.HTTPError as e:
        try: raw = json.loads(e.read().decode() or "{}")
        except Exception: raw = {}
        return e.code, raw.get("data", raw), raw

def db_query(tmp, sql, args=()):
    con = sqlite3.connect(os.path.join(tmp, "data", "pivotpath.db"), timeout=10)
    try:
        con.execute("PRAGMA busy_timeout=8000")
        return con.execute(sql, args).fetchall()
    finally: con.close()

tmp = tempfile.mkdtemp(prefix="pp-repro-del-")
cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg, dirs_exist_ok=True)
data = os.path.join(tmp, "data"); os.makedirs(data, exist_ok=True)
logf = open(os.path.join(tmp, "srv.log"), "w")
proc = subprocess.Popen([BIN, "-config", cfg, "-data", data, "-addr", f"127.0.0.1:{PORT}"],
                        stdout=logf, stderr=subprocess.STDOUT)
try:
    for _ in range(120):
        time.sleep(0.3)
        try:
            if req("GET", "/api/health")[0] == 200: break
        except Exception: pass

    c, d, _ = req("POST", "/api/auth/register", {"email": "repro@test.io", "password": "repro-pass-1", "device": "repro-dev"})
    tok = ((d or {}).get("tokens") or {}).get("access_token", "")
    print("register:", c, "tok?", bool(tok))

    # 造一点 v4.5 数据（capture + 方向 + 面试场）
    print("capture:", req("POST", "/api/captures", {"transcript_text": "复现用随记一条"}, tok=tok)[0])
    c, d, _ = req("POST", "/api/directions", {"title": "数据分析师", "role_family": "data-analyst"}, tok=tok)
    dir_id = d.get("id") or (d.get("direction") or {}).get("id", "")
    print("direction:", c, dir_id[:16] if dir_id else d)
    c, d, _ = req("POST", "/api/interview/sessions", {"mode": "drill", "type": "mini", "text_only": True}, tok=tok)
    print("session:", c, ((d or {}).get("session") or {}).get("id", "")[:16])

    time.sleep(1.0)
    acc_rows = db_query(tmp, "SELECT id FROM accounts WHERE email='repro@test.io'")
    acc_id = acc_rows[0][0] if acc_rows else ""
    c, d, raw = req("DELETE", "/api/me", tok=tok)
    print("DELETE /api/me:", c, raw)

    leftover = []
    for t in ["work_events", "career_facts", "directions", "resume_history", "interview_sessions", "sprints", "writeback_events", "claims"]:
        n = db_query(tmp, f"SELECT COUNT(*) FROM {t} WHERE account_id=?", (acc_id,))[0][0]
        if n: leftover.append((t, n))
    print("leftover:", leftover)
finally:
    proc.terminate()
    try: proc.wait(timeout=5)
    except Exception: proc.kill()
    logf.close()
    print("=== srv.log ===")
    print(open(os.path.join(tmp, "srv.log")).read()[:4000])
    print("(tmp:", tmp, ")")
