#!/usr/bin/env python3
"""p1_diff.py — 对比两份完整 P1 输出的下游产出差异（改什么/补什么词/提了哪些问题）。"""
import argparse, json, os, sys
from collections import Counter

def extract(path):
    t = open(path, encoding="utf-8").read()
    i, j = t.find("{"), t.rfind("}")
    if i < 0: return None
    for cut in range(j, i, -1):
        try: return json.loads(t[i:cut+1])
        except Exception: continue
    return None

def norm(x):
    return " ".join(str(x).split()).strip().lower()

def load_ops(u):
    out = []
    for o in u.get("revision_operations") or []:
        out.append({
            "op": o.get("operation") or o.get("op") or o.get("type"),
            "target": o.get("target_source_id") or o.get("destination_source_id") or o.get("source_id") or "",
            "reason": norm(o.get("reason") or "")[:120],
            "text": norm(o.get("replacement_text") or "")[:120],
        })
    return out

def load_terms(u):
    kp = u.get("keyword_plan") or {}
    add = [norm(x if isinstance(x, str) else (x.get("term") or x.get("text") or ""))
           for x in (kp.get("terms_to_add_or_strengthen") or [])]
    ntc = [norm(x.split("：")[0].split(":")[0]) for x in (kp.get("terms_not_to_claim_without_evidence") or [])
           if isinstance(x, str)]
    return [t for t in add if t], [t for t in ntc if t]

def jac(a, b):
    a, b = set(a), set(b)
    return round(len(a & b) / len(a | b), 3) if a | b else 0.0

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--a", required=True, help="tag A 的输出 txt")
    ap.add_argument("--b", required=True, help="tag B 的输出 txt")
    ap.add_argument("--out", default="design/jdbench/p1full/diff.json")
    args = ap.parse_args()
    A, B = extract(args.a), extract(args.b)
    if not A or not B:
        print("解析失败:", bool(A), bool(B)); sys.exit(1)
    for tag, u, path in (("A", A, args.a), ("B", B, args.b)):
        ops = load_ops(u)
        add, ntc = load_terms(u)
        print(f"[{tag}] {os.path.basename(path)}")
        print(f"   ops={len(ops)} {dict(Counter(o['op'] for o in ops))}")
        print(f"   keyword_plan: add={len(add)} not_claim={len(ntc)}")
        print(f"   findings={len(u.get('consolidated_findings') or [])} questions={len(u.get('candidate_questions') or [])} "
              f"reqs={len(u.get('job_requirements') or [])}")
    oa, ob = load_ops(A), load_ops(B)
    ada, nta = load_terms(A); adb, ntb = load_terms(B)
    # 按 reason 文本重合近似比"改什么"
    ra = [o["reason"] for o in oa]; rb = [o["reason"] for o in ob]
    ta = [o["text"] for o in oa if o["text"]]; tb = [o["text"] for o in ob if o["text"]]
    print("\n=== 差异 ===")
    print(f"ops 数量 {len(oa)} vs {len(ob)} | reason 重合 Jaccard {jac(ra, rb)} | 改写文本重合 {jac(ta, tb)}")
    print(f"op 类型分布 A={dict(Counter(o['op'] for o in oa))} B={dict(Counter(o['op'] for o in ob))}")
    print(f"关键词补充：A={len(ada)} B={len(adb)} 重合 {jac(ada, adb)} | 无证据词：A={len(nta)} B={len(ntb)} 重合 {jac(nta, ntb)}")
    print("\nA 独有的改写理由:")
    for r in list(set(ra) - set(rb))[:6]: print("  -", r[:100])
    print("B 独有的改写理由:")
    for r in list(set(rb) - set(ra))[:6]: print("  -", r[:100])
    json.dump({"A": {"ops": len(oa), "add": len(ada), "ntc": len(nta)},
               "B": {"ops": len(ob), "add": len(adb), "ntc": len(ntb)},
               "jaccard": {"reason": jac(ra, rb), "text": jac(ta, tb), "add": jac(ada, adb), "ntc": jac(nta, ntb)}},
              open(args.out, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    print("\nsaved:", args.out)

if __name__ == "__main__":
    main()
