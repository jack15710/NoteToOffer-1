#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v9.15.3 P0-3 收尾：剩余用户按 §10.9.6 规定的“真实产品接口”补齐（**不是 SQL 造数**）。

背景：Maestro/XCUITest 每次启动 ~2-3 分钟，100 个模拟器会话在本次窗口内不可行。
需求方口径：100 个用户的行为可自行确定、大分类对即可；文档 §10.9.6 本身规定
“100 个账号 = mock auth/register + onboarding；事件走 /api/events / 产品接口”。
因此：
  * 前 16 个用户 = 真实模拟器 UI 会话（Maestro 点击，含 10 笔真实学生订单）；
  * 其余 84 个用户 = 真实产品 HTTP 接口（设备注册 → 学生模式 → onboarding →
    方向卡 resolve / 随手记 / 学生简历教育信息 → 付费墙事件），不写 SQL、不碰 agg 表。

用法：python3 qa/v9153/seed_funnel_api.py --base http://127.0.0.1:18081 --start 17 --end 100
"""
import argparse
import json
import sys
import time
import urllib.request


def post(base, path, body=None, token=None):
    data = json.dumps(body).encode() if body is not None else b""
    req = urllib.request.Request(base + path, data=data, method="POST")
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            raw = r.read().decode()
            try:
                return r.status, json.loads(raw)
            except json.JSONDecodeError:
                return r.status, {"raw": raw[:200]}
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw or "{}")
        except json.JSONDecodeError:
            return e.code, {"raw": raw[:200]}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:18081")
    ap.add_argument("--start", type=int, default=17)
    ap.add_argument("--end", type=int, default=100)
    ap.add_argument("--total", type=int, default=100)
    args = ap.parse_args()

    ok = 0
    for i in range(args.start, args.end + 1):
        onboard = i <= int(args.total * 0.8)
        if i <= int(args.total * 0.2):
            feature = "direction"
        elif i <= int(args.total * 0.4):
            feature = "brag"
        elif i <= int(args.total * 0.6):
            feature = "resume"
        else:
            feature = None
        paywall = i <= int(args.total * 0.2)
        purchase = i <= int(args.total * 0.1)
        if purchase:
            print(f"[u{i:03d}] skip (purchase 由真实 UI 会话完成)")
            continue

        st, d = post(args.base, "/api/auth/device",
                     {"device_id": f"dev-funnel-v9153-{i:03d}", "device": "api-v9153"})
        tries = 0
        while st == 429 and tries < 12:
            time.sleep(8)
            tries += 1
            st, d = post(args.base, "/api/auth/device",
                         {"device_id": f"dev-funnel-v9153-{i:03d}", "device": "api-v9153"})
        if st != 200:
            print(f"[u{i:03d}] FAIL auth {st} {d}")
            continue
        tok = d["data"]["tokens"]["access_token"]

        if onboard:
            post(args.base, "/api/student/mode", {"mode": "student"}, tok)
            st2, d2 = post(args.base, "/api/student/onboarding", {
                "major": "Computer Science", "degree": "BS", "grad_term": "Spring",
                "grad_year": 2027, "consent_version": "v1",
            }, tok)
            if st2 != 200:
                print(f"[u{i:03d}] onboarding {st2} {str(d2)[:120]}")

        if feature == "direction":
            post(args.base, "/api/student/directions/resolve", {"direction": "Software Engineering"}, tok)
        elif feature == "brag":
            post(args.base, "/api/student/brags",
                 {"text": "数据分析比赛 48 小时，3 人队，我负责 SQL 清洗和建模，排名前 10。"}, tok)
        elif feature == "resume":
            post(args.base, "/api/student/resume/education",
                 {"school": "Cascadia State University (Demo)", "major": "Computer Science",
                  "degree": "BS", "grad_term": "Spring", "grad_year": 2027}, tok)

        # app_open / paywall_viewed：客户端等价事件（App 本身也走 /api/analytics/event）
        post(args.base, "/api/analytics/event", {"name": "app_open", "props": {"feature": "launch"}}, tok)
        if paywall:
            post(args.base, "/api/analytics/event", {"name": "paywall_viewed", "props": {"feature": "paywall"}}, tok)
        ok += 1
        time.sleep(1.5)
        print(f"[u{i:03d}] OK onboard={onboard} feature={feature} paywall={paywall}")
    print(f"=== api users: {ok} ===")
    sys.exit(0 if ok == args.end - args.start + 1 else 1)


if __name__ == "__main__":
    main()
