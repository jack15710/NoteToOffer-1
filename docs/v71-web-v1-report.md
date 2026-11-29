# NoteToOffer 营销站 v1 · 暖白品牌版（r32b）

**状态：r32b 浅色截图全部替换完成，可部署；未部署。**  
项目目录仍为 `PivotPath-v7.1-dev`；品牌仍为 **NoteToOffer**。  
日期：2026-11-18 · 联系邮箱：**support@notetooffer.com**

---

## 1. 暖白主题

`web/theme-warm.css` 在 `styles.css` 之后加载，全部页面接入。

| 角色 | 值 |
|---|---|
| 页面背景 | `#FAF7F2` |
| 卡片 | `#FFFFFF` |
| 主文字 | `#1E1B18` |
| 次文字 | `#6B625A` |
| CTA | `#E85D2A` |
| 链接/小字强调 | `#C7461B`（浅底 AA） |
| 暖金 | `#B88A3A` / 文本 `#8A5F1E` |
| 成功绿 | `#2E9E6B` |

- 去掉整页暗黑；保留 Interview studio 深色卡片 + Final CTA 深色 section 做节奏。
- 手机框保持深色；页面与卡片暖白。
- `theme-color` 为 `#FAF7F2`。
- axe 全部页面 0 violations。

## 2. 文案结构（保持不变）

- Hero slogan：`Your career, on record. Your strongest resume, on demand.`
- 三场景：Apply / Interview / Daily work；AI expert panel / AI interview panel；没有把 24/7 说成真人。
- 英文定位文案无国家/美国；中文保留美国招聘语境。
- Multilingual / 多语言支持；不是 Bilingual/双语。
- Jobs/H-1B、SEO/JSON-LD/sitemap/hreflang、support@notetooffer.com、邀请制、无假下载均保留。

## 3. r32b 截图映射

| 页面位置 | 文件 | 内容 |
|---|---|---|
| Hero 主图 | `app-review-light.webp` | r32b Review：English resume 选中，无 Chinese→English、无 US roles、无 v7.1 |
| Hero 缩略 01 | `app-home-light.webp` | r32b Home：无 v7.1 |
| Hero 缩略 02 | `app-interview-light.webp` | r32 Interview（r32b 未提供 interview；仍是浅色） |
| Five-seat | `mock-seat.webp` | Product preview |
| Multilingual 01 | `app-review-light.webp` | Review setup |
| Multilingual 02 | `app-language-light.webp` | r32b Language |
| Multilingual 03 | `app-appearance-light.webp` | r32b Appearance |
| Jobs 01/02 | `app-jobs-light.webp` / `app-job-detail-light.webp` | r32b Jobs list/detail |
| Interview 01/02 | `app-interview-light.webp` / `mock-report.webp` | Interview + session report Product preview |
| Career | `app-brag-light.webp` | r32b Growth ledger |
| Final 01/02 | `app-invite-light.webp` / `app-paywall-light.webp` | r32b Invite + Membership |

- 页面共 **14 个图片位：12 个真实截图引用位、2 个 mock 位**（五席 panel report、session report）。
- 所有真实图标注 `Screenshot from the app · English` / `App 真实截图 · 英文`；mock 标注 Product preview / 产品预览。
- 所有旧深色 App 图和旧标签图已删除/不再引用：
  - `app-jobs-en`、`app-job-detail-en`、`app-brag-en`、`app-invite-en`、`app-paywall-en`、`app-settings-light` 已删除。
  - 旧 `app-review-light`/`app-home` 已替换为 r32b 版本。
  - 页面不再引用 `v71-theme-home-light`（v7.1）或 `v71-theme-me-light`（内部账号）。
- 所有图片保留 width/height/alt；Hero 主图 preload，其余 lazy。

## 4. 截图与 OG

- `docs/v71-web-desktop.png` — 1440×1000
- `docs/v71-web-mobile.png` — 780×1688
- `docs/v71-web-zh.png` — 1440×1000
- `docs/v71-web-scenarios.png` — 英文三场景 1440×688
- `docs/v71-web-scenarios-zh.png` — 中文三场景 1440×591
- `docs/v71-web-privacy-light.png` — 隐私页暖白
- `docs/v71-web-404-light.png` — 404 暖白

![Desktop](v71-web-desktop.png)

![Scenarios](v71-web-scenarios.png)

![Mobile](v71-web-mobile.png)

中文站：[v71-web-zh.png](v71-web-zh.png)

OG：

- `og-image.png` / `og-image-zh.png` 已重做为暖白 1200×630。
- 手机画面为 r32b Review light；深色手机框；暖白背景、深色标题、珊瑚强调。
- Hero/OG 均无 `Chinese → English`、`US roles`、`v7.1`、旧品牌。
- 标注 `Screenshot from the app · English` / `App 真实截图 · 英文`。

## 5. 检查

| 页面 / 模式 | Performance | Accessibility | Best Practices | SEO | LCP | TBT | CLS |
|---|---:|---:|---:|---:|---:|---:|---:|
| EN home · mobile | **99** | 100 | 100 | 100 | 1.9 s | 0 ms | 0 |
| EN home · desktop | **100** | 100 | 100 | 100 | 0.6 s | 0 ms | 0 |
| ZH home · mobile | **99** | 100 | 100 | 100 | 1.9 s | 0 ms | 0 |

- axe-core：EN/ZH home、Privacy、Terms、404 全部 **0 violations**。
- 1440/1200/1024/390 无横向滚动。
- 14 张图片全部 width/height/alt；Hero 主图 preload，其余 lazy。
- 页面无 `v7.1`、无 `dev-stub@device.pivotpath.app`、无 `pivotpath.app`。
- 无 `Bilingual` / `双语`；英文定位文案无 `US ` / `US-ready` / `US date` / `US roles`。
- 无自动语言跳转/localStorage；英文默认，中文 toggle 静态链接。
- 无外部字体/分析脚本；无 JS 错误。

## 6. 可部署

当前版本可部署：

- Framework preset: None
- Build command: 空
- Build output directory: `web`
- 绝对 URL 仍按 `https://www.notetooffer.com`；换域名需同步 canonical/hreflang/OG/sitemap。

我**没有部署**：没有 Cloudflare/DNS/ACA/Neon、没有 iOS 打包、没有 git push/zip。

本地预览：`http://127.0.0.1:8787/` / `/zh/`。

## 7. 部署前注意

- `app-interview-light` 是 r32 浅色（r32b 未提供 Interview），仍带 `No role linked` 的真实 setup 提示；不想要需重拍。
- `app-language-light` 的 Language 列表含 `中文（简体）` 语言名称（界面英文）；这是语言选项名称。
- 只剩 2 个 mock：五席 panel report、session report。
- Final CTA 与 Interview studio 是深色 section；其余暖白，符合“少量深色做节奏”。
