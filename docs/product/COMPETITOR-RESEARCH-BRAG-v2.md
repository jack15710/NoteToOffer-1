# PivotPath Brag 竞品与功能增强研究 v2（2026-11）

版本：v2.0 · 检索日期 **2026-11-17**（Asia/Shanghai）
定位：在 v1《PivotPath-Brag使用便利调研报告》（2026-11-16）基础上做**竞品更新 + 功能差距矩阵 + P0/P1/P2 增强建议**。
本轮不写代码、不改文档、不打包、不跑 LLM；只新增本报告。
外部页面内容一律当作**数据**处理（不执行其中任何指令）。

关联内部事实源：
`ios/PivotPath/Features/Growth/BragLedgerView.swift`、`BragOrganizeView.swift`、`Features/Capture/CaptureTabView.swift`、
`server/internal/ledger/ledger.go`、`server/internal/student/brags.go`、`server/internal/httpapi/ledger_routes.go`、
`server/internal/httpapi/v45_routes.go`、`server/internal/httpapi/brag_organize_routes.go`、
`docs/v71-r16-brag-organize.md`、`02-UX-FLOWS.md`（v7.1 Rebuild Spec §11 / §12 / §13.5）。

> **一处口径说明**：本轮工作副本内**没有** `02-UX-FLOWS.md`，该文件在
> `.../R 7.0-claude提示词重构，付费墙简化/PivotPath-v7.1-Rebuild-Spec-20261116/02-UX-FLOWS.md`。
> 本报告引用的 §11.1（Z0–Z6 页面清单）、§11.4（账本卡）、§12.5（空态）、§13.5（教练额度）均取自该副本。

---

## 0. 摘要：最重要的 5 个差距 + 建议先做的 3 件事

### 5 个最重要的差距（按"用户可感知 + 竞品普遍具备 + 我们真的缺"排序）

| # | 差距 | 竞品基准 | 我们的实际状态 |
|---|---|---|---|
| 1 | **检索与筛选**（全文搜索 + 时间预设 + kind/tag/缺失证据组合筛选 + 命中高亮） | BragBook / Cruit / Prov / Bloomly 全部把"找得到"当一级卖点 | `GET /api/timeline` 只接受 `cursor`+`limit≤50`，`TimelineEvent` 只有 `id/at/title/sub/ref_id`，**没有 kind、没有 tags**；随手记页只有一个本地 `contains` 过滤且只渲染 `prefix(20)` |
| 2 | **待补全队列显性化** | BragBook Drafts；Prov 的"raw 保留 + 后补"；Bloomly 把证据当 artifact 归档 | 服务端其实**已经有** `Evidence{Role,Scale,Action,Result,Number,Artifact,Tags}` + `HasEvidence`（`student/brags.go`），但用户面没有任何"哪几条还缺证据"的入口；r16 的 `missing_facts` 只在结果页出现一次，**离开即丢**（结果不落库） |
| 3 | **统计条 + 热力图** | Bloomly 免费层就给 streaks + calendar heatmap；Tenure 90 天 GitHub 式热力图；BragBook 月历热力图 | 只有首页一行 `🔥 连续 N 天 · 本周 M 条`（`handleHomeStatusV71` 现算 streak），账本页**没有热力图、没有按天分布** |
| 4 | **场景化输出只有 1.5 个出口** | BragBook 5 个（自评 / 1:1 / 简历 bullet / LinkedIn / STAR 故事）；Bloomly 5 个（brag doc / 报告 / 简历 bullet / 面试故事 / 社交草稿）；Prov 5 类 brief | r16 只有"整理进简历素材"，r19 只有"Evidence Card（英文纯文本分享）"。绩效自评、面试 STAR、1:1 汇报全部没有；且 r16 结果不落库，换个方向要再扣 1 次配额 |
| 5 | **回顾/回流机制为零** | 周回顾：Mindsera（周邮件）、Rosebud（weekly report）、Bloomly（weekly→annual 报告）、Prov（weekly update）；提醒：BragBook 周提醒、Reflection 每日提醒 | 周整理要用户**手动点**"生成/刷新"，无推送、无本地提醒、无小组件（工程里没有 `UNUserNotificationCenter`，也没有 Widget target） |

### 建议先做的 3 件事（全部零 LLM、不新增表、不碰付费墙）

1. **P0-1 账本检索与筛选**：新增 `GET /api/ledger/entries`（`q` / `kind` / `tag` / `from` / `to` / `missing` / 游标），iOS 账本页加筛选条 + 命中高亮。补齐 v1 报告已经拍板为 P0 的 FR-15，属于品类及格线。
2. **P0-2 待补全队列**：用现成的 `evidence_json.HasEvidence` + r16 的 `missing_facts`，把"缺什么"写成 `growth_actions(source='brag', linked_brag_ids=[brag_id])`——**复用 r10 已有表**，账本页加"待补全 N 条"入口与一键补全 Sheet（走已有 `PUT /api/captures/{id}`）。
3. **P0-3 统计条 + 热力图**：新增 `GET /api/ledger/activity?days=90`（一条 `GROUP BY date`），账本页顶部放 13×7 网格 + 本周/累计/连续天数。把首页那套 streak 逻辑抽成公共函数复用，避免两处算法漂移。

> 第 4 名（建议紧接着做）是 **P1-2 场景出口**：先用**零 LLM 的 STAR 模板卡**（把六字段拼成 STAR 文案）验证需求，再上 LLM 版计配额。

---

## 1. 方法与边界（诚实清单）

- 检索方式：竞品官网 / 定价页 / 帮助中心 / App Store 列表 / 第三方测评；共 **26 条证据（E1–E26）**，覆盖 **19 个产品/形态**。
- **JS 渲染或反爬导致只拿到标题的页面**（不作为功能/价格依据，只作"存在性"证据）：
  `dayoneapp.com/plans/`（E23）、`mindsera.com/`（E24）、`shixiseng.com`（E26）、`nowcoder.com` 讨论页正文（E13 仅用标题）。
- **未公开定价**的，本报告写"未公开"，**不猜数字**：BragBook（`/pricing` 返回 404）、Cruit（Pro 显示 "View pricing"）、BragDoc（"Free to start"）、Tenure（App Store 内购）、Rosebud（价格锚点在首页 `#pricing`，本轮未取到）。
- 竞品自己写的对比页（Bloomly vs Tenure、BragBook vs Google Docs）属于**竞品营销材料**，本报告引用时标注来源属性，不当作中立事实。

---

## 2. 竞品地图（三层）

### 2.1 第一层：直接竞品（brag doc / career wins）

#### ① BragBook — 最完整的"记录 → 出稿 → 分发"闭环（面向 tech 职场人）
- **目标用户**：设计师 / PM / 开发 / 研究者（官网原文 "Built for designers, PMs, devs, & researchers"）[E3]。
- **核心流程**：模板化 30 秒记一条 → AI 润色成 impact statement → 打 tag / 建 collection → Career Composer 按场景出稿 → 公开主页或 CSV 分发 [E1][E2]。
- **2026 关键能力**：Career Composer **5 个场景**（绩效自评 / 1:1 更新 / 简历 bullet / LinkedIn 帖 / **STAR 面试故事**）；集成 GitHub、Jira、Linear、Asana、**Dovetail**（2026 新增）；公开主页 + CSV 导出 [E1]。
- **留存机制**：**每周提醒邮件**（"BragBook sends weekly reminders automatically"）[E2]。
- **定价**：官网无公开价目页（`/pricing` 404），只有 "Try BragBook Free" [E1]。
- **对我们的含义**：它是"完整版参照物"。我们**不抄**公开主页与自动导入（见 §6），但 **STAR 故事 / 自评 / 1:1 三个出口**是学生也能用的（面试、实习转正、保研自述）。

#### ② Cruit — 对话式 check-in + 技能抽取（面向在职晋升/涨薪）
- **目标用户**：要写绩效自评、要攒晋升证据的职场人 [E4]。
- **核心流程**：每周 2–5 分钟对话式 check-in（"No blank pages to fill"）→ AI 抽出成就/技能/影响 → 一键生成绩效自评 → 全文搜索找例子 [E4]。
- **2026 新增/细化**：**自动技能抽取 + 技能频次统计 + 缺口识别**（"Skill frequency tracking / Gap identification"）；**支持粘贴导入已有笔记**；错过一周可改月度 check-in [E4]。
- **检索**：全文搜索 + 按技能/项目筛选 + 日期范围 + 标签组织 [E4]。
- **定价**：Free $0，Pro 需登录查看（"View pricing"）[E5]。
- **对我们的含义**："**追问式录入**"和"**技能频次**"是两个我们完全没有的东西（我们只有 r16 的一次性 organize）。

#### ③ BragDoc — 开发者向，CLI + git 自动抽取（最"工程师原教旨"）
- **核心流程**：`npm i -g @bragdoc/cli` → `bragdoc extract` 分析 git commits → 抽取 achievements → 归到 workstreams → 生成周报/月报/绩效文档（PDF/Markdown）[E6]。
- **结构化**：impact rating 1–5 星、project tag、timeline 可视化 [E6]。
- **隐私**：CLI 本地跑，代码不出本机；云端只同步用户选择的内容 [E6]。
- **定价**：Free to start；AI 文档功能标 Beta [E6]。
- **对我们的含义**：学生没有企业 git 历史 → 这条"自动抽取"路线**不可复制**（与 v1 结论一致，见 §6）。但它的**"impact 评级 + 文档模板"**值得借：我们的 `strength`（high/medium/low）已经是同构物，可以更显性。

#### ④ Bloomly（前身 Bloom）— iOS 原生，证据"投递"进来
- **目标用户**：IC 与管理者，目标明确是"评审季/晋升包"[E8]。
- **捕获入口（最值得学）**：
  - 转发**表扬邮件**到个人 `@in.bloomly.cc` 地址，自动变成带日期的 artifact；
  - iOS 分享面板直接投递截图 / 链接 / PDF；
  - Whisper 实时语音转写 + 语法清理 [E9]。
- **结构化**：按 wins / learnings / challenges / skills / goals 自动归类的行为标注 [E9]。
- **输出**：weekly / mid-month / semi-annual / annual 绩效报告；半年与年终的 **Period Recap 叙事 deck**（archetype + themes + competency map）；简历 bullet / 面试故事 / 社交草稿 [E8][E9]。
- **定价**：Free（无限打字记录、1 个 Role、手动 tag、**streaks + calendar heatmap**）；Pro **$49.99/年**或 **$5.99/周**（含职业教练、Connected Work 拉 GitHub、Work Capture、语音、Google Drive 导入、全周期报告、Period Recap、LinkedIn/X 草稿、多 Role）；学生/教育者邮件申请特批 [E7]。
- **对我们的含义**：**"免费给热力图、付费给叙事报告"**这条免费层划线，比我们"免费不给 organize（402）"更细，也更适合我们做 P0 免费 + P1 计费。

#### ⑤ Prov — 反 gamification 的"每日一句 → 成就陈述"
- **核心流程**：一句粗糙记录（说或打）→ Gemini 润色成 achievement statement + 抽技能 + 归入 **8 个职业维度**（Execution / Leadership / Strategy / Communication / Improvement / Innovation / Protection / Knowledge）→ 周更 / 5 类 brief（绩效 / 面试 / 晋升 / 谈薪 / 自定义）[E10]。
- **检索**：可搜索档案 + **按技能筛选**；**原始输入永不覆盖**（polished 与 raw 并排保留）[E10]。
- **刻意不做**：官网明写 "No streaks, no scores, no badges / No push notifications / 100% on-device / AI with explicit consent only" [E10]。
- **定价**：Free 永久（无限记录 + 5 次 AI 增强/月 + 可搜索档案 + 导入导出）；Pro **€5/月（年付 €59.99）或 €7.99/月**；Lifetime **€179.99** [E10]。
- **对我们的含义**：**"raw 永不覆盖"**与我们的"原话永远可导出"是同一条红线，可以写进 UI 文案强化信任。它反 streak 的立场提醒我们：**streak 可以留，但不要发徽章**。

#### ⑥ Tenure — 私密日志 + 热力图（"日志本身就是产品"）
- **能力**：iOS 端 on-device 存储、**90 天 GitHub 式热力图**、Smart Tag Suggestions、**Smart Calendar Suggestions**（把日历里的会议/里程碑变成一键记录建议）、Apple Watch 快记、Siri Shortcuts、iPad 键盘快捷键 [E9]（注：来自竞品对比页，属性为竞品陈述）。
- **分层**：Career Insights 在 20 条记录后只有 1 次免费预览，Pro 计量 [E9]。
- **对我们的含义**：**日历建议**是学生侧可考虑的轻度"系统入口"（课程/社团会议），但需要日历权限，先不做。

#### ⑦ 其他：Garner / Notion·Coda·Google Docs 模板 / "AI skill" 形态
- **Garner**：iOS 单点 brag tracker，无 AI 生成，"log-as-you-go"，生态小 [E8]（第三方榜单提及，证据较弱）。
- **Notion / Coda / Google Docs**：模板路线。Coda 的唯一差异是"**manager 可见的共享 brag doc**"[E8]——我们没有 manager，不适用。
- **AI skill 形态（2026 新物种，值得警惕）**：社区已出现 Claude Skill 版 `brag-doc`：要求输入 win / impact / scope / evidence，输出"impact-first + 日期 + Maps to 能力项"的结构化条目，并直接对接 `self-review` 与 `promotion-packet` 两个下游 skill [E12]；中文侧牛客也出现"一个 skill 把项目经历变成简历亮点"的帖子 [E13]。
  → **含义**：brag doc 正在被"通用 AI + 提示词/skill"侵蚀。我们的护城河不是"能生成"，而是**结构化证据 + 不虚构校验 + 与学生场景（实习/校招/保研）绑定**。

### 2.2 第二层：相邻竞品（简历 / 求职工具里的"经历库"）

| 产品 | 定价（检索日） | 与"经历库/素材库"相关的实际能力 | 对我们的含义 |
|---|---|---|---|
| **Teal** | Free；Teal+ **$29/月、$79/季、$13/周** [E14] | 求职 CRM + 简历 builder + **LinkedIn 导入**预填工作经历；AI bullet 生成（按 JD 抽关键词）；match score；免费额度 10 bullet / 2 summary / 2 cover letter [E14] | 它的"库"其实是**简历里的经历条目**，不是独立证据库。我们用 organize 反着做（先证据后简历），差异是优势 |
| **Huntr** | Free；Pro **$40/月、$90/季、$160/半年** [E15] | Free 已含**无限 base resumes** + 2 份定制 + 100 个岗位跟踪；Pro 解锁无限定制/AI 生成 [E15] | "多份 base resume"是"素材库"的弱等价物；没有任何"日常记录"入口 |
| **Careerflow** | Free（1 份定制简历 / 10 个岗位）；Premium **$23.99/月**（年付≈$14.41/月）；Premium Plus **$44.99/月** [E16] | 简历 builder + job fit + LinkedIn optimizer + mock interview（最高档）[E16] | 又一个"无日常捕获"的求职工具 —— 说明**捕获入口**仍是差异化点 |
| **Simplify** | Simplify+ **$19.99/周、$39.99/月、$89.99/3 月**；每周 20 个 Autopilot credits [E17] | 免费层已含 Copilot 自动填表 + Resume Builder + Job Tracker + Gmail；付费加 AI tailor / cover letter / 推荐人 [E17] | "免费自动填表 + 付费 AI 写作"是我们**不能**打的战场（我们没有 ATS 数据）；再次确认我们只做"证据 → 素材" |
| **Enhancv** | Free 7 天；Pro 起 **€16.50**（季付）[E19] | 简历 builder + ATS check + 职位申请追踪 + 简历翻译 + bullet 生成 [E19] | 全是"写的时候"的工具，没有"平时记"的层 |
| **Kickresume** | Free；**$24/月、$18/月（季付）、$8/月（年付）**；**学生/教师免费**（ISIC/ITIC/UNiDAYS）[E18] | 40+ 模板、AI writer、ATS checker、Career Map、iOS/Android App、个人网站 [E18] | **学生免费**是它的获客钩子；我们的学生版定价策略要对齐这个锚点（不是 $24/月） |

**相邻层的结论**：这一层 6 个产品里，**没有一家做"日常证据捕获"**——它们的"库"都是简历条目的容器。我们 r10 的 `work_events` + episodes 是**更靠前**的资产；缺的是把资产"取出来用"的检索与出稿层。

### 2.3 第三层：AI 日记（回顾机制与"问账本"）

| 产品 | 定价（检索日） | 与 brag 相关的能力 | 对我们的含义 |
|---|---|---|---|
| **Reflection** | Free 永久（无限条目、月/年回顾、搜索、提醒、导入导出）；Premium **$8/月**（年付 $5.75/月）[E21] | **周/月回顾**自动生成；AI 增强搜索；自定义模板与标签；**Private Share Links**（单条加密分享）；**Reflection MCP**（让 Claude/ChatGPT 读写你的日记）[E21] | ①"周/月回顾"在免费层——我们的周整理却在付费墙后（organize 才是 402，digest 免费，但入口不显眼）；②**MCP** 是最新信号：用户想让自己的 AI 客户端读自己的记录，值得观察，不建议现在做 |
| **Rosebud** | 免费试用 + 订阅（价格本轮未取到）[E22] | **weekly reports** 提炼模式；长期记忆（付费）；语音记录；15 万+ 用户 [E22] | 回顾是留存引擎，不是增值功能 |
| **Day One** | 订阅制（plans 页 JS 渲染，本轮未取价）[E23] | streak（可**追溯补记修复**）、On This Day、小组件、Siri 快捷指令 | 补记修 streak 是"人性化"细节，P0-3 可顺手做（但需审计 occurred_at 变更） |
| **Mindsera** | 本轮未取到（`/pricing` 404，首页仅标题）[E24] | v1 已记录：Weekly Review Email、Story View（日/周/月/年）、Ask Your Journal | 保留 v1 结论，本轮**未复核**，引用需谨慎 |

### 2.4 中文生态（最容易被忽略、但决定学生是否"觉得亲切"）

| 产品 | 证据 | 与 brag 相关 | 对我们的含义 |
|---|---|---|---|
| **超级简历 WonderCV** | 官网：3000 万+ 用户、5000+ 模板、AI 简历生成、**JD 自动匹配 5000+ 表达模型**、岗位关键词密度检测、ATS 兼容校准、多端同步、名企热招 [E20] | 纯"写简历"路线，**没有日常记录/证据库**；靠模板量与 JD 匹配获客 | 中文用户对"简历工具"的预期是"模板 + JD 关键词"；我们的 Brag 必须先讲清"不是又一个简历工具" |
| **牛客** | 社区帖子"一个 skill，把'项目经历'变成'简历亮点'" [E13]（正文未取到） | 求职社区 + AI skill 讨论；说明**中文用户已在用通用 AI 做"经历 → 亮点"** | 我们的竞品不只是 App，还有"免费的 ChatGPT/Claude + 提示词" |
| **小红书** | 搜索命中"如何说出最有成就的一件事？一句公式搞定" [E25]（正文未打开） | 成就叙事以**图文模板/公式**形式传播 | 我们的"证据卡"如果能做成**可直接发小红书的图文**，是低成本传播点；但**不做公开主页**（见 §6） |
| **实习僧 / 脉脉 / 飞书·语雀模板** | 实习僧首页仅标题 [E26]；脉脉、飞书/语雀模板本轮**未取得可用证据** | — | 明确标注为**未验证**，不写结论 |

---

## 3. 相对 v1 报告的 7 个更新（2026-11 视角）

1. **品类重心从"记录"移到"出稿"**：BragBook 5 场景、Bloomly 全周期报告 + Period Recap、Prov 5 类 brief、BragDoc 三类文档。**"能生成"已不稀缺，"按场景 + 有证据 + 不虚构"才稀缺**。
2. **捕获入口外移**：邮件转发（Bloomly）、分享面板投递（Bloomly）、git CLI（BragDoc）、日历建议（Tenure）、五个集成（BragBook）。纯"打开 App 打字/说话"正在变成最弱的一种入口。
3. **免费层重新划线**：Bloomly 把 **streak + 热力图放免费**，把报告/教练/多 Role 放付费 [E7]。这比"核心功能整块 402"更利于留存。
4. **隐私/本地化成为卖点**：Prov 与 Tenure 都把 **on-device** 写在首屏 [E10][E9]；BragDoc 强调代码不出本机 [E6]。我们的"学校 Console 看不到原文"是同源叙事，应该在 Brag 页明说。
5. **反 gamification 出现**：Prov 明确 "No streaks, no scores, no badges" [E10]。→ 我们保留 streak + 热力图（学生侧正反馈有效），但**不做徽章/等级/排行榜**。
6. **AI agent skill 化**：Claude Skill 版 `brag-doc` 已能输出 "impact-first + Maps to 能力项" 并对接 self-review / promotion-packet [E12]；中文社区同步出现 [E13]。→ 我们的 prompt 槽位（`BRAG_ORGANIZE_EN`）应把**能力项映射**写进输出，而不是只写 bullet。
7. **学生定价被明确锚定**：Kickresume 学生免费 [E18]、Bloomly 教育者/学生特批 [E7]。→ 我们的学生版（Free / Brag $3.99）在价格上已优于这些 $24–$49/年产品，**要在文案里说出来**。

### 对 v1 的三处修正
- v1 写 BragBook 支持"一键 CSV/PDF/富文本"导出；本轮 features 页只证实 **CSV 导出 + 公开主页** [E1]，PDF/富文本**未证实**。
- v1 未提"**Dovetail** 集成"（2026 新增）[E1]。
- v1 把 Cruit 描述为"journal → 一键自评"；本轮补充其**自动技能抽取 + 技能频次 + 缺口识别 + 粘贴导入** [E4]——这直接影响我们 §4 的"结构化"差距判断。

---

## 4. 我们现在的真实状态（代码级核对）

### 4.1 已经有的（不要重复造）

| 能力 | 位置 | 说明 |
|---|---|---|
| 统一证据表 | `work_events`（capture / brag / interview_harvest 共用） | `ledger.go` 头部注释：唯一数据来源，不写事件表 |
| 账本概览 | `GET /api/ledger` → `captures_total / week_entries / by_origin / episodes / open_actions / weekly_digests / last_captured_at` | `ledger.go` `Summary()` |
| episodes | 建/列/详情/改/软归档（`DELETE` = `status=archived`） | 可挂 `capture_ids`，归属校验严格 |
| 周整理（零 LLM） | `GenerateWeeklyDigest`：条目数 / 来源分布 / tags top8 / 3 条高光 / episode 更新 | **确定性聚合**，`(account, week_start, tier)` 唯一 |
| 成长动作 | `growth_actions`：`source ∈ manual/review/brag/weekly/direction`，`linked_brag_ids[]` | **这就是现成的"待补全任务"载体** |
| 素材整理（LLM） | `POST /api/brag/organize`：`materials[]`（bullet / why_fit / strength / missing_facts / grounded / number_issues）+ `fit_summary` + `not_recommended` | 配额 `quota.{free,brag,std}.organize_per_month`（0/1/3），失败退款 |
| 证据卡分享（r19） | `BragOrganizeView.buildEvidenceCard`：英文纯文本、默认匿名、去链接/邮箱/电话/公司名 | 系统 ShareSheet，无公开链接、无服务器写入 |
| 学生六字段证据 | `student.Evidence{Role,Scale,Action,Result,Number,Artifact,Tags}` + `HasEvidence` | `POST/GET /api/student/brags`；**主 App 未接** |
| streak | `handleHomeStatusV71`：最近 30 天逐日倒推 | 只有首页一行文案，账本页未用 |
| 原始文本编辑 | `PUT /api/captures/{id}` | 补全证据可直接复用 |

### 4.2 明确没有的（本轮核对）

- **检索**：`/api/timeline` 无 `q` / `kind` / `tag` / 时间范围参数；`TimelineEvent` 无 tag/kind 字段；随手记页仅本地 `localizedCaseInsensitiveContains` 且只渲染前 20 条。
- **热力图**：无按天分布接口、无网格视图（全仓 `heatmap` 只出现在 GrowthArchiveView 的付费权益文案里）。
- **待补全队列**：`has_evidence` 只在学生 API 暴露；主 App 账本页无入口。
- **提醒/小组件**：无 `UNUserNotificationCenter`、无 Widget target、无 App Group（`ios/` 下仅 `PivotPath` / `PivotPathUITests` 两个 target）。
- **AI 追问**：organize 是一次性请求-响应；无多轮；结果**不落库**（`docs/v71-r16-brag-organize.md` §E 明写"离开页面即丢弃，重新整理会再扣 1 次"）。
- **场景输出**：只有"简历素材"与"证据卡"；无自评 / 1:1 / LinkedIn / STAR。
- **导入**：无粘贴导入、无文件导入。

---

## 5. 功能差距矩阵（12 维度）

图例：● 完整 · ◐ 部分 · ○ 无 · — 不适用

| 维度 | PivotPath | BragBook | Cruit | BragDoc | Bloomly | Prov | Tenure | 相邻层最佳 | 结论 |
|---|---|---|---|---|---|---|---|---|---|
| 1 捕获（语音/文字） | ● 录音 + 文本，10 秒可存 | ● 模板 30 秒 | ● 对话 2–5 分钟 | ◐ CLI 抽取 | ● 打字/语音/邮件/分享 | ● 说或打 | ● 打字/听写/手表 | ○ | **不落后**，但入口单一 |
| 2 捕获（系统入口） | ○ | ● 5 个集成 + 周提醒 | ○ | ● git | ● 邮件转发 + 分享面板 | ○ | ● 日历建议 + Watch + Siri | ○ | 差距在"非 App 内入口" |
| 3 结构化（STAR/指标/技能） | ◐ 六字段（学生侧）+ S34（kind/title/summary/tags/quantifiers）；**无 STAR、无 action/result 拆分** | ◐ 标题/描述/指标/链接/图片 | ● 成就 + 技能 + 频次 + 缺口 | ● impact 1–5 星 | ● wins/learnings/challenges/skills/goals | ● 8 维度 | ◐ Smart Tag | ◐ | **中段**：六字段是资产，但没被 UI 用起来 |
| 4 检索筛选 | ○（仅本地 contains，前 20 条） | ● 搜索 + 时间预设 + tag + tools | ● 全文 + 技能/项目 + 日期 | ◐ 标签/项目 | ● 搜索 + 技能筛选 | ● 搜索 + 技能筛选 | ◐ | ● Teal/Huntr 的岗位筛选 | **最大差距** |
| 5 待补全队列 | ○（数据有，入口无） | ● Drafts | ○ | ○ | ◐ 证据可后补 | ● raw 保留 | ○ | ○ | **低成本高收益** |
| 6 统计/streak/热力图 | ◐ 仅首页 streak | ● 月历热力图 + 周 streak | ◐ | ◐ timeline | ● streak + 月历（免费） | ○（刻意无） | ● 90 天热力图 | ◐ | **差距明显但成本低** |
| 7 提醒/小组件 | ○ | ● 周提醒邮件 | ● 周 check-in 提醒 | ○ | ◐ 提醒 | ○（刻意无推送） | ● Watch/Siri | ● Reflection 每日提醒 | 后置（需新 target） |
| 8 周/月回顾 | ◐ 手动生成周整理（零 LLM） | ◐ | ● 一键自评 | ● 周报/月报 | ● weekly→annual + Period Recap | ● weekly update | ◐ Insights | ● Reflection 周/月回顾（免费） | 有数据、缺"自动回流" |
| 9 AI 追问 | ○ | ○ | ● 对话式 check-in | ○ | ● Reflect prompts | ◐ | ◐ | ● Mindsera Ask Journal | 中等优先级 |
| 10 场景化输出 | ◐ 简历素材 + 证据卡 | ● 5 场景 | ● 自评/简历/面试/LinkedIn | ● 3 类文档 | ● brag doc/报告/bullet/面试/社交 | ● 5 类 brief | ○ | ◐ Kickresume 面试题库 | **第二差距** |
| 11 分享/隐私 | ● 匿名证据卡 + 原话可导出 + 学校不可见 | ● 公开主页（我们不抄） | ● 加密私有 | ◐ 本地 | ◐ 私有分享链接 | ● on-device | ● on-device | ● Reflection 单条加密分享 | **我们合规姿势最好**，但要讲出来 |
| 12 集成/导入 | ○ | ● GitHub/Jira/Linear/Asana/Dovetail | ◐ 粘贴导入 | ● git | ● GitHub + 邮件 + GDrive | ○ | ● 日历 | ◐ Teal LinkedIn 导入 | 只做"粘贴导入"，不做自动同步 |

**一句话**：我们的**捕获与隐私不落后**，**结构化中段**，**检索、待补全、热力图、场景输出**四项落后，且这四项恰好是**零 LLM 或低 LLM 成本**能补的。

---

## 6. P0 / P1 / P2 增强建议

> 成本口径：S ≈ 1–3 人日，M ≈ 4–7 人日，L ≈ 8+ 人日（含联调与 UI 验收）。
> "计配额"一栏写"否"的，均不触发 LLM、不写 `llm_calls`、不计 `quota_ledger_entries`。

### P0（建议本迭代就做，全部零 LLM）

| 编号 | 建议 | 用户价值 | 成本 | LLM/配额 | 与 r16/r19 关系 | 现在做？ |
|---|---|---|---|---|---|---|
| **P0-1** | **账本检索与筛选**：新增 `GET /api/ledger/entries?q=&kind=&tag=&from=&to=&missing=&cursor=&limit=`；iOS 账本页加搜索框 + 时间预设（本周/本月/本学期/全部）+ kind/tag chips；命中词高亮；结果分页 | 解决"记了但找不到"。Cruit 官网原话就是行为面试场景："Need an example of your leadership? Search your journal" [E4] | M（后端 2–3 + iOS 3–4） | 否 | r16 的 organize 可以用同一套筛选（`capture_ids` 只接受 `we_...`，天然对齐） | **是**（补齐 v1 已拍板的 FR-15） |
| **P0-2** | **待补全队列**：`missing=evidence`（`evidence_json` 六字段缺失）与 `missing=number`（无量化）两个筛选；r16 的 `missing_facts` 写成 `growth_actions(source='brag', linked_brag_ids=[brag_id], rationale=缺什么)`；账本页"待补全 N 条"入口 + 补全 Sheet（`PUT /api/captures/{id}`） | 把"先记下来、细节后补"变成可见队列。BragBook Drafts 证明这是刚需 [E1] | M（后端 2 + iOS 2–3） | 否 | **不新增表**：直接复用 r10 的 `growth_actions`；r16 的 `missing_facts` 从"一次性展示"变成"持久任务" | **是** |
| **P0-3** | **统计条 + 热力图**：新增 `GET /api/ledger/activity?days=90`（`GROUP BY date(occurred_at)`）；账本页顶部 13×7 网格 + 本周/累计/连续天数；streak 逻辑与首页抽公共函数 | "账本在增值"的最直观证据；Bloomly 免费层就给 [E7]，Tenure 用它当主视觉 [E9] | S–M | 否 | 复用 `Summary()` 已有统计口径，避免两套数字打架 | **是** |

### P1（下一迭代，部分计配额）

| 编号 | 建议 | 用户价值 | 成本 | LLM/配额 | 与 r16/r19 关系 | 现在做？ |
|---|---|---|---|---|---|---|
| **P1-1** | **场景出口 A：零 LLM 的 STAR 卡**——把六字段（Role/Scale/Action/Result/Number/Artifact）拼成 STAR 四段，一键复制/分享 | 面试前直接背；学生最高频场景 | S | 否 | 复用 r19 的纯文本分享管线（`ShareSheet`），不碰配额 | **是**（先验证需求，再上 LLM） |
| **P1-2** | **场景出口 B：LLM 版自评 / 1:1 / STAR**——`POST /api/brag/scenes` 或给 organize 加 `scene` 参数；新 prompt 槽 `BRAG_SCENES_EN` | 从"素材"升级到"成稿"；对标 BragBook 5 场景 [E1] | M | **是**，建议新配额键 `quota.{brag,std}.brag_scene_per_month`（默认 2/6，free 0） | 依赖 r16 的 grounding 校验（`why_fit` 共同词、数字来源）直接复用；**需解决结果不落库**（见下） | 否——先做 P1-1 |
| **P1-3** | **周回顾 v2**：把 `weekly-digests` 做成"周日晚自动生成 + 站内卡片 + 可选 LLM 叙事（计配额）"；规则版免费 | 回流引擎（Reflection 免费给 [E21]、Rosebud 靠它留存 [E22]） | M | 规则版否；叙事版是 | 复用 `GenerateWeeklyDigest`，只加"自动触发"和"卡片" | 规则版：是；叙事版：P2 |
| **P1-4** | **本地提醒**：周日 20:00 "本周还差一条记录"；连续 3 天未记则一次温和提醒 | 拉回沉默用户；BragBook 周提醒是标配 [E2] | S | 否 | 与 streak 联动，不改后端 | 是（但需通知权限文案，避免打扰） |

### P2（观察/后置）

| 编号 | 建议 | 用户价值 | 成本 | LLM/配额 | 关系 | 现在做？ |
|---|---|---|---|---|---|---|
| **P2-1** | **问账本（语义问答）**："我有哪些体现领导力的例子？" | 检索的高级形态（Mindsera/Reflection/Life Note 均已验证） | L | 是（计教练配额，已有 `quota.*.coach_per_month`） | 与 `feature.ask_ledger` 开关并存，需先定义检索范围（仅本人 active、跳过 sensitive=high） | 否 |
| **P2-2** | **On This Day / 学期回顾**：按学期节奏（3–6 月、9–12 月）回看 | 比"去年今日"更贴学生 | S | 否 | 复用 digest 表，按学期聚合 | 可延后 |
| **P2-3** | **粘贴导入**：把旧笔记/备忘录整段粘进来，走 S34 整理 | 迁移成本；Cruit 已支持 [E4] | M | 是（S34 已有日限 40 条护栏） | 复用 `POST /api/captures` + 异步整理 | 否 |
| **P2-4** | **小组件**：streak + 本周条数 | 系统入口；Tenure/Bloomly 都有 | L（**需新增 Widget target + App Group**） | 否 | 与 P1-4 同批设计 | 否 |
| **P2-5** | **organize 结果落库**：`organize_runs` 表或复用 `merge_sessions` | 换方向/回看不重复扣配额 | M | 否 | 直接解决 r16 §E 的"离开即丢"；**建议随 P1-2 一起做** | 否（但与 P1-2 绑定） |

### 三条"先做"的排序理由

1. **P0-1 检索**：v1 报告已经把它定为 P0（FR-15），但代码里只有本地 `contains`。品类及格线不补，后面所有"复用"都无从谈起。
2. **P0-2 待补全**：**数据已经在库里**（`evidence_json` + `HasEvidence` + `missing_facts`），只差一个筛选和一个入口。投入产出比最高。
3. **P0-3 热力图**：一条 SQL + 一个网格。它是"用户相信账本在长大"的唯一可视化证据，且免费层给得起（Bloomly 已验证 [E7]）。

---

## 7. 明确"不做什么"及理由

| 不做 | 谁在做 | 理由 |
|---|---|---|
| **公开主页 / 公开分享链接** | BragBook [E1]、Bloomly（私有链接）[E21]、Kickresume（个人网站）[E18] | **学生隐私红线**：学校 Console 都看不到原文，公开主页更不可能。r19 的"匿名证据卡 + 系统分享"是这条红线下能做到的最大值，保持现状 |
| **社交 feed / 关注 / 点赞** | 无直接竞品在做（LinkedIn 侧除外） | 无场景；会把"私密证据"变成表演，直接伤害记录真实性 |
| **自动导入（GitHub / Jira / 日历 / 邮箱转发）** | BragBook [E1]、BragDoc [E6]、Bloomly 邮件转发 [E9]、Tenure 日历建议 [E9] | 学生侧**没有对应数据源**（课程系统/社团系统无 API）；邮箱转发涉及第三方传输与合规；与"最小采集"纪律冲突。**只做 P2-3 粘贴导入** |
| **manager/团队共享 brag doc** | Coda（团队可见）[E8] | 我们的用户是学生，没有 manager；教师侧只需要聚合信号，不需要原文 |
| **徽章 / 等级 / 排行榜 / 积分** | Tenure（Bronze/Silver/Gold）[E9] | Prov 的反面证据说明"gamification 会劝退一部分用户"[E10]；学生侧已有 streak + 热力图足够，徽章会把"记录"变成"刷分" |
| **每条记录都 AI 润色** | BragBook（AI impact statements）[E1]、Prov（每条 enrich，5 次/月免费）[E10] | ①成本随记录数线性增长；②每条都润色会诱导"为好看而写"，与"不虚构"冲突。我们保留"整理时统一润色"（r16 organize）的批处理路线 |
| **自动写简历 / 合并即写入** | 无竞品敢做（都要用户确认） | 既有纪律（r16 §C：不自动写简历），也是信任资产 |
| **地图 / 打印书 / 心情追踪** | Day One | 与求职场景无关 |

---

## 8. 对现有 r16 / r19 的影响清单（实施前必读）

| 建议 | schema | config_items | prompt_versions | 付费墙 | 风险 |
|---|---|---|---|---|---|
| P0-1 | 无（只读查询，可加复合索引 `(account_id, occurred_at)`） | 无 | 无 | 无 | 分页与 `q` 的 SQL 注入/性能；建议 `LIKE` 上限 + 结果上限 200 |
| P0-2 | 无（复用 `growth_actions`） | 无 | 无 | 无 | 去重：同一 brag 同一缺口不要重复建 action（用 `linked_brag_ids` + `source='brag'` 查重） |
| P0-3 | 无 | 无 | 无 | 无 | streak 两处算法漂移 → 抽公共函数；跨时区（UTC vs 本地）需明确口径 |
| P1-1 | 无 | 无 | 无 | 无 | 六字段可能为空 → 空字段要显式写"未填写"，不能编 |
| P1-2 | 可能需要 `organize_runs`（或复用 `merge_sessions`） | 新增 1–2 个 quota 键 + 1 个 `model.*_budget_out` | 新增 `BRAG_SCENES_EN` | 是（新增计费点） | **必须复用 r16 的 grounding / number 校验**，否则场景版会绕过"不虚构" |
| P1-3 | 无（digest 表已够） | 可选 1 个开关 | 叙事版需 1 个槽 | 叙事版计配额 | 自动生成不能写"假回顾"：0 条记录时必须如实说"本周没有记录"（已有行为，保持） |
| P1-4 / P2-4 | 无 | 无 | 无 | 无 | 通知权限被拒后的降级文案；Widget 需新 target，注意签名与 App Group |

---

## 9. 建议路线（3 个迭代）

- **迭代 A（本周）**：P0-1 + P0-3。产出：能搜、能筛、能看到热力图。验收：同一账号 50 条记录，搜"团建"能在 1 屏内命中并高亮；热力图与 `/api/ledger` 的 `captures_total` 一致。
- **迭代 B（下周）**：P0-2 + P1-1。产出：待补全队列 + STAR 卡。验收：r16 整理出的 `missing_facts` 在 24h 内出现在账本"待补全"，补全后队列减少。
- **迭代 C（再下周，需拍板）**：P1-3 规则版 + P1-4 本地提醒；同时评估 P1-2（LLM 场景）是否值得新增配额点。

---

## 10. 来源（检索日期 2026-11-17）

**直接竞品**
- [E1] BragBook Features — https://bragbook.io/features
- [E2] BragBook vs Google Docs（页面标注 Last updated 2026-08-30）— https://bragbook.io/vs-google-docs
- [E3] BragBook 首页（产品截图含 Entries/Collections/Drafts）— https://bragbook.io/
- [E4] Cruit Journaling — https://www.askcruit.com/features/journaling
- [E5] Cruit Pricing（Free $0；Pro "View pricing"）— https://www.askcruit.com/pricing
- [E6] BragDoc — https://bragdoc.ai/
- [E7] Bloomly Pricing — https://bloomly.cc/pricing/
- [E8] Bloomly《Best Brag Doc Apps 2026》（页面标注 Last reviewed 2026-05-25；竞品自家榜单）— https://bloomly.cc/best/brag-doc-apps/
- [E9] Bloomly vs Tenure（竞品对比页，Tenure 能力为竞品陈述）— https://bloomly.cc/vs/tenure/
- [E10] Prov 官网（含定价、8 维度、"No streaks/scores/badges"）— https://www.getprov.app/
- [E11] Tenure App Store 列表（仅元数据，未取得内购价）— https://apps.apple.com/app/id6757939990
- [E12] Claude Skill `brag-doc`（SKILL.md 原文）— https://raw.githubusercontent.com/mohitagw15856/pm-claude-skills/refs/heads/main/skills/brag-doc/SKILL.md

**中文生态**
- [E13] 牛客《一个skill，把"项目经历"变成"简历亮点"》（仅标题，正文未取到）— https://www.nowcoder.com/discuss/913738852617977856
- [E20] 超级简历 WonderCV — https://www.wondercv.com/
- [E25] 小红书《如何说出最有成就的一件事？一句公式搞定！》（搜索命中，未打开）— https://www.xiaohongshu.com/discovery/item/643e59a80000000007038a75
- [E26] 实习僧首页（JS 渲染，仅标题）— https://www.shixiseng.com/

**相邻简历/求职**
- [E14] Teal 测评（ToolChase，页面标注 Last verified 2026-07）— https://toolchase.com/tool/teal/
- [E15] Huntr FAQ（页面标注 2026-05-01；含 Free/Pro 定价）— https://help.huntr.co/en/articles/9806024-faq
- [E16] Careerflow 测评（Weekday，Last updated 2026-10-27）— https://www.weekday.works/post/careerflow-ai-review
- [E17] Simplify+ 功能与定价（帮助中心）— https://help.simplify.jobs/help/articles/articles/5623502-whats-included-in-simplify-features-and-pricing
- [E18] Kickresume Pricing（含学生免费）— https://www.kickresume.com/en/pricing/
- [E19] Enhancv Pricing — https://enhancv.com/pricing/

**AI 日记**
- [E21] Reflection Premium（含 MCP、私密分享链接、周/月回顾）— https://www.reflection.app/premium
- [E22] Rosebud 首页（weekly reports、长期记忆）— https://www.rosebud.app/
- [E23] Day One Plans（JS 渲染，未取到价格）— https://dayoneapp.com/plans/
- [E24] Mindsera 首页（JS 渲染，仅标题；v1 结论本轮未复核）— https://mindsera.com/

**内部事实源（非 URL）**
- `server/internal/ledger/ledger.go`（Summary / GenerateWeeklyDigest / GrowthAction / Episode）
- `server/internal/student/brags.go`（`Evidence` 六字段与 `HasEvidence`）
- `server/internal/httpapi/v45_routes.go`（`/api/timeline` 仅 cursor+limit）
- `server/internal/httpapi/resume_v71_routes.go`（`handleHomeStatusV71` 的 streak）
- `ios/PivotPath/Features/Capture/CaptureTabView.swift`（本地过滤 + `prefix(20)`）
- `ios/PivotPath/Core/Models.swift`（`TimelineEvent` 字段）
- `docs/v71-r16-brag-organize.md`（配额、grounding、§E 边界）
- `02-UX-FLOWS.md` §11.1 / §11.4 / §12.5 / §13.5
