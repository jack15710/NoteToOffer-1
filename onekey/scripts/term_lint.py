#!/usr/bin/env python3
"""term_lint.py — PivotPath v4.0 术语表 lint（§6.7 定案版）

圆桌语境禁机器词（验收 grep 项，违例 = 验收阻断）：
  文件集（§6.7 定案）：
    - ios/PivotPath/Features/Resume/ 全部（含 v4 新建 RoundtableKit/、PolishView、RoundtableLiveView）
    - ios/PivotPath/Features/Me/PaywallView.swift
    - ios/PivotPath/Features/Growth/GrowthView.swift（深挖入口卡所在文件）
  豁免区（§1.5 不动 + §6.7 定案）：
    - 面试模块：Features/Interview/ 全部（InterviewTabView/InterviewReportView/InterviewRoomView 等，
      其既有「处理中/生成中/评估中」文案不属于本版回归面）
  模式（禁用词）：AI 评分|智能分析|处理中|生成中|分析中|多角色评估|优化建议|AI 提示|分析报告|检测报告|生成完毕|出分|打分完成
  负向断言：圆桌文件集对「评估中」零命中
  P7 语义断言（全局）：评判你|审判你|给你打分 零命中；「评审你」必须以「评审你的简历」形式出现（PCRE 评审你(?!的简历)）
  逐字文案豁免（精确串）：
    - 「纪要生成中…」（§6.2 宣判卡按钮逐字文案；含「生成中」为文档内已知冲突，按「产品文案一字不改」纪律豁免，
      豁免边界 = 该精确串本身，其余「生成中」用法照常命中）
    - 「不再投进黑洞」（§1.4 对外定位话术，明示 lint 豁免）
  占位符断言（§0）：字符串字面量中【】仅允许【定价待拍板】【英文名待定】两类；TODO/待补充/XXX 为阻断。

实现说明：只检 Swift 字符串字面量（先剥离注释——代码注释中的历史术语如「出分口」不是用户文案，
不属 §6.7「违例文案」范畴；这也是 v3 QA「用户可见文案无禁用词」同款语义）。
"""
import re, sys, glob, os

IOS_ROOT = os.environ.get("PP_IOS_ROOT", os.path.join(os.path.dirname(__file__), "../../ios/PivotPath"))

# §6.7 定案文件集（glob 相对 IOS_ROOT）
FILE_SET = [
    "Features/Resume/**/*.swift",
    "Features/Me/PaywallView.swift",
    "Features/Growth/GrowthView.swift",
]

BANNED = re.compile(r"AI\s*评分|智能分析|处理中|生成中|分析中|多角色评估|优化建议|AI\s*提示|分析报告|检测报告|生成完毕|出分|打分完成")
NEG_ASSESSING = re.compile(r"评估中")
P7_LITERAL = re.compile(r"评判你|审判你|给你打分")
P7_PCRE = re.compile(r"评审你(?!的简历)")
P7_SCOPE = "**/*.swift"  # P7 全局断言（圆桌语境评审对象 = 简历，不是人）

EXEMPT_EXACT = ["纪要生成中…", "不再投进黑洞"]
LEGAL_PLACEHOLDERS = {"定价待拍板", "英文名待定"}
PLACEHOLDER = re.compile(r"【([^】]{0,24})】")
BAD_TODO = re.compile(r"TODO|待补充|XXX")


def strip_swift_comments(src: str) -> str:
    """剥离 // 行注释与 /* */ 块注释（保留字符串字面量——注释里的术语不是用户文案）。"""
    out = []
    i, n = 0, len(src)
    while i < n:
        c = src[i]
        if c == "/" and i + 1 < n and src[i + 1] == "/":
            j = src.find("\n", i)
            i = n if j < 0 else j
            continue
        if c == "/" and i + 1 < n and src[i + 1] == "*":
            j = src.find("*/", i + 2)
            i = n if j < 0 else j + 2
            continue
        if c == '"':
            # 字符串字面量原样保留（含转义与插值——插值里的注释语法不属于注释）
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == '"':
                    break
                j += 1
            out.append(src[i:j + 1])
            i = j + 1
            continue
        out.append(c)
        i += 1
    return "".join(out)


def string_literals(src: str):
    """抽取字符串字面量（含行号）——只检用户可见文案。"""
    lits = []
    i, n = 0, len(src)
    line = 1
    while i < n:
        c = src[i]
        if c == "\n":
            line += 1
            i += 1
            continue
        if c == '"':
            if src.startswith('"""', i):
                j = src.find('"""', i + 3)
                seg = src[i + 3: j if j >= 0 else n]
                lit_line = line
                line += seg.count("\n")
                lits.append((lit_line, seg))
                i = (j + 3) if j >= 0 else n
                continue
            j = i + 1
            buf = []
            while j < n:
                if src[j] == "\\":
                    buf.append(src[j:j + 2])
                    j += 2
                    continue
                if src[j] == '"':
                    break
                buf.append(src[j])
                j += 1
            lits.append((line, "".join(buf)))
            i = j + 1
            continue
        i += 1
    return lits


def collect(patterns):
    files = set()
    for p in patterns:
        files.update(glob.glob(os.path.join(IOS_ROOT, p), recursive=True))
    return sorted(files)


def main():
    errors = []
    rt_files = collect(FILE_SET)
    if not rt_files:
        errors.append(f"文件集为空：{FILE_SET}（IOS_ROOT={IOS_ROOT}）")
    for f in rt_files:
        rel = os.path.relpath(f, IOS_ROOT)
        src = open(f, encoding="utf-8").read()
        stripped = strip_swift_comments(src)
        for line, lit in string_literals(stripped):
            # 逐字文案豁免（精确串替换后再匹配）
            probe = lit
            for ex in EXEMPT_EXACT:
                probe = probe.replace(ex, "")
            m = BANNED.search(probe)
            if m:
                errors.append(f"{rel}:{line} 禁用词「{m.group(0)}」：{lit[:60]}")
            m = NEG_ASSESSING.search(probe)
            if m:
                errors.append(f"{rel}:{line} 负向断言命中「评估中」：{lit[:60]}")
            for pm in PLACEHOLDER.finditer(lit):
                if pm.group(1) not in LEGAL_PLACEHOLDERS:
                    errors.append(f"{rel}:{line} 非法占位符【{pm.group(1)}】（仅【定价待拍板】【英文名待定】合法）：{lit[:60]}")
            if BAD_TODO.search(lit):
                errors.append(f"{rel}:{line} 阻断占位（TODO/待补充/XXX）：{lit[:60]}")

    # P7 全局断言（全部 Swift 文件，字符串字面量）
    for f in collect(["**/*.swift"]):
        rel = os.path.relpath(f, IOS_ROOT)
        src = open(f, encoding="utf-8").read()
        stripped = strip_swift_comments(src)
        for line, lit in string_literals(stripped):
            if P7_LITERAL.search(lit):
                errors.append(f"{rel}:{line} P7 违例（评判你/审判你/给你打分）：{lit[:60]}")
            m = P7_PCRE.search(lit)
            if m:
                errors.append(f"{rel}:{line} P7 违例（评审你必须接「的简历」——评审对象是简历不是人）：{lit[:60]}")

    if errors:
        print("❌ 术语 lint 未过（%d 处）：" % len(errors))
        for e in errors:
            print("  " + e)
        sys.exit(1)
    print("✅ 术语 lint：圆桌文件集 %d 文件 + P7 全局断言，禁用词零命中" % len(rt_files))


if __name__ == "__main__":
    main()
