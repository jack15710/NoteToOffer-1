# PivotPath v4.5.0 · Mac 本地启动手把手教程

> 本包为 **全量修复版**（编译错误 5 类 + 代码审查修复 11 项，详见《修复说明-20261107.md》）。
> iOS 与 macOS 两个 target 均已用 Xcode 实际编译通过。

---

## 〇、你需要准备什么

| 工具 | 用途 | 本机状态 | 安装方式 |
|---|---|---|---|
| Xcode | 跑 iOS / Mac App | ✅ 已装（本项目已编译通过） | — |
| Go ≥ 1.23 | 构建服务端 | ❌ 未装，需一次 | 终端执行 `brew install go` |
| Terminal | 跑命令 | ✅ 自带 | — |

装 Go（一次性，约 1-2 分钟）：

```bash
brew install go
go version   # 应显示 go1.23 以上
```

---

## 一、启动服务端（必须先启动）

项目自带一键脚本（`onekey/run.sh`）：自动构建 → 启动 → 健康检查 → 打印信息面板。

```bash
cd <项目根目录>/onekey     # 项目根目录 = 本文件所在目录
./run.sh
```

首次运行会自动用 `server/` 源码构建（需联网拉 Go 模块，约 1 分钟）。
看到 ✅ 信息面板即成功，关键字段：

- 服务地址：`http://127.0.0.1:18080`
- 数据目录：`onekey/data/`（SQLite 数据都在这）
- 运行日志：`onekey/data/server.log`
- 管理 token：`onekey/data/admin-token.txt`

验证一下：

```bash
curl -s http://127.0.0.1:18080/api/health
# 应返回 {"ok":true,...}
```

常用操作：

- **停止**：脚本窗口按 `Ctrl-C`，或另开终端 `./stop.sh`
- **换端口**：`./run.sh 18081`
- **只想本机访问**（不监听局域网）：`PIVOTPATH_BIND=127.0.0.1 ./run.sh`
- **全量自检**（396 项断言，可选）：另开终端 `./check.sh`
- **清空数据重来**：停止服务后删除 `onekey/data/` 目录

不用一键脚本、纯手动方式（等价）：

```bash
cd <项目根目录>/server
make run        # = go build + 运行，监听 127.0.0.1:18080
```

---

## 二、跑 iOS App（模拟器 · 最简单）

1. 用 Xcode 打开工程：

   ```bash
   cd <项目根目录>/ios
   open PivotPath.xcodeproj
   ```

2. Xcode 左上角选 scheme **PivotPath** + 任意 iPhone 模拟器（如 iPhone 16 Pro）。
3. `Cmd + R` 运行。
4. 首启无注册仪式：App 自动探测地址（先试 `192.168.1.42:18080`，不通自动回落 `127.0.0.1:18080`），连上即进主界面。

模拟器上**语音面试**通常不可用（端侧识别轨装不上），App 会自动降级为「打字作答」，这是设计内行为，不是 bug。

---

## 三、跑到 iPhone 真机（可选，语音功能完整体验）

1. iPhone 和 Mac 连**同一个 Wi-Fi**。
2. 查 Mac 的局域网 IP：

   ```bash
   ipconfig getifaddr en0
   ```

3. 让 App 找到服务端，二选一：
   - **方式 A（免配置）**：路由器把 Mac 的 IP 固定分配为 `192.168.1.42`（App 默认地址）；
   - **方式 B（通用）**：App 内 **我的 → 后端服务器**，填 `http://<Mac的IP>:18080`。
4. Xcode 顶部选你的 iPhone（首次需 Xcode → Settings → Accounts 登录 Apple ID 做免费开发签名；iPhone 上设置 → 通用 → VPN 与设备管理 → 信任开发者证书）。
5. `Cmd + R`。

---

## 四、跑 Mac 原生 App（可选）

Xcode 左上 scheme 切到 **PivotPath-Mac** → 目标 My Mac → `Cmd + R`。
服务端地址填 `http://127.0.0.1:18080`（我的 → 后端服务器）。面试为纯文本轨（Mac 端不接麦克风，评分诚实规则）。

---

## 五、常见问题

| 现象 | 处理 |
|---|---|
| `run.sh` 报「缺少二进制且没有 Go」 | 先 `brew install go`，再 `./run.sh` |
| 报端口被占 | `./run.sh 18081`，然后 App 内「我的 → 后端服务器」改端口 |
| Finder 双击启动报「无法验证开发者」 | `run.sh` 已自动清隔离标记；手动执行 `xattr -d com.apple.quarantine pivotpath-server-darwin-arm64` |
| App 首屏停在离线卡 | 服务端没起 / 端口不对 → 点离线卡「重试」，或检查 `curl http://127.0.0.1:18080/api/health` |
| 真机连不上 | 确认同一 Wi-Fi、Mac 防火墙未拦 Go 服务、App 内地址与 Mac 实际 IP 一致 |
| 看服务端日志 | `tail -f onekey/data/server.log` |

---

## 六、推荐验收动线（针对本轮修复）

1. **随记分段**：工具页 →「说给 App 听」→ 录音中途故意停顿两三次再保存 → 文字应完整包含各段。
2. **面试间快速进出**：进语音面试间后立刻返回，重复几次 → 麦克风指示灯（控制条）应熄灭、无残留播音。
3. **轮询离场**：点「新建版本」/「重评」/「开始润色」后立刻退出页面 → 服务端日志应很快停止相关请求。
4. **登录态**：老版本升级安装后首启 → 应仍是登录态（token 已自动迁入钥匙串）。
