# ACA + Neon 上线清单

## 0. 账号

- GitHub private repo `pivotpath`
- Neon 免费项目（US East）
- Azure subscription（`az login`）
- 域名 `notetooffer.com` DNS 控制权

## 1. 镜像（GHCR public）

```bash
gh auth login
git remote add origin https://github.com/<owner>/pivotpath.git
git push -u origin main
```

GitHub Actions `build-and-push-ghcr` 完成后：

GitHub → Packages → `pivotpath` → Package settings → Change visibility → **Public**

镜像：

```text
ghcr.io/<owner>/pivotpath:latest
```

## 2. Neon

```bash
export NEON_DATABASE_URL='postgresql://...-pooler.../neondb?sslmode=require'
```

## 3. ACA 部署

```bash
export PIVOTPATH_ADMIN_TOKEN="$(openssl rand -hex 24)"
./deploy/azure/deploy.sh \
  --resource-group pivotpath-rg --location eastus \
  --image ghcr.io/<owner>/pivotpath:latest
```

脚本会输出 `containerAppFQDN` 并轮询 `/api/health`。

## 4. 迁移 SQLite → Neon

先让 ACA 空库启动一次（创建运行时表），然后本机：

```bash
cd server
go run ./cmd/pgimport -sqlite ../onekey/data/pivotpath.db -pg "$NEON_DATABASE_URL" -dry-run
go run ./cmd/pgimport -sqlite ../onekey/data/pivotpath.db -pg "$NEON_DATABASE_URL" -truncate
```

重启 ACA revision，确认 `config_items=95`、`prompt_versions=55`、`wf_models=18`。

## 5. 种子/岗位

```bash
TOKEN='<PIVOTPATH_ADMIN_TOKEN>'
BASE="https://<containerAppFQDN>"
curl -s -X POST -H "Authorization: Bearer $TOKEN" "$BASE/api/admin/os/seed"
curl -s -X POST -H "Authorization: Bearer $TOKEN" "$BASE/api/admin/jobs/ingest"
curl -s -X POST -H "Authorization: Bearer $TOKEN" "$BASE/api/admin/jobs/ingest-h1b"
```

## 6. 域名

```bash
az containerapp hostname add -g pivotpath-rg -n pivotpath-app --hostname www.notetooffer.com
# 按输出在 DNS 加 CNAME www -> <fqdn>（和 TXT 验证）
az containerapp hostname bind -g pivotpath-rg -n pivotpath-app \
  --hostname www.notetooffer.com --environment <env> --validation-method CNAME
```

## 7. 验收

- `https://www.notetooffer.com/api/health` 200
- 邀请码生成/兑换
- 真机：注册 → 邀请 → 评审 → 生成 → 岗位 → 变体
- `PPAPIBaseURL=https://www.notetooffer.com`
