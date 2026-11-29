#!/usr/bin/env bash
# M2-B 深挖两火走查（v3.9.13 生产纪律版：无 mock / 无降级）
# 零密钥环境断言：未配置模型 → 深挖/资产运行「真失败」（state=failed + 红条记账 + 审计留痕），绝不伪造报告；
# 参数校验/防滥用/配额门控/购买解锁 mock（payment_mock 保留）全部照常断言。
# 若已配置真实模型（llm 全局默认探针可通），追加真实成功动线（reported 全链路）。
# 用法: ./scripts/walkthrough-deepdig.sh [base_url]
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
export RESUME="张三 · 后端工程师 · 5 年经验
- 负责订单系统开发与维护，使用 Java / MySQL / Redis
- 参与库存服务重构，日均处理 100 万单
- 与产品运营协作推进促销活动上线"
export JD="高级后端工程师
熟悉 Java Spring MySQL Redis Kafka
3-5 年经验，有高并发系统经验
良好的沟通能力与业务理解
熟悉 Docker K8s 优先"

echo "── M2-B 深挖两火走查（v3.9.13：未配置即真失败，无 mock 降级）──"

# 注册免费用户
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"dig$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"

# 1. 无深挖时 report → NOT_FOUND
R=$(curl -s $BASE/api/deepdig/report -H "$AUTH")
chk "无深挖 report=NOT_FOUND" "NOT_FOUND" "$(echo "$R" | jget error_code)"

# 2. 参数校验：坏 mode
R=$(python3 -c "import json; print(json.dumps({'mode':'bad','resume_text':'x'}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "坏 mode 拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 3. 简历太短
R=$(python3 -c "import json; print(json.dumps({'mode':'resume_only','resume_text':'太短'}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "简历太短拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 4. jd 模式缺 JD
R=$(python3 -c "import json,os; print(json.dumps({'mode':'jd_resume','resume_text':os.environ['RESUME']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "jd 模式缺 JD 拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 4.5 v3.9.5 入参防滥用（独立小号）：超长简历截断放行 + 64KB body 闸
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' -d "{\"email\":\"bl$TS@test.com\",\"password\":\"passw0rd123\"}")
BL_AT=$(echo "$R" | jget data.tokens.access_token)
CODE=$(python3 -c "import json; print(json.dumps({'mode':'resume_only','resume_text':'深'*6000}))" | curl -s -o /dev/null -w "%{http_code}" -X POST $BASE/api/deepdig/start -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' --data-binary @-)
chk "6000字简历(~18KB) 201 截断放行（截到 3000，旧版会拒）" "201" "$CODE"
CODE=$(python3 -c "import json; print(json.dumps({'mode':'resume_only','resume_text':'爆'*40000}))" | curl -s -o /dev/null -w "%{http_code}" -X POST $BASE/api/deepdig/start -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' --data-binary @-)
chk "超大攻击包 120KB 被 64KB body 闸拦 400" "400" "$CODE"

# 4.6 v3.9.6 资产工坊（九槽位目录 + 未配置模型时真失败留审计）
R=$(curl -s $BASE/api/assets/slots)
chk "九槽位目录=9" "9" "$(echo "$R" | jget data.slots | python3 -c 'import json,sys;print(len(json.load(sys.stdin)))')"
chk "配额下发 daily_limit=20" "20" "$(echo "$R" | jget data.daily_limit)"
CODE=$(curl -s -o /dev/null -w "%{http_code}" -X POST $BASE/api/assets/run -H 'Content-Type: application/json' -d '{"slot":"S16","inputs":{"resume_text":"没有 token 的请求"}}')
chk "未登录跑资产 401" "401" "$CODE"

# 4.7 是否已配置真实模型（s11 生效路由：节点绑定或全局默认，且条目可用）——决定后续断言口径
PROBE_OK=$(curl -s "$BASE/api/admin/workflow" -H "$AH" | python3 -c "
import json,sys
e=json.load(sys.stdin)['data']['effective'].get('s11',{})
print('True' if e.get('provider') else 'False')")
S16_OK=$(curl -s "$BASE/api/admin/workflow" -H "$AH" | python3 -c "
import json,sys
e=json.load(sys.stdin)['data']['effective'].get('s16',{})
print('True' if e.get('provider') else 'False')")
if [ "$S16_OK" = "True" ]; then
  echo "  ℹ️ S16 已绑定模型 → 走真实成功动线断言"
  R=$(curl -s -X POST $BASE/api/assets/run -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' \
    -d "{\"slot\":\"S16\",\"inputs\":{\"resume_text\":\"张三 3年数据分析 负责电商看板 日活40万提到300万 带过2人小组 SQL熟练\"}}")
  chk "S16 简历诊断运行 ok" "True" "$(echo "$R" | jget ok)"
  chk "S16 产出 total_score 在场" "True" "$(echo "$R" | jget data.output.total_score | python3 -c 'import sys; print(sys.stdin.read().strip() not in ("","None"))')"
  R=$(curl -s "$BASE/api/assets/runs/S16" -H "Authorization: Bearer $BL_AT")
  chk "S16 历史≥1 条" "True" "$(echo "$R" | jget data.runs | python3 -c 'import json,sys; print(len(json.load(sys.stdin))>=1)')"
elif [ "$PROBE_OK" = "True" ]; then
  echo "  ℹ️ S16 未绑定（s11 已配）→ 断言 S16 真失败留审计（未配置即报错）"
  R=$(curl -s -X POST $BASE/api/assets/run -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' \
    -d "{\"slot\":\"S16\",\"inputs\":{\"resume_text\":\"张三 3年数据分析 负责电商看板 日活40万提到300万 带过2人小组 SQL熟练\"}}")
  chk "S16 未绑定 → 真失败（500 INTERNAL）" "INTERNAL" "$(echo "$R" | jget error_code)"
  case "$(echo "$R" | jget message)" in *未配置*) chk "S16 失败信息指路「未配置」（无默认兜底）" "yes" "yes";; *) chk "S16 失败应含「未配置」" "yes" "NO";; esac
  R=$(curl -s "$BASE/api/assets/runs/S16" -H "Authorization: Bearer $BL_AT")
  chk "S16 历史不显示失败产物（App 只回看成功——不伪装成功）" "0" "$(echo "$R" | jget data.runs | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))')"
else
  echo "  ℹ️ 未配置真实模型（零密钥）→ 断言「真失败」纪律（绝不伪造产物）"
  R=$(curl -s -X POST $BASE/api/assets/run -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' \
    -d "{\"slot\":\"S16\",\"inputs\":{\"resume_text\":\"张三 3年数据分析 负责电商看板 日活40万提到300万 带过2人小组 SQL熟练\"}}")
  chk "S16 未配置模型 → 真失败（500 INTERNAL）" "INTERNAL" "$(echo "$R" | jget error_code)"
  case "$(echo "$R" | jget message)" in *未配置*) chk "S16 失败信息指路「未配置」（无默认模型兜底）" "yes" "yes";; *) chk "S16 失败应含「未配置」" "yes" "NO";; esac
  R=$(curl -s "$BASE/api/assets/runs/S16" -H "Authorization: Bearer $BL_AT")
  chk "S16 失败也留审计（runs ≥1，ok=false）" "True" "$(echo "$R" | python3 -c "
import json,sys
runs=json.load(sys.stdin)['data']['runs']
print(len(runs)>=1 and any(not r.get('ok', True) for r in runs))")"
fi

# 5. 深挖启动（v3.9.12 异步动线：Start 201 + 后台跑；终态由模型配置决定）
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME'],'intent':'想往数据方向走'}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "深挖启动 201 ok" "True" "$(echo "$R" | jget ok)"

# 6. 断点状态查询（零密钥 → 未配置模型直接 failed，绝不伪造报告）
if [ "$PROBE_OK" = "True" ]; then
  # 真实模型：3 秒内可能仍在跑 → 轮询至终态（上限 120 秒）
  for i in $(seq 1 90); do
    ST=$(curl -s $BASE/api/deepdig/state -H "$AUTH" | jget data.state)
    case "$ST" in reported|failed) break;; esac
    sleep 5
  done
  chk "真实模型终态 reported" "reported" "$ST"
else
  ST=$(curl -s $BASE/api/deepdig/state -H "$AUTH" | jget data.state)
  chk "未配置模型 → state=failed（真失败，不出假报告）" "failed" "$ST"
  R=$(curl -s $BASE/api/deepdig/report -H "$AUTH")
  chk "failed 深挖 report 拒绝（state=failed）" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
  R=$(curl -s "$BASE/api/admin/llm/errors?days=1" -H "$AH")
  FAILS=$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(sum(e.get('fails',0) for e in d.get('errors',[])))")
  [ "$FAILS" -ge 1 ] && chk "llm_calls 失败红条记账 ≥1（S11 失败可见）" "yes" "yes" || chk "llm_calls 失败红条" "yes" "NO"
fi
R=$(curl -s $BASE/api/deepdig/state -H "$AUTH")
chk "phases 下发（动画映射）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(isinstance(d.get('phases'), list) and len(d['phases'])>0)")"

# 7. 免费配额门控（Start 即扣额——失败也是真实调用过；第 4 次 QUOTA_EXCEEDED）
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "第 2 次免费深挖启动 ok" "True" "$(echo "$R" | jget ok)"
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "第 3 次免费深挖启动 ok" "True" "$(echo "$R" | jget ok)"
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "第 4 次 QUOTA_EXCEEDED" "QUOTA_EXCEEDED" "$(echo "$R" | jget error_code)"

# 8. v11 合并交付：买 pro（mock 购买解锁保留）→ 无限深挖 + tier=pro
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "mock 购买 pro 落账（购买解锁 mock 保留）" "True" "$(echo "$R" | jget ok)"
R=$(curl -s "$BASE/api/paywall/entitlements" -H "$AUTH")
chk "权益快照 tier=pro（解锁生效）" "pro" "$(echo "$R" | jget data.tier)"
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "pro 无限深挖（不再 QUOTA_EXCEEDED）" "True" "$(echo "$R" | jget ok)"

# 9. 真实模型环境：完整报告结构 + 导出动线（零密钥环境跳过——没有报告就没有导出）
if [ "$PROBE_OK" = "True" ]; then
  for i in $(seq 1 90); do
    ST=$(curl -s $BASE/api/deepdig/state -H "$AUTH" | jget data.state)
    case "$ST" in reported|failed) break;; esac
    sleep 5
  done
  R=$(curl -s $BASE/api/deepdig/report -H "$AUTH")
  chk "pro tier" "pro" "$(echo "$R" | jget data.tier)"
  VAID=$(echo "$R" | jget data.resume_a.version_id)
  VBID=$(echo "$R" | jget data.resume_b.version_id)
  chk "pro 版本A全量（full_text + 无锁条目）" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']['resume_a']
items=[i for s in d['sections'] for i in s['items']]
print(d.get('full_text','')!='' and all(not i.get('locked') for i in items))")"
  chk "合并交付：版本B同购即解锁" "False" "$(echo "$R" | jget data.resume_b.locked)"
  R=$(curl -s $BASE/api/resume/version/$VAID/export -H "$AUTH")
  chk "pro 导出A ok" "True" "$(echo "$R" | python3 -c "
import sys
t=sys.stdin.read()
print('PivotPath 简历' in t and '版本 A' in t)")"
  R=$(curl -s -X POST $BASE/api/deepdig/export -H "$AUTH" -H 'Content-Type: application/json' -d '{"version":"A"}')
  chk "v3.8 POST 导出版本A（信封）" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)
print(d.get('ok') and 'PivotPath 简历' in d['data']['text'] and d['data']['version']=='A')")"
  R=$(curl -s -X POST $BASE/api/deepdig/export -H "$AUTH" -H 'Content-Type: application/json' -d '{"version":"C"}')
  chk "v3.8 POST 导出坏版本拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
else
  echo "  ℹ️ 零密钥环境：报告结构/导出动线需真实模型产出——跳过（配置后台绑定模型后自动启用）"
  R=$(curl -s -X POST $BASE/api/deepdig/export -H "$AUTH" -H 'Content-Type: application/json' -d '{"version":"A"}')
  chk "零密钥导出被拒（没有报告可导——不伪造）" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
fi

# 10. 幂等一致性：state 与最新一次动线一致
R=$(curl -s $BASE/api/deepdig/state -H "$AUTH")
chk "state 查询不报错" "True" "$(echo "$R" | jget ok)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
