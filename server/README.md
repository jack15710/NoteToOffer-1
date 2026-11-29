# PivotPath Server · v4.5.0 源码运行说明

## 环境要求

- Go ≥ 1.23
- Python 3 与 curl（运行 QA / smoke 脚本时需要）
- 当前 ZIP 没有附预编译二进制；本地运行需构建。

## 构建与运行

```bash
cd server
go build -o pivotpath-server ./cmd/pivotpath
./pivotpath-server
```

默认监听 `127.0.0.1:18080`。配置目录默认 `./config`，数据目录默认 `./data`。首次运行会创建 SQLite 数据库与 admin token。

也可使用发布侧一键脚本（推荐，配置来源为 `onekey/config/`）：

```bash
cd ../onekey
./run.sh
./check.sh
```

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `PIVOTPATH_ADDR` | `127.0.0.1:18080` | 监听地址 |
| `PIVOTPATH_CONFIG` | `./config` | 配置目录 |
| `PIVOTPATH_DATA` | `./data` | SQLite 与运行数据目录 |
| `PIVOTPATH_ADMIN_TOKEN` | 自动生成 | 固定 admin token；省略时写入 `data/admin-token.txt` |
| `ZHIPU_API_KEY` | 空 | 真实智谱模型调用密钥（环境变量注入，不写入仓库配置） |

## 测试与静态检查

```bash
go test ./...
go vet ./...
go build -o pivotpath-server ./cmd/pivotpath
QA_SERVER_BIN=./pivotpath-server python3 scripts/qa_v450_local.py
python3 scripts/qa_v420_local.py
python3 scripts/qa_v441_local.py
python3 scripts/qa_v3141_local.py
python3 scripts/qa_v3140_local.py
```

Swift 静态体检：`python3 ../onekey/scripts/swift_typecheck.py ../ios/PivotPath` 与 `python3 ../onekey/scripts/swift_lint.py ../ios/PivotPath`。它们不能替代 macOS + Xcode 的 iOS 真编译。

## 当前产品边界

当前 iOS 五 Tab 为 **开始 / 简历 / 工具 / 面试阵容 / 我的**。v4.5 增加随记、时间线、数据导出与隐私、方向实体/版本聚合、方向与简历版本绑定的面试，以及 offer 申报。具体契约见 `internal/httpapi/`，v4.5 验收见 `scripts/qa_v450_local.py` 和根目录交付说明。

`server/config/` 与 `onekey/config/` 是两个可运行入口的初始配置副本；本包已同步当前设计所需的 v4.5 功能配置。修改其中一份后，请同步另一份，避免两种启动路径表现不一致。
