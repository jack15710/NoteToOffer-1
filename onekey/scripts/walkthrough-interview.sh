#!/usr/bin/env bash
# v5.0 面试漏斗走查（MASTER-50 确认入口制——只查有明确客户端入口的链路）：
#   入口① 3 分钟快面 ×1 免费（quick·mini·无简历豁免·文本轨）——payload 逐字段对齐 QuickFaceView.start()
#   入口② 完整面试 ×1 免费（live·standard·必选简历+岗位+音色三参·JD 选填·语音轨）——payload 逐字段对齐 InterviewHomeV5View.startFull()
#   名额漏斗（FR-50-47/48）：快面用尽→墙 / 完整用尽→墙 / 付费→报告解锁+可再练（动线 C/D）
#   报告链路：finish + GET /api/interview/sessions/{sid}/report（InterviewReportView:506 确认数据源）
#   注：服务端保留的 drill 模式/sprint/题目目录等废弃面（将来扩展性预留）本版本不走查——只查确认入口。
# 用法: ./scripts/walkthrough-interview.sh [base_url]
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
export RESUME="王五 · 产品经理 · 6 年经验
- 主导信贷产品从 0 到 1，放款规模 12 亿
- 搭建 A/B 实验平台，实验渗透率从 15% 提到 70%
- 带过 5 人团队，跨 3 个部门协作"
export JDTEXT="高级产品经理
负责信贷业务线增长
5 年以上经验，有带团队经验
数据驱动，熟悉实验设计"

echo "── v5.0 面试漏斗走查（快面×1 + 完整×1） ──"

# 注册免费主号
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"iv$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"

# ══ 入口① 快面（quick·mini·无简历豁免——QuickFaceView.start 逐字段：无简历不传 resume_id） ══
R=$(python3 -c "import json; print(json.dumps({'mode':'quick','type':'mini','position':'产品经理','text_only':True}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "快面建场 ok（无简历豁免）" "True" "$(echo "$R" | jget ok)"
SIDQ=$(echo "$R" | jget data.session.id)
# v9.14：快面固定四题（v5.0.5 四角色各一题，P50-17）——profiles.mini=3 会被 quick 覆盖为 4
chk "快面固定四题（quick 覆盖 mini 题量）" "4" "$(echo "$R" | jget data.session.q_total)"
chk "快面文本轨（voice=false）" "False" "$(echo "$R" | jget data.session.voice)"
chk "快面首题本地题源命中（qb_·出题模型零调用——成本合同）" "True" "$(echo "$R" | python3 -c "
import json,sys; q=(json.load(sys.stdin)['data'] or {}).get('first') or {}
print(str(q.get('qid','')).startswith('qb_'))")"
for i in 1 2 3 4 5 6; do
  curl -s -X POST $BASE/api/interview/sessions/$SIDQ/answer -H "$AUTH" -H 'Content-Type: application/json' \
    --data-binary "{\"text\":\"回答第 $i 题：首先讲背景，然后讲我主导的动作，最后讲量化结果，坏账率与渗透率都有数字。\"}" > /tmp/iv_q.json
  NQ=$(python3 -c "import json; print(json.load(open('/tmp/iv_q.json'))['data'].get('next',''))")
  [ "$NQ" = "report" ] && break
done
chk "快面答毕收束（next=report）" "report" "$NQ"
R=$(curl -s -X POST $BASE/api/interview/sessions/$SIDQ/finish -H "$AUTH")
chk "快面 finish ok" "True" "$(echo "$R" | jget ok)"
chk "快面报告 verdict（一句总评，免费可看）" "True" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data'].get('verdict',''))>0)")"
chk "快面报告 score>0" "True" "$(echo "$R" | python3 -c "import json,sys; print(json.load(sys.stdin)['data'].get('score',0)>0)")"
R=$(python3 -c "import json; print(json.dumps({'mode':'quick','type':'mini','position':'产品经理','text_only':True}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "第二次快面 QUOTA_EXCEEDED（快面×1 终身）" "QUOTA_EXCEEDED" "$(echo "$R" | jget error_code)"
chk "快面墙文案语义（3 分钟快面已用完）" "True" "$(echo "$R" | python3 -c "
import json,sys; print('快面' in str(json.load(sys.stdin).get('message','')))")"

# ══ 前置：主号深挖建简历（完整面试必选简历——简历来自首次评审，确认链路） ══
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "前置：主号深挖建简历 ok" "True" "$(echo "$R" | python3 -c "import json,sys; d=json.load(sys.stdin); print(bool(d.get('ok')) and not ((d.get('data') or {}).get('reuse_kind') or ''))")"
ST=""
for i in $(seq 1 60); do
  ST=$(curl -s $BASE/api/deepdig/state -H "$AUTH" | jget data.state)
  [ "$ST" = "reported" ] && break
  sleep 0.5
done
chk "前置：深挖单 reported" "reported" "$ST"
R=$(curl -s $BASE/api/resume/history -H "$AUTH")
RID=$(echo "$R" | jget data.versions.0.id)
chk "前置：简历版本在场（resume_history ver_）" "True" "$(python3 -c "print('$RID'.startswith('ver_'))")"

# ══ 入口② 完整面试（live·standard——InterviewHomeV5View.startFull 逐字段） ══
R=$(python3 -c "import json,os; print(json.dumps({'mode':'live','type':'standard','position':'高级产品经理','company':'某信贷科技公司','resume_id':'$RID','timbre':'亲和','talk_speed':'标准','pressure':'标准','jd_text':os.environ['JDTEXT']}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "完整面试建场 ok" "True" "$(echo "$R" | jget ok)"
SID=$(echo "$R" | jget data.session.id)
chk "完整面试 mode=live 回显" "live" "$(echo "$R" | jget data.session.mode)"
chk "完整面试题量（standard 配置）" "10" "$(echo "$R" | jget data.session.q_total)"
chk "完整面试语音轨（voice=true）" "True" "$(echo "$R" | jget data.session.voice)"
for i in $(seq 1 30); do
  curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' \
    --data-binary "{\"text\":\"回答第 $i 题：首先对齐目标，然后讲我主导的动作，最后讲量化结果：放款 12 亿、渗透率 70%、流失率 0。\"}" > /tmp/iv_f.json
  NF=$(python3 -c "import json; print(json.load(open('/tmp/iv_f.json'))['data'].get('next',''))")
  [ "$NF" = "report" ] && break
done
chk "完整面试答毕收束（next=report）" "report" "$NF"
R=$(curl -s -X POST $BASE/api/interview/sessions/$SID/finish -H "$AUTH")
chk "完整面试 finish ok" "True" "$(echo "$R" | jget ok)"
# 免费层报告投影（确认入口 GET /api/interview/sessions/{sid}/report）
R=$(curl -s $BASE/api/interview/sessions/$SID/report -H "$AUTH")
chk "免费层有 verdict" "True" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data'].get('verdict',''))>0)")"
chk "免费层有 score" "True" "$(echo "$R" | python3 -c "import json,sys; print(json.load(sys.stdin)['data'].get('score',0)>0)")"
chk "免费层有 pressure（铁律免费可见）" "True" "$(echo "$R" | python3 -c "import json,sys; print('pressure_index' in json.load(sys.stdin)['data'])")"
chk "免费层无建议卡（pro 权益）" "None" "$(echo "$R" | jget data.suggestions)"
chk "免费层无参考答案" "None" "$(echo "$R" | jget data.best_answers)"
chk "免费层轻量雷达（8 档位）" "True" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data'].get('dimensions_light',[]))==8)")"
chk "语音轨 delivery 可评（非 not_evaluated）" "True" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data'].get('dimensions_light',[])
x=next((z for z in ds if z['dim']=='delivery'),None)
print(bool(x) and x.get('level') not in ('not_evaluated',None))")"
# 名额墙：完整面试×1 终身（FR-50-48）
R=$(python3 -c "import json; print(json.dumps({'mode':'live','type':'standard','position':'高级产品经理','resume_id':'$RID','timbre':'亲和','talk_speed':'标准','pressure':'标准'}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "第二次完整面试 QUOTA_EXCEEDED（完整×1 终身）" "QUOTA_EXCEEDED" "$(echo "$R" | jget error_code)"
chk "完整墙文案语义（40 分钟完整面试已用完）" "True" "$(echo "$R" | python3 -c "
import json,sys; print('完整面试' in str(json.load(sys.stdin).get('message','')))")"

# ══ 名额用尽→付费（动线 D：切 paid → 报告解锁 + 可再练） ══
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "买 pro（v11 首购双交付）" "True" "$(echo "$R" | jget ok)"
R=$(curl -s $BASE/api/interview/sessions/$SID/report -H "$AUTH")
chk "付费层报告 8 维全量" "8" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['dimensions']))")"
chk "付费层维度含证据" "True" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data']['dimensions']
print(all('evidence' in d for d in ds))")"
chk "付费层建议卡（target_hint 强类型）" "True" "$(echo "$R" | python3 -c "
import json,sys; ss=json.load(sys.stdin)['data']['suggestions']
print(len(ss)>0 and all('target_hint' in s for s in ss))")"
chk "付费层参考答案骨架" "True" "$(echo "$R" | python3 -c "
import json,sys; bs=json.load(sys.stdin)['data']['best_answers']
print(len(bs)>0 and all('skeleton' in b for b in bs))")"
chk "付费层覆盖度" "True" "$(echo "$R" | python3 -c "
import json,sys; c=json.load(sys.stdin)['data']['coverage']
print('session_coverage' in c)")"
R=$(python3 -c "import json; print(json.dumps({'mode':'quick','type':'mini','position':'产品经理','text_only':True}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "付费层快面再玩 ok（日闸内）" "True" "$(echo "$R" | jget ok)"
SIDD=$(echo "$R" | jget data.session.id)
R=$(curl -s -X DELETE $BASE/api/interview/sessions/$SIDD -H "$AUTH")
chk "未完成场次作废（软删）ok" "True" "$(echo "$R" | jget ok)"

# ══ 安全语义（挂确认入口会话） ══
R2=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' -d "{\"email\":\"iv2$TS@test.com\",\"password\":\"passw0rd123\"}")
AT2=$(echo "$R2" | jget data.tokens.access_token)
R=$(curl -s $BASE/api/interview/sessions/$SID -H "Authorization: Bearer $AT2")
chk "归属闸（他人会话 404）" "NOT_FOUND" "$(echo "$R" | jget error_code)"
R=$(python3 -c "import json; print(json.dumps({'text':'再答一次试试看'}))" | curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "已终场会话答题拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
