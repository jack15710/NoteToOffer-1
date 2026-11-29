#!/bin/bash
# package_r41.sh — v7.1 r41 学生圆桌 GET + iOS r40 集成包。
set -euo pipefail
TAG="${1:?usage: package_r41.sh 20261118-r37}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PKG="PivotPath-v7.1-core-${TAG}"
WORK="$(dirname "$ROOT")"
STAGE="/tmp/v71pkg-r41/${PKG}"
EXPECTED="59/0/0/95/55/0"

echo "[1/5] stage"
rm -rf /tmp/v71pkg-r41; mkdir -p "$STAGE"
echo "[2/5] copy"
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

echo "[2.5/5] clean DB + student tables"
DB="$ROOT/onekey/data/pivotpath.db"
[ -f "$DB" ] || { echo "FATAL: clean DB missing" >&2; exit 1; }
mkdir -p "$STAGE/onekey/data"
sqlite3 "$DB" ".backup '$STAGE/onekey/data/pivotpath.db'"
CHECKS=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
echo "  db=$CHECKS"
[ "$CHECKS" = "$EXPECTED" ] || { echo "FATAL: DB mismatch $CHECKS" >&2; exit 1; }
NODES=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM wf_node_models;")
GLOBAL=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM wf_global_default;")
echo "  overrides=$NODES global=$GLOBAL"
[ "$NODES" = "0" ] && [ "$GLOBAL" = "0" ] || { echo "FATAL: bindings not empty" >&2; exit 1; }
for t in student_resume_snapshots student_review_runs student_review_submissions student_rewrite_runs student_resume_history student_review_assets student_variant_runs student_roundtable_runs; do
  n=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='$t';")
  [ "$n" = "1" ] || { echo "FATAL: missing student table $t" >&2; exit 1; }
done
[ "$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM pragma_table_info('student_resume_history') WHERE name='resume_json';")" = "1" ] || { echo "FATAL: resume_json missing" >&2; exit 1; }
LANGCOL=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM pragma_table_info('student_review_runs') WHERE name='input_language';")
[ "$LANGCOL" = "1" ] || { echo "FATAL: input_language column missing" >&2; exit 1; }
AT=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='review_assets';")
AR=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT COUNT(*) FROM review_assets;")
echo "  review_assets=$AT/$AR"
[ "$AT" = "1" ] && [ "$AR" = "0" ] || { echo "FATAL: review_assets != 1/0" >&2; exit 1; }
P1S=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT checksum FROM prompt_versions WHERE slot='P1_REVIEW_EN' AND status='active';")
P2S=$(sqlite3 "$STAGE/onekey/data/pivotpath.db" "SELECT checksum FROM prompt_versions WHERE slot='P2_REWRITE_EN' AND status='active';")
[ "$P1S" = "2df1a45b26e88b5a" ] && [ "$P2S" = "bd1ac5b8939c2168" ] || { echo "FATAL: prompt defaults" >&2; exit 1; }

echo "[3/5] sanity"
for f in "server/internal/studentresume/service.go" "server/internal/studentresume/schema.go" \
         "server/internal/httpapi/student_resume_routes.go" "server/internal/httpapi/admin_student_page.go" \
         "R37-STUDENT-IMPLEMENTATION.md" "R36-STUDENT-INDEPENDENT-ARCH.md" "R36-ADMIN-FORM-AUDIT.md" \
         "R36-KEY-HOTLOAD-EVIDENCE.md" "docs/v71-r36-key-hotload-evidence.json" \
         "R37-REAL-CALL-EVIDENCE.md" "docs/v71-r37-real-call.json" \
         "docs/v71-r37b-real-e2e.json" "R39-ROUNDTABLE-EXPORT-CONTRACT.md" \
         "R39-STUDENT-ROUNDTABLE-EXPORT.md" "docs/v71-r39-real-e2e.json" \
         "R41-INTEGRATION-REPORT.md" \
         "ios/PivotPath/Features/Student/StudentResumeV2API.swift" \
         "ios/PivotPath/Features/Resume/StudentV2ExportPanel.swift" \
         "ios/PivotPath/Features/Resume/ReviewFlowService.swift" \
         "docs/v71-r37-admin-student-1440.png" "docs/v71-r37-student-prompt-1440.png"; do
  [ -s "$STAGE/$f" ] || { echo "FATAL: missing $f" >&2; exit 1; }
done
[ -x "$STAGE/onekey/pivotpath-server-darwin-arm64" ] || { echo "FATAL: missing darwin binary" >&2; exit 1; }
[ -x "$STAGE/onekey/pivotpath-server-linux-amd64" ] || { echo "FATAL: missing linux binary" >&2; exit 1; }
grep -q 'GET /api/student/resume/v2/reviews/{id}/roundtable' "$STAGE/server/internal/httpapi/student_resume_routes.go" || { echo "FATAL: GET roundtable route missing" >&2; exit 1; }
grep -q 'func (s \*Service) LatestRoundtable' "$STAGE/server/internal/studentresume/roundtable.go" || { echo "FATAL: LatestRoundtable missing" >&2; exit 1; }
for f in "qa/evidence" "onekey/data/admin-token.txt" "onekey/data/secret.key" "onekey/data/pivotpath.db-wal" "onekey/data/pivotpath.db-shm" ".wrangler"; do
  [ -e "$STAGE/$f" ] && { echo "FATAL: leaked $f" >&2; exit 1; }
done
if grep -rIl --exclude-dir=.git -E 'ZHIPU_API_KEY=[^"'"'"'< ]{20,}|sk-[A-Za-z0-9]{24,}' "$STAGE" >/dev/null 2>&1; then
  echo "FATAL: possible key leak" >&2; exit 1
fi

echo "[4/5] zip + sha"
( cd /tmp/v71pkg-r41 && rm -f "$WORK/${PKG}.zip" && zip -rq "$WORK/${PKG}.zip" "$PKG" )
( cd "$WORK" && shasum -a 256 "${PKG}.zip" > "${PKG}.zip.sha256" )

echo "[5/5] extract verify"
V="/tmp/v71pkg-r41-verify"; rm -rf "$V"; mkdir -p "$V"
( cd "$V" && unzip -q "$WORK/${PKG}.zip" )
VDB="$V/$PKG/onekey/data/pivotpath.db"
VCHECKS=$(sqlite3 "$VDB" "SELECT (SELECT MAX(version) FROM schema_migrations)||'/'||(SELECT COUNT(*) FROM accounts)||'/'||(SELECT COUNT(*) FROM wf_models WHERE COALESCE(api_key,'')<>'')||'/'||(SELECT COUNT(*) FROM config_items)||'/'||(SELECT COUNT(*) FROM prompt_versions)||'/'||(SELECT COUNT(*) FROM invite_codes);")
VN=$(sqlite3 "$VDB" "SELECT COUNT(*) FROM wf_node_models;")
echo "  extracted=$VCHECKS overrides=$VN"
[ "$VCHECKS" = "$EXPECTED" ] && [ "$VN" = "0" ] || { echo "FATAL: extract verify failed" >&2; exit 1; }
for t in student_resume_snapshots student_review_runs student_review_submissions student_rewrite_runs student_resume_history student_review_assets student_variant_runs student_roundtable_runs; do
  [ "$(sqlite3 "$VDB" "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='$t';")" = "1" ] || { echo "FATAL: extract missing $t" >&2; exit 1; }
done
[ "$(sqlite3 "$VDB" "SELECT COUNT(*) FROM pragma_table_info('student_resume_history') WHERE name='resume_json';")" = "1" ] || { echo "FATAL: extract missing resume_json" >&2; exit 1; }
[ "$(sqlite3 "$VDB" "SELECT COUNT(*) FROM pragma_table_info('student_review_runs') WHERE name='input_language';")" = "1" ] || { echo "FATAL: extract missing input_language" >&2; exit 1; }
for f in docs/v71-r37-admin-student-1440.png docs/v71-r37-student-prompt-1440.png R41-INTEGRATION-REPORT.md \
         ios/PivotPath/Features/Student/StudentResumeV2API.swift ios/PivotPath/Features/Resume/StudentV2ExportPanel.swift \
         ios/PivotPath/Features/Resume/ReviewFlowService.swift; do
  [ -s "$V/$PKG/$f" ] || { echo "FATAL: extract missing $f" >&2; exit 1; }
done
grep -q 'GET /api/student/resume/v2/reviews/{id}/roundtable' "$V/$PKG/server/internal/httpapi/student_resume_routes.go" || { echo "FATAL: extract GET route missing" >&2; exit 1; }
for f in docs/v71-r37-admin-student-1440.png docs/v71-r37-student-prompt-1440.png; do
  [ -s "$V/$PKG/$f" ] || { echo "FATAL: extract missing $f" >&2; exit 1; }
done
( cd "$V/$PKG/server" && source ../goenv.sh 2>/dev/null || true; go build ./... ) || { echo "FATAL: extracted build failed" >&2; exit 1; }
echo "  extracted build OK"
unzip -t "$WORK/${PKG}.zip" >/dev/null
echo "  zip OK"
ls -lh "$WORK/${PKG}.zip" "$WORK/${PKG}.zip.sha256"
cat "$WORK/${PKG}.zip.sha256"
