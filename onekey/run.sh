#!/usr/bin/env bash
# ═══════════════════════════════════════════════════════════════
#  PivotPath 一键启动 · v4.5.0（服务端指纹沿用 v4.2.0）
#  用法:  ./run.sh            （默认端口 18080）
#         ./run.sh 18081      （指定端口）
#  停止:  Ctrl-C（优雅退出） 或 另开终端 ./stop.sh
# ═══════════════════════════════════════════════════════════════
set -u
cd "$(cd "$(dirname "$0")" && pwd)"

PORT="${1:-18080}"
BIND="${PIVOTPATH_BIND:-0.0.0.0}"   # v3.9.6 默认监听全网卡：iPhone 真机同 Wi-Fi 直连；只想本机用可 PIVOTPATH_BIND=127.0.0.1 ./run.sh
BASE="http://127.0.0.1:$PORT"
DATA="$PWD/data"

# ── 1. 按系统选二进制 ─────────────────────────────────────────
case "$(uname -sm)" in
  "Darwin arm64")  BIN="pivotpath-server-darwin-arm64" ;;
  "Darwin x86_64") BIN="pivotpath-server-darwin-amd64" ;;
  "Linux x86_64")  BIN="pivotpath-server-linux-amd64" ;;
  *) echo "❌ 不支持的系统: $(uname -sm)（本包含 darwin/arm64、darwin/amd64、linux/amd64）"; exit 1 ;;
esac
BIN_PATH="$PWD/$BIN"
if [ ! -f "$BIN_PATH" ]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "❌ 缺少二进制 ${BIN}，且当前没有 Go 工具链。"
    echo "   本源码包未附预编译二进制；请安装 Go ≥ 1.23，或使用包含对应平台二进制的正式发布包。"
    exit 1
  fi
  echo "ℹ️ 未找到 ${BIN}，正在用仓库 server/ 源码构建（首次构建需要 Go 模块依赖可用）..."
  ROOT_DIR="$(cd "$PWD/.." && pwd)"
  if ! (cd "$ROOT_DIR/server" && go build -o "$BIN_PATH" ./cmd/pivotpath); then
    echo "❌ 服务端构建失败。请检查 Go ≥ 1.23、模块网络/缓存及 server/go.mod。"
    exit 1
  fi
fi
chmod +x "$BIN_PATH" 2>/dev/null

# macOS Gatekeeper：清除下载隔离标记（Finder 双击解压会带上，导致"无法验证开发者"被拦）
if [ "$(uname -s)" = "Darwin" ] && command -v xattr >/dev/null 2>&1; then
  xattr -d com.apple.quarantine "$BIN" 2>/dev/null
  xattr -d com.apple.quarantine "$0"   2>/dev/null
fi

# ── 2. 端口占用检查（r91）：18080 被旧进程占着就杀掉，再启动 ──────────
# 旧版这里直接"已在运行"退出，于是旧版本二进制一直占着端口、新包永远起不来。
port_pids() {
  if command -v lsof >/dev/null 2>&1; then
    lsof -nP -iTCP:"$PORT" -sTCP:LISTEN -t 2>/dev/null || true
  else
    # 没有 lsof 时退回 pidfile（run.sh 自己写的）
    if [ -f "$DATA/server.pid" ]; then cat "$DATA/server.pid" 2>/dev/null; fi
  fi
}

OLD_PIDS="$(port_pids)"
if [ -n "$OLD_PIDS" ]; then
  echo "⚠️  端口 $PORT 已被占用（PID: $(echo $OLD_PIDS | tr '\n' ' ')），先停止旧进程…"
  # 先礼后兵：TERM → 等 5s → 仍在则 KILL
  kill $OLD_PIDS 2>/dev/null || true
  for _ in $(seq 1 20); do
    sleep 0.25
    [ -z "$(port_pids)" ] && break
  done
  STILL="$(port_pids)"
  if [ -n "$STILL" ]; then
    echo "⚠️  旧进程未退出，强制结束（PID: $(echo $STILL | tr '\n' ' ')）"
    kill -9 $STILL 2>/dev/null || true
    sleep 0.5
  fi
  if [ -n "$(port_pids)" ]; then
    echo "❌ 端口 $PORT 仍被占用，请手动检查：lsof -nP -iTCP:$PORT -sTCP:LISTEN"
    exit 1
  fi
  echo "✅ 端口 $PORT 已释放"
  rm -f "$DATA/server.pid" 2>/dev/null || true
fi

# ── 3. 启动 ───────────────────────────────────────────────────
mkdir -p "$DATA"
echo "🚀 启动 PivotPath（${BIN} · ${BIND}:${PORT}）..."
PIVOTPATH_ADDR="$BIND:$PORT" \
PIVOTPATH_CONFIG="$PWD/config" \
PIVOTPATH_DATA="$DATA" \
"$BIN_PATH" > "$DATA/server.log" 2>&1 &
PID=$!
echo "$PID" > "$DATA/server.pid"

# ── 4. 健康轮询（最多 10 秒）──────────────────────────────────
OK=0
i=0
while [ $i -lt 40 ]; do
  if curl -s -m 1 "$BASE/api/health" 2>/dev/null | grep -q '"ok":true'; then OK=1; break; fi
  if ! kill -0 $PID 2>/dev/null; then break; fi
  sleep 0.25; i=$((i+1))
done

if [ "$OK" != "1" ]; then
  echo "❌ 启动失败（最近日志如下，完整日志: data/server.log）"
  tail -20 "$DATA/server.log" 2>/dev/null
  echo "💡 排查：① 端口被占 → 换端口 ./run.sh $((PORT+1))   ② 权限问题 → chmod +x $BIN"
  kill $PID 2>/dev/null
  exit 1
fi

# ── 5. 信息面板 ───────────────────────────────────────────────
VER=$(curl -s "$BASE/api/version" | python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('data',{}).get('version','?'))" 2>/dev/null || echo "?")
TOKEN="(未读取)"
[ -f "$DATA/admin-token.txt" ] && TOKEN="$(cat "$DATA/admin-token.txt")"
LAN_TIP=""
if [ "$BIND" = "0.0.0.0" ]; then
  LAN_IP=$(ipconfig getifaddr en0 2>/dev/null || hostname -I 2>/dev/null | awk '{print $1}')
  [ -n "$LAN_IP" ] && LAN_TIP="║  真机访问  : http://$LAN_IP:$PORT  （iPhone 连同一 Wi-Fi；App 默认已指向固定 IP，路由器不改网段则免配置）"
fi
cat <<EOF

╔══════════════════════════════════════════════════════════════╗
║  ✅ PivotPath 服务已就绪                                       ║
╠══════════════════════════════════════════════════════════════╣
║  版本      : $VER
║  地址      : $BASE
║  健康检查  : $BASE/api/health
║  管理台    : 需 Bearer token（见下）
║  admin token : $TOKEN
║             （保存在 data/admin-token.txt，重启不变）
║  数据目录  : $DATA
║  运行日志  : $DATA/server.log
╠══════════════════════════════════════════════════════════════╣
║  快速验证:  curl -s $BASE/api/health
║  全量自检:  另开终端运行 ./check.sh（约 396 项断言·十六步）
║  停止服务:  Ctrl-C  或  ./stop.sh
║  iOS 对接:  模拟器直接填 $BASE 即可
$LAN_TIP
╚══════════════════════════════════════════════════════════════╝
EOF
echo "（服务前台运行中，按 Ctrl-C 优雅停止；日志同时写入 data/server.log）"
wait $PID 2>/dev/null
echo "👋 PivotPath 已停止"
exit 0
