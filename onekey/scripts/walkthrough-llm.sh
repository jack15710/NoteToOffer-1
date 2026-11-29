#!/usr/bin/env bash
# M6 LLM 供应商网关走查（v3.5 核心）：能力矩阵 / 路由配置 / 热切换 / mock 缓存模拟记账 / 试发台 / ASR·TTS 试发
# 用法: ./scripts/walkthrough-llm.sh [base_url]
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

echo "── M6 LLM 供应商网关走查（四家国产 + 缓存记账）──"

# 1. 能力矩阵：四家国产 + mock 全注册；火山支持显式缓存
R=$(curl -s "$BASE/api/admin/llm/capabilities" -H "$AH")
chk "能力矩阵含 5 家" "5" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['capabilities']))")"
chk "火山支持显式缓存" "implicit+explicit" "$(echo "$R" | python3 -c "
import json,sys
cs=json.load(sys.stdin)['data']['capabilities']
print(next(c['cache'] for c in cs if c['provider']=='ark'))")"
chk "DeepSeek 隐式缓存" "implicit" "$(echo "$R" | python3 -c "
import json,sys
cs=json.load(sys.stdin)['data']['capabilities']
print(next(c['cache'] for c in cs if c['provider']=='deepseek'))")"

# 2. 供应商配置面（server.json 热更区）：四家 base_url 就位 + 槽位路由 + 缓存策略
R=$(curl -s "$BASE/api/admin/config/server" -H "$AH")
chk "火山方舟 base_url" "https://ark.cn-beijing.volces.com/api/v3" "$(echo "$R" | jget data.model.providers.ark.base_url)"
chk "智谱 base_url" "https://open.bigmodel.cn/api/paas/v4" "$(echo "$R" | jget data.model.providers.zhipu.base_url)"
chk "阿里百炼 base_url" "https://dashscope.aliyuncs.com/compatible-mode/v1" "$(echo "$R" | jget data.model.providers.dashscope.base_url)"
chk "DeepSeek base_url" "https://api.deepseek.com/v1" "$(echo "$R" | jget data.model.providers.deepseek.base_url)"
chk "缓存模式 auto" "auto" "$(echo "$R" | jget data.model.cache.mode)"
# v3.9.13 红线现实：旧路由链（supplier/routes）已除名——模型唯一来源=模型库条目+工作流绑定
chk "旧路由链已除名（model.supplier 不在场）" "None" "$(echo "$R" | jget data.model.supplier)"
chk "模型库含 zhipu-glm-5-3（随包真实条目）" "True" "$(echo "$R" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['model_registry']['models']
print(any(m['id']=='zhipu-glm-5-3' for m in ms))")"
chk "全局默认已设（workflow.defaults.llm）" "True" "$(echo "$R" | python3 -c "
import json,sys
w=json.load(sys.stdin)['data'].get('workflow') or {}
print(bool((w.get('defaults') or {}).get('llm')))")"

# 3. 提示词缓存分节纪律：S22 前缀/尾部标记齐备
R=$(curl -s "$BASE/api/admin/prompts/S22" -H "$AH")
chk "S22 分节缓存标记 prefix（候选人档案段）" "True" "$(echo "$R" | python3 -c "
import json,sys
secs=json.load(sys.stdin)['data']['sections']
print(any(str(s.get('cache','')).startswith('prefix') for s in secs))")"
chk "S22 含 resume_snapshot 变量" "True" "$(echo "$R" | python3 -c "
import json,sys
secs=json.load(sys.stdin)['data']['sections']
print(any('resume_snapshot' in (s.get('body') or '') for s in secs))")"

# 4. 自包含验证：同一场两轮评估 → 第二轮缓存命中记账（零密钥可断言缓存链路）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' -d "{\"email\":\"llm$TS@t.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"
curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}' > /dev/null
R=$(curl -s -X POST $BASE/api/interview/sessions -H "$AUTH" -H 'Content-Type: application/json' -d '{"mode":"drill","type":"standard","text_only":true}')
SID=$(echo "$R" | jget data.session.id)
[ -n "$SID" ] && chk "建 standard 场（缓存验证载体）" "yes" "yes" || chk "建 standard 场" "yes" "NO"
for i in $(seq 1 8); do
  BODY=$(python3 -c "import json; print(json.dumps({'text':('第%d题回答：支付网关重构把掉单率从千分之三压到万分之五，AB 实验两周，样本每周 20 万，转化率提升 12%%。' % $i)},ensure_ascii=False))")
  OUT=$(echo "$BODY" | curl -s -X POST $BASE/api/interview/sessions/$SID/answer -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
  NEXT=$(echo "$OUT" | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['data'].get('next') if d.get('ok') else 'ERR')")
  if [ "$NEXT" = "report" ] || [ "$NEXT" = "ERR" ]; then break; fi
done
R=$(curl -s "$BASE/api/admin/ops/llm?days=1" -H "$AH")
CACHED=$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(sum(r['cached_tokens'] for r in d['by_slot'] if r['slot']=='S22'))")
[ "$CACHED" -gt 0 ] && chk "同场第二轮评估缓存命中（cached_tokens=${CACHED}）" "yes" "yes" || chk "缓存命中记账" "yes" "NO(=$CACHED)"

# 5. v3.9.13 红线：热切全局默认 → 无密钥条目（ark 出厂条目未配 Key）→ 试发必须明确报错 → 切回
R=$(curl -s -X PUT $BASE/api/admin/workflow -H "$AH" -H 'Content-Type: application/json' -d '{"defaults":{"llm":"ark-doubao-seed-1-6"},"nodes":{}}')
chk "热切全局默认=ark 条目生效" "True" "$(echo "$R" | jget ok)"
R=$(curl -s -X POST $BASE/api/admin/llm/test -H "$AH" -H 'Content-Type: application/json' -d '{"slot":"S22","vars":{"qa_pairs":"问：x","batch_size":"1","persona_directive":"温和","direction":"后端","resume_snapshot":"r","jd_snapshot":"j"}}')
chk "ark 无密钥时试发明确报错（不静默回退）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)
print(d.get('ok') is not True and bool(d.get('message') or d.get('error_code')))")"
R=$(curl -s -X PUT $BASE/api/admin/workflow -H "$AH" -H 'Content-Type: application/json' -d '{"defaults":{"llm":"check-fake"},"nodes":{}}')
chk "热切回自检假网关默认" "True" "$(echo "$R" | jget ok)"
# 6. 试发台：S22 mock 试发返回结构化评估（走完整装配→路由→记账链路）
R=$(curl -s -X POST $BASE/api/admin/llm/test -H "$AH" -H 'Content-Type: application/json' -d '{"slot":"S22","vars":{"qa_pairs":"[1] qid=q1\n问：讲讲重构\n答：掉单率从千分之三到万分之五\n","batch_size":"1","persona_directive":"温和引导","scene_eval_tip":"","direction":"后端","resume_snapshot":"张三 5年后端","jd_snapshot":"资深后端"}}')
chk "S22 槽位试发有 items（完整装配→路由→记账链路）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']['output']
print(len(d.get('items',[]))>0)")"

# 7. ASR 试发：v4.0 未配置云端 ASR → 红线明确报错（不回退；端侧/真实接入后才有轨）
WAV=$(python3 -c "
import base64,struct,math
sr=8000; n=sr
b=b'RIFF'+struct.pack('<I',36+n*2)+b'WAVEfmt '+struct.pack('<IHHIIHH',16,1,1,sr,sr*2,2,16)+b'data'+struct.pack('<I',n*2)
b+=b''.join(struct.pack('<h',int(6000*math.sin(2*math.pi*196*i/sr))) for i in range(n))
print(base64.b64encode(b).decode())")
R=$(curl -s -X POST $BASE/api/admin/asr/test -H "$AH" -H 'Content-Type: application/json' -d "{\"audio_b64\":\"$WAV\",\"mime\":\"audio/wav\"}")
chk "ASR 未配置即明确报错（v3.9.13 红线：不回退）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)
print(d.get('ok') is not True and bool(d.get('message') or d.get('error_code')))")"

# 8. TTS 试发：未配置云端 TTS → 红线报错（端侧合成在 App 内，服务器零成本）
R=$(curl -s -X POST $BASE/api/admin/tts/test -H "$AH" -H 'Content-Type: application/json' -d '{"text":"你好，请开始自我介绍。"}')
chk "TTS 未配置即明确报错（v3.9.13 红线：不回退）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)
print(d.get('ok') is not True and bool(d.get('message') or d.get('error_code')))")"

# 9. 语音账本：红线拒绝不记账（asr/tts 均为 0——mock 轨已随 v3.9.13 退役）
R=$(curl -s "$BASE/api/admin/ops/voice?days=1" -H "$AH")
ASRN=$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']['asr']
print(sum(a['calls'] for a in d))")
TTSN=$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']['tts']
print(sum(t['calls'] for t in d))")
chk "asr_calls 账本=1（红线拒绝的失败尝试也入账——可观测≠可用）" "1" "$ASRN"
chk "tts_calls 账本为 0（端侧轨零服务器成本）" "0" "$TTSN"
echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
