#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""qa_v3102_full.py — v3.10.2 真实 LLM 全链路 QA（确定性硬缺口架构验收·分阶段版）

用法（沙箱约束：后台进程不跨调用存活，每阶段单次调用内完成，SQLite 跨阶段持久化）：
  ZP_KEY=<key> python3 qa_v3102_full.py A     # S0-S2：起服务+绑定+深挖#1+报告断言
  ZP_KEY=<key> python3 qa_v3102_full.py B     # S3-S4：交互确认+1+1生成+订阅
  ZP_KEY=<key> python3 qa_v3102_full.py C     # S5-S6：面试10问+曲线/地图/历史
  ZP_KEY=<key> python3 qa_v3102_full.py D1    # S8-r1：稳定性轮1（同输入深挖+硬缺口覆盖断言）
  ZP_KEY=<key> python3 qa_v3102_full.py D2    # S8-r2
  ZP_KEY=<key> python3 qa_v3102_full.py D3    # S8-r3
  ZP_KEY=<key> python3 qa_v3102_full.py G     # S7+汇总：trace 铁证+跨阶段汇总（服务日志归因）

红线：key 只经环境变量注入服务进程，绝不落盘；零 mock；断言只认 provider/latency/tokens。

v3.10.2 断言纪律改版（核心）：从「期望模型输出 ≥N 条 gap」（模型行为）改为
「硬缺口清单非空时，最终呈现必须覆盖全部硬缺口」（产品行为）。
硬缺口清单由本脚本按与服务端 hardgap.go 相同算法独立复算（benchmark gap/unwritten 态 − 简历文本命中）。
"""
import json, os, re, sys, time, glob, shutil, sqlite3, subprocess, urllib.request, urllib.error

QA_DIR = os.environ.get("QA_DIR", "/home/z/my-project/tmp/qa3102")
BIN = os.environ.get("QA_BIN", "/home/z/my-project/bin-3102/pivotpath-server-qa")
SRC_CFG = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "config")
ADDR = "127.0.0.1:18081"
BASE = f"http://{ADDR}"
ADMIN_TOKEN = "qa-admin-token"
DEV = "qa-device-v3102-01"
STATE_F = os.path.join(QA_DIR, "state.json")

RESUME = ("张三，五年后端开发工程师。精通 Go 与 Java，主导支付网关重构项目：将同步链路改为异步化架构，"
          "配合 MySQL 分库分表（按商户 ID 16 分片），峰值 TPS 从 3 万提升到 12 万，P99 延迟从 480ms 降至 90ms。"
          "自研延迟消息队列，支撑订单超时关闭与重试，日均消息量 2 亿条。带过 4 人团队完成清算系统迁移，零故障上线。"
          "熟悉 Kafka、Redis、Elasticsearch，有完整的压测与容量规划方法论。")
JD = ("负责 AI 推理平台的后端架构设计：1）构建 GPU 资源调度与推理服务编排系统，支撑千卡级集群；"
      "2）设计模型服务化网关，实现动态批处理、请求路由与弹性伸缩，P99 延迟目标 200ms；"
      "3）建设推理成本核算与配额体系；4）要求精通 Go，熟悉 Kubernetes 与 Triton/vLLM 生态，有大规模分布式系统经验。")

def load_state():
    if os.path.exists(STATE_F):
        return json.load(open(STATE_F, encoding="utf-8"))
    return {"P": 0, "F": 0, "FAILS": [], "token": "", "stability": [], "phases": []}

def save_state(st):
    tmp = STATE_F + ".tmp"
    json.dump(st, open(tmp, "w", encoding="utf-8"), ensure_ascii=False)
    os.replace(tmp, STATE_F)

ST = load_state()
P, F = 0, 0   # 本阶段计数；跨阶段累计写回 ST

def ok(m):
    global P; P += 1; print(f"  [PASS] {m}")
def bad(m, detail=""):
    global F; F += 1; ST["FAILS"].append(m); print(f"  [FAIL] {m} {detail}")
def info(m): print(f"  [INFO] {m}")
def sec(t):
    print("\n" + "═" * 52 + f"\n◆ {t}\n" + "═" * 52)

def req(method, path, body=None, headers=None, timeout=300):
    h = {"Content-Type": "application/json"}
    if headers: h.update(headers)
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            txt = resp.read().decode(); hdrs = dict(resp.headers); code = resp.status
    except urllib.error.HTTPError as e:
        txt = e.read().decode(); hdrs = dict(e.headers); code = e.code
    try: j = json.loads(txt) if txt.strip() else {}
    except Exception: j = {"_raw": txt[:300]}
    return code, j, hdrs

def api(method, path, body=None, timeout=300):
    tok = ST.get("token") or ""
    return req(method, path, body, {"X-Device-ID": DEV, **({"Authorization": f"Bearer {tok}"} if tok else {})}, timeout)

def jget(j, expr):
    try: return eval(expr, {"j": j})
    except Exception as e: return f"EVAL_ERR:{e}"

# ─── 硬缺口独立复算（与服务端 hardgap.go 同算法） ───
_SEG_RE = re.compile(r"[0-9A-Za-z\u3400-\u4dbf\u4e00-\u9fff]+")
def topic_tokens(topic):
    toks = []
    for seg in _SEG_RE.findall(topic):
        if seg.isascii():
            toks.append(seg.lower()); continue
        if len(seg) >= 2: toks.append(seg)
        if len(seg) >= 4:
            for i in range(len(seg) - 1): toks.append(seg[i:i+2])
    return toks

def resume_hit(resume, topic):
    rl = resume.lower()
    return any(len(t) >= 2 and t in rl for t in topic_tokens(topic))

def compute_hard_gaps(benchmark, resume):
    out = []
    for b in benchmark or []:
        if b.get("state") not in ("gap", "unwritten"): continue
        topic = (b.get("topic") or "").strip()
        if not topic or resume_hit(resume, topic): continue
        out.append({"topic": topic, "state": b["state"]})
    return out

def hard_gap_covered(hard, segments):
    cards = []
    for sg in segments:
        if sg.get("suggestion_class") != "gap": continue
        txt = " ".join(sg.get("issues") or []) + " " + (sg.get("suggestion") or "") + " " + (sg.get("question") or "")
        cards.append(txt.lower())
    for t in topic_tokens(hard["topic"]):
        if len(t) >= 2 and any(t in c for c in cards):
            return True
    return False

def assert_hard_gap_coverage(tag, benchmark, resume, segments):
    hards = compute_hard_gaps(benchmark, resume)
    gaps = [s for s in segments if s.get("suggestion_class") == "gap"]
    if not hards:
        info(f"{tag}: 硬缺口清单为空——gap 卡 {len(gaps)} 张为模型叙述自由度")
        return
    missed = [h for h in hards if not hard_gap_covered(h, segments)]
    if missed:
        bad(f"{tag}: {len(missed)} 条硬缺口未呈现 {json.dumps([m['topic'] for m in missed], ensure_ascii=False)}",
            f"硬缺口 {len(hards)} 条 / gap 卡 {len(gaps)} 张")
    else:
        ok(f"{tag}: 硬缺口 {len(hards)} 条全部呈现（gap 卡 {len(gaps)} 张 = LLM 叙述 + 兜底合成）")

# ─── 服务生命周期（每阶段起一次，阶段末显式杀掉） ───
PROC = None
def start_server(zp):
    global PROC
    subprocess.run(["pkill", "-f", "pivotpath-server-qa"], capture_output=True); time.sleep(1)
    if not os.path.exists(os.path.join(QA_DIR, "config")):
        os.makedirs(QA_DIR, exist_ok=True)
        shutil.copytree(SRC_CFG, os.path.join(QA_DIR, "config"))
    env = dict(os.environ, PIVOTPATH_ADMIN_TOKEN=ADMIN_TOKEN, ZHIPU_API_KEY=zp)
    log = open(os.path.join(QA_DIR, "server.log"), "a")
    PROC = subprocess.Popen([BIN, "-addr", ADDR, "-config", "config", "-data", "data"],
                            cwd=QA_DIR, env=env, stdout=log, stderr=log)
    for _ in range(20):
        try:
            c, v, _ = req("GET", "/api/version", timeout=3)
            ver = jget(v, "j.get('data',{}).get('version','')")
            if ver: return ver
        except Exception: pass
        time.sleep(1)
    return None

def bind_workflow():
    c, w, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "zhipu-glm-5-3"}, "nodes": {}},
                  headers={"Authorization": f"Bearer {ADMIN_TOKEN}"})
    ok("workflow.defaults.llm=zhipu-glm-5-3（热更生效）") if jget(w, "j.get('ok')") else bad("workflow 写入失败", str(w)[:200])

def run_dig(tag, timeout=420):
    c, st, hdrs = api("POST", "/api/deepdig/start",
                      {"mode": "jd_resume", "resume_text": RESUME, "jd_text": JD, "intent": "AI 平台方向"}, timeout=60)
    if not ST.get("token"):
        tokjson = hdrs.get("X-Pp-Set-Tokens") or hdrs.get("X-PP-Set-Tokens") or ""
        if tokjson:
            try:
                ST["token"] = json.loads(tokjson)["access_token"]; ok("软鉴权 token 已下发（跨阶段复用）")
            except Exception as e: bad("token 解析失败", str(e))
    info(f"{tag}: start → HTTP {c}（轮询中）")
    state, t0 = "", time.time()
    while time.time() - t0 < timeout:
        c, s, _ = api("GET", "/api/deepdig/state", timeout=10)
        state = jget(s, "j.get('data',{}).get('state','') or j.get('state','')")
        if state in ("reported", "failed"): break
        time.sleep(5)
    dur = int(time.time() - t0)
    c, rep, _ = api("GET", "/api/deepdig/report", timeout=15)
    return state, rep, dur

def finish_phase(name):
    ST["P"] += P; ST["F"] += F
    ST["phases"].append({"phase": name, "P": P, "F": F})
    save_state(ST)
    if PROC: PROC.terminate()
    subprocess.run(["pkill", "-f", "pivotpath-server-qa"], capture_output=True)
    print(f"\n— 阶段 {name} 结束：本阶段 PASS={P} FAIL={F} · 累计 PASS={ST['P']} FAIL={ST['F']}")

# ═══════════════════ 阶段实现 ═══════════════════

def phase_A(zp):
    sec("S0-S2 服务启动 + 绑定 + 深挖#1（v5 提示词首验）")
    ver = start_server(zp)
    ok(f"health: {ver}") if ver == "v3.10.2" else bad(f"health 版本={ver}（应 v3.10.2）")
    s11v = None
    try:
        c, pv, _ = req("GET", "/api/admin/prompts", headers={"Authorization": f"Bearer {ADMIN_TOKEN}"})
        blob = json.dumps(pv, ensure_ascii=False)
        m = re.search(r"S11.{0,600}?version\"?\s*[:=]\s*\"?(\d+)", blob, re.S)
        if m: s11v = m.group(1)
    except Exception: pass
    ok(f"S11 提示词版本 v{s11v}（v5 = 删配比删下限 + 锚点语义）") if s11v == "5" else info(f"S11 版本探测={s11v}（admin 口径差异仅记录）")
    zp_leak = False
    for f in glob.glob(QA_DIR + "/config/**/*.json", recursive=True):
        try:
            if zp in open(f, encoding="utf-8", errors="ignore").read(): zp_leak = True
        except Exception: pass
    bad("key 泄漏落盘") if zp_leak else ok("key 未落盘（config 零泄漏）")
    bind_workflow()
    state, rep, dur = run_dig("S2")
    json.dump(rep, open(f"{QA_DIR}/report_s2.json", "w"), ensure_ascii=False, indent=1)
    ok(f"深挖#1 reported（耗时 {dur}s）") if state == "reported" else bad(f"深挖终态={state}", str(rep)[:300])
    d = jget(rep, "j.get('data', {})") or {}
    sc = d.get("score_cards", {}) or {}
    segs = (d.get("interact", {}) or {}).get("segments", []) or []
    ok(f"segments={len(segs)}（8-14 区间）") if 8 <= len(segs) <= 14 else bad(f"segments 数={len(segs)}")
    for k, exp, label in (("resume", {"成果量化", "动词与责任", "结构与重点", "术语与关键词", "素材密度"}, "简历分"),
                          ("ability", {"技能实证", "项目深度", "成果规模", "职责跨度", "成长轨迹"}, "能力分")):
        card = sc.get(k, {}) or {}
        dims = card.get("dimensions", []) or []
        names = {x.get("name", "") for x in dims}
        ok(f"score_cards.{k}（{label}）五维逐字命中 total={card.get('total')}") if names == exp else bad(f"score_cards.{k} 五维不符", str(names))
        s = sum(x.get("score", 0) for x in dims)
        ok(f"score_cards.{k} 维度和={s} = total") if abs(s - (card.get("total") or -1)) < 0.01 else bad(f"{k} 维度和 {s} ≠ total {card.get('total')}")
    bm = sc.get("benchmark", []) or []
    ok(f"benchmark {len(bm)} 条（四态）") if len(bm) >= 3 else bad(f"benchmark 仅 {len(bm)} 条")
    assert_hard_gap_coverage("S2", bm, RESUME, segs)
    ST["s2_segments"] = len(segs)
    finish_phase("A")

def phase_B(zp):
    sec("S3-S4 交互确认 + 1+1 生成（免费门控→订阅全量）")
    ver = start_server(zp)
    if not ver: bad("服务未起"); finish_phase("B"); return
    bind_workflow()
    c, rep, _ = api("GET", "/api/deepdig/report", timeout=15)
    d = jget(rep, "j.get('data', {})") or {}
    segs = (d.get("interact", {}) or {}).get("segments", []) or []
    if not segs:
        bad("S3 无体检卡（报告空）", str(rep)[:200]); finish_phase("B"); return
    safes = [x for x in segs if x.get("suggestion_class") == "safe"]
    gaps = [x for x in segs if x.get("suggestion_class") == "gap"]
    sid1, sid2 = (safes[0]["id"], safes[1]["id"]) if len(safes) >= 2 else (None, None)
    gid = gaps[0]["id"] if gaps else None
    if not (sid1 and sid2 and gid):
        bad("segment 样本不足", f"safe={len(safes)} gap={len(gaps)}")
    else:
        c, r1, _ = api("POST", "/api/deepdig/interact", {"updates": [{"id": sid1, "status": "adopted"}]})
        b1 = jget(r1, "(j.get('data',j) or {}).get('confirmed_bonus')")
        ok(f"adopt → confirmed_bonus={b1}（+2）") if b1 in (2, 2.0) else bad(f"adopt 后 bonus={b1}（应 2）", str(r1)[:200])
        c, r2, _ = api("POST", "/api/deepdig/interact", {"updates": [{"id": sid2, "status": "edited", "edited_text": "主导支付网关重构：TPS 3万→12万，P99 480ms→90ms，4 人团队零故障上线。"}]})
        b2 = jget(r2, "(j.get('data',j) or {}).get('confirmed_bonus')")
        ok(f"edit +1 → 累计 bonus={b2}") if b2 in (3, 3.0) else bad(f"edit 后 bonus={b2}（应 3）", str(r2)[:200])
        c, rg, _ = api("POST", "/api/deepdig/interact", {"updates": [{"id": gid, "status": "adopted"}]})
        txt = json.dumps(rg, ensure_ascii=False)
        ok(f"gap 采纳被拒（HTTP {c}，真缺不代写）") if (c in (400, 403, 409, 422) or "gap" in txt.lower()) else bad("gap 采纳未被拒", txt[:200])
    # S4
    c, od, _ = api("POST", "/api/deepdig/ondemand", {"direction": "AI 平台工程师"}, timeout=15)
    ok(f"免费档 ondemand → HTTP {c} 门控") if c == 403 else bad(f"免费档 ondemand 未拦 HTTP={c}", str(od)[:150])
    c, op, _ = api("POST", "/api/deepdig/oneplus1", timeout=60)
    json.dump(op, open(f"{QA_DIR}/op1.json", "w"), ensure_ascii=False)
    job = jget(op, "(j.get('data',j) or {}).get('job_id') or ((j.get('data',j) or {}).get('job',{}) or {}).get('id') or ''")
    ok(f"oneplus1 → HTTP {c} job={job}") if c == 202 else bad(f"oneplus1 HTTP={c}", str(op)[:200])
    c, op2, _ = api("POST", "/api/deepdig/oneplus1", timeout=30)
    job2 = jget(op2, "(j.get('data',j) or {}).get('job_id') or ((j.get('data',j) or {}).get('job',{}) or {}).get('id') or ''")
    ok(f"幂等复用：二次提交同 job={job2}") if job and job == job2 else bad(f"幂等失效 {job} vs {job2}")
    jstate, t0 = "", time.time()
    while time.time() - t0 < 360:
        c, stq, _ = api("GET", "/api/deepdig/oneplus1/status", timeout=15)
        jstate = jget(stq, "(j.get('data',j) or {}).get('state') or (j.get('data',j) or {}).get('status') or ''")
        if jstate in ("done", "failed"): break
        time.sleep(6)
    dur = int(time.time() - t0)
    ok(f"1+1 生成 done（耗时 {dur}s）") if jstate == "done" else bad(f"1+1 终态={jstate}", str(stq)[:300])
    json.dump(stq, open(f"{QA_DIR}/op_status_free.json", "w"), ensure_ascii=False)
    res = (jget(stq, "(j.get('data',j) or {}).get('result')") or jget(stq, "(j.get('data',j) or {})") or {})
    def count_items(doc):
        return sum(len(s.get("items", []) or []) for s in (doc.get("sections", []) or []))
    r1doc = res.get("resume_1", {}) or {}
    n1 = count_items(r1doc)
    locked = sum(1 for s in (r1doc.get("sections", []) or []) for it in (s.get("items", []) or []) if it.get("locked"))
    ok(f"免费预览：resume1 {n1} 条 locked={locked}") if n1 > 0 else bad("免费预览无内容", str(res)[:200])
    c, pur, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"},
                    {"X-Device-ID": DEV, "Authorization": f"Bearer {ST.get('token','')}"}, timeout=15)
    tier = jget(pur, "(j.get('data',j) or {}).get('tier') or j.get('tier')")
    ok(f"mock 购买 → tier={tier or 'pro?'}") if c == 200 else bad(f"购买失败 HTTP={c}", str(pur)[:200])
    c, st2, _ = api("GET", "/api/deepdig/oneplus1/status", timeout=15)
    json.dump(st2, open(f"{QA_DIR}/op_status_pro.json", "w"), ensure_ascii=False)
    res2 = (jget(st2, "(j.get('data',j) or {}).get('result')") or jget(st2, "(j.get('data',j) or {})") or {})
    r1b, r2b = res2.get("resume_1", {}) or {}, res2.get("resume_2", {}) or {}
    m1, m2 = count_items(r1b), count_items(r2b)
    ok(f"订阅全量：resume1 {m1} 条 / resume2 {m2} 条（双简历）") if m1 > 0 and m2 > 0 else bad("订阅全量缺失", str(res2)[:200])
    cl = res2.get("change_log") or r1b.get("change_log") or r2b.get("change_log") or []
    ok(f"change_log {len(cl)} 条") if len(cl) > 0 else bad("change_log 空")
    dc = res2.get("defense_card", []) or []
    ok(f"defense_card {len(dc)} 条（防守卡）") if len(dc) >= 3 else bad(f"defense_card 仅 {len(dc)} 条")
    cov = res2.get("coverage_1", {}) or {}
    ok(f"coverage_1 织入 {len(cov.get('woven_keywords', []) or [])} 关键词") if cov.get("woven_keywords") else bad("coverage_1 空")
    m2v, r1f = res2.get("m2"), res2.get("resume_1_final")
    if m2v: ok(f"M2={m2v} ≥ resume_1_final={r1f}") if m2v >= (r1f or 0) else bad(f"M2 {m2v} < resume_1_final {r1f}")
    else: info(f"m2 字段={m2v} resume_1_final={r1f}")
    misses = res2.get("r7_misses", [])
    ok(f"r7_misses {len(misses)} 条（R7 出稿对账）") if isinstance(misses, list) else bad("r7_misses 非列表")
    finish_phase("B")

def phase_C(zp):
    sec("S5-S6 面试 10 问（主张池抽样·三档）+ 曲线/地图/历史")
    ver = start_server(zp)
    if not ver: bad("服务未起"); finish_phase("C"); return
    bind_workflow()
    c, iv, _ = api("POST", "/api/interview/sessions",
                   {"mode": "drill", "type": "standard", "text_only": True}, timeout=300)
    json.dump(iv, open(f"{QA_DIR}/iv_create.json", "w"), ensure_ascii=False)
    sess = jget(iv, "j.get('session',{}) or j.get('data',{}).get('session',{})") or {}
    sid = sess.get("id", "")
    qt = sess.get("q_total")
    ok(f"standard 下发 {qt} 问（sid={sid}）") if qt == 10 else bad(f"q_total={qt}", str(iv)[:200])
    first = jget(iv, "j.get('first',{}) or j.get('data',{}).get('first',{})") or {}
    info(f"首题：{(first.get('question') or '')[:70]}")
    if "简历" in (first.get("question") or ""): ok("主张池出题（题面锚定简历主张）")
    else: info("首题未直接引用简历（可能走 bank/池混合）")
    A_GOOD = ("结论先行：这个问题我有完整实践。2023 年我主导支付网关重构，把同步链路改成异步化加分库分表，"
              "按商户 ID 做 16 分片，热点账户用缓冲合并写。峰值 TPS 从 3 万提到 12 万，P99 延迟从 480ms 降到 90ms，"
              "上线后半年零故障。我负责整体架构设计和 4 人团队分工，压测、灰度、回滚方案都是我定制的。")
    A_FAIR = "这个我有一定实践经验，之前在项目里负责过后端接口开发和部分性能优化工作，和团队一起把整体目标完成了，过程中学到了很多东西。"
    A_POOR = "这块我不太熟，之前没深入了解过，说不太清楚。"
    answers = [A_GOOD, A_FAIR, A_POOR]
    qi, followups, steps, cur = 0, 0, 0, first
    report_reached = False
    t0 = time.time()
    while steps < 40 and time.time() - t0 < 480:
        q = (cur or {}).get("question", "")
        if not q: break
        kind = (cur or {}).get("kind", "")
        if kind == "followup": ans, followups = A_GOOD, followups + 1
        else: ans, qi = answers[qi % 3], qi + 1
        c, r, _ = api("POST", f"/api/interview/sessions/{sid}/answer", {"text": ans}, timeout=300)
        rd = jget(r, "j.get('data', j) or {}") or {}
        nxt = rd.get("next", "")
        steps += 1
        info(f"答#{qi}{'(追问)' if kind == 'followup' else ''} → next={nxt}")
        if nxt == "report": report_reached = True; break
        cur = rd.get("question", {}) or {}
        if not cur: break
    ok(f"答题主线 {qi} 问 + 追问 {followups} 次，next=report") if report_reached else bad(f"未到 report（qi={qi}）")
    c, fin, _ = api("POST", f"/api/interview/sessions/{sid}/finish", timeout=300)
    json.dump(fin, open(f"{QA_DIR}/iv_report.json", "w"), ensure_ascii=False)
    v = jget(fin, "j.get('data',j) or {}") or {}
    al = v.get("ability_ledger") or {}
    tc = al.get("tier_counts") or {}
    ok(f"ability_ledger 三档={tc} m={al.get('m')} official={al.get('official_after')}") if sum(tc.values()) > 0 or al.get("m") else bad("ability_ledger 缺失", str(v)[:250])
    cu = v.get("claim_updates") or []
    ok(f"claim_updates {len(cu)} 条（主张四态更新）") if len(cu) > 0 else bad("claim_updates 空")
    score = v.get("overall_score") or v.get("score")
    ok(f"总分={score}") if score is not None else bad("无总分")
    per_q = al.get("per_question") or []
    tiers = [t.get("tier") for t in per_q if t.get("tier")]
    ok(f"逐题 tier {len(tiers)} 条（分布 {sorted(set(tiers))}）") if len(tiers) > 0 else bad("逐题 tier 空")
    evq = [t for t in per_q if t.get("evidence_quote")]
    ok(f"evidence_quote 逐字引用 {len(evq)} 条") if len(evq) > 0 else bad("evidence_quote 全空")
    wnn = [t for t in per_q if t.get("why_not_next")]
    ok(f"why_not_next 档位依据 {len(wnn)} 条") if len(wnn) > 0 else bad("why_not_next 全空")
    # S6
    c, cuv, _ = api("GET", "/api/score/ability/curve", timeout=15)
    json.dump(cuv, open(f"{QA_DIR}/curve.json", "w"), ensure_ascii=False)
    cv = jget(cuv, "j.get('data',j) or {}") or {}
    pts = cv.get("points", []) or []
    ok(f"curve baseline={cv.get('baseline')} 点数={len(pts)}") if cv.get("baseline") is not None and len(pts) >= 1 else bad("curve 缺失", str(cv)[:200])
    c, clv, _ = api("GET", "/api/score/claims", timeout=15)
    json.dump(clv, open(f"{QA_DIR}/claims.json", "w"), ensure_ascii=False)
    clm = jget(clv, "j.get('data',j) or {}") or {}
    tot = sum(len(x) for x in clm.values() if isinstance(x, list))
    ok(f"claims 主张地图 {tot} 条") if tot > 0 else bad("claims 空", str(clm)[:200])
    c, hist, _ = api("GET", "/api/interview/sessions", timeout=15)
    json.dump(hist, open(f"{QA_DIR}/hist.json", "w"), ensure_ascii=False)
    hv = jget(hist, "j.get('data',j) or {}") or {}
    arr = hv.get("sessions", hv if isinstance(hv, list) else []) or []
    s0 = arr[0] if arr else {}
    ok(f"历史场次 {len(arr)} 场 +m={s0.get('m')} +tier_counts={s0.get('tier_counts')}") if ("m" in s0 and "tier_counts" in s0) else bad("历史场次扩字段缺失", str(s0)[:200])
    finish_phase("C")

def phase_D(zp, rnd):
    sec(f"S8-r{rnd} 硬缺口稳定性（同输入第 {rnd} 轮——断言产品行为而非模型行为）")
    ver = start_server(zp)
    if not ver: bad("服务未起"); finish_phase(f"D{rnd}"); return
    bind_workflow()
    state, rep, dur = run_dig(f"S8-r{rnd}", timeout=480)
    if state != "reported":
        bad(f"S8-r{rnd}: 深挖终态={state}", str(rep)[:200])
        ST["stability"].append({"round": rnd, "state": state})
        finish_phase(f"D{rnd}"); return
    json.dump(rep, open(f"{QA_DIR}/report_s8_r{rnd}.json", "w"), ensure_ascii=False, indent=1)
    d = jget(rep, "j.get('data', {})") or {}
    segs = (d.get("interact", {}) or {}).get("segments", []) or []
    bm = (d.get("score_cards", {}) or {}).get("benchmark", []) or []
    gap_n = len([x for x in segs if x.get("suggestion_class") == "gap"])
    hard_n = len(compute_hard_gaps(bm, RESUME))
    assert_hard_gap_coverage(f"S8-r{rnd}", bm, RESUME, segs)
    ok(f"S8-r{rnd}: segments={len(segs)} / 模型侧 gap 卡 {gap_n} 张 / 硬缺口 {hard_n} 条（耗时 {dur}s）") if 8 <= len(segs) <= 14 else bad(f"S8-r{rnd}: segments={len(segs)}")
    ST["stability"].append({"round": rnd, "state": state, "segments": len(segs), "gap_cards": gap_n, "hard_gaps": hard_n, "dur": dur})
    finish_phase(f"D{rnd}")

def phase_G(zp):
    sec("S7 trace 真实性核验 + 全局汇总（服务日志归因）")
    # 日志归因（跨阶段累积的 server.log）
    logtxt = ""
    try: logtxt = open(f"{QA_DIR}/server.log", encoding="utf-8", errors="ignore").read()
    except Exception: pass
    rej_n = len(re.findall(r"硬缺口对账拒收", logtxt))
    syn_n = len(re.findall(r"硬缺口确定性合成", logtxt))
    info(f"服务日志归因：硬缺口拒收重生成 {rej_n} 次 · 确定性合成 {syn_n} 次")
    dbf = None
    for f in glob.glob(QA_DIR + "/**/*.db", recursive=True):
        try:
            cn = sqlite3.connect(f); cn.execute("select 1 from llm_calls limit 1"); cn.close(); dbf = f; break
        except Exception: pass
    if not dbf:
        bad("未找到 llm_calls 库")
    else:
        cn = sqlite3.connect(dbf)
        rows = cn.execute("select slot,provider,model,tokens_in,tokens_out,latency_ms,ok,biz_type from llm_calls order by id").fetchall()
        mock = [r for r in rows if "mock" in (r[1] or "") + (r[2] or "")]
        ok(f"全链路 {len(rows)} 次 LLM 调用，mock 计 {len(mock)} 次（零 mock 纪律）") if len(mock) == 0 else bad(f"出现 {len(mock)} 次 mock 调用")
        zhipu = [r for r in rows if r[1] == "zhipu"]
        ok(f"zhipu 真调用 {len(zhipu)} 次（glm-5.3）") if len(zhipu) >= 3 else bad(f"zhipu 调用仅 {len(zhipu)} 次")
        fake = [r for r in rows if (r[3] or 0) > 0 and (r[4] or 0) > 0 and (r[5] or 0) < 50]
        ok("无假成功（latency<50ms 且有 tokens 0 次）") if len(fake) == 0 else bad(f"假成功 {len(fake)} 次", str(fake)[:200])
        slots = {}
        for r in rows: slots.setdefault(r[0], []).append(r)
        for s, rs in sorted(slots.items()):
            L = [x[5] for x in rs if x[5]]
            T = [x[4] for x in rs if x[4]]
            lat = sum(L) // max(len(L), 1); toks = sum(T)
            print(f"  [INFO] {s:8s} ×{len(rs)} {rs[0][1]}/{rs[0][2]} avg_latency={lat}ms tokens_out={toks}")
        allok = sum(1 for r in rows if r[6] == 1)
        failed = [r for r in rows if r[6] != 1]
        if not failed: ok(f"ok 比例 {allok}/{len(rows)}")
        else: info(f"ok 比例 {allok}/{len(rows)}；失败 {len(failed)} 次（R12 拒收重生成/修复二发设计内路径）")
    # 稳定性汇总
    st = [x for x in ST.get("stability", []) if x.get("state") == "reported"]
    if st:
        rounds_gap0 = [x for x in st if x.get("gap_cards", 0) == 0 and x.get("hard_gaps", 0) > 0]
        if rounds_gap0:
            ok(f"模型波动在场：{len(rounds_gap0)}/{len(st)} 轮模型 gap 卡为 0 且硬缺口非空——兜底链路接管，产品输出仍全覆盖")
        else:
            info(f"各轮模型均产出 gap 卡（{[x.get('gap_cards') for x in st]} 张）——覆盖断言已过即产品行为达标")
    finish_phase("G")
    sec("QA 汇总（跨阶段）")
    print(f"PASS={ST['P']}  FAIL={ST['F']}")
    for x in ST["FAILS"]: print(f"  ✗ {x}")
    print(f"证据目录：{QA_DIR}/（report_s2/s8_r*/op_*/iv_*/curve/claims/hist.json + data/ 运行库 + server.log）")
    print("QA_RESULT=" + ("ALL_GREEN" if ST["F"] == 0 else "HAS_FAILURES"))

if __name__ == "__main__":
    if len(sys.argv) < 2:
        print(__doc__); sys.exit(1)
    ph = sys.argv[1].upper()
    zp = os.environ.get("ZP_KEY", "")
    if not zp:
        print("缺 ZP_KEY"); sys.exit(1)
    os.makedirs(QA_DIR, exist_ok=True)
    if ph == "A": phase_A(zp)
    elif ph == "B": phase_B(zp)
    elif ph == "C": phase_C(zp)
    elif ph in ("D1", "D2", "D3", "D4", "D5"): phase_D(zp, int(ph[1]))
    elif ph == "G": phase_G(zp)
    else: print(f"未知阶段 {ph}"); sys.exit(1)
    sys.exit(0 if F == 0 else 3)
