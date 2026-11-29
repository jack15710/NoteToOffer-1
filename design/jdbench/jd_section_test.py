#!/usr/bin/env python3
"""jd_section_test.py — 只测 P1 里「生成通用 JD」这一步（Step 2.2）的补丁效果。

从 P1_ZH 原文里抽出 Step 2.2 规则，A=原样、B=加补丁，各自生成一份通用 JD，逐项对比。
"""
import argparse, json, os, re, time, urllib.request

SCHEMA = """{"role_title":"","assumed_seniority":"","assumed_industry_scope":"","role_summary":"",
"core_responsibilities":[""],"core_qualifications":[""],"preferred_qualifications":[""],
"tools_methods_and_domain_terms":[""],
"keyword_variants":[{"canonical_term":"","accepted_variants":[""]}]}"""

TASK = """你是简历评审系统里负责「生成通用 JD」的子模块。只输出一个 minified JSON 对象，不要解释、不要代码块。

目标岗位：{role}
资历提示：{seniority}
行业提示：{industry}
候选人简历（仅用于了解岗位方向，**禁止**据此反向推导 JD；只在该候选人简历里出现的工具/产品/行业词不得写进 JD）：
{units}

生成规则（必须逐条遵守）：
{rules}

输出结构（严格按此 JSON，不要添加额外字段）：
{schema}
"""

def call(model, prompt, max_tokens=8000):
    """按 protocol 分流：anthropic 走 SSE（长输出会被网关 502），openai 走普通请求。"""
    ep = model["endpoint"].rstrip("/")
    if model.get("protocol") != "anthropic":
        body = {"model": model["model"], "max_tokens": max_tokens,
                "messages": [{"role": "user", "content": prompt}], "stream": False}
        req = urllib.request.Request(ep + "/chat/completions", data=json.dumps(body).encode(),
                                     headers={"Content-Type": "application/json",
                                              "Authorization": "Bearer " + model["api_key"]})
        t0 = time.time()
        with urllib.request.urlopen(req, timeout=600) as r:
            raw = json.loads(r.read().decode())
        ch = raw.get("choices") or []
        return (ch[0].get("message") or {}).get("content", "") if ch else "", time.time() - t0
    
    body = {"model": model["model"], "max_tokens": max_tokens, "stream": True,
            "messages": [{"role": "user", "content": prompt}]}
    req = urllib.request.Request(ep + ("/messages" if ep.endswith("/v1") else "/v1/messages"),
                                 data=json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json", "x-api-key": model["api_key"],
                                          "anthropic-version": "2023-06-01"})
    t0 = time.time()
    buf = []
    with urllib.request.urlopen(req, timeout=600) as r:
        for raw in r:
            line = raw.decode("utf-8", "replace").strip()
            if not line.startswith("data:"):
                continue
            data = line[5:].strip()
            if data in ("[DONE]", ""):
                continue
            try:
                ev = json.loads(data)
            except Exception:
                continue
            if ev.get("type") == "content_block_delta":
                d = ev.get("delta") or {}
                if d.get("text"):
                    buf.append(d["text"])
    return "".join(buf), time.time() - t0

def segment(path):
    txt = open(path, encoding="utf-8").read()
    i = txt.find("步骤 2.2")
    j = txt.find("生成内容的后果", i)
    assert i > 0 and j > i
    return txt[i:j].strip()

def units_from(path, limit=2600):
    d = json.load(open(path, encoding="utf-8"))
    out = []
    h = d.get("header") or {}
    if h.get("name"):
        out.append(f"{h.get('name')} — {(h.get('headline') or {}).get('text','')}")
    for sec in d.get("sections") or []:
        out.append(f"# {sec.get('title') or sec.get('type')}")
        for e in sec.get("entries") or []:
            out.append(f"{e.get('organization') or e.get('institution') or ''} | {e.get('role') or e.get('credential') or ''} | {e.get('period') or ''}")
            for b in e.get("bullets") or []:
                out.append("- " + (b.get("text", "") if isinstance(b, dict) else str(b)))
    return "\n".join(out)[:limit]

def parse(t):
    i, j = t.find("{"), t.rfind("}")
    if i < 0: return None
    for cut in range(j, i, -1):
        try: return json.loads(t[i:cut+1])
        except Exception: continue
    return None

def report(tag, gj):
    if not gj:
        print(f"{tag}: 解析失败"); return {}
    def has(*keys):
        blob = json.dumps(gj, ensure_ascii=False)
        return all(k in blob for k in keys)
    kv = gj.get("keyword_variants") or []
    title_variants = []
    for v in kv:
        ct = (v.get("canonical_term") or "")
        if "总监" in ct or "产品负责人" in ct or "head" in ct.lower():
            title_variants = v.get("accepted_variants") or []
    print("=" * 68); print(tag)
    print(" role_title:", gj.get("role_title"), "| seniority:", gj.get("assumed_seniority"))
    for k in ("core_responsibilities", "core_qualifications", "preferred_qualifications", "tools_methods_and_domain_terms"):
        v = gj.get(k) or []
        print(f" {k}({len(v)}): " + " / ".join(str(x)[:30] for x in v))
    print(f" keyword_variants: {len(kv)} 组 | 标题变体: {title_variants}")
    blob = json.dumps(gj, ensure_ascii=False)
    print(" 检查: 0→1=%s 多区域/规模化=%s 预算/P&L=%s 团队规模=%s 敏捷/PRD/OKR=%s Jira/Figma/SQL=%s"
          % ("0到1" in blob or "0→1" in blob or "从0到1" in blob,
             ("多区域" in blob or "规模化" in blob),
             ("预算" in blob or "P&L" in blob),
             ("团队" in blob and ("人" in blob or "规模" in blob)),
             any(k in blob for k in ("敏捷", "PRD", "OKR", "Scrum")),
             any(k in blob for k in ("Jira", "Figma", "SQL", "Tableau"))))
    return gj

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--config", required=True)
    ap.add_argument("--model", default="claude-sonnet-5-5")
    ap.add_argument("--old", required=True)
    ap.add_argument("--new", required=True)
    ap.add_argument("--resume", required=True)
    ap.add_argument("--role", required=True)
    ap.add_argument("--seniority", default="未提供（按岗位推断并在 assumed_seniority 说明）")
    ap.add_argument("--industry", default="未提供（保持行业中立在 generation_assumptions 说明）")
    ap.add_argument("--out", default="design/jdbench/jdsec")
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    cfg = {m["id"]: m for m in json.load(open(a.config, encoding="utf-8"))["models"]}
    units = units_from(a.resume)
    for tag, path in (("A_old", a.old), ("B_new", a.new)):
        rules = segment(path)
        prompt = TASK.format(role=a.role, seniority=a.seniority, industry=a.industry,
                             units=units, rules=rules, schema=SCHEMA)
        txt, dt = call(cfg[a.model], prompt)
        open(os.path.join(a.out, f"{tag}.json.txt"), "w", encoding="utf-8").write(txt)
        gj = parse(txt)
        report(f"{tag} ({dt:.0f}s)", gj)
    print("\nsaved:", a.out)

if __name__ == "__main__":
    main()
