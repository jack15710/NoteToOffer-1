# PivotPath v5.0.0（MASTER-50 v5 重构 · 全绿收官）交付说明

- **日期**：2026-11-08 · **性质**：v5.0.0 迭代收尾刀——W1~W8 全任务卡完成后的回归适配、走查自检、缺陷修复与终态打包（接 2026-11-08 冷启动续作点）
- **版本指纹**：沿用 `v4.2.0`（历史既定兼容口径——qa_v420 / check.sh health 断言不动）
- **验收总览**：
  - 回归五件全绿：qa_v3140 **54/54** · qa_v3141 **94/94** · qa_v450 **51/51** · qa_v441 **23/23** · qa_v420 **239（148 旧回归 + 91 新增族）全链全绿**
  - v5 断言族：qa_v500 **30/30** · go vet 干净 · go test 6 包全绿
  - iOS 静态：swift_typecheck 四族全绿 · swift_lint **57 Swift + 27 shell 全绿**
  - 全链：onekey/check.sh **十七步全绿 exit=0（全程断言合计 439 项）**，第 15 步真模型连通性按设计在未绑 Key 时优雅跳过
  - 走查自检报告：`走查自检报告-v5.0.0-20261108.md`（07 §5 模板；P0=0，P1=0）
  - 模拟器证据：`qa-evidence/sim-20261108/`（app 真连本地走查实例、新客态首页结构、21 条请求留痕）

## 一、确认入口制走查（产品 2026-11-08 口径落地）

- 面试走查整体重写（`onekey/scripts/walkthrough-interview.sh` → **v5 面试漏斗**）：只走两个确认入口——
  **3 分钟快面 ×1 免费**（`quick+mini`，payload 逐字段对齐 `QuickFaceView.start`，无简历豁免）与
  **完整面试 ×1 免费**（`live+standard`，payload 逐字段对齐 `InterviewHomeV5View.startFull`，必选简历+岗位+音色三参+JD 选填），
  覆盖名额墙（快面×1/完整×1 终身 + 墙文案语义）、免费报告投影/付费全量解锁、未完成场次作废、归属闸、终场答题拒绝。
- 服务端保留的 drill 模式/sprint/题库目录等**废弃面不再入走查、不再为其维护断言**（保留代码不动，将来扩展性预留）。
- 报告页数据源按客户端实况（`InterviewReportView:506` → `GET /api/interview/sessions/{sid}/report`）断言；
  v5 预留端点 `GET /api/interview/report/{id}`（rounds/diagnosis/export 标记）客户端尚无消费点，不在走查范围。

## 二、本日缺陷修复（全部根因级）

1. **directionToBank「产品」映射错位（真 bug·服务端）**：岗位含「产品」的确认入口场次题库 0 命中、
   每场必烧一次 S14 出题 LLM 调用（种子里 pm 方向 id=`product_ops`，代码映射成 `"pm"`）。
   修复为 `product_ops`（interview.go:907）；复检 qb_ 本地命中 ✓（出题 LLM 归零成本合同恢复）。
2. **swift_lint 单行分号 struct 误报**：紧凑声明（`struct X { let a: A; let b: B }`）属性漏登记 →
   ResumeRenderer FlowSection 三条「未知参数标签」假阳性。修复：`parse_struct_body` 按顶层 `;` 分段逐属性解析。
3. **swift_typecheck 多行字符串误报**：剥离器不识别 `"""…"""` → DocxWriter OOXML 段花括号配平假阳性。
   修复：对齐 swift_lint 既有补丁。
4. **check.sh 两处环境鲁棒性**：①中文常量的二进制扫描在 macOS 非法 locale（`LANG=C.UTF-8`）下静默失配
   → 三条 grep 加 `LC_ALL=C` 字节匹配防御；②新增步 17 块自身的 `$VAR+全角` 写法踩本仓 shell lint 红线 → 花括号定界。

## 三、check.sh 扩步（07 §1 金字塔补全）

- 新增**第 17 步：v5 断言族**（qa_v441 静态 23 + qa_v500 服务端 30，独立沙盒、有 Go 工具链时先从源码重建 QA 二进制保证断言对齐当前代码）。
- 步 5 深挖走查按 v5 指纹阈值制适配：微调简历（≥0.85）→ `fingerprint_threshold` 拒绝 + 双按钮语义断言（新增）；
  实质改写（<0.85）→ QUOTA_EXCEEDED（免费月=1 意图保留）；pro JD 深挖改用实质改写文本使全管线真跑。
- 步 9 行业日更：真实白名单抓取在离线/信源失效（36kr feed 已转 HTML、虎嗅超时）时按「无信源不得伪造产出」红线
  确定性断言（fetched=0/drafted=0/runs 留痕），联网机器自动覆盖摘编/过审全路径。
- 步 12 工作流：节点目录 23→25（v5 s35_cards/s38 终评入图）；端侧轨探针改走快面确认入口。
- 回归适配判例全程遵循既定纪律：**断言随规格演进，意图不变**；全部记录在 PROGRESS 决策记录。

## 四、模拟器走查证据与环境限制

- iPhone 17 Pro（iOS 26.3.1）实机模拟器：app 冷启动→v5 迁移说明→新客态首页（五 Tab/P50-01 组件齐），
  服务端侧 21 条请求留痕（auth/refresh、config/public、me/actions、interview/catalog、paywall/entitlements、resume/draft、deepdig/state 等）。
- **已知环境限制（非 app 缺陷）**：本机全部模拟器运行时缺 CJK 字形资源（Safari 与系统 UI 同样豆腐为证，对照图在 evidence 目录）。
  app 字体栈为系统字体（自动级联苹方），不受影响；渲染观感类人工走查（动线 H 模板导出/DOCX 打开）留待真机或重装运行时后执行，
  已列入走查自检报告 §五 人工复检清单首位。

## 五、随包证据索引

| 路径 | 内容 |
|---|---|
| `走查自检报告-v5.0.0-20261108.md` | 动线矩阵 A~K + 角色矩阵 + 缺陷清单 + 人工复检清单 |
| `qa-evidence/check-run-20261108.log` | check.sh 十七步全量日志（439 断言） |
| `qa-evidence/sim-20261108/` | 模拟器截图 ×3 + 请求留痕 + README（含 CJK 环境判定链） |
| `PROGRESS-v5.md` | 迭代全程任务卡状态与决策记录 |

## 六、遗留（均已记录，不阻断出刀）

- 快面题量文案：入口卡「四题快问」 vs 实发 3 题（profiles.mini.question_count=3）——待产品裁决。
- 完整面试四轮化（HR→Vera→Dean→Sterling 各 3 题，F03）：当前为单轨 10 题 + 四席人物卡承载——规格演进项。
- 行业日更信源：正式运营前需迁库表信源热配（代码注释既有计划）。
- 真模型终验：随包未绑 Key，接入后跑 check.sh 第 15 步 + 人工清单第 3 条即可复验。
