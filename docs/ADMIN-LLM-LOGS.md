# 后台 · LLM 调用查看（r99）

> 入口：管理后台 → **平台 → LLM 调用**，或直接访问 `http://127.0.0.1:18080/admin/os/llm-logs`
> 只读页面，不提供任何写操作；用于排查「模型到底收到了什么、又回了什么」。

## 1. 数据从哪来

每次真实模型调用（含重试的每一次 attempt）由 `internal/llm.CallLogger` 成对落盘：

```
onekey/data/llm_logs/YYYY-MM-DD/
  {HHMMSSmmm}_{slot}_a{n}_body.json   请求体（可直接 curl --data @ 复现）
  {HHMMSSmmm}_{slot}_a{n}_res.json    结果元数据 + content（完整输出）
```

- `a0/a1` = 第几次 attempt；
- 密钥**只出现脱敏掩码**（`Bearer sk-7f2****dca0`），curl 命令里用 `$LLM_API_KEY` 占位；
- 保留期由 `server.json → model.llm_log` 控制：`enabled`（默认开）、`keep_files`（当天上限，默认 200）、`keep_days`（按天目录保留，默认 14），写日志时自动裁剪。

## 2. 页面能做什么

| 功能 | 说明 |
|---|---|
| 按日期筛选 | 默认最新一天，下拉列出所有有留证的日期 |
| 按槽位筛选 | 模糊匹配，如 `P1_REVIEW`、`P2_REWRITE_ZH` |
| 只看失败 | `http_status != 200` 或截断/error 的行 |
| 列表字段 | 时间 / 槽位 / 模型 / 耗时 / 入 token / 出 token / 输出字符 / 结果（OK·FAIL + finish_reason） |
| 详情页 | ① 请求全文（格式化 JSON）② 响应正文 content ③ 响应元数据（tokens/耗时/http_status/curl） |

## 3. 典型排查路径

| 现象 | 先看什么 |
|---|---|
| 评审/生成失败 | 列表筛「只看失败」→ 详情看 `http_status` / `finish_reason` / 响应正文里的 error |
| 输出被截断 | `truncated=true` 或 `finish_reason=length`；对比 `content_chars` 与预算 |
| 模型「编了」不该出现的东西 | ① 请求里看 prompt 是否把内部注解/禁用词整串发给了模型；② 响应正文定位具体行 |
| 关键词没落地 | 结合 `[resume] rewrite <id> keyword_backfill=…` 服务端日志与响应正文里的 skills 段 |
| 成本异常 | `llm_calls` 表按 slot 聚合（tokens/成本），页面只做原文层 |

## 4. 与其它入口的关系

- `llm_calls` 表：结构化审计（tokens/成本/耗时/ok/trace_id/biz_type），适合统计；本页面适合**看原文**。
- `data/server.log`：业务过程日志（如 `[resume] rewrite … validate failed: …`）。
- `data/traces/`：数据动线步骤树（失败步骤带 `函数/file:line`）。
- `data/parse-fails/`：结构化解析被拒时的原文（当前为空表示没有此类失败）。

## 5. 安全

- 页面走管理后台登录态（cookie）或 `Authorization: Bearer <admin-token>`；
- `base`/`date` 参数做目录穿越校验（拒绝 `/`、`\`、`..`）；
- 不回显任何明文密钥。
