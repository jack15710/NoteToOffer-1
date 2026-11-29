# 构建 / 测试 / 测试服

## 后端

```bash
cd /Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev/server
GOCACHE=/tmp/gocache go test ./...
```

当前基线：EXIT=0，33 包。

构建双平台：

```bash
GOCACHE=/tmp/gocache CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o ../onekey/pivotpath-server-darwin-arm64 ./cmd/pivotpath
GOCACHE=/tmp/gocache CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o ../onekey/pivotpath-server-linux-amd64 ./cmd/pivotpath
```

启动本地 18080：

```bash
cd ../onekey
./run.sh 18080
# 或直接：
env PIVOTPATH_ADDR=127.0.0.1:18080 PIVOTPATH_CONFIG="$PWD/config" PIVOTPATH_DATA="$PWD/data" ./pivotpath-server-darwin-arm64
```

停止：`./stop.sh`。admin token：`onekey/data/admin-token.txt`。

## iOS

```bash
cd /Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev
TMPDIR=/tmp/pp-tmp xcodebuild \
  -project ios/PivotPath.xcodeproj \
  -scheme PivotPath \
  -destination 'platform=iOS Simulator,name=iPhone 17e' \
  -derivedDataPath /tmp/pp-dd-r60 \
  OTHER_SWIFT_FLAGS='$(inherited) -Xfrontend -disable-sandbox' \
  build
```

基线：BUILD SUCCEEDED。

## 测试服 18081

常用：

```bash
REBUILD=1 GOCACHE=/tmp/gocache bash /tmp/run-r43-test.sh
```

数据：`/tmp/pp-r43/data`；admin token 仍 `onekey/data/admin-token.txt`。
注意：测试库可能已重置；不要假设旧账号/码还在。

## 真实 LLM

- 18080/18081 的模型 key 走后台配置/环境，不在代码里；
- 中文 P1/P2/parse 已真实跑通（历史证据）；
- Brag digest 30 条已真实跑通（API）；
- 不要提交任何 key/token。

## 关键验收命令

```bash
curl -s http://127.0.0.1:18080/api/health
curl -s http://127.0.0.1:18080/api/version
```

后台：
- `/admin/platform/prompts?lang=all`
- 预期：Active runtime 7 / Active config 23 / 工具槽位 6 / 其他退役 31；
- `BRAG_DIGEST_ZH` 必须在 Active，不在工具退役组。
