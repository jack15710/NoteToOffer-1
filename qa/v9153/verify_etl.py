#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v9.15.3 §10.6 / §10.9 聚合验收：跑 ETL 两次（幂等）→ 核对 agg 六段 → 导出 CSV。

用法：
  python3 qa/v9153/verify_etl.py --base http://127.0.0.1:18081 \
      --token <admin> --db /tmp/v9153_funnel/pivotpath.db --day 2026-11-11 \
      --out qa/evidence/v9153/data
"""
import argparse
import csv
import json
import os
import sqlite3
import sys
import urllib.request

PASS, FAIL = 0, 0


def check(name, ok, detail=""):
    global PASS, FAIL
    PASS += 1 if ok else 0
    FAIL += 0 if ok else 1
    print(("  ✅ " if ok else "  ❌ ") + name + ((" · " + str(detail)) if detail != "" else ""))


def post(base, path, token, body):
    req = urllib.request.Request(base + path, data=json.dumps(body).encode(), method="POST")
    req.add_header("Authorization", "Bearer " + token)
    req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req, timeout=120) as r:
        return json.loads(r.read().decode())


def dump_csv(db, out, sql, name):
    con = sqlite3.connect(db, timeout=30)
    cur = con.execute(sql)
    cols = [d[0] for d in cur.description]
    rows = cur.fetchall()
    con.close()
    path = os.path.join(out, name)
    with open(path, "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(cols)
        w.writerows(rows)
    print(f"  · CSV {name}: {len(rows)} rows")
    return rows


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:18081")
    ap.add_argument("--token", required=True)
    ap.add_argument("--db", default="/tmp/v9153_funnel/pivotpath.db")
    ap.add_argument("--day", default="2026-11-11")
    ap.add_argument("--out", default="qa/evidence/v9153/data")
    ap.add_argument("--expect-downloads", type=int, default=120)
    ap.add_argument("--expect-revenue", type=float, default=184.90)
    ap.add_argument("--expect-purchases", type=int, default=10)
    args = ap.parse_args()
    os.makedirs(args.out, exist_ok=True)
    day = args.day

    print("── ETL 第一次 ──")
    r1 = post(args.base, "/api/admin/analytics/etl", args.token, {"day": day})
    print("  counts:", r1["data"]["counts"])
    con = sqlite3.connect(args.db, timeout=30)
    snap1 = con.execute("select downloads,first_opens,new_accounts,dau_open,dau_use,payers,revenue_usd from agg_daily_overview where date=?", (day,)).fetchone()
    fun1 = con.execute("select step,users from agg_funnel_daily where date=? order by step", (day,)).fetchall()
    con.close()

    print("── ETL 第二次（幂等）──")
    r2 = post(args.base, "/api/admin/analytics/etl", args.token, {"day": day})
    print("  counts:", r2["data"]["counts"])
    con = sqlite3.connect(args.db, timeout=30)
    snap2 = con.execute("select downloads,first_opens,new_accounts,dau_open,dau_use,payers,revenue_usd from agg_daily_overview where date=?", (day,)).fetchone()
    fun2 = con.execute("select step,users from agg_funnel_daily where date=? order by step", (day,)).fetchall()
    con.close()

    check("两次 ETL 聚合结果一致（幂等）", snap1 == snap2 and fun1 == fun2)
    check("agg_funnel_daily 恰好 5 行", len(fun1) == 5, fun1)
    check("下载基线 = %d" % args.expect_downloads, snap1[0] == args.expect_downloads, snap1[0])
    check("首次打开 = 100", snap1[1] == 100, snap1[1])
    check("新账号 = 100", snap1[2] == 100, snap1[2])
    check("DAU-打开 = 100", snap1[3] == 100, snap1[3])
    check("DAU-使用 = 60", snap1[4] == 60, snap1[4])
    check("付费人数 = %d" % args.expect_purchases, snap1[5] == args.expect_purchases, snap1[5])
    check("收入 = %.2f USD" % args.expect_revenue, abs((snap1[6] or 0) - args.expect_revenue) < 0.01, snap1[6])
    funnel = dict(fun1)
    for step, want in (("open", 100), ("onboarding", 80), ("feature", 60), ("paywall", 20), ("purchase", 10)):
        check(f"漏斗 {step} = {want}", funnel.get(step) == want, funnel.get(step))

    con = sqlite3.connect(args.db, timeout=30)
    n_user_day = con.execute("select count(*) from fact_user_day where date=?", (day,)).fetchone()[0]
    n_feature_day = con.execute("select count(*) from fact_feature_day where date=?", (day,)).fetchone()[0]
    n_rev_rows, rev_sum = con.execute("select count(*), coalesce(sum(net_usd),0) from fact_revenue where substr(occurred_at,1,10)=?", (day,)).fetchone()
    n_llm, llm_models = con.execute("select count(*), group_concat(distinct provider||'/'||model) from fact_llm_call").fetchone()
    con.close()
    check("fact_user_day 100 行", n_user_day == 100, n_user_day)
    check("fact_feature_day 60 行", n_feature_day == 60, n_feature_day)
    check("fact_revenue 10 行 / Σ=%.2f" % args.expect_revenue, n_rev_rows == args.expect_purchases and abs(rev_sum - args.expect_revenue) < 0.01, f"{n_rev_rows}/{rev_sum:.2f}")
    check("fact_llm_call 有真实调用", n_llm > 0, f"{n_llm} 次 / {llm_models}")

    dump_csv(args.db, args.out, f"select * from agg_daily_overview where date='{day}'", "agg_daily_overview.csv")
    dump_csv(args.db, args.out, f"select * from agg_funnel_daily where date='{day}' order by step", "agg_funnel_daily.csv")
    dump_csv(args.db, args.out, f"select * from fact_user_day where date='{day}' order by account_id", "fact_user_day.csv")
    dump_csv(args.db, args.out, f"select * from fact_feature_day where date='{day}' order by account_id,feature", "fact_feature_day.csv")
    dump_csv(args.db, args.out, "select * from fact_revenue order by occurred_at", "fact_revenue.csv")
    dump_csv(args.db, args.out, "select * from fact_llm_call order by occurred_at", "fact_llm_call.csv")
    dump_csv(args.db, args.out, "select * from fact_store_download", "fact_store_download.csv")

    print(f"══ 结果: PASS={PASS} FAIL={FAIL} ══")
    sys.exit(1 if FAIL else 0)


if __name__ == "__main__":
    main()
