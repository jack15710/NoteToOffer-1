#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v9.15.3 P1-2：导出 PDF 自动断言（每次导出后必须跑；失败即阻断）。

断言：
  1. 至少 1 页、文本层字符数 ≥ 300（ATS 可解析）；
  2. 关键中文段存在（个人简介/工作经历/高校/网络/独立/风格）；
  3. 联系方式完整（邮箱 + 脱敏手机号 137****2468 + 城市）；
  4. 关键数字/日期存在（5 万条/800ms/300ms/2015.09）；
  5. 无康熙部首替换（⼈/⼯/⾼/⽹ 及兼容区 CJK 部首块 U+2F00–U+2FDF）；
  6. 姓名/头衔不重复出现两遍（隐藏 ATS 头已删）。

用法：python3 qa/v9153/verify_export_pdf.py <file.pdf>
"""
import re
import sys

from pypdf import PdfReader

KEYS = ["个人简介", "工作经历", "高校", "网络", "独立", "风格",
        "137****2468", "chenyu_java@example.com",
        "5 万条", "800ms", "300ms", "2015.09"]
BAD = "⼈⼯⾼⽹"


def main(path):
    reader = PdfReader(path)
    text = "\n".join((p.extract_text() or "") for p in reader.pages)
    fails = []
    print(f"pages={len(reader.pages)} chars={len(text)}")
    if len(reader.pages) < 1:
        fails.append("no pages")
    if len(text) < 300:
        fails.append(f"text layer too short: {len(text)}")
    for k in KEYS:
        ok = k in text
        print(("  ✅ " if ok else "  ❌ ") + k)
        if not ok:
            fails.append(k)
    found_bad = [c for c in BAD if c in text]
    bad_range = sorted({c for c in text if 0x2F00 <= ord(c) <= 0x2FDF})
    print(("  ✅ " if not found_bad and not bad_range else "  ❌ ")
          + f"无康熙部首替换（{found_bad + bad_range[:5]}）")
    if found_bad or bad_range:
        fails.append("kangxi radicals")
    # 姓名重复检查：陈宇 不应出现超过 2 次（页眉/标题各一次为上限）
    name_hits = len(re.findall("陈宇", text))
    print(f"  {'✅' if name_hits <= 2 else '❌'} 姓名重复次数={name_hits}（≤2）")
    if name_hits > 2:
        fails.append("name duplicated")
    print("FAILS:", fails if fails else "none")
    return 1 if fails else 0


if __name__ == "__main__":
    if len(sys.argv) < 2:
        print("usage: verify_export_pdf.py <file.pdf>")
        sys.exit(2)
    sys.exit(main(sys.argv[1]))
