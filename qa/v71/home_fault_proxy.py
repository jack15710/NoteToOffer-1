#!/usr/bin/env python3
"""home_fault_proxy.py — v7.1 r24 首页加载故障注入代理（仅 QA，不参与生产/部署）。

用途：把模拟器 App 的请求透传到真实测试服务（默认 127.0.0.1:18152），
但让指定端点「只接受连接、永不回包」——复现首页某个可选请求挂住/极慢的现场。

示例：
  # 可选区挂住：首页核心区应 2s 内出现，挂起分区显示错误/降级
  python3 qa/v71/home_fault_proxy.py --port 18130 \
      --hang /api/interview/quota --hang /api/interview/pack --hang /api/interview/sessions \
      --hang /api/invite/status --hang /api/paywall/config --hang /api/paywall/entitlements

  # 核心区挂住：骨架必须在 2s 内消失并改为分区错误（不是永久「正在准备首页…」）
  python3 qa/v71/home_fault_proxy.py --port 18131 \
      --hang /api/home/status --hang /api/resume/history

  # 正常路径代理（不挂任何端点）
  python3 qa/v71/home_fault_proxy.py --port 18130
"""
import argparse
import http.server
import sys
import time
import urllib.error
import urllib.request

HOP_BY_HOP = {
    "host", "content-length", "connection", "accept-encoding",
    "transfer-encoding", "keep-alive", "proxy-authenticate", "proxy-authorization",
    "te", "trailers", "upgrade",
}
DROP_RESPONSE_HEADERS = {
    "transfer-encoding", "connection", "content-length", "content-encoding", "keep-alive",
}


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self):
        self._handle()

    def do_POST(self):
        self._handle()

    def do_PUT(self):
        self._handle()

    def do_DELETE(self):
        self._handle()

    def log_message(self, fmt, *args):
        stamp = time.strftime("%H:%M:%S")
        sys.stderr.write("[%s] %s %s\n" % (stamp, self.command, self.path))
        sys.stderr.flush()

    def _hang(self):
        # 真实现场：连接已建立但服务端不回包。保留连接直到 App 超时；
        # 客户端断开后写回包会异常，直接忽略。
        time.sleep(self.server.hang_seconds)
        try:
            self.send_response(504)
            self.send_header("Content-Length", "0")
            self.end_headers()
        except Exception:
            pass

    def _handle(self):
        path = self.path.split("?", 1)[0]
        if path in self.server.hang_paths:
            self._hang()
            return
        delay = getattr(self.server, "delay_seconds", 0.0)
        if delay > 0:
            time.sleep(delay)

        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length > 0 else None
        req = urllib.request.Request(self.server.upstream + self.path, data=body, method=self.command)
        for key, value in self.headers.items():
            if key.lower() in HOP_BY_HOP:
                continue
            req.add_header(key, value)

        try:
            with urllib.request.urlopen(req, timeout=self.server.upstream_timeout) as resp:
                data = resp.read()
                self.send_response(resp.status)
                for key, value in resp.headers.items():
                    if key.lower() in DROP_RESPONSE_HEADERS:
                        continue
                    self.send_header(key, value)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)
        except urllib.error.HTTPError as exc:
            data = exc.read()
            self.send_response(exc.code)
            for key, value in exc.headers.items():
                if key.lower() in DROP_RESPONSE_HEADERS:
                    continue
                self.send_header(key, value)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        except Exception as exc:  # 上游连不上：明确 502，让 App 走分区错误而不是挂住
            msg = ("proxy upstream error: %s" % exc).encode("utf-8", "replace")
            try:
                self.send_response(502)
                self.send_header("Content-Type", "text/plain; charset=utf-8")
                self.send_header("Content-Length", str(len(msg)))
                self.end_headers()
                self.wfile.write(msg)
            except Exception:
                pass


def main():
    parser = argparse.ArgumentParser(description="v7.1 r24 首页故障注入代理")
    parser.add_argument("--port", type=int, default=18130)
    parser.add_argument("--upstream", default="http://127.0.0.1:18152")
    parser.add_argument("--hang", action="append", default=[], help="挂住的 path（可重复）")
    parser.add_argument("--hang-seconds", type=float, default=30.0)
    parser.add_argument("--upstream-timeout", type=float, default=15.0)
    # r66-qa：弱网模拟——每个请求转发前统一延迟 N 秒（仍打真实服务端，不是 mock）。
    parser.add_argument("--delay", type=float, default=0.0,
                        help="每个请求转发前额外延迟秒数（弱网模拟，例如 2.0）")
    args = parser.parse_args()

    server = http.server.ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    server.daemon_threads = True
    server.upstream = args.upstream.rstrip("/")
    server.hang_paths = set(args.hang)
    server.hang_seconds = args.hang_seconds
    server.upstream_timeout = args.upstream_timeout
    server.delay_seconds = args.delay
    sys.stderr.write(
        "proxy 127.0.0.1:%d -> %s | hang=%s | delay=%.2fs\n"
        % (args.port, server.upstream, sorted(server.hang_paths) or "[]", server.delay_seconds)
    )
    sys.stderr.flush()
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
