# SEO 策略（Web 增长）

> 结论先说：**"大量发文章"是最低效的做法。**
> 2024 年后 Google 打击 scaled content abuse（规模化生成内容），堆 AI 文章有整站降权风险。
> 正确结构是三层：工具页 → 程序化页面 → 指南文章。

## 一、三层结构

### 第 1 层：工具页（转化最高，优先级最高）

| 页面 | 目标关键词（示例） | 为什么 |
|---|---|---|
| `/ats-resume-checker` | ats resume checker, free ats check | 搜索者已在找工具，点开即用 |
| `/tailor-resume-to-job-description` | tailor resume to job description | 我们的核心能力，直接对应产品 |
| `/job-description-analyzer` | job description analyzer | 贴 JD → 出关键词缺口，可独立成页 |
| `/resume-keyword-scanner` | resume keyword scanner | 长尾入口 |

**每页必须有的东西**：可交互的工具（不是静态说明）+ 结果页 + 注册 CTA + FAQ 结构化数据。

### 第 2 层：程序化页面（规模化，需真数据）

```
/resume/keywords/{role-slug}      例：/resume/keywords/product-manager
/resume/skills/{role-slug}
/resume/summary-examples/{role-slug}
```

**关键：每页必须有独家数据。** 我们的独特资产是**为岗位生成过的关键词宇宙**（要求词、频率、必备/加分分布）。

示例页面内容：

> **Product Manager 简历关键词（基于 2,847 条真实 JD）**
> · 高频必备词 Top 20（附覆盖率）
> · 加分词 Top 20
> · 与其他产品岗的差异
> · "一键检查我的简历缺哪些"

这是竞品抄不走的，也是 Google 愿意给排名的"独特价值"。

### 第 3 层：指南文章（流量大、转化低）

`/blog/how-to-write-a-resume`、`/blog/ats-myths`、`/blog/resume-mistakes` 等。

**有用，但不该是重点**：带来的是"想学习的人"，不是"想立刻改简历的人"。每月 2–4 篇足够，每篇要有独家数据或截图。

## 二、不该做的

| 做法 | 风险 |
|---|---|
| 每天批量生成 AI 文章 | 触发 spam 政策，整站降权 |
| 同一主题写 20 个变体 | 关键词自相残杀（cannibalization） |
| 只写文章不做工具页 | 有流量、无转化 |
| 采集/拼接竞品内容 | 重复内容，不收录 |
| 买外链 | 惩罚风险 |

## 三、90 天落地

| 阶段 | 内容 | 预期 |
|---|---|---|
| 第 1–2 周 | 技术 SEO：SSR、sitemap、robots、schema.org、CWV | 基础 |
| 第 3–6 周 | **3 个工具页** + 落地页 | 长尾流量开始出现 |
| 第 7–10 周 | **20 篇指南**（每篇 ≥1500 词，含独家数据/截图） | 建 topical authority |
| 第 11–13 周 | **50–200 个程序化岗位页** | 规模化长尾 |

## 四、技术 SEO 硬要求（新 agent 必须满足）

1. **工具页与程序化页面必须 SSR**（Next.js App Router 的服务端渲染），不能纯 CSR
2. `sitemap.xml` 自动生成（含所有工具页与岗位页）；`robots.txt` 允许抓取
3. 结构化数据：
   - 工具页：`SoftwareApplication` + `FAQPage`
   - 指南：`Article` + `BreadcrumbList`
   - 岗位页：`FAQPage`（问答式内容）
4. 每页唯一 `<title>`、`<meta description>`、`h1`
5. Core Web Vitals：LCP < 2.5s，CLS < 0.1
6. 内链：每篇指南链到对应工具页；每个岗位页链回工具页
7. 语言：`lang="en"`；如需中文版用 `hreflang`（1.0 不做）

## 五、衡量

| 指标 | 工具 | 目标 |
|---|---|---|
| 索引页数 | GSC | 90 天内 ≥ 80 页 |
| 目标词排名 | GSC | 3 个工具词进前 20 |
| 自然流量 | GSC / GA4 | 90 天 ≥ 2k 访问/月 |
| 落地页 → 快检完成率 | 自建埋点 | ≥ 25% |
| 快检 → 注册 | 自建埋点 | ≥ 15% |

## 六、现实预期

SEO 是 6–12 个月才见规模的渠道，前期几乎无感。所以：

- **短期获客**：Reddit / LinkedIn / 学校社群的真实回答（不是硬广）
- **长期资产**：工具页 + 程序化页面
- **如果只做一件事**：先做 `/ats-resume-checker`——同时是获客、产品演示、外链诱饵

## 七、内容质量红线

- 不写"我们产品多好"，写"用户怎么解决问题"
- 每篇指南至少包含：一个真实示例、一个数据点、一个可操作步骤
- 禁止 AI 痕迹：空洞排比、无信息量的"重要性"段落
- 所有示例数据必须来自真实抓取或我们的 JD 语料，注明来源与时间
