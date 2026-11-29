# PivotPath v5.2.0 beta 完整包 · 开包即用

> Build ID：v5.2.0 beta-20261109-1355。解压后的文件夹名与本压缩包文件名相同：`pivotpath-v5.2.0 beta-20261109-1355-full`。本包是 W9 + W10 第一刀，不是 9 卡全绿终版；缺口见 `V5.1-IMPLEMENTATION-STATUS.md`。本包 = 你原来的 v5 开发包 **同一目录结构** + 三处客户端崩溃/卡死修复 + 服务端兼容垫片 + 三平台二进制 + 启动脚本。
> 解压后直接覆盖原目录即可；`onekey/data` 未包含在包内，你的账号/数据不会被覆盖。

## 一、修复了什么

**症状**：首页输入简历 → 开始评审 → 显示「评审已书写 N 字」→ 到「AI 初筛 · 关键词扫描」后一直卡住。

**根因**：旧 iOS 把直播 query 的 `?` 编码成 `%3F`：
`/api/deepdig/roundtable%3Fcursor=21` → 服务端 404。
`/api/deepdig/state` 仍 200，所以字数还在涨；直播事件一次都收不到，UI 永远停在 AI 席位。

**修复**：
1. `ios/PivotPath/Core/APIClient.swift`：query 走 `URLComponents + URLQueryItem`，所有带参接口（roundtable/cursor、me/actions、timeline、screening）一次修好；中文参数不再 FatalError。
2. `ios/PivotPath/Features/Resume/RoundtableLiveView.swift`：直播连续失败且 `state=reported` 时兜底进报告页，不再永久冻结。
3. `server/internal/httpapi/router.go`：旧客户端 `%3F` query 兼容垫片（**不重装手机 App 也能恢复直播**），附 Go 单测。
4. `ios/PivotPath/Features/Resume/RoundtableKit.swift`：修复 `RTTypewriter` 数组越界崩溃——
   原 `Array(text)[min(shown, count)]` 在打到最后一位 `shown==count` 时必然 `fatalError`，
   AI 初筛发言到句尾就崩、界面停在「命」；改为 `text.prefix(shown)`（天然 clamp）。
5. `ios/PivotPath/Features/Resume/ReviewDrillView.swift`：修复进入「评审团 · 修复」后
   「修改建议正在细化……」永久转圈——`baseResumeText()` 用 `DispatchSemaphore` 在 MainActor
   上同步等待一个 `@MainActor Task`，主线程自锁，后续 session/轮询永不执行；改为 async/await。
6. 面试 Tab：移除 `InterviewHomeV5View` 内层嵌套 NavigationStack/ScrollView（修复推入面试间后底 Tab 消失、无返回、键盘错位）；面试 Tab 加「滚动/点空白收键盘」。
7. 数据模型：`resume_history.position` 岗位快照（迁移 #31）+ 全部写入路径落 position；修复 `direction_cards.deep_dig_id` 列名误用；`/api/resume/history` 返回 position；面试创建以简历岗位强制覆盖用户输入、`resume_id = resume_version_id` 落库。
8. S35 跨模块幻觉：提示词红线 + 服务端过滤「随手记/随记/笔记/备忘录/记录本」，存量报告读取时同样过滤。
9. 3 分钟快面接入数字人：不再使用自绘 TextEditor 文本答题框；创建 quick 场次后推入 `InterviewRoomView`（`VisemeAvatarView` 数字人 + 语音状态机）；快面改为面试 Tab 栈内 push（底部 5 Tab 保留）；选中简历时用其岗位方向预填目标岗位。
10. 随手记 ASR 增长式记录：分段识别不再覆盖前半段；再次点麦克风=继续补充；字数可见；时间线搜索。产品评审见 `CAPTURE-PRODUCT-REVIEW.md`。
11. 服务端三平台二进制预编译进 `onekey/`（darwin-arm64 / darwin-amd64 / linux-amd64）。

## 二、直接运行（服务端）

1. 解压覆盖原目录（保留原 `onekey/data`）。
2. 双击根目录 **`启动.command`**（或终端 `cd onekey && ./run.sh`）。
3. 浏览器打开管理台：`http://127.0.0.1:18080/admin`
   - admin token 在 `onekey/data/admin-token.txt`；
   - 「模型库 → GLM-5.3 → 编辑 → 接入」填你的智谱 Key（本包 `onekey/config` 已保留你上次后台配置的内容，通常无需重填）；
   - 「工作流」默认 LLM 已指向 `zhipu-glm-5-3`；如需换模型在后台绑定。
4. 手机 App 与 Mac 同一 Wi-Fi；App「我的 → 后端服务器」填 `http://<Mac局域网IP>:18080`（或你原来的固定地址）。

停止：双击 **`停止.command`**。

## 三、iOS 端

- 本包已包含修复后的完整 Xcode 工程。**要彻底修好手机端，需要重新编译安装**：
  1. Xcode 打开 `ios/PivotPath.xcodeproj`；
  2. `Product → Clean Build Folder`（⇧⌘K）→ `⌘B`；
  3. 手机上先删除旧 App，再 `⌘R` 安装。
- 如果暂时不重装 App：只启动本包服务端，旧 App 也能恢复直播（服务端兼容垫片生效）。

## 四、验证

```bash
# 1) 健康
curl -s http://127.0.0.1:18080/api/health

# 2) 旧客户端编码 URL 应返回 API JSON（不是纯 404 页面）
curl -s "http://127.0.0.1:18080/api/deepdig/roundtable%3Fcursor=21" -H "X-Device-ID: test"

# 3) 服务端日志里不应再出现 %3F；应看到
#    GET /api/deepdig/roundtable?cursor=21 → 200
tail -f onekey/data/server.log
```

## 五、真实 key 实测（修复版）

- S11 约 3 分钟、S30 约 45 秒；S30 落库 25 条意见 / 32 个事件；
- 旧编码 URL：修复前 404，修复后 **200 + events**，`finished=true`；
- 修复后 iOS 包在模拟器启动：`GET /api/me/actions?limit=10 → 200`、`GET /api/deepdig/roundtable?cursor=0 → 200`，日志无 `%3F`；
- 实机 Xcode 栈 `RTTypewriter.body.getter → Array.subscript.getter` 已定位为打字机最后一位越界，本包已修；
- 进入修复页的服务端日志只出现 1 次 `/api/review/report/...`、随后 50s 无轮询 → 定位为客户端 `baseResumeText` 主线程自锁，本包已改 async；`review_reports.stage2_status=ready`，修复后可直接渲染意见卡。
- 整单 225 秒 `reported`。

## 六、注意

- 本包 `onekey/config/server.json` 保留了你此前通过后台「模型库」配置的内容（含你的 Key）；**外发前请清空 Key**。
- 本包未包含 `onekey/data`（账号/历史报告在你原目录里保留）。
- 若仍卡：先 `grep "%3F" onekey/data/server.log`；有 → 服务端未换成包内二进制或未重启；无 → 看 `[llm]`/`[roundtable]` 是否 S30 校验失败。
