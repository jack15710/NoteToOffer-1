#!/usr/bin/env python3
"""qa4_refs.py — QA-4 组件引用闭合检查
收集全部自定义类型定义（struct/enum/class/protocol/extension 的主体名），
再扫每个文件里出现在「类型位置」的 PascalCase 标识符（构造调用/类型注解/静态成员），
不在定义集且不在 SwiftUI/Foundation 白名单的 → 报告（人工复核候选）。
"""
import re, glob, os

ROOT = "/home/z/my-project/work/pivotpath-v3.14.1-full-mac/ios/PivotPath"
files = sorted(glob.glob(os.path.join(ROOT, "**/*.swift"), recursive=True))

defs = set()
for f in files:
    src = open(f, encoding="utf-8").read()
    for m in re.finditer(r"^\s*(?:public |private |fileprivate |internal )?(?:final )?(struct|enum|class|protocol|actor|typealias)\s+([A-Za-z_]\w*)", src, re.M):
        defs.add(m.group(2))

# SwiftUI / 系统 / 本地常用白名单（宽松——只用于降噪）
WHITELIST = set("""
View VStack HStack ZStack ScrollView NavigationStack NavigationLink Button Image Text TextField
SecureField TextEditor Toggle Picker TabView List Form Section Group Spacer Divider Capsule
Circle Rectangle RoundedRectangle Ellipse Polygon Path GeometryReader Color UIColor UIFont
ProgressView Label Badge Task Sleep Ellipse Shape ShapeStyle StrokeStyle Alignment Angle
EnvironmentObject Environment Published State StateObject ObservedObject Binding
AnyView EmptyView ConditionalContent MenuItem ToolbarItem ToolbarItemGroup
EdgeInsets CGSize CGPoint CGRect CGFloat Double Float Int String Bool UInt64 Date Array Set
Dictionary Tuple Optional Result CaseIterable Identifiable Hashable Equatable Codable ObservableObject
Content Scene WindowGroup App StateObjectObjectLifecycle MainActor Actor Task Result
Timer Notification NotificationCenter UserDefaults URL URLSession JSONDecoder JSONEncoder
ISO8601DateFormatter DateFormatter NumberFormatter CharacterSet UnicodeScalar String.UnicodeScalarView
Data SHA256 PDFDocument PDFPage UTType AVSpeechSynthesisVoice AVAudioSession AVAudioEngine
AVAudioPlayerNode AVAudioPCMBuffer SFSpeechRecognizer SFSpeechAudioBufferRecognitionRequest
UIApplication UIWindow UIScene UIScreen ColorSF Symbol ImageSymbol
VStackProxy GridItem ScrollViewReader DisclosureGroup Slider Stepper
NavigationView NavigationBarManage AnyShapeStyle LinearGradient AngularGradient RadialGradient
Percentile Chart Charts Path Move To Path Element
APIResult APIError APIClient APIEnvelope
""".split())

problems = {}
for f in files:
    rel = os.path.relpath(f, ROOT)
    src = open(f, encoding="utf-8").read()
    # 剥注释与字符串（防误报）
    out, i, n = [], 0, len(src)
    while i < n:
        c = src[i]
        if c == "/" and i + 1 < n and src[i + 1] == "/":
            j = src.find("\n", i); i = n if j < 0 else j; continue
        if c == "/" and i + 1 < n and src[i + 1] == "*":
            j = src.find("*/", i + 2); i = n if j < 0 else j + 2; continue
        if c == '"':
            j = i + 1
            while j < n:
                if src[j] == "\\": j += 2; continue
                if src[j] == '"': break
                j += 1
            out.append('""'); i = j + 1; continue
        out.append(c); i += 1
    code = "".join(out)
    # 类型位置候选：构造调用 Foo( 、类型注解 : Foo / -> Foo / <Foo> / Foo.self / Foo.静态
    cands = set()
    for m in re.finditer(r"\b([A-Z][A-Za-z0-9_]*)\s*\(", code):
        cands.add(m.group(1))
    for m in re.finditer(r"(?::|->|\s)\s*([A-Z][A-Za-z0-9_]*)\b", code):
        cands.add(m.group(1))
    for m in re.finditer(r"\b([A-Z][A-Za-z0-9_]*)\.(?!self\b)", code):
        cands.add(m.group(1))
    # 过滤已知类型、定义类型、Swift 关键字、泛参占位等
    KEYWORDS = {"If","Else","Then","Some","Any","Never","Self","Type","Void","Optional"}
    for c in sorted(cands):
        if c in defs or c in WHITELIST or c in KEYWORDS: continue
        if c in ("Task","Sleep","Color","Font","View","Text","Image"): continue
        # 泛型参数名（T/U/V/Box 之类短名）跳过
        if len(c) <= 2: continue
        problems.setdefault(rel, []).append(c)

if problems:
    print("候选未解析类型（人工复核）：")
    for rel, cs in problems.items():
        print(f"  {rel}: {', '.join(cs)}")
else:
    print("✅ 全部类型引用闭合")
