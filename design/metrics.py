#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""PivotPath v7.1 — print metrics / hard-gate checker.

Input : a Chrome-printed PDF + the page PNGs (swift /tmp/pdfpng.swift) + the
        source HTML (used for a <pre id="METRICS"> DOM probe dumped by Chrome).
Output: metrics.json  (see docs/design/00-PRINT-CONTRACT.md §2 / §8)

Usage:
  python3 design/metrics.py --pdf out/source.pdf --png-dir out \
      --html out/source.html --pages 2 --paper letter --out out/metrics.json

Gates implemented here: G1 pages/clipping, G2 font sizes, G3 margins,
G5 running head + page number, G6 fill / bottom blank, G10 dark solid area.
(Pixel metrics are language agnostic: no CJK-specific assumptions.)

Exit code: 0 if every gate passes (or --no-fail), 3 if a gate fails,
2 on tool/input error.
"""

import argparse
import glob
import html as htmlmod
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import urllib.parse
from pathlib import Path

# --------------------------------------------------------------------------
# constants (docs/design/00-PRINT-CONTRACT.md)
# --------------------------------------------------------------------------
SCHEMA = "pivotpath.print.metrics/1"
PAPER_MM = {"letter": (215.9, 279.4), "a4": (210.0, 297.0)}
INK_LUM = 245.0          # < 245  -> ink
DARK_LUM = 102.0         # < 40%  -> dark pixel (G10 raw)
BLOCK = 8                # px, solid-dark block size for G10
G2_BODY_MIN = 9.5
G2_BODY_MAX = 11.0
G2_RAIL_MIN = 8.4
G2_FOOT_MIN = 7.5
G3_MARGIN_MIN = 12.7
G6_FILL_MIN = 0.85
G10_DARK_MAX = 0.20
EPS = 0.02

CHROME_CANDIDATES = [
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
    "google-chrome",
    "google-chrome-stable",
    "chromium",
    "chromium-browser",
]


# --------------------------------------------------------------------------
# DOM probe: injected before </body>, writes <pre id="METRICS"> (URI encoded)
# --------------------------------------------------------------------------
PROBE_JS = r"""
(function () {
  'use strict';
  var RESULT = {ok: false, schema: 'pp.probe/1'};

  function collect() {
    try {
      var K = (function () {
        var d = document.createElement('div');
        d.style.cssText = 'position:absolute;left:-99999px;top:0;width:100mm;height:10mm;visibility:hidden';
        document.documentElement.appendChild(d);
        var w = d.getBoundingClientRect().width;
        d.parentNode.removeChild(d);
        return (w > 1 && isFinite(w)) ? w / 100 : (96 / 25.4);
      })();
      function mm(px) { return Math.round((px / K) * 100) / 100; }
      function pt(px) { return Math.round((px / K) * (72 / 25.4) * 100) / 100; }
      function num(v) { var n = parseFloat(v); return isFinite(n) ? n : 0; }
      function txt(el) { return el ? (el.textContent || '').replace(/\s+/g, ' ').trim() : ''; }
      function rel(el, pg) {
        var r = el.getBoundingClientRect(), p = pg.getBoundingClientRect();
        return {x: mm(r.left - p.left), y: mm(r.top - p.top),
                w: mm(r.width), h: mm(r.height),
                right: mm(r.right - p.left), bottom: mm(r.bottom - p.top)};
      }
      function box(el) {
        var r = el.getBoundingClientRect();
        return {x: mm(r.left), y: mm(r.top), w: mm(r.width), h: mm(r.height),
                right: mm(r.right), bottom: mm(r.bottom)};
      }
      function pad(el) {
        var c = getComputedStyle(el);
        return {t: mm(num(c.paddingTop)), r: mm(num(c.paddingRight)),
                b: mm(num(c.paddingBottom)), l: mm(num(c.paddingLeft))};
      }
      var META_RE = /(^|[\s_-])(meta|date|dates|label|tag|tags|note|foot|caption|eyebrow|kicker|small|fine|contact|links?|source|ref)([\s_-]|$)/i;
      var HEAD_RE = /(^|[\s_-])(title|name|heading|headline|sec-t|sec-n|display|big|logo|mark)([\s_-]|$)/i;

      var docEl = document.querySelector('article.doc') || document.querySelector('.doc');
      var pgEls = Array.prototype.slice.call(document.querySelectorAll('.pg'));
      var legacy = pgEls.length === 0;
      if (legacy) pgEls = Array.prototype.slice.call(document.querySelectorAll('.page'));

      var pages = [];
      pgEls.forEach(function (pg, idx) {
        var cs = getComputedStyle(pg);
        var main = pg.querySelector('.main') || pg.querySelector('main');
        var rail = pg.querySelector('.rail') || pg.querySelector('.exec-side') || pg.querySelector('aside');
        var pf = pg.querySelector('.pf') || pg.querySelector('.page-foot') || pg.querySelector('footer');
        var rh = pg.querySelector('.rh');
        var spine = pg.querySelector('.spine');
        var p = {
          i: idx + 1,
          cls: pg.className || '',
          data_fill: pg.getAttribute('data-fill') || '',
          rect: rel(pg, pg),
          pad: pad(pg),
          clipped: pg.scrollHeight > pg.clientHeight + 1,
          overflow_x: Math.max(0, mm(pg.scrollWidth - pg.clientWidth)),
          main: null, rail: null, pf: null, rh: null, spine: !!spine,
          blocks: 0, entries: 0, rail_blocks: 0
        };
        if (main) {
          p.main = rel(main, pg);
          p.main.scroll_h = mm(main.scrollHeight);
          p.main.client_h = mm(main.clientHeight);
          p.blocks = main.querySelectorAll(':scope > .sec').length;
          p.entries = main.querySelectorAll('.entry').length;
          var kids = Array.prototype.slice.call(main.querySelectorAll('*'));
          var last = 0;
          kids.forEach(function (k) {
            var cs2 = getComputedStyle(k);
            if (cs2.display === 'none' || cs2.visibility === 'hidden') return;
            var r = k.getBoundingClientRect();
            if (r.height > 0) last = Math.max(last, r.bottom - pg.getBoundingClientRect().top);
          });
          p.main.last_bottom = mm(last);
        }
        if (rail) {
          p.rail = rel(rail, pg);
          p.rail_blocks = rail.querySelectorAll('.blk').length;
          var rk = Array.prototype.slice.call(rail.querySelectorAll('*'));
          var rlast = 0;
          rk.forEach(function (k) {
            var cs3 = getComputedStyle(k);
            if (cs3.display === 'none' || cs3.visibility === 'hidden') return;
            var r = k.getBoundingClientRect();
            if (r.height > 0) rlast = Math.max(rlast, r.bottom - pg.getBoundingClientRect().top);
          });
          p.rail.last_bottom = mm(rlast);
        }
        if (pf) {
          p.pf = rel(pf, pg);
          p.pf.text = txt(pf).slice(0, 80);
          p.pf.has_page_no = /(\bpage\s*\d+\s*(of|\/)\s*\d+\b|\b\d+\s*\/\s*\d+\b|第\s*\d+\s*页)/i.test(p.pf.text);
        }
        if (rh) {
          p.rh = rel(rh, pg);
          p.rh.text = txt(rh).slice(0, 100);
        }
        pages.push(p);
      });

      // ---- typography: every element holding its own text ----
      var samples = [];
      var LINE_PX = [];
      var all = Array.prototype.slice.call(document.body.querySelectorAll('*'));
      all.forEach(function (el) {
        if (el.id === 'METRICS') return;
        var own = '';
        for (var n = el.firstChild; n; n = n.nextSibling) {
          if (n.nodeType === 3) own += n.nodeValue;
        }
        own = own.replace(/\s+/g, ' ').trim();
        if (!own) return;
        var cs = getComputedStyle(el);
        if (cs.display === 'none' || cs.visibility === 'hidden' || num(cs.fontSize) <= 0) return;
        if (!el.getClientRects().length) return;
        var role = 'main';
        if (el.closest('.pf, .page-foot, footer')) role = 'footer';
        else if (el.closest('.rh')) role = 'rh';
        else if (el.closest('.rail, .exec-side, .side')) role = 'rail';
        var cls = (typeof el.className === 'string') ? el.className : '';
        var tag = el.tagName.toLowerCase();
        var cat = 'body';
        if (role === 'footer') cat = 'footer';
        else if (role === 'rh') cat = 'rh';
        else if (/^h[1-6]$/.test(tag)) cat = 'heading';
        else {
          var anc = el, hit = '';
          for (var d = 0; d < 4 && anc && anc !== document.body; d++, anc = anc.parentElement) {
            var ac = (anc && typeof anc.className === 'string') ? anc.className : '';
            if (META_RE.test(ac)) { hit = 'meta'; break; }
            if (HEAD_RE.test(ac)) { hit = 'heading'; break; }
          }
          if (hit) cat = hit;
          else if (META_RE.test(cls)) cat = 'meta';
          else if (HEAD_RE.test(cls) || el.closest('.hdr, .hdr-name, .hdr-title')) cat = 'heading';
        }
        var size_pt = pt(num(cs.fontSize));
        if (cat === 'body' && (tag === 'p' || tag === 'li')) {
          var lh = num(cs.lineHeight);
          if (lh <= 0) lh = num(cs.fontSize) * 1.4;
          LINE_PX.push(lh);
        }
        samples.push({pt: size_pt, role: role, cat: cat, tag: tag,
                      cls: String(cls).slice(0, 60), text: own.slice(0, 48)});
      });

      function agg(list) {
        if (!list.length) return null;
        var s = list.slice().sort(function (a, b) { return a.pt - b.pt; });
        return {n: list.length,
                min_pt: s[0].pt, max_pt: s[s.length - 1].pt,
                min_sample: s[0], max_sample: s[s.length - 1]};
      }
      function pick(pred) { return samples.filter(pred); }
      var typo = {
        body: agg(pick(function (s) { return s.role === 'main' && s.cat === 'body'; })),
        rail: agg(pick(function (s) { return s.role === 'rail' && s.cat === 'body'; })),
        footer: agg(pick(function (s) { return s.role === 'footer'; })),
        meta: agg(pick(function (s) { return s.cat === 'meta'; })),
        heading: agg(pick(function (s) { return s.cat === 'heading'; })),
        rh: agg(pick(function (s) { return s.role === 'rh'; })),
        all: agg(samples)
      };

      // body line height in mm (for "2 lines" bottom-blank threshold)
      var line_mm = 0;
      if (LINE_PX.length) {
        LINE_PX.sort(function (a, b) { return a - b; });
        line_mm = mm(LINE_PX[Math.floor(LINE_PX.length / 2)]);
      }

      // ---- document level ----
      var de = document.documentElement;
      var docRect = docEl ? box(docEl) : null;
      var ov_px = Math.max(0, de.scrollWidth - de.clientWidth);
      if (docEl) ov_px = Math.max(ov_px, docEl.scrollWidth - docEl.clientWidth);
      var ov_mm = mm(ov_px);

      RESULT = {
        ok: true,
        schema: 'pp.probe/1',
        px_per_mm: Math.round(K * 1000) / 1000,
        viewport: {w: window.innerWidth, h: window.innerHeight},
        doc: {
          present: !!docEl,
          pages_attr: docEl ? (docEl.getAttribute('data-pages') || '') : '',
          paper_attr: docEl ? (docEl.getAttribute('data-paper') || '') : '',
          tpl_attr: docEl ? (docEl.getAttribute('data-tpl') || '') : '',
          lang: (docEl ? (docEl.getAttribute('data-lang') || '') : '') || document.documentElement.lang || '',
          rect: docRect,
          clipped: docEl ? (docEl.scrollHeight > docEl.clientHeight + 2) : false,
          classes: docEl ? String(docEl.className) : ''
        },
        legacy: legacy,
        pages: pages,
        typo: typo,
        line_mm: line_mm,
        overflow_x: Math.round(ov_px * 100) / 100,
        overflow_x_mm: ov_mm
      };
    } catch (err) {
      RESULT = {ok: false, schema: 'pp.probe/1', error: String(err && err.stack || err)};
    }
    var pre = document.createElement('pre');
    pre.id = 'METRICS';
    pre.setAttribute('data-probe', '1');
    pre.style.cssText = 'position:absolute;left:-99999px;top:0;width:1px;height:1px;overflow:hidden;white-space:pre';
    pre.textContent = encodeURIComponent(JSON.stringify(RESULT));
    document.body.appendChild(pre);
  }

  function go() {
    if (document.fonts && document.fonts.ready && document.fonts.ready.then) {
      document.fonts.ready.then(function () { setTimeout(collect, 0); });
    } else {
      setTimeout(collect, 0);
    }
  }
  if (document.readyState === 'complete') go();
  else window.addEventListener('load', go, {once: true});
})();
"""


# --------------------------------------------------------------------------
# helpers
# --------------------------------------------------------------------------
def find_chrome(explicit=None):
    if explicit:
        return explicit if Path(explicit).exists() or shutil.which(explicit) else None
    env = os.environ.get("CHROME_BIN")
    if env and (Path(env).exists() or shutil.which(env)):
        return env
    for c in CHROME_CANDIDATES:
        if os.path.sep in c:
            if Path(c).exists():
                return c
        elif shutil.which(c):
            return shutil.which(c)
    return None


def file_url(path):
    return Path(path).resolve().as_uri()


def chrome_env():
    env = os.environ.copy()
    env["TMPDIR"] = "/tmp"   # required on this machine, else headless crashes
    return env


def run_chrome(args, timeout=120):
    cmd = [chrome_bin] + args
    proc = subprocess.run(cmd, capture_output=True, text=True,
                          env=chrome_env(), timeout=timeout)
    return proc


def probe_dom(src_html, workdir, chrome_bin_path):
    """Copy src_html, append the probe script, dump the DOM, return probe dict."""
    src = Path(src_html)
    text = src.read_text(encoding="utf-8", errors="replace")
    tag = '<script data-pp-probe="1">%s</script>' % PROBE_JS
    if re.search(r"</body\s*>", text, re.I):
        out_text = re.sub(r"</body\s*>", lambda _m: tag + "\n</body>", text, count=1, flags=re.I)
    else:
        out_text = text + "\n" + tag
    probe_html = Path(workdir) / "probe.html"
    probe_html.write_text(out_text, encoding="utf-8")

    udd = tempfile.mkdtemp(prefix="cu-e3-metrics-", dir="/tmp")
    try:
        args = [
            "--headless=new", "--disable-gpu", "--no-sandbox",
            "--hide-scrollbars", "--force-device-scale-factor=1",
            "--window-size=1600,2400", "--virtual-time-budget=6000",
            "--user-data-dir=" + udd, "--dump-dom", file_url(probe_html),
        ]
        proc = run_chrome(args, timeout=120)
        dom = proc.stdout or ""
        m = re.search(r'<pre[^>]*id="METRICS"[^>]*>(.*?)</pre>', dom, re.S | re.I)
        if not m:
            return None, {"error": "no <pre id=METRICS> in dump", "stderr": (proc.stderr or "")[-800:]}
        raw = htmlmod.unescape(m.group(1))
        data = json.loads(urllib.parse.unquote(raw))
        return data, {}
    finally:
        shutil.rmtree(udd, ignore_errors=True)


def pdf_page_count(pdf_bytes):
    pats = [rb"/Type\s*/Page(?![a-zA-Z])", rb"/Type\s*/Page\s*[>/]"]
    for p in pats:
        n = len(re.findall(p, pdf_bytes))
        if n:
            return n
    pages_obj = len(re.findall(rb"/Type\s*/Pages(?![a-zA-Z])", pdf_bytes))
    if pages_obj:
        counts = [int(x) for x in re.findall(rb"/Count\s+(\d+)", pdf_bytes)]
        if counts:
            return max(counts)
    media = len(re.findall(rb"/MediaBox", pdf_bytes))
    return media


def pdf_page_size_mm(pdf_bytes):
    m = re.search(rb"/MediaBox\s*\[\s*([\d.+-]+)\s+([\d.+-]+)\s+([\d.+-]+)\s+([\d.+-]+)\s*\]", pdf_bytes)
    if not m:
        return None
    x0, y0, x1, y1 = (float(v) for v in m.groups())
    w = abs(x1 - x0) * 25.4 / 72.0
    h = abs(y1 - y0) * 25.4 / 72.0
    return round(w, 2), round(h, 2)


def png_files(png_dir):
    d = Path(png_dir)
    found = {}
    for p in sorted(d.glob("*.png")):
        m = re.search(r"(?:^|[-_])p(\d+)\.png$", p.name) or re.search(r"^p(\d+)\.png$", p.name)
        if m:
            found[int(m.group(1))] = p
    return [found[k] for k in sorted(found)]


def analyze_png(path, page_h_mm, geom):
    """Ink / dark / bottom-gap for one page PNG. `geom` gives DOM geometry in mm."""
    from PIL import Image
    import numpy as np

    im = Image.open(path).convert("RGB")
    a = np.asarray(im, dtype=np.uint8)
    H, W = a.shape[0], a.shape[1]
    lum = (a[:, :, 0].astype(np.uint32) * 299
           + a[:, :, 1].astype(np.uint32) * 587
           + a[:, :, 2].astype(np.uint32) * 114) // 1000
    ink = lum < INK_LUM
    ink_ratio = float(ink.mean())
    dark_ratio = float((lum < DARK_LUM).mean())

    h8, w8 = H // BLOCK * BLOCK, W // BLOCK * BLOCK
    dark_solid = 0.0
    if h8 and w8:
        blocks = lum[:h8, :w8].reshape(h8 // BLOCK, BLOCK, w8 // BLOCK, BLOCK)
        bmean = blocks.mean(axis=(1, 3))
        dark_solid = float((bmean < DARK_LUM).mean())

    mm_per_px = page_h_mm / float(H)
    footer_top = geom.get("footer_top_mm")

    # G6 is about the MAIN column: measure ink inside .main's x-range only, so a
    # full-height rail/spine/vertical rule cannot fake a full page.
    cols = slice(0, W)
    main_box = geom.get("main_box") or {}
    x0mm, x1mm = 0.0, float(W) * mm_per_px
    if main_box and main_box.get("w", 0) > 20:
        a = max(0.0, float(main_box.get("x", 0)))
        b = min(float(W) * mm_per_px, float(main_box.get("right", 0)))
        if b - a > 20:
            cols = slice(int(round(a / mm_per_px)), int(round(b / mm_per_px)))
            x0mm, x1mm = a, b
    ink_main = ink[:, cols]

    # Only scan content above the footer band (page numbers are not "content").
    scan = ink_main
    if footer_top and 0.25 * page_h_mm < footer_top < page_h_mm + 2:
        # footer starts with its own rule/padding: keep its chrome out of content ink
        cut = max(0, int(round((footer_top - 2.0) / mm_per_px)))
        scan = ink_main[:cut, :]

    rows = np.nonzero(scan.any(axis=1))[0]
    if rows.size:
        last_ink_mm = float(rows[-1] + 1) * mm_per_px
    else:
        last_ink_mm = 0.0
    page_bottom_gap = max(0.0, page_h_mm - last_ink_mm)

    content_bottom = geom.get("content_bottom_mm") or (page_h_mm - geom.get("margin_b_mm", 12.7))
    margin_top = geom.get("margin_t_mm", 12.7)
    content_bottom = min(content_bottom, page_h_mm)
    gap = max(0.0, content_bottom - last_ink_mm)
    available = max(1.0, content_bottom - margin_top)
    fill = min(1.0, max(0.0, 1.0 - gap / available))

    return {
        "png": Path(path).name,
        "px": [W, H],
        "mm_per_px": round(mm_per_px, 4),
        "main_x_mm": [round(x0mm, 2), round(x1mm, 2)],
        "ink": round(ink_ratio, 4),
        "dark_ratio": round(dark_ratio, 4),
        "dark_solid_ratio": round(dark_solid, 4),
        "last_ink_mm": round(last_ink_mm, 2),
        "bottom_gap_mm": round(gap, 2),          # content blank (footer excluded)
        "page_bottom_gap_mm": round(page_bottom_gap, 2),  # literal, to page bottom
        "available_mm": round(available, 2),
        "content_bottom_mm": round(content_bottom, 2),
        "fill": round(fill, 4),
        "footer_excluded": bool(footer_top and 0.25 * page_h_mm < footer_top < page_h_mm + 2),
    }


def gate(name, passed, actual, threshold, reason):
    return {"pass": bool(passed), "actual": actual, "threshold": threshold, "reason": reason}


# --------------------------------------------------------------------------
# main
# --------------------------------------------------------------------------
def main(argv=None):
    ap = argparse.ArgumentParser(description="PivotPath print metrics + gates")
    ap.add_argument("--pdf")
    ap.add_argument("--png-dir")
    ap.add_argument("--html", help="source HTML; used for the Chrome --dump-dom probe")
    ap.add_argument("--dom-json", help="reuse a saved probe JSON instead of dumping")
    ap.add_argument("--pages", type=int, choices=[1, 2], default=2)
    ap.add_argument("--paper", choices=["letter", "a4"], default="letter")
    ap.add_argument("--out")
    ap.add_argument("--chrome")
    ap.add_argument("--keep-tmp", action="store_true")
    ap.add_argument("--no-fail", action="store_true", help="always exit 0")
    ap.add_argument("--quiet", action="store_true")
    args = ap.parse_args(argv)

    if not args.pdf and not args.png_dir and not args.dom_json:
        ap.error("need at least one of --pdf / --png-dir / --dom-json")

    warnings = []
    probe = None
    workdir = tempfile.mkdtemp(prefix="pp-metrics-", dir="/tmp")
    global chrome_bin
    chrome_bin = find_chrome(args.chrome)
    try:
        # ---------- DOM probe ----------
        if args.dom_json:
            probe = json.loads(Path(args.dom_json).read_text(encoding="utf-8"))
        elif args.html:
            if not chrome_bin:
                warnings.append("chrome not found: DOM probe skipped")
            else:
                probe, perr = probe_dom(args.html, workdir, chrome_bin)
                if probe is None:
                    warnings.append("DOM probe failed: %s" % (perr.get("error") or "unknown"))
                elif not probe.get("ok"):
                    warnings.append("DOM probe error: %s" % probe.get("error"))

        # ---------- PDF ----------
        pdf_pages = None
        pdf_size = None
        if args.pdf:
            p = Path(args.pdf)
            if not p.exists():
                print("ERROR: pdf not found: %s" % p, file=sys.stderr)
                return 2
            data = p.read_bytes()
            pdf_pages = pdf_page_count(data)
            pdf_size = pdf_page_size_mm(data)

        paper = args.paper
        paper_w, paper_h = PAPER_MM[paper]
        if pdf_size:
            # trust the real PDF media box for physical mm mapping
            if abs(pdf_size[1] - paper_h) > 1.5 or abs(pdf_size[0] - paper_w) > 1.5:
                warnings.append(
                    "paper mismatch: --paper=%s is %.1fx%.1fmm but PDF is %.1fx%.1fmm; "
                    "using PDF size for mm mapping" % (paper, paper_w, paper_h, pdf_size[0], pdf_size[1]))
            paper_w, paper_h = pdf_size

        dom_pages = {}
        if probe and probe.get("ok"):
            for pg in probe.get("pages") or []:
                dom_pages[pg.get("i")] = pg
        doc_info = (probe or {}).get("doc") or {}
        legacy = bool((probe or {}).get("legacy"))
        n_dom_pages = len(dom_pages)
        use_dom_geom = bool(probe and probe.get("ok") and not legacy and n_dom_pages >= (pdf_pages or 0))
        typo = (probe or {}).get("typo") or {}
        line_mm = (probe or {}).get("line_mm") or 0.0
        if line_mm <= 0:
            line_mm = 5.0  # 10pt / 1.42 fallback

        # expected page count: data-pages wins, else --pages
        expected = args.pages
        if doc_info.get("pages_attr") in ("1", "2"):
            expected = int(doc_info["pages_attr"])
            if expected != args.pages:
                warnings.append("data-pages=%s overrides --pages=%s" % (expected, args.pages))

        # ---------- per page ----------
        pngs = png_files(args.png_dir) if args.png_dir else []
        n_pages = pdf_pages if pdf_pages is not None else len(pngs)
        per_page = []
        for i in range(1, (n_pages or 0) + 1):
            pg = (dom_pages.get(i) or {}) if use_dom_geom else {}
            pad = pg.get("pad") or {}
            margin_t = pad.get("t", 12.7)
            margin_b = pad.get("b", 12.7)
            footer_top = (pg.get("pf") or {}).get("y")
            content_bottom = paper_h - margin_b
            if footer_top and footer_top > 0:
                content_bottom = min(content_bottom, footer_top)
            geom = {
                "margin_t_mm": margin_t, "margin_b_mm": margin_b,
                "footer_top_mm": footer_top, "content_bottom_mm": content_bottom,
                "main_box": pg.get("main"),
            }
            rec = {"i": i}
            if i <= len(pngs):
                rec.update(analyze_png(pngs[i - 1], paper_h, geom))
            else:
                rec.update({"png": None, "ink": None, "dark_ratio": None,
                            "dark_solid_ratio": None, "bottom_gap_mm": None,
                            "page_bottom_gap_mm": None, "fill": None})
                if args.png_dir:
                    warnings.append("missing PNG for page %d" % i)
            rec["dom"] = {
                "data_fill": pg.get("data_fill") or None,
                "footer_top_mm": footer_top,
                "main_last_bottom_mm": (pg.get("main") or {}).get("last_bottom"),
                "clipped": pg.get("clipped"),
                "blocks": pg.get("blocks"),
                "entries": pg.get("entries"),
                "rail_blocks": pg.get("rail_blocks"),
            }
            per_page.append(rec)

        # ---------- aggregate DOM values ----------
        min_margin_mm = None
        margin_method = "none"
        if probe and probe.get("ok") and probe.get("pages"):
            pads = []
            for pg in probe["pages"]:
                pd = pg.get("pad") or {}
                if pd:
                    pads.append(min(pd.get("t", 0), pd.get("r", 0), pd.get("b", 0), pd.get("l", 0)))
            if pads and max(pads) > 0.1:
                min_margin_mm = round(min(pads), 2)
                margin_method = "pg_padding"
        if min_margin_mm is None:
            min_margin_mm = 0.0
            if probe and probe.get("ok"):
                margin_method = "unavailable"
                warnings.append("cannot read .pg padding (no .pg/.doc padding); G3 requires manual check")

        overflow_x = (probe or {}).get("overflow_x") if probe and probe.get("ok") else None
        min_font_pt = None
        allt = (probe or {}).get("typo", {}).get("all") if probe and probe.get("ok") else None
        if allt:
            min_font_pt = allt.get("min_pt")

        def agg(*cat_names):
            for c in cat_names:
                t = typo.get(c)
                if t:
                    return t
            return None

        body = agg("body")
        rail = agg("rail")
        footer = agg("footer")
        all_body = agg("all")

        # ---------- gates ----------
        gates = {}
        details = {}

        # G1: pdf pages == data-pages, no clipped page, never a 3rd page
        clipped = [p["i"] for p in per_page if (p.get("dom") or {}).get("clipped")]
        doc_clipped = bool(doc_info.get("clipped")) if probe else False
        overflow_x_px = (probe or {}).get("overflow_x") if probe and probe.get("ok") else None
        if pdf_pages is None:
            g1 = gate("G1", False, None, {"pages": expected},
                      "no PDF given, page count unknown")
        else:
            ok = (pdf_pages == expected) and not clipped and not doc_clipped and pdf_pages in (1, 2) \
                and not (overflow_x_px and overflow_x_px > 0.5)
            why = []
            if pdf_pages != expected:
                why.append("PDF pages %d != target %d" % (pdf_pages, expected))
            if clipped:
                why.append("clipped page(s): %s (content taller than page)" % clipped)
            if doc_clipped:
                why.append("document scrollHeight > clientHeight (vertical overflow)")
            if overflow_x_px and overflow_x_px > 0.5:
                why.append("horizontal overflow %.1fpx" % overflow_x_px)
            if pdf_pages not in (1, 2):
                why.append("PDF pages %d outside 1..2" % pdf_pages)
            g1 = gate("G1", ok,
                      {"pages": pdf_pages, "clipped": clipped, "overflow_x_px": overflow_x_px},
                      {"pages": expected, "clipped": [], "overflow_x_px": 0},
                      "; ".join(why) if why else "pages=%d as targeted, no clipping/overflow" % pdf_pages)
        gates["G1"] = g1
        details["G1"] = g1

        # G2: body 9.5..11pt, rail >= 8.4, footer >= 7.5
        why = []
        actual = {}
        def label(sample):
            if not sample:
                return "?"
            return ("%s.%s" % (sample.get("tag"), sample.get("cls")) if sample.get("cls")
                    else sample.get("tag", "?"))

        if not body:
            why.append("no body text sample found")
        else:
            actual.update({"body_min_pt": body["min_pt"], "body_max_pt": body["max_pt"]})
            if body["min_pt"] < G2_BODY_MIN - EPS:
                why.append("body %.2fpt < %.1fpt (%s)" % (
                    body["min_pt"], G2_BODY_MIN, label(body.get("min_sample"))))
            if body["max_pt"] > G2_BODY_MAX + EPS:
                why.append("body %.2fpt > %.1fpt max (%s)" % (
                    body["max_pt"], G2_BODY_MAX, label(body.get("max_sample"))))
        if rail:
            actual["rail_min_pt"] = rail["min_pt"]
            if rail["min_pt"] < G2_RAIL_MIN - EPS:
                why.append("rail %.2fpt < %.1fpt (%s)" % (
                    rail["min_pt"], G2_RAIL_MIN, label(rail.get("min_sample"))))
        if footer:
            actual["footer_min_pt"] = footer["min_pt"]
            if footer["min_pt"] < G2_FOOT_MIN - EPS:
                why.append("footer %.2fpt < %.1fpt" % (footer["min_pt"], G2_FOOT_MIN))
        g2 = gate("G2", not why, actual,
                  {"body_pt": [G2_BODY_MIN, G2_BODY_MAX], "rail_min_pt": G2_RAIL_MIN,
                   "footer_min_pt": G2_FOOT_MIN},
                  "; ".join(why) if why else "font sizes in contract band")
        gates["G2"] = g2
        details["G2"] = g2

        # G3: each margin >= 12.7mm
        g3 = gate("G3", min_margin_mm is not None and min_margin_mm >= G3_MARGIN_MIN - 0.05,
                  {"min_margin_mm": min_margin_mm, "method": margin_method},
                  {"min_margin_mm": G3_MARGIN_MIN},
                  "min margin %.2fmm (%s) %s %.1fmm" % (
                      min_margin_mm or 0.0, margin_method,
                      ">=" if (min_margin_mm or 0) >= G3_MARGIN_MIN - 0.05 else "<",
                      G3_MARGIN_MIN) if margin_method != "unavailable"
                  else "cannot determine margins (no .pg padding / no probe)")
        gates["G3"] = g3
        details["G3"] = g3

        # G5: 2 pages -> running head + page number; 1 page -> neither
        why = []
        actual = None
        if not probe or not probe.get("ok"):
            why.append("no DOM probe")
        elif legacy or not doc_info.get("present"):
            why.append("no canonical DOM (<article class=doc> missing; legacy flow)")
        else:
            pages = probe.get("pages") or []
            p1 = next((p for p in pages if p["i"] == 1), {})
            p2 = next((p for p in pages if p["i"] == 2), {})
            rh1, rh2 = p1.get("rh"), p2.get("rh")
            pn1 = bool((p1.get("pf") or {}).get("has_page_no"))
            pn2 = bool((p2.get("pf") or {}).get("has_page_no"))
            actual = {"rh_p1": bool(rh1), "rh_p2": bool(rh2),
                      "page_no_p1": pn1, "page_no_p2": pn2,
                      "rh_text": (rh2 or rh1 or {}).get("text", "")[:60]}
            if expected == 2:
                if not (rh2 and (rh2.get("text") or "").strip()):
                    why.append("page 2 running head (.rh) missing/empty")
                if not pn1:
                    why.append("page 1 page number missing")
                if not pn2:
                    why.append("page 2 page number missing")
            else:
                if rh1 or rh2:
                    why.append("1-page doc must not have .rh running head")
                if pn1 or pn2:
                    why.append("1-page doc must not have page number")
        g5 = gate("G5", not why, actual,
                  {"pages": expected, "need": "rh+page number" if expected == 2 else "none"},
                  "; ".join(why) if why else "running head / page number as required")
        gates["G5"] = g5
        details["G5"] = g5

        # G6: fill >= 85% and bottom blank <= 2 lines, every page
        why = []
        fills = []
        gaps = []
        for p in per_page:
            if p.get("fill") is None:
                why.append("page %d: no PNG/fill" % p["i"])
                continue
            fills.append(p["fill"])
            gaps.append(p["bottom_gap_mm"])
            if p["fill"] < G6_FILL_MIN - EPS:
                why.append("page %d fill %.1f%% < %.0f%% (blank %.1fmm)" % (
                    p["i"], p["fill"] * 100, G6_FILL_MIN * 100, p["bottom_gap_mm"]))
            blank_limit = 2 * line_mm + 1.0
            if p["bottom_gap_mm"] > blank_limit:
                why.append("page %d bottom blank %.1fmm > 2 lines (%.1fmm)" % (
                    p["i"], p["bottom_gap_mm"], blank_limit))
        if not per_page:
            why.append("no pages measured")
        g6 = gate("G6", not why,
                  {"min_fill": round(min(fills), 4) if fills else None,
                   "max_bottom_gap_mm": round(max(gaps), 2) if gaps else None,
                   "line_mm": round(line_mm, 2)},
                  {"min_fill": G6_FILL_MIN,
                   "max_bottom_gap_mm": round(2 * line_mm + 1.0, 1)},
                  "; ".join(why) if why else "every page >=85% filled, bottom blank small")
        gates["G6"] = g6
        details["G6"] = g6

        # G10: dark solid area <= 20% per page
        why = []
        worst = None
        for p in per_page:
            ds = p.get("dark_solid_ratio")
            if ds is None:
                continue
            if worst is None or ds > worst["dark_solid_ratio"]:
                worst = p
            if ds > G10_DARK_MAX + 1e-9:
                why.append("page %d dark solid %.1f%% > %.0f%% (raw dark %.1f%%)" % (
                    p["i"], ds * 100, G10_DARK_MAX * 100, (p.get("dark_ratio") or 0) * 100))
        if not any(p.get("dark_solid_ratio") is not None for p in per_page):
            why.append("no page PNG available, dark area not measured")
        g10 = gate("G10", not why,
                   {"max_dark_solid_ratio": worst and worst["dark_solid_ratio"],
                    "page": worst and worst["i"],
                    "raw_dark_ratio": worst and worst["dark_ratio"]},
                   {"dark_solid_ratio": G10_DARK_MAX},
                   "; ".join(why) if why else "dark solid area within budget")
        gates["G10"] = g10
        details["G10"] = g10

        failed = [k for k, v in gates.items() if not v["pass"]]
        result = {
            "schema": SCHEMA,
            "input": {"pdf": args.pdf, "png_dir": args.png_dir, "html": args.html,
                      "paper": paper, "expected_pages": expected},
            "paper": {"name": args.paper, "w_mm": round(paper_w, 2), "h_mm": round(paper_h, 2),
                      "pdf_size_mm": pdf_size},
            "pages": pdf_pages if pdf_pages is not None else len(pngs),
            "per_page": per_page,
            "min_font_pt": min_font_pt,
            "min_margin_mm": min_margin_mm,
            "margin_method": margin_method,
            "overflow_x": overflow_x,
            "typography": typo,
            "line_mm": round(line_mm, 2),
            "dom": probe if (probe and probe.get("ok")) else {
                "present": False, "error": (probe or {}).get("error")},
            "gates": {k: v["pass"] for k, v in gates.items()},
            "gate_details": details,
            "all_pass": not failed,
            "failed": failed,
            "warnings": warnings,
            "notes": {
                "bottom_gap_mm": "blank height from last content ink (footer band excluded) "
                                 "to the content-area bottom; fill = 1 - bottom_gap_mm/available_mm",
                "page_bottom_gap_mm": "literal last-ink -> page bottom distance (includes bottom margin)",
                "dark_ratio": "pixels with luminance < 40% (raw)",
                "dark_solid_ratio": "8px blocks whose mean luminance < 40% (solid fills; text excluded) - G10 source",
            },
        }

        out = args.out
        if not out:
            base = Path(args.png_dir) if args.png_dir else Path(args.pdf).parent
            out = str(base / "metrics.json")
        Path(out).parent.mkdir(parents=True, exist_ok=True)
        Path(out).write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

        if not args.quiet:
            print("metrics: %d page(s), all_pass=%s" % (result["pages"] or 0, result["all_pass"]))
            for k in ("G1", "G2", "G3", "G5", "G6", "G10"):
                d = details[k]
                print("  %-3s %s  %s" % (k, "PASS" if d["pass"] else "FAIL", d["reason"]))
            for w in warnings:
                print("  ! %s" % w)

        if args.no_fail:
            return 0
        return 0 if result["all_pass"] else 3
    finally:
        if not args.keep_tmp:
            shutil.rmtree(workdir, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
