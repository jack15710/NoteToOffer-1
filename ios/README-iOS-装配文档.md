# PivotPath iOS · M4 装配文档（SwiftUI 三目标）

> 本文是你在 Mac 上把 iOS 端跑起来的唯一入口。5 分钟读完后按顺序执行即可。

## 0. 前置

- MacBook（M 系）+ macOS 15+ + Xcode 16+（你的 Xcode 26.x 完全满足）
- 后端：一键包 `pivotpath/onekey`（`./run.sh` / `./check.sh`，215 断言；零基础请先读同目录《零基础iOS体验教程.md》）
- 无需 CocoaPods / SPM 外部依赖——全部系统框架（SwiftUI / AVFoundation / Speech / StoreKit）

## 1. 打开工程

```bash
cd pivotpath/ios
open PivotPath.xcodeproj
```

> v3.1：工程文件已重制（修复旧包 pbxproj 一处 `}` 笔误导致 Xcode 报“不是有效的属性列表”），并补齐 compatibilityVersion / 共享 scheme / Info.plist 例外规则。

工程使用 **Xcode 16 文件系统同步组**（objectVersion 70，兼容 Xcode 16.0 及以后所有版本）：`PivotPath/` 目录下的所有源码自动纳入编译，**新增 Swift 文件无需改 pbxproj**。

两个 target：

| Target | 平台 | 说明 |
|---|---|---|
| `PivotPath` | iOS / iPadOS（iPhone+iPad） | 主 target，模拟器直接跑 |
| `PivotPath-Mac` | macOS（Catalyst） | 同一份源码的 Mac 版 |

选择 `PivotPath` → iPhone 模拟器 → ⌘R。首次编译约 1-3 分钟（含索引），后续增量约 20 秒。

## 2. 连后端

1. 先起后端（推荐用 onekey 一键包；源码 make run 仅限二次开发者）：
   ```bash
   # 方式 A（推荐）：onekey 一键包
   cd pivotpath/onekey && ./run.sh        # 127.0.0.1:18080
   ./check.sh                            # 全动线自检（215 断言）

   # 方式 B：源码
   cd pivotpath/server && make run
   ```
2. App 登录页左下角点「服务器」→ 确认地址（默认已指向真机直连 `http://192.168.1.42:18080`，即 Mac 在家用 Wi-Fi 的固定 IP；Xcode 真机联调免改）→ 「保存并探测」应显示 `ok · v3.x`。
   - 模拟器场景启动门自动回退 `http://127.0.0.1:18080`；换了 Wi-Fi 网段时在「服务器」里改成 Mac 当前 IP 即可。
   - 后端用 onekey `./run.sh` 启动时默认已绑 `0.0.0.0`（真机可达）；源码方式需 `PIVOTPATH_ADDR=0.0.0.0:18080 make run`。
   - Info.plist 已带 `NSAllowsLocalNetworking`（本地 HTTP 开发例外；上架前删）+ `NSLocalNetworkUsageDescription`（v3.9.6：iOS 14+ 局域网权限弹窗文案——真机连 Mac 必需，缺失时连接被静默拦截）。

## 3. 屏幕清单（20 屏 → 20 个 Swift View：index-4.html + v3.9.6 启动门/资产工坊/绑邮箱）

| Tab | 文件 | 屏（index-4 编号） |
|---|---|---|
| — | `PivotPathApp.swift` 启动门 | BootSplash → 地址探测/设备号直连 → RootTabView；离线卡 OfflineGate；老服务器兜底 AuthView（v3.9.6 注册后置） |
| — | `PivotPathApp.swift` AuthView | 登录/注册（仅兜底与「我的」切换账号 sheet 用） |
| 今日 | `TodayView.swift` | 今日主屏（摸题+入口卡） |
| 今日 | `DrillDetailView.swift` | 摸题答题（自评→讲评→闭环） |
| 简历 | `ResumeHubView.swift` | 简历本体（双评分/交付物/武器库入口） |
| 简历 | `AssetStudioView.swift` | **v3.9.6 资产工坊**：九槽位九宫格 → 动态表单 → 运行 → 通用 JSON 树 + 历史（POST /api/assets/run） |
| 简历 | `PasteResumeView.swift` | 模式选择+粘贴（深挖入口） |
| 简历 | `DigAnimationView.swift` | 深挖动画（阶段推进） |
| 简历 | `DirectionReportView.swift` | 方向报告（位置/5 方向/差距/低估） |
| 简历 | `ResumeFullView.swift` | 两版简历 A/B（门控+导出） |
| 简历 | `JDDecodeView.swift` | JD 三层解码 + 押题清单 |
| 方向 | `PathsView.swift` | 方向档案室 |
| 成长 | `GrowthView.swift` | 位置爬坡 + 差距热力 + 重验 |
| 面试舱 | `InterviewHomeView.swift` | 开局面板（场景/人格/面试官/场次） |
| 面试舱 | `InterviewRoomView.swift` | 面试间（数字人+念题+双轨作答） |
| 面试舱 | `InterviewReportView.swift` | 本场报告（免费投影/pro 全量） |
| 我的 | `MeView.swift` | 我的（权益/订阅/设置/**本机账户徽标/绑邮箱升级/切换账号**） |
| 我的 | `PaywallView.swift` | 付费墙（五档定价+founding 锚） |
| — | `ServerSettingsSheet`（PivotPathApp.swift 内） | 服务器设置 |

数字人（`InterviewKit/`，8 文件）：

| 文件 | 职责 |
|---|---|
| `VisemeAvatarView.swift` | A7 头像：`Resources/PortraitPack/` 底图 + 7 张嘴部关键帧整图换帧 + 呼吸微动效 |
| `TTSTriplePlayer.swift` | wav 主时钟（AVAudioPlayer）+ tl 时间轴 30fps 换帧；停顿走 idle 循环 |
| `SpeechRecognizer.swift` | **版本路由器（v3.9.5）**：iOS 26 优先装配 AnalyzerASR 端侧大模型轨，装不上回落 SFSpeechRecognizer 分段长答；识别不可用（模拟器）标记 `unavailable` 并降级打字补答 |
| `AnalyzerASR.swift` | **v3.9.5 新增**：iOS 26 `SpeechAnalyzer`/`SpeechTranscriber` 纯端侧识别轨（三重探测：isAvailable / supportedLocale / installedLocales，装不上静默回落旧轨） |
| `AnswerRecorder.swift` | v3.9 云轨作答录音（工作流 iv_asr 节点选云端条目时 multipart 上传 `/answer-audio`） |
| `VADKit.swift` | coldstart CaptureKit（audio.js beta3.4-3.7）的 iOS 端侧移植（两轮 2500ms 静音判停） |
| `FillerVoice.swift` | 填充音端侧合成（零成本轨） |
| `QuestionVoice.swift` | v3.9 端侧出题语音（工作流 iv_tts 节点选「端侧」条目时的 App 本地轨道） |
| `FlowEngine.swift` | coldstart 对话流引擎（flow.js beta3.0-3.8）的 iOS 端侧移植 |

## 4. 端点对照（App ↔ 后端）

```
POST /api/auth/register|login|refresh|logout   APIClient（错误文案全量透传，v3.9.6）
POST /api/auth/device                          APIClient.deviceLogin（v3.9.6 设备号直连·首启免注册）
POST /api/auth/bind                            APIClient.bindEmail（v3.9.6 本机账户绑邮箱升级）
GET  /api/me · /api/auth/me                    AppState.reloadAccount（is_device 标志）
GET  /api/config/public                        （ETag 缓存；M5 接文案下发）
GET  /api/paywall/config|entitlements          PaywallView / MeView
POST /api/purchase/mock                        PaywallView.buy()
POST /api/deepdig/start|export                 PasteResumeView / ResumeFullView
GET  /api/deepdig/report                       AppState.loadLatestDig
GET  /api/today · POST /api/today/answer|got-it|next    TodayView / DrillDetailView
GET  /api/growth/gaps|curve · POST /api/growth/reverify GrowthView
GET  /api/interview/catalog                    InterviewHomeView
POST /api/interview/sessions                   InterviewHomeView.start()
GET  /api/interview/sessions[/{sid}]           历史/详情
POST /api/interview/sessions/{sid}/answer|finish  InterviewRoomView
GET  /api/interview/sessions/{sid}/report      InterviewReportView
GET  /api/interview/audio/{key}.wav|.vis|.tl   TTSTriplePlayer（裸文件，不走信封）
GET  /api/assets/slots                        AssetStudioView（九槽位目录·表单下发）
POST /api/assets/run                          AssetStudioView.run()（九件武器）
GET  /api/assets/runs/{slot}                   AssetStudioView 历史回看
```

## 5. StoreKit 2 接线位（上架前）

`PaywallView.buy()` 内有注释标记的接线位：

```swift
// 上架前：把 mockBuy 换成
let products = try await Product.products(for: [sku])
let result = try await products[0].purchase()
// case .success(let verification):
//   服务端 POST /api/purchase/verify（契约已留）校验 transaction.jwsRepresentation
```

后端 `commerce` 模块的 `verify` 端点与收据校验在 M5/IAP 任务补齐；mock 渠道当前走通全部权益动线。

## 6. 如果编译报错（沙箱无法预编译的诚实提示）

代码在 Linux 沙箱手写、未经 Swift 编译器验证。可能存在极少量笔误（属性名/参数标签）。修复原则：

1. **报错在 Models.swift** → 对照后端信封字段（`server/scripts/walkthrough-*.sh` 里有每个端点的真实响应样例）。
2. **报错在 View** → 多半是 `PP.font` 参数（`Font.Weight`）或类型推断；按 Xcode Fix-It 处理即可。
3. **PBXProject 打不开（不是有效的属性列表）** → 已在 v3.1 修复；若仍出现，确认打开的是本包 `ios/PivotPath.xcodeproj` 而非旧目录残留。
4. 修完把 diff 发回来，我把修正固化进仓库。

## 7. 已知边界（M4 范围声明）

- **vis 通道**：App 用 tl 时间轴驱动口型（帧+权重双通道取帧）；`.vis` 音素通道是 web 端兼容产物，iOS 备用。
- **VAD**：录音静音判停由 `SpeechRecognizer` 的 SFSpeech 段级机制承接（分段 final 即判停）；完整两轮 2500ms×2 自研 VAD 在 M5 联调时按 catalog 下发的常量对齐（常量已在 `/api/interview/catalog.vad`）。
- **管理台**：走 Web（后端 admin API + 令牌），不进 App。
