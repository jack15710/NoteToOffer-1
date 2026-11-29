# Growth OS / CIE 验收（A–E）

> 运行环境要求：**能访问 reddit.com 与 news.google.com**。
> 本开发沙箱实测 `curl https://www.reddit.com/...` 返回 000（出站被拦），所以**这里跑不出真实的 30 条**；
> 代码与页面已就绪，请在能上网的机器上按下面顺序录屏。

## A. 3 个推荐来源 → ≥30 条 → 5 簇
1. 打开 `http://<IP>:18080/admin` → 登录 → 「内容雷达」；
2. 首次进入无来源时，页面显示 3 个推荐来源与「全部添加并抓取」按钮；
3. 点它（或 `POST /api/admin/content/sources/bootstrap`）；
4. 预期：`saved ≥ 30`、页面出现 5 个 cluster（每簇带 why_now/来源数/risk/confidence）。

来源：
- `r/college`（Reddit 公开 hot.json）
- `r/cscareerquestions`（同上）
- Google News RSS（college internship）

> 若页面出现「还没有可用的热点簇」，点「立即抓取」并检查服务器日志里的来源错误。

## B. 内容工坊不含 demo
`GET /api/admin/growth/content` 默认 **排除 `demo_cv_*`**；只有 DEMO 区块用 `ListContentDemo`。
验收：生产列表里不应出现 `demo_cv_*`。

## C. Reddit 连接 / 测试 / 测试帖
1. `http://<IP>:18080/admin/growth/accounts`；
2. 填 mode=user_app、用户名、client_id、client_secret、refresh_token、默认 subreddit → 保存并测试连接；
3. 列表应显示 `u/<name>`、karma、账号年龄；
4. 下方「发测试帖」→ 提交 → 返回 **live URL**（可点开）；
5. 若无 app：mode=assisted 仍可保存；发帖失败自动生成 `reddit_test` assisted 待办。

## D. 批准 → 推 Workflow → publish job
1. 内容雷达 → 簇 → 「生成 5 个角度 →」→ 选角度（自动生成 Reddit/X 各 3 版）；
2. 候选页点「批准」→「推入工作流」；
3. 回到内容雷达页底部「发布任务」表：应看到 status=`scheduled`、平台、板块、计划时间；
4. 在 Reddit 账号已连接时，`POST /api/admin/growth/publish/run` 会真发并回填 live URL；失败转 assisted 并出现在任务中心。

## E. 录屏脚本（人工执行）
```
00:00  /admin 登录 → 首页
00:10  内容雷达（空态 + 3 个推荐来源）
00:25  点「全部添加并抓取」→ 30+ 条、5 簇
00:50  打开第 1 簇 → 5 个角度
01:10  选角度 → Reddit/X 各 3 版（summary/sources/novelty/risk）
01:40  第二次生成同候选 → 相似度 >0.90 被拒（页面显示 rejected）
02:00  批准 → 推入工作流
02:15  内容雷达底部「发布任务」表：scheduled
02:30  （已连接 Reddit）publish/run → live URL；未连接则 assisted 任务
```
录制工具：QuickTime（File → New Screen Recording）或 `screencapture -v out.mov`（需屏幕录制权限）。

## 仍缺的外部条件
- 出站网络（本沙箱被拦，无法在此生成真实 30 条与 live URL）；
- Reddit app 凭证（client_id/secret/refresh_token）；
- 录屏必须由你在联网机器上执行（我无法录制屏幕）。
