// admin_interview_page.go — r69 后台「面试参数配置」页。
//
// 口径：
//   - 运行时参数以 server.json 的 interview 段为准（config.Manager 热重载，保存即生效，不重启）；
//   - 旧面试包折算单一键 quota.interview_pack.size 写 config_items（cfgval 下一次读即生效）；
//   - SKU 权益（interview_full / interview_quick / interview_pack）不在本页改，页内给出当前值并跳
//     /admin/product/skus；ResolveInterview 与所有产品线读同一份 catalog.skus。
//   - 页面只做配置读写，不改面试行为；标「未接线」的项保留配置与审计，等行为 agent 接入。
package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/configcatalog"
)

const (
	ivGroupVoice    = "语音"
	ivGroupFlow     = "流程"
	ivGroupProfiles = "题量与时长"
	ivGroupReport   = "报告"
	ivGroupQuota    = "额度"
)

type ivParamSpec struct {
	Key      string
	Group    string
	Label    string
	Desc     string
	Reader   string
	Storage  string // server_json | config_items
	Path     []string
	Kind     string // int | float | bool | string | enum | list
	Default  any
	Min, Max float64
	Options  []string
	Locked   bool
	Unwired  bool
}

type ivParamRow struct {
	Key     string   `json:"key"`
	Group   string   `json:"group"`
	Kind    string   `json:"kind"`
	Label   string   `json:"label"`
	Desc    string   `json:"desc"`
	Reader  string   `json:"reader"`
	Storage string   `json:"storage"`
	Current any      `json:"current"`
	Default any      `json:"default"`
	Min     float64  `json:"min,omitempty"`
	Max     float64  `json:"max,omitempty"`
	Options []string `json:"options,omitempty"`
	Locked  bool     `json:"locked,omitempty"`
	Unwired bool     `json:"unwired,omitempty"`
	Unit    string   `json:"unit,omitempty"`
}

func interviewParamSpecs() []ivParamSpec {
	intSpec := func(key, group, label, desc, reader string, def, min, max int, path ...string) ivParamSpec {
		return ivParamSpec{Key: key, Group: group, Label: label, Desc: desc, Reader: reader, Storage: "server_json",
			Path: path, Kind: "int", Default: def, Min: float64(min), Max: float64(max)}
	}
	floatSpec := func(key, group, label, desc, reader string, def, min, max float64, path ...string) ivParamSpec {
		return ivParamSpec{Key: key, Group: group, Label: label, Desc: desc, Reader: reader, Storage: "server_json",
			Path: path, Kind: "float", Default: def, Min: min, Max: max}
	}
	// 语速/音色/默认人格/难度（r69 后台统一入口）
	voice := []ivParamSpec{
		{Key: "interview.tts.voice", Group: ivGroupVoice, Label: "默认音色", Kind: "string", Default: "tongtong",
			Desc: "云端 TTS 默认音色；面试官条目 tts_voice 为空时回退此值。", Reader: "interview/tts.go · Service.synthesizeTTS / GET /api/interview/catalog (tts.voice)",
			Storage: "server_json", Path: []string{"interview", "tts", "voice"}},
		floatSpec("interview.tts.speed", ivGroupVoice, "默认语速（0.77）", "云端 TTS 语速倍率（1.0=正常）；r69 默认 0.77，端侧仍按 pace 公式。",
			"interview/tts.go · Service.synthesizeTTS / GET /api/interview/catalog (tts.speed)", 0.77, 0.5, 2.0,
			"interview", "tts", "speed"),
		{Key: "interview.default_persona", Group: ivGroupVoice, Label: "默认人格（persona）", Kind: "enum", Default: "gentle",
			Desc:    "gentle / pressure / fastpace；开局面板未指定 persona_key 时的默认值（客户端选择与 catalog 投影）。",
			Reader:  "interview.Service.Catalog → GET /api/interview/catalog (defaults.persona)",
			Storage: "server_json", Path: []string{"interview", "default_persona"}},
		{Key: "interview.default_tone", Group: ivGroupVoice, Label: "默认音色（tone）", Kind: "enum", Default: "亲和",
			Options: []string{"亲和", "甜美", "沉稳", "严厉"},
			Desc:    "音色枚举；与服务端 normalizeTimbre 的规范值一致（旧 callers 传 Warm/Strict 等会归一）。",
			Reader:  "interview.Service.Catalog → GET /api/interview/catalog (defaults.tone)；Create 的 timbre 归一化仍按请求值",
			Storage: "server_json", Path: []string{"interview", "default_tone"}},
		floatSpec("interview.default_difficulty", ivGroupVoice, "面试官难度（0..1）", "默认难度滑块；0.5=标准。只影响提问/追问力度，不影响评分口径。",
			"interview.Service.Catalog → GET /api/interview/catalog (difficulty.default)；Create 未传时仍为 NormalizeDifficulty 默认 0.5",
			0.5, 0, 1, "interview", "default_difficulty"),
	}
	// 流程：ASR / VAD / 沉默超时 / 评估
	flow := []ivParamSpec{
		intSpec("interview.asr_chunk_seconds", ivGroupFlow, "ASR 分块秒数", "PCM 分块大小（≤30s，默认 28s）；客户端与 ASR 网关共用。",
			"interview.Service.Catalog → asr.chunk_seconds；客户端录音分块", 28, 5, 30, "interview", "asr_chunk_seconds"),
		{Key: "interview.idle_prompt_seconds", Group: ivGroupFlow, Label: "沉默提示（秒）", Kind: "int", Default: 20, Min: 5, Max: 300,
			Desc: "无输入达到该秒数 → 前端提示「可以跳过或说说思路」；后端 sweeper 兜底也读它。", Reader: "interview.IdleWindows / SweepIdleSessions / GET /api/interview/catalog (idle)",
			Storage: "server_json", Path: []string{"interview", "idle_prompt_seconds"}},
		{Key: "interview.idle_abandon_seconds", Group: ivGroupFlow, Label: "沉默弃场（秒）", Kind: "int", Default: 20, Min: 5, Max: 600,
			Desc: "提示后再等该秒数仍无输入 → 自动结束并按已答内容出报告；后端 sweeper 用 prompt+abandon+30s 缓冲。", Reader: "interview.IdleWindows / SweepIdleSessions",
			Storage: "server_json", Path: []string{"interview", "idle_abandon_seconds"}},
		intSpec("interview.followup_stop_seconds", ivGroupFlow, "追问停止阈值（秒）", "剩余时间小于该值不再追问（默认 180；40 分钟场到点收束）。", "interview.ensureFollowups / remainingSeconds", 180, 0, 1800, "interview", "followup_stop_seconds"),
		intSpec("interview.hard_stop_seconds", ivGroupFlow, "静默硬兜底（秒）", "最后一次用户输入超过 20+20+该值 → 强制结束出报告（默认 120）。", "interview.IdleCutoff / SweepIdleSessions", 120, 30, 3600, "interview", "hard_stop_seconds"),
		{Key: "interview.default_followup_tier", Group: ivGroupFlow, Label: "默认追问档位", Kind: "enum", Default: "gentle", Options: []string{"basic", "gentle", "strict"},
			Desc: "客户端未显式选择时的展示默认；旧客户端未传档位按 basic 扣 2 单位（兼容）。", Reader: "interview.Service.Catalog / Create", Storage: "server_json", Path: []string{"interview", "default_followup_tier"}},
		{Key: "interview.echo_silence_enabled", Group: ivGroupFlow, Label: "TTS 播放静音麦克风", Kind: "bool", Default: true,
			Desc: "回声修复：TTS/填充音播放期间硬静音麦克风；客户端读取 catalog echo.silence_enabled。", Reader: "GET /api/interview/catalog (echo)；iOS 播放器", Storage: "server_json", Path: []string{"interview", "echo_silence_enabled"}},
		floatSpec("interview.echo_window_factor", ivGroupFlow, "回声窗放大系数", "回声窗与 bargeInSustainMs 按 TTS 速度动态放大（默认 1.6）。", "GET /api/interview/catalog (echo.window_factor)；iOS 播放器", 1.6, 1, 4, "interview", "echo_window_factor"),
		intSpec("interview.barge_in_sustain_ms", ivGroupFlow, "抢话持续(ms)", "回声修复后的抢话阈值（默认 350；按 TTS 速度放大）。", "GET /api/interview/catalog (echo.barge_in_sustain_ms)；iOS 播放器", 350, 0, 5000, "interview", "barge_in_sustain_ms"),
		intSpec("interview.echo_guard_ms", ivGroupFlow, "回声保护窗(ms)", "TTS 结束后麦克风保护窗（默认 500）。", "GET /api/interview/catalog (echo.guard_ms)；iOS 播放器", 500, 0, 5000, "interview", "echo_guard_ms"),
		intSpec("interview.echo_window_ms", ivGroupFlow, "回声检测窗(ms)", "回声能量检测窗口（默认 10000）。", "GET /api/interview/catalog (echo.window_ms)；iOS 播放器", 10000, 1000, 60000, "interview", "echo_window_ms"),
		{Key: "interview.vad.silence_ms", Group: ivGroupFlow, Label: "VAD 静音阈值(ms)", Kind: "int", Default: 6000, Min: 300, Max: 15000,
			Desc: "【已由 r84 取代】旧判停阈值；等待/答题计时请用 wait_*/answer_end_ms。保留兼容。", Reader: "interview.Service.Catalog → vad.silence_ms；iOS DeviceKit 同参", Storage: "server_json", Path: []string{"interview", "vad", "silence_ms"}},
		{Key: "interview.vad.rounds", Group: ivGroupFlow, Label: "VAD 判停轮数", Kind: "int", Default: 2, Min: 1, Max: 10,
			Desc: "连续满足静音阈值的轮数（默认 2）。", Reader: "interview.Service.Catalog → vad.rounds；iOS DeviceKit", Storage: "server_json", Path: []string{"interview", "vad", "rounds"}},
		{Key: "interview.vad.min_answer_ms", Group: ivGroupFlow, Label: "最短作答(ms)", Kind: "int", Default: 1500, Min: 0, Max: 60000,
			Desc: "短于此的音频跳过识别（防咳嗽/噪声误触发）。", Reader: "interview.Service.Catalog → vad.min_answer_ms", Storage: "server_json", Path: []string{"interview", "vad", "min_answer_ms"}},
		{Key: "interview.vad.closing_silence_ms", Group: ivGroupFlow, Label: "收尾静音(ms)", Kind: "int", Default: 2000, Min: 300, Max: 15000,
			Desc: "命中收尾语后缩短的判停阈值。", Reader: "interview.Service.Catalog → vad.closing_silence_ms", Storage: "server_json", Path: []string{"interview", "vad", "closing_silence_ms"}},
		{Key: "interview.vad.nudge_start_ms", Group: ivGroupFlow, Label: "轻推延时(ms)", Kind: "int", Default: 15000, Min: 0, Max: 60000,
			Desc: "【已由 r84 取代】旧轻推延时；请用 wait_nudge_ms。保留兼容。", Reader: "interview.Service.Catalog → vad.nudge_start_ms", Storage: "server_json", Path: []string{"interview", "vad", "nudge_start_ms"}},
		{Key: "interview.vad.soft_wrap_seconds", Group: ivGroupFlow, Label: "软收尾(秒)", Kind: "int", Default: 170, Min: 30, Max: 600,
			Desc: "长时间无结论时的软收尾窗口。", Reader: "interview.Service.Catalog → vad.soft_wrap_seconds", Storage: "server_json", Path: []string{"interview", "vad", "soft_wrap_seconds"}},
		{Key: "interview.vad.barge_in_sustain_ms", Group: ivGroupFlow, Label: "抢话持续(ms)", Kind: "int", Default: 350, Min: 0, Max: 5000,
			Desc: "识别到用户持续说话多久判定抢话。", Reader: "interview.Service.Catalog → vad.barge_in_sustain_ms", Storage: "server_json", Path: []string{"interview", "vad", "barge_in_sustain_ms"}},
		{Key: "interview.vad.first_round_ms", Group: ivGroupFlow, Label: "首轮观察窗(ms)", Kind: "int", Default: 6000, Min: 0, Max: 60000,
			Desc: "【已由 r84 取代】旧首轮观察窗；请用 wait_nudge_ms/answer_end_ms。保留兼容。", Reader: "interview.Service.Catalog → vad.first_round_ms", Storage: "server_json", Path: []string{"interview", "vad", "first_round_ms"}},
		intSpec("interview.vad.wait_nudge_ms", ivGroupFlow, "读完题首次提醒(ms)", "waiting 状态首次轻提醒（默认 15000）。", "GET /api/interview/catalog → vad.wait_nudge_ms；iOS FlowEngine", 15000, 0, 120000, "interview", "vad", "wait_nudge_ms"),
		intSpec("interview.vad.wait_confirm_ms", ivGroupFlow, "显示结束确认条(ms)", "waiting 状态显示三选一确认条（默认 25000）。", "GET /api/interview/catalog → vad.wait_confirm_ms；iOS FlowEngine", 25000, 0, 180000, "interview", "vad", "wait_confirm_ms"),
		intSpec("interview.vad.wait_force_end_ms", ivGroupFlow, "自动结束面试(ms)", "waiting 无开口到点自动结束（默认 35000）。", "GET /api/interview/catalog → vad.wait_force_end_ms；iOS FlowEngine", 35000, 0, 300000, "interview", "vad", "wait_force_end_ms"),
		intSpec("interview.vad.wait_confirm_timeout_ms", ivGroupFlow, "确认条倒计时(ms)", "确认条无操作默认结束的倒计时（默认 10000）。", "GET /api/interview/catalog → vad.wait_confirm_timeout_ms；iOS FlowEngine", 10000, 1000, 60000, "interview", "vad", "wait_confirm_timeout_ms"),
		intSpec("interview.vad.wait_max_continue", ivGroupFlow, "继续本题最多次数", "重置 waiting 的最多次数（默认 2，超过只留结束/跳过）。", "GET /api/interview/catalog → vad.wait_max_continue；iOS FlowEngine", 2, 0, 10, "interview", "vad", "wait_max_continue"),
		intSpec("interview.vad.answer_end_ms", ivGroupFlow, "答题静音提交(ms)", "answering 静音达到该值自动提交（默认 6000）。", "GET /api/interview/catalog → vad.answer_end_ms；iOS VADKit", 6000, 500, 60000, "interview", "vad", "answer_end_ms"),
		intSpec("interview.vad.asr_extend_max", ivGroupFlow, "ASR 延展最多次数", "ASR 新 partial 可刷新 lastVoiceAt 的次数（默认 2）。", "GET /api/interview/catalog → vad.asr_extend_max；iOS VADKit", 2, 0, 10, "interview", "vad", "asr_extend_max"),
		intSpec("interview.vad.asr_extend_ms", ivGroupFlow, "ASR 每次延展(ms)", "ASR 每次延长的静音时长（默认 1500）。", "GET /api/interview/catalog → vad.asr_extend_ms；iOS VADKit", 1500, 0, 10000, "interview", "vad", "asr_extend_ms"),
		intSpec("interview.vad.max_answer_sec", ivGroupFlow, "单题硬顶(秒)", "answering 最长时长，到点强制提交（默认 120）。", "GET /api/interview/catalog → vad.max_answer_sec；iOS VADKit", 120, 10, 600, "interview", "vad", "max_answer_sec"),
		{Key: "interview.finish_phrases_zh", Group: ivGroupFlow, Label: "结束短语（中文）", Kind: "list", Default: []string{"我讲完了", "我说完了", "讲完了", "说完了", "就这些"},
			Desc: "客户端最近 20 字内匹配；本场已说 ≥10 字才生效。", Reader: "GET /api/interview/catalog → finish_phrases.zh；iOS FlowEngine", Storage: "server_json", Path: []string{"interview", "finish_phrases_zh"}},
		{Key: "interview.finish_phrases_en", Group: ivGroupFlow, Label: "结束短语（英文）", Kind: "list", Default: []string{"that's all", "that is all", "I'm done", "that's it", "that's everything"},
			Desc: "客户端本地匹配，不调模型。", Reader: "GET /api/interview/catalog → finish_phrases.en；iOS FlowEngine", Storage: "server_json", Path: []string{"interview", "finish_phrases_en"}},
		intSpec("interview.finish_phrase_hold_ms", ivGroupFlow, "结束短语保持(ms)", "命中结束短语后的确认保持窗（默认 2000）。", "GET /api/interview/catalog → finish_phrase_hold_ms；iOS FlowEngine", 2000, 0, 10000, "interview", "finish_phrase_hold_ms"),
		intSpec("interview.preflight_timeout_ms", ivGroupFlow, "开面前健康检查超时(ms)", "GET /api/health 超时（默认 3000），失败不进入面试。", "GET /api/interview/catalog → preflight_timeout_ms；iOS FlowEngine", 3000, 500, 30000, "interview", "preflight_timeout_ms"),
		intSpec("interview.submit_timeout_ms", ivGroupFlow, "提交超时(ms)", "提交答案请求超时（默认 10000）。", "GET /api/interview/catalog → submit_timeout_ms；iOS FlowEngine", 10000, 1000, 60000, "interview", "submit_timeout_ms"),
		intSpec("interview.submit_max_failures", ivGroupFlow, "连续提交失败上限", "达到该次数结束面试并标记 server_error（默认 2）。", "GET /api/interview/catalog → submit_max_failures；iOS FlowEngine", 2, 1, 10, "interview", "submit_max_failures"),
		{Key: "interview.vad.noise_mult", Group: ivGroupFlow, Label: "VAD 底噪倍数", Kind: "float", Default: 2.2, Min: 1, Max: 10,
			Desc: "门限=底噪×该倍数。", Reader: "interview.Service.Catalog → vad.noise_mult", Storage: "server_json", Path: []string{"interview", "vad", "noise_mult"}},
		{Key: "interview.vad.thresh_min", Group: ivGroupFlow, Label: "VAD 门限下限", Kind: "float", Default: 0.0045, Min: 0, Max: 1,
			Desc: "clamp 后的最小门限。", Reader: "interview.Service.Catalog → vad.thresh_min", Storage: "server_json", Path: []string{"interview", "vad", "thresh_min"}},
		{Key: "interview.vad.thresh_max", Group: ivGroupFlow, Label: "VAD 门限上限", Kind: "float", Default: 0.035, Min: 0, Max: 1,
			Desc: "clamp 后的最大门限。", Reader: "interview.Service.Catalog → vad.thresh_max", Storage: "server_json", Path: []string{"interview", "vad", "thresh_max"}},
		{Key: "interview.vad.revive_idle_ms", Group: ivGroupFlow, Label: "复活窗(ms)", Kind: "int", Default: 12000, Min: 0, Max: 60000,
			Desc: "静音后等待用户重新开口的窗口。", Reader: "interview.Service.Catalog → vad.revive_idle_ms", Storage: "server_json", Path: []string{"interview", "vad", "revive_idle_ms"}},
		{Key: "interview.eval.enabled", Group: ivGroupFlow, Label: "分轮评估开关", Kind: "bool", Default: true,
			Desc: "【r72 已退役】S22 场中批量评估不再调用；保留配置仅作审计。", Reader: "已退役（不再读取）", Unwired: true, Storage: "server_json", Path: []string{"interview", "eval", "enabled"}},
		intSpec("interview.eval.batch_size", ivGroupFlow, "评估批大小（已退役）", "【r72 已退役】S22 不再调用；保留配置仅作审计。", "已退役（不再读取）", 3, 1, 20, "interview", "eval", "batch_size"),
		intSpec("interview.eval.wait_ms", ivGroupFlow, "评估等待(ms)", "评估等待窗（默认 12000）。", "interview.Service.Answer", 12000, 0, 120000, "interview", "eval", "wait_ms"),
		intSpec("interview.eval.timeout_ms", ivGroupFlow, "评估超时(ms)", "评估超时（默认 15000）。", "interview.Service.Answer", 15000, 0, 180000, "interview", "eval", "timeout_ms"),
	}
	// 题量/时长：mini 300/4 锁定（用户拍板）
	profiles := []ivParamSpec{
		{Key: "interview.profiles.mini.duration_sec", Group: ivGroupProfiles, Label: "mini 时长(秒)", Kind: "int", Default: 300, Min: 300, Max: 300,
			Desc: "快面固定 300 秒（5 分钟），锁定。", Reader: "interview.Service.Create / Catalog profiles.mini", Storage: "server_json", Path: []string{"interview", "profiles", "mini", "duration_sec"}, Locked: true},
		{Key: "interview.profiles.mini.question_count", Group: ivGroupProfiles, Label: "mini 题量", Kind: "int", Default: 4, Min: 4, Max: 4,
			Desc: "快面固定 4 题，锁定（Create 的 quick 分支也强制 4）。", Reader: "interview.Service.Create / Catalog profiles.mini", Storage: "server_json", Path: []string{"interview", "profiles", "mini", "question_count"}, Locked: true},
		{Key: "interview.profiles.mini.max_followups_per_question", Group: ivGroupProfiles, Label: "mini 每题追问上限", Kind: "int", Default: 1, Min: 1, Max: 1,
			Desc: "快面每题最多追问 1 层（锁定）。", Reader: "interview.Service.Create → prof.MaxFollowupsPerQ", Storage: "server_json", Path: []string{"interview", "profiles", "mini", "max_followups_per_question"}, Locked: true},
		intSpec("interview.profiles.sprint.duration_sec", ivGroupProfiles, "sprint 时长(秒)", "冲刺场时长上限（默认 1800）。", "interview.Service.Create / session_view remaining_sec", 1800, 60, 7200, "interview", "profiles", "sprint", "duration_sec"),
		intSpec("interview.profiles.sprint.question_count", ivGroupProfiles, "sprint 题量", "冲刺场题量（默认 6）。", "interview.Service.Create → prof.QuestionCount", 6, 1, 12, "interview", "profiles", "sprint", "question_count"),
		intSpec("interview.profiles.sprint.max_followups_per_question", ivGroupProfiles, "sprint 每题追问上限", "冲刺场每题追问上限（默认 2）。", "interview.Service.Create → prof.MaxFollowupsPerQ", 2, 0, 5, "interview", "profiles", "sprint", "max_followups_per_question"),
		intSpec("interview.profiles.standard.duration_sec", ivGroupProfiles, "standard 时长(秒)", "标准场时长（默认 2400）。", "interview.Service.Create / session_view remaining_sec", 2400, 60, 7200, "interview", "profiles", "standard", "duration_sec"),
		intSpec("interview.profiles.standard.question_count", ivGroupProfiles, "standard 题量", "标准场题量（默认 10；Create 会按席位覆盖）。", "interview.Service.Create → 席位题量覆盖", 10, 1, 20, "interview", "profiles", "standard", "question_count"),
		intSpec("interview.profiles.standard.max_followups_per_question", ivGroupProfiles, "standard 每题追问上限", "标准场每题追问上限（默认 2）。", "interview.Service.Create → prof.MaxFollowupsPerQ", 2, 0, 5, "interview", "profiles", "standard", "max_followups_per_question"),
		intSpec("interview.session_max_minutes", ivGroupProfiles, "场次硬上限(分钟)", "sweeper 超过该分钟数自动结束（ended_reason=expired）。", "interview.sweepIdle → SessionMaxMinutes", 30, 5, 240, "interview", "session_max_minutes"),
		intSpec("interview.sprint.max_minutes", ivGroupProfiles, "sprint 上限(分钟)", "冲刺场时长口径（历史配置；当前 Sprint 读取点有限）。", "配置留档/冲刺包视图", 30, 1, 240, "interview", "sprint", "max_minutes"),
		intSpec("interview.sprint.question_count", ivGroupProfiles, "sprint 出题数", "冲刺包题量口径（历史配置）。", "配置留档/冲刺包视图", 6, 1, 12, "interview", "sprint", "question_count"),
		intSpec("interview.sprint.sessions_per_pack", ivGroupProfiles, "每包场次", "冲刺包每包场次（当前 seat 钱包按 entitlements 计）。", "配置留档", 1, 1, 100, "interview", "sprint", "sessions_per_pack"),
	}
	report := []ivParamSpec{
		{Key: "interview.report_free_fields", Group: ivGroupReport, Label: "免费报告字段", Kind: "list", Default: []string{"verdict", "score", "summary"},
			Desc: "免费层投影可见的报告字段（逗号分隔）；抗压指数始终免费可见。", Reader: "httpapi.projectReport → GET /api/interview/report/{id}", Storage: "server_json", Path: []string{"interview", "report_free_fields"}},
		{Key: "interview.report_reference_answers", Group: ivGroupReport, Label: "生成参考回答", Kind: "bool", Default: true,
			Desc: "报告是否包含最佳回答/参考回答；当前 Catalog 投影，报告生成行为待接线。", Reader: "interview.Service.Catalog → report_options.reference_answers（投影）", Storage: "server_json", Path: []string{"interview", "report_reference_answers"}, Unwired: true},
		{Key: "interview.report_ability_advice", Group: ivGroupReport, Label: "生成能力建议", Kind: "bool", Default: true,
			Desc: "报告是否包含能力建议/改进方向；当前 Catalog 投影，报告生成行为待接线。", Reader: "interview.Service.Catalog → report_options.ability_advice（投影）", Storage: "server_json", Path: []string{"interview", "report_ability_advice"}, Unwired: true},
	}
	quota := []ivParamSpec{
		{Key: "interview.max_sessions", Group: ivGroupQuota, Label: "单账号最多面试场次", Kind: "int", Default: 50, Min: 1, Max: 1000,
			Desc: "历史配置；当前没有运行时读取点（审计清单标记）。", Reader: "未读取（配置留档）", Storage: "server_json", Path: []string{"interview", "max_sessions"}, Unwired: true},
		{Key: "interview.free_daily", Group: ivGroupQuota, Label: "免费层每日场次", Kind: "int", Default: 3, Min: 0, Max: 50,
			Desc: "免费用户每日免费面试场次（deepdig 免费漏斗同源读取）。", Reader: "deepdig.Service.freeInterviewsRemaining → Interview.FreeDaily", Storage: "server_json", Path: []string{"interview", "free_daily"}},
		{Key: "interview.drill_daily_free", Group: ivGroupQuota, Label: "刷题每日免费上限", Kind: "int", Default: 50, Min: 0, Max: 500,
			Desc: "刷题防刷闸；当前没有运行时读取点（审计清单标记）。", Reader: "未读取（配置留档）", Storage: "server_json", Path: []string{"interview", "drill_daily_free"}, Unwired: true},
		{Key: "interview.live_quota_std", Group: ivGroupQuota, Label: "LIVE 基础版场/季", Kind: "int", Default: 0, Min: 0, Max: 1000,
			Desc: "历史 LIVE 额度；当前 Interview 实际走 SKU grants，不读此项。", Reader: "未读取（已由 SKU 取代）", Storage: "server_json", Path: []string{"interview", "live_quota_std"}, Unwired: true},
		{Key: "interview.live_quota_pro", Group: ivGroupQuota, Label: "LIVE 高级版场/季", Kind: "int", Default: 0, Min: 0, Max: 1000,
			Desc: "历史 LIVE 额度；当前 Interview 实际走 SKU grants，不读此项。", Reader: "未读取（已由 SKU 取代）", Storage: "server_json", Path: []string{"interview", "live_quota_pro"}, Unwired: true},
		{Key: "quota.interview_pack.size", Group: ivGroupQuota, Label: "旧面试包折算场次", Kind: "int", Default: 5, Min: 1, Max: 1000,
			Desc: "仅用于旧 entitlement interview_pack 行的折算；新购买实际到账看 SKU interview_pack.grants.interview_full（下方 SKU 卡）。", Reader: "entitlements.PackSize / GET /api/interview/pack", Storage: "config_items"},
	}
	return append(append(append(append(voice, flow...), profiles...), report...), quota...)
}

// interviewParamRows 当前值（server.json + config_items）＋目录元数据。
func (s *Server) interviewParamRows() ([]ivParamRow, string, string, error) {
	s.Cfg.MaybeReload()
	var root map[string]any
	if err := json.Unmarshal(s.Cfg.ServerRaw(), &root); err != nil {
		return nil, "", "", err
	}
	iv := s.Cfg.Server().Interview
	personaOpts := make([]string, 0, len(iv.Personas))
	for _, p := range iv.Personas {
		personaOpts = append(personaOpts, p.Key)
	}
	if len(personaOpts) == 0 {
		personaOpts = []string{"gentle", "pressure", "fastpace"}
	}
	rows := make([]ivParamRow, 0, len(interviewParamSpecs()))
	for _, sp := range interviewParamSpecs() {
		cur := sp.Default
		switch sp.Storage {
		case "config_items":
			cur = cfgval.IntCat(s.Store.DB, sp.Key, orInt(sp.Default, 5))
		default:
			if v, ok := mapPathValue(root, sp.Path); ok && v != nil {
				cur = v
			}
		}
		row := ivParamRow{Key: sp.Key, Group: sp.Group, Kind: sp.Kind, Label: sp.Label, Desc: sp.Desc, Reader: sp.Reader,
			Storage: sp.Storage, Current: cur, Default: sp.Default, Min: sp.Min, Max: sp.Max,
			Options: append([]string(nil), sp.Options...), Locked: sp.Locked, Unwired: sp.Unwired}
		if sp.Key == "interview.default_persona" {
			row.Options = personaOpts
		}
		rows = append(rows, row)
	}
	by, at := s.latestInterviewConfigAudit()
	return rows, by, at, nil
}

func (s *Server) latestInterviewConfigAudit() (string, string) {
	var actor, at string
	err := s.Store.DB.QueryRow(`SELECT admin_id, created_at FROM admin_audit WHERE action LIKE 'interview_config%' ORDER BY id DESC LIMIT 1`).Scan(&actor, &at)
	if err != nil {
		return "—", "—"
	}
	return orStr3(actor, "—"), orStr3(at, "—")
}

// interviewRoundsFormHTML r72：四轮 + 追问档位可视化编辑（写 interview.rounds[]/followup_tiers[]）。
func (s *Server) interviewRoundsFormHTML(b *strings.Builder) {
	iv := s.Cfg.Server().Interview
	b.WriteString(`<div class="pp-card"><h3>四轮（HR / 一面 / 二面 / 终面）</h3><div class="pp-muted">保存写 <code>interview.rounds[]</code>；读取：<code>interview.Service.roundCfg / prepareRoundQuestions / GET /api/interview/catalog</code>。seat 只读。</div><div class="table-scroll"><table><tr><th>轮次</th><th>题库量 1–200</th><th>主线 1–30</th><th>难度 min/max 0–1</th><th>role_brief</th><th>focus</th><th>avoid</th><th>seat</th></tr>`)
	for _, rd := range iv.Rounds {
		prefix := "round_" + rd.Key + "_"
		fmt.Fprintf(b, `<tr><td><b>%s</b><div class="pp-muted">%s</div></td>`, esc(rd.Name), esc(rd.Key))
		fmt.Fprintf(b, `<td><input class="pp-input" name="%sbank_size" value="%d" size="5"></td>`, prefix, rd.BankSize)
		fmt.Fprintf(b, `<td><input class="pp-input" name="%squestion_count" value="%d" size="5"></td>`, prefix, rd.QuestionCount)
		fmt.Fprintf(b, `<td><input class="pp-input" name="%sdifficulty_min" value="%.2f" size="5"> / <input class="pp-input" name="%sdifficulty_max" value="%.2f" size="5"></td>`, prefix, rd.DifficultyMin, prefix, rd.DifficultyMax)
		fmt.Fprintf(b, `<td><input class="pp-input" name="%srole_brief" value="%s" size="28"></td>`, prefix, esc(rd.RoleBrief))
		fmt.Fprintf(b, `<td><input class="pp-input" name="%sfocus" value="%s" size="24"></td>`, prefix, esc(rd.Focus))
		fmt.Fprintf(b, `<td><input class="pp-input" name="%savoid" value="%s" size="24"></td>`, prefix, esc(rd.Avoid))
		fmt.Fprintf(b, `<td><code>%s</code></td></tr>`, esc(rd.Seat))
	}
	b.WriteString(`</table></div></div>`)
	b.WriteString(`<div class="pp-card"><h3>追问档位</h3><div class="pp-muted">权益 units 为半次单位（1.0 次=2 单位）；读取：<code>interview.Service.followupTierCfg / Create 扣减 / Catalog</code>。</div><div class="table-scroll"><table><tr><th>档位</th><th>追问数 0–20</th><th>权益 1–10 单位</th><th>默认</th></tr>`)
	for _, t := range iv.FollowupTiers {
		prefix := "tier_" + t.Key + "_"
		fmt.Fprintf(b, `<tr><td><b>%s</b><div class="pp-muted">%s</div></td><td><input class="pp-input" name="%sfollowups" value="%d" size="5"></td><td><input class="pp-input" name="%sunits" value="%d" size="5"></td><td>%s</td></tr>`,
			esc(t.Name), esc(t.Key), prefix, t.Followups, prefix, t.Units, map[bool]string{true: "默认", false: ""}[t.Default])
	}
	b.WriteString(`</table></div><div class="pp-muted" style="margin-top:8px">默认档位：<select class="pp-input" name="default_tier">`)
	for _, t := range iv.FollowupTiers {
		sel := ""
		if t.Key == iv.DefaultFollowupTier {
			sel = " selected"
		}
		fmt.Fprintf(b, `<option value="%s"%s>%s</option>`, esc(t.Key), sel, esc(t.Name))
	}
	b.WriteString(`</select></div></div>`)
}

// 防止 config 仅被方法体类型引用而误报（Go 编译期使用）。
var _ = config.RoundCfg{}

func (s *Server) handlePlatformInterview(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	rows, by, at, err := s.interviewParamRows()
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取面试配置失败: "+err.Error())
		return
	}
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>面试参数（server.json interview 段 · 热更）</h3><div class="pp-muted">保存写 server.json → <code>ForceReload</code>，<b>无需重启</b>；面试包折算键写 <code>config_items</code>。最近更新：<b>` + esc(by) + `</b> · ` + esc(at) + `。公开投影：<a href="/api/interview/catalog" target="_blank">/api/interview/catalog</a>；SKU 权益在 <a href="/admin/product/skus">/admin/product/skus</a>。</div></div>`)
	if msg := strings.TrimSpace(r.URL.Query().Get("msg")); msg != "" {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #16A34A">✅ ` + esc(msg) + `</div>`)
	}
	if msg := strings.TrimSpace(r.URL.Query().Get("err")); msg != "" {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #DC2626">❌ ` + esc(msg) + `</div>`)
	}
	b.WriteString(`<form method="post" action="/admin/platform/interview/save">`)
	s.interviewRoundsFormHTML(&b)
	for _, group := range []string{ivGroupVoice, ivGroupFlow, ivGroupProfiles, ivGroupReport, ivGroupQuota} {
		fmt.Fprintf(&b, `<div class="pp-card"><h3>%s</h3><div class="table-scroll"><table><tr><th style="width:250px">参数</th><th>当前 / 默认 / 范围</th><th>说明 / 读取点</th><th style="width:220px">修改</th></tr>`, esc(group))
		for _, row := range rows {
			if row.Group != group {
				continue
			}
			unwired := ""
			if row.Unwired {
				unwired = ` <span class="pp-badge low">未接线</span>`
			}
			fmt.Fprintf(&b, `<tr><td><code>%s</code>%s<div class="pp-muted">%s</div></td><td><b>%s</b><div class="pp-muted">默认 %s%s</div></td><td>%s<div class="pp-muted">读取：%s</div></td><td>%s</td></tr>`,
				esc(row.Key), unwired, esc(row.Label), esc(ivValueText(row.Current)), esc(ivValueText(row.Default)), ivRangeText(row),
				esc(row.Desc), esc(row.Reader), ivInputHTML(row))
		}
		b.WriteString(`</table></div></div>`)
	}
	b.WriteString(`<div class="pp-card"><label class="pp-muted">操作人 <input class="pp-input" name="actor" placeholder="ops" style="max-width:180px"></label> <button class="pp-btn" type="submit">保存并热更</button><span class="pp-muted">只提交改动的字段也可以；mini 300s/4 题锁定不可改。</span></div></form>`)
	b.WriteString(s.interviewSKUCardHTML())
	b.WriteString(`<div class="pp-card"><h3>未接线 / 硬编码审计（只列清单，不改行为）</h3><div class="pp-muted">` + interviewAuditHTML() + `</div></div>`)
	s.finalPage(w, r, "interview", "面试参数配置", "语音 / 流程 VAD/ASR / 题量时长 / 报告 / 额度 · 保存即热更", b.String())
}

func (s *Server) handleAdminInterviewConfigJSON(w http.ResponseWriter, r *http.Request) {
	rows, by, at, err := s.interviewParamRows()
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, err.Error())
		return
	}
	iv := s.Cfg.Server().Interview
	WriteJSON(w, http.StatusOK, map[string]any{"params": rows, "updated_by": by, "updated_at": at,
		"rounds": iv.Rounds, "followup_tiers": iv.FollowupTiers,
		"time":    map[string]any{"session_max_minutes": iv.SessionMaxMinutes, "followup_stop_seconds": iv.FollowupStopSeconds, "hard_stop_seconds": iv.HardStopSeconds, "idle_prompt_seconds": iv.IdlePromptSeconds, "idle_abandon_seconds": iv.IdleAbandonSeconds},
		"echo":    map[string]any{"silence_enabled": iv.EchoSilenceEnabled, "window_factor": iv.EchoWindowFactor, "barge_in_sustain_ms": iv.BargeInSustainMs},
		"retired": []string{"eval.enabled", "eval.batch_size", "eval.wait_ms", "eval.timeout_ms"},
		"note":    "server.json interview 段热更；quota.interview_pack.size 写 config_items；SKU 权益在 /admin/product/skus"})
}

func (s *Server) handlePlatformInterviewSave(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = "ops"
	}
	specs := interviewParamSpecs()
	serverUpdates := map[string]any{}
	packSize := 0
	havePack := false
	current := s.Cfg.Server().Interview
	rounds := append([]config.RoundCfg(nil), current.Rounds...)
	tiers := append([]config.FollowupTierCfg(nil), current.FollowupTiers...)
	haveRoundTier := false
	for i := range rounds {
		rd := &rounds[i]
		prefix := "round_" + rd.Key + "_"
		if _, ok := r.Form[prefix+"bank_size"]; !ok {
			continue
		}
		haveRoundTier = true
		bank, err := strconv.Atoi(strings.TrimSpace(r.FormValue(prefix + "bank_size")))
		if err != nil || bank < 1 || bank > 200 {
			s.redirectInterviewPage(w, r, "err="+url.QueryEscape(rd.Key+" 题库量需在 1–200"))
			return
		}
		qc, err := strconv.Atoi(strings.TrimSpace(r.FormValue(prefix + "question_count")))
		if err != nil || qc < 1 || qc > 30 {
			s.redirectInterviewPage(w, r, "err="+url.QueryEscape(rd.Key+" 主线题量需在 1–30"))
			return
		}
		dmin, e1 := strconv.ParseFloat(strings.TrimSpace(r.FormValue(prefix+"difficulty_min")), 64)
		dmax, e2 := strconv.ParseFloat(strings.TrimSpace(r.FormValue(prefix+"difficulty_max")), 64)
		if e1 != nil || e2 != nil || dmin < 0 || dmax > 1 || dmin > dmax {
			s.redirectInterviewPage(w, r, "err="+url.QueryEscape(rd.Key+" 难度范围需在 0–1 且 min≤max"))
			return
		}
		rd.BankSize, rd.QuestionCount, rd.DifficultyMin, rd.DifficultyMax = bank, qc, dmin, dmax
		rd.RoleBrief = strings.TrimSpace(r.FormValue(prefix + "role_brief"))
		rd.Focus = strings.TrimSpace(r.FormValue(prefix + "focus"))
		rd.Avoid = strings.TrimSpace(r.FormValue(prefix + "avoid"))
	}
	for i := range tiers {
		tc := &tiers[i]
		prefix := "tier_" + tc.Key + "_"
		if _, ok := r.Form[prefix+"followups"]; !ok {
			continue
		}
		haveRoundTier = true
		n, err := strconv.Atoi(strings.TrimSpace(r.FormValue(prefix + "followups")))
		if err != nil || n < 0 || n > 20 {
			s.redirectInterviewPage(w, r, "err="+url.QueryEscape(tc.Key+" 追问数需在 0–20"))
			return
		}
		u, err := strconv.Atoi(strings.TrimSpace(r.FormValue(prefix + "units")))
		if err != nil || u < 1 || u > 10 {
			s.redirectInterviewPage(w, r, "err="+url.QueryEscape(tc.Key+" 权益需在 1–10 半次单位"))
			return
		}
		tc.Followups, tc.Units = n, u
	}
	defaultTier := strings.TrimSpace(r.FormValue("default_tier"))
	haveDefaultTier := defaultTier != ""
	validDefault := false
	for _, t := range tiers {
		if t.Key == defaultTier {
			validDefault = true
		}
	}
	if haveDefaultTier && !validDefault {
		s.redirectInterviewPage(w, r, "err="+url.QueryEscape("默认追问档位不存在"))
		return
	}
	for _, sp := range specs {
		if sp.Locked {
			continue
		}
		if sp.Key == "interview.default_persona" {
			for _, p := range s.Cfg.Server().Interview.Personas {
				sp.Options = append(sp.Options, p.Key)
			}
		}
		if sp.Storage == "config_items" {
			if _, ok := r.Form[sp.Key]; !ok {
				continue
			}
			v, err := ivParseValue(sp, r)
			if err != nil {
				s.redirectInterviewPage(w, r, "err="+url.QueryEscape(err.Error()))
				return
			}
			packSize = orInt(v, 5)
			havePack = true
			continue
		}
		if _, ok := r.Form[sp.Key]; !ok {
			continue
		}
		v, err := ivParseValue(sp, r)
		if err != nil {
			s.redirectInterviewPage(w, r, "err="+url.QueryEscape(err.Error()))
			return
		}
		serverUpdates[sp.Key] = v
	}
	if len(serverUpdates) == 0 && !havePack && !haveRoundTier && !haveDefaultTier {
		s.redirectInterviewPage(w, r, "err="+url.QueryEscape("没有可保存的参数"))
		return
	}
	if len(serverUpdates) > 0 || haveRoundTier || haveDefaultTier {
		ok := s.mutateServerJSON(w, r, "interview_config_save", func(root map[string]any) error {
			for _, sp := range specs {
				v, ok := serverUpdates[sp.Key]
				if !ok {
					continue
				}
				if err := mapPathSet(root, sp.Path, v); err != nil {
					return fmt.Errorf("%s: %w", sp.Key, err)
				}
			}
			if haveRoundTier || haveDefaultTier {
				ivm, _ := root["interview"].(map[string]any)
				if ivm == nil {
					ivm = map[string]any{}
					root["interview"] = ivm
				}
				if haveDefaultTier {
					for i := range tiers {
						tiers[i].Default = tiers[i].Key == defaultTier
					}
				}
				if haveRoundTier {
					rv := make([]any, 0, len(rounds))
					for _, x := range rounds {
						rv = append(rv, map[string]any{"key": x.Key, "name": x.Name, "seat": x.Seat,
							"bank_size": x.BankSize, "question_count": x.QuestionCount,
							"difficulty_min": x.DifficultyMin, "difficulty_max": x.DifficultyMax,
							"role_brief": x.RoleBrief, "focus": x.Focus, "avoid": x.Avoid})
					}
					tv := make([]any, 0, len(tiers))
					for _, x := range tiers {
						tv = append(tv, map[string]any{"key": x.Key, "name": x.Name, "followups": x.Followups, "units": x.Units, "default": x.Default})
					}
					ivm["rounds"] = rv
					ivm["followup_tiers"] = tv
				}
				if haveDefaultTier {
					ivm["default_followup_tier"] = defaultTier
				}
			}
			// 硬规则：mini 永远 300s / 4 题；即使工具/旧表单提交了别的值也覆盖。
			if err := mapPathSet(root, []string{"interview", "profiles", "mini", "duration_sec"}, 300); err != nil {
				return err
			}
			if err := mapPathSet(root, []string{"interview", "profiles", "mini", "question_count"}, 4); err != nil {
				return err
			}
			if err := mapPathSet(root, []string{"interview", "profiles", "mini", "max_followups_per_question"}, 1); err != nil {
				return err
			}
			return nil
		})
		if !ok {
			return
		}
	}
	if havePack {
		if _, err := s.Admin2.SetConfigItem(actor, "quota.interview_pack.size", packSize, "interview config page"); err != nil {
			s.redirectInterviewPage(w, r, "err="+url.QueryEscape("server.json 已保存；面试包大小保存失败: "+err.Error()))
			return
		}
	}
	s.auditInterviewConfig(actor, fmt.Sprintf("server=%d pack=%v", len(serverUpdates), havePack))
	s.redirectInterviewPage(w, r, "msg="+url.QueryEscape("已保存并热更（"+actor+"）；Interview Catalog / ResolveInterview 下一次请求即读到新值"))
}

func (s *Server) redirectInterviewPage(w http.ResponseWriter, r *http.Request, query string) {
	http.Redirect(w, r, "/admin/platform/interview?"+query, http.StatusFound)
}

func (s *Server) auditInterviewConfig(actor, summary string) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.Store.DB.Exec(`INSERT INTO admin_audit(admin_id, action, target, before_json, after_json, created_at)
		VALUES(?,?,?,?,?,?)`, actor, "interview_config_save", "server.json#interview", "{}", trunc(summary, 4000), now)
}

func (s *Server) interviewSKUCardHTML() string {
	items := configcatalog.LoadCatalogSKUs(s.Store.DB)
	if len(items) == 0 {
		items = configcatalog.DefaultCatalogSKUs()
	}
	byID := map[string]configcatalog.CatalogSKU{}
	for _, it := range items {
		byID[it.ID] = it
	}
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>面试 SKU 权益（统一目录 · 改这里全产品生效）</h3><div class="pp-muted">完整/快面/面试包均由 <code>catalog.skus.grants</code> 声明；<code>entitlements.ResolveInterview</code> 每次请求直接读目录，改完下一次请求生效。编辑入口：<a href="/admin/product/skus">产品 → SKU 与权益</a>。</div><div class="table-scroll"><table><tr><th>SKU</th><th>kind</th><th>interview_full</th><th>interview_quick</th><th>备注</th></tr>`)
	for _, id := range []string{"std_monthly", "brag_monthly", configcatalog.InviteSKUID, "interview_pack"} {
		it, ok := byID[id]
		if !ok {
			continue
		}
		note := ""
		switch id {
		case "interview_pack":
			note = "one_off：一次购买发放 interview_full 次数（当前 SKU 定义的包大小）"
		case configcatalog.InviteSKUID:
			note = "邀请制默认：完整 1 + 快面 1；历史 entitlement 行 gray_invite_30d 读同一套面试 grants"
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code> %s</td><td>%s</td><td>%d</td><td>%d</td><td class="pp-muted">%s</td></tr>`,
			esc(id), esc(it.Name), esc(it.Kind), it.Grants["interview_full"], it.Grants["interview_quick"], esc(note))
	}
	b.WriteString(`</table></div></div>`)
	return b.String()
}

func interviewAuditHTML() string {
	items := []string{
		"<code>interview.Create</code> 仍硬编码四席题量（Ruth 6 / Vera 8 / Dean 6 / Sterling 4）与 quick 固定 4 题；profiles.*.question_count 对标准场会被席位覆盖。",
		"<code>params.go</code> 仍硬编码 DefaultPace=0.5、DefaultDifficulty=0.5、provider/client 语速基数；<code>default_difficulty</code> 当前只是 Catalog 投影，Create 未传时仍用常量。",
		"<code>normalizeTimbre</code> 未知值回退「亲和」；<code>personaByKey</code>/<code>interviewerByID</code> 仍回退 gentle/mei，未读 <code>default_persona</code>。",
		"报告 <code>reference_answer/growth_advice</code> 由 INTERVIEW_REPORT_EN/ZH 无条件生成；<code>report_reference_answers</code>/<code>report_ability_advice</code> 目前仅 Catalog 投影，未接报告生成分支；best_answers/suggestions/coverage 也仍总是生成。",
		"<code>interview.max_sessions</code>、<code>live_quota_std</code>、<code>live_quota_pro</code>、<code>drill_daily_free</code> 当前无运行时读取点（可改但暂不影响行为）。",
		"<code>interview.sprint.max_minutes/question_count/sessions_per_pack</code> 当前仅配置留档；冲刺包座位按 entitlements 行数计。",
		"面试包存在双口径：实际发放/扣减看 SKU <code>interview_pack.grants.interview_full</code>；旧 <code>quota.interview_pack.size</code> 只折算旧 entitlement 行。",
		"<code>free_daily</code> 由 deepdig 免费漏斗读取，不是 Interview Create 的硬闸；免费终身面试次数仍是 config_items <code>quota.free.interview_full_total/quick_total</code>（代码兜底 1/1）。",
		"非面试权益的<b>基础</b>月额度仍由 <code>quota.&lt;tier&gt;.*</code> 决定；SKU grants 是增量（entitlements.inviteExtras / caps），所以“改 SKU”能全产品生效，但不是唯一来源。",
	}
	return `<ul>` + func() string {
		var b strings.Builder
		for _, s := range items {
			b.WriteString("<li>" + s + "</li>")
		}
		return b.String()
	}() + `</ul>`
}

/* ---------- 表单解析 / JSON path ---------- */

func ivParseValue(sp ivParamSpec, r *http.Request) (any, error) {
	switch sp.Kind {
	case "bool":
		vals := r.Form[sp.Key]
		on := false
		for _, v := range vals {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "1", "true", "on", "yes":
				on = true
			}
		}
		return on, nil
	case "int":
		raw := strings.TrimSpace(r.FormValue(sp.Key))
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("%s 不是合法整数: %q", sp.Key, raw)
		}
		if float64(n) < sp.Min || float64(n) > sp.Max {
			return nil, fmt.Errorf("%s 超出范围 %.0f..%.0f", sp.Key, sp.Min, sp.Max)
		}
		return n, nil
	case "float":
		raw := strings.TrimSpace(r.FormValue(sp.Key))
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("%s 不是合法数字: %q", sp.Key, raw)
		}
		if f < sp.Min || f > sp.Max {
			return nil, fmt.Errorf("%s 超出范围 %g..%g", sp.Key, sp.Min, sp.Max)
		}
		return f, nil
	case "list":
		raw := strings.TrimSpace(r.FormValue(sp.Key))
		out := []string{}
		seen := map[string]bool{}
		for _, part := range strings.Split(raw, ",") {
			v := strings.TrimSpace(part)
			if v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		return out, nil
	case "enum":
		v := strings.TrimSpace(r.FormValue(sp.Key))
		for _, opt := range sp.Options {
			if v == opt {
				return v, nil
			}
		}
		return nil, fmt.Errorf("%s 不是合法枚举值: %q", sp.Key, v)
	default:
		v := strings.TrimSpace(r.FormValue(sp.Key))
		if v == "" {
			return nil, fmt.Errorf("%s 不能为空", sp.Key)
		}
		return v, nil
	}
}

func mapPathValue(root map[string]any, path []string) (any, bool) {
	var cur any = root
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func mapPathSet(root map[string]any, path []string, val any) error {
	if len(path) == 0 {
		return fmt.Errorf("empty path")
	}
	cur := root
	for i, key := range path[:len(path)-1] {
		next, ok := cur[key]
		if !ok || next == nil {
			m := map[string]any{}
			cur[key] = m
			cur = m
			continue
		}
		m, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("%s 不是对象", strings.Join(path[:i+1], "."))
		}
		cur = m
	}
	cur[path[len(path)-1]] = val
	return nil
}

func ivValueText(v any) string {
	switch x := v.(type) {
	case []string:
		return strings.Join(x, ", ")
	case []any:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			parts = append(parts, fmt.Sprint(it))
		}
		return strings.Join(parts, ", ")
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return "—"
	}
	return fmt.Sprint(v)
}

func ivRangeText(row ivParamRow) string {
	if row.Kind == "bool" {
		return " / true|false"
	}
	if row.Min == 0 && row.Max == 0 {
		return ""
	}
	return fmt.Sprintf(" / %.4g..%.4g", row.Min, row.Max)
}

func ivInputHTML(row ivParamRow) string {
	if row.Locked {
		return `<input class="pp-input" value="` + esc(ivValueText(row.Current)) + `" readonly><div class="pp-muted">锁定</div>`
	}
	name := esc(row.Key)
	switch row.Kind {
	case "bool":
		on := row.Current == true
		check := ""
		if on {
			check = " checked"
		}
		return `<input type="hidden" name="` + name + `" value="0"><label class="pp-muted"><input type="checkbox" name="` + name + `" value="1"` + check + `> 启用</label>`
	case "enum":
		var b strings.Builder
		b.WriteString(`<select class="pp-input" name="` + name + `">`)
		for _, opt := range row.Options {
			sel := ""
			if fmt.Sprint(row.Current) == opt {
				sel = " selected"
			}
			b.WriteString(`<option value="` + esc(opt) + `"` + sel + `>` + esc(opt) + `</option>`)
		}
		b.WriteString(`</select>`)
		return b.String()
	case "int":
		return `<input class="pp-input" type="number" step="1" min="` + strconv.Itoa(int(row.Min)) + `" max="` + strconv.Itoa(int(row.Max)) + `" name="` + name + `" value="` + esc(ivValueText(row.Current)) + `">`
	case "float":
		return `<input class="pp-input" type="number" step="0.01" min="` + strconv.FormatFloat(row.Min, 'f', -1, 64) + `" max="` + strconv.FormatFloat(row.Max, 'f', -1, 64) + `" name="` + name + `" value="` + esc(ivValueText(row.Current)) + `">`
	case "list":
		return `<input class="pp-input" name="` + name + `" value="` + esc(ivValueText(row.Current)) + `" placeholder="逗号分隔">`
	}
	return `<input class="pp-input" name="` + name + `" value="` + esc(ivValueText(row.Current)) + `">`
}

func orInt(v any, def int) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n)
		}
	}
	return def
}
