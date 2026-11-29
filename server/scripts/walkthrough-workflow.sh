#!/usr/bin/env bash
# v3.9 工作流编排走查：模型库 CRUD（预置/自部署/引用保护）+ 全局默认与节点绑定 +
# 端侧语音轨道（catalog 投影/出题音频省略/云轨作答端点）+ 提示词同源 + 版本保存与删除。
# 用法: PIVOTPATH_ADMIN_TOKEN=xxx ./scripts/walkthrough-workflow.sh [base_url]
set -u
BASE="${1:-http://127.0.0.1:18080}"
TOKEN="${PIVOTPATH_ADMIN_TOKEN:?需要环境变量 PIVOTPATH_ADMIN_TOKEN}"
AH="Authorization: Bearer $TOKEN"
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
putwf() { curl -s -X PUT "$BASE/api/admin/workflow" -H "$AH" -H 'Content-Type: application/json' -d "$1"; }

echo "── v3.9 工作流编排走查 ──"

# 初始生效版本（清场时恢复）
ACTIVE_ID=$(curl -s "$BASE/api/admin/config/versions?limit=50" -H "$AH" | python3 -c "
import json,sys
vs=json.load(sys.stdin)['data']['versions']
print([v['id'] for v in vs if v['active']][0] if any(v['active'] for v in vs) else '')")

# 1. 模型库预置（12 条：四家 LLM + 智谱 5.3/5.3-Flash 单列 + 语音云端/端侧；mock 条目已除名）
R=$(curl -s "$BASE/api/admin/models" -H "$AH")
N=$(echo "$R" | python3 -c "import json,sys;print(len(json.load(sys.stdin)['data']['models']))")
[ "$N" -ge 12 ] && PASS=$((PASS+1)) && echo "  ✅ 模型库预置条目（$N 条）" || { FAIL=$((FAIL+1)); echo "  ❌ 预置条目不足: $N"; }
chk "模型库无 mock 条目（llm-mock/asr-mock/tts-mock 已除名）" "0" "$(echo "$R" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
print(len([m for m in ms if 'mock' in m['id']]))")"
chk "模型库无 glm-4.6 预置" "0" "$(echo "$R" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
print(len([m for m in ms if 'glm-4' in (m.get('model') or '')]))")"
chk "智谱 GLM-5.3 单列在场" "glm-5.3" "$(echo "$R" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
m=[x for x in ms if x['id']=='zhipu-glm-5-3']
print(m[0]['model'] if m else '缺失')")"
chk "GLM-5.3 价目（8/28/2 元/M）" "8" "$(echo "$R" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
m=[x for x in ms if x['id']=='zhipu-glm-5-3']
print(m[0]['pricing']['in_yuan_per_m'] if m else '')")"
chk "端侧 ASR/TTS 条目在场" "True" "$(echo "$R" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
print(any(x['id']=='asr-client' for x in ms) and any(x['id']=='tts-client' for x in ms))")"
chk "节点目录 17 节点 / 5 泳道" "17|5" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(len(d['catalog']),'|',len(d['lanes']),sep='')")"

# 1b. v3.9.2 节点元数据：阶段/输入/产出/调用点/流向（流程图主视图数据源）
R=$(curl -s "$BASE/api/admin/workflow" -H "$AH")
chk "节点元数据：s11 阶段+输入+调用点+流向" "True" "$(echo "$R" | python3 -c "
import json,sys
c=[x for x in json.load(sys.stdin)['data']['catalog'] if x['id']=='s11'][0]
print(bool(c.get('stage')) and len(c.get('inputs') or [])>0 and 'Service.run' in c.get('calls','') and c.get('next')==['s12'])")"
chk "节点元数据：s22 回环指向 s14（评估→出题循环）" "True" "$(echo "$R" | python3 -c "
import json,sys
c=[x for x in json.load(sys.stdin)['data']['catalog'] if x['id']=='s22'][0]
print(c.get('next')==['s14'])")"
chk "节点元数据：17 节点全部有阶段说明" "True" "$(echo "$R" | python3 -c "
import json,sys
print(all(x.get('stage') for x in json.load(sys.stdin)['data']['catalog']))")"

# 2. 初始：快照现场 → 清空工作流 → 未绑定且无全局默认 → 未配置（v3.9.13 红线：不回退任何默认模型/mock）
WF0=$(curl -s "$BASE/api/admin/workflow" -H "$AH" | python3 -c "import json,sys; print(json.dumps(json.load(sys.stdin)['data'].get('workflow',{}),ensure_ascii=False))")
WF0_S11=$(echo "$WF0" | python3 -c "
import json,sys
wf=json.loads(sys.stdin.read())
n=wf.get('nodes',{}).get('s11',{}).get('model_id','')
d=wf.get('defaults',{}).get('llm','')
print(n or d or '')")
putwf '{"defaults":{},"nodes":{}}' >/dev/null
chk "清空工作流 → s11 未配置（provider 空，硬报错纪律）" "" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | jget data.effective.s11.provider)"

# 3. 全局默认：未绑定节点自动继承（不从零开始）
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash"},"nodes":{}}' >/dev/null
R=$(curl -s "$BASE/api/admin/workflow" -H "$AH")
chk "全局默认生效 s12（from=default）" "default|zhipu|glm-5.3-flash" "$(echo "$R" | python3 -c "
import json,sys
e=json.load(sys.stdin)['data']['effective']['s12']
print(e['from'],'|',e['provider'],'|',e['model'],sep='')")"

# 3b. v3.9.2 固化可逆：固化 → 解除固化 → 回到跟随全局默认（后台「解除固化」按钮的等价链路）
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash"},"nodes":{"s11":{"model_id":"zhipu-glm-5-3-flash"}}}' >/dev/null
chk "固化后 s11 显式绑定（from=node）" "node" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | jget data.effective.s11.from)"
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash"},"nodes":{}}' >/dev/null
chk "解除固化后 s11 回跟全局默认（from=default）" "default" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | jget data.effective.s11.from)"
putwf '{"defaults":{},"nodes":{}}' >/dev/null
chk "全部重置后 → 未配置（不再回退 mock/旧路由）" "legacy|" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | python3 -c "
import json,sys
e=json.load(sys.stdin)['data']['effective']['s11']
print(e['from'],'|',e['provider'],sep='')")"
# 恢复全局默认供后续步骤使用
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash"},"nodes":{}}' >/dev/null

# 4. 节点显式绑定压过全局默认 + 条目价测算
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash"},"nodes":{"s11":{"model_id":"deepseek-chat"}}}' >/dev/null
R=$(curl -s "$BASE/api/admin/workflow" -H "$AH")
chk "显式绑定优先 s11（deepseek）" "node|deepseek|deepseek-chat" "$(echo "$R" | python3 -c "
import json,sys
e=json.load(sys.stdin)['data']['effective']['s11']
print(e['from'],'|',e['provider'],'|',e['model'],sep='')")"
chk "测算走条目价（深挖>0）" "True" "$(echo "$R" | python3 -c "
import json,sys
print(json.load(sys.stdin)['data']['estimate']['deepdig']['per_session_yuan']>0)")"

# 5. 校验红线：类型不匹配 / 未知节点 拒绝
R=$(putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash"},"nodes":{"s11":{"model_id":"tts-client"}}}')
chk "语音条目绑 LLM 节点拒绝" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"
R=$(putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash"},"nodes":{"zzz":{"model_id":"deepseek-chat"}}}')
chk "未知节点拒绝" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"
R=$(putwf '{"defaults":{"tts":"zhipu-glm-5-3"},"nodes":{}}')
chk "全局默认类型不匹配拒绝" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"

# 6. 端侧语音轨道：catalog 投影 + 测算 0 元 + 出题音频省略
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash","asr":"asr-client","tts":"tts-client"},"nodes":{"s11":{"model_id":"deepseek-chat"}}}' >/dev/null
R=$(curl -s "$BASE/api/admin/workflow" -H "$AH")
chk "测算语音轨=端侧 0 元" "0" "$(echo "$R" | python3 -c "
import json,sys
print(json.load(sys.stdin)['data']['estimate']['sprint']['voice_per_session_yuan'])")"
R=$(curl -s "$BASE/api/interview/catalog")
chk "catalog 出题语音轨道=client" "client" "$(echo "$R" | jget data.tts.question_track)"
chk "catalog 作答轨道=client（日常/冲刺）" "client|client" "$(echo "$R" | python3 -c "
import json,sys
a=json.load(sys.stdin)['data']['asr']
print(a['answer_track'],'|',a['answer_track_sprint'],sep='')")"
# 注册账号建场：端侧轨 → 服务端不下发三件套（first.audio 省略）
EMAIL="wf$(date +%s)@test.com"
TOKENS=$(curl -s -X POST "$BASE/api/auth/register" -H 'Content-Type: application/json' -d "{\"email\":\"$EMAIL\",\"password\":\"Passw0rd!x\"}" | jget data.tokens.access_token)
SESS=$(curl -s -X POST "$BASE/api/interview/sessions" -H "Authorization: Bearer $TOKENS" -H 'Content-Type: application/json' -d '{"mode":"drill","type":"mini","text_only":true}')
chk "端侧轨出题省略音频键（App 本地合成）" "None" "$(echo "$SESS" | jget data.first.audio)"
chk "端侧轨题面照常下发" "True" "$(echo "$SESS" | python3 -c "
import json,sys
q=json.load(sys.stdin)['data']['first']
print(bool(q.get('question')))")"
# 云轨作答端点：空提交拒绝（有兜底语义但缺内容不行）
chk "answer-audio 空提交拒绝" "BAD_REQUEST" "$(curl -s -X POST "$BASE/api/interview/sessions/none/answer-audio" -H "Authorization: Bearer $TOKENS" -F 'text=' | jget error_code)"

# 7. 提示词同源（节点内编辑 = 工坊同一份文件）
SLOT=$(curl -s "$BASE/api/admin/prompts/S16" -H "$AH" | jget data)  # 纯槽位 JSON（信封已解）
MARKED=$(echo "$SLOT" | python3 -c "
import json,sys
d=json.load(sys.stdin)
d['sections'][0]['body']=d['sections'][0]['body']+'【工作流走查标记】'
print(json.dumps(d,ensure_ascii=False))")
echo "$MARKED" | curl -s -X PUT "$BASE/api/admin/prompts/S16" -H "$AH" -H 'Content-Type: application/json' --data-binary @- >/dev/null
chk "节点内改提示词 → 同一份数据生效" "True" "$(curl -s "$BASE/api/admin/prompts/S16" -H "$AH" | python3 -c "
import json,sys
print('【工作流走查标记】' in json.load(sys.stdin)['data']['sections'][0]['body'])")"
echo "$SLOT" | curl -s -X PUT "$BASE/api/admin/prompts/S16" -H "$AH" -H 'Content-Type: application/json' --data-binary @- >/dev/null  # 恢复原文（纯槽位）

# 8. 自部署模型生命周期：创建→绑定→引用保护→解绑→删除
# v3.9.11：接入参数随条目 endpoint（key 粒度=模型）；供应商级 provider_config 已废除
curl -s -X POST "$BASE/api/admin/models" -H "$AH" -H 'Content-Type: application/json' -d '{"display_name":"自部署走查模型","kind":"llm","provider":"wfdep","model":"wf-private","endpoint":{"base_url":"http://127.0.0.1:9/v1","api_key_env":"WFDEP_API_KEY"},"params":{"timeout_seconds":60},"pricing":{"in_yuan_per_m":1,"out_yuan_per_m":2}}' >/dev/null
MID=$(curl -s "$BASE/api/admin/models" -H "$AH" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
m=[x for x in ms if x['id']=='wfdep-wf-private']
print(m[0]['id'] if m else '')")
chk "自部署模型可创建（接入点随条目 endpoint）" "wfdep-wf-private" "$MID"
R=$(curl -s -X PUT "$BASE/api/admin/workflow" -H "$AH" -H 'Content-Type: application/json' -d "{\"defaults\":{\"llm\":\"zhipu-glm-5-3-flash\",\"asr\":\"asr-client\",\"tts\":\"tts-client\"},\"nodes\":{\"s12\":{\"model_id\":\"$MID\"}}}")
chk "自部署模型可绑定节点" "True" "$(echo "$R" | jget data.ok)"
chk "自部署生效 s12" "wfdep" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | jget data.effective.s12.provider)"
R=$(curl -s -X DELETE "$BASE/api/admin/models/$MID" -H "$AH")
chk "被引用条目删除拒绝" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash","asr":"asr-client","tts":"tts-client"},"nodes":{}}' >/dev/null
R=$(curl -s -X DELETE "$BASE/api/admin/models/$MID" -H "$AH")
chk "解绑后删除成功" "True" "$(echo "$R" | jget data.ok)"
R=$(curl -s -X DELETE "$BASE/api/admin/models/tts-client" -H "$AH")
chk "系统条目（端侧底座）不可删" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"

# 8.5 v3.9.11 条目级接入（接入点·模型名·Key 都在条目上）+ 连通性试发 probe + 热更
# 纪律：key 粒度=模型（同一供应商多 Key 各条目各配各的）；密钥明文永不回传（key_set 布尔）
chk "模型库回显带 endpoint 节 + 密钥明文永不回传" "True" "$(curl -s "$BASE/api/admin/models" -H "$AH" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
ok=all(('endpoint' in m) for m in ms) and all(not m.get('endpoint',{}).get('api_key') for m in ms)
print(ok)")"
QID=$(curl -s -X POST "$BASE/api/admin/models" -H "$AH" -H 'Content-Type: application/json' -d '{"display_name":"接线走查A（本地拒绝端口）","kind":"llm","provider":"zhipu","model":"qa-a","endpoint":{"base_url":"http://127.0.0.1:9/v1","api_key":"QA_KEY_A"},"pricing":{"in_yuan_per_m":8,"out_yuan_per_m":28}}' | jget data.id)
[ -n "$QID" ] && PASS=$((PASS+1)) && echo "  ✅ 条目级接入建条目并返回 id（${QID}）" || { FAIL=$((FAIL+1)); echo "  ❌ 条目级接入未返回 id"; }
chk "Key 落在条目上（server.json 明文可查，自行保管）" "True" "$(curl -s "$BASE/api/admin/config/server" -H "$AH" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['model_registry']['models']
m=[x for x in ms if x['id']=='$QID']
print(m[0]['endpoint']['api_key']=='QA_KEY_A' if m else False)")"
chk "列表回显只给 key_set 布尔（明文不回传）" "True" "$(curl -s "$BASE/api/admin/models" -H "$AH" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['models']
m=[x for x in ms if x['id']=='$QID']
ep=m[0].get('endpoint',{}) if m else {}
print(ep.get('key_set') is True and not ep.get('api_key'))")"
# 同供应商第二个条目配不同 Key（粒度=模型的关键断言）
QID2=$(curl -s -X POST "$BASE/api/admin/models" -H "$AH" -H 'Content-Type: application/json' -d '{"display_name":"接线走查B","kind":"llm","provider":"zhipu","model":"qa-b","endpoint":{"base_url":"http://127.0.0.1:9/v1","api_key":"QA_KEY_B"},"pricing":{"in_yuan_per_m":8,"out_yuan_per_m":28}}' | jget data.id)
chk "同供应商两条目各配各的 Key（互不串）" "True" "$(curl -s "$BASE/api/admin/config/server" -H "$AH" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['model_registry']['models']
a=[x for x in ms if x['id']=='$QID'];b=[x for x in ms if x['id']=='$QID2']
print(a and b and a[0]['endpoint']['api_key']=='QA_KEY_A' and b[0]['endpoint']['api_key']=='QA_KEY_B')")"
# 连通性试发：hello 直达、永不回退、错误如实呈现（127.0.0.1:9 连接拒绝=确定性的「不通」）
curl -s -X PUT "$BASE/api/admin/workflow" -H "$AH" -H 'Content-Type: application/json' -d "{\"defaults\":{\"llm\":\"$QID\"},\"nodes\":{}}" >/dev/null
R=$(curl -s -X POST "$BASE/api/admin/llm/probe" -H "$AH" -H 'Content-Type: application/json' -d '{"text":"hello"}')
chk "probe 失败如实报错（不静默回退 mock）" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
echo "$R" | grep -q '密钥来源: entry' && PASS=$((PASS+1)) && echo "  ✅ probe 报告密钥来源=entry（走的条目 Key）" || { FAIL=$((FAIL+1)); echo "  ❌ probe 未报告密钥来源"; }
# 热更：编辑条目改 Key+模型名 → 不重启服务，probe 报错里的路由立即反映新模型名
curl -s -X PUT "$BASE/api/admin/models/$QID" -H "$AH" -H 'Content-Type: application/json' -d "{\"id\":\"$QID\",\"display_name\":\"接线走查A（热更后）\",\"kind\":\"llm\",\"provider\":\"zhipu\",\"model\":\"qa-a-hot\",\"endpoint\":{\"api_key\":\"QA_KEY_A2\"},\"pricing\":{\"in_yuan_per_m\":8,\"out_yuan_per_m\":28}}" >/dev/null
R=$(curl -s -X POST "$BASE/api/admin/llm/probe" -H "$AH" -H 'Content-Type: application/json' -d '{"text":"hello","entry_id":"'"$QID"'"}')
echo "$R" | grep -q 'qa-a-hot' && PASS=$((PASS+1)) && echo "  ✅ 热更生效：编辑条目后 probe 立即走新路由（qa-a-hot）" || { FAIL=$((FAIL+1)); echo "  ❌ 热更未生效（probe 报错未见新模型名）: $(echo "$R" | head -c 200)"; }
# 密钥保持语义：编辑时 Key 留空 = 保持已配值（明文不回传，回写不丢）
curl -s -X PUT "$BASE/api/admin/models/$QID" -H "$AH" -H 'Content-Type: application/json' -d "{\"id\":\"$QID\",\"display_name\":\"接线走查A（热更后）\",\"kind\":\"llm\",\"provider\":\"zhipu\",\"model\":\"qa-a-hot\",\"endpoint\":{},\"pricing\":{\"in_yuan_per_m\":8,\"out_yuan_per_m\":28}}" >/dev/null
chk "编辑留空=保持 Key（密钥不回传也不丢）" "True" "$(curl -s "$BASE/api/admin/config/server" -H "$AH" | python3 -c "
import json,sys
ms=json.load(sys.stdin)['data']['model_registry']['models']
m=[x for x in ms if x['id']=='$QID']
print(m[0]['endpoint'].get('api_key')=='QA_KEY_A2' if m else False)")"
# mock 条目已除名：probe 指定 llm-mock 应直接「条目不存在」（绝不悄悄回退）
R=$(curl -s -X POST "$BASE/api/admin/llm/probe" -H "$AH" -H 'Content-Type: application/json' -d '{"text":"hello","entry_id":"llm-mock"}')
chk "mock 条目已除名：probe 指定 llm-mock → 条目不存在" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
# 试发台 UI：hello 直达/条目级 Key 编辑器在场
curl -s "$BASE/admin" > /tmp/wf_admin_page.html
for KW in "连通性试发（hello" "接入 · 密钥（条目级）" "feKey" "一键接入（建条目"; do
  grep -q "$KW" /tmp/wf_admin_page.html && PASS=$((PASS+1)) && echo "  ✅ 后台页含「${KW}」" || { FAIL=$((FAIL+1)); echo "  ❌ 后台页缺「${KW}」"; }
done
# 清场：回默认 + 删走查条目（配置由第 10 节初始快照重激活一并还原）
putwf '{"defaults":{"llm":"zhipu-glm-5-3-flash","asr":"asr-client","tts":"tts-client"},"nodes":{}}' >/dev/null
curl -s -X DELETE "$BASE/api/admin/models/$QID" -H "$AH" >/dev/null
curl -s -X DELETE "$BASE/api/admin/models/$QID2" -H "$AH" >/dev/null
rm -f /tmp/wf_admin_page.html

# 9. 版本：保存为使用版本（测算随快照）→ 删除非启用 → 启用中不可删
curl -s -X POST "$BASE/api/admin/config/versions" -H "$AH" -H 'Content-Type: application/json' -d '{"label":"工作流走查方案A","note":"v3.9 走查"}' >/dev/null
VID=$(curl -s "$BASE/api/admin/config/versions?limit=50" -H "$AH" | python3 -c "
import json,sys
vs=json.load(sys.stdin)['data']['versions']
v=[x for x in vs if x['label']=='工作流走查方案A']
print(v[0]['id'] if v else '')")
[ -n "$VID" ] && PASS=$((PASS+1)) && echo "  ✅ 保存为使用版本（#${VID}）" || { FAIL=$((FAIL+1)); echo "  ❌ 具名版本未生成"; }
chk "版本测算按工作流条目价（深挖>0）" "True" "$(curl -s "$BASE/api/admin/config/versions?limit=50" -H "$AH" | python3 -c "
import json,sys
vs=json.load(sys.stdin)['data']['versions']
v=[x for x in vs if x['label']=='工作流走查方案A'][0]
print(v['estimate']['deepdig']['per_session_yuan']>0)")"
curl -s -X POST "$BASE/api/admin/config/versions" -H "$AH" -H 'Content-Type: application/json' -d '{"label":"工作流走查临时（待删）"}' >/dev/null
curl -s -X POST "$BASE/api/admin/config/versions/$VID/activate" -H "$AH" >/dev/null  # 切回方案A：临时版降为非启用
DELID=$(curl -s "$BASE/api/admin/config/versions?limit=50" -H "$AH" | python3 -c "
import json,sys
vs=json.load(sys.stdin)['data']['versions']
v=[x for x in vs if x['label']=='工作流走查临时（待删）']
print(v[0]['id'] if v else '')")
R=$(curl -s -X DELETE "$BASE/api/admin/config/versions/$DELID" -H "$AH")
chk "非启用版本可删除" "True" "$(echo "$R" | jget data.ok)"
R=$(curl -s -X DELETE "$BASE/api/admin/config/versions/$VID" -H "$AH")
chk "启用中版本删除拒绝" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"

# 10. 清场：回基线配置（初始快照）+ 删走查版本 → 下游走查不受影响
[ -n "$ACTIVE_ID" ] && curl -s -X POST "$BASE/api/admin/config/versions/$ACTIVE_ID/activate" -H "$AH" >/dev/null
curl -s -X DELETE "$BASE/api/admin/config/versions/$VID" -H "$AH" >/dev/null
# 还原走查前的工作流现场（部署环境可能已绑定真实模型——现场即基线）
R=$(echo "$WF0" | curl -s -X PUT $BASE/api/admin/workflow -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "清场：还原走查前工作流现场" "True" "$(echo "$R" | jget data.reloaded)"
if [ -n "$WF0_S11" ]; then
  chk "现场 s11 恢复绑定（${WF0_S11}）" "$WF0_S11" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | python3 -c "
import json,sys
wf=json.load(sys.stdin)['data']['workflow']
print(wf.get('nodes',{}).get('s11',{}).get('model_id','') or wf.get('defaults',{}).get('llm',''))")"
else
  chk "现场 s11 保持未配置（无默认——无降级）" "" "$(curl -s "$BASE/api/admin/workflow" -H "$AH" | jget data.effective.s11.provider)"
fi

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] || exit 1
