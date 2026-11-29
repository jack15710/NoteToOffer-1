#!/usr/bin/env bash
# v9.15.3 干净交付包：迁移干净库 → 复制仓库（排除测试产物）→ zip + sha256 → 解压重建验证。
# 用法：bash qa/v9153/package.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
STAMP="${1:-$(date +%Y%m%d-%H%M)}"
NAME="PivotPath-v9.15.3-student-edition-${STAMP}-full"
STAGE="/tmp/_pkg_v9153/${NAME}"

echo "== 1. 迁移干净库到 schema 53（0 账号） =="
TMPD=$(mktemp -d)
cp -R onekey/data/. "$TMPD/"
PORT=18088
( PIVOTPATH_ADDR=127.0.0.1:$PORT PIVOTPATH_CONFIG="$ROOT/onekey/config" PIVOTPATH_DATA="$TMPD" \
  PIVOTPATH_ADMIN_TOKEN="$(cat onekey/data/admin-token.txt)" ./onekey/pivotpath-server-darwin-arm64 > /tmp/pkg_migrate.log 2>&1 & echo $! > /tmp/pkg_migrate.pid )
for i in $(seq 1 40); do curl -s -m 1 "http://127.0.0.1:$PORT/api/health" | grep -q '"ok":true' && break; sleep 0.5; done
curl -s "http://127.0.0.1:$PORT/api/health" | grep -q '"ok":true' || { echo "❌ 迁移实例启动失败"; cat /tmp/pkg_migrate.log; exit 1; }
kill -TERM "$(cat /tmp/pkg_migrate.pid)" 2>/dev/null || true
sleep 2
VER=$(sqlite3 "$TMPD/pivotpath.db" "select max(version) from schema_migrations;")
ACC=$(sqlite3 "$TMPD/pivotpath.db" "select count(*) from accounts;")
DIG=$(sqlite3 "$TMPD/pivotpath.db" "select count(*) from deep_digs;")
echo "  schema=$VER accounts=$ACC digs=$DIG"
[ "$VER" = "53" ] || { echo "❌ 迁移版本不是 53"; exit 1; }
[ "$ACC" = "0" ] || { echo "❌ 干净库有账号"; exit 1; }
[ "$DIG" = "0" ] || { echo "❌ 干净库有深挖"; exit 1; }
cp "$TMPD/pivotpath.db" onekey/data/pivotpath.db
rm -rf "$TMPD"

echo "== 2. 复制仓库（排除测试产物） =="
rm -rf "/tmp/_pkg_v9153"
mkdir -p "$STAGE"
rsync -a --exclude '.DS_Store' --exclude '__pycache__' --exclude 'node_modules' \
  --exclude 'qa/playwright/test-results' --exclude 'onekey/check-failure-报告.txt' \
  --exclude 'server/pivotpath-server-*' \
  ./ "$STAGE/"

echo "== 3. 解压即用的检查 =="
[ -x "$STAGE/onekey/pivotpath-server-darwin-arm64" ] || { echo "❌ 缺少服务端二进制"; exit 1; }
[ -f "$STAGE/ios/PivotPath.xcodeproj/project.pbxproj" ] || { echo "❌ 缺少 iOS 工程"; exit 1; }
[ -f "$STAGE/onekey/data/pivotpath.db" ] || { echo "❌ 缺少干净库"; exit 1; }
[ -f "$STAGE/TEST-REPORT-v9.15.3.md" ] || { echo "❌ 缺少测试报告"; exit 1; }

echo "== 4. 打包 =="
cd /tmp/_pkg_v9153
rm -f "$NAME.zip" "$NAME.zip.sha256"
zip -qr "$NAME.zip" "$NAME"
shasum -a 256 "$NAME.zip" > "$NAME.zip.sha256"
SIZE=$(du -h "$NAME.zip" | cut -f1)
echo "  $NAME.zip ($SIZE)"
cp "$NAME.zip" "$NAME.zip.sha256" "$ROOT/../"

echo "== 5. 解压重建验证（go build + 干净库启动） =="
VD=$(mktemp -d)
unzip -q "$NAME.zip" -d "$VD"
( cd "$VD/$NAME/server" && source ../goenv.sh && go build ./... ) || { echo "❌ 解压后 go build 失败"; exit 1; }
echo "  go build ./... OK"
PORT=18089
( cd "$VD/$NAME" && PIVOTPATH_ADDR=127.0.0.1:$PORT PIVOTPATH_CONFIG="$PWD/onekey/config" PIVOTPATH_DATA="$PWD/onekey/data" \
   PIVOTPATH_ADMIN_TOKEN=verifytok ./onekey/pivotpath-server-darwin-arm64 > /tmp/pkg_verify.log 2>&1 & echo $! > /tmp/pkg_verify.pid )
for i in $(seq 1 40); do curl -s -m 1 "http://127.0.0.1:$PORT/api/health" | grep -q '"ok":true' && break; sleep 0.5; done
curl -s "http://127.0.0.1:$PORT/api/health" | grep -q '"ok":true' || { echo "❌ 解压后启动失败"; cat /tmp/pkg_verify.log; exit 1; }
curl -s "http://127.0.0.1:$PORT/api/admin/config/server" -H 'Authorization: Bearer verifytok' >/dev/null
ACC2=$(sqlite3 "$VD/$NAME/onekey/data/pivotpath.db" "select count(*) from accounts;")
echo "  health OK; 解压后数据库账号数=$ACC2"
kill -TERM "$(cat /tmp/pkg_verify.pid)" 2>/dev/null || true
rm -rf "$VD"
[ "$ACC2" = "0" ] || { echo "❌ 解压后库被启动污染"; exit 1; }

echo "== ✅ 包完成：$ROOT/../$NAME.zip =="
