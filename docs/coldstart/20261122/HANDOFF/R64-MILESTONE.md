# R64 报告 — 里程碑汇总（r61 → r64）

日期：2026-11-21（Asia/Shanghai）　基线：r60 `32be639` / schema 71　当前：`1480b8f`（r64）
模型：**DeepSeek（deepseek-chat）**，不再使用 GLM　未部署、未 push、未提交商店

---

## 1. 一句话

从 r60 起累计 9 个提交：修掉 6 个真 bug（其中 3 个是我自己引入的回归），补齐 6 项产品决策，
后台 Prompt 页按产品线重做；**全部后端测试 34 包 PASS、iOS BUILD SUCCEEDED、模拟器端到端跑通**
（真实 DeepSeek：简历评审 → 生成 → 导出 PDF，联系方式自动进 PDF）。

## 2. 产品决策落地（用户逐条拍板）

| # | 决策 | 落地 | 验证 |
|---|---|---|---|
| 1 | Brag 整理成果要先存成方向版本，评审时作为附加材料 | `POST /api/brag/digests/{id}/save-version`（确定性聚合、`[R001]` 行号、**brag+ 可用**、不调模型不扣权益）；iOS 详情页「Save as direction version」；评审输入页「从已保存素材导入」写入 **context** | E2E PASS：5 条 note → 保存（1397 字、行号连续）→ 导入 context 1397→2839，旧内容保留 |
| 2 | P2 教育经历不得全删 | 先按 `EDUCATION_DROPPED` 重发一次；仍 0 条 → `needs_attention` + 高严重度 warning；P2 提示词加 P9 硬规则（EN/ZH） | Go 5 例全绿 |
| 3 | S51 方向卡要拆多语言（不只中英） | `S51_EN` / `S51_ZH` + **可扩展** `S51_<LANG>`（ja/ko/ru 已可检测），缺失回退 `S51` | E2E PASS：英文简历 → `prompt_slot=S51_EN`、4 张英文卡（CJK=0） |
| 4 | 手机号正则误抽日期区间必须修 | 结构化候选 + `isValidPhone` + `looksLikeDateRange` | 正反例全绿（`2023 - 2024` 不再当电话） |
| 5 | PUT profile 整行覆盖 → 只更新传入字段 | RFC 7386 merge patch；iOS「Save personal info」read-modify-write | 服务端 + iOS 双向 PASS |
| 6 | 学生线中文 Prompt 一起做 | `P1_STUDENT_ZH` / `P2_STUDENT_ZH` + 语言路由 + 回退专业线 | Go 端到端（zh→ZH 槽位） |
| 7 | Prompt 页按产品线分组 | 简历线 / 面试线 / Brag 线 / 学生线 / 运营线 / 其它；退役在各线内折叠 | 74 槽位、0 重复；`lang=en` 不显示 ZH 槽位 |
| 8 | 打包策略 | 日常只 commit；里程碑才打包 | 本轮出 r64 包 |

## 3. 修掉的真 bug

| # | bug | 影响 | 提交 |
|---|---|---|---|
| 1 | LLM 退避 `time.Duration×time.Second` int64 溢出 | 网络错误/429/5xx **永不重试**，digest 永远 queued、organize 权益不退款 | `ce058a0` |
| 2 | 解析 JSON 梯子缺失（业务层裸 unmarshal） | 模型输出畸形就重发一次 70s/15k tokens | `b6af8b9` |
| 3 | 中文 P2 提示词 schema 写死 `language="en"` | 中文链路写成英文 | `c080bdb` |
| 4 | 中文 P1/P2 模板残留「用英语撰写 / 不得包含 CJK」 | 中文链路整条输出英文 | `c080bdb` |
| 5 | `/api/resume/parse` 不回传 profile + `saveProfile` 丢 email/phone + 建评审用空 profile 覆盖 | **最终 PDF 没有联系方式** | `3098e09` / `10a846f` |
| 6 | 复用快照不回填 profile | 同名简历重复粘贴后联系方式永远补不上 | `10a846f` |

**我自己引入、被审查揪出并修掉的回归**：`/api/me/direction` 有快照用户恒空（P1-5）、解析侧 profile 覆盖用户手改值（P1-2）、Prompt 页退役槽位重复渲染 30 个重复 id（P1-4）。
**E2E 揪出**：个人信息卡保存误删含 `github` 的项目链接、location 丢国家（`1b01253`）。

## 4. 交付质量加固

- 截断 JSON 不再当成功：`Report.Truncated`，**P2/variant/tailor 视同需重发**（宁可重发一次也不交付半截 bullet）；P1 报告保持省成本策略。
- 多顶层对象根选择改为「命中必需键最多 → 体量 → 先出现」，避免正文里的小示例对象盖住答案。
- 字段级提取限顶层深度；根数组显式报错（不再静默取首元素）。
- 读回路径（报告/submit/edit/tailor/rewrite）统一传 required 键，写入与读回选同一个根对象。
- 学生圆桌：非严格解析下要求 ≥2 席且 opinions 非空，否则失败让用户重试。
- `server.json` 两份逐字节一致，默认模型 `deepseek-chat`，s33/s34 不再绑 zhipu。
- 旧后台页提示词分组列 `REPAIR/REPAIR_EN/REPAIR_ZH`，退役 S* 不再硬编码。

## 5. 验证证据

| 项 | 结果 |
|---|---|
| `go test -count=1 ./...` | **EXIT=0**，34 包 ok |
| `go vet ./internal/...` | 仅 3 条历史告警（growthos，非本轮） |
| `xcodebuild build` | **BUILD SUCCEEDED** |
| 模拟器 E2E（真实 DeepSeek） | 简历评审 → 五席 → 报告 → 模板 → 生成 → 导出 PDF；联系方式 4/4 在 PDF |
| 最终 PDF | `qa/evidence/r61/r61-shovon-review-autofill.pdf`（1 页 / 1765 字符） |
| 证据目录 | `qa/evidence/r61/`（截图、check.txt、PDF/DOCX） |

## 6. 已知未做 / 风险

1. **Brag 会员仍不能 merge 到评审**（`feature.merge_requires_standard`）——按用户口径这是正确的（Brag 无评审权益），
   现在的路径是「digest → 保存方向版本 → 升级后用素材导入评审」；UI 已给 402 升级引导。
2. `PUT /api/resume/profile` 合并语义改变了「不传=清空」的旧隐式行为——若存在依赖该行为的第三方客户端需知会（仓库内无）。
3. 学生圆桌形状闸只在 `level != strict` 时生效；strict 解析仍按模型输出。
4. `growthos` 的 3 条 vet 告警是历史遗留，未修。
5. Prompt 正文有进程内缓存：改 `prompt_versions` 必须走后台「恢复默认/发布」或重启进程才生效。

## 7. 包 / SHA

| 项 | 值 |
|---|---|
| 包 | `work/PivotPath-v7.1-core-20261121-r64.zip` |
| SHA256 | 见同名 `.sha256` |
| 内容 | `server/ ios/ onekey/ qa/ web/ deploy/ .github/` + 本报告 + `PACKAGE-MANIFEST-r64.txt` |
| 排除 | `.git`、`onekey/data`、`docs/`、旧阶段文档 |
| schema | 71（无迁移） |
| 默认模型 | `deepseek-chat`（两份 server.json 一致） |
