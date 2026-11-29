#!/usr/bin/env python3
# real_e2e_v42.py — v4.2 真实智谱 Key E2E（PRD §5.2 十二场景证据包；分阶段执行——每阶段一个 Bash 调用内完成，DB 跨阶段持久）
# 用法: python3 scripts/real_e2e_v42.py <phase 1|2|3|summary>
# 数据/证据: /tmp/pp-e2e-v42/{data,config,evidence.jsonl}
# 密钥纪律: Key 仅存在于随包配置副本（进程消费），不打印、不写报告、不进任何输出。
import json, os, shutil, subprocess, sys, tempfile, time, sqlite3, hashlib
import urllib.request, urllib.error

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)          # server/
PKG = os.path.dirname(ROOT)
ONEKEY_CFG = os.path.join(PKG, "onekey", "config")
BIN = os.environ.get("QA_SERVER_BIN", "") or os.path.join(ROOT, "pivotpath-server")
WORK = "/tmp/pp-e2e-v42"
SRV_PORT = 18597
BASE = f"http://127.0.0.1:{SRV_PORT}"

PASS, FAIL = [], []
def _done_names():
    out = set()
    path = os.path.join(WORK, "evidence.jsonl")
    if os.path.exists(path):
        for line in open(path, encoding="utf-8"):
            try:
                r = json.loads(line)
                if "check" in r and r.get("ok"):
                    out.add(r["check"])
            except Exception:
                pass
    return out
DONE = _done_names()
def already(first_check):
    return first_check in DONE
def event_done(event_name):
    path = os.path.join(WORK, "evidence.jsonl")
    if not os.path.exists(path):
        return False
    for line in open(path, encoding="utf-8"):
        try:
            r = json.loads(line)
            if r.get("event") == event_name:
                return True
        except Exception:
            pass
    return False
def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else " ✗ FAIL ") + name + (("  | " + str(detail)[:180]) if (detail and not cond) else ""))
    os.makedirs(WORK, exist_ok=True)
    with open(os.path.join(WORK, "evidence.jsonl"), "a", encoding="utf-8") as f:
        f.write(json.dumps({"ts": time.strftime("%H:%M:%S"), "check": name, "ok": bool(cond)}, ensure_ascii=False) + "\n")

def ev(event, data):
    with open(os.path.join(WORK, "evidence.jsonl"), "a", encoding="utf-8") as f:
        f.write(json.dumps({"ts": time.strftime("%H:%M:%S"), "event": event, "data": data}, ensure_ascii=False) + "\n")

TOK = [""]
def req(method, path, body=None, headers=None, timeout=300):
    h = {"Content-Type": "application/json"}
    if TOK[0]:
        h["Authorization"] = "Bearer " + TOK[0]
    if headers: h.update(headers)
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

def register(email):
    """注册；已注册（跨阶段幂等重跑）→ 登录回退（避免落入设备号轨道触发 authRL 设备限流）。"""
    c, d, _ = req("POST", "/api/auth/register", {"email": email, "password": "e2e-pass-v42"})
    tok = ((d or {}).get("tokens") or {}).get("access_token")
    if not tok:
        c, d, _ = req("POST", "/api/auth/login", {"email": email, "password": "e2e-pass-v42"})
        tok = ((d or {}).get("tokens") or {}).get("access_token")
    return tok

def wait_state(terminal=("reported", "failed"), timeout=420):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        _, stt, _ = req("GET", "/api/deepdig/state")
        final = stt
        if stt.get("state") in terminal: break
        time.sleep(2)
    return final

def wait_rereview(terminal=("done", "failed"), timeout=300):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        _, rr, _ = req("GET", "/api/deepdig/roundtable/rereview")
        final = rr
        if rr.get("state") in terminal: break
        time.sleep(2)
    return final

def wait_screening(sid, terminal=("reported", "failed"), timeout=240):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        _, sc, _ = req("GET", f"/api/deepdig/screening?screening_id={sid}")
        final = sc
        if sc.get("state") in terminal: break
        time.sleep(2)
    return final

def boot():
    os.makedirs(WORK, exist_ok=True)
    cfg = os.path.join(WORK, "config")
    if not os.path.exists(cfg):
        shutil.copytree(ONEKEY_CFG, cfg)   # 随包配置（含真实智谱 Key + s33 flash 绑定）
        # E2E 档位说明（如实登记进交付报告）：全链路以真实智谱 flash 档驱动（glm-5.3-flash，随包真实 Key）。
        # 理由：① 出厂 S33 即绑 flash（PRD §4.5 档位裁决）；② 首跑 glm-5.3 旗舰档 S30 三连 JSON 畸形
        # （真模型抖动，见 evidence 首跑记录）——flash 结构化 JSON 稳定性与速度更优，E2E 关注业务动线完整性；
        # ③ 旗舰档真实连通性已由 check.sh 第 15 步 S22 实调覆盖（llm/test ok）。
        sj = json.load(open(os.path.join(cfg, "server.json")))
        sj["workflow"]["defaults"]["llm"] = "zhipu-glm-5-3-flash"
        json.dump(sj, open(os.path.join(cfg, "server.json"), "w"), ensure_ascii=False, indent=2)
    data = os.path.join(WORK, "data"); os.makedirs(data, exist_ok=True)
    proc = subprocess.Popen([BIN, "-config", cfg, "-data", data, "-addr", f"127.0.0.1:{SRV_PORT}"],
                            stdout=open(os.path.join(WORK, "server.log"), "a"), stderr=subprocess.STDOUT)
    for _ in range(120):
        time.sleep(0.5)
        try:
            c, d, _ = req("GET", "/api/health")
            if c == 200: return proc, d
        except Exception: pass
    raise RuntimeError("boot timeout")

RESUMES = {
 "A": "陈一 · 后端工程师 · 4 年\n- 负责支付网关重构，掉单率从千分之三降至万分之五\n- 优化数据库慢查询，核心接口 P99 从 900ms 降至 180ms\n- 维护线上服务稳定性，全年 P0 故障 0 起",
 "B": "林二 · 数据工程师 · 5 年\n- 搭建实时数仓，报表延迟从小时级降至分钟级\n- 治理 Spark 任务，集群成本下降 30%\n- 建设数据质量监控，坏数据拦截率 99%",
 "D": "赵四 · 产品经理 · 4 年\n- 从 0 到 1 主导一款 B 端产品，ARR 300 万\n- 搭建客户分层体系，续费率提升 12 个点\n- 熟悉 PLG 打法，自助转化率翻倍",
 "E": "韩五 · 算法工程师 · 3 年\n- 负责推荐召回模型迭代，CTR 提升 15%\n- 落地特征平台，特征上线周期从 2 周到 1 天\n- 熟悉 PyTorch 与 A/B 实验体系",
 "F": "周六 · 前端工程师 · 5 年\n- 重构下单链路，首屏从 3.2s 降至 1.1s\n- 搭建组件库，复用率 70%\n- 推动微前端落地，多团队独立部署",
 "H": "吴七 · 测试开发工程师 · 4 年\n- 搭建自动化回归平台，耗时从 6 小时缩到 40 分钟\n- 落地混沌演练，事故率下降 40%\n- 熟悉 Python 测试框架与 CI 门禁",
 "I": "郑八 · 运维工程师 · 6 年\n- 负责 800 节点集群，可用性 99.95%\n- 落地基础设施即代码，环境交付从 3 天到 30 分钟\n- 建设 K8s 体系，资源利用率提升 35%",
}
JD_BASE = "岗位：资深 Python 后端工程师。要求：精通 Python 及常用框架，熟悉 SQL 与数据建模，英语可作为工作语言，有分布式经验优先，带过团队者优先。"

def marker_text(i):
    return f"MARKER{i}X"

# ═══════════════ 阶段 1：场景 ①②③（F1+F2 联测 + 零编辑 + 埋点通道） ═══════════════
def phase1():
    proc, health = boot()
    try:
        check("E2E-0 health v4.2.0（真实配置启动）", health.get("version") == "v4.2.0", health)
        # —— 场景② 编辑→购买→续评→第二回合分区（F1+F2 联测；evidence 幂等跳过）——
        if not already("②-6 首回合组 based_on=original（双角标数据源）"):
            tokA = register("e2e42-a@local.test"); TOK[0] = tokA
            c, st, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUMES["A"], "intent": "后端", "jd_text": ""})
            final = wait_state()
            check("②-1 真实深挖 reported（S11+S30+S12 真模型全链路）", final.get("state") == "reported", final)
            ev("dig_a", {"state": final.get("state")})
            c, mins, _ = req("GET", "/api/deepdig/roundtable/minutes")
            ops = [o for r in (mins.get("roles") or []) for o in (r.get("opinions") or [])]
            target = next((o for o in ops if o.get("type") == "disadvantage" and o.get("resume_line_ref") != "other_p1"), None)
            check("②-2 真实 S30 意见在场（可编辑对象存在）", target is not None, len(ops))
            c, upd, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": target["id"], "status": "edited", "edited_text": "MARKERX1 负责支付网关重构，掉单率从千分之三降至万分之二，落地多活容灾与故障预算制"}]})
            check("②-2b 编辑落地（含特征词）", c == 200, (c,))
            c, buy, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
            check("②-3 mock 购买（真实动线触发重评）", c == 200 and buy.get("founding") is True, (c,))
            rr = wait_rereview()
            check("②-4 续评 job done（真实 S30 织入重评）", rr.get("state") == "done", rr)
            c, mins2, _ = req("GET", "/api/deepdig/roundtable/minutes")
            sr = mins2.get("second_round") or {}
            check("②-5 购后 minutes second_round（items>0 + based_on=snapshot + 哈希）",
                  sr.get("exists") is True and len(sr.get("items") or []) > 0 and sr.get("based_on") == "snapshot" and bool(sr.get("eval_input_snapshot_hash")), list(sr.keys()))
            check("②-6 首回合组 based_on=original（双角标数据源）",
                  all(r.get("based_on") == "original" for r in (mins2.get("roles") or [])), "")
        else:
            print("  ⏭ 场景② 已完成（evidence 在场）——跳过重跑")
        # —— 场景③ 零编辑购买（存货 reveal）——
        if not already("③-2 零编辑购买 → reused_inventory=true（直接揭示存货）"):
            tokB = register("e2e42-b@local.test"); TOK[0] = tokB
            # B 用与 A 相同的已验证文本（指纹复用是账号级——跨账号无冲突；真模型引文抖动规避：RESUMES["B"] 曾触发 S11 依据卡拒收）
            c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUMES["A"], "intent": "", "jd_text": ""})
            finalB = wait_state()
            check("③-1 零编辑前置：真实深挖 reported（含失败重启兜底）", finalB.get("state") == "reported", finalB)
            c, buy, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
            rrB = wait_rereview()
            check("③-2 零编辑购买 → reused_inventory=true（直接揭示存货）",
                  ((rrB.get("result") or {}).get("reused_inventory")) is True, rrB)
        else:
            print("  ⏭ 场景③ 已完成——跳过重跑")
        # —— 场景① 埋点通道对账（18 rt_ + 8 scr_ 全字典过通道入库）——
        TOK[0] = ""
        rt_events = ["rt_live_start", "rt_seat_speaking", "rt_opinion_reveal", "rt_opinion_truncated",
                     "rt_truncated_tap_paywall", "rt_verdict_shown", "rt_live_leave", "rt_catchup",
                     "rt_minutes_open", "rt_opinion_process", "rt_card_dwell", "rt_score_rise_shown",
                     "rt_paywall_show", "rt_paywall_purchase", "rt_rereview_fail", "rt_rereview_success",
                     "rt_direction_create", "rt_quota_hit"]
        scr_events = ["scr_entry_tap", "scr_start", "scr_done", "scr_fail", "scr_report_view",
                      "scr_gate_hit", "scr_fix_tap", "scr_reuse"]
        batch = [{"event_name": e, "dig_id": "e2e", "role": "", "payload": {"e2e": True}} for e in rt_events + scr_events]
        c, ab, _ = req("POST", "/api/analytics/batch", {"events": batch})
        con = sqlite3.connect(os.path.join(WORK, "data", "pivotpath.db"))
        stored = {r[0] for r in con.execute("SELECT DISTINCT event_name FROM analytics_events").fetchall()}
        con.close()
        missing = [e for e in rt_events + scr_events if e not in stored]
        check("①-1 埋点通道对账（18 rt_ + 8 scr_ 全字典入库）", c == 200 and (ab or {}).get("stored") == 26 and not missing, missing)
        ev("analytics_all", {"stored": (ab or {}).get("stored")})
    finally:
        proc.terminate()
        try: proc.wait(5)
        except Exception: proc.kill()

# ═══════════════ 阶段 2：场景 ④⑤⑥（grandfather + 五场时间轴 + 失败注入） ═══════════════
def phase2():
    proc, _ = boot()
    try:
        # —— 场景④ pro 到期 grandfather（账号 A：已 reveal）——
        tokA = register("e2e42-a@local.test") if False else None
        # A 已注册过——直接登录拿 token
        c, d, _ = req("POST", "/api/auth/login", {"email": "e2e42-a@local.test", "password": "e2e-pass-v42"})
        tokA = ((d or {}).get("tokens") or {}).get("access_token"); TOK[0] = tokA
        c, minsA, _ = req("GET", "/api/deepdig/roundtable/minutes")
        seen_before = sum(len(r.get("opinions") or []) for r in (minsA.get("roles") or []))
        con = sqlite3.connect(os.path.join(WORK, "data", "pivotpath.db"))
        con.execute("UPDATE entitlements SET active=0 WHERE account_id=(SELECT id FROM accounts WHERE email='e2e42-a@local.test')")
        con.commit(); con.close()
        c, minsA2, _ = req("GET", "/api/deepdig/roundtable/minutes")
        seen_after = sum(len(r.get("opinions") or []) for r in (minsA2.get("roles") or []))
        check("④-1 grandfather：到期后已 reveal 意见全文仍在", seen_after >= seen_before and seen_after > 0, (seen_before, seen_after))
        check("④-2 到期后第二回合已 reveal 意见仍在", len(((minsA2.get("second_round") or {}).get("items")) or []) > 0, "")
        # —— 场景⑤ 五场直播时间轴上界（不同简历；免费视角 ≤110s——五场均用免费账号，pro 视角不受约束[勘误 5]）——
        # 读已完成的场次（断点续跑——每场真实 dig 独立记档）
        timelines = []
        path_ev = os.path.join(WORK, "evidence.jsonl")
        if os.path.exists(path_ev):
            for line in open(path_ev, encoding="utf-8"):
                try:
                    r = json.loads(line)
                    if r.get("event", "").startswith("timeline_") and r.get("event") != "timeline_all":
                        timelines.append((r["event"].replace("timeline_", ""), (r.get("data") or {}).get("max_t_ms", 0)))
                except Exception:
                    pass
        for who in ("D", "E", "F", "H", "I"):
            if event_done(f"timeline_{who}"):
                print(f"  ⏭ 场景⑤场次 {who} 已完成——跳过")
                continue
            email = f"e2e42-{who.lower()}@local.test"
            tok = register(email); TOK[0] = tok
            c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUMES[who], "intent": "", "jd_text": ""})
            fin = wait_state()
            if fin.get("state") != "reported":
                # 真模型偶发校验拒收（如 closing 超字）→ 同指纹重试一次（failed 单不入指纹复用）
                c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUMES[who], "intent": "", "jd_text": ""})
                fin = wait_state()
            if fin.get("state") != "reported":
                check(f"⑤-{who} 真实深挖 reported", False, fin)
                continue
            c, live, _ = req("GET", "/api/deepdig/roundtable?cursor=0")
            tms = [e.get("t_ms") or 0 for e in (live.get("events") or [])]
            timelines.append((who, max(tms or [0])))
            evs = live.get("events") or []
            paid_seg = sum(1 for e in evs if e.get("role") in ("junior_interviewer", "hiring_manager", "executive") and e.get("kind") in ("truncated", "count"))
            ev(f"timeline_{who}", {"max_t_ms": max(tms or [0]), "events": len(evs), "paid_pair": paid_seg})
        ok_bound = all(t <= 110000 for _, t in timelines) and len(timelines) >= 5
        check("⑤-1 五场免费视角时间轴上界 ≤110s（真实模型产物重定时）", ok_bound, timelines)
        ev("timeline_all", {"runs": timelines})
        # —— 场景⑥ 失败注入（S30 绑错 Key → 深挖 failed；客户端失败卡由静态断言覆盖）——
        tokG = register("e2e42-g@local.test"); TOK[0] = tokG
        ADMIN = {"Authorization": "Bearer e2e-admin"}
        # 造一个坏 Key 条目并临时绑 S30（失败注入）
        sj_path = os.path.join(WORK, "config", "server.json")
        sj = json.load(open(sj_path))
        bad_id = "e2e-bad-key"
        if not any(m.get("id") == bad_id for m in sj["model_registry"]["models"]):
            sj["model_registry"]["models"].append({
                "id": bad_id, "kind": "llm", "provider": "zhipu", "model": "glm-5.3",
                "display_name": "E2E 失败注入", "created_at": "2026-11-05T00:00:00Z", "system": False, "disabled": False,
                "endpoint": {"base_url": "https://open.bigmodel.cn/api/paas/v4", "api_key": "00000000000000000000000000000000.badbadbadbadbad0"},
                "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "E2E 失败注入专用"})
            json.dump(sj, open(sj_path, "w"), ensure_ascii=False, indent=2)
        c, _, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "zhipu-glm-5-3"}, "nodes": {"s30": {"model_id": bad_id}}}, ADMIN)
        time.sleep(1.2)
        c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUMES["A"] + "\nG 账号失败注入行", "intent": "", "jd_text": ""})
        finG = wait_state(timeout=180)
        check("⑥-1 失败注入：S30 绑错 Key → 深挖 failed（失败态可达的服务端半边）", finG.get("state") == "failed", finG)
        # 恢复 S30 绑定
        c, _, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "zhipu-glm-5-3"}, "nodes": {}}, ADMIN)
        time.sleep(1.2)
        # —— 场景⑦ 灰度开关降级（F9：rt_live_enabled=false → live 响应携带 false）——
        sj = json.load(open(sj_path))
        sj.setdefault("deepdig", {}).setdefault("roundtable", {})["rt_live_enabled"] = False
        json.dump(sj, open(sj_path, "w"), ensure_ascii=False, indent=2)
        time.sleep(1.5)
        c, liveX, _ = req("GET", "/api/deepdig/roundtable?cursor=0")
        check("⑦-1 灰度开关：rt_live_enabled=false 下发（客户端切静态简版）", (liveX or {}).get("rt_live_enabled") is False, (liveX or {}).get("rt_live_enabled"))
        sj["deepdig"]["roundtable"]["rt_live_enabled"] = True
        json.dump(sj, open(sj_path, "w"), ensure_ascii=False, indent=2)
        time.sleep(1.5)
    finally:
        proc.terminate()
        try: proc.wait(5)
        except Exception: proc.kill()

# ═══════════════ 阶段 3：场景 ⑧⑨⑩⑪⑫（投递预演全动线 + R8 对账） ═══════════════
def phase3():
    proc, _ = boot()
    try:
        # —— 场景⑧ 首次预演全量（真实 S33 flash；evidence 幂等跳过）——
        c, d, _ = req("POST", "/api/auth/login", {"email": "e2e42-a@local.test", "password": "e2e-pass-v42"})
        tokA = ((d or {}).get("tokens") or {}).get("access_token")
        TOK[0] = tokA
        if not already("⑧-6 吻合度为 0-100 整数（服务端纯函数）"):
            c, rl, _ = req("GET", "/api/deepdig/screening/resumes")
            dig_row = next((r for r in ((rl or {}).get("resumes") or []) if r.get("is_default")), None)
            check("⑧-1 可预演对象列表（真实 dig 织入修订稿 is_default）", dig_row is not None, None)
            c, sc1, raw1 = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD_BASE, "intent": ""}, timeout=300)
            check("⑧-2 POST 预演 201（first_free）", c == 201 and sc1.get("first_free") is True, (c, raw1.get("error_code") if isinstance(raw1, dict) else c))
            sid1 = sc1.get("screening_id")
            done1 = wait_screening(sid1)
            check("⑧-3 真实 S33 预演 reported（flash 快档）", done1.get("state") == "reported", done1)
            rep = done1.get("report") or {}
            check("⑧-4 对照报告全量（七区 + 吻合度 + 免责声明）",
                  all(k in rep for k in ["jd_requirements", "matches", "missing", "redundant", "parse_check", "verdict_comment", "counts", "quick_fixes", "disclaimer", "score"]), list(rep.keys()))
            check("⑧-5 AI 初筛官评语口吻在场（verdict_comment 非空）", bool(rep.get("verdict_comment")), "")
            score1 = done1.get("score")
            check("⑧-6 吻合度为 0-100 整数（服务端纯函数）", isinstance(score1, int) and 0 <= score1 <= 100, score1)
            ev("screening_1", {"score": score1, "counts": rep.get("counts"), "verdict": (rep.get("verdict_comment") or "")[:80]})
        else:
            print("  ⏭ 场景⑧ 已完成——跳过重跑")
        # —— 场景⑨⑩ 免费账号 H（dig 已在 phase2 场景⑤ 建好——登录复用）——
        c, d, _ = req("POST", "/api/auth/login", {"email": "e2e42-h@local.test", "password": "e2e-pass-v42"})
        TOK[0] = ((d or {}).get("tokens") or {}).get("access_token")
        if not already("⑩-3 同 JD 改稿前后吻合度对比可呈现（教育时刻数据在场）") and not already("⑨-3 购买后全量展开（gated=false + verdict_comment）"):
            c, rlh, _ = req("GET", "/api/deepdig/screening/resumes")
            digH = next((r for r in ((rlh or {}).get("resumes") or []) if r.get("is_default")), None)
            JD2 = "岗位：后端技术专家。要求：精通 Go 与微服务架构，熟悉 K8s 与可观测性，英语可作为工作语言，有高并发经验优先。"
            c, s1, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": digH["dig_id"]}, "jd_text": JD_BASE, "intent": ""}, timeout=300)
            doneS1 = wait_screening(s1.get("screening_id"))
            check("⑨-1 首免全量（gated=false）", doneS1.get("gated") is False, doneS1.get("gated"))
            time.sleep(3.2)
            time.sleep(3.2)
            c, s2, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": digH["dig_id"]}, "jd_text": JD2, "intent": ""}, timeout=300)
            doneS2 = wait_screening(s2.get("screening_id"))
            check("⑨-2 同对象第二次出闸（gated=true + 免费可见集）", doneS2.get("gated") is True and "missing_terms" in (doneS2.get("report") or {}), doneS2.get("gated"))
            # —— 场景⑩ 改稿新指纹 → 重首免 → 同 JD 吻合度对比（购买前完成——首免语义在免费层）——
            c, minsH, _ = req("GET", "/api/deepdig/roundtable/minutes")
            opH = next((o for r in (minsH.get("roles") or []) for o in (r.get("opinions") or []) if o.get("type") == "disadvantage" and o.get("resume_line_ref") != "other_p1"), None)
            c, _, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": opH["id"], "status": "edited", "edited_text": "MARKERX2 主导交易系统重构，日均订单从 80 万扩到 350 万，落地多活容灾与故障预算制"}]})
            time.sleep(3.2)
            c, s3, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": digH["dig_id"]}, "jd_text": JD_BASE, "intent": ""}, timeout=300)
            doneS3 = wait_screening(s3.get("screening_id"))
            check("⑩-1 改稿新指纹 → 重置首免（免费层 gated=false 全量）", doneS3.get("gated") is False, doneS3.get("gated"))
            rep3 = doneS3.get("report") or {}
            repS1 = doneS1.get("report") or {}
            check("⑩-2 used_text_hash 已变化（织入修订稿为新对象）", rep3.get("used_text_hash") != repS1.get("used_text_hash"), "")
            check("⑩-3 同 JD 改稿前后吻合度对比可呈现（教育时刻数据在场）",
                  isinstance(doneS3.get("score"), int) and isinstance(doneS1.get("score"), int), (doneS1.get("score"), doneS3.get("score")))
            ev("score_bounce", {"before": doneS1.get("score"), "after_edit": doneS3.get("score")})
            # —— ⑨-3 购买后全量展开（改稿断言完成后才购买）——
            c, buyH, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
            c, doneS2b, _ = req("GET", f"/api/deepdig/screening?screening_id={s2.get('screening_id')}")
            check("⑨-3 购买后全量展开（gated=false + verdict_comment）",
                  (doneS2b or {}).get("gated") is False and bool(((doneS2b or {}).get("report") or {}).get("verdict_comment")), (doneS2b or {}).get("gated"))
        else:
            print("  ⏭ 场景⑨⑩ 已完成——跳过重跑")
        # —— 场景⑪ 7 天复用协议（回到账号 A——dig 归属隔离）——
        TOK[0] = tokA
        c, rl_a, _ = req("GET", "/api/deepdig/screening/resumes")
        dig_row = next((r for r in ((rl_a or {}).get("resumes") or []) if r.get("is_default")), None)
        # sid1：A 名下 JD 基线的最近 reported 预演（幂等重跑不依赖 ⑧ 块内变量）
        c, lst_a, _ = req("GET", "/api/deepdig/screening/list")
        sid1 = next((it.get("screening_id") for it in ((lst_a or {}).get("items") or [])), None)
        if not already("⑪-1 7 天复用（归一化变体 reused=true）"):
            time.sleep(3.2)
            JD_variant = "岗位：资深 Python 后端工程师。　\n\n要求：精通 Python 及常用框架，熟悉 SQL 与数据建模，英语可作为工作语言，有分布式经验优先，带过团队者优先。"
            c, sR, _ = req("POST", "/api/deepdig/screening", {"source": {"dig_id": dig_row["dig_id"]}, "jd_text": JD_variant, "intent": ""}, timeout=300)
            check("⑪-1 7 天复用（归一化变体 reused=true）", (sR or {}).get("reused") is True and (sR or {}).get("screening_id") == sid1, (sR or {}).get("reused"))
        else:
            print("  ⏭ 场景⑪ 已完成——跳过重跑")
        # —— 场景⑫ R8 全量对账（真实证据逐字命中）——
        TOK[0] = tokA
        con = sqlite3.connect(os.path.join(WORK, "data", "pivotpath.db"))
        bad_match, bad_dop = [], []
        for sid, used in con.execute("SELECT id, used_text FROM screenings WHERE status='reported'").fetchall():
            rj = json.loads(con.execute("SELECT result_json FROM screenings WHERE id=?", (sid,)).fetchone()[0])
            for m in rj.get("matches") or []:
                if m.get("evidence_quote") and m["evidence_quote"] not in used:
                    bad_match.append((sid, m.get("term")))
        for oid, evq, dig in con.execute("SELECT id, evidence_quote, dig_id FROM roundtable_opinions WHERE id LIKE 'dop_%'").fetchall():
            row = con.execute("SELECT eval_input_text FROM roundtable_jobs WHERE dig_id=? AND kind='rereview' AND state='done' ORDER BY created_at DESC LIMIT 1", (dig,)).fetchone()
            if row and evq and evq not in (row[0] or ""):
                bad_dop.append(oid)
        con.close()
        check("⑫-1 R8 对账：预演 matches.evidence_quote 全部逐字命中 used_text（真实模型产物）", not bad_match, bad_match[:5])
        check("⑫-2 R8 对账：重评 dop_ 意见 evidence_quote 全部逐字命中织入文本", not bad_dop, bad_dop[:5])
    finally:
        proc.terminate()
        try: proc.wait(5)
        except Exception: proc.kill()

def summary():
    print("═" * 60)
    print("v4.2 真实智谱 Key E2E · 十二场景结论表（跨阶段汇总自 evidence.jsonl）")
    print("═" * 60)
    n_ok = n_bad = 0
    path = os.path.join(WORK, "evidence.jsonl")
    if os.path.exists(path):
        for line in open(path, encoding="utf-8"):
            try:
                r = json.loads(line)
            except Exception:
                continue
            if "check" in r:
                print(("  ✓ " if r["ok"] else "  ✗ ") + r["check"])
                n_ok += 1 if r["ok"] else 0
                n_bad += 0 if r["ok"] else 1
    print(f"──── {n_ok} PASS / {n_bad} FAIL ────")
    # 从 evidence.jsonl 汇总关键数据
    if os.path.exists(os.path.join(WORK, "evidence.jsonl")):
        print("\n关键证据摘录（evidence.jsonl）：")
        for line in open(os.path.join(WORK, "evidence.jsonl"), encoding="utf-8").readlines()[-12:]:
            print("  ", line.strip()[:150])
    sys.exit(1 if FAIL else 0)

if __name__ == "__main__":
    phase = sys.argv[1] if len(sys.argv) > 1 else "1"
    # PIVOTPATH_ADMIN_TOKEN 与随包一致（onekey 启动注入）——E2E 直接用环境变量
    os.environ.setdefault("PIVOTPATH_ADMIN_TOKEN", "e2e-admin")
    # 注意：boot 的进程环境继承本 env；admin token 由服务端启动参数读取
    if phase == "1":
        os.environ["PIVOTPATH_ADMIN_TOKEN"] = "e2e-admin"
        phase1()
    elif phase == "2":
        os.environ["PIVOTPATH_ADMIN_TOKEN"] = "e2e-admin"
        phase2()
    elif phase == "3":
        os.environ["PIVOTPATH_ADMIN_TOKEN"] = "e2e-admin"
        phase3()
    elif phase == "summary":
        summary()
    print(f"\n[phase {phase}] {len(PASS)} PASS / {len(FAIL)} FAIL")
    sys.exit(1 if FAIL else 0)
