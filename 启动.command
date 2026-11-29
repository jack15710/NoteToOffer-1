#!/bin/bash
# PivotPath 一键启动（双击即可；服务端常驻后台）
# 可选参数：端口，默认 18080。例：./启动.command 18081
cd "$(dirname "$0")"
PORT="${1:-18080}"
LOG="onekey/data/start.log"
mkdir -p onekey/data
# 换版本纪律：先停旧进程，确保新二进制生效
./onekey/stop.sh >/dev/null 2>&1 || true
nohup ./onekey/run.sh "$PORT" > "$LOG" 2>&1 &
printf 'PivotPath starting on port %s ...\n' "$PORT"
for i in $(seq 1 40); do
  if curl -s -m 1 "http://127.0.0.1:$PORT/api/health" 2>/dev/null | grep -q '"ok":true'; then
    TOKEN="$(cat onekey/data/admin-token.txt 2>/dev/null || echo '(见 onekey/data/admin-token.txt)')"
    echo "✅ 服务已启动：http://127.0.0.1:$PORT"
    echo "   管理台：http://127.0.0.1:$PORT/admin"
    echo "   admin token：$TOKEN"
    echo "   日志：onekey/data/server.log"
    open "http://127.0.0.1:$PORT/admin" 2>/dev/null || true
    echo
    read -n 1 -s -r -p "按任意键关闭此窗口（服务继续运行）…"
    exit 0
  fi
  sleep 0.5
done
echo "❌ 启动超时，最近日志："
tail -30 onekey/data/server.log 2>/dev/null
read -n 1 -s -r -p "按任意键关闭…"
