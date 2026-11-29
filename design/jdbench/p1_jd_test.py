#!/usr/bin/env python3
"""p1_jd_test.py — 离线对照 P1 提示词的 generated_jd 质量（只用文本型调用，不碰服务端）。

用法：
  python3 design/jdbench/p1_jd_test.py --config <config.json> \
     --old /tmp/p1_zh_v2_backup.txt --new /tmp/p1_zh_v3.txt \
     --resume design/fixtures/real-zh.json --role 产品总监 --out design/jdbench/p1jd
"""
import argparse, json, os, re, time, urllib.request

def call(model, prompt, max_tokens=100000):
    ep = model["endpoint"].rstrip("/")
    key = model["api_key"]
    mid = model["model"]
    body = {"model": mid, "max_tokens": max_tokens, "messages": [{"role": "user", "content": prompt}]}
    req = urllib.request.Request(ep + ("/messages" if ep.endswith("/v1") else "/v1/messages"),
                                 data=json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json", "x-api-key": key,
                                          "anthropic-version": "2023-06-01"})
    t0 = time.time()
    with urllib.request.urlopen(req, timeout=900) as r:
        raw = json.loads(r.read().decode())
    txt = "".join(c.get("text", "") for c in raw.get("content") or [])
    return txt, time.time() - t0, raw.get("stop_reason")

def units_from(path):
    d = json.load(open(path, encoding="utf-8"))
    out, n = [], 0
    def add(kind, text):
        nonlocal n
        n += 1
        out.append(f"[R{n:03d}] {kind}{text}")
    h = d.get("header") or {}
    name = h.get("name") or ""
    hl = (h.get("headline") or {}).get("text") or ""
    if name or hl:
        add("# ", f"{name} — {hl}".strip(" —"))
    for sec in d.get("sections") or []:
        add("# ", sec.get("title") or sec.get("type") or "")
        for it in sec.get("items") or []:
            add("- ", it.get("text", "") if isinstance(it, dict) else str(it))
        for e in sec.get("entries") or []:
            org = e.get("organization") or e.get("institution") or ""
            role = e.get("role") or e.get("credential") or ""
            per = e.get("period") or ""
            add("", f"{org} | {role} | {per}".strip(" |"))
            for b in e.get("bullets") or []:
                add("- ", b.get("text", "") if isinstance(b, dict) else str(b))
            for b in e.get("summary") or []:
                add("- ", b.get("text", "") if isinstance(b, dict) else str(b))
            for b in e.get("details") or []:
                add("", str(b))
        for g in sec.get("groups") or []:
            for it in g.get("items") or []:
                add("- ", it.get("text", "") if isinstance(it, dict) else str(it))
    return "\n".join(out)

def run(prompt_body, units, role, model):
    prompt = prompt_body + f"""

==================================================
INPUTS
RESUME_UNITS:
{units}

TARGET_ROLE: {role}
JD: (none supplied)
REPORT_LANGUAGE: zh
RESUME_LANGUAGE: zh
OUTPUT_LANGUAGE: zh
EXTERNAL_RESEARCH_AUTHORIZED: NO
"""
    return call(model, prompt)

def extract(txt):
    i, j = txt.find("{"), txt.rfind("}")
    if i < 0: return None
    try: return json.loads(txt[i:j+1])
    except Exception:
        # 容错：截到最后一个完整的大括号
        for cut in range(j, i, -1):
            try: return json.loads(txt[i:cut+1])
            except Exception: continue
    return None

def summarize(u, label):
    jdb = (u or {}).get("job_description_basis") or {}
    gj = jdb.get("generated_jd") or {}
    reqs = (u or {}).get("job_requirements") or []
    from collections import Counter
    cls = Counter(r.get("classification") for r in reqs)
    print("="*70); print(label)
    print(" role_title:", gj.get("role_title"), "| seniority:", gj.get("assumed_seniority"))
    for k in ("core_responsibilities","core_qualifications","preferred_qualifications","tools_methods_and_domain_terms"):
        v = gj.get(k) or []
        print(f" {k}({len(v)}): " + " / ".join(str(x)[:34] for x in v))
    kv = gj.get("keyword_variants") or []
    print(f" keyword_variants: {len(kv)} 组")
    print(" requirements:", len(reqs), dict(cls))
    return gj, reqs

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--config", required=True)
    ap.add_argument("--model", default="claude-sonnet-5-5")
    ap.add_argument("--old", required=True)
    ap.add_argument("--new", required=True)
    ap.add_argument("--resume", required=True)
    ap.add_argument("--role", required=True)
    ap.add_argument("--out", default="design/jdbench/p1jd")
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    cfg = {m["id"]: m for m in json.load(open(a.config, encoding="utf-8"))["models"]}
    model = cfg[a.model]
    units = units_from(a.resume)
    open(os.path.join(a.out, "units.txt"), "w", encoding="utf-8").write(units)
    print(f"units: {len(units)} chars")
    for tag, path in (("OLD", a.old), ("NEW", a.new)):
        body = open(path, encoding="utf-8").read()
        txt, dt, stop = run(body, units, a.role, model)
        open(os.path.join(a.out, f"{tag}.txt"), "w", encoding="utf-8").write(txt)
        u = extract(txt)
        print(f"\n{tag}: {dt:.0f}s stop={stop} chars={len(txt)} parsed={bool(u)}")
        if u: summarize(u, f"{tag} generated_jd")
    print("\nsaved to", a.out)

if __name__ == "__main__":
    main()
