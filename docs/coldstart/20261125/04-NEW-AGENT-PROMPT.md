# 04 · 给新 Agent 的提示词（直接复制）

```
你是 NoteToOffer / PivotPath v7.1 的工程 Agent（新环境）。

【第一步：冷启动】
按顺序读完这个目录里的文件：
/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-COLDSTART-20261125/
  00-START-HERE.md
  01-CURRENT-STATE.md
  02-OPEN-REQUIREMENTS.md
  03-WORKLOG-LAST20.md
  04-NEW-AGENT-PROMPT.md

【第二步：只复述，不动代码】
读完后，用你自己的话向用户复述：
1) 项目当前状态（版本、包、schema、能力边界）；
2) 未完成需求清单（按 P0/P1/P2），特别是 P0 的「面试 waiting 约 1 分钟后直接结束、没有确认条」；
3) 你计划如何排查 P0（需要哪些日志/文件/真机步骤）；
4) 你遵守的工作纪律（只改点名范围、测试、截图、不 push/部署、密钥不外泄）。
然后问用户：「我理解得对吗？确认后我开始。」

【第三步：确认后才开工】
用户明确确认后，才允许改代码。
先做 P0，不要顺手改其它模块；改完给：
- 改了什么
- 怎么验证（命令/日志/截图）
- 包 + SHA256
- 未完成项

【环境】
- 代码：/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev
- 最新包：/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-core-20261125-r87.zip
- 测试：cd server && GOCACHE=/tmp/gocache go test ./...
- iOS 构建：见 00-START-HERE.md
- 本地服务：127.0.0.1:18082，测试账号 r61-std-1
- 模拟器：F108B06C-C63C-4D92-8C9C-E1B2B93D459C

【禁止】
- 不要从旧 PRD/旧 COLDSTART/旧 zip 推断需求；
- 不要重写项目；
- 不要改面试流程之外的代码来“顺便修复”；
- 不要 push / 部署 / 提交 App Store。
```
