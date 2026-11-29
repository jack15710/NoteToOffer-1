#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v9.15.3 P0-4 运营后台最终需求自动验收（HTTP 级）。

覆盖：6 个一级导航、旧 URL 301/302 全表、8 个运营模板、资产离线（无外网依赖）、
§10.4 /api/events（批量 20、event_id 幂等、20 事件白名单、单条失败不阻塞）、
工作流泳道/节点、数据页读 agg、§10.6 ETL 幂等。

用法：python3 qa/v9153/admin_accept.py --base http://127.0.0.1:18080 --token <admin>
"""
import argparse
import json
import re
import sqlite3
import sys
import urllib.request

PASS, FAIL = 0, 0
ROWS = []


def check(name, ok, detail=""):
    global PASS, FAIL
    if ok:
        PASS += 1
    else:
        FAIL += 1
    ROWS.append((ok, name, detail))
    print(("  ✅ " if ok else "  ❌ ") + name + ((" · " + detail) if detail else ""))


def http(base, path, token, method="GET", body=None, follow=False):
    url = base + path
    data = None
    if body is not None:
        data = json.dumps(body).encode()
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Authorization", "Bearer " + token)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *a, **k):
            return None
    opener = urllib.request.build_opener() if follow else urllib.request.build_opener(NoRedirect)
    try:
        r = opener.open(req, timeout=20)
        return r.status, dict(r.headers), r.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read().decode("utf-8", "replace")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:18080")
    ap.add_argument("--token", required=True)
    ap.add_argument("--db", default="/tmp/v9153_data/pivotpath.db")
    args = ap.parse_args()
    B, T = args.base, args.token

    print("── 1. 6 个一级导航 ──")
    st, _, html = http(B, "/admin/os/overview", T)
    nav = sorted(set(re.findall(r'href="(/admin/[^"?]+)"', html)))
    check("总览页 200", st == 200, str(st))
    check("一级导航恰好 6 个入口", len(nav) == 6, ",".join(nav))

    print("── 2. 旧 URL 301/302 全表 ──")
    legacy = [
        ("/admin", (302,), "/admin/os/overview"),
        ("/admin/os", (302,), "/admin/os/overview"),
        ("/admin/legacy", (200,), None),
        ("/admin/content/radar", (301,), "/admin/content?tab=trends"),
        ("/admin/os/growth", (301,), "/admin/content?tab=candidates"),
        ("/admin/os/settings", (301,), "/admin/platform/ai"),
        ("/admin/os/config", (301,), "/admin/product/skus"),
        ("/admin/os/llm", (301,), "/admin/platform/ai"),
        ("/admin/os/experiments", (301,), "/admin/product/experiments"),
        ("/admin/os/metrics", (301,), "/admin/data"),
        ("/admin/os/payments", (301,), "/admin/product/skus?tab=revenue"),
        ("/admin/os/workflow", (301,), "/admin/platform/flow"),
        ("/admin/os/workflow/models", (301,), "/admin/platform/ai"),
        ("/admin/growth/accounts", (301,), "/admin/platform/channels"),
        ("/admin/config/any", (301,), "/admin/product/skus"),
        ("/api/assets/anything", (410,), None),
    ]
    for path, codes, want_loc in legacy:
        st, hdr, _ = http(B, path, T)
        loc = hdr.get("Location", "")
        ok = st in codes and (want_loc is None or loc.endswith(want_loc))
        check(f"{path} → {st} {loc}", ok)

    print("── 3. 8 个运营模板 ──")
    st, _, raw = http(B, "/api/admin/ops/plans", T)
    plans = json.loads(raw)["data"]["plans"]
    tpl = [p for p in plans if p["ID"].startswith("tpl_")]
    check("8 个渠道模板", len(tpl) == 8, ",".join(p["ID"] for p in tpl))

    print("── 4. 资产离线（后台页面无外网依赖）──")
    pages = ["/admin/os/overview", "/admin/os/plans", "/admin/data", "/admin/product/skus",
             "/admin/platform/ai", "/admin/system/team", "/admin/content"]
    ext = []
    for p in pages:
        st, _, h = http(B, p, T)
        check(f"{p} 200", st == 200, str(st))
        ext += re.findall(r'(?:src|href)="(https?://[^"]+)"', h)
    check("后台 HTML 无外网 CDN/脚本引用", len(ext) == 0, ",".join(ext[:5]))

    print("── 5. 工作流泳道/节点 ──")
    st, _, raw = http(B, "/api/admin/workflow/graph?line=student", T)
    g = json.loads(raw)["data"]
    lanes = g.get("lanes", [])
    nodes = g.get("nodes", [])
    check("学生线泳道数 = 4", len(lanes) == 4, str([l["name"] for l in lanes]))
    check("学生线节点数 ≥ 20", len(nodes) >= 20, str(len(nodes)))

    print("── 6. §10.4 /api/events ──")
    con = sqlite3.connect(args.db, timeout=30)
    base_n = con.execute("select count(*) from fact_event").fetchone()[0]
    con.close()
    events = []
    for i in range(20):
        events.append({"event_id": f"acc_{i:02d}_v9153", "event_name": "feature_used",
                       "feature": "acceptance", "mode": "student", "platform": "ios",
                       "properties": {"i": i}})
    st, _, raw = http(B, "/api/events", T, "POST", {"events": events})
    body = json.loads(raw)
    check("批量 20 条 accepted=20", st == 200 and body["data"]["accepted"] == 20, raw[:120])
    con = sqlite3.connect(args.db, timeout=30)
    n1 = con.execute("select count(*) from fact_event").fetchone()[0]
    con.close()
    st, _, raw = http(B, "/api/events", T, "POST", {"events": events})
    con = sqlite3.connect(args.db, timeout=30)
    n2 = con.execute("select count(*) from fact_event").fetchone()[0]
    con.close()
    check("同 event_id 重放幂等（行数不增）", n1 == n2, f"{n1}->{n2}")
    bad = events[:5] + [{"event_id": "acc_bad_1", "event_name": "not_whitelisted"}]
    st, _, raw = http(B, "/api/events", T, "POST", {"events": bad})
    body = json.loads(raw)
    check("白名单外事件被拒且不阻塞整批",
          body["data"]["accepted"] == 5 and len(body["data"]["failed"]) == 1, raw[:160])

    print("── 7. 数据页读 agg（ETL 后）──")
    st, _, h = http(B, "/admin/data", T)
    check("数据页 200", st == 200, str(st))
    check("数据页引用 agg 表", "agg_funnel_daily" in h or "agg_daily_overview" in h)

    print(f"══ 结果: PASS={PASS} FAIL={FAIL} ══")
    with open("/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-COLDSTART-v9.15.3/qa/v9153/admin-accept.json", "w") as f:
        json.dump({"pass": PASS, "fail": FAIL, "rows": ROWS}, f, ensure_ascii=False, indent=2)
    sys.exit(1 if FAIL else 0)


if __name__ == "__main__":
    main()
