# v7.1 验收脚本

`acceptance.py`：真实模型全链路（snapshot → P1 → 报告 → submit → generate → P2 → rewrite）。

```bash
export ZHIPU_API_KEY='...'
./onekey/pivotpath-server-darwin-arm64
TOKEN=$(curl -s -X POST http://127.0.0.1:18080/api/auth/device \
  -H 'Content-Type: application/json' -d '{"device_id":"v71-demo","device":"curl"}' \
  | python3 -c "import json,sys;print(json.load(sys.stdin)['data']['tokens']['access_token'])")
python3 qa/v71/acceptance.py --base http://127.0.0.1:18080 --token "$TOKEN" --text resume.txt
```

说明：
- 免费账号在 generate 会得到 402（预期）；写入 `std_monthly` 权益后可继续 P2。
- PDF 文本乱序会 422（产品不做 OCR）；请粘贴文本或换可解析文件。

`r13-verification.json`：r13 版本线 + 生成扣权益结构化证据（真实 1 次 DeepSeek P2；
同 submission 免费重试、新 submission 扣 1、模板切换 0 扣/0 模型、history is_master/is_current 标记、
主库只读计数）。审计见 `AUDIT-version-line-v7.1.md`。
