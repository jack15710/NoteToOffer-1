# Web Agent 增补 1（SEO 要求）

> 你已经开工，这份是**增量要求**，不需要停下重做。
> 在「落地页」这一步把下面的技术项一起做掉；工具页/程序化页放到对应阶段再做。

## A. 现在就要满足（落地页/工具页阶段）

1. **工具页与落地页必须 SSR**（Next.js App Router 服务端渲染），不能纯 CSR
2. 每页唯一 `title` / `meta description` / `h1`
3. `sitemap.xml` + `robots.txt` 自动生成
4. 结构化数据：
   - 工具页：`SoftwareApplication` + `FAQPage`
   - 指南：`Article` + `BreadcrumbList`
5. CWV：LCP < 2.5s，CLS < 0.1
6. 内链：每个工具页链到注册；每篇内容链回工具页
7. `<html lang="en">`

## B. P0 范围调整

在原 P0 基础上**增加一个工具页**：

```
/ats-resume-checker  —— 匿名快检的独立落地页
```

要求：
- 首页有独立入口，同时可作为广告/外链的落地页
- 结果页显示分数 + 3 条问题 + 「看完整评审」CTA
- 结果**不落库**（与服务端契约一致）

其余工具页（tailor / jd-analyzer / keyword-scanner）放到 P1。

## C. P1 才做（先不要做）

- 程序化岗位页 `/resume/keywords/{role}`（需要后端提供关键词语料接口，届时走契约 DRAFT）
- 博客文章

## D. 验收补充

- [ ] `/ats-resume-checker` 可被 `curl` 直接拿到含内容的 HTML（非空 CSR 壳）
- [ ] `sitemap.xml` 包含该页
- [ ] 页面通过 Rich Results Test（FAQ 结构化数据有效）
