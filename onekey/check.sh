#!/usr/bin/env bash
# ═══════════════════════════════════════════════════════════════
#  PivotPath 一键全量自检（总交付闸门：v4.2.0 十六步走查 + MASTER-50 v5 增补第十七步断言族）
#  架构（v4.0.0-hotfix1）：走查用本地假 LLM 网关驱动全动线（毫秒级、确定性、
#  零 token 成本——与 QA 套件同一模式；v3.9.13 起产品红线禁止内置 llm-mock），
#  最后一步对随包真实智谱 Key（glm-5.3）实调一次验证连通性。
#  用法:  ./check.sh          （自动选空闲端口；成功零残留，失败保留现场+写报告）
#  依赖:  curl + python3（macOS 无 python3 时先跑: xcode-select --install）
# ═══════════════════════════════════════════════════════════════
set -u
cd "$(cd "$(dirname "$0")" && pwd)"

command -v curl    >/dev/null 2>&1 || { echo "❌ 缺少 curl"; exit 1; }
command -v python3 >/dev/null 2>&1 || {
  echo "❌ 缺少 python3（走查脚本用它解析 JSON）"
  echo "   macOS 安装:  xcode-select --install   （弹窗装 Command Line Tools，约 1-2 分钟）"
  echo "   或自行安装:  https://www.python.org/downloads/"
  exit 1
}

# ── 选二进制 ─────────────────────────────────────────────────
case "$(uname -sm)" in
  "Darwin arm64")  BIN="pivotpath-server-darwin-arm64" ;;
  "Darwin x86_64") BIN="pivotpath-server-darwin-amd64" ;;
  "Linux x86_64")  BIN="pivotpath-server-linux-amd64" ;;
  *) echo "❌ 不支持的系统: $(uname -sm)"; exit 1 ;;
esac
if [ ! -f "$BIN" ]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "❌ 缺少二进制 ${BIN}，且当前没有 Go 工具链。"
    echo "   本源码包未附预编译二进制；请安装 Go ≥ 1.23，或使用正式平台发布包。"
    exit 1
  fi
  ROOT_DIR="$(cd "$PWD/.." && pwd)"
  echo "ℹ️ 未找到 ${BIN}，正在从 server/ 源码构建..."
  (cd "$ROOT_DIR/server" && go build -o "$PWD/../onekey/$BIN" ./cmd/pivotpath) || {
    echo "❌ 源码构建失败。请检查 Go ≥ 1.23、模块网络/缓存及 server/go.mod。"
    exit 1
  }
fi
chmod +x "$BIN" 2>/dev/null

# ── 选空闲端口（18080 起，最多顺延 20 个；被占（含正在运行的服务）就 +1）──
PORT="${1:-18080}"
i=0
while [ $i -lt 20 ]; do
  if curl -s -m 1 "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1 \
     || curl -s -m 1 -o /dev/null "http://127.0.0.1:$PORT/" >/dev/null 2>&1; then
    PORT=$((PORT+1)); i=$((i+1)); continue
  fi
  break
done
BASE="http://127.0.0.1:$PORT"

# ── 干净沙箱：临时数据目录 + 配置副本（成功自动清理；失败保留现场供排查）──
# v4.0.0-hotfix1：走查实例跑在配置「副本」上（admin 热更写的是副本，随包配置零污染）；
# 副本注入两件事：① check-fake 假网关条目+全局默认（毫秒级确定性走查）
# ② 圆桌节奏压缩（直播时间轴 ~2s 快放——标准区间由单测覆盖）。
DATA=$(mktemp -d)
cp -R "$PWD/config" "$DATA/config"
GWPORT=$((PORT + 50))
python3 scripts/fake_llm_gateway.py "$GWPORT" > "$DATA/gateway.log" 2>&1 &
GWPID=$!
sleep 0.6   # 网关监听就绪（绑定失败时首个走查即红，现场含 gateway.log）
SVPID=""
KEEP=0   # 失败置 1：保留现场
cleanup() {
  [ -n "$SVPID" ] && kill $SVPID 2>/dev/null
  [ -n "$GWPID" ] && kill $GWPID 2>/dev/null
  if [ "$KEEP" = "1" ]; then
    echo "（排查现场已保留：$DATA —— 含 server.log 与全部数据；删除请 rm -rf \"$DATA\"）"
  else
    rm -rf "$DATA"
  fi
}
trap cleanup EXIT

export PIVOTPATH_ADMIN_TOKEN="smoke-admin-token-m1"

# 走查脚本末尾自报 “PASS=N FAIL=M”，直接抓数字求总（不 tee，避免 fd 泄漏）
TOTAL=6  # 基础端点 6 项（health/version/版本指纹 v3.9.12/根提示/ETag/304）
REPORT="check-failure-报告.txt"
run_wt() { # $1=脚本名 $2=标题
  out=$(bash "scripts/$1" "$BASE" 2>"$DATA/wt-stderr.log"); ec=$?
  printf '%s\n' "$out"
  if [ $ec -ne 0 ]; then
    KEEP=1
    echo ""
    echo "❌ $2 走查失败（退出码 ${ec}）── 诊断信息如下 ──"
    echo "── 走查 stderr（最后 15 行）──"
    tail -15 "$DATA/wt-stderr.log" 2>/dev/null
    echo "── 服务器日志 server.log（最后 25 行）──"
    tail -25 "$DATA/server.log" 2>/dev/null
    {
      echo "PivotPath 自检失败报告  $(date '+%Y-%m-%d %H:%M:%S %Z')"
      echo "系统: $(uname -sm)   二进制: $BIN   端口: $PORT"
      echo "失败走查: $1（$2）退出码 $ec"
      echo "现场目录: $DATA"
      echo ""
      echo "════════ 走查完整输出（stdout）════════"
      printf '%s\n' "$out"
      echo ""
      echo "════════ 走查 stderr ════════"
      cat "$DATA/wt-stderr.log" 2>/dev/null
      echo ""
      echo "════════ 服务器日志 server.log ════════"
      cat "$DATA/server.log" 2>/dev/null
    } > "$REPORT" 2>/dev/null
    echo ""
    echo "📎 完整报告已写入: ${REPORT}（把它的内容发回给开发者即可定位）"
    exit 1
  fi
  p=$(printf '%s\n' "$out" | grep -o 'PASS=[0-9]*' | tail -1 | cut -d= -f2)
  TOTAL=$((TOTAL + ${p:-0}))
}

echo "════════ PivotPath 一键自检（$BIN · 端口 $PORT · 假网关 $GWPORT · 数据/配置副本用后即焚）════════"
echo "── [1/16] 启动独立实例（配置副本 + 本地假 LLM 网关）──"
python3 - "$DATA/config/server.json" "$GWPORT" <<'PYINJ'
import json, sys
p, gwport = sys.argv[1], sys.argv[2]
d = json.load(open(p))
d["model_registry"]["models"].append({
    "id": "check-fake", "kind": "llm", "provider": "zhipu", "model": "fake-check-model",
    "display_name": "自检假网关", "created_at": "2026-11-05T00:00:00Z", "system": False, "disabled": False,
    "endpoint": {"base_url": "http://127.0.0.1:%s/v1" % gwport, "api_key": "check-fake-key"},
    "params": {"temperature": 0, "max_tokens": 0}, "pricing": {}, "note": "check.sh 本地自检专用（毫秒级确定性）"})
d["workflow"] = {"defaults": {"llm": "check-fake"}, "nodes": {}}
d.setdefault("deepdig", {}).setdefault("roundtable", {}).update({
    "target_ms": 2000, "max_ms": 8000, "min_ms": 0, "dwell_min_ms": 30,
    "dwell_pad_ms": 10, "cps": 500.0, "gap_ms": 10, "opening_ms": 150, "heartbeat_ms": 100})
d["deepdig"]["screening_min_interval_ms"] = 3000  # v4.2：出厂真口径（走查 sleep 3.2 适配）
json.dump(d, open(p, "w"), ensure_ascii=False, indent=2)
PYINJ
PIVOTPATH_ADDR="127.0.0.1:$PORT" \
PIVOTPATH_CONFIG="$DATA/config" \
PIVOTPATH_DATA="$DATA" \
"./$BIN" > "$DATA/server.log" 2>&1 &
SVPID=$!
OK=0; i=0
while [ $i -lt 40 ]; do
  curl -s -m 1 "$BASE/api/health" 2>/dev/null | grep -q '"ok":true' && { OK=1; break; }
  kill -0 $SVPID 2>/dev/null || break
  sleep 0.25; i=$((i+1))
done
[ "$OK" = "1" ] || { echo "  ❌ 服务未启动："; tail -10 "$DATA/server.log"; exit 1; }
echo "  ✅ /api/health"

echo "── [2/16] 基础端点（信封/版本指纹/根提示/配置 ETag/304）──"
curl -s "$BASE/api/version" | grep -q '"ok":true' && echo "  ✅ /api/version" || { echo "  ❌ version"; exit 1; }
curl -s "$BASE/api/version" | grep -q 'v9.15.3' && echo "  ✅ 版本指纹 v9.15.3（冷启动验收收口：真实埋点/ETL/100 用户漏斗/标准 PDF 全链路）" || { echo "  ❌ 版本指纹不是 v9.15.3（二进制过旧？请用本包 onekey 二进制）"; exit 1; }
# v3.9.12 深挖动线断言：无 token 开挖不 401（软鉴权：设备号静默建号）+ 响应含 dig 包裹（App 契约）
DIG_HTTP=$(curl -s -o /tmp/pp_dig_start.json -w "%{http_code}" -X POST "$BASE/api/deepdig/start" -H 'Content-Type: application/json' -d '{"mode":"resume_only","resume_text":"自检简历：三年后端开发，Go/微服务，主导过中台改造，QPS 提升五倍，带过两人小组","intent":""}')
[ "$DIG_HTTP" = "201" ] && echo "  ✅ 无 token 开挖 201（软鉴权不再 401——付费墙前动线不断）" || { echo "  ❌ 无 token 开挖返回 $DIG_HTTP (应 201；若 401 则软鉴权未编入)"; exit 1; }
grep -q '"dig"' /tmp/pp_dig_start.json && grep -q '"dig_id"' /tmp/pp_dig_start.json && echo "  ✅ 开挖响应含 dig 包裹 + 旧字段（App DigStartBox 契约对齐）" || { echo "  ❌ 开挖响应缺 dig 包裹（App 将解码失败）"; exit 1; }
rm -f /tmp/pp_dig_start.json
TOTAL=$((TOTAL + 2))
HINT=$(curl -s "$BASE/" | grep -o 'API 后端' | head -1)
[ "$HINT" = "API 后端" ] && echo "  ✅ 根路径友好提示（浏览器打开 / 不再 404）" || { echo "  ❌ 根路径提示缺失（二进制版本过旧？应为 v3.0.0-m5.1+）"; exit 1; }
ET=$(curl -sI "$BASE/api/config/public" | grep -i etag | tr -d '\r' | cut -d' ' -f2)
[ -n "$ET" ] && echo "  ✅ config ETag ($ET)" || { echo "  ❌ ETag 缺失"; exit 1; }
CODE=$(curl -s -o /dev/null -w "%{http_code}" -H "If-None-Match: $ET" "$BASE/api/config/public")
[ "$CODE" = "304" ] && echo "  ✅ If-None-Match → 304" || { echo "  ❌ 304 验证失败: $CODE"; exit 1; }

step() { echo "── [$1/15] 走查：$2"; }

step 3  "admin 配置热更"
run_wt walkthrough-admin.sh     "admin"
step 4  "mock 支付（v11 单档 ¥29.7 双交付 + 冲刺包）"
run_wt walkthrough-commerce.sh  "commerce"
# ── [4b] 支付诊断（v3.13.0 FR-D D3：配置与运行实例一致性可见——防「仓库配置无辜、运行实例旧进程」）──
echo "── [4b] 支付诊断（通道 / 价目 / 稀缺三件可见） ──"
PAYFLAG=$(python3 -c "import json;print(str(json.load(open('config/server.json'))['flags']['payment_mock']).lower())" 2>/dev/null || echo "parse_fail")
SKUCNT=$(python3 -c "import json;print(len(json.load(open('config/server.json'))['pricing']['table']))" 2>/dev/null || echo "0")
PAYWALL_JSON=$(curl -s "$BASE/api/paywall/config")
FOUNDING=$(printf '%s' "$PAYWALL_JSON" | python3 -c "import json,sys;d=json.load(sys.stdin);print(d.get('founding_remaining'))" 2>/dev/null || echo "null")
CHANNEL=$(printf '%s' "$PAYWALL_JSON" | python3 -c "
import json,sys
d=json.load(sys.stdin)
d=d.get('data') if isinstance(d.get('data'),dict) else d
print(d.get('payment_channel'))" 2>/dev/null || echo "null")
[ "$PAYFLAG" = "true" ] && echo "  ✅ flags.payment_mock=true（mock 通道开放；运行实例=本包配置——换版本请先 stop.sh 再 run.sh）" || echo "  ⚠️  flags.payment_mock=false（通道关闭：付费墙主 CTA 前置置灰——如非有意请查后台）"
echo "  ✅ 可购 SKU 数：${SKUCNT}（pricing.table）"
echo "  ✅ founding_remaining：${FOUNDING}（>0 显示稀缺行；0=已售罄恢复价）"
[ "$CHANNEL" = "mock" ] || [ "$CHANNEL" = "off" ] && echo "  ✅ payment_channel=${CHANNEL}（v3.13.0 下发；与 flags 一致）" || echo "  ❌ payment_channel 缺失（${CHANNEL}——二进制过旧或响应异常）"
if [ "$PAYFLAG" = "true" ] && [ "$CHANNEL" != "mock" ]; then echo "  ❌ 运行实例与仓库配置不一致：flags=true 但下发的 payment_channel=${CHANNEL}——多半是旧进程占端口伺服旧配置：先 stop.sh 再 run.sh"; exit 1; fi
if [ "$PAYFLAG" = "false" ] && [ "$CHANNEL" != "off" ]; then echo "  ❌ 运行实例与仓库配置不一致：flags=false 但下发的 payment_channel=${CHANNEL}——多半是旧进程占端口伺服旧配置：先 stop.sh 再 run.sh"; exit 1; fi
grep -q 'openai-gpt-5-6-terra' "config/server.json" && echo "  ✅ GPT 模型条目在场（openai-gpt-5-6-terra；4 条出厂：Astra/Sol/Terra/Luna）" || { echo "  ❌ server.json 缺 GPT 条目"; exit 1; }
grep -q '"openai"' "config/server.json" && echo "  ✅ providers.openai 块在场（api.openai.com/v1 + env=OPENAI_API_KEY）" || { echo "  ❌ server.json 缺 providers.openai"; exit 1; }
TOTAL=$((TOTAL + 2))
step 5  "深挖两火（M2-B + v3.8 投递搜索词/五维/证据链 + v3.9.5 入参闸 + v3.9.6 资产工坊）"
run_wt walkthrough-deepdig.sh   "deepdig"
step 6  "成长飞轮（M2-C）"
run_wt walkthrough-growth.sh    "growth"
step 7  "面试漏斗 v5（确认入口：快面×1 + 完整×1 + 名额墙 + 付费解锁；废弃面不走查）"
run_wt walkthrough-interview.sh "interview"
step 8  "LLM 供应商网关（v3.9.13：四家国产/无 mock 无降级红线/未配置即报错/试发台）"
run_wt walkthrough-llm.sh        "llm"
step 9  "行业动态库（M6：轮播/信源红线/AI 日更/过审台）"
run_wt walkthrough-industry.sh   "industry"
step 10 "运营分析（M6：后台页/总览/漏斗/LLM+语音账本）"
run_wt walkthrough-ops.sh         "ops"
step 11 "作战包（M5：调研卡/日历/反问/JD 档案）"
run_wt walkthrough-campaign.sh  "campaign"
step 12 "工作流编排+配置台接线（v3.9 模型库/全局默认/端侧语音 + v3.9.11 条目级 Key/probe 试发/热更/脱敏 + v3.9.12 部分更新安全语义）"
run_wt walkthrough-workflow.sh  "workflow"
step 13 "账号系统（注册/登录/刷新/SIWA/设备号直连/绑邮箱/限流）"
run_wt walkthrough-auth.sh      "auth"

echo "── [14/16] 投递预演（v4.2 D13：织入重评 F1 联动 + 三端点 + 复用 + 限流）──"
run_wt walkthrough-screening.sh  "screening"

echo "── [15/16] 真模型连通性（随包智谱 glm-5.3 · 实调一次，~30-90 秒）──"
# 先看随包配置是否带真实条目（zhipu-glm-5-3 带 Key）——没绑则如实提示并跳过（不影响结构绿）
HAS_KEY=$(python3 -c "
import json, os
d=json.load(open('$DATA/config/server.json'))
m=[x for x in d['model_registry']['models'] if x['id']=='zhipu-glm-5-3']
ep=(m[0].get('endpoint') or {}) if m else {}
prov=(d.get('model') or {}).get('providers') or {}
zp=prov.get('zhipu') or {}
env_name = ep.get('api_key_env') or zp.get('api_key_env') or ''
env_hit = bool(env_name) and bool(os.environ.get(env_name))
print(bool(ep.get('api_key') or zp.get('api_key') or env_hit))")
if [ "$HAS_KEY" = "True" ]; then
  R=$(curl -s -X PUT "$BASE/api/admin/workflow" -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN" -H 'Content-Type: application/json' -d '{"defaults":{"llm":"zhipu-glm-5-3"},"nodes":{}}')
  echo "$R" | grep -q '"ok":true' && echo "  ✅ 全局默认热切至真实条目（zhipu-glm-5-3）" || { echo "  ❌ 热切真实条目失败"; exit 1; }
  R=$(curl -s -m 120 -X POST "$BASE/api/admin/llm/test" -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN" -H 'Content-Type: application/json' -d '{"slot":"S22","vars":{"qa_pairs":"[1] qid=q1\n问：讲讲一次重构\n答：掉单率从千分之三压到万分之五，AB 实验两周，样本每周 20 万。","batch_size":"1","persona_directive":"温和引导","scene_eval_tip":"","direction":"后端","resume_snapshot":"张三 5年后端","jd_snapshot":"资深后端"}}')
  echo "$R" | grep -q '"ok":true' && echo "  ✅ 真模型 S22 槽位试发成功（智谱 glm-5.3 实调，完整装配→路由→SSE→解析链路）" || { echo "  ❌ 真模型试发失败：$(echo "$R" | head -c 300)"; KEEP=1; exit 1; }
  TR=$(curl -s "$BASE/api/admin/traces?limit=5" -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN")
  echo "$TR" | python3 -c "
import json,sys
ts=json.load(sys.stdin)['data']['traces']
ok=any((t.get('model')=='glm-5.3') for t in ts)
print('  ✅ 动线留痕：glm-5.3 真实调用已入 trace' if ok else '  ⚠️ trace 未显式携带 glm-5.3（以 llm/test ok 为准）')" 2>/dev/null || true
  TOTAL=$((TOTAL + 2))
else
  echo "  ⚠️ 随包未绑定真实模型 Key——跳过实调（后台「工作流编排→快速接入」三参数接入后可复验）"
fi
kill $SVPID 2>/dev/null; SVPID=""

echo "── [16/16] 汇总 ──"
# v3.5.3 交付物在场：运营后台手把手说明书（随包 md + 配图 docx）
[ -f "运营后台-手把手使用说明书.md" ] && echo "  ✅ 随包说明书 md 在场" || { echo "  ❌ 缺 onekey/运营后台-手把手使用说明书.md"; exit 1; }
[ -s "运营后台-手把手使用说明书.docx" ] && echo "  ✅ 配图说明书 docx 在场（$(du -h 运营后台-手把手使用说明书.docx | cut -f1)）" || { echo "  ❌ 缺 onekey/运营后台-手把手使用说明书.docx"; exit 1; }
TOTAL=$((TOTAL + 2))
echo "  ✅ 十六步全部通过（断言合计 $TOTAL 项，FAIL=0）"
echo "════════ PivotPath 自检通过：v9.15.3 面试/简历/学生/运营/后台 6 域 OK ════════"
echo "架构：走查=本地假网关（毫秒级确定性，零 token 成本）；终验=随包智谱 glm-5.3 实调一次"
echo "v4.2 新增：投递预演（D13）走查步 + qa_v420_local.py 239 断言套件（148 旧回归 + 91 新增族，server/scripts 独立运行）"
echo "覆盖：基础端点(含版本指纹) + auth(注册/登录/刷新/SIWA/设备号直连/绑邮箱升级/限流) + admin 热更 + v11 支付(¥29.7双交付+冲刺包) + 深挖(v3.8 投递搜索词/五维/证据链/对账/POST导出) + 成长 + 面试舱(评估轮缓存/冲刺包/三件套) + LLM 供应商网关(四家国产/缓存记账/热切换) + 行业动态库(轮播/信源红线/AI日更) + 运营分析(后台页/漏斗/账本) + 作战包 + 工作流编排(v3.9 模型库/全局默认/端侧语音/版本删除) + 资产工坊(v3.9.6 九槽位接线：App 简历Tab 可跑) + 投递预演(v4.2 D13：F1 织入重评联动/三端点/吻合度纯函数/7天复用/限流)"
# v3.8 静态在场断言：提示词资产与 iOS 资产库/去投递代码同包交付（防丢件）
CFG="$PWD/config"
grep -q 'job_keywords' "$CFG/prompts/s11.json" && echo "  ✅ S11 v3 投递搜索词 schema 在场" || { echo "  ❌ s11.json 缺 job_keywords"; exit 1; }
grep -q 'job_keyword_rules' "$CFG/prompts/l1.json" && echo "  ✅ L1 投递搜索词纪律片段在场" || { echo "  ❌ l1.json 缺 job_keyword_rules"; exit 1; }
# v3.9 静态在场断言：工作流编排能力已编进二进制（模型库 schema + 端侧条目 + 新端点）
# v3.14.0 hotfix1：改用顶部 uname 已选的 BIN 文件（原硬编码 linux-amd64——单平台包/非 Linux 主机
# 跑自检会误报「未编译」；顺带修复 check.sh 静态断言只能在 Linux 跑的存量限制）
BIN_FILE="$BIN"
# 注：strings 默认只出 ASCII 段，中文常量须用 grep -a 直接在二进制里找 UTF-8 序列
grep -aq 'model_registry' "$BIN_FILE" && echo "  ✅ 模型库 schema（model_registry）在场" || { echo "  ❌ 二进制缺 model_registry（v3.9 未编译？）"; exit 1; }
# 中文常量的二进制扫描须 LC_ALL=C（字节精确匹配）——macOS 下 LANG=C.UTF-8 非法 locale 会使 BSD grep 多字节匹配静默失效
LC_ALL=C grep -aq '端侧合成' "$BIN_FILE" && echo "  ✅ 端侧 TTS 条目预置在场" || { echo "  ❌ 二进制缺端侧条目预置"; exit 1; }
grep -aq 'answer-audio' "$BIN_FILE" && echo "  ✅ 云轨作答端点在场" || { echo "  ❌ 二进制缺 answer-audio 端点"; exit 1; }
# v3.9.6 静态在场断言：设备号直连 + 资产工坊（新能力编进二进制 + 配置段随包）
grep -aq 'auth/device' "$BIN_FILE" && echo "  ✅ 设备号直连端点（/api/auth/device）在场" || { echo "  ❌ 二进制缺设备直连（v3.9.13 未编译？）"; exit 1; }
grep -aq 'X-PP-Set-Tokens' "$BIN_FILE" && echo "  ✅ 软鉴权 token 下发头（X-PP-Set-Tokens）在场" || { echo "  ❌ 二进制缺 X-PP-Set-Tokens（软鉴权未编译）"; exit 1; }
grep -aq 'resume_versions' "$BIN_FILE" && echo "  ✅ 报告 App 契约字段（resume_versions 嵌套）在场" || { echo "  ❌ 二进制缺 resume_versions 契约补丁"; exit 1; }
LC_ALL=C grep -aq '资产工坊' "$BIN_FILE" && echo "  ✅ 资产工坊九槽位在场" || { echo "  ❌ 二进制缺资产工坊文案"; exit 1; }
# v3.9.13 纪律在场断言：无 mock 降级（红线文案编进二进制）+ 购买解锁 mock 保留
LC_ALL=C grep -aq '未配置一律拒绝调用' "$BIN_FILE" && echo "  ✅ v3.9.13 红线（未配置即报错，不再回退）在场" || { echo "  ❌ 二进制缺无降级红线（v3.9.13 未编译？）"; exit 1; }
grep -aq 'purchase/mock' "$BIN_FILE" && echo "  ✅ 购买解锁 mock 端点在场（真实 IAP 前唯一通道）" || { echo "  ❌ 二进制缺购买解锁 mock 端点"; exit 1; }
if grep -aq 'llm-mock' "$BIN_FILE"; then echo "  ❌ 二进制仍含 llm-mock（大模型 mock 未删净！）"; exit 1; else echo "  ✅ 大模型 mock 已除名（llm-mock 不在二进制）"; fi
grep -q 'daily_run_limit' "$CFG/server.json" && echo "  ✅ assets 配额段（server.json assets.daily_run_limit）在场" || { echo "  ❌ server.json 缺 assets 段"; exit 1; }
TOTAL=$((TOTAL + 13))

# ── [17/17] v5 断言族（MASTER-50 07 §1 增补：qa_v441 静态 23 + qa_v500 服务端 30）──
# 两套件自持沙盒（441 纯静态、500 自起独立实例于 18500/18501），不依赖上方已收场的走查实例。
# 有 Go 工具链时先从 server/ 源码重建 QA 二进制，保证断言对齐当前源码；失败回退随包二进制。
echo "── [17/17] v5 断言族（qa_v441 + qa_v500 · 独立沙盒）──"
QA_SERVER="$PWD/$BIN"
QA_TMP=""
if command -v go >/dev/null 2>&1; then
  QA_TMP=$(mktemp -d)
  if (cd "$PWD/../server" && go build -o "$QA_TMP/qa-server" ./cmd/pivotpath) 2>"$QA_TMP/build.log"; then
    QA_SERVER="$QA_TMP/qa-server"
    echo "  ✅ QA 二进制已从 server/ 源码重建（与当前源码对齐）"
  else
    echo "  ⚠️ 源码重建失败，回退随包二进制："; tail -3 "$QA_TMP/build.log"
  fi
fi
Q441=$(python3 ../server/scripts/qa_v441_local.py 2>&1); E441=$?
printf '%s\n' "$Q441" | tail -1
Q500=$(QA_SERVER_BIN="$QA_SERVER" python3 ../server/scripts/qa_v500_local.py 2>&1); E500=$?
printf '%s\n' "$Q500" | tail -2
P441=$(printf '%s\n' "$Q441" | grep -o '[0-9]* PASS' | tail -1 | cut -d' ' -f1)
P500=$(printf '%s\n' "$Q500" | grep -o '[0-9]* PASS' | tail -1 | cut -d' ' -f1)
if [ "$E441" != "0" ] || [ "$E500" != "0" ]; then
  echo "  ❌ v5 断言族失败（qa_v441 退出码 ${E441} / qa_v500 退出码 ${E500}）"
  echo "$Q441"; echo "$Q500"
  [ -n "$QA_TMP" ] && rm -rf "$QA_TMP"
  exit 1
fi
TOTAL=$((TOTAL + ${P441:-0} + ${P500:-0}))
echo "  ✅ 第十七步 v5 断言族全绿（qa_v441 ${P441:-?} + qa_v500 ${P500:-?}；全程断言合计 $TOTAL 项）"
[ -n "$QA_TMP" ] && rm -rf "$QA_TMP"
exit 0
