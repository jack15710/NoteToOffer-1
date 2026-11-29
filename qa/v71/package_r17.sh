#!/bin/bash
# package_r17.sh — 生成 r12 交付包（排除证据/日志/密钥/依赖目录）。
# 用法：bash qa/v71/package_r17.sh <version-tag>
# 产物：work/PivotPath-v7.1-core-<tag>.zip + .sha256
set -euo pipefail

TAG="${1:?usage: package_r17.sh 20261116-r17}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PKG="PivotPath-v7.1-core-${TAG}"
WORK="$(dirname "$ROOT")"
STAGE="/tmp/v71pkg-r17/${PKG}"

echo "[1/5] stage → $STAGE"
rm -rf /tmp/v71pkg-r17
mkdir -p "$STAGE"

echo "[2/5] copy tree (exclude evidence/logs/secrets/deps)"
rsync -a \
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
  --exclude 'onekey/data/pivotpath.db-journal' \
  "$ROOT"/ "$STAGE"/

echo "[2.5/5] clean DB (sqlite .backup) + hard checks"
DB="$ROOT/onekey/data/pivotpath.db"
if [ ! -f "$DB" ]; then echo "FATAL: 缺干净库 $DB" >&2; exit 1; fi
mkdir -p "$STAGE/onekey/data"
sqlite3 "$DB" ".backup '$STAGE/onekey/data/pivotpath.db'"
CHECKS=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  db schema/accounts/key/config/prompts/invites = $CHECKS"
if [ "$CHECKS" != "55/0/0/83/54/0" ]; then
  echo "FATAL: 干净库不符合 r17 验收（期望 55/0/0/83/54/0，实际 $CHECKS）" >&2
  exit 1
fi

echo "[3/5] sanity: no secrets / no evidence"
if [ -e "$STAGE/qa/evidence" ] || [ -e "$STAGE/onekey/data/admin-token.txt" ] || [ -e "$STAGE/onekey/data/secret.key" ]; then
  echo "FATAL: excluded content leaked into stage" >&2
  exit 1
fi
if grep -rIl --exclude-dir=.git -E 'ZHIPU_API_KEY=[^"'"'"'< ]{20,}' "$STAGE" >/dev/null 2>&1; then
  echo "FATAL: real API key assignment found in package" >&2
  exit 1
fi

if [ -e "$STAGE/onekey/data/pivotpath.db-wal" ] || [ -e "$STAGE/onekey/data/pivotpath.db-shm" ]; then
  echo "FATAL: stage 里残留 WAL/SHM" >&2
  exit 1
fi

echo "[4/5] zip"
( cd /tmp/v71pkg-r17 && rm -f "$WORK/${PKG}.zip" && zip -rq "$WORK/${PKG}.zip" "$PKG" )
( cd "$WORK" && shasum -a 256 "${PKG}.zip" > "${PKG}.zip.sha256" )

echo "[5/5] done"
ls -lh "$WORK/${PKG}.zip" "$WORK/${PKG}.zip.sha256"
