# 面试交互迭代需求（r84）

> 状态：待确认。确认后按「实施顺序」开工。
> 范围：只改面试间的静音/VAD/提交/回声/服务不可用处理；不改题库、轮次、报告结构、快面题量。

## 0. 背景：要解决的 5 个问题

1. 用户说完后不推进，等约 10 秒还说「好的好的」，反复几次；
2. 「好的好的」被 ASR 转写进用户回答；
3. 说话中间稍一停顿（<5 秒）就被判为说完；
4. 刚问完题就提示「想好了再说」，且提示与判停共用一套参数；
5. 服务端不可用时，客户端仍在跑 VAD/ASR，流程空转。

## 1. 状态机（核心改动）

```
idle → preparing（健康检查 + 建场）
     → asking（播题，ASR 硬静音）
     → waiting（读完题，等用户开口）
     → answering（用户已开口，收答案）
     → submitting（提交，等后端）
     → asking（下一题/追问） | ended（报告）
```

### 1.1 waiting（读完题）

| 条件 | 行为 |
|---|---|
| `silence ≥ wait_nudge_ms`（默认 15000） | 提醒一次「准备好了再说，不着急。」（只一次） |
| `silence ≥ wait_confirm_ms`（默认 25000） | 显示**内联确认条**（不遮住「跳过此题」）：<br>`结束本次面试吗？` `[结束面试] [继续本题] [跳过此题]`，倒计时 `wait_confirm_timeout_ms`（默认 10s） |
| 倒计时结束无操作 | **默认结束面试** |
| `silence ≥ wait_force_end_ms`（默认 35000） | 自动结束面试 |
| 用户开口（VAD 或 ASR 任一出证据） | 刷新 `lastVoiceAt`，状态自然切 answering（确认条显示时不自动收起） |

**继续本题**：重置为 waiting 初始态
- `silence = 0`、`lastVoiceAt = now`、提醒阶段归零、所有计时器重启；
- 最多重置 `wait_max_continue`（默认 2）次，超过后确认条只保留 `[结束面试] [跳过此题]`。

**跳过此题**：按现有逻辑记未作答，进入下一题/收束。

**结束面试**：立即 finish，出报告。

### 1.2 answering（答题中）

| 条件 | 行为 |
|---|---|
| `silence ≥ answer_end_ms`（默认 6000） | 自动提交 |
| 说中结束短语（见 1.3） | 立即提交 |
| 点「讲完了」按钮 | 立即提交，按钮置灰 |
| 说话累计 ≥ `max_answer_sec`（默认 120s） | 强制提交 |

- `silence` 的起算点是 `lastVoiceAt`（VAD 或 ASR 取最大）；
- **进入 answering 只有一个判据**：`lastVoiceAt` 被刷新（即 `silence` 归零），不新增任何 AND 条件；
- **题面 TTS 播放期间禁用抢话**：`aiSpeaking` 状态忽略 VAD，只由播放完成回调进入 waiting；
- **ASR 延长规则**：ASR 出现新 partial 时把 `lastVoiceAt` 刷新，但每轮最多延长 `asr_extend_max`（默认 2）次、每次 ≤ `asr_extend_ms`（默认 1500ms）；
- answering 期间**冻结底噪校准**（避免说完一句后门限抬高、听不到下一句）。

### 1.3 「讲完了」：按钮 + 语音短语

- 按钮：小号「讲完了」，**只在 answering 显示**；提交后置灰；
- 语音短语：可配置，中英分开，只在**最近 20 个字**内匹配，且本场已说 ≥10 个字才生效；
  - zh 默认：`我讲完了`、`我说完了`、`讲完了`、`说完了`、`就这些`
  - en 默认：`that's all`、`that is all`、`I'm done`、`that's it`、`that's everything`

## 2. 回声与静音（ASR 硬静音）

| 场景 | 行为 |
|---|---|
| 题面 TTS 播放中 | ASR 不喂流（硬静音），VAD 仍工作用于抢话 |
| 静音解除 | **播放器 finished 回调 + `echo_guard_ms`（500）**，不用计时器 |
| 提醒音播放中 | 硬静音；**用户一开口立即中断提醒音频并解除静音**（宁可少说半句提醒） |
| 所有填充音 | **删除**（`supplement` / `revive_ack` / `soft_wrap` 全部停用） |
| ASR final 晚到 | 与「最近 `echo_window_ms`（10s）播过的台词」比对，相似即丢弃 |

## 3. 服务不可用（防空转）

1. **开面前**：`GET /api/health`，3 秒超时；失败 → 提示「服务忙，请稍后再试」，**不进入面试**；
2. **建场**：失败同样拦截；
3. **提交**：10 秒超时；失败 → 暂停在 submitting 态，显示「提交失败，重试」；
4. **连续 2 次提交失败** → 结束面试（`ended_reason=server_error`），保留已答内容并出报告；
5. 以上任何失败**不播填充音、不循环**。

## 4. 参数（全部进后台「面试参数」）

| 参数 | 默认 | 说明 |
|---|---|---|
| `interview.vad.wait_nudge_ms` | 15000 | 读完题首次提醒 |
| `interview.vad.wait_confirm_ms` | 25000 | 显示三选一确认条 |
| `interview.vad.wait_force_end_ms` | 35000 | 自动结束 |
| `interview.vad.wait_confirm_timeout_ms` | 10000 | 确认条倒计时 |
| `interview.vad.wait_max_continue` | 2 | 「继续本题」最多重置次数 |
| `interview.vad.answer_end_ms` | 6000 | 答题中静音提交 |
| `interview.vad.asr_extend_max` | 2 | ASR 延长次数上限 |
| `interview.vad.asr_extend_ms` | 1500 | 每次延长时间 |
| `interview.vad.min_answer_ms` | 1500 | 低于此不算作答 |
| `interview.vad.max_answer_sec` | 120 | 单题硬顶 |
| `interview.vad.echo_guard_ms` | 500 | 解除静音守卫 |
| `interview.vad.echo_window_ms` | 10000 | 台词比对窗口 |
| `interview.finish_phrases_zh` | 我讲完了,我说完了,讲完了,说完了,就这些 | 结束短语（中） |
| `interview.finish_phrases_en` | that's all,that is all,I'm done,that's it,that's everything | 结束短语（英） |
| `interview.preflight_timeout_ms` | 3000 | 健康检查超时 |
| `interview.submit_timeout_ms` | 10000 | 提交超时 |
| `interview.submit_max_failures` | 2 | 连续失败上限 |

后台每项带中文说明与「被哪个函数/接口读取」。

## 5. 后端改动

1. `ended_reason` 增加 `server_error`、`silent_end`；
2. 结束短语配置下发到 Catalog（客户端本地匹配，不调模型）；
3. 提交接口保持不变（客户端超时由客户端处理）；
4. 清理 `revive`/`soft_wrap` 相关无用的服务端参数（标记退役即可，不物理删除）。

## 6. 客户端改动

1. VADKit：拆 `waiting` / `answering` 两套计时；`lastVoiceAt` 双来源；ASR 延展上限；answering 冻结底噪；
2. FlowEngine：删填充音；新增 waiting 计时器与确认条状态；「讲完了」按钮与短语匹配；提交超时/失败处理；
3. InterviewRoomView：内联确认条（三按钮 + 倒计时）、「讲完了」按钮（提交后置灰）、服务忙提示；
4. 开面前健康检查页面（loading → 失败提示 → 重试）。

## 7. 验收用例（按时间轴）

| 用例 | 期望 |
|---|---|
| 读完题一直不说话 | 15s 提醒 → 25s 确认条 → 35s 自动结束 |
| 确认条弹出后点「继续本题」 | 回到 waiting 初始，15s 后再次提醒 |
| 连续点「继续本题」2 次 | 第 3 次只给「结束 / 跳过」 |
| 说完后静默 4s 又继续说 | 不提交，继续收音 |
| 说完后静默 6s | 自动提交 |
| 停顿 5s 且 ASR 有字 | 延长（最多 2×1.5s）后提交 |
| 说「that's all」 | 立即提交，按钮置灰 |
| 点「讲完了」 | 立即提交，按钮置灰 |
| 提醒音播放时用户开口 | 提醒立即中断，进入 answering |
| 题面/提醒播放 | ASR 无任何转写；回答里无填充音 |
| 开面前服务端不可用 | 提示服务忙，不进入面试 |
| 提交超时一次 | 显示重试，可继续 |
| 连续 2 次提交失败 | 结束面试并出报告（server_error） |

## 8. 不做

- 不改题库、轮次、追问档位、报告结构；
- 不改快面的 4 题 / 180 秒规则（但沿用新的 waiting/answering 逻辑）；
- 不引入云端 VAD；
- 不做实时打断（barge-in 保持现状）。

## 9. 实施顺序

1. VADKit 双状态计时 + 参数接入（后端 Catalog）；
2. FlowEngine：删填充音、waiting 三选一、answering 提交、短语匹配；
3. InterviewRoomView：确认条、讲完了按钮、服务忙 UI；
4. 开面前健康检查 + 提交失败重试/结束；
5. 测试（含模拟时序）+ 真机回归 + 打包。
