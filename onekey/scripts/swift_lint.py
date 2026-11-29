#!/usr/bin/env python3
"""iOS Swift 全量静态体检 v3.9.3
检查项：
  1. 括号配平（圆/花/方）
  2. 绑定类控件缺 $（TextField/Toggle/...）
  3. if/guard case 内联 await（泛型 T 无法推断）
  4. onChange 单参数旧签名
  5. 构造器实参校验：全仓 struct 存储属性 vs 调用点（缺参/多参/错标签）
  6. 可选 Bool 裸用（if x.cloud { → 必须 == true / == false）
  7. 非可选属性误用 ?.（如 IVCatalog.tts 非可选，catalog?.tts?. 报错）
  8. catch 块内给 error 赋值（隐式 error 绑定不可变 → 遮蔽 @State）
  9. U+FFFD 腐败字符
 10. .sh 脚本 $VAR 后紧跟多字节字符（macOS UTF-8 bash 并入变量名）
"""
import re, sys, glob, os

ROOT = os.environ.get("PP_IOS_ROOT", os.path.join(os.path.dirname(__file__), "../../ios/PivotPath"))
SHROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "../.."))  # 仓库根（随脚本位置，不受测试覆盖影响）
files = sorted(glob.glob(f"{ROOT}/**/*.swift", recursive=True))

EXCLUDED_WRAPPERS = {"EnvironmentObject", "Environment", "Namespace", "FocusedValue",
                     "FetchRequest", "Query", "FocusedObject"}


def interp_issues(src: str):
    r"""v3.14.0 热修新增：字符串字面量与 \( 插值的配平检查。
    历史病灶（Xcode 报 Unterminated string literal / Cannot find ')' to match opening '('）
    的根因：插值内括号不配平，尾部引号被词法器吞进插值表达式。本检查在源文本上
    走状态机：单行字符串跨行未闭合 / 插值括号不配平 / 插值内嵌字符串未闭合均报行号。"""
    issues = []
    n = len(src)
    i = 0
    state = 'code'   # code | str | mlstr | interp
    stack = []       # 进入插值前压入来源字符串类型（'str' / 'mlstr'）
    str_line = 0
    depth = 0
    while i < n:
        c = src[i]
        if state == 'code':
            if c == '/' and i + 1 < n and src[i + 1] == '/':
                j = src.find('\n', i); i = n if j < 0 else j
                continue
            if c == '/' and i + 1 < n and src[i + 1] == '*':
                j = src.find('*/', i + 2); i = n if j < 0 else j + 2
                continue
            if c == '"':
                str_line = src[:i].count('\n') + 1
                if src.startswith('"""', i):
                    state = 'mlstr'; i += 3
                else:
                    state = 'str'; i += 1
                continue
            i += 1
            continue
        if state == 'mlstr':
            if c == '\\':
                if i + 1 < n and src[i + 1] == '(':
                    stack.append('mlstr'); state = 'interp'; depth = 1; i += 2
                    continue
                i += 2
                continue
            if src.startswith('"""', i):
                state = 'code'; i += 3
                continue
            i += 1
            continue
        if state == 'str':
            if c == '\\':
                if i + 1 < n and src[i + 1] == '(':
                    stack.append('str'); state = 'interp'; depth = 1; i += 2
                    continue
                i += 2
                continue
            if c == '"':
                state = 'code'; i += 1
                continue
            if c == '\n':
                issues.append(f"L{str_line} 单行字符串未闭合（漏引号或误跨行；多行文本需三引号）")
                state = 'code'; i += 1
                continue
            i += 1
            continue
        # state == 'interp'
        if c == '"':
            if src.startswith('"""', i):
                j = src.find('"""', i + 3)
                if j < 0:
                    issues.append(f"L{src[:i].count(chr(10)) + 1} 插值内多行字符串未闭合")
                    return issues
                i = j + 3
                continue
            j = i + 1
            closed = False
            while j < n:
                if src[j] == '\\':
                    j += 2
                    continue
                if src[j] == '\n':
                    break
                if src[j] == '"':
                    closed = True
                    break
                j += 1
            if not closed:
                issues.append(
                    f"L{src[:i].count(chr(10)) + 1} 插值内字符串未闭合——"
                    r"典型症状是 \( 插值少一个右括号，词法把结尾引号吞进了插值表达式")
                return issues
            i = j + 1
            continue
        if c == '(':
            depth += 1
            i += 1
            continue
        if c == ')':
            depth -= 1
            if depth == 0:
                state = stack.pop() if stack else 'code'
            i += 1
            continue
        if c == '\n':
            if stack and stack[-1] == 'mlstr':
                i += 1
                continue
            issues.append(f"L{src[:i].count(chr(10)) + 1} 插值跨行未闭合（单行字符串插值不能换行）")
            return issues
        i += 1
        continue
    return issues


def strip_strings_comments(code: str) -> str:
    out, i, n = [], 0, len(code)
    while i < n:
        c = code[i]
        # v5.0 W8 补丁：Swift 多行字符串（"""…"""）优先于单引号串——
        # 否则三引号体内的嵌入引号会被单串解析器错配，遗留不配平花括号假阳性
        if code.startswith('"""', i):
            j = i + 3
            while j < n:
                if code[j] == '\\':
                    j += 2
                    continue
                if code.startswith('"""', j):
                    j += 3
                    break
                j += 1
            i = j
            out.append('""')
            continue
        if c == '"':
            i += 1
            while i < n:
                if code[i] == '\\':
                    i += 2
                    continue
                if code[i] == '"':
                    i += 1
                    break
                i += 1
            out.append('""')
            continue
        if c == '/' and i + 1 < n and code[i + 1] == '/':
            j = code.find('\n', i)
            i = n if j < 0 else j
            continue
        if c == '/' and i + 1 < n and code[i + 1] == '*':
            j = code.find('*/', i + 2)
            i = n if j < 0 else j + 2
            continue
        out.append(c)
        i += 1
    return ''.join(out)


def match_paren(s: str, start: int, open_c='(', close_c=')') -> int:
    depth = 0
    for i in range(start, len(s)):
        if s[i] == open_c:
            depth += 1
        elif s[i] == close_c:
            depth -= 1
            if depth == 0:
                return i
    return -1


def split_top(s: str) -> list:
    parts, depth, cur = [], 0, []
    for ch in s:
        if ch in '([{':
            depth += 1
        elif ch in ')]}':
            depth -= 1
        if ch == ',' and depth == 0:
            parts.append(''.join(cur)); cur = []
        else:
            cur.append(ch)
    if cur:
        parts.append(''.join(cur))
    return parts


# ── 第一遍：解析所有 struct 的存储属性（深度跟踪：只认 struct 直接层级的属性行）──
PROP_RE = re.compile(
    r'^\s*((?:@\w+(?:\([^)]*\))?\s+)*)'
    r'((?:public|private|fileprivate|internal)\s+)?'
    r'(let|var)\s+(\w+)\s*'
    r'(?:\?\s*)?'  # IUO 标记不影响
    r'(?::\s*([^={\n]+?))?\s*'
    r'(=\s*[^=\n]+?)?\s*,?\s*$')

structs, qstructs = {}, {}
struct_custom_init = set()


def parse_struct_body(body: str) -> (set, set, bool):
    req, opt = set(), set()
    has_init = False
    depth = 0
    for line in body.split('\n'):
        stripped = line.strip()
        if depth == 0 and re.match(r'(struct|class|enum|extension|protocol|func|init|deinit)\b', stripped):
            if stripped.startswith(('func', 'init', 'deinit')):
                has_init = has_init or stripped.startswith('init')
        if depth == 0 and re.search(r'\bstatic\b', line) is None and '{' not in line:
            # 紧凑声明 struct X { let a: A; let b: B }：无花括号的行按顶层 ';' 分段逐属性解析，
            # 否则首属性把后续段吞进类型列、余下属性漏登记 → 构造器标签校验误报
            cand_lines = line.split(';') if ('}' not in line and ';' in line) else [line]
            for cand in cand_lines:
                pm = PROP_RE.match(cand.rstrip())
                if pm:
                    wrappers = re.findall(r'@(\w+)', pm.group(1) or '')
                    if not (set(wrappers) & EXCLUDED_WRAPPERS):
                        has_default = pm.group(6) is not None
                        access = (pm.group(2) or '').strip()
                        if has_default or access in ('private', 'fileprivate'):
                            opt.add(pm.group(4))
                        else:
                            req.add(pm.group(4))
        depth += line.count('{') - line.count('}')
        if depth < 0:
            depth = 0
    return req, opt, has_init


for f in files:
    src = open(f, encoding='utf-8').read()
    skel = strip_strings_comments(src)
    for m in re.finditer(r'\bstruct\s+(\w+)[^{;]*\{', skel):
        name = m.group(1)
        body_open = m.end() - 1
        body_close = match_paren(skel, body_open, '{', '}')
        if body_close < 0:
            continue
        req, opt, has_init = parse_struct_body(skel[body_open + 1: body_close])
        info = {"required": req, "optional": opt}
        structs[name] = info
        qstructs[name] = info
        if has_init:
            struct_custom_init.add(name)

# ── 类型画像：可选/非可选成员名（跨文件聚合，带注释剥离）──
member_optional = {}
for f in files:
    skel = strip_strings_comments(open(f, encoding='utf-8').read())
    for m in re.finditer(r'^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|private|fileprivate|internal)\s+)?(?:static\s+)?(?:let|var)\s+(\w+)\s*(?::\s*([^=\n{]+?))?\s*(?:=\s*[^=\n]+?)?\s*,?\s*$', skel, re.M):
        name, ty = m.group(1), (m.group(2) or '').split('//')[0].strip()
        member_optional.setdefault(name, set()).add(ty.endswith('?'))
nonopt_members = {n for n, s in member_optional.items() if s == {False} and n}
# v3.14.0 热修：排除 Swift 标准库/框架内建成员名（Array.first、last 等）——
# 历史误报根因：模型恰好有同名属性（如 IVCreateBox.first），规则拿它去扫 Array.first?. 链式调用。
# 这些名字在 Swift 里天然是 Optional/内建语义，用户代码声明不应触发全局检测。
_stdlib_builtin = {'first', 'last', 'min', 'max', 'count', 'id', 'description', 'hashValue', 'startIndex', 'endIndex'}
nonopt_members -= _stdlib_builtin
# 可选 Bool = 该成员名所有声明都是 Bool?
_decl = {}
for f in files:
    skel = strip_strings_comments(open(f, encoding='utf-8').read())
    for m in re.finditer(r'^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|private|fileprivate|internal)\s+)?(?:static\s+)?(?:let|var)\s+(\w+)\s*(?::\s*([^=\n{]+?))?\s*(?:=\s*[^=\n]+?)?\s*,?\s*$', skel, re.M):
        name, ty = m.group(1), (m.group(2) or '').split('//')[0].strip()
        if ty:
            _decl.setdefault(name, set()).add(ty)
bool_opt_members = {n for n, t in _decl.items() if t == {'Bool?'}}

# ── 第二遍：逐文件检查 ─────────────────────────────────────────
ok = True
n_files = 0
for f in files:
    name = f.split('/')[-1]
    src = open(f, encoding='utf-8').read()
    skel = strip_strings_comments(src)
    n_files += 1
    issues = []
    for o, c_, nm in [('(', ')', '圆括号'), ('{', '}', '花括号'), ('[', ']', '方括号')]:
        if skel.count(o) != skel.count(c_):
            issues.append(f"{nm}不配平 {skel.count(o)} vs {skel.count(c_)}")
    binding_ids = set(m.group(1) for m in re.finditer(r'(?:let|var)\s+(\w+)\s*:\s*Binding', src))
    binding_ids |= set(m.group(1) for m in re.finditer(r'(\w+)\s*:\s*Binding<[^)]*>\)?\s*(?:->|,|\))', src))
    ctrl = re.compile(r'(TextField|TextEditor|SecureField|Toggle|Picker|Slider|Stepper|DatePicker)\s*\(\s*[^)]*?\b(text|isOn|selection|value|date|isPresented)\s*:\s*(\$?\w+)')
    for m in ctrl.finditer(skel):
        arg = m.group(3)
        ident = arg.lstrip('$')
        # 函数调用返回 Binding（如 text: bindingFor(input)）是合法写法：后跟调用括号则放行
        if skel[m.end():m.end() + 1].startswith('('):
            continue
        if not arg.startswith('$') and ident not in binding_ids and ident not in ('Binding', 'constant'):
            ln = src[:m.start()].count('\n') + 1
            issues.append(f"L{ln} {m.group(1)} {m.group(2)}:{arg} 疑似缺$")
    for m in re.finditer(r'(?:if|guard)\s+case\s+\.\w+\(let\s+\w+\)\s*=\s*await', skel):
        ln = src[:m.start()].count('\n') + 1
        issues.append(f"L{ln} if/guard case 内联 await（泛型推断风险）")
    for m in re.finditer(r'\.onChange\(of:\s*[^,)]+,\s*(?:initial|perform)?[^)]*\)\s*\{\s*\w+\s+in', skel):
        ln = src[:m.start()].count('\n') + 1
        issues.append(f"L{ln} onChange 单参数旧签名（新 SDK 兼容风险）")
    for n in bool_opt_members:
        for m in re.finditer(r'\bif\s+((?:!\s*)?[\w?.\[\]]*\.' + n + r')\s*\{', skel):
            ln = src[:m.start()].count('\n') + 1
            issues.append(f"L{ln} 可选Bool裸用: if {m.group(1)} {{ → 需 == true / == false")
        for m in re.finditer(r'\bif\s+!\s*[\w?.\[\]]*\.' + n + r'\b(?!\s*[=!<>])', skel):
            ln = src[:m.start()].count('\n') + 1
            issues.append(f"L{ln} 可选Bool裸用取反: !x.{n} → 需 x.{n} == false")
    for n in nonopt_members:
        for m in re.finditer(r'[\w\]\)\?]\.' + n + r'\?\.', skel):
            ln = src[:m.start()].count('\n') + 1
            issues.append(f"L{ln} 非可选属性用?.: .{n}?. → .{n}.（{n} 在模型中非可选）")
    # v3.14.0 热修新增：字符串插值配平检查（病灶：\( 少右括号 → Xcode 报 Unterminated string literal）
    issues.extend(interp_issues(src))
    lines = skel.split('\n')
    depth, incatch = 0, False
    for idx, line in enumerate(lines):
        if incatch and re.match(r'\s*error\s*=', line):
            issues.append(f"L{idx+1} catch块内 error= 赋值（隐式error绑定不可变 → 用 self.error）")
        m = re.search(r'\}\s*catch\s*(?:let\s+\w+)?\s*\{', line)
        if m:
            incatch = True
            depth = line.count('{') - line.count('}')
            continue
        if incatch:
            depth += line.count('{') - line.count('}')
            if depth <= 0:
                incatch = False
    if '\ufffd' in src:
        ln = src.find('\ufffd')
        issues.append(f"L{src[:ln].count(chr(10))+1} 存在 U+FFFD 腐败字符")
    # 5) 构造器实参校验
    for m in re.finditer(r'(?<![\w.])(\w+)\s*(?:<[^<>]*>)?\s*\(', skel):
        callee = m.group(1)
        if callee not in structs or callee in struct_custom_init:
            continue
        info = structs[callee]
        if not (info["required"] or info["optional"]):
            continue
        open_i = skel.find('(', m.start())
        close_i = match_paren(skel, open_i)
        if close_i < 0:
            continue
        # 名字与 '(' 之间必须只有空白（排除声明、注释残留）
        between = skel[m.end():open_i].strip() if open_i >= m.end() else '('
        if open_i != m.end() - 1:
            continue
        argstr = skel[open_i + 1: close_i]
        if not argstr.strip():
            continue
        if re.match(r'^\s*(?:let|var|func|in\b|_\s+\w+\s+in)', argstr):
            continue
        labels, pos = set(), 0
        for part in split_top(argstr):
            part = part.strip()
            lm = re.match(r'^(\w+|_)\s*:', part)
            if lm and lm.group(1) != '_':
                labels.add(lm.group(1))
            elif not lm:
                labels.add('_pos' + str(pos))
            pos += 1
        # 尾随闭包：必须紧跟 ')' 之后（只隔空白/标签），不得先出现 '}'
        tail = skel[close_i + 1: close_i + 80]
        tm = re.match(r'^\s*(?:(\w+)\s*:\s*)?\{', tail)
        if tm:
            labels.add(tm.group(1) or '_tail0')
        req = set(info["required"])
        pos_args = sorted(l for l in labels if l.startswith(('_pos', '_tail')))
        ordered = sorted(info["required"])
        for k in range(len(pos_args)):
            if k < len(ordered):
                req.discard(ordered[k])
        missing = req - labels
        unknown = {l for l in labels if not l.startswith(('_pos', '_tail'))
                   and l not in info["required"] and l not in info["optional"]}
        if missing or unknown:
            ln = src[:m.start()].count('\n') + 1
            if missing:
                issues.append(f"L{ln} {callee}(...) 缺必填参数: {sorted(missing)}（需 {sorted(info['required'])}）")
            if unknown:
                issues.append(f"L{ln} {callee}(...) 未知参数标签: {sorted(unknown)}")
    if issues:
        ok = False
        print(f"❌ {name}")
        for it in issues:
            print(f"    - {it}")
    else:
        print(f"✅ {name}（{len(src.splitlines())} 行）")

# ── 10) .sh 脚本 $VAR+多字节 ──────────────────────────────────
shfiles = sorted(glob.glob(f"{SHROOT}/**/*.sh", recursive=True))
sh_bad = 0
for f in shfiles:
    for i, l in enumerate(open(f, encoding='utf-8').read().splitlines(), 1):
        if re.search(r'\$[A-Za-z_]\w*[^\x00-\x7F]', l):
            print(f"❌ {os.path.relpath(f, SHROOT)}:{i} $VAR后紧跟多字节字符（bash UTF-8 吞变量名）")
            sh_bad += 1
if sh_bad:
    ok = False

print("=" * 40)
print(f"静态体检: {n_files} 个 Swift + {len(shfiles)} 个 shell,", "全部通过" if ok else "有问题，见上")
sys.exit(0 if ok else 1)
