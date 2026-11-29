#!/usr/bin/env bash
# M1-C admin 配置热更走查（鉴权/读配置/原子写/热更生效/两区红线/坏JSON回滚/槽位/审计）
# 用法: PIVOTPATH_ADMIN_TOKEN=xxx ./scripts/walkthrough-admin.sh [base_url]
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

echo "── M1-C admin 配置热更走查 ──"

# 1. 鉴权：无 token 401
R=$(curl -s $BASE/api/admin/config/server)
chk "无 token 拒绝" "ADMIN_DENIED" "$(echo "$R" | jget error_code)"
R=$(curl -s $BASE/api/admin/config/server -H "Authorization: Bearer wrong-token")
chk "错 token 拒绝" "ADMIN_DENIED" "$(echo "$R" | jget error_code)"

# 2. 读驻留区
R=$(curl -s $BASE/api/admin/config/server -H "$AH")
chk "读 server.json schema" "server_v3" "$(echo "$R" | jget data.schema_version)"
R=$(curl -s $BASE/api/admin/config/public -H "$AH")
chk "读 public.json schema" "public_v3" "$(echo "$R" | jget data.schema_version)"

# 3. 写 public.json（合法：改 tagline）→ 热更生效 + ETag 变
OLD_ET=$(curl -sI $BASE/api/config/public | grep -i etag | tr -d '\r' | cut -d' ' -f2)
PUB=$(curl -s $BASE/api/admin/config/public -H "$AH" | python3 -c "import json,sys; print(json.dumps(json.load(sys.stdin)['data'],ensure_ascii=False))" | python3 -c "
import json,sys
d=json.loads(sys.stdin.read())
d['copy']['tagline']='一次深挖，日常长跑（admin热更）'
print(json.dumps(d,ensure_ascii=False))")
R=$(echo "$PUB" | curl -s -X PUT $BASE/api/admin/config/public -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "PUT public ok" "True" "$(echo "$R" | jget ok)"
NEW_ET=$(curl -sI $BASE/api/config/public | grep -i etag | tr -d '\r' | cut -d' ' -f2)
[ "$OLD_ET" != "$NEW_ET" ] && chk "客户端配置 ETag 已变（热更生效）" "yes" "yes" || chk "客户端配置 ETag 已变（热更生效）" "yes" "NO"
TAG=$(curl -s $BASE/api/config/public | jget copy.tagline)
chk "客户端拉到新 tagline" "一次深挖，日常长跑（admin热更）" "$TAG"

# 4. 两区制红线：public 塞驻留区键 → 拒绝
R=$(echo "$PUB" | python3 -c "
import json,sys
d=json.loads(sys.stdin.read()); d['quotas']={'x':1}
print(json.dumps(d,ensure_ascii=False))" | curl -s -X PUT $BASE/api/admin/config/public -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "下发区红线拒绝 quotas 键" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"

# 5. 坏 JSON 写 server.json → 预检拒绝 + 服务不受影响
R=$(echo '{broken json' | curl -s -X PUT $BASE/api/admin/config/server -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "坏 JSON 预检拒绝" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"
R=$(curl -s $BASE/api/health)
chk "服务仍健康" "True" "$(echo "$R" | jget data.ok)"

# 6. 合法改 server.json（免费深挖次数 3→2）→ 热更生效
SRV=$(curl -s $BASE/api/admin/config/server -H "$AH" | python3 -c "import json,sys; print(json.dumps(json.load(sys.stdin)['data'],ensure_ascii=False))" | python3 -c "
import json,sys
d=json.loads(sys.stdin.read()); d['deepdig']['free_monthly']=2
print(json.dumps(d,ensure_ascii=False))")
R=$(echo "$SRV" | curl -s -X PUT $BASE/api/admin/config/server -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "PUT server ok" "True" "$(echo "$R" | jget ok)"
chk "保存即形成配置记录(version_id)" "True" "$(echo "$R" | python3 -c "
import json,sys
print(json.load(sys.stdin)['data']['version_id']>=1)")"

# 6.5 配置版本中心（v3.5.1）：选定方案即成记录 / 每场成本测算 / 一键启用历史版本
# 6.5a 版本列表：基线(首启自动) + 第 6 步保存的自动存档 ≥2 条，且每条带每场成本测算
R=$(curl -s "$BASE/api/admin/config/versions?limit=50" -H "$AH")
chk "版本列表≥2（基线+保存存档）" "True" "$(echo "$R" | python3 -c "
import json,sys
print(len(json.load(sys.stdin)['data']['versions'])>=2)")"
chk "每版本带每场成本测算（口径透明）" "True" "$(echo "$R" | python3 -c "
import json,sys
v=json.load(sys.stdin)['data']['versions'][0]
est=v.get('estimate') or {}
print(len(est.get('interview',{}).get('calls',[]))>=2 and 'deepdig' in est and 'sprint' in est)")"
# 6.5b 具名快照成"方案"（需求：选定方案后在下面形成一条配置记录）
R=$(curl -s -X POST "$BASE/api/admin/config/versions" -H "$AH" -H 'Content-Type: application/json' -d '{"label":"冲量方案（走查）","note":"admin 走查具名快照"}')
chk "具名快照成方案记录" "True" "$(echo "$R" | jget ok)"
chk "具名方案带 label 回显" "冲量方案（走查）" "$(echo "$R" | jget data.label)"
# 6.5c 一键启用历史版本（基线 v1）：配置整体回到快照时刻（free_monthly 回 3）
R=$(curl -s -X POST "$BASE/api/admin/config/versions/1/activate" -H "$AH")
chk "一键启用历史版本 v1" "True" "$(echo "$R" | jget ok)"
chk "激活即热重载(reloaded)" "True" "$(echo "$R" | jget data.reloaded)"
FM=$(curl -s "$BASE/api/admin/config/server" -H "$AH" | jget data.deepdig.free_monthly)
chk "启用历史版本配置生效(free_monthly 回基线 3)" "3" "$FM"
R=$(curl -s "$BASE/api/admin/config/versions?limit=50" -H "$AH")
chk "active 锚点转移到被启用版本" "True" "$(echo "$R" | python3 -c "
import json,sys
vs=json.load(sys.stdin)['data']['versions']
print(sum(1 for v in vs if v['active'])==1 and any(v['id']==1 and v['active'] for v in vs))")"
# 6.5d 每场成本：实测端点（按版本×业务聚合，版本锚点来自记账）+ 测算器（选定即可比价）
R=$(curl -s "$BASE/api/admin/ops/cost" -H "$AH")
chk "实测每场成本端点带版本锚点" "True" "$(echo "$R" | python3 -c "
import json,sys
print(json.load(sys.stdin)['data']['active_version']>=1)")"
R=$(curl -s -X POST "$BASE/api/admin/llm/cost-estimate" -H "$AH" -H 'Content-Type: application/json' -d '{}')
chk "测算器：面试每场成本（槽位明细）" "True" "$(echo "$R" | python3 -c "
import json,sys
iv=json.load(sys.stdin)['data']['interview']
print(len(iv['calls'])>=2 and 'per_session_yuan' in iv and
      any(c['slot']=='S14' for c in iv['calls']) and any(c['slot']=='S22' for c in iv['calls']))")"
chk "测算器：深挖/冲刺包双口径" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print('deepdig' in d and 'sprint' in d and 'voice_per_session_yuan' in d['sprint'])")"

# 7. 缺 model 节的 server.json → 拒绝
R=$(echo "$SRV" | python3 -c "
import json,sys
d=json.loads(sys.stdin.read()); del d['model']
print(json.dumps(d,ensure_ascii=False))" | curl -s -X PUT $BASE/api/admin/config/server -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "缺 model 节拒绝" "CONFIG_INVALID" "$(echo "$R" | jget error_code)"

# 8. 槽位：列表/读/写
R=$(curl -s $BASE/api/admin/prompts -H "$AH")
chk "槽位列表含 S11" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)
print(any(s['slot_id']=='S11' for s in d['data']['slots']))")"
R=$(curl -s $BASE/api/admin/prompts/S11 -H "$AH")
chk "读 S11 槽位" "S11" "$(echo "$R" | jget data.slot_id)"
S12_BEFORE=$(curl -s $BASE/api/admin/prompts/S12 -H "$AH" | jget data.version)
S11=$(echo "$R" | python3 -c "import json,sys; d=json.load(sys.stdin)['data']; d['version']=d['version']+1; print(json.dumps(d,ensure_ascii=False))")
R=$(echo "$S11" | curl -s -X PUT $BASE/api/admin/prompts/S11 -H "$AH" -H 'Content-Type: application/json' --data-binary @-)
chk "PUT S11 ok" "True" "$(echo "$R" | jget ok)"
R=$(curl -s $BASE/api/admin/prompts/S12 -H "$AH")
chk "S12 未被误写（版本前后一致）" "$S12_BEFORE" "$(echo "$R" | jget data.version)"
R=$(curl -s $BASE/api/admin/prompts/S99 -H "$AH")
chk "不存在槽位 404" "NOT_FOUND" "$(echo "$R" | jget error_code)"

# 9. 审计：应有 config_write / slot_write 记录
R=$(curl -s "$BASE/api/admin/audit" -H "$AH")
ACTS=$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)
acts=[e['action'] for e in d['data']['entries']]
print('config_write' in acts and 'slot_write' in acts)")
chk "审计含 config_write + slot_write" "True" "$ACTS"

# 9.5 v3.5.2 数据链路检测与定位：试发一次带归因的调用 → 动线/图谱/预览/错误红条四端点
# 9.5a 试发台发起（biz=admin 归因 → llm 层自动开动线；未配置模型 → 真实报错也开动线）
R=$(curl -s -X POST $BASE/api/admin/llm/test -H "$AH" -H 'Content-Type: application/json' -d '{"slot":"S22","vars":{"qa_pairs":"问：x","batch_size":"1","persona_directive":"温和","direction":"后端","resume_snapshot":"r","jd_snapshot":"j"}}')
TEST_OK=$(echo "$R" | jget ok)
if [ "$TEST_OK" = "True" ]; then
  chk "试发台 S22 ok（已配置真实模型）" "True" "True"
else
  chk "未配置模型 → 试发台真报错（不静默降级）" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
  case "$(echo "$R" | jget message)" in *未配置*) chk "报错指路「未配置」红线" "yes" "yes";; *) chk "报错应含「未配置」" "yes" "NO";; esac
fi
# 9.5b 动线列表：有 admin 动线且带步骤数
R=$(curl -s "$BASE/api/admin/traces?limit=10" -H "$AH")
TRID=$(echo "$R" | python3 -c "
import json,sys
ts=json.load(sys.stdin)['data']['traces']
t=[x for x in ts if x['kind']=='admin']
print(t[0]['id'] if t else '')")
chk "动线列表含 admin 动线" "True" "$([ -n "$TRID" ] && echo True || echo False)"
chk "动线带步骤计数（≥2；llm_call 需已配置模型）" "True" "$(echo "$R" | python3 -c "
import json,sys
ts=json.load(sys.stdin)['data']['traces']
print(any(x['steps']>=2 for x in ts))")"
# 9.5c 动线详情：步骤树含 code_ref（file:line 链路定位锚点）与 http 传输子步骤
R=$(curl -s "$BASE/api/admin/traces/$TRID" -H "$AH")
chk "动线详情步骤树含 code_ref" "True" "$(echo "$R" | python3 -c "
import json,sys
tr=json.load(sys.stdin)['data']
def walk(sts):
    for s in sts:
        if not s.get('code_ref'): return False
        if not walk(s.get('children') or []): return False
    return True
print(walk(tr.get('steps') or []))")"
chk "动线含 entry/route 核心步骤（llm_call 需已配置模型）" "True" "$(echo "$R" | python3 -c "
import json,sys
tr=json.load(sys.stdin)['data']
ids=set()
def walk(sts):
    for s in sts:
        ids.add(s['id']); walk(s.get('children') or [])
walk(tr.get('steps') or [])
print({'entry','route'}<=ids)")"
if [ "$TEST_OK" = "True" ]; then
  chk "动线含 assemble/llm_call 全链步骤" "True" "$(echo "$R" | python3 -c "
import json,sys
tr=json.load(sys.stdin)['data']
ids=set()
def walk(sts):
    for s in sts:
        ids.add(s['id']); walk(s.get('children') or [])
walk(tr.get('steps') or [])
print({'assemble','llm_call'}<=ids)")"
fi
chk "动线 entry 步骤带 caller（哪行调大模型）" "True" "$(echo "$R" | python3 -c "
import json,sys
tr=json.load(sys.stdin)['data']
e=[s for s in tr['steps'] if s['id']=='entry'][0]
print('.go:' in (e.get('meta') or {}).get('caller',''))")"
# 9.5d 链路图谱：静态结构 + S22 实测调用点（caller 含 .go:）
R=$(curl -s "$BASE/api/admin/pipeline" -H "$AH")
chk "图谱含全部业务阶段（≥7）" "True" "$(echo "$R" | python3 -c "
import json,sys
print(len(json.load(sys.stdin)['data']['pipeline'])>=7)")"
chk "图谱 S22 带实测调用点（runtime.Caller）" "True" "$(echo "$R" | python3 -c "
import json,sys
pl=json.load(sys.stdin)['data']['pipeline']
s22=[p for p in pl if p['slot']=='S22'][0]
lcs=s22.get('live_callers') or []
print(len(lcs)>=1 and '.go:' in lcs[0].get('caller',''))")"
# 9.5e 提示词 L3 拼装预览：前缀/尾部两段式 + cache 分节 + 示例变量注入
R=$(curl -s "$BASE/api/admin/prompts/S22/preview" -H "$AH")
chk "L3 预览前缀非空（缓存命中区）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(len(d['prefix'])>0 and len(d['tail'])>0)")"
chk "L3 预览分节标记（prefix/tail）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
zs=[s['cache'] for s in d['sections']]
print(any(str(z).startswith('prefix') for z in zs) and any(str(z).startswith('tail') for z in zs))")"
chk "L3 预览变量注入示例值" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(len(d['sample_vars'])>0)")"
# 9.5f 错误红条端点（结构就绪；无失败=0 也算通过）
R=$(curl -s "$BASE/api/admin/llm/errors?days=14" -H "$AH")
chk "LLM 错误聚合端点（红条数据源）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print('total_fails' in d and 'errors' in d)")"

# 10. 还原配置（把 tagline/free_monthly/S11 version 改回去）
echo "$PUB" | python3 -c "
import json,sys
d=json.loads(sys.stdin.read()); d['copy']['tagline']='一次深挖，日常长跑'
print(json.dumps(d,ensure_ascii=False))" | curl -s -X PUT $BASE/api/admin/config/public -H "$AH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
echo "$SRV" | python3 -c "
import json,sys
d=json.loads(sys.stdin.read()); d['deepdig']['free_monthly']=3
print(json.dumps(d,ensure_ascii=False))" | curl -s -X PUT $BASE/api/admin/config/server -H "$AH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
echo "$S11" | python3 -c "
import json,sys
d=json.loads(sys.stdin.read()); d['version']=1
print(json.dumps(d,ensure_ascii=False))" | curl -s -X PUT $BASE/api/admin/prompts/S11 -H "$AH" -H 'Content-Type: application/json' --data-binary @- > /dev/null
TAG=$(curl -s $BASE/api/config/public | jget copy.tagline)
chk "还原 tagline" "一次深挖，日常长跑" "$TAG"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
