#!/usr/bin/env bash
# contract_test.sh — v6.0 API 契约测试（学生端 / 学校 Console / Admin 2.0）
# 用法：qa/contract_test.sh [server-binary]
# 自己起一个临时实例（端口 19199 / 临时 data 目录），跑完自动清理。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="${1:-/tmp/pp6-contract}"
PORT=19199
BASE="http://127.0.0.1:${PORT}"
DATA="$(mktemp -d /tmp/pp6-contract.XXXXXX)"
LOG="${DATA}/server.log"
PASS=0; FAIL=0

cleanup() { [ -n "${PID:-}" ] && kill "${PID}" 2>/dev/null || true; }
trap cleanup EXIT

ok()   { PASS=$((PASS+1)); printf '  ✅ %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf '  ❌ %s\n' "$1"; }
check(){ if [ "$2" = "1" ]; then ok "$1"; else bad "$1"; fi; }

start_server() {
  ( PIVOTPATH_ADMIN_TOKEN="" STUDENT_VERIFY_DEV=1 "$BIN" -config "$ROOT/onekey/config" -data "$DATA" -addr "127.0.0.1:${PORT}" >> "$LOG" 2>&1 & echo $! > "${DATA}/pid" )
  PID="$(cat "${DATA}/pid")"
  for i in $(seq 1 40); do
    if curl -sf "${BASE}/api/health" >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  echo "server failed to start"; tail -20 "$LOG"; exit 1
}
stop_server() { kill "${PID}" 2>/dev/null || true; wait "${PID}" 2>/dev/null || true; PID=""; }

echo "== build binary =="
if [ ! -x "$BIN" ]; then
  ( cd "$ROOT" && source ./goenv.sh 2>/dev/null || true; cd server && go build -o "$BIN" ./cmd/pivotpath )
fi
echo "binary: $BIN"

echo "== start (1st) =="
start_server
TOKEN="$(cat "${DATA}/admin-token.txt")"
AUTH="Authorization: Bearer ${TOKEN}"
DEV_ID="contract-dev-$(date +%s)"
DEV="X-Device-ID: ${DEV_ID}"
# 与 iOS 客户端一致：用 X-PP-Set-Tokens 下发的一次性 token 换 Bearer，避免设备直连桶 20/min 限流
mint_token() {
  curl -s -D - -o /dev/null -X POST "$BASE/api/student/mode" -H "X-Device-ID: $1" -d '{"mode":"student"}' \
    | tr -d '\r' | awk -F': ' 'tolower($1)=="x-pp-set-tokens"{print $2}' \
    | python3 -c "import json,sys;print(json.load(sys.stdin)['access_token'])"
}
ACCESS="$(mint_token "$DEV_ID")"

j() { python3 -c "import json,sys;d=json.load(sys.stdin);print($1)"; }

echo "== 1. 健康/版本 =="
check "GET /api/health ok" "$(curl -s "$BASE/api/health" | j "int(d['ok'] is True)")"
check "GET /api/version" "$(curl -s "$BASE/api/version" | j "int('version' in d['data'])")"

echo "== 2. 学生 onboarding =="
curl -s -X POST "$BASE/api/student/mode" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"mode":"student"}' >/dev/null
check "无 major → 400" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/onboarding" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"grad_year":2027}' | grep -q 400 && echo 1 || echo 0)"
ONB="$(curl -s -X POST "$BASE/api/student/onboarding" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"school_id":"demo_school","major":"Information Systems","degree":"BS","grad_term":"Spring","grad_year":2027}')"
check "onboarding 成功" "$(echo "$ONB" | j "int(d['data']['account_mode']=='student')")"
check "学校名回填" "$(echo "$ONB" | j "int('Demo' in d['data']['profile']['school_name'])")"

echo "== 3. Home Next Best Action =="
HOME1="$(curl -s "$BASE/api/student/home" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "无方向 → find_direction" "$(echo "$HOME1" | j "int(d['data']['next_action']['kind']=='find_direction')")"
check "timeline ≤3" "$(echo "$HOME1" | j "int(len(d['data']['timeline'])<=3)")"

echo "== 4. 方向 + cohort 口径 =="
DIRS="$(curl -s "$BASE/api/student/directions" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "4 张方向卡" "$(echo "$DIRS" | j "int(len(d['data']['cards'])==4)")"
check "major_preset 4 条" "$(echo "$DIRS" | j "int(len(d['data']['major_preset'])==4)")"
check "有 cohort 时显示 sample_size" "$(echo "$DIRS" | j "int(d['data']['cohort_baseline']['sample_size']>=10)")"
check "reasons 引用学生输入" "$(echo "$DIRS" | j "int(all(len(c['reasons'])>0 for c in d['data']['cards']))")"

# 低样本专业：Biology（种子 3 人）
BIO_DEV="X-Device-ID: contract-bio-$(date +%s)"
curl -s -X POST "$BASE/api/student/onboarding" -H "$BIO_DEV" -d '{"school_id":"demo_school","major":"Biology","grad_year":2027}' >/dev/null
BIO="$(curl -s "$BASE/api/student/directions" -H "$BIO_DEV")"
check "样本<10 → available=false" "$(echo "$BIO" | j "int(d['data']['cohort_baseline']['available'] is False)")"
check "样本<10 → 不出现本校百分比" "$(echo "$BIO" | j "int(not any('%' in (c['cohort_note'] or '') for c in d['data']['cards']))")"
check "样本<10 → 卡片无 cohort_note" "$(echo "$BIO" | j "int(all((c['cohort_note'] or '')=='' for c in d['data']['cards']))")"

echo "== 5. 方向解析 + 路径 =="
curl -s -X POST "$BASE/api/student/directions/resolve" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"direction":"Data Analytics"}' >/dev/null
PATHS="$(curl -s "$BASE/api/student/paths?direction=Data%20Analytics" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "路径有里程碑" "$(echo "$PATHS" | j "int(len(d['data']['milestones'])>0)")"
check "每学期 ≤3 action" "$(echo "$PATHS" | j "int(__import__('collections').Counter(m['semester'] for m in d['data']['milestones']).most_common(1)[0][1]<=3)")"
check "只到学期窗口" "$(echo "$PATHS" | j "int(all(m['deadline_kind']!='date' for m in d['data']['milestones']))")"
check "加入计划" "$(curl -s -X POST "$BASE/api/student/paths/plan" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"direction":"Data Analytics","title":"上 Database Management","deadline":"2026 秋"}' | j "int(bool(d['data']['id']))")"

echo "== 6. Brag + 活动教练 =="
BRAG="$(curl -s -X POST "$BASE/api/student/brags" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"text":"48h 数据分析比赛，3 人队，我负责 SQL，排名前 10","tags":["比赛","SQL"]}')"
check "10 秒纯文本可存" "$(echo "$BRAG" | j "int(bool(d['data']['id']))")"
ADV="$(curl -s -X POST "$BASE/api/student/activity-advice" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"activity":"校内 48h 数据分析比赛","type":"competition","hours":24,"direction":"Data Analytics"}')"
check "教练 verdict 合法" "$(echo "$ADV" | j "int(d['data']['verdict'] in ('worth_it','maybe','skip'))")"
check "bullet 标待核实" "$(echo "$ADV" | j "int('待核实' in d['data']['bullet_draft'])")"
check "不承诺 offer" "$(echo "$ADV" | j "int(not any(k in (d['data']['reason']+d['data']['bullet_draft']) for k in ['保证','保offer','包就业']))")"

echo "== 7. 学生简历 =="
curl -s -X PUT "$BASE/api/student/resume/education" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"gpa":"3.4","major_gpa":"3.7","relevant_coursework":["My Course"],"honors":["Dean List"]}' >/dev/null
RES="$(curl -s "$BASE/api/student/resume" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "GPA 双字段" "$(echo "$RES" | j "int(d['data']['resume']['education']['gpa']=='3.4' and d['data']['resume']['education']['major_gpa']=='3.7')")"
check "GPA<3.5 不自动隐藏" "$(echo "$RES" | j "int(d['data']['resume']['gpa_displayed'] is True and '建议' in d['data']['resume']['gpa_advice'])")"
check "课程建议 6 门/需确认" "$(echo "$RES" | j "int(d['data']['course_suggestion']['default_count']==6 and d['data']['course_suggestion']['requires_confirmation'] is True)")"
check "课程未被静默覆盖" "$(echo "$RES" | j "int(d['data']['resume']['education']['relevant_coursework']==['My Course'])")"
check "无 experience 合法" "$(echo "$RES" | j "int(d['data']['resume']['experience_free'] is True)")"
check ">8 门课程拒绝" "$(curl -s -o /dev/null -w '%{http_code}' -X PUT "$BASE/api/student/resume/education" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"relevant_coursework":["a","b","c","d","e","f","g","h","i"]}' | grep -q 400 && echo 1 || echo 0)"
curl -s -X PUT "$BASE/api/student/resume/activities" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"activities":[{"organization":"Data Club","role":"Analyst","dates":"2025-2026","impact":"48h 比赛前 10"}]}' >/dev/null
check "Activities 落库" "$(curl -s "$BASE/api/student/resume" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" | j "int(len(d['data']['resume']['activities'])==1)")"

echo "== 8. Career Record / 分享 / 权益 =="
REC="$(curl -s "$BASE/api/student/record/export?format=json" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "Career Record JSON 可导出" "$(echo "$REC" | j "int(d['schema_version']=='career_record_v1')")"
check "Markdown 导出" "$(curl -s "$BASE/api/student/record/export?format=md" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" | grep -q 'Career Record' && echo 1 || echo 0)"
curl -s "$BASE/api/student/record/export?format=pdf" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -o "${DATA}/record.pdf"
check "Career Record PDF 可识别" "$(head -c 5 "${DATA}/record.pdf" | grep -q '%PDF-' && echo 1 || echo 0)"
SHARE="$(curl -s -X POST "$BASE/api/student/share-card" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"kind":"direction"}')"
check "分享卡不含原文" "$(echo "$SHARE" | j "int('SQL' not in json.dumps(d,ensure_ascii=False))")"
check "referral code" "$(echo "$SHARE" | j "int(d['data']['referral_code'].startswith('PP-'))")"
ENT="$(curl -s "$BASE/api/student/entitlements" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "Free AI 5/月" "$(echo "$ENT" | j "int([q['limit'] for q in d['data']['quotas'] if q['feature']=='ai_actions'][0]==5)")"

echo "== 8.5 投递板 / 社团 code / 学生订阅 =="
APP1="$(curl -s -X POST "$BASE/api/student/applications" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"company":"Acme","role":"Data Analyst Intern","source":"job_board","status":"saved"}')"
check "新增投递（待投）" "$(echo "$APP1" | j "int(d['data']['status']=='saved' and d['data']['company']=='Acme')")"
AID="$(echo "$APP1" | j "d['data']['id']")"
check "缺 company 拒绝" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/applications" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"role":"x"}' | grep -q 400 && echo 1 || echo 0)"
check "状态改 applied 自动补投递时间" "$(curl -s -X PATCH "$BASE/api/student/applications/$AID" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"status":"applied"}' | j "int(d['data']['status']=='applied' and d['data']['applied_at']!='')")"
for i in 2 3; do curl -s -X POST "$BASE/api/student/applications" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d "{\"company\":\"Co$i\",\"role\":\"Analyst\",\"status\":\"applied\",\"resume_version_id\":\"ver_x\",\"next_action\":\"5 天后跟进\",\"next_action_at\":\"2026-11-20\"}" >/dev/null; done
curl -s -X PATCH "$BASE/api/student/applications/$AID" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"resume_version_id":"ver_x","next_action":"发邮件跟进","next_action_at":"2026-11-20"}' >/dev/null
CL="$(curl -s "$BASE/api/student/apply/checklist" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "checklist 3 岗/3 投" "$(echo "$CL" | j "int(d['data']['total']==3 and d['data']['applied']==3)")"
check "checklist 全绿" "$(echo "$CL" | j "int(all(i['done'] for i in d['data']['items']))")"
check "删除投递" "$(curl -s -X DELETE "$BASE/api/student/applications/$AID" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" | j "int(d['data']['ok'] is True)")"
check "社团 code 直达学生模式（Pro 30 天）" "$(curl -s -X POST "$BASE/api/student/org-code" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"code":"DATACLUB30"}' | j "int(d['data']['plan']=='season' and d['data']['pro_days']==30)")"
check "无效 code 拒绝" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/org-code" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"code":"NOPE"}' | grep -q 404 && echo 1 || echo 0)"
BUY="$(curl -s -X POST "$BASE/api/purchase/mock" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"sku":"student_season"}')"
check "学生季卡购买成功" "$(echo "$BUY" | j "int(d['data']['price']==14.99 and d['data']['already_owned'] is False)")"
check "学生季卡不占职场 founding 名额" "$(echo "$BUY" | j "int(d['data']['founding'] is False)")"
ENT2="$(curl -s "$BASE/api/student/entitlements" -H "Authorization: Bearer ${ACCESS}" -H "$DEV")"
check "季卡权益（AI 60 / 面试 6 / 导出不限）" "$(echo "$ENT2" | j "int(d['data']['plan']=='season' and [q['limit'] for q in d['data']['quotas'] if q['feature']=='ai_actions'][0]==60 and [q['limit'] for q in d['data']['quotas'] if q['feature']=='resume_export'][0]==-1)")"
check "重复购买幂等回执" "$(curl -s -X POST "$BASE/api/purchase/mock" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"sku":"student_season"}' | j "int(d['data']['already_owned'] is True)")"

echo "== 8.7 支付层（报价/优惠券/幂等/退款） =="
PAY_ID="contract-pay-$(date +%s)"
PAY_TOK="$(mint_token "$PAY_ID")"
PAYH=(-H "Authorization: Bearer ${PAY_TOK}" -H "X-Device-ID: ${PAY_ID}")
curl -s -X POST "$BASE/api/student/onboarding" "${PAYH[@]}" -d '{"major":"Information Systems","grad_year":2027}' >/dev/null
# 学生价闸门（默认开）：未验证不能买
check "未验证购买学生价 → 403" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/payments/orders" "${PAYH[@]}" -d '{"sku":"student_season","idempotency_key":"gate-1"}' | grep -q 403 && echo 1 || echo 0)"
V0="$(curl -s -X POST "$BASE/api/student/verification/start" "${PAYH[@]}" -d '{"email":"gate@demo.edu"}')"
V0CODE="$(echo "$V0" | j "d['data']['debug_code']")"
curl -s -X POST "$BASE/api/student/verification/confirm" "${PAYH[@]}" -d "{\"email\":\"gate@demo.edu\",\"code\":\"$V0CODE\"}" >/dev/null
check "验证后 level=1" "$(curl -s "$BASE/api/student/verification" "${PAYH[@]}" | j "int(d['data']['level']==1)")"
check "报价：季卡 1499 分" "$(curl -s "$BASE/api/student/payments/quote?sku=student_season" "${PAYH[@]}" | j "int(d['data']['quote']['list_amount_cents']==1499 and d['data']['quote']['amount_cents']==1499)")"
check "非学生 SKU 拒绝" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/student/payments/quote?sku=pro_quarterly" "${PAYH[@]}" | grep -q 400 && echo 1 || echo 0)"
curl -s -X POST "$BASE/api/admin/payments/coupons" -H "$AUTH" -d '{"code":"OFF20","kind":"percent","percent":20,"active":true}' >/dev/null
check "优惠券 8 折（1199 分 / 省 300）" "$(curl -s "$BASE/api/student/payments/quote?sku=student_season&coupon=OFF20" "${PAYH[@]}" | j "int(d['data']['quote']['amount_cents']==1199 and d['data']['quote']['discount_cents']==300)")"
check "下单必须带幂等键" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/payments/orders" "${PAYH[@]}" -d '{"sku":"student_season"}' | grep -q 400 && echo 1 || echo 0)"
PORD="$(curl -s -X POST "$BASE/api/student/payments/orders" "${PAYH[@]}" -d '{"sku":"student_season","coupon_code":"OFF20","idempotency_key":"ct-1"}')"
check "mock 下单即支付（1199 分）" "$(echo "$PORD" | j "int(d['data']['order']['status']=='paid' and d['data']['order']['amount_cents']==1199)")"
POID="$(echo "$PORD" | j "d['data']['order']['id']")"
check "重放幂等（同一订单）" "$(curl -s -X POST "$BASE/api/student/payments/orders" "${PAYH[@]}" -d '{"sku":"student_season","coupon_code":"OFF20","idempotency_key":"ct-1"}' | j "int(d['data']['order']['id']=='$POID' and d['data']['extra']['idempotent_replay'] is True)")"
check "支付后 plan=season" "$(curl -s "$BASE/api/student/entitlements" "${PAYH[@]}" | j "int(d['data']['plan']=='season')")"
check "同券不能重复用（409）" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/student/payments/quote?sku=student_season&coupon=OFF20" "${PAYH[@]}" | grep -q 409 && echo 1 || echo 0)"
check "退款必填原因" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/admin/payments/orders/$POID/refund" -H "$AUTH" -d '{"reason":""}' | grep -q 400 && echo 1 || echo 0)"
check "全额退款" "$(curl -s -X POST "$BASE/api/admin/payments/orders/$POID/refund" -H "$AUTH" -d '{"reason":"contract full refund"}' | j "int(d['data']['refund']['status']=='succeeded')")"
check "全额退款撤权益（plan=free）" "$(curl -s "$BASE/api/student/entitlements" "${PAYH[@]}" | j "int(d['data']['plan']=='free')")"
check "退款写审计" "$(curl -s "$BASE/api/admin/config/audit" -H "$AUTH" | j "int(any(a['action']=='payment_refund' for a in d['data']['audit']))")"
check "webhook 未配置 → 501" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/payments/webhook/stripe" -d '{}' | grep -q 501 && echo 1 || echo 0)"
check "商业化页面可渲染" "$(curl -s -b "pp_admin=${TOKEN}" "$BASE/admin/os/payments" | grep -q '商业化' && echo 1 || echo 0)"

echo "== 8.75 学生身份验证（学校邮箱） =="
check "验证状态：已升级到 1" "$(curl -s "$BASE/api/student/verification" "${PAYH[@]}" | j "int(d['data']['level']==1)")"
check "公共邮箱拒绝" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/verification/start" "${PAYH[@]}" -d '{"email":"a@gmail.com"}' | grep -q 400 && echo 1 || echo 0)"
VSTART="$(curl -s -X POST "$BASE/api/student/verification/start" "${PAYH[@]}" -d '{"email":"student@demo.edu"}')"
check "学校邮箱发码成功" "$(echo "$VSTART" | j "int(d['data']['domain']=='demo.edu' and len(d['data']['debug_code'])==6)")"
VCODE="$(echo "$VSTART" | j "d['data']['debug_code']")"
check "错误验证码拒绝" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/verification/confirm" "${PAYH[@]}" -d '{"email":"student@demo.edu","code":"000000"}' | grep -q 400 && echo 1 || echo 0)"
check "正确验证码 → level=1" "$(curl -s -X POST "$BASE/api/student/verification/confirm" "${PAYH[@]}" -d "{\"email\":\"student@demo.edu\",\"code\":\"$VCODE\"}" | j "int(d['data']['level']==1 and d['data']['verified_email']=='student@demo.edu')")"
check "重复确认幂等" "$(curl -s -X POST "$BASE/api/student/verification/confirm" "${PAYH[@]}" -d "{\"email\":\"student@demo.edu\",\"code\":\"$VCODE\"}" | j "int(d['data']['level']==1)")"

echo "== 8.76 退订挽留 =="
check "非法退订原因 400" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/subscription/cancel" "${PAYH[@]}" -d '{"reason":"because"}' | grep -q 400 && echo 1 || echo 0)"
CANCEL="$(curl -s -X POST "$BASE/api/student/subscription/cancel" "${PAYH[@]}" -d '{"reason":"not_using","accept_offer":true}')"
check "接受挽留 → paused + 7 天" "$(echo "$CANCEL" | j "int(d['data']['status']=='paused' and d['data']['offer']=='pause7' and d['data']['days_left']>=7)")"
check "不续订 → canceled" "$(curl -s -X POST "$BASE/api/student/subscription/cancel" "${PAYH[@]}" -d '{"reason":"too_expensive"}' | j "int(d['data']['status']=='canceled')")"

echo "== 8.8 Apple 内购（StoreKit 2 验签 / 通知 V2） =="
check "Apple 商品映射" "$(curl -s "$BASE/api/student/payments/apple/products" "${PAYH[@]}" | j "int('com.notetooffer.app.student.season' in d['data']['products'])")"
check "Apple 验签：缺 signed_transaction 400" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/payments/apple/verify" "${PAYH[@]}" -d '{}' | grep -q 400 && echo 1 || echo 0)"
check "Apple 验签：伪 JWS 被拒（非 200）" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/payments/apple/verify" "${PAYH[@]}" -d '{"signed_transaction":"a.b.c"}' | grep -qE '400|401|501' && echo 1 || echo 0)"
check "Apple 通知：缺 signedPayload 400" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/payments/webhook/apple" -d '{}' | grep -q 400 && echo 1 || echo 0)"
check "Apple 通知：伪 signedPayload 被拒（非 200）" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/payments/webhook/apple" -d '{"signedPayload":"a.b.c"}' | grep -qE '400|401|501' && echo 1 || echo 0)"

echo "== 8.9 推荐奖励对账（admin） =="
check "推荐对账需要 admin（未带 token 401）" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/admin/referrals" | grep -q 401 && echo 1 || echo 0)"
check "推荐对账汇总字段" "$(curl -s "$BASE/api/admin/referrals" -H "$AUTH" | j "int('summary' in d['data'] and 'ai_granted_total' in d['data']['summary'])")"

echo "== 8.95 校方名单导入（CSV）与认领 =="
ROSTER_CSV='email,major,grad_year,cohort\nct-alice@demo.edu,Information Systems,2027,ct_2027\nct-bob@demo.edu,Data Science,2028,ct_2028'
IMP="$(curl -s -X POST "$BASE/api/school/demo_school/roster/import" -H "Authorization: Bearer demo-school-admin-token" -H 'Content-Type: application/json' -d "{\"csv\":\"$ROSTER_CSV\"}")"
check "名单导入 2 行" "$(echo "$IMP" | j "int(d['data']['imported']>=2)")"
check "跨校导入 403" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/school/other_school/roster/import" -H "Authorization: Bearer demo-school-admin-token" -d '{"csv":"a@demo.edu"}' | grep -q 403 && echo 1 || echo 0)"
ROSTER="$(curl -s "$BASE/api/school/demo_school/roster" -H "Authorization: Bearer demo-school-admin-token")"
check "名单邮箱打码" "$(echo "$ROSTER" | j "int(all('***' in r['email_masked'] for r in d['data']['rows']))")"
CT_CODE="$(echo "$ROSTER" | j "next(r['code'] for r in d['data']['rows'] if r['email_masked'].startswith('c'))")"
check "学生认领邀请码 → 已验证" "$(curl -s -X POST "$BASE/api/student/invite/claim" "${PAYH[@]}" -d "{\"code\":\"$CT_CODE\"}" | j "int(d['data']['verified_email_masked'].find('***')>0)")"
check "重复认领拒绝" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/student/invite/claim" "${PAYH[@]}" -d "{\"code\":\"$CT_CODE\"}" | grep -q 400 && echo 1 || echo 0)"

check "名单页可打开（含 Import roster）" "$(curl -s -b "pp_school=demo-school-admin-token" "$BASE/school/demo_school/roster" | grep -q "Import roster" && echo 1 || echo 0)"
check "名单 CSV 导出（打码 + code）" "$(curl -s -b "pp_school=demo-school-admin-token" "$BASE/school/demo_school/roster.csv" | grep -q "email_masked,major,grad_year,cohort,code,status" && echo 1 || echo 0)"

echo "== 8.7b Growth OS · Reddit 发布（v7.0） =="
check "Growth 账号列表（admin）" "$(curl -s "$BASE/api/admin/growth/accounts" -H "$AUTH" | j "int('accounts' in d['data'])")"
check "Growth 发布运行器（无到期任务也 200）" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/admin/growth/publish/run" -H "$AUTH" | grep -q 200 && echo 1 || echo 0)"
CAMP="$(curl -s -X POST "$BASE/api/admin/growth/content/generate" -H "$AUTH" -d '{"platform":"reddit","brief":"大二第一份实习的 3 个坑","variants":1}')"
CID="$(echo "$CAMP" | j "d['data']['variants'][0]['id']")"
check "内容生成（reddit）" "$(echo "$CAMP" | j "int(len(d['data']['variants'])>=1)")"
curl -s -X POST "$BASE/api/admin/growth/content/$CID/approve" -H "$AUTH" >/dev/null
SCH="$(curl -s -X POST "$BASE/api/admin/growth/schedule" -H "$AUTH" -d "{\"content_id\":\"$CID\",\"platform\":\"reddit\",\"scheduled_at\":\"2026-01-01T00:00:00Z\"}")"
PID="$(echo "$SCH" | j "d['data']['id']")"
KIT="$(curl -s "$BASE/api/admin/growth/posts/$PID/assisted" -H "$AUTH")"
check "assisted kit：reddit submit 链接" "$(echo "$KIT" | j "int(d['data']['direct_url'].startswith('https://www.reddit.com/r/') and 'selftext=true' in d['data']['direct_url'])")"
check "assisted kit：复制素材" "$(echo "$KIT" | j "int(len(d['data']['copy_blocks'])>=2 and len(d['data']['checklist'])>=3)")"
check "回填 live URL → published" "$(curl -s -X POST "$BASE/api/admin/growth/posts/$PID/verify" -H "$AUTH" -d "{\"live_url\":\"https://www.reddit.com/r/college/comments/abc/test/\"}" | j "int(d['data']['status']=='published' and d['data']['live_url'].startswith('https://www.reddit.com/'))")"
check "无凭证发布 → assisted（不伪造 URL）" "$(curl -s -X POST "$BASE/api/admin/growth/schedule" -H "$AUTH" -d "{\"content_id\":\"$CID\",\"platform\":\"x\",\"scheduled_at\":\"2026-01-01T00:00:00Z\"}" >/dev/null; curl -s -X POST "$BASE/api/admin/growth/publish/run" -H "$AUTH" | j "int(all(r['status']!='published' or r['live_url'].startswith('http') for r in d['data']['results']))")"

check "机会库手动添加" "$(curl -s -X POST "$BASE/api/admin/growth/discovery/manual" -H "$AUTH" -d '{"platform":"reddit","community":"r/college","source_url":"https://www.reddit.com/r/college/","contact":"mods@college.edu","note":"mod team"}' | j "int(d['data']['community']=='r/college' and d['data']['source_kind']=='manual')")"
OPPID="$(curl -s "$BASE/api/admin/growth/discovery" -H "$AUTH" | j "d['data']['opportunities'][0]['id']")"
OUT="$(curl -s -X POST "$BASE/api/admin/growth/outreach/draft" -H "$AUTH" -d "{\"opportunity_id\":\"$OPPID\",\"channel\":\"email\",\"goal\":\"ask mods about self-promo rules\"}")"
check "outreach 草稿（含 rules 说明）" "$(echo "$OUT" | j "int(d['data']['status']=='draft' and 'rules' in d['data']['body'].lower())")"
OUTID="$(echo "$OUT" | j "d['data']['id']")"
check "无邮件供应商 → copy_ready + mailto" "$(curl -s -X POST "$BASE/api/admin/growth/outreach/$OUTID/send" -H "$AUTH" | j "int(d['data']['status']=='copy_ready' and d['data']['mailto_url'].startswith('mailto:'))")"

check "退订抑制生效" "$(curl -s -X POST "$BASE/api/admin/growth/outreach/unsubscribe" -H "$AUTH" -d '{"email":"mods@college.edu","reason":"unsubscribe"}' | j "int(d['data']['suppressed'] is True)")"
check "抑制名单可查" "$(curl -s "$BASE/api/admin/growth/outreach/suppressions" -H "$AUTH" | j "int(any(x['email']=='mods@college.edu' for x in d['data']['suppressions']))")"

echo "== 8.98 Content Intelligence（内容雷达） =="
check "CIE 添加来源" "$(curl -s -X POST "$BASE/api/admin/content/sources" -H "$AUTH" -d '{"name":"Careers RSS","type":"rss","url":"https://example.com/feed.xml"}' | j "int(d['data']['type']=='rss')")"
check "CIE 来源列表含新增" "$(curl -s "$BASE/api/admin/content/sources" -H "$AUTH" | j "int(any(s['name']=='Careers RSS' for s in d['data']['sources']))")"
check "CIE 雷达：无热点返回 CLUSTER_EMPTY" "$(curl -s "$BASE/api/admin/content/trends" -H "$AUTH" | j "int(d['error_code']=='CLUSTER_EMPTY')")"

CAND="$(curl -s -X POST "$BASE/api/admin/content/clusters/__none__/angles" -H "$AUTH" -o /dev/null -w '%{http_code}')"
check "CIE 不存在的 cluster → 4xx" "$(echo "$CAND" | grep -qE '400|404' && echo 1 || echo 0)"

check "X OAuth 未配 client_id → 501" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/admin/growth/oauth/x/start" -H "$AUTH" | grep -qE '501|400' && echo 1 || echo 0)"
check "Email 未配供应商 → 501" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/admin/growth/email/send" -H "$AUTH" -d '{"to":"a@demo.edu","subject":"t","body":"b"}' | grep -qE '501|400' && echo 1 || echo 0)"
check "统一后台首页可打开（302 登录）" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/admin" | grep -qE '200|302' && echo 1 || echo 0)"

echo "== 9. 学校 Console 三屏 =="
ST="Authorization: Bearer demo-school-admin-token"
OV="$(curl -s "$BASE/api/school/demo_school/overview" -H "$ST")"
check "overview 聚合" "$(echo "$OV" | j "int(d['data']['invited']>190 and d['data']['activated']>150)")"
check "demo 标记" "$(echo "$OV" | j "int(d['data']['demo'] is True)")"
check "4 周趋势" "$(echo "$OV" | j "int(len(d['data']['trend'])==4)")"
STU="$(curl -s "$BASE/api/school/demo_school/students" -H "$ST")"
check "学生列表匿名" "$(echo "$STU" | j "int(all(s['anon_id'].startswith('S-') for s in d['data']['students']))")"
check "学生列表无私文/PII" "$(echo "$STU" | j "int(not any(k in json.dumps(d,ensure_ascii=False) for k in ['@demo.edu','transcript','full_text']))")"
check "跨租户 403" "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/school/other_school/overview" -H "$ST" | grep -q 403 && echo 1 || echo 0)"
check "CSV 可导出" "$(curl -s "$BASE/api/school/demo_school/report.csv" -H "$ST" | grep -q 'brag_total' && echo 1 || echo 0)"
curl -s "$BASE/api/school/demo_school/report.pdf" -H "$ST" -o "${DATA}/report.pdf"
check "学校 PDF 一页" "$(head -c 5 "${DATA}/report.pdf" | grep -q '%PDF-' && echo 1 || echo 0)"
check "Console 页面可渲染" "$(curl -s "$BASE/school/login" | grep -q 'Career Center Console' && echo 1 || echo 0)"
check "登录页 POST 302" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/school/login" -d 'token=demo-school-admin-token' | grep -q 302 && echo 1 || echo 0)"

echo "== 10. Admin 2.0：配置热更/回滚 =="
FRESH_ID="contract-fresh-$(date +%s)"
FRESH_ACC="$(mint_token "$FRESH_ID")"
curl -s -X POST "$BASE/api/student/onboarding" -H "Authorization: Bearer ${FRESH_ACC}" -H "X-Device-ID: ${FRESH_ID}" \
  -d '{"major":"Information Systems","grad_year":2027}' >/dev/null
check "参数 ≥15" "$(curl -s "$BASE/api/admin/config/parameters" -H "$AUTH" | j "int(len(d['data']['parameters'])>=15)")"
REL="$(curl -s -X POST "$BASE/api/admin/config/releases" -H "$AUTH" -d '{"note":"contract","items":{"free.ai_actions_per_month":3}}')"
RID="$(echo "$REL" | j "d['data']['id']")"
check "发布单带影响模拟" "$(echo "$REL" | j "int(bool(d['data']['simulation']))")"
check "未审批不能发布" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/admin/config/releases/$RID/publish" -H "$AUTH" | grep -q 400 && echo 1 || echo 0)"
curl -s -X POST "$BASE/api/admin/config/releases/$RID/approve" -H "$AUTH" -d '{"actor":"ops-a"}' >/dev/null
check "发布成功" "$(curl -s -X POST "$BASE/api/admin/config/releases/$RID/publish" -H "$AUTH" | j "int(d['data']['release']['status']=='published')")"
check "热下发：限额变 3" "$(curl -s "$BASE/api/student/entitlements" -H "Authorization: Bearer ${FRESH_ACC}" -H "X-Device-ID: ${FRESH_ID}" | j "int([q['limit'] for q in d['data']['quotas'] if q['feature']=='ai_actions'][0]==3)")"
check "public 配置带 cfg_version" "$(curl -s "$BASE/api/config/public" | j "int(d['cfg_version'].startswith('cfg_'))")"
check "回滚成功" "$(curl -s -X POST "$BASE/api/admin/config/releases/$RID/rollback" -H "$AUTH" -d '{"reason":"contract"}' | j "int(d['data']['release']['status']=='rolled_back')")"
check "回滚后恢复 5" "$(curl -s "$BASE/api/student/entitlements" -H "Authorization: Bearer ${FRESH_ACC}" -H "X-Device-ID: ${FRESH_ID}" | j "int([q['limit'] for q in d['data']['quotas'] if q['feature']=='ai_actions'][0]==5)")"
check "越界值拒绝" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/admin/config/releases" -H "$AUTH" -d '{"items":{"free.ai_actions_per_month":999}}' | grep -q 400 && echo 1 || echo 0)"
check "审计有记录" "$(curl -s "$BASE/api/admin/config/audit" -H "$AUTH" | j "int(len(d['data']['audit'])>=3)")"

echo "== 11. Admin 2.0：实验 / LLM / 指标 =="
EXP="$(curl -s "$BASE/api/admin/experiments" -H "$AUTH" | j "d['data']['experiments'][0]['id']")"
curl -s -X POST "$BASE/api/admin/experiments/$EXP/assign" -H "$AUTH" -d '{"unit_id":"u-1"}' >/dev/null
check "分配持久化" "$( [ "$(curl -s -X POST "$BASE/api/admin/experiments/$EXP/assign" -H "$AUTH" -d '{"unit_id":"u-1"}' | j "d['data']['variant']")" = "$(curl -s -X POST "$BASE/api/admin/experiments/$EXP/assign" -H "$AUTH" -d '{"unit_id":"u-1"}' | j "d['data']['variant']")" ] && echo 1 || echo 0)"
check "低样本不宣布 winner" "$(curl -s "$BASE/api/admin/experiments/$EXP/results" -H "$AUTH" | j "int(d['data']['decision']=='insufficient_sample' and d['data']['winner']=='')")"
check "LLM profiles" "$(curl -s "$BASE/api/admin/llm/profiles" -H "$AUTH" | j "int(len(d['data']['profiles'])>=3)")"
check "LLM 路由" "$(curl -s "$BASE/api/admin/llm/routes" -H "$AUTH" | j "int(len(d['data']['routes'])>=5)")"
check "指标字典 ≥20" "$(curl -s "$BASE/api/admin/metrics/dictionary" -H "$AUTH" | j "int(len(d['data']['metrics'])>=20)")"
check "事件字典 ≥10" "$(curl -s "$BASE/api/admin/events/dictionary" -H "$AUTH" | j "int(len(d['data']['events'])>=10)")"
check "prompt 版本注册（S51 v5）" "$(curl -s "$BASE/api/admin/prompts/versions" -H "$AUTH" | j "int(any(v['slot']=='S51' and v['version']==5 for v in d['data']['versions']))")"
check "admin 页面可渲染" "$(curl -s -L "$BASE/admin/os/login" | grep -q 'Admin Console 2.0' && echo 1 || echo 0)"

echo "== 11.5 Growth OS（CRM/内容/待办/合规） =="
check "CRM 联系人（种子）" "$(curl -s "$BASE/api/admin/growth/contacts" -H "$AUTH" | j "int(d['data']['total']>=6)")"
NEWC="$(curl -s -X POST "$BASE/api/admin/growth/contacts" -H "$AUTH" -d '{"email":"Contract.Test@Example.EDU","name":"Contract","campus":"NYU","major":"CS","grad_year":2027,"source":"opt_in"}')"
check "联系人 email 规范化" "$(echo "$NEWC" | j "int(d['data']['email']=='contract.test@example.edu')")"
NCID="$(echo "$NEWC" | j "d['data']['id']")"
curl -s -X POST "$BASE/api/admin/growth/contacts/contract.test@example.edu/unsubscribe" -H "$AUTH" -d '{"reason":"contract"}' >/dev/null
check "退订后禁止营销（COMPLIANCE_BLOCKED）" "$(curl -s -X POST "$BASE/api/admin/growth/automations/trigger" -H "$AUTH" -d "{\"trigger\":\"contact_created\",\"subject_id\":\"$NCID\"}" | j "int(d['error_code']=='COMPLIANCE_BLOCKED')")"
GEN="$(curl -s -X POST "$BASE/api/admin/growth/content/generate" -H "$AUTH" -d '{"platform":"reddit","goal":"注册","audience":"大二学生","brief":"讲记录方法","variants":3}')"
check "内容生成 3 版" "$(echo "$GEN" | j "int(len(d['data']['variants'])==3)")"
check "内容无承诺词（合规 lint）" "$(echo "$GEN" | j "int(not any(k in json.dumps(d,ensure_ascii=False) for k in ['保 offer','包就业','保证拿到']))")"
CVID="$(echo "$GEN" | j "d['data']['variants'][0]['id']")"
check "内容审批" "$(curl -s -X POST "$BASE/api/admin/growth/content/$CVID/approve" -H "$AUTH" -d '{"actor":"ops"}' | j "int(d['data']['status']=='approved')")"
SP="$(curl -s -X POST "$BASE/api/admin/growth/schedule" -H "$AUTH" -d "{\"content_id\":\"$CVID\",\"platform\":\"reddit\",\"scheduled_at\":\"2026-11-11T09:00:00Z\"}")"
SPID="$(echo "$SP" | j "d['data']['id']")"
check "reddit assisted（不自动发布）" "$(curl -s -X POST "$BASE/api/admin/growth/publish/$SPID" -H "$AUTH" | j "int(d['data']['post']['status']=='assisted_pending')")"
TID="$(curl -s "$BASE/api/admin/tasks" -H "$AUTH" | j "d['data']['tasks'][0]['id']")"
check "跳过必须填原因" "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/admin/tasks/$TID/skip" -H "$AUTH" -d '{"reason":""}' | grep -q 400 && echo 1 || echo 0)"
check "完成任务写 live URL" "$(curl -s -X POST "$BASE/api/admin/tasks/$TID/complete" -H "$AUTH" -d '{"live_url":"https://www.reddit.com/r/test/comments/abc"}' | j "int(d['data']['status']=='done' and d['data']['live_url']!='')")"
check "增长分析字段" "$(curl -s "$BASE/api/admin/growth/analytics" -H "$AUTH" | j "int('referral_k' in d['data'] and 'contacts' in d['data'])")"

echo "== 12. 删除/匿名 =="
DEL="$(curl -s -X DELETE "$BASE/api/student/data" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" -d '{"confirm":true,"reason":"contract"}')"
check "删除返回计数" "$(echo "$DEL" | j "int('deleted' in d['data'])")"
check "删除后 profile 不存在" "$(curl -s "$BASE/api/student/profile" -H "Authorization: Bearer ${ACCESS}" -H "$DEV" | j "int(d['data']['exists'] is False)")"

echo "== 13. 迁移重启幂等 =="
stop_server
start_server
check "重启后健康" "$(curl -s "$BASE/api/health" | j "int(d['ok'] is True)")"
check "重启后数据仍在" "$(curl -s "$BASE/api/school/demo_school/overview" -H "$ST" | j "int(d['data']['invited']>190)")"
check "重启后无重复 seed" "$(grep -c 'seeded: school=' "$LOG" | grep -q '^1$' && echo 1 || echo 0)"

echo
echo "================ 结果 ================"
echo "PASS=${PASS} FAIL=${FAIL}"
[ "$FAIL" -eq 0 ] && echo "CONTRACT: ALL GREEN" || echo "CONTRACT: FAILURES"
echo "data dir: ${DATA}"
exit "$([ "$FAIL" -eq 0 ] && echo 0 || echo 1)"
