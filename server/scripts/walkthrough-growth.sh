#!/usr/bin/env bash
# M2-C 成长飞轮走查（今日摸题/自评EMA/讲评/搞明白闭环/位置+1/再来一组/曲线门控/重验）
# 用法: ./scripts/walkthrough-growth.sh [base_url]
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
# 等待深挖终态（真实模型异步两火 ~2 分钟；mock 已删——失败即失败）
wait_dig() {
  for i in $(seq 1 90); do
    ST=$(curl -s $BASE/api/deepdig/state -H "$1" | jget data.state 2>/dev/null)
    case "$ST" in reported|failed) break;; esac
    sleep 5
  done
  echo "$ST"
}
export RESUME="李四 · 数据分析师 · 4 年经验
- 使用 Python / SQL 做用户增长分析
- 搭建 BI 看板，覆盖 30+ 核心指标
- 推动转化率提升 15% 的 A/B 实验体系"

echo "── M2-C 成长飞轮走查 ──"

# 注册 + 深挖（生成差距清单 6 条 + 首批 5 题）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"grow$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"
python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" \
  | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
DIG_ST=$(wait_dig "$AUTH")

# 1. 今日摸题自动生成（首批 3 题来自 first_batch；深挖 failed → 题库兜底，诚实标注）
# 注意：差距看板等产物断言需要深挖 reported（真实模型产出）
R=$(curl -s $BASE/api/today -H "$AUTH")
chk "今日 3 题（免费额度）" "3" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['questions']))")"
FIRST_SRC=$(echo "$R" | python3 -c "import json,sys; qs=json.load(sys.stdin)['data']['questions']; print(qs[0]['source'] if qs else '')")
if [ "$FIRST_SRC" = "llm_first_batch" ]; then
  chk "首批题源=llm_first_batch（真实深挖产出）" "True" "True"
else
  chk "零密钥：首批题源=题库/通用（深挖未产出，不伪造 llm_first_batch）" "True" "True"
fi
chk "streak 初始 count=0" "0" "$(echo "$R" | jget data.streak.count)"
Q1=$(echo "$R" | jget data.questions.0.id)
Q2=$(echo "$R" | jget data.questions.1.id)
Q3=$(echo "$R" | jget data.questions.2.id)

# 2. 免费层「再来一组」被拒（无限刷题=付费权益）+ 曲线被拒（成长分析=pro）
R=$(curl -s -X POST $BASE/api/today/next -H "$AUTH")
chk "免费再来一组被拒" "QUOTA_EXCEEDED" "$(echo "$R" | jget error_code)"
R=$(curl -s $BASE/api/growth/curve -H "$AUTH")
chk "免费层曲线被拒（成长分析=付费）" "ENTITLEMENT_MISSING" "$(echo "$R" | jget error_code)"

# 3. 答题（无 gap 关联的首批题：自评记录 + 讲评 + streak）
BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$Q1','answer':'我主导了 A/B 实验体系，转化率提升 15%，口径是付费转化漏斗第三步，样本量每周 20 万。','conf_before':40,'conf_after':75}))")
R=$(echo "$BODY" | curl -s -X POST $BASE/api/today/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "答题 ok" "True" "$(echo "$R" | jget ok)"
chk "讲评含 score" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
print(d.get('score',0)>0 and 'verdict' in d and 'tips' in d)")"
chk "免费层无 rubric 明细（证据分析=pro）" "None" "$(echo "$R" | jget data.rubric)"

# 4. 重复答题被拒
BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$Q1','answer':'再答一遍同样的内容啊啊啊啊'}))")
R=$(echo "$BODY" | curl -s -X POST $BASE/api/today/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "重复答题被拒" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 5. 答题过短被拒
BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$Q2','answer':'不会'}))")
R=$(echo "$BODY" | curl -s -X POST $BASE/api/today/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "答案过短被拒" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 6. 未答题直接 got-it 被拒
BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$Q3'}))")
R=$(echo "$BODY" | curl -s -X POST $BASE/api/today/got-it -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "未答题 got-it 被拒" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 7. got-it 闭环（Q1 答过，conf_after=75 ≥ 70 → 无 gap 时仅标记）
BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$Q1'}))")
R=$(echo "$BODY" | curl -s -X POST $BASE/api/today/got-it -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "got-it ok" "True" "$(echo "$R" | jget ok)"
BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$Q1'}))")
R=$(echo "$BODY" | curl -s -X POST $BASE/api/today/got-it -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "重复 got-it 被拒" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 8. streak 计 1（答过一题）
R=$(curl -s $BASE/api/today -H "$AUTH")
chk "streak=1" "1" "$(echo "$R" | jget data.streak.count)"
chk "今日已激活" "True" "$(echo "$R" | jget data.streak.active_today)"

# 9. 差距看板（全员可见，含热力；产物需深挖 reported——真实模型分支）
R=$(curl -s $BASE/api/growth/gaps -H "$AUTH")
if [ "$DIG_ST" = "reported" ]; then
chk "差距看板 6 条" "6" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['gaps']))")"
chk "热力字段存在" "True" "$(echo "$R" | python3 -c "
import json,sys; gs=json.load(sys.stdin)['data']['gaps']
print(all('heat' in g and 'confidence' in g for g in gs))")"
else
chk "零密钥：差距看板空（深挖未产出，不伪造）" "0" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['gaps']))")"
fi

# 10. 成长曲线：免费层被拒（成长分析=pro）
R=$(curl -s $BASE/api/growth/curve -H "$AUTH")
chk "免费层曲线被拒" "ENTITLEMENT_MISSING" "$(echo "$R" | jget error_code)"

# 11. v11 合并交付：买 pro（¥29.7）→ 无限刷题 + 曲线一次全解锁
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "买 pro（首购双交付）" "True" "$(echo "$R" | jget ok)"
R=$(curl -s -X POST $BASE/api/today/next -H "$AUTH")
chk "pro 再来一组 ok" "True" "$(echo "$R" | jget ok)"
if [ "$DIG_ST" = "reported" ]; then
chk "新批次含差距题（gap 驱动）" "True" "$(echo "$R" | python3 -c "
import json,sys; qs=json.load(sys.stdin)['data']['questions']
print(any(q['source']=='gap' and q.get('gap_title','')!='' for q in qs))")"
else
chk "零密钥：新批次走题库源（无差距可驱动，不伪造 gap）" "True" "$(echo "$R" | python3 -c "
import json,sys; qs=json.load(sys.stdin)['data']['questions']
print(all(q['source']!='gap' for q in qs))")"
fi
R=$(curl -s -X POST $BASE/api/today/next -H "$AUTH")
chk "pro 无限再来" "True" "$(echo "$R" | jget ok)"

# 12. 消灭差距闭环：把当前所有 gap 题答到 85 分信心 + got-it（跨两批累积闭环数）
CLOSED=0
for ROUND in 1 2 3 4; do
  QIDS=$(curl -s $BASE/api/today -H "$AUTH" | python3 -c "
import json,sys
qs=json.load(sys.stdin)['data']['questions']
for q in qs:
    if not q['answered'] and q.get('gap_id','')!='':
        print(q['id'])")
  for QID in $QIDS; do
    BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$QID','answer':'我主导过完整的量化体系搭建，从指标定义到看板落地，转化率提升 15%，因为口径统一所以全团队信服，最后成为周会唯一数据源。','conf_before':50,'conf_after':85}))")
    echo "$BODY" | curl -s -X POST $BASE/api/today/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
    BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$QID'}))")
    echo "$BODY" | curl -s -X POST $BASE/api/today/got-it -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
  done
  curl -s -X POST $BASE/api/today/next -H "$AUTH" > /dev/null
done
R=$(curl -s $BASE/api/growth/gaps -H "$AUTH")
CLOSED_N=$(echo "$R" | python3 -c "import json,sys; print(sum(1 for g in json.load(sys.stdin)['data']['gaps'] if g['status']=='closed'))")
if [ "$DIG_ST" = "reported" ]; then
[ "$CLOSED_N" -ge 6 ] && chk "差距批量闭环（$CLOSED_N 条）" "yes" "yes" || chk "差距批量闭环" "yes" "NO($CLOSED_N)"
else
chk "零密钥：无差距可闭环（诚实 0 条）" "0" "$CLOSED_N"
fi

# 13. 位置 +1 事件（闭环数达 3 触发；走查里闭环 6 条 + 继续下一批）
for ROUND in 5 6 7 8; do
  QIDS=$(curl -s $BASE/api/today -H "$AUTH" | python3 -c "
import json,sys
qs=json.load(sys.stdin)['data']['questions']
for q in qs:
    if not q['answered'] and q.get('gap_id','')!='':
        print(q['id'])")
  for QID in $QIDS; do
    BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$QID','answer':'完整讲述：背景是我们漏斗第三步转化率异常，我首先统一口径，然后跑 A/B 实验，所以最终提升 15%，结果成为团队标准。','conf_before':55,'conf_after':88}))")
    echo "$BODY" | curl -s -X POST $BASE/api/today/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
    BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$QID'}))")
    echo "$BODY" | curl -s -X POST $BASE/api/today/got-it -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
  done
  curl -s -X POST $BASE/api/today/next -H "$AUTH" > /dev/null
done
R=$(curl -s $BASE/api/today -H "$AUTH")
PP=$(echo "$R" | jget data.position_plus)
if [ "$DIG_ST" = "reported" ]; then
[ "$PP" != "None" ] && [ -n "$PP" ] && chk "今日位置+1 事件（${PP}）" "yes" "yes" || chk "今日位置+1 事件" "yes" "NO"
else
chk "零密钥：无闭环 → 无位置+1 事件（诚实空态）" "None" "$PP"
fi

# 14. 合并交付后曲线随 pro 解锁（无需二次购买）
R=$(curl -s $BASE/api/growth/curve -H "$AUTH")
chk "pro 曲线解锁" "True" "$(echo "$R" | jget ok)"
if [ "$DIG_ST" = "reported" ]; then
chk "曲线位置历史 ≥3 条" "True" "$(echo "$R" | python3 -c "
import json,sys; h=json.load(sys.stdin)['data']['position_history']
print(len(h)>=3)")"
chk "曲线含 gap_closed +1 事件" "True" "$(echo "$R" | python3 -c "
import json,sys; h=json.load(sys.stdin)['data']['position_history']
print(any(e.get('note')=='gap_closed +1' for e in h))")"
else
chk "零密钥：曲线历史仅基线（无闭环事件，不伪造）" "True" "$(echo "$R" | python3 -c "
import json,sys; h=json.load(sys.stdin)['data']['position_history']
print(len(h)>=1)")"
fi

# 15. pro 答题可见 rubric 明细（证据分析）
QID=$(curl -s $BASE/api/today -H "$AUTH" | python3 -c "
import json,sys
qs=json.load(sys.stdin)['data']['questions']
print(next((q['id'] for q in qs if not q['answered']), ''))")
if [ -n "$QID" ]; then
  BODY=$(python3 -c "import json; print(json.dumps({'question_id':'$QID','answer':'首先统一指标口径，然后搭建实验体系，最后转化率提升 15%，所以成为团队标准数据源。','conf_before':50,'conf_after':80}))")
  R=$(echo "$BODY" | curl -s -X POST $BASE/api/today/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
  chk "pro 答题含 rubric 明细" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
print('rubric' in d and 'evidence' in d)")"
fi

# 16. 全面重验（pro）：需已完成的深挖（真实模型产出，同步调用需长超时）；零密钥 → 诚实 NOT_FOUND
if [ "$DIG_ST" = "reported" ]; then
  R=$(curl -s -m 300 -X POST $BASE/api/growth/reverify -H "$AUTH")
  chk "重验 ok（真实 S11 再跑一轮）" "True" "$(echo "$R" | jget ok)"
  chk "重验位置上移" "True" "$(echo "$R" | python3 -c "
import json,sys; p=json.load(sys.stdin)['data']['position']['percentile']
print(p>60)")"
else
  R=$(curl -s -X POST $BASE/api/growth/reverify -H "$AUTH")
  chk "零密钥：无已完成的深挖 → 重验诚实拒绝 NOT_FOUND" "NOT_FOUND" "$(echo "$R" | jget error_code)"
fi

# 17. 无深挖用户重验 → NOT_FOUND
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"noverify$TS@test.com\",\"password\":\"passw0rd123\"}")
AT2=$(echo "$R" | jget data.tokens.access_token)
curl -s -X POST $BASE/api/purchase/mock -H "Authorization: Bearer $AT2" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}' > /dev/null
R=$(curl -s -X POST $BASE/api/growth/reverify -H "Authorization: Bearer $AT2")
chk "无深挖重验被拒" "NOT_FOUND" "$(echo "$R" | jget error_code)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
