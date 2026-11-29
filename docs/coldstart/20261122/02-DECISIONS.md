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

## G. r61–r64 新增决策（2026-11-21/22）

### G1. 模型
1. **默认模型改用 DeepSeek `deepseek-chat`**，不再用 GLM；用户环境已有 `DEEPSEEK_API_KEY`。
2. `deepseek-chat` 条目需带 `endpoint.base_url=https://api.deepseek.com/v1` 与 `api_key_env=DEEPSEEK_API_KEY`。
3. 两份 `server.json`（`server/config` 与 `onekey/config`）**语义必须一致**（逐字节一致更好）；s33/s34 不再绑 zhipu。
4. 既有库若设了 `wf_global_default`，以库为准；切默认需在后台改绑定。

### G2. Prompt 组织
1. 后台 Prompt 页**按产品线分组**：简历线 / 面试线 / Brag 线 / 学生线 / 运营线 / 其它；退役槽位在各自线内折叠，不再单独「工具槽位」。
2. 每个槽位只渲染一次（禁止重复 DOM id）；顶部统计必须与分组标题合计一致。
3. 槽位语言由 `language` 属性驱动（缺省=语言中立）；`repair_en/zh` 等新增槽位必须写 `language`。
4. REPAIR 选语言：优先槽位 `Language`，其次 `_EN/_ZH` 后缀，最后 `REPAIR` 兜底。

### G3. Brag → 简历
1. digest 选中若干条可以**保存为方向版本**（`source='brag_digest'`，`[R001]` 行号，确定性聚合，不调模型、不扣权益）。
2. 保存权限 = **brag+**（brag/standard）；free 返回 402 并弹升级页。
3. 评审输入用**现有 context 字段**导入该版本，不新建 merge 语义、不覆盖用户已填内容。
4. Brag 会员仍不能直接评审（按设计），转化路径是升级。

### G4. 简历质量硬规则
1. **教育经历不得全删**：输入有 education 而输出 0 条 → 先按 `EDUCATION_DROPPED` 重发一次；仍 0 条 → `needs_attention` + 高严重度 warning，不静默删光。
2. **截断输出不交付**：`jsonout.Report.Truncated` 在 P2/variant/tailor 视同需重发；P1 报告保持省成本。
3. 手机号抽取必须排除日期区间（`2023 - 2024`、`MM/YYYY - MM/YYYY`），括号必须成对。

### G5. Profile 语义
1. `PUT /api/resume/profile` 是 **RFC 7386 merge patch**：出现键才更新；`""`/`[]` 显式清空；未出现键保留。
2. `/api/resume/parse` 返回**合并后的账号 profile**（不是纯解析结果）。
3. 个人信息保存必须 read-modify-write：只替换用户实际改的字段；项目仓库链接（`github.com/<user>/<repo>`）永不被当成账号主页删掉；location 未改则逐字保留。

### G6. 多语言扩展
1. S51 已拆 `S51_EN`/`S51_ZH`，选择器按语言（`S51_<LANG>` 存在即用，回退 EN/ZH，再回退 S51），新增语言=加文件。
2. 学生线 `P1_STUDENT_ZH`/`P2_STUDENT_ZH` 已加；缺失回退专业线对应语言。

### G7. 工程与交付
1. **工作模式**：agent 主控少写代码，派子代理执行，自己负责方案、审核、回归；尽量复用同一批子代理（缓存）。
2. **打包策略**：日常只 `git commit` + 变更说明；**里程碑才打包**并刷新冷启动。
3. 冷启动包只新增，不删除旧包。
