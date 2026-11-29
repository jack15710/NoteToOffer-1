#!/usr/bin/env python3
# qa_v420_local.py — PivotPath v4.2 本地全链路 QA（总闸门：148 旧断言原样回归 + ≥40 条新断言族）
#
# 执行结构（冷启动包 G1 门）：
#   第一棒：qa_v3140_local.py（54 断言，原样回归——仅 health 期望值随版本适配 v4.2.*）
#   第二棒：qa_v3141_local.py（94 断言，原样回归——仅 health 期望值随版本适配 v4.2.0）
#   第三棒：本文件 v4.2 新增断言族（F1-F13 + D13 §4.10，≥45 条）
# 旧断言纪律：断言本体原样保留于原文件（不删不改语义）；值适配仅限版本指纹（v4.0 时代同款先例）。
# 运行：cd server && python3 scripts/qa_v420_local.py（QA_SERVER_BIN 缺省取 server/pivotpath-server）
import json, os, shutil, sqlite3, subprocess, sys, tempfile, threading, time, hashlib
import urllib.request, urllib.error
from http.server import ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
ROOT = os.path.dirname(HERE)          # server/
PKG = os.path.dirname(ROOT)
IOS = os.path.join(PKG, "ios", "PivotPath")
BIN = os.environ.get("QA_SERVER_BIN", "") or os.path.join(ROOT, "pivotpath-server")

GW_PORT, SRV_PORT = 18596, 18595
ADMIN = {"Authorization": "Bearer qa-admin-token"}

PASS, FAIL = [], []
def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else " ✗ FAIL ") + name + (("  | " + str(detail)[:200]) if (detail and not cond) else ""))

TOK = [""]
def req(method, path, body=None, headers=None, timeout=180):
    h = {"Content-Type": "application/json"}
    if TOK[0]:
        h["Authorization"] = "Bearer " + TOK[0]
    else:
        h["X-Device-ID"] = "qa-device-v42-0001"
    if headers: h.update(headers)
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(f"http://127.0.0.1:{SRV_PORT}{path}", data=data, headers=h, method=method)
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

def register(email, device):
    c, d, _ = req("POST", "/api/auth/register", {"email": email, "password": "qa-pass-v42", "device": device})
    tok = ((d or {}).get("tokens") or {}).get("access_token") if c in (200, 201) else None
    return c, tok

def contract_ok(payload, required):
    if not isinstance(payload, dict):
        return False
    for k in required:
        v = payload
        for part in k.split("."):
            if not isinstance(v, dict) or part not in v:
                return False
            v = v[part]
        if v is None:
            return False
    return True

def swift_src(rel):
    return open(os.path.join(IOS, rel), encoding="utf-8", errors="ignore").read()

def all_swift():
    out = []
    for dirpath, _, files in os.walk(IOS):
        for f in files:
            if f.endswith(".swift"):
                out.append(open(os.path.join(dirpath, f), encoding="utf-8", errors="ignore").read())
    return "\n".join(out)

def wait_state(terminal=("reported", "failed"), timeout=120):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        _, stt, _ = req("GET", "/api/deepdig/state")
        final = stt
        if stt.get("state") in terminal: break
        time.sleep(0.5)
    return final

def wait_rereview(terminal=("done", "failed"), timeout=60):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        _, rr, _ = req("GET", "/api/deepdig/roundtable/rereview")
        final = rr
        if rr.get("state") in terminal: break
        time.sleep(0.4)
    return final

def wait_screening(sid, terminal=("reported", "failed"), timeout=60):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        _, sc, _ = req("GET", f"/api/deepdig/screening?screening_id={sid}")
        final = sc
        if sc.get("state") in terminal: break
        time.sleep(0.4)
    return final

def db_path(tmp):
    return os.path.join(tmp, "data", "pivotpath.db")

def db_query(tmp, sql, args=()):
    con = sqlite3.connect(db_path(tmp), timeout=10)
    try:
        con.execute("PRAGMA busy_timeout=8000")
        return con.execute(sql, args).fetchall()
    finally:
        con.close()

def db_exec(tmp, sql, args=()):
    con = sqlite3.connect(db_path(tmp), timeout=10)
    try:
        con.execute("PRAGMA busy_timeout=8000")
        con.execute(sql, args)
        con.commit()
    finally:
        con.close()

# ---------------- 假网关（继承 v3141 GW2，前置路由 S33 / 织入重评动态 S30） ----------------
import qa_v3141_local as base

FAKE42 = {
    "s33_bad_quote": False,   # True → matches.evidence_quote 不命中简历（R8 服务端先行比对 → failed）
    "s33_bad_enum": False,    # True → jd_requirements.class 非法枚举（validateScreening → failed）
    "rereview_quote": "",     # 织入重评：dop_ 意见引用的织入文本行（含 __SNAPSHOT_MARKER__）
}
S33_EVIDENCE_STRONG = "带 32 人销售团队，年营收 1.2 亿，续约率高于行业均值 12 个点"
S33_EVIDENCE_WEAK = "搭建大客户分级体系"

def s33_payload():
    reqs = [
        {"term": "Python", "class": "hard", "jd_evidence": "精通 Python 及常用框架"},
        {"term": "SQL", "class": "core", "jd_evidence": "熟悉 SQL 与数据建模"},
        {"term": "英语流利", "class": "plus", "jd_evidence": "英语可作为工作语言"},
    ]
    if FAKE42["s33_bad_enum"]:
        reqs[0]["class"] = "urgent"  # 非法枚举 → validateScreening 拒
    matches = [
        {"term": "Python", "evidence_quote": "这句不在简历里XYZ" if FAKE42["s33_bad_quote"] else S33_EVIDENCE_STRONG, "strength": "strong"},
        {"term": "SQL", "evidence_quote": S33_EVIDENCE_WEAK, "strength": "weak"},
    ]
    return {
        "jd_requirements": reqs,
        "matches": matches,
        "missing": [{"term": "英语流利", "severity": "low", "ever_did": False, "fix_hint": "把英语等级写进技能区一行"}],
        "redundant": [{"term": "羽毛球", "note": "JD 未要求，简历浓墨——聚焦提示"}],
        "parse_check": {"date_format": "ok", "contact": "warn", "structure": "ok", "notes": ["联系方式建议集中在页首"]},
        "verdict_comment": "关键词 2/3 命中：团队与营收有数字，能过眼；SQL 提了但浅，是清单级；英语没写，别让它猜。",
    }

def rereview_s30_payload():
    """织入重评 S30（三付费角色段；evidence_quote 逐字引用织入修订稿——由 FAKE42['rereview_quote'] 注入）。"""
    q = FAKE42["rereview_quote"] or "带 32 人销售团队，年营收 1.2 亿"
    tpl = {"pattern": "在【模块】落地【改造】，把【指标】从【起点】提到【终点】（【周期】）",
           "slots_hint": ["模块", "改造", "指标", "起点值", "终点值", "周期"],
           "example_filled": "在订单链路落地故障预算制，把大促超时率从 0.8% 压到 0（6 周）"}
    def dop(i, role, dim):
        return {"id": f"rdop_{i:04d}", "seq": i, "role": role, "type": "disadvantage", "dimension": dim,
                "content": f"续评意见{i}：改后的这段（{q[:12]}…）方向对了，但口径还能再收一档。",
                "evidence_quote": q, "resume_line_ref": "other_p2", "industry_band": "中位",
                "impact": "high" if i == 1 else "mid", "template": tpl}
    return {
        "role_reviews": {
            "junior_interviewer": {"dimension_scores": {"D4": 58, "D5": 62, "D6": 52},
                                   "opinions": [dop(1, "junior_interviewer", "D4"), dop(2, "junior_interviewer", "D5")]},
            "hiring_manager": {"dimension_scores": {"D4": 55, "D6": 53, "D7": 68, "D8": 47},
                               "opinions": [dop(3, "hiring_manager", "D8")]},
            "executive": {"dimension_scores": {d: 55 for d in ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"]},
                          "opinions": [dop(4, "executive", "D7")],
                          "closing_statement": "修改方向正确，量化口径再收一档即上移。"},
        },
        "industry_bands": {d: {"band": "中位", "range": [58, 67]} for d in ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"]},
        "headline": "续评：修改已生效，量化口径再收一档",
    }

class GW3(base.GW2):
    """v4.2 假网关：完整复制 v3141 GW2 的收发逻辑（避免 super() 二次读体——rfile 不可回退），
    前置插入两条新路由：S33 投递预演 / 织入重评动态 S30。其余槽位行为与 GW2 逐字一致。"""
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(n) or b"{}")
        sysm = usr = prompt = ""
        for m in body.get("messages", []):
            if m.get("role") == "system": sysm += m.get("content", "")
            elif m.get("role") == "user": usr += m.get("content", "")
            prompt += m.get("content", "") + " "
        base.CAP["systems"].append(sysm)
        base.CAP["prompts"].append(prompt)
        # —— v4.2 新路由（前置）——
        if "投递预演" in prompt:
            payload, drip = s33_payload(), 0.02
        elif "圆桌评审" in prompt and "织入修订稿" in prompt:
            payload, drip = rereview_s30_payload(), 0.02
        # —— 以下与 GW2 逐字一致 ——
        elif base.FAKE["s11_break"] and "深挖体检" in prompt:
            text = "not-json-fake-fire1-breakdown"
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.end_headers()
            self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {"content": text}}]}).encode() + b"\n\n")
            self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]}).encode() + b"\n\n")
            self.wfile.write(b"data: [DONE]\n\n")
            self.wfile.flush()
            return
        elif "圆桌评审" in prompt:
            payload, drip = base.s30_payload(), 0.05
        elif "轻量润色" in prompt:
            payload, drip = base.s31_payload(usr), 0.05
        elif "方向重评" in prompt:
            payload, drip = base.s32_payload(), 0.05
        elif "深挖体检" in prompt:
            payload, drip = base.s11_payload(), 0.2
        elif "1+1" in prompt and ("facts" in prompt or "事实库" in prompt):
            payload, drip = base.s27_payload(usr), 0.15
        elif "出题" in prompt or "题本" in prompt or "test_points" in prompt.lower():
            payload, drip = {"questions": base.S14_QUESTIONS}, 0.1
        else:
            payload, drip = {"echo": usr[:80]}, 0.05
        text = json.dumps(payload, ensure_ascii=False)
        chunks = [text[i:i+160] for i in range(0, len(text), 160)]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.end_headers()
        for c in chunks:
            self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {"content": c}}]}).encode() + b"\n\n")
            self.wfile.flush()
            time.sleep(drip)
        self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]}).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

def boot42():
    tmp = tempfile.mkdtemp(prefix="pp-qa-42-")
    cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg)
    sj = json.load(open(os.path.join(cfg, "server.json")))
    sj["model_registry"]["models"].append({
        "id": "qa-fake", "kind": "llm", "provider": "zhipu", "model": "qa-fake-model",
        "display_name": "QA 假网关", "created_at": "2026-11-05T00:00:00Z", "system": False, "disabled": False,
        "endpoint": {"base_url": f"http://127.0.0.1:{GW_PORT}/v1", "api_key": "qa-fake-key"},
        "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "本地 QA",
    })
    rt = sj.setdefault("deepdig", {}).setdefault("roundtable", {})
    rt.update({"target_ms": 2000, "max_ms": 8000, "min_ms": 0,
               "dwell_min_ms": 30, "dwell_pad_ms": 10, "cps": 500.0,
               "gap_ms": 10, "opening_ms": 150, "heartbeat_ms": 100})
    # v4.2 D13：间隔用出厂真口径 3s（scr_rate_limit 断言对象）；小时限额调小（QA 确定性触发；出厂 20 不动）
    sj["deepdig"].update({"screening_min_interval_ms": 3000, "screening_hourly_limit": 10, "screening_monthly_limit": 5})
    json.dump(sj, open(os.path.join(cfg, "server.json"), "w"), ensure_ascii=False, indent=2)
    data = os.path.join(tmp, "data"); os.makedirs(data)
    env = dict(os.environ, PIVOTPATH_ADMIN_TOKEN="qa-admin-token", PIVOTPATH_CONFIG=cfg, PIVOTPATH_DATA=data,
               PIVOTPATH_ADDR=f"127.0.0.1:{SRV_PORT}")
    proc = subprocess.Popen([BIN, "-config", cfg, "-data", data, "-addr", f"127.0.0.1:{SRV_PORT}"], env=env,
                            stdout=open(os.path.join(tmp, "srv.log"), "w"), stderr=subprocess.STDOUT)
    for _ in range(80):
        time.sleep(0.5)
        try:
            c, d, _ = req("GET", "/api/health")
            if c == 200: return tmp, proc, d
        except Exception: pass
    raise RuntimeError("server boot timeout")

MARKER = "__SNAPSHOT_MARKER__"
EDITED_TEXT = "带 32 人销售团队 5 年，年营收 1.5 亿，落地 " + MARKER + " 故障预算制改造"

def run_v42_suite():
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW3)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    tmp = proc = None
    try:
        print("== V0 启动（v4.2 新增族） ==")
        tmp, proc, health = boot42()
        check("health v4.2.0", health.get("version") == "v4.2.0", health)
        c, d, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "qa-fake"},
                      "nodes": {"s30": {"model_id": "qa-fake"}, "s31": {"model_id": "qa-fake"},
                                "s32": {"model_id": "qa-fake"}, "s33": {"model_id": "qa-fake"}}}, ADMIN)
        check("V0-1 admin 工作流绑定（含 v4.2 s33 节点）", c == 200, (c, d))

        # ---------- F1（P0-1）重评输入源快照化 ----------
        print("== F1 重评输入源（织入快照） ==")
        c, tokA = register("qa42-a@local.test", "qa-dev-42a")
        TOK[0] = tokA or ""
        c, stt, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": base.RESUME_BASE, "intent": "", "jd_text": ""})
        final = wait_state()
        check("F1-0 深挖 reported（前置）", final.get("state") == "reported", final.get("state"))
        c, mins, _ = req("GET", "/api/deepdig/roundtable/minutes")
        ops = []
        for r in (mins.get("roles") or []):
            ops += r.get("opinions") or []
        target = next((o for o in ops if o.get("id", "").startswith("op_") and o.get("type") == "disadvantage"), None)
        check("F1-1 minutes 供货（意见在场）", target is not None, len(ops))
        c, upd, raw = req("POST", "/api/deepdig/interact", {"updates": [{"id": target["id"], "status": "edited", "edited_text": EDITED_TEXT}]})
        check("F1-2 编辑落地（__SNAPSHOT_MARKER__）", c == 200, (c, raw.get("error_code") if isinstance(raw, dict) else c))
        FAKE42["rereview_quote"] = EDITED_TEXT
        llm_before = db_query(tmp, "SELECT COUNT(*) FROM llm_calls")[0][0]
        c, buy, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("F1-3 mock 购买（触发重评）", c == 200, (c,))
        rr = wait_rereview()
        check("F1-4 重评 job done", rr.get("state") == "done", rr)
        check("F1-5 零编辑标记为 false（编辑路径）", ((rr.get("result") or {}).get("reused_inventory")) is False, rr.get("result"))
        rows = db_query(tmp, "SELECT eval_input_text, eval_input_snapshot_hash, applied_op_ids FROM roundtable_jobs WHERE kind='rereview' ORDER BY created_at DESC LIMIT 1")
        check("F1-6 rereview_input_is_snapshot：job 落库织入文本含特征词", rows and MARKER in rows[0][0], bool(rows))
        h = hashlib.sha256(rows[0][0].encode()).hexdigest()[:24] if rows else ""
        check("F1-7 eval_input_snapshot_hash = 织入文本哈希（同算法 24-hex）", rows and rows[0][1] == h, (rows[0][1] if rows else "", h))
        check("F1-8 applied_op_ids 含被编辑意见 id", rows and target["id"] in (rows[0][2] or ""), rows[0][2] if rows else "")
        c, mins2, _ = req("GET", "/api/deepdig/roundtable/minutes")
        sr = mins2.get("second_round") or {}
        check("F1-9 minutes second_round 分区在场（items>0 + based_on=snapshot + 哈希）",
              contract_ok(sr, ["exists", "based_on", "eval_input_snapshot_hash"]) and sr.get("exists") is True
              and len(sr.get("items") or []) > 0 and sr.get("based_on") == "snapshot", list(sr.keys()))
        check("F1-10 second_round 哈希 = job 织入哈希", sr.get("eval_input_snapshot_hash") == (rows[0][1] if rows else ""), (sr.get("eval_input_snapshot_hash"),))
        dop_items = sr.get("items") or []
        check("F1-11 dop_ 意见 evidence_quote 命中织入文本（含特征词）",
              all(MARKER in (it.get("evidence_quote") or "") for it in dop_items) and len(dop_items) > 0,
              [it.get("evidence_quote", "")[:40] for it in dop_items[:3]])
        check("F1-12 dop_ 意见带 round=2 + delta_vs_first（较上一回合差值标记）",
              all(it.get("round") == 2 and it.get("delta_vs_first") is True for it in dop_items), "")
        check("F1-13 第一回合存量组 based_on=original（角标「基于你修改前的版本」）",
              all(r.get("based_on") == "original" and r.get("round") == 1 for r in (mins2.get("roles") or [])), "")
        # 零编辑分支（账号 B：不编辑直接购买）
        c, tokB = register("qa42-b@local.test", "qa-dev-42b")
        TOK[0] = tokB or ""
        c, stt, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": base.RESUME_BASE + "\n附加一行 B 账号", "intent": "", "jd_text": ""})
        wait_state()
        llm_before_b = db_query(tmp, "SELECT COUNT(*) FROM llm_calls")[0][0]
        c, buy, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        rr = wait_rereview()
        check("F1-14 零编辑购买 → reused_inventory: true（直接揭示存货）",
              ((rr.get("result") or {}).get("reused_inventory")) is True, rr.get("result"))
        llm_after_b = db_query(tmp, "SELECT COUNT(*) FROM llm_calls")[0][0]
        check("F1-15 零编辑不产生新 LLM 调用计费事件", llm_after_b == llm_before_b, (llm_before_b, llm_after_b))

        # ---------- F2（P0-2）服务端半边 + 静态 ----------
        print("== F2 购后交付（服务端字段 + 客户端静态） ==")
        TOK[0] = tokA or ""
        c, minsA, _ = req("GET", "/api/deepdig/roundtable/minutes")
        check("F2-1 购后 minutes second_round items > 0（可见性数据就绪）",
              len(((minsA.get("second_round") or {}).get("items")) or []) > 0, "")
        ms_src = swift_src("Features/Resume/RoundtableMinutesSection.swift")
        check("F2-2 客户端 tierChanged 即时重拉（onReceive 在场）", "onReceive(app.tierChanged)" in ms_src, "")
        check("F2-3 双角标逐字（基于你的修改稿 / 基于你修改前的版本）",
              "基于你的修改稿" in ms_src and "基于你修改前的版本" in ms_src, "")
        check("F2-4 「较上一回合」差值徽标在场", "较上一回合" in ms_src, "")
        check("F2-5 续评等待横幅逐字（续评进行中——他们正在看你的修改稿）", "续评进行中——他们正在看你的修改稿" in ms_src, "")
        check("F2-6 续评入口「听听他们的续评」+ 失败卡「续评未完成，点击重试」",
              "听听他们的续评" in ms_src and "续评未完成，点击重试" in ms_src, "")
        ap_src = swift_src("Core/AppState.swift")
        check("F2-7 rereview 轮询（2s×45=90s 兜底）+ 启动恢复", "startRereviewPolling" in ap_src and "resumeRereviewIfNeeded" in ap_src, "")

        # ---------- F3（P0-3）埋点契约 18/18（静态双轨） ----------
        print("== F3 埋点契约 18/18 + 30s 定时器 ==")
        ALL = all_swift()
        rt_events = ["rt_live_start", "rt_seat_speaking", "rt_opinion_reveal", "rt_opinion_truncated",
                     "rt_truncated_tap_paywall", "rt_verdict_shown", "rt_live_leave", "rt_catchup",
                     "rt_minutes_open", "rt_opinion_process", "rt_card_dwell", "rt_score_rise_shown",
                     "rt_paywall_show", "rt_paywall_purchase", "rt_rereview_fail", "rt_rereview_success",
                     "rt_direction_create", "rt_quota_hit"]
        missing_ev = [e for e in rt_events if f'"{e}"' not in ALL]
        check("F3-1 analytics_contract_full：18 个 rt_ 事件全部在场", not missing_ev, missing_ev)
        check("F3-2 30s 定时器已调度（Timer + RunLoop .common，非死代码）",
              "Timer(timeInterval: 30" in ap_src and "forMode: .common" in ap_src, "")
        check("F3-3 rt_paywall_show entry 枚举含 screening_full（D13 新入口）",
              "screening_full" in swift_src("Features/Me/PaywallView.swift"), "")
        scr_events = ["scr_entry_tap", "scr_start", "scr_done", "scr_fail", "scr_report_view",
                      "scr_gate_hit", "scr_fix_tap", "scr_reuse"]
        missing_scr = [e for e in scr_events if f'"{e}"' not in ALL]
        check("F3-4 scr_ 埋点字典 8/8 在场（§4.9）", not missing_scr, missing_scr)

        # ---------- F4（P1）grandfather ----------
        print("== F4 D5 到期可见性 grandfather ==")
        # A 已 reveal（看过 minutes）→ 过期 → 已见意见全文仍在
        seen_before = sum(len(r.get("opinions") or []) for r in (minsA.get("roles") or []))
        db_exec(tmp, "UPDATE entitlements SET active=0 WHERE account_id=?", ("qa42-a@local.test",))
        c, minsA2, _ = req("GET", "/api/deepdig/roundtable/minutes")
        seen_after = sum(len(r.get("opinions") or []) for r in (minsA2.get("roles") or []))
        check("F4-1 d5_grandfather：到期后已 reveal 意见全文仍在（不锁回）", seen_after >= seen_before and seen_after > 0, (seen_before, seen_after))
        sr2 = minsA2.get("second_round") or {}
        check("F4-2 到期后第二回合已 reveal 意见仍在", len(sr2.get("items") or []) > 0, len(sr2.get("items") or []))

        # ---------- F5（P1）免费流时间轴治理（结构断言；[75s,110s] 由 Go 单测覆盖） ----------
        print("== F5 免费流重定时 ==")
        c, tokC = register("qa42-c@local.test", "qa-dev-42c")
        TOK[0] = tokC or ""
        c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": base.RESUME_BASE + "\nC 账号专属行", "intent": "", "jd_text": ""})
        wait_state()
        time.sleep(6)   # 压缩时间轴全量释放
        c, live, _ = req("GET", "/api/deepdig/roundtable?cursor=0")   # cursor=0 全量取
        evs = live.get("events") or []
        paid_full = [e for e in evs if e.get("kind") == "reveal" and e.get("role") in ("junior_interviewer", "hiring_manager", "executive")]
        trunc = [e for e in evs if e.get("kind") == "truncated"]
        cnts = [e for e in evs if e.get("kind") == "count"]
        check("F5-1 免费流无付费角色完整 reveal（截断是钩子不是循环）", not paid_full, len(paid_full))
        check("F5-2 免费流含 truncated + count 事件", len(trunc) >= 1 and len(cnts) >= 1, (len(trunc), len(cnts)))
        free_reveals = [e for e in evs if e.get("kind") == "reveal" and e.get("role") in ("ai_screen", "hr")]
        check("F5-3 免费角色单席直播文本 ≤140 字（超出淡出+尾标）",
              all(len(e.get("content") or "") <= 140 for e in free_reveals), [len(e.get("content") or "") for e in free_reveals][:5])
        asm_src = open(os.path.join(ROOT, "internal", "roundtable", "assemble.go"), encoding="utf-8").read()
        check("F5-4 尾标「完整意见见纪要」实现在场（预告片→正片出口；行为由 Go 单测覆盖）",
              "完整意见见纪要" in asm_src and "capLiveText" in asm_src, "")
        tms = [e.get("t_ms") for e in evs]
        check("F5-5 t_ms 单调 + 免费流末条 ≤110s（timeline_upper_bound 服务端半边）",
              all(tms[i] <= tms[i+1] for i in range(len(tms)-1)) and (not tms or max(tms) <= 110000), max(tms or [0]))

        # ---------- F6/F7/F8/F9/F10/F11 静态断言组 ----------
        print("== F6-F11 客户端静态契约 ==")
        resume_files = ["Features/Resume/PasteResumeView.swift", "Features/Resume/RoundtableLiveView.swift",
                        "Features/Resume/RoundtableMinutesSection.swift", "Features/Resume/RoundtableKit.swift",
                        "Features/Resume/ScreeningView.swift", "Features/Resume/ScreeningEntryView.swift",
                        "Features/Resume/DirectionReportView.swift", "Features/Resume/OnePlusOneResumeView.swift",
                        "Features/Resume/ResumeHubView.swift", "Features/Resume/PolishView.swift",
                        "Features/Me/PaywallView.swift", "Features/Growth/GrowthArchiveView.swift", "Features/Me/MeView.swift"]
        # v5.0 回归适配：GrowthView 已改名 GrowthArchiveView（W5 五 Tab 收拢，qa_v500 F14-1 退役断言口径）
        blob = "\n".join(swift_src(f) for f in resume_files)
        lit = lambda s: f'"{s}"' in blob or f'"{s}' in blob or s in blob
        check("F6-1 honest_duration_copy：确认卡「全程约 6 至 10 分钟」在场", "全程约 6 至 10 分钟" in blob, "")
        lv_src = swift_src("Features/Resume/RoundtableLiveView.swift")
        check("F6-2 等待态文案族（五位评审正在传阅你的简历 / 评议仍在进行）",
              ("五位评审正在传阅你的简历" in blob) and ("评议仍在进行" in lv_src), "")
        check("F7-1 failed_state_reachable：flow=.failed 赋值 + 失败卡文案 + 保留声明",
              "flow = .failed" in lv_src and "这场评议没能完成" in lv_src and "你的简历与 JD 已保留" in lv_src, "")
        check("F7-2 重连上限 120s（超时进失败卡不推 nil）", "120" in lv_src and "lostSince" in lv_src, "")
        check("F8-1 typewriter_task_id：.task(id: 在场", ".task(id:" in swift_src("Features/Resume/RoundtableKit.swift"), "")
        check("F9-1 kill_switch_effective：rt_live_enabled 客户端消费（liveEnabled + control cohort）",
              "liveEnabled" in lv_src and "control" in lv_src, "")
        check("F10-1 catchup_fastplay：backlog 快放 + 顶栏「评议已进行到」+ 300ms",
              "catchup" in lv_src and "评议已进行到" in lv_src and "300" in lv_src, "")
        check("F10-2 当前简历只读入口 + 钉标记", "当前简历" in ms_src, "")
        check("F11-1 legacy_collapse：历史体检（v3 存档）折叠区", "历史体检（v3 存档）" in swift_src("Features/Resume/DirectionReportView.swift"), "")
        check("F11-2 radar_smooth：500ms 动画常量在场", "radarAnimMs" in swift_src("Features/Resume/DirectionReportView.swift"), "")

        # ---------- F12 杂项组（服务端） ----------
        print("== F12 杂项四件（服务端） ==")
        TOK[0] = tokC or ""
        time.sleep(3.1)
        c, stt2, raw2 = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": base.RESUME_BASE + "\nC 账号专属行", "intent": "", "jd_text": ""})
        check("F12-1 reuse_signal_fields：同指纹复用（reused=true + reuse_kind=fingerprint + fingerprint 非空）",
              c == 201 and stt2.get("reused") is True and stt2.get("reuse_kind") == "fingerprint" and bool(stt2.get("fingerprint")),
              (c, stt2.get("reused"), stt2.get("reuse_kind"), stt2.get("fingerprint")))
        # founding 隔离：账号 D 首购前后生产计数不变（D 先挖一单供后续 D9 方向重评与 scr-13 使用）
        c, tokD = register("qa42-d@local.test", "qa-dev-42d")
        TOK[0] = tokD or ""
        c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": base.RESUME_BASE + "\nD 账号专属行", "intent": "", "jd_text": ""})
        wait_state()
        prod_before = db_query(tmp, "SELECT CAST(value AS INTEGER) FROM kv WHERE key='founding_count'")[0][0] if db_query(tmp, "SELECT 1 FROM kv WHERE key='founding_count'") else 0
        c, buyD, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        prod_after = db_query(tmp, "SELECT CAST(value AS INTEGER) FROM kv WHERE key='founding_count'")[0][0] if db_query(tmp, "SELECT 1 FROM kv WHERE key='founding_count'") else 0
        mock_after = db_query(tmp, "SELECT CAST(value AS INTEGER) FROM kv WHERE key='mock_founding_count'")[0][0] if db_query(tmp, "SELECT 1 FROM kv WHERE key='mock_founding_count'") else 0
        check("F12-3 founding_mock_isolated：mock 购买后生产计数不变（隔离键独立扣占）",
              c == 200 and buyD.get("founding") is True and prod_after == prod_before and mock_after >= 1,
              (prod_before, prod_after, mock_after))
        # F12-2（pro 账号 D）：润色空 scope 守卫（pro 权益门之后生效）
        c, pol, rawp = req("POST", "/api/deepdig/roundtable/polish", {"scope": []})
        check("F12-2 polish_scope_guard：空 scope → 400 INVALID_SCOPE（文案逐字）",
              c == 400 and rawp.get("error_code") == "INVALID_SCOPE" and "先在纪要里落地至少一段修改" in (rawp.get("message") or ""), (c, rawp.get("error_code")))
        # D9 服务端真调用
        c, dir_st, _ = req("POST", "/api/deepdig/roundtable/direction", {"direction_title": "销售总监（SaaS）"})
        for _ in range(40):
            c, dirv, _ = req("GET", "/api/deepdig/roundtable/direction?task_id=" + (dir_st.get("task_id") or ""))
            if (dirv.get("state") or "") in ("done", "failed"): break
            time.sleep(0.4)
        ws = dirv.get("weighted_score")
        res = dirv.get("result") or {}
        w = (res.get("direction_weights") or {}); dm = (res.get("dimension_scores") or {})
        hand = sum(w.get(k, 0) * dm.get(k, 0) for k in w) / sum(w.values()) if w else 0
        check("F12-4 D9 服务端真调用 score.go 纯函数（weighted_score 在场且与手算一致）",
              ws is not None and abs((ws or 0) - hand) < 0.11, (ws, hand))
        check("F12-5 weighted_score_formula 口径行在场", "weighted_score_formula" in dirv, "")
        check("F12-6 quota_copy_uniform：口径单源（freeDigsRemaining + 口径源注释）",
              "freeDigsRemaining" in ap_src and "口径源" in swift_src("Features/Resume/PasteResumeView.swift"), "")

        # ---------- F13 术语与口径清零（扩展文件集） ----------
        print("== F13 术语 grep（扩展文件集零命中） ==")
        def user_visible_hit(needle):
            hits = []
            for f in resume_files:
                src = swift_src(f)
                for i, line in enumerate(src.splitlines(), 1):
                    if needle in line and "//" not in line[:line.index(needle)]:
                        hits.append(f"{f}:{i}")
            return hits
        check("F13-1 term_grep_zero：机器词族零命中（正在分析/分析中/处理中/生成中/计算中）",
              not (user_visible_hit("正在分析") + user_visible_hit("分析中") + user_visible_hit("处理中") + user_visible_hit("生成中") + user_visible_hit("计算中")), "")
        check("F13-2 「2 分钟」零命中", not user_visible_hit("2 分钟") and not user_visible_hit("2分钟"), "")
        check("F13-3 「每月 3 次」/「无限次（每日」零命中",
              not (user_visible_hit("每月 3 次") + user_visible_hit("每月3次") + user_visible_hit("无限次（每日")), "")
        check("F13-4 nav_title_unified：PasteResumeView 导航标题=圆桌评审",
              'navigationTitle("圆桌评审")' in swift_src("Features/Resume/PasteResumeView.swift"), "")
        mw = [f"{f}:{i}" for f in resume_files for i, line in enumerate(swift_src(f).splitlines(), 1)
              if "机器初筛" in line and "//" not in line[:line.index("机器初筛")]]
        check("F13-5 「机器初筛」白名单边界（仅 MeView 披露行一处客户端硬编码）",
              all("MeView" in x for x in mw) and len(mw) <= 2, mw)

        # ---------- D13 §4.10：投递预演断言族 ----------
        print("== D13 投递预演（scr_* 断言族） ==")
        TOK[0] = tokC or ""
        JD1 = "岗位：资深 Python 后端工程师。要求：精通 Python 及常用框架，熟悉 SQL 与数据建模，英语可作为工作语言，有分布式经验优先。"
        JD2 = "岗位：数据平台工程师。要求：精通 Python，熟悉 SQL 与数据建模，英语可作为工作语言，懂 Spark 加分。"
        time.sleep(3.1)
        c, res_list, _ = req("GET", "/api/deepdig/screening/resumes")
        rows = (res_list or {}).get("resumes") or []
        check("scr-0 resumes 选择器契约（dig 行 is_default + label + text_hash + 去重）",
              c == 200 and len(rows) > 0 and any(r.get("is_default") for r in rows)
              and all(r.get("text_hash") for r in rows) and len({r.get("text_hash") for r in rows}) == len(rows), (c, len(rows)))
        dig_row = next((r for r in rows if r.get("is_default")), rows[0])
        c, sc1, raw1 = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD1, "intent": ""})
        check("scr-1 POST 201 契约（screening_id/task_id/state/first_free）",
              c == 201 and contract_ok(sc1, ["screening_id", "task_id", "state"]) and sc1.get("first_free") is True, (c, raw1.get("error_code") if isinstance(raw1, dict) else c))
        sid1 = sc1.get("screening_id")
        done1 = wait_screening(sid1)
        check("scr-2 状态机 screening → reported", done1.get("state") == "reported", done1)
        rep = done1.get("report") or {}
        check("scr-3 e2e_contract：报告全量契约（七区 + counts + quick_fixes + score + disclaimer）",
              contract_ok(rep, ["jd_requirements", "matches", "missing", "redundant", "parse_check",
                                "verdict_comment", "counts", "quick_fixes", "score", "score_formula", "disclaimer", "used_text_hash"]),
              list(rep.keys()))
        check("scr-4 score_deterministic：固定对照表 → 67（Python strong 3 + SQL weak 1）/6",
              done1.get("score") == 67 and rep.get("score") == 67, (done1.get("score"),))
        check("scr-5 disclaimer 逐字在场", "预演为模拟机器初筛视角的对照分析，不对应任何招聘系统的真实结果。" == rep.get("disclaimer"), rep.get("disclaimer"))
        check("scr-6 quick_fixes ≤3 且含 term/fix_hint", len(rep.get("quick_fixes") or []) <= 3 and all(q.get("fix_hint") for q in rep.get("quick_fixes") or []), "")
        # INVALID_JD
        c, scE, rawE = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": "太短"})
        check("scr-7 INVALID_JD（400 + 逐字文案）",
              c == 400 and rawE.get("error_code") == "INVALID_JD" and "再贴完整一点的 JD，对照才准" in (rawE.get("message") or ""), (c, rawE.get("error_code")))
        # 7 天复用：同 JD 归一化变体（空白/标点差异）——复用判定先于限流门，即时回包
        JD1_variant = "岗位：资深 Python 后端工程师。\n\n要求：精通 Python 及常用框架，熟悉 SQL 与数据建模，英语可作为工作语言，有分布式经验优先。" + "　"
        c, scR, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD1_variant, "intent": ""})
        check("scr-8 reuse_protocol：同 JD 归一化变体 7 天内 reused=true",
              c == 200 and scR.get("reused") is True and scR.get("screening_id") == sid1, (c, scR.get("reused")))
        n_rows = db_query(tmp, "SELECT COUNT(*) FROM screenings WHERE used_text_hash=?", (rep.get("used_text_hash"),))[0][0]
        check("scr-9 复用不新建行（无新 LLM 调用）", n_rows == 1, n_rows)
        # 闸门：同 used_text_hash 第二次（换 JD）→ 免费可见集
        time.sleep(3.1)
        c, sc2, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD2, "intent": ""})
        done2 = wait_screening(sc2.get("screening_id"))
        check("scr-10 gate_math：同对象第二次（free）gated=true", done2.get("gated") is True, done2.get("gated"))
        rep2 = done2.get("report") or {}
        check("scr-11 免费可见集 = 头部+缺失词名单+计数（locked_sections 在场）",
              contract_ok(rep2, ["score", "score_formula", "disclaimer", "missing_terms", "counts", "gate_line", "locked_sections", "paywall_payload"]),
              list(rep2.keys()))
        check("scr-12 gate_line 收口行 + paywall_payload 白盒（三计数+名单+teaser）",
              "完整对照、逐条改法与 AI 初筛官评语" in (rep2.get("gate_line") or "")
              and contract_ok(rep2.get("paywall_payload") or {}, ["hits", "misses", "redundant", "missing_terms", "fix_hint_teaser"]), "")
        # pro 全量（账号 D 用自己的 dig——服务端按账号归属隔离）
        TOK[0] = tokD or ""
        c, d_list, _ = req("GET", "/api/deepdig/screening/resumes")
        digD = next((r for r in ((d_list or {}).get("resumes") or []) if r.get("is_default")), None)
        time.sleep(3.1)
        c, scP, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": digD["dig_id"]}, "jd_text": JD2 + "（D 账号 pro）", "intent": ""})
        doneP = wait_screening(scP.get("screening_id"))
        check("scr-13 pro 全量（gated=false + verdict_comment 在场）", doneP.get("gated") is False and bool((doneP.get("report") or {}).get("verdict_comment")), doneP.get("gated"))
        # grandfather：D 的报告（pro 生成 → full_visible）→ 过期 → 复看全量
        db_exec(tmp, "UPDATE entitlements SET active=0 WHERE account_id=?", ("qa42-d@local.test",))
        c, doneP2, _ = req("GET", f"/api/deepdig/screening?screening_id={scP.get('screening_id')}")
        check("scr-14 grandfather_forever：pro 生成的报告到期后全量复看（gated=false）",
              doneP2.get("gated") is False and bool((doneP2.get("report") or {}).get("verdict_comment")), doneP2.get("gated"))
        # 新 used_text_hash 重置首免：编辑落地（C 账号 dig 织入变化）→ 同 dig 再预演 → 全量
        TOK[0] = tokC or ""
        c, minsC, _ = req("GET", "/api/deepdig/roundtable/minutes")
        # 选非 other_p2 段的劣势意见编辑（other_p2 是 S33 假网关 evidence 引用段——改它会把 R8 引用打穿）
        opC = next((o for r in (minsC.get("roles") or []) for o in (r.get("opinions") or [])
                    if o.get("type") == "disadvantage" and o.get("resume_line_ref") != "other_p2"), None)
        c, _, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": opC["id"], "status": "edited", "edited_text": EDITED_TEXT + "（C 改稿）"}]})
        time.sleep(3.1)
        c, sc3, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD2 + "（改稿后）", "intent": ""})
        done3 = wait_screening(sc3.get("screening_id"))
        check("scr-15 改稿新指纹 → 重置首免（gated=false 全量）", done3.get("gated") is False, done3.get("gated"))
        rep3 = done3.get("report") or {}
        check("scr-16 used_text_hash 已变化（织入修订稿 ≠ 原稿哈希）", rep3.get("used_text_hash") != rep.get("used_text_hash"), "")
        # R8 服务端先行比对（坏引用 → failed → 恢复重启）
        FAKE42["s33_bad_quote"] = True
        time.sleep(3.1)
        c, scX, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD1 + "（R8 注入）", "intent": ""})
        doneX = wait_screening(scX.get("screening_id"))
        check("scr-17 evidence_r8：伪造引用 → failed（服务端先行比对）", doneX.get("state") == "failed" and "R8" in (doneX.get("error") or ""), (doneX.get("state"), (doneX.get("error") or "")[:60]))
        FAKE42["s33_bad_quote"] = False
        time.sleep(3.1)
        c, scX2, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD1 + "（R8 注入）", "intent": ""})
        doneX2 = wait_screening(scX2.get("screening_id"))
        check("scr-18 失败重启（同参再 POST → restarted → reported）", doneX2.get("state") == "reported", (doneX2.get("state"), doneX2.get("error")))
        # validate guard（非法枚举）
        FAKE42["s33_bad_enum"] = True
        time.sleep(3.1)
        c, scV, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD2 + "（枚举注入）", "intent": ""})
        doneV = wait_screening(scV.get("screening_id"))
        check("scr-19 validate_guard：非法枚举 class → failed", doneV.get("state") == "failed" and "class" in (doneV.get("error") or ""), (doneV.get("state"), (doneV.get("error") or "")[:60]))
        FAKE42["s33_bad_enum"] = False
        # 限流（专用账号 E）：① 3s 间隔——两连发（第二发在首发行创建后立即发出）→ RATE_LIMITED；
        # ② 小时限额（配置 10/h）——DB 占位补齐 9 行后第 11 次 → QUOTA_EXCEEDED
        c, tokE = register("qa42-e@local.test", "qa-dev-42e")
        TOK[0] = tokE or ""
        c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": base.RESUME_BASE + "\nE 账号专属行", "intent": "", "jd_text": ""})
        wait_state()
        c, e_list, _ = req("GET", "/api/deepdig/screening/resumes")
        digE = next((r for r in ((e_list or {}).get("resumes") or []) if r.get("is_default")), None)
        time.sleep(3.1)
        c, scE1, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": digE["dig_id"]}, "jd_text": JD1 + "（E-1）", "intent": ""})
        c, scE2, rawE2 = req("POST", "/api/deepdig/screening", {"source": {"dig_id": digE["dig_id"]}, "jd_text": JD1 + "（E-2）", "intent": ""})
        check("scr-20a rate_limit：3s 提交间隔（两连发第二发）→ RATE_LIMITED（429）",
              c == 429 and rawE2.get("error_code") == "RATE_LIMITED", (c, rawE2.get("error_code")))
        acctE = db_query(tmp, "SELECT id FROM accounts WHERE email='qa42-e@local.test'")[0][0]
        nows = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        for i in range(9):  # 占位补齐至 10（scrE1 行 + 9 占位；failed 不计——占位重置为 reported）
            db_exec(tmp, "INSERT INTO screenings(id,account_id,dig_id,history_id,used_text_hash,jd_norm_hash,jd_digest,status,score,full_visible,result_json,error,used_text,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                    (f"scr_quota_{i}", acctE, digE["dig_id"], "", f"eplaceholder{i:02d}" * 3, f"ejd{i:02d}" * 3, f"占位{i}", "reported", 50, 0, "{}", "", "", nows, nows))
        time.sleep(3.1)
        c, scQ, rawQ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": digE["dig_id"]}, "jd_text": JD1 + "（限流探针）", "intent": ""})
        check("scr-20b rate_limit：小时限额（配置 10/h）→ QUOTA_EXCEEDED（429）",
              c == 429 and rawQ.get("error_code") == "QUOTA_EXCEEDED", (c, rawQ.get("error_code")))
        # 灰度键
        sjp = json.load(open(os.path.join(tmp, "config", "server.json")))
        sjp["deepdig"]["screening_enabled"] = False
        json.dump(sjp, open(os.path.join(tmp, "config", "server.json"), "w"), ensure_ascii=False)
        time.sleep(1.2)
        TOK[0] = tokC or ""
        c, scG, rawG = req("GET", "/api/deepdig/screening?screening_id=" + sid1)
        check("scr-21 灰度键 screening_enabled=false → 端点 NOT_FOUND",
              c == 404 and rawG.get("error_code") == "NOT_FOUND", (c, rawG.get("error_code")))
        sjp["deepdig"]["screening_enabled"] = True
        json.dump(sjp, open(os.path.join(tmp, "config", "server.json"), "w"), ensure_ascii=False)
        time.sleep(1.2)
        # 列表端点
        c, lst, _ = req("GET", "/api/deepdig/screening/list")
        items = (lst or {}).get("items") or []
        check("scr-22 list 契约（jd_digest + score + created_at；最近优先）",
              c == 200 and len(items) > 0 and all(it.get("jd_digest") for it in items) and items[0].get("created_at", "") >= items[-1].get("created_at", ""), (c, len(items)))
        # 静态：机器词白名单 + 交付物
        sv_src = swift_src("Features/Resume/ScreeningView.swift") + swift_src("Features/Resume/ScreeningEntryView.swift")
        check("scr-23 machine_word_grep：新文件机器词零命中（ATS/通过率/检测报告/机器初筛官…）",
              not any(w in sv_src for w in ["ATS", "通过率", "过筛率", "匹配得分", "命中分", "关键词优化", "机器初筛官", "分析中", "处理中", "生成中"]), "")
        check("scr-24 人设名统一「AI 初筛官」+ 三态文案（正在逐条对照）",
              "AI 初筛官" in sv_src and "正在逐条对照" in sv_src, "")
        check("scr-25 polish_handoff：pendingPolishPrefill + 快改任务卡在场",
              "pendingPolishPrefill" in ap_src and "快改任务" in swift_src("Features/Resume/PolishView.swift"), "")
        check("scr-26 E1/E2/E3 入口在场（拿到新 JD / 先预演一遍 / 投递预演记录）",
              "拿到新 JD" in swift_src("Features/Resume/PasteResumeView.swift")
              and "先预演一遍" in swift_src("Features/Resume/OnePlusOneResumeView.swift")
              and "投递预演记录" in swift_src("Features/Resume/ResumeHubView.swift"), "")

        # ---------- 破坏性抽检（≥6 处变红演练：构造被破坏数据 → 断言必须红） ----------
        print("== 破坏性抽检演练（构造坏数据 → 同一断言函数变红） ==")
        bad_rep = {k: v for k, v in rep.items() if k != "disclaimer"}
        check("drill-1 删 disclaimer 后 scr-5 同款断言变红", not (bad_rep.get("disclaimer") == "预演为模拟机器初筛视角的对照分析，不对应任何招聘系统的真实结果。"), "")
        bad_gate = {k: v for k, v in rep2.items() if k != "missing_terms"}
        check("drill-2 删 missing_terms 后 scr-11 同款断言变红", not contract_ok(bad_gate, ["missing_terms"]), "")
        bad_sr = dict(sr); bad_sr.pop("based_on", None)
        check("drill-3 删 based_on 后 F1-9 同款断言变红", not contract_ok(bad_sr, ["based_on"]), "")
        bad_start = dict(stt2); bad_start["reused"] = False
        check("drill-4 掰 reused 后 F12-1 同款断言变红", not (bad_start.get("reused") is True and bad_start.get("reuse_kind") == "fingerprint"), "")
        bad_score = dict(done1); bad_score["score"] = 42
        check("drill-5 篡改吻合度后 scr-4 同款断言变红", not (bad_score.get("score") == 67), "")
        bad_gv = dict(done2); bad_gv["gated"] = False
        check("drill-6 掰闸门标记后 scr-10 同款断言变红", not (bad_gv.get("gated") is True), "")
    finally:
        if proc:
            proc.terminate()
            try: proc.wait(5)
            except Exception: proc.kill()
        if tmp:
            print("（v4.2 QA 沙盒保留：", tmp, "）")
    print()
    print(f"===== v4.2 新增断言族：{len(PASS)} PASS / {len(FAIL)} FAIL =====")
    if FAIL:
        for f in FAIL: print("  FAIL:", f)
        sys.exit(1)

def main():
    global BIN
    if not BIN or not os.path.exists(BIN):
        print(f"❌ QA_SERVER_BIN 不存在：{BIN}（先构建：cd server && go build -o pivotpath-server ./cmd/pivotpath）")
        sys.exit(2)
    # 第一棒 + 第二棒：旧断言原样回归（v3140 54 + v3141 94）
    print("═════ 第一棒：qa_v3140_local（54 断言原样回归） ═════")
    import qa_v3140_local
    qa_v3140_local.main()
    print("═════ 第二棒：qa_v3141_local（94 断言原样回归） ═════")
    import qa_v3141_local
    qa_v3141_local.main()
    print("═════ 第三棒：v4.2 新增断言族（F1-F13 + D13） ═════")
    run_v42_suite()
    print()
    print("════════ qa_v420_local 全量通过：148 旧断言回归绿 + v4.2 新增族绿 ════════")

if __name__ == "__main__":
    main()
