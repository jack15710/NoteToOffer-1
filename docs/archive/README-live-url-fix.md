# PivotPath v5.0.1 直播卡死修复包（AI 关键词处永久等待）

- 现象：首页输入简历 → 开始评审 → 能看到「评审已书写 N 字」→ 到「AI 初筛 · 关键词扫描」后一直卡住，直播画面不再推进。
- 结论：**不是模型慢，也不是服务端没生成完**——是 iOS 客户端的直播轮询 URL 把 `?` 编码进了路径，服务端每 1 秒都返回 404，客户端永远收不到直播事件。

---

## 一、证据（来自你机器上的 `onekey/data/server.log`）

你的日志里共 **90 次** 这样的请求，全部 404，且没有任何一次成功的直播请求：

```
GET /api/deepdig/roundtable%3Fcursor=21 → 404 0s acct=
GET /api/deepdig/roundtable%3Fcursor=21 → 404 0s acct=
...
```

正常应是：

```
GET /api/deepdig/roundtable?cursor=21 → 200
```

同一份日志里 `GET /api/deepdig/state → 200` 一直正常，所以「评审已书写 N 字」还在涨；但直播事件流一次都没拿到，UI 就停在 AI 初筛那一格。

根因代码（旧客户端）：

```swift
// APIClient.request
URLRequest(url: baseURL.appendingPathComponent(path))
// path = "/api/deepdig/roundtable?cursor=21"
// appendingPathComponent 会把 ? 编码成 %3F → 路径变成
// /api/deepdig/roundtable%3Fcursor=21 → ServeMux 404
```

同一个 bug 还会打挂所有带 query 的接口：`/api/me/actions?limit=10`、`/api/timeline?limit=7`、`/api/deepdig/screening?screening_id=` 等（你的日志里 `timeline%3Flimit=7 → 404` 也是它）。

---

## 二、两层修复（都已在本包中）

### 修复 A：iOS 客户端（根治，需重新编译安装）

文件：`ios/PivotPath/Core/APIClient.swift`

- 新增 `requestURL(_:)`：`?` 显式拆成 path + query，query 逐项用 `URLQueryItem` 编码；
- 不再直接给 `percentEncodedQuery` 赋原串——遇到中文/空格会 **FatalError**（原实现 `comps.url ?? fallback` 根本走不到 fallback）；
- 保留 baseURL 的 path/user/password，支持反向代理子路径；
- 任何异常退回 `appendingPathComponent` 且仅在 DEBUG 打日志，至少不崩。

文件：`ios/PivotPath/Features/Resume/RoundtableLiveView.swift`

- 增加安全网：直播端点连续失败 ≥5 次且 `state` 已 `reported` → 直接进报告页，不再永久停在 AI 关键词；
- 正常路径不受影响。

**重新编译安装（重要：手机上现在跑的是旧包，只改代码不重装不会生效）**

```bash
# 1. 用本包 fixed/ 下两个文件覆盖你工程里的同名文件
#    ios/PivotPath/Core/APIClient.swift
#    ios/PivotPath/Features/Resume/RoundtableLiveView.swift

# 2. Xcode 打开 PivotPath.xcodeproj
#    Product → Clean Build Folder（⇧⌘K）→ ⌘B
#    手机上先删除旧 App，再 ⌘R 安装（避免旧二进制残留）
```

### 修复 B：服务端兼容垫片（不重装 App 也能救旧包）

文件：`server/internal/httpapi/router.go`

在 `withBase` 入口把「被错误编码进 path 的 `?query`」还原：

```go
if r.URL.RawQuery == "" {
    if p, q, ok := strings.Cut(r.URL.Path, "?"); ok && q != "" {
        r.URL.Path = p
        r.URL.RawQuery = q
        r.URL.RawPath = ""
        r.RequestURI = p + "?" + q
    }
}
```

- 旧版 App 继续发 `roundtable%3Fcursor=21` 也能命中正确路由；
- 新 App/正常请求完全不受影响（RawQuery 非空时跳过）；
- 垫片只救未升级安装包，建议下个版本删除。

**替换二进制（立即生效，不用重装 App）**

```bash
cd onekey
./stop.sh
cp /path/to/本包/bin/pivotpath-server-darwin-arm64 ./pivotpath-server-darwin-arm64
chmod +x ./pivotpath-server-darwin-arm64
./run.sh
```

> 服务端二进制为 macOS arm64（Apple Silicon）构建；Intel Mac 请在 `server/` 下 `GOARCH=amd64 GOOS=darwin go build -o ../onekey/pivotpath-server-darwin-amd64 ./cmd/pivotpath/`。

---

## 三、验证（本机已实测）

1. **旧编码 URL（模拟旧 App）**：

```bash
curl -s "http://127.0.0.1:18882/api/deepdig/roundtable%3Fcursor=21" -H "X-Device-ID: test"
# 修复前：404 page not found（纯文本）
# 修复后：{"error_code":"NOT_FOUND","message":"还没有深挖记录","ok":false}
#         —— 路由已命中、鉴权已执行；有 dig 时返回 200 + events
```

2. **新 App 真实请求**：用修复后的 iOS 包在模拟器启动，服务端日志确认：

```
GET /api/me/actions?limit=10 → 200
GET /api/deepdig/roundtable?cursor=0 → 409 ROUNDTABLE_NOT_READY（S11 未完成，正常等待）
GET /api/deepdig/roundtable?cursor=0 → 200（S30 开始后正常出事件）
```

且日志中不再出现 `%3F`。

3. **编译验证**：

```
xcodebuild ... BUILD SUCCEEDED（Xcode 27.2 / iOS Simulator SDK）
go build ./cmd/pivotpath  BUILD OK
```

---

## 四、别再被「AI 关键词」吓到：正常的真实模型节奏

- S11（简历体检）真实模型约 1-3 分钟；S30（圆桌 9k 字 JSON）约 3-8 分钟；S12 约 1 分钟。
- 等待页在 S30 期间会停在「AI 初筛 · 关键词扫描」较久（S30 是一次性生成，按字符占比映射五个角色阶段），**只要 `/api/deepdig/state` 的 `chars_out` 还在涨、直播轮询返回 200，就不是卡死**。
- 修复后若仍超过 10 分钟无变化，看 `onekey/data/server.log` 的 `[llm]`/`[roundtable]` 段：
  - `ROUNDTABLE_NOT_READY` = S11 未完成（正常）；
  - `ROUNDTABLE_FAILED` / `S30 ... 校验` = 模型输出没过校验，客户端会进失败卡，可重试；
  - 不再出现 `%3F` 404。

---

## 五、本次实测记录（真实智谱 Key）

- 环境：v5.0.0-dev 服务端 + macOS arm64，真实 key 仅注入进程环境变量。
- 时间线（服务端日志/监控）：
  - S11 简历体检：约 0-180s（真模型长 JSON，期间 `chars_out` 从 932 涨到 37k+）；
  - 150s 左右 S30 开始（`roundtable_started_at` 出现），阶段从 `rt_ai_screen` 逐角色推进到 `rt_executive`；
  - 192s `s30_done=True`、`cursor_max=32`；
  - 225s `state=reported`。
- 旧编码 URL（模拟你手机上的旧包）：
  - 修复前：`GET /api/deepdig/roundtable%3Fcursor=21 → 404`（你的日志 90 次）；
  - 修复后：`GET /api/deepdig/roundtable%3Fcursor=21 → 200`，`events=15/17/21`，`finished=True`。
- 修复后 iOS 包在模拟器启动的真实请求：
  - `GET /api/me/actions?limit=10 → 200`（旧包这里是 `me/actions%3Flimit=10 → 404`）；
  - `GET /api/deepdig/roundtable?cursor=0 → 409 ROUNDTABLE_NOT_READY`（S11 未完成，正常）；
  - S30 开始后 `GET /api/deepdig/roundtable?cursor=0 → 200`；
  - 日志中不再出现 `%3F`。
- 构建：`xcodebuild ... BUILD SUCCEEDED`；`go test ./internal/httpapi/` 通过（新增旧客户端 query 垫片单测）。

## 六、文件清单

| 路径 | 说明 |
|---|---|
| `fixed/Core/APIClient.swift` | 修复后的完整文件（直接覆盖） |
| `fixed/Features/Resume/RoundtableLiveView.swift` | 修复后的完整文件（直接覆盖） |
| `fixed/server/internal/httpapi/router.go` | 服务端兼容垫片（完整文件） |
| `patches/*.patch` | 相对原包的 unified diff |
| `bin/pivotpath-server-darwin-arm64` | 含垫片的服务端二进制（Apple Silicon） |
| `apply-hotfix.sh` | 一键覆盖到你的工程根目录 |
| `verify-server.sh` | 验证服务端垫片是否生效（无需 key） |
| `README-live-url-fix.md` | 本文件 |

密钥纪律：本包不包含任何 API key；测试 key 仅注入服务端进程环境变量，未写入文件/日志/报告。
