#!/bin/bash
# package_r35.sh — v7.1 r35：全局默认/节点覆盖修复交付包。
# 用法：bash qa/v71/package_r35.sh 20261118-r35
set -euo pipefail
TAG="${1:?usage: package_r35.sh 20261118-r35}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PKG="PivotPath-v7.1-core-${TAG}"
WORK="$(dirname "$ROOT")"
STAGE="/tmp/v71pkg-r35/${PKG}"
EXPECTED="59/0/0/95/55/0"

echo "[1/5] stage → $STAGE"
rm -rf /tmp/v71pkg-r35
mkdir -p "$STAGE"
echo "[2/5] copy tree"
rsync -a \
  --exclude '.git' --exclude '.wrangler' --exclude 'qa/evidence' --exclude 'qa-evidence' \
  --exclude 'node_modules' --exclude '.DS_Store' \
  --exclude 'onekey/data/llm_logs' --exclude 'onekey/data/traces' --exclude 'onekey/data/parse-fails' \
  --exclude 'onekey/data/server.log' --exclude 'onekey/data/start.log' --exclude 'onekey/data/server.pid' \
  --exclude 'onekey/data/admin-token.txt' --exclude 'onekey/data/secret.key' \
  --exclude 'onekey/data/pivotpath.db' --exclude 'onekey/data/pivotpath.db-wal' \
  --exclude 'onekey/data/pivotpath.db-shm' --exclude 'onekey/data/pivotpath.db-journal' \
  --exclude 'server/data/llm_logs' --exclude 'server/data/traces' --exclude 'server/data/parse-fails' \
  --exclude 'server/data/server.log' --exclude 'server/data/start.log' --exclude 'server/data/server.pid' \
  --exclude 'server/data/admin-token.txt' --exclude 'server/data/secret.key' \
  --exclude 'server/data/pivotpath.db' --exclude 'server/data/pivotpath.db-wal' \
  --exclude 'server/data/pivotpath.db-shm' --exclude 'server/data/pivotpath.db-journal' \
  --exclude 'server/pivotpath-server-*' --exclude 'server/tmp_mkdb' \
  "$ROOT"/ "$STAGE"/

echo "[2.5/5] clean DB + hard checks"
DB="$ROOT/onekey/data/pivotpath.db"
[ -f "$DB" ] || { echo "FATAL: 缺 clean DB" >&2; exit 1; }
mkdir -p "$STAGE/onekey/data"
sqlite3 "$DB" ".backup '$STAGE/onekey/data/pivotpath.db'"
CHECKS=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  db schema/accounts/key/config/prompts/invites = $CHECKS"
[ "$CHECKS" = "$EXPECTED" ] || { echo "FATAL: clean DB mismatch (want $EXPECTED got $CHECKS)" >&2; exit 1; }
NODES=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM wf_node_models;")
GLOBAL=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM wf_global_default;")
echo "  wf_node_models=$NODES wf_global_default=$GLOBAL"
[ "$NODES" = "0" ] || { echo "FATAL: clean DB 仍有节点硬绑定" >&2; exit 1; }
[ "$GLOBAL" = "0" ] || { echo "FATAL: clean DB 仍有 global default（应符合空默认）" >&2; exit 1; }
AT=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets';")
AR=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM review_assets;")
echo "  review_assets table/rows = $AT/$AR"
[ "$AT" = "1" ] && [ "$AR" = "0" ] || { echo "FATAL: review_assets 应 1/0" >&2; exit 1; }
P1S=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT checksum FROM prompt_versions WHERE slot='P1_REVIEW_EN' AND status='active';")
P2S=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT checksum FROM prompt_versions WHERE slot='P2_REWRITE_EN' AND status='active';")
echo "  prompt defaults P1=$P1S P2=$P2S"
[ "$P1S" = "2df1a45b26e88b5a" ] && [ "$P2S" = "bd1ac5b8939c2168" ] || { echo "FATAL: P1/P2 default checksum mismatch" >&2; exit 1; }

echo "[3/5] sanity"
for f in "server/internal/httpapi/admin_model_routes.go" "server/internal/httpapi/workflow_models.go" \
         "R34-ADMIN-AUDIT.md" "R34-RESUME-FLOW-REGRESSION.md" "R34-CONFIG-MATRIX.csv" \
         "docs/v71-r35-override-evidence.json" \
         "docs/v71-r35-ai-global-1440.png" "docs/v71-r35-ai-override-1440.png" "docs/v71-r35-flow-override-1440.png" "docs/v71-r35-ai-routes-1440.png"; do
  [ -s "$STAGE/$f" ] || { echo "FATAL: 缺 r35 产物 $f" >&2; exit 1; }
done
[ -x "$STAGE/onekey/pivotpath-server-darwin-arm64" ] || { echo "FATAL: 缺 darwin 二进制" >&2; exit 1; }
[ -x "$STAGE/onekey/pivotpath-server-linux-amd64" ] || { echo "FATAL: 缺 linux 二进制" >&2; exit 1; }
for f in "qa/evidence" "onekey/data/admin-token.txt" "onekey/data/secret.key" \
         "onekey/data/pivotpath.db-wal" "onekey/data/pivotpath.db-shm" ".wrangler"; do
  [ -e "$STAGE/$f" ] && { echo "FATAL: excluded content leaked: $f" >&2; exit 1; }
done
if grep -rIl --exclude-dir=.git -E 'ZHIPU_API_KEY=[^"'"'"'< ]{20,}' "$STAGE" >/dev/null 2>&1; then
  echo "FATAL: real API key assignment found" >&2; exit 1
fi

echo "[4/5] zip + sha256"
( cd /tmp/v71pkg-r35 && rm -f "$WORK/${PKG}.zip" && zip -rq "$WORK/${PKG}.zip" "$PKG" )
( cd "$WORK" && shasum -a 256 "${PKG}.zip" > "${PKG}.zip.sha256" )

echo "[5/5] extract verify"
VERIFY="/tmp/v71pkg-r35-verify"; rm -rf "$VERIFY"; mkdir -p "$VERIFY"
( cd "$VERIFY" && unzip -q "$WORK/${PKG}.zip" )
VDB="$VERIFY/$PKG/onekey/data/pivotpath.db"
VCHECKS=$(sqlite3 "$VDB" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
VNODES=$(sqlite3 "$VDB" "SELECT COUNT(*) FROM wf_node_models;")
echo "  extracted db=$VCHECKS node_overrides=$VNODES"
[ "$VCHECKS" = "$EXPECTED" ] && [ "$VNODES" = "0" ] || { echo "FATAL: extract DB verify failed" >&2; exit 1; }
for f in docs/v71-r35-ai-global-1440.png docs/v71-r35-ai-override-1440.png docs/v71-r35-flow-override-1440.png docs/v71-r35-ai-routes-1440.png; do
  [ -s "$VERIFY/$PKG/$f" ] || { echo "FATAL: 解压缺 $f" >&2; exit 1; }
done
( cd "$VERIFY/$PKG/server" && source ../goenv.sh 2>/dev/null || true; go build ./... ) || { echo "FATAL: 解压后 go build 失败" >&2; exit 1; }
echo "  extracted go build ./... OK"
unzip -t "$WORK/${PKG}.zip" >/dev/null
echo "  zip integrity OK"
ls -lh "$WORK/${PKG}.zip" "$WORK/${PKG}.zip.sha256"
cat "$WORK/${PKG}.zip.sha256"
