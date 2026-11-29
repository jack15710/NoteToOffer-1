#!/usr/bin/env bash
# screenshots.sh — 生成 Console/Admin 页面截图（QA 证据，无需浏览器自动化框架）
# 原理：带会话 cookie 拉取已渲染 HTML → 本地 file:// → headless Chrome 截图。
# 用法：BASE_URL=http://127.0.0.1:18080 ADMIN_TOKEN=... qa/screenshots.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${BASE_URL:-http://127.0.0.1:18080}"
TOKEN="${ADMIN_TOKEN:-$(cat "${DATA_DIR:-/tmp/ppdata6}/admin-token.txt")}"
SCHOOL_TOKEN="${SCHOOL_TOKEN:-demo-school-admin-token}"
OUT="$ROOT/qa/evidence"
CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
mkdir -p "$OUT"

shot() { # $1=name $2=url $3=cookie
  curl -s -b "$3" "$2" > "$OUT/$1.html"
  "$CHROME" --headless --disable-gpu --hide-scrollbars --window-size=1440,1100 \
    --screenshot="$OUT/$1.png" "file://$OUT/$1.html" >/dev/null 2>&1 || true
  echo "  -> $1.png"
}

echo "school console:"
shot school_overview "$BASE/school/demo_school/overview" "pp_school=$SCHOOL_TOKEN"
shot school_students "$BASE/school/demo_school/students?risk=at_risk" "pp_school=$SCHOOL_TOKEN"
shot school_reports  "$BASE/school/demo_school/reports" "pp_school=$SCHOOL_TOKEN"
shot school_content  "$BASE/school/demo_school/content" "pp_school=$SCHOOL_TOKEN"
echo "admin console:"
shot admin_overview    "$BASE/admin/os/overview" "pp_admin=$TOKEN"
shot admin_config      "$BASE/admin/os/config" "pp_admin=$TOKEN"
shot admin_experiments "$BASE/admin/os/experiments" "pp_admin=$TOKEN"
shot admin_llm         "$BASE/admin/os/llm" "pp_admin=$TOKEN"
shot admin_metrics     "$BASE/admin/os/metrics" "pp_admin=$TOKEN"
shot admin_growth      "$BASE/admin/os/growth" "pp_admin=$TOKEN"
shot admin_tasks       "$BASE/admin/os/tasks" "pp_admin=$TOKEN"
echo "done: $OUT"
