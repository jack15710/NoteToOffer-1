# PivotPath v4.4.1（线上修复小刀）交付说明

- **日期**：2026-11-05 · **性质**：MASTER-42 任务书 D0（11-13 单独提审；不改名/不动数据库/不动权限文案/不动五 Tab 结构）
- **验收**：qa_v441_local.py 23/23 · qa_v420_local.py 239/239（含 148 旧断言回归——Tab 更名按 v4.2 先例做值适配+异议登记）· go test ./... 全绿（新增心跳合成契约单测 ×2）

## D0-1 Bug1：Seq:0 防冻心跳透传（直播页卡死根治）

- **根因**：S30 生成期服务端每 3s 合成 Seq:0 心跳（assemble.go:76），客户端 `guard ev.seq > cursor`（RTLiveView:432）直接丢弃 → 生成期 90-180s 全程死页「五位评审正在入座…」。
- **修复**：循环体首插 `if ev.seq == 0 { events.append(ev); continue }`——心跳透传渲染（heartbeatText 过滤消费），cursor 不消费心跳 seq（持久化零污染），rt_seat_speaking 埋点仅在 seq>0 路径（防生成期刷屏），座位轮转由 box.seats 承担。
- **加固**：注释防线「禁止任何直接 ForEach(events)」（RTEvent.id=seq 心跳共享 id=0）；新增 swift_typecheck.py 自动盯防该模式。
- **效果**：生成期显示「评议仍在进行——X 正在形成意见」轮转 + 座位灯轮转。

## D0-2 Bug2：生命周期三件套（三态锁屏冻结根治）

新建 `InterviewKit/AudioLifecycle.swift` App 级协调器 + 四个引擎件挂起/恢复 API + 面试舱接线：

| 件 | 实现 |
|---|---|
| ① scenePhase 协调器 | RootTabView `.onChange(of: scenePhase)` → AudioLifecycle 单例 → active 广播 resume（与 UIBackgroundModes:audio 相容：后台不停播，合法锁屏听题） |
| ② interruption 通知 | .began → 挂起（TTS 暂停保位 + ASR 段挂起）；.ended+.shouldResume → 恢复 |
| ③ mediaServicesWereReset | 引擎全重建兜底；TTS 按「播完」收口（onDone 语义）——状态机永不冻结 |
| 相位分型恢复 | aiSpeaking → TTS 续播；waiting/speaking/reviveListening → ASR 重启续听（已积累 transcript 不丢） |
| ensureMic 自愈 | VADKit 新增：engine 已死先洗后重建 tap（generation 门牌防僵尸回调） |

真机三态验证（TTS 播报中/答题录音中/静默判停窗锁屏）按 MASTER R8 预案：CP0 真机复现；不可复现则三件套照上（本交付即此口径）+ 12 月内测盯「解锁后无响应」。

## D0-3 文案与清理小刀

- 「深挖」用户面泄漏全量清零（9 文件 15 处 → 「圆桌评审」口径；MASTER 点名 2 处 + 口径红线全树清扫）。
- MeView footer：「PivotPath v3 · 单一用户 · 数据统一 · 前后端分离」→「PivotPath · 你说，我们记」。
- Tab 枚举 growth→start + 显示名「成长」→「开始」（编译器强制查全 5 触发点；不出迁移浮层，更名自解释）。
- 灰按钮/占位清查：无残留（「投递预演暂未开放」为灰度 404 态合法文案）。

## D0-4 提审物料（代码侧就绪；ASC/证书为用户侧操作）

- `APIClient.swift:64` 生产地址 + `Info.plist:8-15` ATS 本地例外摘除排雷说明（v4.4.1 提审包建议先切换生产 https）。
- 本包未动 NSMicrophoneUsageDescription / 未改名 / 未动数据库迁移——审核面最小（小 diff 纯 bugfix 典型 24-48h 过审）。

## 复跑命令

```bash
cd server && go build -o pivotpath-server ./cmd/pivotpath
QA_SERVER_BIN=pivotpath-server python3 scripts/qa_v420_local.py   # 239/239
python3 scripts/qa_v441_local.py                                    # 23/23
cd ../onekey && python3 scripts/swift_typecheck.py ../ios/PivotPath # 四族类型体检
go test ./...                                                        # 含 TestHeartbeatEventText/SynthContract
```
