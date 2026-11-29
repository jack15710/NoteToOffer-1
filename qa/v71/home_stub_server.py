#!/usr/bin/env python3
"""home_stub_server.py — v7.1 r24 首页验收用确定性 stub（仅 QA，不参与生产/部署）。

真实 onekey 测试服务在长时间/重复首页请求后出现 database/sql 连接池耗尽（goroutine 全部卡在
Authenticate/QueryRow），会让「故障注入」和「正常路径」测试互相污染。本 stub 只返回首页/启动门
需要的既有端点字段，数据口径与真实服务一致（不新增字段、不改后端），用于稳定复跑 UI 验收。

配合 home_fault_proxy.py 使用：
  # 正常路径
  python3 qa/v71/home_stub_server.py --port 18140
  # 可选区挂起（首页 2s 首屏 + 分区降级）
  python3 qa/v71/home_fault_proxy.py --port 18130 --upstream http://127.0.0.1:18140 \
    --hang /api/interview/quota --hang /api/interview/pack --hang /api/interview/sessions \
    --hang /api/invite/status --hang /api/paywall/config --hang /api/paywall/entitlements
  # 核心区挂起（2s 拆骨架）
  python3 qa/v71/home_fault_proxy.py --port 18131 --upstream http://127.0.0.1:18140 \
    --hang /api/home/status --hang /api/resume/history

账号口径（按 X-Device-ID）：
  · v71-test-1  → standard，一份主简历、邀请制灰度、3 条岗位预览
  · 其它        → free，0 简历、首场免费文案
"""
import argparse
import json
import http.server
import sys
import time


def standard_history():
    return {
        "versions": [
            {
                "id": "ver_stub_master",
                "source": "review_rewrite",
                "created_at": "2026-11-16T10:12:35Z",
                "full_text": "Alex Chen\nBackend Engineer\n\nSummary\nBackend engineer with 4 years of experience building reliable services.",
                "is_master": True,
                "is_current": True,
                "generation": 1,
                "position": "",
                "template_id": "ats_classic",
                "scores": {"resume": 82, "ability": 78, "m2": 1},
            }
        ]
    }


def standard_status():
    return {
        "tier": "standard",
        "review_remaining": 11,
        "review_quota": {
            "feature": "review", "tier": "standard", "allowed": True,
            "limit": 13, "used": 2, "remaining": 11, "period": "month",
        },
        "generate_remaining": 13,
        "brag": {"streak": 0, "week": 0, "total": 0},
        "interview": {"sessions": 0},
        "payments_enabled": False,
        "invite": {"active": False, "days_remaining": 0, "expiring_soon": False, "expired": False},
    }


def free_status():
    return {
        "tier": "free",
        "review_remaining": 1,
        "review_quota": {
            "feature": "review", "tier": "free", "allowed": True,
            "limit": 1, "used": 0, "remaining": 1, "period": "life",
        },
        "generate_remaining": 0,
        "brag": {"streak": 0, "week": 0, "total": 0},
        "interview": {"sessions": 0},
        "payments_enabled": False,
        "invite": {"active": False, "days_remaining": 0, "expiring_soon": False, "expired": False},
    }


JOBS = [
    {
        "id": "job_stub_1",
        "source": "greenhouse",
        "company": "Reddit",
        "title": "Senior Software Engineer, Consumer Engineering",
        "location": "Remote - United States",
        "remote": True,
        "url": "https://example.invalid/jobs/1",
        "posted_at": "2026-11-16T23:29:14Z",
        "skills": ["API", "REST", "Go"],
        "visa_signal": "history",
        "h1b_approvals": 40,
        "h1b_fy": 2023,
        "match_score": 86,
        "matched_keywords": ["API", "REST"],
        "match_tags": ["Backend"],
    },
    {
        "id": "job_stub_2",
        "source": "greenhouse",
        "company": "Reddit",
        "title": "Staff Software Engineer, Consumer Engineering",
        "location": "Remote - United States",
        "remote": True,
        "url": "https://example.invalid/jobs/2",
        "posted_at": "2026-11-16T23:29:14Z",
        "skills": ["API", "REST", "Distributed Systems"],
        "visa_signal": "history",
        "h1b_approvals": 40,
        "h1b_fy": 2023,
        "match_score": 83,
        "matched_keywords": ["API", "REST"],
        "match_tags": ["Backend"],
    },
    {
        "id": "job_stub_3",
        "source": "greenhouse",
        "company": "Reddit",
        "title": "Software Engineer, Consumer Engineering",
        "location": "Remote - United States",
        "remote": True,
        "url": "https://example.invalid/jobs/3",
        "posted_at": "2026-11-16T23:29:14Z",
        "skills": ["API", "REST"],
        "visa_signal": "history",
        "h1b_approvals": 40,
        "h1b_fy": 2023,
        "match_score": 81,
        "matched_keywords": ["API", "REST"],
        "match_tags": ["Backend"],
    },
]


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        stamp = time.strftime("%H:%M:%S")
        sys.stderr.write("[%s] %s %s\n" % (stamp, self.command, self.path))
        sys.stderr.flush()

    def do_GET(self):
        self._handle()

    def do_POST(self):
        self._handle()

    def do_PUT(self):
        self._handle()

    def do_DELETE(self):
        self._handle()

    def _handle(self):
        length = int(self.headers.get("Content-Length") or 0)
        if length:
            self.rfile.read(length)
        path = self.path.split("?", 1)[0]
        device = (self.headers.get("X-Device-ID") or "").strip()
        standard = device == "v71-test-1"

        status = 200
        if path == "/api/health":
            data = {"ok": True, "data": {"ok": True, "service": "pivotpath-home-stub"}}
        elif path == "/api/auth/device":
            data = {
                "ok": True,
                "data": {
                    "tokens": {"access_token": "stub-access", "refresh_token": "stub-refresh"},
                    "account": {
                        "id": "acct_stub", "email": "dev-stub@device.pivotpath.app",
                        "display_name": "本机用户", "tier": "standard" if standard else "free",
                        "is_device": True,
                    },
                },
            }
        elif path == "/api/me":
            data = {
                "ok": True,
                "data": {
                    "id": "acct_stub", "email": "dev-stub@device.pivotpath.app",
                    "display_name": "本机用户", "is_device": True,
                },
            }
        elif path == "/api/student/profile":
            data = {"ok": True, "data": {"mode": "professional", "exists": False, "plan": None, "profile": None}}
        elif path == "/api/home/status":
            data = {"ok": True, "data": standard_status() if standard else free_status()}
        elif path == "/api/resume/history":
            data = {"ok": True, "data": standard_history() if standard else {"versions": []}}
        elif path == "/api/resume/profile":
            data = {"ok": True, "data": {"name": "Alex Chen"} if standard else {"name": ""}}
        elif path == "/api/paywall/entitlements":
            data = {
                "ok": True,
                "data": {
                    "tier": "free",
                    "v71_tier": "standard" if standard else "free",
                    "entitlements": [],
                    "founding_used": 1,
                    "founding_cap": 1000,
                },
            }
        elif path == "/api/paywall/config":
            data = {
                "ok": True,
                "data": {
                    "v71_skus": [
                        {
                            "id": "standard_monthly", "name": "Standard", "tier": "standard",
                            "price": "$19.99",
                            "includes": "完整评审 13 次/月 + 简历生成 13 次/月 + 岗位对齐 10 次/月 + 方向探索 3 次/月 + 简历体检 1 次/月 + 教练卡 50 次/月",
                        },
                        {
                            "id": "brag_monthly", "name": "Brag", "tier": "brag", "price": "$9.99",
                            "includes": "教练卡 50 次/月 + 岗位对齐 5 次/月 + 简历体检 3 次/月",
                        },
                    ]
                },
            }
        elif path == "/api/interview/quota":
            data = {"ok": True, "data": {"full_left": 1, "full_used": 0, "quick_left": 1, "quick_used": 0, "paid": False}}
        elif path == "/api/interview/pack":
            data = {"ok": True, "data": {"price": "$9.99", "size": 5, "left": 0, "total": 0, "used": 0}}
        elif path == "/api/interview/sessions":
            data = {"ok": True, "data": {"sessions": []}}
        elif path == "/api/invite/status":
            data = {
                "ok": True,
                "data": {
                    "payments_enabled": False,
                    "tier": "standard" if standard else "free",
                    "invite": {"active": False, "days_remaining": 0, "expiring_soon": False, "expired": False},
                },
            }
        elif path == "/api/industry/brief":
            events = [
                {
                    "id": "ind_stub_1", "company": "Stripe", "direction": "Backend",
                    "kind": "hiring", "number_label": "扩招 23%",
                    "note": "Payments 与基础设施团队集中开放。",
                    "summary": "Payments 与基础设施团队集中开放。",
                    "source_name": "运营手动录入", "action_hint": "", "relevance": "",
                    "at": "2026-11-21",
                },
                {
                    "id": "ind_stub_2", "company": "ByteDance", "direction": "Backend",
                    "kind": "hiring", "number_label": "新增 400+ HC",
                    "note": "后端与基础设施岗位新增。",
                    "summary": "后端与基础设施岗位新增。",
                    "source_name": "运营手动录入", "action_hint": "", "relevance": "",
                    "at": "2026-11-21",
                },
                {
                    "id": "ind_stub_3", "company": "X", "direction": "Backend",
                    "kind": "layoff", "number_label": "裁员约 600",
                    "note": "组织调整。",
                    "summary": "组织调整。",
                    "source_name": "运营手动录入", "action_hint": "", "relevance": "",
                    "at": "2026-11-21",
                },
            ]
            data = {"ok": True, "data": {
                "benchmark": {"resume": 61.5, "ability": 57.5, "sample": "stub"},
                "carousel": events, "events": events, "updated_at": "2026-11-21",
            }}
        elif path == "/api/jobs":
            data = {"ok": True, "data": {"items": JOBS if standard else [], "total": 2225 if standard else 0}}
        elif path == "/api/config/public":
            # fetchDecoded 走裸 JSON（无信封）。
            data = {"score_calib": None}
        elif path == "/api/deepdig/report":
            status = 404
            data = {"ok": False, "error_code": "NOT_FOUND", "message": "no report"}
        else:
            # 其余启动期端点给空信封，解码失败也只影响非首页页面（保持原静默降级）。
            data = {"ok": True, "data": {}}

        body = json.dumps(data, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        try:
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except Exception:
            pass


def main():
    parser = argparse.ArgumentParser(description="v7.1 r24 首页验收 stub")
    parser.add_argument("--port", type=int, default=18140)
    args = parser.parse_args()
    server = http.server.ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    server.daemon_threads = True
    sys.stderr.write("home stub 127.0.0.1:%d\n" % args.port)
    sys.stderr.flush()
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
