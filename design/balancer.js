/* PivotPath v7.1 page balancer — engine-side, no deps, runs once on load.
   .doc[data-pages="2"]: .entry/.sec (main) + .blk (rail) pg1 <-> pg2, dense/denser. */
(function () {
  'use strict';
  if (window.__PP_BALANCER__) return;
  window.__PP_BALANCER__ = true;
  function ready(fn) {
    if (document.readyState === 'complete') fn();
    else window.addEventListener('load', fn, { once: true });
  }
  ready(function () {
    var doc = document.querySelector('.doc');
    if (!doc || doc.getAttribute('data-pages') !== '2') return;   // 1 page: no-op
    try { balance(doc); } catch (e) { if (window.console) console.warn('[balancer]', e); }
  });
  function balance(doc) {
    var pgs = [].slice.call(doc.querySelectorAll('.pg'));
    var pg1 = doc.querySelector('.pg1') || pgs[0], pg2 = doc.querySelector('.pg2') || pgs[1];
    if (!pg1 || !pg2) return;
    var main1 = pg1.querySelector('.main'), main2 = pg2.querySelector('.main');
    if (!main1 || !main2) return;
    var rail1 = pg1.querySelector('.rail'), rail2 = pg2.querySelector('.rail');
    function num(v) { var n = parseFloat(v); return isFinite(n) ? n : 0; }
    function line(el) { var s = getComputedStyle(el), l = num(s.lineHeight); return l > 0 ? l : num(s.fontSize) * 1.4; }
    function box(el) { return el.getBoundingClientRect(); }
    function top(pg) { return box(pg).top + num(getComputedStyle(pg).paddingTop); }
    function floor(pg) {                            // bottom of usable content area
      var b = box(pg).bottom - num(getComputedStyle(pg).paddingBottom), pf = pg.querySelector('.pf');
      // footer sits in flow: reserve its height (and if already pushed out, still reserve it)
      return pf ? Math.min(b - box(pf).height - 1, box(pf).top) : b;
    }
    function lastBottom(root) {                     // bottom of the last text line
      var b = -Infinity, w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, null), n;
      while ((n = w.nextNode())) {
        if (!n.nodeValue || !n.nodeValue.trim()) continue;
        var el = n.parentElement;
        if (!el || el.closest('.pf, .rh, .spine')) continue;
        var r = document.createRange(); r.selectNodeContents(n);
        var rects = r.getClientRects();
        for (var i = 0; i < rects.length; i++) if (rects[i].height > 0) b = Math.max(b, rects[i].bottom);
      }
      return isFinite(b) ? b : box(root).top;
    }
    function fillOf(pg) {
      var t = top(pg), f = floor(pg), lb = lastBottom(pg);
      return (!isFinite(lb) || f <= t) ? 0 : Math.max(0, Math.min(1, (lb - t) / (f - t)));
    }
    function setFill() {
      [pg1, pg2].forEach(function (pg) { pg.setAttribute('data-fill', fillOf(pg).toFixed(2)); });
    }
    // 用真实测量二分求 --fill：找到"刚好不越过页底"的最大留白拉伸。
    // 引擎估算值/模板默认值只是起点；JS 不跑时仍用它们兜底。
    function stretch(pg) {
      var fl = floor(pg);
      if (lastBottom(pg) >= fl - 2) return;
      var cur = parseFloat(getComputedStyle(pg).getPropertyValue('--fill')) || 1;
      var lo = cur, hi = 3.0;
      pg.style.setProperty('--fill', hi.toFixed(3));
      if (lastBottom(pg) < fl - 2) return;            // 3.0 都填不满（内容太少，交给模板）
      for (var i = 0; i < 6; i++) {
        var mid = (lo + hi) / 2;
        pg.style.setProperty('--fill', mid.toFixed(3));
        if (lastBottom(pg) > fl - 2) hi = mid; else lo = mid;
      }
      pg.style.setProperty('--fill', lo.toFixed(3));
    }
    function over(pg) { return lastBottom(pg) > floor(pg) + 0.5; }   // truly clipped
    function railOver(pg, rail) { return lastBottom(rail) > floor(pg) + 0.5; }   // rail column
    function free(pg) { return floor(pg) - 2 * line(pg) - lastBottom(pg); }
    // movable units: .entry of a multi-entry .sec first, else the whole block
    function units(main) {
      var out = [];
      [].slice.call(main.children).forEach(function (sec) {
        if (sec.classList.contains('sec')) {
          var ents = [].slice.call(sec.querySelectorAll(':scope > .entry'));
          if (ents.length > 1) {
            ents.forEach(function (en) { out.push({ node: en, sec: sec, whole: false }); });
            return;
          }
        }
        out.push({ node: sec, sec: null, whole: true });
      });
      return out;
    }
    function firstOver(main) {                      // content bottom > floor - 2 lines
      var limit = floor(main.closest('.pg')) - 2 * line(main), u = units(main);
      for (var i = 0; i < u.length; i++) if (box(u[i].node).bottom > limit) return i;
      return -1;
    }
    function moveSuffix(main, dst, idx) {
      var u = units(main)[idx], moved = 0;
      if (!u) return 0;
      if (!u.whole) {
        var ents = [].slice.call(u.sec.querySelectorAll(':scope > .entry')), k = ents.indexOf(u.node);
        if (k > 0) {                                  // section header stays on pg1
          ents.slice(k).forEach(function (en) { en.__ppHome = u.sec; dst.appendChild(en); moved++; });
          var sib = u.sec.nextElementSibling;
          while (sib) { var nx = sib.nextElementSibling; dst.appendChild(sib); moved++; sib = nx; }
          return moved;
        }
        u = { node: u.sec };                          // would orphan the header: move whole .sec
      }
      var node = u.node;
      while (node) { var next = node.nextElementSibling; dst.appendChild(node); moved++; node = next; }
      return moved;
    }

    // ---- 章节拆分：越界时只搬越界的条目，并把章节标题克隆到 p2 标 "(continued)" ----
    // 之前整节搬会把 p1 打空（只剩摘要/亮点），p2 再越界，是 9 套模板不收敛的根因。
    function secHead(sec) {
      for (var i = 0; i < sec.children.length; i++) {
        if (!sec.children[i].classList.contains('entry')) return sec.children[i];
      }
      return null;
    }
    function contSection(sec, main2) {
      var type = sec.getAttribute('data-type') || '';
      for (var i = 0; i < main2.children.length; i++) {
        var c = main2.children[i];
        if (c.classList && c.classList.contains('sec') &&
            c.getAttribute('data-cont') === '1' &&
            (c.getAttribute('data-type') || '') === type) return c;
      }
      var clone = sec.cloneNode(false);
      clone.setAttribute('data-cont', '1');
      var h = secHead(sec);
      if (h) {
        var hc = h.cloneNode(true);
        var mark = document.createElement('span');
        mark.className = 'sec-cont';
        mark.textContent = (document.documentElement.lang || '').indexOf('zh') === 0 ? '（续）' : ' (continued)';
        hc.appendChild(mark);
        clone.appendChild(hc);
      }
      main2.insertBefore(clone, main2.firstChild);   // 承接节紧贴 p2 顶部，保持阅读顺序
      return clone;
    }
    // 回填用：p1 没有同类型章节时，在 main1 末尾新建一个（不带 "(continued)"，
    // 因为这一节在第 1 页就是正文开头）。
    function tailSection(sec, main1) {
      var type = sec.getAttribute('data-type') || '';
      for (var i = main1.children.length - 1; i >= 0; i--) {
        var c = main1.children[i];
        if (c.classList && c.classList.contains('sec') && (c.getAttribute('data-type') || '') === type) return c;
      }
      var clone = sec.cloneNode(false);
      var h = secHead(sec);
      if (h) clone.appendChild(h.cloneNode(true));
      main1.appendChild(clone);
      return clone;
    }
    function splitSection(sec, main2) {
      var br = floor(pg1) - 2 * line(pg1);
      var ents = [].slice.call(sec.children).filter(function (c) { return c.classList.contains('entry'); });
      if (!ents.length) return 0;
      var over = ents.filter(function (e) { return box(e).bottom > br; });
      if (!over.length || over.length === ents.length) return 0;   // 全越界 → 交给整节搬
      var clone = contSection(sec, main2);
      over.forEach(function (e) { clone.appendChild(e); });
      return over.length;
    }
    setFill();
    var guard = 0;
    while (rail1 && rail2 && railOver(pg1, rail1) && guard++ < 20) {   // 1) rail first
      var blk = [].slice.call(rail1.children).filter(function (n) {
        return box(n).bottom > floor(pg1) - 2 * line(pg1);
      })[0];
      if (!blk) break;
      rail2.appendChild(blk);
      setFill();
    }
    guard = 0;
    while (over(pg1) && guard++ < 40) {             // 2) pg1 main overflow -> pg2
      var moved = 0, secs = [].slice.call(main1.children).filter(function (n) { return n.classList.contains('sec'); });
      for (var si = secs.length - 1; si >= 0; si--) {
        if (box(secs[si]).bottom <= floor(pg1) - 2 * line(pg1)) break;
        moved = splitSection(secs[si], main2);
        if (moved) break;
      }
      if (!moved && !moveSuffix(main1, main2, firstOver(main1))) break;
      setFill();
    }
    guard = 0;
    while (fillOf(pg1) < 0.92 && guard++ < 16) {    // 3) too empty -> 先搬内容，再谈拉伸
      var u = units(main2)[0];
      if (!u) break;
      var target = null;
      if (u.whole) {
        target = main1;
      } else {
        // 单条回拉：插到 p1 同类型章节的末尾（顺序不变）。
        // 找不到同类型章节 = 该章节标题还在 p2，单搬一条会变成没有标题的孤儿，放弃。
        var type = u.sec.getAttribute('data-type') || '';
        for (var k = main1.children.length - 1; k >= 0; k--) {
          var c = main1.children[k];
          if (c.classList && c.classList.contains('sec') &&
              (c.getAttribute('data-type') || '') === type) { target = c; break; }
        }
        if (!target) target = tailSection(u.sec, main1);
      }
      if (box(u.node).height + line(pg1) > free(pg1)) break;
      target.appendChild(u.node);
      setFill();
    }
    // 1 页越界同样要收：原来只判 over(pg2)，导致"1 页版差 5–10mm"永远无法靠 dense 救回。
    for (var i = 0, lv = ['dense', 'denser']; i < lv.length && (over(pg1) || over(pg2)); i++) {
      doc.classList.add(lv[i]); setFill();
    }
    if (!over(pg1) && !over(pg2)) { stretch(pg1); stretch(pg2); }
    setFill();
    doc.setAttribute('data-balance', over(pg2) || over(pg1) ? 'overflow' : 'ok');
  }
})();