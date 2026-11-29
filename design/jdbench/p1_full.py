#!/usr/bin/env python3
"""p1_full.py — 用用户自己的模型测试平台（SSE）跑完整 P1，对比下游产出。

平台：POST http://127.0.0.1:8000/api/chat  {"id": "<model-id>", "prompt": "..."} → SSE
比较：generated_jd / job_requirements / requirement_alignment / revision_operations / keyword_plan / findings
"""
import argparse, json, os, sys, time, urllib.request

def units_from(path, limit=4000):
    d = json.load(open(path, encoding="utf-8"))
    out, n = [], 0
    def add(kind, text):
        nonlocal n
        n += 1
        out.append(f"[R{n:03d}] {kind}{text}")
    h = d.get("header") or {}
    add("# ", f"{(h.get('name') or '')} — {((h.get('headline') or {}).get('text') or '')}".strip(" —"))
    for sec in d.get("sections") or []:
        add("# ", sec.get("title") or sec.get("type") or "")
        for it in sec.get("items") or []:
            add("- ", it.get("text", "") if isinstance(it, dict) else str(it))
        for e in sec.get("entries") or []:
            add("", f"{e.get('organization') or e.get('institution') or ''} | {e.get('role') or e.get('credential') or ''} | {e.get('period') or ''}".strip(" |"))
            for b in e.get("bullets") or []:
                add("- ", b.get("text", "") if isinstance(b, dict) else str(b))
            for b in e.get("summary") or []:
                add("- ", b.get("text", "") if isinstance(b, dict) else str(b))
            for b in e.get("details") or []:
                add("", str(b))
        for g in sec.get("groups") or []:
            for it in g.get("items") or []:
                add("- ", it.get("text", "") if isinstance(it, dict) else str(it))
    return "\n".join(out)[:limit]

def direct_chat(model, prompt, timeout=900):
    """直连 anthropic SSE（平台流式会丢块，这里自己拼）。"""
    ep = model["endpoint"].rstrip("/")
    body = {"model": model["model"], "max_tokens": 100000, "stream": True,
            "messages": [{"role": "user", "content": prompt}]}
    req = urllib.request.Request(ep + ("/messages" if ep.endswith("/v1") else "/v1/messages"),
                                 data=json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json",
                                          "x-api-key": model["api_key"],
                                          "anthropic-version": "2023-06-01"})
    buf, t0 = [], time.time()
    with urllib.request.urlopen(req, timeout=timeout) as r:
        for raw in r:
            line = raw.decode("utf-8", "replace").strip()
            if not line.startswith("data:"):
                continue
            try:
                ev = json.loads(line[5:].strip())
            except Exception:
                continue
            if ev.get("type") == "content_block_delta":
                buf.append((ev.get("delta") or {}).get("text") or "")
    return "".join(buf), time.time() - t0, None

def sse_chat(model_id, prompt, timeout=900):
    body = json.dumps({"id": model_id, "prompt": prompt}).encode()
    req = urllib.request.Request("http://127.0.0.1:8000/api/chat", data=body,
                                 headers={"Content-Type": "application/json"})
    buf, usage, t0 = [], None, time.time()
    with urllib.request.urlopen(req, timeout=timeout) as r:
        for raw in r:
            line = raw.decode("utf-8", "replace").strip()
            if not line.startswith("data:"):
                continue
            try:
                ev = json.loads(line[5:].strip())
            except Exception:
                continue
            if ev.get("type") == "delta":
                buf.append(ev.get("text") or "")
            elif ev.get("type") == "done":
                usage = ev.get("usage")
            elif ev.get("type") == "error":
                raise RuntimeError(f"model error: {ev.get('error')}")
    return "".join(buf), time.time() - t0, usage

def extract(txt):
    i, j = txt.find("{"), txt.rfind("}")
    if i < 0: return None
    for cut in range(j, i, -1):
        try: return json.loads(txt[i:cut+1])
        except Exception: continue
    return None

def summarize(tag, u, dt, usage):
    if not u:
        print(f"{tag}: 解析失败 ({dt:.0f}s)"); return
    jdb = u.get("job_description_basis") or {}
    gj = jdb.get("generated_jd") or {}
    reqs = u.get("job_requirements") or []
    ops = u.get("revision_operations") or []
    kp = u.get("keyword_plan") or {}
    findings = u.get("consolidated_findings") or []
    qs = u.get("candidate_questions") or []
    from collections import Counter
    print("=" * 70); print(f"{tag}  ({dt:.0f}s, {usage})")
    print(f" generated_jd: resp={len(gj.get('core_responsibilities') or [])} qual={len(gj.get('core_qualifications') or [])} "
          f"pref={len(gj.get('preferred_qualifications') or [])} terms={len(gj.get('tools_methods_and_domain_terms') or [])} "
          f"variants={len(gj.get('keyword_variants') or [])}")
    print(f" job_requirements: {len(reqs)} {dict(Counter(r.get('classification') for r in reqs))}")
    print(f" revision_operations: {len(ops)}")
    if ops:
        print("   ops by op:", dict(Counter(o.get("op") for o in ops)))
        for o in ops[:3]:
            print("   -", o.get("op"), "|", (o.get("reason") or "")[:70])
    print(f" keyword_plan: to_add={len(kp.get('terms_to_add_or_strengthen') or [])} "
          f"not_claim={len(kp.get('terms_not_to_claim_without_evidence') or [])}")
    print(f" findings={len(findings)} questions={len(qs)}")
    for f in findings[:3]:
        print("   *", (f.get("finding") or f.get("description") or "")[:80])

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--prompt", required=True)
    ap.add_argument("--model", required=True)
    ap.add_argument("--resume", required=True)
    ap.add_argument("--role", required=True)
    ap.add_argument("--tag", required=True)
    ap.add_argument("--out", default="design/jdbench/p1full")
    ap.add_argument("--direct-config", help="给定时走直连（anthropic 流式），否则走本地平台")
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    body = open(a.prompt, encoding="utf-8").read()
    units = units_from(a.resume)
    prompt = body + f"""

==================================================
INPUTS
RESUME_UNITS:
{units}

TARGET_ROLE: {a.role}
JD: (none supplied)
REPORT_LANGUAGE: zh
RESUME_LANGUAGE: zh
OUTPUT_LANGUAGE: zh
EXTERNAL_RESEARCH_AUTHORIZED: NO
"""
    if a.direct_config:
        models = {m["id"]: m for m in json.load(open(a.direct_config, encoding="utf-8"))["models"]}
        txt, dt, usage = direct_chat(models[a.model], prompt)
    else:
        txt, dt, usage = sse_chat(a.model, prompt)
    open(os.path.join(a.out, f"{a.tag}.txt"), "w", encoding="utf-8").write(txt)
    u = extract(txt)
    print(f"{a.tag}: {dt:.0f}s chars={len(txt)} parsed={bool(u)}")
    if u:
        summarize(a.tag, u, dt, usage)
    else:
        print(txt[:400])

if __name__ == "__main__":
    main()
