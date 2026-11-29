#!/usr/bin/env bash
# v9.15.3 配置接线验收：后台改配置 → 服务端立即生效（不重启）。
# 用法：bash qa/v9153/config_wiring_test.sh <base> <admin_token> <db_path>
set -u
BASE="${1:-http://127.0.0.1:18080}"
TOK="${2:-}"
DB="${3:-}"
PASS=0; FAIL=0
ok(){ if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "  ✅ $1"; else FAIL=$((FAIL+1)); echo "  ❌ $1  期望[$2] 实际[$3]"; fi; }
py(){ python3 -c "$1"; }

AUTH="Authorization: Bearer $TOK"

echo "── 1) 调价热更（server.json pricing.table，双签）──"
BEFORE=$(curl -s "$BASE/api/paywall/config" | py "import json,sys;print([t['price_num'] for t in json.load(sys.stdin)['data']['table'] if t['id']=='pro_quarterly'][0])")
curl -s -X POST "$BASE/admin/product/pricing/save" -H "$AUTH" \
  -d 'id=pro_quarterly&price=¥19.9&price_num=19.9&actor=product&approver=finance' >/dev/null
AFTER=$(curl -s "$BASE/api/paywall/config" | py "import json,sys;print([t['price_num'] for t in json.load(sys.stdin)['data']['table'] if t['id']=='pro_quarterly'][0])")
ok "付费墙价格立即变为 19.9（原 ${BEFORE}）" "19.9" "$AFTER"

UTR=$(curl -s -X POST "$BASE/api/auth/device" -H 'Content-Type: application/json' -d '{"device_id":"cfgwire-test-1","device":"curl"}' | py "import json,sys;print(json.load(sys.stdin)['data']['tokens']['access_token'])")
PPRICE=$(curl -s -X POST "$BASE/api/purchase/mock" -H "Authorization: Bearer $UTR" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}' | py "import json,sys;print(json.load(sys.stdin)['data'].get('price'))")
ok "下单按新价计费" "19.9" "$PPRICE"
curl -s -X POST "$BASE/admin/product/pricing/save" -H "$AUTH" \
  -d 'id=pro_quarterly&price=¥29.7&price_num=29.7&actor=product&approver=finance' >/dev/null
RESTORED=$(curl -s "$BASE/api/paywall/config" | py "import json,sys;print([t['price_num'] for t in json.load(sys.stdin)['data']['table'] if t['id']=='pro_quarterly'][0])")
ok "恢复原价 29.7" "29.7" "$RESTORED"
SAME=$(curl -s -X POST "$BASE/admin/product/pricing/save" -H "$AUTH" -d 'id=pro_quarterly&price=¥1&price_num=1&actor=x&approver=x' | grep -c "两个不同的签署人")
ok "同一签署人被拒（双签）" "1" "$SAME"

echo "── 2) 灰度开关热更（server.json deepdig.screening_enabled）──"
curl -s -X POST "$BASE/admin/platform/gate/save" -H "$AUTH" -d 'key=screening_enabled&value=off&actor=ops' >/dev/null
OFF=$(curl -s -o /dev/null -w "%{http_code}" "$BASE/api/deepdig/screening/resumes" -H "Authorization: Bearer $UTR")
ok "关闭后端点 404" "404" "$OFF"
curl -s -X POST "$BASE/admin/platform/gate/save" -H "$AUTH" -d 'key=screening_enabled&value=on&actor=ops' >/dev/null
ON=$(curl -s -o /dev/null -w "%{http_code}" "$BASE/api/deepdig/screening/resumes" -H "Authorization: Bearer $UTR")
ok "开启后端点 200" "200" "$ON"

echo "── 3) 节点绑定（DB 优先，热生效）──"
BAD=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$BASE/admin/platform/flow/bind" -H "$AUTH" -d 'node_id=S12&model_id=not-exist')
ok "绑定不存在的条目被拒 400" "400" "$BAD"
MID=$(sqlite3 "$DB" "select id from wf_models where model like '%glm-5.3%' and model not like '%flash%' limit 1;" 2>/dev/null)
if [ -n "$MID" ]; then
  curl -s -X POST "$BASE/admin/platform/flow/bind" -H "$AUTH" -d "node_id=S12&model_id=$MID" >/dev/null
  BOUND=$(sqlite3 "$DB" "select model_id from wf_node_models where node_id='S12';" 2>/dev/null)
  ok "绑定落库（下次调用即用该模型）" "$MID" "$BOUND"
else
  echo "  ⚠️ 跳过绑定断言（wf_models 无 GLM-5.3 条目）"
fi

echo "── 4) 发布单只接受已注册参数 ──"
UNK=$(curl -s -X POST "$BASE/api/admin/config/releases" -H "$AUTH" -H 'Content-Type: application/json' -d '{"note":"t","items":{"pricing.dead_key":1}}' | grep -c "配置项不存在")
ok "未注册键被拒（不再假入口）" "1" "$UNK"

echo "── 5) 产品数据流：唯一全局默认 ↔ AI 模型库 ↔ 节点绑定（同源）──"
MID=$(sqlite3 "$DB" "select id from wf_models where model like '%glm%' and model not like '%flash%' and enabled=1 limit 1;" 2>/dev/null)
AUTH2="Authorization: Bearer $TOK"
if [ -n "$MID" ]; then
  # 先清掉第 3 节留下的节点绑定，避免影响「全局默认」生效视图断言
  curl -s -o /dev/null -X POST "$BASE/admin/platform/flow/clear-bindings" -H "$AUTH2" -d 'line=resume'
  curl -s -o /dev/null -X POST "$BASE/admin/platform/flow/global-default" -H "$AUTH2" -d "line=resume&model_id=$MID"
  GD=$(sqlite3 "$DB" "select model_id from wf_global_default where id=1;")
  ok "数据流页设全局默认写入 wf_global_default" "$MID" "$GD"
  FROM_S12=$(curl -s "$BASE/api/admin/workflow" -H "$AUTH2" | py "import json,sys;print(json.load(sys.stdin)['data']['effective']['s12']['from'])")
  ok "生效视图 s12=global（与运行时同序）" "global" "$FROM_S12"
  FROM_S38=$(curl -s "$BASE/api/admin/workflow" -H "$AUTH2" | py "import json,sys;print(json.load(sys.stdin)['data']['effective']['s38']['from'])")
  ok "其他业务线同一份全局默认（s38=global）" "global" "$FROM_S38"
  AIS=$(curl -s "$BASE/admin/platform/ai" -H "$AUTH2" | grep -c "全局默认：" )
  ok "AI 模型库页显示同一全局默认" "1" "$([ "${AIS:-0}" -ge 1 ] && echo 1 || echo 0)"
  FLASH=$(sqlite3 "$DB" "select id from wf_models where model like '%glm-5.3-flash' and enabled=1 limit 1;")
  curl -s -o /dev/null -X POST "$BASE/admin/platform/flow/bind" -H "$AUTH2" -d "node_id=S12&model_id=$FLASH&line=resume"
  F1=$(curl -s "$BASE/api/admin/workflow" -H "$AUTH2" | py "import json,sys;print(json.load(sys.stdin)['data']['effective']['s12']['from'])")
  ok "逐节点绑定覆盖全局默认（s12=db_node）" "db_node" "$F1"
  curl -s -o /dev/null -X POST "$BASE/admin/platform/flow/bind" -H "$AUTH2" -d "node_id=S12&model_id=&line=resume"
  F2=$(curl -s "$BASE/api/admin/workflow" -H "$AUTH2" | py "import json,sys;print(json.load(sys.stdin)['data']['effective']['s12']['from'])")
  ok "节点下拉选「继承全局默认」清除覆盖（s12=global）" "global" "$F2"
  curl -s -o /dev/null -X POST "$BASE/admin/platform/flow/clear-bindings" -H "$AUTH2" -d 'line=resume'
  NB=$(sqlite3 "$DB" "select count(*) from wf_node_models;")
  ok "清除所有逐节点绑定（0）" "0" "$NB"
else
  echo "  ⚠️ 跳过（wf_models 无 GLM 条目）"
fi

echo "── 6) AI 模型页直接填 API Key（不回显、可清除、粘错栏自动纠正）──"
KB="sk-live-TESTONLY0000000000000000.deadbeef"
post_model(){ curl -s -o /tmp/_km.html -w "%{http_code}" -X POST "$BASE/admin/platform/ai/models/save" -H "$AUTH" "$@"; }
C=$(post_model --data-urlencode 'id=wm_智谱___GLM-5.3-Flash' --data-urlencode 'name=智谱 · GLM-5.3-Flash' --data-urlencode 'provider=zhipu' --data-urlencode 'model=glm-5.3-flash' --data-urlencode 'base_url=https://open.bigmodel.cn/api/paas/v4' --data-urlencode 'api_key_env=' --data-urlencode "api_key=$KB" --data-urlencode 'temperature=0.55' --data-urlencode 'max_tokens=0' --data-urlencode 'timeout_seconds=60')
LEN=$(sqlite3 "$DB" "select length(api_key) from wf_models where id='wm_智谱___GLM-5.3-Flash';")
ok "API Key 落库（长度 $(printf %s "$KB" | wc -c | tr -d ' ')）" "$(printf %s "$KB" | wc -c | tr -d ' ')" "$LEN"
PAGE=$(curl -s "$BASE/admin/platform/ai" -H "$AUTH")
ok "页面不回显 Key" "0" "$(printf %s "$PAGE" | grep -c 'TESTONLY0000')"
C2=$(post_model --data-urlencode 'id=wm_智谱___GLM-5.3-Flash' --data-urlencode 'name=智谱 · GLM-5.3-Flash' --data-urlencode 'provider=zhipu' --data-urlencode 'model=glm-5.3-flash' --data-urlencode 'base_url=https://open.bigmodel.cn/api/paas/v4' --data-urlencode 'api_key_env=' --data-urlencode 'temperature=0.55' --data-urlencode 'max_tokens=0' --data-urlencode 'timeout_seconds=60')
LEN2=$(sqlite3 "$DB" "select length(api_key) from wf_models where id='wm_智谱___GLM-5.3-Flash';")
ok "留空保存不覆盖已有 Key" "$(printf %s "$KB" | wc -c | tr -d ' ')" "$LEN2"
C3=$(post_model --data-urlencode 'id=wm_智谱___GLM-5.3-Flash' --data-urlencode 'name=智谱 · GLM-5.3-Flash' --data-urlencode 'provider=zhipu' --data-urlencode 'model=glm-5.3-flash' --data-urlencode 'base_url=https://open.bigmodel.cn/api/paas/v4' --data-urlencode 'api_key_env=' --data-urlencode 'api_key_clear=1' --data-urlencode 'temperature=0.55' --data-urlencode 'max_tokens=0' --data-urlencode 'timeout_seconds=60')
LEN3=$(sqlite3 "$DB" "select length(api_key) from wf_models where id='wm_智谱___GLM-5.3-Flash';")
ok "勾选清除后 Key 为空" "0" "$LEN3"
C4=$(post_model --data-urlencode 'id=wm_智谱___GLM-5.3-Flash' --data-urlencode 'name=智谱 · GLM-5.3-Flash' --data-urlencode 'provider=zhipu' --data-urlencode 'model=glm-5.3-flash' --data-urlencode 'base_url=https://open.bigmodel.cn/api/paas/v4' --data-urlencode "api_key_env=$KB" --data-urlencode 'temperature=0.55' --data-urlencode 'max_tokens=0' --data-urlencode 'timeout_seconds=60')
LEN4=$(sqlite3 "$DB" "select length(api_key) from wf_models where id='wm_智谱___GLM-5.3-Flash';")
ENV4=$(sqlite3 "$DB" "select api_key_env from wf_models where id='wm_智谱___GLM-5.3-Flash';")
ok "Key 粘进环境变量栏 → 自动转存 API Key 且 env 留空" "$(printf %s "$KB" | wc -c | tr -d ' ')|" "$LEN4|$ENV4"

echo "══ 结果: PASS=$PASS FAIL=$FAIL ══"
[ "$FAIL" = "0" ]
