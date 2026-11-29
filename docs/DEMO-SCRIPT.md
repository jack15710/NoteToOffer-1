# 10 分钟 Demo 脚本（Student Edition M0 + Growth OS + Admin 2.0）

> 目标：让评审/校方在 10 分钟内看到「学生记录 → 方向 → 路径 → 简历 → 学校聚合 → 运营闭环」。
> 环境：`/tmp/pp6 -config onekey/config -data /tmp/pp-demo -addr 127.0.0.1:18080`（首次启动自动种 demo tenant）。
> Demo 学校：`Cascadia State University (Demo)`（`demo_school`，203 名假学生 / 9 条路径 / 6 个活动，全部标 DEMO）。
> Console token：`demo-school-admin-token`；Admin token：`data/admin-token.txt`。

## 0. 开场（30 秒）
「一个 App，两种模式：学生和职场人共用账户和同一条 Career Record。学校只能看到聚合，看不到学生的随记原文。」

## 1. 学生入口 / onboarding（90 秒）
1. iOS 首启 → 两卡「我是学生 / 我是职场人」→ 选学生；
2. 4 步 onboarding：学校选 Demo（或「暂时没有学校」）→ Information Systems / BS / 2027 → 国际学生关、目标方向选「不知道」→ 隐私说明；
3. 落到学生 Home：主 CTA 只有「找方向」（无方向 → 不改简历）。

## 2. 方向页（90 秒）
1. 4 张方向卡 + 专业预设条「Information Systems 常见方向：Data Analytics / IT Consulting / Product Ops / BA」；
2. 有本校数据时显示「本校近 2023-2026 年 37 人中 32% 走 Data Analytics（样本 37）」并带 **DEMO** 标；
3. 切到 Biology（种子仅 3 人）→ 显示「样本不足，先看专业常见方向」，**页面无任何本校百分比**；
4. 选 Data Analytics → 主方向保存。

## 3. 路径（60 秒）
1. 学期路径：大二课程/社团 → 大三实习；每条 action/evidence/deadline 只到学期窗口（不编日期）；
2. 学校本地节点（Fall Career Fair）用不同样式；
3. 点「加入我的计划」。

## 4. Brag + 活动教练（90 秒）
1. 记一条：「48h 数据分析比赛，3 人队，我负责 SQL，排名前 10」（10 秒）；
2. 活动教练：「这个比赛值得去吗？」→ verdict/reason/evidence checklist/bullet（标「待核实」）；
3. 强调：学校 Console 永远拿不到这条原文。

## 5. 学生简历（90 秒）
1. 教育前置；GPA cumulative 3.4 / major 3.7 → 提示「<3.5 建议突出 major GPA，但不自动隐藏」；
2. 课程建议：默认 6 门、4–8 范围、**应用前必须确认**（不覆盖手写课程）；
3. Activities & Leadership 新增一条；
4. 导出 PDF（iOS 本地渲染、ATS 文本层）；服务端只扣额度。

## 6. Career Record 与分享（60 秒）
1. 时间线：brag / 方向 / 简历 / 计划；
2. 导出 JSON/Markdown（可带走）；
3. 分享卡：只有方向/数量/连续天数，**不含原文**；referral code 双方 +3 次 AI。

## 7. 学校 Console（90 秒，浏览器）
1. `/school/login` 用 demo token 登录；
2. Overview：激活 184 / 周活 / brag 347 / 简历完成率 / 面试完成率 / 风险学生；
3. Students：匿名 ID + major + 活跃度 + flag，**无姓名/邮箱/原文**；
4. Reports：一页 PDF（英文，给院长）+ CSV（聚合）+ 指标口径；
5. 演示跨校 URL → 403 `TENANT_DENIED`。

## 8. Admin 2.0 配置中心（60 秒）
1. `/admin/os/config`：17 个核心参数，每个带影响说明/成本公式/风险/负责人/回滚说明；
2. 新建发布单：`free.ai_actions_per_month 5 → 3` → 自动影响模拟（成本变化）；
3. 批准 → 灰度 10% → 发布 → 学生端额度立刻变 3（热下发，不重启）；
4. 回滚 → 恢复 5；审计留痕。

## 9. Growth OS 与人工待办（60 秒）
1. `/admin/os/growth`：联系人/内容/待办概览；
2. 生成 3 版内容（X/Reddit/Email）→ 审批 → Reddit 走 assisted（生成人工任务，不自动登录）；
3. `/admin/os/tasks`：复制素材 → 打开平台 → 回填 live URL → 完成；跳过必须填原因；
4. 强调红线：不自动登录、不自动 DM、不买名单、不伪造案例。

## 10. 收尾（30 秒）
「证据归学生、聚合归学校、动作归人工待办；所有价格/额度/开关都在配置中心，可灰度可回滚。」
