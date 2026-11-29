# Job source seed lists

- `seed_companies.json` — **测试用**，44 家真实公司（Greenhouse + Lever），启动时导入。
- `seed_companies.full.json` — **生产用**，490 家（来自公开 board 目录，按在招岗位数排序，
  已过滤 staffing/consulting/agency/recruit/talent）。默认不加载；运营可在后台
  「运营 → 岗位源 → 同步公开清单」配置 URL，或替换 `seed_companies.json`。

导入时每个 token 都会被探测；失效 token 会在「岗位源」页标记为 failed，不会上线。

格式：[{"name":"...","ats":"greenhouse|lever","token":"...","industry":"","open_roles":0}]
