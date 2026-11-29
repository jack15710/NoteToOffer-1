#!/usr/bin/env bash
# ---------------------------------------------------------------------------
# PivotPath v7.1 — one-command template → PNG + metrics.json
#
#   ./design/shot.sh <id> [--pages 1|2] [--fixture real-en|real-zh|short-en]
#                       [--paper letter|a4] [--tpl-dir DIR]
#
# Pipeline: tplrender (Go) -> HTML -> Chrome print-to-pdf -> pdfpng.swift
#           -> design/metrics.py (G1/G2/G3/G5/G6/G10) -> metrics.json
#
# Output: design/screenshots/<id>-p<pages>-<fixture>/{source.html,source.pdf,
#         p1.png,p2.png,metrics.json,render.log}
# Exit  : 0 = all gates pass, 1 = a hard gate fails, 2 = tool/render error.
#
# Test escape hatches (not for designers):
#   --html FILE          use a pre-rendered HTML instead of tplrender
#   --fallback-html FILE HTML used when server/cmd/tplrender is not ready yet
#   --inject-balancer    inline design/balancer.js even without <!--BALANCER-->
#   --no-balancer        never inline the balancer (engine already did it)
#   --chrome BIN         override Chrome binary
#   SHOT_FORCE_FALLBACK=1  pretend tplrender is absent (tests the fallback path)
# ---------------------------------------------------------------------------
set -uo pipefail

SELF="$0"
while [ -L "$SELF" ]; do SELF="$(readlink "$SELF")"; done
DESIGN_DIR="$(cd "$(dirname "$SELF")" && pwd)"
REPO="$(cd "$DESIGN_DIR/.." && pwd)"
SHOTS="$REPO/design/screenshots"
BALANCER="$DESIGN_DIR/balancer.js"
METRICS="$DESIGN_DIR/metrics.py"
PY="${PYTHON:-python3}"

CHROME="${CHROME_BIN:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
PDFPNG_SWIFT="${PDFPNG_SWIFT:-/tmp/pdfpng.swift}"
SWIFT_BIN="${SWIFT_BIN:-swift}"
PAPER="letter"
PAGES="2"
FIXTURE="real-en"          # product ships North America only: English is the gate language
TPL_DIR=""
HTML_IN=""
FALLBACK_HTML="/tmp/print_v2.html"
INJECT_BALANCER="auto"     # auto|yes|no
QUIET=0
ID=""

die()  { echo "shot.sh: ERROR: $*" >&2; exit 2; }
# user paths are resolved before we cd into server/ for tplrender
abspath() {
  case "$1" in
    /*) printf '%s' "$1";;
    *)  if [ -e "$REPO/$1" ]; then printf '%s' "$REPO/$1"; else printf '%s/%s' "$PWD" "$1"; fi;;
  esac
}
warn() { echo "shot.sh: WARN: $*" >&2; }
usage() {
  awk 'NR>1 && /^#/ { sub(/^# ?/, ""); print; next } NR>1 { exit }' "$SELF"
  exit 2
}

# ---------------- args ----------------
[ $# -ge 1 ] || usage
case "$1" in -h|--help) usage;; -*) die "first argument must be the template id";; esac
ID="$1"; shift

while [ $# -gt 0 ]; do
  case "$1" in
    --pages)          PAGES="${2:-}"; shift 2;;
    --pages=*)        PAGES="${1#*=}"; shift;;
    --fixture)        FIXTURE="${2:-}"; shift 2;;
    --fixture=*)      FIXTURE="${1#*=}"; shift;;
    --paper)          PAPER="${2:-}"; shift 2;;
    --paper=*)        PAPER="${1#*=}"; shift;;
    --tpl-dir)        TPL_DIR="${2:-}"; shift 2;;
    --tpl-dir=*)      TPL_DIR="${1#*=}"; shift;;
    --html)           HTML_IN="${2:-}"; shift 2;;
    --html=*)         HTML_IN="${1#*=}"; shift;;
    --fallback-html)  FALLBACK_HTML="${2:-}"; shift 2;;
    --inject-balancer) INJECT_BALANCER="yes"; shift;;
    --no-balancer)    INJECT_BALANCER="no"; shift;;
    --chrome)         CHROME="${2:-}"; shift 2;;
    --quiet)          QUIET=1; shift;;
    -h|--help)        usage;;
    *) die "unknown argument: $1 (try --help)";;
  esac
done

case "$PAGES" in 1|2) ;; *) die "--pages must be 1 or 2 (got '$PAGES')";; esac
case "$PAPER" in letter|a4) ;; *) die "--paper must be letter or a4 (got '$PAPER')";; esac
case "$FIXTURE" in real-en|real-zh|short-en|long-en) ;; *) warn "unknown fixture '$FIXTURE' (expected real-en|real-zh|short-en)";; esac
[ -n "$ID" ] || die "empty template id"
case "$ID" in *[!a-zA-Z0-9_.-]*) die "invalid id '$ID' (allowed: A-Z a-z 0-9 _ . -)";; esac
[ -n "$TPL_DIR" ] && TPL_DIR="$(abspath "$TPL_DIR")"
[ -n "$HTML_IN" ] && HTML_IN="$(abspath "$HTML_IN")"
FALLBACK_HTML="$(abspath "$FALLBACK_HTML")"
[ -x "$CHROME" ] || [ -n "$(command -v "$CHROME" 2>/dev/null)" ] || die "Chrome not found: $CHROME"
[ -f "$METRICS" ] || die "missing $METRICS"

OUT="$SHOTS/${ID}-p${PAGES}-${FIXTURE}"
mkdir -p "$OUT" || die "cannot create $OUT"
# stale artifacts from a previous run must never leak into a new one
rm -f "$OUT"/p[0-9]*.png "$OUT"/metrics.json "$OUT"/source.pdf "$OUT"/source.html "$OUT"/probe.html 2>/dev/null
LOG="$OUT/render.log"
: > "$LOG"

TMPD="$(mktemp -d /tmp/cu-e3-shot.XXXXXX)" || die "mktemp failed"
UDD="$TMPD/chrome-profile"
cleanup() { rm -rf "$TMPD"; }
trap cleanup EXIT INT TERM

echo "== shot: id=$ID pages=$PAGES fixture=$FIXTURE paper=$PAPER"
echo "   out: $OUT"

# ---------------- 1. render HTML ----------------
SRC="$OUT/source.html"
MODE=""
if [ -n "$HTML_IN" ]; then
  [ -f "$HTML_IN" ] || die "--html not found: $HTML_IN"
  cp "$HTML_IN" "$SRC" || die "cannot copy $HTML_IN"
  MODE="html:$HTML_IN"
elif [ -d "$REPO/server/cmd/tplrender" ] && [ "${SHOT_FORCE_FALLBACK:-0}" != "1" ]; then
  command -v go >/dev/null 2>&1 || die "go not found"
  TPLFLAGS=()
  [ -n "$TPL_DIR" ] && TPLFLAGS=(-tpl-dir "$TPL_DIR")
  ( cd "$REPO/server" && go run ./cmd/tplrender \
      -id "$ID" -fixture "$FIXTURE" -paper "$PAPER" -pages "$PAGES" \
      "${TPLFLAGS[@]}" -out "$SRC" ) >>"$LOG" 2>&1
  rc=$?
  [ $rc -eq 0 ] && [ -s "$SRC" ] || { tail -30 "$LOG" >&2; die "tplrender failed (exit $rc)"; }
  MODE="tplrender"
  [ $QUIET -eq 0 ] && echo "   html: tplrender ok"
else
  warn "server/cmd/tplrender not ready — falling back to $FALLBACK_HTML"
  [ -f "$FALLBACK_HTML" ] || die "fallback HTML missing: $FALLBACK_HTML"
  cp "$FALLBACK_HTML" "$SRC" || die "cannot copy $FALLBACK_HTML"
  MODE="fallback:$FALLBACK_HTML"
  echo "   [FALLBACK] tplrender unavailable; using $FALLBACK_HTML — gates G5/G2 may fail by design" | tee -a "$LOG"
fi
[ -s "$SRC" ] || die "rendered HTML is empty"

# ---------------- 2. inline balancer (until the engine does it) ----------------
if [ "$INJECT_BALANCER" != "no" ] && [ -f "$BALANCER" ]; then
  "$PY" - "$SRC" "$BALANCER" "$INJECT_BALANCER" <<'PYEOF'
import sys, pathlib
html_path, js_path, mode = sys.argv[1], sys.argv[2], sys.argv[3]
p = pathlib.Path(html_path)
s = p.read_text(encoding="utf-8")
js = pathlib.Path(js_path).read_text(encoding="utf-8")
if "data-pp-balancer" in s:
    sys.exit(0)                      # engine already inlined it
if "<!--BALANCER-->" in s:
    s = s.replace("<!--BALANCER-->", '<script data-pp-balancer="1">\n' + js + "\n</script>", 1)
elif mode == "yes" and "</body>" in s:
    s = s.replace("</body>", '<script data-pp-balancer="1">\n' + js + "\n</script>\n</body>", 1)
else:
    sys.exit(0)                      # no hook: leave the DOM alone
p.write_text(s, encoding="utf-8")
print("   balancer: inlined")
PYEOF
fi

# ---------------- 3. Chrome -> PDF ----------------
URL="$("$PY" -c 'import pathlib,sys;print(pathlib.Path(sys.argv[1]).resolve().as_uri())' "$SRC")" || die "bad path $SRC"
PDF="$OUT/source.pdf"
CHROME_ARGS=(
  --headless=new --disable-gpu --no-sandbox --hide-scrollbars
  --force-device-scale-factor=1 --no-pdf-header-footer
  --virtual-time-budget=8000 --run-all-compositor-stages-before-draw
  --user-data-dir="$UDD" --print-to-pdf="$PDF" "$URL"
)
TMPDIR=/tmp "$CHROME" "${CHROME_ARGS[@]}" >>"$LOG" 2>&1
rc=$?
[ $rc -eq 0 ] || { tail -20 "$LOG" >&2; die "Chrome print-to-pdf failed (exit $rc)"; }
[ -s "$PDF" ] || die "Chrome produced no PDF"

PDF_PAGES="$("$PY" - "$PDF" <<'PYEOF'
import re, sys
b = open(sys.argv[1], "rb").read()
n = len(re.findall(rb"/Type\s*/Page(?![a-zA-Z])", b))
if not n:
    n = len(re.findall(rb"/MediaBox", b))
print(n)
PYEOF
)"
[ -n "$PDF_PAGES" ] || PDF_PAGES=0
[ "$PDF_PAGES" -ge 1 ] || die "PDF has no pages"

# ---------------- 4. PDF -> PNG ----------------
PNG_OK=1
if [ -f "$PDFPNG_SWIFT" ] && command -v "$SWIFT_BIN" >/dev/null 2>&1; then
  "$SWIFT_BIN" "$PDFPNG_SWIFT" "$PDF" "$OUT/p" >>"$LOG" 2>&1
  rc=$?
  if [ $rc -ne 0 ]; then
    warn "pdfpng.swift failed (exit $rc) — continuing without PNGs"
    PNG_OK=0
  fi
  for f in "$OUT"/p-p*.png; do
    [ -e "$f" ] || continue
    n="${f##*-p}"
    mv -f "$f" "$OUT/p$n"
  done
else
  warn "missing $PDFPNG_SWIFT or $SWIFT_BIN — continuing without PNGs"
  PNG_OK=0
fi
PNG_N=$(ls "$OUT"/p[0-9]*.png 2>/dev/null | wc -l | tr -d ' ')
echo "   pdf: $PDF_PAGES page(s)  png: $PNG_N"

# ---------------- 5. metrics + gates ----------------
"$PY" "$METRICS" --pdf "$PDF" --png-dir "$OUT" --html "$SRC" \
  --pages "$PAGES" --paper "$PAPER" --out "$OUT/metrics.json" --quiet
MRC=$?

"$PY" - "$OUT/metrics.json" "$PAGES" "$PDF_PAGES" "$PNG_N" <<'PYEOF'
import json, sys
path, pages, pdf_pages, png_n = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
try:
    d = json.load(open(path, encoding="utf-8"))
except Exception as e:
    print("METRICS ERROR: %s" % e)
    sys.exit(2)
print("-- gates " + "-" * 52)
for g in ("G1", "G2", "G3", "G5", "G6", "G10"):
    det = (d.get("gate_details") or {}).get(g) or {}
    ok = det.get("pass")
    print("  %-3s %s  %s" % (g, "PASS" if ok else "FAIL", det.get("reason", "?")))
    if not ok:
        a = det.get("actual"); t = det.get("threshold")
        print("        actual: %s" % json.dumps(a, ensure_ascii=False))
        print("        want  : %s" % json.dumps(t, ensure_ascii=False))
print("-- metrics " + "-" * 50)
for p in d.get("per_page") or []:
    if p.get("fill") is None:
        print("  p%d  no PNG" % p.get("i", 0))
        continue
    print("  p%d  fill=%.1f%%  ink=%.1f%%  dark_solid=%.1f%%  bottom_gap=%.1fmm" % (
        p["i"], (p["fill"] or 0) * 100, (p.get("ink") or 0) * 100,
        (p.get("dark_solid_ratio") or 0) * 100, p.get("bottom_gap_mm") or 0))
print("  pages=%s (pdf=%s, png=%s)  min_font=%.2fpt  min_margin=%.2fmm  overflow_x=%s" % (
    d.get("pages"), pdf_pages, png_n,
    d.get("min_font_pt") or 0, d.get("min_margin_mm") or 0, d.get("overflow_x")))
for w in d.get("warnings") or []:
    print("  ! %s" % w)
if d.get("all_pass"):
    print("RESULT: PASS (%s)" % path)
    sys.exit(0)
print("RESULT: FAIL %s  (%s)" % (d.get("failed"), path))
sys.exit(1)
PYEOF
GRC=$?

printf 'id=%s\nmode=%s\nfixture=%s\npaper=%s\npages=%s\npdf_pages=%s\npng=%s\n' \
  "$ID" "$MODE" "$FIXTURE" "$PAPER" "$PAGES" "$PDF_PAGES" "$PNG_N" > "$OUT/RENDER.txt"
echo "   metrics: $OUT/metrics.json"

if [ $PNG_OK -eq 0 ]; then exit 2; fi
exit $GRC
