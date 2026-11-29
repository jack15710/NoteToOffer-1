# 03 · 怎么跑、怎么验

> 所有命令以 `work/PivotPath-v7.1-r98` 为根（按你的实际路径替换）。
> 现网 18080 跑的是 r107 的数据；证据环境用 18083 + `/tmp/pp-realdata` 快照。

---

## 1. 服务端

### 1.1 启动 / 停止

```bash
cd onekey
./run.sh            # 18080（会先杀掉占用端口的旧进程）
./run.sh 18083      # 指定端口
./stop.sh
curl -s http://127.0.0.1:18083/api/health
```

启动日志关键行：

```
[config] loaded: slots=… fragments=… etag="…"
[pdf] CJK 字体已加载: Noto Sans SC（子集嵌入，16.9MB）
[listen] http://127.0.0.1:18083
```

> 没有 `[pdf] CJK 字体已加载` → 检查 `onekey/config/fonts/NotoSansSC.ttf`；缺失会自动退回 STSong。

### 1.2 重建二进制

```bash
cd server
GOCACHE=/tmp/gocache go build -o ../onekey/pivotpath-server-darwin-arm64 ./cmd/pivotpath
# kill 旧进程后重启
```

### 1.3 测试

```bash
cd server
GOCACHE=/tmp/gocache go test ./...
# 当前预期：36 包全绿
```

---

## 2. 数据快照与迁移

```bash
# 停服务后（或在线用 .backup）
sqlite3 onekey/data/pivotpath.db ".backup '/tmp/pp-snapshot.db'"
ls -lh /tmp/pp-snapshot.db
# 新目录：
mkdir -p /tmp/pp-realdata && cp /tmp/pp-snapshot.db /tmp/pp-realdata/pivotpath.db
./onekey/pivotpath-server-darwin-arm64 -addr 127.0.0.1:18083 -config onekey/config -data /tmp/pp-realdata
```

⚠️ 不要直接复制 `pivotpath.db-wal`（可能 600MB+）或运行中的 DB 文件。

---

## 3. 用真实数据验 PDF（最常用）

```bash
# 1) 拿 token（device 登录）
TOK=$(curl -s -X POST http://127.0.0.1:18083/api/auth/device \
  -H "Content-Type: application/json" \
  -d '{"device_id":"336501c7517044c7a8f5477476ced951"}' \
  | python3 -c "import sys,json;print(json.load(sys.stdin)['data']['tokens']['access_token'])")

# 2) ATS 预览（与导出同一渲染器）
curl -s -D /tmp/h.txt -o /tmp/ats.pdf \
  "http://127.0.0.1:18083/api/resume/rewrites/rw_33dfdd724e769142/preview.pdf?template_id=t01" \
  -H "Authorization: Bearer $TOK"
grep -i x-pp-pages /tmp/h.txt        # 期望 2

# 3) 打印版 HTML
curl -s -o /tmp/print.html \
  "http://127.0.0.1:18083/api/resume/rewrites/rw_33dfdd724e769142/visual?template=executive_sidebar&paper=a4" \
  -H "Authorization: Bearer $TOK"
```

渲染成图（本机脚本，可重写）：

```bash
# PDF → PNG
swift /tmp/pdfpng.swift /tmp/ats.pdf /tmp/ats

# PDF 文本提取（校验中文不乱码）
swift /tmp/pdftxt.swift /tmp/ats.pdf | head -20
```

打印 HTML → A4 PDF（headless Chrome）：

```bash
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
  --headless=new --disable-gpu --no-pdf-header-footer \
  --print-to-pdf=/tmp/print.pdf file:///tmp/print.html
swift /tmp/pdfpng.swift /tmp/print.pdf /tmp/print
```

---

## 4. iOS 构建 / 安装 / QA

### 4.1 构建

```bash
cd work/PivotPath-v7.1-r98
xcodebuild -project ios/PivotPath.xcodeproj -scheme PivotPath \
  -destination 'platform=iOS Simulator,id=F108B06C-C63C-4D92-8C9C-E1B2B93D459C' \
  -derivedDataPath /tmp/pp-dd \
  OTHER_SWIFT_FLAGS='$(inherited) -Xfrontend -disable-sandbox' build
```

### 4.2 安装 + 启动

```bash
SIM=F108B06C-C63C-4D92-8C9C-E1B2B93D459C
APP=/tmp/pp-dd/Build/Products/Debug-iphonesimulator/PivotPath.app
xcrun simctl terminate $SIM com.notetooffer.app 2>/dev/null
xcrun simctl install $SIM "$APP"
SIMCTL_CHILD_PP_SKIP_ONBOARDING=1 \
SIMCTL_CHILD_PP_BASE_URL=http://127.0.0.1:18083 \
SIMCTL_CHILD_PP_DEVICE_ID=336501c7517044c7a8f5477476ced951 \
SIMCTL_CHILD_PP_V71_REWRITE_ID=rw_33dfdd724e769142 \
SIMCTL_CHILD_PP_V71_QA_STEP=preview \
xcrun simctl launch $SIM com.notetooffer.app
sleep 15
xcrun simctl io $SIM screenshot /tmp/shot.png
```

### 4.3 QA 环境变量

| 变量 | 作用 |
|---|---|
| `PP_SKIP_ONBOARDING=1` | 跳过引导 |
| `PP_BASE_URL` | 服务端地址（默认 18080） |
| `PP_DEVICE_ID` | 固定设备 id（复用账号/额度） |
| `PP_V71_REWRITE_ID` | 直达某次改写（结果页/预览） |
| `PP_V71_REVIEW_ID` | 直达某次评审 |
| `PP_V71_QA_STEP` | `confirm` / `keywordGaps` / `preview` / `result`（跳步） |
| `PP_V71_QA_NO_EVIDENCE=1` | 无证据关键词场景 |
| `PP_QA_WAITFLOW_IN_TAB` | 面试流在 tab 内跑（自动化用） |

> 必须加 `SIMCTL_CHILD_` 前缀，模拟器进程才收得到。

---

## 5. 后台 / LLM 日志

- 后台：`http://127.0.0.1:18083/admin`，token 在 `onekey/data/admin-token.txt`
- LLM 调用：`/admin/os/llm-logs`（按日期、槽位筛；详情有请求 JSON + 响应 content + tokens/耗时）
- 日志文件：`onekey/data/llm_logs/YYYY-MM-DD/{HHMMSSmmm}_{slot}_a{n}_body.json` / `_res.json`

---

## 6. 打印版两页验收（P0 用）

1. 用 `executive_sidebar` 渲染 `/visual` → Chrome 打印 A4 → 2 页；
2. 检查：第 2 页左栏无深色块；页脚无品牌；两页填充 ≥85%；running head 存在；
3. iOS 同样走「全屏预览打印版 → 导出 PDF」，确认也是 2 页（iOS 分页算法与 Chrome 不同）。

---

## 7. 提交 / 打包

```bash
cd work/PivotPath-v7.1-r98
git add -A
git commit -m "feat(print): …"
git tag -f v7.1-r118

# 打包
cd work
rsync -a --exclude onekey/data --exclude .git --exclude '*.xcuserstate' \
  PivotPath-v7.1-r98/ /tmp/pack/PivotPath-v7.1-r118/
cd /tmp/pack && zip -qr -9 ../PivotPath-v7.1-core-YYYYMMDD-r118.zip PivotPath-v7.1-r118
shasum -a 256 ../PivotPath-v7.1-core-YYYYMMDD-r118.zip > ../PivotPath-v7.1-core-YYYYMMDD-r118.zip.sha256
mv ../PivotPath-v7.1-core-*-r117.zip* ../_old_packages/
```

---

## 8. 证据目录规范

```
qa-evidence-r118/
  ats-page1.png
  ats-page2.png
  print-page1.png
  print-page2.png
  README.md          # 改了什么、怎么验、评分
```
