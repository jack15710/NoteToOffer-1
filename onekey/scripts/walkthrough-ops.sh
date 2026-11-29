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
# v9.14：/admin 已改为新运营台入口（未登录 302 → /admin/os/login）；旧自包含壳+手册在 /admin/legacy（需 Bearer）
H=$(curl -s "$BASE/admin/legacy" -H "$AH")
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

# 7. v9.15.2 管理后台最终重构（ADMIN-CONSOLE-FINAL-REQUIREMENT）
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/admin")
chk "/admin 302 到总览" "302" "$CODE"
NAV=$(curl -s "$BASE/admin/os/overview" -H "$AH")
chk "一级导航恰好 6 个" "6" "$(echo "$NAV" | python3 -c "
import re,sys
s=sys.stdin.read()
m=re.search(r'<nav class=\"pp-nav pp-topnav\">(.*?)</nav>',s,re.S)
print(len(re.findall(r'<a ',m.group(1))) if m else 0)")"
for X in "总览>运营>产品>平台>数据>系统"; do :; done
for W in 总览 运营 产品 平台 数据 系统; do
  echo "$NAV" | grep -q ">$W<" && PASS=$((PASS+1)) || { FAIL=$((FAIL+1)); echo "  ❌ 一级导航缺 $W"; }
done
chk "总览页含固定说明句" "yes" "$(echo "$NAV" | grep -q '这个页面用来做什么' && echo yes || echo NO)"
for pair in "/admin/os/config|301" "/admin/os/llm|301" "/admin/os/workflow|301" "/admin/os/growth|301" "/admin/os/experiments|301" "/admin/os/metrics|301" "/admin/os/payments|301" "/admin/growth/accounts|301" "/admin/content/radar|301" "/admin/config/server|301"; do
  U="${pair%%|*}"; C="${pair##*|}"
  chk "旧 URL $U → $C" "$C" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE$U" -H "$AH")"
done
LEG=$(curl -s "$BASE/admin/legacy" -H "$AH")
chk "/admin/legacy 只读归档页" "yes" "$(echo "$LEG" | grep -q '旧后台归档 · 只读' && echo yes || echo NO)"
for U in /admin/os/overview /admin/os/tasks /admin/product/skus /admin/product/journey /admin/product/templates /admin/product/experiments /admin/platform/ai /admin/platform/prompts /admin/platform/flow /admin/platform/channels /admin/platform/sources /admin/platform/compliance /admin/data /admin/system/team /admin/system/releases /admin/system/tenants /admin/system/archive; do
  chk "页面 $U 200" "200" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE$U" -H "$AH")"
done
chk "资产工坊 API 410" "410" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/assets/slots")"
G=$(curl -s "$BASE/api/admin/workflow/graph" -H "$AH")
chk "图 API 无 retired 节点（s13/s30/s39/s40/s41）" "yes" "$(echo "$G" | python3 -c "
import json,sys
ns={n['id'] for n in json.load(sys.stdin)['data']['nodes']}
print('yes' if not (ns & {'s13','s30','s39','s40','s41'}) else 'NO')")"
chk "学生线 18+ 节点" "yes" "$(echo "$G" | python3 -c "
import json,sys
ns=[n for n in json.load(sys.stdin)['data']['nodes'] if n.get('lane')=='student']
print('yes' if len(ns)>=18 else 'NO')")"
SRC=$(curl -s "$BASE/api/admin/content/sources" -H "$AH")
chk "默认来源 4（3 RSS + F5Bot）" "yes" "$(echo "$SRC" | python3 -c "
import json,sys
s=json.load(sys.stdin)['data']['sources']
r=[x for x in s if x['type']=='reddit_rss']
f=[x for x in s if x['type']=='f5bot']
print('yes' if len(r)>=3 and len(f)>=1 else 'NO')")"
FLOW=$(curl -s "$BASE/admin/platform/flow?line=student" -H "$AH")
for W in "模式切换" "学生身份验证" "模拟面试" "投递板" "Offer 记录" "分享卡 / 推荐"; do
  chk "学生线含「${W}」" "yes" "$(echo "$FLOW" | grep -q "$W" && echo yes || echo NO)"
done
chk "工作流节点状态筛选" "yes" "$(echo "$FLOW" | grep -q '节点状态筛选' && echo yes || echo NO)"
chk "工作流学生线 S34V2（非 S34S）" "yes" "$(echo "$FLOW" | grep -q 'S34V2' && echo yes || echo NO)"
PL=$(curl -s "$BASE/api/admin/ops/templates" -H "$AH" 2>/dev/null)
chk "运营模板 8 个" "yes" "$(echo "$PL" | python3 -c "
import json,sys
try:
 d=json.load(sys.stdin)['data']['templates']; print('yes' if len(d)==8 else 'NO')
except Exception: print('NO')")"
echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
