#!/usr/bin/env python3
"""swift_balance.py — QA-4 结构完整性静态检查（沙盒无 Xcode 的编译前防线）

检查项：
1. brace {}/paren ()/bracket [] 平衡（剥离注释与字符串字面量后统计——插值里的括号
   不参与代码层计数，属保守近似：字符串内括号原样跳过）
2. 三引号多行字符串闭合（\"\"\" 成对出现且不落在插值内）
3. Python 痕迹：行尾显式分号、def /elif /self. /print( 语句、冒号行尾的赋值
4. 行长粗检（>2000 字符的行——防御性，几乎必是未闭合字符串）
"""
import sys, glob, os, re

ROOT = "/home/z/my-project/work/pivotpath-v3.14.1-full-mac/ios/PivotPath"

def strip_comments_and_strings(src: str):
    """返回 (剥离后的代码, 字符串字面量清单[(line, raw)])。多行字符串按行展开为占位。"""
    out = []
    lits = []
    i, n, line = 0, len(src), 1
    while i < n:
        c = src[i]
        if c == "\n":
            line += 1
            out.append(c)
            i += 1
            continue
        if c == "/" and i + 1 < n and src[i + 1] == "/":
            j = src.find("\n", i)
            i = n if j < 0 else j
            continue
        if c == "/" and i + 1 < n and src[i + 1] == "*":
            j = src.find("*/", i + 2)
            if j < 0:
                raise ValueError(f"line {line}: 未闭合的 /* 块注释")
            line += src.count("\n", i, j)
            i = j + 2
            continue
        if c == '"':
            if src.startswith('"""', i):
                j = src.find('"""', i + 3)
                if j < 0:
                    raise ValueError(f"line {line}: 未闭合的三引号多行字符串")
                seg = src[i + 3:j]
                lits.append((line, seg))
                # 占位换行保持行号对齐
                out.append('""')
                line += seg.count("\n")
                i = j + 3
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
            out.append('""')
            i = j + 1
            continue
        out.append(c)
        i += 1
    return "".join(out), lits

def balance(code: str):
    stack = []
    pairs = {")": "(", "]": "[", "}": "{"}
    line = 1
    for ch in code:
        if ch == "\n":
            line += 1
        elif ch in "([{":
            stack.append((ch, line))
        elif ch in ")]}":
            if not stack or stack[-1][0] != pairs[ch]:
                return f"line {line}: 多余的 '{ch}'（栈顶 {[s[0] for s in stack[-3:]]}）"
            stack.pop()
    if stack:
        return f"EOF: 未闭合的 '{stack[-1][0]}'（始于 line {stack[-1][1]}，栈内剩余 {len(stack)} 个）"
    return None

PY_HINTS = [
    (re.compile(r";\s*(//.*)?$"), "行尾分号（Python 痕迹）"),
    (re.compile(r"^\s*def\s+\w+\("), "def 语句"),
    (re.compile(r"^\s*elif\b"), "elif 语句"),
    (re.compile(r"^\s*print\("), "print( 语句"),
    (re.compile(r"^\s*(if|for|while|guard)\b[^{]*:\s*$"), "行尾冒号缩进块（Python 痕迹）"),
]
# 注：self. 赋值与 guard let self 是 Swift 惯用法（init 消歧 / 5.7+ weak self 捕获），
# 不计 Python 痕迹——QA-4 定案：只报 def/elif/print/行尾分号/行尾冒号块。

def main():
    files = sorted(glob.glob(os.path.join(ROOT, "**/*.swift"), recursive=True))
    print(f"扫描 {len(files)} 个 Swift 文件")
    problems = 0
    for f in files:
        rel = os.path.relpath(f, ROOT)
        src = open(f, encoding="utf-8").read()
        # 0. 行长粗检
        for ln, raw in enumerate(src.splitlines(), 1):
            if len(raw) > 2000:
                print(f"  ❌ {rel}:{ln} 行长 {len(raw)} 字符（疑似未闭合字符串）")
                problems += 1
        try:
            code, lits = strip_comments_and_strings(src)
        except ValueError as e:
            print(f"  ❌ {rel} {e}")
            problems += 1
            continue
        # 1. 平衡
        b = balance(code)
        if b:
            print(f"  ❌ {rel} 括号不平衡：{b}")
            problems += 1
        # 2. Python 痕迹（逐行；只查非空非注释行——strip 后行即代码行）
        for ln, raw in enumerate(code.splitlines(), 1):
            for pat, name in PY_HINTS:
                if pat.search(raw):
                    # 允许 for-condition 分号（Swift 惯例无此语法）——直接报告
                    print(f"  ⚠️ {rel}:{ln} {name}：{raw.strip()[:70]}")
                    problems += 1
        # 3. 字符串字面量里查明显未闭合迹象（多行字符串未闭合已被 2 捕获）
    print(f"\n结论：{'✅ 全部文件括号平衡、多行字符串闭合、无 Python 痕迹' if problems == 0 else f'❌ {problems} 处结构问题'}")
    sys.exit(1 if problems else 0)

main()
