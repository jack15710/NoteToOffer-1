# v7.1 r18 · 中文简历 → 英文简历（中文报告 + 英文简历）

- 日期：2026-11-16（r18）
- 主题：语言字段拆分（迁移 56）、P1 中文报告、中文简历 B1 清洗、P2 英文简历 + CJK/数字校验、iOS 模式切换。
- 结论：**中文输入 → 中文报告 → 确认 → 英文简历 → PDF/DOCX** 真实跑通；英文模式保持 `en/en` 不回归。
- 契约/需求：`ZH-TO-EN-MODE-v7.1.md`（用户已拍板：中文报告 + 英文简历、中文 UI、美国岗位）。
- 测试：`TEST-REPORT-v7.1.md` §19；证据：`qa/v71/r18-verification.json`。

## 1. 语言字段（迁移 56）

```sql
ALTER TABLE review_runs ADD COLUMN report_language TEXT NOT NULL DEFAULT '';
ALTER TABLE review_runs ADD COLUMN resume_language TEXT NOT NULL DEFAULT '';
```

- 只加列；旧 `output_language` 保留。旧行两列为空时读取回退 `output_language`（`GetReview/RunReview` 归一化）。
- `POST /api/resume/reviews` 接受 `report_language`、`resume_language`；缺省回退 `output_language`。
- 写库时 `output_language` 写 **resume 语言**（历史列语义 = 最终产物），旧客户端/旧报表读到的仍是 `en`。
- 规则（`internal/resume/language.go`）：
  - 中文模式：`report_language=zh`、`resume_language=en`；
  - 英文模式：`en/en`；
  - 报告只接受 `zh|en`；当前产品最终简历只有 `en`，其它值归一为 `en`（字段保留多语言扩展）；
  - `zh` 报告强制 `resume=en`。
- 报告 API（`GET /api/resume/reviews/{id}`）返回 `report_language`、`resume_language`、`output_language`（兼容）。
- iOS `V71Review` 解码两字段；生成请求带 `resume_language`（旧 `output_language` 同时发）。

## 2. P1 中文报告

- 提示词语言规则变量化：`{{REPORT_LANGUAGE}}`、`{{REPORT_LANGUAGE_CODE}}`、`{{RESUME_LANGUAGE}}`、
  `{{REPORT_LANGUAGE_RULES}}`（`BuildP1InputForLanguage`）。
- zh 模式：所有报告自然语言值简体中文（五席意见/observations/score_basis/findings/questions/
  interview_preparation/scorecard/synthesis/limitations/keyword_plan/structure）；JSON keys/enums 仍英文；
  `context.output_language="zh"`。
- **`operation.replacement_text` 始终英文**；`target_text_head` 仍逐字来自中文 unit；
  `reason/missing_facts/question` 是报告值 → 中文。
- 中文简历特有规则（写进 prompt）：
  - 照片/性别/出生/婚姻/政治面貌/籍贯/民族/身份证/身高体重 → 美国简历不出现；
    `PREPROCESSING_NOTES` 已处理的不要在 findings 里重复；
  - 中式 ownership：参与/协助/配合 ≠ led/owned/drove；负责需 scope 支持；
  - 日期 `2023.09/至今` → `Sep 2023/Present`（P2 执行，P1 可给格式 finding）；
  - 数字单位 `万/亿/元` 必须可溯源转换（5万→50,000；1亿→100,000,000/100M），不造换算/币种；
  - 公司/学校英文名：有官方名用官方名，否则拼音+通用描述，**只用一个版本**；无英文名标 requires_confirmation；
  - GPA/学历：百分制/4.0/5.0 需候选人确认，不自动换算、不造 4.0 等价；
  - 中式自我评价套话 → 换成有证据的事实或删除。
- 校验（只 warning，不失败）：`ValidateReviewLanguages` 写 `validation.report_language/resume_language/
  warnings/replacement_text_cjk`；zh 报告中文比例过低、或英文简历模式下 replacement_text 含 CJK 会提示。
- 旧库 active prompt body 没有语言变量时：运行时追加 `LANGUAGE OVERRIDE (r18)` 段落；
  启动时只升级“仍逐字等于 r17 默认正文”的 P1/P2 行（校验 sha256，后台编辑过的正文不动）。

## 3. 中文简历 B1 清洗

- `stripChinesePII`（`internal/resume/preprocess.go`）整行移除：照片/免冠照/证件照、性别、出生年月/出生日期/生日、
  年龄、婚姻状况/婚姻、政治面貌、籍贯、民族、身份证、身高/体重、户口。
- 只按“标签+冒号/整行标签”匹配，**不误删**“性别研究”“照片墙项目”等正文；学历/经历一行不动。
- 联系方式（手机/邮箱/现居）保留：现有抽取写 `resume_profiles`，不进 P1 units。
- notes 记录：`removed Chinese-resume sensitive fields (US resumes omit): …`；
  `中文简历：日期/单位归一留给 P2（2023.09→Sep 2023；5万→50,000；亿→100M）…`；
  姓名若为中文：`profile.name 为中文名：生成英文简历前需用户确认拼音/英文名（系统不自动翻译）`。
- 姓名：服务端 `StartRewrite` 在英文简历模式下若 `profile.name` 含汉字 → **422 明确提示**，不自动音译；
  iOS 清洗页同样黄色提示并禁用「继续评审 / 确认修改」。

## 4. P2 英文简历 + 校验

- `TARGET.language = review.resume_language`（默认 en），`constraints.date_style = "Mon YYYY (e.g., Sep 2023); Present"`。
- P2 提示词新增 §4.4 中文源规则：日期（2023.09→Sep 2023、至今→Present）、数字单位（5万→50,000、亿→
  120,000,000/120M、80余家→80+）、参与/协助 ≠ led/owned、了解 ≠ proficient、公司/学校/职位一个英文名、
  GPA 不换算、不新增签证/身份/薪资、中文隐私字段不复现、中式套话不升级。
- 英文-only 检查（后端确定性）：`FindCJKResidue` 扫 `renderResumeText(resume)`（Han/CJK 标点/假名/韩文/全角）；
  命中 → `status=needs_attention` + warning `cjk_remains`（**不硬失败、不退款**），
  `validation.cjk_residue/cjk_warnings`，结果页可见可改。
- 数字：`numbers.go` 增加 `亿=100,000,000`；5万/亿转换可溯源不警告；不可溯源/约数仍 warning。
- 导出 PDF/DOCX 仍英文（服务端渲染不变）。

## 5. iOS

- 输入页模式段选：`中文简历 → 英文简历` / `English resume`；显示「报告语言：中文/English · 最终简历：English」。
- 中文模式传 `report_language=zh, resume_language=en`；英文模式 `en/en`；旧 `output_language` 兼容同发。
- 报告页保留现有中文 UI 标签；中文报告顶部「报告中文 · 最终简历英文」标记。
- 结果页英文简历；顶部「最终简历：English（美国岗位）」；数字 warning/编辑入口不变。
- 清洗页中文姓名提示（不自动翻译）；模板页显示最终简历语言。
- QA 深链（仅 env）：`PP_V71_INPUT=1` 输入页；`PP_V71_MODE=en`；`PP_V71_PREFILL_TEXT/ROLE` 预填；
  `PP_V71_REVIEW_ID` 报告页；`PP_V71_REWRITE_ID` 结果页。

## 6. API 变更清单

| 端点 | 变更 |
|---|---|
| `POST /api/resume/reviews` | 新增 `report_language`、`resume_language`；缺省回退 `output_language`；响应不变（202 + review_id） |
| `GET /api/resume/reviews/{id}` | 新增 `report_language`、`resume_language`（+ 旧 `output_language`） |
| `POST /api/resume/reviews/{id}/generate` | 新增 `resume_language`；缺省用 review 行 / `output_language` |
| `GET /api/resume/rewrites/{id}` | 新增 `resume_language`（结果页标注） |
| `POST /api/resume/diagnostics` | 与主评审一致接受两语言字段（体检报告也可中文） |

## 7. 边界 / 未做

- 不做其它语言（字段/归一化留扩展；当前 resume 固定 en）。
- 不做 OCR；扫描件仍 422。
- 不重做邀请制/付费（r17 原样）；不合并学生模式；不碰漏斗/事件表。
- P1 模型仍可能偶发不遵守“replacement_text 英文”（本轮 4 份样本中 1 份 11 条草稿含中文），
  已用 `validation.replacement_text_cjk` warning 暴露；P2 会按中文源规则翻译并做 CJK 检查。
- 中文姓名不自动音译：用户必须填写拼音/英文名（服务端 422 + iOS 提示）。

---

## 8. r18b 复核修复（2026-11-17）

用户复核发现两个必须修的质量问题，本包修复：

### 8.1 匿名机构被具体化

- 规则：源 unit 含「某高校/某大学/某公司/某集团/某银行/某医院/某单位/某学校/某企业」或
  「（虚构）/(虚构)/虚构」= **匿名机构**。
  - P1 不得把它当真实机构、不得在 findings/questions/replacement_text 里展开成具体校名/公司名；
  - P2 必须保持泛化：`杭州某高校 → a university in Hangzhou`；
    `上海某公司（虚构） → a company in Shanghai`（可带行业，但不得出现具体专名）；
  - 没有任何官方英文名时**不得发明**英文品牌/法定名。
- P1 prompt：Section 1 新增 `ANONYMIZED ORGANIZATIONS` 规则 + 最终校验项；
  `validation.anonymized_entity_warnings` 检测 replacement_text 里的具体机构名（warning，不失败）。
- P2 prompt：Section 2 操作规则 + §4.4 匿名机构规则 + 自检项；新增 warning code
  `anonymized_entity_rewritten`。
- **确定性安全网** `GenericizeAnonymizedEntities`：P2 输出后，只对匿名 unit 的
  organization/institution 与 summary/bullets/details/items 文本做泛化替换：
  - 具体公司 → `a company in <city>`；具体学校 → `a university/college/institute in <city>`；
  - 保留日期/职位/学历/数字/项目经历，不碰真实机构；不调用模型；
  - 记录 `validation.anonymized_entity_changes` + info warning `anonymized_entity_genericized`；
  - 若泛化后仍有具体名（安全网未覆盖）→ `needs_attention` + high warning
    `anonymized_entity_specific`。
- 陈宇真实重跑（1 次 P2，DeepSeek）：模型仍从 P1 旧草稿带出 3 个具体公司名，安全网泛化为
  `a company in Shanghai` ×2 + `a company in Hangzhou`；学历由模型输出
  `a university in Hangzhou`。最终 status=done、无具体校名/公司名、无 CJK、
  50,000 / Sep 2023 / Projects 均在，PDF/DOCX 可开。
- 第一次重跑（安全网前）`rw_27172c6b127767ea` 被校验正确判为 `needs_attention` +
  `anonymized_entity_specific`（3 家公司名），作为“检测生效”的证据保留。

### 8.2 用户面暴露 `ver_...`

- 结果页原来显示「已生成 ver_ca...」；r18b 改为「完整简历已生成 · 新版本 vN」，
  N 来自 `/api/resume/history` 的 `review_rewrite` 版本数（沿用 r15 is_master/version 线），
  历史接口失败时退化为「完整简历已生成」；**任何内部 `ver_` ID 不再展示**。
- iOS UI 测试新增断言：结果页不出现含 `ver_` 的文本；`V71ZhToEnUITests` 3/3 passed。

### 8.3 周敏 replacement_text 中文（可选重跑）

- r18 原样本有 11 条 replacement_text 含中文（模型偏差，已 warning）。
- r18b 用新 prompt 重跑 1 次 P1（`rv_fa6ad47ec5f393fe`）：**replacement_text 中文 0 条**，
  五席 5/5、15 findings、10 questions、14 ops（8 ready / 6 requires / 0 blocked）、
  面试准备 3、分数 68.5→74.8；中文报告 111/111，target_text_head 中文 12/14。
- 因此 4/4 样本现在都是“报告中文 + replacement_text 英文”的干净结果；r18 原 11 条
  warning 保留为历史记录（`qa/v71/r18-verification.json`），r18b 结果见
  `qa/v71/r18b-verification.json`。

### 8.4 重跑 / 验证

- DeepSeek：陈宇 P2 重跑 2 次（第 1 次模型仍具体化 → 校验 needs_attention；第 2 次安全网生效 →
  done），周敏 P1 重跑 1 次（done）。总计 24 calls / **$0.6189**（含 r18 的 20 calls）。
- `go test ./...` 全绿（新增 anonymize 5 个测试函数）；iOS `BUILD SUCCEEDED`；
  `V71ZhToEnUITests` 3/3 passed；截图更新 `docs/v71-en-result.png`（不显示 ver_，显示新版本 vN）。
- 包：`work/PivotPath-v7.1-core-20261116-r18b.zip` + `.sha256`；
  干净库 schema 56 / 0 账号 / 0 key / config 83 / prompt 54。
- Prompt 默认正文再次升级（只升级仍等于历史默认的 active body）：
  P1 `2df1a45b26e88b5a`、P2 `bd1ac5b8939c2168`；旧 checksum 链 r17/r18 都支持。
