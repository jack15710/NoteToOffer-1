#!/usr/bin/env python3
# qa_v450_local.py — PivotPath v4.5 本地全链路 QA（MASTER-42 04 §11 断言族全量）。
#
# 族清单：迁移幂等 / 随记 CRUD+级联软删+日40顺延 / writeback 幂等重放+失败退避 /
#         方向创建→S27出稿→latest回填 / 三投影过滤 / 口径 grep / 账号删除级联 /
#         灰度闸（capture_enabled=false→404）/ timeline 就地升级与游标单调 /
#         QA2 追加族：软删同文重记复活（V45-41）/ origin_ref 落库读回（V45-42）/
#         第六源 delivery 投递预演（V45-44）/ 复合游标 at|id（V45-45）。
#         QA3 收口族：session 详情两键直下发（V45-46）/ today.sprint（V45-47）/
#         radar.sprint（V45-48）/ 版本评分快照三段（V45-49a/b/c——降级保留+基线沿用+Hub 点亮）。
# 运行：cd server && QA_SERVER_BIN=../server/pivotpath-server python3 scripts/qa_v450_local.py
#（QA_SERVER_BIN 缺省取 server/pivotpath-server；先 go build -o pivotpath-server ./cmd/pivotpath）
import json, os, re, shutil, sqlite3, subprocess, sys, tempfile, threading, time
import urllib.request, urllib.error, urllib.parse
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
PKG = os.path.dirname(ROOT)
IOS = os.path.join(PKG, "ios", "PivotPath")
BIN = os.environ.get("QA_SERVER_BIN", "") or os.path.join(ROOT, "pivotpath-server")

GW_PORT, SRV_PORT = 18696, 18695

PASS, FAIL = [], []
def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else " ✗ FAIL ") + name + (("  | " + str(detail)[:220]) if (detail and not cond) else ""))

TOK = [""]
def req(method, path, body=None, headers=None, timeout=60):
    h = {"Content-Type": "application/json"}
    if TOK[0]: h["Authorization"] = "Bearer " + TOK[0]
    else: h["X-Device-ID"] = "qa-device-v45-0001"
    if headers: h.update(headers)
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(f"http://127.0.0.1:{SRV_PORT}{path}", data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            raw = json.loads(resp.read().decode())
            return resp.status, raw.get("data", raw), raw
    except urllib.error.HTTPError as e:
        try: raw = json.loads(e.read().decode() or "{}")
        except Exception: raw = {"ok": False, "message": "http %d" % e.code}
        return e.code, raw.get("data", raw), raw

# ---------------- S34 假网关（随手记整理 + S27 新方向版生成） ----------------

CAPTURES_SEEN = []
S34_FAKE = {"fail_next": False}
S27_FAKE = {"fail_next": False}

def s34_payload(edited=False):
    return {
        "kind": "achievement", "title": "营收修订成果" if edited else "营收提升三成",
        "summary": "编辑后的续约率与营收成果" if edited else "把大客户续约率提到 89%，营收同比提升 30%",
        "tags": ["data-analyst"], "quantifiers": ["续约率 89%", "营收 +30%"],
        "sensitive_level": "normal", "occurred_hint": "上个季度",
    }

def s27_resume_payload():
    full = "张三 · 数据分析师\n\n核心成果\n- 大客户续约率 89%，营收同比提升 30%\n- 搭建分层运营体系，Top20 客户贡献占比 63%\n"
    return {"resume_1": {"full_text": full, "change_log": [{"where": "核心成果", "after": "续约率 89%"}]},
            "resume_2": {"full_text": full, "change_log": []}, "match_factors": {}, "coverage": {}}

class GW45(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(n) or b"{}")
        prompt = " ".join(m.get("content", "") for m in body.get("messages", []))
        if "随手记整理" in prompt:
            if S34_FAKE["fail_next"]:
                S34_FAKE["fail_next"] = False
                # 真失败：纯文本非 JSON（CompleteJSON 解析失败 → retries 递增路径）
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Cache-Control", "no-cache")
                self.end_headers()
                self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {"content": "broken-not-json-!!"}}]}).encode() + b"\n\n")
                self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]}).encode() + b"\n\n")
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
                return
            payload, drip = s34_payload(edited=("修订" in prompt)), 0.02
        elif "1+1" in prompt or "简历 1" in prompt or "转向定制版" in prompt or ("简历" in prompt and "方向" in prompt):
            if S27_FAKE["fail_next"]:
                S27_FAKE["fail_next"] = False
                payload, drip = {"echo": "broken-not-json"}, 0.02
            else:
                payload, drip = s27_resume_payload(), 0.05
        else:
            payload, drip = {"echo": prompt[:60]}, 0.05
        text = json.dumps(payload, ensure_ascii=False)
        chunks = [text[i:i+160] for i in range(0, len(text), 160)]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.end_headers()
        for c in chunks:
            self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {"content": c}}]}).encode() + b"\n\n")
        self.wfile.write(b'data: ' + json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]}).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

def boot(tmp, extra_cfg=None):
    cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg, dirs_exist_ok=True)
    sj = json.load(open(os.path.join(cfg, "server.json")))
    sj.setdefault("model_registry", {}).setdefault("models", []).append({
        "id": "qa-fake-v45", "kind": "llm", "provider": "zhipu", "model": "qa-fake-model",
        "display_name": "QA 假网关 v4.5", "created_at": "2026-11-05T00:00:00Z", "system": False, "disabled": False,
        "endpoint": {"base_url": f"http://127.0.0.1:{GW_PORT}/v1", "api_key": "qa-fake-key"},
        "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "本地 QA v4.5",
    })
    sj["workflow"] = {"defaults": {"llm": "qa-fake-v45"}, "nodes": {"s27": {"model_id": "qa-fake-v45"}, "s34": {"model_id": "qa-fake-v45"}}}
    sj.setdefault("deepdig", {})["capture"] = {"capture_enabled": True, "organize_daily_limit": 3, "radar_enabled": False, "digest_enabled": False}
    if extra_cfg: sj = extra_cfg(sj)
    json.dump(sj, open(os.path.join(cfg, "server.json"), "w"), ensure_ascii=False, indent=2)
    data = os.path.join(tmp, "data"); os.makedirs(data, exist_ok=True)
    env = dict(os.environ, PIVOTPATH_ADMIN_TOKEN="qa-admin-token")
    proc = subprocess.Popen([BIN, "-config", cfg, "-data", data, "-addr", f"127.0.0.1:{SRV_PORT}"], env=env,
                            stdout=open(os.path.join(tmp, "srv.log"), "w"), stderr=subprocess.STDOUT)
    for _ in range(120):
        time.sleep(0.5)
        try:
            c, _, _ = req("GET", "/api/health")
            if c == 200: return proc
        except Exception: pass
    raise RuntimeError("server boot timeout（看 tmp/srv.log）")

def db_query(tmp, sql, args=()):
    con = sqlite3.connect(os.path.join(tmp, "data", "pivotpath.db"), timeout=10)
    try:
        con.execute("PRAGMA busy_timeout=8000")
        return con.execute(sql, args).fetchall()
    finally: con.close()

def db_exec(tmp, sql, args=()):
    # 写助手（commit 后关闭——db_query 的 SELECT 语义不动；INSERT 不提交会在 close 时回滚）
    con = sqlite3.connect(os.path.join(tmp, "data", "pivotpath.db"), timeout=10)
    try:
        con.execute("PRAGMA busy_timeout=8000")
        con.execute(sql, args)
        con.commit()
    finally: con.close()

def acc_id_45b():
    # QA3 收口族用：qa45b 账号 id（TOK[0] 当前即 qa45b——register 后未切号）
    return db_query(_TMP_HOLDER[0], "SELECT id FROM accounts WHERE email='qa45b@test.io'")[0][0]

_TMP_HOLDER = [""]

def register(email, device):
    TOK[0] = ""
    c, d, _ = req("POST", "/api/auth/register", {"email": email, "password": "qa-pass-v45", "device": device})
    tok = ((d or {}).get("tokens") or {}).get("access_token") if c in (200, 201) else None
    TOK[0] = tok or ""
    return c, tok

def wait_organized(tmp, we_id, timeout=30):
    t0 = time.time()
    while time.time() - t0 < timeout:
        rows = db_query(tmp, "SELECT organized_json FROM work_events WHERE id=?", (we_id,))
        if rows and rows[0][0]:
            return rows[0][0]
        time.sleep(0.4)
    return ""

BANNED_WORDS = ["母简历", "档案库", "知识库", "数据模型", "采集", "入库", "回写", "投影", "物化", "派生",
                "雷达", "算法", "推荐系统", "机会来了", "跳槽", "该走了", "LLM", "大模型", "结构化",
                "管线", "实体", "分组维度", "级联", "物理删除", "深挖", "开挖", "digest", "周报",
                "终身", "Lifetime", "买断", "¥29.7"]

def run_suite():
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW45)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    tmp = tempfile.mkdtemp(prefix="pp-qa-45-")
    _TMP_HOLDER[0] = tmp
    proc = boot(tmp)
    try:
        print("== 迁移族 ==")
        check("V45-1 迁移 #24-#28 全部应用（schema_migrations ≥28；v5.0 追加 #29 不回退）",
              db_query(tmp, "SELECT MAX(version) FROM schema_migrations")[0][0] >= 28,
              db_query(tmp, "SELECT MAX(version) FROM schema_migrations"))
        check("V45-2 新表全部落位（7 表 count 查询零错）",
              all(db_query(tmp, f"SELECT COUNT(*) FROM {t}") is not None for t in
                  ["work_events", "career_facts", "directions", "writeback_events", "fact_links", "sprints", "radar_hints"]))
        check("V45-3 增列落位（interview_sessions.direction_id 等 5 列）",
              all(db_query(tmp, f"SELECT COUNT({c}) FROM {t}")[0][0] == 0 for t, c in
                  [("interview_sessions", "direction_id"), ("interview_sessions", "resume_history_id"),
                   ("resume_history", "direction_id"), ("resume_history", "fact_snapshot_id"),
                   ("roundtable_opinions", "history_id")]))

        print("== 随记 CRUD（录音页「记下了」= 唯一用户写口） ==")
        register("qa45a@test.io", "qa45-device-a")
        c, d, raw = req("POST", "/api/captures", {"transcript_text": "今天把大客户续约率提到89%，营收涨了三成", "occurred_at": "2026-11-05T08:00:00Z"})
        check("V45-4 POST /api/captures → 200 + capture.id we_ 前缀", c == 200 and str(d.get("capture", {}).get("id", "")).startswith("we_"), raw)
        we_id = d.get("capture", {}).get("id", "")
        check("V45-5 防刷 3s（连发第二发 → RATE_LIMITED）",
              req("POST", "/api/captures", {"transcript_text": "第二条太快了"})[0] == 429)
        time.sleep(3.2)
        check("V45-6 字数上限（2001 字 → BAD_REQUEST）",
              req("POST", "/api/captures", {"transcript_text": "字" * 2001})[0] == 400)
        # writeback 消费（4s 轮询 → S34）
        oj = wait_organized(tmp, we_id)
        check("V45-7 S34 整理回填（organized_json 含 summary/tags）", bool(oj) and "summary" in oj, oj)
        rows = db_query(tmp, "SELECT tags, sensitive_level FROM work_events WHERE id=?", (we_id,))
        check("V45-8 tags 落库词表值（data-analyst）+ sensitive normal",
              rows and "data-analyst" in rows[0][0] and rows[0][1] == "normal", rows)
        cf = db_query(tmp, "SELECT id, kind, source, confidence, status FROM career_facts WHERE source_ref=?", ("we:" + we_id,))
        check("V45-9 「长」：career_facts(source=capture, conf=60) 落库", cf and cf[0][2] == "capture" and abs(cf[0][3] - 60) < 0.01, cf)

        print("== timeline（读时聚合 + 就地升级 + 复合游标 + 第六源） ==")
        # 第六源预置：直插一条 reported 投递预演（screening）——SQL 源断言不依赖 LLM 流水线
        acc_a = db_query(tmp, "SELECT id FROM accounts WHERE email='qa45a@test.io'")[0][0]
        db_exec(tmp, "INSERT INTO screenings(id,account_id,dig_id,history_id,used_text_hash,jd_norm_hash,jd_digest,status,score,full_visible,result_json,error,used_text,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                 ("scr_qa_delivery_1", acc_a, "", "", "h1", "h2", "数据方向 JD 摘要", "reported", 87, 0, "{}", "", "t", "2026-11-05T07:00:00Z", "2026-11-05T07:05:00Z"))
        c, d, _ = req("GET", "/api/timeline?limit=7")
        evs = d.get("events", [])
        check("V45-10 timeline 聚合（capture 事件在列 + title=摘要）",
              c == 200 and any(e["kind"] == "capture" and e["id"] == we_id for e in evs), d)
        check("V45-11 就地升级（同 id 单条，非 append 双事件）",
              sum(1 for e in evs if e["id"] == we_id) == 1, [e["id"] for e in evs])
        check("V45-44 第六源 delivery（screening reported → 投递预演事件 + 吻合度 + jd_digest）",
              any(e["kind"] == "delivery" and e["id"] == "scr_qa_delivery_1" and "87" in e["title"] and "投递预演" in e["title"] and e["sub"] == "数据方向 JD 摘要" for e in evs),
              [e for e in evs if e["kind"] == "delivery"])
        # 复合游标（at|id）：逐页 1 条拉全量——零重复零跳空 + 格式校验
        pages, cur, guard = [], "", 0
        while guard < 8:
            guard += 1
            c3, d3, _ = req("GET", f"/api/timeline?cursor={urllib.parse.quote(cur)}&limit=1" if cur else "/api/timeline?limit=1")
            evs3 = d3.get("events", [])
            if not evs3: break
            pages.extend(evs3)
            cur = d3.get("next_cursor", "")
            if not cur: break
        ids_all = [e["id"] for e in pages]
        c4, d4, _ = req("GET", "/api/timeline?limit=1")
        check("V45-45 复合游标（next_cursor 含 at|id + 逐页拉取零重复零跳空）",
              "|" in (d4.get("next_cursor") or "") and len(ids_all) == len(set(ids_all)) and len(ids_all) >= 2,
              (d4.get("next_cursor"), ids_all))
        # 游标单调（旧断言保留——与复合游标兼容）
        c2, d2, _ = req("GET", f"/api/timeline?cursor={d.get('next_cursor', '')}&limit=7") if d.get("next_cursor") else req("GET", "/api/timeline?limit=7")
        ids1 = [e["id"] for e in evs]; ids2 = [e["id"] for e in d2.get("events", [])]
        check("V45-12 游标分页单调不重复", not (set(ids1) & set(ids2)) or not d.get("next_cursor"), (ids1, ids2))

        print("== 随记编辑与删除（信任红线） ==")
        c, d, _ = req("PUT", f"/api/captures/{we_id}", {"transcript_text": "把大客户续约率提到89%（修订），营收同比+30%", "occurred_at": "2026-11-05T09:00:00Z"})
        check("V45-13 PUT 编辑 → organized 清空（重新整理；omitempty 缺字段=空）",
              c == 200 and not d.get("organized_json"), d)
        rows = db_query(tmp, "SELECT COUNT(*) FROM writeback_events WHERE source_ref=?", (we_id,))
        check("V45-14 编辑后重新入队（capture_organize 幂等单行）", rows and rows[0][0] == 1, rows)
        oj2 = wait_organized(tmp, we_id)
        # 编辑必须更新同一条 work_event 对应的 career_fact；只 INSERT OR IGNORE 会静默留下旧正文。
        fact_id = "cf_" + we_id.removeprefix("we_")
        fact = db_query(tmp, "SELECT id, content_json, status FROM career_facts WHERE source_ref=?", ("we:" + we_id,))
        db_exec(tmp, "UPDATE career_facts SET status='deleted' WHERE id=?", (fact_id,))
        req("POST", f"/api/captures/{we_id}/retry", {})
        # 模拟「organized_json 已落库、facts 写入失败」后的队列重放；必须补回事实，且不重调 S34。
        fact_status = ""
        for _ in range(40):
            retry_fact = db_query(tmp, "SELECT status, content_json FROM career_facts WHERE id=?", (fact_id,))
            if retry_fact and retry_fact[0][0] == "active":
                fact_status = retry_fact[0][0]
                retry_content = retry_fact[0][1]
                break
            time.sleep(0.4)
        else:
            retry_content = ""
        check("V45-15 重新整理/队列重放完成（事实同步最新摘要且可恢复）",
              bool(oj2) and fact and fact[0][0] == fact_id and fact[0][1] == oj2 and fact[0][2] == "active"
              and fact_status == "active" and retry_content == oj2, (bool(oj2), fact, fact_status, retry_content == oj2))
        c, d, _ = req("DELETE", f"/api/captures/{we_id}")
        check("V45-16 DELETE → 200（响应不含级联概念文案）", c == 200 and "级联" not in json.dumps(d, ensure_ascii=False), d)
        rows = db_query(tmp, "SELECT status FROM work_events WHERE id=?", (we_id,))
        cf2 = db_query(tmp, "SELECT status FROM career_facts WHERE source_ref=?", ("we:" + we_id,))
        check("V45-17 级联软删 DB 断言（work_event deleted + capture fact deleted）",
              rows and rows[0][0] == "deleted" and cf2 and cf2[0][0] == "deleted", (rows, cf2))
        c, d, _ = req("GET", f"/api/captures/{we_id}")
        check("V45-18 删除后 404（读口防御）", c == 404)

        print("== 复活语义 + origin 落库（QA2 F-A07/B03/B04 尾） ==")
        # 复活：软删后同文重记 → 复活原行（不再撞唯一索引 500）
        time.sleep(3.2)
        c, d, raw = req("POST", "/api/captures", {"transcript_text": "把大客户续约率提到89%（修订），营收同比+30%"})
        revived_id = d.get("capture", {}).get("id", "")
        rows = db_query(tmp, "SELECT status, organized_json, origin FROM work_events WHERE id=?", (revived_id,))
        check("V45-41 软删同文重记复活（200 + 同 id + status=active + 整理重置）",
              c == 200 and revived_id == we_id and rows and rows[0][0] == "active" and not rows[0][1], (c, revived_id, we_id, rows))
        # origin/origin_ref 落库且读回（原 handler 模板漏传）
        time.sleep(3.2)
        c, d, raw = req("POST", "/api/captures", {"transcript_text": "面试后随手记下的收获要点", "origin": "interview_harvest", "origin_ref": "iv_qa_ref_1"})
        oid = d.get("capture", {}).get("id", "")
        c2, d2, _ = req("GET", f"/api/captures/{oid}")
        check("V45-42 origin/origin_ref 落库且读回（GET 详情含来源位）",
              c2 == 200 and d2.get("origin") == "interview_harvest" and d2.get("origin_ref") == "iv_qa_ref_1", (c2, d2))

        print("== 方向（创建→S27 出稿→latest 回填→聚合一致） ==")
        register("qa45b@test.io", "qa45-device-b")
        # 生拍前置（02 §3.3）：先随记积累 facts（career_facts——母简历直接物化的燃料）
        for i in range(2):
            time.sleep(3.2)
            c, d, _ = req("POST", "/api/captures", {"transcript_text": f"负责数据看板建设{i+1}，提效明显，产出周报自动化"})
            if i == 0:
                wait_organized(tmp, d.get("capture", {}).get("id", ""))
        c, d, _ = req("POST", "/api/directions", {"title": "数据分析师", "role_family": "data-analyst", "jd_text": ""})
        check("V45-19 首方向免费创建（dir_ 前缀 + job running）",
              c == 200 and str(d.get("direction", {}).get("id", "")).startswith("dir_") and d.get("state") == "running", d)
        dir_id = d.get("direction", {}).get("id", "")
        t0 = time.time(); latest = ""
        while time.time() - t0 < 40:
            rows = db_query(tmp, "SELECT latest_history_id FROM directions WHERE id=?", (dir_id,))
            if rows and rows[0][0]: latest = rows[0][0]; break
            time.sleep(0.8)
        check("V45-20 S27 出稿 → latest_history_id 回填（ver_ 前缀）", latest.startswith("ver_"), latest)
        rows = db_query(tmp, "SELECT source, direction_id FROM resume_history WHERE id=?", (latest,))
        check("V45-21 版本行落库（source=ondemand + direction_id 关联）",
              rows and rows[0][0] == "ondemand" and rows[0][1] == dir_id, rows)
        c, d, _ = req("GET", "/api/directions")
        items = d.get("directions", [])
        me = [x for x in items if x["id"] == dir_id]
        check("V45-22 聚合接口字段（version_count=1 + latest_history_id 一致 + apply_count 用户面语义）",
              me and me[0]["version_count"] == 1 and me[0]["latest_history_id"] == latest, me)
        c, d, _ = req("GET", f"/api/directions/{dir_id}")
        vs = (d.get("versions") or [])
        check("V45-23 方向详情（versions[0].id=latest + sessions 数组在列）",
              c == 200 and vs and vs[0].get("id") == latest and "sessions" in d, d)
        # 第二方向 → 配额墙（free）
        c, d, raw = req("POST", "/api/directions", {"title": "产品经理", "role_family": "product-manager"})
        check("V45-24 免费第二方向 → DIRECTION_QUOTA 墙", raw.get("error_code") == "DIRECTION_QUOTA", raw)

        print("== 三投影（开面锁版本 → history/direction/timeline 三处可查） ==")
        c, d, _ = req("POST", "/api/interview/sessions", {"mode": "drill", "type": "mini",
            "direction_id": dir_id, "resume_history_id": latest, "position": "产品经理", "text_only": True})  # v5.0：position 必填
        sid = ((d or {}).get("session") or {}).get("id", "")
        check("V45-25 建场带 direction_id/resume_history_id（200 + iv_ 场次号）", c == 200 and sid.startswith("iv_"), d)
        rows = db_query(tmp, "SELECT direction_id, resume_history_id FROM interview_sessions WHERE id=?", (sid,))
        check("V45-26 落库贯通（两键原样）", rows and rows[0][0] == dir_id and rows[0][1] == latest, rows)
        c, d, _ = req("GET", f"/api/interview/sessions?history_id={latest}")
        check("V45-27 投影① ?history_id= 过滤（该场在列）",
              c == 200 and any(s.get("id") == sid for s in d.get("sessions", [])), d)
        c, d, _ = req("GET", f"/api/interview/sessions?direction_id={dir_id}")
        check("V45-28 投影② ?direction_id= 过滤（该场在列）",
              c == 200 and any(s.get("id") == sid for s in d.get("sessions", [])), d)
        c, d, _ = req("GET", "/api/today")
        check("V45-29 /api/today captured_today 下发（无深挖用户照常）",
              c == 200 and "captured_today" in d and "capture_enabled" in d, d)
        # QA3 收口①（Wave B 遗留）：session 详情端点直下发深链两键（>50 场不再依赖列表反查）
        c, d, _ = req("GET", f"/api/interview/sessions/{sid}")
        check("V45-46 session 详情两键直下发（direction_id/resume_history_id 与建场原值一致）",
              c == 200 and d.get("direction_id") == dir_id and d.get("resume_history_id") == latest,
              (c, d.get("direction_id"), d.get("resume_history_id")))

        print("== writeback 失败退避与幂等 ==")
        S34_FAKE["fail_next"] = True
        time.sleep(4.2)  # 等当前队列清空（防 fail_next 被已有 pending 吃掉）
        c, d, _ = req("POST", "/api/captures", {"transcript_text": "退避测试：整理会失败一次"})
        we2 = d.get("capture", {}).get("id", "")
        time.sleep(10)  # 4s 轮询两轮+（失败一次 retries=1 → 第二轮成功 done）
        rows = db_query(tmp, "SELECT retries, status FROM writeback_events WHERE source_ref=?", (we2,))
        llm_failed = db_query(tmp, "SELECT COUNT(*) FROM llm_calls WHERE slot='S34' AND ok=0")[0][0]
        # llm.Manager 内置退避重试（生产纪律）优先自愈：注入失败 → 内部重试成功 → 单次 handle 成功。
        # writeback 层 retries 递增是 llm 自愈耗尽后的兜底——本断言验证「失败→自愈→数据不丢」主链。
        check("V45-30 失败自愈（注入 ok=0 发生 + 终态 done 数据不丢）",
              llm_failed >= 1 and rows and rows[0][1] == "done", (llm_failed, rows))
        rows2 = db_query(tmp, "SELECT COUNT(*) FROM writeback_events WHERE source_ref=?", (we2,))
        check("V45-31 重放幂等（同 source_ref 单行）", rows2 and rows2[0][0] == 1, rows2)

        print("== 日 40 顺延（organize_daily_limit=3 测试口径）+ 无付费提示 ==")
        # 今日已有 2 条（qa45a 1 条已删 + qa45b 1 条）——b 账号今日 1 条；再记 3 条触界
        for i in range(3):
            time.sleep(3.2)
            req("POST", "/api/captures", {"transcript_text": f"护栏测试第{i+1}条：写一些工作内容"})
        rows = db_query(tmp, "SELECT COUNT(*) FROM writeback_events WHERE status='pending'")
        check("V45-32 超限顺延（pending 留队次日消费）", rows and rows[0][0] >= 1, rows)
        time.sleep(3.2)
        c, d, raw = req("POST", "/api/captures", {"transcript_text": "护栏后的记录也应成功入库"})
        check("V45-33 记录本体不受护栏影响（仍 200；付费提示零出现）",
              c == 200 and "付费" not in json.dumps(raw, ensure_ascii=False) and "订阅" not in json.dumps(raw, ensure_ascii=False), raw)

        print("== offer 申报 ==")
        c, d, _ = req("POST", "/api/me/offer", {"direction_id": dir_id, "company": "Acme"})
        check("V45-34 offer 申报（认证卡 signature=NoteToOffer 英文署名）",
              c == 200 and "NoteToOffer" in d.get("cert_card", {}).get("signature", ""), d)

        print("== QA3 收口族：sprint 下发（Wave A/C）+ 版本评分快照（Wave B） ==")
        # 冲刺实体（sprint_pack v4.0 停售硬闸期——直插 active 行 = StartSprint DAO 同构）
        now_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        end_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 7 * 86400))
        db_exec(tmp, "INSERT INTO sprints(id,account_id,direction_id,started_at,ends_at,status,created_at) VALUES(?,?,?,?,?,?,?)",
                ("spr_qa_45_1", acc_id_45b(), dir_id, now_iso, end_iso, "active", now_iso))
        c, d, _ = req("GET", "/api/today")
        sp = d.get("sprint") or {}
        check("V45-47 today.sprint 下发（id/direction_id/ends_at 三键点亮开始页冲刺卡）",
              c == 200 and sp.get("id") == "spr_qa_45_1" and sp.get("direction_id") == dir_id and bool(sp.get("ends_at")), (c, sp))
        c, d, _ = req("GET", "/api/growth/radar")
        sp2 = d.get("sprint") or {}
        check("V45-48 radar.sprint 下发（「我的」页冲刺剩余行数据源；enabled 位共存）",
              c == 200 and sp2.get("id") == "spr_qa_45_1" and "enabled" in d, (c, d))
        # 版本评分快照（Wave B 遗留收口）：a) 无评估基线 → scores 留空走客户端降级卡（诚实口径）
        rows = db_query(tmp, "SELECT COALESCE(scores,''), COALESCE(score_card,'') FROM resume_history WHERE id=?", (latest,))
        check("V45-49a 无评估基线版本 scores 留空（降级卡常态保留——绝不编造分数）",
              rows and rows[0][0] == "" and rows[0][1] == "", rows)
        # b) 有评估基线 → ondemand 物化版本沿用最近已评估快照（04 §6.5 版本分=快照，禁实时打分）
        db_exec(tmp, "INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,scores,score_card,generation,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
                ("ver_qa_baseline_1", acc_id_45b(), "", "original", "", "基线评估原文（QA 注入）", "h_qa", '{"resume":78.6,"ability":71.2}', '{"resume":{"total":78.6}}', 1, now_iso))
        c, _, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})  # pro 放行第二方向配额
        check("V45-49b-pre mock 购买 pro（前置）", c == 200, c)
        c, d, _ = req("POST", "/api/directions", {"title": "Java 后端工程师", "role_family": "backend-java", "jd_text": ""})
        dir3 = d.get("direction", {}).get("id", "")
        latest3 = ""
        t0 = time.time()
        while time.time() - t0 < 40:
            rows = db_query(tmp, "SELECT latest_history_id FROM directions WHERE id=?", (dir3,))
            if rows and rows[0][0]: latest3 = rows[0][0]; break
            time.sleep(0.8)
        rows = db_query(tmp, "SELECT COALESCE(scores,''), COALESCE(score_card,'') FROM resume_history WHERE id=?", (latest3,))
        check("V45-49b 物化版本沿用评估基线快照（scores/score_card 两列点亮）",
              latest3.startswith("ver_") and rows and rows[0][0] == '{"resume":78.6,"ability":71.2}' and rows[0][1] == '{"resume":{"total":78.6}}',
              (latest3, rows))
        c, d, _ = req("GET", "/api/directions")
        me3 = [x for x in (d.get("directions") or []) if x["id"] == dir3]
        check("V45-49c Hub 卡 latest_score 快照点亮（78.6 环数据源=版本行 scores）",
              me3 and abs(me3[0]["latest_score"] - 78.6) < 0.01, me3)

        print("== 信任红线：导出与删除账号级联 ==")
        c, d, _ = req("GET", "/api/me/export/captures")
        check("V45-35 随记原文导出（逐字在列 + count 一致）",
              c == 200 and d.get("count", 0) >= 4 and any("护栏" in (x.get("transcript_text") or "") for x in d.get("captures", [])), d.get("count"))
        c, d, _ = req("GET", "/api/me/export/all")
        check("V45-36 全量导出（captures + resume_versions 双件 + 富化层不在）",
              c == 200 and "captures" in d and "resume_versions" in d and "confidence" not in json.dumps(d), list(d.keys()) if isinstance(d, dict) else d)
        acc_rows = db_query(tmp, "SELECT id FROM accounts WHERE email='qa45b@test.io'")
        acc_id = acc_rows[0][0] if acc_rows else ""
        c, d, raw = req("DELETE", "/api/me")
        check("V45-37 DELETE /api/me → 200", c == 200, raw)
        leftover = []
        for t in ["work_events", "career_facts", "directions", "resume_history", "interview_sessions", "sprints", "writeback_events", "claims"]:
            n = db_query(tmp, f"SELECT COUNT(*) FROM {t} WHERE account_id=?", (acc_id,))[0][0]
            if n: leftover.append((t, n))
        check("V45-38 级联零残留（8 关键表按账号查零）", not leftover, leftover)

        print("== 灰度闸 ==")
        register("qa45c@test.io", "qa45-device-c")
        # 动态热更关闭 capture（写 config 后 MaybeReload 由请求触发）——直接 kill 当前服再用关闭配置重启
        proc.terminate(); proc.wait(timeout=10)
        proc = boot(tmp, extra_cfg=lambda sj: {**sj, "deepdig": {**sj.get("deepdig", {}), "capture": {"capture_enabled": False}}})
        c, _, _ = req("GET", "/api/timeline")
        check("V45-39 capture_enabled=false → /api/captures 族 404（timeline 不受闸）",
              req("POST", "/api/captures", {"transcript_text": "闸测试"})[0] == 404 and c == 200, c)

        print("== 口径 grep（Swift 用户面 + 本套全接口响应） ==")
        swift_blob = []
        for dirpath, _, files in os.walk(IOS):
            for f in files:
                if f.endswith(".swift"):
                    swift_blob.append(open(os.path.join(dirpath, f), encoding="utf-8", errors="ignore").read())
        blob = "\n".join(swift_blob)
        # 字符串字面量扫描（注释豁免——粗粒度行级排除 // 开头）
        hits = []
        for i, line in enumerate(blob.split("\n")):
            # 只扫字符串字面量内部（行尾注释里的历史词不误报——如「// v4.4.1 深挖术语退役」）
            for m in re.finditer(r'"([^"\n]{1,120})"', line):
                lit = m.group(1)
                for w in BANNED_WORDS:
                    if w in lit:
                        hits.append(f"L{i}:{w}:{lit[:60]}")
        # 白名单（判例登记，06 §6「例外白名单」口径扩展）：
        #  · 「我们不卖终身…」= 定价八条逐字否定句（01 §4.1 指定文案本身）
        #  · 「最近的方向感」= 雷达卡冻结用户面标题（06 §3 标题冻结表）
        #  · 「每周小结」= digest 的冻结用户面标题（06 §3）
        #  · 雷达图词（能力雷达/五维雷达/八维雷达）= radar chart 通用图表名（06 §2 禁的是「机会雷达」
        #    规则引擎概念名——图表语义不同物；存量 v4.2 验收文案）
        #  · 「结构化/诊断/押题」= 工具九件功能自述（AssetStudio 存量文案）
        #  · pp.* = 本地存储 key（非用户面字符串）
        WL = ["我们不卖终身", "最近的方向感", "每周小结", "能力雷达", "五维雷达", "八维雷达", "结构化", "端侧",
              # v5.0 判例（MASTER-50 03 P50-04/07 逐字件——06 §4 文案口径抽查点）：
              # 「八维匹配雷达图与总分（改以前/预计改以后）」= 编辑下钻雷达双图冻结标题；
              # 「深挖资产」= 简历 Tab 折叠区冻结标题（01 §6 处置表：AssetVault 降级为版本详情/简历 Tab 折叠区）
              "八维匹配雷达图与总分", "深挖资产", "这里会陈列深挖资产"]
        hits = [h for h in hits if not any(w in h for w in WL) and not ":pp." in h]
        check("V45-40 Swift 用户面禁用词零命中（白名单外）", not hits, hits[:6])

    finally:
        try: proc.terminate()
        except Exception: pass
        gw.shutdown()
        print(f"\n（v4.5 QA 沙盒保留： {tmp} ）")
    print(f"\n===== v4.5 断言族：{len(PASS)} PASS / {len(FAIL)} FAIL =====")
    return 0 if not FAIL else 1

if __name__ == "__main__":
    if not os.path.exists(BIN):
        print(f"❌ QA_SERVER_BIN 不存在：{BIN}（先构建：cd server && go build -o pivotpath-server ./cmd/pivotpath）")
        sys.exit(2)
    sys.exit(run_suite())
