#!/usr/bin/env python3
"""r45f：扫描 Swift 源码里的 L10n("...") key，列出 zh-Hans.json 缺失项（不阻断构建）。
用法：python3 ios/PivotPath/scripts/check_l10n_missing.py [--fail]
"""
import json, os, re, sys
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ZH = os.path.join(ROOT, "Resources/Localization/zh-Hans.json")
PAT = re.compile(r'L10n\(\s*"((?:[^"\\]|\\.)*)"')

def main():
    zh = json.load(open(ZH, encoding="utf-8"))
    missing = {}
    for dirpath, _, files in os.walk(ROOT):
        if "/Resources/" in dirpath:
            continue
        for fn in files:
            if not fn.endswith(".swift"):
                continue
            p = os.path.join(dirpath, fn)
            for i, line in enumerate(open(p, encoding="utf-8"), 1):
                for m in PAT.finditer(line):
                    k = m.group(1).replace('\\"', '"').replace("\\n", "\n")
                    if k and k not in zh:
                        missing.setdefault(k, []).append(f"{os.path.relpath(p, ROOT)}:{i}")
    for k in sorted(missing):
        print(f"{k}\n    " + ", ".join(missing[k][:3]))
    print(f"\nMissing zh keys: {len(missing)}")
    if "--fail" in sys.argv and missing:
        sys.exit(1)

if __name__ == "__main__":
    main()
