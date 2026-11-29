# 01 · 当前状态（r87）

## 技术栈

- Go 后端 `server/`（SQLite 本地 / Postgres+Neon 生产，迁移 89）
- iOS SwiftUI `ios/PivotPath.xcodeproj`
- 模型：默认 DeepSeek Chat（启动自动写入全局默认）；标准档 P1/P2 可在 SKU 配 Claude Sonnet
- 短信/邮件：Resend（`RESEND_API_KEY` + `NOTIFY_FROM`）
- IAP：已接入但隐藏（`iap.enabled=false`），邀请码解锁

## 已上线（本地）的能力

| 模块 | 状态 |
|---|---|
| 简历解析 / 五席评审 P1 / 重写 P2 | ✅ |
| 多语言：无选择器，按简历 CJK 比例自动判断 | ✅ |
| 关键词：只处理 terms_not_to_claim；无证据词可补材料或通用句 | ✅ |
| 视觉简历 20 模板（A4/Letter，打印） | ✅ |
| 面试：四轮（HR/一面/二面/终面）、题库缓存、追问档位、半次权益、报告 | ✅（见 02 未完成） |
| 岗位：Greenhouse/Lever、方向卡、搜索、缓存、变体、投递记录 | ✅ |
| Brag：Ava 教练页 + 版本 + 2.5x 编辑框 | ✅ |
| 后台：面试参数、岗位源/审核、SKU/模型策略、Prompt 页 | ✅ |
| 注册：邮箱验证 + 用户名 + 强密码 | ✅ |
| 合规：隐私/条款页、删除账号 | ✅ |

## 关键接口

```
POST /api/interview/sessions          建场（round/followup_tier/resume_history_id）
GET  /api/interview/catalog           轮次/档位/超时/结束短语
GET  /api/jobs?mixed=1&limit=2        首页混排
GET  /api/jobs/by-direction?cards=1   首页第一张方向卡（缓存）
GET  /api/job-directions/{dir}?page=  方向分页（缓存，q 不缓存）
POST /api/jobs/{id}/variant           生成/复用岗位变体（可带 resume_history_id）
GET  /api/coach/card?note_id=         Ava 教练卡（同一线程最新版）
```

## 本地测试环境

- 测试账号：`r61-std-1`（device login）
- 本地库：`/tmp/pp-r61/data/pivotpath.db`（约 550MB，8 万岗位）
- 本地服务：`127.0.0.1:18082`
- admin token：`/tmp/pp-r61/data/admin-token.txt`
- 模拟器：iPhone 17e `F108B06C-C63C-4D92-8C9C-E1B2B93D459C`（必锁这个）
- QA 环境变量：`PP_SKIP_ONBOARDING=1 PP_BASE_URL=http://127.0.0.1:18082 PP_DEVICE_ID=r61-std-1`
