#!/usr/bin/env bash
# M6 运营分析走查（v3.5）：后台页 / 总览 / 漏斗 / LLM 账本 / 语音账本
# 用法: ./scripts/walkthrough-ops.sh [base_url]
set -u
BASE="${1:-http://127.0.0.1:18080}"
PASS=0; FAIL=0
chk() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "  ✅ $1"; else FAIL=$((FAIL+1)); echo "  ❌ $1  期望[$2] 实际[$3]"; fi }
jget() { python3 -c "
import json,sys
d = json.load(sys.stdin)
keys = '$1'.split('.')
for k in keys:
    if isinstance(d, dict) and k in d: d = d[k]
    elif isinstance(d, list) and k.isdigit() and int(k) < len(d): d = d[int(k)]
    else: d = None; break
print(json.dumps(d, ensure_ascii=False) if isinstance(d,(dict,list)) else d)
"; }
ATOK="${PIVOTPATH_ADMIN_TOKEN:-smoke-admin-token-m1}"
AH="Authorization: Bearer $ATOK"

echo "── M6 运营分析走查 ──"

# 1. 后台页可访问（自包含 HTML 壳）
H=$(curl -s $BASE/admin)
[ -n "$H" ] && echo "$H" | grep -q "PivotPath 运营后台" && chk "后台页 /admin 可访问" "yes" "yes" || chk "后台页 /admin 可访问" "yes" "NO"

# 1.5 v3.5.3 后台内嵌使用手册（手把手说明书页签：tab 按钮 + 静态面板 + 关键内容块）
chk "手册页签按钮在场" "yes" "$(echo "$H" | grep -q 'data-t="manual">📖 使用手册' && echo yes || echo NO)"
chk "手册静态面板在场" "yes" "$(echo "$H" | grep -q 'id="p-manual"' && echo yes || echo NO)"
chk "手册含快速上手三步" "yes" "$(echo "$H" | grep -q '快速上手：三步进入后台' && echo yes || echo NO)"
chk "手册含六大高频任务" "yes" "$(echo "$H" | grep -q '六大高频任务' && echo yes || echo NO)"
chk "手册含安全红线与排障" "yes" "$(echo "$H" | grep -q '常见问题排查' && echo yes || echo NO)"

# 2. 总览卡（跑过前置走查后必有账号/场次数据）
R=$(curl -s "$BASE/api/admin/ops/overview" -H "$AH")
chk "总览：注册用户 ≥1" "True" "$(echo "$R" | python3 -c "import json,sys; print(json.load(sys.stdin)['data']['accounts_total']>=1)")"
chk "总览：营收字段在场" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
print('revenue_yuan' in d and 'llm_cost_today' in d and 'sprint_packs' in d)")"

# 3. 转化漏斗
R=$(curl -s "$BASE/api/admin/ops/funnel" -H "$AH")
chk "漏斗：注册数 ≥1" "True" "$(echo "$R" | python3 -c "import json,sys; print(json.load(sys.stdin)['data']['registered']>=1)")"
chk "漏斗：深挖人数 ≤ 注册数" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
print(d['dig_started']<=d['registered'])")"

# 4. LLM 账本（days 参数 + by_slot 结构）
R=$(curl -s "$BASE/api/admin/ops/llm?days=7" -H "$AH")
chk "LLM 账本 days=7 生效" "7" "$(echo "$R" | jget data.days)"
chk "LLM 账本 by_slot 结构齐" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
r=d['by_slot'][0]
need=['slot','provider','calls','tokens_in','cached_tokens','hit_rate','cost_yuan']
print(all(k in r for k in need) if r else False)")"
chk "LLM 账本节省额字段在场" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
print('saved_yuan_est' in d and 'note' in d)")"

# 5. 语音账本（asr/tts 双表结构）
R=$(curl -s "$BASE/api/admin/ops/voice?days=7" -H "$AH")
chk "语音账本 days=7 生效" "7" "$(echo "$R" | jget data.days)"
chk "语音账本 asr/tts 双表" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
print('asr' in d and 'tts' in d and 'note' in d)")"

# 6. 健康红线：ops 端点无 token 拒绝
R=$(curl -s "$BASE/api/admin/ops/overview")
chk "ops 端点鉴权拒绝" "ADMIN_DENIED" "$(echo "$R" | jget error_code)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
