# 01 — 当前状态（r64，2026-11-22）

## 代码

| 项 | 值 |
|---|---|
| 工作目录 | `work/PivotPath-v7.1-dev` |
| git | `1480b8f`（r64），本地提交，未 push |
| schema | 71（无迁移） |
| 后端 | Go，`server/`，入口 `cmd/pivotpath` |
| iOS | SwiftUI，`ios/PivotPath.xcodeproj`，Bundle `com.notetooffer.app` |
| 默认模型 | **DeepSeek `deepseek-chat`**（`workflow.defaults.llm`；两份 server.json 逐字节一致） |
| 包 | `PivotPath-v7.1-core-20261121-r64.zip`（72 MB，SHA 见 LATEST/*.sha256） |
| 测试 | 后端 34 包 `go test ./...` EXIT=0；iOS `BUILD SUCCEEDED` |

## 产品面（现在真实能跑通的）

**简历线**
1. 输入（粘贴/上传）→ `POST /api/resume/parse`：解析 + 生成快照 + **自动回填账号 profile**（邮箱/电话/链接/所在地），
   复用同一份简历的快照也会回填；解析结果不回退用户已改的值。
2. 挖掘方向：`POST /api/discovery/match` → 方向卡（S51 多语言：英文简历出英文卡）。
3. 评审：P1 五席（`P1_REVIEW_EN/ZH`）→ 圆桌意见 → 报告（findings/operations/scorecard）→ 素材区。
4. 定稿：`P2_REWRITE_EN/ZH` 生成结构化简历；教育经历不得全删（硬规则）；截断输出会重发，不交付半截。
5. 模板 + 导出：中文 PDF 走本地 `ResumePDFRenderer`（CJK 字体），英文 PDF/DOCX 走服务端 `resumeexport`。
6. 版本：`resume_history`（`source` 可为 `resume` / `brag_digest`）。

**Brag 线**
- 30 条笔记 → digest（`BRAG_DIGEST_EN/ZH`，brag+ 会员）。
- **r63 新增**：digest 里选中若干条 → `POST /api/brag/digests/{id}/save-version` → 存成「方向版本」
  （`source='brag_digest'`、`[R001]` 连续行号、不调模型、不扣权益、brag+ 可用）。
- 评审输入页「从已保存素材导入」把该版本追加进 **context**（candidate_context），不新建评审。
- brag 会员仍**不能**直接评审/merge（`feature.merge_requires_standard=true`，按设计），UI 给升级引导。

**面试线 / 学生线 / 运营线**
- 面试：S14/S22/S23/S38 等槽位在（未做本轮 UI 改动）。
- 学生：`P1_STUDENT_ZH` / `P2_STUDENT_ZH` 已加，按语言路由，缺失回退专业线。
- 运营：S25、`JOB_SOURCE_DISCOVERY_EN`。

## 后台

- `/admin/platform/prompts`：**按产品线分组**（简历线 / 面试线 / Brag 线 / 学生线 / 运营线 / 其它），
  每个槽位只渲染一次（74 个槽位、0 重复 id），语言筛选 `lang=en/zh/all` 生效（`language` 属性驱动）。
- 统计口径：`Active 运行时 7 · Active 配置 27 · 学生 5 · 退役/兼容 36`，与分组标题合计一致。
- 旧页 `/admin` 的提示词分组：`S14/S22/S25` + `REPAIR/REPAIR_EN/REPAIR_ZH`（不再硬编码退役 S*）。

## 已知未完成

1. Brag → 评审的转化路径（升级引导）没有数据验证。
2. 多语言扩展只在槽位层做了（`S51_<LANG>`）；P1/P2 的 `_<LANG>` 还没有通用注册机制。
3. `growthos` 有 3 条历史 vet 告警（未修，非主流程）。
4. 冷启动本包是 r64；后续里程碑需要再刷新。
