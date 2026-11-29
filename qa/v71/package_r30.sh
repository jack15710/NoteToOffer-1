#!/bin/bash
# package_r30.sh — 生成 r30 交付包（r29b 基线 + 非学生 SKU StoreKit 商品 ID 改名）。
# 用法：bash qa/v71/package_r30.sh 20261117-r30
# 产物：work/PivotPath-v7.1-core-<tag>.zip + .sha256
#
# 干净库口径：schema 59 / 0 账号 / 0 api_key / 95 config / 55 prompt / 0 invite；
# review_assets 表存在且 0 行；catalog.skus 8 个非学生 SKU 均为 com.notetooffer.app.*，
# gray_invite 为空；库内无 com.pivotpath.* 旧商品 ID。
# 不含 secret.key、admin-token、WAL/SHM、qa evidence、日志、依赖目录、本报告。
set -euo pipefail

TAG="${1:?usage: package_r30.sh 20261117-r30}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PKG="PivotPath-v7.1-core-${TAG}"
WORK="$(dirname "$ROOT")"
STAGE="/tmp/v71pkg-r30/${PKG}"
EXPECTED="59/0/0/95/55/0"

echo "[1/5] stage → $STAGE"
rm -rf /tmp/v71pkg-r30
mkdir -p "$STAGE"

echo "[2/5] copy tree (exclude evidence/logs/secrets/deps/db artifacts)"
rsync -a \
  --exclude '.git' \
  --exclude '.wrangler' \
  --exclude 'INTERVIEW-ENTITLEMENT-v7.1-r26.md' \
  --exclude 'INTERVIEW-ENTITLEMENT-v7.1-r27.md' \
  --exclude 'INTERVIEW-ENTITLEMENT-v7.1-r29.md' \
  --exclude 'INTERVIEW-REVIEW-ASSET-v7.1-r28.md' \
  --exclude 'BRAND-RENAME-v7.1-r29.md' \
  --exclude 'SKU-STOREID-RENAME-v7.1-r30.md' \
  --exclude 'qa/evidence' \
  --exclude 'qa-evidence' \
  --exclude 'node_modules' \
  --exclude '.DS_Store' \
  --exclude 'onekey/data/llm_logs' \
  --exclude 'onekey/data/traces' \
  --exclude 'onekey/data/parse-fails' \
  --exclude 'onekey/data/server.log' \
  --exclude 'onekey/data/start.log' \
  --exclude 'onekey/data/server.pid' \
  --exclude 'onekey/data/admin-token.txt' \
  --exclude 'onekey/data/secret.key' \
  --exclude 'onekey/data/pivotpath.db-wal' \
  --exclude 'onekey/data/pivotpath.db-shm' \
  --exclude 'onekey/data/pivotpath.db-journal' \
  --exclude 'server/data/llm_logs' \
  --exclude 'server/data/traces' \
  --exclude 'server/data/parse-fails' \
  --exclude 'server/data/server.log' \
  --exclude 'server/data/start.log' \
  --exclude 'server/data/server.pid' \
  --exclude 'server/data/admin-token.txt' \
  --exclude 'server/data/secret.key' \
  --exclude 'server/data/pivotpath.db' \
  --exclude 'server/data/pivotpath.db-wal' \
  --exclude 'server/data/pivotpath.db-shm' \
  --exclude 'server/data/pivotpath.db-journal' \
  "$ROOT"/ "$STAGE"/

echo "[2.5/5] clean DB (sqlite .backup) + hard checks"
DB="$ROOT/onekey/data/pivotpath.db"
if [ ! -f "$DB" ]; then echo "FATAL: 缺干净库 $DB" >&2; exit 1; fi
mkdir -p "$STAGE/onekey/data"
sqlite3 "$DB" ".backup '$STAGE/onekey/data/pivotpath.db'"
CLEAN_DB="$STAGE/onekey/data/pivotpath.db"
CHECKS=$(sqlite3 "$CLEAN_DB" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  db schema/accounts/key/config/prompts/invites = $CHECKS"
if [ "$CHECKS" != "$EXPECTED" ]; then
  echo "FATAL: 干净库不符合 r30 干净库验收（期望 $EXPECTED，实际 $CHECKS）" >&2
  exit 1
fi
ASSETS_TABLE=$(sqlite3 "$CLEAN_DB" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets';")
if [ "$ASSETS_TABLE" != "1" ]; then
  echo "FATAL: 干净库缺 review_assets 表（r28 schema 59）" >&2
  exit 1
fi
ASSETS_ROWS=$(sqlite3 "$CLEAN_DB" "SELECT COUNT(*) FROM review_assets;")
echo "  review_assets rows = $ASSETS_ROWS"
if [ "$ASSETS_ROWS" != "0" ]; then
  echo "FATAL: 干净库 review_assets 应为 0 行（实际 $ASSETS_ROWS）" >&2
  exit 1
fi
# r30：干净库里不允许残留旧商品 ID；catalog.skus 的 8 个非学生 SKU 必须是新 ID，gray_invite 为空。
OLD_IDS=$(sqlite3 "$CLEAN_DB" "SELECT COUNT(*) FROM config_items WHERE value_json LIKE '%com.pivotpath.%';")
echo "  legacy com.pivotpath.* rows = $OLD_IDS"
if [ "$OLD_IDS" != "0" ]; then
  echo "FATAL: 干净库仍含旧商品 ID com.pivotpath.*（r30 未改名）" >&2
  exit 1
fi
NEW_IDS=$(sqlite3 "$CLEAN_DB" "SELECT COUNT(*) FROM json_each(json_extract((SELECT value_json FROM config_items WHERE key='catalog.skus'),'\$')) WHERE json_extract(value,'\$.store_product_id') LIKE 'com.notetooffer.app.%';")
GRAY_EMPTY=$(sqlite3 "$CLEAN_DB" "SELECT COUNT(*) FROM json_each(json_extract((SELECT value_json FROM config_items WHERE key='catalog.skus'),'\$')) WHERE json_extract(value,'\$.id')='gray_invite' AND json_extract(value,'\$.store_product_id')='';")
echo "  catalog.skus new non-student ids = $NEW_IDS ; gray_invite empty = $GRAY_EMPTY"
if [ "$NEW_IDS" != "8" ] || [ "$GRAY_EMPTY" != "1" ]; then
  echo "FATAL: catalog.skus 商品 ID 不符合 r30 映射（期望 new=8 / gray_empty=1）" >&2
  exit 1
fi

echo "[3/5] sanity: no secrets / no evidence / no WAL"
LEAK=0
for f in "qa/evidence" "onekey/data/admin-token.txt" "onekey/data/secret.key" \
         "onekey/data/pivotpath.db-wal" "onekey/data/pivotpath.db-shm"; do
  if [ -e "$STAGE/$f" ]; then echo "FATAL: excluded content leaked: $f" >&2; LEAK=1; fi
done
if [ "$LEAK" -ne 0 ]; then exit 1; fi
if grep -rIl --exclude-dir=.git -E 'ZHIPU_API_KEY=[^"'"'"'< ]{20,}' "$STAGE" >/dev/null 2>&1; then
  echo "FATAL: real API key assignment found in package" >&2
  exit 1
fi

echo "[4/5] zip + sha256"
( cd /tmp/v71pkg-r30 && rm -f "$WORK/${PKG}.zip" && zip -rq "$WORK/${PKG}.zip" "$PKG" )
( cd "$WORK" && shasum -a 256 "${PKG}.zip" > "${PKG}.zip.sha256" )

echo "[5/5] verify extract + clean DB again"
VERIFY="/tmp/v71pkg-r30-verify"
rm -rf "$VERIFY"
mkdir -p "$VERIFY"
( cd "$VERIFY" && unzip -q "$WORK/${PKG}.zip" )
VERIFY_DB="$VERIFY/$PKG/onekey/data/pivotpath.db"
VERIFY_CHECKS=$(sqlite3 "$VERIFY_DB" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  extracted db = $VERIFY_CHECKS"
if [ "$VERIFY_CHECKS" != "$EXPECTED" ]; then
  echo "FATAL: 解压复验失败（期望 $EXPECTED，实际 $VERIFY_CHECKS）" >&2
  exit 1
fi
VERIFY_ASSETS=$(sqlite3 "$VERIFY_DB" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets';")
VERIFY_ASSETS_ROWS=$(sqlite3 "$VERIFY_DB" "SELECT CASE WHEN (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets')=1 THEN (SELECT COUNT(*) FROM review_assets) ELSE -1 END;")
echo "  extracted review_assets table/rows = $VERIFY_ASSETS/$VERIFY_ASSETS_ROWS"
if [ "$VERIFY_ASSETS" != "1" ] || [ "$VERIFY_ASSETS_ROWS" != "0" ]; then
  echo "FATAL: 解压复验 review_assets 不符合（期望 table=1, rows=0）" >&2
  exit 1
fi
VERIFY_OLD=$(sqlite3 "$VERIFY_DB" "SELECT COUNT(*) FROM config_items WHERE value_json LIKE '%com.pivotpath.%';")
VERIFY_NEW=$(sqlite3 "$VERIFY_DB" "SELECT COUNT(*) FROM json_each(json_extract((SELECT value_json FROM config_items WHERE key='catalog.skus'),'\$')) WHERE json_extract(value,'\$.store_product_id') LIKE 'com.notetooffer.app.%';")
echo "  extracted legacy/new ids = $VERIFY_OLD/$VERIFY_NEW"
if [ "$VERIFY_OLD" != "0" ] || [ "$VERIFY_NEW" != "8" ]; then
  echo "FATAL: 解压复验商品 ID 不符合（期望 0/8）" >&2
  exit 1
fi
unzip -t "$WORK/${PKG}.zip" >/dev/null
echo "  zip integrity OK"
ls -lh "$WORK/${PKG}.zip" "$WORK/${PKG}.zip.sha256"
cat "$WORK/${PKG}.zip.sha256"
