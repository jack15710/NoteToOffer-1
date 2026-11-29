#!/bin/bash
# package_r32b.sh — v7.1 r32b 交付包（r32 基线 + 英文默认 Review + 去 v7.1 文案 + 干净 light 截图）。
# 用法：bash qa/v71/package_r32b.sh 20261118-r32b
# 产物：work/PivotPath-v7.1-core-<tag>.zip + .sha256
#
# 干净库口径：schema 59 / 0 账号 / 0 api_key / 95 config / 55 prompt / 0 invite；
# review_assets 表存在且 0 行；不含 secret.key、admin-token、WAL/SHM、qa evidence、日志、依赖目录。
set -euo pipefail

TAG="${1:?usage: package_r32b.sh 20261118-r32b}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PKG="PivotPath-v7.1-core-${TAG}"
WORK="$(dirname "$ROOT")"
STAGE="/tmp/v71pkg-r32b/${PKG}"
EXPECTED="59/0/0/95/55/0"

echo "[1/5] stage → $STAGE"
rm -rf /tmp/v71pkg-r32b
mkdir -p "$STAGE"

echo "[2/5] copy tree (exclude evidence/logs/secrets/deps/db artifacts)"
rsync -a \
  --exclude '.git' \
  --exclude '.wrangler' \
  --exclude 'INTERVIEW-ENTITLEMENT-v7.1-r26.md' \
  --exclude 'INTERVIEW-ENTITLEMENT-v7.1-r27.md' \
  --exclude 'INTERVIEW-REVIEW-ASSET-v7.1-r28.md' \
  --exclude 'BRAND-RENAME-v7.1-r29.md' \
  --exclude 'I18N-v7.1-r31.md' \
  --exclude 'THEME-v7.1-r32.md' \
  --exclude 'THEME-v7.1-r32b.md' \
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
  --exclude 'onekey/data/pivotpath.db' \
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
CHECKS=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  db schema/accounts/key/config/prompts/invites = $CHECKS"
if [ "$CHECKS" != "$EXPECTED" ]; then
  echo "FATAL: 干净库不符合 r31 验收（期望 $EXPECTED，实际 $CHECKS）" >&2
  exit 1
fi
ASSETS_TABLE=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets';")
ASSETS_ROWS=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM review_assets;")
echo "  review_assets table/rows = $ASSETS_TABLE/$ASSETS_ROWS"
if [ "$ASSETS_TABLE" != "1" ] || [ "$ASSETS_ROWS" != "0" ]; then
  echo "FATAL: review_assets 应为 table=1/rows=0" >&2
  exit 1
fi

echo "[3/5] sanity: i18n resources + no secrets / no evidence / no WAL"
for f in "ios/PivotPath/Resources/Localization/en.json" "ios/PivotPath/Resources/Localization/zh-Hans.json" \
         "ios/PivotPath/Resources/en.lproj/InfoPlist.strings" "ios/PivotPath/Resources/zh-Hans.lproj/InfoPlist.strings"; do
  if [ ! -s "$STAGE/$f" ]; then echo "FATAL: 缺 i18n 资源 $f" >&2; exit 1; fi
done
python3 - "$STAGE" <<'PY'
import json,sys,pathlib
stage=pathlib.Path(sys.argv[1]); loc=stage/'ios/PivotPath/Resources/Localization'
en=json.loads((loc/'en.json').read_text()); zh=json.loads((loc/'zh-Hans.json').read_text())
assert en and zh, 'empty localization table'
assert set(en)==set(zh), 'en/zh key mismatch'
assert all(v for v in en.values()), 'en table has empty value'
assert not any(__import__('re').search(r'[\u4e00-\u9fff]', v) for v in en.values()), 'en table contains CJK'
print(f'  i18n keys en={len(en)} zh={len(zh)}')
PY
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
( cd /tmp/v71pkg-r32b && rm -f "$WORK/${PKG}.zip" && zip -rq "$WORK/${PKG}.zip" "$PKG" )
( cd "$WORK" && shasum -a 256 "${PKG}.zip" > "${PKG}.zip.sha256" )

echo "[5/5] verify extract + clean DB again"
VERIFY="/tmp/v71pkg-r32b-verify"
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
VERIFY_ASSETS_ROWS=$(sqlite3 "$VERIFY_DB" "SELECT CASE WHEN (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets')=1 THEN (SELECT COUNT(*) FROM review_assets) ELSE -1 END;")
echo "  extracted review_assets rows = $VERIFY_ASSETS_ROWS"
if [ "$VERIFY_ASSETS_ROWS" != "0" ]; then echo "FATAL: 解压复验 review_assets 不符合（期望 0）" >&2; exit 1; fi
for f in docs/v71-theme2-home-light.png docs/v71-theme2-review-light.png \
         docs/v71-theme2-jobs-light.png docs/v71-theme2-job-detail-light.png \
         docs/v71-theme2-brag-light.png docs/v71-theme2-invite-light.png \
         docs/v71-theme2-paywall-light.png docs/v71-theme2-appearance-light.png \
         docs/v71-theme2-language-light.png; do
  if [ ! -s "$VERIFY/$PKG/$f" ]; then echo "FATAL: 解压复验缺 r32b 截图 $f" >&2; exit 1; fi
done
if ! grep -q 'inputMode: V71InputMode = .english' "$VERIFY/$PKG/ios/PivotPath/Features/Resume/ReviewFlowV71View.swift"; then
  echo "FATAL: Review 输入默认不是 English" >&2; exit 1
fi
python3 - "$VERIFY/$PKG" <<'PY2'
import json,sys,pathlib
root=pathlib.Path(sys.argv[1])/'ios/PivotPath/Resources/Localization'
en=json.loads((root/'en.json').read_text()); zh=json.loads((root/'zh-Hans.json').read_text())
k='V7.1 review generation'
assert en.get(k)=='AI review', en.get(k)
assert zh.get(k)=='AI 评审', zh.get(k)
assert en.get('v7.1 tools')=='AI tools'
assert zh.get('v7.1 tools')=='AI 工具'
assert 'for US roles' not in en.get('Keep the report in Chinese (panel opinions, questions, interview prep) and the final resume in English for US roles.','')
print('  r32b copy checks OK: AI review / AI 评审, no v7.1, no US roles')
PY2
if ! grep -q "accentText" "$VERIFY/$PKG/ios/PivotPath/Core/Theme.swift"; then
  echo "FATAL: Theme.swift 缺语义 accentText token" >&2; exit 1
fi
if [ ! -s "$VERIFY/$PKG/ios/PivotPath/Core/Appearance.swift" ]; then
  echo "FATAL: 缺 Appearance.swift" >&2; exit 1
fi
unzip -t "$WORK/${PKG}.zip" >/dev/null
echo "  zip integrity OK"
ls -lh "$WORK/${PKG}.zip" "$WORK/${PKG}.zip.sha256"
cat "$WORK/${PKG}.zip.sha256"
