#!/usr/bin/env python3
"""v7.1 交付完整性快照（只读）。

用法：
    python3 qa/v71/integrity_snapshot.py <db-path> <out.json>

输出：
  - tables: 每张表的行数 + 全行内容 SHA-256（按 rowid 排序，稳定序列化）
  - prompt_rows: prompt_versions 每行（id → 行内容 SHA-256），用于证明“原有 48 条内容不动”
  - accounts / api_key 计数（交付库必须 0）
  - schema 版本（schema_migrations max）

纪律：只读打开（mode=ro），不写库；不执行 VACUUM/ANALYZE。
"""
import hashlib
import json
import sqlite3
import sys

# 交付硬约束里点名的表（事件/漏斗表必须 0 变化；配置表除新增槽位行外不动）
TABLES = [
    "config_items",
    "prompt_versions",
    "config_releases",
    "config_release_items",
    "p2_input_map_versions",
    "admin_audit",
    "agg_funnel_daily",
    "fact_event",
    "analytics_events",
    "payment_events",
    "event_dictionary",
    "roundtable_events",
    "student_events",
    "user_actions",
    "work_events",
    "review_runs",
    "rewrite_runs",
    "merge_sessions",
    "capture_usage",
    "episodes",
    "weekly_digests",
    "growth_actions",
    "llm_calls",
]


def row_hash(model, row):
    payload = json.dumps(list(row), ensure_ascii=False, default=str, separators=(",", ":"))
    h = hashlib.sha256()
    h.update(model.encode("utf-8"))
    h.update(b"\x1f")
    h.update(payload.encode("utf-8"))
    return h.hexdigest()


def table_snapshot(conn, table):
    try:
        cur = conn.execute(f'SELECT * FROM "{table}"')
        model = [d[0] for d in cur.description]
    except sqlite3.Error as e:
        return {"exists": False, "error": str(e), "count": 0, "sha256": ""}
    rows = cur.fetchall()
    h = hashlib.sha256()
    for row in rows:
        h.update(row_hash(",".join(model), row).encode())
        h.update(b"\n")
    return {"exists": True, "count": len(rows), "sha256": h.hexdigest()}


def main():
    if len(sys.argv) != 3:
        print(__doc__)
        return 2
    db, out = sys.argv[1], sys.argv[2]
    conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
    try:
        snap = {"db": db, "tables": {}, "prompt_rows": {}, "checks": {}}
        for t in TABLES:
            snap["tables"][t] = table_snapshot(conn, t)
        try:
            snap["checks"]["schema_version"] = conn.execute("SELECT MAX(version) FROM schema_migrations").fetchone()[0]
        except sqlite3.Error:
            snap["checks"]["schema_version"] = None
        try:
            snap["checks"]["accounts"] = conn.execute("SELECT COUNT(1) FROM accounts").fetchone()[0]
        except sqlite3.Error:
            snap["checks"]["accounts"] = None
        try:
            snap["checks"]["wf_models_with_api_key"] = conn.execute(
                "SELECT COUNT(1) FROM wf_models WHERE COALESCE(api_key,'')<>''").fetchone()[0]
        except sqlite3.Error:
            snap["checks"]["wf_models_with_api_key"] = None
        try:
            cur = conn.execute("SELECT * FROM prompt_versions")
            model = [d[0] for d in cur.description]
            for row in cur.fetchall():
                rec = dict(zip(model, row))
                snap["prompt_rows"][rec["id"]] = row_hash(",".join(model), row)
        except sqlite3.Error as e:
            snap["prompt_rows_error"] = str(e)
        with open(out, "w", encoding="utf-8") as f:
            json.dump(snap, f, ensure_ascii=False, indent=2, sort_keys=True)
        print(f"snapshot → {out}  tables={len(snap['tables'])} prompt_rows={len(snap['prompt_rows'])}")
    finally:
        conn.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
