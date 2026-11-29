#!/usr/bin/env python3
"""direct.py — 直接用用户的模型配置（含 Key）跑 JD Builder 对比。

Key 只从 config.json 运行时读取，不写进仓库、不打印。
用法：
  python3 design/jdbench/direct.py --config "/path/config.json" \
      --models claude-sonnet-5-5,DeepSeek-V4.1-Flash-1017 \
      --prompt design/jdbench/jd_prompt_en_v5.txt \
      --resume design/fixtures/real-en.json --lang en \
      --direction "AI Product Management — Director level, enterprise AI platforms" \
      --seniority "Director / 10+ years" --industry "Enterprise SaaS / consumer internet" \
      --out design/jdbench/out-en
"""
import argparse, json, os, re, sys, time, urllib.request, urllib.error

BANNED = ["responsible for", "various", "related work", "as needed", "good communication", "team player",
          "负责", "参与", "协助", "相关工作", "相关经验", "经验丰富", "沟通能力强", "团队合作"]


def load_models(path):
    d = json.load(open(path, encoding="utf-8"))
    return {m["id"]: m for m in d.get("models", [])}


def digest_from(path, limit=6000):
    data = json.load(open(path, encoding="utf-8"))
    lines = []
    hl = (data.get("header") or {}).get("headline") or {}
    if isinstance(hl, dict) and hl.get("text"):
        lines.append(hl["text"])
    for sec in data.get("sections") or []:
        for it in sec.get("items") or []:
            lines.append(it.get("text", "") if isinstance(it, dict) else str(it))
        for e in sec.get("entries") or []:
            for b in e.get("bullets") or []:
                lines.append(b.get("text", "") if isinstance(b, dict) else str(b))
            for b in e.get("details") or []:
                lines.append(str(b))
        for g in sec.get("groups") or []:
            for it in g.get("items") or []:
                lines.append(it.get("text", "") if isinstance(it, dict) else str(it))
    return "\n".join(x for x in lines if x)[:limit]


def call(model, prompt, max_tokens=16000, temperature=0.0):
    ep = (model.get("endpoint") or "").rstrip("/")
    key = model.get("api_key") or ""
    mid = model.get("model") or model["id"]
    params = model.get("params") or {}
    if model.get("protocol") == "anthropic":
        url = ep + "/v1/messages" if not ep.endswith("/v1") else ep + "/messages"
        # 新模型已弃用 temperature，传了会 400
        body = {"model": mid, "max_tokens": max_tokens,
                "messages": [{"role": "user", "content": prompt}]}
        headers = {"Content-Type": "application/json", "x-api-key": key, "anthropic-version": "2023-06-01"}
    else:
        url = ep + "/chat/completions"
        body = {"model": mid, "messages": [{"role": "user", "content": prompt}],
                "max_tokens": max_tokens, "temperature": temperature, "stream": False}
        headers = {"Content-Type": "application/json", "Authorization": "Bearer " + key}
    req = urllib.request.Request(url, data=json.dumps(body).encode(), headers=headers)
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=180) as r:
            raw = json.loads(r.read().decode())
    except urllib.error.HTTPError as e:
        return None, time.time() - t0, f"HTTP {e.code}: {e.read()[:300].decode(errors='replace')}"
    except Exception as e:
        return None, time.time() - t0, f"{type(e).__name__}: {e}"
    if model.get("protocol") == "anthropic":
        txt = "".join(c.get("text", "") for c in raw.get("content") or [])
    else:
        ch = raw.get("choices") or []
        txt = (ch[0].get("message") or {}).get("content", "") if ch else ""
    return txt, time.time() - t0, None


def parse(txt):
    if not txt:
        return None
    i, j = txt.find("{"), txt.rfind("}")
    if i < 0 or j <= i:
        return None
    try:
        return json.loads(txt[i:j + 1])
    except Exception:
        return None


def terms(u):
    out = {}
    for tier in ("must_have", "common", "adjacent"):
        for t in (u.get("tiers") or {}).get(tier) or []:
            k = (t.get("term") or "").strip().lower()
            if k:
                out[k] = dict(t, _tier=tier)
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--config", required=True)
    ap.add_argument("--models", required=True)
    ap.add_argument("--prompt", required=True)
    ap.add_argument("--resume", required=True)
    ap.add_argument("--lang", default="en")
    ap.add_argument("--direction", required=True)
    ap.add_argument("--seniority", default="")
    ap.add_argument("--industry", default="")
    ap.add_argument("--jd", default="")
    ap.add_argument("--out", default="design/jdbench/out-en")
    ap.add_argument("--max-tokens", type=int, default=16000)
    args = ap.parse_args()

    models = load_models(args.config)
    tpl = open(args.prompt, encoding="utf-8").read()
    prompt = (tpl.replace("{{DIRECTION}}", args.direction)
                 .replace("{{SENIORITY}}", args.seniority)
                 .replace("{{SENIORITY_HINT}}", args.seniority)
                 .replace("{{INDUSTRY}}", args.industry)
                 .replace("{{INDUSTRY_HINT}}", args.industry)
                 .replace("{{RESUME_DIGEST}}", digest_from(args.resume))
                 .replace("{{JD}}", args.jd or "(none)")
                 .replace("{{LANG}}", args.lang))
    os.makedirs(args.out, exist_ok=True)
    result = {}
    for mid in [m.strip() for m in args.models.split(",") if m.strip()]:
        if mid not in models:
            print(f"!! model not in config: {mid}"); continue
        txt, dt, err = call(models[mid], prompt, max_tokens=args.max_tokens)
        open(os.path.join(args.out, mid + ".txt"), "w", encoding="utf-8").write(txt or (err or ""))
        u = parse(txt)
        ts = terms(u) if u else {}
        bad = []
        if u:
            for k, t in ts.items():
                if not (t.get("variants") or []):
                    bad.append(f"{k}: no variants")
                if len(t.get("variants") or []) > 3:
                    bad.append(f"{k}: {len(t['variants'])} variants")
                for b in BANNED:
                    if b in k:
                        bad.append(f"{k}: banned {b}")
            total = len((u.get("tiers") or {}).get("must_have") or []) + \
                    len((u.get("tiers") or {}).get("common") or []) + \
                    len((u.get("tiers") or {}).get("adjacent") or [])
        else:
            total = 0
        result[mid] = {"secs": round(dt, 1), "parse": bool(u), "terms": len(ts), "total": total,
                       "errors": bad[:6], "raw_chars": len(txt or ""), "err": err}
        print(f"{mid:32} {dt:5.1f}s parse={bool(u)} terms={len(ts)} issues={len(bad)} {err or ''}")

    # 词集对比
    ids = [m for m in result if result[m]["parse"]]
    if len(ids) >= 2:
        sets = {m: set(terms(parse(open(os.path.join(args.out, m + '.txt'), encoding='utf-8').read()))) for m in ids}
        base, other = ids[0], ids[1]
        shared = sets[base] & sets[other]
        print(f"\n{base} ∩ {other} = {len(shared)}")
        print(f"{base} only ({len(sets[base]-sets[other])}): " + ", ".join(sorted(sets[base] - sets[other])))
        print(f"{other} only ({len(sets[other]-sets[base])}): " + ", ".join(sorted(sets[other] - sets[base])))
        result["_diff"] = {"shared": len(shared), f"{base}_only": sorted(sets[base] - sets[other]),
                           f"{other}_only": sorted(sets[other] - sets[base])}
    json.dump(result, open(os.path.join(args.out, "compare.json"), "w", encoding="utf-8"),
              ensure_ascii=False, indent=1)
    print("\nsaved:", os.path.join(args.out, "compare.json"))


if __name__ == "__main__":
    main()
