# 决策记录 · r129（Web 版与增长）

> 每条都有日期与理由，后续开发以此为准。

## D1 平台策略：移动端主战场，Web 全量复刻

- **决定**：移动端是留存与收入主战场；Web **全量复刻移动端功能**，并针对桌面增强编辑体验。
- **理由**：移动端竞争较少、产品天然契合（面试/推送/随手记）；Web 强在获客与桌面编辑。
- **Web 桌面增强**：三栏布局（建议/编辑/分数）、快捷键、可拖拽栏宽、批量应用、版本历史。

## D2 面试：Web 仅文字，语音只在中国 iOS

- **决定**：Web 面试**只做文字作答**；语音面试仅 iOS（端侧 ASR，音频不出手机）。
- **理由**：跨浏览器语音不可靠，自建/云 ASR 增加运维与合规成本；先把面试闭环验证掉。
- **副作用**：隐私政策无需申报 Audio Data；契约禁止 Web 调用 `audio_b64` / live 轨。

## D3 支付：Web 用 Creem（订阅优先）

- **决定**：Web 接 **Creem**（Merchant of Record）；**先做订阅**，一次性权益包后续。
- **理由**：中国个人开发者可通过**支付宝**收款（单笔 5 万 CNY / 年 30–60 万），Creem 代缴 VAT/销售税。
- **费率**：3.9% + $0.40；提现 $7 或 1%（取高）。
- **iOS**：仍必须 Apple IAP（后续单独做）；App 内不得出现外链购买。
- **账号打通**：Web 购买按邮箱关联账号，权益在服务端统一。

## D4 岗位推送：先做站内推荐，APNs 后续

- **决定**：先实现**站内岗位推荐/列表**（个性化排序），APNs 推送后续补。
- **匹配算法（四层）**：
  1. 硬过滤：地点 / 工作授权 / 经验年限 / 岗位族
  2. 语义相关：JD 与简历/方向的 embedding 相似度
  3. 关键词覆盖：用岗位关键词宇宙计算
  4. 时效与热度：发布时间、申请热度
- **打分**：`0.35×语义 + 0.30×关键词 + 0.20×时效 + 0.15×行为`
- **节奏**：站内每日摘要；推送上线后每天 1 次、最多 5 条、可配置。

## D5 pSEO：数据管道先行，页面按样本量发布

- **决定**：先建数据管道，**不急着上页面**；`sample_size >= 20` 才发布并允许索引。
- **分类骨架**：O*NET（岗位）+ ESCO（技能词表）
- **语料来源**：Greenhouse/Lever/Ashby 公开 API（已在用）+ JobSpy（补量）+ 我们自己的评审生成 JD
- **抽取**：ESCO 词表匹配优先，Skill NER（SkillSpan / ESCOXLM-R）兜底
- **存储**：`role_keyword_stats`（已有）+ `role_pages`（slug/status/sample/content_json）
- **页面形态**：`/resume/keywords/{role-slug}`，必须包含独家数据（频率、必备/加分分布）

## D6 匿名快检：规则引擎，不调模型

- **决定**：`POST /api/public/quick-check` 只跑规则（可解析性 / 结构 / 关键词覆盖），不落库、不调模型。
- **理由**：承接 SEO 流量，被刷也只是 CPU。
- **防刷**：Turnstile + 同 IP 20 次/10 分钟 + 文件不入库。

## D7 部署：ACA + GHCR，禁止 ACR

- **决定**：唯一构建路径 GitHub Actions → GHCR → ACA；`deploy.sh --use-acr` 已硬拦截。
- **理由**：ACR Basic 固定 $5/月；低使用量下 ACA 缩放至 0 基本免费。

## D8 契约：`docs/API-CONTRACT.md` 是接口真值

- **决定**：任何接口变更必须同提交更新契约；破坏性变更需 owner 批准。
- **边界**：`server/` 与 `ios/` 由后端 owner 维护，`web/` 由 Web agent 维护。

## D10 代码仓库迁移

- **决定**：代码库迁移到 `https://github.com/NoteToOffer/NoteToOffer`（新账号）。
- 迁移方式：以单提交导入当前完整代码树（旧历史留在 `jack15710/NoteToOffer` 归档）。
- **PAT 必须含 `workflow` scope**，否则无法推送 `.github/workflows/`。
- 镜像路径随之变为 `ghcr.io/notetooffer/pivotpath-app`；ACA 需更新 registry 凭据（用户名 `NoteToOffer`）。

## D9 域名分工

- **决定**：`app.notetooffer.com` → Web 应用（Cloudflare Pages）；`www.notetooffer.com` → 营销/落地页。
- **理由**：两者可独立迭代与发布；SEO 主站留在 www，应用域不带营销包袱。
- **待办**：Pages 项目 `notetooffer-web` 绑定 `app.notetooffer.com`；Cloudflare 加 CNAME `app → notetooffer-web.pages.dev`。

## 当前已知状态

| 项 | 状态 |
|---|---|
| iOS App | 已上传 TestFlight，1.0 准备提交 |
| 后端 | ACA 上线，`api.notetooffer.com` 200 |
| 匿名快检 | 已实现（规则） |
| 评审 units 接口 | 已实现（三栏编辑器数据源） |
| 岗位关键词接口 | 已实现（pSEO 数据源） |
| Creem | 未接入（等 API Key / Product ID） |
| 岗位推荐 | 未实现（下一步） |
| 法律页 | `notetooffer-legal.pages.dev/privacy` / `/support` 已上线 |
