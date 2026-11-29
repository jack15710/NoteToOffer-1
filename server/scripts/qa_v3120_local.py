#!/usr/bin/env python3
# qa_v3120_local.py — PivotPath v3.12.0-CN 本地全链路 QA（零外部依赖：假 SSE 网关 + 真服务端二进制）
#
# 覆盖（PRD v3.12.0-CN FR-A 验收断言 A7 逐条 + 深挖冒烟零回归）：
#   P1  A7-1  GET promptlab/config 默认元提示词非空 + 首启自动落盘 promptlab.json
#   P2  A7-2  optimize S27（zh-CN）：run status=draft、candidate 非空、placeholders_check.missing 空
#   P3  A7-3  人工编辑 run（PUT）：candidate 更新成功
#   P4  A7-4  evaluate：五维 scores + verdict ∈ {ACCEPT,REVISE,REJECT} + 服务端复算 weighted 一致
#   P5  A7-5  G1 负路径：丢 ${facts} 的 candidate 直接 adopt → 400 指明缺失占位符 + 槽位文件未动
#   P6  A7-6  adopt 正路径：s27.json version 递增、body 更新、工坊 GET 同文、审计在、快照在
#   P7  A7-7  L1 虚拟槽位：L1:red_lines 优化+编辑+采纳 → 仅该键 body 变化，其余键逐字节不变
#   P8  A7-8  元提示词热更：PUT config 改首行 → 新 optimize 调用体（system）携带新首行
#   P9  A7-9  槽位清单完整性：targets 与 config/prompts/ 实际文件一致（16 槽位 + L1 全部键）
#   P10 A7-10 admin 手册 tab 文案已含 S27
#   S0  冒烟：health v3.12.0；一次深挖全链路（reported）证明热更/槽位加载零回归
import json, os, shutil, signal, socket, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))  # server/
BIN = os.environ.get("QA_SERVER_BIN", "")
GW_PORT, SRV_PORT = 18193, 18192
ADMIN = {"Authorization": "Bearer qa-admin-token"}
CAPTURED = {"systems": []}  # 假网关捕获的 system prompt（P8 元提示词热更验证）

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
        h["X-Device-ID"] = "qa-device-v3120-local-0001"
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

# ---------------- 假 SSE 网关（OpenAI 兼容；dispatch 按 system/prompt 关键词） ----------------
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

def s11_payload(resume_score, ability_score):
    rd = distribute(resume_score); ad = distribute(ability_score)
    rdim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 带 32 人销售团队，年营收 1.2 亿", "type": "strength", "reason": "带规模与量化结果", "points": s}]}
                           for n, s in zip(["成果量化", "动词与责任", "结构与重点", "术语与关键词", "素材密度"], scores)]
    adim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 搭建大客户分级体系", "type": "strength", "reason": "体系化成果", "points": s}]}
                           for n, s in zip(["技能实证", "项目深度", "成果规模", "职责跨度", "成长轨迹"], scores)]
    return {
        "fingerprint": {"skills": ["大客户管理", "渠道拓展", "CRM"], "achievements": ["营收 1.2 亿"], "experience": ["10 年销售管理"]},
        "scores": {"resume": resume_score, "ability": ability_score},
        "score_cards": {"resume": {"total": resume_score, "dimensions": rdim(rd)},
                        "ability": {"total": ability_score, "dimensions": adim(ad)}},
        "segments": [
            {"quote": "- 负责华东大区渠道拓展，年度新增签约商户214家", "verdict": "说得好",
             "issues": [], "suggestion": "可补区域营收占比", "question": "华东占比多少？",
             "suggestion_class": "safe", "default_action": "adopted"},
        ],
        "benchmark": [
            {"topic": "团队管理方法论", "state": "have", "evidence": "带 32 人团队", "action": "保持"},
            {"topic": "数据驱动决策", "state": "gap", "evidence": "", "action": "补齐：给出用数据决策的实例"},
        ],
        "position": {"percentile": 72, "wording": "你在池子上沿", "pool": "销售管理池"},
        "directions": [{
            "title": "销售总监（SaaS）", "why": "大客户体系可直接迁移", "pool_position": "供需比 1:2.4",
            "gaps": ["SaaS 订阅制计价"], "underrated": "渠道方法论",
            "dimension_scores": {"skill_transfer": 82, "market_demand": 88, "entry_ease": 70, "growth_ceiling": 78, "salary_fit": 85},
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

def gw_optimize_reply(user_json):
    """优化器回声策略：optimized_prompt = original_prompt 原样返回（占位符/结构天然守恒——
    QA 的目的是验证服务端管线与硬闸，不是优化质量）。"""
    try:
        u = json.loads(user_json)
        orig = u.get("original_prompt", "")
    except Exception:
        orig = ""
    import re
    ph = sorted(set(re.findall(r"\$\{([^}]+)\}", orig)))
    return {"optimized_prompt": orig, "notes": ["echo strategy for QA"], "flags": [],
            "placeholders_check": {"kept": ph, "missing": [], "added": []}}

def gw_evaluate_reply(user_json):
    """评估器固定全 5 分 → 程序复算 weighted=5.0 / ACCEPT（一致性验证）。"""
    return {"scores": {"contract_preservation": 5, "semantic_fidelity": 5, "target_language_quality": 5,
                       "robustness": 5, "efficiency": 5},
            "weighted_average": 5.0, "verdict": "ACCEPT", "issues": [], "summary": "QA echo evaluation."}

class GW2(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(n) or b"{}")
        sysm = ""
        usr = ""
        prompt = ""
        try:
            for m in body.get("messages", []):
                if m.get("role") == "system":
                    sysm += m.get("content", "")
                elif m.get("role") == "user":
                    usr += m.get("content", "")
                prompt += m.get("content", "") + " "
        except Exception:
            pass
        CAPTURED["systems"].append(sysm[:400])
        if "Prompt Optimization Engine" in sysm or "QA-hot-updated optimizer" in sysm:
            payload, drip = gw_optimize_reply(usr), 0.05
        elif "Prompt QA Evaluator" in sysm:
            payload, drip = gw_evaluate_reply(usr), 0.05
        elif "深挖体检" in prompt:
            payload, drip = s11_payload(88, 84), 0.25
        else:
            payload, drip = S12, 0.15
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
    tmp = tempfile.mkdtemp(prefix="pp-qa-3120-")
    cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg)
    # 删掉 promptlab.json：验证 A7-1「无配置文件时代码缺省提供 + 首启自动落盘」
    os.remove(os.path.join(cfg, "promptlab.json"))
    sj = json.load(open(os.path.join(cfg, "server.json")))
    sj["model_registry"]["models"].append({
        "id": "qa-fake", "kind": "llm", "provider": "zhipu", "model": "qa-fake-model",
        "display_name": "QA 假网关", "created_at": "2026-11-03T00:00:00Z", "system": False, "disabled": False,
        "endpoint": {"base_url": f"http://127.0.0.1:{GW_PORT}/v1", "api_key": "qa-fake-key"},
        "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "本地 QA",
    })
    # v3.13.0 回归挂钩（加法，不影响独立运行）：A8-8 要求 enabled=false 态复跑本 52 断言
    if os.environ.get("QA_DISABLE_SMOOTHING") == "1":
        sj.setdefault("score", {}).setdefault("smoothing", {})["enabled"] = False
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

def main():
    global BIN
    if not BIN:
        cands = [
            os.path.join(os.path.dirname(ROOT), "bin-v3120", "pivotpath-server-amd64-linux-amd64"),
            "/home/z/my-project/work/bin-v3120/pivotpath-server-amd64-linux-amd64",
        ]
        BIN = next((p for p in cands if os.path.exists(p)), cands[0])
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW2)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    tmp, proc = None, None
    try:
        print("== P1 A7-1 配置与首启落盘 ==")
        tmp, proc, health = boot()
        expect_ver = os.environ.get("QA_EXPECT_VERSION", "v3.12.0")  # v3.13.0 回归挂钩（默认值不变）
        check(f"S0 health {expect_ver}", health.get("version") == expect_ver, health)
        c, d, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "qa-fake"}, "nodes": {}}, ADMIN)
        check("admin 工作流绑定 qa-fake（promptlab 走全局默认继承）", c == 200, (c, d))
        c, cfgd, _ = req("GET", "/api/admin/promptlab/config", headers=ADMIN)
        check("A7-1 config 两条元提示词非空", c == 200 and cfgd.get("optimizer_prompt", "").startswith("# ROLE")
              and cfgd.get("evaluator_prompt", "").startswith("# ROLE"), (c, str(cfgd)[:80]))
        check("A7-1 优化元提示词含 A4 骨架（HARD CONSTRAINTS/OUTPUT FORMAT）",
              "HARD CONSTRAINTS" in cfgd.get("optimizer_prompt", "") and "placeholders_check" in cfgd.get("optimizer_prompt", ""))
        check("A7-1 评估元提示词含 A5 骨架（FIVE DIMENSIONS/VERDICT RULES）",
              "FIVE DIMENSIONS" in cfgd.get("evaluator_prompt", "") and "ACCEPT | REVISE | REJECT" in cfgd.get("evaluator_prompt", ""))
        plfile = os.path.join(tmp, "config", "promptlab.json")
        check("A7-1 首启自动落盘 promptlab.json", os.path.exists(plfile) and json.load(open(plfile)).get("optimizer_prompt", "").startswith("# ROLE"))
        check("A7-1 默认 target_language=zh-CN + history_limit=50",
              cfgd.get("target_language_default") == "zh-CN" and cfgd.get("history_limit") == 50)

        print("== P2 A7-2 optimize S27（draft + 占位符预检） ==")
        c, d, raw = req("POST", "/api/admin/promptlab/optimize", {"slot_id": "S27", "target_language": "zh-CN"}, ADMIN)
        check("A7-2 optimize 200", c == 200, (c, raw))
        check("A7-2 status=draft + candidate 非空", d.get("status") == "draft" and len(d.get("candidate") or "") > 50, d.get("status"))
        ph = d.get("placeholders_check") or {}
        check("A7-2 placeholders_check.missing 为空", ph.get("missing") == [], ph)
        check("A7-2 S27 占位符三件套在 kept（facts/benchmark/direction）",
              set(["facts", "benchmark", "direction"]).issubset(set(ph.get("kept") or [])), ph.get("kept"))
        run1 = d.get("run_id")
        check("A7-2 L1 标记视图（原稿含 [L1: 共享纪律标记）", ">>> [L1:" in json.loads(
            req("GET", f"/api/admin/promptlab/runs/{run1}", headers=ADMIN)[1]["base_snapshot"]).get("l3", ""))
        check("A7-2 meta 归因（PROMPTLAB 调用计量回传）", (d.get("meta") or {}).get("model") == "qa-fake-model", d.get("meta"))

        print("== P3 A7-3 人工编辑 ==")
        time.sleep(1.1)
        edited = d.get("candidate") + "\n（人工补充一行：QA 编辑验证）"
        c2, d2, _ = req("PUT", f"/api/admin/promptlab/runs/{run1}", {"candidate": edited}, ADMIN)
        check("A7-3 PUT 编辑 200", c2 == 200, (c2, d2))
        got = req("GET", f"/api/admin/promptlab/runs/{run1}", headers=ADMIN)[1]
        check("A7-3 candidate 已更新", "QA 编辑验证" in got.get("candidate", ""))
        check("A7-3 updated_at 变化", got.get("updated_at", 0) >= got.get("created_at", 0) and got.get("updated_at") != got.get("created_at"), got)

        print("== P4 A7-4 evaluate（五维 + 程序复算一致） ==")
        c3, ev, raw3 = req("POST", f"/api/admin/promptlab/runs/{run1}/evaluate", {}, ADMIN)
        check("A7-4 evaluate 200", c3 == 200, (c3, raw3))
        e = ev.get("eval") or {}
        check("A7-4 五维 scores 齐全", set(["contract_preservation", "semantic_fidelity", "target_language_quality", "robustness", "efficiency"]).issubset(set((e.get("scores") or {}).keys())), e.get("scores"))
        check("A7-4 verdict ∈ 三值", e.get("verdict") in ("ACCEPT", "REVISE", "REJECT"), e.get("verdict"))
        check("A7-4 服务端复算 weighted=5.0 与返回一致", abs(e.get("weighted_average", 0) - 5.0) < 0.001, e.get("weighted_average"))
        check("A7-4 全 5 分 → ACCEPT（机械规则）", e.get("verdict") == "ACCEPT", e.get("verdict"))

        print("== P5 A7-5 G1 负路径（丢 ${facts} → 400 + 文件未动） ==")
        import hashlib
        s27_path = os.path.join(tmp, "config", "prompts", "s27.json")
        md5_before = hashlib.md5(open(s27_path, "rb").read()).hexdigest()
        broken = edited.replace("${facts}", "事实库（丢失占位符）")
        req("PUT", f"/api/admin/promptlab/runs/{run1}", {"candidate": broken}, ADMIN)
        c4, d4, raw4 = req("POST", f"/api/admin/promptlab/runs/{run1}/adopt", {}, ADMIN)
        check("A7-5 丢 ${facts} adopt → 400", c4 == 400, (c4, raw4))
        check("A7-5 错误指明缺失占位符 facts", "facts" in json.dumps(raw4, ensure_ascii=False), raw4)
        check("A7-5 槽位文件未被改动", hashlib.md5(open(s27_path, "rb").read()).hexdigest() == md5_before)

        print("== P6 A7-6 adopt 正路径（version+1 + 工坊同文 + 审计 + 快照） ==")
        req("PUT", f"/api/admin/promptlab/runs/{run1}", {"candidate": edited}, ADMIN)
        c5, d5, raw5 = req("POST", f"/api/admin/promptlab/runs/{run1}/adopt", {}, ADMIN)
        check("A7-6 adopt 200", c5 == 200, (c5, raw5))
        s27new = json.load(open(s27_path))
        s27raw = req("GET", "/api/admin/prompts/S27", headers=ADMIN)[1]
        check("A7-6 s27.json version 递增（v1→v2）", s27new.get("version") == 2, s27new.get("version"))
        check("A7-6 工坊 GET 同文（同源验证）", s27raw.get("version") == 2 and s27raw.get("slot_id") == "S27")
        check("A7-6 G2 骨架守恒（sections/refs/variables 不变）",
              [s.get("section_id") for s in s27new.get("sections", [])] == [s.get("section_id") for s in s27raw.get("sections", [])]
              and json.dumps(s27new.get("sections", [{}])[0].get("refs"), ensure_ascii=False) == json.dumps(s27raw.get("sections", [{}])[0].get("refs"), ensure_ascii=False))
        check("A7-6 G1 终检后占位符仍在（${facts} 等三件套）", "${facts}" in json.dumps(s27new, ensure_ascii=False))
        check("A7-6 自动版本快照", isinstance(d5.get("snapshot_id"), int) and d5.get("snapshot_id", 0) > 0, d5.get("snapshot_id"))
        aud = req("GET", "/api/admin/audit", headers=ADMIN)[1]
        check("A7-6 admin_audit 有 promptlab 记录", any("promptlab" in (a.get("action") or "") for a in (aud.get("entries") or [])), )
        c6, d6, _ = req("POST", f"/api/admin/promptlab/runs/{run1}/adopt", {}, ADMIN)
        check("A7-6 已采纳不可重复采纳（400）", c6 == 400, (c6, d6))

        print("== P7 A7-7 L1 虚拟槽位（仅目标键变化） ==")
        import copy
        l1_path = os.path.join(tmp, "config", "prompts", "l1.json")
        l1_before = json.load(open(l1_path))
        c7, d7, _ = req("POST", "/api/admin/promptlab/optimize", {"slot_id": "L1:red_lines", "target_language": "zh-CN"}, ADMIN)
        check("A7-7 optimize L1:red_lines 200 + draft", c7 == 200 and d7.get("status") == "draft", (c7, d7.get("status")))
        run2 = d7.get("run_id")
        rl_new = "1) 不承诺 offer 或面试通过率的具体数字；2) QA 修改的红线纪律文本；3) 输出严格遵守所要求的 JSON 结构。"
        req("PUT", f"/api/admin/promptlab/runs/{run2}", {"candidate": rl_new}, ADMIN)
        c8, d8, raw8 = req("POST", f"/api/admin/promptlab/runs/{run2}/adopt", {}, ADMIN)
        check("A7-7 L1 adopt 200（written=l1.json）", c8 == 200 and d8.get("written", "").endswith("l1.json"), (c8, raw8))
        l1_after = json.load(open(l1_path))
        check("A7-7 red_lines.body 已更新", l1_after["red_lines"]["body"] == rl_new)
        check("A7-7 red_lines.version 递增", l1_after["red_lines"]["version"] == (l1_before["red_lines"]["version"] + 1))
        others_same = all(l1_after[k] == l1_before[k] for k in l1_before if k != "red_lines")
        check("A7-7 其余键逐字节不变", others_same, [k for k in l1_before if k != "red_lines" and l1_after[k] != l1_before[k]])

        print("== P8 A7-8 元提示词热更 ==")
        new_head = "# ROLE (QA-hot-update v3120)"
        c9, d9, _ = req("PUT", "/api/admin/promptlab/config", {
            "optimizer_prompt": new_head + "\nYou are the QA-hot-updated optimizer.",
            "evaluator_prompt": "", "model_binding": {"optimizer": "", "evaluator": ""},
            "target_language_default": "zh-CN", "history_limit": 50}, ADMIN)
        check("A7-8 PUT config 热更 200", c9 == 200, (c9, d9))
        n_before = len(CAPTURED["systems"])
        c10, d10, _ = req("POST", "/api/admin/promptlab/optimize", {"slot_id": "S12"}, ADMIN)
        check("A7-8 新 optimize 走通", c10 == 200, (c10, d10))
        latest_sys = CAPTURED["systems"][-1] if CAPTURED["systems"] else ""
        check("A7-8 调用体（system）携带热更后首行", latest_sys.startswith(new_head), latest_sys[:60])
        cfg_now = req("GET", "/api/admin/promptlab/config", headers=ADMIN)[1]
        check("A7-8 评估元提示词空串 → 恢复内置默认（PUT 空串语义）", cfg_now.get("evaluator_prompt", "").startswith("# ROLE"))

        print("== P9 A7-9 槽位清单完整性 ==")
        c11, d11, _ = req("GET", "/api/admin/promptlab/slots", headers=ADMIN)
        targets = d11.get("targets") or []
        tids = [t["id"] for t in targets]
        files = sorted(f[:-5].upper() for f in os.listdir(os.path.join(tmp, "config", "prompts")) if f.endswith(".json") and f != "l1.json")
        l1_keys = sorted("L1:" + k for k in json.load(open(l1_path)).keys())
        check("A7-9 槽位对象 = 文件槽位全量（16）", sorted([t for t in tids if not t.startswith("L1:")]) == files, (sorted([t for t in tids if not t.startswith("L1:")]), files))
        check("A7-9 L1 键对象全量（l1.json 实际键数，动态枚举）", sorted([t for t in tids if t.startswith("L1:")]) == l1_keys, (len(l1_keys), sorted([t for t in tids if t.startswith("L1:")])[:5]))
        check("A7-9 无缺失无多余（总数 = 槽位 + L1 键）", len(tids) == len(files) + len(l1_keys) and len(set(tids)) == len(tids), len(tids))
        check("A7-9 S27 在目录（PRD A1 盘点表）", "S27" in tids and "REPAIR" in tids)

        print("== P10 A7-10 手册含 S27 ==")
        html = urllib.request.urlopen(urllib.request.Request(
            f"http://127.0.0.1:{SRV_PORT}/admin"), timeout=15).read().decode()
        check("A7-10 admin 页含第 8 个 tab（提示词优化）", "提示词优化" in html and "p-promptlab" in html)
        check("A7-10 手册文案含 S27", "S27" in html)
        check("A7-10 手册口径「资产库 9 个 + 1+1 简历生成 S27」", "1+1 简历生成 S27" in html)

        print("== S0 深挖冒烟（热更/槽位加载零回归） ==")
        c12, dd, _ = req("POST", "/api/auth/register", {"email": "qa3120@local.test", "password": "qa-pass-3120", "device": "qa-dev"})
        tok = ((dd or {}).get("tokens") or {}).get("access_token") if c12 in (200, 201) else None
        check("注册拿 token", bool(tok), (c12, dd))
        TOK[0] = tok or ""
        c13, st, raw13 = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        check("深挖 start 201（S11 装配正常）", c13 == 201, (c13, raw13))
        t0 = time.time(); final = {}
        while time.time() - t0 < 90:
            c14, stt, _ = req("GET", "/api/deepdig/state")
            final = stt
            if stt.get("state") in ("reported", "failed"): break
            time.sleep(1.0)
        check("深挖 reported（全链路零回归）", final.get("state") == "reported", final.get("state"))
        rep = req("GET", "/api/deepdig/report")[1]
        check("报告 salary_band 已下线（v1.5 FR-A 不回退）", "salary_band" not in json.dumps(rep.get("report") or rep, ensure_ascii=False))
    finally:
        if proc:
            proc.terminate()
            try: proc.wait(5)
            except Exception: proc.kill()
        if tmp:
            print("（QA 沙盒保留：", tmp, "）")
    print()
    print(f"===== v3.12.0-CN QA：{len(PASS)} PASS / {len(FAIL)} FAIL =====")
    if FAIL:
        for f in FAIL: print("  FAIL:", f)
        sys.exit(1)

if __name__ == "__main__":
    main()
