#!/usr/bin/env bash
# M5 作战包走查（调研卡×4/面试官画像/14天日历/谈判要点/反问12问/JD解码档案/权益门控）
# 用法: ./scripts/walkthrough-campaign.sh [base_url]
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
TS=$(date +%s)
export RESUME="赵六 · 高级数据分析师 · 5 年经验
- 搭建指标体系，覆盖 30+ 核心指标，口径统一
- 主导 A/B 实验平台，实验量年增 3 倍
- 数据驱动营销优化，ROI 提升 40%"
export JD="高级数据分析师
负责增长分析体系
精通 SQL Python，熟悉实验设计
有跨部门推动经验
Tableau PowerBI 优先"

echo "── M5 作战包走查 ──"

# 注册 + JD 深挖（作战素材源）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"cp$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"

# 1. 未深挖 + 免费层 → 权益闸先行（不向未付费者泄露内部状态）
R=$(curl -s $BASE/api/campaign -H "$AUTH")
chk "未深挖免费层 → 权益闸先行" "ENTITLEMENT_MISSING" "$(echo "$R" | jget error_code)"

# JD 模式深挖
python3 -c "import json,os; print(json.dumps({'mode':'jd_resume','resume_text':os.environ['RESUME'],'jd_text':os.environ['JD']}))" \
  | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
sleep 0.3

# 2. 免费层 → ENTITLEMENT_MISSING
R=$(curl -s $BASE/api/campaign -H "$AUTH")
chk "免费层被拒（独立买断/pro 权益）" "ENTITLEMENT_MISSING" "$(echo "$R" | jget error_code)"

# 3. v4.0 停售 SKU 购买被拒（campaign 已下架；作战包权益并入 pro）
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"campaign"}')
chk "买 campaign 被停售硬闸拦下" "SKU_UNKNOWN" "$(echo "$R" | jget error_code)"
R=$(curl -s $BASE/api/campaign -H "$AUTH")
chk "停售后免费层仍被拒" "ENTITLEMENT_MISSING" "$(echo "$R" | jget error_code)"

# 4. 买 pro（¥29.7 全能季卡）→ 全量作战包（v4.0 权益并集）
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "买 pro ok" "True" "$(echo "$R" | jget ok)"
R=$(curl -s $BASE/api/campaign -H "$AUTH")
chk "作战包 ok" "True" "$(echo "$R" | jget ok)"
chk "调研卡 4 张" "4" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['research_cards']))")"
chk "调研卡含用法说明" "True" "$(echo "$R" | python3 -c "
import json,sys; cs=json.load(sys.stdin)['data']['research_cards']
print(all('how_to_use' in c for c in cs))")"
chk "面试官画像存在" "True" "$(echo "$R" | python3 -c "
import json,sys; print(len(json.load(sys.stdin)['data']['interviewer_profile'])>10)")"
chk "14 天日历" "14" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['calendar_14d']))")"
chk "谈判要点存在" "True" "$(echo "$R" | python3 -c "
import json,sys; print(len(json.load(sys.stdin)['data']['negotiation'])>10)")"
chk "反问 12 问" "12" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['counter_asks']))")"
chk "JD 解码档案（含分级）" "True" "$(echo "$R" | python3 -c "
import json,sys; a=json.load(sys.stdin)['data']['jd_archive']
print(len(a.get('item_grades',[]))>0 and 'jd_decode' in a)")"
chk "档案含押题清单" "True" "$(echo "$R" | python3 -c "
import json,sys; a=json.load(sys.stdin)['data']['jd_archive']
print(len(a.get('prediction_list',[]))>0)")"
chk "调研卡·考点卡有红区" "True" "$(echo "$R" | python3 -c "
import json,sys; cs=json.load(sys.stdin)['data']['research_cards']
c=next(x for x in cs if x['id']=='rc_exam')
print(len(c.get('red_areas',[]))>0)")"
chk "调研卡·谈判卡有池对标" "True" "$(echo "$R" | python3 -c "
import json,sys; cs=json.load(sys.stdin)['data']['research_cards']
c=next(x for x in cs if x['id']=='rc_negotiation')
print(len(c.get('vs_pool',[]))>0)")"

# 5. pro 也可访问（权益并集）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"cp2$TS@test.com\",\"password\":\"passw0rd123\"}")
AT2=$(echo "$R" | jget data.tokens.access_token)
python3 -c "import json,os; print(json.dumps({'mode':'jd_resume','resume_text':os.environ['RESUME'],'jd_text':os.environ['JD']}))" \
  | curl -s -X POST $BASE/api/deepdig/start -H "Authorization: Bearer $AT2" -H 'Content-Type: application/json' --data-binary @- > /dev/null
sleep 0.3
curl -s -X POST $BASE/api/purchase/mock -H "Authorization: Bearer $AT2" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}' > /dev/null
R=$(curl -s $BASE/api/campaign -H "Authorization: Bearer $AT2")
chk "pro 直通作战包" "True" "$(echo "$R" | jget ok)"

# 6. 通用模式深挖（无 JD）→ 回退素材组装（不 404）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"cp3$TS@test.com\",\"password\":\"passw0rd123\"}")
AT3=$(echo "$R" | jget data.tokens.access_token)
python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" \
  | curl -s -X POST $BASE/api/deepdig/start -H "Authorization: Bearer $AT3" -H 'Content-Type: application/json' --data-binary @- > /dev/null
sleep 0.3
curl -s -X POST $BASE/api/purchase/mock -H "Authorization: Bearer $AT3" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}' > /dev/null
R=$(curl -s $BASE/api/campaign -H "Authorization: Bearer $AT3")
chk "通用模式回退组装（不 404）" "True" "$(echo "$R" | jget ok)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
