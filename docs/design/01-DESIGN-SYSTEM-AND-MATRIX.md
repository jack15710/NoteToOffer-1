# 设计系统 + 20 套风格矩阵（v1，压缩版）

> 配合 `00-PRINT-CONTRACT.md` 使用。契约管"不能违反"，本文件管"20 套怎么不撞车"。
> **英文是唯一设计语言**；中文只做不缺字冒烟。

---

## 1. 字体配对（只用契约 §5 白名单）

| 代号 | 拉丁主 | 中文兜底 | 适用族 | 禁用场景 |
|---|---|---|---|---|
| **S1** | `"Helvetica Neue", Helvetica, Arial` | `"PingFang SC"` | swiss / tech / executive | 需要文学感的杂志版 |
| **S2** | `Georgia, "Times New Roman"` | `"Songti SC"` | editorial / academic | 小字号密排（Georgia 小字偏胖） |
| **S3** | `"Avenir Next", Avenir, "Helvetica Neue"` | `"PingFang SC"` | tech / modern swiss | 严肃学术 |
| **S4** | `Didot, "Bodoni 72", "Hoefler Text", Georgia` | `"Songti SC"` | 仅标题（name/masthead） | 正文（Didot 小字发虚） |

规则：`font-family: <拉丁>, <中文兜底>, sans-serif`；**不允许**中文兜底排第一。数字一律 `font-variant-numeric: tabular-nums`。

## 2. 字号阶梯（pt）

| 元素 | 1 页版 | 2 页版 | 字重/字距 |
|---|---|---|---|
| Name | 26–30 | 24–28 | 700 / `-.01em`（衬线用 500） |
| Headline | 10.5 | 10 | 500 / `.10em` 大写 |
| Section head | 9.6 | 9.2 | 700 / `.12em` 大写或 small caps |
| Entry org | 11 | 10.6 | 700 |
| Entry role | 10 | 9.8 | 500，accent 色 |
| Body | 10.4 | 10 | 400 / 行距 1.42（1 页版 1.48） |
| Bullet | 10.2 | 9.8 | 行距 1.38 |
| Meta / date | 8.8 | 8.6 | 500 / `tabular-nums`，右对齐 |
| Rail 正文 | 9.2 | 8.9 | 400 / 行距 1.42 |
| Footer | 7.6 | 7.6 | 500 / `.06em` |

下限（硬）：body ≥9.5pt、rail ≥8.4pt、footer ≥7.5pt。

## 3. 间距节奏（4pt 基准）

| 位置 | 1 页版 | 2 页版 |
|---|---|---|
| 章节之间 | 8.5mm | 7mm |
| 章节标题→首条 | 3.2mm | 2.8mm |
| 条目之间 | 5.2mm | 4.2mm |
| 条目头→首要点 | 1.6mm | 1.4mm |
| 要点之间 | 1.1mm | 0.9mm |
| 页边距 | 16mm | 14mm（≥12.7） |

## 4. 色板（6 组，均需过 G9 灰度可分、G10 深色 ≤20%）

| # | 名称 | accent | ink | muted | line | soft | 备注 |
|---|---|---|---|---|---|---|---|
| P1 | Ink Navy | `#1F2A44` | `#111827` | `#5F6B7A` | `#CFD6E2` | `#F6F7F9` | 最稳，深色可做满版 rail |
| P2 | Burgundy | `#6E2437` | `#1A1517` | `#6B5B60` | `#D8C8CC` | `#F8F3F4` | 学术/金融 |
| P3 | Forest | `#1F3D2B` | `#121A15` | `#5C6B62` | `#C9D6CC` | `#F3F7F4` | 低调 |
| P4 | Graphite | `#333333` | `#111111` | `#6B6B6B` | `#D7D7D5` | `#F7F7F5` | 纯灰阶，黑白打印首选 |
| P5 | Teal | `#0F4C5C` | `#10242A` | `#5A7076` | `#C9DDE2` | `#F1F7F9` | tech |
| P6 | Copper | `#8A5A2B` | `#1C1611` | `#6E6156` | `#E0D2BF` | `#F8F4EE` | 暖色，克制 |

强调色只用于：姓名下划/章节编号/角色名/细线/小色块。**不用于正文**。

## 5. 章节标题 5 种处理

1. **数字编号** `01 — SUMMARY`（swiss / tech）
2. **通栏细线 + 全大写小字距**（executive / academic）
3. **左色块 + 大写**（editorial 变体）
4. **小型大写字距更宽 + 无编号**（editorial / academic）
5. **反白条**（tech / kimi 带）

同一套模板内只用一种；允许"标题 + 右侧细线延伸"这类组合。

## 6. 页脚 / 续页头

- 2 页：`Page 1 of 2` 右下，8.4pt→7.6pt，`#8C8C8F`；续页头 `Name · Title` 距顶 12mm，下 0.5pt `#DCDCDC` 线。
- 1 页：都**不要**。
- 中文版文案仅作兼容，不在本表约束内。

---

## 7. 20 套矩阵（id 不可改，概念/外观全改）

| # | id | 族 | 概念名 | 差异轴 | 字体 | 色板 | 1 页版 | 2 页版 | 参考血统 |
|---|---|---|---|---|---|---|---|---|---|
| 1 | `executive_sidebar` | executive | The Rail | 左侧 34% 深色满版 rail，只在 p1 | S1 | P1 | rail 单页满高，技能/教育/荣誉全进 rail | rail 只 p1；p2 10mm 窄条 + 续页头 | 投行/高管 resume |
| 2 | `executive_sidebar_burgundy` | executive | Burgundy Ledger | rail 移右侧 28%，账本式细线 | S1 | P2 | 右 rail 窄，正文左对齐留白大 | p2 无 rail，靠细线分节 | 私人银行年报 |
| 3 | `bold_header_burgundy` | executive | Board Brief | 全宽报头 + 两栏正文 | S1 | P2 | 报头含联系方式两行，正文两栏 | p2 单栏（栏宽与 p1 对齐） | 董事会简报 |
| 4 | `kimi_navy_copper_sidebar` | executive | Navy & Copper | 深色 rail + 铜色 0.5pt 双线 | S2 标题/S1 正文 | P6 | rail 在上 55%，正文在下（单页三段式） | rail 只 p1，p2 纯白 + 抽屉式条目 | 奢侈品牌年报 |
| 5 | `classic_serif_navy` | swiss | Navy Grotesk | 严格左对齐栅格，无任何装饰线 | S1 | P1 | 单栏，章节靠间距分隔 | p2 顶部续页头 + 同样式单栏 | 瑞士国际主义 |
| 6 | `modern_grid` | swiss | Swiss Grid | 12 栏网格，两列并置 | S1 | P4 | 左右两列：左接触/技能，右经历 | p2 单列接续，标题跨栏 | Josef Müller-Brockmann |
| 7 | `modern_grid_navy` | swiss | Atlas | 网格 + 一条竖向主轴线 | S3 | P1 | 轴线在 1/3 处，右侧内容 | p2 轴线延伸，无 rail | 年度报告目录页 |
| 8 | `kimi_warmgray_sidebar` | swiss | Warm Gray | 浅灰 rail（非深色），靠灰阶分层 | S3 | P4 | 浅灰 rail 32%，正文白 | p2 白底，灰线分节 | 北欧极简 |
| 9 | `editorial` | editorial | Editorial | 衬线报头 + 首字下沉 + 双栏 | S2 标题/S1 正文 | P2 | 报头通栏，正文 1.5:1 双栏 | p2 单栏，栏宽与左栏对齐 | Monocle 杂志 |
| 10 | `classic_serif` | editorial | Bookman | 居中衬线报头，双细线框 | S2 | P2 | 居中报头 + 单栏 | p2 顶部细线 + 单栏 | 哈佛 CV |
| 11 | `kimi_plum_band` | editorial | Plum Band | 每章节一条反白紫色标题带 | S2 标题 | P2 | 带子从上到下贯穿 | p2 带子只用于章节标题 | 画册/展览手册 |
| 12 | `kimi_rose_block` | editorial | Rose Block | 首段做成色块引文 | S2 | P2 | 顶部色块含 summary | p2 无大色块，仅小色块标章节 | 时尚杂志 |
| 13 | `bold_header` | tech | Signal | 巨大无衬线名字 + 指标 chips | S1 | P1 | 报头含 3 个指标 chip | p2 报头压缩为续页头 | 产品发布页 |
| 14 | `kimi_teal_sidebar` | tech | Teal Stack | 右侧青灰 rail + 圆点要点 | S3 | P5 | rail 含技能矩阵（2 列） | p2 无 rail，圆点改横线 | SaaS 官网 about |
| 15 | `kimi_indigo_sidebar` | tech | Indigo | 深靛 rail + 等宽数字 | S1 正文/S4 标题 | P5 | rail 28%，日期用等宽 | p2 纯白 + 章节编号继续 | 数据团队 resume |
| 16 | `kimi_coral_lines` | tech | Coral Rules | 珊瑚色 2pt 横线贯穿 | S3 | P5 | 每条经历上下各一条线 | p2 线延续，页底加终止线 | 现代 CV 模板 |
| 17 | `timeline` | academic | Chronology | 左侧年份轨 + 竖线贯穿 | S2 标题/S1 正文 | P3 | 年份 82px 固定列 | p2 竖线继续，年份不重复 | 学术 CV / 履历 |
| 18 | `kimi_turquoise_sidebar` | academic | Turquoise CV | 上方色带 + 双栏正文 | S2 | P3 | 报头色带 + 两栏（教育/技能在右） | p2 无带，单栏 | 欧陆 CV |
| 19 | `kimi_orange_sidebar` | academic | Amber CV | 无侧栏，右侧缩进块 | S2 | P6 | 大边距，右侧 22% 留白放日期 | p2 同构 | 日式极简 |
| 20 | `kimi_brown_gold` | academic | Brown & Gold | 棕色报头块 + 金色 4pt 底线 | S2 | P6 | 报头块 40mm 高 | p2 报头缩为细线 | 常春藤 CV |

**硬规则**：同族 4 套必须在"rail 位置 / 栏数 / 标题处理 / 分隔方式"四项里至少 3 项不同；只换颜色不算新模板。

---

## 8. Rubric（100 分）

| 维度 | 权重 | 85 分 | 92 分 | 96 分 |
|---|---|---|---|---|
| 栅格与对齐 | 25 | 对齐一致，无错位 | 有明确栅格，跨页栏宽一致 | 视觉动线可追踪，跨页严丝合缝 |
| 字体与英文排版 | 25 | 层级清楚，无孤儿标题 | small caps/字距/数字对齐到位 | 中西文配对讲究，标点与断词专业 |
| 留白与密度 | 20 | 两页都 ≥85%，无空洞 | 密度有节奏，条目呼吸一致 | 密而不堵，留白成构图一部分 |
| 色彩与印刷 | 15 | 灰度可分，深色 ≤20% | 强调色克制，线色统一 | 色板有性格且能黑白复印 |
| 细节工艺 | 15 | 页码/续页头/线宽正确 | 悬挂缩进、日期右对齐精确 | 0.5pt 线一致、边距整数、无毛刺 |

90 分 = 每维都 ≥85 且至少三维 ≥92。低于 90 打回重做。

### 8.1 两条"指标查不出、必须人看"的否决项

1. **阅读顺序**：双栏/多栏模板必须**栏目自洽**——遮住右栏只读左栏、遮住左栏只读右栏，两边都要各自可读；任何一栏里出现"没有章节头的半截内容"直接打回。（`bold_header_burgundy` v1 就是这么挂的：gate 全过，但右栏从半句话开始。）
2. **孤块**：任何一条线、一个色块、一块留白，都要能说出它属于哪个结构；说不出就是"看起来像失误"，打回。

---

## 9. 阶段（stage）：同一套模板服务三种人

引擎按**最早工作年份**自动推断，模板不用管；`newgrad` 阶段章节顺序会自动变。

| stage | 年限 | 章节顺序 | 页数预期 |
|---|---|---|---|
| `newgrad` | 0–1 年 | Summary → Highlights → **Education** → Experience → **Projects** → Skills → Certs → Awards | 1 页 |
| `mid` | 2–10 年 | Summary → Highlights → Experience → Projects → Skills → Education → Certs → Awards | 1–2 页 |
| `senior` | 11+ 年 | Summary → Highlights → Experience → Projects → Education → Skills → Certs → Awards | 2 页 |

### 5 套「应届优先」模板（每族挑最合适的一套，不强制一族人一套）

| id | 族 | 为什么适合应届 |
|---|---|---|
| `classic_serif` | editorial | 哈佛式单栏，教育/项目靠前，校招最稳 |
| `modern_grid` | swiss | 纯栅格、无重色块，两栏技能 + 项目紧凑 |
| `bold_header` | tech | 报头 + 技术栈突出，适合 SDE/数据 |
| `kimi_coral_lines` | tech | 线条分节、信息密度高，项目多也不乱 |
| `kimi_orange_sidebar` | academic | 大留白、无侧栏，适合研究/实习型简历 |

**应届优先模板的额外要求**
1. 1 页是默认形态，教育必须落在**第一页上半部分**（不许塞进侧栏底部或第 2 页）
2. 项目块要紧凑：项目名 + 技术栈 + 1–2 条量化要点，不要每条占 4 行
3. 技能允许**两栏**排布（6 组在单页里最容易失衡）
4. 避免大面积深色（校招场景更看"干净、易扫读"）；深色面积建议 ≤8%
5. 必须有 Projects / Technical Skills / Leadership 的样式，不能只按"资深经历"设计

其余 15 套按 `audience: all` 处理，靠 stage 调整章节顺序即可。
