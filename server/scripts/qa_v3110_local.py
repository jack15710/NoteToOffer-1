#!/usr/bin/env python3
# qa_v3110_local.py — PivotPath v3.11.0 本地全链路 QA（零外部依赖：假 SSE 网关 + 真服务端二进制）
#
# 覆盖（PRD v1.5 验收断言逐条）：
#   S1  启动 + health v3.11.0 + admin 工作流绑定
#   S2  FR-B 等待页真实进度：stages 形状 / stage 推进 / progress 单调不倒退 ≤97 / chars_out 增长 /
#       reported→100（SSE 流式字符计数 = 真实 consumeSSE 路径，非 mock）
#   S3  FR-C 幂等：运行中连点 5 次开挖 → 同 dig_id + already_running=true + 免费额度只扣 1
#   S4  FR-A 报告无 salary_band；方向卡 salary_estimate 在场
#   S5  FR-D 原文重投：模型漂移 91 → 强制沿用历史 88（服务端确定性强制）
#   S6  FR-D 只增不改：模型返 85 → 钳制 ≥88
#   S7  FR-D oneplus1：版本库 resume_1/resume_2 行 + 不变式 resume_1_final ≥ s0 + M2 硬保证
#   S8  FR-E founding_remaining 透出
#   S9  FR-D 版本史端点（hash/来源/分数齐全）
#   S10 FR-C 失败路径：解绑工作流 → failed + error 透出 + inputs 保留（失败不阻塞新单）
import json, os, shutil, signal, socket, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))  # server/
BIN = os.environ.get("QA_SERVER_BIN", "")
GW_PORT, SRV_PORT = 18191, 18190
ADMIN = {"Authorization": "Bearer qa-admin-token"}

PASS, FAIL = [], []
def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else "  ✗ FAIL ") + name + (("  | " + str(detail)[:220]) if (detail and not cond) else ""))

TOK = [""]  # Bearer token（注册后填充——避开设备号限流桶）

def req(method, path, body=None, headers=None, timeout=40):
    h = {"Content-Type": "application/json"}
    if TOK[0]:
        h["Authorization"] = "Bearer " + TOK[0]
    else:
        h["X-Device-ID"] = "qa-device-v3110-local-0001"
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
            raw = {"ok": False, "error_code": "NON_JSON", "message": "http %d" % e.code}
        return e.code, raw.get("data", raw), raw

# ---------------- 假 SSE 网关（OpenAI 兼容；dispatch 按提示词关键词） ----------------
RESUME_BASE = (
    "何强 · 大区销售总监 · 10 年\n"
    "- 带 32 人销售团队，年营收 1.2 亿，续约率高于行业均值 12 个点\n"
    "- 搭建大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%\n"
    "- 推动 CRM 落地，人效提升 28%\n"
    "- 负责华东大区渠道拓展，年度新增签约商户 214 家"
)
dig_counter = {"n": 0}

def distribute(total, n=5, lo=10, hi=20):
    """把 total 分到 n 个维（每维 [lo,hi]，R12 要求 sum==total 且各维在界内）"""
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
    rd = distribute(resume_score)  # 成果量化/动词与责任/结构与重点/术语与关键词/素材密度
    ad = distribute(ability_score)  # 技能实证/项目深度/成果规模/职责跨度/成长轨迹
    rdim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 带 32 人销售团队，年营收 1.2 亿，续约率高于行业均值 12 个点",
                                       "type": "strength", "reason": "带规模与量化结果", "points": s}]}
                           for n, s in zip(["成果量化", "动词与责任", "结构与重点", "术语与关键词", "素材密度"], scores)]
    adim = lambda scores: [{"name": n, "max": 20, "score": s,
                            "items": [{"quote": "- 搭建大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%",
                                       "type": "strength", "reason": "体系化成果", "points": s}]}
                           for n, s in zip(["技能实证", "项目深度", "成果规模", "职责跨度", "成长轨迹"], scores)]
    return {
        "fingerprint": {"skills": ["大客户管理", "渠道拓展", "CRM"], "achievements": ["营收 1.2 亿"], "experience": ["10 年销售管理"]},
        "scores": {"resume": resume_score, "ability": ability_score},
        "score_cards": {"resume": {"total": resume_score, "dimensions": rdim(rd)},
                        "ability": {"total": ability_score, "dimensions": adim(ad)}},
        "segments": [
            {"quote": "- 负责 华东大区渠道拓展，年度新增签约商户 214 家".replace(" ", ""), "verdict": "说得好",
             "issues": [], "suggestion": "可补区域营收占比", "question": "华东占比多少？",
             "suggestion_class": "safe", "default_action": "adopted"},
            {"quote": "- 推动 CRM 落地，人效提升 28%", "verdict": "有问题",
             "issues": ["人效口径未说明"], "suggestion": "注明人效=人均产单量还是营收",
             "question": "28% 怎么算的？", "suggestion_class": "safe", "default_action": "adopted"},
        ],
        "benchmark": [
            {"topic": "团队管理方法论", "state": "have", "evidence": "带 32 人团队", "action": "保持"},
            {"topic": "数据驱动决策", "state": "gap", "evidence": "", "action": "补齐：给出用数据决策的实例"},
            {"topic": "跨部门协作", "state": "unwritten", "evidence": "", "action": "补写一段跨部门案例"},
        ],
        "position": {"percentile": 72, "wording": "你在池子上沿", "pool": "销售管理池"},
        "directions": [{
            "title": "销售总监（SaaS）", "why": "大客户体系可直接迁移", "pool_position": "供需比 1:2.4",
            "gaps": ["SaaS 订阅制计价"], "underrated": "渠道方法论",
            "dimension_scores": {"skill_transfer": 82, "market_demand": 88, "entry_ease": 70, "growth_ceiling": 78, "salary_fit": 85},
            "evidence": [{"quote": "- 搭建大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%", "source": "简历", "supports": "skill_transfer"}],
            "salary_estimate": {"entry": "25-35K/月", "median": "35-45K/月", "note": "一线城市 SaaS 口径（素材未注明城市，按一线/新一线混合口径【推断】）"},
            "expected_score_range": [82, 88], "job_keywords": ["SaaS 销售总监", "大客户销售"],
        }] + [{"title": f"方向 {i}", "why": "w", "pool_position": "p", "gaps": [], "underrated": "u"} for i in range(2, 6)],
        "underrated_things": ["渠道方法论", "续约率管理"],
        "gap_items": [{"title": "数据驱动叙事", "desc": "补一个用数据决策的实例", "priority": "high", "confidence_gain": 3, "reconciliation": "benchmark gap 态"}],
        "resume_a": {"sections": [{"title": "核心战绩", "items": ["带 32 人团队 · 年营收 1.2 亿", "TOP20 客户占比 41%→63%"]}], "full_text": "何强 · 销售总监：带 32 人团队，年营收 1.2 亿。"},
        "resume_b": {"sections": [{"title": "核心战绩", "items": ["SaaS 方向：大客户分级体系迁移"]}], "full_text": "何强 · SaaS 销售总监：大客户体系 41%→63%。"},
        "version_compare": [{"bullet": "定位", "a": "销售总监", "b": "SaaS 销售总监"}],
        "first_batch_questions": ["讲讲 TOP20 客户占比提升的抓手"],
        "_pad": "观察备注：" + ("本段为 QA 观测窗口填充，不参与解析。" * 260),  # 拉长流式窗口（进度/幂等观测）
    }

S12 = {
    "jd_decode": {"surface": ["3 年以上销售经验"], "real": [{"jd_says": "抗压能力强", "actually_wants": "能扛 KPI 并带团队打硬仗", "why": "销售岗常态"}], "latent": ["期望有渠道资源"]},
    "item_grades": [{"item": "年营收 1.2 亿", "grade": "green", "note": "可验证"}],
    "pain_card": {"why_hiring": "扩区", "team_context": "新组建华东 SaaS 组"},
    "coverage_map": [{"area": "大客户", "status": "green", "detail": "全覆盖"}],
    "prediction_list": [{"question": "怎么打 SaaS 客户?", "probability": "高", "struck": False}],
    "market_calibration": {"pool": "SaaS 销售池", "vs_pool": [{"dim": "成果量化", "you": "强", "pool_top25": "强"}]},
    "campaign_material": {"interviewer_profile": "Growth 型", "calendar_14d": ["D1 复盘"], "negotiation": "锚定 40K", "counter_asks": ["远程"]},
}
S27 = {
    "resume_1": {"sections": [{"title": "核心战绩", "items": ["带 32 人团队 · 年营收 1.2 亿（续约率 +12pt）"]}], "full_text": "何强 · 销售总监：带 32 人团队，年营收 1.2 亿，续约率高于行业 12 点。", "change_log": []},
    "resume_2": {"sections": [{"title": "核心战绩", "items": ["SaaS 迁移版"]}], "full_text": "何强 · SaaS 销售总监。", "change_log": []},
    "coverage_1": {"woven_keywords": ["续约率"], "missing": []}, "coverage_2": {"woven_keywords": [], "missing": [{"keyword": "SaaS 案例", "note": "素材无证据，不硬写"}]},
    "defense_card": [{"claim": "营收 1.2 亿", "question": "口径?", "answer": "所辖大区签约口径", "risk": "green"}],
}

class GW(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        n = len(self.rfile.read(int(self.headers.get("Content-Length", 0))))
        body = json.loads(self.rfile.read(0) or b"{}") if n == 0 else None
        # 重新读 body（上面已消费）
        self._serve()
    def _serve(self):
        # body 已在上层读取丢失——改为在 do_POST 里直接处理
        pass

class GW2(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        try:
            body = json.loads(raw)
            prompt = " ".join(m.get("content", "") for m in body.get("messages", []))
        except Exception:
            prompt = ""
        if "深挖体检" in prompt:
            dig_counter["n"] += 1
            n = dig_counter["n"]
            if n == 1:   payload = s11_payload(88, 84)     # 首挖
            elif n == 2: payload = s11_payload(91, 86)     # 原文重投：模型漂移（应被强制回 88）
            elif n == 3: payload = s11_payload(85, 80)     # 只增不改：模型返低（应被钳 ≥88）
            else:        payload = s11_payload(88, 84)
            drip = 0.25
        elif "确认补写" in prompt:
            payload = S27; drip = 0.05
        else:
            payload = S12; drip = 0.15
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
    tmp = tempfile.mkdtemp(prefix="pp-qa-")
    cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg)
    sj = json.load(open(os.path.join(cfg, "server.json")))
    sj["model_registry"]["models"].append({
        "id": "qa-fake", "kind": "llm", "provider": "zhipu", "model": "qa-fake-model",
        "display_name": "QA 假网关", "created_at": "2026-11-03T00:00:00Z", "system": False, "disabled": False,
        "endpoint": {"base_url": f"http://127.0.0.1:{GW_PORT}/v1", "api_key": "qa-fake-key"},
        "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "本地 QA",
    })
    sj["deepdig"]["progress_chars"] = {"s11": 4000, "s12": 1500}  # 让阶段全走完（QA 观测用）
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
            "/home/z/my-project/work/bin-v3110/pivotpath-server-amd64-linux-amd64",
            os.path.join(os.path.dirname(ROOT), "bin-v3110", "pivotpath-server-amd64-linux-amd64"),
        ]
        BIN = next((p for p in cands if os.path.exists(p)), cands[0])
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW2)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    tmp, proc, health = None, None, None
    try:
        print("== S1 启动与绑定 ==")
        tmp, proc, health = boot()
        check("health v3.11.0", health.get("version") == "v3.11.0", health)
        c, d, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "qa-fake"}, "nodes": {}}, ADMIN)
        check("admin 工作流绑定 qa-fake", c == 200, (c, d))
        c, d, _ = req("POST", "/api/auth/register", {"email": "qa3110@local.test", "password": "qa-pass-3110", "device": "qa-dev"})
        tok = ((d or {}).get("tokens") or {}).get("access_token") if c in (200, 201) else None
        check("注册账号拿 token", bool(tok), (c, d))
        TOK[0] = tok or ""

        print("== S2/S3 FR-B 进度 + FR-C 幂等（dig1）==")
        c, d, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        check("start 201", c == 201, (c, raw))
        check("already_running=false（首挖）", d.get("already_running") is False, d)
        dig1 = d.get("dig_id")
        samples, stages_seen = [], []
        idem_checked = False
        t0 = time.time()
        while time.time() - t0 < 90:
            c, st, _ = req("GET", "/api/deepdig/state")
            samples.append(st)
            lbl = st.get("stage_label") or ""
            if lbl and lbl not in stages_seen: stages_seen.append(lbl)
            if len(samples) == 4 and not idem_checked:  # 运行中段做幂等连点
                idem_checked = True
                ids, oks = set(), []
                for _ in range(5):
                    c2, d2, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE})
                    ids.add(d2.get("dig_id")); oks.append(d2.get("already_running"))
                check("幂等连点 5 次同 dig_id", ids == {dig1}, ids)
                check("幂等连点全部 already_running=true", all(v is True for v in oks), oks)
                c3, st3, _ = req("GET", "/api/deepdig/state")
                check("免费额度只扣 1（剩 2/3）", st3.get("free_digs_remaining") == 2, st3.get("free_digs_remaining"))
            if st.get("state") == "reported": break
            if st.get("state") == "failed":
                check("dig1 不应失败", False, st.get("error")); break
            time.sleep(1.0)
        run_samples = [s for s in samples if s.get("state") in ("digging", "fire1_done")]
        check("state 扩展字段齐全", all(
            k in run_samples[0] for k in ("stages", "stage", "stage_index", "stages_total", "stage_label",
                                          "progress", "chars_out", "chars_expected", "elapsed_sec", "inputs",
                                          "free_digs_remaining", "free_interviews_remaining")) if run_samples else False, run_samples[:1])
        check("stages 首项=读取简历(submit)", run_samples and run_samples[0]["stages"][0]["key"] == "submit" and run_samples[0]["stages"][0]["label"] == "读取简历", run_samples[:1])
        check("resume_only 阶段共 6 项", run_samples and run_samples[0]["stages_total"] == 6, run_samples[:1])
        progs = [s.get("progress", 0) for s in run_samples]
        check("progress 单调不倒退", all(b >= a for a, b in zip(progs, progs[1:])), progs)
        check("progress 运行中 ≤97", all(p <= 97 for p in progs), progs)
        check("chars_out 增长（流式计数）", any(b > a for a, b in zip([s.get("chars_out", 0) for s in run_samples], [s.get("chars_out", 0) for s in run_samples][1:])) or len(run_samples) < 2, [s.get("chars_out") for s in run_samples])
        check("阶段推进 ≥3 个", len(stages_seen) >= 3, stages_seen)
        check("reported 后 progress=100", samples[-1].get("state") == "reported" and samples[-1].get("progress") == 100, samples[-1])
        check("inputs 回传（FR-C）", (samples[-1].get("inputs") or {}).get("resume_text", "").startswith("何强"), samples[-1].get("inputs"))

        print("== S4 FR-A 报告去钱途档 ==")
        c, rep, _ = req("GET", "/api/deepdig/report")
        check("report 200", c == 200, c)
        check("报告无 salary_band 键", "salary_band" not in rep, [k for k in rep if "salary" in k])
        check("方向 0 salary_estimate 在场", (rep.get("directions") or [{}])[0].get("salary_estimate", {}).get("median") == "35-45K/月", (rep.get("directions") or [{}])[0].get("salary_estimate"))

        print("== S10 FR-C 失败路径（解绑工作流）==")
        req("PUT", "/api/admin/workflow", {"defaults": {"llm": ""}, "nodes": {}}, ADMIN)
        c, d, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE + "\n- 临时行触发失败单"})
        check("失败单 start 201", c == 201, (c, raw))
        time.sleep(2.5)
        c, st, _ = req("GET", "/api/deepdig/state")
        check("state=failed", st.get("state") == "failed", st.get("state"))
        check("error 透出（等待页失败卡燃料）", bool(st.get("error")), st.get("error"))
        check("失败后 inputs 仍回传", (st.get("inputs") or {}).get("resume_text", "").find("临时行") > 0, st.get("inputs"))

        print("== S5 FR-D 原文重投（exact：模型漂移 91 → 强制 88）==")
        req("PUT", "/api/admin/workflow", {"defaults": {"llm": "qa-fake"}, "nodes": {}}, ADMIN)
        req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})  # 升 pro：免额度干扰
        c, d, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE})
        dig2 = d.get("dig_id"); check("dig2 启动", c == 201 and d.get("already_running") is False, d)
        t0 = time.time()
        while time.time() - t0 < 60:
            c, st, _ = req("GET", "/api/deepdig/state")
            if st.get("state") in ("reported", "failed"): break
            time.sleep(1)
        c, rep2, _ = req("GET", "/api/deepdig/report")
        check("重投 resume 沿用历史 88（模型漂移 91 被强制）", rep2.get("scores", {}).get("resume") == 88, rep2.get("scores"))
        check("重投 ability 沿用历史 84", rep2.get("scores", {}).get("ability") == 84, rep2.get("scores"))

        print("== S6 FR-D 只增不改（additive：模型返 85 → 钳 ≥88）==")
        c, d, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE + "\n- 新增：主导年度销售战术复盘会 12 场"})
        check("dig3 启动", c == 201, (c, d))
        t0 = time.time()
        while time.time() - t0 < 60:
            c, st, _ = req("GET", "/api/deepdig/state")
            if st.get("state") in ("reported", "failed"): break
            time.sleep(1)
        c, rep3, _ = req("GET", "/api/deepdig/report")
        check("只增不改 resume ≥88（模型 85 被钳制）", rep3.get("scores", {}).get("resume", 0) >= 88, rep3.get("scores"))

        print("== S7 FR-D oneplus1 版本行 + 不变式 ==")
        c, rep, _ = req("GET", "/api/deepdig/report")
        segs = ((rep.get("interact") or {}).get("segments") or [])
        safe = next((s for s in segs if s.get("suggestion_class") == "safe"), None)
        s0 = rep3.get("scores", {}).get("resume", 0)
        if safe:
            c, d, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": safe["id"], "status": "adopted", "edited_text": ""}]})
            check("interact 采纳 200", c == 200, (c, d))
        c, d, _ = req("POST", "/api/deepdig/oneplus1", {})
        check("oneplus1 启动", c in (200, 202), (c, d))
        t0 = time.time(); job = {}
        while time.time() - t0 < 60:
            c, job, _ = req("GET", "/api/deepdig/oneplus1/status")
            if job.get("state") in ("done", "failed"): break
            time.sleep(1)
        check("oneplus1 done", job.get("state") == "done", job.get("error") if isinstance(job, dict) else job)
        r1f = job.get("resume_1_final", 0)
        check("不变式① resume_1_final ≥ s0", r1f >= s0, (r1f, s0))
        check("M2 ≥ resume_1_final（硬保证）", (job.get("m2") or 0) >= r1f, (job.get("m2"), r1f))

        print("== S8 FR-E founding_remaining ==")
        c, pw, _ = req("GET", "/api/paywall/config", headers={"X-Device-ID": "qa-anyone"})
        # 注：S5 的 mock 购买已占 1 个 founding 名额 → 999（验证点=字段透出且与 commerce 名额一致）
        check("founding_remaining 透出（mock 购买后 999）", c == 200 and pw.get("founding_remaining") == 999, pw.get("founding_remaining"))

        print("== S9 FR-D 版本史 ==")
        c, hist, _ = req("GET", "/api/resume/history")
        vs = hist.get("versions", [])
        src = [v.get("source") for v in vs]
        check("版本史含 original ×3", src.count("original") == 3, src)
        check("版本史含 resume_1 / resume_2（oneplus1 回填）", "resume_1" in src and "resume_2" in src, src)
        h0 = vs[0]
        check("版本行字段齐全", all(k in h0 for k in ("id", "source", "created_at", "text_hash", "full_text", "scores")), h0)
        origs = [v for v in vs if v["source"] == "original"]
        # 倒序：origs[0]=dig3(additive 新文本)、origs[1]=dig2(原文重投)、origs[2]=dig1(首挖)——后两者应同 hash
        check("重投同 hash（dig1/dig2 原文一致）", origs[1]["text_hash"] == origs[2]["text_hash"], [o["text_hash"] for o in origs])

        print("== 收尾：免费额度计数（FR-E 单源）==")
        c, st, _ = req("GET", "/api/deepdig/state")
        check("pro 后额度仍可读（iOS 侧不展示）", isinstance(st.get("free_digs_remaining"), int), st.get("free_digs_remaining"))

    finally:
        print("\n" + "=" * 60)
        print(f"QA_RESULT: PASS={len(PASS)} / FAIL={len(FAIL)}" + (" —— ALL_GREEN" if not FAIL else " —— HAS_FAIL"))
        if tmp: print("工作目录:", tmp)
        if proc:
            proc.send_signal(signal.SIGTERM)
            time.sleep(0.5); proc.kill()
        gw.shutdown()
    sys.exit(1 if FAIL else 0)

if __name__ == "__main__":
    main()
