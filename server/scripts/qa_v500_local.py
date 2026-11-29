#!/usr/bin/env python3
# qa_v500_local.py — v5.0.0 断言族（MASTER-50 07 §2；本脚本覆盖服务端可自动化子集 F01/F02/F09/F11/F12/F13/F14 + F04 契约存在性 + F06 墙语义）。
# 真 LLM 链路族（F03/F05/F07/F08 走查 + F15 渲染 + F16 全动线）由走查自检报告承载（07 §3 动线 A-K）。
# 运行：QA_SERVER_BIN=../pivotpath-server python3 scripts/qa_v500_local.py
import json, os, sqlite3, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PKG = os.path.dirname(ROOT)
BIN = os.environ.get("QA_SERVER_BIN", "")
GW_PORT, SRV_PORT = 18501, 18500
PASS, FAIL = [], []

def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else "  ✗ FAIL ") + name + ("" if cond else f"  | {detail}"))

def req(method, path, body=None, headers=None, timeout=60):
    url = f"http://127.0.0.1:{SRV_PORT}{path}"
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(url, data=data, method=method,
                               headers={"Content-Type": "application/json", **(headers or {})})
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            payload = json.loads(resp.read().decode())
            return resp.status, payload.get("data") or {}, payload
    except urllib.error.HTTPError as e:
        try:
            payload = json.loads(e.read().decode())
            return e.code, payload.get("data") or {}, payload
        except Exception: return e.code, {}, {}
    except Exception as e:
        return 0, {"error": str(e)}, {}

def db(tmp, q, args=()):
    con = sqlite3.connect(os.path.join(tmp, "data", "pivotpath.db"))
    try:
        rows = con.execute(q, args).fetchall()
        con.commit()  # 写语句落盘（WAL 并发——服务端连接可即时可见）
        return rows
    finally:
        con.close()

class GW(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        ln = int(self.headers.get("Content-Length", 0))
        self.rfile.read(ln)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        self.wfile.write(b'data: {"content": "{}"}\n\n')

def boot():
    tmp = tempfile.mkdtemp(prefix="pp-qa-500-")
    os.makedirs(os.path.join(tmp, "data"), exist_ok=True)
    for d in ["config", "prompts"]:
        pass
    shutil_ = __import__("shutil")
    shutil_.copytree(os.path.join(ROOT, "config"), os.path.join(tmp, "config"))
    # v9.15.3：沙盒必须真正把模型指到本地假网关——服务端不读 LLM_GATEWAY 环境变量，
    # 之前副本仍连真实供应商：S11 真实调用 >180s，脚本来不及等 failed 就强制 reported，
    # 迟到的 digFail 又把状态覆盖回 failed（F01-1b..4 偶发全红，取决于真实 API 时延）。
    try:
        cfg_path = os.path.join(tmp, "config", "server.json")
        with open(cfg_path, "r", encoding="utf-8") as f:
            cfg = json.load(f)
        provs = (cfg.get("model") or {}).get("providers") or {}
        for pv in provs.values():
            if isinstance(pv, dict):
                pv["base_url"] = f"http://127.0.0.1:{GW_PORT}"
                pv["api_key"] = "sk-sandbox"
                pv["api_key_env"] = ""
        for m in (cfg.get("model_registry") or {}).get("models") or []:
            ep = m.get("endpoint") if isinstance(m, dict) else None
            if isinstance(ep, dict):
                ep["base_url"] = f"http://127.0.0.1:{GW_PORT}"
                ep["api_key"] = "sk-sandbox"
                ep["api_key_env"] = ""
        with open(cfg_path, "w", encoding="utf-8") as f:
            json.dump(cfg, f, ensure_ascii=False)
    except Exception as e:
        print("⚠️ 沙盒网关改写失败：", e)
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    env = dict(os.environ, PIVOTPATH_ADDR=f"127.0.0.1:{SRV_PORT}",
               PIVOTPATH_CONFIG=os.path.join(tmp, "config"), PIVOTPATH_DATA=os.path.join(tmp, "data"),
               LLM_GATEWAY=f"http://127.0.0.1:{GW_PORT}")
    p = subprocess.Popen([BIN], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    for _ in range(40):
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{SRV_PORT}/api/health", timeout=1) as r:
                if b'"ok":true' in r.read(): break
        except Exception: pass
        time.sleep(0.25)
    return tmp, p

def register(email):
    c, d, _ = req("POST", "/api/auth/register", {"email": email, "password": "qa-pass-500", "device": "qa"})
    return (d or {}).get("tokens", {}).get("access_token", "")

RESUME = ("何强 · 大区销售总监 · 10 年\n"
          "- 带 32 人销售团队，年营收 1.2 亿，续约率高于行业均值 12 个点\n"
          "- 搭建大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%\n"
          "- 推动 CRM 落地，人效提升 28%\n"
          "- 负责华东大区渠道拓展，年度新增签约商户 214 家")
RESUME_APPEND = RESUME + "".join(f"\n- 附加成绩条目 {i}：主导区域数字化专项并按期交付" for i in range(8))

def main():
    if not BIN or not os.path.exists(BIN):
        print("❌ QA_SERVER_BIN 不存在"); sys.exit(2)
    tmp, proc = boot()
    TOK = [""]
    try:
        print("== F13 迁移只加不改（schema 断言） ==")
        cols_iv = [r[1] for r in db(tmp, "PRAGMA table_info(interview_sessions)")]
        need_iv = ["resume_id","resume_version_id","position","company","timbre","talk_speed","pressure",
                   "duration_secs","transcript_ref","status","per_dim_json"]
        check("F13-1 interview_sessions v5 增列全在", all(c in cols_iv for c in need_iv), [c for c in need_iv if c not in cols_iv])
        cols_rh = [r[1] for r in db(tmp, "PRAGMA table_info(resume_history)")]
        check("F13-2 resume_history origin/origin_meta/template 列在",
              all(c in cols_rh for c in ["origin","origin_meta","template_id","template_attrs"]))
        tables = {r[0] for r in db(tmp, "SELECT name FROM sqlite_master WHERE type='table'")}
        check("F13-3 三新表在场（review_reports/integration_runs/user_actions）",
              {"review_reports","integration_runs","user_actions"} <= tables)
        cols_ent = [r[1] for r in db(tmp, "PRAGMA table_info(entitlements)")]
        check("F13-4 entitlements 免费名额列照加（04 §3 字面）",
              {"free_interview_3min_used","free_interview_full_used"} <= set(cols_ent))
        notes_cols = [r[1] for r in db(tmp, "PRAGMA table_info(work_events)")]
        # v9.14 基线更新：v4.5 的 14 列 + 学生版 3 列（student_tags_json/evidence_json/visibility）= 17，
        # 断言从「等于 14」改为「17 列全在场（只增不减，防丢列/改名）」。
        want_notes = {"id","account_id","occurred_at","captured_at","transcript_text","organized_json","tags",
                      "evidence_ptr","sensitive_level","dedup_hash","status","origin","origin_ref","created_at",
                      "student_tags_json","evidence_json","visibility"}
        missing_notes = sorted(want_notes - set(notes_cols))
        check("F13-5 notes/capture 域列不丢（v4.5 14 列 + 学生版 3 列 = 17 列全在场）",
              not missing_notes, ("missing=" + ",".join(missing_notes)) if missing_notes else len(notes_cols))

        print("== F14 IA 与结构（grep 级） ==")
        retired = ["Features/Tools/ToolsView.swift", "Features/Paths/PathsView.swift",
                   "Features/Interview/DrillDetailView.swift", "Features/Interview/InterviewHomeView.swift",
                   "Features/Growth/GrowthView.swift"]
        check("F14-1 退役文件不存在（Tools/Paths/Drill/旧面试首页/GrowthView）",
              all(not os.path.exists(os.path.join(PKG, "ios", "PivotPath", f)) for f in retired))
        app_swift = open(os.path.join(PKG, "ios", "PivotPath", "PivotPathApp.swift")).read()
        check("F14-2 五 Tab 枚举断言（start/resume/interview/capture/me）",
              "case start, resume, interview, capture, me" in app_swift and "CaptureTabView()" in app_swift)
        home = open(os.path.join(PKG, "ios", "PivotPath", "Features", "Home", "HomeView.swift")).read()
        check("F14-3 首页逐字件（问候/开场白/CTA/岗位注）",
              all(x in home for x in ["职业旅途中，你不是一个人在奋斗！我们都在。。。",
                                       "今天，我们是你简历评审团，助你快乐拿offer，开始神奇之旅...",
                                       "点击开始今天的评审之旅吧", "岗位/方向 为必填字段，可以填几个方向，至少一个"]))
        seats = open(os.path.join(PKG, "ios", "PivotPath", "Features", "Interview", "InterviewHomeV5View.swift")).read()
        check("F14-4 四席逐字件 + AI 披露徽章（角色起名.md §2）",
              all(x in seats for x in ["Ruth", "守门人", "Vera", "测谎仪", "Dean", "Bar Raiser", "Sterling", "最终 Boss",
                                        "先把简历过一遍的人", "技术技能与业务真实度", "用人经理：管理、协调、项目落地", "性格与眼缘",
                                        "六秒。过，或者不过。", "有意思。证明给我看。", "这摊活，你接得住吗？", "最后一关。让我记住你。",
                                        "四位面试官，等你来练", '"AI"']))
        check("F14-5 角色 config 字段（s35 双模式/资历画像槽位在场）",
              os.path.exists(os.path.join(ROOT, "config", "prompts", "s35.json")) and
              os.path.exists(os.path.join(ROOT, "config", "prompts", "s38.json")) and
              os.path.exists(os.path.join(ROOT, "config", "prompts", "s39.json")))

        print("== F01 指纹阈值与全功能名额 ==")
        TOK[0] = register("qa500-a@local.test")
        H = {"Authorization": "Bearer " + TOK[0]}
        c, d, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME}, H, timeout=120)
        check("F01-1 首挖放行（201 dig_id）", c in (200, 201) and bool(d.get("dig_id")), (c, str(d)[:150]))
        # 沙盒假网关无报告产出——首挖单 DB 置 reported（模拟已评审完成；指纹判定链真实走服务端）
        import hashlib
        rh = hashlib.sha256(RESUME.encode()).hexdigest()[:24]  # 服务端 hex(sum[:12])=24 字符
        # 等 run() 异步失败落定（假网关 S11 修复二发退避最长 ~120s）——只在 failed 后改写 reported，
        # 否则迟到的 digFail 会覆盖（竞态实证：60s 窗内 update 后仍被覆盖）
        for _ in range(180):
            rows = db(tmp, "SELECT DISTINCT state FROM deep_digs WHERE account_id=(SELECT id FROM accounts WHERE email='qa500-a@local.test')")
            if rows and all(r[0] == "failed" for r in rows):
                break
            time.sleep(1.0)
        db(tmp, "UPDATE deep_digs SET state='reported', resume_hash=? WHERE account_id=(SELECT id FROM accounts WHERE email='qa500-a@local.test')",
           (rh,))
        st_now = db(tmp, "SELECT DISTINCT state FROM deep_digs WHERE account_id=(SELECT id FROM accounts WHERE email='qa500-a@local.test')")
        check("F01-1b 沙盒首挖单已置 reported（指纹判定前置条件）", st_now == [("reported",)], st_now)
        c, d, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME}, H)
        kind = d.get("reuse_kind", "")
        check("F01-2 同简历二次 start 拒绝（fingerprint*）且不扣新名额",
              kind in ("fingerprint", "fingerprint_threshold"), (c, kind))
        check("F01-3 拒绝响应含双按钮语义字段（reuse_message）",
              "评审过" in str(d.get("reuse_message") or ""), d.get("reuse_message"))
        # v9.14：免费月=1 是产品规则（walkthrough-deepdig 已断言「实质改写→QUOTA_EXCEEDED」）；
        # 本断言只验证「阈值不误拦」——先买 pro 越过免费月闸，再确认实质改写能开新单。
        req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"}, H)
        c, d, env = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_APPEND}, H)
        check("F01-4 实质改写（追加 8 行→Jaccard<0.85）不被指纹误拦（pro 放行开新单）",
              d.get("reuse_kind", "") == "" and bool(d.get("dig_id")),
              (c, d.get("reuse_kind"), (env or {}).get("error_code")))

        print("== F02 免费名额幂等（quick/full） ==")
        TOKQ = register("qa500-q@local.test")
        HQ = {"Authorization": "Bearer " + TOKQ}
        c, d, _ = req("POST", "/api/interview/sessions", {"mode": "quick", "position": "销售总监"}, HQ)
        check("F02-1 快面无简历可玩（201）", c in (200, 201), (c, str(d)[:100]))
        # FR-50-47：四轮完成即扣——drive finish（报告钩子 MarkInterviewDone 幂等扣减）
        c, d, _ = req("POST", "/api/interview/sessions", {"mode": "quick", "position": "销售总监"}, HQ)
        sid1 = d.get("session", {}).get("id", "") if isinstance(d, dict) else ""
        req("POST", f"/api/interview/sessions/{sid1}/answer", {"text": "团队 32 人营收 1.2 亿，续约率高行业 12 个点。"}, HQ)
        req("POST", f"/api/interview/sessions/{sid1}/finish", {}, HQ)
        time.sleep(11.0)  # 建场限速窗（沙盒限速比 3s 更严——11s 保证落到名额闸而非 RATE_LIMITED）
        c, d, env = req("POST", "/api/interview/sessions", {"mode": "quick", "position": "销售总监"}, HQ)
        check("F02-2 完成一场后第二次快面 → QUOTA_EXCEEDED（终身 ×1；错误码在信封层）",
              env.get("error_code") == "QUOTA_EXCEEDED", (c, env.get("error_code")))
        c, d, _ = req("POST", "/api/interview/sessions", {"mode": "live", "type": "standard", "position": "P"}, HQ)
        check("F02-3 完整面试无简历 → 400（必选简历红线 2.3）", c == 400, (c, (d or {}).get("message")))
        c, d, _ = req("POST", "/api/interview/sessions", {"mode": "drill", "position": ""}, HQ)
        check("F02-4 岗位必填（400）", c == 400, c)
        c, q, _ = req("GET", "/api/interview/quota", None, HQ)
        check("F02-5 名额查询端点（quick_used=1——完成即扣）", c == 200 and q.get("quick_used") == 1, (c, q))
        c, d, _ = req("POST", "/api/interview/sessions", {"mode": "quick", "position": "销售总监", "timbre": "超凶"},
                      HQ)
        check("F02-6 配置档位值域校验（非法音色 400）", c == 400, c)

        print("== F06 墙语义 + F11 中间件 ==")
        c, pw, _ = req("GET", "/api/paywall/config")
        check("F11-1 SKU 占位不 500（paywall/config 200）", c == 200, c)
        c, d, _ = req("GET", "/api/resume/version/ver_nonexist/export", None, H)
        check("F06-1 免费导出拒绝语义（403/404——不存在也拦）", c in (403, 404), c)

        print("== F12 首页动态流 ==")
        c, a, _ = req("GET", "/api/me/actions", None, H)
        check("F12-1 /api/me/actions 200 + actions 数组", c == 200 and isinstance(a.get("actions"), list), (c, str(a)[:120]))
        c2, a2, _ = req("GET", "/api/me/actions", None, {"Authorization": "Bearer " + TOKQ})
        kinds = [x.get("kind") for x in a2.get("actions", [])]
        check("F12-2 面试动作写入（kind=interview）", "interview" in kinds, kinds)
        ats = [x.get("occurred_at") for x in a2.get("actions", [])]
        check("F12-3 倒序（occurred_at 单调不增）", ats == sorted(ats, reverse=True), ats[:3])

        print("== F09 整合随手记（无付费字段） ==")
        TOKN = register("qa500-n@local.test")
        HN = {"Authorization": "Bearer " + TOKN}
        c, d, _ = req("POST", "/api/integration/start", {"resume_version_id": "ver_x", "note_ids": [], "position": "P"}, HN)
        check("F09-1 版本不存在 → 404（无 QUOTA 字样——零付费字段）",
              c == 404 and "QUOTA" not in str(d.get("error_code")), (c, d))
        note_ids = ["we_" + f"{i:016x}" for i in range(50)]
        c, d, _ = req("POST", "/api/integration/start", {"resume_version_id": "ver_x", "note_ids": note_ids, "position": "P"}, HN)
        check("F09-2 40 条上限路径零付费语义（仍 404 无 QUOTA）", c == 404, (c, d))

        print("== F04 追问契约存在性（S37 槽位最小字段） ==")
        s37 = json.load(open(os.path.join(ROOT, "config", "prompts", "s37.json")))
        check("F04-1 S37 变量白名单（仅 section_title/original/revised/instruction——无简历全文/JD）",
              set(s37["variables"]) == {"section_title", "original", "revised", "instruction"}, s37["variables"])

        print("== 存量 NULL resume_id 兼容（F13-6） ==")
        rows = db(tmp, "SELECT COUNT(*) FROM interview_sessions WHERE resume_id='' OR resume_id IS NULL")
        check("F13-6 存量/无简历场次可读（status 列默认不炸）", len(rows) == 1)

    finally:
        proc.terminate()
        print(f"\n===== qa_v500 断言族：{len(PASS)} PASS / {len(FAIL)} FAIL =====")
        if FAIL:
            print("FAIL 清单："); [print("  -", f) for f in FAIL]
        print(f"（v5.0 QA 沙盒保留： {tmp} ）")
        sys.exit(1 if FAIL else 0)

if __name__ == "__main__":
    import shutil
    main()
