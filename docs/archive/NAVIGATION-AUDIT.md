# 导航与底部 5 Tab 走查（v5.0.4）

## 结论
- 根视图 `RootTabView` = 五 Tab（首页 / 简历 / 面试 / 随手记 / 我的），每个 Tab 根各自拥有一个 `NavigationStack`。
- **已修**：面试 Tab 根 `InterviewHomeV5View` 内部原来又套了一层 `NavigationStack` + `ScrollView`。
  嵌套栈导致：推入面试间后底部 Tab 消失、无系统返回键、键盘布局错乱（输入条停顶部/点空白不收起）。
  现已改为纯内容视图，只使用 `InterviewTabView` 的外层栈与滚动容器。
- 面试 Tab 外层 ScrollView 增加 `scrollDismissesKeyboard(.interactively)` + `ppDismissKeyboardOnTap()`（双保险）。
- 未发现任何 `.toolbar(.hidden, for: .tabBar)` / `fullScreenCover` 隐藏底部导航。

## 页面清单

| 页面 | 呈现方式 | 返回 | 底部 5 Tab | 备注 |
|---|---|---|---|---|
| 首页 / 简历 / 面试 / 随手记 / 我的 | Tab 根 | — | 常驻 | 各自 NavigationStack |
| 面试首页 | Tab 根内容 | — | 常驻 | 已移除嵌套栈/嵌套滚动 |
| 面试间 InterviewRoomView | push | 系统返回 | 常驻 | 修复后由外层栈 push |
| 面试报告 InterviewReportView | push | 系统返回 | 常驻 | |
| 简历评审 ReviewDrillView | push | 系统返回 | 常驻 | |
| 修复方向 ReviewDirectionView | push | 系统返回 | 常驻 | |
| 圆桌直播 RoundtableLiveView | push | 直播中隐藏返回，底部「先去逛逛」可退出 | 常驻 | 沉浸态例外；结束后可返回 |
| 报告/润色/1+1/版本详情 | push | 系统返回 | 常驻 | |
| 投递预演 ScreeningEntryView | sheet | 关闭 | 被 sheet 覆盖 | 模态流程，关闭回 Tab |
| 3 分钟快面 QuickFaceView | sheet | 关闭 | 被 sheet 覆盖 | 模态流程 |
| 付费墙 PaywallView | sheet | 关闭 | 被 sheet 覆盖 | 模态流程 |
| 版本全文 / 备考编辑 | sheet | 关闭 | 被 sheet 覆盖 | 模态流程 |

> 说明：sheet 是系统模态层，按 Apple 规范覆盖 Tab 栏；关闭即回原 Tab。若要求连模态流程也常驻 Tab 栏，需要把 sheet 全部改成栈内 push（改动面大，且会破坏「关闭」语义），本版未做。

## 真机复验清单
1. 面试 Tab → 选简历 → 开始面试：能返回；底部 5 Tab 在；切换 Tab 正常。
2. 面试首页点公司/岗位/JD 输入框：键盘在底部；点空白/下拉收起；「收起键盘」按钮可用。
3. 面试间/报告：返回按钮可见；底部 Tab 可见。
4. 圆桌直播：结束后返回；直播中「先去逛逛」可退出。
5. 各 sheet：关闭后回原 Tab，Tab 栏恢复。
