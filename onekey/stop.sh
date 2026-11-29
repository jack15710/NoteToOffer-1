#!/usr/bin/env bash
# PivotPath 一键停止：优先 data/server.pid，其次按二进制名/端口兜底
set -u
cd "$(cd "$(dirname "$0")" && pwd)"
STOPPED=0

# 1. pid 文件
if [ -f data/server.pid ]; then
  PID=$(cat data/server.pid)
  if kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null
    i=0; while kill -0 "$PID" 2>/dev/null && [ $i -lt 20 ]; do sleep 0.2; i=$((i+1)); done
    kill -9 "$PID" 2>/dev/null
    echo "✅ 已停止（pid ${PID}）"
    STOPPED=1
  fi
  rm -f data/server.pid
fi

# 2. 兜底：按二进制名
if [ "$STOPPED" = "0" ]; then
  PIDS=$(pgrep -f 'pivotpath-server-(darwin|linux)-' 2>/dev/null)
  if [ -n "$PIDS" ]; then
    kill $PIDS 2>/dev/null
    sleep 1
    echo "✅ 已停止（$(echo $PIDS | tr '\n' ' ')）"
    STOPPED=1
  fi
fi

# 3. 兜底：按默认端口
if [ "$STOPPED" = "0" ] && command -v lsof >/dev/null 2>&1; then
  PIDS=$(lsof -ti tcp:18080 2>/dev/null)
  if [ -n "$PIDS" ]; then
    kill $PIDS 2>/dev/null
    sleep 1
    echo "✅ 已停止 18080 端口进程（$(echo $PIDS | tr '\n' ' ')）"
    STOPPED=1
  fi
fi

[ "$STOPPED" = "0" ] && echo "ℹ️  没有发现运行中的 PivotPath 服务"
exit 0
