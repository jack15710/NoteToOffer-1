# PivotPath v7.1 生产部署（单实例 / SQLite）

> 完整检查清单见 `../PRODUCTION-READINESS-v7.1.md`。以下为最小可执行步骤。

## 1. 构建
```bash
cd server && source ../goenv.sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
  -o ../onekey/pivotpath-server-linux-amd64 ./cmd/pivotpath
```
或 `./deploy/build-linux.sh`。

## 1.5 DNS / 域名
- 生产域名：`www.notetooffer.com`
- 在域名 DNS 加 A 记录：`www` → 服务器公网 IP（`notetooffer.com` 可加 301 → www）
- 等待解析生效后再申请 Caddy 证书；`curl -sI https://www.notetooffer.com/api/health` 应 200。

## 2. 服务器准备（Ubuntu 24.04）
```bash
sudo useradd --system --home /opt/pivotpath --shell /usr/sbin/nologin pivotpath
sudo mkdir -p /opt/pivotpath/{bin,config,data,deploy} /etc/pivotpath /var/backups/pivotpath
sudo chown -R pivotpath:pivotpath /opt/pivotpath /var/backups/pivotpath
sudo chmod 700 /opt/pivotpath/data /var/backups/pivotpath
```
上传：
- `pivotpath-server-linux-amd64` → `/opt/pivotpath/bin/`
- `config/` → `/opt/pivotpath/config/`
- `deploy/` → `/opt/pivotpath/deploy/`
- 空 `data/`（不要带测试库/日志）

## 3. 环境变量 `/etc/pivotpath/pivotpath.env`（0600）
```bash
PIVOTPATH_ADMIN_TOKEN=<随机32字节>
ZHIPU_API_KEY=<生产key>
# 或 DEEPSEEK_API_KEY / DeepSeek_API_Key
PIVOTPATH_DB=/opt/pivotpath/data/pivotpath.db
PIVOTPATH_BACKUP_DIR=/var/backups/pivotpath
PIVOTPATH_ADMIN_TOKEN=<同上>
```
```bash
sudo chmod 600 /etc/pivotpath/pivotpath.env
sudo chown root:root /etc/pivotpath/pivotpath.env
```

## 4. systemd + Caddy
```bash
sudo cp deploy/pivotpath.service /etc/systemd/system/
sudo cp deploy/pivotpath-etl.service deploy/pivotpath-etl.timer /etc/systemd/system/
sudo cp deploy/pivotpath-backup.service deploy/pivotpath-backup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now pivotpath
sudo systemctl enable --now pivotpath-etl.timer pivotpath-backup.timer
```
Caddy：把 `deploy/Caddyfile` 放到 `/etc/caddy/Caddyfile`，设置 `DOMAIN=www.notetooffer.com`、`ADMIN_ALLOW_CIDR`，`sudo systemctl reload caddy`。

## 5. 首启检查（r18：schema 56 / 83 config / 54 prompt）
```bash
curl -s https://$DOMAIN/api/health
curl -s https://$DOMAIN/api/version
curl -s -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN" https://$DOMAIN/api/admin/config/catalog | head
sqlite3 /opt/pivotpath/data/pivotpath.db \
  "SELECT MAX(version) FROM schema_migrations; SELECT COUNT(*) FROM config_items; SELECT COUNT(*) FROM accounts;"
```
- 期望：schema **56**、config_items **83**（含 `catalog.gray_sku` + `feature.payments`）、prompt_versions **54**、accounts 0；
- 确认 `-seed off`，库里 0 demo 账号；
- 确认 `data/pivotpath.db` 0600、`llm_logs` 0700；
- **首次启动后执行一次种子**（事件字典/指标/参数，幂等）：
  ```bash
  curl -s -X POST -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN" https://$DOMAIN/api/admin/os/seed
  ```
  确认返回 `events >= 41`；否则后台事件字典缺 v7.1 事件名（Ingest 白名单不受影响，但 Admin 字典不全）。
- 用测试账号走一场真实评审+生成+导出。

## 6. 备份/恢复
```bash
# 手动备份
sudo -u pivotpath /opt/pivotpath/deploy/backup.sh
# 恢复（停服后）
gunzip -c /var/backups/pivotpath/pivotpath-YYYY...db.gz > /opt/pivotpath/data/pivotpath.db
sudo chown pivotpath:pivotpath /opt/pivotpath/data/pivotpath.db && chmod 600 ...
sudo systemctl start pivotpath
```
每月至少做一次恢复演练。

## 7. 灰度开关（r17：邀请制免费灰度）
- **不收费（本轮口径）**：`feature.payments=false`（默认）。购买端点返回 403 `PAYMENTS_DISABLED`；
  iOS 付费墙只出邀请码兑换；首页/权益卡显示「邀请制内测 · 剩余 N 天」。
- **邀请码**：后台 `/admin/product/skus` 邀请码卡批量生成；或 API：
  ```bash
  curl -s -X POST https://$DOMAIN/api/admin/invites \
    -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN" -H 'Content-Type: application/json' \
    -d '{"count":10,"days":30,"note":"D-1 batch"}'
  curl -s https://$DOMAIN/api/admin/invites?status=unused \
    -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN"
  curl -s -X POST https://$DOMAIN/api/admin/invites/PP-XXXX-XXXX/revoke \
    -H "Authorization: Bearer $PIVOTPATH_ADMIN_TOKEN" -H 'Content-Type: application/json' -d '{}'
  ```
- **天数/次数**：改 `catalog.gray_sku`（JSON，热生效）；`grants` 是邀请用户月配额，
  `quota.std.*` 是付费档回退值。到期自动回 free、不自动续期。
- **收费（后续）**：完成 StoreKit 2 验票 + App Store Server Notifications 后，把
  `feature.payments=true` 即恢复付费墙与购买（价格/SKU 配置原样保留）。
- 管理台：Caddy 只放行办公 IP/VPN；不要把 `/admin` 暴露公网。
- 容量：注册 1 万以内 SQLite 可接受，但必须保留策略（事件 180 天 / 日志 14 天）+ 每日备份 +
  磁盘/`-wal` 告警；超 5,000 MAU 或日事件 >200 万 → 迁 Postgres（见 `PRODUCTION-READINESS-v7.1.md` §2 P0-5）。
