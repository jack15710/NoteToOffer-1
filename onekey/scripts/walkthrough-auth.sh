#!/usr/bin/env bash
# M1-B 账号系统走查脚本（用户视角：注册→登录→me→refresh→SIWA→logout + 错误分支）
# 用法: ./scripts/walkthrough-auth.sh [base_url]   默认 http://127.0.0.1:18080
set -u
BASE="${1:-http://127.0.0.1:18080}"
PASS=0; FAIL=0
chk() { # chk <名称> <期望> <实际>
  if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "  ✅ $1";
  else FAIL=$((FAIL+1)); echo "  ❌ $1  期望[$2] 实际[$3]"; fi
}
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

echo "── M1-B 账号系统走查 ──"
TS=$(date +%s)

# 1. 注册（成功）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"user$TS@test.com\",\"password\":\"passw0rd123\",\"device\":\"walkthrough-mac\"}")
chk "注册 ok=true" "True" "$(echo "$R" | jget ok)"
AT=$(echo "$R" | jget data.tokens.access_token)
RT=$(echo "$R" | jget data.tokens.refresh_token)
[ -n "$AT" ] && chk "注册返回 access_token" "yes" "yes" || chk "注册返回 access_token" "yes" "NO"

# 2. 重复注册（409 EMAIL_TAKEN）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d "{\"email\":\"user$TS@test.com\",\"password\":\"passw0rd123\"}")
chk "重复注册 error_code=EMAIL_TAKEN" "EMAIL_TAKEN" "$(echo "$R" | jget error_code)"

# 3. 弱密码（400）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"weak@test.com","password":"123"}')
chk "弱密码 error_code=PASSWORD_WEAK" "PASSWORD_WEAK" "$(echo "$R" | jget error_code)"

# 4. 坏邮箱（400）
R=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"not-an-email","password":"passw0rd123"}')
chk "坏邮箱 error_code=EMAIL_INVALID" "EMAIL_INVALID" "$(echo "$R" | jget error_code)"

# 5. 登录（成功）
R=$(curl -s -X POST $BASE/api/auth/login -H 'Content-Type: application/json' \
  -d "{\"email\":\"user$TS@test.com\",\"password\":\"passw0rd123\",\"device\":\"walkthrough-ios\"}")
chk "登录 ok=true" "True" "$(echo "$R" | jget ok)"

# 6. 错密码（401 统一文案防枚举）
R=$(curl -s -X POST $BASE/api/auth/login -H 'Content-Type: application/json' \
  -d "{\"email\":\"user$TS@test.com\",\"password\":\"wrong-password\"}")
chk "错密码 error_code=UNAUTHORIZED" "UNAUTHORIZED" "$(echo "$R" | jget error_code)"

# 7. GET /api/me（带 token）
R=$(curl -s $BASE/api/me -H "Authorization: Bearer $AT")
chk "me ok=true" "True" "$(echo "$R" | jget ok)"
chk "me email 正确" "user$TS@test.com" "$(echo "$R" | jget data.email)"

# 8. GET /api/me（无 token → 401）
R=$(curl -s $BASE/api/me)
chk "me 无 token error_code=UNAUTHORIZED" "UNAUTHORIZED" "$(echo "$R" | jget error_code)"

# 9. refresh（旋转：旧 RT 用后作废）
R=$(curl -s -X POST $BASE/api/auth/refresh -H 'Content-Type: application/json' \
  -d "{\"refresh_token\":\"$RT\"}")
chk "refresh ok=true" "True" "$(echo "$R" | jget ok)"
AT2=$(echo "$R" | jget data.tokens.access_token)
[ -n "$AT2" ] && chk "refresh 返回新 access_token" "yes" "yes" || chk "refresh 返回新 access_token" "yes" "NO"
R=$(curl -s -X POST $BASE/api/auth/refresh -H 'Content-Type: application/json' \
  -d "{\"refresh_token\":\"$RT\"}")
chk "旧 refresh 复用被拒（旋转生效）" "UNAUTHORIZED" "$(echo "$R" | jget error_code)"

# 10. SIWA 真实验签红线（v3.9.13 起诚实 501：未接入验签绝不假成功——自造 JWT 必须被拒）
PAY=$(python3 -c "
import base64, json
p = json.dumps({'sub':'apple-sub-$TS','email':'apple$TS@icloud.com'}).encode()
print(base64.urlsafe_b64encode(p).decode().rstrip('='))")
JWT="eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.$PAY.fake-signature"
R=$(curl -s -X POST $BASE/api/auth/apple -H 'Content-Type: application/json' \
  -d "{\"identity_token\":\"$JWT\",\"device\":\"walkthrough-ios\"}")
chk "SIWA 自造 JWT 被拒（真实验签未接入不假成功）" "SIWA_UNVERIFIED" "$(echo "$R" | jget error_code)"
chk "SIWA 拒绝响应含如实说明" "True" "$(echo "$R" | python3 -c "
import json,sys
m=json.load(sys.stdin).get('message','')
print('SIWA' in m or '验签' in m)")"
chk "SIWA 未落账号（拒绝即无副作用）" "None" "$(echo "$R" | jget data.account.email)"

# 11. logout（新 token 作废）
R=$(curl -s -X POST $BASE/api/auth/logout -H "Authorization: Bearer $AT2")
chk "logout ok=true" "True" "$(echo "$R" | jget ok)"
R=$(curl -s $BASE/api/me -H "Authorization: Bearer $AT2")
chk "logout 后旧 token 失效" "UNAUTHORIZED" "$(echo "$R" | jget error_code)"

# 11.5 v3.9.6 设备号直连 + 绑邮箱升级（注册后置链路）
DEVID="dev-qa-$(date +%s)"
R=$(curl -s -X POST $BASE/api/auth/device -H 'Content-Type: application/json' -d "{\"device_id\":\"$DEVID\",\"device\":\"qa-iphone\"}")
chk "设备直连建号 ok=true" "True" "$(echo "$R" | jget ok)"
DAT=$(echo "$R" | jget data.tokens.access_token)
[ -n "$DAT" ] && chk "设备直连返回 token" "yes" "yes" || chk "设备直连返回 token" "yes" "NO"
chk "is_device=true（本机账户）" "True" "$(echo "$R" | jget data.account.is_device)"
DACCT=$(echo "$R" | jget data.account.id)
R=$(curl -s -X POST $BASE/api/auth/device -H 'Content-Type: application/json' -d "{\"device_id\":\"$DEVID\"}")
chk "二次直连同账号（数据连续）" "$DACCT" "$(echo "$R" | jget data.account.id)"
R=$(curl -s -X POST $BASE/api/auth/device -H 'Content-Type: application/json' -d '{"device_id":"bad id!"}')
chk "非法 device_id 拒绝 DEVICE_INVALID" "DEVICE_INVALID" "$(echo "$R" | jget error_code)"
R=$(curl -s -X POST $BASE/api/auth/bind -H "Authorization: Bearer $DAT" -H 'Content-Type: application/json' \
  -d '{"email":"devbound@example.com","password":"passw0rd123"}')
chk "绑邮箱 ok=true" "True" "$(echo "$R" | jget ok)"
chk "绑后 is_device=false" "False" "$(echo "$R" | jget data.is_device)"
chk "绑后同 account_id（资产无缝）" "$DACCT" "$(echo "$R" | jget data.id)"
R=$(curl -s -X POST $BASE/api/auth/login -H 'Content-Type: application/json' -d '{"email":"devbound@example.com","password":"passw0rd123"}')
chk "绑后可邮箱登录回原账号" "$DACCT" "$(echo "$R" | jget data.account.id)"
R=$(curl -s -X POST $BASE/api/auth/device -H 'Content-Type: application/json' -d "{\"device_id\":\"$DEVID\"}")
chk "绑后设备直连仍回原账号（双登录键）" "$DACCT" "$(echo "$R" | jget data.account.id)"

# 12. 限流（连打 25 次登录 → 429）
for i in $(seq 1 25); do
  curl -s -o /dev/null -X POST $BASE/api/auth/login -H 'Content-Type: application/json' \
    -d '{"email":"rl@test.com","password":"xxxxxxxx"}'
done
R=$(curl -s -X POST $BASE/api/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"rl@test.com","password":"xxxxxxxx"}')
chk "限流 error_code=RATE_LIMITED" "RATE_LIMITED" "$(echo "$R" | jget error_code)"

echo "── 结果: PASS=$PASS FAIL=$FAIL ──"
[ "$FAIL" = "0" ] && exit 0 || exit 1
