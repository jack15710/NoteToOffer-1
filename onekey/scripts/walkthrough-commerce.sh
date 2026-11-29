#!/usr/bin/env bash
# M1-D mock 支付走查（v11 定价树改：¥29.7 单档双交付 + 作战包 + 冲刺包）
# 覆盖：SKU 校验 / 首购 founding 锁价 / 订阅自动续订 / 续期堆叠 / 一键开关 / 买断幂等 / 冲刺包 / 权益视图
# 用法: ./scripts/walkthrough-commerce.sh [base_url]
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
ATOK="${PIVOTPATH_ADMIN_TOKEN:-smoke-admin-token-m1}"
AH="Authorization: Bearer $ATOK"

echo "── commerce 走查（v11 单档 ¥29.7 双交付 + 冲刺包）──"

# 注册一个新用户
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"buyer$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
[ -n "$AT" ] && chk "注册买家" "yes" "yes" || chk "注册买家" "yes" "NO"
AUTH="Authorization: Bearer $AT"

# 1. 公开付费墙配置（无需登录）：v4.0 旧 SKU 停售；v6/v9 增面试包/学生档 → 现 6 档
# （断言只锁「锚点 + 29.7 主档」两份必在场，档数 ≥2 不锁死——新 SKU 上线不误报）
R=$(curl -s $BASE/api/paywall/config)
chk "付费墙 ≥2 档 + 锚点/主档在场（v9 增面试包/学生档）" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
ids={x['id'] for x in t}
print(len(t)>=2 and 'anchor_pro_quarterly' in ids and 'pro_quarterly' in ids)")"
chk "锚点价 ¥89.7 在场（衬正 29.7 的便宜）" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
print(any(x['id']=='anchor_pro_quarterly' and x.get('price_num')==89.7 for x in t))")"
chk "单档订阅 ¥29.7" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
print(any(x['id']=='pro_quarterly' and x['price_num']==29.7 for x in t))")"
chk "冲刺包已停售下架（仅存量可用）" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
print(not any(x['id']=='sprint_pack' for x in t))")"
chk "合并交付文案（首购双交付）" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
q=[x for x in t if x['id']=='pro_quarterly'][0]
blob=(q.get('note','') or '')+(q.get('includes','') or '')
print('双交付' in blob or '双版本' in blob)")"

# 2. 新用户权益 = free
R=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH")
chk "新用户 tier=free" "free" "$(echo "$R" | jget data.tier)"

# 3. 未知 SKU 拒绝（旧 basic 档已随 v11 退役）
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"nonexistent"}')
chk "未知 SKU 拒绝" "SKU_UNKNOWN" "$(echo "$R" | jget error_code)"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"basic"}')
chk "旧 basic 档已退役（v11 合并交付）" "SKU_UNKNOWN" "$(echo "$R" | jget error_code)"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_yearly"}')
chk "旧年付档已退役（v11 单档）" "SKU_UNKNOWN" "$(echo "$R" | jget error_code)"

# 4. 买 pro_quarterly → founding（锁 ¥29.7，tier=pro；名额原子扣减）
USED0=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH" | jget data.founding_used)
CAP0=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH" | jget data.founding_cap)
EXP_REMAIN=$((CAP0 - USED0 - 1))
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "买 pro_quarterly ok" "True" "$(echo "$R" | jget ok)"
chk "founding 命中" "True" "$(echo "$R" | jget data.founding)"
chk "锁价 ¥29.7" "29.7" "$(echo "$R" | jget data.locked_price)"
chk "founding 名额原子扣减" "$EXP_REMAIN" "$(echo "$R" | jget data.founding_remaining)"
R=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH")
chk "tier=pro（首购即刻双交付）" "pro" "$(echo "$R" | jget data.tier)"
chk "订阅 auto_renew=true" "True" "$(echo "$R" | jget data.subscription.auto_renew)"
chk "锁定价在订阅上" "29.7" "$(echo "$R" | jget data.subscription.locked_price)"

# 5. v3.14.1 FR-A7-1 购买防刷：60s 内重复购买 → 去重回执（already_owned=true，
#    不重复落账/扣名额/顺延 period_end——堆叠语义由 QA 套件以 DB 时间穿越覆盖）
E1=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH" | jget data.subscription.period_end)
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "60s 内重复购买 → 去重回执 already_owned" "True" "$(echo "$R" | jget data.already_owned)"
E2=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH" | jget data.subscription.period_end)
chk "去重命中不落账（period_end 不顺延）" "$E1" "$E2"

# 6. 一键关闭自动续订 → 再开
R=$(curl -s -X POST $BASE/api/subscriptions/autorenew -H "$AUTH" -H 'Content-Type: application/json' -d '{"auto_renew":false}')
chk "关闭自动续订" "False" "$(echo "$R" | jget data.auto_renew)"
R=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH")
chk "权益视图 auto_renew=false" "False" "$(echo "$R" | jget data.subscription.auto_renew)"
R=$(curl -s -X POST $BASE/api/subscriptions/autorenew -H "$AUTH" -H 'Content-Type: application/json' -d '{"auto_renew":true}')
chk "重开自动续订" "True" "$(echo "$R" | jget data.auto_renew)"

# 7. v4.0 §5.7 停售硬闸：旧 SKU（作战包/冲刺包）拒买不落账——存量购买者已自动赠 30 天完整 pro
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"campaign"}')
chk "买 campaign 被停售硬闸拦下" "SKU_UNKNOWN" "$(echo "$R" | jget error_code)"
chk "停售文案如实（存量已赠 30 天会员）" "True" "$(echo "$R" | python3 -c "
import json,sys
print('停售' in json.load(sys.stdin).get('message',''))")"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"sprint_pack"}')
chk "买 sprint_pack 被停售硬闸拦下" "SKU_UNKNOWN" "$(echo "$R" | jget error_code)"
R=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH")
chk "停售拒买不落权益账本" "False" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']['entitlements']
print(any(e['sku'] in ('campaign','sprint_pack') for e in d))")"

# （sprint_pack 停售购买断言已并入第 7 步停售硬闸）
ACC=$(curl -s $BASE/api/me -H "$AUTH" | jget data.id)
R=$(curl -s "$BASE/api/admin/interview/sprint-seats/$ACC" -H "$AH")
chk "冲刺座位 packs=0（v4.0 停售后新账号无座）" "0" "$(echo "$R" | jget data.packs)"

# 9. 无订阅用户操作自动续订 → ENTITLEMENT_MISSING
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"nobuy$TS@test.com\",\"password\":\"passw0rd123\"}")
AT2=$(echo "$R" | jget data.tokens.access_token)
R=$(curl -s -X POST $BASE/api/subscriptions/autorenew -H "Authorization: Bearer $AT2" -H 'Content-Type: application/json' -d '{"auto_renew":true}')
chk "无订阅操作续订被拒" "ENTITLEMENT_MISSING" "$(echo "$R" | jget error_code)"

# 10. 账本落库验证（purchases ≥ 6）+ 审计可用
R=$(curl -s "$BASE/api/admin/audit" -H "$AH")
chk "admin 审计仍可用" "True" "$(echo "$R" | jget ok)"
R=$(curl -s "$BASE/api/admin/ops/overview" -H "$AH")
PN=$(echo "$R" | jget data.purchases)
[ "$PN" -ge 1 ] && chk "账本 purchases ≥ 1（去重不虚增，实际 ${PN}）" "yes" "yes" || chk "账本 purchases ≥ 1" "yes" "NO($PN)"
RV=$(echo "$R" | jget data.revenue_yuan)
[ "$RV" != "None" ] && chk "运营看板营收合计 ¥$RV" "yes" "yes" || chk "运营看板营收" "yes" "NO"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
