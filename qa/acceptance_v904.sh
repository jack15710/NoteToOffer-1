#!/usr/bin/env bash
# acceptance_v904.sh — V9.0.4 内容链路验收（30→5→5→3→审批→推送）。需要可访问 reddit/google 的网络。
# 用法：BASE=http://127.0.0.1:18080 ADMIN_TOKEN=$(cat onekey/data/admin-token.txt) bash qa/acceptance_v904.sh
set -euo pipefail
BASE="${BASE:-http://127.0.0.1:18080}"
TOKEN="${ADMIN_TOKEN:?需要 ADMIN_TOKEN}"
H=(-H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json")
py() { python3 -c "$1"; }

echo "== 0. 服务端版本检查 =="
VER="$(curl -s -m 5 "$BASE/api/health" | py "import json,sys
try:
  print(json.load(sys.stdin)['data']['version'])
except Exception:
  print('unknown')")"
echo "server version: $VER"
case "$VER" in
  v9.[1-9]*|v1[0-9]*) ;;
  *) echo "❌ 服务端太旧（${VER}）：请重启 v9.3.x 包里的 onekey/run.sh 再跑"; exit 2;;
esac

echo "== 1. 一键添加 3 个推荐来源并抓取 =="
BOOT="$(curl -s -X POST "$BASE/api/admin/content/sources/bootstrap" "${H[@]}")"
RAW="$BOOT"
echo "$BOOT" | head -c 400; echo
if ! echo "$BOOT" | grep -q '"ok"'; then
  echo "❌ 接口返回非 JSON（很可能是旧服务端 404 或未登录）：$RAW"; exit 3
fi
SAVED="$(echo "$BOOT" | py "import json,sys;d=json.load(sys.stdin);print(d['data']['saved'])")"
echo "saved=${SAVED}（需要 ≥30）"

echo "== 2. 聚类（期望 5） =="
TR="$(curl -s "$BASE/api/admin/content/trends?window=7d" "${H[@]}")"
echo "$TR" | py "import json,sys;d=json.load(sys.stdin);c=d.get('data',{}).get('clusters',[]);print('clusters=',len(c));[print(' -',x['title'][:60],x['score'],x['risk']) for x in c]"
CID="$(echo "$TR" | py "import json,sys;print(json.load(sys.stdin)['data']['clusters'][0]['id'])")"

echo "== 3. 5 个角度 =="
AN="$(curl -s -X POST "$BASE/api/admin/content/clusters/$CID/angles" "${H[@]}")"
echo "$AN" | py "import json,sys;a=json.load(sys.stdin)['data']['angles'];print('angles=',len(a));[print(' -',x['angle'],x['hook'][:50]) for x in a]"
AID="$(echo "$AN" | py "import json,sys;print(json.load(sys.stdin)['data']['angles'][0]['id'])")"

echo "== 4. 建候选 + 生成 Reddit/X 各 3 版 =="
CAND="$(curl -s -X POST "$BASE/api/admin/content/candidates" "${H[@]}" -d "{\"cluster_id\":\"$CID\",\"angle_id\":\"$AID\"}")"
CANDID="$(echo "$CAND" | py "import json,sys;print(json.load(sys.stdin)['data']['id'])")"
GEN="$(curl -s -X POST "$BASE/api/admin/content/candidates/$CANDID/generate" "${H[@]}" -d '{"platforms":["reddit","x"]}')"
echo "$GEN" | py "import json,sys;v=json.load(sys.stdin)['data']['variants'];print('variants=',len(v));[print(' -',x['platform'],x['variant_label'],x['status'],'nov',x['novelty_score'],'sim',round(x['similarity'],2)) for x in v]"
VID="$(echo "$GEN" | py "import json,sys;v=[x for x in json.load(sys.stdin)['data']['variants'] if x['status'] in ('reviewed','high_similarity')];print((v or [{'id':''}])[0]['id'])")"

echo "== 5. 批准 → 推入运营计划（publish job） =="
curl -s -X POST "$BASE/api/admin/content/candidates/$CANDID/approve" "${H[@]}" -d "{\"variant_id\":\"$VID\"}" >/dev/null
PUSH="$(curl -s -X POST "$BASE/api/admin/content/candidates/$CANDID/push" "${H[@]}" -d "{\"variant_id\":\"$VID\",\"platform\":\"reddit\",\"subreddit\":\"college\"}")"
echo "$PUSH"
echo "== 6. 发布任务 =="
curl -s "$BASE/api/admin/growth/posts" "${H[@]}" | py "import json,sys;p=json.load(sys.stdin)['data']['posts'];print('jobs=',len(p));[print(' -',x['id'],x['status'],x['subreddit'],x['live_url']) for x in p[:5]]"
echo "== 完成。若 saved<30 或 clusters<5，检查网络/来源错误（bootstrap 返回 errors）。 =="
