#!/usr/bin/env bash
# 每日漏斗/日报聚合（ETL 幂等，可重跑）；默认算昨天 UTC。
set -euo pipefail
BASE="${PIVOTPATH_BASE:-http://127.0.0.1:18080}"
TOKEN="${PIVOTPATH_ADMIN_TOKEN:?PIVOTPATH_ADMIN_TOKEN required}"
DAY="${1:-$(date -u -d 'yesterday' +%F 2>/dev/null || date -u -v-1d +%F)}"
curl --fail --silent --show-error --max-time 120 \
  -X POST "$BASE/api/admin/analytics/etl" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"day\":\"$DAY\"}"
echo "etl ok: $DAY"
