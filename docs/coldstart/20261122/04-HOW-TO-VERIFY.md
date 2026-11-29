# 04 — 怎么验证（r64）

## 1. 后端

```bash
cd work/PivotPath-v7.1-dev/server
GOCACHE=/tmp/gocache go test -count=1 ./...     # 期望 EXIT=0（34 包 ok）
GOCACHE=/tmp/gocache go vet ./internal/...       # 仅 growthos 3 条历史告警
```

单独跑某一块：

```bash
go test ./internal/jsonout/ ./internal/resume/ ./internal/httpapi/ -count=1
go test ./internal/resume/ -run TestP2 -v
```

## 2. iOS

```bash
cd work/PivotPath-v7.1-dev
TMPDIR=/tmp/pp-tmp xcodebuild \
  -project ios/PivotPath.xcodeproj -scheme PivotPath \
  -destination 'platform=iOS Simulator,name=iPhone 17e' \
  -derivedDataPath /tmp/pp-dd-check \
  OTHER_SWIFT_FLAGS='$(inherited) -Xfrontend -disable-sandbox' build   # 期望 BUILD SUCCEEDED
```

**注意**：sandbox 里 `xcodebuild test` 需要 pty 权限；若报
`Pseudo Terminal Setup Error … Operation not permitted`，用 danger-full-access 模式跑。

## 3. 测试服（隔离，别碰生产）

```bash
# 数据：/tmp/pp-r61/data   端口：18082   配置：onekey/config
cd work/PivotPath-v7.1-dev/server
GOCACHE=/tmp/gocache go build -o /tmp/pp-r61/pivotpath-server ./cmd/pivotpath

PIVOTPATH_ADDR=127.0.0.1:18082 \
PIVOTPATH_CONFIG=$PWD/../onekey/config \
PIVOTPATH_DATA=/tmp/pp-r61/data \
PIVOTPATH_ADMIN_TOKEN=$(cat ../onekey/data/admin-token.txt) \
  /tmp/pp-r61/pivotpath-server
```

- 账号 token 走 `POST /api/auth/device {device_id:"r61-std-1"}`；**token 不要打印/落文件**。
- admin 页面：`/admin/platform/prompts?lang=all`（Bearer = admin token）。
- 模型绑定：库里 `wf_global_default=wm_DeepSeek___Chat`；空库才会回退到 `server.json` 的 `deepseek-chat`。

## 4. 模拟器验收

- **必须锁设备**：`-destination 'id=F108B06C-C63C-4D92-8C9C-E1B2B93D459C'`
  （另有一台同名 iPhone 17e 装的是旧包，用错会得到假结果；旧机最好 shutdown）。
- QA 环境变量（`ios/PivotPath` 内 DEBUG 分支）：
  - `PP_BASE_URL` / `PP_DEVICE_ID` / `PP_LANGUAGE` / `PP_SKIP_ONBOARDING` / `PP_TAB`
  - `PP_V71_INPUT=1`、`PP_V71_FORCE_INPUT=1`、`PP_V71_REVIEW_ID=<id>`、`PP_V71_REWRITE_ID=<id>`
  - `PP_BRAG_DIGEST=1`、`PP_QA_ZH_PDF=1`（写 Documents/qa-zh.pdf）
- 现成 UI 测试：
  - `R61ResumeFlowUITests`（解析 / 挖掘 / 导出）
  - `R63VerifyUITests`（brag 方向版本→context 导入 / profile merge patch / 英文方向卡）
- 已知坑：
  - 4KB 简历不能 `typeText`：用 `UIPasteboard` 粘贴（长按 → Paste）；
  - 键盘挡住按钮：先点 `v71.keyboard.done`；
  - 同一份简历重复评审会弹「Review again (uses 1 credit)」，测试要处理；
  - 报告页要滑到底才有 `Start editing`；模板页是 `Confirm & generate` 再确认弹窗 `Continue`。

## 5. 导出验证

- 中文 PDF：本地 `ResumePDFRenderer`（`NotoSansCJKsc` 已内嵌），用 `PDFKit` 抽文本确认 CJK 占比 > 30%。
- 英文 PDF/DOCX：服务端 `resumeexport`；DOCX 检查 `w:eastAsia` 与文本。
- 联系方式必须在 PDF 里（邮箱/电话/LinkedIn/GitHub），这条是 r62 修出来的回归点，每次改 profile/parse 都要验。

## 6. 验收留证

- 截图放 `qa/evidence/r61/`（gitignored，但会进冷启动 `HANDOFF/EVIDENCE/`）；
- 每轮给「改了什么 / 怎么验证 / 包+SHA（仅里程碑）/ 未完成项」。
