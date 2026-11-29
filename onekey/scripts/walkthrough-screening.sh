#!/usr/bin/env bash
# v4.2 D13 投递预演走查（织入重评 F1 + 预演三端点 + 复用 + 全量报告 + 限流）
# 用法: ./scripts/walkthrough-screening.sh [base_url]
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
pybool() { python3 -c "$1"; }
TS=$(date +%s)
export RESUME="王五 · 资深后端工程师 · 8 年
- 使用 Python 开发交易系统，日均百万订单零故障
- 主导网关改造，P99 从 1.2s 降至 180ms
- 熟悉 SQL 调优与分库分表方案
- 负责华东大区支付渠道对接 5 年"
export MARKER="SNPMRK42"
export JD1="岗位：资深 Python 后端工程师。要求：精通 Python 及常用框架，熟悉 SQL 与数据建模，英语可作为工作语言，有分布式经验优先。"

echo "── v4.2 投递预演走查（D13 + F1 织入重评联动）──"

# 注册 + 深挖（圆桌评审完成 → 织入修订稿可预演）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"scr$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"
python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" \
  | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
ST=""
for i in $(seq 1 90); do
  ST=$(curl -s $BASE/api/deepdig/state -H "$AUTH" | jget data.state)
  [ "$ST" = "reported" ] && break
  [ "$ST" = "failed" ] && { echo "❌ 深挖失败"; exit 1; }
  sleep 1
done
chk "深挖 reported（圆桌完成）" "reported" "$ST"

# ── F1：编辑落地（含特征词）→ 购买 → 织入重评 ──
R=$(curl -s $BASE/api/deepdig/roundtable/minutes -H "$AUTH")
export OPID=$(echo "$R" | pybool "
import json,sys
d=json.load(sys.stdin)['data']
for r in d.get('roles') or []:
    for o in r.get('opinions') or []:
        if o.get('type')=='disadvantage':
            print(o['id']); sys.exit()")
export EDITED="SNPMRK42 使用 Python 开发交易系统，日均 200 万订单，落地故障预算制改造"
python3 -c "import json,os; print(json.dumps({'updates':[{'id':os.environ['OPID'],'status':'edited','edited_text':os.environ['EDITED']}]}))" \
  | curl -s -X POST $BASE/api/deepdig/interact -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "mock 购买（触发织入重评）" "True" "$(echo "$R" | jget data.founding)"
RS=""
for i in $(seq 1 40); do
  RS=$(curl -s $BASE/api/deepdig/roundtable/rereview -H "$AUTH" | jget data.state)
  [ "$RS" = "done" ] || [ "$RS" = "failed" ] && break
  sleep 1
done
chk "织入重评 job done" "done" "$RS"
R=$(curl -s $BASE/api/deepdig/roundtable/minutes -H "$AUTH")
chk "second_round 分区在场（based_on=snapshot）" "snapshot" "$(echo "$R" | jget data.second_round.based_on)"
chk "second_round 哈希在场" "True" "$(echo "$R" | pybool "
import json,sys
d=json.load(sys.stdin)['data'].get('second_round') or {}
print(bool(d.get('eval_input_snapshot_hash')))")"
chk "dop_ 意见引用织入文本（含特征词）" "True" "$(echo "$R" | pybool "
import json,sys,os
d=json.load(sys.stdin)['data'].get('second_round') or {}
items=d.get('items') or []
print(len(items)>0 and any(os.environ['MARKER'] in (it.get('evidence_quote') or '') for it in items))")"
chk "第二回合差值标记（round=2 + delta_vs_first）" "True" "$(echo "$R" | pybool "
import json,sys
d=json.load(sys.stdin)['data'].get('second_round') or {}
items=d.get('items') or []
print(bool(items) and all(it.get('round')==2 and it.get('delta_vs_first') is True for it in items))")"

# ── D13：可预演对象列表 ──
R=$(curl -s $BASE/api/deepdig/screening/resumes -H "$AUTH")
chk "可预演对象列表（is_default 行 + 哈希去重）" "True" "$(echo "$R" | pybool "
import json,sys
rows=json.load(sys.stdin)['data'].get('resumes') or []
hs=[r.get('text_hash') for r in rows]
print(len(rows)>0 and any(r.get('is_default') for r in rows) and len(set(hs))==len(hs))")"
export DIG=$(echo "$R" | pybool "
import json,sys
rows=json.load(sys.stdin)['data'].get('resumes') or []
d=next((r for r in rows if r.get('is_default')), rows[0] if rows else {})
print(d.get('dig_id',''))")

# ── D13：首次预演（本账号已 pro → 全量；首免语义由 qa_v420 scr 族覆盖）──
BODY=$(python3 -c "import json,os; print(json.dumps({'source':{'dig_id':os.environ['DIG']},'jd_text':os.environ['JD1'],'intent':''}))")
R=$(curl -s -X POST $BASE/api/deepdig/screening -H "$AUTH" -H 'Content-Type: application/json' --data-binary "$BODY")
SID=$(echo "$R" | jget data.screening_id)
chk "POST 预演 201（first_free=true）" "True" "$(echo "$R" | jget data.first_free)"
SSC=""
for i in $(seq 1 40); do
  SSC=$(curl -s "$BASE/api/deepdig/screening?screening_id=$SID" -H "$AUTH" | jget data.state)
  [ "$SSC" = "reported" ] || [ "$SSC" = "failed" ] && break
  sleep 1
done
chk "预演状态机 reported" "reported" "$SSC"
R=$(curl -s "$BASE/api/deepdig/screening?screening_id=$SID" -H "$AUTH")
chk "报告全量（gated=false + 吻合度=67）" "False/67" "$(echo "$R" | jget data.gated)/$(echo "$R" | jget data.score)"
chk "报告契约（七区 + disclaimer + quick_fixes）" "True" "$(echo "$R" | pybool "
import json,sys
d=json.load(sys.stdin)['data'].get('report') or {}
ks=['jd_requirements','matches','missing','redundant','parse_check','verdict_comment','counts','quick_fixes','disclaimer','score_formula']
print(all(k in d for k in ks))")"

# ── 7 天复用（同 JD 归一化变体）──
sleep 3.2
BODY=$(python3 -c "
import json,os
jd='岗位：资深 Python 后端工程师。' + chr(10)*2 + '要求：精通 Python 及常用框架，熟悉 SQL 与数据建模，英语可作为工作语言，有分布式经验优先。　'
print(json.dumps({'source':{'dig_id':os.environ['DIG']},'jd_text':jd,'intent':''}))")
R=$(curl -s -X POST $BASE/api/deepdig/screening -H "$AUTH" -H 'Content-Type: application/json' --data-binary "$BODY")
chk "7 天复用（归一化变体 reused=true）" "True" "$(echo "$R" | jget data.reused)"

# ── 第二次预演（换 JD；pro 全量）──
sleep 3.2
BODY=$(python3 -c "
import json,os
jd2='岗位：数据平台工程师。要求：精通 Python，熟悉 SQL 与数据建模，英语可作为工作语言，懂 Spark 加分。'
print(json.dumps({'source':{'dig_id':os.environ['DIG']},'jd_text':jd2,'intent':''}))")
R=$(curl -s -X POST $BASE/api/deepdig/screening -H "$AUTH" -H 'Content-Type: application/json' --data-binary "$BODY")
SID2=$(echo "$R" | jget data.screening_id)
SSC2=""
for i in $(seq 1 40); do
  SSC2=$(curl -s "$BASE/api/deepdig/screening?screening_id=$SID2" -H "$AUTH" | jget data.state)
  [ "$SSC2" = "reported" ] || [ "$SSC2" = "failed" ] && break
  sleep 1
done
chk "第二次预演 reported（pro 全量）" "reported" "$SSC2"
R=$(curl -s "$BASE/api/deepdig/screening?screening_id=$SID2" -H "$AUTH")
chk "pro 全量（verdict_comment 在场）" "True" "$(echo "$R" | pybool "
import json,sys
d=json.load(sys.stdin)['data']
print(bool((d.get('report') or {}).get('verdict_comment')))")"

# ── INVALID_JD ──
R=$(curl -s -X POST $BASE/api/deepdig/screening -H "$AUTH" -H 'Content-Type: application/json' \
  -d "{\"source\":{\"dig_id\":\"$DIG\"},\"jd_text\":\"太短\"}")
chk "INVALID_JD（400）" "INVALID_JD" "$(echo "$R" | jget error_code)"

# ── 记录列表（E3 数据源）──
R=$(curl -s $BASE/api/deepdig/screening/list -H "$AUTH")
chk "预演记录列表（jd_digest + score）" "True" "$(echo "$R" | pybool "
import json,sys
items=json.load(sys.stdin)['data'].get('items') or []
print(len(items)>=2 and all(it.get('jd_digest') for it in items))")"

# ── 3s 提交间隔限流 ──
sleep 3.2
R=$(curl -s -X POST $BASE/api/deepdig/screening -H "$AUTH" -H 'Content-Type: application/json' \
  -d "{\"source\":{\"dig_id\":\"$DIG\"},\"jd_text\":\"${JD1}（限流探针 A）\"}")
R2=$(curl -s -X POST $BASE/api/deepdig/screening -H "$AUTH" -H 'Content-Type: application/json' \
  -d "{\"source\":{\"dig_id\":\"$DIG\"},\"jd_text\":\"${JD1}（限流探针 B）\"}")
chk "3s 提交间隔 → RATE_LIMITED（429）" "RATE_LIMITED" "$(echo "$R2" | jget error_code)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ $FAIL -eq 0 ] || exit 1
exit 0
