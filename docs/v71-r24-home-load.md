# r24 首页加载 P0 修复报告（v7.1）

> 日期：2026-11-17 · 范围：iOS 首页加载/错误降级（不动后端、部署、邀请/付费/岗位数据逻辑）

## 1. 结论

- 首页不再等待 8 个请求全部完成：**核心区（status + history + profile）完成或 1.8s 到点即揭示首屏**；可选区（invite/paywall/plan/interview/review）完全异步。
- 可选请求失败/超时只产生本分区 `inlineError + 重试`，不清空页面、不拖累核心内容。
- 不再出现永久「正在准备首页…」：验收中核心请求故意挂起时，**App 内 1.8s 截止揭示**，页面显示分区错误；可选请求挂起时核心内容 **App 内 <2s** 出现。
- r22d 首页顺序保持不变：问候/状态条 → 当前简历 → 变体/方向 → 岗位卡 → 3 条岗位预览。
- `xcodebuild BUILD SUCCEEDED`；新增 `V71HomeLoadUITests` **4/4 通过**；故障注入截图与正常首页截图见 §7。

## 2. 根因

`HomeView.loadAll()` 旧实现：

```swift
async let s  = loadStatus()
async let h  = loadHistory()
async let p  = loadProfile()
async let r  = loadRecentReview()
async let e  = loadEntitlements()
async let c  = loadPlanConfig()
async let iv = loadInterview()
async let inv = app.loadInviteStatus()
_ = await (s, h, p, r, e, c, iv, inv)
...
hasLoaded = true
```

1. **整页被 8 个请求中最慢的一个绑架**：只有 `_ = await (...)` 全部返回才置 `hasLoaded=true`；任一端点挂住/慢，页面永久停在骨架。
2. **没有分区超时/错误**：`APIClient.request` 统一 30s；`loadEntitlements/loadPlanConfig/loadInterview` 失败被静默吞掉；`app.loadInviteStatus` 无返回值，首页无法知道邀请状态失败。
3. **可选请求与核心/岗位共用 URLSession 连接池**：`URLSession.shared` per-host 默认 6 连接。故障注入复现：可选端点挂起会占满连接池，导致后发的 `/api/jobs` 也被饿死（首轮验收中岗位预览显示「岗位推荐加载失败：请求超时」）。因此仅拆 `loadAll` 不够，必须把核心/可选/默认请求分池。
4. **历史失败被误判为空**：`history` 失败时 `currentVersion == nil`，旧 UI 会展示「开始评审/首场免费」，把加载失败伪装成「没有简历」，且可能展示不准确的额度文案。

## 3. 修改文件

| 文件 | 改动 |
|---|---|
| `ios/PivotPath/Features/Home/HomeView.swift` | 拆分 `loadAll` → `loadCore` / `startOptionalLoads`；2s 内首屏揭示；分区错误 + 重试；岗位预览 loading/失败态；onAppear 60s 防抖；加载代次防旧请求回写 |
| `ios/PivotPath/Core/APIClient.swift` | `request` 增加可选 `timeout`（默认 30s 不变）与 `RequestLane`（standard/core/optional 三连接池）；超时错误文案「请求超时（N 秒）」 |
| `ios/PivotPath/Core/AppState.swift` | `loadInviteStatus/loadPaywall` 返回 `APIResult` 并支持 timeout/lane；bootstrap 中这两个可选请求走 optional 池 + 8s 上限 |
| `ios/PivotPath/Features/Resume/V71API.swift` | `review/inviteStatus` 透传 timeout/lane |
| `ios/PivotPath/Features/Jobs/JobAPI.swift` | `list` 透传 timeout/lane（岗位预览走 core 池） |
| `ios/PivotPathUITests/V71HomeLoadUITests.swift` | 新增 4 条验收：可选挂起、核心挂起、正常路径、免费账号文案 |
| `qa/v71/home_fault_proxy.py` | 故障注入代理：透传真实/stub 服务，指定端点只接受连接不回包 |
| `qa/v71/home_stub_server.py` | 确定性首页 stub（真实测试服务出现 DB 连接池死锁后用于稳定复跑） |
| `qa/v71/package_r24.sh` | r24 打包 + 干净库/解压复验 |

未改：后端代码/接口、ACA、签名、App Store 配置、邀请/付费/岗位数据口径、首页视觉顺序。

## 4. 实现细节与超时值

| 预算 | 值 | 说明 |
|---|---|---|
| 核心区单请求 | **7s** | `/api/home/status`、`/api/resume/history`、`/api/resume/profile`；超时显示分区错误 |
| 首屏揭示截止 | **1.7s** | 留 ~0.3s 主线程调度余量，保证墙钟 ≤2s；到点立刻 `hasLoaded=true` |
| 可选区单请求 | **6s** | invite / paywall entitlements / paywall config / interview ×3 / review |
| 页面重新出现防抖 | **60s** | `onAppear` 首次只触发一次；从其它页回来 60s 内不重复 `loadAll` |
| 默认请求超时 | **30s（不变）** | 其它页面仍走原预算，只新增可选参数 |

关键行为：

- `loadCore()`：三个核心请求并发；另起 1.7s 定时器。核心完成 → 立即揭示；定时器先到 → 也立即揭示，缺失的 status/history 置「加载较慢 · 已先显示其余内容」+ inline 重试；晚到的成功响应会清掉对应错误。
- `startOptionalLoads()`：每个可选分区独立 `Task`，互不 await；`loadGeneration` 防止刷新后旧请求回写。
- 邀请状态：`loadInviteStatus` 失败只设 `inviteError`，**保留 AppState 中旧的 `inviteStatus`**；`inviteMode` 仍优先读 `/api/home/status`，不会因超时误判付费/邀请。
- 错误展示位置：邀请在问候区；会员权益、面试在状态条下；本周状态在状态条下；当前简历/最近评审在主 CTA 卡内；会员额度在变体/方向卡下；岗位预览在岗位卡内。全部使用既有 `inlineError` + 重试，不新增页面。
- 岗位预览：依赖 `currentVersion`，在首屏揭示后异步加载；若首屏先于 history 揭示，拿到简历后按真实 `resume_id` 补拉一次；加载中显示「正在匹配岗位…」，避免把未加载误显示为「还没有匹配岗位」。
- 请求分池（`APIClient.RequestLane`）：
  - `.standard`：其它全部页面，沿用 `URLSession.shared`（行为不变）；
  - `.core`：首页 status/history/profile + 岗位预览，独立 6 连接；
  - `.optional`：首页可选区 + bootstrap 的 paywall/invite，独立 12 连接。
  这样即使 7 个可选请求全部挂住，也不会占用核心/岗位连接。

## 5. 故障注入与验收

### 环境

- 模拟器：`PP-r24-home`（iPhone 17e / iOS 27.0，独立新建，避免其它 agent 的 App 状态串扰）
- 确定性服务：`qa/v71/home_stub_server.py` @ `127.0.0.1:18140`
- 可选区挂起代理：`qa/v71/home_fault_proxy.py` @ `127.0.0.1:18130`，挂起
  `/api/interview/quota|pack|sessions`、`/api/invite/status`、`/api/paywall/config|entitlements`
- 核心区挂起代理：@ `127.0.0.1:18131`，挂起 `/api/home/status`、`/api/resume/history`

### 执行

```bash
xcodebuild test -project ios/PivotPath.xcodeproj -scheme PivotPath -configuration Debug \
  -destination 'platform=iOS Simulator,id=2E724DF4-931A-4E45-B291-BA6EFB11220B' \
  -derivedDataPath /tmp/v71r24dd \
  -only-testing:PivotPathUITests/V71HomeLoadUITests CODE_SIGNING_ALLOWED=NO
```

### 结果（4/4 通过）

| 用例 | 断言 | 结果 |
|---|---|---|
| `testOptionalHangCoreContentWithin2sAndSectionErrors` | 可选请求全挂起时当前简历/岗位卡出现；岗位预览仍加载；邀请/面试显示超时错误 + 重试；核心内容保持 | 通过；App 内首屏 **1236ms**（≤2000） |
| `testCoreHangNoPermanentSkeletonAndSectionErrors` | status/history 挂起时骨架消失；显示两个「加载较慢」分区错误 + 重试；变体/岗位卡仍渲染 | 通过；App 内首屏 **1820ms**（≤2000） |
| `testNormalHomeDataAndOrderPreserved` | 当前简历/主简历/变体/方向/岗位卡/3 条预览/Standard chip/邀请模式文案；无分区错误 | 通过 |
| `testFreeAccountEmptyHomeCopyPreserved` | 免费账号：当前简历空态、主 CTA「开始评审 · 首场免费」、邀请制文案；无错误 | 通过 |

App 内部日志（`PP_HOME_REVEAL`，仅 Debug）：

```
2026-11-17 13:56:09  PP_HOME_REVEAL source=deadline elapsed_ms=1820 status=nil history=nil   # 核心区挂起
2026-11-17 13:56:33  PP_HOME_REVEAL source=core     elapsed_ms=244  status=ok  history=ok   # 免费账号
2026-11-17 13:56:51  PP_HOME_REVEAL source=core     elapsed_ms=1613 status=ok  history=ok   # 正常路径
2026-11-17 13:57:13  PP_HOME_REVEAL source=core     elapsed_ms=1236 status=ok  history=ok   # 可选区挂起
2026-11-17 13:58:12  PP_HOME_REVEAL source=deadline elapsed_ms=1768 status=nil history=nil   # 核心区挂起（手工截图）
```

说明：XCTest 的可访问性轮询本身有 ~1s 延迟，因此 UI 层看到的「错误出现耗时」约 3s；上表使用 App 内部从 `loadAll` 开始到 `hasLoaded=true` 的毫秒数作为 2s 验收依据（Debug-only：`PP_HOME_TIMING=1` 时把毫秒数拼进主卡 kicker 的 accessibilityIdentifier `home.main.reveal.<ms>`，并打 `NSLog`）。

### 真实服务诊断（不影响本修复）

验收过程中本机 onekey 测试服务（旧 r21/r23 二进制）在重复首页请求后出现 **database/sql 连接池耗尽**：

- `/api/health` 正常；`/api/auth/device` 永久挂起；
- SIGQUIT goroutine dump 显示大量 goroutine 卡在 `database/sql.(*DB).conn` / `account.Authenticate`（QueryRow），不是客户端问题；
- 任务边界不允许改后端，因此客户端验收改用确定性 stub；**客户端修复不依赖服务端是否健康**。建议后端单独排查连接/rows 泄漏。

## 6. 正常路径回归

- 正常首页（真实数据截图）：当前简历、变体/方向额度、岗位卡、3 条岗位预览、邀请制文案、Standard chip 均正常；无错误条。
- 免费账号：空态 CTA 与「首场免费」文案保持；邀请模式下不引导购买。
- 数据口径：未新增/编造数字；额度/价格/场次仍只来自服务端字段。`loadProfile` 失败仅姓名退化为「下午好」，不影响核心区。

## 7. 截图

- 正常首页（真实后端数据）：`docs/v71-home-load-normal.png`
- 可选请求挂起（核心内容 + 分区错误 + 重试）：`docs/v71-home-load-fault.png`
- 核心请求挂起（骨架已拆 + 分区错误）：`docs/v71-home-load-core-hang.png`

## 8. 构建、测试与打包

- `xcodebuild ... build`：**BUILD SUCCEEDED**
- `V71HomeLoadUITests`：**4 tests, 0 failures**
- 既有 `V71HomeUITests` 仍断言 r22d 之前的文案（「你的完整简历已就绪」「权益与额度」「方向探索」），本次未改这些旧用例；首页加载回归由新增 `V71HomeLoadUITests` 覆盖。
- `V71P0UITests` 针对评审流程且硬编码 18124 服务，本次未运行（与首页加载无直接关系）。

交付包：**`work/PivotPath-v7.1-core-20261117-r24.zip`**
sha256：**以同目录 `PivotPath-v7.1-core-20261117-r24.zip.sha256` 为准**（打包后生成，避免报告写入哈希导致自引用）

干净库/解压复验：schema **58** / 账号 **0** / api_key **0** / config **95** / prompt **55** / invite **0**；无 WAL/SHM、无 secret.key/admin-token、`unzip -t` 通过。

## 9. 剩余风险

1. **服务端 DB 连接池死锁**：本机 onekey 测试服务在重复请求后卡死（详见 §5）；客户端已独立验证，但后端仍需单独修。生产若发生同类挂起，客户端现在会分区降级，不会永久白屏。
2. **极端主线程卡顿**：1.7s 定时器 + ~0.3s 调度余量；如果主线程被长时间阻塞（>0.3s），墙钟可能略超 2s；但不会再出现永久骨架。
3. **核心区双失败**：status 与 paywall 同时失败时，会员 chip 可能暂时回落为 Free；statusError / entitlementError 均可见 + 可重试。未编造额度。
4. **岗位预览在核心挂起时**：首屏揭示时没有 `resume_id`，先按通用排序拉一次；history 恢复后会按真实简历补拉。失败只显示岗位分区错误，不影响简历/变体/方向。
5. **分池内存**：新增两个 ephemeral URLSession（core/optional），生命周期与 App 一致；无新增后台任务或常驻轮询。
6. `loadProfile` 失败仍是静默降级（只影响问候语姓名），未单独加错误条，避免为装饰性字段增加视觉噪音。

## 10. 复现命令

```bash
# 1) 正常 / 故障注入 stub
python3 qa/v71/home_stub_server.py --port 18140

# 2) 可选区挂起
python3 qa/v71/home_fault_proxy.py --port 18130 --upstream http://127.0.0.1:18140 \
  --hang /api/interview/quota --hang /api/interview/pack --hang /api/interview/sessions \
  --hang /api/invite/status --hang /api/paywall/config --hang /api/paywall/entitlements

# 3) 核心区挂起
python3 qa/v71/home_fault_proxy.py --port 18131 --upstream http://127.0.0.1:18140 \
  --hang /api/home/status --hang /api/resume/history

# 4) UI 验收
xcodebuild test -project ios/PivotPath.xcodeproj -scheme PivotPath -configuration Debug \
  -destination 'platform=iOS Simulator,name=PP-r24-home' \
  -derivedDataPath /tmp/v71r24dd \
  -only-testing:PivotPathUITests/V71HomeLoadUITests CODE_SIGNING_ALLOWED=NO

# 5) 打包
bash qa/v71/package_r24.sh 20261117-r24
```
