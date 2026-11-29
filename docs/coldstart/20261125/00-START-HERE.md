# 00 · START HERE（冷启动 2026-11-25）

> 这份冷启动是**唯一最新口径**，旧 COLDSTART 目录一律作废。
> 读完 00→01→02→03 后，先向用户**复述**未完成需求，等确认后再动代码。

## 一分钟了解

- 产品：NoteToOffer / PivotPath v7.1（简历评审 → 岗位 → 变体 → 面试 → 随手记）
- 代码：`/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev`
- 最新包：`/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-core-20261125-r87.zip`
  SHA256 `c137307f1e7d2e116379f767436558a5e6bdb8b468c4f65b899f721dfd2336a1`
- Git：`c07dceb`（本地，**未 push、未部署、未上架**）
- DB schema：**89**（启动自动迁移，只增不改）

## 启动本地服务（真机/模拟器用）

```bash
cd /Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev
./启动.command 18080          # 或 ./onekey/run.sh 18080
# 数据目录：onekey/data（升级时保留此目录即可，不丢账号/简历/岗位库）
```

## 构建 iOS

```bash
cd /Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev
TMPDIR=/tmp/pp-tmp xcodebuild -project ios/PivotPath.xcodeproj -scheme PivotPath \
  -destination 'platform=iOS Simulator,name=iPhone 17e' \
  -derivedDataPath /tmp/pp-dd OTHER_SWIFT_FLAGS='$(inherited) -Xfrontend -disable-sandbox' build
```

## 测试

```bash
cd server && GOCACHE=/tmp/gocache go test ./...     # 必须 EXIT=0
```

## 纪律（务必遵守）

1. **只改用户点名的范围**；发现范围外问题只报告，不顺手改。
2. 任何改动都要有测试；UI 改动要截图。
3. 不 push、不部署、不上架。
4. 密钥不进代码、不进报告。
5. 长任务用子代理；给子代理的提示词先给用户过目。
6. 报告格式：改了什么 / 怎么验证 / 包 + SHA / 未完成项。
