#!/usr/bin/env python3
# qa_v3130_local.py — PivotPath v3.13.0-CN 本地全链路 QA（零外部依赖：假 SSE 网关 + 真服务端二进制）
#
# 覆盖（PRD v3.13.0 验收 A8 逐条 + B/C/D 服务端可测部分 + v3.12.0 52 断言回归）：
#   P0  health v3.13.0 + /api/config/public 含 score_calib（A7-2 投影）
#   P1  A8-2 出分口对账：假网关固定判分（resume 84 / 能力 86 / 五维均分 79）⇒
#       报告 scores_display = 78.6/80.0（±0.01）；dimension_avg_display = 75.0（±0.01）
#   P2  A8-3 用户场景复现（核心断言）：84 + 8 条采纳（+16 raw）⇒
#       interact 投影 s0_display 78.6 → projected_display 95.3；confirmed_bonus_display = +16.8（±0.1）
#   P3  A8-3 续 + A8-4：1+1 生成（done）⇒
#       resume_1_final_display = 95.3（±0.01）且 < 96 且 ≠ 100；confirmed_bonus_display = 16.8（±0.1）；
#       m2_display = 90.0；近值对抗（raw m2=80 < raw final=100）⇒ EnforceM2 钳制后 raw ② 仍成立
#       （m2_raw == final_raw == 100，m2_enforced=true）——不变式② 保留在 RAW 层执法（交付报告偏差 d）
#   P4  A8-5 prior 纪律：同简历 exact 重投 ⇒ scores_display 与首次逐位一致
#   P5  A8-6 客户端镜像：服务端全部 _display 值与本脚本同公式镜像逐点相等（±0.01）
#   P6  A8-7 热更：admin 改 score.smoothing（prior_c=60）⇒ /api/config/public 同步 + 下一次请求 display 变化；
#       enabled=false ⇒ 全部直出 raw
#   P7  C3/D4 支付：paywall config 含 founding_remaining + payment_channel=mock；mock 购买 pro_quarterly
#       全链路（tier→pro）；SKU 无效 → SKU_UNKNOWN；通道关（payment_mock=false）⇒ payment_channel=off +
#       购买 409 PAYMENT_DISABLED
#   P8  A8-8 回归：子跑 qa_v3120_local.py（QA_DISABLE_SMOOTHING=1 + QA_EXPECT_VERSION=v3.13.0）
#       ⇒ 52 断言全绿（v3.12.0 行为复跑）
import json, os, shutil, signal, socket, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))  # server/
BIN = os.environ.get("QA_SERVER_BIN", "")
GW_PORT, SRV_PORT = 18293, 18292
ADMIN = {"Authorization": "Bearer qa-admin-token"}
GW_STATE = {"dim_mode": "main"}  # 假网关可变状态（P4 近值对抗等）

PASS, FAIL = [], []
def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else "  ✗ FAIL ") + name + (("  | " + str(detail)[:200]) if (detail and not cond) else ""))

TOK = [""]
def req(method, path, body=None, headers=None, timeout=150):
    h = {"Content-Type": "application/json"}
    if TOK[0]:
        h["Authorization"] = "Bearer " + TOK[0]
    else:
        h["X-Device-ID"] = "qa-device-v3130-local-0001"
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

def raw_get(path):
    with urllib.request.urlopen(f"http://127.0.0.1:{SRV_PORT}{path}", timeout=30) as resp:
        return json.loads(resp.read().decode())

# ---------------- 客户端镜像公式（与服务端 score.Smooth 同公式；A8-6 对账基准） ----------------
def mirror_smooth(raw, n, enabled=True, c=65.0, m=2.0):
    r = max(0.0, min(100.0, raw if raw == raw else 0.0))
    if (not enabled) or m <= 0 or c < 0 or c >= 100:
        return r
    nn = max(n, 0)
    w = nn / (nn + m)
    return c + (r - c) * w

def r1(x):
    return round(x * 10) / 10

# ---------------- 假 SSE 网关 ----------------
RESUME_BASE = (
    "何强 · 大区销售总监 · 10 年\n"
    "- 带 32 人销售团队，年营收 1.2 亿，续约率高于行业均值 12 个点\n"
    "- 搭建大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%\n"
    "- 推动 CRM 落地，人效提升 28%\n"
    "- 负责华东大区渠道拓展，年度新增签约商户 214 家"
)

def distribute(total, n=5, lo=10, hi=20):
    total = int(total)
    dims = [total // n] * n
    rem = total - sum(dims)
    i = 0
    while rem > 0:
        if dims[i % n] < hi:
            dims[i % n] += 1; rem -= 1
        i += 1
        if i > 200: break
    i = 0
    while rem < 0:
        if dims[i % n] > lo:
            dims[i % n] -= 1; rem += 1
        i += 1
        if i > 200: break
    return dims

# 8 条 safe（QA 采纳 8 条 → +16 raw 顶格）+ 1 条 gap（永不进正文）
SEG_SAFE = [
    {"quote": "- 负责华东大区渠道拓展，年度新增签约商户 214 家", "verdict": "说得好",
     "issues": [], "suggestion": f"补写 {i}：华东大区渠道拓展，年度新增签约商户 214 家，渠道收入占比提升至 38%",
     "question": f"华东占比多少（{i}）？", "suggestion_class": "safe", "default_action": "adopted"}
    for i in range(1, 9)
]
SEG_GAP = [{"quote": "- 推动 CRM 落地，人效提升 28%", "verdict": "真缺",
            "issues": ["无数据口径"], "suggestion": "补齐：给出 CRM 落地前后的对比数据",
            "question": "人效怎么算的？", "suggestion_class": "gap", "default_action": "none"}]

def s11_payload(resume_score, ability_score):
    rd = distribute(resume_score); ad = distribute(ability_score)
    rdim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 带 32 人销售团队，年营收 1.2 亿", "type": "strength", "reason": "带规模与量化结果", "points": s}]}
                           for n, s in zip(["成果量化", "动词与责任", "结构与重点", "术语与关键词", "素材密度"], scores)]
    adim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 搭建大客户分级体系", "type": "strength", "reason": "体系化成果", "points": s}]}
                           for n, s in zip(["技能实证", "项目深度", "成果规模", "职责跨度", "成长轨迹"], scores)]
    # 五维均分 raw = 79（A8-2：dimension_avg_display = smooth(79,5) = 75.0）
    dims79 = {"skill_transfer": 80, "market_demand": 78, "entry_ease": 76, "growth_ceiling": 82, "salary_fit": 79}  # avg=79
    return {
        "fingerprint": {"skills": ["大客户管理", "渠道拓展", "CRM"], "achievements": ["营收 1.2 亿"], "experience": ["10 年销售管理"]},
        "scores": {"resume": resume_score, "ability": ability_score},
        "score_cards": {"resume": {"total": resume_score, "dimensions": rdim(rd)},
                        "ability": {"total": ability_score, "dimensions": adim(ad)}},
        "segments": SEG_SAFE + SEG_GAP,
        "benchmark": [
            {"topic": "团队管理方法论", "state": "have", "evidence": "带 32 人团队", "action": "保持"},
            {"topic": "数据驱动决策", "state": "gap", "evidence": "", "action": "补齐：给出用数据决策的实例"},
        ],
        "position": {"percentile": 72, "wording": "你在池子上沿", "pool": "销售管理池"},
        "directions": [{
            "title": "销售总监（SaaS）", "why": "大客户体系可直接迁移", "pool_position": "供需比 1:2.4",
            "gaps": ["SaaS 订阅制计价"], "underrated": "渠道方法论",
            "dimension_scores": dims79,
            "evidence": [{"quote": "- 搭建大客户分级体系", "source": "简历", "supports": "skill_transfer"}],
            "salary_estimate": {"entry": "25-35K/月", "median": "35-45K/月", "note": "一线城市 SaaS 口径【推断】"},
            "expected_score_range": [82, 88], "job_keywords": ["SaaS 销售总监", "大客户销售"],
        }] + [{"title": f"方向 {i}", "why": "w", "pool_position": "p", "gaps": [], "underrated": "u"} for i in range(2, 6)],
        "underrated_things": ["渠道方法论"],
        "gap_items": [{"title": "数据驱动叙事", "desc": "补一个用数据决策的实例", "priority": "high", "confidence_gain": 3, "reconciliation": "benchmark gap 态"}],
        "resume_a": {"sections": [{"title": "核心战绩", "items": ["带 32 人团队 · 年营收 1.2 亿"]}], "full_text": "何强 · 销售总监。"},
        "resume_b": {"sections": [{"title": "核心战绩", "items": ["SaaS 大客户体系"]}], "full_text": "何强 · SaaS 销售总监。"},
        "job_keywords": ["SaaS 销售总监"],
    }

S12 = {"jd_title": "SaaS 销售总监", "hard": ["大客户体系", "数据驱动"], "soft": ["跨部门协作"],
       "match_evidence": [{"quote": "带 32 人团队", "supports": "hard"}], "salary_band": "P3"}

def s27_payload(user_prompt):
    """S27 假产物：R7 对账清单中的每条确认补写逐字织入 resume_1.full_text（reconcileR7 忭不掉分）；
    coverage_2 带 1 个 missing（3 关键词织入 2）⇒ raw m2 = 40+20+20 = 80 < raw final(100)
    ⇒ 触发重生成（回声同产物）⇒ EnforceM2 钳制（A8-4 近值对抗样本）。"""
    import re
    confirmed = []
    m = re.search(r"## 必须织入简历 1 的确认补写（R7 对账清单）\n((?:- .*\n)+)", user_prompt or "")
    if m:
        for line in m.group(1).strip().splitlines():
            parts = line[2:].split("：", 1)
            if len(parts) == 2 and parts[1].strip():
                confirmed.append(parts[1].strip())
    woven = "；".join(confirmed) if confirmed else "QA 兜底正文（无确认清单）"
    return {
        "resume_1": {"sections": [{"title": "核心战绩", "items": [woven[:40]]}],
                     "full_text": "何强 · 销售总监。" + woven, "positioning": "SaaS 大客户体系操盘手",
                     "change_log": []},
        "resume_2": {"sections": [{"title": "核心战绩", "items": ["SaaS 大客户体系"]}],
                     "full_text": "何强 · SaaS 销售总监。" + woven, "positioning": "SaaS 转向定制版",
                     "change_log": []},
        "coverage_1": {"woven_keywords": ["大客户体系", "数据驱动", "渠道方法论"], "missing": []},
        "coverage_2": {"woven_keywords": ["SaaS 销售总监", "大客户销售"], "missing": [{"keyword": "订阅制计价", "note": "素材无证据，不硬写"}]},
        "structure_2": {"checks": [True, True, True, True, True], "notes": []},
        "focus_2": {"related_ratio": 1.0, "removed_note": ""},
        "defense_card": [],
    }

class GW2(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(n) or b"{}")
        sysm = usr = prompt = ""
        try:
            for m in body.get("messages", []):
                if m.get("role") == "system":
                    sysm += m.get("content", "")
                elif m.get("role") == "user":
                    usr += m.get("content", "")
                prompt += m.get("content", "") + " "
        except Exception:
            pass
        if "深挖体检" in prompt:                      # S11（固定判分：resume 84 / ability 86 / 五维均分 79）
            payload, drip = s11_payload(84, 86), 0.2
        elif "1+1" in prompt and ("facts" in prompt or "事实库" in prompt):  # S27
            payload, drip = s27_payload(usr), 0.15
        else:                                          # S12 / 其余
            payload, drip = S12, 0.1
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

def boot():
    tmp = tempfile.mkdtemp(prefix="pp-qa-3130-")
    cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg)
    sj = json.load(open(os.path.join(cfg, "server.json")))
    sj["model_registry"]["models"].append({
        "id": "qa-fake", "kind": "llm", "provider": "zhipu", "model": "qa-fake-model",
        "display_name": "QA 假网关", "created_at": "2026-11-03T00:00:00Z", "system": False, "disabled": False,
        "endpoint": {"base_url": f"http://127.0.0.1:{GW_PORT}/v1", "api_key": "qa-fake-key"},
        "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "本地 QA",
    })
    json.dump(sj, open(os.path.join(cfg, "server.json"), "w"), ensure_ascii=False, indent=2)
    data = os.path.join(tmp, "data"); os.makedirs(data)
    env = dict(os.environ, PIVOTPATH_ADMIN_TOKEN="qa-admin-token", PIVOTPATH_CONFIG=cfg, PIVOTPATH_DATA=data,
               PIVOTPATH_ADDR=f"127.0.0.1:{SRV_PORT}")
    proc = subprocess.Popen([BIN, "-config", cfg, "-data", data, "-addr", f"127.0.0.1:{SRV_PORT}"], env=env,
                            stdout=open(os.path.join(tmp, "srv.log"), "w"), stderr=subprocess.STDOUT)
    for _ in range(60):
        time.sleep(0.5)
        try:
            c, d, _ = req("GET", "/api/health")
            if c == 200: return tmp, proc, d
        except Exception: pass
    raise RuntimeError("server boot timeout")

def wait_report(timeout=120):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        c, stt, _ = req("GET", "/api/deepdig/state")
        final = stt
        if stt.get("state") in ("reported", "failed"): break
        time.sleep(1.0)
    return final

def wait_oneplus1(timeout=120):
    t0 = time.time(); st = {}
    while time.time() - t0 < timeout:
        c, st, _ = req("GET", "/api/deepdig/oneplus1/status")
        if st.get("state") in ("done", "failed"): break
        time.sleep(1.5)
    return st

def near(a, b, tol=0.01):
    return abs(float(a) - float(b)) <= tol

def main():
    global BIN
    if not BIN:
        cands = [
            os.path.join(os.path.dirname(ROOT), "bin-v3130", "pivotpath-server-amd64-linux-amd64"),
            "/home/z/my-project/work/bin-v3130/pivotpath-server-amd64-linux-amd64",
        ]
        BIN = next((p for p in cands if os.path.exists(p)), cands[0])
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW2)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    tmp, proc = None, None
    try:
        print("== P0 启动 + score_calib 投影 ==")
        tmp, proc, health = boot()
        check("health v3.13.0", health.get("version") == "v3.13.0", health)
        c, d, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "qa-fake"}, "nodes": {}}, ADMIN)
        check("admin 工作流绑定 qa-fake", c == 200, (c, d))
        pub = raw_get("/api/config/public")
        sc = pub.get("score_calib") or {}
        check("A7-2 /api/config/public 含 score_calib（enabled/prior_c/prior_m）",
              sc.get("enabled") is True and near(sc.get("prior_c", -1), 65) and near(sc.get("prior_m", -1), 2), sc)
        c, d, _ = req("POST", "/api/auth/register", {"email": "qa3130@local.test", "password": "qa-pass-3130", "device": "qa-dev"})
        tok = ((d or {}).get("tokens") or {}).get("access_token") if c in (200, 201) else None
        check("注册拿 token", bool(tok), (c, d))
        TOK[0] = tok or ""

        print("== P1 A8-2 出分口对账（固定判分：resume 84 / ability 86 / 五维均分 79） ==")
        c, st, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        check("深挖 start 201", c == 201, (c, raw))
        final = wait_report()
        check("深挖 reported", final.get("state") == "reported", final.get("state"))
        rep = req("GET", "/api/deepdig/report")[1]
        sd = rep.get("scores_display") or {}
        check("A8-2 scores_display.resume = 78.6（±0.01）", near(sd.get("resume", -1), 78.6), sd)
        check("A8-2 scores_display.ability = 80.0（±0.01）", near(sd.get("ability", -1), 80.0), sd)
        dirs = rep.get("directions") or []
        davgs = [d_.get("dimension_avg_display") for d_ in dirs if d_.get("dimension_avg_display") is not None]
        check("A8-2 direction.dimension_avg_display = 75.0（±0.01）", any(near(v, 75.0) for v in davgs), davgs)
        check("A8-6 镜像对账（scores/dimension_avg 与本脚本同公式逐点相等 ±0.01）",
              near(sd.get("resume", -1), r1(mirror_smooth(84, 5))) and near(sd.get("ability", -1), r1(mirror_smooth(86, 5)))
              and any(near(v, r1(mirror_smooth(79, 5))) for v in davgs))

        print("== P2 A8-3 用户场景复现（84 + 8 条采纳 ⇒ +16 raw 顶格） ==")
        segs = ((rep.get("interact") or {}).get("segments")) or []
        safe_ids = [s["id"] for s in segs if s.get("suggestion_class") == "safe"]
        check("体检卡 8 safe + 1 gap 在场", len(safe_ids) == 8 and len(segs) == 9, (len(safe_ids), len(segs)))
        updates = [{"id": i, "status": "adopted"} for i in safe_ids]
        c, d, raw = req("POST", "/api/deepdig/interact", {"updates": updates})
        check("interact 提交 8 条采纳", c == 200, (c, raw))
        check("A8-3 interact.s0_display = 78.6（±0.01）", near(d.get("s0_display", -1), 78.6), d.get("s0_display"))
        check("A8-3 interact.projected_display = 95.3（±0.01）", near(d.get("projected_display", -1), 95.3), d.get("projected_display"))
        check("A8-3 interact.confirmed_bonus_display = +16.8（±0.1）", near(d.get("confirmed_bonus_display", -1), 16.8, 0.1), d.get("confirmed_bonus_display"))
        check("A8-6 镜像对账（interact 投影 ±0.01）",
              near(d.get("projected_display", -1), r1(mirror_smooth(100, 13))) and
              near(d.get("confirmed_bonus_display", -1), r1(mirror_smooth(100, 13) - mirror_smooth(84, 5)), 0.011))
        rep2 = req("GET", "/api/deepdig/report")[1]
        ss = ((rep2.get("interact") or {}).get("score_state")) or {}
        check("A8-3 报告 interact.score_state 同源（projected_display 95.3）",
              near(ss.get("projected_display", -1), 95.3), ss)
        # 不变式③（P2-0 预计可达 ≥ s0）：raw 层 100 ≥ 84；display 层 95.3 ≥ 78.6
        check("A8-4 不变式③（预计可达 ≥ s0，raw 与 display 双层）",
              ss.get("projected", 0) >= ss.get("s0", 0) and ss.get("projected_display", 0) >= ss.get("s0_display", 0),
              (ss.get("s0"), ss.get("projected")))

        print("== P3 A8-3 续 + A8-4 近值对抗（1+1 生成） ==")
        c, d, raw = req("POST", "/api/deepdig/oneplus1", {})
        check("oneplus1 发起 202", c in (200, 202), (c, raw))
        st = wait_oneplus1()
        check("oneplus1 done", st.get("state") == "done", st.get("state"))
        check("A8-3 raw 层：resume_1_final = 100（顶格）且 confirmed_bonus = 16",
              near(st.get("resume_1_final", -1), 100, 0.001) and near(st.get("confirmed_bonus", -1), 16, 0.001),
              (st.get("resume_1_final"), st.get("confirmed_bonus")))
        check("A8-3 s0_display = 78.6（±0.01）", near(st.get("s0_display", -1), 78.6), st.get("s0_display"))
        fdisp = st.get("resume_1_final_display", -1)
        check("A8-3 resume_1_final_display = 95.3（±0.01）", near(fdisp, 95.3), fdisp)
        check("A8-3 核心断言：display < 96 且 ≠ 100", fdisp < 96 and fdisp != 100, fdisp)
        check("A8-3 confirmed_bonus_display = 16.8（±0.1）", near(st.get("confirmed_bonus_display", -1), 16.8, 0.1), st.get("confirmed_bonus_display"))
        check("A8-3 m2_display = 90.0（±0.01）", near(st.get("m2_display", -1), 90.0), st.get("m2_display"))
        check("A8-6 镜像对账（1+1 出分口 ±0.01）",
              near(fdisp, r1(mirror_smooth(100, 13))) and
              near(st.get("m2_display", -1), r1(mirror_smooth(100, 5))))
        # 近值对抗（A8-4）：raw m2 = 80 < raw final = 100 → 重生成（回声）→ EnforceM2
        check("A8-4 近值对抗：m2_enforced = true（raw ② 由 EnforceM2 钳制后仍成立）",
              st.get("m2_enforced") is True and near(st.get("m2", -1), 100, 0.001), (st.get("m2"), st.get("m2_enforced")))
        check("A8-4 不变式①（raw 层 resume_1_final ≥ s0）", st.get("resume_1_final", 0) >= 84)
        r7 = st.get("r7_misses") or []
        check("A8-4 R7 出稿对账零缺失（8 条确认全部织入）", len(r7) == 0, r7)

        print("== P4 A8-5 prior 纪律（同简历 exact 重投 ⇒ display 一致） ==")
        c, st, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        check("重投 start 201", c == 201, (c, raw))
        final = wait_report()
        check("重投 reported", final.get("state") == "reported", final.get("state"))
        rep3 = req("GET", "/api/deepdig/report")[1]
        sd3 = rep3.get("scores_display") or {}
        check("A8-5 同内容同分（scores_display 与首次逐位一致）",
              near(sd3.get("resume", -1), 78.6) and near(sd3.get("ability", -1), 80.0), sd3)
        davgs3 = [d_.get("dimension_avg_display") for d_ in (rep3.get("directions") or []) if d_.get("dimension_avg_display") is not None]
        check("A8-5 方向均分 display 一致（75.0）", any(near(v, 75.0) for v in davgs3), davgs3)

        print("== P6 A8-7 热更（admin 改 score.smoothing） ==")
        c, cur, _ = req("GET", "/api/admin/config/server", headers=ADMIN)
        cur = cur if isinstance(cur, dict) else json.loads(cur)
        cur["score"] = cur.get("score") or {"smoothing": {}}
        cur["score"]["smoothing"] = dict(cur["score"].get("smoothing") or {}, prior_c=60, prior_m=2, enabled=True)
        c, d, raw = req("PUT", "/api/admin/config/server", cur, ADMIN)
        check("A8-7 PUT server.json（prior_c=60）200", c == 200, (c, raw))
        pub2 = raw_get("/api/config/public")
        sc2 = pub2.get("score_calib") or {}
        check("A8-7 /api/config/public score_calib 同步（prior_c=60）", near(sc2.get("prior_c", -1), 60), sc2)
        rep4 = req("GET", "/api/deepdig/report")[1]
        sd4 = (rep4.get("scores_display") or {})
        # C=60：smooth(84,5) = 60 + 24·5/7 = 77.14 → 77.1
        check("A8-7 下一次请求 display 变化（78.6 → 77.1，C=60）", near(sd4.get("resume", -1), r1(mirror_smooth(84, 5, c=60.0))), sd4)
        cur["score"]["smoothing"] = dict(cur["score"].get("smoothing") or {}, enabled=False)
        c, d, raw = req("PUT", "/api/admin/config/server", cur, ADMIN)
        check("A8-7 enabled=false 写入 200", c == 200, (c, raw))
        rep5 = req("GET", "/api/deepdig/report")[1]
        sd5 = rep5.get("scores_display") or {}
        raw_scores = rep5.get("scores") or {}
        check("A8-7 enabled=false ⇒ 直出 raw（display == raw：84/86）",
              near(sd5.get("resume", -1), 84, 0.001) and near(sd5.get("ability", -1), 86, 0.001), (sd5, raw_scores))
        ss5 = ((rep5.get("interact") or {}).get("score_state")) or {}
        check("A8-7 enabled=false ⇒ interact 投影直出（projected_display == raw projected）",
              near(ss5.get("projected_display", -1), ss5.get("projected", -1), 0.001), ss5)
        # 恢复 enabled=true（后续支付段与回归段不受影响；回归段自带 QA_DISABLE_SMOOTHING）
        cur["score"]["smoothing"] = dict(cur["score"].get("smoothing") or {}, enabled=True, prior_c=65, prior_m=2)
        req("PUT", "/api/admin/config/server", cur, ADMIN)

        print("== P7 C3/D4 支付（founding/通道/SKU/mock 购买） ==")
        # 注意：paywall config 走 ok/data 信封（与 /api/config/public 的裸 JSON 不同）——用 req 解包
        _, pw, _ = req("GET", "/api/paywall/config", headers={})
        pw = pw if isinstance(pw, dict) else {}
        check("D2 paywall config 含 payment_channel=mock", pw.get("payment_channel") == "mock", pw.get("payment_channel"))
        check("C3 founding_remaining 在场（int）", isinstance(pw.get("founding_remaining"), int), pw.get("founding_remaining"))
        c, d, raw = req("POST", "/api/purchase/mock", {"sku": "no_such_sku"})
        check("D4 SKU 无效 → 400 SKU_UNKNOWN", c == 400 and raw.get("error_code") == "SKU_UNKNOWN", (c, raw.get("error_code")))
        c, d, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("D4 mock 购买 pro_quarterly 全链路（entitlement 落账）", c == 200 and bool((d or {}).get("entitlement_id")), (c, d))
        ent = req("GET", "/api/paywall/entitlements")[1]
        check("D4 权益生效（entitlements tier=pro）", (ent or {}).get("tier") == "pro", ent)
        # 通道关（admin 热更 payment_mock=false）
        cur2 = json.loads(json.dumps(cur))
        cur2["flags"] = dict(cur2.get("flags") or {}, payment_mock=False)
        c, d, raw = req("PUT", "/api/admin/config/server", cur2, ADMIN)
        check("D4 通道关写入 200", c == 200, (c, raw))
        _, pw2, _ = req("GET", "/api/paywall/config", headers={})
        pw2 = pw2 if isinstance(pw2, dict) else {}
        check("D4 通道关 ⇒ payment_channel=off（前置置灰数据源）", pw2.get("payment_channel") == "off", pw2.get("payment_channel"))
        c, d, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("D4 通道关购买 → 409 PAYMENT_DISABLED（真实原因直出）", c == 409 and raw.get("error_code") == "PAYMENT_DISABLED", (c, raw.get("error_code")))
        cur2["flags"] = dict(cur2.get("flags") or {}, payment_mock=True)
        req("PUT", "/api/admin/config/server", cur2, ADMIN)

        print("== P8 A8-8 回归（子跑 qa_v3120_local.py：52 断言，smoothing 关闭态） ==")
        env = dict(os.environ,
                   QA_SERVER_BIN=BIN,
                   QA_EXPECT_VERSION="v3.13.0",
                   QA_DISABLE_SMOOTHING="1")
        r = subprocess.run([sys.executable, os.path.join(ROOT, "scripts", "qa_v3120_local.py")],
                           env=env, capture_output=True, text=True, timeout=600)
        out = r.stdout or ""
        m = [ln for ln in out.splitlines() if "PASS /" in ln]
        reg_line = m[-1] if m else ""
        check("A8-8 v3.12.0 52 断言复跑全绿（enabled=false 直出 raw）",
              r.returncode == 0 and "0 FAIL" in reg_line, (r.returncode, reg_line, (r.stderr or "")[-200:]))
    finally:
        if proc:
            proc.terminate()
            try: proc.wait(5)
            except Exception: proc.kill()
        if tmp:
            print("（QA 沙盒保留：", tmp, "）")
    print()
    print(f"===== v3.13.0-CN QA：{len(PASS)} PASS / {len(FAIL)} FAIL =====")
    if FAIL:
        for f in FAIL: print("  FAIL:", f)
        sys.exit(1)

if __name__ == "__main__":
    main()
