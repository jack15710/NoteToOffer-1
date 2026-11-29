# Web 版冷启动文档（r129 · 交接用）

> 读者：接手 Web 版开发的工程师 / 新 agent。
> 读完你应该能在不碰 iOS 的前提下，独立交付 Web v1。
> 最后更新：2026-11-29

---

## 1. 一句话定位

NoteToOffer 是面向**北美**求职者的简历过筛工具：不是"帮你写简历"，而是**"模拟招聘方评审 + 逐条证据对齐 + 可应用改写"**。

- 双轨：**学生/应届** 与 **职场**（中间还有"毕业 0–2 年"档，见 §6）
- 现有形态：iOS App（已提审）+ Go 后端（已上线）
- 本次任务：**Web 版**，复用同一后端

---

## 2. 为什么做 Web（给接手者的上下文）

| 理由 | 说明 |
|---|---|
| 获客 | iOS 要下载+账号；Web 可"打开即用"，承接搜索流量 |
| SEO | `ATS resume checker`、`tailor resume to job description` 这类词只在网页端能吃到 |
| 支付 | Web 用 Stripe（2.9%）vs 苹果 15–30%；且不受 IAP 规则限制 |
| 场景 | 简历编辑是桌面任务：贴 JD、改长文本、对照建议 |

**Web 不是 iOS 的镜像**，而是"获客 + 桌面生产力"两条线的合体。三个必须偏离镜像的地方：

1. 落地页 + **匿名免费快检**（不登录）
2. **三栏编辑器**（建议 / 简历 / 分数）
3. 导出付费墙

---

## 3. 现有系统地图

```
┌─────────────────┐        ┌──────────────────────────────┐
│ iOS App         │        │ Go 后端（已上线）             │
│ SwiftUI         │──HTTPS─▶│ ACA: pivotpath-app            │
│ ReviewFlowV71View│        │ api.notetooffer.com           │
└─────────────────┘        │ Postgres (Neon)               │
                           │ 模型：DeepSeek / 各供应商      │
┌─────────────────┐        └──────────────────────────────┘
│ Web（本次要做）  │──HTTPS─▶ 同一后端（需加 CORS）
│ Next.js + CF Pages│
└─────────────────┘
```

**关键约束**：后端已经能支撑全部业务，Web 只是新客户端。**不要重写业务逻辑**。

---

## 4. 代码与仓库

| 项 | 值 |
|---|---|
| 仓库 | `work/PivotPath-v7.1-r98`（git，remote 接 GitHub `jack15710/NoteToOffer`） |
| 后端 | `server/`（Go 1.23，module `pivotpath/server`） |
| 入口 | `server/cmd/pivotpath`，flags：`-addr -config -data -db-driver` |
| iOS | `ios/PivotPath`（本次不改） |
| 部署脚本 | `deploy/azure/deploy.sh`（**禁止 `--use-acr`**，见 `docs/DEPLOY-POLICY.md`） |
| 提示词 | 内置默认在 `server/internal/resume/prompts/`、`server/internal/studentresume/prompts/`；运行时从 DB `prompt_versions` 读 active 版本 |

---

## 5. Web v1 功能范围

### P0（必须）

| 模块 | 内容 |
|---|---|
| **落地页** | 价值主张 + 匿名快检入口 + SEO 文案（SSR） |
| **匿名快检** | 上传/粘贴简历（可选贴 JD）→ 规则评分 + 3 条问题；不落库 |
| **注册/登录** | 邮箱 + 密码（服务端已有 `pass_hash`）；Turnstile 保护 |
| **注册赠礼** | 赠 **1 次快速对齐**（幂等，仅一次） |
| **快速对齐** | 贴 JD → 调 `kind=align` 评审 → 展示覆盖率与前 3 条缺口 |
| **完整评审** | 复用 P1（`kind=full`）→ 报告页 |
| **三栏编辑器** | 左：评审建议/操作列表；中：简历全文可编辑；右：分数 + 关键词缺口 |
| **导出** | PDF / DOCX（复用服务端 `pdfdoc` / `docx`）；**付费墙** |
| **账号页** | 模式切换、邮箱验证、删除账号、退出 |

### P1（上线后）

- Stripe 订阅（Checkout + Portal + Webhook 写回 entitlements）
- 推广中心（邀请码、截图提交）
- 模板选择（3–5 套 ATS 安全模板）
- 面试练习（**仅文字**；语音只在 iOS，端侧 ASR，Web 不上传音频）

### P2（先不做）

- AVA 教练、随手记、岗位搜索、精投对齐
- 20 套设计模板

---

## 6. 双轨模式（必须实现）

首次进入要求选择，**三档**：

| 档位 | 走哪条线 | 说明 |
|---|---|---|
| 在校生 / 应届生 | 学生线（`/api/student/resume/v2/*`） | 课程、项目、竞赛、社团算一等证据 |
| 毕业 0–2 年 | **学生线**（同一套提示词） | 任职经历作为主要证据，课程为补充 |
| 职场人士（2 年+） | 普通线（`/api/resume/*`） | 按岗位资历校准 |

**警示文案**（必须显示）：`这一步直接决定用哪套评审标准，选错会导致评审结论整体不准确。`

---

## 7. 后端接口清单（Web 复用）

> **接口真值以 `docs/API-CONTRACT.md` 为准。** 本节只是索引；任何字段细节看契约文件，改接口必须同步更新它。

### 已有，直接用

| 方法 | 路径 | 用途 |
|---|---|---|
| POST | `/api/auth/device` | 设备账号（Web 可用作游客态） |
| POST | `/api/resume/snapshots` | 保存简历快照 |
| POST | `/api/resume/reviews` | 创建评审（`kind`: `full` / `align` / `diag`） |
| GET | `/api/resume/reviews/{id}` | 轮询状态与结果 |
| POST | `/api/resume/reviews/{id}/generate` | 触发生成（如适用） |
| POST | `/api/resume/direction-check` | 方向校验（多方向/乱码强制选择） |
| GET | `/api/promo/me` | 邀请码与权益余额 |
| POST | `/api/promo/code/redeem` | 兑换邀请码 |
| DELETE | `/api/account` | 删除账号 |

### 需要新增（本期）

| # | 接口 | 说明 |
|---|---|---|
| 1 | `POST /api/public/quick-check` | **匿名**规则快检；Turnstile 校验；不落库；返回分数 + 3 条问题 |
| 2 | Turnstile 校验中间件 | 校验 `cf-turnstile-response` |
| 3 | CORS 配置 | 允许 Web 域名（`https://www.notetooffer.com` 等） |
| 4 | 注册赠额 | 账号首次创建时写一条 `promo_grants`，幂等键 `signup:align:<account_id>` |
| 5 | （P1）Stripe webhook | 订阅成功 → 写 entitlements |

### 鉴权说明

- 现有体系：Bearer JWT（iOS 用 device 账号换 token）
- Web 建议：**邮箱+密码登录换同一套 JWT**，存 httpOnly Cookie；或继续用 Bearer + 内存存储
- **不要新造一套会话体系**——服务端已有 `sessions` 表与密码校验逻辑，先读代码再决定

---

## 8. 匿名快检：规则设计（不调模型）

> 这是 Web 的成本核心：**匿名层绝不调用大模型**。被刷也只是 CPU。

### 三条核心检查

| # | 检查 | 判定 | 输出 |
|---|---|---|---|
| 1 | **可解析性** | 能否从 PDF/DOCX 提取文本；是否单栏；有无表格/文本框导致乱序 | 通过/警告/失败 + 原因 |
| 2 | **结构规范** | 标准章节名（Experience/Education/Skills/Projects）；日期格式与连续性；页数；要点长度 | 通过/警告 + 命中项 |
| 3 | **关键词覆盖**（贴 JD 时） | 从 JD 抽取名词短语/技能词（TF 加权，去停用词）→ 与简历比对 → 覆盖率 | 百分比 + 缺失词 Top 5 |

### 不做的

- ❌ 不做"岗位规则库"（不需要：结构与岗位无关，关键词来自用户贴的 JD）
- ❌ 不调模型
- ❌ 不落库（结果仅在响应中返回，或存 24h 临时缓存）

### 输出示例

```json
{
  "score": 62,
  "parse": {"ok": true, "pages": 1, "warnings": ["检测到双栏排版"]},
  "structure": {"ok": false, "issues": ["缺少标准章节名: Skills", "3 条要点超过 40 词"]},
  "keywords": {"coverage": 0.38, "missing_top": ["A/B testing", "SQL", "roadmap"]},
  "upsell": "看完整评审"
}
```

---

## 9. 三栏编辑器（最重要的一屏）

```
┌──────────────┬────────────────────────────┬──────────────┐
│ 建议 / 操作   │ 简历全文（可直接编辑）       │ 分数 & 缺口   │
│              │                            │              │
│ ▸ P1 3 条     │  # Summary                 │ 62 → 74      │
│ ▸ 关键词 5 个 │  ...                       │ 关键词 38%   │
│ ▸ 结构 2 条   │  # Experience              │ □ A/B testing│
│              │  - ...                     │ □ SQL        │
│ [接受全部]    │                            │ [导出]       │
└──────────────┴────────────────────────────┴──────────────┘
```

**交互要求**：

1. 点击左侧一条建议 → 中间对应文本高亮 → 可一键应用/拒绝
2. 应用后右侧分数**实时更新**（用服务端返回的 projected 值，不要前端估算）
3. 中间文本**永远可编辑**；格式由导出模板负责，编辑区只管内容
4. 顶部固定：模式（学生/职场）、目标岗位、导出按钮

---

## 10. 技术选型

| 层 | 选型 | 理由 |
|---|---|---|
| 前端 | **Next.js（App Router）** | 落地页可 SSR 做 SEO；应用区 CSR |
| 样式 | Tailwind | 与 iOS 设计 token 对齐（主色 `#C2410C` 系） |
| 状态 | React Query / SWR | 轮询评审状态天然适配 |
| 部署 | **Cloudflare Pages** | 域名已在 CF，免费 |
| 后端 | 现有 ACA（不新建） | 见 §12 |
| 支付（P1） | Stripe Checkout | 见 §13 |

**目录建议**：

```
web/
  app/
    (marketing)/           # 落地页、SEO 页（SSR）
    (app)/                 # 登录后功能区（CSR）
      review/[id]/         # 三栏编辑器
      account/
  lib/api.ts               # 后端封装（统一错误处理、token）
  lib/quickcheck.ts        # 匿名快检调用
  components/
```

---

## 11. 防刷（轻量，不引入重型方案）

| 措施 | 实现 | 成本 |
|---|---|---|
| 匿名层不调模型 | 设计决策 | 0 |
| Cloudflare Turnstile | 提交动作（快检 + 注册）校验 | 免费 |
| CF 限流 | 同 IP 20 次/10 分钟 | 免费（面板配置） |
| 匿名不落库 | 结果不入 DB | 0 |
| 文件限制 | ≤5MB、仅 PDF/DOCX、解析 10s 超时 | 少量代码 |
| 模型调用在登录后 | 完整评审需账号 + 配额 | 已有 entitlements |

**明确不做**：浏览器指纹、重型 WAF、验证码图片。理由：误杀高、隐私敏感、收益低。

---

## 12. 部署

### 后端（不要动，仅确认）

```
ACA:     notetooffer-rg / pivotpath-app / env pivotpath-env
镜像:    ghcr.io/jack15710/pivotpath:latest（GitHub Actions 构建）
域名:    api.notetooffer.com
DB:      Neon Postgres（DB_DRIVER=postgres）
```

**禁止使用 ACR**（`docs/DEPLOY-POLICY.md`）。部署走：

```bash
./deploy/azure/deploy.sh --resource-group notetooffer-rg --location eastus \
  --image ghcr.io/jack15710/pivotpath:latest
```

### 前端

```
Cloudflare Pages 项目：notetooffer-web
域名：www.notetooffer.com（或 app.notetooffer.com）
环境变量：NEXT_PUBLIC_API_BASE=https://api.notetooffer.com
```

---

## 13. 支付（P1）

| 项 | 说明 |
|---|---|
| 通道 | Stripe Checkout（订阅） |
| 权益 | Webhook → 服务端写 entitlements（与 iOS 的 IAP 共用同一套） |
| iOS 差异 | **App 内不得出现"去网页购买"链接**（3.1.1），Web 不受此限 |
| 不做的 | 不做自有支付表单（避免 PCI 范围） |

---

## 14. 已知坑（务必先读）

| # | 坑 | 说明 |
|---|---|---|
| 1 | **方向闸门** | 用户输入多方向/乱码时，必须先调 `/api/resume/direction-check` 强制单选，不能直接提交 |
| 2 | **提示词双语规则** | 只设计英文版；中文是英文的翻译产物，改英文后必须同步中文并跑 `internal/studentresume` 的语言断言 |
| 3 | **提示词热更** | DB 里的 `prompt_versions` 是运行时真值；`notes` 以 `admin:` 开头的版本重启不覆盖 |
| 4 | **音频 / 语音面试** | **Web 只做文字面试**，绝不录音上传；语音面试仅 iOS（端侧识别）。隐私政策因此未申报 Audio Data |
| 5 | **删除账号** | `DELETE /api/account` 软删 + 匿名化 + 清 30 张业务表；前端要二次确认（输入"删除"） |
| 6 | **匿名上传不留存** | 隐私政策承诺 24h 删除，代码必须做到 |
| 7 | **ACR 禁用** | 见 `docs/DEPLOY-POLICY.md` |
| 8 | **iOS 契约** | 不要改 P1 输出 schema（iOS 与后端共享），Web 只做展示层 |

---

## 15. 验收标准

### 功能

- [ ] 匿名用户上传 PDF → 10 秒内拿到分数 + 3 条问题
- [ ] 注册后账户里出现 1 次快速对齐额度，且只能用一次
- [ ] 贴 JD → 对齐 → 看到覆盖率与前 3 条缺口
- [ ] 完整评审 → 三栏编辑器可应用建议 → 分数实时变化
- [ ] 导出 PDF/DOCX 与 iOS 端一致
- [ ] 删除账号后数据不可再访问

### 指标（上线后观察）

| 指标 | 目标 |
|---|---|
| 落地页 → 快检完成率 | ≥ 25% |
| 快检 → 注册率 | ≥ 15% |
| 注册 → 使用免费对齐 | ≥ 60% |
| 对齐 → 付费 | 待定（先观察） |
| 匿名快检 P95 延迟 | < 3 秒 |

---

## 16. 交接检查表

- [ ] 能本地起后端（`go run ./cmd/pivotpath -config config -data data`）
- [ ] 能跑 `go test ./...`（36 个包）
- [ ] 能调通 `/api/resume/reviews` 并轮询到 `done`
- [ ] 读懂了 `docs/DEPLOY-POLICY.md`
- [ ] 读懂了 §14 的八个坑
- [ ] 明确：**不重写业务逻辑，只做客户端**
