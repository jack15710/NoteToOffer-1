#!/usr/bin/env python3
"""fake_llm_r28.py — r28 本地 HTTP 验证用假模型网关（不产生真实模型费用）。

只做两件事：
1) 让 S14 正常返回题组（题目文本引用评审资产里的版本标记，便于证明 A/B 版差异）；
2) 把「本次请求的评审资产摘要 / 题面 / 标记」写进证据文件（不落整份 prompt、不落简历正文）。

启动：python3 qa/v71/fake_llm_r28.py --port 18200 --out /tmp/r28-fake-evidence.json
"""
import argparse
import hashlib
import json
import re
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOCK = threading.Lock()
EVIDENCE = []
OUT_PATH = "/tmp/r28-fake-evidence.json"


def save_evidence():
    with LOCK:
        tmp = OUT_PATH + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump({"generated_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"), "requests": EVIDENCE}, f, ensure_ascii=False, indent=1)
        import os
        os.replace(tmp, OUT_PATH)


def extract_asset(prompt: str) -> str:
    # 只取「本版简历的评审资产」段；不把整份 prompt 落盘。
    m = re.search(r"【本版简历的评审资产[^\n]*】\n(.*?)(?:\n\n【|出题纪律)", prompt, re.S)
    if m:
        return m.group(1)
    m = re.search(r"【本版简历的评审资产[^\n]*】\n(.{0,1600})", prompt, re.S)
    return m.group(1) if m else ""


def marker_of(asset: str) -> str:
    for mk in ("A-ASSET-MARKER", "B-ASSET-MARKER", "C-REPORTED-MARKER"):
        if mk in asset:
            return mk
    return ""


def s14_questions(prompt: str):
    n = 6
    m = re.search(r"题量[:：]\s*(\d+)\s*题", prompt)
    if m:
        n = max(1, min(int(m.group(1)), 8))
    marker = marker_of(extract_asset(prompt))
    seat = "Vera · 测谎仪"
    if "Dean · Bar Raiser" in prompt:
        seat = "Dean · Bar Raiser"
    elif "Sterling · 最终 Boss" in prompt:
        seat = "Sterling · 最终 Boss"
    elif "Ruth · 守门人" in prompt:
        seat = "Ruth · 守门人"
    lead = ("请就本版评审指出的「%s」给出可核验的计算口径、反例与边界。" % marker) if marker else "请讲一段最能证明你匹配这个岗位的经历，并给出一个可核验的数字。"
    qs = []
    for i in range(n):
        q = lead if i == 0 else "（%s 第 %d 题）请用背景-动作-结果讲一段与该岗位相关的承重墙经历，并给出指标口径。" % (seat, i + 1)
        qs.append({
            "q_id": "q_llm_%d" % (i + 1),
            "question": q,
            "dimension": "evidence" if i == 0 else "structure",
            "followup_directions": ["请给出计算口径", "如果数据反过来，你会怎么判断"],
            "expected_signals": "可核验的数字与反例",
            "difficulty": "standard",
        })
    return {"seat": "vera", "seat_name": seat, "questions": qs}, marker


def other_slot(prompt: str) -> str:
    # 非 S14 的最小合法 JSON（本验证不调用 P1/S22/S38；防意外路由）。
    if "S38" in prompt or "终评" in prompt:
        return '{"score":70,"verdict":"验证用终评","question_notes":[],"diagnosis":[]}'
    if "分轮评估" in prompt or "qa_pairs" in prompt:
        return '{"items":[],"weakest_qid":"","followup":false,"followup_reason":""}'
    return '{"ok":true}'


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length)
        try:
            body = json.loads(raw.decode("utf-8"))
        except Exception:
            body = {}
        messages = body.get("messages") or []
        prompt = ""
        for m in messages:
            if m.get("role") == "user":
                prompt = m.get("content") or ""
        slot = "S14" if ("主面试官" in prompt or "本场只有一位" in prompt) else "other"
        markers = [mk for mk in ("A-ASSET-MARKER", "B-ASSET-MARKER", "C-REPORTED-MARKER") if mk in prompt]
        if slot == "S14":
            payload, marker = s14_questions(prompt)
            content = json.dumps(payload, ensure_ascii=False)
            asset = extract_asset(prompt)
            with LOCK:
                EVIDENCE.append({
                    "at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
                    "slot": "S14",
                    "prompt_sha256_16": hashlib.sha256(prompt.encode("utf-8")).hexdigest()[:16],
                    "prompt_chars": len(prompt),
                    "asset_excerpt": asset[:1200],
                    "asset_chars": len(asset),
                    "markers": markers,
                    "question_count": len(payload["questions"]),
                    "questions": [q["question"] for q in payload["questions"]],
                })
            save_evidence()
        else:
            content = other_slot(prompt)
            with LOCK:
                EVIDENCE.append({"at": time.strftime("%Y-%m-%dT%H:%M:%S%z"), "slot": "other", "prompt_chars": len(prompt), "markers": markers})
            save_evidence()
        resp = {
            "id": "chatcmpl-r28",
            "object": "chat.completion",
            "model": body.get("model") or "glm-5.3",
            "choices": [{"index": 0, "message": {"role": "assistant", "content": content}, "finish_reason": "stop"}],
            "usage": {"prompt_tokens": max(1, len(prompt) // 4), "completion_tokens": max(1, len(content) // 4), "total_tokens": (len(prompt) + len(content)) // 4},
        }
        data = json.dumps(resp, ensure_ascii=False).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def main():
    global OUT_PATH
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=18200)
    ap.add_argument("--out", default="/tmp/r28-fake-evidence.json")
    args = ap.parse_args()
    OUT_PATH = args.out
    save_evidence()
    srv = ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    print("fake-llm listening on http://127.0.0.1:%d (evidence: %s)" % (args.port, OUT_PATH), flush=True)
    srv.serve_forever()


if __name__ == "__main__":
    main()
