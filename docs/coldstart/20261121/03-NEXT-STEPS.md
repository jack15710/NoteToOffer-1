# 下一步（按优先级）

## P0：先验收，不扩范围

1. **Brag digest 端到端**
   - 用付费测试账号（brag/standard + organize 额度）；
   - Capture → `Merge Brag into resume` → 30 条 digest → 5 个摘要 → 选 note（≤15）→ merge → ReviewFlow；
   - 验证扣 1 次 organize、失败退款、免费用户看到升级；
   - 补真实 UI 截图（当前只有空态截图）。
2. **Brag 入口**：确认只在 Capture 页；不要重新挂到已退役的 tools。
3. **iOS 构建 + 模拟器验收**：版本选择、语言校验、中文 PDF/DOCX。

## P1：产品决策

1. **S53**：
   - 现状：方向探索线 DiscoveryFlowView → `/api/role-profile` → S53 → 用户照镜子 → material_items(answer) → assemble → `/api/deepdig/start`（旧 deepdig）。
   - 决策：如果旧 deepdig 不再使用，应退役 S53/DiscoveryFlow；如果还用，保留并明确写“不是面试线”。
2. **S57**：
   - 现状：TemplatePicker 用 `full_text` 调 `/api/resume/structure`；P2 已有结构化时可跳过。
   - 决策：建议把 P2 的结构化 resume 直接传给 TemplatePicker，然后 S57 降为 compat/退役；不要现在直接删。
3. **Resume Check / Variant / Direction / Growth Ledger**：已无 UI；确认是否永久下线或后续恢复。

## P2：后台信息架构

1. 产品数据流页加语言下拉（Prompt 页已有）。
2. Prompt 页按 **简历 / 面试 / Brag / 学生 / 运营 / 工具（退役）** 分区；当前由 Kind/状态分组，仍需产品分区。
3. 工具槽位保持单独退役区；Brag digest 必须在 Brag 线 Active。
4. 语言属性已经落库/落槽位；新增槽位必须填 `Language`，不要靠后缀。

## P3：多语言补齐

1. `BRAG_COACH_ZH`（当前只有 EN）。
2. 学生专属中文 P1/P2（当前复用专业线中文）。
3. 日语/韩语/西语/德语等只有在有真实 Prompt 后才启用下拉。
4. 中文 PDF 真实导出按钮链路再验一次。

## P4：发布前

1. 全量回归（后端 + iOS + 关键真实 LLM 调用）。
2. schema 71 迁移演练（新库/旧库）。
3. 测试数据/密钥清理；更新包 + SHA。
4. **等用户明确确认**后才部署/推送/TestFlight。

## 不要做

- 不要从旧 PRD/阶段文档推断需求；
- 不要恢复 S27/S34/S36/学生圆桌/旧 tools；
- 不要把 Brag digest 当工具退役；
- 不要为了“看起来完成”跳过真实调用/截图。
