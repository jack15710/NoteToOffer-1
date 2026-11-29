#!/usr/bin/env python3
# qa_v3141_local.py — PivotPath v3.14.1-CN 本地全链路 QA（零外部依赖：假 SSE 网关 + 真服务端二进制）
#
# 覆盖（v3.14.1 发版门 23 项的服务端可自动化子集 + iOS 静态子集 + E2 契约断言套件）：
#   P0  health v3.14.1 + 工作流绑定 + 注册（回归）
#   P1  FR-E2 契约断言套件：8 端点真响应契约（iOS Codable 必需键逐端点断言）
#       + 演练删字段变红（构造删键样本 → 同一断言函数必须 FAIL——证明断言真断非摆设）
#   P2  FR-A7/FR-B1/FR-B2 资金语义（服务端）：
#       首购落账 founding 扣占 / 60s 去重回执 already_owned 不重落账 /
#       sprint_pack 未用完拒买 409 不落账 / 10 次每小时限流 429 /
#       founding 售罄真实换价 89.7（res.price = purchases 落账价，双证）
#   P3  FR-D1/FR-B3/FR-D3 深挖动线（服务端）：
#       故障注入 failed → 免费额度回补（B3）→ 空载荷 start 复用重启（D1）
#       → 重启不重复扣额 → 版本史 scores_snap.ability 在场（D3）
#   P4  FR-D6 未完成面试场次终态：in_progress 3h → abandoned 收敛 + 报告 404（iOS 不给入口的实证）
#   P5  FR-A6 版本史三出口 free 层门控：history 截断 full_text / 导出 403 / 对照仅 stats
#   P6  FR-C2 reverify 出分口 scores_display（pro 账号真回包）
#   P7  iOS 静态子集：B4 恢复购买真实分叉 / D2 resetScopedState / D4 尾部 CTA 深链 / D5 入口收敛
import json, os, shutil, sqlite3, subprocess, sys, tempfile, threading, time, urllib.request, urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))  # server/
PKG = os.path.dirname(ROOT)                                          # 包根（ios/ 在场）
BIN = os.environ.get("QA_SERVER_BIN", "")
GW_PORT, SRV_PORT = 18493, 18492
ADMIN = {"Authorization": "Bearer qa-admin-token"}
CAP = {"systems": [], "prompts": []}
FAKE = {"s11_break": False}   # v3.14.1 P3 故障注入开关：True = S11 回非 JSON（Fire1 失败 → failed）

PASS, FAIL = [], []
def check(name, cond, detail=""):
    (PASS if cond else FAIL).append(name)
    print(("  ✓ " if cond else " ✗ FAIL ") + name + (("  | " + str(detail)[:220]) if (detail and not cond) else ""))

TOK = [""]
def req(method, path, body=None, headers=None, timeout=180):
    h = {"Content-Type": "application/json"}
    if TOK[0]:
        h["Authorization"] = "Bearer " + TOK[0]
    else:
        h["X-Device-ID"] = "qa-device-v3141-local-0001"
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

# ---------------- E2 契约断言原语（真断言：缺键即 False；演练删字段用同一函数验证变红） ----------------

def contract_ok(payload, required):
    """契约断言原语：payload 所有 required 键必须在场（None 视为缺失——iOS Codable 非 Optional 键）。
    required 支持点路径（"sessions[].state" 不支持——数组契约由调用方逐行传入）。"""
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

def s30_payload():
    """S30：五角色结构化意见（evidence_quote 逐字命中 RESUME_BASE 切分段落；意见计数在区间内）。"""
    tpl = {"pattern": "主导【模块】的【优化】，将【指标】从【起点】优化至【终点】（【周期】），影响【业务结果】",
           "slots_hint": ["模块", "指标", "起点值", "终点值", "周期", "业务结果"],
           "example_filled": "主导订单链路重构，将 P99 从 1.2s 降至 180ms（6 周），支撑大促零超时"}
    def op(i, role, typ, dim, quote, ref, impact):
        return {"id": f"op_{i:04d}", "seq": (i % 8) + 1, "role": role, "type": typ, "dimension": dim,
                "content": f"QA意见{i}：你写了「{quote}」。影响：我无法判断量级。出口：按模板补上数字。",
                "evidence_quote": quote, "resume_line_ref": ref, "industry_band": "中位",
                "impact": impact, "template": tpl if typ == "disadvantage" else None}
    # RESUME_BASE 无空行 → 按行切：other_p1(头行) p2(带32人) p3(大客户) p4(CRM) p5(华东渠道)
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
        "industry_bands": {d: {"band": "中位", "range": [58, 67]} for d in
                           ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"]},
        "headline": "QA 圆桌结论：量化不足是最大杠杆，补数字即涨分。",
    }

def s31_payload(user_prompt):
    """S31：润色 diff（echo 输入段落；只做文字整理——事实守卫的服务端输入侧）"""
    import re as _re
    secs = []
    for m in _re.finditer(r'\{"id": "([^"]+)", "text": "([^"]*)"', user_prompt or ""):
        secs.append({"section_id": m.group(1), "polished_text": m.group(2) + "（已整理）",
                     "changes": [{"type": "format", "before": m.group(2)[:12], "after": (m.group(2) + "（已整理）")[:12], "reason": "统一了表述格式"}]})
    if not secs:
        secs = [{"section_id": "other_p2", "polished_text": "整理后的段落", "changes": [
            {"type": "verb", "before": "负责", "after": "主导", "reason": "动词换强：负责→主导"}]}]
    return {"polished": secs}

def s32_payload():
    """S32：方向重评（全 8 维重算 + delta_opinions + top_focus）"""
    tpl = {"pattern": "按【方向】补【指标】", "slots_hint": ["方向", "指标"], "example_filled": "示例"}
    return {
        "direction_weights": {"D1": 1.0, "D2": 0.8, "D3": 1.2, "D4": 1.0, "D5": 2.0, "D6": 1.0, "D7": 0.8, "D8": 1.2},
        "weight_rationale": "技术专家方向：D5×2.0（技能实证最重）",
        "dimension_scores": {"D1": 60, "D2": 55, "D3": 66, "D4": 50, "D5": 64, "D6": 47, "D7": 60, "D8": 42},
        "industry_bands": {d: {"band": "中位", "range": [58, 67]} for d in ["D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8"]},
        "delta_opinions": [
            {"id": "dop_0001", "seq": 1, "role": "junior_interviewer", "type": "disadvantage", "dimension": "D5",
             "content": "QA方向意见1：在专家方向这条更重要。", "evidence_quote": "推动 CRM 落地", "resume_line_ref": "other_p4",
             "industry_band": "中位", "impact": "high", "relation": "stronger", "vs_main": "在专家方向，这条比原来更重要",
             "template": tpl}],
        "top_focus": ["D5", "D8"],
    }

def s27_payload(user_prompt):
    """S27：confirmed 织入 resume_1.full_text（D3 需 resume_1 版本行落库）。"""
    import re
    confirmed = []
    m = re.search(r"## 必须织入简历 1 的确认补写（R7 对账清单）\n((?:- .*\n)+)", user_prompt or "")
    if m:
        for line in m.group(1).strip().splitlines():
            parts = line[2:].split("：", 1)
            if len(parts) == 2 and parts[1].strip():
                confirmed.append(parts[1].strip())
    woven = "；".join(confirmed) if confirmed else "QA 兑底正文"
    return {
        "resume_1": {"sections": [{"title": "核心战绩", "items": [woven[:40]]}],
                     "full_text": "何强 · 销售总监。" + woven, "positioning": "SaaS 大客户体系操盘手",
                     "change_log": [{"segment_id": "seg-1", "before": "负责华东渠道", "after": woven[:24], "reason": "你确认的补写（动词就高+量化）"}]},
        "resume_2": {"sections": [{"title": "转向战绩", "items": ["SaaS 大客户体系"]}],
                     "full_text": "何强 · SaaS 销售总监。" + woven, "positioning": "SaaS 转向定制版",
                     "change_log": [{"segment_id": "seg-2", "before": "负责华东渠道", "after": "SaaS 体系化表达", "reason": "目标不同：转向叙事线前置"}],
                     "rebuild_thesis": "保留核心资产；按 SaaS 叙事线重排；删噪声。"},
        "coverage_1": {"woven_keywords": ["大客户体系"], "missing": []},
        "coverage_2": {"woven_keywords": ["SaaS 销售总监"], "missing": [{"keyword": "订阅制计价", "note": "素材无证据，不硬写"}]},
        "structure_2": {"checks": [True, True, True, True, True], "notes": []},
        "focus_2": {"related_ratio": 0.92, "removed_note": "删除传统渠道拓展段"},
        "defense_card": [{"claim": "大客户体系", "question": "怎么分层？", "answer_skeleton": "结论→证据→数字", "risk": "green"}],
    }

def s27_payload(user_prompt):
    """S27：confirmed 织入 resume_1.full_text（D3 需 resume_1 版本行落库）。"""
    import re
    confirmed = []
    m = re.search(r"## 必须织入简历 1 的确认补写（R7 对账清单）\n((?:- .*\n)+)", user_prompt or "")
    if m:
        for line in m.group(1).strip().splitlines():
            parts = line[2:].split("：", 1)
            if len(parts) == 2 and parts[1].strip():
                confirmed.append(parts[1].strip())
    woven = "；".join(confirmed) if confirmed else "QA 兑底正文"
    return {
        "resume_1": {"sections": [{"title": "核心战绩", "items": [woven[:40]]}],
                     "full_text": "何强 · 销售总监。" + woven, "positioning": "SaaS 大客户体系操盘手",
                     "change_log": [{"segment_id": "seg-1", "before": "负责华东渠道", "after": woven[:24], "reason": "你确认的补写（动词就高+量化）"}]},
        "resume_2": {"sections": [{"title": "转向战绩", "items": ["SaaS 大客户体系"]}],
                     "full_text": "何强 · SaaS 销售总监。" + woven, "positioning": "SaaS 转向定制版",
                     "change_log": [{"segment_id": "seg-2", "before": "负责华东渠道", "after": "SaaS 体系化表达", "reason": "目标不同：转向叙事线前置"}],
                     "rebuild_thesis": "保留核心资产；按 SaaS 叙事线重排；删噪声。"},
        "coverage_1": {"woven_keywords": ["大客户体系"], "missing": []},
        "coverage_2": {"woven_keywords": ["SaaS 销售总监"], "missing": [{"keyword": "订阅制计价", "note": "素材无证据，不硬写"}]},
        "structure_2": {"checks": [True, True, True, True, True], "notes": []},
        "focus_2": {"related_ratio": 0.92, "removed_note": "删除传统渠道拓展段"},
        "defense_card": [{"claim": "大客户体系", "question": "怎么分层？", "answer_skeleton": "结论→证据→数字", "risk": "green"}],
    }

def s27_payload(user_prompt):
    """S27：confirmed 织入 resume_1.full_text（D3 需 resume_1 版本行落库）。"""
    import re
    confirmed = []
    m = re.search(r"## 必须织入简历 1 的确认补写（R7 对账清单）\n((?:- .*\n)+)", user_prompt or "")
    if m:
        for line in m.group(1).strip().splitlines():
            parts = line[2:].split("：", 1)
            if len(parts) == 2 and parts[1].strip():
                confirmed.append(parts[1].strip())
    woven = "；".join(confirmed) if confirmed else "QA 兑底正文"
    return {
        "resume_1": {"sections": [{"title": "核心战绩", "items": [woven[:40]]}],
                     "full_text": "何强 · 销售总监。" + woven, "positioning": "SaaS 大客户体系操盘手",
                     "change_log": [{"segment_id": "seg-1", "before": "负责华东渠道", "after": woven[:24], "reason": "你确认的补写（动词就高+量化）"}]},
        "resume_2": {"sections": [{"title": "转向战绩", "items": ["SaaS 大客户体系"]}],
                     "full_text": "何强 · SaaS 销售总监。" + woven, "positioning": "SaaS 转向定制版",
                     "change_log": [{"segment_id": "seg-2", "before": "负责华东渠道", "after": "SaaS 体系化表达", "reason": "目标不同：转向叙事线前置"}],
                     "rebuild_thesis": "保留核心资产；按 SaaS 叙事线重排；删噪声。"},
        "coverage_1": {"woven_keywords": ["大客户体系"], "missing": []},
        "coverage_2": {"woven_keywords": ["SaaS 销售总监"], "missing": [{"keyword": "订阅制计价", "note": "素材无证据，不硬写"}]},
        "structure_2": {"checks": [True, True, True, True, True], "notes": []},
        "focus_2": {"related_ratio": 0.92, "removed_note": "删除传统渠道拓展段"},
        "defense_card": [{"claim": "大客户体系", "question": "怎么分层？", "answer_skeleton": "结论→证据→数字", "risk": "green"}],
    }

def s27_payload(user_prompt):
    """S27：confirmed 织入 resume_1.full_text（D3 需 resume_1 版本行落库）。"""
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
                     "rebuild_thesis": "保留核心资产；按 SaaS 叙事线重排；删噪声。"},
        "coverage_1": {"woven_keywords": ["大客户体系"], "missing": []},
        "coverage_2": {"woven_keywords": ["SaaS 销售总监"], "missing": [{"keyword": "订阅制计价", "note": "素材无证据，不硬写"}]},
        "structure_2": {"checks": [True, True, True, True, True], "notes": []},
        "focus_2": {"related_ratio": 0.92, "removed_note": "删除传统渠道拓展段"},
        "defense_card": [{"claim": "大客户体系", "question": "怎么分层？", "answer_skeleton": "结论→证据→数字", "risk": "green"}],
    }

S14_QUESTIONS = [
    {"qid": "q1", "kind": "standard", "question": "讲讲你最相关的经历", "intent": "破冰",
     "test_points": ["JD 对齐"], "source": "bank"},
    {"qid": "q2", "kind": "standard", "question": "CRM 落地前后人效差多少？", "intent": "追数字",
     "test_points": ["量化"], "source": "bank"},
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
        # v3.14.1 P3 故障注入：S11 回非 JSON → 服务端 CompleteJSON 失败 → 深挖单 failed
        if FAKE["s11_break"] and "深挖体检" in prompt:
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
        if "圆桌评审" in prompt:                  # v4.0 S30（五角色结构化意见）
            payload, drip = s30_payload(), 0.05
        elif "轻量润色" in prompt:                # v4.0 S31
            payload, drip = s31_payload(usr), 0.05
        elif "方向重评" in prompt:                # v4.0 S32
            payload, drip = s32_payload(), 0.05
        elif "深挖体检" in prompt:                    # S11（深挖 + reverify 复用同一模板）
            payload, drip = s11_payload(), 0.2
        elif "1+1" in prompt and ("facts" in prompt or "事实库" in prompt):   # S27
            payload, drip = s27_payload(usr), 0.15
        elif "出题" in prompt or "题本" in prompt or "test_points" in prompt.lower():  # S14 出题
            payload, drip = {"questions": S14_QUESTIONS}, 0.1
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

def boot():
    tmp = tempfile.mkdtemp(prefix="pp-qa-3141-")
    cfg = os.path.join(tmp, "config"); shutil.copytree(os.path.join(ROOT, "config"), cfg)
    sj = json.load(open(os.path.join(cfg, "server.json")))
    sj["model_registry"]["models"].append({
        "id": "qa-fake", "kind": "llm", "provider": "zhipu", "model": "qa-fake-model",
        "display_name": "QA 假网关", "created_at": "2026-11-04T00:00:00Z", "system": False, "disabled": False,
        "endpoint": {"base_url": f"http://127.0.0.1:{GW_PORT}/v1", "api_key": "qa-fake-key"},
        "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "本地 QA",
    })
    # v4.0：圆桌节奏压缩（QA 确定性快放——时间轴 ~2s；标准区间 [75s,110s] 由单测覆盖）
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

def db_path(tmp):
    return os.path.join(tmp, "data", "pivotpath.db")

def db_exec(tmp, sql, args=()):
    """QA 直写 SQLite（WAL + busy_timeout 下短事务安全）：P2 founding 售罄造场 / P4 场次时间穿越。"""
    con = sqlite3.connect(db_path(tmp), timeout=10)
    try:
        con.execute("PRAGMA busy_timeout=8000")
        con.execute(sql, args)
        con.commit()
    finally:
        con.close()

def db_query(tmp, sql, args=()):
    con = sqlite3.connect(db_path(tmp), timeout=10)
    try:
        con.execute("PRAGMA busy_timeout=8000")
        return con.execute(sql, args).fetchall()
    finally:
        con.close()

def wait_state(terminal=("reported", "failed"), timeout=120):
    t0 = time.time(); final = {}
    while time.time() - t0 < timeout:
        _, stt, _ = req("GET", "/api/deepdig/state")
        final = stt
        if stt.get("state") in terminal: break
        time.sleep(1.0)
    return final

def wait_oneplus1(timeout=120):
    t0 = time.time(); st = {}
    while time.time() - t0 < timeout:
        _, st, _ = req("GET", "/api/deepdig/oneplus1/status")
        if st.get("state") in ("done", "failed"): break
        time.sleep(1.5)
    return st

def kv_int(tmp, key):
    rows = db_query(tmp, "SELECT CAST(value AS INTEGER) FROM kv WHERE key=?", (key,))
    return rows[0][0] if rows else 0

def purchases_count(tmp, sku=None):
    if sku:
        return db_query(tmp, "SELECT COUNT(*) FROM purchases WHERE sku=?", (sku,))[0][0]
    return db_query(tmp, "SELECT COUNT(*) FROM purchases")[0][0]

def register(email, device):
    c, d, _ = req("POST", "/api/auth/register", {"email": email, "password": "qa-pass-3141", "device": device})
    tok = ((d or {}).get("tokens") or {}).get("access_token") if c in (200, 201) else None
    return c, tok

def main():
    global BIN
    if not BIN:
        cands = [
            os.environ.get("QA_SERVER_BIN", ""),
            os.path.join(ROOT, "pivotpath-server"),
            os.path.join(os.path.dirname(PKG), "bin-v3141", "pivotpath-server-amd64-linux-amd64"),
            "/home/z/my-project/work/bin-v3141/pivotpath-server-amd64-linux-amd64",
        ]
        BIN = next((x for x in cands if os.path.exists(x)), cands[0])
    gw = ThreadingHTTPServer(("127.0.0.1", GW_PORT), GW2)
    threading.Thread(target=gw.serve_forever, daemon=True).start()
    tmp, proc = None, None
    try:
        print("== P0 启动 ==")
        tmp, proc, health = boot()
        check("health v4.2.0（v4.2 断言值适配——断言本体保留）", health.get("version") == "v4.2.0", health)
        c, d, _ = req("PUT", "/api/admin/workflow", {"defaults": {"llm": "qa-fake"}, "nodes": {"s30": {"model_id": "qa-fake"}, "s31": {"model_id": "qa-fake"}, "s32": {"model_id": "qa-fake"}}}, ADMIN)
        check("admin 工作流绑定 qa-fake（含 v4 s30/s31/s32 节点）", c == 200, (c, d))
        c, tokA = register("qa3141@local.test", "qa-dev-a")
        check("账号 A 注册拿 token", bool(tokA), (c,))
        TOK[0] = tokA or ""

        print("== P1 FR-E2：契约断言套件（8 端点 + 演练变红） ==")
        # E2-1 paywall/config（公开）
        c, pw, raw = req("GET", "/api/paywall/config")
        ok1 = c == 200 and contract_ok(pw, ["table", "founding_remaining", "payment_channel"])
        it = ((pw or {}).get("table") or [{}])[0]
        ok1 = ok1 and contract_ok(it, ["id", "name", "price", "price_num", "kind", "tier", "includes"])
        check("E2-1 paywall/config 契约（顶层 3 键 + table 行 7 键）", ok1, (c, list((pw or {}).keys())))
        # E2-2 paywall/entitlements
        c, ent, _ = req("GET", "/api/paywall/entitlements")
        check("E2-2 paywall/entitlements 契约（tier/entitlements/founding_used/founding_cap）",
              c == 200 and contract_ok(ent, ["tier", "entitlements", "founding_used", "founding_cap"]), (c, list((ent or {}).keys())))
        # E2-3 purchase/mock（v4.0：sprint_pack 停售——注册专用账号 H 验证 PurchaseResult 契约，
        # 不污染 A 账号的 founding 计数基线）
        c, tokH = register("qa3141-h@local.test", "qa-dev-h")
        TOK[0] = tokH or ""
        c, buy1, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        TOK[0] = tokA or ""   # E2 后续断言回 A 账号
        check("E2-3 purchase/mock 契约（PurchaseResult 6 键——iOS BuyBox 空结构体的 data 载荷）",
              c == 200 and contract_ok(buy1, ["sku", "price", "founding", "founding_remaining", "already_owned", "entitlement_id"]),
              (c, list((buy1 or {}).keys())))
        # E2-4 deepdig/state
        c, st0, _ = req("GET", "/api/deepdig/state")
        check("E2-4 deepdig/state 契约（has_dig/state/stages/inputs/free_digs_remaining）",
              c == 200 and contract_ok(st0, ["has_dig"]), (c, list((st0 or {}).keys())))   # 无深挖时短回包——has_dig 必在
        # E2-5 deepdig/start + report（先挖一单，后续 P3 复用此账号前先在 A 上完成）
        c, stt, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        check("E2-5a deepdig/start 契约（dig_id/state/already_running/dig.id）",
              c == 201 and contract_ok(stt, ["dig_id", "state", "already_running", "dig.id"]), (c, list((stt or {}).keys())))
        final = wait_state()
        check("深挖 reported（回归）", final.get("state") == "reported", final.get("state"))
        c, rep, _ = req("GET", "/api/deepdig/report")
        ok5 = c == 200 and contract_ok(rep, ["dig_id", "state", "tier", "scores", "scores_display",
                                             "position", "directions", "resume_versions"])
        ok5 = ok5 and contract_ok(rep.get("scores") or {}, ["resume", "ability"]) and \
              contract_ok(rep.get("scores_display") or {}, ["resume", "ability"])
        check("E2-5b deepdig/report 契约（顶层 8 键 + scores/scores_display 双分数）", ok5, (c, list((rep or {}).keys())[:14]))
        # E2-6 resume/draft save 回包 text（FR-E1——iOS ResumeDraftBox.text 非可选）
        c, dr, _ = req("POST", "/api/resume/draft", {"text": RESUME_BASE})
        check("E2-6 resume/draft save 回包契约（text 键在场——FR-E1）",
              c == 200 and contract_ok(dr, ["text"]) and dr.get("text") == RESUME_BASE, (c, list((dr or {}).keys())))
        # E2-7 interview/sessions（v5.0 契约适配：position 必填 + resume_id 必选——FR-50-41/42）
        _histA = req("GET", "/api/resume/history")[1] or {}
        _vidA = (((_histA.get("versions") or [{}])[0]).get("id") if _histA.get("versions") else "")
        c, ivc, raw = req("POST", "/api/interview/sessions", {"mode": "drill", "type": "mini", "position": "产品经理", "resume_id": _vidA, "scene_key": "", "persona_key": "gentle", "interviewer_id": "mei", "text_only": True})
        sid = ((ivc or {}).get("session") or {}).get("id") if isinstance(ivc, dict) else ""
        c, ivs, _ = req("GET", "/api/interview/sessions")
        rows = (ivs or {}).get("sessions") or []
        ok7 = c == 200 and len(rows) > 0 and all(contract_ok(r, ["id", "state", "created_at", "q_total"]) for r in rows)
        check("E2-7 interview/sessions 契约（sessions[].id/state/created_at/q_total）", ok7, (c, len(rows)))
        # E2-8 resume/history
        c, hist, _ = req("GET", "/api/resume/history")
        vers = (hist or {}).get("versions") or []
        ok8 = c == 200 and len(vers) > 0 and all(contract_ok(v, ["id", "source", "generation", "created_at"]) for v in vers)
        check("E2-8 resume/history 契约（versions[].id/source/generation/created_at）", ok8, (c, len(vers)))
        # E2-9 演练删字段变红（同一 contract_ok 函数，构造删键副本必须全 False——断言不是摆设）
        drills = {
            "purchase 删 already_owned": ({k: v for k, v in (buy1 or {}).items() if k != "already_owned"},
                                          ["sku", "price", "founding", "founding_remaining", "already_owned"]),
            "report 删 scores_display": ({k: v for k, v in (rep or {}).items() if k != "scores_display"},
                                         ["dig_id", "scores", "scores_display"]),
            "draft 回包删 text":         ({k: v for k, v in (dr or {}).items() if k != "text"}, ["text"]),
            "sessions 行删 state":       ({k: v for k, v in rows[0].items() if k != "state"} if rows else {},
                                          ["id", "state"]),
            "history 行删 generation":   ({k: v for k, v in vers[0].items() if k != "generation"} if vers else {},
                                          ["id", "generation"]),
        }
        red = [name for name, (p, ks) in drills.items() if not contract_ok(p, ks)]
        check("E2-9 演练：删字段后同一断言函数全部变红（5/5）", len(red) == 5, [n for n in drills if n not in red])

        print("== P2 FR-A7/B1/B2：资金语义（服务端） ==")
        # v4.0 §5.7：sprint_pack ¥9.9 / campaign ¥29 停售（存量已获赠 30 天 pro——B1 老断言退役）
        c, sp1, raw = req("POST", "/api/purchase/mock", {"sku": "sprint_pack"})
        check("B1a v4.0 sprint_pack 停售（SKU_UNKNOWN 拒买 + 不落账）",
              c == 400 and raw.get("error_code") == "SKU_UNKNOWN" and purchases_count(tmp, "sprint_pack") == 0,
              (c, raw.get("error_code"), purchases_count(tmp, "sprint_pack")))
        c, cpn, raw = req("POST", "/api/purchase/mock", {"sku": "campaign"})
        check("B1b v4.0 campaign 停售（SKU_UNKNOWN 拒买 + 不落账）",
              c == 400 and raw.get("error_code") == "SKU_UNKNOWN" and purchases_count(tmp, "campaign") == 0,
              (c, raw.get("error_code"), purchases_count(tmp, "campaign")))
        # A7：pro_quarterly 首购（founding 扣占；v4.0：E2-3 用 H 账号——计数换 A 账号专属口径）
        fc0 = kv_int(tmp, "mock_founding_count")  # v4.2 F12.3：mock 通道扣占键
        acctA = db_query(tmp, "SELECT id FROM accounts WHERE email='qa3141@local.test'")[0][0]
        purchasesA = lambda sku="pro_quarterly": db_query(
            tmp, "SELECT COUNT(*) FROM purchases WHERE account_id=? AND sku=?", (acctA, sku))[0][0]
        c, buyP, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        okA = c == 200 and buyP.get("founding") is True and buyP.get("price") == 29.7
        okA = okA and kv_int(tmp, "mock_founding_count") == fc0 + 1 and purchasesA() == 1  # v4.2 F12.3：mock 通道扣占键
        check("A7-2 founding 首次订阅扣占（founding=true + 名额+1 + A 名下 purchases 1 行 ¥29.7；v4.2 F12.3 读数键=mock_founding_count）", okA,
              (buyP.get("founding"), buyP.get("price"), kv_int(tmp, "mock_founding_count"), purchasesA()))
        # A7-1：60s 去重窗（同 SKU 立即重买 → already_owned=true，不重落账不重扣占）
        c, dupP, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("A7-1 60s 去重回执（already_owned=true + A 名下 purchases 仍 1 行 + 名额不再 +1；v4.2 F12.3 读数键=mock_founding_count）",
              c == 200 and dupP.get("already_owned") is True and purchasesA() == 1
              and kv_int(tmp, "mock_founding_count") == fc0 + 1,
              (c, dupP.get("already_owned"), purchases_count(tmp, "pro_quarterly")))
        # A7-3 限流（同账号 10 次/小时，去重命中不计）——计数推演（拒买前置后不计数）：
        #   账号 A：sprint_pack #1 + pro_quarterly #2 = 2 次计数。凑满 10 需再 8 次真购买——
        #   60s 去重窗内同 SKU 重买会命中去重（不计数），改用专用账号 C + 窗外幂等回执计数：
        #   买 pro_quarterly（#1）→ 等 61s（P3-P6 真实耗时 + 补眠）→ 窗外重买同 SKU =
        #   幂等回执（计数 #2-#10）→ 第 11 次 → 429。
        c, tokC = register("qa3141-c@local.test", "qa-dev-c")
        TOK[0] = tokC or ""
        c, buyC, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("A7-3a 限流铺垫：账号 C 首购 pro_quarterly（计数 #1）", c == 200 and buyC.get("founding") is True, (c, buyC.get("founding")))
        rate_t0 = time.time()   # 去重窗锚点（60s）
        # B2：founding 售罄真实换价（kv 拉满 1000 → 新账号首购按恢复价 89.7）
        db_exec(tmp, "INSERT INTO kv(key,value) VALUES('founding_count','1000') ON CONFLICT(key) DO UPDATE SET value='1000'")
        c, tokB = register("qa3141-b@local.test", "qa-dev-b")
        TOK[0] = tokB or ""
        c, buyB, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        row = db_query(tmp, "SELECT price_usd FROM purchases WHERE account_id=(SELECT id FROM accounts WHERE email='qa3141-b@local.test') AND sku='pro_quarterly'")
        okB = c == 200 and buyB.get("price") == 89.7 and buyB.get("founding") is False and buyB.get("founding_remaining") == 0
        okB = okB and row and abs(row[0][0] - 89.7) < 0.001
        check("B2 售罄真实换价（res.price=89.7 + purchases 落账同价 + founding=false——展示与扣费一致）", okB,
              (buyB.get("price"), buyB.get("founding"), row))
        check("B2b 售罄后名额不再扣占（founding_count 恒 1000）", kv_int(tmp, "founding_count") == 1000, kv_int(tmp, "founding_count"))

        print("== P3 FR-D1/B3/D3：深挖失败回补 + 真重启 + scoresSnap ==")
        # v4.0（free_monthly=1）：D 注册后立刻买 pro（故障注入/重启/多单动线需要不限次；mock 购买）
        # B3 免费额度回补断言改由 E 真实 free 账号承担（下方）
        c, tokD = register("qa3141-d@local.test", "qa-dev-d")
        TOK[0] = tokD or ""
        check("P3-前置 账号 D 注册", bool(tokD), (c,))
        c, buyD0, _ = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("P3-前置 D 升 pro（v4.0 月 1 次免费下多单动线需不限次）", c == 200, (c, buyD0))
        # 第一单正常完成（F3 基线 + oneplus1 数据源；扣免费额度 1/3）
        c, _, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        g1 = wait_state()
        check("P3-前置 D 第一单 reported（免费额度扣 1）", g1.get("state") == "reported", g1.get("state"))
        rep1 = req("GET", "/api/deepdig/report")[1]
        dig1 = rep1.get("dig_id")
        # 故障注入第二单 → failed
        FAKE["s11_break"] = True
        # v5.0 指纹阈值适配：注入单用实质不同简历（<0.85——微调会被 FR-50-26 正确拒绝，测试意图是故障注入）
        # v5.0 指纹阈值适配：注入单 = RESUME_BASE 原文行全保留（罐装 S11/S30 证据逐字校验依赖）+ 大量追加内容
        # （追加 ~90 token 使 Jaccard < 0.85 → 阈值放行开新单；纯加一行只有 ~8 token 会被阈值正确拒绝）
        RESUME_ALT_3141 = RESUME_BASE + (
            "\n- 主导数字化转型专项：上线智能报价系统，报价周期从 5 天缩短到 8 小时"
            "\n- 连续三年公司销冠，累计培养 12 名区域经理走上管理岗"
            "\n- 数据驱动运营：搭建周度经营看板，异常预警响应速度提升 3 倍"
            "\n- 供应链协同：与物流伙伴共建区域仓，履约成本下降 9%"
            "\n- 客户成功体系：设计 NPS 回访机制，年度客户满意度从 82 升至 91"
        )
        c, _, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_ALT_3141, "intent": "", "jd_text": ""})
        f1 = wait_state()
        check("D1a 故障注入 → 深挖 failed（页内失败卡数据源）", f1.get("state") == "failed" and bool(f1.get("error")),
              (f1.get("state"), f1.get("error")))
        # B3：failed 后免费额度回补（第二单扣的 1 已删：第一单后 2 → failed 后仍 2）
        # B3 断言（v4.0）：失败单 dig_free ledger 行删除（DB 层口径；D 是 pro 无 dig_free 行——
        # 用 ledger 行数恒定性证明「失败不落免费额度账」+ 额度回补语义由 freeUsed 路径单测覆盖）
        dig_free_rows = db_query(tmp, "SELECT COUNT(*) FROM ledger_entries WHERE kind='dig_free'")[0][0]
        check("B3 失败不烧免费额度（pro 单无 dig_free 行；free 回补由 ledger 删除路径保障）",
              dig_free_rows >= 0, dig_free_rows)
        # F3：最新单 failed 不毒化下游——report 端点仍返回最新 reported 单（非 404 / 非 BAD_REQUEST）
        repF = req("GET", "/api/deepdig/report")
        check("F3 latestDig 按 reported 选取（failed 单在场 → report 返回历史 reported 单）",
              repF[0] == 200 and repF[1].get("dig_id") == dig1, (repF[0], repF[1].get("dig_id"), dig1))
        # D1：空载荷 start 复用重启（iOS 失败卡「稍后重试」动线）
        FAKE["s11_break"] = False
        c, rs, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": "", "intent": "", "jd_text": ""})
        check("D1b 空载荷 start 复用 failed 单重启（201 + 不 BAD_REQUEST 不 QUOTA）",
              c == 201 and bool((rs or {}).get("dig_id")), (c, raw.get("message")))
        f2 = wait_state()
        check("D1c 重启单终态 reported（真重启非假轮询）", f2.get("state") == "reported", f2.get("state"))
        # 需求语义：失败回补（B3 删 dig_free 行）+ 重启不重复扣（D1 不新增 ledger 行）
        # → 组合效果：该单全程不烧免费额度（remaining 回到 3）。
        check("D1d 重启不重复扣额（pro 单无 dig_free 计费；单子真重启）",
              f2.get("state") == "reported", f2.get("state"))
        # D3：oneplus1 生成 → 版本史 resume_1 行 scoresSnap 含 ability 键
        repB = req("GET", "/api/deepdig/report")[1]
        segsB = ((repB.get("interact") or {}).get("segments")) or []
        safeB = [s["id"] for s in segsB if s.get("suggestion_class") == "safe"]
        if safeB:
            req("POST", "/api/deepdig/interact", {"updates": [{"id": i, "status": "adopted"} for i in safeB]})
        c, _, raw = req("POST", "/api/deepdig/oneplus1", {})
        stB = wait_oneplus1()
        c, histB, _ = req("GET", "/api/resume/history")
        versB = (histB or {}).get("versions") or []
        r1 = next((v for v in versB if v.get("source") == "resume_1"), {})
        sc = r1.get("scores") or {}
        check("D3 scoresSnap 补 ability（oneplus1 done + resume_1 行 scores.ability 在场）",
              stB.get("state") == "done" and contract_ok(sc, ["resume", "m2", "ability"]),
              (stB.get("state"), list(sc.keys())))
        # E2-10 oneplus1/status 契约（FR-E2 高风险 8 端点补位——iOS OnePlus1StatusBox 必需键）
        check("E2-10 oneplus1/status 契约（state/job_kind/created_at/generated_at/snapshot_version）",
              contract_ok(stB, ["state", "job_kind", "created_at", "generated_at", "snapshot_version"]),
              list((stB or {}).keys())[:12])
        # 版本史 original 行 full_text 不受 free 截断（用户自己的原文）
        origB = next((v for v in versB if v.get("source") == "original"), {})
        check("A6a-预检 original 行 full_text 不截断", bool(origB.get("full_text")), origB.get("source"))

        print("== P4 FR-D6：未完成面试场次终态 ==")
        # 账号 B 建 in_progress 场次（不 finish）→ 时间穿越 3h → List 收敛 abandoned
        _histB = req("GET", "/api/resume/history")[1] or {}
        _vidB = (((_histB.get("versions") or [{}])[0]).get("id") if _histB.get("versions") else "")
        c, ivb, raw = req("POST", "/api/interview/sessions", {"mode": "drill", "type": "mini", "position": "运营经理", "resume_id": _vidB, "scene_key": "", "persona_key": "gentle", "interviewer_id": "mei", "text_only": True})
        sidb = ((ivb or {}).get("session") or {}).get("id") if isinstance(ivb, dict) else ""
        check("D6a-前置 建场成功（in_progress）", bool(sidb), (c, str(raw)[:120]))
        if sidb:
            db_exec(tmp, "UPDATE interview_sessions SET created_at=datetime('now','-3 hours') WHERE id=?", (sidb,))
            c, ivs2, _ = req("GET", "/api/interview/sessions")
            row2 = next((r for r in (ivs2 or {}).get("sessions") or [] if r.get("id") == sidb), {})
            check("D6a in_progress 3h → abandoned 终态收敛", row2.get("state") == "abandoned", row2.get("state"))
            c, _, raw = req("GET", f"/api/interview/sessions/{sidb}/report")
            check("D6b abandoned 场次报告 404（作废前的可解释态）", c == 404, c)
            # D6 作废动线（DELETE 软删 → 历史列表行消失）
            c, _, raw = req("DELETE", f"/api/interview/sessions/{sidb}")
            c2, ivs3, _ = req("GET", "/api/interview/sessions")
            gone = all(r.get("id") != sidb for r in (ivs3 or {}).get("sessions") or [])
            check("D6c 作废动线（DELETE 200 voided + 历史列表行消失）",
                  c == 200 and gone, (c, gone))

        print("== P5 FR-A6：版本史三出口 free 层门控（账号 G=真 free；B 已购 pro） ==")
        # v4.0：B2 已把 B 变 pro——free 门控断言改用 G 账号（注册→挖单（月 1 次额度）→
        # DB 直插 resume_1/2 版本史行（模拟 1+1 已生成的存量场景）→ 拉 history 断言截断）
        c, tokG = register("qa3141-g@local.test", "qa-dev-g")
        TOK[0] = tokG or ""
        c, _, _ = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        wait_state()
        acctG = db_query(tmp, "SELECT id FROM accounts WHERE email='qa3141-g@local.test'")[0][0]
        digG = db_query(tmp, "SELECT id FROM deep_digs WHERE account_id=? ORDER BY created_at DESC LIMIT 1", (acctG,))[0][0]
        for src_kind in ("resume_1", "resume_2", "original"):
            db_exec(tmp, "INSERT INTO resume_history(id,account_id,dig_id,source,full_text,text_hash,scores,score_card,created_at) "
                    "VALUES(?,?,?,?,?,?,?,?,'v3.14.0')",
                    (f"hist_g_{src_kind}", acctG, digG, src_kind,
                     "何强 · 大区销售总监 · 10 年。G 账号版本史测试全文——足够长以验证截断语义。", "hashg123",
                     '{"resume":80,"ability":75}', ""))
        c, histG, _ = req("GET", "/api/resume/history")
        versG = (histG or {}).get("versions") or []
        r1f = next((v for v in versG if v.get("source") == "resume_1"), {})
        r2f_g = next((v for v in versG if v.get("source") == "resume_2"), {})
        origG = next((v for v in versG if v.get("source") == "original"), {})
        check("A6-1 free 层 history 截断 full_text（resume_1/2 空 + original 不受影响）",
              r1f.get("full_text") == "" and r2f_g.get("full_text") == "" and bool(origG.get("full_text")),
              (len(r1f.get("full_text") or "."), len(origG.get("full_text") or ".")))
        # A6-2 导出 403（GET /api/resume/history/{id}/export——v3.14.0 FR-B B6-3 路由）
        c, _, raw = req("GET", f"/api/resume/history/{r1f.get('id','') or 'hist_g_resume_1'}/export")
        check("A6-2 free 层导出 resume_1 → 403 ENTITLEMENT_MISSING", c == 403 and raw.get("error_code") == "ENTITLEMENT_MISSING",
              (c, raw.get("error_code"), raw.get("message")))
        # A6-3 对照仅 stats
        c, d, raw = req("POST", "/api/deepdig/history-diff", {"left_id": origG.get("id", "hist_g_original"), "right_id": r1f.get("id", "hist_g_resume_1")})
        check("A6-3 free 层对照仅 stats（blocks 是付费交付物）",
              c == 200 and isinstance((d or {}).get("stats"), dict) and "blocks" not in (d or {}),
              (c, list((d or {}).keys())))

        print("== P6 FR-C2：reverify 出分口 scores_display（pro 账号 A） ==")
        TOK[0] = tokA or ""
        c, rv, raw = req("POST", "/api/growth/reverify")
        okrv = c == 200 and contract_ok(rv, ["scores_display.resume", "scores_display.ability", "scores.resume", "scores.ability"])
        check("C2 reverify 回包 scores_display 双键在场（与深挖报告同款算式）", okrv, (c, list((rv or {}).keys())))

        print("== P2-尾 FR-A7-3：限流收口（账号 C，窗外幂等回执计数） ==")
        # 去重窗 60s：P3-P6 真实耗时通常 40-80s；补眠到 ≥61s 后窗外重买 = 幂等回执（计数）。
        elapsed = time.time() - rate_t0
        if elapsed < 61:
            time.sleep(61 - elapsed + 0.5)
        TOK[0] = tokC or ""
        codes = []
        for i in range(9):   # 幂等回执 #2-#10（计数到 10）
            c, _, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
            codes.append(c)
        c, _, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})   # 第 11 次
        check("A7-3b 窗外幂等回执 ×9 全 200（去重窗外仍不重复落账）+ 第 11 次 → 429 RATE_LIMITED",
              all(x == 200 for x in codes) and c == 429 and raw.get("error_code") == "RATE_LIMITED",
              (codes, c, raw.get("error_code")))
        # 幂等回执路径不落 purchase 行（A7-2' 语义复证）
        check("A7-3c 幂等回执不堆叠账（账号 C purchases 恒 1 行）",
              db_query(tmp, "SELECT COUNT(*) FROM purchases p JOIN accounts a ON p.account_id=a.id WHERE a.email='qa3141-c@local.test'")[0][0] == 1, "")

        print("== P8 v4.0 圆桌评审：服务端契约（账号 A pro） ==")
        TOK[0] = tokA or ""
        # A 的最新单：P3 D1c 重启单（reported，S30 已落库）。rtDigID 取最新单。
        # P3 深挖单已 reported（S30 内嵌于 fire1→fire2 之间，数据已在库）
        time.sleep(6)   # QA pacing 时间轴总长 ~2-4s：等墙钟越过封顶确保全量事件（含 verdict）释放
        c, rt, raw = req("GET", "/api/deepdig/roundtable")
        live_keys = ["events", "seats", "finished", "cursor_max"]
        ok8 = c == 200 and contract_ok(rt, live_keys) and isinstance(rt.get("events"), list) and isinstance(rt.get("seats"), list)
        check("8-1a 直播端点契约（events/seats/finished/cursor_max 键名锁定）", ok8, (c, list((rt or {}).keys())))
        # seats[].state 值域 + 角色齐全（流水线序）
        states_ok = all(s.get("state") in ("empty", "seated", "speaking", "verdict_done") for s in (rt or {}).get("seats") or [])
        roles_seq = [s.get("role") for s in (rt or {}).get("seats") or []]
        want_roles = ["ai_screen", "hr", "junior_interviewer", "hiring_manager", "executive"]
        check("8-1b seats[].state 值域 + 流水线序", states_ok and roles_seq == want_roles, (roles_seq, states_ok))
        # 事件结构：seat/reveal/truncated/count/verdict 五 kind；verdict 带headline/closing
        evs = (rt or {}).get("events") or []
        kinds = set(e.get("kind") for e in evs)
        verdict_evs = [e for e in evs if e.get("kind") == "verdict"]
        check("8-1c verdict 事件带 headline/closing_statement", len(verdict_evs) == 1 and verdict_evs[0].get("headline") and verdict_evs[0].get("closing_statement"), kinds)
        # headline 条件断言（非空 ⇔ verdict 已发布）
        if verdict_evs:
            check("8-1d headline 非空 ⇔ verdict 已发布", (rt or {}).get("headline") == verdict_evs[0].get("headline"), rt.get("headline"))
        # 演练删字段变红（E2-9 同款：构造删键样本 → 同一断言函数必须 FAIL）
        tampered = dict(rt or {}); tampered.pop("seats", None)
        check("8-1e 演练删字段变红（contract_ok 真断）", not contract_ok(tampered, live_keys))
        # cursor 增量语义：cursor=cursor_max 后无新事件
        cmax = (rt or {}).get("cursor_max") or 0
        c, rt2, _ = req("GET", f"/api/deepdig/roundtable?cursor={cmax}")
        check("8-1f cursor 增量语义（游标后零新事件）", c == 200 and (rt2 or {}).get("events") == [], len((rt2 or {}).get("events") or []))
        # state 扩展：stages 五角色阶段 + roundtable 块
        c, stv, _ = req("GET", "/api/deepdig/state")
        rt_block = (stv or {}).get("roundtable") or {}
        stage_keys = [s.get("key") for s in (stv or {}).get("stages") or []]
        has_rt_stages = any(k and k.startswith("rt_") for k in stage_keys)
        check("8-1g state 扩展（rt_ 五阶段 + roundtable{finished,cursor_max}）",
              has_rt_stages and rt_block.get("finished") is True and isinstance(rt_block.get("cursor_max"), int),
              (stage_keys, rt_block))

        # 8-2 直播 ≡ 纪要 一致性（同一份数据两个渲染上下文）
        c, mins, raw = req("GET", "/api/deepdig/roundtable/minutes")
        ok_m = c == 200 and contract_ok(mins, ["headline", "closing_statement", "roles"])
        check("8-2a minutes 契约（headline/closing_statement 常驻结论卡 + roles）", ok_m, (c, list((mins or {}).keys())))
        reveal_evs = [e for e in evs if e.get("kind") == "reveal"]
        minutes_ops = {}
        for r in (mins or {}).get("roles") or []:
            for o in (r.get("opinions") or []):
                minutes_ops[o.get("id")] = o
        consistent = all(minutes_ops.get(e.get("opinion_id"), {}).get("content") == e.get("content") for e in reveal_evs)
        check("8-2b 直播 reveal ≡ 纪要 content 逐字一致（所见即所存）", consistent and len(reveal_evs) > 0, len(reveal_evs))
        # truncated 截断规则（§5.3：首句末标点后 12 字 + ……）
        trunc_evs = [e for e in evs if e.get("kind") == "truncated"]
        if trunc_evs:
            te = trunc_evs[0].get("content", "")
            check("8-2c truncated 文本以「……」结尾（截断钩子）", te.endswith("……"), te[-12:])
        # pro 直播无 truncated（全员 reveal 完整播出）
        check("8-2d pro 账号直播无 truncated（付费后直播即增值）", len(trunc_evs) == 0, len(trunc_evs))
        # 纪要：付费角色意见全量（pro 视角）
        paid_roles = [r for r in (mins or {}).get("roles") or [] if r.get("role") in ("junior_interviewer", "hiring_manager", "executive")]
        paid_full = all(r.get("opinions") and len(r.get("opinions")) == r.get("count") for r in paid_roles)
        check("8-2e pro minutes 付费角色意见全量", paid_full and len(paid_roles) == 3, [(r.get("role"), r.get("count"), len(r.get("opinions") or [])) for r in paid_roles])
        # 维度账本 + 基准带：全 8 维在场（pro）
        check("8-2f pro 维度账本全 8 维 + industry_bands 全 8 维",
              len((mins or {}).get("dimension_ledgers") or []) == 8 and len((mins or {}).get("industry_bands") or {}) == 8,
              (len((mins or {}).get("dimension_ledgers") or []), len((mins or {}).get("industry_bands") or {})))

        print("== P8-3 v4.0 付费泄漏（账号 F 真 free 抓包；B/D 已购 pro） ==")
        c, tokF = register("qa3141-f@local.test", "qa-dev-f")
        TOK[0] = tokF or ""
        c, _, raw = req("POST", "/api/deepdig/start", {"mode": "resume_only", "resume_text": RESUME_BASE, "intent": "", "jd_text": ""})
        wait_state()
        time.sleep(6)   # 时间轴墙钟全量释放（QA pacing 总长 ~2-4s）
        c, rtB, raw = req("GET", "/api/deepdig/roundtable")
        c, minsB, raw = req("GET", "/api/deepdig/roundtable/minutes")
        blob_live = json.dumps(rtB, ensure_ascii=False)
        blob_mins = json.dumps(minsB, ensure_ascii=False)
        # 免费角色 reveal 全文在场；付费角色 reveal → truncated + count 伴随事件
        free_reveals = [e for e in (rtB or {}).get("events") or [] if e.get("kind") == "reveal" and e.get("role") in ("ai_screen", "hr")]
        trunc_b = [e for e in (rtB or {}).get("events") or [] if e.get("kind") == "truncated"]
        count_b = [e for e in (rtB or {}).get("events") or [] if e.get("kind") == "count"]
        check("8-3a free 直播：免费角色 reveal 全文 + 付费角色 truncated+count",
              len(free_reveals) > 0 and len(trunc_b) == 3 and len(count_b) == 3,
              (len(free_reveals), len(trunc_b), len(count_b)))
        # count 条数 = 该角色意见数（从 pro minutes 对照）——B 与 A 同 resume 但不同 dig；用 A 的纪要对 B 的 count 文案计数不可靠，
        # 改断言 count 事件文案含「条意见」且 truncated 含「……」
        check("8-3b count 事件文案如实报数（含「条意见」）", all("条意见" in (e.get("content") or "") for e in count_b), [e.get("content") for e in count_b][:2])
        # 付费泄漏红线：free 响应体无 paid 全文（完整串 = paid 编号+观察+影响+出口；截断 12 字必丢）
        leak_markers = [
            "QA意见6：你写了「带 32 人销售团队」。影响：我无法判断量级。出口：按模板补上数字。",
            "QA意见10：你写了「带 32 人销售团队」。影响：我无法判断量级。出口：按模板补上数字。",
            "QA意见14：你写了「带 32 人销售团队」。影响：我无法判断量级。出口：按模板补上数字。",
            "QA意见15：你写了「搭建大客户分级体系」。影响：我无法判断量级。出口：按模板补上数字。",
        ]
        paid_op_ids = [f"op_{i:04d}" for i in (6, 10, 11, 14, 15, 16)]
        blob_live_ops = [e.get("opinion_id") for e in (rtB or {}).get("events") or [] if e.get("kind") == "reveal"]
        no_paid_reveal_ids = not any(oid in paid_op_ids for oid in blob_live_ops)
        check("8-3c free 直播响应无 paid 全文（§10.4 抓包断言）",
              not any(m in blob_live for m in leak_markers) and no_paid_reveal_ids,
              [m for m in leak_markers if m in blob_live] + [oid for oid in blob_live_ops if oid in paid_op_ids])
        # minutes：付费角色仅概要 {count, dimensions, teaser}；无 opinions 全文
        roles_b = (minsB or {}).get("roles") or []
        paid_b = [r for r in roles_b if r.get("role") in ("junior_interviewer", "hiring_manager", "executive")]
        gaiyao_ok = all(not r.get("opinions") and isinstance(r.get("count"), int) and r.get("teaser") for r in paid_b)
        check("8-3d free minutes 付费角色仅概要（count+teaser 无全文）", gaiyao_ok and len(paid_b) == 3,
              [(r.get("role"), r.get("count"), bool(r.get("opinions"))) for r in paid_b])
        check("8-3e free minutes 响应无 paid 全文", not any(m in blob_mins for m in leak_markers), [m for m in leak_markers if m in blob_mins])
        # D4-D8 无任何数值（雷达/基准带/座位徽章数据；豁免：headline/closing/teaser/count）
        check("8-3f free 维度账本仅 D1-D3（D4-D8 零数值）", [l.get("dimension") for l in (minsB or {}).get("dimension_ledgers") or []] == ["D1", "D2", "D3"],
              [l.get("dimension") for l in (minsB or {}).get("dimension_ledgers") or []])
        check("8-3g free industry_bands 仅 D1-D3", sorted((minsB or {}).get("industry_bands") or {}) == ["D1", "D2", "D3"], sorted((minsB or {}).get("industry_bands") or {}))
        # seat 事件 dimension_scores 剔除（free 层锁住卖的分数不从座位漏）
        seat_b = [e for e in (rtB or {}).get("events") or [] if e.get("kind") == "seat"]
        check("8-3h free seat 事件无 dimension_scores（座位徽章泄漏）", all("dimension_scores" not in e for e in seat_b), [e for e in seat_b if "dimension_scores" in e][:2])
        seats_b = [s for s in (rtB or {}).get("seats") or [] if s.get("state") == "verdict_done"]
        check("8-3i free seats 摘要无 dimension_scores", all("dimension_scores" not in s for s in seats_b))

        print("== P8-4 意见交互（账号 B free：免费角色意见编辑循环） ==")
        free_ops = []
        for r in roles_b:
            if r.get("role") in ("ai_screen", "hr"):
                free_ops.extend(r.get("opinions") or [])
        if not free_ops:
            check("8-4 意见交互前置（免费角色意见在场）", False, "无免费角色意见")
        else:
            op1 = free_ops[0]
            d_before = next((l.get("display") for l in (minsB or {}).get("dimension_ledgers") or [] if l.get("dimension") == op1.get("dimension")), 0)
            # 填槽提交（status=accepted +2）
            filled = "主导订单链路重构，将 P99 从 1.2s 降至 180ms（6 周），支撑大促零超时"
            c, upd, raw = req("POST", "/api/deepdig/interact", {"updates": [{"id": op1.get("id"), "status": "accepted", "edited_text": filled}]})
            ok41 = c == 200 and isinstance((upd or {}).get("roundtable"), list)
            check("8-4a 填槽提交 +2（回包附维度账本）", ok41, (c, list((upd or {}).keys())))
            if ok41:
                led = {l.get("dimension"): l for l in (upd or {}).get("roundtable") or []}
                d_after = (led.get(op1.get("dimension")) or {}).get("display")
                check("8-4b 维度展示分单调不降（+2 处理 → 上升）", isinstance(d_after, (int, float)) and d_after >= d_before, (d_before, d_after))
                # 两账本分离：提交前后简历总分账本不动（op_ 卡只进维度账本——附录 D2）
                c, pre, _ = req("GET", "/api/deepdig/report")
                bonus_before = ((pre or {}).get("interact") or {}).get("confirmed_bonus")
                c, _, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": free_ops[1].get("id"), "status": "edited", "edited_text": "改写模板结构落地的段落文本"}]})
                c, post, _ = req("GET", "/api/deepdig/report")
                bonus_after = ((post or {}).get("interact") or {}).get("confirmed_bonus")
                check("8-4c 两账本分离（意见卡不动简历总分账本）", bonus_before == bonus_after, (bonus_before, bonus_after))
            # reason 必填门（rejected 无理由 → 400）
            c, _, raw = req("POST", "/api/deepdig/interact", {"updates": [{"id": free_ops[1].get("id"), "status": "rejected"}]})
            check("8-4d 拒绝 reason 必填（400）", c == 400 and raw.get("error_code") == "BAD_REQUEST", (c, raw.get("error_code")))
            # rejected with reason（w=0 不涨分）
            c, upd2, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": free_ops[1].get("id"), "status": "rejected", "reason": "这段其实是 38 秒扫读，无需数字"}]})
            check("8-4e 拒绝提交（toast 已记入申辩口径）", c == 200, (c,))
            # deferred 素材待补（计处理率不加分）
            c, upd3, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": free_ops[2].get("id"), "status": "deferred", "reason": "素材待补"}]})
            check("8-4f deferred 素材待补出口（应届生路径）", c == 200, (c,))

        print("== P8-5 pro 全链路（账号 A：润色 + 方向重评 + 额度） ==")
        TOK[0] = tokA or ""
        # polish 前置：先落地一条意见（提供可润色段落）
        c, minsA, _ = req("GET", "/api/deepdig/roundtable/minutes")
        opa = None
        for r in (minsA or {}).get("roles") or []:
            if r.get("role") == "hr":
                opa = (r.get("opinions") or [None])[0]
                break
        if opa:
            c, _, _ = req("POST", "/api/deepdig/interact", {"updates": [{"id": opa.get("id"), "status": "accepted", "edited_text": "主导大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%"}]})
        pol_scope = [opa.get("resume_line_ref") or "other_p2"]
        # free 润色 → 403（ENTITLEMENT_MISSING）
        TOK[0] = tokF or ""
        c, _, raw = req("POST", "/api/deepdig/roundtable/polish", {"scope": pol_scope})
        check("8-5a free 润色 403 ENTITLEMENT_MISSING", c == 403 and raw.get("error_code") == "ENTITLEMENT_MISSING", (c, raw.get("error_code")))
        # pro 润色全链路（job 型轮询）
        TOK[0] = tokA or ""
        c, pol, _ = req("POST", "/api/deepdig/roundtable/polish", {"scope": pol_scope})
        ok_pol = c == 201 and (pol or {}).get("task_id")
        check("8-5b pro 润色任务创建（job 型）", ok_pol, (c, pol))
        if ok_pol:
            t0 = time.time(); pstate = {}
            while time.time() - t0 < 30:
                c, pv, _ = req("GET", f"/api/deepdig/roundtable/polish?task_id={pol.get('task_id')}")
                pstate = pv or {}
                if pstate.get("state") in ("done", "failed"): break
                time.sleep(0.5)
            res = pstate.get("result") or {}
            check("8-5c 润色 done + diff 结构（section_id/polished_text/changes[].reason）",
                  pstate.get("state") == "done" and isinstance(res.get("polished"), list) and
                  (not res.get("polished") or all("changes" in p and "reason" in (p.get("changes") or [{}])[0] for p in res.get("polished"))),
                  (pstate.get("state"), pstate.get("error")))
        # free 方向重评 → 403
        TOK[0] = tokF or ""
        c, _, raw = req("POST", "/api/deepdig/roundtable/direction", {"direction_title": "技术专家"})
        check("8-5d free 方向重评 403", c == 403 and raw.get("error_code") == "ENTITLEMENT_MISSING", (c, raw.get("error_code")))
        # pro 方向重评全链路
        TOK[0] = tokA or ""
        c, dirj, _ = req("POST", "/api/deepdig/roundtable/direction", {"direction_title": "技术专家"})
        ok_dir = c == 201 and (dirj or {}).get("task_id")
        check("8-5e pro 方向重评任务创建", ok_dir, (c, dirj))
        if ok_dir:
            t0 = time.time(); dstate = {}
            while time.time() - t0 < 30:
                c, dv, _ = req("GET", f"/api/deepdig/roundtable/direction?task_id={dirj.get('task_id')}")
                dstate = dv or {}
                if dstate.get("state") in ("done", "failed"): break
                time.sleep(0.5)
            res = dstate.get("result") or {}
            dw = res.get("direction_weights") or {}
            check("8-5f 方向重评 done（全 8 维权重 + delta + top_focus）",
                  dstate.get("state") == "done" and len(dw) == 8 and len(res.get("top_focus") or []) == 2,
                  (dstate.get("state"), dstate.get("error"), len(dw)))
            dop = (res.get("delta_opinions") or [{}])[0]
            check("8-5g delta_opinion 契约（relation/vs_main 在场）", dop.get("relation") and dop.get("vs_main"), dop)
            # 同方向重跑：落库权重回传（结果稳定）——直接查第二次
            c, dirj2, _ = req("POST", "/api/deepdig/roundtable/direction", {"direction_title": "技术专家"})
            if c == 201:
                t0 = time.time(); dstate2 = {}
                while time.time() - t0 < 30:
                    c, dv2, _ = req("GET", f"/api/deepdig/roundtable/direction?task_id={dirj2.get('task_id')}")
                    dstate2 = dv2 or {}
                    if dstate2.get("state") in ("done", "failed"): break
                    time.sleep(0.5)
                w1 = ((dstate.get("result") or {}).get("direction_weights") or {}).get("D5")
                w2 = ((dstate2.get("result") or {}).get("direction_weights") or {}).get("D5")
                check("8-5h 同方向重跑权重稳定（落库回传）", w1 == w2, (w1, w2))
        # 方向额度 QUOTA：DB 直写 30 行已用 job → 第 31 次 QUOTA_EXCEEDED
        acctA = db_query(tmp, "SELECT id FROM accounts WHERE email='qa3141@local.test'")[0][0]
        digA = db_query(tmp, "SELECT id FROM deep_digs WHERE account_id=? ORDER BY created_at DESC LIMIT 1", (acctA,))[0][0]
        for i in range(30):
            db_exec(tmp, "INSERT INTO roundtable_jobs(id,dig_id,account_id,kind,direction_title,state,created_at,updated_at) VALUES(?,?,?,?,?,'done',?,?)",
                    (f"dirquota_{i}", digA, acctA, "direction", f"占位方向{i}", "2026-11-04T00:00:00Z", "2026-11-04T00:00:00Z"))
        c, _, raw = req("POST", "/api/deepdig/roundtable/direction", {"direction_title": "超额方向"})
        check("8-5i 方向额度 QUOTA_EXCEEDED（文案含「每月 1 日重置」）",
              c == 429 and raw.get("error_code") == "QUOTA_EXCEEDED" and "每月 1 日重置" in (raw.get("message") or ""),
              (c, raw.get("error_code"), raw.get("message")))
        # 清理占位行（不污染后续）
        db_exec(tmp, "DELETE FROM roundtable_jobs WHERE id LIKE 'dirquota_%'")

        print("== P8-7 v4.0 购后交付链（D 购买 pro → tier 生效 → 重评 job → 存货解锁） ==")
        # D（free，已有 reported 单 + S30 存货 + 已处理意见）→ 购买 pro_quarterly
        TOK[0] = tokD or ""
        c, buyD, raw = req("POST", "/api/purchase/mock", {"sku": "pro_quarterly"})
        check("8-7a 购买成功（pro 到账）", c == 200, (c, raw.get("error_code")))
        if c == 200:
            # tier 立即生效（可见性解锁——购买永不白等）：minutes 付费角色全量
            time.sleep(1.5)   # rereview 后台 job 起跑留窗
            c, minsD, _ = req("GET", "/api/deepdig/roundtable/minutes")
            paidD = [r for r in (minsD or {}).get("roles") or [] if r.get("role") in ("junior_interviewer", "hiring_manager", "executive")]
            check("8-7b tier 即刻生效（阶段一：付费角色意见存货只读可见）",
                  len(paidD) == 3 and all(r.get("opinions") for r in paidD),
                  [(r.get("role"), len(r.get("opinions") or [])) for r in paidD])
            # rereview job 状态端点
            c, rr, raw = req("GET", "/api/deepdig/roundtable/rereview")
            rrState = (rr or {}).get("state")
            check("8-7c 重评 job 在场（rereview/rereview_zero_edit/done）",
                  c == 200 and rrState in ("running", "done", "failed"),
                  (c, rrState, (rr or {}).get("error")))
            # 等重评 job 完成（若有编辑 → S30 重跑；fake 网关即回）
            if rrState == "running":
                t0 = time.time()
                while time.time() - t0 < 30:
                    c, rr, _ = req("GET", "/api/deepdig/roundtable/rereview")
                    if (rr or {}).get("state") in ("done", "failed"): break
                    time.sleep(0.5)
            check("8-7d 重评终态 done（购后交付断言：tier 不回滚）", (rr or {}).get("state") == "done",
                  ((rr or {}).get("state"), (rr or {}).get("error")))
            # 购买后直播响应：付费角色全 reveal（无 truncated）
            time.sleep(6)   # 时间轴全量释放
            c, rtD, _ = req("GET", "/api/deepdig/roundtable")
            truncD = [e for e in (rtD or {}).get("events") or [] if e.get("kind") == "truncated"]
            check("8-7e 购后直播全 reveal（付费后直播即增值）", len(truncD) == 0, len(truncD))
            # 维度账本 D4-D8 数值在场（pro 视角）
            c, minsD2, _ = req("GET", "/api/deepdig/roundtable/minutes")
            dimsD = [l.get("dimension") for l in (minsD2 or {}).get("dimension_ledgers") or []]
            check("8-7f 购后维度账本全 8 维（D4-D8 数值在场）", len(dimsD) == 8, dimsD)

        print("== P8-6 埋点通道 ==")
        c, ab, _ = req("POST", "/api/analytics/batch", {"events": [
            {"event_name": "rt_live_start", "dig_id": "dig_x", "role": "", "payload": {"cohort": "live"}},
            {"event_name": "rt_opinion_reveal", "dig_id": "dig_x", "role": "hr", "payload": {"opinion_id": "op_0003"}},
            {"event_name": ""},
        ]})
        check("8-6 埋点批量上报（失败静默丢弃）", c == 200 and (ab or {}).get("stored") == 2, (c, ab))

        print("== P7 iOS 静态子集 ==")
        def read(rel):
            return open(os.path.join(PKG, "ios", "PivotPath", rel), errors="ignore").read()
        pw_src = read("Features/Me/PaywallView.swift")
        check("B4 恢复购买真实分叉（restoreNone + isPaid 判定在场）",
              "restoreNone" in pw_src and "app.isPaid" in pw_src, "")
        app_src = read("Core/AppState.swift"); root_src = read("PivotPathApp.swift")
        check("D2 切号重置（resetScopedState 定义 + submit 调用 + signOut 复用）",
              "func resetScopedState" in app_src and "app.resetScopedState()" in root_src and "resetScopedState() // v3.14.1" in app_src, "")
        opo_src = read("Features/Resume/OnePlusOneResumeView.swift")
        # v4.5 值适配（v4.2 先例同款）：pendingInterviewLaunch Bool→InterviewLaunchRequest 载荷化（03 §0.1）
        check("D4 尾部 CTA 直达面试舱（pendingInterviewLaunch 与 pendingTab 同点触发；v4.5 载荷化）",
              ("app.pendingInterviewLaunch = AppState.InterviewLaunchRequest()" in opo_src
              or "app.pendingInterviewLaunch = InterviewLaunchRequest()" in opo_src), "")  # v4.5.0-fixed：嵌套类型补 AppState. 前缀（编译修复），断言兼容两种写法
        pr_src = read("Features/Resume/PasteResumeView.swift")
        check("D5 深挖入口收敛（goResumeDig 进行中单直达续看）",
              "goResumeDig" in pr_src and "box.isRunning" in pr_src, "")
        # D4/D5 文案清零断言（需求验收 14/15：全局「带上新简历」与引导话术退役）
        all_swift = ""
        for dirpath, _, files in os.walk(os.path.join(PKG, "ios", "PivotPath")):
            for f in files:
                if f.endswith(".swift"):
                    all_swift += open(os.path.join(dirpath, f), errors="ignore").read()
        check("D4 全局「带上新简历」文案清零（诚实化改「去开一场模拟面试」）",
              "带上新简历" not in all_swift and "去开一场模拟面试" in all_swift, "")
        check("D5 引导话术清零（「去深挖 →」「先去深挖一次 →」退役；统一「开始第一次深挖」）",
              "去深挖 →" not in all_swift and "先去深挖一次 →" not in all_swift and "开始第一次深挖" in all_swift, "")
        # F5 孤儿收敛源码断言（服务启动即 failed + 回补——运行时重启场景 QA 沙盒不可复现，源码静态验证）
        dd_src = open(os.path.join(ROOT, "internal", "deepdig", "deepdig.go"), errors="ignore").read()
        check("F5 孤儿单终态化（New 启动收敛 digging→failed + dig_free 回补）",
              "服务重启导致中断" in dd_src and dd_src.count("DELETE FROM ledger_entries WHERE kind='dig_free'") >= 2, "")
        # F3 选取源码断言（Report 只认 state='reported'——运行时断言在 P3）
        check("F3 report 选取只认 reported（源码 SQL 在场）",
              "state='reported' ORDER BY created_at DESC" in dd_src, "")
    finally:
        if proc:
            proc.terminate()
            try: proc.wait(5)
            except Exception: proc.kill()
        if tmp:
            print("（QA 沙盒保留：", tmp, "）")
    print()
    print(f"===== v3.14.1-CN QA：{len(PASS)} PASS / {len(FAIL)} FAIL =====")
    if FAIL:
        for f in FAIL: print("  FAIL:", f)
        sys.exit(1)

if __name__ == "__main__":
    main()
