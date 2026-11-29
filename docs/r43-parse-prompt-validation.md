# r43 解析提示词验证（DeepSeek 真实调用）

- 日期：2026-11-20
- 方式：本地 r41 server 的 `POST /admin/platform/ai/models/probe`（模型条目 `wm_DeepSeek___Chat`），把 `resume_parse_en.txt` + fixture 作为 prompt 发送；**未改服务端代码**。
- 目的：在写 Go 解析器之前，先验证「只抽取不改写」的提示词能否稳定输出 `us_resume_1.0`。

## 1. 结果

| fixture | 语言 | latency | tokens in/out | 成本 | JSON | sections | 关键校验 |
|---|---|---:|---:|---:|---|---|---|
| `standard_en.txt` | en | 4,493ms | 3,736 / 989 | ¥0.0067 | ✅ | summary, experience, projects, education, skills, certifications, awards, languages | 经历 2 段 4 bullet；project 2 bullet；GPA 3.8/4.0；metrics 7 |
| `standard_zh.txt` | zh | 3,601ms | 3,667 / 848 | ~¥0.006 | ✅ | summary, experience, projects, education, skills, awards, languages | 蚂蚁 3 bullet；字节 1 bullet；复旦 bachelor；中文原文保留；`name_en` 空（正确，不音译） |
| `messy_columns.txt` | en | 3,438ms | ~3,600 / ~850 | ~¥0.006 | ✅ | experience, education, skills, certifications | 从「日期/职位/公司」错序文本重建 2 段经历，各 2 bullet；NYU 2015–2019 |
| `not_resume.txt` | en | 1,890ms | 3,439 / 157 | ~¥0.004 | ✅ | 0 | 正确返回 `warnings=[{code:"not_resume"}]`，sections 空，未编造 |

- 单次成本约 **¥0.006–0.007**（约 $0.001），可忽略。
- 三次都**没有**编造公司/日期/学历；中文 fixture 的 `name_en` 保持空，符合“不自动音译”。

## 2. 样例（英文 fixture 摘要）

输入：`Stripe — Software Engineer / Jun 2022 – Present / 3 bullets`、`Plaid intern / 1 bullet`、`Ledger Lens project / 2 bullets`、`UC Berkeley B.S. CS 3.8/4.0`。

输出（节选）：

```json
{"schema_version":"us_resume_1.0","language":"en",
 "contact":{"full_name":"Alex Chen","headline":"Backend Engineer","email":"alex@example.com",
   "location":{"city":"San Francisco","state":"CA","country":"US"},
   "work_authorization":{"status":"unknown","requires_sponsorship":null,"note":""}},
 "sections":[
  {"type":"summary","heading":"SUMMARY","text":"Backend engineer with 4 years building payment systems for high-growth fintech companies."},
  {"type":"experience","heading":"EXPERIENCE","entries":[
    {"entry_key":"E1","company":"Stripe","title":"Software Engineer","location":"San Francisco, CA",
     "employment_type":"full_time","start":"2022-06","end":"present","current":true,
     "bullets":[
      {"text":"Built a fraud scoring service handling 1.2M requests/day, cutting chargebacks by 18%.",
       "metrics":[{"raw":"1.2M","kind":"count"},{"raw":"18%","kind":"percent"}]},
      {"text":"Led migration from a Rails monolith to 6 Go microservices, reducing p99 latency by 40%.",
       "metrics":[{"raw":"6","kind":"count"},{"raw":"40%","kind":"percent"}],"skills":["Rails","Go"]},
      {"text":"Mentored 3 junior engineers and ran the weekly design review.",
       "metrics":[{"raw":"3","kind":"count"}]}]}]},
  {"type":"education","heading":"EDUCATION","entries":[
    {"entry_key":"ED1","institution":"University of California, Berkeley","degree":"B.S.",
     "degree_level":"bachelor","major":"Computer Science","gpa":"3.8","gpa_scale":"4.0",
     "start":"2018","end":"2022","coursework":["Data Structures","Operating Systems","Databases"],
     "honors":["Dean's List (2019, 2020)"]}]}]}
```

## 3. 样例（中文 fixture 摘要）

```json
{"language":"zh",
 "contact":{"full_name":"陈宇","name_en":"","email":"chenyu@example.com","phone":"138-0000-0000",
   "location":{"city":"上海","state":"","country":"CN"}},
 "sections":[
  {"type":"experience","heading":"工作经历","entries":[
    {"entry_key":"E1","company":"蚂蚁集团","title":"后端工程师","start":"2022-06","end":"present",
     "bullets":[
      {"text":"负责风控规则引擎，日均处理 800 万次请求，将误拦截率降低 12%。",
       "metrics":[{"raw":"800 万","kind":"count"},{"raw":"12%","kind":"percent"}]},
      {"text":"主导单体服务拆分，拆分为 5 个微服务，发布耗时从 25 分钟降至 6 分钟。","metrics":[{"raw":"5","kind":"count"},{"raw":"25 分钟","kind":"time"},{"raw":"6 分钟","kind":"time"}]},
      {"text":"指导 2 名应届生完成支付网关改造。","metrics":[{"raw":"2","kind":"count"}]}]},
    {"entry_key":"E2","company":"字节跳动","title":"后端开发实习生","start":"2021-05","end":"2021-08",
     "bullets":[{"text":"参与推荐日志链路优化，将写入延迟降低 30%。","metrics":[{"raw":"30%","kind":"percent"}]}]}]},
  {"type":"education","heading":"教育背景","entries":[
    {"entry_key":"ED1","institution":"复旦大学","degree":"本科","degree_level":"bachelor",
     "major":"计算机科学与技术","gpa":"3.7","gpa_scale":"4.0","start":"2018","end":"2022"}]}]}
```

## 4. 结论

- 提示词可进入实现：下一步只需在 Go 侧做 **JSON 校验 + sections 扁平化成 units + 行号计算 + 快照去重**。
- 未发现需要改 schema 的问题；`projects` 的 `Stack:` 行被当作 bullet（可接受，P2 会把它当技术栈候选）。
- 建议把本文件的三组输入/输出固化为 `resume_parse_test.go` 的 golden fixture（不依赖网络），用录制输出做回归；真实调用只在手动验收时跑。

## 5. 复现命令

```bash
TOKEN=$(cat ../PivotPath-v7.1-core-20261118-r41/onekey/data/admin-token.txt)
python3 - <<'PY' > /tmp/probe_body.json
import json
p=open('server/internal/resume/prompts/resume_parse_en.txt').read()
r=open('server/internal/resume/testdata/parse/standard_en.txt').read()
p=p.replace('{{LANGUAGE_HINT}}','The resume is in English.').replace('{{RESUME_TEXT}}',r)
print(json.dumps({"id":"wm_DeepSeek___Chat","prompt":p},ensure_ascii=False))
PY
curl -s -X POST http://127.0.0.1:18080/admin/platform/ai/models/probe \
  -H "Authorization: Bearer $TOKEN" -H 'content-type: application/json' \
  --data-binary @/tmp/probe_body.json
```
