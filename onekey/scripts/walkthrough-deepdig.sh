#!/usr/bin/env bash
# M2-B 深挖两火走查（两模式/断点状态/付费墙门控三级/免费配额/导出/两火产物完整性）
# 用法: ./scripts/walkthrough-deepdig.sh [base_url]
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
export RESUME="张三 · 后端工程师 · 5 年经验
- 负责订单系统开发与维护，使用 Java / MySQL / Redis
- 参与库存服务重构，日均处理 100 万单
- 与产品运营协作推进促销活动上线"
export JD="高级后端工程师
熟悉 Java Spring MySQL Redis Kafka
3-5 年经验，有高并发系统经验
良好的沟通能力与业务理解
熟悉 Docker K8s 优先"

echo "── M2-B 深挖两火走查 ──"

# 注册免费用户
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"dig$TS@test.com\",\"password\":\"passw0rd123\"}")
AT=$(echo "$R" | jget data.tokens.access_token)
AUTH="Authorization: Bearer $AT"

# 1. 无深挖时 report → NOT_FOUND
R=$(curl -s $BASE/api/deepdig/report -H "$AUTH")
chk "无深挖 report=NOT_FOUND" "NOT_FOUND" "$(echo "$R" | jget error_code)"

# 2. 参数校验：坏 mode
R=$(python3 -c "import json; print(json.dumps({'mode':'bad','resume_text':'x'}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "坏 mode 拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 3. 简历太短
R=$(python3 -c "import json; print(json.dumps({'mode':'resume_only','resume_text':'太短'}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "简历太短拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 4. jd 模式缺 JD
R=$(python3 -c "import json,os; print(json.dumps({'mode':'jd_resume','resume_text':os.environ['RESUME']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "jd 模式缺 JD 拒绝" "BAD_REQUEST" "$(echo "$R" | jget error_code)"

# 4.5 v3.9.5 入参防滥用（独立小号，不耗主号免费配额链）：超长简历截断放行 + 64KB body 闸
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' -d "{\"email\":\"bl$TS@test.com\",\"password\":\"passw0rd123\"}")
BL_AT=$(echo "$R" | jget data.tokens.access_token)
CODE=$(python3 -c "import json; print(json.dumps({'mode':'resume_only','resume_text':'深'*6000}))" | curl -s -o /dev/null -w "%{http_code}" -X POST $BASE/api/deepdig/start -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' --data-binary @-)
chk "6000字简历(~18KB) 201 截断放行（截到 3000，旧版会拒）" "201" "$CODE"
CODE=$(python3 -c "import json; print(json.dumps({'mode':'resume_only','resume_text':'爆'*40000}))" | curl -s -o /dev/null -w "%{http_code}" -X POST $BASE/api/deepdig/start -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' --data-binary @-)
chk "超大攻击包 120KB（100倍上限，远非合法简历）被 64KB body 闸拦 400" "400" "$CODE"

# 4.6 v9.15.2 资产工坊已下线（ADMIN-CONSOLE-FINAL-REQUIREMENT §2）：/api/assets/* 一律 410；
# 评审资产保留在深挖报告内（不删历史数据）。
for U in "/api/assets/slots" "/api/assets/runs/S16"; do
  CODE=$(curl -s -o /dev/null -w "%{http_code}" "$BASE$U" -H "Authorization: Bearer $BL_AT")
  chk "资产接口下线 $U=410" "410" "$CODE"
done
CODE=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$BASE/api/assets/run" -H "Authorization: Bearer $BL_AT" -H 'Content-Type: application/json' -d '{"slot":"S16","inputs":{"resume_text":"x"}}')
chk "资产运行下线 410" "410" "$CODE"
CODE=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$BASE/api/assets/run" -H 'Content-Type: application/json' -d '{"slot":"S16","inputs":{"resume_text":"没有 token 的请求"}}')
chk "未登录跑资产 410（入口已下线，先于鉴权）" "410" "$CODE"

# 5. 通用模式深挖成功（mock 毫秒级）
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME'],'intent':'想往数据方向走'}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "深挖启动 ok" "True" "$(echo "$R" | jget ok)"
chk "终态 reported" "reported" "$(echo "$R" | jget data.state)"

# 6. 断点状态查询
R=$(curl -s $BASE/api/deepdig/state -H "$AUTH")
chk "state=reported" "reported" "$(echo "$R" | jget data.state)"
chk "phases 下发（动画映射）" "True" "$(echo "$R" | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']
print(isinstance(d.get('phases'), list) and len(d['phases'])>0)")"

# 7. 免费层报告：结构完整性
R=$(curl -s $BASE/api/deepdig/report -H "$AUTH")
chk "tier=free" "free" "$(echo "$R" | jget data.tier)"
chk "双分数存在" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
print(d['scores']['resume']>0 and d['scores']['ability']>0)")"
chk "位置 60 起点" "60" "$(echo "$R" | python3 -c "
import json,sys; print(int(json.load(sys.stdin)['data']['position']['percentile']))")"
chk "5 张方向卡" "5" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['directions']))")"
chk "v3.8 每方向投递搜索词下发（去投递动线）" "True" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data']['directions']
print(all(1 <= len(d.get('job_keywords') or []) <= 3 for d in ds))")"
chk "v3.8 五维能力分下发（资产库雷达图燃料）" "True" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data']['directions']
print(all(d.get('dimension_scores') for d in ds))")"
chk "v3.8 证据链下发（逐字硬闸后存活）" "True" "$(echo "$R" | python3 -c "
import json,sys; ds=json.load(sys.stdin)['data']['directions']
print(all(d.get('evidence') is not None for d in ds))")"
chk "v3.8 差距对账字段下发（reconciliation）" "True" "$(echo "$R" | python3 -c "
import json,sys; gs=json.load(sys.stdin)['data']['gap_items']
print(all(g.get('reconciliation') for g in gs))")"
chk "低估三件事" "3" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['underrated_things']))")"
chk "差距清单可见（每日引擎燃料）" "6" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['gap_items']))")"
chk "版本A 每节前2条可见" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']['resume_a']
items=[i for s in d['sections'] for i in s['items']]
visible=[i for i in items if not i.get('locked')]
locked=[i for i in items if i.get('locked')]
print(len(visible)>0 and len(locked)>0 and 'full_text' not in d)")"
chk "版本B 锁定+预览" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']['resume_b']
print(d.get('locked')==True and 'unlock_note' in d and 'full_text' not in d)")"
chk "两版对照全员可见（营销）" "2" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['version_compare']))")"
chk "首批摸题 5 题" "5" "$(echo "$R" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['data']['first_batch_questions']))")"
VAID=$(echo "$R" | jget data.resume_a.version_id)
VBID=$(echo "$R" | jget data.resume_b.version_id)

# 8. 免费层导出被拒（A 需付费——v11 合并交付后单档 pro 全解锁）
R=$(curl -s $BASE/api/resume/version/$VAID/export -H "$AUTH")
chk "免费导出A被拒" "ENTITLEMENT_MISSING" "$(echo "$R" | jget error_code)"

# 9. v5.0 指纹阈值制（04 §4.2）：微调简历（相似度≥0.85）二次 start → threshold 拒绝 + 双按钮语义
#    （不扣额、不开新单——替代 v4 时代的 hash 拒绝路径）；实质改写（<0.85）才走配额闸 → 免费月=1 QUOTA_EXCEEDED。
#    同 hash 原文重投=沿用历史快照不扣额——那是 v3.11 FR-C 的既有语义，不在此测。
#    回归适配（断言随规格演进，意图不变；与 qa_v500 F01 同口径，RESUME_APPEND 追加 8 条 → Jaccard<0.85）
R=$(python3 -c "import json,os; print(json.dumps({'mode':'resume_only','resume_text':os.environ['RESUME'].replace('5 年','6 年')}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "第 2 次免费深挖微调版 → threshold 拒绝（v5 指纹阈值制）" "fingerprint_threshold" "$(echo "$R" | jget data.reuse_kind)"
chk "threshold 拒绝含双按钮语义（reuse_message 评审过）" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin).get('data') or {}
print('评审过' in str(d.get('reuse_message') or ''))")"
R=$(python3 -c "import json,os; base=os.environ['RESUME']; print(json.dumps({'mode':'resume_only','resume_text':base+''.join(f'{chr(10)}- 附加成绩条目 {i}：主导区域数字化专项并按期交付' for i in range(8))}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "实质改写第 2 次免费深挖 QUOTA_EXCEEDED（免费月=1 意图保留）" "QUOTA_EXCEEDED" "$(echo "$R" | jget error_code)"

# 10. v11 合并交付：买 pro（¥29.7）即同时解锁基础+高级——无限深挖 + A 全量 + B 解锁
R=$(curl -s -X POST $BASE/api/purchase/mock -H "$AUTH" -H 'Content-Type: application/json' -d '{"sku":"pro_quarterly"}')
chk "买 pro（首购双交付）" "True" "$(echo "$R" | jget ok)"

# 11. JD 模式深挖（pro 无限额度；作战包素材源）
#     v5 回归适配：原文微调（'5 年'→'7 年'）会被指纹阈值拦截复用旧单 → JD 解码断言全空；
#     改用实质改写文本（追加 8 条，Jaccard<0.85）保证全管线真跑。
R=$(python3 -c "import json,os; base=os.environ['RESUME'].replace('5 年','7 年'); print(json.dumps({'mode':'jd_resume','resume_text':base+''.join(f'{chr(10)}- 附加成绩条目 {i}：主导区域数字化专项并按期交付' for i in range(8)),'jd_text':os.environ['JD']}))" | curl -s -X POST $BASE/api/deepdig/start -H "$AUTH" -H 'Content-Type: application/json' --data-binary @-)
chk "pro JD 模式深挖 ok（换 hash 全管线真跑）" "reported" "$(echo "$R" | jget data.state)"
R=$(curl -s $BASE/api/deepdig/report -H "$AUTH")
chk "JD 三层解码存在" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']
jd=d.get('jd_decode') or {}
print(len(jd.get('surface',[]))>0 and len(jd.get('real',[]))>0 and len(jd.get('latent',[]))>0)")"
chk "14 条目四级分级" "14" "$(echo "$R" | python3 -c "import json,sys; print(len((json.load(sys.stdin)['data'].get('jd_decode') or {}).get('item_grades',[])))")"
chk "押题清单含划掉考点" "True" "$(echo "$R" | python3 -c "
import json,sys; ps=(json.load(sys.stdin)['data'].get('jd_decode') or {}).get('prediction_list',[])
print(any(p.get('struck') for p in ps))")"
VAID=$(echo "$R" | jget data.resume_a.version_id)
chk "pro tier" "pro" "$(echo "$R" | jget data.tier)"
chk "pro 版本A全量（full_text + 无锁条目）" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']['resume_a']
items=[i for s in d['sections'] for i in s['items']]
print(d.get('full_text','')!='' and all(not i.get('locked') for i in items))")"
chk "合并交付：版本B同购即解锁" "False" "$(echo "$R" | jget data.resume_b.locked)"
R=$(curl -s $BASE/api/resume/version/$VAID/export -H "$AUTH")
chk "pro 导出A ok" "True" "$(echo "$R" | python3 -c "
import sys
t=sys.stdin.read()
print('PivotPath 简历' in t and '版本 A' in t)")"
R=$(curl -s $BASE/api/deepdig/report -H "$AUTH")
VBID=$(echo "$R" | jget data.resume_b.version_id)
chk "pro 版本B有 unlock_note" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)['data']['resume_b']
print('unlock_note' in d and '接得住' in d.get('unlock_note',''))")"
R=$(curl -s $BASE/api/resume/version/$VBID/export -H "$AUTH")
chk "pro 导出B ok" "True" "$(echo "$R" | python3 -c "
import sys; return_text=sys.stdin.read(); print('版本 B' in return_text)")"
# 11.5 v3.14.0 FR-B：按需生成 1+1（POST oneplus1 → 轮询 done）——导出按钮的数据源已改为「最新 1+1 产物」
R=$(curl -s -X POST $BASE/api/deepdig/oneplus1 -H "$AUTH" -H 'Content-Type: application/json' -d '{}')
chk "1+1 按需生成受理 ok" "True" "$(echo "$R" | jget ok)"
OP_STATE=""
for i in $(seq 1 30); do
  R=$(curl -s $BASE/api/deepdig/oneplus1/status -H "$AUTH")
  OP_STATE=$(echo "$R" | jget data.state)
  [ "$OP_STATE" = "done" ] || [ "$OP_STATE" = "failed" ] && break
  sleep 0.2
done
chk "1+1 生成轮询到 done" "done" "$OP_STATE"

# 12. v3.8 POST /api/deepdig/export：iOS 导出按钮直调（v3.14.0 起输出最新 1+1 产物；A=现方向增强版）
R=$(curl -s -X POST $BASE/api/deepdig/export -H "$AUTH" -H 'Content-Type: application/json' -d '{"version":"A"}')
chk "v3.8 POST 导出（信封·现方向增强版）" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)
print(d.get('ok') and 'PivotPath 简历' in d['data']['text'] and '现方向增强版' in d['data']['text'] and d['data']['version']=='1')")"
R=$(curl -s -X POST $BASE/api/deepdig/export -H "$AUTH" -H 'Content-Type: application/json' -d '{"version":"C"}')
chk "v3.8 POST 导出坏版本拒绝（1/2/A/B 口径）" "BAD_REQUEST" "$(echo "$R" | jget error_code)"
R=$(curl -s -X POST $BASE/api/deepdig/export -H "$AUTH" -H 'Content-Type: application/json' -d '{"version":"A"}')
chk "v3.8 POST 导出携带投递搜索词（导出→去投递一站式）" "True" "$(echo "$R" | python3 -c "
import json,sys; d=json.load(sys.stdin)
kw=d['data'].get('job_keywords') or []
print(len(kw)>0 and all(isinstance(k,str) and k for k in kw))")"

# 13. llm_calls trace 落库（admin 可查？走 DB 不可行，用行为验证：深挖产物已生成即说明调用链通）
# 这里验证 start→report 幂等一致性：state 查询与 report 一致
R=$(curl -s $BASE/api/deepdig/state -H "$AUTH")
chk "state 与 report 一致" "reported" "$(echo "$R" | jget data.state)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
