# 01 · 当前状态（2026-11-26 21:00 CST）

> 对应 git：`main`，最新 tag `v7.1-r117`；之上有 1 个 **未打包** 的 wip 提交（打印侧栏 v2 + 冷启动文档）。
> 最新完整包：`PivotPath-v7.1-core-20261126-r117.zip`（144MB）。

---

## 1. 版本时间线（r98 基线之后）

| tag | 主题 | 关键内容 | 验收 |
|---|---|---|---|
| v7.1-r98 | v7.1 收口基线 | 面试/随手记/确认弹窗/打包纪律 | 已交付 |
| v7.1-r99 | 后台 LLM 调用查看 | `/admin/os/llm-logs`、请求+响应全文、脱敏 | 已交付 |
| v7.1-r100…r113 | 简历 1+1 流程 / 关键词 / PDF 排版 | 见各 `PACKAGE-MANIFEST-r*.txt` | 已交付 |
| v7.1-r114 | 版式重构 | 设计 agent 终评 **ATS 90 / 打印 90**；假粗、分级行高、AFM、章节线、技能拆行 | 四页截图 `qa-evidence-r114/` |
| v7.1-r115 | 四边距 / 字距 / 拉丁 ToUnicode | `MarginTop/Right/Bottom/Left`、`Tracking`→`Tc`、F1/F2 ToUnicode | 2 页回归 |
| v7.1-r116 | 打印版改设计模板 | 打印走视觉 HTML（侧栏/时间线/杂志…），客户端 A4 PDF；ATS 单栏不动 | iOS 构建通过 |
| v7.1-r117 | **思源黑体嵌入** | Noto Sans SC 子集、Identity-H、CIDToGIDMap、GID→Unicode；PDF 121KB | 文本提取完整、截图 `qa-evidence-r117/` |

---

## 2. 现在能跑通什么

### 2.1 服务端

- 评审（P1）→ 确认修改 → 付费墙 → 改写（P2）→ 生成简历 → 结果页 → 预览/导出。
- ATS PDF：t01 单栏，2 页，中文 Noto Sans SC，章节层级/缩进/悬挂/页脚正常。
- 打印版：`/visual?template=executive_sidebar&paper=a4` 输出 HTML（20 套模板可选）。
- 无证据关键词：项目锚定建议 + 弃用 + 通用兜底；无额外 LLM 调用。
- 后台：`/admin`、`/admin/os/llm-logs`（按日期/槽位看请求与响应）。
- 测试：`go test ./...` 36 包全绿。

### 2.2 iOS

- 1+1 流程全链路可走（模拟器 + 真机 device id 均可）。
- 预览页：ATS 用 PDFKit 读 `/preview.pdf`；打印版「全屏预览打印版」→ `VisualResumeView`（切模板 / 导出 A4 PDF / 打印）。
- 面试 / 随手记 / 首页 / 付费墙不回归（r98 起保持）。
- 构建命令见 `03-HOW-TO-VERIFY.md`。

---

## 3. 打印版现状（重点，也是当前主要缺口）

### 3.1 已做

- 打印版从"服务端单栏 PDF"切换为 **HTML 设计模板**（`server/internal/resumeexport/visual.go`）。
- 20 套视觉模板，`executive_sidebar`（左右栏）为默认。
- 侧栏 v2（未提交）：技能不再是带边框的标签盒子 → 类别加粗 + 逐行；姓名改无衬线 + 白线；
  主栏章节标题加细线。
- iOS：全屏预览 + 客户端 A4 PDF 导出（WKWebView print formatter，与预览同一 DOM）。

### 3.2 实测问题（用真实数据 `rw_33dfdd724e769142` 渲染两页 A4）

证据：`qa-evidence-r118/print-sidebar-p1.png`、`print-sidebar-p2.png`

| # | 问题 | 影响 |
|---|---|---|
| 1 | 第 2 页左栏是一整块跨页深色空块 | 最致命，像打印坏了 |
| 2 | 页脚有 "视觉版简历 · NOTETOOFFER" 品牌字样 | 付费打印件不该出现 |
| 3 | 内容分布失衡：p1 排到腾讯经历中间，p2 只有 1.4 页、下方约 40% 空白 | 观感不完整 |
| 4 | 侧栏技能重复："AI平台产品 / AI平台"、"商业化增长 / 商业化" | 侧栏啰嗦 |
| 5 | 侧栏 9 类技能 + 10 条荣誉塞满整栏；荣誉层级过重 | 没有呼吸感 |
| 6 | 第 2 页无 running head | 续页缺少身份标识 |

### 3.3 当前判断

- 打印侧栏 **约 78 分**：结构成立，但"印刷品完成度"不够；主要被 #1/#2/#3 拖累。
- 修复方案见 `02-NEXT-STEPS.md` 的 P0（显式两页 A4 容器 + 内容重排）。

---

## 4. 环境与运行态（本机）

| 项 | 值 |
|---|---|
| 工作目录 | `/Users/hejie/Documents/deepseek-harness/default-workspace` |
| 基线 | `work/PivotPath-v7.1-r98` |
| 现网服务 | 18080（从 `work/PivotPath-v7.1-r107/onekey/run.sh` 启动；真实数据） |
| 证据服务 | 18083（`/tmp/pp-realdata` 的 DB 快照；rewrite `rw_33dfdd724e769142`） |
| 真实数据 | `work/PivotPath-v7.1-r107/onekey/data/pivotpath.db`（WAL 很大，迁移前先 `.backup`） |
| 模拟器 | `F108B06C-C63C-4D92-8C9C-E1B2B93D459C`（iPhone 17e） |
| 设备 id | `336501c7517044c7a8f5477476ced951` |
| admin token | `onekey/data/admin-token.txt`（每份 data 目录各自一份） |

> 注意：18080 现在跑的是 **r107 目录**（用户实际数据），不是 r98。新环境要么把 r107 的数据备份迁到 r98，
> 要么继续用 r107 的数据目录 + r98 的二进制（`-data` 指向备份）。

---

## 5. 工作树状态

- 侧栏 v2 已提交（`wip(print): 侧栏 v2 + 冷启动文档`），但**没有 tag、没有打包**。
- 决定：**先不打包**，等 P0 打印侧栏 v3（两页容器）一起出 r118，避免发出"第 2 页黑边"的版本。
- 侧栏 v2 两页截图在 `qa-evidence-r118/`（已随 wip 提交）。

---

## 6. 已知边界（不是 bug，是能力/取舍）

1. 打印版是 HTML/CSS，不是服务端 PDF；导出依赖 iOS WKWebView（Android/Web 端暂不适用）。
2. 打印模板没有"显式分页"能力，长内容由浏览器分页 → 侧栏背景跨页（P0 要解决）。
3. 字体只有 Noto Sans SC 一个可变字重（默认 Regular 实例）+ 假粗；没有真 SemiBold/Bold。
4. `Style` 已支持四边距，但 DOCX 还没用同一套 token。
5. ATS 模板 t02–t20 仍按"族默认 token"，未逐套精修；当前主推 t01。
6. 打印版付费校验在客户端（导出按钮），服务端 `/export` 的 tier gate 只覆盖服务端 PDF。

---

## 7. 相关文档

- `docs/README.md`：文档索引（product / v71 / coldstart / archive）
- `docs/ADMIN-LLM-LOGS.md`：LLM 调用查看
- `docs/PAYMENT-API.md`、`docs/APPLE-IAP.md`：支付
- `docs/DATA-FLOW-INTERVIEW.md`：面试数据流
- `docs/v71/IMPLEMENTATION-MAP-v7.1.md`：需求→代码→验收
- `PACKAGE-MANIFEST-r114…r117.txt`：每版改了什么、怎么验的
