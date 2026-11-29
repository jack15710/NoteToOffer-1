#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v9.15.3 P0-3 —— 100 用户分层漏斗的真实模拟器会话驱动（v2）。

口径（需求方确认）：
  * 100 个用户 = 100 次真实 App 安装 + 真实 UI 点击（Maestro），不是直接 INSERT 事件；
  * 每轮 simctl uninstall/install 清空容器 → App 重新设备号建号 → 新账号；
  * 所有事件由 App 真实调用 /api/analytics/event / 服务端埋点进入 fact_event；
  * 漏斗：100 打开 / 80 onboarding / 60 功能使用 / 20 付费墙 / 10 付费；
    60 个功能用户按大类分布：20 方向、20 随手记、20 学生简历（每类都是真点击）；
    10 个付费用户走「升级投递季」真实下单（mock provider → payment_orders → ETL fact_revenue）；
  * 下载基线 120 由运营端手工导入（POST /api/admin/analytics/downloads，非 per-user）。

失败会话（未达成该阶段事件）记入 results.jsonl 并清理其半成品账号，再重试同一序号，
避免把一次断掉的点击算进漏斗。

用法：
  python3 qa/v9153/run_funnel.py --total 100 --base-url http://127.0.0.1:18081
"""
import argparse
import datetime as dt
import fcntl
import json
import os
import sqlite3
import subprocess
import sys
import time

UDID = "D7E114DB-1CED-4FC2-9535-9EEABBACCFFC"
APP = "/tmp/pp-dd-v9153/Build/Products/Debug-iphonesimulator/PivotPath.app"
MAESTRO = os.path.expanduser("~/.maestro/bin/maestro")
JAVA_HOME = "/opt/homebrew/opt/openjdk@17"

COMMON = """appId: com.pivotpath.app
---
- launchApp
- extendedWaitUntil:
    visible: "我知道了|进入学生模式|先从哪开始？"
    timeout: 40000
- tapOn:
    text: "我知道了"
    optional: true
- waitForAnimationToEnd
"""

GATE = """- extendedWaitUntil:
    visible: "先从哪开始？"
    timeout: 40000
"""

ONBOARD = """- extendedWaitUntil:
    visible: "进入学生模式"
    timeout: 30000
- tapOn: "进入学生模式"
- extendedWaitUntil:
    visible: "你在哪所学校？"
    timeout: 30000
- tapOn: "下一步"
- extendedWaitUntil:
    visible: "专业与毕业时间"
    timeout: 20000
- tapOn: "Computer Science"
- tapOn: "选择年份"
- extendedWaitUntil:
    visible: "2027"
    timeout: 15000
- tapOn: "2027"
- waitForAnimationToEnd
- tapOn: "下一步"
- waitForAnimationToEnd
- tapOn: "下一步"
- waitForAnimationToEnd
- tapOn: "完成，进入学生模式"
- extendedWaitUntil:
    visible: "找方向"
    timeout: 30000
"""

FEATURE_DIRECTION = """- tapOn: "找方向"
- extendedWaitUntil:
    visible: "选这个方向"
    timeout: 30000
- tapOn: "选这个方向"
- waitForAnimationToEnd
- extendedWaitUntil:
    visible: "主方向"
    timeout: 20000
"""

FEATURE_BRAG = """- tapOn: "随手记"
- waitForAnimationToEnd
- tapOn:
    text: "比如：48h 数据分析比赛.*"
- inputText: "数据分析比赛 48 小时，3 人队，我负责 SQL 清洗和建模，排名前 10。"
- hideKeyboard
- tapOn: "保存这条记录"
- waitForAnimationToEnd
- extendedWaitUntil:
    visible: "最近记录"
    timeout: 30000
"""

FEATURE_RESUME = """- tapOn: "简历"
- waitForAnimationToEnd
- tapOn: "保存教育信息"
- waitForAnimationToEnd
"""

PAYWALL = """- tapOn: "我的"
- waitForAnimationToEnd
- scrollUntilVisible:
    element:
      text: "查看订阅 / 升级"
    direction: DOWN
    centerElement: true
    timeout: 30000
- tapOn: "查看订阅 / 升级"
- extendedWaitUntil:
    visible: "订阅"
    timeout: 30000
"""

PURCHASE_HEAD = """- tapOn: "首页"
- waitForAnimationToEnd
- scrollUntilVisible:
    element:
      text: "升级投递季"
    direction: DOWN
    centerElement: true
    timeout: 30000
- tapOn: "升级投递季"
- extendedWaitUntil:
    visible: "投递季通行证"
    timeout: 30000
"""

PURCHASE_BUY = """- tapOn:
    text: "开发通道开通.*"
- extendedWaitUntil:
    visible: "已开通.*"
    timeout: 60000
- waitForAnimationToEnd
"""

# v9.15.3 压力测试：付费用户 = 全链路（学生购买 → 切职场 → 标准 PDF 导入 → 真实深挖）
DEEPDIG = """- tapOn: "关闭"
- waitForAnimationToEnd
- tapOn: "我的"
- waitForAnimationToEnd
- scrollUntilVisible:
    element:
      text: "切换到职场模式"
    direction: DOWN
    centerElement: true
    timeout: 30000
- tapOn: "切换到职场模式"
- waitForAnimationToEnd
- tapOn: "首页"
- waitForAnimationToEnd
- tapOn:
    text: "再来一轮评审"
    optional: true
- waitForAnimationToEnd
- tapOn:
    text: "上传文件"
    optional: true
- extendedWaitUntil:
    visible: "选择 PDF / DOCX / TXT 文件"
    timeout: 30000
- tapOn: "选择 PDF / DOCX / TXT 文件"
- extendedWaitUntil:
    visible: "取消"
    timeout: 30000
- tapOn:
    point: "18%,27%"
- tapOn:
    point: "18%,27%"
- waitForAnimationToEnd
- scrollUntilVisible:
    element:
      text: "岗位/方向（多个用「、」或换行分隔）"
    direction: DOWN
    centerElement: true
    timeout: 30000
- tapOn: "岗位/方向（多个用「、」或换行分隔）"
- inputText: "Java 后端开发"
- tapOn: "收起键盘"
- waitForAnimationToEnd
- scrollUntilVisible:
    element:
      text: "点击开始今天的评审之旅吧"
    direction: DOWN
    centerElement: true
    timeout: 30000
- tapOn: "点击开始今天的评审之旅吧"
- waitForAnimationToEnd
"""


def stage_of(i, total):
    onboard = int(total * 0.8)
    paywall = int(total * 0.2)
    purchase = int(total * 0.1)
    if i <= int(total * 0.2):
        feature = "direction"
    elif i <= int(total * 0.4):
        feature = "brag"
    elif i <= int(total * 0.6):
        feature = "resume"
    else:
        feature = None
    return {
        "open": True,
        "onboard": i <= onboard,
        "feature": feature,
        "paywall": i <= paywall,
        "purchase": i <= purchase,
    }


def need_event(stage):
    if stage["purchase"]:
        return "purchase_succeeded"
    if stage["paywall"]:
        return "paywall_viewed"
    if stage["feature"]:
        return "feature_used"
    if stage["onboard"]:
        return "onboarding_completed"
    return "app_open"


def purchase_plan(i):
    """10 个付费用户：季卡 5 + 年卡 3 + 面试包 2（§10.9.4 商品结构）。"""
    if i <= 5:
        return "season"
    if i <= 8:
        return "annual"
    return "pack"


def build_flow(stage, index):
    body = COMMON
    if stage["onboard"]:
        body += ONBOARD
    if stage["feature"] == "direction":
        body += FEATURE_DIRECTION
    elif stage["feature"] == "brag":
        body += FEATURE_BRAG
    elif stage["feature"] == "resume":
        body += FEATURE_RESUME
    if stage["purchase"]:
        body += PURCHASE_HEAD
        plan = purchase_plan(index)
        if plan == "annual":
            body += '- tapOn: "学生年卡"\n- waitForAnimationToEnd\n'
        elif plan == "pack":
            body += '- tapOn: "面试包 · 5 场"\n- waitForAnimationToEnd\n'
        body += PURCHASE_BUY
    elif stage["paywall"]:
        body += PAYWALL
    if not stage["onboard"]:
        body += GATE
    return body


def run(cmd, timeout=180):
    return subprocess.run(cmd, shell=True, capture_output=True, text=True, timeout=timeout)


def ensure_install(udid, app, base_url):
    run(f"xcrun simctl terminate {udid} com.pivotpath.app", timeout=30)
    run(f"xcrun simctl uninstall {udid} com.pivotpath.app", timeout=60)
    r = run(f"xcrun simctl install {udid} {app}", timeout=120)
    if r.returncode != 0:
        raise RuntimeError("install failed: " + (r.stderr or r.stdout))
    run(f'xcrun simctl spawn {udid} defaults write com.pivotpath.app pp.base_url "{base_url}"', timeout=30)


def max_account_rowid(db):
    con = sqlite3.connect(db, timeout=30)
    try:
        return con.execute("select coalesce(max(rowid),0) from accounts").fetchone()[0]
    finally:
        con.close()


def start_session(udid, app, base_url, db, lock_path):
    """串行化「安装→首启建号」窗口：并行 worker 各自以 flock 独占，保证 newest_account 是自己的。"""
    fd = os.open(lock_path, os.O_CREAT | os.O_RDWR, 0o644)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)
        ensure_install(udid, app, base_url)
        base = max_account_rowid(db)
        run(f"xcrun simctl launch {udid} com.pivotpath.app", timeout=60)
        deadline = time.time() + 30
        acct = None
        while time.time() < deadline:
            time.sleep(2)
            con = sqlite3.connect(db, timeout=30)
            try:
                row = con.execute("select id from accounts where rowid > ? order by rowid desc limit 1", (base,)).fetchone()
            finally:
                con.close()
            if row:
                acct = row[0]
                time.sleep(2)  # 让 app_open 等首批事件落库
                break
        if not acct:
            raise RuntimeError("session account not created")
        return acct
    finally:
        fcntl.flock(fd, fcntl.LOCK_UN)
        os.close(fd)


def db_events(db, account):
    con = sqlite3.connect(db, timeout=30)
    try:
        rows = con.execute(
            "select event_name, count(*) from fact_event where account_id=? group by 1", (account,)
        ).fetchall()
    finally:
        con.close()
    return {name: n for name, n in rows}


def newest_account(db):
    con = sqlite3.connect(db, timeout=30)
    try:
        row = con.execute("select id from accounts order by rowid desc limit 1").fetchone()
    finally:
        con.close()
    return row[0] if row else None


def cleanup_account(db, account):
    """删除一次失败会话留下的账号与全部关联事实（不算进漏斗）。"""
    if not account:
        return
    con = sqlite3.connect(db, timeout=30)
    try:
        con.execute("pragma foreign_keys=off")
        tables = [r[0] for r in con.execute(
            "select name from sqlite_master where type='table' and sql like '%account_id%'"
        ).fetchall()]
        for t in tables:
            try:
                con.execute(f'delete from "{t}" where account_id=?', (account,))
            except sqlite3.Error:
                pass
        con.execute("delete from accounts where id=?", (account,))
        con.commit()
    finally:
        con.close()


def run_maestro(udid, flow_path, env, cwd, timeout=240):
    """跑 maestro；超时连子进程组一起杀（否则残留 xcodebuild 会锁死后续会话）。"""
    proc = subprocess.Popen(
        [MAESTRO, "--udid", udid, "test", flow_path],
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, env=env, cwd=cwd,
        start_new_session=True,
    )
    try:
        out, _ = proc.communicate(timeout=timeout)
        return out or ""
    except subprocess.TimeoutExpired:
        try:
            os.killpg(os.getpgid(proc.pid), 9)
        except Exception:
            pass
        try:
            proc.communicate(timeout=15)
        except Exception:
            pass
        subprocess.run("pkill -f 'maestro-driver-ios' ; pkill -f 'xcodebuild test-without-building'", shell=True)
        raise


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--udid", default=UDID)
    ap.add_argument("--app", default=APP)
    ap.add_argument("--base-url", default="http://127.0.0.1:18081")
    ap.add_argument("--db", default="/tmp/v9153_funnel/pivotpath.db")
    ap.add_argument("--total", type=int, default=100)
    ap.add_argument("--start", type=int, default=1)
    ap.add_argument("--end", type=int, default=100)
    ap.add_argument("--retries", type=int, default=3)
    ap.add_argument("--parallel", action="store_true")
    ap.add_argument("--lock", default="/tmp/pp-funnel.lock")
    ap.add_argument("--out", default="/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-COLDSTART-v9.15.3/qa/v9153/funnel-results.jsonl")
    ap.add_argument("--flows", default="/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-COLDSTART-v9.15.3/qa/v9153/flows")
    args = ap.parse_args()

    env = dict(os.environ)
    env["JAVA_HOME"] = JAVA_HOME
    env["PATH"] = JAVA_HOME + "/bin:" + os.path.expanduser("~/.maestro/bin") + ":" + env.get("PATH", "")

    os.makedirs(args.flows, exist_ok=True)
    results = []
    t0 = time.time()

    for i in range(args.start, args.end + 1):
        stage = stage_of(i, args.total)
        want = need_event(stage)
        wants = [want]
        flow_path = os.path.join(args.flows, f"u{i:03d}.yaml")
        with open(flow_path, "w", encoding="utf-8") as f:
            f.write(build_flow(stage, i))

        attempt = 0
        ok = False
        acct = None
        last_err = ""
        dur = 0.0
        started = dt.datetime.now(dt.timezone.utc).isoformat()
        while attempt < args.retries and not ok:
            attempt += 1
            started = dt.datetime.now(dt.timezone.utc).isoformat()
            st = time.time()
            try:
                if args.parallel:
                    acct = start_session(args.udid, args.app, args.base_url, args.db, args.lock)
                else:
                    ensure_install(args.udid, args.app, args.base_url)
                out = run_maestro(args.udid, flow_path, env, args.flows, timeout=240)
                if not args.parallel:
                    acct = newest_account(args.db)
                events = db_events(args.db, acct) if acct else {}
                ok = all(w in events for w in wants)
                if not ok:
                    last_err = out[-900:]
            except subprocess.TimeoutExpired:
                last_err = "maestro timeout"
                if not args.parallel:
                    acct = newest_account(args.db)
            except Exception as e:  # noqa: BLE001
                last_err = f"{type(e).__name__}: {e}"
                try:
                    acct = newest_account(args.db)
                except Exception:
                    acct = None
            dur = round(time.time() - st, 1)
            if not ok and attempt < args.retries:
                cleanup_account(args.db, acct)
                print(f"[u{i:03d}] stage={want} attempt={attempt} FAILED -> retry ({dur}s)", flush=True)
                time.sleep(1)

        rec = {
            "index": i,
            "stage": "+".join(wants),
            "feature": stage["feature"],
            "ok": ok,
            "attempts": attempt,
            "account": acct,
            "events": db_events(args.db, acct) if acct else {},
            "seconds": dur,
            "started_at": started,
            "error": "" if ok else last_err[:1500],
        }
        results.append(rec)
        with open(args.out, "a", encoding="utf-8") as f:
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
        elapsed = time.time() - t0
        print(f"[u{i:03d}] {'OK ' if ok else 'FAIL'} want={want} feature={stage['feature']} acct={acct} elapsed={elapsed:.0f}s", flush=True)

    fails = [r for r in results if not r["ok"]]
    print(f"=== done: {len(results) - len(fails)}/{len(results)} ok, {len(fails)} failed, {time.time() - t0:.0f}s ===", flush=True)
    if fails:
        print("failed indices: " + ",".join(str(r["index"]) for r in fails), flush=True)
        sys.exit(1)


if __name__ == "__main__":
    main()
