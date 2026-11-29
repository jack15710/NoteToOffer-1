# 使用说明书（v6.16 · 学生版 + 运营后台）

> 一句话：**Mac 上跑服务端 → iPhone 装 App（Xcode 签名）→ 浏览器开后台**。
> 本机（写这份文档的机器）局域网 IP 是 `192.168.1.42`，端口 `18080`；换机器把 IP 换成你自己的。

---

## 0. 先看懂三样东西

| 东西 | 地址 | 用途 |
|---|---|---|
| **学生 App** | iPhone 桌面「简历随手记」 | 学生自己用（onboarding/方向/简历/投递/内购） |
| **学校后台** | `http://192.168.1.42:18080/school/login` | 学校就业中心看聚合、导名单 |
| **运营后台（统一入口）** | `http://192.168.1.42:18080/admin` | 配置中心/实验/LLM/指标/Growth/内容雷达 |

后台是**网页**，不是 App，直接在 Mac 或 iPhone 的 Safari 里打开即可（同一 Wi-Fi）。

---

## 1. 启动服务端（Mac，5 分钟）

### 1.1 首次
```bash
cd "/Users/hejie/Documents/NewWorld/PiovtPath/0-DeepSeek/R 6.0-学生专用版+运营平台"
# 解压后进入 pivotpath-v6.16.0... 目录
cd pivotpath-v6.16.0-student-edition-*/onekey
./run.sh
```
看到 `✅ 服务已就绪` 即成功。数据在 `onekey/data/`（数据库 + admin token）。

### 1.2 以后每次
```bash
cd .../onekey && ./run.sh
```
> 必须绑 `0.0.0.0:18080`（run.sh 已处理），只绑 127.0.0.1 时 iPhone 连不上。

### 1.3 查本机 IP（换 Wi-Fi 后要重查）
```bash
ipconfig getifaddr en0        # 例如 192.168.1.42
```
iPhone 和 Mac 必须**同一个 Wi-Fi**，且路由器没开「AP 隔离」。

---

## 2. 装到你自己 iPhone（Xcode 签名）

1. 数据线连 iPhone，手机点「信任」。
2. 打开 `ios/PivotPath.xcodeproj`（Xcode 15+）。
3. 左侧选 **PivotPath** target → **Signing & Capabilities**：
   - Team 选你的 Apple ID（没有就 Xcode → Settings → Accounts 添加）；
   - Bundle Identifier 改成**唯一**的，例如 `com.你的名字.pivotpath`（不能和别人的重）。
4. 顶部设备选你的 iPhone → 点 **Run**（▶）。
5. 首次运行手机设置 → 通用 → VPN与设备管理 → **信任你的开发者证书**。
6. 打开 App → 我的 → **后端服务器** → 填 `http://192.168.1.42:18080` → 保存。

> 免费 Apple ID 签名 7 天过期，过期后重新 Run 一次即可。
> 模拟器不需要签名：`xcodebuild ... -sdk iphonesimulator CODE_SIGNING_ALLOWED=NO build`。

---

## 3. 学生端测试路径（按顺序点）

| 步骤 | 操作 | 预期 |
|---|---|---|
| 1 | 冷启动 → 选「我是学生」→ 进入学生模式 | 两卡选择页 |
| 2 | 学校可「暂时没有学校」→ 专业/学位/毕业年 → 国际生/方向（可不知道）→ 隐私同意 | 进入学生首页 |
| 3 | 首页主 CTA「找方向」→ 选一个方向 | 卡片带匹配度与引用你的输入 |
| 4 | 随手记 → 写一条（课程项目/比赛/社团）→ 保存 | 首页 CTA 变「生成学生简历」 |
| 5 | 简历 → 保存教育信息 → 看看课程建议 → 应用 | 课程 4–8 门不覆盖你写的 |
| 6 | 首页 CTA「练一场」→ 面试阵容 | 深链切 Tab 正常 |
| 7 | 我的 → 学生身份验证 → 学校邮箱（如 `student@demo.edu`）→ 发码 | 本地开发会直接带出验证码 |
| 8 | 首页「升级投递季」→ 选季卡 | **Xcode Run 时**显示「通过 App Store 开通」；`simctl` 起的显示「开发通道」 |
| 9 | 投递板 → + → 公司/角色 → 保存 → 改状态「已投」 | 统计与时间自动更新 |
| 10 | 我的 → Career Record → 生成分享卡 | 只含方向/数量/badge，无原文 |

**学生价闸门**：默认开启。没验证学校邮箱时点开通会提示先验证（Free 功能不受影响）。

---

## 4. 学校后台（Career Center Console）

**地址**：`http://192.168.1.42:18080/school/login`
**演示 token**：`demo-school-admin-token`（生产必须换！）

能做什么：
- **Overview**：受邀/激活/周活/brag/简历/面试/方向；`DEMO DATA` 标记；样本 <10 不出百分比
- **Students**：匿名列表（AnonID）+ Verified 列 + `Verified only` 筛选
- **Roster**：粘贴 CSV（`email,major,grad_year,cohort`）→ 一人一码 → 导出 CSV 发给学生
- **Reports**：指标字典 + 一页 PDF / CSV
- **Content / Settings**：活动、路径、学期、品牌色

学生输入名单里的 code 后：自动绑学校/专业/届别 + 标为已验证 → 进入聚合。

---

## 5. 运营后台（Admin 2.0）

**地址**：`http://192.168.1.42:18080/admin`（统一首页；旧地址 `/admin/os/login` 仍可用）
**admin token**：在 `onekey/data/admin-token.txt` 里（或你设置的 `PIVOTPATH_ADMIN_TOKEN`）
> 本机当前演示 token（仅这台机器）：`e61342759631b94afbb179d5e3020db2f259fbcf94fae9e4`
> 换机器/清数据后会重新生成，以文件为准。
```bash
cat onekey/data/admin-token.txt
```

能做什么：
- **配置中心**：17 个 key（AI 次数/价格/学生价开关/验证闸门…）→ 改 draft → 审批 → canary → 发布 → 回滚（热更新，不用重启）
- **实验**：建实验 → 看曝光/转化/显著性 → 宣布 winner（样本不足会提示）
- **LLM 路由**：模型绑定与降级顺序
- **指标/事件字典**：34 指标、19 事件口径
- **Growth OS**：Reddit/X/Email 发布、社区发现、outreach、推荐对账（`/api/admin/referrals`）
- **内容雷达**：热点 → 5 簇 → 5 角度 → Reddit/X 各 3 版 → 去重 → 审批 → 推工作流

---

## 6. 内购（Apple）测试

| 场景 | 怎么跑 | 结果 |
|---|---|---|
| 本地沙盒（推荐） | Xcode Run（scheme 已配 `PivotPath.storekit`） | 购买弹窗 → 套餐变投递季 |
| 自动化 | `xcodebuild test -only-testing:PivotPathUITests` | 一条用例跑完 onboarding→验证→购买 |
| 真机/上线 | App Store Connect 建 3 个商品 + 服务端配 Apple 根证书 | 见 `docs/APPLE-IAP.md` |

商品 ID：`com.pivotpath.app.student.season`（$14.99/季）、`.annual`（$29.99/年）、`.interviewpack`（$9.99）。

服务端测试模式：`APPLE_IAP_ALLOW_UNVERIFIED=1`（无根证书时自洽校验，订单标 `verified=false`；**生产必须关**）。

---

## 7. 常见问题

| 现象 | 原因/解决 |
|---|---|
| App 显示「连不上服务器」 | ① 服务端没起；② 地址不是 `192.168.x.x:18080`；③ 手机和 Mac 不同 Wi-Fi；④ Mac 防火墙拦截 |
| 后台地址打不开 | 用**手机浏览器**访问 Mac IP；`127.0.0.1` 在手机上指向手机自己 |
| 后台登录 401 | token 错了：学校 `demo-school-admin-token`；Admin 看 `data/admin-token.txt` |
| 收不到验证码 | 未配邮件通道：验证码只写服务端日志；本地用 `STUDENT_VERIFY_DEV=1` 会直接返回 |
| 内购没有「通过 App Store」 | 不是 Xcode Run 启动（`simctl`/Maestro 不带 StoreKit 配置）→ 走开发通道 |
| 模拟器中文变方框 | 换 iOS 27.2 的 iPhone 17 模拟器（旧 runtime 缺 CJK 字体） |
| 数据想重来 | 停服务 → 删 `onekey/data/`（或 `sqlite3 data/pivotpath.db` 清表）→ 重启会重新 seed |

---

## 8. 验收清单（10 分钟）

- [ ] 服务端 `/api/health` 返回 `ok:true` 与版本号
- [ ] iPhone App 能走完 onboarding
- [ ] 学校后台能登录、看到 Overview 的 DEMO DATA
- [ ] Roster 导 3 行 CSV，导出码；学生端输入 code 后变「已验证」
- [ ] Admin 后台能进配置中心，改一个 key 并看到发布单
- [ ] Xcode Run 下内购能弹出 Apple 购买框

---

## 9. 关键路径速查

```
服务端      onekey/run.sh                      → :18080
健康检查    GET  /api/health
学校后台    /school/login                       token: demo-school-admin-token
运营后台    /admin/os/login                     token: onekey/data/admin-token.txt
学生 API    /api/student/*                      （App 自动带 X-Device-ID）
支付回调    POST /api/payments/webhook/apple    （App Store Server Notifications V2）
```


---

## 10. 内容雷达（Content Intelligence Engine）

入口：`http://192.168.1.42:18080/admin/content/radar`（或从 `/admin` 首页点「内容雷达」）

### 10.1 加来源 → 抓取
页面顶部表单：来源名 + 类型（`rss` / `reddit` / `hn`）+ 地址
- `rss` 填 feed URL（如 `https://news.example.com/feed.xml`）
- `reddit` 填 `r/college`（抓公开 hot.json）
- `hn` 填关键词（HN Algolia 搜索）

点「立即抓取」→ 页面显示簇列表；点簇卡片「生成 5 个角度 →」。

### 10.2 选角度 → 生成 6 版 → 审批 → 推送
角度板：5 个角度（反常识/清单/对比/故事/热点评论），点「选这个角度」；
候选页：Reddit/X（或 LinkedIn/Email）各 3 版，显示 novelty/similarity/risk/S63 评审；
点「批准」→ 点「推入工作流」→ 生成 `scheduled_posts`（publish job）。

### 10.3 API（脚本/CI 用）
```
POST /api/admin/content/sources             {"name","type","url"}
POST /api/admin/content/trends/refresh
GET  /api/admin/content/trends?window=24h
POST /api/admin/content/clusters/{id}/angles
POST /api/admin/content/candidates          {"cluster_id","angle_id"}
POST /api/admin/content/candidates/{id}/generate {"platforms":["reddit","x"]}
POST /api/admin/content/candidates/{id}/approve {"variant_id"}
POST /api/admin/content/candidates/{id}/reject  {"variant_id","reason"}
POST /api/admin/content/candidates/{id}/push    {"variant_id","platform","subreddit"}
POST /api/admin/content/candidates/{id}/performance {"window":"24h","impressions":...}
```

### 10.4 规则（代码内强制）
- 来源只来自真实 items；LLM 不能新增 URL；
- 90 天 Memory 相似度 **>0.90 直接拒绝**；
- 未经人工批准不能推送；
- 灾难/政治/学校负面标 high risk。

---

## 11. Growth OS 发布（Reddit / X / Email）

### 11.1 Reddit（真直发）
```bash
# 1) reddit.com/prefs/apps 建 script app，拿 client_id/secret + refresh_token
curl -X POST http://127.0.0.1:18080/api/admin/growth/accounts/reddit \
  -H "Authorization: Bearer $ADMIN" -H 'Content-Type: application/json' \
  -d '{"mode":"user_app","username":"you","client_id":"...","client_secret":"...",
       "refresh_token":"...","default_subreddit":"college"}'
# 2) 测试连接（回填 karma/年龄）
curl -X POST http://127.0.0.1:18080/api/admin/growth/accounts/<id>/test -H "Authorization: Bearer $ADMIN"
```
- 直发：`/api/submit` → 回填 `live_url` 并验活；
- 限频：账号 24h ≤2、同 sub 7d ≤2；新号/karma<20 → 自动转 assisted + 养号待办。

### 11.2 X（OAuth2 PKCE）
1. 在 X Developer Portal 建 app，回调填 `http://<你的域名或IP>:18080/api/admin/growth/oauth/x/callback`；
2. 服务端启动前设 `X_CLIENT_ID=...`；
3. 浏览器打开 `http://<IP>:18080/api/admin/growth/oauth/x/start`（带 admin token）→ 授权 → 自动回调；
4. 之后 `publish/run` 会真发推并回填 `x.com/i/web/status/...`；失败自动 assisted。

### 11.3 Email（Resend）
```bash
RESEND_API_KEY=re_xxx NOTIFY_FROM="NotetoOffer <hi@yourdomain.com>" ./run.sh
curl -X POST http://127.0.0.1:18080/api/admin/growth/email/send \
  -H "Authorization: Bearer $ADMIN" -H 'Content-Type: application/json' \
  -d '{"to":"student@demo.edu","subject":"Weekly","body":"insight + action"}'
```
- 未配供应商 → **501**（不假装已发）；
- 自动过抑制名单 / 7 天 1 封 / 日上限，正文附退订说明；
- 记录：`GET /api/admin/growth/email/sends`。

### 11.4 社区/博主发现 + outreach
```
POST /api/admin/growth/discovery/scan   {"query":"internship","platforms":["reddit","hackernews"]}
POST /api/admin/growth/discovery/manual {"platform":"reddit","community":"r/college","contact":"mods@..."}
POST /api/admin/growth/discovery/feed   {"page_url":"https://blog.example.com/about"}
POST /api/admin/growth/outreach/draft   {"opportunity_id":"...","channel":"email","goal":"..."}
POST /api/admin/growth/outreach/{id}/send
```

---

## 12. 环境变量速查

| 变量 | 作用 |
|---|---|
| `PIVOTPATH_ADMIN_TOKEN` | 后台 admin token（否则首启生成 `data/admin-token.txt`） |
| `PIVOTPATH_SECRET_KEY` | 32 字节 hex，加密社媒凭证（否则用 `data/secret.key`） |
| `X_CLIENT_ID` | X OAuth2 客户端 ID（必填才启用 X 直发） |
| `X_OAUTH_BASE` / `X_API_BASE` | 测试/代理用，默认 twitter.com / api.x.com |
| `RESEND_API_KEY` + `NOTIFY_FROM` | 邮件真发送 |
| `REDDIT_USER_AGENT` | Reddit API 必带 UA |
| `REDDIT_PUBLIC_BASE` / `HN_API_BASE` | 发现/抓取的公开接口（测试可覆盖） |
| `STUDENT_VERIFY_DEV=1` | 开发模式返回验证码（生产必须关） |
| `APPLE_IAP_ALLOW_UNVERIFIED=1` | Apple 本地沙盒模式（生产必须关） |
| `GROWTH_EMAIL_TO` | （可选）Email 发布的默认收件人 |

---

## 13. 验收命令

```bash
cd server && go test ./... -count=1          # 15 包
bash qa/contract_test.sh /tmp/pp90            # 148 条
maestro --device <UDID> test qa/maestro/       # 8 条
```
