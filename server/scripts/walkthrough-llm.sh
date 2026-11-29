#!/usr/bin/env bash
# M6 LLM 供应商网关走查（v3.9.13 生产纪律版）：无 mock / 无降级 / 未配置即报错 / 购买解锁 mock 保留
# 断言四条红线：
#   ① 旧路由链（supplier / names / routes / default_route / simulate_on_mock / glm-4.6 预置）全部不复存在；
#   ② 未配置节点（无绑定、无全局默认）调用 → 硬报错（绝不静默走 mock）；
#   ③ 绑定真实条目但密钥缺失 → 真实报错（错误信息含接入点/密钥线索，绝不回退）；
#   ④ 购买解锁 mock 保留：payment_mock=true 可下单落账，置 false 返回 409 PAYMENT_DISABLED。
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

echo "── M6 LLM 供应商网关走查（v3.9.13：四家国产 + 无 mock 降级红线 + 购买解锁 mock 保留）──"

# 1. 能力矩阵：四家国产，无 mock 注册
R=$(curl -s "$BASE/api/admin/llm/capabilities" -H "$AH")
chk "能力矩阵含 4 家（mock 已除名）" "4" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['capabilities']))")"
chk "矩阵无 mock 供应商" "False" "$(echo "$R" | python3 -c "
import json,sys
cs=json.load(sys.stdin)['data']['capabilities']
print(any(c['provider']=='mock' for c in cs))")"
chk "火山支持显式缓存" "implicit+explicit" "$(echo "$R" | python3 -c "
import json,sys
cs=json.load(sys.stdin)['data']['capabilities']
print(next(c['cache'] for c in cs if c['provider']=='ark'))")"
chk "DeepSeek 隐式缓存" "implicit" "$(echo "$R" | python3 -c "
import json,sys
cs=json.load(sys.stdin)['data']['capabilities']
print(next(c['cache'] for c in cs if c['provider']=='deepseek'))")"

# 2. 配置面（server.json 热更区）：四家 base_url 就位；旧路由链字段全部消失
R=$(curl -s "$BASE/api/admin/config/server" -H "$AH")
chk "火山方舟 base_url" "https://ark.cn-beijing.volces.com/api/v3" "$(echo "$R" | jget data.model.providers.ark.base_url)"
chk "智谱 base_url" "https://open.bigmodel.cn/api/paas/v4" "$(echo "$R" | jget data.model.providers.zhipu.base_url)"
chk "阿里百炼 base_url" "https://dashscope.aliyuncs.com/compatible-mode/v1" "$(echo "$R" | jget data.model.providers.dashscope.base_url)"
chk "DeepSeek base_url" "https://api.deepseek.com/v1" "$(echo "$R" | jget data.model.providers.deepseek.base_url)"
chk "缓存模式 auto" "auto" "$(echo "$R" | jget data.model.cache.mode)"
chk "mock 缓存模拟字段已移除" "None" "$(echo "$R" | jget data.model.cache.simulate_on_mock)"
chk "全局 supplier 开关已移除" "None" "$(echo "$R" | jget data.model.supplier)"
chk "槽位路由表已移除" "None" "$(echo "$R" | jget data.model.routes)"
chk "缺省路由已移除" "None" "$(echo "$R" | jget data.model.default_route)"
chk "glm-4.6 名字表已移除" "None" "$(echo "$R" | jget data.model.names)"

# 3. 模型库：mock / glm-4.6 预置条目已除名
R=$(curl -s "$BASE/api/admin/config/server" -H "$AH")
chk "模型库无 llm-mock/asr-mock/tts-mock/glm-4-6 条目" "0" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
reg=d.get('model_registry', d.get('registry', {}))
drop={'llm-mock','asr-mock','tts-mock','zhipu-glm-4-6'}
print(len([m for m in reg.get('models',[]) if m.get('id') in drop]))")"

# 4. 提示词缓存分节纪律：S22 前缀/尾部标记齐备（缓存结构不随 mock 移除受影响）
R=$(curl -s "$BASE/api/admin/prompts/S22" -H "$AH")
chk "S22 v2 分节缓存标记 prefix" "prefix" "$(echo "$R" | jget data.sections.0.cache)"
chk "S22 上下文快照段进前缀（简历+JD 大头）" "prefix" "$(echo "$R" | jget data.sections.1.cache)"
chk "S22 qa_pairs 段进尾部" "tail" "$(echo "$R" | jget data.sections.2.cache)"

# 5. 红线①：未配置节点（清空工作流）→ 槽位试发必须硬报错，绝不静默走 mock
WF0=$(curl -s "$BASE/api/admin/workflow" -H "$AH" | python3 -c "import json,sys; print(json.dumps(json.load(sys.stdin)['data'].get('workflow',{}),ensure_ascii=False))")
R=$(echo '{"defaults":{},"nodes":{}}' | curl -s -X PUT $BASE/api/admin/workflow -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "清空工作流（还原现场在步骤⑦）" "True" "$(echo "$R" | jget data.reloaded)"
R=$(curl -s -X POST $BASE/api/admin/llm/test -H "$AH" -H 'Content-Type: application/json' -d '{"slot":"S22","vars":{"qa_pairs":"[1] qid=q1\n问：讲讲重构\n答：掉单率千分之三到万分之五\n","batch_size":"1","persona_directive":"温和","direction":"后端","resume_snapshot":"r","jd_snapshot":"j"}}')
ERR=$(echo "$R" | jget message)
if [ -n "$ERR" ]; then chk "S22 未配置 → 硬报错（${ERR:0:42}…）" "yes" "yes"; else chk "S22 未配置应报错" "yes" "NO（被静默降级了！）"; fi
case "$ERR" in *未配置*) chk "报错指路「未配置」（无默认模型兜底）" "yes" "yes";; *) chk "报错应含「未配置」" "yes" "NO($ERR)";; esac

# 6. 红线②：绑定真实条目（deepseek-chat，环境无 DEEPSEEK_API_KEY）→ 真实报错，绝不回退
R=$(echo '{"defaults":{},"nodes":{"s22":{"model_id":"deepseek-chat"}}}' | curl -s -X PUT $BASE/api/admin/workflow -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "s22 绑定 deepseek-chat" "True" "$(echo "$R" | jget data.reloaded)"
R=$(curl -s -X POST $BASE/api/admin/llm/test -H "$AH" -H 'Content-Type: application/json' -d '{"slot":"S22","vars":{"qa_pairs":"[1] qid=q1\n问：讲讲重构\n答：掉单率千分之三到万分之五\n","batch_size":"1","persona_directive":"温和","direction":"后端","resume_snapshot":"r","jd_snapshot":"j"}}')
ERR=$(echo "$R" | jget message)
if [ -n "$ERR" ]; then chk "绑真实条目无密钥 → 真实报错（${ERR:0:42}…）" "yes" "yes"; else chk "无密钥应真实报错" "yes" "NO（可能被静默降级了！）"; fi
case "$ERR" in *mock*|*Mock*|*MOCK*) chk "报错不得回退 mock" "no" "YES（仍然回退了！）";; *) chk "报错不含 mock（失败就是失败）" "yes" "yes";; esac

# 6b. 连通性试发：无全局默认条目 → 报错指路（probe 永不回退）
R=$(curl -s -X POST $BASE/api/admin/llm/probe -H "$AH" -H 'Content-Type: application/json' -d '{"text":"hello"}')
ERR=$(echo "$R" | jget message)
if [ -n "$ERR" ]; then chk "probe 无默认条目 → 报错（${ERR:0:36}…）" "yes" "yes"; else chk "probe 无默认应报错" "yes" "NO"; fi

# 7. 还原工作流现场
R=$(echo "$WF0" | curl -s -X PUT $BASE/api/admin/workflow -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "还原工作流现场" "True" "$(echo "$R" | jget data.reloaded)"

# 8. 红线③：ASR 试发（未绑定云端）→ 真实报错，不出假转写
WAV=$(python3 -c "
import base64,struct,math
sr=8000; n=sr
b=b'RIFF'+struct.pack('<I',36+n*2)+b'WAVEfmt '+struct.pack('<IHHIIHH',16,1,1,sr,sr*2,2,16)+b'data'+struct.pack('<I',n*2)
b+=b''.join(struct.pack('<h',int(6000*math.sin(2*math.pi*196*i/sr))) for i in range(n))
print(base64.b64encode(b).decode())")
R=$(curl -s -X POST $BASE/api/admin/asr/test -H "$AH" -H 'Content-Type: application/json' -d "{\"audio_b64\":\"$WAV\",\"mime\":\"audio/wav\"}")
ERR=$(echo "$R" | jget message)
if [ -n "$ERR" ]; then chk "ASR 未配置云供应商 → 真实报错（不出假转写）" "yes" "yes"; else chk "ASR 未配置应报错" "yes" "NO(=$(echo "$R" | jget data.text | head -c 20))"; fi

# 9. 红线③：TTS 试发（未绑定云端）→ 真实报错，不出假波形
R=$(curl -s -X POST $BASE/api/admin/tts/test -H "$AH" -H 'Content-Type: application/json' -d '{"text":"你好，请开始自我介绍。"}')
ERR=$(echo "$R" | jget message)
if [ -n "$ERR" ]; then chk "TTS 未配置云供应商 → 真实报错（不出假波形）" "yes" "yes"; else chk "TTS 未配置应报错" "yes" "NO"; fi

# 10. 红线④：购买解锁 mock 保留（payment_mock 开关联动）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' -d "{\"email\":\"llm$TS@t.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"
CFG0=$(curl -s "$BASE/api/admin/config/server" -H "$AH" | python3 -c "import json,sys; print(json.dumps(json.load(sys.stdin)['data'],ensure_ascii=False))")
# 10a. 关闸：payment_mock=false → 409 PAYMENT_DISABLED
CFG_OFF=$(echo "$CFG0" | python3 -c "import json,sys; d=json.loads(sys.stdin.read()); d['flags']['payment_mock']=False; print(json.dumps(d,ensure_ascii=False))")
R=$(echo "$CFG_OFF" | curl -s -X PUT $BASE/api/admin/config/server -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "热更 payment_mock=false" "True" "$(echo "$R" | jget data.reloaded)"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "关闸购买 → 409 PAYMENT_DISABLED" "PAYMENT_DISABLED" "$(echo "$R" | jget error_code)"
# 10b. 开闸：payment_mock=true → 下单落账（founding 锁价动线）
CFG_ON=$(echo "$CFG0" | python3 -c "import json,sys; d=json.loads(sys.stdin.read()); d['flags']['payment_mock']=True; print(json.dumps(d,ensure_ascii=False))")
R=$(echo "$CFG_ON" | curl -s -X PUT $BASE/api/admin/config/server -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "热更 payment_mock=true" "True" "$(echo "$R" | jget data.reloaded)"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "开闸购买落账（购买解锁 mock 保留）" "True" "$(echo "$R" | jget ok)"
chk "founding 新玩家锁价标记" "True" "$(echo "$R" | jget data.founding)"
R=$(curl -s "$BASE/api/paywall/entitlements" -H "$AUTH")
chk "权益快照 tier=pro（解锁生效）" "pro" "$(echo "$R" | jget data.tier)"
# 10c. 幂等：one_off 重复购买 → already_owned
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"campaign"}')
chk "作战包 one_off 落账" "True" "$(echo "$R" | jget ok)"
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"campaign"}')
chk "one_off 幂等（already_owned）" "True" "$(echo "$R" | jget data.already_owned)"
# 10d. 锚点价不可购买
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"anchor_pro_quarterly"}')
chk "锚点价不可购买（SKU_UNKNOWN）" "SKU_UNKNOWN" "$(echo "$R" | jget error_code)"

# 11. 账本口径：失败也记账（ok=0 红条），绝不伪装成功
R=$(curl -s "$BASE/api/admin/llm/errors?days=1" -H "$AH")
FAILS=$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(sum(e.get('fails',0) for e in d.get('errors',[])))")
[ "$FAILS" -ge 1 ] && chk "llm_calls 失败红条记账 ≥1（失败可见，不伪装）" "yes" "yes" || chk "llm_calls 失败红条" "yes" "NO"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
