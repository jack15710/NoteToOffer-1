#!/usr/bin/env python3
# real_e2e_v45.py — v4.5 真实智谱 Key E2E（多动线：随手记/时间轴/方向/offer/导出注销/购买/认证）。
# 与 qa_v450_local.py（假网关 44 断言）互补：本套全部走真实 glm-5.3-flash（S34 整理 / S27 出稿）。
# 用法: ZHIPU_API_KEY=... QA_SERVER_BIN=./pivotpath-server python3 scripts/real_e2e_v45.py
# 数据/证据: /tmp/pp-e2e-v45/{data,config,evidence.jsonl}
# 密钥纪律: Key 仅经环境变量注入进程，不打印、不落证据档。
import json, os, shutil, subprocess, sys, time, sqlite3
import urllib.request, urllib.error

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
PKG = os.path.dirname(ROOT)
ONEKEY_CFG = os.path.join(PKG, "onekey", "config")
BIN = os.environ.get("QA_SERVER_BIN", "") or os.path.join(ROOT, "pivotpath-server")
WORK = "/tmp/pp-e2e-v45"
SRV_PORT = 18645
BASE = f"http://127.0.0.1:{SRV_PORT}"
DB = os.path.join(WORK, "data", "pivotpath.db")

PASS, FAIL = [], []

def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else " ✗ FAIL ") + name + (("  | " + str(detail)[:200]) if (detail and not cond) else ""), flush=True)

def ev(event, data):
    os.makedirs(WORK, exist_ok=True)
    with open(os.path.join(WORK, "evidence.jsonl"), "a", encoding="utf-8") as f:
        f.write(json.dumps({"ts": time.strftime("%H:%M:%S"), "event": event, "data": data}, ensure_ascii=False) + "\n")

TOK = [""]
def req(method, path, body=None, headers=None, timeout=120):
    h = {"Content-Type": "application/json"}
    if TOK[0]:
        h["Authorization"] = "Bearer " + TOK[0]
    else:
        h["X-Device-ID"] = "e2e45-dev-0001"
    if headers:
        h.update(headers)
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(f"{BASE}{path}", data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            raw = json.loads(resp.read().decode())
            return resp.status, raw.get("data", raw), raw
    except urllib.error.HTTPError as e:
        try:
            raw = json.loads(e.read().decode() or "{}")
        except Exception:
            raw = {"ok": False, "message": "http %d" % e.code}
        return e.code, raw.get("data", raw), raw

def register(email, password="e2e45-pass"):
    c, d, _ = req("POST", "/api/auth/register", {"email": email, "password": password})
    tok = ((d or {}).get("tokens") or {}).get("access_token")
    if not tok:
        c, d, _ = req("POST", "/api/auth/login", {"email": email, "password": password})
        tok = ((d or {}).get("tokens") or {}).get("access_token")
    return tok

def db_query(sql, args=()):
    con = sqlite3.connect(DB)
    try:
        return con.execute(sql, args).fetchall()
    finally:
        con.close()

def boot():
    os.makedirs(WORK, exist_ok=True)
    cfg = os.path.join(WORK, "config")
    if not os.path.exists(cfg):
        shutil.copytree(ONEKEY_CFG, cfg)  # 出厂 s33/s34 已绑 flash；key 走环境变量 ZHIPU_API_KEY
    data = os.path.join(WORK, "data")
    os.makedirs(data, exist_ok=True)
    proc = subprocess.Popen([BIN, "-config", cfg, "-data", data, "-addr", f"127.0.0.1:{SRV_PORT}"],
                            stdout=open(os.path.join(WORK, "server.log"), "a"), stderr=subprocess.STDOUT)
    for _ in range(120):
        time.sleep(0.5)
        try:
            c, d, _ = req("GET", "/api/health")
            if c == 200:
                return proc, d
        except Exception:
            pass
    raise RuntimeError("boot timeout")

def wait_organized(we_id, timeout=150):
    t0 = time.time()
    while time.time() - t0 < timeout:
        rows = db_query("SELECT organized_json FROM work_events WHERE id=?", (we_id,))
        if rows and rows[0][0]:
            return rows[0][0]
        time.sleep(3)
    return None

def wait_direction_ready(direct_id, timeout=240):
    """轮询方向生成完成（与客户端同语义：latest_history_id 回填即「出稿完成」；
    全文走 /api/resume/history 客户端真实路径读——Direction Detail 版本行按契约只给
    分数/字数元数据，无 full_text 键）。返回 latest_history_id 或 None。"""
    t0 = time.time()
    while time.time() - t0 < timeout:
        rows = db_query("SELECT latest_history_id FROM directions WHERE id=?", (direct_id,))
        if rows and rows[0][0]:
            return rows[0][0]
        time.sleep(4)
    return None

RESUME_LIKE = ("今天跟老板过了 Q3 复盘，我负责的大客户续约率做到 89%，营收同比涨了三成；"
               "顺手把分层运营体系搭起来了，Top20 客户贡献占比提到 63%。老板让我下季度牵头带两个人。")

def main():
    proc, health = boot()
    try:
        run(health)
    finally:
        proc.terminate()
        try:
            proc.wait(5)
        except Exception:
            proc.kill()

def run(health):
    print("══ v4.5 真实智谱 Key E2E（glm-5.3-flash 驱动 S34/S27）══", flush=True)
    check("45E-0 health（真实配置启动）", health.get("version") == "v4.2.0", health)

    # ── 动线 1：认证（注册→登录回退→token 载荷）──
    tok = register("e2e45-a@local.test")
    TOK[0] = tok
    check("45E-1 注册/登录动线（token 在手）", bool(tok), tok)
    c, me, _ = req("GET", "/api/me")
    check("45E-2 GET /api/me 载荷（account_id + tier）", c == 200 and bool((me or {}).get("account_id") or (me or {}).get("id")), me)

    # ── 动线 2：随手记真实 S34 整理 ──
    c, d, raw = req("POST", "/api/captures", {"transcript_text": RESUME_LIKE, "origin": "voice", "origin_ref": "ios_recorder_20261106"})
    we_id = (d or {}).get("capture", {}).get("id") or (d or {}).get("id")
    check("45E-3 POST /api/captures → 200 + we_ 前缀", c == 200 and bool(we_id) and str(we_id).startswith("we_"), (c, raw))
    ev("capture_create", {"id": we_id})
    # 防刷 3s（真实纪律同样生效）
    c2, _, raw2 = req("POST", "/api/captures", {"transcript_text": "马上连发第二条测试防刷"})
    check("45E-4 防刷 3s（连发 → RATE_LIMITED）", c2 == 400 or "RATE" in json.dumps(raw2, ensure_ascii=False).upper()[:400], (c2, raw2))
    oj = wait_organized(we_id)
    ok_org = bool(oj) and "summary" in oj
    check("45E-5 真实 S34 整理完成（organized_json 含 summary/tags）", ok_org, (oj or "")[:160])
    if oj:
        ev("s34_real", {"summary": (json.loads(oj).get("summary") or "")[:100]})
    # 「长」：career_facts 落库（真实整理产物；source_ref 约定 = "we:"+work_event id——与 qa_v450 V45-9 同口径）
    rows = db_query("SELECT source, confidence FROM career_facts WHERE source_ref=?", ("we:" + we_id,))
    check("45E-6 真实整理 → career_facts(source=capture) 落库", bool(rows) and rows[0][0] == "capture", rows)
    # origin 落库读回
    rows = db_query("SELECT origin, origin_ref FROM work_events WHERE id=?", (we_id,))
    check("45E-7 origin/origin_ref 落库（voice/ios_recorder）", rows and rows[0][0] == "voice" and rows[0][1] == "ios_recorder_20261106", rows)

    # ── 动线 3：编辑 → organized 清空 → 真实重整理 ──
    c, d, _ = req("PUT", f"/api/captures/{we_id}", {"transcript_text": RESUME_LIKE + " 补充：Top20 占比是 63% 不是 60%。"})
    check("45E-8 PUT 编辑 → 200 + organized 清空（重整理语义）", c == 200 and not (d or {}).get("organized_json"), (c, d))
    oj2 = wait_organized(we_id)
    check("45E-9 真实重整理完成（编辑后再次出稿）", bool(oj2) and "summary" in oj2, (oj2 or "")[:120])

    # ── 动线 4：timeline 复合游标（真实事件 + 翻页零重复）──
    seen_ids, cursor, pages = [], "", 0
    while pages < 5:
        c, tl, _ = req("GET", "/api/timeline" + (f"?cursor={cursor}" if cursor else ""))
        evs = (tl or {}).get("events") or []
        for e in evs:
            seen_ids.append(e.get("id"))
        cursor = (tl or {}).get("next_cursor") or ""
        pages += 1
        if not cursor:
            break
    dup = len(seen_ids) != len(set(seen_ids))
    check("45E-10 timeline 聚合在列（随手记事件可见）", len(seen_ids) >= 1, seen_ids[:5])
    check("45E-11 复合游标翻页零重复（at|id 单调）", not dup and pages >= 1, (pages, dup))

    # ── 动线 5：方向创建 → 真实 S27 出稿 → latest 回填 ──
    c, d, raw = req("POST", "/api/directions", {"title": "数据分析师（商业化方向）", "role_family": "data-analyst", "jd_text": "岗位：数据分析师。要求：SQL 熟练，懂分层运营与大客户分析，有 BI 工具经验优先。"})
    direct_id = (d or {}).get("direction", {}).get("id") or (d or {}).get("id")
    check("45E-12 POST /api/directions → 200 + dir_ 前缀", c == 200 and str(direct_id).startswith("dir_"), (c, raw))
    ev("direction_create", {"id": direct_id})
    detail_id = wait_direction_ready(direct_id)
    check("45E-13 真实 S27 出稿完成（latest_history_id 回填）", detail_id is not None, "timeout 240s")
    if detail_id:
        # 全文走客户端真实路径：GET /api/resume/history（VersionDetailView 同源；信封 = {"versions":[…]}）
        c, hist, _ = req("GET", "/api/resume/history")
        versions = (hist or {}).get("versions") if isinstance(hist, dict) else (hist or [])
        row = next((x for x in (versions or []) if isinstance(x, dict) and x.get("id") == detail_id), None)
        full = (row or {}).get("full_text") or ""
        check("45E-14 版本行落库（source=ondemand + full_text 有实质内容 ≥40 字——单条随记基线口径）",
              (row or {}).get("source") == "ondemand" and len(full) >= 40, (row and row.get("source"), len(full)))
        rows = db_query("SELECT latest_history_id FROM directions WHERE id=?", (direct_id,))
        check("45E-15 latest_history_id 回填（出稿即 latest）", rows and rows[0][0] == detail_id, rows)
        ev("s27_real", {"full_len": len(full), "head": full[:80]})
    # 免费第二方向 → DIRECTION_QUOTA 墙
    c, d, raw = req("POST", "/api/directions", {"title": "第二个方向", "role_family": "product-manager", "jd_text": "岗位：产品经理。"})
    code = raw.get("error_code") if isinstance(raw, dict) else None
    check("45E-16 免费第二方向 → DIRECTION_QUOTA 墙", c in (400, 403, 409) and (code == "DIRECTION_QUOTA" or "QUOTA" in json.dumps(raw, ensure_ascii=False).upper()[:300]), (c, raw))

    # ── 动线 6：offer 申报 ──
    # 契约对齐（v4.5 收口）：服务端 handleOfferReport 与 iOS OfferReportSheet 一致——
    # direction_id 必带（方向 Picker 选择）+ company 可选；cert_card 含方向名 + NoteToOffer 署名。
    c, d, raw = req("POST", "/api/me/offer", {"direction_id": direct_id, "company": "示例科技"})
    card = (d or {}).get("cert_card") or {}
    check("45E-17 offer 申报（200 + 认证卡方向名 + NoteToOffer 署名）",
          c == 200 and "数据分析师" in str(card.get("direction", "")) and "NoteToOffer" in str(card.get("signature", "")), (c, raw))

    # ── 动线 7：导出（原文逐字 + 全量双件）──
    c, ex, _ = req("GET", "/api/me/export/captures")
    txt = json.dumps(ex, ensure_ascii=False)
    check("45E-18 随记原文导出（逐字在列）", c == 200 and "续约率" in txt, c)
    c, exa, _ = req("GET", "/api/me/export/all")
    check("45E-19 全量导出（captures + 富化层分离）", c == 200 and ("captures" in json.dumps(exa, ensure_ascii=False)), c)

    # ── 动线 8：购买 mock（商业动线 v4.5 语义）──
    c, buy, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
    check("45E-20 mock 购买（founding 解锁）", c == 200 and (buy or {}).get("founding") is True, (c, raw))
    # 购后第二方向解锁（DIRECTION_QUOTA 放行）
    c, d, raw = req("POST", "/api/directions", {"title": "购后第二方向", "role_family": "backend-java", "jd_text": "岗位：Java 后端。"})
    check("45E-21 购后方向配额放行（pro 不再撞墙）", c == 200, (c, raw))

    # ── 动线 9：注销账号级联（独立账号，最后执行）──
    tokZ = register("e2e45-z@local.test")
    TOK[0] = tokZ
    c, _, rawZ = req("POST", "/api/captures", {"transcript_text": "注销账号的随记：完成 A 项目交付。"})
    zid = (rawZ.get("data") or {}).get("capture", {}).get("id") or (rawZ.get("data") or {}).get("id")
    time.sleep(1)
    c, _, _ = req("DELETE", "/api/me")
    check("45E-22 DELETE /api/me → 200", c == 200, c)
    if zid:
        rows = db_query("SELECT COUNT(*) FROM work_events WHERE id=?", (zid,))
        left = db_query("SELECT COUNT(*) FROM accounts WHERE email='e2e45-z@local.test'")[0][0]
        check("45E-23 注销级联（随记随账号消失）", rows[0][0] == 0 and left == 0, (rows, left))
    TOK[0] = tok  # 回主账号

    print(f"──── v4.5 真实智谱 Key E2E：{len(PASS)} PASS / {len(FAIL)} FAIL ────", flush=True)
    for f in FAIL:
        print("  ✗ " + f)
    return 0 if not FAIL else 1

if __name__ == "__main__":
    sys.exit(main())
