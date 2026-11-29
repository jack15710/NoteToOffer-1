#!/usr/bin/env bash
# repro_db_pool_hang.sh — PivotPath v7.1 连接池挂起复现/回归（QA 工具，不参与产品构建）。
#
# 启动一个干净的本地 SQLite 测试服务，重复首页/状态/历史/岗位请求，验证：
#   - /api/health、/api/auth/device、/api/home/status 在压测后仍能返回（无永久挂起）；
#   - 连接池不被占满（脚本只依赖 HTTP 行为；必要时失败会自动 SIGQUIT 抓 goroutine dump）。
#
# 用法：
#   bash qa/v71/repro_db_pool_hang.sh
#   REQUESTS=500 CONCURRENCY=16 PORT=18099 bash qa/v71/repro_db_pool_hang.sh
#
# 注意：旧版本（v7.1 r24）在 REQUESTS=200 CONCURRENCY=8 下即可稳定挂起：
#   4 条 SQLite 连接被“持 rows 等第二条连接”的 Tier 调用占满，
#   /api/auth/device 与 /api/home/status 永久等待，/api/health 仍 200。
# 根因与修复见 qa/v71/db-pool-audit.md。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PORT="${PORT:-18099}"
REQUESTS="${REQUESTS:-300}"
CONCURRENCY="${CONCURRENCY:-12}"
TIMEOUT="${TIMEOUT:-8}"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/pp-dbpool.XXXXXX")"
SRV_PID=""
cleanup() {
  if [[ -n "$SRV_PID" ]] && kill -0 "$SRV_PID" 2>/dev/null; then
    kill "$SRV_PID" 2>/dev/null || true
    wait "$SRV_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT

echo "== build server =="
(cd "$ROOT/server" && go build -o "$TMP/pivotpath-server" ./cmd/pivotpath)

echo "== start clean sqlite server on 127.0.0.1:$PORT (data=$TMP/data) =="
(
  cd "$ROOT/server"
  PIVOTPATH_SEED=off "$TMP/pivotpath-server" \
    -addr "127.0.0.1:$PORT" -config config -data "$TMP/data" \
    >"$TMP/server.log" 2>&1
) &
SRV_PID=$!

for _ in $(seq 1 60); do
  if curl -fsS -m 1 "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1; then
    break
  fi
  if ! kill -0 "$SRV_PID" 2>/dev/null; then
    echo "FAIL: 服务启动失败"; tail -50 "$TMP/server.log"; exit 1
  fi
  sleep 0.5
done
curl -fsS -m 3 "http://127.0.0.1:$PORT/api/health" >/dev/null || { echo "FAIL: health 未就绪"; tail -50 "$TMP/server.log"; exit 1; }

set +e
python3 "$ROOT/qa/v71/db_pool_soak.py" \
  --base-url "http://127.0.0.1:$PORT" \
  --requests "$REQUESTS" --concurrency "$CONCURRENCY" --timeout "$TIMEOUT" \
  --device-id "repro-db-pool-$$"
RC=$?
set -e

if [[ $RC -ne 0 ]]; then
  echo
  echo "== 压测失败：发送 SIGQUIT 抓取 goroutine dump（服务端退出） =="
  kill -QUIT "$SRV_PID" 2>/dev/null || true
  sleep 1
  echo "server.log: $TMP/server.log"
  grep -n "goroutine .*\[" "$TMP/server.log" | head -20 || true
  echo "--- 关键栈（database/sql conn / entitlements.Tier）---"
  grep -n -A 6 -B 2 "database/sql.(\*DB).conn" "$TMP/server.log" | head -80 || true
  exit "$RC"
fi

echo
echo "PASS: 连接池无挂起（server.log: $TMP/server.log）"
