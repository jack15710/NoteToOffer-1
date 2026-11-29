# 面试模块改造需求（r72）

> 状态：待确认。确认后按「实施顺序」开工。
> 原则：只改本文件列出的范围；范围外的 UI/逻辑不动。

## 0. 背景

当前面试存在四个问题：

1. 面试首页的设置区（语速/难度/音色）随「简历版本」为空而整块消失，且必须先有评审版本才能面；
2. 静默不结束：客户端心跳刷新服务端 `last_activity_at`，sweeper 永远不触发；
3. ASR 把面试官自己的填充音（"你说，我在听"）转写成用户回答，并刷新活动时间；
4. 追问逻辑耦合：S22 批量评估选「最弱题」→ S23 生成追问，规则不透明、成本不可预期。

本轮目标：**解耦简历、轮次化题目、确定性问题库与追问、权益按档位、结束可靠**。

## 1. 简历解耦（必须）

面试首页提供三种简历来源，任一即可开始：

| 入口 | 行为 | 存储 |
|---|---|---|
| 选择简历版本 | 用已有 `resume_history` | 不变 |
| 粘贴简历 | 走现有解析，落 `resume_history` | `source='interview_paste'` |
| 上传文件 | 同上（PDF/DOCX） | `source='interview_upload'` |

- 三种来源**同权**：可评审、可投递、扣同样的权益；
- 面试必填：**简历 + 方向**；**JD 可选**；
- **修复 bug**：设置区（公司/岗位、语速、难度、音色、追问档位）不再包在 `if !versions.isEmpty` 里——即使没有简历版本（或正在粘贴/上传），设置区也照常显示，开始按钮随简历来源启用；
- 现有 `InterviewHomeV5View.swift:80` 的 `if !versions.isEmpty { companyPosition; configSection; startButton }` 条件删除。
- 来源标记仅用于展示（"来自面试上传"），不做功能限制；
- 有评审资产时 S14 使用（现有 `review_asset`），没有则走通用题（现有 `noReviewAssetText`）；
- 设置区（语速/难度/音色/追问档位）**不再依赖版本是否为空**，永远可见。

## 2. 轮次（替换席位卡语义）

席位卡保留，但语义改为**四轮**，每轮固定人格与风格：

| 卡片 | 轮次 | 人格 | 关注点 | 题库量 | 主线题量 |
|---|---|---|---|---|---|
| HR 初筛 | `hr` | Ruth 守门人 | 动机、稳定性、匹配、红线 | 20 | 8–10 |
| 一面 | `r1` | Vera 测谎仪 | 专业深度、指标口径、技术判断 | **40** | 10 |
| 二面 | `r2` | Dean Bar Raiser | 跨部门推进、取舍、承重墙经历 | 30 | 8 |
| 终面 | `final` | Sterling 最终 Boss | 战略判断、成长性、文化匹配 | 15 | 5–6 |

- 一轮一场，不混轮；
- 一面题最多、难度最高（高难度题占比最大）。

## 3. 题库

### 表结构

```sql
CREATE TABLE interview_question_bank (
  id            TEXT PRIMARY KEY,
  account_id    TEXT NOT NULL,
  resume_history_id TEXT NOT NULL,
  round         TEXT NOT NULL,          -- hr | r1 | r2 | final
  position      TEXT NOT NULL,
  question      TEXT NOT NULL,
  dimension     TEXT NOT NULL,
  difficulty    REAL NOT NULL,          -- 0..1
  intent        TEXT,
  followup_hint TEXT,
  usage_count   INTEGER NOT NULL DEFAULT 0,
  last_used_at  TEXT,
  generated_at  TEXT NOT NULL
);
CREATE INDEX idx_iqb_lookup ON interview_question_bank(account_id, resume_history_id, round, position);
```

### 生成与选题目

- **按轮懒生成**：建场时按「简历版本 + 轮次 + 岗位」查库；没有则只生成本轮题库（15–40 题，2–3k token）；
- **选 10 题**：`usage_count` 升序 → 同档随机 → 难度分层（高/中/低）+ 维度覆盖 + 去重；
- **每题最多用 2 次**：`usage_count >= 2` 不再出；
- **50 题用满两遍 → 整批重生成**（固定顺序遍历两遍，简单可预期）；
- 题库为空时先生成 20 题开面，后台补齐。

## 4. 出题提示词（S14）

输入固定块：

```
role_round: hr | r1 | r2 | final
role_brief: 本轮角色描述（HR 看动机不考技术；一面考专业深度；二面考推进与取舍；终面考战略与成长）
focus:      本轮关注点
avoid:      本轮明确不考的点（防四轮串题）
resume_text, direction（必填）, jd_text（可选）, position, company
question_count, difficulty_range
```

输出：

```json
{"questions":[{"q_id":"...","question":"...","dimension":"...","difficulty":0.72,
  "followup_hint":"...","expected_signals":"..."}]}
```

- 四轮共用同一槽位，用 `role_round/role_brief` 区分；
- 中英文两套槽位同步。

## 5. 难度

- 每题一个 **0–1 难度分**（S14 输出，题库题沿用）；
- 存 `interview_turns.difficulty`；
- 报告可按难度分组统计（高难度得分 / 低难度得分）；
- 页面不直接暴露数值，用「简单/中等/困难」三档展示。

## 6. 追问（确定性规则）

```
候选 = 已答题 按 difficulty 降序
取前 N 个（N = 档位追问数），每题最多 1 个追问
若候选不足 → 追问数自动减少，不补
```

| 档位 | 追问数 N | 权益 | 说明 |
|---|---|---|---|
| 基本不追问 | **1**（赠送） | 1.0 次 | 每场固定 1 个 |
| 温和 | **4** | **1.5 次** | 默认档位 |
| 严厉 | **6** | **2.0 次** | 高阶选项 |

- 每个追问**算 1 个额外题位**（原题 + 追问 = 2 题）；
- 追问由 S23 生成一次，失败回退模板问句（"能具体说说你刚才提到的 X 吗？"）；
- **S22 直接退役**：不再做场中批量评估（它原本只做「给每题打分 + 选最弱题追问」，追问已改为确定性规则，场中评分也不再需要）；
- **评分挪到终场**：`Finish` 时用现有 `INTERVIEW_REPORT_EN/ZH` 槽位一次调用，对全部题目输出 `score / comment / reference_answer / growth_advice`；失败降级为空字段 + warning，报告照常生成；
- 8 维评分优先用终场给的逐题分聚合，缺失时回退现有文本启发式（`deriveDimensions`）；
- 时间保护：剩余 < 3 分钟不再追问；**40 分钟到点停止追问并收束**。

## 7. 权益（半次单位）

- 钱包内部按**半次**存整数：1 次 = 2 单位；
- 扣减：基本 2 单位 / 温和 3 单位 / 严厉 4 单位；
- UI 显示 `units/2`（1.0 / 1.5 / 2.0）；
- **开面即扣**（建场成功时）；中途退出不退；仅建场失败回滚；
- 旧余额迁移 ×2。

## 8. 过程控制与结束

- 心跳只刷新连接，**不刷新 `last_activity_at`**；sweeper 依据「最后一次用户输入/作答」；
- 客户端：20s 无输入提示，再过 20s 自动 `finish`（现有逻辑，保留）；
- 服务端硬兜底：`last_user_input` 超过 `20+20+120s` → 强制结束并出报告；
- 40 分钟到点：停止追问，直接收束；
- 场次状态唯一终态 `reported`（判据 = 报告存在）。

## 9. ASR 回声修复

1. TTS / 填充音播放期间**硬静音麦克风**（不喂 ASR）；
2. `barge_in` 分支也要检查 `inTailEchoWindow`（当前直接跳过）；
3. ASR final 到达时，与「最近 3 秒播放过的台词」相似则丢弃；
4. 回声窗与 `bargeInSustainMs` 按 TTS 速度动态放大；
5. 活动打点排除回声转写（用 `isEchoOf` 结果判断）。

## 10. 报告

每题展示：

| 字段 | 说明 |
|---|---|
| `question` | 题目 |
| `answer` | 完整回答（可折叠） |
| `score` | 本题得分 |
| `comment` | 得分理由 / 考察点反馈 |
| `difficulty` | 难度档位 |
| `dimension` | 考察维度 |
| `reference_answer` | 参考回答（已有） |
| `growth_advice` | 建议积累（知识/技能/项目，已有） |

保留：8 维评分、抗压指数、`verdict/summary`、`ended_reason`、`warnings`；新增按难度分组的得分概览。

## 11. 后台配置（面试参数页）

新增/扩展：

- 四轮：题库量（20/40/30/15）、主线题量、难度范围、`role_brief`、`focus/avoid`；
- 追问档位：N（1/4/6）、权益（2/3/4 单位）、默认档位；
- 退役 `eval.*`（batch_size / wait_ms / timeout_ms / enabled）参数，后台标注「已退役」；
- 时间：场次上限（40 分钟）、追问停止阈值（3 分钟）、硬兜底（+120s）；
- 回声：TTS 播放静音开关、回声窗系数、`bargeInSustainMs`；
- 所有项带说明与「被哪个函数/接口读取」。

## 12. 数据模型（迁移 76 起）

- 新表 `interview_question_bank`：按「简历版本 + 轮次 + 岗位」缓存题库；
- `interview_sessions` 新增：`round`（hr/r1/r2/final）、`followup_tier`（basic/gentle/strict）、`planned_questions`（总题位，含追问）、`credits_units`（本场扣了几个半次单位）；
- `interview_turns` 新增 `difficulty REAL`：**每一行（一道题/一个追问）记录它的 0–1 难度**，这样报告与追问排序不用再解析 JSON；
- `resume_history.source` 扩展两个取值 `interview_paste` / `interview_upload`：**标记这份简历是从面试页粘贴/上传的**（只用于展示来源，功能与其他简历完全一致）；
- 权益钱包改半次单位：现在 `quota_wallets` 存整数「次」，为了支持 0.5 次，改成存**半次**（1 次 = 2 单位），迁移时把旧余额 **×2**（原来 1 次 → 2 单位），界面显示 `单位/2`。

## 13. UI

**面试首页**
- 四张轮次卡（HR / 一面 / 二面 / 终面）；
- 简历来源三选一（选版本 / 粘贴 / 上传）；
- 设置区常驻（语速、难度、音色、追问档位 + 权益提示）；
- 开始按钮显示本场消耗（1.0 / 1.5 / 2.0 次）。

**面试间**
- 进度显示 `已答/总题位`（含追问）；
- 追问时显示「追问 · 1/4」；
- 保留跳过本题。

**报告**
- 按第 10 节结构渲染。

## 14. 接口

- `POST /api/interview/resumes`：上传/粘贴 → 解析 → 存 `resume_history`，返回 `history_id`；
- `POST /api/interview/sessions`：新增 `round`、`followup_tier`、`resume_source`；
- `GET /api/interview/catalog`：下发四轮、档位、权益、时间参数；
- 其它接口保持兼容。

## 15. 验收标准

1. 无简历版本也能面（粘贴/上传），设置区不消失；
2. 四轮题目明显不同（HR 不问技术细节，终面不问八股）；
3. 追问数符合档位，每题最多 1 个，到点停；
4. 静默 20+20 秒结束；心跳不再阻止结束；
5. 无「自说自话」（ASR 不转写 TTS/填充音）；
6. 权益按 1.0/1.5/2.0 扣，开面即扣；
7. 报告含题目/完整回答/得分/理由/难度/维度/参考回答/建议积累。

## 16. 实施顺序

1. 权益半次单位 + 解耦（上传/粘贴 + 设置常驻）；
2. 轮次 + 题库 + S14 提示词；
3. 追问确定性规则 + 题位/时间预算；
4. 静默结束 + ASR 回声修复；
5. 报告字段 + 后台参数页；
6. 测试、截图、打包。

## 17. 不做

- 不做视频面试、不做实时评分；
- 不做付费墙（继续邀请码）；
- 不做多轮连场（一轮一场）；
- 不改简历评审链路。
