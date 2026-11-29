# PivotPath 一键运行包 · v4.5.0 手把手教程

> 当前产品版本标签为 v4.5.0；`/api/version` 的运行时指纹有意沿用 `v4.2.0`，这是 v4.5.0 交付说明中的兼容约定。
> 本次 ZIP 是源码包，未附 macOS/Linux 预编译二进制。缺少二进制时，启动和自检脚本会尝试调用 Go 自动构建。

## 1. 启动后端

要求：Go ≥ 1.23（仅当包内没有对应平台二进制时需要）、Python 3、curl。

```bash
cd onekey
./run.sh              # 默认 127.0.0.1:18080，服务绑定 0.0.0.0 以便同网段 iPhone 访问
# ./run.sh 18081      # 可指定端口
```

首次缺少二进制时，`run.sh` 从同级 `../server` 自动构建。构建需要 Go 模块可用（网络或本机模块缓存）。如果 Go 依赖无法下载，先恢复 Go 模块网络/缓存，再重试。

启动后可验证：

```bash
curl -s http://127.0.0.1:18080/api/health
curl -s http://127.0.0.1:18080/api/version
```

管理令牌保存在 `onekey/data/admin-token.txt`；数据与日志位于 `onekey/data/`。不要把真实 API Key 写进源码或提交到版本库，优先使用配置支持的环境变量注入方式。

## 2. 全量自检

```bash
cd onekey
./check.sh
```

自检使用独立临时数据目录和本地假 LLM 网关，不会复用正式运行数据；通过后临时目录自动清理。当前闸门覆盖 16 个步骤、约 396 项断言。若环境变量 `ZHIPU_API_KEY` 已配置，会追加真实模型终验；未配置时会明确跳过，不会伪报真实模型已验证。

QA 复跑入口：

```bash
cd server
go test ./...
go vet ./...
go build -o pivotpath-server ./cmd/pivotpath
QA_SERVER_BIN=./pivotpath-server python3 scripts/qa_v450_local.py
python3 scripts/qa_v420_local.py
python3 scripts/qa_v441_local.py
python3 scripts/qa_v3141_local.py
python3 scripts/qa_v3140_local.py
```

Swift 端静态检查（可在非 macOS 环境执行）：

```bash
python3 onekey/scripts/swift_typecheck.py ios/PivotPath
python3 onekey/scripts/swift_lint.py ios/PivotPath
```

这些静态检查不等于 Xcode 真编译；iOS 真正构建仍需 macOS + Xcode。

## 3. 日常启停

| 操作 | 命令 |
|---|---|
| 启动 | `./run.sh` |
| 停止 | `./stop.sh` |
| 自检 | `./check.sh` |
| 换端口 | `./run.sh 18081` |

换版本或更改配置时，先停旧进程再启动，避免旧进程继续使用旧配置：

```bash
./stop.sh
# 更新代码/配置
./run.sh
./check.sh
```

## 4. 配置目录

- `config/server.json`：模型注册表、工作流、配额、价格、功能开关。
- `config/public.json`：客户端公开配置。
- `config/prompts/`：S11/S27/S30/S34 等提示词槽位。
- `config/qbank_seeds/`：题库种子。
- `data/`：SQLite、令牌、日志与运行留痕。

源码侧 `server/config/` 与发布侧 `onekey/config/` 应保持功能配置同步；本包已补齐 v4.5 随记开关、S33 输出预算及默认工作流。真实密钥仍应只通过环境变量或管理台安全录入。

## 5. iOS App

在 Mac 上打开 `ios/PivotPath.xcodeproj`，选择共享 scheme 并运行模拟器。模拟器可使用 `http://127.0.0.1:18080`；真机与 Mac 同一 Wi-Fi 时，使用 `run.sh` 面板显示的局域网地址。

详细步骤见：

- [iOS 装配文档](../ios/README-iOS-装配文档.md)
- [iOS 体验教程](../ios/README-iOS-体验教程.md)

## 6. 当前明确遗留

以根目录《pivotpath-v4.5.0-交付说明.md》为准。已登记但未实现的事项包括 L1 年/月 SKU 与 intro 价分账、冲刺包恢复销售开闸、版本史列表 `score_card` 投影等。不要把这些明确顺延项当作已经上线。
