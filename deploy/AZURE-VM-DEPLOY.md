# PivotPath 部署到 Azure VM（手把手）

> 适用：灰度 0–5,000 DAU、SQLite 单实例。当前**不建议 ACA**（无本地持久盘，SQLite 放 Azure Files 有锁/损坏风险）。

## 0. 准备

- Azure 账号（Free Account 或 Pay-As-You-Go）
- 域名 `notetooffer.com` 的 DNS 管理权限
- 本机有 SSH
- 发布包：`PivotPath-v7.1-core-20261117-r22d.zip`（或最新）

## 1. 创建 Ubuntu VM

Azure Portal → Virtual machines → Create：

- Resource group：`pivotpath-rg`
- VM name：`pivotpath-vm`
- Region：`East US`（或离用户近）
- Image：`Ubuntu Server 24.04 LTS`
- Size：`Standard_B1s`（1 vCPU / 1 GiB）起步；不够再升 `B2s`
- Authentication：SSH public key（生成新 key 或用自己的）
- Public inbound ports：`22, 80, 443`
- OS disk：Standard SSD 30 GiB 足够

创建后记下 **Public IP**。

CLI 等价：

```bash
az login
az group create --name pivotpath-rg --location eastus
az vm create \
  --resource-group pivotpath-rg \
  --name pivotpath-vm \
  --image Ubuntu2404 \
  --size Standard_B1s \
  --admin-username azureuser \
  --generate-ssh-keys \
  --public-ip-sku Standard
az vm open-port --resource-group pivotpath-rg --name pivotpath-vm --port 80,443 --priority 1001
```

> Azure Free 通常含 12 个月 750 小时 B1s（以开通页为准）；超出/到期按量计费，B1s 大约每月 $8–15。

## 2. DNS

在域名注册商（或 Azure DNS）加：

```text
类型  A
主机  www
值    <VM Public IP>
TTL   300
```

可选：`@`（notetooffer.com）301 到 `www`。

验证：

```bash
dig +short www.notetooffer.com
```

必须返回 VM IP，再继续。

## 3. SSH 登录

```bash
ssh azureuser@<VM Public IP>
```

## 4. 安装依赖

```bash
sudo apt update
sudo apt install -y caddy sqlite3 unzip curl ca-certificates
```

## 5. 上传发布包

本机：

```bash
scp PivotPath-v7.1-core-20261117-r22d.zip azureuser@<VM IP>:/tmp/pivotpath.zip
```

服务器：

```bash
sudo mkdir -p /opt/pivotpath/{bin,config,data}
sudo unzip -q /tmp/pivotpath.zip -d /tmp/pivotpath-pkg
sudo cp -a /tmp/pivotpath-pkg/PivotPath-v7.1-core-20261117-r22d/onekey/config/. /opt/pivotpath/config/
sudo cp /tmp/pivotpath-pkg/PivotPath-v7.1-core-20261117-r22d/onekey/pivotpath-server-linux-amd64 /opt/pivotpath/bin/
sudo cp -a /tmp/pivotpath-pkg/PivotPath-v7.1-core-20261117-r22d/onekey/data/pivotpath.db /opt/pivotpath/data/
sudo chown -R pivotpath:pivotpath /opt/pivotpath 2>/dev/null || sudo useradd --system --home /opt/pivotpath --shell /usr/sbin/nologin pivotpath && sudo chown -R pivotpath:pivotpath /opt/pivotpath
sudo chmod 600 /opt/pivotpath/data/pivotpath.db
```

## 6. 环境变量

```bash
sudo mkdir -p /etc/pivotpath
sudo tee /etc/pivotpath/pivotpath.env >/dev/null <<'EOF'
PIVOTPATH_ADMIN_TOKEN=请替换为长随机串
# Tavily（如启用 AI 岗位源发现）
TAVILY_API_KEY=请替换
# DeepSeek 或智谱（二选一/都配）
DEEPSEEK_API_KEY=请替换
# ZHIPU_API_KEY=请替换
EOF
sudo chmod 600 /etc/pivotpath/pivotpath.env
```

## 7. systemd

```bash
sudo cp deploy/pivotpath.service /etc/systemd/system/pivotpath.service
sudo systemctl daemon-reload
sudo systemctl enable --now pivotpath
sudo systemctl status pivotpath --no-pager
curl -s http://127.0.0.1:18080/api/health
```

## 8. Caddy HTTPS

```bash
sudo cp deploy/Caddyfile /etc/caddy/Caddyfile
sudo sed -i 's/203.0.113.0\/24/<你的办公IP>\/32/' /etc/caddy/Caddyfile
sudo systemctl reload caddy
```

Caddy 会自动申请 Let's Encrypt 证书。验证：

```bash
curl -s https://www.notetooffer.com/api/health
curl -s https://www.notetooffer.com/api/version
```

## 9. 首次种子 + 数据抓取

```bash
TOKEN='你的 PIVOTPATH_ADMIN_TOKEN'
curl -s -X POST -H "Authorization: Bearer $TOKEN" https://www.notetooffer.com/api/admin/os/seed
curl -s -X POST -H "Authorization: Bearer $TOKEN" https://www.notetooffer.com/api/admin/jobs/ingest
curl -s -X POST -H "Authorization: Bearer $TOKEN" https://www.notetooffer.com/api/admin/jobs/ingest-h1b
```

期望：

- seed `events >= 41`
- ingest 返回岗位数 > 0
- H-1B 返回 `rows > 30000`

> **AI 岗位源发现必须在 seed 后配置**：后台 `/admin/product/jobs` → AI 发现 → provider=tavily、env=`TAVILY_API_KEY`。

## 10. 生成邀请码

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"count":10,"days":30,"note":"gray-2026-11"}' \
  https://www.notetooffer.com/api/admin/invites
```

## 11. 备份/ETL

```bash
sudo cp deploy/backup.sh /opt/pivotpath/backup.sh
sudo cp deploy/etl.sh /opt/pivotpath/etl.sh
sudo chmod +x /opt/pivotpath/*.sh
sudo cp deploy/pivotpath-backup.service deploy/pivotpath-backup.timer /etc/systemd/system/
sudo cp deploy/pivotpath-etl.service deploy/pivotpath-etl.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now pivotpath-backup.timer pivotpath-etl.timer
```

## 12. TestFlight 前检查

- `https://www.notetooffer.com/api/health` 200
- App Release `PPAPIBaseURL=https://www.notetooffer.com`
- 真机走：注册 → 邀请码兑换 → 评审 → 生成 → 岗位 → 变体
- 管理台只允许办公 IP/VPN 访问
- 备份文件存在且能恢复
