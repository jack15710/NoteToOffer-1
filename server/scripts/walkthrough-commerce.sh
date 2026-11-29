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

# 1. 公开付费墙配置（无需登录）：四档 = ¥89.7 锚点（不售卖） + ¥29.7 订阅 + ¥29 作战包 + ¥9.9 冲刺包
R=$(curl -s $BASE/api/paywall/config)
chk "付费墙 4 档（含锚点）" "4" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['table']))")"
chk "锚点价 ¥89.7 在场（衬正 29.7 的便宜）" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
print(any(x['id']=='anchor_pro_quarterly' and x.get('price_num')==89.7 for x in t))")"
chk "单档订阅 ¥29.7" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
print(any(x['id']=='pro_quarterly' and x['price_num']==29.7 for x in t))")"
chk "冲刺包 ¥9.9 在售" "True" "$(echo "$R" | python3 -c "
import json,sys
t=json.load(sys.stdin)['data']['table']
print(any(x['id']=='sprint_pack' and x['price_num']==9.9 for x in t))")"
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

# 5. 续期堆叠：再买一季 → period_end 延后 ~90 天
E1=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH" | jget data.subscription.period_end)
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
E2=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH" | jget data.subscription.period_end)
STACKED=$(python3 -c "
from datetime import datetime
d1=datetime.fromisoformat('$E1'); d2=datetime.fromisoformat('$E2')
print(int((d2-d1).days))")
[ "$STACKED" -ge 89 ] && [ "$STACKED" -le 91 ] && chk "续期堆叠 ~90 天" "90" "$STACKED" || chk "续期堆叠 ~90 天" "90" "$STACKED"

# 6. 一键关闭自动续订 → 再开
R=$(curl -s -X POST $BASE/api/subscriptions/autorenew -H "$AUTH" -H 'Content-Type: application/json' -d '{"auto_renew":false}')
chk "关闭自动续订" "False" "$(echo "$R" | jget data.auto_renew)"
R=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH")
chk "权益视图 auto_renew=false" "False" "$(echo "$R" | jget data.subscription.auto_renew)"
R=$(curl -s -X POST $BASE/api/subscriptions/autorenew -H "$AUTH" -H 'Content-Type: application/json' -d '{"auto_renew":true}')
chk "重开自动续订" "True" "$(echo "$R" | jget data.auto_renew)"

# 7. 买作战包（one_off 永久追加 + 幂等）
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"campaign"}')
chk "买 campaign ok" "True" "$(echo "$R" | jget ok)"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"campaign"}')
chk "重复买 campaign 幂等" "True" "$(echo "$R" | jget data.already_owned)"
R=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH")
chk "权益含 campaign" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']['entitlements']
print(any(e['sku']=='campaign' for e in d))")"

# 8. 买冲刺包（¥9.9 one_off；后台处理场景包）
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"sprint_pack"}')
chk "买 sprint_pack ok（¥9.9）" "True" "$(echo "$R" | jget ok)"
chk "冲刺包价格 9.9" "9.9" "$(echo "$R" | jget data.price)"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"sprint_pack"}')
chk "重复买冲刺包幂等" "True" "$(echo "$R" | jget data.already_owned)"
R=$(curl -s $BASE/api/paywall/entitlements -H "$AUTH")
chk "权益含 sprint_pack" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']['entitlements']
print(any(e['sku']=='sprint_pack' for e in d))")"
ACC=$(curl -s $BASE/api/me -H "$AUTH" | jget data.id)
R=$(curl -s "$BASE/api/admin/interview/sprint-seats/$ACC" -H "$AH")
chk "冲刺座位 packs=1 used=0（admin）" "1" "$(echo "$R" | jget data.packs)"
chk "冲刺座位可用 1" "1" "$(echo "$R" | jget data.available)"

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
[ "$PN" -ge 6 ] && chk "账本 purchases ≥ 6（实际 ${PN}）" "yes" "yes" || chk "账本 purchases ≥ 6" "yes" "NO($PN)"
RV=$(echo "$R" | jget data.revenue_yuan)
[ "$RV" != "None" ] && chk "运营看板营收合计 ¥$RV" "yes" "yes" || chk "运营看板营收" "yes" "NO"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
