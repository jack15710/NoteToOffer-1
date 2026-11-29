#!/usr/bin/env bash
# M1 统一冒烟 + 用户视角全动线走查（总交付闸门：全部 PASS 才算交付）
# 用法: ./scripts/smoke.sh   （自动构建→启动→跑全部走查→清理）
set -u
cd "$(dirname "$0")/.."
export PATH=$HOME/go/bin:$PATH
BASE="${PIVOTPATH_BASE:-http://127.0.0.1:18080}"
export PIVOTPATH_ADMIN_TOKEN="${PIVOTPATH_ADMIN_TOKEN:-smoke-admin-token-m1}"
DATA_DIR=$(mktemp -d)
SVPID=""

cleanup() { [ -n "$SVPID" ] && kill $SVPID 2>/dev/null; rm -rf "$DATA_DIR"; }
trap cleanup EXIT

echo "════════ PivotPath M1 冒烟 + 全动线走查 ════════"
echo "── [1/6] 构建 ──"
go build -o "$DATA_DIR/pp-server" ./cmd/pivotpath || { echo "❌ 构建失败"; exit 1; }
echo "  ✅ go build"

echo "── [2/6] 启动（临时数据目录）──"
PIVOTPATH_ADDR="${PIVOTPATH_ADDR:-127.0.0.1:18080}" \
PIVOTPATH_CONFIG="$(pwd)/config" \
PIVOTPATH_DATA="$DATA_DIR" \
PIVOTPATH_ADMIN_TOKEN="$PIVOTPATH_ADMIN_TOKEN" \
"$DATA_DIR/pp-server" > "$DATA_DIR/server.log" 2>&1 &
SVPID=$!
sleep 1.5
if ! curl -s "$BASE/api/health" | grep -q '"ok":true'; then
  echo "❌ 服务未启动："; cat "$DATA_DIR/server.log"; exit 1
fi
echo "  ✅ /api/health"

echo "── [3/6] 基础端点（信封/版本/配置 ETag/304）──"
curl -s "$BASE/api/version" | grep -q '"ok":true' && echo "  ✅ /api/version" || { echo "  ❌ version"; exit 1; }
ET=$(curl -sI "$BASE/api/config/public" | grep -i etag | tr -d '\r' | cut -d' ' -f2)
[ -n "$ET" ] && echo "  ✅ config ETag ($ET)" || { echo "  ❌ ETag 缺失"; exit 1; }
CODE=$(curl -s -o /dev/null -w "%{http_code}" -H "If-None-Match: $ET" "$BASE/api/config/public")
[ "$CODE" = "304" ] && echo "  ✅ If-None-Match → 304" || { echo "  ❌ 304 验证失败: $CODE"; exit 1; }

echo "── [4/10] 走查：admin 配置热更 ──"
bash scripts/walkthrough-admin.sh "$BASE" 2>/dev/null || exit 1

echo "── [5/10] 走查：mock 支付 ──"
bash scripts/walkthrough-commerce.sh "$BASE" 2>/dev/null || exit 1

echo "── [6/10] 走查：深挖两火（M2-B）──"
bash scripts/walkthrough-deepdig.sh "$BASE" 2>/dev/null || exit 1

echo "── [7/10] 走查：成长飞轮（M2-C）──"
bash scripts/walkthrough-growth.sh "$BASE" 2>/dev/null || exit 1

echo "── [8/10] 走查：面试舱（M3：题库/TTS三件套/评估轮/报告门控）──"
bash scripts/walkthrough-interview.sh "$BASE" 2>/dev/null || exit 1

echo "── [9/10] 走查：作战包（M5：调研卡/日历/反问/JD 档案/门控）──"
bash scripts/walkthrough-campaign.sh "$BASE" 2>/dev/null || exit 1

echo "── [10/10] 走查：账号系统（含限流压测，放最后避免耗尽同 IP 配额）──"
bash scripts/walkthrough-auth.sh "$BASE" 2>/dev/null || exit 1

echo "════════ M1+M2+M3+M5(作战包) 全部通过 ════════"
echo "端点清单：health/version/config·public + auth(register/login/refresh/logout/apple/me) + admin(config·server/public/prompts/audit ×3) + paywall(config/entitlements) + purchase/mock + subscriptions/autorenew + deepdig(start/report/export×3/versions) + today(answer/got-it/next) + growth(gaps/curve/reverify) + interview(catalog/sessions/answer/finish/report/audio三件套) + campaign(作战包全量)"
exit 0
