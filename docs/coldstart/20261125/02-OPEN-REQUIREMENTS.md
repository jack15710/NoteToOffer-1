# 02 · 未完成需求（按优先级）

## P0 · 面试 waiting 计时异常（用户最新反馈，未修）

**现象**：题目 TTS 完整播完后，用户说完话不进入 answering 的 6 秒静音提交；约 1 分钟后**直接结束面试**，没有出现三选一确认条。

**怀疑**：
1. waiting 计时在后台跑满 35s → `endFromWait`，但确认条（25s）没渲染出来；
2. 用户说话时 VAD `onVoiceActivity` 没有触发 `beginAnswering`（阈值/麦克风/状态问题）；
3. 结束后 LLM 出报告耗时，让整体看起来像 1 分钟。

**排查入口**：
- 日志：`PP_R84_PHASE` / `PP_R84_VOICE` / `PP_R84_ANSWERING` / `PP_R84_SUBMIT`
- `FlowEngine.waitingTick / showConfirm / endFromWait`、`VADKit.onVoiceActivity`
- `InterviewRoomView.onWaitState` 与 `waitConfirmBar` 渲染条件

**要求**：先拿真机日志复现，再改；改完必须真机验证 15s 提醒、25s 确认条、6s 提交。

## P1 · 推送通知（APNs）

- 目前只存 `push_enabled` + `new_count`，没有真实系统推送；
- 需要：设备 token 注册、APNs Key、每日新岗位匹配、发送服务；约 1 天。

## P1 · 岗位数据源

- 只接 Greenhouse + Lever（Ashby 未接）；
- 生产全量清单 490 家需要运营在「岗位源 → 生产种子清单」加载；
- 白名单后台增删入口未做（服务方法已有）。

## P2 · 首页

- 「Jobs for you」已嵌第一张方向卡；混合推荐的上游仍是全库最新（按方向标签+美国过滤），
  仍需观察质量；
- SE 小屏内容需滚动（预期内，未做“完全铺满”）。

## P2 · 其它

- 视觉简历模板可继续打磨（目前 20 个）；
- 面试报告可加“逐题得分理由”的更多可视化；
- 行业动态未做独立页面（已从首页移除）。

## 明确不做

- 不做视频面试、实时评分、自动代投、付费墙（继续邀请码）。
