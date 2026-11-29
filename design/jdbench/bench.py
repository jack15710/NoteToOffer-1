#!/usr/bin/env python3
"""JD Builder bench — 比较不同模型在"只造 JD 关键词宇宙"这件事上的质量。

用法：
  python3 design/jdbench/bench.py --base-url http://127.0.0.1:18085 \
      --token $(cat onekey/data/admin-token.txt) \
      --models deepseek-chat,qwen-plus,glm-5.3 --samples 3 --out design/jdbench/out

依赖：只要求服务端有 POST /api/admin/dev/llm（r118 开发端点，admin 鉴权）。
"""
import argparse, json, os, re, sys, time, urllib.request, urllib.error
from itertools import combinations

HERE = os.path.dirname(os.path.abspath(__file__))
BANNED_ZH = ["负责", "参与", "协助", "相关工作", "相关经验", "经验丰富", "沟通能力强", "团队合作", "有责任心", "能够独立完成"]
BANNED_EN = ["responsible for", "various", "related work", "as needed", "good communication", "team player"]

CASES = [
    {"id": "en-ai-pm-director", "lang": "en",
     "direction": "AI Product Management — Director level, enterprise AI platforms",
     "seniority": "Director / 10+ years", "industry": "Enterprise SaaS / consumer internet",
     "digest": "AI platform product leader: search, recommendation, generative BI, customer service, AIGC, agent management; 40+ projects across 4 regions; 15-person team."},
    {"id": "zh-ai-pm-director", "lang": "zh",
     "direction": "AI 产品总监（企业级 AI 平台 / 中台方向）",
     "seniority": "总监 / 10 年以上", "industry": "企业服务 / 互联网",
     "digest": "AI 平台产品负责人：搜索、推荐、生成式 BI、智能客服、AIGC、Agent 管理；四大区近 40 个项目；带 15 人团队。"},
    {"id": "en-growth-pm", "lang": "en",
     "direction": "Growth Product Manager, consumer subscription",
     "seniority": "Mid-level / 5–8 years", "industry": "Consumer subscription",
     "digest": "Growth PM: onboarding, pricing and packaging, lifecycle messaging, 40+ A/B tests, trial-to-paid 8.4%→10.3%."},
]


def render(tpl, case, jd=""):
    return (tpl.replace("{{DIRECTION}}", case["direction"])
               .replace("{{SENIORITY}}", case["seniority"])
               .replace("{{INDUSTRY}}", case["industry"])
               .replace("{{RESUME_DIGEST}}", case["digest"])
               .replace("{{JD}}", jd or "(none)")
               .replace("{{LANG}}", case["lang"]))


def call(base, token, model, prompt, max_tokens=3000, temperature=0.2):
    req = urllib.request.Request(
        base.rstrip("/") + "/api/admin/dev/llm",
        data=json.dumps({"model_id": model, "prompt": prompt,
                         "temperature": temperature, "max_tokens": max_tokens}).encode(),
        headers={"Content-Type": "application/json", "Authorization": "Bearer " + token})
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=180) as r:
            body = json.loads(r.read().decode())
    except urllib.error.HTTPError as e:
        return None, time.time() - t0, f"HTTP {e.code}: {e.read()[:200].decode(errors='replace')}"
    except Exception as e:
        return None, time.time() - t0, f"{type(e).__name__}: {e}"
    if not body.get("ok", True):
        return None, time.time() - t0, str(body)[:200]
    return (body.get("data") or {}).get("text", ""), time.time() - t0, None


def parse_json(text):
    if not text:
        return None
    s = text.strip()
    s = re.sub(r"^```(json)?|```$", "", s, flags=re.M).strip()
    i, j = s.find("{"), s.rfind("}")
    if i < 0 or j <= i:
        return None
    try:
        return json.loads(s[i:j + 1])
    except Exception:
        return None


def terms_of(u):
    out = set()
    for tier in ("must_have", "common", "adjacent"):
        for t in (u.get("tiers") or {}).get(tier) or []:
            term = (t.get("term") or "").strip().lower()
            if term:
                out.add(term)
    return out


def validate(u, case):
    """返回 (ok, [errors])"""
    errs = []
    if not isinstance(u, dict):
        return False, ["not an object"]
    tiers = u.get("tiers") or {}
    counts = {k: len(tiers.get(k) or []) for k in ("must_have", "common", "adjacent")}
    total = sum(counts.values())
    if not (28 <= total <= 40):
        errs.append(f"total terms {total} not in 28..40")
    lo_hi = {"must_have": (8, 12), "common": (8, 12), "adjacent": (6, 10)}
    for k, (lo, hi) in lo_hi.items():
        if not (lo <= counts[k] <= hi):
            errs.append(f"{k} {counts[k]} not in {lo}..{hi}")
    banned = BANNED_ZH + BANNED_EN
    for tier in ("must_have", "common", "adjacent"):
        for t in tiers.get(tier) or []:
            term = (t.get("term") or "").strip()
            if not term:
                errs.append("empty term"); continue
            low = term.lower()
            for b in banned:
                if b in low:
                    errs.append(f"banned word in {term!r}: {b}")
            vs = t.get("variants") or []
            if not (1 <= len(vs) <= 3):
                errs.append(f"{term!r} has {len(vs)} variants")
            if case["lang"] == "zh" and not (t.get("surface_zh") or "").strip():
                errs.append(f"{term!r} missing surface_zh")
            w = t.get("weight")
            if not isinstance(w, int) or not (1 <= w <= 3):
                errs.append(f"{term!r} bad weight {w!r}")
    return (len(errs) == 0), errs


def has_cjk(s):
    return any("\u4e00" <= ch <= "\u9fff" for ch in (s or ""))


def is_ascii(s):
    return bool(s) and all(ord(ch) < 128 for ch in s)


CATS = {"skill", "tool", "domain", "scope", "seniority", "outcome"}


def validate_v2(u, case):
    errs = []
    if not isinstance(u, dict):
        return False, ["not an object"]
    tiers = u.get("tiers") or {}
    want = {"must_have": 10, "common": 10, "adjacent": 8}
    banned = BANNED_ZH + BANNED_EN
    for tier, n in want.items():
        arr = tiers.get(tier) or []
        if len(arr) != n:
            errs.append(f"{tier} has {len(arr)} terms, need exactly {n}")
        for t in arr:
            term = t.get("term") or ""
            if not is_ascii(term):
                errs.append(f"term not ASCII: {term!r}")
            if "/" in term or "／" in term:
                errs.append(f"term has slash: {term!r}")
            if not has_cjk(t.get("surface_zh") or ""):
                errs.append(f"surface_zh missing CJK: {term!r}")
            vs = t.get("variants") or []
            if len(vs) != 2 or not all(is_ascii(v) for v in vs):
                errs.append(f"variants must be 2 ASCII: {term!r}")
            if t.get("category") not in CATS:
                errs.append(f"bad category: {term!r}")
            if t.get("weight") not in (1, 2, 3):
                errs.append(f"bad weight: {term!r}")
            if not (t.get("why") or "").strip():
                errs.append(f"missing why: {term!r}")
            low = term.lower()
            for b in banned:
                if b in low:
                    errs.append(f"banned word: {term!r}")
    return (len(errs) == 0), errs


def jaccard(a, b):
    if not a or not b:
        return 0.0
    return len(a & b) / len(a | b)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base-url", default="http://127.0.0.1:18085")
    ap.add_argument("--token", required=True)
    ap.add_argument("--models", default="deepseek-chat")
    ap.add_argument("--samples", type=int, default=3)
    ap.add_argument("--out", default=os.path.join(HERE, "out"))
    ap.add_argument("--resume-file", help="用真实简历 JSON 覆盖用例的 digest")
    ap.add_argument("--only-case", help="只跑指定 case id")
    ap.add_argument("--prompt-file", help="指定提示词文件（默认按语言选）")
    ap.add_argument("--schema", choices=["v1", "v2"], default="v1")
    ap.add_argument("--retries", type=int, default=0)
    ap.add_argument("--temperature", type=float, default=0.2)
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args()

    os.makedirs(args.out, exist_ok=True)
    models = [m.strip() for m in args.models.split(",") if m.strip()]
    report = {"base_url": args.base_url, "samples": args.samples, "cases": []}

    if args.resume_file:
        data = json.load(open(args.resume_file, encoding="utf-8"))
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
        blob = "\n".join(x for x in lines if x)
        for c in CASES:
            c["digest"] = blob[:6000]

    for case in CASES:
        if args.only_case and case["id"] != args.only_case:
            continue
        if args.prompt_file:
            tpl_path = args.prompt_file
        else:
            tpl_path = os.path.join(HERE, "jd_prompt_zh.txt" if case["lang"] == "zh" else "jd_prompt_en.txt")
        tpl = open(tpl_path, encoding="utf-8").read()
        prompt = render(tpl, case)
        if args.dry_run:
            print(f"[dry-run] {case['id']}: prompt {len(prompt)} chars")
            continue
        case_rep = {"id": case["id"], "lang": case["lang"], "models": {}}
        for model in models:
            runs, texts = [], []
            for k in range(args.samples):
                p_cur, total_dt, attempts = prompt, 0.0, 0
                while True:
                    txt, dt, err = call(args.base_url, args.token, model, p_cur,
                                        temperature=args.temperature)
                    total_dt += dt
                    attempts += 1
                    u = parse_json(txt) if txt else None
                    if args.schema == "v2":
                        ok, errs = validate_v2(u, case) if u else (False, [err or "empty/unparseable"])
                    else:
                        ok, errs = validate(u, case) if u else (False, [err or "empty/unparseable"])
                    if ok or attempts > args.retries:
                        break
                    p_cur = prompt + "\n\n【上次输出不合法，错误】\n- " + "\n- ".join(errs[:8]) + \
                            "\n请只修正上述问题，重新输出完整 JSON（不要解释）。"
                dt = total_dt
                runs.append({"ok": ok, "errors": errs[:6], "secs": round(dt, 1),
                             "terms": len(terms_of(u)) if u else 0,
                             "raw_chars": len(txt or "")})
                texts.append(terms_of(u) if u else set())
                fn = os.path.join(args.out, f"{case['id']}__{model}__{k}.txt")
                open(fn, "w", encoding="utf-8").write(txt or (err or ""))
            pairs = [jaccard(a, b) for a, b in combinations([t for t in texts if t], 2)]
            case_rep["models"][model] = {
                "valid_rate": round(sum(1 for r in runs if r["ok"]) / len(runs), 3),
                "runs": runs,
                "drift_mean_jaccard": round(sum(pairs) / len(pairs), 3) if pairs else None,
                "avg_secs": round(sum(r["secs"] for r in runs) / len(runs), 1),
            }
        report["cases"].append(case_rep)
        print(f"{case['id']}: " + ", ".join(
            f"{m} valid={v['valid_rate']} drift={v['drift_mean_jaccard']} {v['avg_secs']}s"
            for m, v in case_rep["models"].items()))

    if not args.dry_run:
        with open(os.path.join(args.out, "report.json"), "w", encoding="utf-8") as f:
            json.dump(report, f, ensure_ascii=False, indent=1)
        print("report:", os.path.join(args.out, "report.json"))


if __name__ == "__main__":
    main()
