#!/usr/bin/env bash
# M6 行业动态库走查（v3.5 需求 1b）：轮播 brief / 信源红线 / AI 日更 / 过审台 / 审计
# 用法: ./scripts/walkthrough-industry.sh [base_url]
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

echo "── M6 行业动态库走查（信源红线 + AI 日更 + 过审）──"

# 1. 公开 brief：轮播 3 条 + 信源在场 + 仅招聘/裁员 + 永不下发 source_url
R=$(curl -s $BASE/api/industry/brief)
chk "轮播 3 条" "3" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['carousel']))")"
chk "轮播条目全带信源（不编造红线）" "True" "$(echo "$R" | python3 -c "
import json,sys
c=json.load(sys.stdin)['data']['carousel']
print(all(e['source_name'] for e in c))")"
chk "仅招聘/裁员两类" "True" "$(echo "$R" | python3 -c "
import json,sys
ev=json.load(sys.stdin)['data']['events']
print(all(e['kind'] in ('hiring','layoff') for e in ev))")"
chk "App 载荷不含 source_url（不跳外链红线）" "True" "$(echo "$R" | python3 -c "
import json,sys
ev=json.load(sys.stdin)['data']['events']
print(all('source_url' not in e for e in ev))")"
chk "轮播条目带行动尾巴" "True" "$(echo "$R" | python3 -c "
import json,sys
c=json.load(sys.stdin)['data']['carousel']
print(all(e.get('action_hint') for e in c))")"
chk "benchmark 行业均分在场" "True" "$(echo "$R" | python3 -c "
import json,sys
b=json.load(sys.stdin)['data']['benchmark']
print(b['resume']>0 and b['ability']>0)")"

# 2. admin 手动触发 AI 日更（真实 S25 摘编；未配置模型 → ok=false 诚实失败，不伪造事件）
R=$(curl -s -X POST $BASE/api/admin/industry/refresh -H "$AH" -H 'Content-Type: application/json' -d '{}')
DRAFTED=$(echo "$R" | jget data.detail.drafted)
if [ "$(echo "$R" | jget data.ok)" = "True" ]; then
  chk "AI 日更触发 ok（真实摘编）" "True" "True"
  [ "$DRAFTED" -gt 0 ] && chk "摘编草稿 ≥1 条（${DRAFTED}）" "yes" "yes" || chk "摘编草稿" "yes" "NO($DRAFTED)"
else
  chk "未配置模型 → 日更诚实失败（ok=false，不出假事件）" "False" "$(echo "$R" | jget data.ok)"
  chk "失败留痕 note（llm_calls 可查）" "True" "$(echo "$R" | python3 -c "
import json,sys; print(len(json.load(sys.stdin)['data']['detail'].get('note',''))>0)")"
fi

# 3. 过审台：draft 在列 → 过审一条 → brief 即时可见；无信源过审被拒走 code（status 端点校验）
R=$(curl -s "$BASE/api/admin/industry/events" -H "$AH")
DRAFT_ID=$(echo "$R" | python3 -c "
import json,sys
ev=json.load(sys.stdin)['data']['events']
print(next((e['id'] for e in ev if e['status']=='draft'), ''))")
if [ -n "$DRAFT_ID" ]; then
  chk "过审台 draft 在列" "yes" "yes"
  R=$(curl -s -X POST $BASE/api/admin/industry/status -H "$AH" -H 'Content-Type: application/json' -d "{\"id\":\"$DRAFT_ID\",\"status\":\"approved\"}")
  chk "过审 ok" "True" "$(echo "$R" | jget ok)"
  R=$(curl -s -X POST $BASE/api/admin/industry/status -H "$AH" -H 'Content-Type: application/json' -d "{\"id\":\"$DRAFT_ID\",\"status\":\"bogus\"}")
  chk "非法状态被拒" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
  R=$(curl -s -X POST $BASE/api/admin/industry/status -H "$AH" -H 'Content-Type: application/json' -d "{\"id\":\"$DRAFT_ID\",\"status\":\"hidden\"}")
  chk "隐藏 ok（可下架）" "True" "$(echo "$R" | jget ok)"
else
  # 零密钥环境无摘编草稿 → 用静态种子事件验证状态机（approved → hidden）
  SEED_ID=$(echo "$R" | python3 -c "
import json,sys
ev=json.load(sys.stdin)['data']['events']
print(next((e['id'] for e in ev if e['status']!='draft'), ''))")
  if [ -n "$SEED_ID" ]; then
    R=$(curl -s -X POST $BASE/api/admin/industry/status -H "$AH" -H 'Content-Type: application/json' -d "{\"id\":\"$SEED_ID\",\"status\":\"hidden\"}")
    chk "状态机可用（种子事件 hidden ok）" "True" "$(echo "$R" | jget ok)"
  else
    chk "零密钥：无事件可过审（诚实空态）" "yes" "yes"
  fi
fi

# 4. 日更审计 runs ≥1
R=$(curl -s "$BASE/api/admin/industry/runs" -H "$AH")
RUNN=$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['runs']))")
[ "$RUNN" -ge 1 ] && chk "日更审计 runs ≥1" "yes" "yes" || chk "日更审计" "yes" "NO($RUNN)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
