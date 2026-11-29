#!/usr/bin/env python3
# ═══════════════════════════════════════════════════════════════════
#  fake_llm_gateway.py —— check.sh 本地假 LLM 网关（v4.0.0-hotfix1）
#
#  为什么存在：v3.9.13 起「未配置一律拒绝调用、无 mock 无降级」是产品红线，
#  出厂二进制不再内置 llm-mock。./check.sh 的十四步走查需要一个毫秒级、
#  确定性、零成本的本地假网关来驱动全动线（与 QA 套件 qa_v3141_local.py
#  同一模式），真模型连通性由 check.sh 最后一步单独实调智谱验证。
#
#  纪律：这不是产品代码——只服务自检；evidence_quote 一律动态取自
#  prompt 里嵌入的真实输入（逐字命中服务端硬闸），对任意简历稳健。
#  用法: python3 fake_llm_gateway.py <port>
# ═══════════════════════════════════════════════════════════════════
import json, re, sys, time, hashlib, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 9

# 走查简历（walkthrough-deepdig.sh 的 RESUME）——分段引文兜底用
ZS_LINES = [
    "张三 · 后端工程师 · 5 年经验",
    "- 负责订单系统开发与维护，使用 Java / MySQL / Redis",
    "- 参与库存服务重构，日均处理 100 万单",
    "- 与产品运营协作推进促销活动上线",
]

_seen_prefix = {}   # 前缀哈希 → 次数（第二次起报缓存命中——驱动缓存记账断言）


def _cache_usage(prompt, tok_out):
    """同前缀第二次起报 prompt_tokens_details.cached_tokens（OpenAI/Ark 系形状）。
    键取「候选人档案」稳定区（task 段的 batch_size 与尾部 qa_pairs 每轮变——不进键）。"""
    m = re.search(r"候选人档案(.+?)本批问答", prompt or "", re.S)
    key = m.group(1) if m else (prompt or "")[:1800]
    h = hashlib.md5(key.encode("utf-8", "ignore")).hexdigest()
    n = _seen_prefix.get(h, 0) + 1
    _seen_prefix[h] = n
    cached = 4096 if n >= 2 else 0
    return {"prompt_tokens": 4608, "completion_tokens": tok_out,
            "prompt_tokens_details": {"cached_tokens": cached}}


def _seg_texts(prompt):
    """从 S30 prompt 的 ${resume_struct} 动态抽取 (id, text) 段落——任意简历稳健。"""
    out = []
    for m in re.finditer(r'\{"id"\s*:\s*"([a-z0-9_]+)"[^{}]*?"text"\s*:\s*"((?:[^"\\]|\\.)*)"', prompt):
        try:
            text = json.loads('"' + m.group(2) + '"')
        except Exception:
            text = m.group(2)
        out.append((m.group(1), text))
    return out


def _quote_of(text, lo=10, hi=26):
    """取段落一段逐字子串作 evidence_quote。"""
    t = text.strip()
    if not t:
        return ZS_LINES[1][:20]
    return t[:min(max(lo, 12), min(hi, len(t)))]


def _resume_lines(prompt):
    """从 S11 prompt 精确切出简历区（定界符：『完整简历』→『，可选的方向意向说明』/
    『，可选的目标 JD 原文』/『。请执行』），再取其中「- 」战绩条 + 「·」头行——
    评分卡维度引文/segment 引文/证据链必须逐字命中简历原文（结构级硬闸；
    全 prompt 行启发式会误抽指令行，且简历尾行与后续模板文本粘连）。"""
    p = prompt or ""
    # v9.14：S11 v3 模板用「【材料清单 manifest】」承载简历（值形如 "resume:\n<简历原文>"），
    # 旧版「完整简历」定界符已不存在——两种形态都切，切不到再兜底。
    for head, stops in (
        ("【材料清单 manifest】", ("【方向画像】", "【主方向】", "【岗位 JD", "请执行")),
        ("完整简历", ("，可选的方向意向说明", "，可选的目标 JD 原文", "。请执行")),
    ):
        i = p.find(head)
        if i < 0:
            continue
        seg = p[i + len(head):]
        for stop in stops:
            j = seg.find(stop)
            if j >= 0:
                seg = seg[:j]
        seg = seg.replace("resume:\n", "", 1)  # 去掉 manifest 键，只留简历原文
        lines = [l.strip() for l in seg.split("\n") if l.strip()]
        bullets = [l for l in lines if re.match(r"^- \S.{8,}", l)]
        headers = [l for l in lines if re.match(r"^[^\n]{2,16} · [^\n]{2,20} · \d+ 年经验$", l)]
        out = bullets + headers
        if out:
            return out
    # 兜底：S16 等其他形态
    m = re.search(r"【简历原文（用户粘贴的文本）】\n(.{20,400})", p, re.S)
    if m:
        lines = [l.strip() for l in m.group(1).split("\n") if l.strip()]
        bullets = [l for l in lines if re.match(r"^- \S.{8,}", l)]
        if bullets:
            return bullets
    return ZS_LINES


# ───────────────────────── S11 深挖体检（走查口径增强版） ─────────────────────────
def _distribute(total, n=5, lo=10, hi=20):
    """维度分整数分配：和恰等于 total（对账硬闸：维度分之和==总分）。"""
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


def s11_payload(prompt=""):
    RL = _resume_lines(prompt)
    Q = lambda i: RL[i % len(RL)]
    # 重验（v3.11 FR-D prior 块真历史在场——非占位）→ 确定性提分（只增不改语义）
    # reverify 的 S11 调用不注入 prior 变量 → 模板占位符 ${prior} 原样残留（装配只替换在场变量）
    # v9.14：S11 v3 变量名是 prior_scores（旧版 prior）——两种都认，重验才走提分分支
    reverify = ("${prior}" in (prompt or "")) or ("${prior_scores}" in (prompt or ""))
    tot_r, tot_a, pct = (89, 90, 72) if reverify else (84, 86, 60)
    rd = _distribute(tot_r); ad = _distribute(tot_a)
    # 头行进指纹：变体简历（5年/6年）才能区分（v4.0 D7 同指纹复用闸）
    hdr = next((l for l in RL if re.match(r"^[^\n]{2,16} · [^\n]{2,20} · \d+ 年经验$", l)), RL[0] if RL else "")
    dims = lambda scores, names: [{"name": n, "max": 20, "score": s,
                                    "items": [{"quote": Q(i), "type": "strength",
                                               "reason": "带技术栈与量化结果", "points": s}]}
                                   for i, (n, s) in enumerate(zip(names, scores))]
    directions = []
    titles = ["资深后端工程师（交易链路）", "后端架构师（中间件方向）", "基础平台工程师",
              "SaaS 研发工程师（ToB）", "数据平台工程师"]
    for i, t in enumerate(titles):
        directions.append({
            "title": t, "why": "订单/库存高并发经验可直接迁移", "pool_position": "供需比 1:2.4",
            "gaps": ["Kafka 生产级调优证据"], "underrated": "重构驱动者角色",
            "dimension_scores": {"skill_transfer": 80, "market_demand": 78, "entry_ease": 76,
                                 "growth_ceiling": 82, "salary_fit": 79},
            "evidence": [{"quote": Q(i), "source": "简历", "supports": "skill_transfer"}],
            "salary_estimate": {"entry": "25-35K/月", "median": "35-45K/月", "note": "一线口径"},
            "expected_score_range": [82, 88], "job_keywords": ["后端工程师 Java"],
        })
    return {
        "fingerprint": {"skills": [Q(0)[:14]], "achievements": [Q(1)[:16] if len(RL) > 1 else Q(0)[:16]],
                        "experience": [hdr[:18]]},
        "scores": {"resume": tot_r, "ability": tot_a},
        # R12 评分依据卡：维度名必须与 score.ResumeDimNames / AbilityDimNames 精确一致（v9.14 对齐）
        "score_cards": {"resume": {"total": tot_r, "dimensions": dims(rd, ["方向匹配", "成果证据", "叙事力度", "结构与首屏", "关键词实证"])},
                        "ability": {"total": tot_a, "dimensions": dims(ad, ["技能实证", "项目深度", "成果规模", "职责跨度", "成长轨迹"])}},
        "segments": [
            {"quote": Q(0), "verdict": "说得好", "issues": [],
             "suggestion": "补写：可用率与峰值 QPS 口径", "question": "峰值 QPS 多少？",
             "suggestion_class": "safe", "default_action": "adopted"},
            {"quote": Q(1), "verdict": "说得好", "issues": [],
             "suggestion": "补写：重构后准确率与资损变化", "question": "重构收益口径？",
             "suggestion_class": "safe", "default_action": "adopted"},
            {"quote": Q(2), "verdict": "说得好", "issues": [], "suggestion": "补写：业务量级",
             "question": "GMV 多少？", "suggestion_class": "safe", "default_action": "adopted"},
            {"quote": Q(0), "verdict": "真缺", "issues": ["无数据口径"],
             "suggestion": "补齐：给出对比数据", "question": "维护期故障率？",
             "suggestion_class": "gap", "default_action": "none"},
        ],
        "benchmark": [],   # 空 → 确定性硬缺口清单为空（无对账压力——自检聚焦管线连通）
        "position": {"percentile": pct, "wording": "你在池子上沿" if reverify else "你在池子中段", "pool": "后端工程池"},
        "directions": directions,
        "underrated_things": ["重构驱动者角色", "跨部门协作证据", "百万级日订单规模叙事"],
        "gap_items": [
            {"title": f"高并发量化叙事 {i}", "desc": "补实例与口径", "priority": "high",
             "confidence_gain": 3, "reconciliation": "benchmark gap"} for i in range(1, 7)
        ],
        "resume_a": {"sections": [
            {"title": "核心战绩", "items": ["负责订单系统：日均 100 万单，可用率 99.99%",
                                            "参与库存服务重构：资损率下降 90%",
                                            "主导促销活动技术保障：零故障上线",
                                            "沉淀订单域文档与新人培训体系"]},
            {"title": "技术栈", "items": ["Java / Spring 全家桶：5 年生产实践",
                                          "MySQL 调优：慢 SQL 治理 200+ 条",
                                          "Redis 缓存架构：命中率 98%",
                                          "消息队列：异步削峰落地"]}],
            "full_text": "张三 · 后端工程师（交易链路）。核心战绩：负责订单系统日均 100 万单可用率 99.99%；库存重构资损率下降 90%；大促保障零故障上线。"},
        "resume_b": {"sections": [{"title": "架构战绩", "items": ["库存服务重构主导者",
                                                                 "订单链路稳定性负责人"]}],
                     "unlock_note": "B 版=转向定制：保留核心资产按新叙事线重排——解锁后可见完整重构版与「接得住」的论证链（Pro 两版同交付）"},
        "job_keywords": ["后端工程师 Java"],
        "version_compare": [
            {"bullet": "第一屏定位", "a": "交易链路后端工程师（量化口径前置）", "b": "基础平台工程师（稳定性叙事前置）"},
            {"bullet": "核心战绩段", "a": "订单 100 万单/日 + 可用率 99.99%", "b": "库存重构资损 -90% + 培训体系"},
        ],
        "first_batch_questions": [
            "讲讲订单系统最棘手的一次线上故障",
            "库存重构的方案取舍：为什么不用分布式锁？",
            "日均 100 万单的容量规划怎么做？",
            "促销活动的大促保障方案？",
            "Redis 缓存一致性怎么保证？",
        ],
    }


# ───────────────────────── S30 圆桌评审（动态引文版） ─────────────────────────
def s30_payload(prompt):
    segs = _seg_texts(prompt) or [(f"other_p{i+1}", t) for i, t in enumerate(ZS_LINES)]
    tpl = {"pattern": "主导【模块】的【优化】，将【指标】从【起点】优化至【终点】（【周期】），影响【业务结果】",
           "slots_hint": ["模块", "指标", "起点值", "终点值", "周期", "业务结果"],
           "example_filled": "主导订单链路重构，将 P99 从 1.2s 降至 180ms（6 周），支撑大促零超时"}

    def op(i, role, typ, dim, seg_idx, impact):
        sid, text = segs[seg_idx % len(segs)]
        q = _quote_of(text)
        return {"id": f"op_{i:04d}", "seq": (i % 8) + 1, "role": role, "type": typ, "dimension": dim,
                "content": f"检查意见{i}：你写了「{q}」。影响：我无法判断量级。出口：按模板补上数字。",
                "evidence_quote": q, "resume_line_ref": sid, "industry_band": "中位",
                "impact": impact, "template": tpl if typ == "disadvantage" else None}

    rr = {
        "ai_screen": {"dimension_scores": {"D1": 62}, "opinions": [
            op(1, "ai_screen", "disadvantage", "D1", 1, "high"),
            op(2, "ai_screen", "advantage", "D1", 3, "low")]},
        "hr": {"dimension_scores": {"D2": 58, "D3": 71}, "opinions": [
            op(3, "hr", "disadvantage", "D2", 1, "high"),
            op(4, "hr", "advantage", "D3", 2, "mid"),
            op(5, "hr", "disadvantage", "D3", 3, "low")]},
        "junior_interviewer": {"dimension_scores": {"D4": 55, "D5": 60, "D6": 48}, "opinions": [
            op(6, "junior_interviewer", "disadvantage", "D4", 1, "high"),
            op(7, "junior_interviewer", "disadvantage", "D5", 2, "mid"),
            op(8, "junior_interviewer", "advantage", "D6", 3, "mid"),
            op(9, "junior_interviewer", "disadvantage", "D6", 0, "low")]},
        "hiring_manager": {"dimension_scores": {"D4": 52, "D6": 50, "D7": 66, "D8": 44}, "opinions": [
            op(10, "hiring_manager", "disadvantage", "D8", 1, "high"),
            op(11, "hiring_manager", "disadvantage", "D4", 2, "mid"),
            op(12, "hiring_manager", "disadvantage", "D7", 3, "mid"),
            op(13, "hiring_manager", "advantage", "D6", 0, "low")]},
        "executive": {"dimension_scores": {"D1": 60, "D2": 56, "D3": 69, "D4": 53, "D5": 58,
                                           "D6": 49, "D7": 64, "D8": 45},
                      "opinions": [op(14, "executive", "disadvantage", "D4", 1, "high"),
                                   op(15, "executive", "advantage", "D7", 2, "mid"),
                                   op(16, "executive", "disadvantage", "D8", 3, "mid")],
                      "closing_statement": "素材扎实但量化口径不足是全场共识，修好 D4 档位会明显上移。"},
    }
    return {
        "role_reviews": rr,
        "industry_bands": {d: {"band": "中位", "range": [58, 67]} for d in
                           ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"]},
        "headline": "圆桌结论：量化口径是最大杠杆，补数字即涨分。",
    }


def s31_payload(user_prompt):
    secs = []
    for m in re.finditer(r'\{"id": "([^"]+)", "text": "([^"]*)"', user_prompt or ""):
        secs.append({"section_id": m.group(1), "polished_text": m.group(2) + "（已整理）",
                     "changes": [{"type": "format", "before": m.group(2)[:12],
                                  "after": (m.group(2) + "（已整理）")[:12], "reason": "统一了表述格式"}]})
    if not secs:
        secs = [{"section_id": "other_p2", "polished_text": "整理后的段落", "changes": [
            {"type": "verb", "before": "负责", "after": "主导", "reason": "动词换强：负责→主导"}]}]
    return {"polished": secs}


def s32_payload():
    tpl = {"pattern": "按【方向】补【指标】", "slots_hint": ["方向", "指标"], "example_filled": "示例"}
    return {
        "direction_weights": {"D1": 1.0, "D2": 0.8, "D3": 1.2, "D4": 1.0, "D5": 2.0,
                              "D6": 1.0, "D7": 0.8, "D8": 1.2},
        "weight_rationale": "技术专家方向：D5×2.0（技能实证最重）",
        "dimension_scores": {"D1": 60, "D2": 55, "D3": 66, "D4": 50, "D5": 64, "D6": 47, "D7": 60, "D8": 42},
        "industry_bands": {d: {"band": "中位", "range": [58, 67]} for d in ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"]},
        "delta_opinions": [
            {"id": "dop_0001", "seq": 1, "role": "junior_interviewer", "type": "disadvantage", "dimension": "D5",
             "content": "方向意见1：在专家方向这条更重要。", "evidence_quote": ZS_LINES[2][:16],
             "resume_line_ref": "other_p3", "industry_band": "中位", "impact": "high",
             "relation": "stronger", "vs_main": "在专家方向，这条比原来更重要", "template": tpl}],
        "top_focus": ["D5", "D8"],
    }


def s27_payload(user_prompt):
    confirmed = []
    m = re.search(r"## 必须织入简历 1 的确认补写（R7 对账清单）\n((?:- .*\n)+)", user_prompt or "")
    if m:
        for line in m.group(1).strip().splitlines():
            parts = line[2:].split("：", 1)
            if len(parts) == 2 and parts[1].strip():
                confirmed.append(parts[1].strip())
    woven = "；".join(confirmed) if confirmed else "自检兑底正文"
    return {
        "resume_1": {"sections": [{"title": "核心战绩", "items": [woven[:40]]}],
                     "full_text": "张三 · 后端工程师。" + woven, "positioning": "交易链路后端专家",
                     "change_log": [{"segment_id": "seg-1", "before": "负责订单系统",
                                     "after": woven[:24], "reason": "你确认的补写（动词就高+量化）"}]},
        "resume_2": {"sections": [{"title": "转向战绩", "items": ["交易链路稳定性"]}],
                     "full_text": "张三 · 基础平台工程师。" + woven, "positioning": "转向定制版",
                     "change_log": [{"segment_id": "seg-2", "before": "参与库存重构",
                                     "after": "库存链路重构主导", "reason": "目标不同：转向叙事线前置"}],
                     "rebuild_thesis": "保留核心资产；按平台工程叙事线重排；删噪声。"},
        "coverage_1": {"woven_keywords": ["交易链路"], "missing": []},
        "coverage_2": {"woven_keywords": ["库存重构"], "missing": [{"keyword": "Kafka 生产调优", "note": "素材无证据，不硬写"}]},
        "structure_2": {"checks": [True, True, True, True, True], "notes": []},
        "focus_2": {"related_ratio": 0.92, "removed_note": "删除纯协作描述段"},
        "defense_card": [{"claim": "库存重构", "question": "怎么改的？", "answer_skeleton": "结论→证据→数字", "risk": "green"}],
    }


# ───────────────────────── S12 JD 解码（Fire2 全结构） ─────────────────────────
def s12_payload():
    grades = []
    for i in range(1, 15):
        grades.append({"item": f"JD 条目 {i}", "grade": ["green", "gray", "gold", "red"][i % 4],
                       "note": "条目分级备注"})
    return {
        "jd_decode": {
            "surface": ["熟悉 Java Spring MySQL Redis Kafka", "3-5 年经验，有高并发系统经验"],
            "real": [{"jd_says": "熟悉 Kafka", "actually_wants": "生产级消息可靠性调优经验", "why": "大促削峰刚需"},
                     {"jd_says": "良好的沟通能力", "actually_wants": "跨部门推进并留下结果证据", "why": "协作密集团队"}],
            "latent": ["团队在还技术债，重构能力比堆功能更值钱"],
        },
        "item_grades": grades,
        "pain_card": {"why_hiring": "订单链路扩容补人", "team_context": "8 人后端组，2 条业务线"},
        "coverage_map": [{"area": "语言与框架", "status": "green", "detail": "Java/Spring 全覆盖"},
                         {"area": "中间件", "status": "yellow", "detail": "Kafka 证据薄"},
                         {"area": "云原生", "status": "red", "detail": "Docker/K8s 未提及"}],
        "prediction_list": [
            {"question": "订单超卖怎么防？", "probability": "高", "struck": False},
            {"question": "Kafka 消息丢失怎么兜底？", "probability": "高", "struck": False},
            {"question": "叙述一段Docker部署经历", "probability": "中", "struck": True},
        ],
        "market_calibration": {"pool": "高级后端池", "vs_pool": [
            {"dim": "系统设计", "you": "中上", "pool_top25": "上"}]},
        "campaign_material": {
            "interviewer_profile": "8 年后端背景、重数据口径的面试官，先问故障再问方案",
            "calendar_14d": [f"第 {d} 天：{'复盘一次线上故障（STAR）' if d % 3 == 0 else '补一条量化口径'}" for d in range(1, 15)],
            "negotiation": "以日均 100 万单与资损下降为锚，先谈范围再谈职级",
            "counter_asks": ["团队故障复盘文化如何", "重构方案的决策链路", "on-call 轮值机制",
                              "新人上手周期多长", "技术债务偿还节奏", "代码评审文化",
                              "季度 OKR 怎么定", "跨团队协作方式", "数据口径谁说了算",
                              "晋升评审标准", "远程办公政策", "加班真实情况"],
        },
    }


# ───────────────────────── S22 分轮评估（动态答案引文 + 弱答案追问） ─────────────────────────
def s22_payload(prompt):
    pairs = re.findall(r'qid=(\w+)[^\n]*\n问：[^\n]*\n答：([^\n]+)', prompt)
    if not pairs:
        pairs = [("q1", "掉单率从千分之三压到万分之五，AB 实验两周样本每周 20 万")]
    items = []
    weak_qid, weak_ans = None, None
    for i, (qid, ans) in enumerate(pairs):
        ans = ans.strip()
        ev = ans[:min(24, max(8, len(ans)))]
        weak = len(ans) < 20          # 弱答案（如「带团队就是开会。」）→ 触发追问
        if weak and weak_qid is None:
            weak_qid, weak_ans = qid, ans
        items.append({"qid": qid, "score": 4.0 if weak else 8.0 - (i % 3),
                      "comment": "笼统缺数字与结构" if weak else "有量化有结构，STAR 完整度中上",
                      "tier": "poor" if weak else ["good", "fair", "good"][i % 3],
                      "evidence_quote": ev, "why_not_next": "再补一个失败分支的应对就完整了"})
    if weak_qid and pairs:            # 弱答案 → 追问（引用原话——walkthrough 断言口径）
        return {"items": items, "weakest_qid": weak_qid, "followup": True,
                "followup_question": f"你说「{weak_ans}」——展开讲讲：具体带几个人、做了什么、结果如何？",
                "reason": "分轮评估完成（假网关确定性口径）"}
    return {"items": items, "weakest_qid": pairs[-1][0], "followup": False,
            "followup_question": "", "reason": "分轮评估完成（假网关确定性口径）"}


# ───────────────────────── S14 出题 / S16 简历诊断 / S26 投递去向 ─────────────────────────
S14_QUESTIONS = [
    {"qid": f"q{i}", "kind": "standard", "question": q, "intent": it, "test_points": ["JD 对齐"], "source": "bank"}
    for i, (q, it) in enumerate([
        ("讲讲你最相关的项目经历", "破冰"), ("订单系统怎么保证不超卖？", "技术深度"),
        ("库存重构的方案取舍？", "架构判断"), ("大促保障怎么做容量规划？", "量化口径"),
        ("和产品协作冲突怎么处理？", "协作"), ("Redis 缓存一致性怎么保证？", "基础扎实"),
    ], 1)
]


def s16_payload(prompt):
    m = re.search(r'【简历原文（用户粘贴的文本）】\n(.{20,400})', prompt, re.S)
    ev = (m.group(1).strip()[:28] if m else "负责电商看板 日活40万提到300万")
    return {"total_score": 72,
            "sub_scores": {"completeness": 70, "evidence": 68, "targeting": 74, "expression": 75, "formatting": 73},
            "issues": [
                {"issue": "量化口径不完整", "evidence": ev, "advice": "统一「动作+数字+周期」三件套", "severity": "major"},
                {"issue": "技术栈深度证据薄", "evidence": ev, "advice": "补一条调优类战绩", "severity": "major"},
                {"issue": "段落重点前置不足", "evidence": ev, "advice": "每段第一句放结论", "severity": "minor"}],
            "direction_advice": "当前最适合投数据平台/BI 工程方向；最该补的是管道层性能口径。",
            "potential_score": 84}


def s25_payload():
    return {"events": [
        {"company": "示例科技", "direction": "后端", "kind": "hiring", "number_label": "200+",
         "note": "交易链路扩招", "summary": "示例科技后端扩招 200+，高并发经验优先",
         "source_name": "示例信源", "source_url": "https://example.com/jobs",
         "action_hint": "本对口：带高并发量化战绩投递", "relevance": "方向对口", "at": "2026-11-05"},
        {"company": "示例金融", "direction": "数据", "kind": "layoff", "number_label": "约 60",
         "note": "风控条线收缩", "summary": "示例金融风控条线收缩约 60 人",
         "source_name": "示例信源", "source_url": "https://example.com/news",
         "action_hint": "避开该条线，风控技能可迁移互金", "relevance": "注意风险", "at": "2026-11-05"},
    ]}


def s26_payload():
    orgs = [{"name": f"示例单位 {i}", "city": ["北京", "上海", "杭州", "深圳"][i % 4],
             "type": "事业单位", "fit": "背景对口", "channel": "官网「人才招聘」栏",
             "note": "每年 3-4 月与 10-11 月两轮集中招聘"} for i in range(1, 21)]
    return {"headline": "后端背景 → 平台工程机会窗口正开",
            "summary": "按高并发经验与中间件深度匹配；编制内外渠道并行，节奏以各单位实际招录周期为准。",
            "orgs": orgs}


# ───────────────────────── SSE 分发 ─────────────────────────
class GW(BaseHTTPRequestHandler):
    def log_message(self, *a): pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        try:
            body = json.loads(self.rfile.read(n) or b"{}")
        except Exception:
            body = {}
        usr = ""
        for m in body.get("messages", []):
            if m.get("role") == "user":
                usr += m.get("content", "")
        prompt = " ".join(m.get("content", "") for m in body.get("messages", []))

        if "投递预演" in prompt:                       # v4.2 D13 S33（AI 初筛官 solo 对照）
            payload = s33_payload(prompt)
        elif "圆桌评审" in prompt:                       # v4.0 S30
            payload = s30_payload(prompt)
        elif "轻量润色" in prompt:                     # v4.0 S31
            payload = s31_payload(usr)
        elif "方向重评" in prompt:                     # v4.0 S32
            payload = s32_payload()
        elif "深挖体检" in prompt or "简历体检师" in prompt or "五位评审" in prompt:  # S11（深挖 + reverify 复用；v3 实文无「深挖体检」字样，v9.14 补标记）
            payload = s11_payload(prompt)
        elif "JD 解码" in prompt:                      # S12 第二火
            payload = s12_payload()
        elif "1+1" in prompt and ("facts" in prompt or "事实库" in prompt):   # S27
            payload = s27_payload(usr)
        elif "分轮评估" in prompt:                     # S22 面试评估
            payload = s22_payload(prompt)
        elif "出题" in prompt or "题本" in prompt or "test_points" in prompt.lower():  # S14 出题
            payload = {"questions": S14_QUESTIONS}
        elif "简历诊断" in prompt:                     # S16 资产工坊
            payload = s16_payload(prompt)
        elif "投递去向" in prompt or "招聘情报" in prompt:   # S26 作战包调研
            payload = s26_payload()
        elif "行业动态摘编" in prompt or "摘编引擎" in prompt:   # S25 行业 AI 日更
            payload = s25_payload()
        else:
            payload = {"echo": usr[:80]}

        text = json.dumps(payload, ensure_ascii=False)
        usage = _cache_usage(prompt, max(8, len(text) // 4))
        chunks = [text[i:i + 160] for i in range(0, len(text), 160)]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.end_headers()
        for c in chunks:
            self.wfile.write(b'data: ' + json.dumps(
                {"choices": [{"delta": {"content": c}}]}).encode() + b"\n\n")
            self.wfile.flush()
        self.wfile.write(b'data: ' + json.dumps(
            {"choices": [{"delta": {}, "finish_reason": "stop"}], "usage": usage}).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()


# ───────────────────────── v4.2 S33 投递预演（动态引文版） ─────────────────────────
def s33_payload(prompt):
    """S33 输入是纯文本 ${resume_text}（非 S30 的 JSON struct）——直接切区取行，
    引文逐字命中 used_text（R8 服务端先行比对）。"""
    resume = ""
    i = prompt.find("用户最新修订稿）")
    if i >= 0:
        seg = prompt[i + len("用户最新修订稿"):]
        j = seg.find("目标岗位 JD 原文")
        if j >= 0:
            seg = seg[:j]
        resume = seg
    lines = [l.strip().lstrip("- ").strip() for l in resume.split("\n") if l.strip()]
    if not lines:
        lines = [t.strip() for t in ZS_LINES if t.strip()]

    def q(idx):
        t = lines[idx % len(lines)]
        return t[:min(max(10, 12), min(26, len(t)))]

    q1 = q(1)
    q2 = q(2)
    return {
        "jd_requirements": [
            {"term": "Python", "class": "hard", "jd_evidence": "精通 Python 及常用框架"},
            {"term": "SQL", "class": "core", "jd_evidence": "熟悉 SQL 与数据建模"},
            {"term": "英语流利", "class": "plus", "jd_evidence": "英语可作为工作语言"},
        ],
        "matches": [
            {"term": "Python", "evidence_quote": q1, "strength": "strong"},
            {"term": "SQL", "evidence_quote": q2, "strength": "weak"},
        ],
        "missing": [{"term": "英语流利", "severity": "low", "ever_did": False,
                      "fix_hint": "把英语等级写进技能区一行"}],
        "redundant": [{"term": "羽毛球", "note": "JD 未要求，简历浓墨——聚焦提示"}],
        "parse_check": {"date_format": "ok", "contact": "warn", "structure": "ok",
                        "notes": ["联系方式建议集中在页首"]},
        "verdict_comment": "关键词 2/3 命中：Python 有项目数字能过眼；SQL 提了但浅是清单级；英语没写，别让它猜。",
    }


if __name__ == "__main__":
    srv = ThreadingHTTPServer(("127.0.0.1", PORT), GW)
    print(f"fake-llm-gateway listening on 127.0.0.1:{PORT}", flush=True)
    srv.serve_forever()
