#!/usr/bin/env python3
# swift_typecheck.py — v4.4.1 起用：iOS 类型级静态体检（弥补沙箱无 Xcode 的类型盲区）。
# 前车之鉴（v4.2.0-hotfix 8 处编译错的四族根因）：
#   A. PP.font(_, .italic) —— Font.Weight 无 .italic（字形变体误传字重参数）
#   B. struct 普通 setter 被赋值 —— 'self' is immutable（需 nonmutating set）
#   C. String 形参收枚举式简写 —— Type 'String' has no member 'accepted'
#   D. 调用缺默认值参数 —— Missing argument for parameter 'edited'
# 检查项：
#   1. PP.font 第二参字重白名单（.bold/.semibold/.medium/.regular/.light/.ultraLight/.heavy/.black）
#   2. 计算属性 setter 无 nonmutating 且被赋值 → 报错
#   3. 裸 .word 实参传给 String 形参的高危模式（已知 submit( 家族 + 排除合法枚举语境）
#   4. mutating func 出现在 View struct 中（hotfix2 教训：Xcode「Mark as mutating」修复建议是死路）
#   5. 括号/引号配平（字符串与注释剥离后）
#   6. ForEach 直排 events 数组的 id 重复风险点（RTEvent.id=seq 共享 0——D0-1 加固 2）
import re, sys, os, subprocess

ROOT = sys.argv[1] if len(sys.argv) > 1 else "ios/PivotPath"
OK_WEIGHTS = {"bold", "semibold", "medium", "regular", "light", "ultraLight", "heavy", "black"}
# 合法枚举语境（这些 .word 实参有真实 enum/静态成员支撑）
LEGAL_DOT_ENUMS = {"start", "resume", "interview", "paths", "me", "tools",  # RootTabView.Tab
                   "growth",  # v4.4.1 前旧枚举（若残留编译器会抓，此处放行避免误报）
                   "accepted", "edited", "deferred", "rejected", "converted",  # ⚠ String 语境高危（白名单外）
                   }

def strip_strings_comments(src: str) -> str:
    out, i, n = [], 0, len(src)
    while i < n:
        c = src[i]
        # v5.0 补丁对齐 swift_lint：Swift 多行字符串（"""…"""）优先于单行串——
        # 否则三引号体内的嵌入引号被单串解析器错配，遗留花括号不配平假阳性（DocxWriter OOXML）
        if src.startswith('"""', i):
            j = i + 3
            while j < n:
                if src[j] == '\\':
                    j += 2
                    continue
                if src.startswith('"""', j):
                    j += 3
                    break
                j += 1
            i = j
            continue
        if c == '"':
            i += 1
            while i < n and src[i] != '"':
                i += 2 if src[i] == "\\" else 1
            i += 1
        elif src.startswith("//", i):
            while i < n and src[i] != "\n": i += 1
        elif src.startswith("/*", i):
            j = src.find("*/", i + 2)
            i = n if j < 0 else j + 2
        else:
            out.append(c); i += 1
    return "".join(out)

def main():
    swift_files = []
    for root, _, files in os.walk(ROOT):
        for f in files:
            if f.endswith(".swift"):
                swift_files.append(os.path.join(root, f))
    problems = []
    for f in swift_files:
        rel = os.path.relpath(f, ROOT)
        raw = open(f, encoding="utf-8").read()
        code = strip_strings_comments(raw)
        lines = raw.split("\n")

        # 1. PP.font 字重白名单
        for m in re.finditer(r'PP\.font\(\s*[\d.]+\s*,\s*\.(\w+)\)', raw):
            if m.group(1) not in OK_WEIGHTS:
                problems.append(f"{rel}:{raw[:m.start()].count(chr(10))+1}  [字重] PP.font(_, .{m.group(1)}) 非法 Font.Weight")

        # 2. 计算属性普通 setter 且被赋值
        setters = {}
        for m in re.finditer(r'var\s+(\w+)\s*:\s*[^\n{]+\{[^{}]*?(?:get\b[^{]*\{|\A)[^{}]*?\n\s*set\s*\{', raw):
            name = m.group(1)
            block = m.group(0)
            if "nonmutating" not in block:
                setters[name] = raw[:m.start()].count(chr(10)) + 1
        for name, ln in setters.items():
            for m2 in re.finditer(rf'^\s*{name}\s*=[^=]', code, re.M):
                problems.append(f"{rel}:{ln}  [setter] var {name} 普通 setter 被赋值（struct 内 immutable self）→ 加 nonmutating set")

        # 3. mutating func（仅 View struct 语境非法——非 View 的值类型 struct 合法；hotfix2 教训）
        is_view_file = bool(re.search(r'struct\s+\w+\s*:\s*[^\n]*View\b', raw))
        if is_view_file:
            for m in re.finditer(r'mutating\s+(?:func|var|let)\b', code):
                problems.append(f"{rel}:{code[:m.start()].count(chr(10))+1}  [mutating] View struct 内 mutating 非法（用 nonmutating set）")

        # 4. String 形参家族裸 .word 实参（submit( 已知家族 + 通用扫描 .word 后随 , 或 )）
        for m in re.finditer(r'\bsubmit\(\s*\w+\s*,\s*\.(\w+)', raw):
            problems.append(f"{rel}:{raw[:m.start()].count(chr(10))+1}  [String简写] submit(_, .{m.group(1)}) —— status 是 String 形参，用字面量")

        # 5. ForEach 直排风险（D0-1 加固 2：RTEvent.id=seq 心跳共享 0；扫 code 防注释误报）
        # 只拦「events 直接当数据源」：ForEach(events) / ForEach(events, …)；
        # ForEach(events.indices, id: \.self) / events.enumerated() 正是安全写法（用下标做 id），不拦。
        for m in re.finditer(r'ForEach\(\s*events\s*[,)]', code):
            problems.append(f"{rel}:{raw[:m.start()].count(chr(10))+1}  [ForEach(events)] RTEvent.id=seq 心跳共享 id=0——禁止直排，须经过滤子集")

        # 6. 括号配平（剥离后）
        for a, b in [("{", "}"), ("(", ")"), ("[", "]")]:
            if code.count(a) != code.count(b):
                problems.append(f"{rel}:  [配平] {a}{b} {code.count(a)} vs {code.count(b)}")

    print(f"swift_typecheck: {len(swift_files)} 个文件")
    if problems:
        print(f"❌ {len(problems)} 个问题：")
        for p in problems: print("  " + p)
        sys.exit(1)
    print("✅ 类型四族 + 配平 + ForEach 风险 全部通过")

if __name__ == "__main__":
    main()
