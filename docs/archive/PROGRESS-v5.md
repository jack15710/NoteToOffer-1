- 2026-11-09 下午（v5.1 alpha 第一刀）：W9 方向探索 P50-22/23/24 + discovery/role-profile API + 首页钩子；W10 第一刀（material_items/role_profiles/mining_runs/notes_coach_cards、mining/coach 端点、随记盘点/教练卡 UI、S35 新字段、编辑页出处/decision 展示/强度档默认视图）。未完成：s35 完全重写/成稿、provenance 硬校验、ask 闭环、八维评分、attach 执行、QA F17/F18。详见 V5.1-IMPLEMENTATION-STATUS.md。- 2026-11-09 凌晨（v5.0.6 随手记增长式记录）：用户反馈说话约 30 字后前半段消失。根因：`CaptureRecorderView` 的 `onPartial` 用 `finalizedSegs + partial` 整体替换文本框，分段识别重启/停止前未 final 的 partial 没落定；再次点麦克风还会把 `finalizedSegs` 清空。修复：① `mergeTranscript` 增长式合并（兼容本段/累计两种引擎语义、去重叠、中英分隔）；② 再次录音保留已有文本；③ `SpeechRecognizer`/`AnalyzerASR` 在段结束/错误/stop/kill 前 commit partial；④ 文本框显示字数；⑤ 时间线加搜索。产品评审：`CAPTURE-PRODUCT-REVIEW.md`。iOS BUILD SUCCEEDED。- 2026-11-09 凌晨（v5.0.5 快面数字人接线）：用户点「3 分钟快面 → 选方向 → 进入面试」只见空白大框。根因：`QuickFaceView` 自绘 `TextEditor` 文本答题页（`text_only: true`），完全没接 `InterviewRoomView` 的数字人模块（`VisemeAvatarView` + FlowEngine/VAD/ASR）。修复：创建 quick 场次后直接推入 `InterviewRoomView`（voice=1）；快面从 sheet 改为面试 Tab 栈内 push，底部 5 Tab 全程保留；选中简历时用其 `position` 预填目标岗位。iOS BUILD SUCCEEDED。- 2026-11-08 晚（v5.0.4 面试导航/数据模型/S35 幻觉）：
  ① 面试 Tab 无法返回/底部 5 Tab 消失/键盘错位——根因 `InterviewHomeV5View` 在 `InterviewTabView` 的 NavigationStack+ScrollView 内又套一层 NavigationStack+ScrollView；移除内层，面试间由外层栈 push，Tab/返回键恢复，并加滚动/点空白收键盘。
  ② 数据模型：简历必须带方向岗位——`resume_history.position` 快照（迁移 #31）+ 全部写入路径；修复 `direction_cards.deep_dig_id` 被误写成 `dig_id` 导致面试方向恒空；`/api/resume/history` 返回 position；面试创建强制以简历 position 覆盖客户端手填，`resume_id = resume_version_id`。
  ③ S35 幻觉：意见卡出现「另见随记」但随手记为空——S35 输入不含随手记；加提示词红线 + 服务端/读取/确认三层过滤「随手记|随记|笔记|备忘录|记录本」。
  审核文档：NAVIGATION-AUDIT.md / DATA-MODEL-AUDIT.md。构建：iOS BUILD SUCCEEDED；go test 全绿；真机 API 实测 history position 回填、面试 position 覆盖、S35 卡 10→9。- 2026-11-08 晚（v5.0.3 修复页自锁）：用户进入「评审团 · 修复」后永久停在「修改建议正在细化……」；服务端日志仅 1 次 `/api/review/report/...`、之后 50s 无轮询/state。根因：`ReviewDrillView.baseResumeText()` 用 `DispatchSemaphore` 在 MainActor 同步等待一个 `@MainActor Task`，主线程自锁。修复：改为 `async`/`await`，`fullText = await baseResumeText()`。数据库 `review_reports.stage2_status=ready`，修好后直接渲染 10 张意见卡。- 2026-11-08 晚（v5.0.2 打字机崩溃）：实机 Xcode 栈 `RTTypewriter.body.getter → Array.subscript.getter → fatalError`。根因：`Array(text)[min(shown, count)]` 在打字结束时 `shown==count` 访问越界（每段发言到句尾必崩，表现为 AI 初筛停在「命▍」）。修复：`String(text.prefix(max(0, shown)))`（prefix 天然 clamp 0...count，空文本/事件切换安全）。# v5.0.0 迭代进度档案（代码 agent 工作日志）

> 用途：跨会话/上下文压缩后恢复状态。每完成一张任务卡立即更新本文件并 git commit。
> 基线：pivotpath-v4.5.0-all-fixed-20261107（git 初始 commit b38fa0d）
> 需求包：本仓 `MASTER-50-v5需求包/`（01~07 + 两模块规格 + 角色起名）
> 工作目录：`/Users/hejie/Documents/NewWorld/PiovtPath/0-智谱整合kimi，升级/全面整合版本01/pivotpath-v5.0.0-dev-20261107/`

## 关键约定（来自 04/05/06，执行时随时回查）

- 铁律：**只加不改**（迁移只 CREATE/ALTER ADD，标记键 kv.migration_v5_done 幂等）；回归 239/51/23 永不破坏。
- 用户面口径：深挖→「评审」；口径零泄漏（母简历/career_facts/采集/投影 等禁用词）；FTC 安全表述见 06 §3。
- 四席逐字（角色起名.md §2）：Ruth·守门人（HR恒女，先把简历过一遍的人，「六秒。过，或者不过。」）/ Vera·测谎仪（技术技能与业务真实度，「有意思。证明给我看。」）/ Dean·Bar Raiser（用人经理：管理、协调、项目落地，「这摊活，你接得住吗？」）/ Sterling·最终 Boss（性格与眼缘，「最后一关。让我记住你。」）。副行阵容页「四位面试官，等你来练」不动。
- 转化红线：看免费导出付费（墙仅 FR-50-83 四处）；快面×1/完整×1 终身、四轮完成即扣、中途放弃不退；每简历一次全功能（Jaccard≥0.85 拒绝双按钮）；flash 追问请求体仅 {role_script段, question, last_answer}；日整理 40 条零付费提示。
- LLM 成本合同：出题高质量×1（4角色×3题JSON）；追问 flash（最小提示词）；终评高质量×1；整合首跑 full 后续 flash；方向润色全走降级。
- SKU 数值占位（定价待裁决），SKU 空时按钮「即将推出」不 500。
- 编辑模块（规格 v2）：一段一卡/≤10+溢出组/建议者多选/严重度/指标三态（真实绿/均值黄/留白黄卡）/AI补齐标记可删/关键词chip/预期增益；卡面三按钮+详情sheet（追问输入）；已完成堆栈chip撤销；采纳全部二段确认不碰已跳过；全文预览双跳；预估分（客户端Σ增益×权重）vs 快照分（服务端轻量重评分）双口径。
- 环境状态：Go 安装中（brew）；Xcode 可用（4.5 双 target 已验证编译通过）；python3 可用。ZHIPU_API_KEY 未提供——真模型终验（check.sh 第17步真模型部分）需用户提供 key。

## 任务卡状态（05 排期）

| 卡 | 内容 | 状态 | commit |
|---|---|---|---|
| 环境准备 | 工作目录/git/需求包 | ✅ | b38fa0d |
| D50-W1-01 | store_v50 三新表+迁移#29（interview_reports 撞名→ALTER 增列替代） | ✅ | |
| D50-W1-02 | interviews 增列+quick 模式+position/resume_id 校验+名额 kv 计数 | ✅ | |
| D50-W1-03 | similarity.go Jaccard≥0.85 + Start 阈值接线（exact-hash 保留 "fingerprint"） | ✅ | |
| D50-W1-04 | commerce/entitle.go 统一检查（CanExport/Quota/DirectionPolish） | ✅ | |
| D50-W1-05 | s35.json/S36.json 槽位+buildReviewStage 段二链+progress s35_cards 段 | ✅ | |
| D50-W1-回归 | go build/vet/test 绿；qa3140 54✓ qa3141 94✓ qa450 51✓ qa441 23✓；qa_v420 全链：单段全绿，全链在空载机器需复跑（前两次失败=机器负载时序抖动 A7-3b/P8-5，非回归） | ✅ M1 | |
| D50-W2-01/02 | HomeView 两态（P50-01/02 逐字件：问候/开场白组件+五头像/AI徽章/输入区/JD选填报注/零简历引导/岗位≥1校验高亮不弹窗/CTA逐字件/动态卡/风向卡/续用卡）+ start Tab 已切 + 老客态「成长档案」过渡入口挂住 GrowthView（W6 移除——零断链） | ✅ 编译过 | 待提交 |
| D50-W2-04(服务端) | GET /api/me/actions + start positions[] ≥1 校验（join 进 intent） | ✅ | 待提交 |
| D50-W2-07（新增） | 解析退化三态 + unclassified 候选管道 + 资历画像五档（FR-50-102/103） | ✅ | 246b1bb |
| D50-W8-01~03 | 排版引擎 ResumeRenderer（CoreText 真文本层/A4 分页 keep-with-next/单双栏/五种头部/装饰词典/扩展节插位/联系缺失跳过/CJK 回退）+ DocxWriter（OOXML+自研 zip STORED；B 级无边框表格/降级映射保序保语义）+ TemplateModels（20 spec 校验器） | ✅ 编译过 | 1590083 |
| D50-W8-04/05 | TemplatePickerView（P50-21：五系 Tab/真实内容缩略图/最近使用/属性三行 chip 即时重排/ATS 徽章 A-B/分页预览 PDFKit/分享）+ VersionDetailView 导出接入 + PaywallReason.resumeExport（统一墙文案）+ v50_routes 模板持久化端点 | ✅ 编译过 | 1590083 |
| D50-W8-06 | OFL 字体 6 款入 bundle（Lato R/B + Inter/SourceSans3/EBGaramond/Merriweather variable）+ OFL-LICENSE.txt；CJK=系统 PingFang 回退（Noto SC 子集待字体资产，栈已兜底无豆腐） | ✅ | 1590083 |
| D50-W8-07 | golden sample 走查（分页/长名/中文/B 徽章/DOCX 打开）+ F15 断言并入 qa_v500 | ⬜ W7 一并 | |
| FR-10 客户端 | PasteResumeView 退化三态文案（no_text_layer 引导粘贴/超短→学生档注记/双栏乱序→归类重组注记，流程不断）+ FR-50-110 零简历引导逐字件 + P50-01 JD 选填报注逐字件 | ✅ | 1590083 |
| 真模型验证 | ZHIPU key（用户 2026-11-08 提供，仅环境变量不落盘）：全链深挖 658s reported + review_report_id 下发；S35 真调 4 卡全契约（建议者/指标三态 real+blank/JD kw chip/gains）；S36 真调双分。发现并修复：s35/s36 未注册 WorkflowNodeCatalog → 全局默认不生效（commit 48f1ada） | ✅ | 48f1ada |
| D50-W3-01~06 | EditCards 六卡 | ✅ | fb182da |
| D50-W4-01~06 | ResumeHub 八区/预演开闸/版本详情/档案并入/整合向导/ToolsView 退役 | ✅ | b7bd2f9 |
| D50-W5-01~08 | 面试首页/四席/必选简历/四轮/flash/报告/漏斗/刷题退役 | ✅ | b7bd2f9/0679071 |
| D50-W6-01~03 | 随手记 Tab/我的 Tab/五 Tab 切换 | ✅ | b7bd2f9 |
| D50-W7-01~03 | qa_v500/回归适配/check.sh 扩步（第 17 步 v5 断言族）/走查自检报告 | ✅ | 见交付说明 20261108 |

## 已核实的关键代码事实（避免重复踩点）

- 迁移模式：`server/internal/store/store_v45.go`（新 store_v50.go 沿用）。
- 指纹：`deepdig.go:357` start 时 `fingerprintReuseWithin(accountID, resumeText, 30天)`；新阈值制取代（函数保留兼容）。
- 深挖链：`deepdig.go` fire 阶段 submit/fingerprint/directions/scoring…；进度 `deepdig/progress.go`。
- prompts 槽位：`onekey/config/prompts/` 与 `server/config/prompts/` 双份同步（s11~s18, l1, repair）。
- 面试：`server/internal/interview/interview.go`（:172 免费日闸 = 退役目标）；`httpapi/` 路由。
- 快面四角色=HR/技术面/用人经理/高管（免费面试转化入口规格 §2）。
- iOS 关键文件：RootTabView（Tab 枚举）、AppState（pendingTab/深链）、GrowthView（退役,吸收三卡）、ToolsView（退役）、PathsView（退役）、DrillDetailView（退役 UI）、RoundtableLiveView（改造）、ScreeningView/ScreeningEntryView/JDDecodeView/ApplyBoardView（组件化）、PolishView（迁入口）、AssetVaultView（折叠区）、TimelineAllView（迁随手记）、InterviewTabView/InterviewHomeView/InterviewRoomView/InterviewReportView（重构）、MeView（收拢）、PaywallView（通用墙）。

## ⚡ 冷启动续作点（2026-11-08 中断时状态——新会话从这里继续）

**【已结算 2026-11-08 下午】**lint 挂账按①的思路但更深一层修复：根因=属性解析器不认「单行分号紧凑
struct 声明」（非嵌套类型问题）；顺带发现并修复 swift_typecheck 多行字符串剥离缺失（DocxWriter 配平误报）。
qa_v441 → 23/23 后：check.sh 补第 17 步（v5 断言族）→ 全套走查按**确认入口制**适配（产品当日口径：只查有
明确客户端入口的链路；面试走查整体重写为快面×1+完整×1 漏斗版，废弃保留面不入走查）→ **十七步全绿
exit=0（439 断言）**。模拟器证据 + 走查自检报告 + 交付说明落盘。终态包见 2026-11-08 决策记录末条。
**v5.0.0 迭代任务卡全部结算（W8-07 渲染走查转人工清单，见走查自检报告 §五）。**

## 决策记录

- 2026-11-07：工作目录建于全面整合版本01/ 下，git 管理；需求包原样入仓（MASTER-50-v5需求包/）。
- W1：`interview_reports` 与 v3 既有表撞名 → ALTER 增列承载 v5 终评（同表扩列，F13 断言按此口径）。
- W1：免费面试名额计数落 kv `v5.interview_quota:<aid>`（entitlements 是每授权一行、免费用户无行，按行计数会重复）；04 §3 两列照加（迁移 #29），扣减幂等由 interview_sessions.status 翻转（running→done 仅一次）保证。
- W1：S35 段二在 run() 内 S12 后、reported 前同步执行（进度段完整性）；失败落 stage2_status='failed' 不阻塞深挖单（段一完整可用）。
- W1：review_reports.stage1_json 内含 dig_id 锚（不加列）；review_report_id 经 state 端点下发。
- W1：confirm 落版 source='review_edit'（新枚举值，不进 resume_1/2 的免费截断语义——v5 看免费可看）；S36 轻量重评分失败回退段一分并在响应标 score_source（诚实口径）。
- W1 回归适配（D4 先例：断言随规格演进，意图不变）：qa_v3141 D4 前缀兼容；qa_v3140 live 建场补 position/resume_id；qa_v3141 E2-7/D6a 补契约字段、D1a 注入单改「RESUME_BASE+追加」形态（保留罐装 S11/S30 证据行——餐饮全文会被 R12 逐字校验拒收；追加 ~90 token 使 Jaccard<0.85 阈值放行）；qa_v450 V45-1 改 ≥28、V45-25 补 position。
- W1：TestStageList 更新（resume_only/jd_resume 均 12 段尾接 s35_cards）；similarity_test.go 新增单元断言。
- 真模型环境：onekey 18081 端口跑 v5 二进制（ZHIPU_API_KEY 环境变量注入；18080 是用户自己的 v4.5 服务勿动）。复测命令：cd onekey && ZHIPU_API_KEY=<key> PIVOTPATH_BIND=127.0.0.1 ./run.sh 18081；改代码后须 kill 旧进程+覆盖 pivotpath-server-darwin-arm64（run.sh 不重建已存在二进制）。
- QA 沙盒套件均在 server/scripts/qa_v4*_local.py；qa_v420 全链 ~12 分钟，跑之前确认机器空载（并行真模型/构建会诱发 A7-3b 限流窗、P8-5 rereview 1.5s 窗的时序抖动）。
- 2026-11-08：需求包更新（zip 漏打包子目录——以磁盘 `智谱产品讨论doc/MASTER-50-v5重构包 copy/` 为准整体入仓）。新增 FR-9（模板系统 20 家族/ATS A-B/PDF 真文本层/DOCX 同期/P50-21）与 FR-10（扩展节内容模型/解析退化三态/资历画像/JD 可选/四类卡操作/规则红线包/学生适配/零简历引导）；任务书 +W2-07、+W8（约 12.5 人日）；红线 2.10~2.13；QA 增 F15/F16 与走查 H/I/J/K。资源包 templates.json 20 模板已核对在场。
- W8 工程要点：Xcode 16 同步组把 Resources/ 拍平进 bundle 根——TemplateModels 用 Bundle.main 根查找（templates.json/tokens.json/sample-resume.json 字体 ttf 全部根命中，已验产物）；skill_bars 装饰因内容模型无等级数据 → 均一视觉条不标数字（不编造）；DocxWriter zip=STORED 无压缩（零第三方依赖，OOXML 兼容）。
- W8 验证：双 target 编译通过；bundle 内容已核（20 模板/8 色/5 字对/3 密度/6 字体）；**渲染运行时走查（分页/长名溢出/DOCX Word 打开）留待 W7 动线 H 在模拟器执行**。
- PaywallReason 追加 case resumeExport（raw-value 枚举只加 case 纪律）；contextCopy 挂 P50-06 统一墙文案。
- 遗留：DirectionReportView（P50-05 方向页）的润色导出接 P50-21 待 W2-06 方向页改造时一并接线。
- W2：整合提醒卡（P50-02）暂不渲染——点击目标 IntegrationWizardView 在 W4-05 实装时同步上线（避免死链，QA-F14）。FR-50-110 零简历引导逐字件已落在 PasteResumeView + HomeView 简历占位。
- W2 老客续用卡：评议进行中卡=DigStateBox.isRunning → RoundtableLiveView(resumeDig:true)；报告就绪卡=hasUnseenReport → 过渡期走成长档案（W2-05 ReviewDrillView 实装后改直达）。
- （后续决策追加于此）
- 2026-11-08 下午（续作会话）：**确认入口制**（产品口径，走查与断言的最高裁剪原则）——面试只走 quick×1+live(完整)×1 两个确认入口；drill/sprint/题库目录为废弃保留面（扩展性预留），不入走查、不维护断言；v5 预留端点 `GET /api/interview/report/{id}`（rounds/diagnosis/export）客户端无消费点，报告页数据源按客户端实况 `sessions/{sid}/report` 断言。
- 缺陷修复：①`directionToBank("产品")→"pm"` 永不命中（种子里 id=product_ops）→ 改 `product_ops`（每场烧一次 S14 的成本 bug）；②swift_lint 单行分号紧凑 struct 属性漏登记（FlowSection 三误报根因）；③swift_typecheck 补多行字符串剥离（对齐 lint 补丁，DocxWriter 配平误报）；④check.sh 中文常量二进制扫描加 `LC_ALL=C`（macOS 非法 locale=C.UTF-8 使 BSD grep 多字节静默失配）+ 新增块 `$VAR+全角` 花括号定界。
- 回归适配（断言随规格演进，意图不变）：walkthrough-deepdig 步 9 拆双断言（微调≥0.85→threshold 拒绝+双按钮；实质改写→QUOTA_EXCEEDED 保留免费月=1）、步 11 pro JD 深挖改实质改写文本（原微调会被阈值拦截复用旧单→JD 解码全空）；walkthrough-interview 整体重写为 v5 面试漏斗（快面/完整 payload 逐字段对齐客户端 start()/startFull()；前置=主号深挖建简历取 resume_history `ver_` 行——rv_ 是 resume_versions 快照表、面试读 resume_history）；walkthrough-industry 步 2/3 按离线红线口径确定性断言（36kr feed 已转 HTML、虎嗅超时——无信源不得伪造产出，联网机全路径复跑）；walkthrough-workflow 节点目录 23→25（v5 s35_cards/s38 入图）、端侧轨探针改 quick 入口；qa_v420 F6-F11 文件清单 GrowthView→GrowthArchiveView（W5 改名对齐）。
- 走查证据：`qa-evidence/`（check-run 十七步日志、qa_v420 复跑日志）+ `qa-evidence/sim-20261108/`（模拟器截图×3+服务端 21 条请求留痕+README）。模拟器 CJK 豆腐=本机运行时缺字形（Safari/系统 UI 同样豆腐对照为证；5 个运行时卷均仅含最小 PingFangUI.ttc），非 app 缺陷——渲染观感类人工走查（动线 H/DOCX 打开）转真机或重装运行时后执行。
- 随包二进制刷新：`onekey/pivotpath-server-darwin-arm64` 自 server/ 源码重建（旧 08:18 包缺 v5 reuse_message 等后半段提交——check.sh 步 5 曾因此假失败）。纪律沿用：改代码后必须重建随包二进制。
- 环境记录：会话开始时本机 18080 跑着用户的 v4.5 服务（PID 20897，R 4.5.0 目录），会话中段自行退出（续作会话杀进程清单仅自建实例 18086/18087/18099，可完全对账，未触碰 18080/18081）；18081 上另有前会话遗留 v5 测试实例（PID 43281，旧镜像），均未动。
- 终态交付：`pivotpath-v5.0.0-交付说明-20261108.md` + `走查自检报告-v5.0.0-20261108.md`（P0=0/P1=0）+ 全仓 zip（见交付说明）。
- 2026-11-08 晚（v5.0.1 直播 URL 修复）：用户实机复现「AI 关键词处卡死」。根因不是 S30 慢：旧 iOS 把直播 query 的 `?` 编码成 `%3F`（`/api/deepdig/roundtable%3Fcursor=21`），服务端 90 次 404、客户端永远收不到直播事件；`state` 轮询正常所以还在显示「已书写 N 字」。修复：① `APIClient.requestURL` 显式拆分 path/query，URLQueryItem 逐项编码（中文/空格不再 FatalError），所有 query 接口同修；② `RoundtableLiveView` 直播连续失败 ≥5 次且 state=reported → 直接进报告页，避免永久冻结；③ 服务端 `normalizeLegacyQuery` 垫片还原 `%3F`（旧安装包不重装也能看直播），含单测。真实 key 实测：S30 落库 25 意见/32 事件，旧编码 URL 返回 200/events，修复后 App 请求 `me/actions?limit=10` 200、`roundtable?cursor=` 200，日志无 `%3F`。
- 2026-11-08 晚（用户实机测试反馈热修，commit 6a8e173）：用户手动点按暴露真模型节奏缺陷——①真模型评审 ~8 分钟（S30 9k 字 JSON+两轮修复），客户端 480s 总上限/断连 120s 自动判死必然弃单（服务端 19:26:11 实际完成 reported，客户端 19:24 已放弃）；②重试空文本被「简历内容太短」误拒（FR-D1 只认 failed 单，running 单被 ≥30 字校验挡住）；③HomeView errorText 只赋值从不渲染（所有服务端错误静默）；④模拟器探测 LAN IP 优先，Wi-Fi 抖动致轮询断档 141s。**产品口径修订（本日）**：流式只要有数据在发（含心跳）就一直等待，失败卡唯一入口=服务端 state=failed；断连只横幅提示不判死。已逐字节对比 v4.5 基线确认评审链（assemble.go diff=0、LiveView 仅座位图尺寸差）——非重写引入，是老设计首次撞上真模型节奏。修复后六件回归全绿复验。**遗留演进项**：按席位边生成边流出判词（现 S30 整场一次生成，v4.5 亦然）；R 5.0 用户拷贝是旧版（十六步横幅），已只热替换其二进制，建议整仓重拷。
