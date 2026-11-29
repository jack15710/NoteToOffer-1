# 已拍板决策（只记最终口径）

## A. 语言 / 多语言

1. **简历语言 = 报告语言 = 最终简历语言**，只有 `en` / `zh`。
2. **输入必须同语言，不翻译**：
   - 选 English，简历中文占比 >10% → 422；
   - 选中文，中文占比 <30% → 422；
   - 少量英文公司名/中文姓名允许。
3. **UI 语言独立**，与简历语言无关；UI 语言下拉，当前 English/中文。
4. Prompt 单语言：
   - 英文流程用全英文 Prompt；
   - 中文流程用全中文 Prompt；
   - JSON keys/enums 保持英文。
5. 中文 Prompt 已完整覆盖 P1/P2/parse/align/tailor/digest；不是所有旧槽位都有中文版。
6. 后台多语言：
   - 槽位必须有显式 `Language` 属性；
   - All/EN/ZH 可用；JA/KO/ES/DE/FR/PT/IT/RU 先列选项，无 Prompt 置灰；
   - Prompt 页语言筛选已做；数据流页语言筛选未做。

## B. 邀请码 / SKU / 权益

1. 不再按批次配置 SKU；**SKU 即批次**。
2. 用户输入新码：**权益叠加，不清旧权益**；同码幂等。
3. 付费/购买权益不清、不减；只增加。
4. 自定义 SKU 必须精确匹配 catalog.skus；`gray_invite_*` 自定义 ID 不能被 legacy gray 前缀误判。
5. 批次 UI 已删除；`invite_batches` 表仅兼容。

## C. Brag

1. **30 条一批**，一次 LLM 生成 30 条 note 摘要 + 1 个 overall；不做每条即时摘要。
2. **量触发，不按时间**；30 条自动；手动 <30 也允许。
3. **付费专属**；免费无 digest。
4. 自动/手动 digest 都消耗 1 次 `organize`；失败退款。
5. 使用流程：top5 digest 摘要 → 选 note（≤15）→ merge session → P1。
6. 单条 brag 教练独立，按次扣 coach；免费/付费教练额度由 SKU/配置决定，不改成周额度。
7. S34 旧逐条整理下线；timeline 展示最新教练版；brag 查询展示教练内容，原文仍保留。
8. Brag digest 是核心链路，**不是工具**；入口在 Capture 页，不在 tools。

## D. 工具 / 旧流程退役

1. v7.1 tools 入口从 Resume 页移除。
2. 工具槽位退役：`ALIGN_JD_EN/ZH`、`ALIGN_LIGHT_EN/ZH`、`DIRECTION_EXPLORE`、`BRAG_ORGANIZE_EN`。
3. Variant / Direction Explore / Resume Check / Growth Ledger 当前无 UI 入口（暂时退役）。
4. 学生圆桌 `ROUNDTABLE_STUDENT` 下线，接口 410；学生报告只用 P1 五席 panel。
5. 旧 deepdig S27（1+1 两份简历）退役；当前投递版用 `TAILOR_JD_EN/ZH`。
6. S34（旧随记整理）退役；S36（落版重评分）退役。
7. `ALIGN_LIGHT` 与 variant 合并；light 统一使用 `ALIGN_JD` Prompt。
8. S53 是方向探索/照镜子 → 旧 deepdig，不是面试线。
9. S57 是导出前结构化兜底，不是 P2 主链；暂保留。

## E. 评审输入 / 版本

1. 评审输入支持粘贴新简历，也支持 **Choose from saved versions**。
2. 变体版本写 `resume_history`：`source='variant'`、`variant_of`、`variant_mode`、position/direction。
3. 版本选择后走 parse→P1；直到 P2/变体生成才产生新版本。
4. 默认不覆盖 master；投递版/变体不写 master。

## F. 交付规则

1. 不部署、不 push、不 App Store/TestFlight，未经用户明确确认。
2. 每次改代码：后端全量测试、iOS 构建、必要截图。
3. 包 + SHA256；未完成项必须列明，不假装完成。
4. 旧数据不删；测试库可重置，但要备份并告知。
