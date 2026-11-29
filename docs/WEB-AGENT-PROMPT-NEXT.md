# Web Agent 下一步任务（复制即用）

> 你的 P0/P1 代码已完成。这一轮的目标是**把它部署上线并跑真实链路**，不再加新功能。

## 一、当前状态（先了解）

- 后端线上仍是旧版：`quick-check` / `units` / `direction-check` / `promo` / `interview` 等接口**暂时 404**
- 后端修复由 owner 负责（3 个缺陷 + 部署），**不要你去改 `server/`**
- 因此：**先把部署做完，把不依赖后端的部分验证掉**；等后端上线后再跑 E2E

## 二、本轮任务：部署到 Cloudflare Pages

### 目标

```
项目名：notetooffer-web
环境：production
域名：先用 https://notetooffer-web.pages.dev 验证；稳定后再绑 app.notetooffer.com
        （已定：app = Web 应用，www = 营销站；绑定由 owner 确认后进行）
```

### 凭据（owner 提供，勿写入仓库）

```
CLOUDFLARE_API_TOKEN=<redacted: 已轮换> — rotate this token; it was exposed in git history>
账号 ID：<redacted>
```

用 `wrangler` 部署：

```bash
npx wrangler pages project create notetooffer-web --production-branch main
npx wrangler pages deploy <构建输出目录> --project-name notetooffer-web
```

### 关键：Next.js 在 Cloudflare 上的适配

- 你的应用用了 App Router + SSR（`/ats-resume-checker` 需要服务端渲染）
- **纯静态 `output: export` 会破坏 SSR**，所以二选一：
  - **A（推荐）**：用 `@cloudflare/next-on-pages` 构建，再 `wrangler pages deploy .vercel/output/static`
  - **B**：改用 Cloudflare Workers + OpenNext（更复杂，不推荐本轮）
- 选 A，并在 README 记录构建命令

### 环境变量（Pages 项目设置里加）

```
NEXT_PUBLIC_API_BASE=https://api.notetooffer.com
NEXT_PUBLIC_TURNSTILE_SITE_KEY=<等 owner 提供，先留空并做优雅降级>
```

- Turnstile 未配置时，前端不要阻塞表单提交（后端会放行）

### 验收（部署完成即可验）

- [ ] `curl -I https://notetooffer-web.pages.dev/` → 200
- [ ] `curl https://notetooffer-web.pages.dev/ats-resume-checker | grep -q "ATS"` → 页面有真实 HTML（非空壳）
- [ ] 浏览器打开落地页，样式正常，无控制台报错
- [ ] 首页与工具页 Lighthouse Performance ≥ 80（记录分数）
- [ ] README 增加"部署"章节：命令、环境变量、域名待定说明

## 三、部署完成后：等后端上线，跑真链路

后端上线后（owner 会通知你），按下面顺序跑并把失败点写成清单：

1. 注册（邮箱验证码）→ 登录 → `/api/promo/me` 应返回 `credits.align >= 1`
2. 粘贴简历 → 方向校验（输入两个方向，必须被强制单选拦截）→ 创建评审 → 轮询到 done → 报告
3. 三栏编辑器：应用一条建议 → 撤销 → 手动编辑一个块 → 导出（应提示占位符/付费墙）
4. 文字面试：建场 → 作答 → 报告（不要录音、不要上传音频）
5. Journal：创建 → 编辑 → 删除
6. Jobs：列表 → 详情 → 保存
7. Promo：截图上传 → 返回 queued
8. 每个失败点写：**接口路径 + HTTP 状态 + 期望 vs 实际**

## 四、约束（重申）

- 只改 `web/`；需要后端变更 → 在 `docs/API-CONTRACT.md` 写 DRAFT 提案
- 禁止 ACR；不要新建后端服务
- 面试只做文字，**不得**实现录音/上传/ASR
- 自定义域名只用 `app.notetooffer.com`（已定），不要动 `www`
- 不提交任何密钥到仓库（环境变量走 Pages 设置）

## 五、报告格式

1. 部署结果：项目名、URL、构建方式（next-on-pages / 其他）
2. 验收清单逐项结果（含 Lighthouse 分数）
3. 后端上线后 E2E 的失败清单（接口 + 状态 + 期望 vs 实际）
4. 契约是否变更
5. 阻塞项
