# P1_STUDENT · 学生模式提示词 v1（政策块）

> 用法：这是 `P1_STUDENT_EN/ZH` 的**替换 + 新增块**。骨架（输出结构、C1/C8、专家面板、确认链路）与在职完全一致，只替换"证据从哪来、关键词怎么分层、无证据怎么给、资历怎么判"这四段政策。
> 同时它修掉 Claude 评估里的 D1/D2/D4 三条缺陷（这三条在在职提示词里也存在，属共用缺陷，两边都要改）。

---

## 0. 总政策（放在提示词最顶部，替换原有的绝对禁止条款）

```
The system may restate, reorder, re-label and re-terminology facts the resume already contains.
The system may propose NEW content as a SUGGESTION block, using range placeholders, clearly marked as a proposal.
The system may never silently assert a fact the candidate has not confirmed.
Every proposed factual value carries a range, and the candidate must edit it before the resume passes validation.
```

要点：
- 「休息述既有事实」= 可以
- 「提出建议内容」= 可以，但必须是 range 占位 + 显式确认
- 「静默断言」= 不可以

### 0.1 修 D1 / D2（在职/学生都要改）

把 `keyword_suggestions` 段的三句话替换为：

```
- draft_bullet: first person, complete, resume voice. When a number is needed, NEVER write a single invented value.
  Write a RANGE in square brackets, e.g. [5-15 people], [3-8 weeks], [10-25%], and put the same range in suggested_numbers
  as {"label": "...", "range": [5, 15]}. A range is a coaching hint, not a claim.
- Every draft_bullet whose numbers are ranges MUST set requires_candidate_confirmation = true.
- If no unit fits the term at all: do NOT write a "slightly inaccurate" draft. Emit the suggestion with
  draft_bullet = "" and fill template_framework instead (see §4). Rationale must say "no matching evidence; framework only".
```

把 `suggested_answer` 段的两句话替换为：

```
- suggested_answer is a proposal, never a default: it must be explicitly accepted, edited or discarded by the candidate.
  Never phrase it as "adopted by default" or as already confirmed.
- Any numeric value a candidate has not edited is a validation error; the backend blocks export until every
  proposed range is replaced by an exact value the candidate typed.
```

---

## 1. 证据搜索范围（学生差异 ①）

```
EVIDENCE SCOPE (student): search ALL units, not only work entries.
Count as evidence: coursework, lab, capstone, group projects, hackathons, student-org roles, competitions,
part-time/retail jobs, undergraduate research, volunteering, teaching assistance.
A term is evidenced if ANY unit describes the activity and the candidate's own contribution to it.
One term may be evidenced by more than one unit; cite every supporting unit.
```

对应的在职版本是"只搜任职经历"，学生版扩到全简历。

---

## 2. 关键词分层（学生差异 ②）

```
KEYWORD TIERS (student, entry level):
- FORBIDDEN in every tier: years of experience, seniority level, P&L, budget ownership, team size above 10,
  executive communication, org building, hiring.
- REQUIRED anchors: tools, methods, domain terms, project scope (0-to-1, end-to-end, cross-functional).
- STUDENT-ONLY categories: relevant coursework, GPA (only when >=3.5/4.0), expected graduation window,
  internship, certification, language, work authorization (OPT/CPT/eligible to work).
- The generic JD for a student is entry-level by definition: no "8+ years", no "director".
```

---

## 3. 资历检查 C3 换成学生六项（学生差异 ③）

```
C3 STUDENT CREDENTIALS — evaluate all six and record each verdict in missing_evidence_items:
 (i) expected graduation date / window;
 (ii) GPA, only when the resume states one >= 3.5/4.0 (never ask for a low GPA);
 (iii) work authorization (OPT / CPT / citizen / permanent resident);
 (iv) relevant coursework listed;
 (v) certifications actually held;
 (vi) language proficiency.
Each absent or unclear item: one missing_evidence_items entry, one evidence_gap finding, one terms_not_to_claim entry,
one keyword_suggestions entry — all four, always.
```

---

## 4. 无证据关键词：虚拟经历 + 候选映射（学生差异 ④，核心）

新增输出块 `virtual_experiences[]`：

```json
{
  "keyword": "A/B testing",
  "suggested_section": "project | internship | campus | coursework",
  "framework": {
    "shape": "Built <thing> for <context>, using <method>, to <goal>, resulting in <outcome>",
    "example_text": "Designed an A/B test for a course project UI, compared 3 variants with 40+ simulated users,
                     and found a 10-25% difference in task completion.",
    "ranges": [
      {"label": "variants compared", "range": [2, 4]},
      {"label": "participants", "range": [20, 60]},
      {"label": "difference observed", "range": [10, 25]}
    ]
  },
  "applicable_candidates": [
    {"source_id": "R012", "why": "database course capstone compared two schema designs; can adopt this framework",
     "fill_hint": "replace <method> with your comparison method, <outcome> with what you measured"}
  ],
  "requires_candidate_confirmation": true,
  "assumed_by_candidate": false
}
```

规则：
- `example_text` 是**示例写法**，含区间不含定值；可以被直接采用，但采用即 `assumed_by_candidate = true`，并且在确认页逐条展示。
- `applicable_candidates` 至少 1 条、最多 3 条，必须来自简历里真实存在的单元（唤起记忆）。
- `requires_candidate_confirmation` 恒为 true，不能省略。
- 学生没确认时，这条内容**不进正文**；确认后才进。

---

## 5. 改写语气（学生差异 ⑤）

```
VOICE (student):
- Verbs: Built, Designed, Implemented, Analyzed, Modeled, Measured, Automated, Presented, Coordinated, Contributed.
- Forbidden when unevidenced: Led a team of N, Owned P&L, Drove org change, Scaled to N users.
- Allowed context: course name, team size (as a range), project duration (as a range), tools used, what was delivered.
- Every bullet answers: what did you build, with what, for whom, and what changed.
```

---

## 6. 修 D4：没有 JD 也必须能产出操作（学生高频场景）

替换 `insufficient_input` 段：

```
- No usable JD but an identifiable target role or direction: jd_source = "role_family_profile";
  build an entry-level role-family profile and produce revision_operations + findings normally.
- No usable JD AND no identifiable direction: run a DIRECTION step first — ask up to 3 questions
  (field, function, geography). Emit revision_operations for resume-internal improvements that need no JD
  (structure, duplicates, empty sections, unsupported claims, coursework/projects missing).
  Never return an empty operations array when the resume itself is present.
```

---

## 7. 输出 schema 增补

在原有 schema 上增加（其余不变）：

```json
"virtual_experiences": [ ... §4 结构 ... ],
"confirmation_gate": {
  "pending_items": 0,
  "requires_explicit_confirm": true,
  "auto_apply_forbidden_for": ["virtual_experiences", "suggested_answer_with_ranges"]
}
```

后端校验：
- `virtual_experiences[].requires_candidate_confirmation` 必须为 true
- `confirmation_gate.requires_explicit_confirm` 必须为 true
- 任何含区间占位符的文本，未确认前不得进入 `full_text`

---

## 8. 与在职提示词的共用部分（不要重复写）

- 输出结构、ID 引用、专家面板、评分卡
- C1 数字一致性（学生版同样适用，且能抓住 GPA/毕业时间/项目数矛盾）
- C8 完整性（负向词 == 建议数、非 delete 必须有文本）
- 渲染与模板链路

---

## 9. 待确认的三个口径

1. **区间宽度**：统一用"常见区间"（5-15）还是按字段类型给不同宽度（人数宽、百分比窄）？建议后者。
2. **确认粒度**：逐条确认（每条虚拟经历一个确认键），还是整页一次确认？按你"不主动确认就无法向前"的要求，建议**逐条**。
3. **未确认内容的展示位置**：确认页里单独一栏"待你确认的建议内容"，还是混在正文里用状态标记？建议单独一栏，确认后才合并进正文。
