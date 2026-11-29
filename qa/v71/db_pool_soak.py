#!/usr/bin/env python3
"""db_pool_soak.py — PivotPath v7.1 连接池/挂起回归压测（QA 工具，不参与产品构建）。

用途：对本地 SQLite（或 PostgreSQL）测试服务重复首页/状态/历史/岗位请求，
验证 database/sql 连接池不被占满、`/api/health`、`/api/auth/device`、
`/api/home/status` 在压测后仍能在超时内返回。

背景（v7.1 r24）：`entitlements.Tier` 曾在 rows 未 Close 时查询
`configcatalog.GraySKUCompatibleIDs`，第 2 次查询要第二条连接；SQLite 池上限 4，
8 并发首页请求足以把 4 条连接全部占在“持 rows 等连接”上，池永久耗尽：
`/api/health` 正常（不查库），`/api/auth/device`、`/api/home/status` 永久挂起。
见 qa/v71/db-pool-audit.md。

用法：
  # 先启动干净测试服务（示例见 qa/v71/repro_db_pool_hang.sh）
  python3 qa/v71/db_pool_soak.py --base-url http://127.0.0.1:18099 \
      --requests 300 --concurrency 12

退出码：0 = 全部请求 + 压测后探针在超时内成功；1 = 有失败/超时。
"""
import argparse
import json
import statistics
import sys
import threading
import time
import urllib.error
import urllib.request

DEFAULT_PATHS = [
    "/api/home/status",     # 首页状态条（根因路径：Tier × 11）
    "/api/resume/history",  # 历史交付版本库
    "/api/jobs",            # 岗位列表
    "/api/invite/status",   # 权益状态（Tier + 7×Status）
    "/api/resume/profile",  # 简历档案
]


def request_json(base, path, token=None, body=None, timeout=10.0):
    data = None
    headers = {}
    if token:
        headers["Authorization"] = "Bearer " + token
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(base + path, data=data, headers=headers)
    t0 = time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read()
            return resp.status, (time.perf_counter() - t0) * 1000.0, raw
    except urllib.error.HTTPError as e:
        e.read()
        return e.code, (time.perf_counter() - t0) * 1000.0, b""
    except Exception:
        return None, (time.perf_counter() - t0) * 1000.0, b""


def auth_device(base, device_id, timeout):
    code, ms, raw = request_json(
        base, "/api/auth/device", body={"device_id": device_id, "device": "ios-device"}, timeout=timeout
    )
    token = ""
    if code == 200:
        try:
            token = json.loads(raw)["data"]["tokens"]["access_token"]
        except Exception:
            token = ""
    return code, ms, token


def pct(values, p):
    if not values:
        return 0.0
    values = sorted(values)
    idx = min(len(values) - 1, int(round((p / 100.0) * (len(values) - 1))))
    return values[idx]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base-url", default="http://127.0.0.1:18099")
    ap.add_argument("--requests", type=int, default=300)
    ap.add_argument("--concurrency", type=int, default=12)
    ap.add_argument("--timeout", type=float, default=5.0, help="单请求超时（秒）")
    ap.add_argument("--device-id", default="db-pool-soak-0001")
    ap.add_argument("--token", default="", help="复用已有 access token；缺省走 /api/auth/device 建号")
    ap.add_argument("--paths", default=",".join(DEFAULT_PATHS), help="逗号分隔的压测路径")
    args = ap.parse_args()

    base = args.base_url.rstrip("/")
    paths = [p.strip() for p in args.paths.split(",") if p.strip()]
    if not paths:
        print("FAIL: --paths 为空")
        return 1

    code, ms, _ = request_json(base, "/api/health", timeout=args.timeout)
    if code != 200:
        print(f"FAIL: 服务未就绪 /api/health -> {code} ({ms:.1f}ms)")
        return 1
    print(f"health OK {ms:.1f}ms  base={base}  N={args.requests} C={args.concurrency} timeout={args.timeout}s")

    token = args.token
    if not token:
        code, ms, token = auth_device(base, args.device_id, args.timeout)
        if code != 200 or not token:
            print(f"FAIL: /api/auth/device -> {code} ({ms:.1f}ms)；若为 429 请等 1 分钟或换 --device-id/IP")
            return 1
        print(f"auth/device OK {ms:.1f}ms  token={token[:12]}…")

    # 压测期间持续探活：连接池耗尽时 health 仍应 200（不查库），
    # 但要记录探活失败（服务端整体不可用时才会失败）。
    stop = threading.Event()
    health_fail = []
    health_ok = [0]

    def health_monitor():
        while not stop.is_set():
            c, _, _ = request_json(base, "/api/health", timeout=2.0)
            if c == 200:
                health_ok[0] += 1
            else:
                health_fail.append(c)
            stop.wait(0.2)

    mon = threading.Thread(target=health_monitor, daemon=True)
    mon.start()

    results = {}
    lock = threading.Lock()
    lat_all = []
    t0 = time.perf_counter()

    def worker(idx):
        p = paths[idx % len(paths)]
        c, ms, _ = request_json(base, p, token=token, timeout=args.timeout)
        with lock:
            results.setdefault(p, []).append((c, ms))
            lat_all.append(ms)

    threads = []
    next_i = 0
    for _ in range(min(args.concurrency, args.requests)):
        t = threading.Thread(target=worker, args=(next_i,))
        next_i += 1
        t.start()
        threads.append(t)
    while next_i < args.requests:
        # 简单保持 C 个并发
        threads = [t for t in threads if t.is_alive()]
        while len(threads) < args.concurrency and next_i < args.requests:
            t = threading.Thread(target=worker, args=(next_i,))
            next_i += 1
            t.start()
            threads.append(t)
        time.sleep(0.002)
    for t in threads:
        t.join()

    elapsed = time.perf_counter() - t0
    stop.set()
    mon.join(timeout=3)

    total_ok = sum(1 for lst in results.values() for c, _ in lst if c == 200)
    total_fail = sum(1 for lst in results.values() for c, _ in lst if c != 200)
    lat_sorted = sorted(lat_all)
    print(f"\n压测结果：{total_ok}/{args.requests} 成功，{total_fail} 失败，耗时 {elapsed:.2f}s")
    print(f"延迟 ms：p50={pct(lat_sorted,50):.1f} p95={pct(lat_sorted,95):.1f} max={max(lat_sorted) if lat_sorted else 0:.1f}")
    for p in paths:
        lst = results.get(p, [])
        ok = sum(1 for c, _ in lst if c == 200)
        codes = {}
        for c, _ in lst:
            codes[c] = codes.get(c, 0) + 1
        print(f"  {p:28s} {ok}/{len(lst)}  {codes}")
    print(f"health 探活：{health_ok[0]} 次成功，{len(health_fail)} 次失败 {health_fail[:5]}")

    # 压测后探针：必须都在超时内返回，证明没有永久挂起。
    post = []
    c1, ms1, _ = request_json(base, "/api/health", timeout=args.timeout)
    post.append(("health", c1, ms1))
    c2, ms2, tok2 = auth_device(base, args.device_id + "-post", args.timeout)
    post.append(("auth/device", c2, ms2))
    c3, ms3, _ = request_json(base, "/api/home/status", token=token, timeout=args.timeout)
    post.append(("home/status", c3, ms3))
    print("\n压测后探针：")
    for name, c, ms in post:
        print(f"  {name:14s} -> {c}  {ms:.1f}ms")
    if tok2:
        token = tok2  # 刷新后的 token（旧 token 仍有效，这里只是保持语义）

    ok = total_fail == 0 and all(c == 200 for _, c, _ in post)
    print("\nPASS: 连接池无挂起，压测后端点正常" if ok else "\nFAIL: 存在失败/挂起，见上")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
