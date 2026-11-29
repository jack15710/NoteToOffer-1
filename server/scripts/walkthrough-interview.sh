#!/usr/bin/env bash
# M3 面试舱走查（catalog/建场/题库出题/TTS三件套/答题主循环/评估轮追问/报告门控/配额/文本轨维度红线）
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

echo "── M3 面试舱走查 ──"

# 注册免费用户（无深挖——验证题库直接可用）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"iv$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"

# 1. 目录（免费端点）
R=$(curl -s $BASE/api/interview/catalog)
chk "面试官名册 ≥5" "True" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['interviewers'])>=5)")"
chk "场景八选" "8" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['scenes']))")"
chk "人格三选" "3" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['personas']))")"
chk "VAD 判停 2500ms" "2500" "$(echo "$R" | jget data.vad.silence_ms)"
chk "VAD 两轮制" "2" "$(echo "$R" | jget data.vad.rounds)"
chk "VAD 门限=底噪×2.2" "2.2" "$(echo "$R" | jget data.vad.noise_mult)"
chk "VAD 抢话 350ms" "350" "$(echo "$R" | jget data.vad.barge_in_sustain_ms)"
chk "TTS 三件套声明" "True" "$(echo "$R" | python3 -c "import json,sys; print('wav' in json.load(sys.stdin)['data']['tts']['triple'])")"
chk "8 维枚举" "8" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['dimensions']))")"

# 2. 参数校验
R=$(python3 -c "import json; print(json.dumps({'mode':'bad'}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "坏 mode 拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
R=$(python3 -c "import json; print(json.dumps({'mode':'drill','type':'mega'}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "坏 type 拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
R=$(python3 -c "import json; print(json.dumps({'mode':'drill','type':'mini','scene_key':'nonexistent'}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "坏 scene_key 拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 2.5 v3.9.5 入参防滥用（独立小号，不占主号场次配额链）：超长 JD 建场/超长作答均截断放行
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' -d "{\"email\":\"cl$TS@test.com\",\"password\":\"passw0rd123\"}")
CL_AT=$(echo "$R" | jget data.tokens.access_token)
R=$(python3 -c "import json; print(json.dumps({'mode':'drill','type':'mini','scene_key':'project_deep','persona_key':'gentle','text_only':True,'jd_text':'熟悉分布式事务与资金安全。'*100}))" | curl -s -X POST $BASE/api/interview/sessions -H "Authorization: Bearer $CL_AT" -H 'Content-Type: application/json' --data-binary @-)
chk "600字JD建场 200 截断放行（截到 300）" "True" "$(echo "$R" | jget ok)"
SID_CL=$(echo "$R" | jget data.session.id)
R=$(python3 -c "import json; print(json.dumps({'text':'项目背景是信贷风控系统重构，涉及账务核心。'*100}))" | curl -s -X POST $BASE/api/interview/sessions/$SID_CL/answer -H "Authorization: Bearer $CL_AT" -H 'Content-Type: application/json' --data-binary @-)
chk "1400字作答 200 截断放行（截到 500）" "True" "$(echo "$R" | jget ok)"

# 3. 建场（drill·mini·项目深挖·温和·文本轨）
R=$(python3 -c "import json; print(json.dumps({'mode':'drill','type':'mini','scene_key':'project_deep','persona_key':'gentle','text_only':True}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "建场 ok" "True" "$(echo "$R" | jget ok)"
SID=$(echo "$R" | jget data.session.id)
chk "state=asking" "asking" "$(echo "$R" | jget data.session.state)"
chk "mini 3 题" "3" "$(echo "$R" | jget data.session.q_total)"
chk "文本轨（voice=false）" "False" "$(echo "$R" | jget data.session.voice)"
chk "首题来自题库（519 种子）" "True" "$(echo "$R" | python3 -c "
import json,sys; q=json.load(sys.stdin)['data']['first']
print(q['qid'].startswith('qb_'))")"

# 4. TTS 三件套（v3.9.13：云端 TTS 已绑定 → 真实音频；未绑定 → audio 省略，绝不下发假波形）
HAS_AUDIO=$(echo "$R" | python3 -c "import json,sys; print('yes' if json.load(sys.stdin)['data'].get('first',{}).get('audio') else 'no')")
if [ "$HAS_AUDIO" = "yes" ]; then
  WAV=$(echo "$R" | jget data.first.audio.wav)
  VIS=$(echo "$R" | jget data.first.audio.vis)
  TL=$(echo "$R" | jget data.first.audio.tl)
  CTYPE=$(curl -s -o /dev/null -w "%{content_type}" "$BASE$WAV")
  chk "wav 是音频" "audio/wav" "$CTYPE"
  BYTES=$(curl -s "$BASE$WAV" | wc -c)
  chk "wav 非空（>1KB）" "True" "$([ "$BYTES" -gt 1000 ] && echo True || echo False)"
  R2=$(curl -s "$BASE$VIS")
  chk "vis 音素时间轴" "True" "$(echo "$R2" | python3 -c "import json,sys; d=json.load(sys.stdin); print(len(d.get('visemes',[]))>0 and d['meta']['dur']>0)")"
  R2=$(curl -s "$BASE$TL")
  chk "tl 25fps 时间轴" "25" "$(echo "$R2" | jget fps)"
  chk "tl 帧事件（kf 关键帧）" "True" "$(echo "$R2" | python3 -c "import json,sys; d=json.load(sys.stdin); print(any(e.get('frame','').startswith('kf') for e in d['events']))")"
  chk "tl 6 轴权重" "True" "$(echo "$R2" | python3 -c "import json,sys; d=json.load(sys.stdin); print(all(set(e.get('weights',{}).keys())=={'open','round','wide','teeth','tongue','press'} for e in d['events'] if 'weights' in e))")"
else
  chk "未绑定云端 TTS → audio 省略（不下发假波形）" "no" "$HAS_AUDIO"
fi
BADKEY=$(curl -s -o /dev/null -w "%{http_code}" --path-as-is "$BASE/api/interview/audio/../../etc/passwd.wav")
chk "音频键路径穿越拒绝（安全码）" "safe" "$(case $BADKEY in 301|307|400|404) echo safe;; *) echo "unsafe:$BADKEY";; esac)"

# 5. 报告先行 → NOT_FOUND
R=$(curl -s $BASE/api/interview/sessions/$SID/report -H "$AUTH")
chk "未 finish 报告 NOT_FOUND" "NOT_FOUND" "$(echo "$R" | jget error_code)"

# 6. 答题主循环（mini：3 题 + batch=3 评估轮 + 可能追问）
ANSWER1="我主导了信贷产品从 0 到 1：背景是市场空缺，首先我做了 40 场用户访谈，然后定义了风控分层策略，最后上线 3 个月放款 12 亿，坏账率 1.2% 低于行业 2% 均值。"
R=$(python3 -c "import json; print(json.dumps({'text':'''$ANSWER1'''}))" | curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "答第 1 题 ok" "True" "$(echo "$R" | jget ok)"
chk "next=question" "question" "$(echo "$R" | jget data.next)"
Q2=$(echo "$R" | jget data.question.qid)
ANSWER2="A/B 实验平台：因为业务方自己跑实验口径混乱，所以我统一了实验规范，渗透率从 15% 提到 70%，一年上线 200 个实验。"
R=$(python3 -c "import json; print(json.dumps({'text':'''$ANSWER2'''}))" | curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "答第 2 题 ok" "True" "$(echo "$R" | jget ok)"
Q3=$(echo "$R" | jget data.question.qid)
ANSWER3="带团队就是开会。"  # 弱答案：触发最弱追问
R=$(python3 -c "import json; print(json.dumps({'text':'''$ANSWER3'''}))" | curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "答第 3 题 ok" "True" "$(echo "$R" | jget ok)"
EVAL_HAD=$(echo "$R" | python3 -c "import json,sys; d=json.load(sys.stdin)['data']; print('yes' if d.get('eval') else 'no')")
NEXT3=$(echo "$R" | jget data.next)
if [ "$EVAL_HAD" = "yes" ]; then
  chk "第 3 题触发评估轮（S22）" "True" "yes"
  chk "弱答案触发追问" "followup" "$NEXT3"
  FQ=$(echo "$R" | jget data.question.question)
  chk "追问引用原话" "True" "$(echo "$FQ" | python3 -c "import sys; print('带团队' in sys.stdin.read())")"

  # 7. 追问作答 → 回到主线 → 收束
  R=$(python3 -c "import json; print(json.dumps({'text':'带 5 人团队跨 3 部门：首先对齐目标，因为协作方诉求不同，所以我建了双周对齐机制，最后项目按时上线，主动流失率 0。'}))" | curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
  chk "追问答完回主线" "report" "$(echo "$R" | jget data.next)"
else
  chk "S22 未配置 → 无评估轮（不伪造 eval items）" "no" "$EVAL_HAD"
  chk "无追问直落收束 next=report（失败不伪装成功）" "report" "$NEXT3"
fi

# 8. 终场报告（免费层投影）
R=$(curl -s -X POST $BASE/api/interview/sessions/$SID/finish -H "$AUTH")
chk "finish ok" "True" "$(echo "$R" | jget ok)"
chk "免费层有 verdict" "True" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data'].get('verdict',''))>0)")"
chk "免费层有 score" "True" "$(echo "$R" | python3 -c "import json,sys; print(json.load(sys.stdin)['data'].get('score',0)>0)")"
chk "免费层有 pressure（铁律免费可见）" "True" "$(echo "$R" | python3 -c "import json,sys; print('pressure_index' in json.load(sys.stdin)['data'])")"
chk "免费层无建议卡（pro 权益）" "None" "$(echo "$R" | jget data.suggestions)"
chk "免费层无参考答案" "None" "$(echo "$R" | jget data.best_answers)"
chk "免费层轻量雷达（档位）" "True" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data'].get('dimensions_light',[]))==8)")"
chk "文本轨 delivery=not_evaluated" "not_evaluated" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data']['dimensions_light']
print(next(d['level'] for d in ds if d['dim']=='delivery'))")"

# 9. 会话详情与列表
R=$(curl -s $BASE/api/interview/sessions/$SID -H "$AUTH")
chk "详情 state=reported" "reported" "$(echo "$R" | jget data.state)"
R=$(curl -s $BASE/api/interview/sessions -H "$AUTH")
chk "列表 1 条" "1" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['sessions']))")"

# 10. 重复 finish 幂等
R=$(curl -s -X POST $BASE/api/interview/sessions/$SID/finish -H "$AUTH")
chk "重复 finish 幂等 ok" "True" "$(echo "$R" | jget ok)"

# 11. 语音轨会话（voice=true）→ delivery 可评
R=$(python3 -c "import json; print(json.dumps({'mode':'drill','type':'mini','scene_key':'salary','persona_key':'pressure'}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
SID2=$(echo "$R" | jget data.session.id)
chk "语音轨（voice=true）" "True" "$(echo "$R" | jget data.session.voice)"
chk "压力人格出场" "pressure" "$(echo "$R" | jget data.session.persona)"
for i in 1 2 3; do
  QID=$(curl -s $BASE/api/interview/sessions/$SID2 -H "$AUTH" | jget data.question.qid)
  python3 -c "import json; print(json.dumps({'text':'我的锚点是当前市场同岗位 P75 分位：因为我的量化战绩在团队前 10%，所以我预期涨幅 30%，口径是总包含期权。'}))" | curl -s -X POST $BASE/api/interview/sessions/$SID2/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /tmp/iv_ans.json
  NEXTP=$(python3 -c "import json; print(json.load(open('/tmp/iv_ans.json'))['data'].get('next',''))")
  if [ "$NEXTP" = "followup" ]; then
    python3 -c "import json; print(json.dumps({'text':'补充：P75 数据来自三个渠道交叉验证——薪酬报告、猎头报价、同侪对标，误差带 ±5%。'}))" | curl -s -X POST $BASE/api/interview/sessions/$SID2/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
  fi
done
R=$(curl -s -X POST $BASE/api/interview/sessions/$SID2/finish -H "$AUTH")
chk "语音轨 delivery 可评（非 not_evaluated）" "False" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data'].get('dimensions_light',[])
d=next((x['level'] for x in ds if x['dim']=='delivery'),'None')
print(d=='not_evaluated' or d=='None')")"

# 12. live 模式（贴 JD）
JD="高级产品经理
负责信贷业务线增长
5 年以上经验，有带团队经验
数据驱动，熟悉实验设计"
R=$(python3 -c "import json,os; print(json.dumps({'mode':'live','type':'mini','jd_text':os.environ.get('JDTEXT','')}))" 2>/dev/null | JDTEXT="$JD" python3 -c "import json,os; print(json.dumps({'mode':'live','type':'mini','jd_text':os.environ['JDTEXT']}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "live 模式建场 ok" "True" "$(echo "$R" | jget ok)"
chk "live 模式回显" "live" "$(echo "$R" | jget data.session.mode)"

# 13. 免费配额：已用 3 场（SID/SID2/live）→ 第 4 场拒绝
R=$(python3 -c "import json; print(json.dumps({'mode':'drill','type':'mini'}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "第 4 场 QUOTA_EXCEEDED" "QUOTA_EXCEEDED" "$(echo "$R" | jget error_code)"

# 14. 买 basic → 无限场次
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "买 pro（v11 首购双交付）" "True" "$(echo "$R" | jget ok)"
R=$(python3 -c "import json; print(json.dumps({'mode':'drill','type':'mini'}))" | curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "付费层第 4 场 ok（无限场次）" "True" "$(echo "$R" | jget ok)"

# 15. pro 报告全量（8 维证据明细/建议卡/参考答案/覆盖度；pro 已在配额段购得）
R=$(curl -s $BASE/api/interview/sessions/$SID/report -H "$AUTH")
chk "pro 报告 8 维全量" "8" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['dimensions']))")"
chk "pro 维度含证据" "True" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data']['dimensions']
print(all('evidence' in d for d in ds))")"
chk "pro 建议卡（target_hint 强类型）" "True" "$(echo "$R" | python3 -c "
import json,sys; ss=json.load(sys.stdin)['data']['suggestions']
print(len(ss)>0 and all('target_hint' in s for s in ss))")"
chk "pro 参考答案骨架" "True" "$(echo "$R" | python3 -c "
import json,sys; bs=json.load(sys.stdin)['data']['best_answers']
print(len(bs)>0 and all('skeleton' in b for b in bs))")"
chk "pro 覆盖度" "True" "$(echo "$R" | python3 -c "
import json,sys; c=json.load(sys.stdin)['data']['coverage']
print('session_coverage' in c)")"
chk "pro 有逐题点评" "True" "$(echo "$R" | python3 -c "
import json,sys; a=json.load(sys.stdin)['data']['answers']
print(len(a)>0 and all('comment' in x for x in a))")"

# 16. 归属闸：他人会话 → NOT_FOUND
R2=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' -d "{\"email\":\"iv2$TS@test.com\",\"password\":\"passw0rd123\"}")
AT2=$(echo "$R2" | jget data.tokens.access_token)
R=$(curl -s $BASE/api/interview/sessions/$SID -H "Authorization: Bearer $AT2")
chk "归属闸（他人会话 404）" "NOT_FOUND" "$(echo "$R" | jget error_code)"
R=$(curl -s -X POST $BASE/api/interview/sessions/$SID/finish -H "Authorization: Bearer $AT2")
chk "归属闸（他人 finish 404）" "NOT_FOUND" "$(echo "$R" | jget error_code)"

# 17. 重复答题被拒
R=$(python3 -c "import json; print(json.dumps({'text':'再答一次试试看'}))" | curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "已终场会话答题拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 18. v3.5 TTS 三件套加固：题目音频可直接回源（wav/tl 200；未绑定云端时 audio 省略）
R=$(curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' -d '{"mode":"drill","type":"mini","text_only":true}')
S2=$(echo "$R" | jget data.session.id)
WAV=$(echo "$R" | jget data.first.audio.wav)
TL=$(echo "$R" | jget data.first.audio.tl)
if [ -n "$WAV" ] && [ "$WAV" != "None" ]; then
  case "$WAV" in /api/interview/audio/*) chk "题目携带三件套 wav 路径" "True" "True";; *) chk "题目携带三件套 wav 路径" "True" "NO($WAV)";; esac
  CODE=$(curl -s -o /dev/null -w "%{http_code}" "$BASE$WAV")
  chk "wav 回源 200" "200" "$CODE"
  CODE=$(curl -s -o /dev/null -w "%{http_code}" "$BASE$TL")
  chk "tl 时间轴回源 200" "200" "$CODE"
else
  chk "未绑定云端 TTS → audio 省略（无假波形路径）" "None" "$(echo "$WAV" | sed 's/^$/None/')"
fi

# 19. v3.5 冲刺包：买包 → sprint 场（云端轨 cloud=true）→ 音频作答走 ASR 网关 → 一包一场门禁
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"sprint_pack"}')
chk "买冲刺包 ok" "True" "$(echo "$R" | jget ok)"
R=$(curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' -d '{"mode":"drill","type":"sprint","text_only":false}')
chk "sprint 建场 ok" "True" "$(echo "$R" | jget ok)"
S3=$(echo "$R" | jget data.session.id)
chk "sprint cloud 标记（云端处理轨）" "True" "$(echo "$R" | jget data.session.cloud)"
chk "sprint 出题 6 道" "6" "$(echo "$R" | jget data.session.q_total)"
WAV2=$(python3 -c '
import base64,struct,math,json
sr=8000; n=sr
b=b"RIFF"+struct.pack("<I",36+n*2)+b"WAVEfmt "+struct.pack("<IHHIIHH",16,1,1,sr,sr*2,2,16)+b"data"+struct.pack("<I",n*2)
b+=b"".join(struct.pack("<h",int(6000*math.sin(2*math.pi*196*i/sr))) for i in range(n))
print(json.dumps({"audio_b64":base64.b64encode(b).decode()}))')
R=$(echo "$WAV2" | curl -s -X POST $BASE/api/interview/sessions/$S3/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
if [ "$(echo "$R" | jget ok)" = "True" ]; then
  chk "冲刺场音频作答走云 ASR 网关 ok" "True" "True"
elif [ "$(echo "$R" | jget error_code)" = "ASR_FAIL" ]; then
  chk "未配置云 ASR → ASR_FAIL（真失败，不出假转写）" "ASR_FAIL" "$(echo "$R" | jget error_code)"
else
  chk "冲刺场音频作答应 ok 或 ASR_FAIL" "ok/ASR_FAIL" "$(echo "$R" | jget error_code)"
fi
R=$(curl -s -X POST $BASE/api/interview/sessions/$S3/answer -H "$AUTH" -H 'Content-Type: application/json' -d '{"text":"补充说明：口径为两周 AB 实验数据。"}')
chk "冲刺场继续作答 ok" "True" "$(echo "$R" | jget ok)"
R=$(curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' -d '{"mode":"drill","type":"sprint","text_only":true}')
chk "一包一场：第二场 sprint 被拒" "QUOTA_EXCEEDED" "$(echo "$R" | jget error_code)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
