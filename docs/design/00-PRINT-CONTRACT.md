# 打印模板契约 v1（北美市场 · 线下打印）

> 这份文档是**法律**：20 套模板的设计、实现、验收都以它为准。
> 设计自由在"审美层"，不在"契约层"。任何一条硬门槛不过，模板不得上线。
>
> 归属：引擎/DOM/分页 = 工程（不许设计师改）；字体/字号/间距/颜色/版式 = 设计师。

---

## 1. 市场前提（北美，不是中国）

| 项 | 规定 | 原因 |
|---|---|---|
| 纸张 | **Letter 8.5×11in = 215.9×279.4mm 为默认**；A4 为可选项 | 北美打印/投递默认 Letter，A4 会被缩放或裁边 |
| 语言 | **英文是唯一设计与验收语言**。中文只做「不缺字/不破版」冒烟，不作设计输入、不为它调字号行距间距 | 产品只上架北美；`zh-Hans` 只是 App 第二语言包，不是模板目标 |
| 页数 | **1 页或 2 页**，绝不出第 3 页；内容够满 1 页就出 1 页 | 北美 <10 年经验默认 1 页 |
| 照片 | **禁止** | 北美简历不放照片（反歧视/ATS） |
| 生日/年龄/婚否/身份证/住址门牌 | **禁止** | 同上；只到 City, State |
| "References available upon request" | **禁止** | 过时 |
| 日期 | `Jan 2022 – Present` 或 `2022 – 2025`，**en dash（–）** | 北美术式 |
| 章节名 | `SUMMARY / EXPERIENCE / EDUCATION / SKILLS / CERTIFICATIONS / AWARDS` | ATS 与招聘官习惯 |
| 页码 | `Page 1 of 2`（英文）/ `第 1 页 / 共 2 页`（中文） | 2 页时必须有；1 页不要 |
| 续页头 | `Name · Title`（如 `Jie He · Product Director`），8.4pt，`#8C8C8F` | 散页时可辨认 |

### 1.1 页数由系统给定，模板只负责"把这一页数排好看"

系统（P1 → `structure_recommendations.length_guidance` → `clampPages`）已经算出 `target_pages ∈ {1,2}`，
默认 2，落库在 `rewrite_runs`；`/visual` 会把它透传成 DOM 上的 `data-pages`。

- `data-pages="1"`：**只出 1 页**。没有 running head、没有页码页脚、不做续页；侧栏/通栏要**单页满版**；
  填充率同样要求 ≥85%（单页不能靠"空得刚刚好"过关）。
- `data-pages="2"`：出 2 页，第 2 页必须有 running head + 页码。
- **每一套模板都必须同时交付这两种状态**，用 `[data-pages="1"]` / `[data-pages="2"]` 选择器分别调；
  1 页版不是 2 页版的裁剪，而是独立构图（侧栏更长、条目间距更大、可放完整技能矩阵）。
- 引擎按 target 装箱：1 页装不下 → 降密度（正文 ≥9.5pt）→ 仍溢出则服务端告警（说明上游该压缩）；
  2 页装不满 → 提高密度/留白把两页填满（G6）。**绝不多出页、绝不少给页。**

---

### 1.2 北美必备字段（模板必须为它们留位置）

| 字段 | 必填 | 呈现要求 |
|---|---|---|
| 姓名 | 必填 | 最大字号 |
| 目标职位 | 必填 | 姓名下，大写 + 字距 |
| 手机 | 必填 | 含区号（国际生用 +1 格式） |
| 邮箱 | 必填 | 与手机同一行 |
| **LinkedIn** | **必填** | **必须有独立可视位置**（header 链接行或 rail 联系区），不许省略 |
| GitHub / Portfolio | 技术岗必填 | 与 LinkedIn 同行/次行，`·` 分隔 |
| 城市, 州 | 必填 | 只到 City/State，不写街道与邮编 |
| Work authorization | 国际生必填 | 一行小字，紧贴联系方式 |
| 教育 | 必填 | 学位 + 学校 + 地点 + 毕业年月；GPA ≥3.0 才写 |
| 经历 | 必填 | 职位 · 公司 · 地点 · 起止 |
| 项目 | 应届/技术岗必填 | 项目名 + 技术栈 + 量化要点 |
| 技能 | 技术岗必填 | 分组：语言/框架/后端/数据库/AI/工具 |
| 证书 / 荣誉 / 领导力 | 可选 | 一行一条，带年份 |

**禁止出现**（印度/中式简历常见，北美一律不要）：照片、出生日期、年龄、婚否、性别、国籍、身份证号、父亲姓名、完整街道地址与邮编、`Declaration`/签名/落款日期、`CGPA 8.2`、`Higher Secondary`、`B.Tech` 学制标签、`+91` 配美国地址、`References available upon request`、期望薪资与可入职时间（除 JD 要求）。

**LinkedIn 规则**：8.4–9pt，颜色不得弱于 muted；一行放得下就一行，超出换第二行；显示 `linkedin.com/in/xxx`（去掉 `https://` 与 `www.`）。

## 2. 硬门槛（机器可测，一条不过 = 0 分）

| # | 门槛 | 检测方式 |
|---|---|---|
| G1 | 页数 **等于** `data-pages`（1 或 2），无裁切、无第 3 页 | Chrome PDF 页数 + `scrollHeight<=clientHeight` |
| G2 | 正文 ≥ 9.5pt（侧栏 ≥ 8.4pt，页脚 ≥ 7.5pt） | 解析 CSS + computed style |
| G3 | 四边距 ≥ 12.7mm（0.5in） | computed padding |
| G4 | 无品牌字样（NoteToOffer / 视觉版简历 / Visual resume） | 文本断言 |
| G5 | `data-pages=2` 时有 running head + 页码；`=1` 时两者都没有 | DOM 断言 |
| G6 | 填充率：每页主栏 ≥ 85%，底部空白 ≤ 2 行（1 页版同样适用） | 引擎指标 |
| G7 | 只用第 6 节字体白名单；不引外部资源（无 `@import`/`url()`/图片） | CSS 扫描 |
| G8 | 无 `box-shadow` / `text-shadow` / `gradient` / `opacity<1` 叠色 / `filter` / `backdrop-filter` | CSS 扫描（激光打印出色带） |
| G9 | 灰度可分：主色转灰后，标题/正文/弱化文字对比度仍 ≥ 4.5 / 3.0 | 计算 |
| G10 | 深色实底面积 ≤ 页面 20%，且每套模板深色面积 ≤ 该值 | 几何计算 |
| G11 | Chrome 与 iOS WKWebView 导出页数一致、无横向溢出 | 双端导出 |
| G12 | 条目 `break-inside: avoid`，条目标题与其首条要点同页 | 引擎保证，模板不得反着写 |

---

## 3. 页面与插槽模型（canonical DOM，设计师只写 CSS）

引擎输出**唯一一套 DOM**，20 套模板靠 CSS + 布局描述产生差异。设计师**不写 Go**。

```html
<article class="doc" data-tpl="executive_sidebar" data-paper="letter" data-pages="2" data-lang="en">

  <section class="pg pg1">
    <header class="hdr">                     <!-- 姓名区；模板可用 CSS 搬到侧栏 -->
      <h1 class="hdr-name">Jie He</h1>
      <p  class="hdr-title">Product Director</p>
      <p  class="hdr-contact"><span class="c">…</span><span class="c">…</span></p>
      <ul class="hdr-links"><li>…</li></ul>
    </header>

    <aside class="rail">                     <!-- 侧栏：技能/教育/证书/荣誉/亮点 -->
      <div class="blk" data-kind="skills">…</div>
      <div class="blk" data-kind="education">…</div>
      <div class="blk" data-kind="certs">…</div>
    </aside>

    <main class="main">
      <section class="sec" data-type="summary">
        <h2 class="sec-t"><span class="sec-n">01</span><span class="sec-l">Summary</span></h2>
        <p class="sec-p">…</p>
      </section>
      <section class="sec" data-type="experience">
        <h2 class="sec-t">…</h2>
        <article class="entry" data-i="0">
          <div class="e-head">
            <span class="e-org">China Resources Mixc</span>
            <span class="e-role">Director, AI Products</span>
            <span class="e-meta">2022 – 2025</span>
          </div>
          <ul class="bul"><li>…</li><li>…</li></ul>
        </article>
      </section>
    </main>

    <footer class="pf"><span class="pf-p">Page 1 of 2</span></footer>
  </section>

  <section class="pg pg2">
    <div class="spine"></div>                <!-- 可选竖色条 -->
    <header class="rh"><span class="rh-t">Jie He · Product Director</span></header>
    <main class="main">…</main>
    <footer class="pf"><span class="pf-p">Page 2 of 2</span></footer>
  </section>
</article>
```

**不可改**：标签结构、class 名、`data-*`、页容器尺寸、页脚/续页头位置（模板只能改**外观**，不能移动 `pg`/`pf` 的语义位置）。
**可改**：任何颜色、字体、字号、行距、字距、边距（在 G2/G3 下限内）、栅格、装饰线、伪元素、`display/position/grid/flex`、把 `.rail` 变通栏、把 `.hdr` 搬进侧栏、隐藏 `.spine` 等。

### 3.1 分页规则（引擎负责，模板不要碰）

- 内容按"块"装箱：`.sec` 里的每条 `.entry` 是原子块；`.sec` 可整体移动，也可留在原页只移动其条目。
- 第 1 页装不下 → 整条移到第 2 页；两页都溢出 → 降密度（字号/行距，正文不低于 9.5pt）；仍溢出 → 由引擎裁到 2 页并在服务端告警（正常情况下不发生）。
- 每页至少有 1 条完整条目，禁止把标题孤零零留在页底。
- **页面高度固定**：`height: var(--ph)`、`overflow: hidden`、`break-after: page`。

### 3.2 尺寸变量（引擎注入，模板必须用）

```css
.doc{
  --pw: 215.9mm; --ph: 279.4mm;   /* letter；a4 时自动变 210/297 */
  --ml: 14mm; --mr: 14mm; --mt: 14mm; --mb: 14mm;   /* 模板可放大，不得小于 12.7mm */
  --ink:#111827; --muted:#5f6b7a; --accent:#1F2A44; --line:#cfd6e2; --soft:#f6f6f5;
  --body: 10pt; --lead: 1.42;     /* 模板可调：body 9.5–11pt，lead 1.25–1.55 */
}
```

---

## 4. 布局描述（每套一个 JSON，和 CSS 放一起）

```json
{
  "id": "executive_sidebar",
  "name_en": "Executive Sidebar",
  "name_zh": "高管侧栏",
  "group": "executive",
  "slots": {
    "rail": { "width": "34%", "page": [1] },
    "spine": { "width": "10mm", "page": [2] },
    "header": "rail"
  },
  "map": { "skills": "rail", "education": "rail", "certs": "rail",
           "summary": "main", "experience": "main", "projects": "main", "highlights": "main" },
  "density": { "body": "10pt", "lead": 1.42, "sec_gap": "7mm", "entry_gap": "4.2mm" }
}
```

- `slots.rail.page`：侧栏出现在哪几页（`[1]` = 只在第 1 页，彻底消灭跨页深色块）。
- `map`：章节类型 → 槽位（`rail`/`main`/`wide`）。
- `group`：`executive | swiss | editorial | tech | academic`（iOS 分组用）。

---

## 5. 字体白名单（iOS 与 macOS 都自带，禁 Web 字体）

| 用途 | 可用 | 备注 |
|---|---|---|
| 标题衬线 | Didot, Bodoni 72, Hoefler Text, Baskerville, Palatino, Georgia, Times New Roman | Didot/Bodoni 只做名字/大标题，不做正文 |
| 正文衬线 | Georgia, Palatino, Hoefler Text, Times New Roman, Songti SC | |
| 无衬线 | Helvetica Neue, Helvetica, Arial, Avenir Next, Avenir, Futura, Gill Sans, Optima, Trebuchet MS, Verdana, -apple-system | |
| 等宽/数字 | SF Mono, Menlo, Courier New, Andale Mono | 表格数字用 `font-variant-numeric: tabular-nums` |
| 中文兜底 | PingFang SC, Songti SC, Kaiti SC, Hiragino Sans GB | 必须跟在拉丁字体后面 |

**禁止**：Calibri、Cambria、Segoe、Lato、Montserrat、Inter、Roboto、Open Sans、思源系列（未安装）、任何 `@font-face`/Google Fonts。
→ 英文主字体必须在中西文混排时**不抢中文**：`font-family: "Helvetica Neue", "PingFang SC", sans-serif`。

---

## 6. 印刷工艺约束

- 细线 ≥ 0.4pt（`0.5pt` 安全）；分隔线全篇统一 1–2 种粗细。
- 大色块深色 ≤ 20% 页面面积（喷墨/激光都吃墨、易翘边、易出色带）。
- 彩色必须能转灰：强调色在灰度下仍与正文有区分（用明度差，不靠色相）。
- 满版出血元素必须贴到纸边（`.rail`/`.spine` 可以，正文不行）。
- 不使用图片、图标字体、SVG 外链；需要装饰就用 CSS 画（线、方块、实底、圆点）。
- 标点：英文用弯引号 `’ “ ”`、en dash `–`；中文避头尾由浏览器处理，不要用全角空格凑对齐。

---

## 7. 目录与命名

```
onekey/config/print-templates/     # 运行时热加载，改完刷新即生效，无需重编译
  <id>.css                         # 每套一个 CSS（设计师唯一产出）
  <id>.json                        # 每套布局描述
  _scaffold.css                    # 工程脚手架（证明管线，勿当设计稿）
design/
  fixtures/                        # 测试数据（real-zh / real-en / short-en / long-en）
  screenshots/<id>-p<P>/           # p1.png / p2.png / metrics.json（脚本产出）
  shot.sh  metrics.py  balancer.js # 出图/指标/均衡器
docs/design/
  00-PRINT-CONTRACT.md             # 本文
  01-DESIGN-SYSTEM.md              # 设计总监产出：字体配对/字号阶梯/间距/色板/rubric
  02-STYLE-MATRIX.md               # 20 套风格矩阵（方向/血统/差异轴）
```

模板 ID **永不改**（历史数据引用）。只改 `name_en/name_zh/group` 与外观。

---

## 8. 验收流程（每套模板必过）

1. `./design/shot.sh <id> --pages 1` 与 `--pages 2` **各跑一遍**（矩阵 = 20 套 × 2 页数 × 2 语言）。
2. 每份出 PNG + `metrics.json`（页数、每页填充率、最小字号、最小边距、深色面积、横向溢出），过 G1–G10 自动断言。
3. 评审代理双盲看 PNG 打分（0–100，见 `01-DESIGN-SYSTEM.md` 的 rubric），取低分。
4. 工程复核 G11（iOS 导出页数一致）。
5. 全部过 → 进 r118 集成。

## 9. 禁止事项（违反直接打回）

- 改 canonical DOM、class 名、页容器语义。
- 用 JS 做版式（引擎的均衡器除外）。
- 引入外部字体/图片/图标/CDN。
- 复制他人在售模板的代码或素材（可参考风格，必须重画；在 `<id>.json` 里写 `lineage` 字段说明灵感来源）。
- 为了"好看"突破 G2/G3/G6（字号、边距、填充率）。
- 只做 1 页却用 2 页的骨架（或反之）。
