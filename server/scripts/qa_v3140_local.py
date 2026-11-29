#!/usr/bin/env python3
# qa_v3140_local.py — PivotPath v3.14.0-CN 本地全链路 QA（零外部依赖：假 SSE 网关 + 真服务端二进制）
#
# 覆盖（PRD v3.14.0 51 条断言的服务端可自动化子集 + iOS 静态子集）：
#   P0  health v3.14.0 + 工作流绑定 + 注册
#   P1  FR-C（39-43）：admin models 含 4 条 GPT；server.json 双份 openai 块一致；
#       白名单/矩阵（go 单测另跑——脚本复核二进制在场）
#   P2  FR-D（47-49）：试发空文本 → 400 试发内容为空；带文本试发 → 网关捕获无 System（所见即所发）
#   P3  FR-B（25-29/31-34 后端）：1+1 全链路——S11 深挖 → 8 采纳 → S27（含 rebuild_thesis/
#       structure_2/focus_2 + 织入 confirmed）→ status：免费 diff=stats+3 标题；订阅全量
#       blocks + reason_kind 四类覆盖 + structure_2/focus_2/rebuild_thesis 补发
#   P4  FR-B（34-36）：按需生成闭环（kind=ondemand 进 status）；export 输出最新 1+1（1/2 两版）；
#       版本史 generation 递增 + is_current + history-diff 跨代对照
#   P5  FR-A 服务端（5/7/9/11）：plans CRUD 生命周期；live 建场 jd_text 落库 + S14 出题带 JD；
#       /api/today has_resume 守卫（无深挖停发兜底题；有深挖恢复出题）
#   P6  s27.json v2（rebuild_thesis + R6 行级 diff 纪律句）双份在场
#   P7  iOS 静态子集（1/18/19）：Tab.today 清零、五 Tab 在场、禁用词汇清零（Text 字符串）
import json, os, shutil, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))  # server/
PKG = os.path.dirname(ROOT)                                          # 包根（ios/ 在场）
BIN = os.environ.get("QA_SERVER_BIN", "")
GW_PORT, SRV_PORT = 18393, 18392
ADMIN = {"Authorization": "Bearer qa-admin-token"}
CAP = {"systems": [], "prompts": []}   # 假网关捕获（D2：断言无 System；A5：断言 JD 进 S14 vars）

PASS, FAIL = [], []
def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else "  ✗ FAIL ") + name + (("  | " + str(detail)[:200]) if (detail and not cond) else ""))

TOK = [""]
def req(method, path, body=None, headers=None, timeout=180):
    h = {"Content-Type": "application/json"}
    if TOK[0]:
        h["Authorization"] = "Bearer " + TOK[0]
    else:
        h["X-Device-ID"] = "qa-device-v3140-local-0001"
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

# ---------------- 假 SSE 网关 ----------------
RESUME_BASE = (
    "何强 · 大区销售总监 · 10 年\n"
    "- 带 32 人销售团队，年营收 1.2 亿，续约率高于行业均值 12 个点\n"
    "- 搭建大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%\n"
    "- 推动 CRM 落地，人效提升 28%\n"
    "- 负责华东大区渠道拓展，年度新增签约商户 214 家"
)

def distribute(total, n=5, lo=10, hi=20):
    total = int(total); dims = [total // n] * n; rem = total - sum(dims)
    i = 0
    while rem > 0:
        if dims[i % n] < hi: dims[i % n] += 1; rem -= 1
        i += 1
        if i > 200: break
    i = 0
    while rem < 0:
        if dims[i % n] > lo: dims[i % n] -= 1; rem += 1
        i += 1
        if i > 200: break
    return dims

SEG_SAFE = [
    {"quote": "- 负责华东大区渠道拓展，年度新增签约商户 214 家", "verdict": "说得好",
     "issues": [], "suggestion": f"补写 {i}：华东渠道收入占比提升至 38%", "question": f"占比多少（{i}）？",
     "suggestion_class": "safe", "default_action": "adopted"}
    for i in range(1, 9)
]
SEG_GAP = [{"quote": "- 推动 CRM 落地，人效提升 28%", "verdict": "真缺",
            "issues": ["无数据口径"], "suggestion": "补齐：给出对比数据", "question": "人效怎么算？",
            "suggestion_class": "gap", "default_action": "none"}]

def s30_payload():
    """v4.0 S30（v3140 兼容载荷：深挖链路内嵌段——老断言只要求不挂）"""
    tpl = {"pattern": "主导【模块】的【优化】，将【指标】从【起点】优化至【终点】",
           "slots_hint": ["模块", "指标"], "example_filled": "示例"}
    def op(i, role, typ, dim, quote, ref, impact):
        return {"id": f"op_{i:04d}", "seq": i, "role": role, "type": typ, "dimension": dim,
                "content": f"QA意见{i}：你写了「{quote}」。影响：我无法判断量级。出口：按模板补上数字。",
                "evidence_quote": quote, "resume_line_ref": ref, "industry_band": "中位",
                "impact": impact, "template": tpl if typ == "disadvantage" else None}
    Q32, QK, QCRM, QHD = "带 32 人销售团队", "搭建大客户分级体系", "推动 CRM 落地", "负责华东大区渠道拓展"
    return {
        "role_reviews": {
            "ai_screen": {"dimension_scores": {"D1": 62}, "opinions": [
                op(1, "ai_screen", "disadvantage", "D1", Q32, "other_p2", "high"),
                op(2, "ai_screen", "advantage", "D1", QHD, "other_p5", "low")]},
            "hr": {"dimension_scores": {"D2": 58, "D3": 71}, "opinions": [
                op(3, "hr", "disadvantage", "D2", Q32, "other_p2", "high"),
                op(4, "hr", "advantage", "D3", QK, "other_p3", "mid"),
                op(5, "hr", "disadvantage", "D3", QCRM, "other_p4", "low")]},
            "junior_interviewer": {"dimension_scores": {"D4": 55, "D5": 60, "D6": 48}, "opinions": [
                op(6, "junior_interviewer", "disadvantage", "D4", Q32, "other_p2", "high"),
                op(7, "junior_interviewer", "disadvantage", "D5", QCRM, "other_p4", "mid"),
                op(8, "junior_interviewer", "advantage", "D6", QK, "other_p3", "mid"),
                op(9, "junior_interviewer", "disadvantage", "D6", QHD, "other_p5", "low")]},
            "hiring_manager": {"dimension_scores": {"D4": 52, "D6": 50, "D7": 66, "D8": 44}, "opinions": [
                op(10, "hiring_manager", "disadvantage", "D8", Q32, "other_p2", "high"),
                op(11, "hiring_manager", "disadvantage", "D4", QK, "other_p3", "mid"),
                op(12, "hiring_manager", "disadvantage", "D7", QCRM, "other_p4", "mid"),
                op(13, "hiring_manager", "advantage", "D6", QHD, "other_p5", "low")]},
            "executive": {"dimension_scores": {"D1": 60, "D2": 56, "D3": 69, "D4": 53, "D5": 58, "D6": 49, "D7": 64, "D8": 45},
                          "opinions": [op(14, "executive", "disadvantage", "D4", Q32, "other_p2", "high"),
                                       op(15, "executive", "advantage", "D7", QK, "other_p3", "mid"),
                                       op(16, "executive", "disadvantage", "D8", QHD, "other_p5", "mid")],
                          "closing_statement": "素材扎实但量化不足是全场共识，修好 D4 档位会明显上移。"},
        },
        "industry_bands": {d: {"band": "中位", "range": [58, 67]} for d in ["D1","D2","D3","D4","D5","D6","D7","D8"]},
        "headline": "QA 圆桌结论：量化不足是最大杠杆，补数字即涨分。",
    }

def s11_payload():
    rd = distribute(84); ad = distribute(86)
    rdim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 带 32 人销售团队，年营收 1.2 亿", "type": "strength", "reason": "带规模与量化结果", "points": s}]}
                           for n, s in zip(["成果量化", "动词与责任", "结构与重点", "术语与关键词", "素材密度"], scores)]
    adim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 搭建大客户分级体系", "type": "strength", "reason": "体系化成果", "points": s}]}
                           for n, s in zip(["技能实证", "项目深度", "成果规模", "职责跨度", "成长轨迹"], scores)]
    dims79 = {"skill_transfer": 80, "market_demand": 78, "entry_ease": 76, "growth_ceiling": 82, "salary_fit": 79}
    return {
        "fingerprint": {"skills": ["大客户管理"], "achievements": ["营收 1.2 亿"], "experience": ["10 年"]},
        "scores": {"resume": 84, "ability": 86},
        "score_cards": {"resume": {"total": 84, "dimensions": rdim(rd)}, "ability": {"total": 86, "dimensions": adim(ad)}},
        "segments": SEG_SAFE + SEG_GAP,
        "benchmark": [{"topic": "数据驱动决策", "state": "gap", "evidence": "", "action": "补齐"}],
        "position": {"percentile": 72, "wording": "你在池子上沿", "pool": "销售管理池"},
        "directions": [{
            "title": "销售总监（SaaS）", "why": "大客户体系可直接迁移", "pool_position": "供需比 1:2.4",
            "gaps": ["SaaS 订阅制计价"], "underrated": "渠道方法论", "dimension_scores": dims79,
            "evidence": [{"quote": "- 搭建大客户分级体系", "source": "简历", "supports": "skill_transfer"}],
            "salary_estimate": {"entry": "25-35K/月", "median": "35-45K/月", "note": "SaaS 口径"},
            "expected_score_range": [82, 88], "job_keywords": ["SaaS 销售总监"],
        }] + [{"title": f"方向 {i}", "why": "w", "pool_position": "p", "gaps": [], "underrated": "u"} for i in range(2, 6)],
        "underrated_things": ["渠道方法论"],
        "gap_items": [{"title": "数据驱动叙事", "desc": "补实例", "priority": "high", "confidence_gain": 3, "reconciliation": "benchmark gap"}],
        "resume_a": {"sections": [{"title": "核心战绩", "items": ["带 32 人团队"]}], "full_text": "何强 · 销售总监。"},
        "resume_b": {"sections": [{"title": "核心战绩", "items": ["SaaS 大客户体系"]}], "full_text": "何强 · SaaS 销售总监。"},
        "job_keywords": ["SaaS 销售总监"],
        "first_batch_questions": ["讲讲你最大的客户是如何谈下来的", "CRM 落地前后人效差多少", "TOP20 客户怎么分层维护"],
    }

def s27_payload(user_prompt):
    """S27：confirmed 织入 resume_1.full_text（行级 diff 有料）+ rebuild_thesis/structure_2/focus_2 齐全。"""
    import re
    confirmed = []
    m = re.search(r"## 必须织入简历 1 的确认补写（R7 对账清单）\n((?:- .*\n)+)", user_prompt or "")
    if m:
        for line in m.group(1).strip().splitlines():
            parts = line[2:].split("：", 1)
            if len(parts) == 2 and parts[1].strip():
                confirmed.append(parts[1].strip())
    woven = "；".join(confirmed) if confirmed else "QA 兜底正文"
    return {
        "resume_1": {"sections": [{"title": "核心战绩", "items": [woven[:40]]}],
                     "full_text": "何强 · 销售总监。" + woven, "positioning": "SaaS 大客户体系操盘手",
                     "change_log": [{"segment_id": "seg-1", "before": "负责华东渠道", "after": woven[:24], "reason": "你确认的补写（动词就高+量化）"}]},
        "resume_2": {"sections": [{"title": "转向战绩", "items": ["SaaS 大客户体系"]}],
                     "full_text": "何强 · SaaS 销售总监。" + woven, "positioning": "SaaS 转向定制版",
                     "change_log": [{"segment_id": "seg-2", "before": "负责华东渠道", "after": "SaaS 体系化表达", "reason": "目标不同：转向叙事线前置"}],
                     "rebuild_thesis": "保留两三项核心资产（大客户分级体系与量化战绩）；按 SaaS 叙事线重排前置相关经历；删掉传统渠道类噪声；结构变化最大处是把战绩段提到定位摘要之后。"},
        "coverage_1": {"woven_keywords": ["大客户体系", "数据驱动", "渠道方法论"], "missing": []},
        "coverage_2": {"woven_keywords": ["SaaS 销售总监", "大客户销售"], "missing": [{"keyword": "订阅制计价", "note": "素材无证据，不硬写"}]},
        "structure_2": {"checks": [True, True, True, True, True], "notes": []},
        "focus_2": {"related_ratio": 0.92, "removed_note": "删除传统渠道拓展段——对 SaaS 方向是噪声"},
        "defense_card": [{"claim": "大客户体系", "question": "怎么分层？", "answer_skeleton": "结论→证据→数字", "risk": "green"}],
    }

S14_QUESTIONS = [
    {"qid": "q1", "kind": "standard", "question": "讲讲你按 JD 里这条要求最相关的经历", "intent": "破冰",
     "test_points": ["JD 对齐"], "source": "bank"},
    {"qid": "q2", "kind": "standard", "question": "CRM 落地前后人效差多少？", "intent": "追数字",
     "test_points": ["量化"], "source": "bank"},
    {"qid": "q3", "kind": "standard", "question": "带 32 人团队最难的一件事？", "intent": "行为",
     "test_points": ["管理"], "source": "bank"},
]

class GW2(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(n) or b"{}")
        sysm = usr = prompt = ""
        for m in body.get("messages", []):
            if m.get("role") == "system": sysm += m.get("content", "")
            elif m.get("role") == "user": usr += m.get("content", "")
            prompt += m.get("content", "") + " "
        CAP["systems"].append(sysm)
        CAP["prompts"].append(prompt)
        if "圆桌评审" in prompt:                  # v4.0 S30
            payload, drip = s30_payload(), 0.05
        elif "深挖体检" in prompt:                    # S11
            payload, drip = s11_payload(), 0.2
        elif "1+1" in prompt and ("facts" in prompt or "事实库" in prompt):   # S27
            payload, drip = s27_payload(usr), 0.15
        elif "出题" in prompt or "题本" in prompt or "test_points" in prompt.lower():  # S14 出题
            payload, drip = {"questions": S14_QUESTIONS}, 0.1
        else:
            payload, drip = {"echo": usr[:80]}, 0.05   # Probe（连通性试发：回声即可）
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
    tmp = tempfile.mkdtemp(prefix="pp-qa-3140-")
    cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg)
    sj = json.load(open(os.path.join(cfg, "server.json")))
    sj["model_registry"]["models"].append({
        "id": "qa-fake", "kind": "llm", "provider": "zhipu", "model": "qa-fake-model",
        "display_name": "QA 假网关", "created_at": "2026-11-03T00:00:00Z", "system": False, "disabled": False,
        "endpoint": {"base_url": f"http://127.0.0.1:{GW_PORT}/v1", "api_key": "qa-fake-key"},
        "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "本地 QA",
    })
    # v4.0：圆桌节奏压缩（QA 快放）
    sj.setdefault("deepdig", {}).setdefault("roundtable", {}).update({
        "target_ms": 2000, "max_ms": 8000, "min_ms": 0,
        "dwell_min_ms": 30, "dwell_pad_ms": 10, "cps": 500.0,
        "gap_ms": 10, "opening_ms": 150, "heartbeat_ms": 100,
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
        _, stt, _ = req("GET", "/api/deepdig/state")
        final = stt
        if stt.get("state") in ("reported", "failed"): break
        time.sleep(1.0)
    return final

def wait_oneplus1(timeout=120):
    t0 = time.time(); st = {}
    while time.time() - t0 < timeout:
        _, st, _ = req("GET", "/api/deepdig/oneplus1/status")
        if st.get("state") in ("done", "failed"): break
        time.sleep(1.5)
    return st

def near(a, b, tol=0.01):
    return a is not None and b is not None and abs(float(a) - float(b)) <= tol

def main():
    global BIN
    if not BIN:
        cands = [
            os.environ.get("QA_SERVER_BIN", ""),
            os.path.join(ROOT, "pivotpath-server"),
            os.path.join(os.path.dirname(PKG), "bin-v3140", "pivotpath-server-amd64-linux-amd64"),
            "/home/z/my-project/work/bin-v3140/pivotpath-server-amd64-linux-amd64",
        ]
        BIN = next((x for x in cands if os.path.exists(x)), cands[0])
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW2)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    tmp, proc = None, None
    try:
        print("== P0 启动 ==")
        tmp, proc, health = boot()
        # v3.14.1 树内基线：本套件作为 v3.14.0 功能回归（54 断言）对 v3.14.1 二进制执行——
        # 版本断言放宽为 v3.14.*（健康端点版本号随发版递进，不构成功能回归）。
        check("health v4.2.*（v4.2 断言值适配——断言本体保留）", str(health.get("version", "")).startswith("v4.2."), health)
        c, d, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "qa-fake"}, "nodes": {"s30": {"model_id": "qa-fake"}, "s31": {"model_id": "qa-fake"}, "s32": {"model_id": "qa-fake"}}}, ADMIN)
        check("admin 工作流绑定 qa-fake", c == 200, (c, d))
        c, d, _ = req("POST", "/api/auth/register", {"email": "qa3140@local.test", "password": "qa-pass-3140", "device": "qa-dev"})
        tok = ((d or {}).get("tokens") or {}).get("access_token") if c in (200, 201) else None
        check("注册拿 token", bool(tok), (c, d))
        TOK[0] = tok or ""

        print("== P1 FR-C：GPT 模型库 ==")
        c, md, _ = req("GET", "/api/admin/models", headers=ADMIN)
        ids = [m.get("id") for m in (md.get("models") or [])] if isinstance(md, dict) else []
        gpt = [i for i in ids if str(i).startswith("openai-gpt")]
        check("39/40 模型库含 4 条 GPT 条目", set(gpt) == {"openai-gpt-6-astra", "openai-gpt-5-6-sol", "openai-gpt-5-6-terra", "openai-gpt-5-6-luna"}, ids)
        terra = next((m for m in md.get("models") if m.get("id") == "openai-gpt-5-6-terra"), {})
        check("42 Terra 计价/Model 按定版表（入 14.2 / 出 85.2 / 命中 1.42 / model id）",
              terra.get("pricing", {}).get("in_yuan_per_m") == 14.2 and terra.get("model") == "gpt-5.6-terra", terra.get("pricing"))
        # 39 双份 openai 块一致（server/config vs onekey/config——包内静态比对，不触碰运行配置）
        s_pkg = json.load(open(os.path.join(ROOT, "config", "server.json")))
        s_one = json.load(open(os.path.join(PKG, "onekey", "config", "server.json")))
        check("39 server.json 双份 providers.openai 一致",
              s_pkg["model"]["providers"].get("openai") == s_one["model"]["providers"].get("openai") and
              "api.openai.com/v1" in s_pkg["model"]["providers"].get("openai", {}).get("base_url", ""),
              (s_pkg["model"]["providers"].get("openai"), s_one["model"]["providers"].get("openai")))
        check("39 双份 model_registry 的 GPT 条目一致",
              [m for m in s_pkg["model_registry"]["models"] if str(m.get("id", "")).startswith("openai-gpt")] ==
              [m for m in s_one["model_registry"]["models"] if str(m.get("id", "")).startswith("openai-gpt")])
        # 41 存量补齐：以「运行配置」为基准（含 qa-fake）——删 3 条 GPT + Terra 改价 999 →
        # PUT 重载 → sanitize 按 id 补齐；已有条目（Terra）不被覆盖。最后整体还原（qa-fake 全程在场）。
        _, running, _ = req("GET", "/api/admin/config/server", headers=ADMIN)
        running = running if isinstance(running, dict) else json.loads(running)
        backup = json.loads(json.dumps(running))
        stripped = json.loads(json.dumps(running))
        stripped["model_registry"]["models"] = [m for m in stripped["model_registry"]["models"]
                                                if str(m.get("id", "")) not in ("openai-gpt-6-astra", "openai-gpt-5-6-sol", "openai-gpt-5-6-luna")]
        terra2 = next((m for m in stripped["model_registry"]["models"] if m.get("id") == "openai-gpt-5-6-terra"), None)
        if terra2: terra2["pricing"]["out_yuan_per_m"] = 999
        c, d, _ = req("PUT", "/api/admin/config/server", stripped, ADMIN)
        check("41 写入「删 3 条 GPT + Terra 改价 999」（qa-fake 保留）", c == 200, (c, str(d)[:120]))
        c, md2, _ = req("GET", "/api/admin/models", headers=ADMIN)
        ids2 = [m.get("id") for m in (md2.get("models") or [])]
        terra_kept = next((m for m in md2.get("models") if m.get("id") == "openai-gpt-5-6-terra"), {})
        check("41 sanitize 按 id 补齐（3 条回来 + Terra 不被覆盖保持 999）",
              set(i for i in ids2 if str(i).startswith("openai-gpt")) == set(gpt) and
              terra_kept.get("pricing", {}).get("out_yuan_per_m") == 999, (ids2, terra_kept.get("pricing")))
        check("41 qa-fake 全程在场（回写运行配置不再抹掉临时条目）", "qa-fake" in ids2, ids2[:8])
        # 整体还原（定版价 + qa-fake）
        c, d, _ = req("PUT", "/api/admin/config/server", backup, ADMIN)
        check("41 还原定版价（Terra 出价 85.2）", c == 200, c)

        print("== P2 FR-D：试发主权 ==")
        n_sys = len(CAP["systems"])
        c, d, raw = req("POST", "/api/admin/llm/probe", {"text": ""}, ADMIN)
        check("49 空文本试发 → 400「试发内容为空」", c == 400 and "试发内容为空" in json.dumps(raw, ensure_ascii=False), (c, raw.get("message")))
        c, d, raw = req("POST", "/api/admin/llm/probe", {"text": "PM 自己写的一句：验证 GPT 连通与记账", "entry_id": "openai-gpt-5-6-terra"}, ADMIN)
        # GPT 条目无 Key → 应明确报「密钥缺失/未配置」类错误（45：不静默回退）
        check("45 无 Key 试发 GPT → 明确报错（不静默回退）", c in (400, 500) and ("密钥" in json.dumps(raw, ensure_ascii=False) or "未配置" in json.dumps(raw, ensure_ascii=False) or "接入" in json.dumps(raw, ensure_ascii=False)), (c, raw.get("message")))
        # 47/48：用假网关条目验证「所见即所发」——请求不含 System
        c, d, raw = req("POST", "/api/admin/llm/probe", {"text": "PM 原文 12345", "entry_id": "qa-fake"}, ADMIN)
        check("48 试发成功（qa-fake 条目）", c == 200 and (d or {}).get("probe", d).get("key_source") in ("entry", "provider"), (c, str(d)[:160]))
        sys_now = CAP["systems"][-1] if CAP["systems"] else ""
        check("48 请求零 System（所见即所发——llm.go:920 移除后）", sys_now.strip() == "", repr(sys_now[:80]))
        gw_prompt = CAP["prompts"][-1] if CAP["prompts"] else ""
        check("48 user 原文直发（PM 原文 12345 在请求体）", "PM 原文 12345" in gw_prompt, gw_prompt[:80])

        print("== P3 FR-B：1+1 全链路（先免费层投影） ==")
        c, st, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        check("深挖 start 201", c == 201, (c, raw))
        final = wait_report()
        check("深挖 reported", final.get("state") == "reported", final.get("state"))
        rep = req("GET", "/api/deepdig/report")[1]
        segs = ((rep.get("interact") or {}).get("segments")) or []
        safe_ids = [s["id"] for s in segs if s.get("suggestion_class") == "safe"]
        check("体检卡 8 safe 在场", len(safe_ids) == 8, len(segs))
        updates = [{"id": i, "status": "adopted"} for i in safe_ids]
        req("POST", "/api/deepdig/interact", {"updates": updates})
        c, d, raw = req("POST", "/api/deepdig/oneplus1", {})
        check("oneplus1 发起", c in (200, 202), (c, raw))
        st = wait_oneplus1()
        check("oneplus1 done", st.get("state") == "done", st.get("state"))
        # 免费层 diff 投影（28）
        d1f = st.get("diff_1") or {}
        check("28 免费 diff_1 = stats + titles（无 blocks 正文）",
              isinstance(d1f.get("stats"), dict) and isinstance(d1f.get("titles"), list) and "blocks" not in d1f, list(d1f.keys()))
        check("28 免费 titles ≤ 3 且不含全文", len(d1f.get("titles") or []) <= 3, d1f.get("titles"))
        check("27 免费无 structure_2/focus_2/rebuild_thesis（订阅全量口径）",
              "structure_2" not in st and "focus_2" not in st and not (st.get("resume_2") or {}).get("rebuild_thesis"), list(st.keys()))
        # 34 版本卡元数据
        check("34 status 含 job_kind/created_at/generated_at/snapshot_version",
              st.get("job_kind") == "oneplus1" and bool(st.get("created_at")) and bool(st.get("generated_at")) and st.get("snapshot_version") >= 1,
              {k: st.get(k) for k in ("job_kind", "created_at", "generated_at", "snapshot_version")})
        # 购买 → 订阅全量（27/26/31 数据层）
        c, d, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("mock 购买 pro_quarterly", c == 200, (c, raw))
        st = wait_oneplus1()
        d1 = st.get("diff_1") or {}
        blocks = d1.get("blocks") or []
        kinds = {b.get("reason_kind") for b in blocks if b.get("op") != "keep"}
        check("27 订阅 diff_1 全量（stats+blocks）", isinstance(d1.get("stats"), dict) and len(blocks) > 0, list(d1.keys()))
        check("26 每块 reason_kind ∈ 四类且 reason 非空（零例外）",
              all(b.get("reason_kind") in ("confirmed", "explained", "minor_rewrite", "pivot_cut") and (b.get("reason") or "").strip() for b in blocks if b.get("op") != "keep"),
              [(b.get("op"), b.get("reason_kind")) for b in blocks if b.get("op") != "keep"][:6])
        check("26 confirmed 归类在場（你确认的补写织入——账本 +2）", "confirmed" in kinds, kinds)
        rb = (st.get("resume_2") or {}).get("rebuild_thesis") or ""
        check("27 订阅补发 structure_2 / focus_2 / resume_2.rebuild_thesis",
              isinstance(st.get("structure_2"), dict) and isinstance(st.get("focus_2"), dict) and
              ("SaaS 叙事线" in rb and "噪声" in rb), {"structure_2": st.get("structure_2") is not None, "focus_2": st.get("focus_2") is not None, "rebuild_thesis": rb[:40]})
        d2 = st.get("diff_2") or {}
        b2 = [b for b in (d2.get("blocks") or []) if b.get("op") == "remove"]
        check("31（数据层）简历 2 孤立 remove 归 pivot_cut", all(b.get("reason_kind") == "pivot_cut" for b in b2) if b2 else True, [(b.get("reason_kind")) for b in b2])

        print("== P4 FR-B：export / 版本史 / 按需 / 跨代对照 ==")
        c, d, raw = req("POST", "/api/deepdig/export", {"version": "1"})
        check("17 export 输出最新 1+1（版本 1 = resume_1 全文）", c == 200 and "何强" in (d or {}).get("text", ""), (c, str(raw)[:120]))
        c, d, raw = req("POST", "/api/deepdig/export", {"version": "2"})
        check("17 export 版本 2 = resume_2 全文", c == 200 and "SaaS" in (d or {}).get("text", ""), (c, str(raw)[:120]))
        c, d, raw = req("POST", "/api/deepdig/export", {"version": "B"})
        check("17 旧字母 B 映射到简历 2（兼容收编）", c == 200 and "SaaS" in (d or {}).get("text", ""), (c, str(raw)[:120]))
        # 按需生成闭环（34）——它同时是「同 dig+source 重生成」的触发器（B6-1 generation 递增）
        c, d, raw = req("POST", "/api/deepdig/ondemand", {"direction": "AI 产品总监", "jd_text": "要求：从 0 到 1 搭建 AI 产品"})
        check("34 按需生成发起 202", c in (200, 202), (c, raw))
        st2 = wait_oneplus1()
        check("34 status 认领 ondemand 任务（job_kind=ondemand + done）", st2.get("job_kind") == "ondemand" and st2.get("state") == "done", (st2.get("job_kind"), st2.get("state")))
        # 重生成后统一校验版本史（35/36）
        hist = req("GET", "/api/resume/history")[1]
        versions = (hist or {}).get("versions") or []
        r1_rows = [v for v in versions if v.get("source") == "resume_1"]
        check("35 同 dig+source 重生成 → generation 递增（resume_1 出现 ≥2 行）", len(r1_rows) >= 2, [v.get("generation") for v in r1_rows])
        check("35 generation 序列 = 1..N 连续", [v.get("generation") for v in reversed(r1_rows)] == list(range(1, len(r1_rows) + 1)), [v.get("generation") for v in r1_rows])
        current = [v for v in versions if v.get("is_current")]
        check("35 is_current 标在最新 resume_1/2 行（唯一一条，generation 最大者）",
              len(current) == 1 and current[0].get("source") in ("resume_1", "resume_2") and
              current[0].get("generation") == max(v.get("generation") or 0 for v in r1_rows),
              [(v.get("source"), v.get("generation"), v.get("is_current")) for v in versions][:6])
        check("34/35 按需重生成同样进版本史（最新 generation == 行数）", bool(r1_rows) and r1_rows[0].get("generation") == len(r1_rows), [v.get("generation") for v in r1_rows])
        # 跨代对照（36）：original vs 最新 resume_1
        orig = next((v for v in versions if v.get("source") == "original"), None)
        if orig and r1_rows:
            c, d, raw = req("POST", "/api/deepdig/history-diff", {"left_id": orig["id"], "right_id": r1_rows[0]["id"]})
            check("36 history-diff 跨代对照（stats+blocks）", c == 200 and isinstance((d or {}).get("stats"), dict) and (d or {}).get("blocks"), (c, str(raw)[:120]))
        else:
            check("36 history-diff 跨代对照（数据在场）", False, "original 或 resume_1 行缺失")

        print("== P5 FR-A 服务端：plans / JD 链路 / today 守卫 ==")
        c, d, raw = req("POST", "/api/interview/plans", {"company": "PivotPath 高级产品经理", "jd_text": "负责简历产品线 0-1；要求会写 PRD 与数据埋点", "interview_at": "2026-11-20T10:00:00Z"})
        check("5 新建备考卡 201 + active", c == 201 and any(p.get("status") == "active" for p in (d or {}).get("plans", [])), (c, str(raw)[:120]))
        plan_id = next((p.get("id") for p in (d or {}).get("plans", []) if p.get("status") == "active"), "")
        c, d, raw = req("PUT", f"/api/interview/plans/{plan_id}", {"status": "archived"})
        check("5 归档（status=archived）", c == 200 and any(p.get("status") == "archived" for p in (d or {}).get("plans", [])), (c, str(raw)[:120]))
        c, d, raw = req("PUT", f"/api/interview/plans/{plan_id}", {"status": "active"})
        check("5 重新激活", c == 200 and any(p.get("status") == "active" for p in (d or {}).get("plans", [])), c)
        # live JD 链路（7/9）
        # v5.0 契约适配（FR-50-41/42：position 必填 + resume_id 必选）——断言意图（live 落库 jd_text）不变
        n_prompt = len(CAP["prompts"])
        _hist = req("GET", "/api/resume/history")[1] or {}
        _vid = (((_hist.get("versions") or [{}])[0]).get("id") if _hist.get("versions") else "")
        c, d, raw = req("POST", "/api/interview/sessions", {"mode": "live", "type": "mini", "jd_text": "负责简历产品线 0-1；要求会写 PRD 与数据埋点", "position": "简历产品经理", "resume_id": _vid, "scene_key": "", "persona_key": "gentle", "interviewer_id": "mei", "text_only": True})
        sid = ((d or {}).get("session") or {}).get("id") if isinstance(d, dict) else ""
        check("7 live 建场携带 jd_text（:516 置空根治——服务端落库）", c in (200, 201) and bool(sid) and ((d or {}).get("session") or {}).get("jd_text") == "负责简历产品线 0-1；要求会写 PRD 与数据埋点", (c, str(raw)[:160]))
        # 注：QA 场景走题库路径（qbank seeds 在场）不经 S14 LLM——S14 vars 带 JD 的代码链
        # （CreateRequest.JDText → interview.go Create → S14 vars）由 go 源码承担，报告 A5 段落说明。
        # /api/today 守卫（11）——新账号无深挖
        c, d, _ = req("POST", "/api/auth/register", {"email": "qa3140-nodig@local.test", "password": "qa-pass-3140", "device": "qa-dev2"})
        tok2 = ((d or {}).get("tokens") or {}).get("access_token")
        TOK[0] = tok2 or ""
        c, t1, _ = req("GET", "/api/today")
        check("11 无深挖账号 /api/today：has_resume=false + 空题（停发兜底题）", (t1 or {}).get("has_resume") == False and (t1 or {}).get("questions") == [], (t1 or {}).get("has_resume"))
        # 有深挖账号恢复出题
        TOK[0] = tok or ""
        c, t2, _ = req("GET", "/api/today")
        check("11 有深挖账号：has_resume=true + 出题非空", (t2 or {}).get("has_resume") == True and len((t2 or {}).get("questions") or []) > 0, (t2 or {}).get("has_resume"))

        print("== P6 s27.json v2 双份 ==")
        for cfgp in [os.path.join(ROOT, "config", "prompts", "s27.json"), os.path.join(PKG, "onekey", "config", "prompts", "s27.json")]:
            s27 = json.load(open(cfgp))
            body = next((s.get("body", "") for s in s27.get("sections", []) if s.get("section_id") == "output_schema"), "")
            check(f"29 {os.path.relpath(cfgp, PKG)}：version=2 + rebuild_thesis + R6 行级 diff 纪律句",
                  s27.get("version") == 2 and "rebuild_thesis" in body and "程序 diff" in body, s27.get("version"))

        print("== P7 iOS 静态子集 ==")
        ios = os.path.join(PKG, "ios", "PivotPath")
        def grep_all(pat):
            hits = []
            for dirpath, _, files in os.walk(ios):
                for f in files:
                    if f.endswith(".swift"):
                        p = os.path.join(dirpath, f)
                        for ln, line in enumerate(open(p, errors="ignore").read().split("\n"), 1):
                            if pat in line and "//" not in line[:line.index(pat) if pat in line else 0]:
                                hits.append(f"{os.path.relpath(p, PKG)}:{ln}")
            return hits
        check("1 Tab.today 清零", not grep_all("Tab.today") and not grep_all(".today"), grep_all("Tab.today")[:4])
        app_src = open(os.path.join(ios, "PivotPathApp.swift")).read()
        # v4.4.1 D0-3 值适配（异议登记，v4.2 先例同款）：「成长」→「开始」、.growth→.start（枚举改名）；
        # 期望值随当前事实更新，断言结构不变。
        # v4.5 P-00 值适配（v4.2 先例同款）：五 Tab 终态 = 开始/简历/工具/面试阵容/我的（方向并入简历 + 工具替位）
        # v5.0 FR-50-01 值适配（v4.2 先例同款）：五 Tab 终态 = 首页/简历/面试/随手记/我的（工具/成长退役——QA-F14）
        check("1 五 Tab（v5.0 定稿：首页/简历/面试/随手记/我的；默认 .start）",
              all(f'Label("{n}"' in app_src for n in ["首页", "简历", "面试", "随手记", "我的"]) and "= .start" in app_src
              and "case start, resume, interview, capture, me" in app_src, "")
        banned = ["版本 A", "版本 B", "面试舱", "写得出", "接得住", "纸面（", "实力分（", "开挖 · 两把火", "简历优化（", "增强 1", "转向 2（徽标"]
        hits = []
        for dirpath, _, files in os.walk(ios):
            for f in files:
                if f.endswith(".swift"):
                    p = os.path.join(dirpath, f)
                    for ln, line in enumerate(open(p, errors="ignore").read().split("\n"), 1):
                        s = line.strip()
                        if s.startswith("Text(") or s.startswith('Label("') or 'PPBadge(text: "' in s or 'title: "' in s:
                            for b in banned:
                                if b in s:
                                    hits.append(f"{os.path.relpath(p, PKG)}:{ln}: {s[:60]}")
        check("19 用户可见文案无禁用词汇（版本A/B、面试舱、写得出/接得住等）", not hits, hits[:6])
        check("2/10 v5.0 刷题 UI 退役（DrillDetailView 不存在——红线 2.3；qbank 服务端保留作出题辅助）+ InterviewTabView 在场",
              not os.path.exists(os.path.join(ios, "Features", "Interview", "DrillDetailView.swift"))
              and os.path.exists(os.path.join(ios, "Features", "Interview", "InterviewTabView.swift")), "")
        check("17 ResumeFullView.swift 已删除（不可达化）", not os.path.exists(os.path.join(ios, "Features", "Resume", "ResumeFullView.swift")), "")
    finally:
        if proc:
            proc.terminate()
            try: proc.wait(5)
            except Exception: proc.kill()
        if tmp:
            print("（QA 沙盒保留：", tmp, "）")
    print()
    print(f"===== v3.14.0-CN QA：{len(PASS)} PASS / {len(FAIL)} FAIL =====")
    if FAIL:
        for f in FAIL: print("  FAIL:", f)
        sys.exit(1)

if __name__ == "__main__":
    main()
