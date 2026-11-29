# Job source seed lists

- `seed_companies.json` — **测试用**，44 家真实公司（Greenhouse + Lever），启动时导入。
- `seed_companies.full.json` — **生产用**，490 家（来自公开 board 目录，按在招岗位数排序，
  已过滤 staffing/consulting/agency/recruit/talent）。默认不加载；运营可在
  「运营 → 岗位源 → 生产种子清单」按 **全量 / 本页 / 选中** 加载：
  直接写成 enabled 的 job_sources（不逐家探测），同 type+token 已存在则跳过（幂等），
  写 admin_audit 后后台按 8 路并发 ingest 新加载的公司（单源失败隔离）。
  也可继续用「同步公开清单」配置 URL，或替换 `seed_companies.json`。

启动时导入 `seed_companies.json` 会逐家探测；失效 token 会在「岗位源」页标记为 failed，不会上线。
生产种子清单的加载不探测（数据来自已确认 live 的公开目录），抓取结果仍会逐源记在 ingest 报告里。

格式：[{"name":"...","ats":"greenhouse|lever","token":"...","industry":"","open_roles":0}]
