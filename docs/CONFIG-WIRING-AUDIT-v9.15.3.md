# 配置接线审计 v9.15.3（后台配置 → 服务端生效）

> 触发：用户反馈「配置端和业务端没接线，改完不生效」。本文件逐个配置域核对：
> 写入口 → 存储 → 服务端读取点 → 是否热更 → 本轮实测/修复。
> 结论：**AI/Prompt/额度/内容/计划/渠道本来已接线；产品域的「价格、流程开关、模板」此前是假入口，本轮已改真或如实下线。**

## 1. 审计表

| 配置域 | 后台写入口 | 存储 | 服务端读取点 | 热更 | 状态 |
|---|---|---|---|---|---|
| 模型库 | 平台 → AI 模型与路由（行内保存） | DB `wf_models` | `llm.resolveRoute` 每次调用查 DB | ✅ | **实测**：S12 绑定 GLM-5.3 后，下一次流式试跑 `llm_calls.model=glm-5.3`（未重启） |
| 节点绑定（逐节点覆盖） | 平台 → 产品数据流 → 节点下拉 | DB `wf_node_models` | 同上（`UPPER(node_id)` JOIN） | ✅ | **实测**；绑定不存在的条目直接 400；下拉选「继承全局默认」清除覆盖 |
| API Key（模型行直填） | 平台 → AI 模型与路由 → 模型行「API Key」 | DB `wf_models.api_key`（明文，界面不回显） | `resolveRoute` / `routeFromDBModel` / `testModel`：env 优先，取不到用 DB Key | ✅ | **实测**：只存 DB Key（env 未设置）→「试发」真实返回；页面/日志不回显；留空保持、勾选清除、粘进 env 栏自动转存 |
| **全局默认绑定（唯一，所有业务线共用）** | 平台 → 产品数据流（每条线页面显示同一份） | DB `wf_global_default` | `resolveRoute` 0.5 步：未绑定节点继承 | ✅ | **实测**：全局默认设 GLM-5.3 → S12 试跑 `model=glm-5.3`；逐节点改回 flash → `glm-5.3-flash`；清绑定 → 回到 GLM-5.3 |
| Prompt 槽位 | 平台 → Prompt | `config/prompts/sX.json` | `cfg` 装配时逐次读 | ✅（atomicConfigWrite → ForceReload → 失败回滚） | 代码路径 |
| 免费额度 / 学生价 / 验证门槛 | 产品 → SKU 与权益（发布单） | DB `config_parameters` | `student.quota/verify` 每次读 DB | ✅ | **实测**：发布 `student.verify.required_for_discount=false` 后，未验证设备直接下单成功 |
| **付费墙/SKU 价格** | 产品 → SKU 与权益（**本轮新增调价表单**，双签） | `server.json pricing.table` | 付费墙 handler + `commerce.SKUs` 闭包逐次读 cfg | ✅ | **实测**：pro_quarterly 29.7→19.9 后，`/api/paywall/config` 与 mock 下单价格立即变 19.9；同一签署人被拒 |
| **灰度 / 模块开关** | 产品 → 用户流程（**本轮新增开关表单**） | `server.json deepdig.screening_enabled / deepdig.roundtable.rt_live_enabled / flags.*` | screening / roundtable / 模块路由逐次读 cfg | ✅ | **实测**：`screening_enabled=off` → `/api/deepdig/screening/resumes` 404；`on` → 200（未重启） |
| 内容来源 / 抓取 | 运营 → 内容 | DB 来源表 | contentintel 抓取任务 | ✅（DB） | v9.15.2 走查覆盖 |
| 运营计划 + 8 模板 | 运营 → 运营计划 | DB `ops_plans` | opsplan 调度 | ✅（DB） | v9.15.2 走查 + 本轮 8 模板断言 |
| 任务 | 运营 → 任务 | DB | 任务执行器 | ✅（DB） | — |
| 渠道账号 | 平台 → 渠道账号 | DB | growthos 发布 | ✅（DB） | — |
| 实验 | 产品 → 实验 | DB `admin2 experiments` | **无业务分流读取** | — | **假入口**：页面已如实标注「仅登记，不参与线上分流」 |
| 模板排序/可见性 | 产品 → 模板与资产（旧发布单） | `config_parameters template.*` | **无 reader**（模板清单在 iOS 内置） | — | **假入口已移除**：页面改为如实只读 + 真实使用量 |
| 旧流程开关 `flow./gate./paywall.*` | 产品 → 用户流程（旧发布单） | `config_parameters` | **无 reader**（键也未注册，发布单会 NOT_FOUND） | — | **假入口已替换**为上面的真实开关 |
| `org_code.pro_days` / `campus_crew.pro_days` | 参数表 | `config_parameters` | 兑换实际读 `campus_programs.pro_days` | — | 死参数（保留待接线，报告标注） |

## 2. 本轮修复

1. **调价真生效**：新增 `POST /admin/product/pricing/save`（产品页表单）——写 `server.json pricing.table`，
   原子写 + 热重载 + 审计 + 双签（Product/Finance 两个不同签署人）；付费墙与下单立即用新价。
2. **流程/灰度开关真生效**：新增 `POST /admin/platform/gate/save`——写 `deepdig.screening_enabled`、
   `deepdig.roundtable.rt_live_enabled`、`flags.*`；请求处理立即按新值。
3. **绑定校验**：`POST /admin/platform/flow/bind` 现在校验 `wf_models` 存在且启用，否则 400（此前静默回退）。
4. **移除假入口**：模板页的 `template.*` 发布单、流程页的 `flow./gate.*` 发布单、实验页的「建了就会分流」暗示，
   全部改成如实说明；参数发布单 key 改成已注册参数下拉（不会再 NOT_FOUND）。
5. 后台表单统一 AJAX 提交（不刷新/不回顶/就地替换/错误信息 toast）。

## 2.5 全局默认 / 节点绑定的最终设计（v9.15.3，按用户口径）

- **只有一个全局默认绑定**，所有业务线共用；数据流页每条业务线显示的「全局默认绑定」是**同一份只读内容**，改在同一个控件里。
- 存储：`wf_global_default(id=1, model_id)`（DB，热更，随时可改）。
- 优先级（页面「当前生效」与实际调用同一顺序）：
  1. 逐节点绑定 `wf_node_models`（节点下拉可覆盖）
  2. 全局默认 `wf_global_default`
  3. `server.json workflow.nodes` 节点绑定（旧配置，仅兼容）
  4. `server.json workflow.defaults` 默认（旧配置，仅兼容）
  5. 都没有 → 调用硬报错（不伪造）
- `/api/admin/workflow` 的 `effective.*.from` 同步为 `db_node | global | node | default | legacy`；
  页面「当前生效」与服务端 `resolveRoute` 同序，保证「显示=实际」。
- 已删除按业务线绑定（`wf_line_defaults` / `wf_node_lines`）与「批量绑定整条线」入口，减少复杂度。
- AI 模型库页展示同一全局默认 + 每个模型的逐节点绑定数，并可直接改全局默认（同一 handler / 同一行数据）。

## 3. 复现命令（可在任意新包上验证）

```bash
# 1) 调价 → 付费墙立即变价（无需重启）
curl -s -X POST http://127.0.0.1:18080/admin/product/pricing/save -H "Authorization: Bearer $TOKEN" \
  -d 'id=pro_quarterly&price=¥19.9&price_num=19.9&actor=product&approver=finance'
curl -s http://127.0.0.1:18080/api/paywall/config | python3 -c "import json,sys;print([(t['id'],t['price_num']) for t in json.load(sys.stdin)['data']['table'] if t['id']=='pro_quarterly'])"

# 2) 关投递预演 → 端点 404；再开 → 200
curl -s -X POST http://127.0.0.1:18080/admin/platform/gate/save -H "Authorization: Bearer $TOKEN" \
  -d 'key=screening_enabled&value=off&actor=ops'
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18080/api/deepdig/screening/resumes -H "Authorization: Bearer $USER_TOKEN"

# 3) 全局默认 → GLM-5.3（所有业务线共用；未绑定槽位立即继承）
curl -s -X POST http://127.0.0.1:18080/admin/platform/flow/global-default -H "Authorization: Bearer $TOKEN" \
  -d "line=resume&model_id=wm_智谱___GLM-5.3"
curl -s "http://127.0.0.1:18080/api/admin/workflow" -H "Authorization: Bearer $TOKEN" | python3 -c "import json,sys;print(json.load(sys.stdin)['data']['effective']['s12'])"
# 4) 逐节点覆盖：S12 绑 flash → effective 变 db_node；下拉选「继承全局默认」→ 回 global
```
