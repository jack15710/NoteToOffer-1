#!/bin/bash
# package_r42.sh — v7.1 r42 真机 Debug 地址/ATS 修复。
# 用法：bash qa/v71/package_r42.sh 20261118-r42
# 干净库口径：schema 59 / 0 账号 / 0 api_key / 95 config / 55 prompt / 0 invite；
# 8 张学生 v2 表存在且 0 行；student_review_runs.input_language 已迁移。
set -euo pipefail

TAG="${1:?usage: package_r42.sh 20261118-r42}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PKG="PivotPath-v7.1-core-${TAG}"
WORK="$(dirname "$ROOT")"
STAGE="/tmp/v71pkg-r42/${PKG}"
EXPECTED="59/0/0/95/55/0"
STUDENT_TABLES="student_resume_snapshots student_review_runs student_review_submissions student_roundtable_runs student_rewrite_runs student_resume_history student_review_assets student_variant_runs"

echo "[1/6] stage → $STAGE"
rm -rf /tmp/v71pkg-r42
mkdir -p "$STAGE"

echo "[2/6] copy tree (exclude evidence/logs/secrets/deps/db artifacts)"
rsync -a \
  --exclude '.git' \
  --exclude '.wrangler' \
  --exclude '.DS_Store' \
  --exclude 'qa/evidence' \
  --exclude 'qa-evidence' \
  --exclude 'node_modules' \
  --exclude '__pycache__' \
  --exclude '*.pyc' \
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

echo "[2.5/6] clean DB + hard checks"
CLEAN_DB="${CLEAN_DB:-$WORK/PivotPath-v7.1-core-20261118-r40/onekey/data/pivotpath.db}"
DB="$CLEAN_DB"
if [ ! -f "$DB" ]; then echo "FATAL: 缺干净库 $DB" >&2; exit 1; fi
mkdir -p "$STAGE/onekey/data"
sqlite3 "$DB" ".backup '$STAGE/onekey/data/pivotpath.db'"
CHECKS=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  db schema/accounts/key/config/prompts/invites = $CHECKS"
if [ "$CHECKS" != "$EXPECTED" ]; then
  echo "FATAL: 干净库不符合（期望 $EXPECTED，实际 $CHECKS）" >&2
  exit 1
fi
STUDENT_TABLE_COUNT=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('student_resume_snapshots','student_review_runs','student_review_submissions','student_roundtable_runs','student_rewrite_runs','student_resume_history','student_review_assets','student_variant_runs');")
echo "  student v2 tables = $STUDENT_TABLE_COUNT"
if [ "$STUDENT_TABLE_COUNT" != "8" ]; then echo "FATAL: 学生 v2 表不是 8 张" >&2; exit 1; fi
STUDENT_ROWS=0
for t in $STUDENT_TABLES; do
  n=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM $t;")
  STUDENT_ROWS=$((STUDENT_ROWS + n))
done
echo "  student v2 rows = $STUDENT_ROWS"
if [ "$STUDENT_ROWS" != "0" ]; then echo "FATAL: 学生 v2 表应为空" >&2; exit 1; fi
INPUT_COL=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM pragma_table_info('student_review_runs') WHERE name='input_language';")
echo "  student_review_runs.input_language = $INPUT_COL"
if [ "$INPUT_COL" != "1" ]; then echo "FATAL: 缺 input_language 列" >&2; exit 1; fi
ASSETS_TABLE=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets';")
ASSETS_ROWS=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM review_assets;")
echo "  review_assets table/rows = $ASSETS_TABLE/$ASSETS_ROWS"
if [ "$ASSETS_TABLE" != "1" ] || [ "$ASSETS_ROWS" != "0" ]; then
  echo "FATAL: review_assets 应为 table=1/rows=0" >&2
  exit 1
fi

echo "[3/6] sanity: i18n resources + code wiring + no secrets"
for f in "ios/PivotPath/Resources/Localization/en.json" "ios/PivotPath/Resources/Localization/zh-Hans.json" \
         "ios/PivotPath/Features/Student/StudentResumeV2API.swift" \
         "ios/PivotPath/Features/Resume/ReviewFlowService.swift" \
         "ios/PivotPath/Features/Resume/StudentV2ExportPanel.swift" \
         "ios/PivotPath/Features/Student/StudentRoundtableView.swift" \
         "ios/PivotPathUITests/V71StudentV2UITests.swift" \
         "ios/PivotPathUITests/V71StudentRoundtableExportUITests.swift" \
         "qa/v71/student_v2_stub.py" \
         "docs/v71-student-entry.png" "docs/v71-student-review.png" \
         "docs/v71-student-report.png" "docs/v71-student-generate.png" \
         "docs/v71-student-result.png" "docs/v71-student-roundtable.png" \
         "docs/v71-student-roundtable-restored.png" "docs/v71-student-export-pdf-docx.png" \
         "docs/v71-student-history-export.png" \
         "docs/r42-sim-default-home.png" "docs/r42-sim-env-ip-home.png" \
         "docs/r42-sim-offline-guard.png" "docs/r42-sim-old42-ignored.png" \
         "docs/r42-device-connected.png"; do
  if [ ! -s "$STAGE/$f" ]; then echo "FATAL: 缺文件 $f" >&2; exit 1; fi
done
python3 - "$STAGE" <<'PY'
import json,re,sys,pathlib
stage=pathlib.Path(sys.argv[1])
loc=stage/'ios/PivotPath/Resources/Localization'
en=json.loads((loc/'en.json').read_text()); zh=json.loads((loc/'zh-Hans.json').read_text())
assert en and zh, 'empty localization table'
assert set(en)==set(zh), 'en/zh key mismatch'
assert all(v for v in en.values()), 'en table has empty value'
assert not any(re.search(r'[\u4e00-\u9fff]', v) for v in en.values()), 'en table contains CJK'
print(f'  i18n keys en={len(en)} zh={len(zh)}')
PY
if grep -q 'student/resume/v2' "$STAGE/ios/PivotPath/Features/Resume/V71API.swift"; then
  echo "FATAL: 普通 V71API 混入学生 v2 路径" >&2; exit 1
fi
if ! grep -q 'var service: ReviewFlowService = .standard' "$STAGE/ios/PivotPath/Features/Resume/ReviewFlowV71View.swift"; then
  echo "FATAL: ReviewFlow 默认服务不是普通线" >&2; exit 1
fi
if ! grep -q 'ReviewFlowV71View(prefillTargetRole' "$STAGE/ios/PivotPath/Features/Student/StudentHomeView.swift"; then
  echo "FATAL: 学生首页缺评审入口" >&2; exit 1
fi
if ! grep -q 'service: .student' "$STAGE/ios/PivotPath/Features/Student/StudentHomeView.swift"; then
  echo "FATAL: 学生入口未传 .student" >&2; exit 1
fi
if ! grep -q 'student.review.entry' "$STAGE/ios/PivotPath/Features/Student/StudentHomeView.swift"; then
  echo "FATAL: 学生入口缺 accessibilityIdentifier" >&2; exit 1
fi
if ! grep -q 'inputMode: V71InputMode = .english' "$STAGE/ios/PivotPath/Features/Resume/ReviewFlowV71View.swift"; then
  echo "FATAL: Review 输入默认不是 English" >&2; exit 1
fi
if ! grep -q 'V71API.shared.createSnapshot' "$STAGE/ios/PivotPath/Features/Resume/ReviewFlowV71View.swift"; then
  echo "FATAL: 普通线 createSnapshot 被移除" >&2; exit 1
fi
if ! grep -q 'StudentV2ExportPanel' "$STAGE/ios/PivotPath/Features/Resume/ReviewFlowV71View.swift"; then
  echo "FATAL: 学生结果页未接导出" >&2; exit 1
fi
if ! grep -q 'StudentRoundtableView' "$STAGE/ios/PivotPath/Features/Resume/ReviewFlowV71View.swift"; then
  echo "FATAL: 学生报告页未接圆桌" >&2; exit 1
fi
if ! grep -q 'latestRoundtable' "$STAGE/ios/PivotPath/Features/Student/StudentResumeV2API.swift"; then
  echo "FATAL: 圆桌 GET 客户端缺失" >&2; exit 1
fi
if ! grep -q 'format == "pdf" || format == "docx"' "$STAGE/ios/PivotPath/Features/Student/StudentResumeV2API.swift"; then
  echo "FATAL: PDF/DOCX 导出查询缺失" >&2; exit 1
fi
if ! grep -q 'Export PDF' "$STAGE/ios/PivotPath/Features/Resume/StudentV2ExportPanel.swift"; then
  echo "FATAL: 学生导出缺 PDF" >&2; exit 1
fi
if ! grep -q 'Export DOCX' "$STAGE/ios/PivotPath/Features/Resume/StudentV2ExportPanel.swift"; then
  echo "FATAL: 学生导出缺 DOCX" >&2; exit 1
fi
if ! grep -q 'Version history' "$STAGE/ios/PivotPath/Features/Resume/StudentV2ExportPanel.swift"; then
  echo "FATAL: 学生导出缺版本历史" >&2; exit 1
fi
if ! grep -q 'student_review' "$STAGE/ios/PivotPath/Features/Student/StudentResumeV2API.swift"; then
  echo "FATAL: 学生错误/额度映射缺 student_review" >&2; exit 1
fi
if grep -q 'fallback = URL(string: "http://192.168.1.42' "$STAGE/ios/PivotPath/Core/APIClient.swift"; then
  echo "FATAL: APIClient 仍有 .42 fallback" >&2; exit 1
fi
if ! grep -q 'localDefaultBaseURL' "$STAGE/ios/PivotPath/Core/APIClient.swift"; then
  echo "FATAL: 缺平台默认 baseURL" >&2; exit 1
fi
if ! grep -q 'hejiedeMacBook-Air.local' "$STAGE/ios/PivotPath/Core/APIClient.swift"; then
  echo "FATAL: 缺真机 .local 默认" >&2; exit 1
fi
if ! grep -q 'PP_BASE_URL' "$STAGE/ios/PivotPath/Core/APIClient.swift"; then
  echo "FATAL: 缺 PP_BASE_URL 优先级" >&2; exit 1
fi
if ! grep -q 'resetDebugBaseURL' "$STAGE/ios/PivotPath/Core/APIClient.swift"; then
  echo "FATAL: 缺 Debug 重置入口" >&2; exit 1
fi
if ! grep -q 'Current server' "$STAGE/ios/PivotPath/PivotPathApp.swift"; then
  echo "FATAL: Debug 设置未显示当前 baseURL" >&2; exit 1
fi
if ! grep -q 'INFOPLIST_FILE = Info-Debug.plist;' "$STAGE/ios/PivotPath.xcodeproj/project.pbxproj"; then
  echo "FATAL: Debug 未使用 Info-Debug.plist" >&2; exit 1
fi
if ! plutil -extract NSAppTransportSecurity.NSAllowsArbitraryLoads raw "$STAGE/ios/Info-Debug.plist" 2>/dev/null | grep -qx true; then
  echo "FATAL: Debug ATS 未允许本地 HTTP" >&2; exit 1
fi
if ! plutil -extract NSAppTransportSecurity.NSAllowsArbitraryLoads raw "$STAGE/ios/PivotPath/Info.plist" 2>/dev/null | grep -qx false; then
  echo "FATAL: Release ATS 不应允许任意 HTTP" >&2; exit 1
fi
if ! plutil -extract PPAPIBaseURL raw "$STAGE/ios/PivotPath/Info.plist" 2>/dev/null | grep -q '^https://'; then
  echo "FATAL: Release PPAPIBaseURL 非 HTTPS" >&2; exit 1
fi
LEAK=0
for f in "qa/evidence" "onekey/data/admin-token.txt" "onekey/data/secret.key" \
         "onekey/data/pivotpath.db-wal" "onekey/data/pivotpath.db-shm" \
         "onekey/data/server.log" "onekey/data/server.pid"; do
  if [ -e "$STAGE/$f" ]; then echo "FATAL: excluded content leaked: $f" >&2; LEAK=1; fi
done
if [ "$LEAK" -ne 0 ]; then exit 1; fi
if grep -rIl --exclude-dir=.git -E '(DEEPSEEK|ZHIPU|OPENAI)_API_KEY=[^"'"'"'< ]{20,}' "$STAGE" >/dev/null 2>&1; then
  echo "FATAL: real API key assignment found in package" >&2; exit 1
fi

echo "[4/6] zip + sha256"
( cd /tmp/v71pkg-r42 && rm -f "$WORK/${PKG}.zip" && zip -rq "$WORK/${PKG}.zip" "$PKG" )
( cd "$WORK" && shasum -a 256 "${PKG}.zip" > "${PKG}.zip.sha256" )

echo "[5/6] verify extract + clean DB again"
VERIFY="/tmp/v71pkg-r42-verify"
rm -rf "$VERIFY"; mkdir -p "$VERIFY"
( cd "$VERIFY" && unzip -q "$WORK/${PKG}.zip" )
VERIFY_DB="$VERIFY/$PKG/onekey/data/pivotpath.db"
VERIFY_CHECKS=$(sqlite3 "$VERIFY_DB" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  extracted db = $VERIFY_CHECKS"
if [ "$VERIFY_CHECKS" != "$EXPECTED" ]; then echo "FATAL: 解压复验失败（$VERIFY_CHECKS）" >&2; exit 1; fi
VERIFY_TABLES=$(sqlite3 "$VERIFY_DB" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('student_resume_snapshots','student_review_runs','student_review_submissions','student_roundtable_runs','student_rewrite_runs','student_resume_history','student_review_assets','student_variant_runs');")
VERIFY_ROWS=0
for t in $STUDENT_TABLES; do n=$(sqlite3 "$VERIFY_DB" "SELECT COUNT(*) FROM $t;"); VERIFY_ROWS=$((VERIFY_ROWS + n)); done
echo "  extracted student tables/rows = $VERIFY_TABLES/$VERIFY_ROWS"
if [ "$VERIFY_TABLES" != "8" ] || [ "$VERIFY_ROWS" != "0" ]; then echo "FATAL: 解压学生表不符" >&2; exit 1; fi
for f in docs/v71-student-entry.png docs/v71-student-review.png docs/v71-student-report.png \
         docs/v71-student-generate.png docs/v71-student-result.png \
         docs/v71-student-roundtable.png docs/v71-student-roundtable-restored.png \
         docs/v71-student-export-pdf-docx.png docs/v71-student-history-export.png \
         docs/r42-sim-default-home.png docs/r42-sim-env-ip-home.png \
         docs/r42-sim-offline-guard.png docs/r42-sim-old42-ignored.png \
         docs/r42-device-connected.png; do
  if [ ! -s "$VERIFY/$PKG/$f" ]; then echo "FATAL: 解压复验缺截图 $f" >&2; exit 1; fi
done
unzip -t "$WORK/${PKG}.zip" >/dev/null
echo "  zip integrity OK"

echo "[6/6] report"
ls -lh "$WORK/${PKG}.zip" "$WORK/${PKG}.zip.sha256"
cat "$WORK/${PKG}.zip.sha256"
