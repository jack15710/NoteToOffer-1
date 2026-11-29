# 00 · START HERE — PivotPath / NoteToOffer v7.1 冷启动（2026-11-26）

> 给"新环境 + 新 agent"的唯一入口。读完这一份就能接着干，不需要翻聊天记录。
> 配套：`01-CURRENT-STATE.md`（做到哪了）、`02-NEXT-STEPS.md`（接下来做什么）、
> `03-HOW-TO-VERIFY.md`（命令与验收）、`04-NEW-AGENT-PROMPT.txt`（可直接粘给新 agent）。

---

## 0. 30 秒速览

| 项 | 值 |
|---|---|
| 产品 | NoteToOffer / PivotPath v7.1（AI 简历评审 + 改简历 + AI 面试 + 随手记 + 付费） |
| 唯一代码基线 | `work/PivotPath-v7.1-r98/`（git repo，branch `main`，最新 tag **v7.1-r117**） |
| 最新完整包 | `work/PivotPath-v7.1-core-20261126-r117.zip`（144MB，SHA256 见 §12） |
| 服务端 | Go 1.27.3（go.mod 要求 ≥1.23），`server/`，SQLite（默认）/Postgres |
| 客户端 | SwiftUI iOS，`ios/PivotPath.xcodeproj`（Xcode 27.2，iOS Simulator 已跑通） |
| 运行方式 | `onekey/run.sh`（默认 18080，自动杀端口占用），数据在 `onekey/data/` |
| 当前状态 | ATS PDF（单栏、嵌入思源黑体）已稳定；打印版走 HTML 设计模板（侧栏/时间线），**侧栏第 2 页跨页黑边等 5 项待修**（见 `02-NEXT-STEPS.md`） |
| 工作树 | clean；最新提交为 `wip(print): 侧栏 v2 + 冷启动文档`（**未打 tag、未打包**，等 v3 一起出 r118） |
| 源码 bundle | `work/PivotPath-v7.1-r118-wip.bundle`（96MB，含 r98→当前全部提交；无 remote 时用它迁移） |
| 冷启动文档包 | `work/PivotPath-v7.1-coldstart-20261126.zip`（仅文档，可单独拷给新环境） |

---

## 1. 源码地址（重点）

### 1.1 本地路径（唯一权威副本）

```
/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-r98
```

- 这是一份完整 git 仓库：`git log` 有 r98→r117 全部提交，tag `v7.1-r98`…`v7.1-r117`。
- **没有配置 git remote**（`git remote -v` 为空）——不要假设有 GitHub/GitLab 地址。
- 历史 r99–r117 的解压目录也在 `work/` 下（各有一份），但**只有 r98 这份是带 git 的基线**，其余只作对照。
- `work/_old_packages/` 存放被新版本取代的 zip（不要删）。

### 1.2 迁移到新环境（三种方式，任选）

**A. git bundle（推荐，保留全部提交与 tag）**

仓库根目录旁已生成：`work/PivotPath-v7.1-r118-wip.bundle`

```bash
cd /Users/hejie/Documents/deepseek-harness/default-workspace/work
git clone PivotPath-v7.1-r118-wip.bundle PivotPath-v7.1-r98
cd PivotPath-v7.1-r98 && git checkout main && git log --oneline -3
# 需要时可重新生成：
# git bundle create /tmp/xxx.bundle --all
```

**B. 直接 rsync（最省事，保留工作树未提交改动）**

```bash
rsync -a --exclude onekey/data --exclude .git \
  /Users/hejie/.../work/PivotPath-v7.1-r98/  <新环境>/PivotPath-v7.1-r98/
```

**C. 用完整包**

```bash
unzip PivotPath-v7.1-core-20261126-r117.zip
# 顶层目录 PivotPath-v7.1-r117/，含二进制、配置、字体、qa-evidence，不含 onekey/data
```

> 迁移时**必须一起带走**：`onekey/config/`（含 `fonts/NotoSansSC.ttf` 17MB、prompts、server.json、jobs）、
> `server/` 源码、`ios/`、`docs/`、根目录 `PACKAGE-MANIFEST-r*.txt`。

### 1.3 包与制品

| 制品 | 路径 |
|---|---|
| 最新完整包 | `work/PivotPath-v7.1-core-20261126-r117.zip` |
| 校验 | 同目录 `.sha256` |
| 旧包归档 | `work/_old_packages/` |
| 服务端二进制 | `PivotPath-v7.1-r98/onekey/pivotpath-server-darwin-arm64`（另有 linux-amd64） |
| 设计证据 | `qa-evidence-r114`（ATS/打印 90 分四页）、`r117`（黑体）、`r118`（侧栏 v2 两页） |

---

## 2. 目录结构（只列要紧的）

```
PivotPath-v7.1-r98/
├── server/                     # Go 服务端
│   ├── cmd/pivotpath/main.go   # 入口：加载 config、DB、admin token、CJK 字体
│   ├── internal/
│   │   ├── httpapi/            # 路由：/api/*、/admin/*、/visual、preview.pdf、export
│   │   ├── resume/             # 评审/改写/关键词/面试 P1/P2 prompt 槽位
│   │   ├── resumeexport/       # ATS PDF（t01–t20）、visual HTML 模板（20 套）、DOCX
│   │   ├── pdfdoc/             # 自研 PDF writer + TrueType 子集嵌入（ttf.go）
│   │   ├── llmlog/             # LLM 调用日志读写（后台「LLM 调用」页）
│   │   └── ...
│   └── go.mod
├── ios/PivotPath.xcodeproj     # SwiftUI App（Xcode 16+ 文件系统同步组，新 .swift 自动编译）
├── onekey/
│   ├── run.sh / stop.sh / check.sh
│   ├── config/                 # server.json / prompts/ / jobs/ / legal/ / fonts/NotoSansSC.ttf
│   ├── data/                   # SQLite DB、admin-token.txt、llm_logs/（**不入包**）
│   └── pivotpath-server-*      # 预编译二进制
├── docs/                       # 产品/竞品/PRD/冷启动/运维文档（README 是索引）
├── qa-evidence-r*/             # 每版验收截图
└── PACKAGE-MANIFEST-r*.txt     # 每版包说明
```

---

## 3. 环境依赖与端口

| 项 | 本机现状 | 说明 |
|---|---|---|
| OS | macOS（Darwin arm64） | 也支持 linux-amd64 服务端 |
| Go | **1.27.3** | `go.mod` 最低 1.23；构建缓存建议 `GOCACHE=/tmp/gocache` |
| Xcode | **27.2** | 模拟器 UUID `F108B06C-C63C-4D92-8C9C-E1B2B93D459C`（iPhone 17e） |
| Node | 不要求 | `web/` 是静态文件，无需构建 |
| 端口 | **18080** 生产/日常；**18083** 临时证据服务 | `run.sh` 会先杀占用端口的旧进程 |
| 数据目录 | `onekey/data/` | SQLite `pivotpath.db`、`admin-token.txt`、`llm_logs/` |
| 字体 | `onekey/config/fonts/NotoSansSC.ttf`（OFL，17MB） | 缺失自动退回 STSong，不崩 |

> **LLM Key**：不进仓库。`DEEPSEEK_API_KEY` / `ZHIPU_API_KEY` 等放在用户 `~/.zshrc`（交互式 zsh 才有）；
> agent 的 bash 是非交互 shell，默认拿不到 key。要真调模型：让用户在 Finder 双击 `.command` 启动（继承 Terminal 的 zsh 环境），
> 或临时 `export` 后启动服务。
>
> **后台**：`/admin`，admin token 在 `onekey/data/admin-token.txt`（首启自动生成；可用 `PIVOTPATH_ADMIN_TOKEN` 覆盖）。
> LLM 调用查看：`/admin/os/llm-logs`（见 `docs/ADMIN-LLM-LOGS.md`）。

---

## 4. 启动 / 构建 / 测试

### 4.1 一键启动（最常用）

```bash
cd work/PivotPath-v7.1-r98/onekey
./run.sh            # 默认 18080
./run.sh 18083      # 指定端口（证据/并行环境）
./stop.sh
```

`run.sh` 做的事：选平台二进制 → 缺二进制则用 `server/` 源码构建 → 清 Gatekeeper 隔离 →
**杀掉端口占用进程** → 启动并打印健康检查地址。

### 4.2 改完 Go 代码后重建

```bash
cd work/PivotPath-v7.1-r98/server
GOCACHE=/tmp/gocache go build -o ../onekey/pivotpath-server-darwin-arm64 ./cmd/pivotpath
# 然后 kill 18083/18080 上的进程，再 ./run.sh
```

### 4.3 测试

```bash
cd work/PivotPath-v7.1-r98/server
GOCACHE=/tmp/gocache go test ./...        # 目前 36 包全绿
```

### 4.4 构建 iOS

```bash
cd work/PivotPath-v7.1-r98
xcodebuild -project ios/PivotPath.xcodeproj -scheme PivotPath \
  -destination 'platform=iOS Simulator,id=F108B06C-C63C-4D92-8C9C-E1B2B93D459C' \
  -derivedDataPath /tmp/pp-dd \
  OTHER_SWIFT_FLAGS='$(inherited) -Xfrontend -disable-sandbox' build
```

安装 + 启动（QA 跳步）：

```bash
SIM=F108B06C-C63C-4D92-8C9C-E1B2B93D459C
xcrun simctl install $SIM /tmp/pp-dd/Build/Products/Debug-iphonesimulator/PivotPath.app
xcrun simctl launch $SIM com.notetooffer.app
```

> 环境变量要以 `SIMCTL_CHILD_` 前缀传给模拟器进程，例如
> `SIMCTL_CHILD_PP_BASE_URL=http://127.0.0.1:8080 ... xcrun simctl launch ...`。
> 完整清单见 `03-HOW-TO-VERIFY.md`。

---

## 5. 数据与迁移（别踩 WAL 坑）

- 现网/手机的真实数据在 **`work/PivotPath-v7.1-r107/onekey/data/`**（18080 正在用，WAL 可能很大）。
- 基线目录 `r98/onekey/data/` 也有一份 DB（早期快照）。
- **不要直接 cp 正在写入的 `pivotpath.db`/`-wal`**；先停服务，或用：

```bash
sqlite3 onekey/data/pivotpath.db ".backup '/tmp/pivotpath-snapshot.db'"
```

- 迁移到新环境：停服务 → `.backup` 快照 → 把快照放到新目录 `onekey/data/pivotpath.db` → 启动。
- schema 迁移由服务启动时自动执行；**不要手改 schema**（v7.1 期间 schema 冻结）。
- `onekey/data/` 永远**不进包**（打包脚本已排除）。

---

## 6. 架构总览（接手必读）

### 6.1 两条简历线（最重要的一条产品决策）

| | ATS 版 | 打印版（线下） |
|---|---|---|
| 定位 | 单栏、简版、机器优先 | **精心设计**，用户拿在手上 |
| 渲染 | 服务端 `pdfdoc` → `resumeexport`（模板 t01–t20） | 服务端生成 HTML → iOS WKWebView → 客户端 A4 PDF |
| 模板 | 默认 t01（哈佛经典） | `executive_sidebar`（左右栏）、`timeline`、`editorial` 等 20 套 |
| 入口 | `GET /api/resume/rewrites/{id}/preview.pdf?template_id=t01`、`/export` | `GET /api/resume/rewrites/{id}/visual?template=…&paper=a4` |
| 约束 | 单栏、真文本、无图形/表格/分栏 | 可有侧栏/时间线/颜色/线条，但必须真文本、A4 可打印 |

> **ATS 不允许左右栏**（会破坏解析）——这是已定决策，不要再给 ATS 加侧栏。
> 打印版要"拿得出手"，允许逐套设计（HTML/CSS 模板就是逐套设计）。

### 6.2 PDF 引擎（`server/internal/pdfdoc`）

- 自研 PDF writer：文字、线、色、缩进/悬挂、章节编号、页眉线、页码、四边距、字距（`Tc`）。
- 中文字体：**Noto Sans SC 子集嵌入**（Type0 + Identity-H + CIDFontType2 + CIDToGIDMap + `/W` + ToUnicode(GID→Unicode)）。
  字体文件 `onekey/config/fonts/NotoSansSC.ttf`，启动时 `pdfdoc.LoadCJKFont`；缺失则退回 STSong-Light。
- 假粗：CJK 用 `2 Tr` 描边（描边颜色必须与填充同色，否则标题发灰）。
- 子集化 `ttf.go`：只保留 head/hhea/maxp/hmtx/loca/glyf，复合字形递归依赖并重映射 GID；每份 PDF 约 120KB。

### 6.3 评审/改写/关键词（`server/internal/resume`）

- P1 评审（`p1_review_zh/en`）产出 `suggested_answers`、`keyword_plan`、`keyword_suggestions`；
  **默认采用 AI 建议**，用户可"弃用"；明示"不弃用即视为确认"。
- 无证据关键词：P1 给 `terms_not_to_claim_without_evidence`（带注解）→ 去注解 → `keyword_suggestions`
  （项目锚定，来自真实简历；改不了的项目给通用"熟悉 X" + ATS 风险提示）。
  **不允许为此额外调用 LLM**（prompt 硬化 + 确定性模板兜底）。
- P2 改写（`p2_rewrite_zh/en`）按 P11 规则把关键词落到项目条目里；validator 防标记泄漏。
- Prompt 版本：DB 里 `prompt_versions` 的 active body 优先；`syncSeededPrompts` 只同步 seed 来源的 checksum，
  **不覆盖后台手工发布的版本**。
- 面试：FlowClock 单静音时钟（15s 提醒 → 25s 弹窗 → 35s 结束、6s 答完、120s 硬顶、40min 上限）；
  TTS 播报会重置静音锚点；quick 3 分钟保留姓名且无 180s 上限；报告本人可看（无需邀请码）；
  追问默认"基本不追问"。

### 6.4 后台

- `/admin`（token 登录）；`/admin/os/llm-logs`（每次 LLM 调用的请求+响应全文，按日期/槽位筛选）。
- 配置热更：`onekey/config/server.json`（模型绑定、slot、SKU、灰度、面试阈值、配额等）。
- 套餐/SKU：`config_items['catalog.skus']` 与 `skus.go`/`gray_sku.go` **是测试环境基线，勿动**；
  测试额度默认 50（面试）。

### 6.5 iOS 关键页面

- `Features/Resume/ReviewFlowV71View.swift`：1+1 评审流（输入→确认→付费墙→生成→结果→预览/导出）。
  预览页 ATS 用 PDFKit（`/preview.pdf`），打印版提供「全屏预览打印版」→ `VisualResumeView`（可切模板、导出 A4）。
- `Features/Resume/VisualResumeView.swift`：HTML 模板预览 + 导出（WKWebView print formatter）。
- `Features/Interview/InterviewHomeV5View.swift`：面试首页/最近记录。

---

## 7. 当前版本与已完成（摘要）

| 版本 | 内容 |
|---|---|
| r113 | 设计评审驱动的排版 v1（层级、缩进、章节间距） |
| r114 | **ATS 90 / 打印 90**（设计 agent 终评）：CJK 假粗、分级行高、AFM 真宽、章节线、技能拆行、中文页脚 |
| r115 | 四边距、字距 `Tc`、拉丁 ToUnicode |
| r116 | 打印版改走视觉模板（侧栏/时间线），ATS 保持单栏；打印客户端导出 A4 |
| r117 | **Noto Sans SC 子集嵌入** + GID ToUnicode（中文真黑体，PDF 121KB） |
| r118（未提交） | 打印侧栏 v2：去掉技能标签盒、姓名无衬线、主栏章节细线 |

详细见 `01-CURRENT-STATE.md`。

---

## 8. 立刻要做的事（按优先级）

> 完整验收标准见 `02-NEXT-STEPS.md`。

1. **打印侧栏 v3（P0）**：显式两页 A4 容器，消灭第 2 页跨页黑边；去品牌页脚；教育/荣誉进侧栏；
   技能去重合并；条目跨页保护。目标：两页都接近满页。
2. **打印时间线模板（P1）**：竖线 + 年份轨，和侧栏一起作为"线下两套主打"。
3. **DOCX 同步（P1）**：字体/字号/颜色/缩进与 PDF token 对齐（现在 Word 版和 PDF 观感不一致）。
4. **付费墙后自动续跑（P1）**：支付成功回到流程，A/B 两个选项（不改模型名）。
5. **打印预览体验（P2）**：iOS 内联预览缩放（现改为全屏入口）、模板切换记忆。
6. 其他：`docs/ADMIN-LLM-LOGS.md` 回归、`onekey/check.sh` 对新版本的断言。

---

## 9. 硬约束 / 已定决策（不要推翻）

1. **只有 r98 这份 git 基线有效**；旧目录、旧包、旧聊天结论一律不作为依据。
2. ATS 单栏；打印版才做设计（侧栏/时间线）。ATS 不追设计分。
3. 测试环境：面试额度默认 50；**不改** `catalog.skus` / `skus.go` / `gray_sku.go`。
4. 面试半格语义：basic 2 / gentle 3 / strict 4；15s 提醒 TTS 保留。
5. 建议答案默认采用（可弃用）；"不弃用即视为确认，用户负责"要明示。
6. 无证据关键词：每个词必须有项目锚定建议（可编辑/可切换项目/可弃用），兜底"熟悉 X"+ATS 警示；
   **不许为此加 LLM 调用**。
7. 付费升级文案**不出现模型名**；A/B：A 先走完免费流程再用高质量团队重审；B 丢弃当前结果直接高质量重审。
8. 建议数字：**红色数字内联**、无括号、无"建议"字样；图例"红色数字是 AI 建议值，请按实际情况修改"；
   导出前必须清洗标记。
9. 预览必须等于导出：ATS 用 `/preview.pdf` 与 `/export` 同一渲染器；打印用同一个 HTML DOM 导出。
10. 每版必须：`go test ./...` 全绿 + iOS 构建成功 + 真实数据 2 页 PDF + 截图证据 + manifest + sha256 + 归档旧包。

---

## 10. 常见坑（都是真踩过的）

| 坑 | 现象 | 解法 |
|---|---|---|
| cmap format 4/12 偏移 | "何杰"只剩"杰"，大量汉字缺字 | 偏移按 format 字段之后的重算（见 `ttf.go`） |
| loca 记录在 4 字节对齐前 | 整段中文空白，只剩个别字 | 先对齐再记 loca |
| 假粗描边颜色 | 章节标题发灰/变黑 | `2 Tr` 前同时设 `rg` 与 `RG` 同色 |
| ToUnicode 恒等映射 | 中文提取乱码 | 嵌入字体后按 GID→Unicode 生成；STSong 不要挂 |
| ASCII 宽度估算 | eCPM/RAG 与中文重叠 | 用 Helvetica AFM 真宽（`afmWidth`） |
| 自适应下限 | 边距被压到 24pt、行高 0.9，排版"塞" | 下限 margin≥50 / 行高≥1.38 / 字号≥9.4 |
| Prompt 旧版本 | 改了 embed prompt 不生效 | `syncSeededPrompts` checksum 同步；看日志 `[prompt] embed-sync` |
| 端口占用 | 新包起不来，旧进程占 18080 | `run.sh` 已自动杀；手工 `lsof -iTCP:18080 -t` |
| SQLite WAL | 直接 cp DB 拿到损坏/旧数据 | 停服或 `.backup` |
| Key 环境 | agent shell 没有 `DEEPSEEK_API_KEY` | 用 `.command` 从 Finder 启动（继承 zsh） |
| 模拟器 QA | 直接 `simctl launch` 没跳步 | env 必须 `SIMCTL_CHILD_` 前缀 |
| 打印 HTML 渲染 | 想快速看 A4 效果 | `curl` 拿 HTML → Chrome `--headless=new --print-to-pdf` → `pdftoppm` |
| PDF 文本提取 | 校验中文是否乱码 | `swift /tmp/pdftxt.swift file.pdf`（PDFKit） |
| Xcode 新文件 | 新 `.swift` 不编译 | 项目是文件系统同步组，放到目录即自动编译；仍失败则 clean build |

工具脚本（本机 `/tmp`，新环境可重写）：

- `/tmp/pdfpng.swift`：PDF → PNG（1240×1754）
- `/tmp/pdftxt.swift`：PDFKit 文本提取
- `/tmp/render_current.sh`：用真实 rewrite 拉 t01/t07 预览并渲染

---

## 11. 打包 / 交付纪律

```bash
cd work
# 顶层目录 = 版本名；排除 onekey/data
rsync -a --exclude onekey/data --exclude .git --exclude '*.xcuserstate' \
  PivotPath-v7.1-r98/ /tmp/pack/PivotPath-v7.1-rNN/
cd /tmp/pack && zip -qr -9 ../PivotPath-v7.1-core-YYYYMMDD-rNN.zip PivotPath-v7.1-rNN
shasum -a 256 ... > ....sha256
mv 上一版 zip 到 work/_old_packages/
```

- 包名：`PivotPath-v7.1-core-YYYYMMDD-rNN.zip`
- 必带：`PACKAGE-MANIFEST-rNN.txt`、`qa-evidence-rNN/`、`onekey/config/fonts/NotoSansSC.ttf`
- 必不带：`onekey/data/`、`.git/`、`DerivedData`
- 每版 git commit + `git tag -f v7.1-rNN`（tag 名与包版本一致）
- 当前最新包：**r117**；r118 的改动尚未提交/打包（见 §0 工作树）

---

## 12. 冷启动检查清单（按顺序打勾）

- [ ] 拿到源码：git bundle / rsync / r117 zip 任一，确认 `git log` 有到 r117 的提交
- [ ] 确认 `onekey/config/fonts/NotoSansSC.ttf` 存在（17MB）
- [ ] `go version` ≥ 1.23；`xcodebuild -version` 正常
- [ ] `cd server && go test ./...` 全绿（36 包）
- [ ] `cd onekey && ./run.sh 18083`，`curl /api/health` 返回 ok；日志出现 `[pdf] CJK 字体已加载`
- [ ] 迁移真实数据（`.backup` 快照）→ 启动 18080 → App 能登录/看到历史
- [ ] iOS 构建 + 模拟器启动，走一遍「1+1 评审 → 预览」（ATS + 打印）
- [ ] 读 `02-NEXT-STEPS.md`，从 **P0 打印侧栏 v3** 开始
- [ ] 每完成一项：测试 + 真实数据 A4 截图 + commit + 版本号 + 包

---

## 13. 最新包校验

```
PivotPath-v7.1-core-20261126-r117.zip
SHA256 42beb97726b3349c52bde493cb2ecc608e8ac045bdb5b9add7f0551095c8e135

PivotPath-v7.1-r118-wip.bundle   （git 全量，含 wip 侧栏 v2）
SHA256 见 work/PivotPath-v7.1-r118-wip.bundle.sha256
```
