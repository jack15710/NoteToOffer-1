// Package config 实现两区制配置装载与热更新（设计继承 alpha14，schema 换 v3 新产品形态）。
// 下发区 public.json（flow/copy）：经 /api/config/public 下发客户端（ETag 缓存）。
// 驻留区 server.json（model/quotas/pricing/flags/...）与 prompts/*.json：仅服务端读取，永不下发。
// 热更机制：全目录 mtime 指纹比对 → 变化才重载 → 失败静默保留旧配置（下次再试）。
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/score"
)

/* ---------- 提示词槽位（L1 片段 + L2 槽位，语法继承 alpha14） ---------- */

// Fragment L1 共享片段（人设/评分口径/证据规范/红线/JSON 纪律）
type Fragment struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Body    string `json:"body"`
}

// Section L2 槽位中的每一段
type Section struct {
	SectionID string   `json:"section_id"`
	Body      string   `json:"body"`
	Refs      []string `json:"refs,omitempty"`      // 引用的 L1 片段 id
	Variables []string `json:"variables,omitempty"` // 声明可注入变量
	Cache     string   `json:"cache,omitempty"`     // prefix | tail（缺省自动：无变量段=前缀，有变量段=尾部）—— v3.5 缓存纪律：前缀逐字节稳定，动态量永不进前缀
}

// Slot L2 槽位模板（后台整文件 JSON 热更）
type Slot struct {
	SlotID          string    `json:"slot_id"`
	Version         int       `json:"version"`
	Status          string    `json:"status"` // active | dormant | retired
	Sections        []Section `json:"sections"`
	Variables       []string  `json:"variables,omitempty"`
	Language        string    `json:"language,omitempty"` // en/zh；空=语言中立
	CompatibleShell []string  `json:"compatible_shell,omitempty"`
}

/* ---------- 驻留区 schema（v3 新产品形态） ---------- */

// ModelCfg 模型与调用参数（v3.9.14 生产纪律版）
// 旧路由链字段（supplier / names / routes / default_route 的 glm-4.6 缺省）已全部移除；
// v3.9.14 再废 stream_enabled / timeout_seconds——LLM 调用一律流式（无开关），
// 超时=流断 60s 空闲超时（有数据永不超时），不再有总超时配置。
// 模型唯一来源 = 模型库条目 + 工作流绑定/全局默认；未配置的节点调用时硬报错。
type ModelCfg struct {
	Temperature float64                `json:"temperature"`
	MaxOut      map[string]int         `json:"max_output_tokens"`
	RepairMax   int                    `json:"repair_max"`
	Backoff     []int                  `json:"backoff_seconds"`
	LLMLog      LLMLogCfg              `json:"llm_log"`
	Providers   map[string]LLMProvider `json:"providers"`    // 供应商接入参数（api_key 可后台热配；仅作条目未配接入点时的 legacy 兜底）
	Cache       LLMCacheCfg            `json:"cache"`        // 缓存策略（隐式自动 / 火山显式）
	Pricing     []LLMPrice             `json:"pricing"`      // 成本核算表（元/百万 token；运营分析用）
	CostProfile CostProfileCfg         `json:"cost_profile"` // 每场成本测算口径（选定方案即可见；缺省用内置标准口径）
}

// CostProfileCfg 每场成本测算口径（v3.5.1）：按槽位给出一场"标准面试/一次深挖"的
// token 结构（miss=未命中输入 / cached=前缀命中 / out=输出），测算器按路由×价目表直接算钱。
type CostProfileCfg struct {
	Interview   []ProfileCall `json:"interview"`    // 一场标准面试（6 题 + 2 轮评估）
	DeepDig     []ProfileCall `json:"deepdig"`      // 一次简历深挖（S11 主产出 + S12 方向卡）
	SprintVoice SprintVoice   `json:"sprint_voice"` // 高品质冲刺包云语音轨口径
}

// ProfileCall 单槽位测算条目
type ProfileCall struct {
	Slot         string `json:"slot"`
	Calls        int    `json:"calls"`         // 一场内调用次数
	MissTokens   int    `json:"miss_tokens"`   // 每次调用未命中输入 token（动态尾部）
	CachedTokens int    `json:"cached_tokens"` // 每次调用前缀命中 token（简历/JD 大头）
	OutTokens    int    `json:"out_tokens"`    // 每次调用输出 token
}

// SprintVoice 冲刺包云语音轨测算口径
type SprintVoice struct {
	ASRSeconds int `json:"asr_seconds"` // 一场云端转写音频秒数
	TTSChars   int `json:"tts_chars"`   // 一场云端合成文本字符数
}

// LLMProvider 供应商接入参数（仅服务端驻留；api_key 支持 env 覆盖）
type LLMProvider struct {
	BaseURL      string            `json:"base_url"`      // OpenAI 兼容根（…/api/v3 等对应各家）
	APIKey       string            `json:"api_key"`       // 密钥（后台可配；写入 server.json 需自行保管）
	APIKeyEnv    string            `json:"api_key_env"`   // 环境变量名（优先于 api_key；生产推荐）
	ExtraHeaders map[string]string `json:"extra_headers"` // 火山方舟等自定义头
	CacheMode    string            `json:"cache_mode"`    // auto | implicit | explicit | off（供应商级默认）
	// APIVersion 仅 Azure OpenAI 使用（query api-version；空=环境变量 AZURE_OPENAI_API_VERSION，
	// 再空=2024-10-21）。其他 OpenAI 兼容供应商忽略。
	APIVersion string `json:"api_version,omitempty"`
}

// LLMCacheCfg 缓存策略：隐式（DeepSeek/OpenAI/Qwen 自动前缀缓存）+ 火山显式（context/create）
type LLMCacheCfg struct {
	Mode               string `json:"mode"`                 // auto | implicit | explicit | off
	ExplicitTTLMinutes int    `json:"explicit_ttl_minutes"` // 显式缓存保留时长（火山）
	MinPrefixTokens    int    `json:"min_prefix_tokens"`    // 前缀小于该值不值得显式缓存
}

// LLMPrice 成本核算条目（元/百万 token；cached 为命中价）
type LLMPrice struct {
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	InYuanPerM       float64 `json:"in_yuan_per_m"`
	OutYuanPerM      float64 `json:"out_yuan_per_m"`
	CacheHitYuanPerM float64 `json:"cache_hit_yuan_per_m"`
}

type LLMLogCfg struct {
	Enabled   *bool `json:"enabled"`
	KeepFiles int   `json:"keep_files"`
	KeepDays  int   `json:"keep_days"`
}

// DeepDigCfg 深挖两火参数（v3 新增）
type DeepDigCfg struct {
	FreeMonthly     int `json:"free_monthly"`          // 免费深挖次数/月（v10：3）
	ResumeMinChars  int `json:"resume_min_chars"`      // 简历输入下限
	ResumeMaxChars  int `json:"resume_max_chars"`      // 简历输入上限
	JDMinChars      int `json:"jd_min_chars"`          // JD 输入下限
	JDMaxChars      int `json:"jd_max_chars"`          // JD 输入上限
	IntentMaxChars  int `json:"intent_max_chars"`      // 方向意向自由文本上限
	ProbeQuestions  int `json:"probe_questions"`       // 摸底题数（首动线 06 屏）
	DirectionCount  int `json:"direction_count"`       // 方向卡数量（5）
	UnderratedCount int `json:"underrated_count"`      // 低估三件事
	FirstBatchQs    int `json:"first_batch_questions"` // 首批摸题序列题数（5）
	// v3.11.0 PRD v1.5 FR-B：等待页真实进度——阶段权重（后台热更；按模式归一化后使用）
	ProgressWeights DeepDigProgressWeights `json:"progress_weights"`
	// v3.11.0 FR-B：每阶段预期字符数（0=自动：历史中位 tokens_out×4 → 冷启动缺省 S11=12000 / S12=4000）
	ProgressChars DeepDigProgressChars `json:"progress_chars"`
	// v4.0 圆桌评审参数（§5.3/§5.7/§5.10；缺省见 DefaultRoundtable）
	Roundtable RoundtableCfg `json:"roundtable"`
	// v4.2 D13 投递预演（§4.5：灰度键 + 公平使用限额；缺省见 fillDefaults）
	ScreeningEnabled       bool `json:"screening_enabled"`         // 投递预演开关（false=三入口隐藏 + 端点 NOT_FOUND；应急灰度）
	ScreeningHourlyLimit   int  `json:"screening_hourly_limit"`    // 每小时预演上限（20；免费层同指纹二次起出闸但不限次，均计入）
	ScreeningMonthlyLimit  int  `json:"screening_monthly_limit"`   // pro 公平使用月度上限（100，每月 1 日重置）
	ScreeningJdMinChars    int  `json:"screening_jd_min_chars"`    // JD 输入下限（50）
	ScreeningMinIntervalMs int  `json:"screening_min_interval_ms"` // 提交最小间隔毫秒（3000，防刷）
	RawScreeningDisabled   bool `json:"-"`                         // 显式性探针：raw JSON 写了 "screening_enabled": false 时置 true
	// v4.5 随手记（MASTER-42 04 §4.3 灰度键）
	Capture CaptureCfg `json:"capture"`
}

// DeepDigProgressWeights 深挖进度权重（默认 25/75 结构细分：本地快段 25 + LLM 段 75）
type DeepDigProgressWeights struct {
	Submit      float64 `json:"submit"`      // 提交+读取简历（POST start 返回即完成）
	Fingerprint float64 `json:"fingerprint"` // 指纹提取（S11 内）
	Directions  float64 `json:"directions"`  // 双评分与方向（S11 主段，含拒收重生成）
	Gaps        float64 `json:"gaps"`        // 差距清单（S11 内）
	Draft       float64 `json:"draft"`       // 组装简历（S11 内）
	Roundtable  float64 `json:"roundtable"`  // v4.0 圆桌评议（S30 五角色意见，内嵌 fire1→fire2）
	Scoring     float64 `json:"scoring"`     // 评分校准（resume_only 的 S12 市场校准轻量版）
	JDDecode    float64 `json:"jd_decode"`   // JD 三层解码（jd_resume 的 S12；含市场校准）
}

// DeepDigProgressChars 预期字符数覆盖（0=自动）
type DeepDigProgressChars struct {
	S11 int `json:"s11"`
	S12 int `json:"s12"`
	S30 int `json:"s30"` // v4.0：S30 预期字符（0=自动，冷启动缺省 9000）
}

// RoundtableCfg v4.0 圆桌评审参数（§5.3 节奏参数 + §5.7 商业参数 + §5.10 灰度开关）
type RoundtableCfg struct {
	// 节奏（director 参数表，进 config 可调）
	TargetMs      int     `json:"target_ms"`       // 目标总时长（缺省 90000，75-100s 区间内）
	MaxMs         int     `json:"max_ms"`          // 硬封顶（180000）
	MinMs         int     `json:"min_ms"`          // 验收区间下沿（75000）
	DwellMinMs    int     `json:"dwell_min_ms"`    // 单条最小停留（2500）
	DwellPadMs    int     `json:"dwell_pad_ms"`    // 读毕缓冲（1000）
	CPS           float64 `json:"cps"`             // 每秒字符数（5.5）
	GapMs         int     `json:"gap_ms"`          // 角色交接呼吸（1500）
	OpeningMs     int     `json:"opening_ms"`      // 开场入座窗（6000）
	HeartbeatMs   int     `json:"heartbeat_ms"`    // 防冻心跳间隔（3000）
	FreeRevealMax int     `json:"free_reveal_max"` // 每免费角色 reveal 上限（4）
	FreeRevealMin int     `json:"free_reveal_min"` // 每免费角色 reveal 下限（2）
	// 商业（§5.7）
	DirectionQuotaMonthly int `json:"direction_quota_monthly"` // pro 方向重评公平使用额度（30 份/月）
	RereviewRetryMax      int `json:"rereview_retry_max"`      // 解锁重评 job 自动重试次数（2）
	// 灰度（§5.10）
	RtLiveEnabled   bool `json:"rt_live_enabled"` // 直播开关（false=静态简版；上线首月默认全量 live，开关仅作应急回退）
	RawLiveDisabled bool `json:"-"`               // 显式性探针：raw JSON 里写了 "rt_live_enabled": false 时置 true（非下发字段）
}

// DefaultRoundtable v4.0 缺省（与 roundtable.DefaultDirectorParams 同源）
var DefaultRoundtable = RoundtableCfg{
	TargetMs: 90_000, MaxMs: 180_000, MinMs: 75_000,
	DwellMinMs: 2_500, DwellPadMs: 1_000, CPS: 5.5,
	GapMs: 1_500, OpeningMs: 6_000, HeartbeatMs: 3_000,
	FreeRevealMax: 4, FreeRevealMin: 2,
	DirectionQuotaMonthly: 30, RereviewRetryMax: 2,
	RtLiveEnabled: true,
}

// CaptureCfg v4.5 随手记灰度键（04 §4.3：capture_enabled 上线即 true——先 false 便于紧急停闸；radar/digest v4.5.x 总闸默认 false）
type CaptureCfg struct {
	CaptureEnabled     bool `json:"capture_enabled"`      // false → /api/captures 族 NOT_FOUND（应急停闸唯一合法 false 路径）
	OrganizeDailyLimit int  `json:"organize_daily_limit"` // 日整理上限（40——超限顺延次日且无任何付费提示）
	RadarEnabled       bool `json:"radar_enabled"`        // v4.5.x 雷达出卡总闸（v4.5 只落状态位不出卡）
	DigestEnabled      bool `json:"digest_enabled"`       // v4.5.x 每周小结总闸
	RawCaptureDisabled bool `json:"-"`                    // 显式性探针：raw 写 "capture_enabled": false 时置 true
}

// GrowthCfg 成长飞轮参数（v3 新增）
type GrowthCfg struct {
	DailyQuestionsFree int     `json:"daily_questions_free"`  // 免费层每日摸题数（3；基础版+无限）
	DailyBatchSize     int     `json:"daily_batch_size"`      // 「再来一组」批量大小（3）
	StreakGraceDays    int     `json:"streak_grace_days"`     // 断签宽限天数（1，不清零）
	ConfidenceEMA      float64 `json:"confidence_ema"`        // 信心指数 EMA 系数（0-1）
	ConfidenceClose    float64 `json:"confidence_close"`      // got-it 时信心≥阈值 → 差距闭环（70）
	GapCloseToReverify int     `json:"gap_close_to_reverify"` // 差距闭环条数触发位置+1/重验（10）
	PositionStep       int     `json:"position_step"`         // 位置移动步长（+1）
	PositionCap        int     `json:"position_cap"`          // 位置上限（85）
}

// InterviewCfg 面试舱参数（契约 J/K 继承 + 增量 I 场景/人格 + coldstart 业务参数同进程嵌入）
type InterviewCfg struct {
	MaxSessions       int                   `json:"max_sessions"`
	ReportFreeFields  []string              `json:"report_free_fields"`
	Profiles          map[string]ProfileCfg `json:"profiles"`         // 契约 J 预算档位目录
	FreeDaily         int                   `json:"free_daily"`       // 免费层陪练场/日（3）
	DrillDailyFree    int                   `json:"drill_daily_free"` // 刷题防刷闸（50）
	SessionMaxMinutes int                   `json:"session_max_minutes"`
	// r69 沉默超时：前端到 IdlePromptSeconds 无输入 → 提示「可以跳过或说说思路」；
	// 再 IdleAbandonSeconds 仍无输入 → 自动结束出报告。后端 sweeper 用两者之和 + 缓冲兜底。
	IdlePromptSeconds  int              `json:"idle_prompt_seconds"`
	IdleAbandonSeconds int              `json:"idle_abandon_seconds"`
	LiveQuotaStd       int              `json:"live_quota_std"`    // 基础版 LIVE 场/季（0=无）
	LiveQuotaPro       int              `json:"live_quota_pro"`    // 高级版 LIVE（0=无限）
	ASRChunkSeconds    int              `json:"asr_chunk_seconds"` // PCM 分块（28s，对齐 zai ≤30s 限制）
	Scenes             []SceneCfg       `json:"scenes"`            // 增量 I：场景八选
	Personas           []PersonaCfg     `json:"personas"`          // 增量 I：人格三选
	VAD                VADCfg           `json:"vad"`               // 客户端静音检测/复活窗常量（投影下发）
	Eval               EvalCfg          `json:"eval"`              // 分轮评估（beta3.4：答题主线零 LLM）
	TTS                TTSCfg           `json:"tts"`               // 语音合成（真实供应商）
	Interviewers       []InterviewerCfg `json:"interviewers"`      // 面试官名册（含 look 锚点，客户端头像渲染）
	Sprint             SprintCfg        `json:"sprint"`            // v3.5：高品质冲刺包（单次收费，后台处理）

	// r72：四轮（HR/一面/二面/终面）+ 追问档位 + 结束阈值 + 回声参数（后台可调；未配走默认）。
	Rounds              []RoundCfg        `json:"rounds"`
	FollowupTiers       []FollowupTierCfg `json:"followup_tiers"`
	DefaultFollowupTier string            `json:"default_followup_tier"`
	FollowupStopSeconds int               `json:"followup_stop_seconds"`
	HardStopSeconds     int               `json:"hard_stop_seconds"`
	EchoSilenceEnabled  bool              `json:"echo_silence_enabled"`
	EchoGuardMs         int               `json:"echo_guard_ms"`
	EchoWindowMs        int               `json:"echo_window_ms"`
	FinishPhrasesZH     []string          `json:"finish_phrases_zh"`
	FinishPhrasesEN     []string          `json:"finish_phrases_en"`
	FinishPhraseHoldMs  int               `json:"finish_phrase_hold_ms"`
	PreflightTimeoutMs  int               `json:"preflight_timeout_ms"`
	SubmitTimeoutMs     int               `json:"submit_timeout_ms"`
	SubmitMaxFailures   int               `json:"submit_max_failures"`
	EchoWindowFactor    float64           `json:"echo_window_factor"`
	BargeInSustainMs    int               `json:"barge_in_sustain_ms"`

	// r69 后台 /admin/platform/interview 可调默认项（配置投影；运行时行为由面试 agent 接线）。
	DefaultPersona         string   `json:"default_persona"`          // 默认人格 key（gentle/pressure/fastpace）
	DefaultTone            string   `json:"default_tone"`             // 默认音色（亲和/甜美/沉稳/严厉）
	DefaultDifficulty      *float64 `json:"default_difficulty"`       // 面试官难度默认 0..1（nil=0.5）
	ReportReferenceAnswers *bool    `json:"report_reference_answers"` // 报告是否生成参考回答（nil=true）
	ReportAbilityAdvice    *bool    `json:"report_ability_advice"`    // 报告是否生成能力建议（nil=true）
}

// SprintCfg 冲刺包：云端 ASR + 云 TTS + 旗舰模型报告（单次收费后后台处理）
type SprintCfg struct {
	SessionsPerPack int    `json:"sessions_per_pack"` // 每包场次（1）
	MaxMinutes      int    `json:"max_minutes"`       // 冲刺场时长上限（30）
	QuestionCount   int    `json:"question_count"`    // 出题数（6）
	ReportModelTier string `json:"report_model_tier"` // 报告路由档：flagship（routes.s19 优先）
}

// DefaultInterviewRounds r72 四轮出厂值。
func DefaultInterviewRounds() []RoundCfg {
	return []RoundCfg{
		{Key: "hr", Name: "HR 初筛", Seat: "ruth", BankSize: 20, QuestionCount: 8, DifficultyMin: 0.20, DifficultyMax: 0.60,
			RoleBrief: "HR 初筛看动机、稳定性、匹配与红线；不考技术实现细节。",
			Focus:     "求职动机、稳定性、岗位匹配、硬性条件、协作与冲突",
			Avoid:     "深度技术实现、系统设计、八股、薪资细谈"},
		{Key: "r1", Name: "一面", Seat: "vera", BankSize: 40, QuestionCount: 10, DifficultyMin: 0.45, DifficultyMax: 0.95,
			RoleBrief: "一面测专业深度、指标口径与技术判断；追问锋利、要求证据。",
			Focus:     "专业深度、指标口径、技术取舍、故障复盘、真实度核验",
			Avoid:     "泛泛动机、文化匹配、薪资、管理规模"},
		{Key: "r2", Name: "二面", Seat: "dean", BankSize: 30, QuestionCount: 8, DifficultyMin: 0.40, DifficultyMax: 0.90,
			RoleBrief: "二面看跨部门推进、取舍与承重墙经历；只关心 90 天后能否接住这摊活。",
			Focus:     "跨部门推进、ownership、失败复盘、取舍、业务结果",
			Avoid:     "基础八股、重复 HR 动机题、纯技术细节"},
		{Key: "final", Name: "终面", Seat: "sterling", BankSize: 15, QuestionCount: 6, DifficultyMin: 0.30, DifficultyMax: 0.80,
			RoleBrief: "终面看战略判断、成长性、职业观与文化匹配；克制、开放、看天花板。",
			Focus:     "长期规划、行业判断、职业观、文化匹配、成长轨迹",
			Avoid:     "执行细节、八股、技术实现、薪资"},
	}
}

// DefaultFollowupTiers r72 追问档位出厂值（半次单位）。
func DefaultFollowupTiers() []FollowupTierCfg {
	return []FollowupTierCfg{
		{Key: "basic", Name: "基本不追问", Followups: 1, Units: 2, Default: true},
		{Key: "gentle", Name: "温和", Followups: 4, Units: 3},
		{Key: "strict", Name: "严厉", Followups: 6, Units: 4},
	}
}

// SceneCfg 增量 I 场景（八选 + 通用）
type SceneCfg struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Weights     []string `json:"weights"`      // 高权重维（=2）
	Locale      string   `json:"locale"`       // both | domestic | overseas
	QuestionTip string   `json:"question_tip"` // 出题侧重注入
	EvalTip     string   `json:"eval_tip"`     // 终评侧重注入
}

// PersonaCfg 增量 I 人格（三选）
type PersonaCfg struct {
	Key         string  `json:"key"`
	Name        string  `json:"name"`
	Interviewer string  `json:"interviewer"`  // 人设注入（出题/追问）
	DecideTip   string  `json:"decide_tip"`   // 追问决策注入
	TTSRate     float64 `json:"tts_rate"`     // 语速倍率
	TTSPitchHz  float64 `json:"tts_pitch_hz"` // 音高偏移
}

// VADCfg 客户端静音检测常量（coldstart interview.json 同源，经 catalog 投影；iOS DeviceKit 同参数）
type VADCfg struct {
	SilenceMs        int     `json:"silence_ms"`          // 判停静音（2500ms×2 轮）
	Rounds           int     `json:"rounds"`              // 静音判停轮数（2）
	MinAnswerMs      int     `json:"min_answer_ms"`       // 短于此跳过识别（防咳嗽误触发）
	ClosingSilenceMs int     `json:"closing_silence_ms"`  // 收尾语命中后缩短阈值
	NudgeStartMs     int     `json:"nudge_start_ms"`      // 开答后无声多久播轻推音
	SoftWrapSeconds  int     `json:"soft_wrap_seconds"`   // 软收尾
	BargeInSustainMs int     `json:"barge_in_sustain_ms"` // 抢话持续（350ms）
	FirstRoundMs     int     `json:"first_round_ms"`      // 首轮观察窗
	NoiseMult        float64 `json:"noise_mult"`          // 门限=底噪×2.2
	ThreshMin        float64 `json:"thresh_min"`          // clamp(0.0045,0.035)
	ThreshMax        float64 `json:"thresh_max"`
	ReviveSustainMs  int     `json:"revive_sustain_ms"` // 复活窗持续开口
	ReviveGapMs      int     `json:"revive_gap_ms"`
	ReviveMax        int     `json:"revive_max"` // 复活次数（1 防死循环）
	ReviveIdleMs     int     `json:"revive_idle_ms"`
	// r84：waiting/answering 双状态与 ASR 延展（旧 nudge_start_ms/silence_ms/first_round_ms 保留兼容，已由 r84 取代）。
	WaitNudgeMs          int `json:"wait_nudge_ms"`
	WaitConfirmMs        int `json:"wait_confirm_ms"`
	WaitForceEndMs       int `json:"wait_force_end_ms"`
	WaitConfirmTimeoutMs int `json:"wait_confirm_timeout_ms"`
	WaitMaxContinue      int `json:"wait_max_continue"`
	AnswerEndMs          int `json:"answer_end_ms"`
	ASRExtendMax         int `json:"asr_extend_max"`
	ASRExtendMs          int `json:"asr_extend_ms"`
	MaxAnswerSec         int `json:"max_answer_sec"`
}

// EvalCfg 分轮评估参数（beta3.4：题间零 LLM，每 batch 触发一次）
type EvalCfg struct {
	Enabled   bool `json:"enabled"`
	BatchSize int  `json:"batch_size"` // 每 N 题触发评估轮（3）
	WaitMs    int  `json:"wait_ms"`    // 评估等待窗
	TimeoutMs int  `json:"timeout_ms"`
}

// TTSCfg 语音合成参数
type TTSCfg struct {
	Voice        string  `json:"voice"`         // 默认音色（中文）
	VoiceEN      string  `json:"voice_en"`      // 英文音色（r72：题目语言=en）
	Speed        float64 `json:"speed"`         // 语速倍率
	CacheEnabled bool    `json:"cache_enabled"` // 同文本复用（成本阀门，F6）
}

// InterviewerCfg 面试官名册条目（look 锚点驱动客户端 A7 关键帧头像）
type InterviewerCfg struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Gender   string          `json:"gender"`
	Style    string          `json:"style"`     // gentle | standard | pressure
	Persona  string          `json:"persona"`   // 人设文案（S13/S14 注入）
	TTSVoice string          `json:"tts_voice"` // 空=回退默认音色
	Look     json.RawMessage `json:"look"`      // 客户端头像锚点（mouth/eyes 相对比例）
	Desc     string          `json:"desc"`
}

// RoundCfg r72 四轮配置：hr | r1 | r2 | final。
type RoundCfg struct {
	Key           string  `json:"key"`
	Name          string  `json:"name"`
	Seat          string  `json:"seat"`
	BankSize      int     `json:"bank_size"`
	QuestionCount int     `json:"question_count"`
	DifficultyMin float64 `json:"difficulty_min"`
	DifficultyMax float64 `json:"difficulty_max"`
	RoleBrief     string  `json:"role_brief"`
	Focus         string  `json:"focus"`
	Avoid         string  `json:"avoid"`
}

// FollowupTierCfg r72 追问档位：N 个追问 + 权益半次单位（2/3/4）。
type FollowupTierCfg struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Followups int    `json:"followups"`
	Units     int    `json:"units"`
	Default   bool   `json:"default"`
}

// ProfileCfg 契约 J 预算档位条目（三数字权威：时长/题数/追问数）
type ProfileCfg struct {
	DurationSec      int `json:"duration_sec,omitempty"`               // 60-7200；0=不限时
	QuestionCount    int `json:"question_count,omitempty"`             // 1-8；0=模式默认
	MaxFollowupsPerQ int `json:"max_followups_per_question,omitempty"` // 0-5；0=不启用
}

// CampaignCfg 作战包参数（v3 新增）
type CampaignCfg struct {
	ResearchCards    int     `json:"research_cards"`     // 调研卡数量（4）
	CounterAskCount  int     `json:"counterask_count"`   // 反问清单条数（12）
	CalendarDays     int     `json:"calendar_days"`      // 备战日历天数（14）
	FoundingPriceNum float64 `json:"founding_price_num"` // $29
	StandardPriceNum float64 `json:"standard_price_num"` // $49
}

// Quotas 通用配额（v3 精简：旧五段动线配额退役）
type Quotas struct {
	GreetDailyFree int `json:"greet_daily_free"` // 招呼语免费/日（P1 槽位 S24）
}

// PricingItem pricing.table 条目（展示价字符串混排 + commerce 计费位，继承 alpha14 F4/G5 设计）
type PricingItem struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Market   string  `json:"market,omitempty"`
	Price    string  `json:"price"`
	PriceNum float64 `json:"price_num,omitempty"`
	Kind     string  `json:"kind,omitempty"`   // one_off | subscription
	Period   string  `json:"period,omitempty"` // subscription 周期：quarterly | yearly
	Tier     string  `json:"tier,omitempty"`   // basic | pro | campaign | anchor
	Includes string  `json:"includes,omitempty"`
	Note     string  `json:"note,omitempty"`
}

/* ---------- 行业风向（v4：首页焦虑感数据源，热更可运营） ---------- */

// IndustryCfg 行业风向配置（benchmark=行业均分锚点；events=静态种子；v3.5：库表化 + AI 日更）
type IndustryCfg struct {
	Benchmark IndustryBenchmark `json:"benchmark"`
	Events    []IndustryEvent   `json:"events"` // 静态种子（库表为空时的降级数据源）
	// ---- v3.5 动态库 ----
	DailyRefresh  bool   `json:"daily_refresh"`  // AI 日更开关
	RefreshHour   int    `json:"refresh_hour"`   // 每日触发时点（0-23，本地时区）
	CarouselCount int    `json:"carousel_count"` // 首页轮播条数（3）
	MaxEvents     int    `json:"max_events"`     // brief 下发上限（8）
	RequireSource bool   `json:"require_source"` // 红线：无信源的条目不得过审（不可关）
	AutoApprove   bool   `json:"auto_approve"`   // 摘编结果自动过审（生产必须 false 人工过）
	DigestSlot    string `json:"digest_slot"`    // 摘编槽位（S25）
}

// AssetsCfg v3.9.6：资产工坊（9 槽位接线：S13/S15-S21/S26）配额。
type AssetsCfg struct {
	DailyRunLimit int `json:"daily_run_limit"` // 每账号每日运行次数上限（跨槽位合计，计成功；0=不限）
}

// InputLimitsCfg v3.9.5：API 入参防滥用截断（第一道闸，截断语义）。
// 与业务层 min/max 校验（拒绝语义）分层：这里先截断再进业务，超长内容不再拒单。
// 简历/JD/作答三类长文本 + 其余小字段兑底 + 请求体三档上限；0 = 用内置默认。
type InputLimitsCfg struct {
	ResumeMaxChars  int `json:"resume_max_chars"`  // 简历粘贴截断（3000）
	JDMaxChars      int `json:"jd_max_chars"`      // JD 截断（300）
	AnswerMaxChars  int `json:"answer_max_chars"`  // 作答/中间交互文本截断（500）
	GenericMaxChars int `json:"generic_max_chars"` // 其余小文本字段兑底（200）

	// 请求体上限三档（字节，v3.9.5 收紧：原 4MB/72MB 过松）。0 = 用默认。
	BodyMaxBytes      int `json:"body_max_bytes"`       // 默认档 64KB：最坏合法 body=3000字中文UTF-8 9KB×JSON转义2x≈20KB，3倍冗余
	AudioBodyMaxBytes int `json:"audio_body_max_bytes"` // 云轨音频档 32MB：multipart WAV（5分钟16k mono≈9.6MB），3倍冗余
	AdminBodyMaxBytes int `json:"admin_body_max_bytes"` // 运营后台档 8MB：试发台 ASR 试转写收 base64 wav（60s 16k≈2.6MB），3倍冗余
}

// ASRCfg 语音识别供应商网关（v3.5：腾讯云 / Azure；未配置即报错）
type ASRCfg struct {
	Supplier  string                    `json:"supplier"` // tencent | azure（空=未配置，调用时报错）
	Providers map[string]ASRProviderCfg `json:"providers"`
}

// ASRProviderCfg ASR 供应商参数
type ASRProviderCfg struct {
	SecretID        string  `json:"secret_id"`  // 腾讯云 SecretId
	SecretKey       string  `json:"secret_key"` // 腾讯云 SecretKey（或 env）
	SecretKeyEnv    string  `json:"secret_key_env"`
	Key             string  `json:"key"` // Azure 订阅密钥
	KeyEnv          string  `json:"key_env"`
	Region          string  `json:"region"`             // Azure 区域（eastasia 等）/ 腾讯可选
	Engine          string  `json:"engine"`             // 腾讯引擎型号（16k_zh_bigmodel）
	Language        string  `json:"language"`           // Azure 识别语言（zh-CN）
	CostYuanPerHour float64 `json:"cost_yuan_per_hour"` // 成本核算（4.5 元/时，运营分析）
}

// TTSCfgV2 语音合成供应商网关（v3.5：字节 / 阿里 / Azure；未配置即报错）
type TTSCfgV2 struct {
	Supplier  string                    `json:"supplier"` // bytedance | aliyun | azure（空=未配置，调用时报错）
	Providers map[string]TTSProviderCfg `json:"providers"`
}

// TTSProviderCfg TTS 供应商参数
// 注：日常面试走客户端端侧 TTS（零成本）；云 TTS 只在高品质冲刺包/开屏播报等后台场景启用。
type TTSProviderCfg struct {
	APIKey               string  `json:"api_key"` // 字节火山 access token / 阿里百炼 key
	APIKeyEnv            string  `json:"api_key_env"`
	AppID                string  `json:"app_id"`  // 字节语音 appid / 阿里百炼无需
	Cluster              string  `json:"cluster"` // 字节集群（volcano_tts）
	Voice                string  `json:"voice"`   // 默认音色
	Region               string  `json:"region"`  // Azure 区域
	Key                  string  `json:"key"`     // Azure 密钥（或 env）
	KeyEnv               string  `json:"key_env"`
	OutputFormat         string  `json:"output_format"`            // 请求输出格式（wav/riff-16khz…）
	Speed                float64 `json:"speed"`                    // 语速倍率
	CostYuanPerKiloChars float64 `json:"cost_yuan_per_kilo_chars"` // 成本核算（0.3 元/千字量级）
}

// IndustryBenchmark 行业均分（制造对比焦虑：用户分 vs 行业分）
type IndustryBenchmark struct {
	Resume  float64 `json:"resume"`
	Ability float64 `json:"ability"`
	Sample  string  `json:"sample,omitempty"` // 抽样说明（口径文案）
}

// IndustryEvent 招人/裁员动态（kind: hiring=扩招 | layoff=裁员）
type IndustryEvent struct {
	Company     string `json:"company"`
	Direction   string `json:"direction"`
	Kind        string `json:"kind"`
	NumberLabel string `json:"number_label"`
	Note        string `json:"note,omitempty"`
	At          string `json:"at"`
}

// ScoreCfg 赋分口径（v3.13.0 FR-A：分数贝叶斯平滑——DB 全存 raw，出分口统一平滑）
type ScoreCfg struct {
	Smoothing score.SmoothingCfg `json:"smoothing"` // enabled=false = 一键回滚直出 raw（kill-switch）
}

// Flags 灰度与支付开关
type Flags struct {
	PaymentMock     bool `json:"payment_mock"` // mock 购买通道（真实 IAP 接入前的购买解锁动线；仅购买域，与大模型调用无关）
	DevTools        bool `json:"dev_tools"`
	DeepDigModule   bool `json:"deepdig_module"`
	GrowthModule    bool `json:"growth_module"`
	InterviewModule bool `json:"interview_module"`
	CampaignModule  bool `json:"campaign_module"`
}

// ServerConfig 驻留区整包（v3）
type ServerConfig struct {
	Schema      string           `json:"schema_version"`
	Model       ModelCfg         `json:"model"`
	DeepDig     DeepDigCfg       `json:"deepdig"`
	Growth      GrowthCfg        `json:"growth"`
	Interview   InterviewCfg     `json:"interview"`
	Campaign    CampaignCfg      `json:"campaign"`
	Quotas      Quotas           `json:"quotas"`
	Pricing     json.RawMessage  `json:"pricing"`
	Industry    IndustryCfg      `json:"industry"`
	Salary      SalaryCfg        `json:"salary"`         // v3.6：钱途档位（能力分 → 薪资档可感知主线）
	Score       ScoreCfg         `json:"score"`          // v3.13.0 FR-A：分数贝叶斯平滑（出分口统一口径）
	ASR         ASRCfg           `json:"asr"`            // v3.5：ASR 供应商网关（腾讯云/Azure）
	InputLimits InputLimitsCfg   `json:"input_limits"`   // v3.9.5：入参防滥用截断（简历/JD/作答/兑底）
	Assets      AssetsCfg        `json:"assets"`         // v3.9.6：资产工坊（9 槽位）配额
	TTS         TTSCfgV2         `json:"tts"`            // v3.5：云 TTS 供应商网关（字节/阿里/Azure）
	Registry    ModelRegistryCfg `json:"model_registry"` // v3.9：模型库（LLM/ASR/TTS 统一条目；预置可编辑可删）
	Workflow    WorkflowCfg      `json:"workflow"`       // v3.9：工作流（数据流节点 → 模型库条目绑定）
	Flags       Flags            `json:"flags"`
	Trace       TraceCfg         `json:"trace"`
}

/* ---------- v3.6 钱途档位（能力分 → 薪资档；确定性换算，模型不拍数字） ---------- */

// SalaryCfg 钱途档位配置（server.json salary；后台热更）
type SalaryCfg struct {
	Note  string          `json:"note"`
	Bands []SalaryBandCfg `json:"bands"`
}

/* ---------- v3.9 模型库 + 工作流（配置后台大改：以数据流节点为编排单位） ---------- */

// ModelEntry 模型库条目：LLM / ASR / TTS 一切皆条目。
// 预置条目可直接编辑（应对供应商版本升级：改 model 名即可）；名字可自定义（如"智谱小爱"）；
// 自建条目（自部署 OpenAI 兼容模型）可删；系统条目（端侧）不可删、可改名可编辑。
type ModelEntry struct {
	ID          string        `json:"id"`           // 唯一 id（kebab；系统条目固定）
	CreatedAt   string        `json:"created_at"`   // 创建时间（列表排序用）
	DisplayName string        `json:"display_name"` // 展示名（可手动改名）
	Kind        string        `json:"kind"`         // llm | asr | tts
	Provider    string        `json:"provider"`     // llm→model.providers 键；asr→asr.providers；tts→tts.providers；系统条目= client_side
	Model       string        `json:"model"`        // 供应商模型名（llm 必填；asr/tts/系统条目可空）
	Endpoint    ModelEndpoint `json:"endpoint"`     // v3.9.11 条目级接入（key 粒度=模型；供应商级仅 legacy 兜底）
	Params      ModelParams   `json:"params"`       // 调用参数（0 值=继承全局）
	Pricing     ModelPricing  `json:"pricing"`      // 计价参数（成本框/测算/记账用）
	System      bool          `json:"system"`       // 系统条目（端侧）：不可删除
	Disabled    bool          `json:"disabled"`     // 禁用（下拉不出现；已绑定节点解析时按未绑定降级）
	Note        string        `json:"note"`
}

// ModelEndpoint 条目级接入参数（v3.9.11：key 的配置粒度是模型条目，不是供应商——
// 同一供应商可生成多个 key，不同条目（不同路径/不同账号额度）各配各的）。
// 密钥解析：APIKeyEnv 命中的环境变量优先于 APIKey 明文（生产走 env 的红线不变）。
// 各字段按条目类型取用：LLM=BaseURL+APIKey；ASR azure=APIKey+Region；ASR 腾讯=SecretID+APIKey(SecretKey)；
// TTS 字节=APIKey(Token)+AppID+Cluster；TTS 阿里=APIKey；TTS azure=APIKey+Region。
type ModelEndpoint struct {
	BaseURL   string `json:"base_url,omitempty"`    // 接入点（LLM：OpenAI 兼容根，如 https://open.bigmodel.cn/api/paas/v4）
	APIKey    string `json:"api_key,omitempty"`     // 密钥（写入 server.json 明文落盘，自行保管；生产建议 env）
	APIKeyEnv string `json:"api_key_env,omitempty"` // 环境变量名（优先于 api_key）
	SecretID  string `json:"secret_id,omitempty"`   // 腾讯云 ASR SecretId（与 SecretKey 成对）
	Region    string `json:"region,omitempty"`      // Azure 区域（如 eastasia）
	AppID     string `json:"app_id,omitempty"`      // 字节 TTS App ID
	Cluster   string `json:"cluster,omitempty"`     // 字节 TTS 集群（如 volcano_tts）

	// 以下为只读状态位（admin 回显用；写入时由服务端剥除——永不落盘）
	KeySet      bool `json:"key_set,omitempty"`       // api_key 已配置（明文不回传）
	SecretIDSet bool `json:"secret_id_set,omitempty"` // secret_id 已配置
	EnvHit      bool `json:"env_hit,omitempty"`       // api_key_env 命中了运行环境变量
}

// HasKey 条目是否配了密钥（env 名或明文任一存在；状态列用——明文永不回传前端）
func (e ModelEndpoint) HasKey() bool { return e.APIKey != "" || e.APIKeyEnv != "" }

// ModelParams 条目级调用参数（0 值=继承全局：temperature / max_output_tokens；
// v3.9.14：timeout_seconds 已废——流式默认 + 空闲超时，不再有条目级总超时）
type ModelParams struct {
	Temperature float64 `json:"temperature"`
	MaxTokens   int     `json:"max_tokens"`
	// ReasoningEffort 思考力度透传（v3.9.12：GLM-5.3 系列强制思考且默认 max 深度思考，
	// 大预算深挖任务会被思考链吃光 tokens/耗时数倍。取值 low|high|max，仅 GLM-5.2+ 支持；
	// 空值=不发该参数——兼容 glm-4.6 等不支持 reasoning_effort 的旧模型。
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// ModelPricing 条目级计价参数（LLM 按元/百万 tok；ASR 按元/时；TTS 按元/千字）
type ModelPricing struct {
	InYuanPerM          float64 `json:"in_yuan_per_m"`
	OutYuanPerM         float64 `json:"out_yuan_per_m"`
	CacheHitYuanPerM    float64 `json:"cache_hit_yuan_per_m"`
	ASRYuanPerHour      float64 `json:"asr_yuan_per_hour"`
	TTSYuanPerKiloChars float64 `json:"tts_yuan_per_kilo_chars"`
}

// ModelRegistryCfg 模型库（server.json model_registry；与工作流一起进版本快照——一键切产品形态）
type ModelRegistryCfg struct {
	Models []ModelEntry `json:"models"`
}

// WorkflowNodeCfg 工作流节点绑定：节点 → 模型库条目
type WorkflowNodeCfg struct {
	ModelID string `json:"model_id"` // 模型库条目 id（空=未绑定，未配置即报错）
}

// WorkflowCfg 工作流（server.json workflow；nodes 键 = 节点 id，见 WorkflowNodeCatalog）。
// v3.9.1 全局默认：defaults 按 kind（llm|asr|tts）给一个统一条目——未绑定的节点自动继承，
// 配置不从零开始；节点显式绑定优先于全局默认。
type WorkflowCfg struct {
	Defaults map[string]string          `json:"defaults"` // kind → 模型库条目 id（空=不启用全局默认）
	Nodes    map[string]WorkflowNodeCfg `json:"nodes"`
}

// NodeDesc 工作流节点目录（v3.9.2 以节点为核心的流程图主视图：每个节点自带
// 阶段说明 / 用户输入数据 / 产出 / 源码调用点 / 后继节点——后台流程图全部数据源）。
type NodeDesc struct {
	ID      string   `json:"id"` // 节点 id（llm 节点=槽位小写；语音节点 iv_tts / iv_asr）
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`  // llm | asr | tts（节点下拉只列该类型的条目）
	Lane    string   `json:"lane"`  // resume | interview | ops | global | assets
	Slot    string   `json:"slot"`  // 关联提示词槽位（语音节点无提示词 → 空）
	Wired   bool     `json:"wired"` // 已接业务调用点（false=资产区灰置，可预选模型，接线后自动生效）
	Desc    string   `json:"desc"`
	Stage   string   `json:"stage,omitempty"`   // v3.9.2 阶段说明（如「第 1 次调用大模型」）
	Inputs  []string `json:"inputs,omitempty"`  // v3.9.2 用户输入数据（进提示词的原料）
	Outputs []string `json:"outputs,omitempty"` // v3.9.2 本节点产出
	Calls   string   `json:"calls,omitempty"`   // v3.9.2 源码调用点（文件 · 函数）
	Next    []string `json:"next,omitempty"`    // v3.9.2 数据流向（后继节点 id，画箭头用）
}

// NodeLifecycle 节点生命周期（v9.15.2 后台最终口径）：
//   - active：主链 / 现役；
//   - compat：兼容旧客户端/旧报告，仍能被调用，但不出现在主链；
//   - retired：资产工坊等已下线，只保留目录与历史解释，调用点已移除。
//
// 状态不写进每条 NodeDesc（避免 39 条重复维护）；后台流程图与节点目录按此函数打徽章/筛选。
func NodeLifecycle(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	switch id {
	case "s11", "s12", "s13", "s15", "s16", "s17", "s18", "s19", "s20", "s21", "s26":
		return "retired" // 旧 deepdig/资产工坊：主流程不调用，保留历史兼容
	case "s27", "s30", "s31", "s32", "s33", "s34", "s35", "s36", "s37", "s39", "s40", "s41":
		return "retired" // r53/r55：旧深挖/圆桌/润色/预演/盘点/随记整理/落版评分/卡片改写全部下线
	case "s54", "s55", "s58", "s59":
		return "retired" // 旧周度盘点/深度分析/无调用槽位：被 brag digest 取代
	case "s36a", "s36b", "s36d":
		return "compat" // 方向探索旧链路：兼容旧报告/旧客户端，不主推
	}
	return "active"
}

// WorkflowNodeCatalog 产品数据流节点目录（三泳道 + 全局；资产区已下线，保留 retired 条目供解释）
var WorkflowNodeCatalog = []NodeDesc{
	// —— 简历线：一次深挖的两次大模型调用 ——
	{ID: "s11", Name: "深挖主产出", Kind: "llm", Lane: "resume", Slot: "S11", Wired: true,
		Stage:   "第 1 次调用大模型（一次深挖的开端）",
		Inputs:  []string{"简历原文", "方向意向（可选）", "JD 原文（可选，深挖模式）"},
		Outputs: []string{"简历指纹", "双分定位", "五维方向卡", "差距清单", "score_cards（评分依据卡）", "seats（五席意见）", "merged_questions（合并押题）", "segments（交互确认层）", "benchmark（写X实际要Y校准）", "投递搜索词"},
		Calls:   "deepdig/deepdig.go · Service.run()", Next: []string{"s30"},
		Desc: "简历+意向+JD → 指纹/双分/五维方向卡/差距清单/score_cards/seats/merged_questions/segments/benchmark/投递搜索词（v5.2 起不再产 resume_a/b）"},
	{ID: "s12", Name: "JD 解码", Kind: "llm", Lane: "resume", Slot: "S12", Wired: true,
		Stage:   "第 2 次调用大模型（紧接深挖，同一次流程）",
		Inputs:  []string{"JD 原文", "S11 产出的简历指纹"},
		Outputs: []string{"写X实际要Y", "痛点卡", "覆盖地图", "押题清单", "作战包素材", "市场校准"},
		Calls:   "deepdig/deepdig.go · Service.run()", Next: []string{"s27"},
		Desc: "JD+指纹 → 写X实际要Y/痛点卡/覆盖地图/押题清单/作战包素材/市场校准"},
	// v4.0 圆桌评审线（S30 内嵌于 S11 与 S12 之间；S31/S32 为 pro job 型任务）
	{ID: "s30", Name: "圆桌评审", Kind: "llm", Lane: "resume", Slot: "S30", Wired: true,
		Stage:   "v4.0 · 第 1.5 次调用（S11 完成后内嵌：五角色结构化意见，一次生成两个渲染上下文）",
		Inputs:  []string{"简历结构化段落（resume_struct）", "S11 指纹/双分卡/八段素材", "意向/JD 透传"},
		Outputs: []string{"五角色意见（三层可辩护）", "八维维度分 + 行业基准带", "headline + 高层收束语", "director 直播时间轴"},
		Calls:   "roundtable/service.go · Service.RunS30()", Next: []string{"s12"},
		Desc: "五角色圆桌评议（AI初筛/HR/面试官/经理/高层）：结构化意见一次生成，直播层与纪要层消费同一份数据（§5.1）"},
	{ID: "s31", Name: "轻量润色", Kind: "llm", Lane: "resume", Slot: "S31", Wired: true,
		Stage:   "v4.0 · pro job 型任务（纪要页可选前置步骤，轮询 4s）",
		Inputs:  []string{"已编辑落地段落（interact 快照）"},
		Outputs: []string{"逐段 diff（merge/verb/format/dedup + reason）"},
		Calls:   "roundtable/service.go · Service.runPolish()", Next: []string{},
		Desc: "秘书不是代笔：润色只做文字与格式整理（新事实编造 = 验收阻断，服务端数字实体守卫）"},
	{ID: "s32", Name: "方向重评", Kind: "llm", Lane: "resume", Slot: "S32", Wired: true,
		Stage:   "v4.0 · pro job 型任务（1+1 方向区，轮询 4s；公平使用 30 份/月）",
		Inputs:  []string{"方向名", "冻结快照事实", "主评审摘要", "同方向重跑回传落库权重"},
		Outputs: []string{"方向权重（D1-D8）", "新方向全八维重算", "delta 意见（reversed/new/stronger/weaker）", "top_focus"},
		Calls:   "roundtable/service.go · Service.runDirection()", Next: []string{},
		Desc: "换一个方向录用标准就换了：素材复用不重新深挖；计分零 LLM（权重乘加在 score.go 纯函数）"},
	{ID: "s33", Name: "投递预演", Kind: "llm", Lane: "resume", Slot: "S33", Wired: true,
		Stage:   "v4.2 · D13 投递预演（单次短上下文结构化任务；出厂建议绑 flash 快档——20s SLA 与 founding 毛利兼顾）",
		Inputs:  []string{"织入修订稿（used_text，与 F1 共用 AssembleEditedResume）", "JD 原文", "方向意向（可选）", "S11 八段素材 prior（可选）"},
		Outputs: []string{"JD 要求清单（hard/core/plus）", "命中/缺失/冗余三向对照", "可解析性诊断 parse_check", "AI 初筛官评语"},
		Calls:   "deepdig/screening.go · Service.runScreening()", Next: []string{},
		Desc: "岗位级高频对照：JD 要求 × 简历证据逐条对照 + AI 初筛官评语；吻合度由 score.go 纯函数确定性计算（零 LLM 计分红线）"},
	// v5.0 两段产出编排（MASTER-50 04 §5）：段二意见卡 + 落版轻量重评分
	{ID: "resume_parse_en", Name: "简历解析（us_resume_1.0）", Kind: "llm", Lane: "resume", Slot: "RESUME_PARSE_EN", Wired: true,
		Stage:   "贴入简历后第 0 次调用大模型（只抽取 sections/contact/warnings）",
		Inputs:  []string{"简历原文（最多 24000 字，超出截断并提示）"},
		Outputs: []string{"sections（按模块分组的原文）", "contact（姓名/邮箱/电话/地点/链接/work authorization）", "warnings", "completeness"},
		Calls:   "resume/parse.go · Service.ParseOnly", Next: []string{"s11"}},
	// 通用能力句（P2 开始前的一次轻量调用）：只给「P1 判定无证据、且用户没填材料」的 term
	// 生成一句「熟悉/了解」级通用能力句，随 REQUIRED_KEYWORDS 一起进 P2。失败只降级、不阻塞生成。
	// 未单独绑定时继承 workflow.defaults.llm（出厂 deepseek-chat，成本可忽略）。
	{ID: "keyword_familiar_en", Name: "关键词通用能力句（英文）", Kind: "llm", Lane: "resume", Slot: "KEYWORD_FAMILIAR_EN", Wired: true,
		Stage:   "P2 生成前一次轻量调用（只写通用能力句，不评审、不重写简历；失败降级为不带句子）",
		Inputs:  []string{"P1 的 terms_not_to_claim_without_evidence 里没有用户材料的 term", "目标岗位", "语言"},
		Outputs: []string{"items（term → 「熟悉/了解」级通用能力句）"},
		Calls:   "resume/rewrite.go · Service.RunRewrite（prepareNoEvidenceKeywords）", Next: []string{"p2_rewrite"}},
	{ID: "keyword_familiar_zh", Name: "关键词通用能力句（中文）", Kind: "llm", Lane: "resume", Slot: "KEYWORD_FAMILIAR_ZH", Wired: true,
		Stage:   "P2 生成前一次轻量调用（中文链路；同 KEYWORD_FAMILIAR_EN）",
		Inputs:  []string{"没有用户材料的无证据 term", "目标岗位", "语言"},
		Outputs: []string{"items（中文通用能力句）"},
		Calls:   "resume/rewrite.go · Service.RunRewrite（prepareNoEvidenceKeywords）", Next: []string{"p2_rewrite"}},
	// P1/P2 此前不在节点目录 → resolveRoute 找不到 kind，server.json 的 workflow.defaults.llm
	// 对它们不生效（只有 DB wf_global_default/节点绑定能生效），启动自检也拿不到 source=config_default。
	// 补进目录后优先级完整可见：node_binding > db_global > config_default。
	{ID: "p1_review_en", Name: "五席评审 P1（英文）", Kind: "llm", Lane: "resume", Slot: "P1_REVIEW_EN", Wired: true,
		Stage:   "贴入简历后第 1 次大模型调用（五席评审主产出；流式无总超时，断流 60s 才失败）",
		Inputs:  []string{"简历单元", "JD/目标岗位", "候选背景", "报告语言/简历语言"},
		Outputs: []string{"job_requirements/requirement_alignment", "findings/questions/operations", "keyword_plan", "scorecard/synthesis"},
		Calls:   "resume/review.go · Service.RunReview（P1）", Next: []string{"keyword_familiar_en", "p2_rewrite_en"}},
	{ID: "p1_review_zh", Name: "五席评审 P1（中文）", Kind: "llm", Lane: "resume", Slot: "P1_REVIEW_ZH", Wired: true,
		Stage:   "中文链路五席评审主产出（同 P1_REVIEW_EN）",
		Inputs:  []string{"简历单元", "JD/目标岗位", "候选背景"},
		Outputs: []string{"中文报告 + 结构化评审产出"},
		Calls:   "resume/review.go · Service.RunReview（P1 zh）", Next: []string{"keyword_familiar_zh", "p2_rewrite_zh"}},
	{ID: "p2_rewrite_en", Name: "P2 主简历生成（英文）", Kind: "llm", Lane: "resume", Slot: "P2_REWRITE_EN", Wired: true,
		Stage:   "确认后生成最终英文简历（最大的交付产物；流式无总超时）",
		Inputs:  []string{"简历单元", "已批准操作/答案", "REQUIRED_KEYWORDS", "结构与强调提示"},
		Outputs: []string{"最终 resume JSON", "keyword_coverage", "warnings"},
		Calls:   "resume/rewrite.go · Service.RunRewrite（P2）", Next: []string{}},
	{ID: "p2_rewrite_zh", Name: "P2 主简历生成（中文）", Kind: "llm", Lane: "resume", Slot: "P2_REWRITE_ZH", Wired: true,
		Stage:   "确认后生成最终中文简历（同 P2_REWRITE_EN）",
		Inputs:  []string{"简历单元", "已批准操作/答案", "REQUIRED_KEYWORDS"},
		Outputs: []string{"最终中文 resume JSON", "keyword_coverage", "warnings"},
		Calls:   "resume/rewrite.go · Service.RunRewrite（P2 zh）", Next: []string{}},
	// r68：排版到底仍超目标页时，按语言压缩 P2 结构化结果（输出同结构更短简历；硬不变量在服务端校验）。
	{ID: "condense_en", Name: "简历压缩（英文）", Kind: "llm", Lane: "resume", Slot: "CONDENSE_EN", Wired: true,
		Stage:   "P2 后置兜底：排版到字号/行距下限仍超目标页时调用（最多 2 次）",
		Inputs:  []string{"P2 结构化结果", "目标页数", "要求压缩比", "P1 写作指示"},
		Outputs: []string{"同结构更短 resume JSON"},
		Calls:   "resume/condense.go · Service.condenseForFit", Next: []string{},
		Desc: "只压缩措辞，不丢关键词/数字/公司学校职位/教育条目/技能分组/章节顺序；违规输出重试"},
	{ID: "condense_zh", Name: "简历压缩（中文）", Kind: "llm", Lane: "resume", Slot: "CONDENSE_ZH", Wired: true,
		Stage:   "P2 后置兜底（中文）：同 CONDENSE_EN",
		Inputs:  []string{"P2 结构化结果", "目标页数", "要求压缩比", "P1 写作指示"},
		Outputs: []string{"同结构更短 resume JSON（中文）"},
		Calls:   "resume/condense.go · Service.condenseForFit", Next: []string{},
		Desc: "中文链路压缩；硬不变量与英文版一致"},
	{ID: "s35", Name: "修改建议生成", Kind: "llm", Lane: "resume", Slot: "S35", Wired: true,
		Stage:   "v5.0 · 两段编排段二（深挖 run 内 S12 之后、reported 之前；意见 → 一段一卡修改卡片）",
		Inputs:  []string{"简历原文", "JD 原文（可空）", "段一摘要（角色优劣势/评分/方向）", "逐条评审意见"},
		Outputs: []string{"意见卡数组（≤10：原句/改写句/建议者多选/严重度/指标三态/关键词chip/预期增益）", "溢出计数"},
		Calls:   "deepdig/review_stage.go · Service.buildReviewStage()", Next: []string{},
		Desc: "把评审意见变成可直接落地的修改卡——AI 永不编造未标注数字（指标三级来源），JD 关键词原词融入改写文本"},
	// v5.1 方向探索/弹药库/教练卡（S36A 等避开既有 S36 落版重评分；文档 s36 命名冲突见待确认清单）
	{ID: "s36a", Name: "探索探询题", Kind: "llm", Lane: "resume", Slot: "S36A", Wired: true,
		Stage: "v5.1 · 方向探索 P50-22：3 轮探询题（flash）", Inputs: []string{"简历/粗稿", "方向提示"},
		Outputs: []string{"探询题（含锚点/标准段/速成提示）"}, Calls: "v51_routes.go · handleDiscoveryStart", Next: []string{"s36b"},
		Desc: "锚定简历原文的探询题；全题三段式；全 flash"},
	{ID: "s36b", Name: "方向卡", Kind: "llm", Lane: "resume", Slot: "S36B", Wired: true,
		Stage: "v5.1 · P50-23：3-4 张方向卡（flash）", Inputs: []string{"问答", "简历方向"},
		Outputs: []string{"方向卡（证据/差距/置信度）"}, Calls: "v51_routes.go · handleDiscoveryDirections", Next: []string{"s51"},
		Desc: "证据不足的方向不出；证据可回溯"},
	{ID: "s36d", Name: "深度重评", Kind: "llm", Lane: "resume", Slot: "S36D", Wired: true,
		Stage: "v5.1 · P50-23「都不合适」深度重评（full×1，仅用户确认）", Inputs: []string{"简历", "问答"},
		Outputs: []string{"新方向卡"}, Calls: "v51_routes.go · handleDiscoveryDeep", Next: []string{},
		Desc: "转行低置信用户专用；full 白名单调用点"},
	{ID: "s51", Name: "方向匹配（兜底/语言中立）", Kind: "llm", Lane: "resume", Slot: "S51", Wired: true,
		Stage: "v5.2 · 方向匹配（initial_match/resolve，flash）", Inputs: []string{"简历", "自填方向"},
		Outputs: []string{"3-4 张方向卡 / 细分方向"}, Calls: "v51_routes.go · handleDiscoveryMatch", Next: []string{"s53"},
		Desc: "语言中立兜底：简历→3-4 卡；自填→jd_ready/细分；证据逐字。S51_EN/S51_ZH 缺失时回退到这里"},
	// r63：S51 多语言拆分（用户拍板：不只中英）。S51_<LANG> 存在则优先；缺失回退 S51_EN/S51_ZH → S51。
	{ID: "s51_en", Name: "方向匹配（英文）", Kind: "llm", Lane: "resume", Slot: "S51_EN", Wired: true,
		Stage: "v5.2 · 英文简历方向匹配（initial_match/resolve，flash）", Inputs: []string{"英文简历", "自填方向"},
		Outputs: []string{"3-4 张方向卡（匹配度/典型岗位/证据/差距） / 细分方向"}, Calls: "v51_routes.go · handleDiscoveryMatch", Next: []string{"s53"},
		Desc: "英文链路方向卡：输出英文；证据逐字引用英文简历；无证据不硬凑"},
	{ID: "s51_zh", Name: "方向匹配（中文）", Kind: "llm", Lane: "resume", Slot: "S51_ZH", Wired: true,
		Stage: "v5.2 · 中文简历方向匹配（initial_match/resolve，flash）", Inputs: []string{"中文简历", "自填方向"},
		Outputs: []string{"3-4 张方向卡（匹配度/典型岗位/证据/差距） / 细分方向"}, Calls: "v51_routes.go · handleDiscoveryMatch", Next: []string{"s53"},
		Desc: "中文链路方向卡：输出中文；证据逐字引用中文简历；无证据不硬凑"},
	// v9.15.3：学生线主槽位补进节点目录——此前 s51s/s34s 不在目录里，resolveRoute 找不到
	// kind/全局默认 → 先记一条失败调用再回退 S51/S34V2（真实走查复现：每次方向/教练都多一条 ok=0）。
	{ID: "s51s", Name: "方向卡（学生模式）", Kind: "llm", Lane: "resume", Slot: "S51S", Wired: true,
		Stage: "学生线 · ai=1 时方向卡增强（失败静默回退 S51/确定性）", Inputs: []string{"学生档案（专业/毕业）", "方向"},
		Outputs: []string{"方向卡理由/匹配度"}, Calls: "student/directions.go · DirectionsWithLLM", Next: []string{},
		Desc: "学生专用方向卡增强；与 S51 同 schema，未配置时回退"},
	{ID: "s53", Name: "方向画像 v5.2", Kind: "llm", Lane: "resume", Slot: "S53", Wired: true,
		Stage: "v5.2 · 方向画像（s53，flash；含 sample_writing）", Inputs: []string{"方向", "资历档"},
		Outputs: []string{"关键词/要求/筛选线/面试重点/sample_writing"}, Calls: "v51_routes.go · handleRoleProfile", Next: []string{},
		Desc: "s53 取代 s38 画像；sample_writing 用〔〕占位数字"},
	{ID: "s38", Name: "终场终评", Kind: "llm", Lane: "interview", Slot: "S38", Wired: true,
		Stage:   "v5.0 面试第 5 步 · 报告首读时一次（高质量窗口；免费用户同样可看——转化主战场）",
		Inputs:  []string{"本场全程问答转写（≤24000 字）", "简历全文", "目标岗位 intent", "席位/席位职能（seat_name/seat_charter）", "资历档 tier", "场型 session_type"},
		Outputs: []string{"score 总分 0-100（同档相对评价）", "verdict 总评（≤120 字）", "question_notes 逐题回顾", "diagnosis 简历深度诊断（issue/severity/interview_evidence/fix_hint/card_ready）", "学生档：nace_scores 八维 + student_next_actions"},
		Calls:   "interview/report_v50.go · Service.InterviewReportV50()（GET /api/interview/report/{id}，首读一次落库）", Next: []string{"interview_report_en", "interview_report_zh"},
		Desc: "只评本场说了什么：每判锚定转写原文，对转写误差宽容不据此扣分；诊断只找「写了讲不出/没写却讲到/写了讲错/结构性弱点」四类（v5.2 起 S38 实文即本终评，方向画像走 S53）"},
	// r69 面试报告 A4：每题参考回答 + 能力积累建议（Finish 后一次调用；失败降级不阻塞报告）。
	{ID: "interview_report_en", Name: "面试报告参考回答（英文）", Kind: "llm", Lane: "interview", Slot: "INTERVIEW_REPORT_EN", Wired: true,
		Stage:   "面试 Finish 后一次（只生成参考答案/建议，不改分数；失败字段置空 + warning）",
		Inputs:  []string{"本场全部题目 + 完整回答 + 逐题分", "目标岗位", "报告语言"},
		Outputs: []string{"answers[]：每 qid 的 reference_answer / growth_advice"},
		Calls:   "interview/report.go · Service.buildReport（generateReferenceAnswers）", Next: []string{}},
	{ID: "interview_report_zh", Name: "面试报告参考回答（中文）", Kind: "llm", Lane: "interview", Slot: "INTERVIEW_REPORT_ZH", Wired: true,
		Stage:   "面试 Finish 后一次（中文链路；同 INTERVIEW_REPORT_EN）",
		Inputs:  []string{"全部题目 + 完整回答 + 逐题分", "目标岗位"},
		Outputs: []string{"中文参考答案与能力建议"},
		Calls:   "interview/report.go · Service.buildReport（generateReferenceAnswers）", Next: []string{}},
	{ID: "s39", Name: "触发式盘点", Kind: "llm", Lane: "resume", Slot: "S39", Wired: true,
		Stage: "v5.1 · 随记盘点（flash，免费）", Inputs: []string{"新随记", "画像关键词"},
		Outputs: []string{"弹药卡", "方向信号"}, Calls: "v51_routes.go · handleMiningRun", Next: []string{},
		Desc: "三闸通过后盘点；失败/空产出不推完成"},
	{ID: "s40", Name: "brag 深度分析", Kind: "llm", Lane: "resume", Slot: "S40", Wired: true,
		Stage: "v5.1 · 深度方向分析（full；免费月 1）", Inputs: []string{"随记/弹药"},
		Outputs: []string{"深度分析"}, Calls: "v51_routes.go · handleMiningDeepAnalysis", Next: []string{},
		Desc: "full 白名单；付费无限"},
	{ID: "s57", Name: "简历结构化", Kind: "llm", Lane: "resume", Slot: "S57", Wired: true,
		Stage:   "v5.1.8 · 模板导出前结构化（flash；Prompt v4：source_text + direction → ResumeContent 12 字段）",
		Inputs:  []string{"source_text（简历全文）", "direction（目标方向，可空）"},
		Outputs: []string{"ResumeContent：name/headline/contact/summary/skills/experience/projects/education/certifications/languages/custom_sections/course_suggestion"},
		Calls:   "v51_routes.go · handleResumeStructure", Next: []string{},
		Desc: "只搬运不改写；让 20 套模板按结构排版，而不是整段 blob"},
	{ID: "s54", Name: "周度盘点", Kind: "llm", Lane: "resume", Slot: "S54", Wired: true,
		Stage: "v5.2 · 盘点（flash）", Inputs: []string{"随记", "画像"}, Outputs: []string{"弹药卡/信号"},
		Calls: "v51_routes.go · handleMiningRun", Desc: "s54 取代 s39"},
	{ID: "s55", Name: "深度分析", Kind: "llm", Lane: "resume", Slot: "S55", Wired: true,
		Stage: "v5.2 · brag 深度分析（full）", Inputs: []string{"随记"}, Outputs: []string{"分析"},
		Calls: "v51_routes.go · handleMiningDeepAnalysis", Desc: "s55 取代 s40"},
	{ID: "s34s", Name: "活动教练（学生模式）", Kind: "llm", Lane: "resume", Slot: "S34S", Wired: true,
		Stage: "学生线 · 活动值不值得做（失败回退 S34V2）", Inputs: []string{"活动描述", "方向"},
		Outputs: []string{"verdict/reason/evidence_to_capture/bullet_draft"}, Calls: "student/brags.go · ActivityAdvice", Next: []string{},
		Desc: "学生专用活动教练；与 S34V2 同 schema，未配置时回退"},
	{ID: "s34v2", Name: "整理+教练", Kind: "llm", Lane: "resume", Slot: "S34V2", Wired: true,
		Stage: "v5.2 · 随记整理+教练卡（flash）", Inputs: []string{"随记", "方向"}, Outputs: []string{"教练卡"},
		Calls: "v51_routes.go · handleCoachGenerate", Desc: "s34v2 取代 s41"},
	{ID: "s41", Name: "Ava 教练卡", Kind: "llm", Lane: "resume", Slot: "S41", Wired: true,
		Stage: "v5.1 · 随记完成后异步教练卡（flash，免费）", Inputs: []string{"随记", "方向画像"},
		Outputs: []string{"注意啥/怎么推进/该拿的结果"}, Calls: "v51_routes.go · handleCoachGenerate", Next: []string{},
		Desc: "相关闸命中才生成；日≤10；零付费字段"},
	{ID: "s36", Name: "落版重评分", Kind: "llm", Lane: "resume", Slot: "S36", Wired: true,
		Stage:   "v5.0 · 编辑模块确认落版时轻量重评分一次（版本分=快照；不占全功能名额）",
		Inputs:  []string{"修改后简历全文"},
		Outputs: []string{"resume/ability 双分（0-100）"},
		Calls:   "deepdig/review_confirm.go · Service.ConfirmReview()", Next: []string{},
		Desc: "确认修改生成简历时的快照分单源——轻量档只打分不写评语"},
	{ID: "s34", Name: "随手记整理", Kind: "llm", Lane: "resume", Slot: "S34", Wired: true,
		Stage:   "v4.5 · 随记五拍之「理」（异步后台：writeback kind=capture_organize 消费触发；出厂绑 flash 快档对齐 S33）",
		Inputs:  []string{"口语转写原文（transcript_text ≤2000 字）"},
		Outputs: []string{"结构化记录（kind/title/summary）", "标签（对齐 qbank role_family 词表）", "量化提取", "敏感级判定"},
		Calls:   "writeback/service.go · Service.handleCaptureOrganize()", Next: []string{},
		Desc: "把口语转成可沉淀的工作记录：只理不改不添；tags 词表 data-analyst/product-manager/java-backend；敏感级 high 不进任何简历物化（信任红线）"},
	{ID: "s27", Name: "1+1 简历生成", Kind: "llm", Lane: "resume", Slot: "S27", Wired: true,
		Stage:   "Round 2 · 用户确认后按需触发（深挖结果页主按钮）",
		Inputs:  []string{"事实库快照（原文+确认记录）", "行业基准", "转向方向"},
		Outputs: []string{"简历 1 现方向增强版", "简历 2 转向定制版", "改动说明 change_log", "覆盖报告 coverage", "面试防守卡 defense_card"},
		Calls:   "deepdig/interact.go · Service.runOnePlus1()", Next: []string{},
		Desc: "快照+基准+方向 → 1+1 可投放简历（R1-R7 生成纪律：零新增事实/数字溯源/动词就高/术语只译不升格/关键词有据织入/改动可解释/出稿对账）"},
	// —— 面试线：出题 → 播报（语音）→ 作答转写（语音）→ 分轮评估，循环到报告 ——
	{ID: "s23", Name: "追问引擎", Kind: "llm", Lane: "interview", Slot: "S23", Wired: true,
		Stage:   "v5.2 · 单席位追问（flash；业界常识核查优先）",
		Inputs:  []string{"role_script（席位职能）", "question（当前主线题）", "answer（本题作答原文）", "seat_name"},
		Outputs: []string{"action（followup|stop）", "followup（追问句 ≤40 字）", "industry_check（业界常识核查点）"},
		Calls:   "interview/interview.go · Service.Answer() 评估轮内追问分支（失败回退 S22.followup_question）", Next: []string{},
		Desc: "追问句≤40字；隐私最小化（不带简历/JD全文）；返回 action!=followup 或空句即回退 S22 建议"},
	{ID: "s14_en", Name: "建场出题（英文）", Kind: "llm", Lane: "interview", Slot: "S14_EN", Wired: true,
		Stage:   "r72 建场出题（题目语言=en；题目生成/题库懒生成）",
		Inputs:  []string{"简历/岗位/轮次（role_round/role_brief/focus/avoid）", "question_count/difficulty_range"},
		Outputs: []string{"questions[]（question/dimension/difficulty/followup_hint）"},
		Calls:   "interview/prepareQuestions · prepareRoundQuestions → llm.CompleteJSON(\"S14_EN\")", Next: []string{"iv_tts"}},
	{ID: "s14_zh", Name: "建场出题（中文）", Kind: "llm", Lane: "interview", Slot: "S14_ZH", Wired: true,
		Stage:   "r72 建场出题（题目语言=zh；同 S14_EN）",
		Inputs:  []string{"中文简历/岗位/轮次"},
		Outputs: []string{"questions[]（中文题面）"},
		Calls:   "interview/prepareQuestions · prepareRoundQuestions → llm.CompleteJSON(\"S14_ZH\")", Next: []string{"iv_tts"}},
	{ID: "s14", Name: "建场出题", Kind: "llm", Lane: "interview", Slot: "S14", Wired: true,
		Stage:   "面试第 1 步 · 建场出题（题库/主张池之后补缺口；准备阶段一次）",
		Inputs:  []string{"resume_text（简历快照）", "jd_text（live 场）", "session_type/mode/seat", "question_count（缺口数）", "scene_tip（场景侧重）", "seat_name/seat_role_desc/seat_charter", "tier/intent/company", "core_competencies"},
		Outputs: []string{"questions[].q_id", "question", "dimension（考察维）", "followup_directions[]（追问方向）", "expected_signals（期望信号）", "difficulty"},
		Calls:   "interview/interview.go · Service.prepareQuestions() → llm.CompleteJSON(\"S14\")", Next: []string{"iv_tts"},
		Desc: "题库/主张池不足时现场补题（简历 60%/JD 30%/行为 10%）；失败先试旧数组输出，仍失败走 generic 兜底（source=generic）"},
	{ID: "iv_tts", Name: "出题语音", Kind: "tts", Lane: "interview", Slot: "", Wired: true,
		Stage:   "面试第 2 步 · 题目播报（语音轨道）",
		Inputs:  []string{"question（S14/bank 产出的题目文本）", "voice（interviewer.TTSVoice）", "rate（persona.TTSRate）"},
		Outputs: []string{"云端：data/tts/{key}.wav + .wav.vis（90ms 口型事件）+ .wav.tl（25fps 六轴）", "端侧：无 audio 键（App 本地合成）"},
		Calls:   "interview/tts.go · Service.synthesizeTTS()（缓存键 sha256(text|voice|rate)）", Next: []string{"iv_asr"},
		Desc: "题目播报：绑云端条目 → 服务端合成三件套（跨用户缓存零成本）；绑 client_side → App 本地合成；未绑定且无全局供应商 → 硬报错、只发题面（绝不伪造合成音）"},
	{ID: "iv_asr", Name: "作答转写", Kind: "asr", Lane: "interview", Slot: "", Wired: true,
		Stage:   "面试第 3 步 · 作答转写（语音轨道）",
		Inputs:  []string{"audio（App 录音：WAV/MP4，multipart ≤32MB 或 audio_b64）", "mime", "text（端侧识别文本，兜底）"},
		Outputs: []string{"text（作答文本 → Answer()）"},
		Calls:   "interview/interview.go · Service.AnswerWithAudio() → TranscribeAudio()", Next: []string{"s22"},
		Desc: "answer_track=server（冲刺场/绑定云端）→ 云端转写为权威文本，失败且有端侧文本则降级；两者皆无 → ASR_FAIL「没听清，再说一次」；端侧轨 → 端侧文本为权威"},
	{ID: "s22", Name: "分轮评估", Kind: "llm", Lane: "interview", Slot: "S22", Wired: true,
		Stage:   "面试第 4 步 · 每 batch_size 题一轮评估（循环，直到无题 → 终场报告）",
		Inputs:  []string{"qa_pairs（本轮 QA 对，qid/问/答）", "batch_size", "persona_directive（人格指令）", "direction", "seat", "resume_snapshot（≤2000 字）", "jd_snapshot（≤1200 字）", "scene_eval_tip"},
		Outputs: []string{"items[].qid/score(0-10)/comment/tier(good|fair|poor)/evidence_quote/why_not_next", "weakest_qid", "followup", "followup_question", "reason"},
		Calls:   "interview/interview.go · Service.evalBatch()（逐题落库 + evidence_quote 逐字硬闸）", Next: []string{"s23", "iv_tts"},
		Desc: "每题 0-10 小分（引原话证据）+ 三档定级；evidence_quote 不在该题回答原文中即丢弃（宁缺毋假）"},
	// —— 运营线 ——
	{ID: "s25", Name: "行业日更", Kind: "llm", Lane: "ops", Slot: "S25", Wired: true,
		Stage:   "运营线 · 每日 08:00 定时（可手动触发）",
		Inputs:  []string{"白名单信源抓取结果（5s 超时尽力抓）"},
		Outputs: []string{"hiring/layoff 事件草稿（过审后下发首页轮播）"},
		Calls:   "industry/industry.go · Service.Refresh()", Next: []string{},
		Desc: "白名单信源抓取 → 摘编 hiring/layoff 事件草稿（需过审下发；建议 flash 级）"},
	// —— 全局 ——
	{ID: "repair", Name: "JSON 修复", Kind: "llm", Lane: "global", Slot: "REPAIR", Wired: true,
		Stage:   "全局兜底 · 任意槽位解析失败时自动二发（≤repair_max 次）",
		Inputs:  []string{"解析失败的原始输出", "错误原因"},
		Outputs: []string{"修复后的合法 JSON（前缀不动保缓存）"},
		Calls:   "llm/llm.go · Manager.CompleteJSON() 内修复二发", Next: []string{},
		Desc: "所有槽位共用的解析失败修复二发指令（≤repair_max 次，前缀不动保缓存）"},
	// r61：修复指令按语言分槽位（英文链路用英文修复指令，中文链路用中文），
	// REPAIR 保留为语言中立兜底；三个槽位同一模型路由（全局默认 llm）。
	{ID: "repair_en", Name: "JSON 修复（英文链路）", Kind: "llm", Lane: "global", Slot: "REPAIR_EN", Wired: true,
		Stage:   "全局兜底 · 英文槽位（P1_REVIEW_EN/P2_REWRITE_EN/…）解析失败时自动二发（≤repair_max 次）",
		Inputs:  []string{"解析失败的原始输出", "错误原因"},
		Outputs: []string{"修复后的合法 JSON（前缀不动保缓存）"},
		Calls:   "llm/llm.go · Manager.repairDirective()（按槽位语言选 REPAIR_EN）", Next: []string{},
		Desc: "英文链路专用的 JSON 修复二发指令：只输出 JSON、自然语言值保持英文"},
	{ID: "repair_zh", Name: "JSON 修复（中文链路）", Kind: "llm", Lane: "global", Slot: "REPAIR_ZH", Wired: true,
		Stage:   "全局兜底 · 中文槽位（P1_REVIEW_ZH/P2_REWRITE_ZH/…）解析失败时自动二发（≤repair_max 次）",
		Inputs:  []string{"解析失败的原始输出", "错误原因"},
		Outputs: []string{"修复后的合法 JSON（前缀不动保缓存）"},
		Calls:   "llm/llm.go · Manager.repairDirective()（按槽位语言选 REPAIR_ZH）", Next: []string{},
		Desc: "中文链路专用的 JSON 修复二发指令：只输出 JSON、自然语言值保持简体中文"},
	// —— 资产工坊（v3.9.6 九槽位真接线：App 简历 Tab → 资产工坊可直接跑）——
	{ID: "s13", Name: "简历结构化", Kind: "llm", Lane: "assets", Slot: "S13", Wired: true, Desc: "任意形态简历文本 → 机器可排版结构化 JSON（搬运不改写）",
		Stage: "资产工坊 · 已接线", Inputs: []string{"任意形态简历文本"}, Outputs: []string{"结构化简历 JSON"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s15", Name: "简历编辑", Kind: "llm", Lane: "assets", Slot: "S15", Wired: true, Desc: "在结构化简历上按建议/JD 缺口做内容编辑",
		Stage: "资产工坊 · 已接线", Inputs: []string{"S13 结构化简历", "编辑建议", "JD 缺口"}, Outputs: []string{"编辑后简历"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s16", Name: "简历诊断", Kind: "llm", Lane: "assets", Slot: "S16", Wired: true, Desc: "30 秒打分：总分/五维子分/问题清单（逐字证据硬闸）",
		Stage: "资产工坊 · 已接线", Inputs: []string{"S13 结构化简历"}, Outputs: []string{"总分/五维子分/问题清单"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s17", Name: "押题二十", Kind: "llm", Lane: "assets", Slot: "S17", Wired: true, Desc: "冲着简历字面出题 20 道（难度分布 2/8/7/3）",
		Stage: "资产工坊 · 已接线", Inputs: []string{"简历结构化产出"}, Outputs: []string{"20 道押题（难度 2/8/7/3）"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s18", Name: "JD 关键词", Kind: "llm", Lane: "assets", Slot: "S18", Wired: true, Desc: "JD → 10-20 个可核查关键词带权重",
		Stage: "资产工坊 · 已接线", Inputs: []string{"JD 原文"}, Outputs: []string{"10-20 个带权重关键词"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s19", Name: "速记卡", Kind: "llm", Lane: "assets", Slot: "S19", Wired: true, Desc: "面试前 24 小时速记卡：3 pitch + 5 数字口径 + 3 弱点应答",
		Stage: "资产工坊 · 已接线", Inputs: []string{"S11 深挖报告（方向卡/弱点）"}, Outputs: []string{"3 pitch + 5 数字口径 + 3 弱点应答"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s20", Name: "英文简历", Kind: "llm", Lane: "assets", Slot: "S20", Wired: true, Desc: "中文简历字段级英文重写（动词前置/量化/去国内字段）",
		Stage: "资产工坊 · 已接线", Inputs: []string{"中文简历"}, Outputs: []string{"英文简历"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s21", Name: "打招呼", Kind: "llm", Lane: "assets", Slot: "S21", Wired: true, Desc: "BOSS 直聘开聊三版（应届/社招/转行）",
		Stage: "资产工坊 · 已接线", Inputs: []string{"方向卡", "打招呼对象类型"}, Outputs: []string{"三版开聊话术"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
	{ID: "s26", Name: "投递去向", Kind: "llm", Lane: "assets", Slot: "S26", Wired: true, Desc: "18-22 家真实存在目标单位清单（跨城市/编制内外/招聘节奏）",
		Stage: "资产工坊 · 已接线", Inputs: []string{"方向卡", "城市偏好"}, Outputs: []string{"18-22 家目标单位清单"}, Calls: "httpapi/asset_routes.go · handleAssetRun()（POST /api/assets/run）"},
}

// Lanes 泳道目录（渲染顺序）
var WorkflowLanes = []map[string]string{
	{"key": "resume", "name": "简历线", "desc": "简历深挖 → JD 解码（一次深挖的两大产出）"},
	{"key": "interview", "name": "面试线", "desc": "建场出题 → 语音（云/端）→ 分轮评估"},
	{"key": "ops", "name": "运营线", "desc": "行业动态 AI 日更（信源红线）"},
	{"key": "global", "name": "全局", "desc": "全槽位共用的修复与兜底"},
}

// ValidEnvName 环境变量名（v9.15.3：防止把 API Key 粘贴到「环境变量」栏——
// 真实事故：Key 被当成变量名，os.Getenv 取不到，报错还把 Key 回显到了 UI/日志）。
// 规则：字母/下划线开头，仅字母数字下划线，长度 1..48；不区分大小写。
func ValidEnvName(s string) bool {
	if s == "" || len(s) > 48 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '_':
			continue
		case r >= '0' && r <= '9' && i > 0:
			continue
		default:
			return false
		}
	}
	return true
}

// NodeDescByID 节点目录索引
func NodeDescByID(id string) (NodeDesc, bool) {
	for _, n := range WorkflowNodeCatalog {
		if n.ID == id {
			return n, true
		}
	}
	return NodeDesc{}, false
}

// defaultModelRegistry 预置模型库（v3.9.13：不预置 GLM-4.6）
// 价格来源：智谱 bigmodel.cn 定价页（2026-10：GLM-5.3 = 8/28/2 元/M，GLM-5.3-Flash = 0.8/2.8/0.23 元/M）；
// 豆包/DeepSeek/Qwen 沿用项目已核对价目。接入点与 Key 一律后台配置台填写，不内置。
func defaultModelRegistry(now string) ModelRegistryCfg {
	return ModelRegistryCfg{Models: []ModelEntry{
		// ---- LLM ----
		{ID: "zhipu-glm-5-3", CreatedAt: now, DisplayName: "GLM-5.3", Kind: "llm", Provider: "zhipu", Model: "glm-5.3",
			Pricing: ModelPricing{InYuanPerM: 8, OutYuanPerM: 28, CacheHitYuanPerM: 2},
			Note:    "智谱最新旗舰（1M 上下文）；建议用于深挖/报告等旗舰档节点"},
		{ID: "zhipu-glm-5-3-flash", CreatedAt: now, DisplayName: "GLM-5.3-Flash", Kind: "llm", Provider: "zhipu", Model: "glm-5.3-flash",
			Pricing: ModelPricing{InYuanPerM: 0.8, OutYuanPerM: 2.8, CacheHitYuanPerM: 0.23},
			Note:    "智谱多模态轻旗舰（1M 上下文，价格 1/40 旗舰）；建议用于评估轮/行业日更等 flash 档节点"},
		{ID: "ark-doubao-seed-1-6", CreatedAt: now, DisplayName: "豆包 doubao-seed-1-6", Kind: "llm", Provider: "ark", Model: "doubao-seed-1-6",
			Pricing: ModelPricing{InYuanPerM: 0.8, OutYuanPerM: 2.0, CacheHitYuanPerM: 0.16}, Note: "火山方舟；支持显式上下文缓存（context/create）"},
		{ID: "deepseek-chat", CreatedAt: now, DisplayName: "DeepSeek Chat", Kind: "llm", Provider: "deepseek", Model: "deepseek-chat",
			Pricing: ModelPricing{InYuanPerM: 1.0, OutYuanPerM: 3.0, CacheHitYuanPerM: 0.1}, Note: "DeepSeek 官方 API；隐式前缀缓存自动命中"},
		{ID: "dashscope-qwen-plus", CreatedAt: now, DisplayName: "Qwen Plus", Kind: "llm", Provider: "dashscope", Model: "qwen-plus",
			Pricing: ModelPricing{InYuanPerM: 0.8, OutYuanPerM: 2.0, CacheHitYuanPerM: 0.2}, Note: "阿里百炼 OpenAI 兼容模式"},
		// ---- v3.14.0 FR-C：OpenAI 官方四条（GPT-6 Astra / GPT-5.6 Sol / Terra / Luna；PM 拍板主力矩阵 = Terra/Luna）----
		// 计价：1 USD = 7.1 CNY 折算，缓存输入 10%（OpenAI Prompt Caching）；USD 原价与来源时点（2026-11 美区评估 §6.2）入 Note。
		// Model 字段 API id 以 platform.openai.com/docs/models 实查为准（后台可热改），部署时试发一次锁定。
		{ID: "openai-gpt-6-astra", CreatedAt: now, DisplayName: "GPT-6 Astra", Kind: "llm", Provider: "openai", Model: "gpt-6-astra",
			Pricing: ModelPricing{InYuanPerM: 71, OutYuanPerM: 355, CacheHitYuanPerM: 7.1},
			Note:    "OpenAI 旗舰（$10/$50；缓存输入 $1）；重型生成与最终报告档"},
		{ID: "openai-gpt-5-6-sol", CreatedAt: now, DisplayName: "GPT-5.6 Sol", Kind: "llm", Provider: "openai", Model: "gpt-5.6-sol",
			Pricing: ModelPricing{InYuanPerM: 35.5, OutYuanPerM: 213, CacheHitYuanPerM: 3.55},
			Note:    "高质量长文档档（$5/$30；缓存输入 $0.5）"},
		{ID: "openai-gpt-5-6-terra", CreatedAt: now, DisplayName: "GPT-5.6 Terra", Kind: "llm", Provider: "openai", Model: "gpt-5.6-terra",
			Pricing: ModelPricing{InYuanPerM: 14.2, OutYuanPerM: 85.2, CacheHitYuanPerM: 1.42},
			Note:    "拍板主力：深挖主单 / 面试场后报告（$2/$12；缓存输入 $0.2）"},
		{ID: "openai-gpt-5-6-luna", CreatedAt: now, DisplayName: "GPT-5.6 Luna", Kind: "llm", Provider: "openai", Model: "gpt-5.6-luna",
			Pricing: ModelPricing{InYuanPerM: 1.42, OutYuanPerM: 8.52, CacheHitYuanPerM: 0.14},
			Note:    "拍板主力：判定 / 校准 / 面试实时轮次（$0.20/$1.20；缓存输入 $0.02）；params 不预设（绑定实时轮次时可按需设 low）"},
		// ---- v7.1：Azure OpenAI（ACA 灰度可选；model=Azure 部署名，接入点走条目 base_url 或 AZURE_OPENAI_ENDPOINT）----
		{ID: "azure-openai-gpt-5-6-terra", CreatedAt: now, DisplayName: "Azure OpenAI GPT-5.6 Terra", Kind: "llm", Provider: "azure_openai", Model: "gpt-5.6-terra",
			Pricing: ModelPricing{InYuanPerM: 14.2, OutYuanPerM: 85.2, CacheHitYuanPerM: 1.42},
			Note:    "Azure OpenAI（api-key 头，不是 Bearer）；model=Azure 部署名（部署时可自定义）；endpoint=AZURE_OPENAI_ENDPOINT；api-version 默认 2024-10-21"},
		// ---- ASR ----
		{ID: "asr-client", CreatedAt: now, DisplayName: "端侧识别（App 本地）", Kind: "asr", Provider: "client_side", System: true,
			Note: "iOS SFSpeechRecognizer（zh-CN）本地转写，零云成本——日常免费陪练的默认形态", Pricing: ModelPricing{}},
		{ID: "asr-tencent", CreatedAt: now, DisplayName: "腾讯云 16k_zh_bigmodel", Kind: "asr", Provider: "tencent", Model: "16k_zh_bigmodel",
			Pricing: ModelPricing{ASRYuanPerHour: 4.5}, Note: "腾讯云录音文件识别；冲刺包云端声学实测主轨"},
		{ID: "asr-azure", CreatedAt: now, DisplayName: "Azure zh-CN", Kind: "asr", Provider: "azure", Model: "zh-CN",
			Pricing: ModelPricing{ASRYuanPerHour: 5.2}, Note: "Azure Speech（eastasia）"},
		// ---- TTS ----
		{ID: "tts-client", CreatedAt: now, DisplayName: "端侧合成（App 本地）", Kind: "tts", Provider: "client_side", System: true,
			Note: "iOS AVSpeechSynthesizer 本地合成题目播报，零云成本——服务端不下发音频", Pricing: ModelPricing{}},
		{ID: "tts-bytedance", CreatedAt: now, DisplayName: "字节火山 bigtts", Kind: "tts", Provider: "bytedance", Model: "zh_female_cancan_mars_bigtts",
			Pricing: ModelPricing{TTSYuanPerKiloChars: 0.3}, Note: "字节火山集群 volcano_tts"},
		{ID: "tts-aliyun", CreatedAt: now, DisplayName: "阿里 CosyVoice v2", Kind: "tts", Provider: "aliyun", Model: "cosyvoice-v2",
			Pricing: ModelPricing{TTSYuanPerKiloChars: 0.3}, Note: "阿里百炼 cosyvoice"},
		{ID: "tts-azure", CreatedAt: now, DisplayName: "Azure 神经语音", Kind: "tts", Provider: "azure", Model: "zh-CN-XiaoxiaoNeural",
			Pricing: ModelPricing{TTSYuanPerKiloChars: 0.25}, Note: "Azure 晓晓（eastasia）"},
	}}
}

// sanitizeRegistry 模型库清洗（v3.14.0 FR-C C3 扩容）：
//
//	· 系统底座（端侧 client_side）缺失即补齐（用户删不掉端侧底座：下拉的基础选项）——原规则保留；
//	· 出厂非 system 条目（含 GPT 四条）按 id 缺失即追加——存量部署升级即见（defaultModelRegistry 仅首启
//	  生效，len==0 判断对已有 12/16 条的现网无效）；id 已存在绝不覆盖（用户的改名/改价/禁用全部保持——
//	  想移出下拉用「禁用」，删除会随热更/重启回补，这是「升级即见」的既定代价）。
func sanitizeRegistry(models []ModelEntry, now string) []ModelEntry {
	out := make([]ModelEntry, 0, len(models))
	for _, m := range models {
		out = append(out, m)
	}
	have := map[string]bool{}
	for _, m := range out {
		have[m.ID] = true
	}
	for _, m := range defaultModelRegistry(now).Models {
		if !have[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

// SalaryBandCfg 单个档位
type SalaryBandCfg struct {
	Band       string  `json:"band"`        // P1..P5
	Label      string  `json:"label"`       // 档位名（入门执行/独立负责/…）
	Range      string  `json:"range"`       // 月薪区间（如 9-14K）
	MinAbility float64 `json:"min_ability"` // 进入该档的最低能力分
}

// salaryOf 空态安全读取档位梯子（未装载/零值 Manager → nil）
func (m *Manager) salaryOf() []SalaryBandCfg {
	if m == nil || m.srv == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.srv.Salary.Bands
}

// SalaryBandAt 能力分所在档位（i = 档位在梯子里的下标；bands 为空返回 false）
//
// Deprecated: v3.11.0 PRD v1.5 FR-A 钱途档全线下线（全局梯子与方向中位两把尺子并排
// 展示的设计性冲突——保留方向级 salary_estimate 为唯一钱途叙事）。函数保留仅为
// 防回滚，业务调用点已全部移除；server.json salary 节已标 deprecated。
func (m *Manager) SalaryBandAt(ability float64) (SalaryBandCfg, int, bool) {
	bands := m.salaryOf()
	for i := len(bands) - 1; i >= 0; i-- {
		if ability >= bands[i].MinAbility {
			return bands[i], i, true
		}
	}
	if len(bands) > 0 {
		return bands[0], 0, true
	}
	return SalaryBandCfg{}, 0, false
}

// SalaryLadder 整条档位梯子（下发/后台展示）
//
// Deprecated: v3.11.0 FR-A 钱途档下线（见 SalaryBandAt 注释）。
func (m *Manager) SalaryLadder() []SalaryBandCfg {
	return m.salaryOf()
}

// SalaryNote 口径说明
//
// Deprecated: v3.11.0 FR-A 钱途档下线（见 SalaryBandAt 注释）。
func (m *Manager) SalaryNote() string {
	if m == nil || m.srv == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.srv.Salary.Note
}

type TraceCfg struct {
	Keep     int `json:"keep"`
	MaxChars int `json:"max_chars"`
}

// PublicConfig 下发区整包
type PublicConfig struct {
	Schema string         `json:"schema_version"`
	Flow   map[string]any `json:"flow"`
	Copy   map[string]any `json:"copy"`
}

// SalaryBandView 钱途档位视图（当前档 + 下一档 + 升档缺口；确定性换算——补齐差距清单 → 能力分上涨 → 档位上移）。
// gaps 为差距清单条目（title/priority/confidence），下一档缺口取优先级最高的前几条。
//
// Deprecated: v3.11.0 PRD v1.5 FR-A 钱途档全线下线——报告与重验接口均已停填；
// 函数保留仅为防回滚（iOS SalaryBand 结构体同步保留解码兼容旧缓存报告）。
func SalaryBandView(m *Manager, ability float64, gaps []map[string]any) map[string]any {
	bands := m.SalaryLadder()
	if len(bands) == 0 {
		return nil
	}
	cur, curIdx, _ := m.SalaryBandAt(ability)
	view := map[string]any{
		"current": map[string]any{
			"band": cur.Band, "label": cur.Label, "range": cur.Range, "by_ability": ability,
		},
		"ladder": bands,
		"note":   m.SalaryNote(),
	}
	if curIdx+1 < len(bands) {
		nxt := bands[curIdx+1]
		need := nxt.MinAbility - ability
		if need < 0 {
			need = 0
		}
		// 升档缺口：优先级降序取前 2 条（引擎确定性选——不是模型挑的）
		var items []string
		order := map[string]int{"high": 0, "mid": 1, "low": 2}
		sorted := make([]map[string]any, len(gaps))
		copy(sorted, gaps)
		for i := 0; i < len(sorted); i++ {
			for j := i + 1; j < len(sorted); j++ {
				pi, _ := sorted[i]["priority"].(string)
				pj, _ := sorted[j]["priority"].(string)
				if order[pj] < order[pi] {
					sorted[i], sorted[j] = sorted[j], sorted[i]
				}
			}
		}
		for _, g := range sorted {
			if t, _ := g["title"].(string); t != "" {
				items = append(items, t)
			}
			if len(items) >= 2 {
				break
			}
		}
		view["next"] = map[string]any{
			"band": nxt.Band, "label": nxt.Label, "range": nxt.Range,
			"ability_needed": need, "gaps": items,
		}
	}
	return view
}

// ParsePricingTable 解析 pricing 原文（坏 JSON / 空 → 空表；调用方降级）。
func ParsePricingTable(raw json.RawMessage) []PricingItem {
	if len(raw) == 0 {
		return nil
	}
	var wrap struct {
		Table []PricingItem `json:"table"`
	}
	if json.Unmarshal(raw, &wrap) != nil {
		return nil
	}
	return wrap.Table
}

/* ---------- Manager ---------- */

// Manager 配置管理器：装载、mtime 热更新、槽位/片段查询、下发区白名单序列化 + ETag。
type Manager struct {
	mu      sync.RWMutex
	dir     string
	pub     *PublicConfig
	srv     *ServerConfig
	slots   map[string]*Slot
	frags   map[string]*Fragment
	stamps  map[string]time.Time
	etag    string
	pubRaw  []byte // 下发区白名单序列化（flow/copy + score_calib 投影——公开端点专用）
	pubFile []byte // public.json 文件原文（admin 编辑区原样回读——GET→PUT 回环不变味）
	srvRaw  []byte
	slotRaw map[string][]byte
	loadErr error
	loaded  time.Time
}

// New 构造并立即装载
func New(dir string) (*Manager, error) {
	m := &Manager{dir: dir}
	if err := m.reload(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) reload() error {
	pubRaw, err := os.ReadFile(filepath.Join(m.dir, "public.json"))
	if err != nil {
		m.mu.Lock()
		m.loadErr = fmt.Errorf("public.json: %w", err)
		m.mu.Unlock()
		return m.loadErr
	}
	pub, err := parseJSON[PublicConfig](pubRaw)
	if err != nil {
		m.mu.Lock()
		m.loadErr = fmt.Errorf("public.json: %w", err)
		m.mu.Unlock()
		return m.loadErr
	}
	srvRaw, err := os.ReadFile(filepath.Join(m.dir, "server.json"))
	if err != nil {
		m.mu.Lock()
		m.loadErr = fmt.Errorf("server.json: %w", err)
		m.mu.Unlock()
		return m.loadErr
	}
	srv, err := parseJSON[ServerConfig](srvRaw)
	if err != nil {
		m.mu.Lock()
		m.loadErr = fmt.Errorf("server.json: %w", err)
		m.mu.Unlock()
		return m.loadErr
	}
	// v4.0 §5.10：rt_live_enabled 显式性探针（raw JSON 是否写了 false——fillDefaults 据此
	// 保留应急回退的唯一合法 false 路径，避免零值歧义）
	{
		var probe struct {
			DeepDig struct {
				Roundtable struct {
					RtLiveEnabled *bool `json:"rt_live_enabled"`
				} `json:"roundtable"`
				ScreeningEnabled *bool `json:"screening_enabled"`
				Capture          struct {
					CaptureEnabled *bool `json:"capture_enabled"`
				} `json:"capture"`
			} `json:"deepdig"`
		}
		if perr := json.Unmarshal(srvRaw, &probe); perr == nil {
			if probe.DeepDig.Roundtable.RtLiveEnabled != nil && !*probe.DeepDig.Roundtable.RtLiveEnabled {
				srv.DeepDig.Roundtable.RawLiveDisabled = true
			}
			// v4.2 D13：screening_enabled 同款显式性探针（应急灰度唯一合法 false 路径）
			if probe.DeepDig.ScreeningEnabled != nil && !*probe.DeepDig.ScreeningEnabled {
				srv.DeepDig.RawScreeningDisabled = true
			}
			// v4.5：capture_enabled 同款显式性探针（紧急停闸唯一合法 false 路径）
			if probe.DeepDig.Capture.CaptureEnabled != nil && !*probe.DeepDig.Capture.CaptureEnabled {
				srv.DeepDig.Capture.RawCaptureDisabled = true
			}
		}
	}
	slots := map[string]*Slot{}
	frags := map[string]*Fragment{}
	slotRaw := map[string][]byte{}
	l1raw, err := os.ReadFile(filepath.Join(m.dir, "prompts", "l1.json"))
	if err != nil {
		m.mu.Lock()
		m.loadErr = fmt.Errorf("prompts/l1.json: %w", err)
		m.mu.Unlock()
		return m.loadErr
	}
	l1, err := parseJSON[map[string]*Fragment](l1raw)
	if err != nil {
		m.mu.Lock()
		m.loadErr = fmt.Errorf("prompts/l1.json: %w", err)
		m.mu.Unlock()
		return m.loadErr
	}
	for k, v := range *l1 {
		frags[k] = v
	}
	entries, _ := os.ReadDir(filepath.Join(m.dir, "prompts"))
	for _, e := range entries {
		if e.IsDir() || !hasExt(e.Name(), ".json") || e.Name() == "l1.json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(m.dir, "prompts", e.Name()))
		if err != nil {
			m.mu.Lock()
			m.loadErr = fmt.Errorf("prompts/%s: %w", e.Name(), err)
			m.mu.Unlock()
			return m.loadErr
		}
		slot, err := parseJSON[Slot](raw)
		if err != nil {
			m.mu.Lock()
			m.loadErr = fmt.Errorf("prompts/%s: %w", e.Name(), err)
			m.mu.Unlock()
			return m.loadErr
		}
		if slot.SlotID == "" {
			m.mu.Lock()
			m.loadErr = fmt.Errorf("prompts/%s: 缺 slot_id", e.Name())
			m.mu.Unlock()
			return m.loadErr
		}
		slots[slot.SlotID] = slot
		slotRaw[slot.SlotID] = raw
	}
	m.fillDefaults(srv)

	// 下发区白名单序列化 + ETag（只有 flow/copy + score_calib 投影，永不含驻留区键）。
	// v3.13.0 FR-A：score_calib 从驻留区 server.json 的 score.smoothing 实时投影——
	// 单一来源：admin 改 server.json（prior_c/prior_m/enabled）即在此生效并随 /api/config/public
	// 下发客户端镜像；无需在 public.json 重复维护一套常数（防两处漂移）。
	sc := srv.Score.Smoothing
	pubBytes, err := json.Marshal(map[string]any{
		"schema_version": pub.Schema,
		"flow":           pub.Flow,
		"copy":           pub.Copy,
		"score_calib": map[string]any{
			"enabled": sc.Enabled,
			"prior_c": sc.PriorC,
			"prior_m": sc.PriorM,
		},
	})
	if err != nil {
		m.mu.Lock()
		m.loadErr = fmt.Errorf("public serialize: %w", err)
		m.mu.Unlock()
		return m.loadErr
	}
	sum := sha256.Sum256(pubBytes)

	stamps, _ := m.collectStamps()
	m.mu.Lock()
	m.pub, m.srv, m.slots, m.frags = pub, srv, slots, frags
	m.stamps, m.pubRaw, m.etag = stamps, pubBytes, `"`+hex.EncodeToString(sum[:])+`"`
	m.pubFile = pubRaw
	m.srvRaw, m.slotRaw = srvRaw, slotRaw
	m.loaded, m.loadErr = time.Now(), nil
	m.mu.Unlock()
	return nil
}

// fillDefaults 零值回填（继承 alpha14 纪律：可关掉的旋钮不做 <=0 回填）
// v3.9.13：不回填任何供应商/路由缺省——未配置就保持未配置，调用时硬报错。
func (m *Manager) fillDefaults(srv *ServerConfig) {
	if srv.Model.Temperature == 0 {
		srv.Model.Temperature = 0.3 // v3.11.0 FR-D 4.5：判定型调用降温（0.4→0.3，锚住分布减少漂移；条目级参数仍可覆盖）
	}
	// v3.13.0 FR-A：平滑参数回填（仅回填数值旋钮；enabled 不回填——零值即关闭，是合法的 kill-switch 态；
	// 缺整个 score 节 = 平滑关闭 = v3.12.0 行为（安全缺省），升级包的 server.json 已带 enabled=true）
	if srv.Score.Smoothing.PriorC == 0 {
		srv.Score.Smoothing.PriorC = score.DefaultSmoothing.PriorC
	}
	if srv.Score.Smoothing.PriorM == 0 {
		srv.Score.Smoothing.PriorM = score.DefaultSmoothing.PriorM
	}
	if srv.Model.RepairMax == 0 {
		srv.Model.RepairMax = 2
	}
	if srv.Trace.Keep <= 0 {
		srv.Trace.Keep = 200
	}
	if srv.Trace.MaxChars <= 0 {
		srv.Trace.MaxChars = 400
	}
	if srv.InputLimits.ResumeMaxChars == 0 {
		srv.InputLimits.ResumeMaxChars = 3000
	}
	if srv.InputLimits.JDMaxChars == 0 {
		srv.InputLimits.JDMaxChars = 300
	}
	if srv.InputLimits.AnswerMaxChars == 0 {
		srv.InputLimits.AnswerMaxChars = 500
	}
	if srv.InputLimits.GenericMaxChars == 0 {
		srv.InputLimits.GenericMaxChars = 200
	}
	if srv.InputLimits.BodyMaxBytes == 0 {
		srv.InputLimits.BodyMaxBytes = 64 << 10 // 64KB
	}
	if srv.InputLimits.AudioBodyMaxBytes == 0 {
		srv.InputLimits.AudioBodyMaxBytes = 32 << 20 // 32MB
	}
	if srv.InputLimits.AdminBodyMaxBytes == 0 {
		srv.InputLimits.AdminBodyMaxBytes = 8 << 20 // 8MB
	}
	if srv.Assets.DailyRunLimit == 0 {
		srv.Assets.DailyRunLimit = 20 // v3.9.6：资产工坊 20 次/账号/日（跨槽位合计）
	}
	if srv.DeepDig.FreeMonthly == 0 {
		srv.DeepDig.FreeMonthly = 3
	}
	// v3.11.0 PRD v1.5 FR-B：进度权重缺省（25/75 结构细分；resume_only 合计恰 100，
	// jd_resume 含 jd_decode 合计 110 → 运行时按模式归一化）
	if srv.DeepDig.ProgressWeights == (DeepDigProgressWeights{}) {
		srv.DeepDig.ProgressWeights = DeepDigProgressWeights{
			Submit: 10, Fingerprint: 12, Directions: 36, Gaps: 6, Draft: 12, Roundtable: 35, Scoring: 9, JDDecode: 20,
		}
	}
	// v4.0：旧权重表（无 roundtable 键）升级——S11 段等比缩放到 45，S12 缩放到 20，roundtable 补 35（§5.5 权重）
	if srv.DeepDig.ProgressWeights.Roundtable == 0 {
		s11Band := srv.DeepDig.ProgressWeights.Fingerprint + srv.DeepDig.ProgressWeights.Directions + srv.DeepDig.ProgressWeights.Gaps + srv.DeepDig.ProgressWeights.Draft
		if s11Band > 0 {
			k := 45.0 / s11Band
			srv.DeepDig.ProgressWeights.Fingerprint *= k
			srv.DeepDig.ProgressWeights.Directions *= k
			srv.DeepDig.ProgressWeights.Gaps *= k
			srv.DeepDig.ProgressWeights.Draft *= k
		}
		s12 := srv.DeepDig.ProgressWeights.Scoring + srv.DeepDig.ProgressWeights.JDDecode
		if s12 > 0 {
			k := 20.0 / s12
			srv.DeepDig.ProgressWeights.Scoring *= k
			srv.DeepDig.ProgressWeights.JDDecode *= k
		}
		srv.DeepDig.ProgressWeights.Roundtable = 35
	}
	// v4.0 圆桌参数缺省回填（零值字段逐项回填——server.json 未带 roundtable 节的升级包友好）
	rt := &srv.DeepDig.Roundtable
	if rt.TargetMs == 0 {
		rt.TargetMs = DefaultRoundtable.TargetMs
	}
	if rt.MaxMs == 0 {
		rt.MaxMs = DefaultRoundtable.MaxMs
	}
	if rt.MinMs == 0 {
		rt.MinMs = DefaultRoundtable.MinMs
	}
	if rt.DwellMinMs == 0 {
		rt.DwellMinMs = DefaultRoundtable.DwellMinMs
	}
	if rt.DwellPadMs == 0 {
		rt.DwellPadMs = DefaultRoundtable.DwellPadMs
	}
	if rt.CPS == 0 {
		rt.CPS = DefaultRoundtable.CPS
	}
	if rt.GapMs == 0 {
		rt.GapMs = DefaultRoundtable.GapMs
	}
	if rt.OpeningMs == 0 {
		rt.OpeningMs = DefaultRoundtable.OpeningMs
	}
	if rt.HeartbeatMs == 0 {
		rt.HeartbeatMs = DefaultRoundtable.HeartbeatMs
	}
	if rt.FreeRevealMax == 0 {
		rt.FreeRevealMax = DefaultRoundtable.FreeRevealMax
	}
	if rt.FreeRevealMin == 0 {
		rt.FreeRevealMin = DefaultRoundtable.FreeRevealMin
	}
	if rt.DirectionQuotaMonthly == 0 {
		rt.DirectionQuotaMonthly = DefaultRoundtable.DirectionQuotaMonthly
	}
	if rt.RereviewRetryMax == 0 {
		rt.RereviewRetryMax = DefaultRoundtable.RereviewRetryMax
	}
	// v4.0 §5.10：上线首月默认全量 live（rt_live_enabled=true——开关仅作应急回退）。
	// 零值语义歧义（未配置 vs 显式关）：采用显式 true 才是 live 口径——fillDefaults 强制 true；
	// 应急回退 = 运维在 server.json 写 "rt_live_enabled": false 并把 DeepDig.Roundtable.ExplicitDisable
	// 探针键置 true（raw JSON 显式性由 RawLiveDisabled 承载，解析层见 RoundtableCfg 注释）。
	rt.RtLiveEnabled = true
	if rt.RawLiveDisabled {
		rt.RtLiveEnabled = false // 显式关（应急回退——唯一合法 false 路径）
	}
	// v4.2 D13 投递预演缺省（默认开；显式 false 才关——与 rt_live_enabled 同口径）
	if srv.DeepDig.ScreeningHourlyLimit == 0 {
		srv.DeepDig.ScreeningHourlyLimit = 20
	}
	if srv.DeepDig.ScreeningMonthlyLimit == 0 {
		srv.DeepDig.ScreeningMonthlyLimit = 100
	}
	if srv.DeepDig.ScreeningJdMinChars == 0 {
		srv.DeepDig.ScreeningJdMinChars = 50
	}
	if srv.DeepDig.ScreeningMinIntervalMs == 0 {
		srv.DeepDig.ScreeningMinIntervalMs = 3000
	}
	srv.DeepDig.ScreeningEnabled = true
	if srv.DeepDig.RawScreeningDisabled {
		srv.DeepDig.ScreeningEnabled = false // 显式关（应急灰度——唯一合法 false 路径）
	}
	// v4.5 随手记缺省（04 §4.3：capture_enabled 上线即 true；radar/digest 默认 false）
	if srv.DeepDig.Capture.OrganizeDailyLimit == 0 {
		srv.DeepDig.Capture.OrganizeDailyLimit = 40
	}
	srv.DeepDig.Capture.CaptureEnabled = true
	if srv.DeepDig.Capture.RawCaptureDisabled {
		srv.DeepDig.Capture.CaptureEnabled = false // 紧急停闸（唯一合法 false 路径）
	}
	if srv.DeepDig.ResumeMinChars == 0 {
		srv.DeepDig.ResumeMinChars = 30
	}
	if srv.DeepDig.ResumeMaxChars == 0 {
		srv.DeepDig.ResumeMaxChars = 20000
	}
	if srv.DeepDig.JDMinChars == 0 {
		srv.DeepDig.JDMinChars = 50
	}
	if srv.DeepDig.JDMaxChars == 0 {
		srv.DeepDig.JDMaxChars = 8000
	}
	if srv.DeepDig.IntentMaxChars == 0 {
		srv.DeepDig.IntentMaxChars = 200
	}
	if srv.DeepDig.ProbeQuestions == 0 {
		srv.DeepDig.ProbeQuestions = 3
	}
	if srv.DeepDig.DirectionCount == 0 {
		srv.DeepDig.DirectionCount = 5
	}
	if srv.DeepDig.UnderratedCount == 0 {
		srv.DeepDig.UnderratedCount = 3
	}
	if srv.DeepDig.FirstBatchQs == 0 {
		srv.DeepDig.FirstBatchQs = 5
	}
	if srv.Growth.DailyQuestionsFree == 0 {
		srv.Growth.DailyQuestionsFree = 3
	}
	if srv.Growth.DailyBatchSize == 0 {
		srv.Growth.DailyBatchSize = 3
	}
	if srv.Growth.StreakGraceDays == 0 {
		srv.Growth.StreakGraceDays = 1
	}
	if srv.Growth.ConfidenceEMA == 0 {
		srv.Growth.ConfidenceEMA = 0.3
	}
	if srv.Growth.ConfidenceClose == 0 {
		srv.Growth.ConfidenceClose = 70
	}
	if srv.Growth.GapCloseToReverify == 0 {
		srv.Growth.GapCloseToReverify = 10
	}
	if srv.Growth.PositionStep == 0 {
		srv.Growth.PositionStep = 1
	}
	if srv.Growth.PositionCap == 0 {
		srv.Growth.PositionCap = 85
	}
	if srv.Interview.MaxSessions <= 0 {
		srv.Interview.MaxSessions = 50
	}
	if len(srv.Interview.ReportFreeFields) == 0 {
		srv.Interview.ReportFreeFields = []string{"verdict", "score", "summary"}
	}
	if srv.Interview.FreeDaily == 0 {
		srv.Interview.FreeDaily = 3
	}
	if srv.Interview.DrillDailyFree == 0 {
		srv.Interview.DrillDailyFree = 50
	}
	if srv.Interview.SessionMaxMinutes == 0 {
		srv.Interview.SessionMaxMinutes = 30
	}
	if srv.Interview.ASRChunkSeconds == 0 {
		srv.Interview.ASRChunkSeconds = 28
	}
	if len(srv.Interview.Scenes) == 0 {
		srv.Interview.Scenes = defaultScenes
	}
	if len(srv.Interview.Personas) == 0 {
		srv.Interview.Personas = defaultPersonas
	}
	if srv.Interview.VAD.SilenceMs == 0 {
		srv.Interview.VAD = defaultVAD
	}
	if srv.Interview.Eval.BatchSize == 0 {
		srv.Interview.Eval = EvalCfg{Enabled: true, BatchSize: 3, WaitMs: 12000, TimeoutMs: 15000}
	}
	if srv.Interview.TTS.VoiceEN == "" {
		srv.Interview.TTS.VoiceEN = "en-US-AriaNeural"
	}
	if srv.Interview.TTS.Speed == 0 {
		srv.Interview.TTS = TTSCfg{Voice: "tongtong", VoiceEN: "en-US-AriaNeural", Speed: 0.77, CacheEnabled: true}
	}
	if srv.Interview.IdlePromptSeconds <= 0 {
		srv.Interview.IdlePromptSeconds = 20
	}
	if srv.Interview.IdleAbandonSeconds <= 0 {
		srv.Interview.IdleAbandonSeconds = 20
	}
	if len(srv.Interview.Rounds) == 0 {
		srv.Interview.Rounds = DefaultInterviewRounds()
	}
	if len(srv.Interview.FollowupTiers) == 0 {
		srv.Interview.FollowupTiers = DefaultFollowupTiers()
	}
	if srv.Interview.DefaultFollowupTier == "" {
		srv.Interview.DefaultFollowupTier = "basic" // r89：默认「基本（基本不追问）」，温和/高强度仍可选
	}
	if srv.Interview.FollowupStopSeconds <= 0 {
		srv.Interview.FollowupStopSeconds = 180
	}
	if srv.Interview.HardStopSeconds <= 0 {
		srv.Interview.HardStopSeconds = 120
	}
	if srv.Interview.EchoWindowFactor <= 0 {
		srv.Interview.EchoWindowFactor = 1.6
	}
	if srv.Interview.EchoGuardMs <= 0 {
		srv.Interview.EchoGuardMs = 500
	}
	if srv.Interview.EchoWindowMs <= 0 {
		srv.Interview.EchoWindowMs = 10000
	}
	if srv.Interview.VAD.WaitNudgeMs <= 0 {
		srv.Interview.VAD.WaitNudgeMs = 15000
	}
	if srv.Interview.VAD.WaitConfirmMs <= 0 {
		srv.Interview.VAD.WaitConfirmMs = 25000
	}
	if srv.Interview.VAD.WaitForceEndMs <= 0 {
		srv.Interview.VAD.WaitForceEndMs = 35000
	}
	if srv.Interview.VAD.WaitConfirmTimeoutMs <= 0 {
		srv.Interview.VAD.WaitConfirmTimeoutMs = 10000
	}
	if srv.Interview.VAD.WaitMaxContinue < 0 {
		srv.Interview.VAD.WaitMaxContinue = 2
	}
	if srv.Interview.VAD.AnswerEndMs <= 0 {
		srv.Interview.VAD.AnswerEndMs = 6000
	}
	if srv.Interview.VAD.ASRExtendMax < 0 {
		srv.Interview.VAD.ASRExtendMax = 2
	}
	if srv.Interview.VAD.ASRExtendMs <= 0 {
		srv.Interview.VAD.ASRExtendMs = 1500
	}
	if srv.Interview.VAD.MinAnswerMs <= 0 {
		srv.Interview.VAD.MinAnswerMs = 1500
	}
	if srv.Interview.VAD.MaxAnswerSec <= 0 {
		srv.Interview.VAD.MaxAnswerSec = 120
	}
	// r88：VAD 门限三元组默认值——r84 起 server.json 的 vad 段不再携带旧字段，Go 零值直出
	// 会把客户端门限毒化成 0（任何非零 rms 都算人声，静音判定全废）。缺省即回落 coldstart 实测值。
	if srv.Interview.VAD.NoiseMult <= 0 {
		srv.Interview.VAD.NoiseMult = 2.2
	}
	if srv.Interview.VAD.ThreshMin <= 0 {
		srv.Interview.VAD.ThreshMin = 0.0045
	}
	if srv.Interview.VAD.ThreshMax <= 0 {
		srv.Interview.VAD.ThreshMax = 0.035
	}
	if len(srv.Interview.FinishPhrasesZH) == 0 {
		srv.Interview.FinishPhrasesZH = []string{"我讲完了", "我说完了", "讲完了", "说完了", "就这些"}
	}
	if len(srv.Interview.FinishPhrasesEN) == 0 {
		srv.Interview.FinishPhrasesEN = []string{"that's all", "that is all", "I'm done", "that's it", "that's everything"}
	}
	if srv.Interview.FinishPhraseHoldMs <= 0 {
		srv.Interview.FinishPhraseHoldMs = 2000
	}
	if srv.Interview.PreflightTimeoutMs <= 0 {
		srv.Interview.PreflightTimeoutMs = 3000
	}
	if srv.Interview.SubmitTimeoutMs <= 0 {
		srv.Interview.SubmitTimeoutMs = 10000
	}
	if srv.Interview.SubmitMaxFailures <= 0 {
		srv.Interview.SubmitMaxFailures = 2
	}
	if srv.Interview.BargeInSustainMs <= 0 {
		srv.Interview.BargeInSustainMs = 350
	}
	if strings.TrimSpace(srv.Interview.DefaultPersona) == "" {
		srv.Interview.DefaultPersona = "gentle"
	}
	if strings.TrimSpace(srv.Interview.DefaultTone) == "" {
		srv.Interview.DefaultTone = "亲和"
	}
	if srv.Interview.DefaultDifficulty == nil {
		d := 0.5
		srv.Interview.DefaultDifficulty = &d
	}
	if srv.Interview.ReportReferenceAnswers == nil {
		v := true
		srv.Interview.ReportReferenceAnswers = &v
	}
	if srv.Interview.ReportAbilityAdvice == nil {
		v := true
		srv.Interview.ReportAbilityAdvice = &v
	}
	if len(srv.Interview.Interviewers) == 0 {
		srv.Interview.Interviewers = defaultInterviewers
	}
	if srv.Campaign.ResearchCards == 0 {
		srv.Campaign.ResearchCards = 4
	}
	if srv.Campaign.CounterAskCount == 0 {
		srv.Campaign.CounterAskCount = 12
	}
	if srv.Campaign.CalendarDays == 0 {
		srv.Campaign.CalendarDays = 14
	}
	if srv.Campaign.FoundingPriceNum == 0 {
		srv.Campaign.FoundingPriceNum = 29
	}
	if srv.Campaign.StandardPriceNum == 0 {
		srv.Campaign.StandardPriceNum = 49
	}
	if srv.Quotas.GreetDailyFree == 0 {
		srv.Quotas.GreetDailyFree = 5
	}
	// ---- v3.5 供应商网关缺省（v3.9.13：不再回填 default_route / supplier——未配置即报错） ----
	if srv.Model.Cache.Mode == "" {
		srv.Model.Cache = LLMCacheCfg{Mode: "auto", ExplicitTTLMinutes: 30, MinPrefixTokens: 1024}
	}
	// v3.9.14：不再回填供应商 timeout_seconds——LLM 调用无总超时（流断 60s 空闲超时，有数据永不超时）
	// v3.9.13：asr/tts.supplier 不回填——空 = 未配置，云端调用时硬报错
	if srv.Interview.Sprint.SessionsPerPack == 0 {
		srv.Interview.Sprint = SprintCfg{SessionsPerPack: 1, MaxMinutes: 30, QuestionCount: 6, ReportModelTier: "flagship"}
	}
	if srv.Interview.Profiles == nil {
		srv.Interview.Profiles = map[string]ProfileCfg{}
	}
	if _, ok := srv.Interview.Profiles["sprint"]; !ok {
		srv.Interview.Profiles["sprint"] = ProfileCfg{DurationSec: 1800, QuestionCount: srv.Interview.Sprint.QuestionCount, MaxFollowupsPerQ: 2}
	}
	// r69 用户拍板：mini 必须是 300s / 4 题快面（配置被误改也强制归一，避免“快面变长面”）。
	mini := srv.Interview.Profiles["mini"]
	mini.DurationSec = 300
	mini.QuestionCount = 4
	if mini.MaxFollowupsPerQ <= 0 {
		mini.MaxFollowupsPerQ = 1
	}
	srv.Interview.Profiles["mini"] = mini
	// ---- v3.5 行业动态库缺省 ----
	if srv.Industry.CarouselCount == 0 {
		srv.Industry.CarouselCount = 3
	}
	if srv.Industry.MaxEvents == 0 {
		srv.Industry.MaxEvents = 8
	}
	if srv.Industry.DigestSlot == "" {
		srv.Industry.DigestSlot = "S25"
	}
	// ---- v3.9 模型库 / 工作流缺省 ----
	now := time.Now().UTC().Format(time.RFC3339)
	if len(srv.Registry.Models) == 0 {
		srv.Registry = defaultModelRegistry(now) // 首启：全量预置开箱即配
	} else {
		srv.Registry.Models = sanitizeRegistry(srv.Registry.Models, now) // 补齐端侧底座
	}
	if srv.Workflow.Nodes == nil {
		srv.Workflow.Nodes = map[string]WorkflowNodeCfg{} // 空=全部节点未绑定（调用时硬报错，后台逐个绑定）；注意保留 Defaults
	}
	srv.Industry.RequireSource = true // 红线不可关：无信源不得过审
}

/* ---------- 面试舱默认常量（coldstart 同源；server.json 缺省时兜底） ---------- */

var defaultVAD = VADCfg{
	SilenceMs: 6000, Rounds: 2, MinAnswerMs: 1500, ClosingSilenceMs: 2000,
	NudgeStartMs: 15000, SoftWrapSeconds: 170, BargeInSustainMs: 350, FirstRoundMs: 6000,
	NoiseMult: 2.2, ThreshMin: 0.0045, ThreshMax: 0.035,
	ReviveSustainMs: 1200, ReviveGapMs: 400, ReviveMax: 1, ReviveIdleMs: 12000,
	WaitNudgeMs: 15000, WaitConfirmMs: 25000, WaitForceEndMs: 35000, WaitConfirmTimeoutMs: 10000,
	WaitMaxContinue: 2, AnswerEndMs: 6000, ASRExtendMax: 2, ASRExtendMs: 1500, MaxAnswerSec: 120,
}

var defaultScenes = []SceneCfg{
	{Key: "self_intro", Name: "自我介绍专项", Weights: []string{"structure", "delivery"}, Locale: "both",
		QuestionTip: "围绕自我介绍的结构与表达出题：开场定位、经历主线、收束到岗位匹配。",
		EvalTip:     "重点看结构力（先结论后展开）与表达流畅（节奏与填充词）。"},
	{Key: "project_deep", Name: "项目深挖", Weights: []string{"evidence", "reasoning_agility"}, Locale: "both",
		QuestionTip: "围绕候选人简历里最复杂的项目出深挖题：取舍、依赖、量化、风险。",
		EvalTip:     "重点看证据力（量化与口径）与认知敏捷（追问下的推演）。"},
	{Key: "hr_motivation", Name: "HR 动机面", Weights: []string{"direction_alignment", "collaboration"}, Locale: "domestic",
		QuestionTip: "围绕转岗动机、职业规划、团队协作出题。",
		EvalTip:     "重点看方向对齐（用目标岗位语言重组经历）与协作沟通。"},
	{Key: "salary", Name: "薪资谈判", Weights: []string{"composure"}, Locale: "both",
		QuestionTip: "围绕薪资锚点、期望值应对、压力性压价话术出题。",
		EvalTip:     "重点看临场韧性：压力事件后的恢复速度与缓冲策略。"},
	{Key: "behavioral_star", Name: "行为面 STAR", Weights: []string{"structure", "evidence"}, Locale: "both",
		QuestionTip: "经典行为面题：冲突、失败、影响力，验 STAR 完整度。",
		EvalTip:     "重点看 STAR 四段完整度与证据密度。"},
	{Key: "tech_basics", Name: "技术八股", Weights: []string{"reasoning_agility"}, Locale: "domestic",
		QuestionTip: "目标方向核心知识点基础题，验概念准确度。",
		EvalTip:     "重点看认知敏捷：概念准、边界清、能自纠。"},
	{Key: "system_design", Name: "系统设计", Weights: []string{"structure", "reasoning_agility"}, Locale: "overseas",
		QuestionTip: "开放设计题：需求澄清、方案权衡、故障模式。",
		EvalTip:     "重点看结构化拆解与权衡推演。"},
	{Key: "recruiter_screen", Name: "Recruiter Screen", Weights: []string{"delivery", "direction_alignment"}, Locale: "overseas",
		QuestionTip: "海外 recruiter 初筛：电梯介绍、 visa/时间线、期望值。",
		EvalTip:     "重点看表达流畅（英文听感）与方向对齐。"},
}

var defaultPersonas = []PersonaCfg{
	{Key: "gentle", Name: "温和引导", TTSRate: 1.0,
		Interviewer: "温和引导的面试官：追问节奏友好，给候选人思考空间，鼓励具体细节。",
		DecideTip:   "只在证据明显缺失时追问，避免连续施压。"},
	{Key: "pressure", Name: "压力面试官", TTSRate: 0.95, TTSPitchHz: -2,
		Interviewer: "压力面试官：逼问口径、质疑声明、打断重复——验证答案在压力下不塌。",
		DecideTip:   "追问频率加倍：优先就可疑声明与口径模糊处施压。"},
	{Key: "fastpace", Name: "快节奏", TTSRate: 1.15, TTSPitchHz: 2,
		Interviewer: "快节奏面试官：不追问、答完即走，题面附限时约束。",
		DecideTip:   "不追问答完即走；终评侧重单位时间信息密度。"},
}

var defaultInterviewers = []InterviewerCfg{
	{ID: "mei", Name: "林美惠 Mei", Gender: "female", Style: "gentle",
		Persona: "一位亲切开朗的校招 HR，擅长让候选人放松下来，爱笑，喜欢具体的故事；提问前会认真读你的简历。",
		Desc:    "日系 · 温和派校招 HR，循循善诱，适合第一场练手"},
	{ID: "tiantian", Name: "甜甜 Tiantian", Gender: "female", Style: "gentle",
		Persona: "一位亲切开朗的面试官，笑容甜美，语速适中，喜欢听具体、有细节的回答。",
		Desc:    "写实照片风 · 自定义形象"},
	{ID: "sakura", Name: "伊藤樱 Sakura", Gender: "female", Style: "standard",
		Persona: "专业的技术面面试官，问题直接，注重思路与证据。", Desc: "日系 · 标准技术面"},
	{ID: "rin", Name: "高桥凛 Rin", Gender: "female", Style: "pressure",
		Persona: "压力面试官：语气冷静，追问刁锐，验证答案是否站得住。", Desc: "日系 · 压力面"},
	{ID: "grace", Name: "Grace Whitmore", Gender: "female", Style: "standard",
		Persona: "A professional US tech recruiter, direct but warm, focuses on impact stories.", Desc: "美系 · Recruiter Screen 专精"},
	{ID: "liam", Name: "Liam Carter", Gender: "male", Style: "gentle",
		Persona: "A friendly US engineering manager who loves digging into trade-offs.", Desc: "美系 · 温和工程经理"},
	{ID: "nathan", Name: "Nathan Reed", Gender: "male", Style: "standard",
		Persona: "A senior staff engineer: precise, evidence-driven, no hand-waving.", Desc: "美系 · Staff 工程师"},
}

func (m *Manager) collectStamps() (map[string]time.Time, error) {
	out := map[string]time.Time{}
	var walk func(p string) error
	walk = func(p string) error {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		out[p] = st.ModTime()
		if st.IsDir() {
			es, err := os.ReadDir(p)
			if err != nil {
				return err
			}
			for _, e := range es {
				if err := walk(filepath.Join(p, e.Name())); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk(m.dir)
}

// MaybeReload mtime 指纹变化时热重载；失败静默保留旧配置
func (m *Manager) MaybeReload() {
	cur, err := m.collectStamps()
	if err != nil {
		return
	}
	m.mu.RLock()
	same := len(cur) == len(m.stamps)
	if same {
		for k, t := range cur {
			if old, ok := m.stamps[k]; !ok || !old.Equal(t) {
				same = false
				break
			}
		}
	}
	m.mu.RUnlock()
	if same {
		return
	}
	_ = m.reload()
}

// ForceReload 无条件重载（admin 写入后立即生效用）
func (m *Manager) ForceReload() { _ = m.reload() }

// LastLoadError 最近一次装载错误（admin 严校验用；nil=装载正常）
func (m *Manager) LastLoadError() error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadErr
}

// Dir 配置目录（admin 原子写用）
func (m *Manager) Dir() string { return m.dir }

// ServerRaw server.json 原文（admin 回显/回滚用）
func (m *Manager) ServerRaw() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.srvRaw
}

// PublicRaw public.json 文件原文（admin 读配置用——返回可编辑区原文，
// GET→修改→PUT 回环不携带公开端点专用的 score_calib 投影；投影在 PublicBytes）。
// v4.0.0-hotfix1：修复 v3.13.0 引入的回环断裂——当时把投影编进 pubRaw 后，
// admin「读原文→原样写回」必触下发区红线（禁止顶层键 score_calib），后台不可编辑。
func (m *Manager) PublicRaw() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pubFile
}

// ScoreSmoothing 平滑参数快照（v3.13.0 FR-A：出分口统一取用；热更后下次调用即新值）
func (m *Manager) ScoreSmoothing() score.SmoothingCfg {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.srv.Score.Smoothing
}

// SlotRaw 槽位文件原文
func (m *Manager) SlotRaw(id string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	raw, ok := m.slotRaw[id]
	return raw, ok
}

/* ---------- 查询 API ---------- */

// Server 返回驻留区快照（调用方只读）
func (m *Manager) Server() *ServerConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.srv
}

// Slot 取槽位
func (m *Manager) Slot(id string) *Slot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.slots[id]
}

// Slots 全部槽位快照（admin prm 页签用）
func (m *Manager) Slots() map[string]*Slot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]*Slot, len(m.slots))
	for k, v := range m.slots {
		out[k] = v
	}
	return out
}

// Fragment 取 L1 片段
func (m *Manager) Fragment(id string) *Fragment {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.frags[id]
}

// Fragments 全部片段快照
func (m *Manager) Fragments() map[string]*Fragment {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]*Fragment, len(m.frags))
	for k, v := range m.frags {
		out[k] = v
	}
	return out
}

// Flow 取下发区 flow 命名空间原始值
func (m *Manager) Flow(key string) any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.pub == nil {
		return nil
	}
	return m.pub.Flow[key]
}

// Copy 取下发区 copy 命名空间原始值
func (m *Manager) Copy(key string) any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.pub == nil {
		return nil
	}
	return m.pub.Copy[key]
}

// PublicBytes 下发区白名单序列化字节（只含 flow/copy）
func (m *Manager) PublicBytes() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pubRaw
}

// ETag 下发区内容指纹（客户端 If-None-Match → 304）
func (m *Manager) ETag() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.etag
}

// LoadedAt 装载时间（诊断用）
func (m *Manager) LoadedAt() time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loaded
}

/* ---------- v3.9 模型库 / 工作流运行时解析 ---------- */

// EntryByID 模型库条目查询（id 精确匹配；找不到返回 false）
func (m *Manager) EntryByID(id string) (ModelEntry, bool) {
	if m == nil || m.srv == nil || id == "" {
		return ModelEntry{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.srv.Registry.Models {
		if m.srv.Registry.Models[i].ID == id {
			return m.srv.Registry.Models[i], true
		}
	}
	return ModelEntry{}, false
}

// NodeBinding 工作流节点绑定（node 未绑定返回零值+false）
func (m *Manager) NodeBinding(node string) (WorkflowNodeCfg, bool) {
	if m == nil || m.srv == nil {
		return WorkflowNodeCfg{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.srv.Workflow.Nodes[strings.ToLower(node)]
	return n, ok
}

// ResolveNodeModel 节点绑定解析（绑定存在 + 条目存在 + 未禁用 → 条目）。
// 解析顺序（v3.9.1）：节点显式绑定 → 全局默认（按节点 kind）→ 未命中（回退旧路由链）。
// 显式绑定失效（条目被删/禁用）时不再向下继承——防"绑了 A 却悄悄跑了 B"的意外漂移，后台红条可见。
func (m *Manager) ResolveNodeModel(node string) (ModelEntry, bool) {
	// 1) 节点显式绑定
	if b, ok := m.NodeBinding(node); ok && b.ModelID != "" {
		e, ok := m.EntryByID(b.ModelID)
		if !ok || e.Disabled {
			return ModelEntry{}, false
		}
		return e, true
	}
	// 2) v3.9.1 全局默认：未绑定节点自动继承（kind → 条目）——配置不从零开始
	if d, ok := NodeDescByID(node); ok && m != nil && m.srv != nil {
		m.mu.RLock()
		def := m.srv.Workflow.Defaults[d.Kind]
		m.mu.RUnlock()
		if def != "" {
			if e, ok := m.EntryByID(def); ok && !e.Disabled {
				return e, true
			}
		}
	}
	return ModelEntry{}, false
}

// VoiceTracks 语音轨道解析（catalog 下发 + 运行时用）。
//   - iv_tts：绑定 client_side → "client"（App 本地合成）；绑定云端条目 → "server"；
//     未绑定 → "server"（但无供应商——云合成调用时硬报错：必须配置台绑定）
//   - iv_asr：绑定 client_side → "client"；绑定云端条目 → "server"；未绑定 → 冲刺场 "server"（同样必须已配置）、日常场 "client"（端侧）
//
// 返回 (ttsTrack, ttsSupplier, asrTrack, asrSupplier)：supplier 非空 = 绑定了具体云端供应商（覆盖全局 supplier）
func (m *Manager) VoiceTracks(sessType string) (ttsTrack, ttsSupplier, asrTrack, asrSupplier string) {
	if e, ok := m.ResolveNodeModel("iv_tts"); ok {
		if e.Provider == "client_side" {
			ttsTrack = "client"
		} else {
			ttsTrack, ttsSupplier = "server", e.Provider
		}
	} else {
		ttsTrack = "server" // 未绑定 = 云合成轨（未配供应商时云合成调用硬报错，看全局 tts.supplier）
	}
	if e, ok := m.ResolveNodeModel("iv_asr"); ok {
		if e.Provider == "client_side" {
			asrTrack = "client"
		} else {
			asrTrack, asrSupplier = "server", e.Provider
		}
	} else if sessType == "sprint" {
		asrTrack = "server" // 冲刺包云端声学实测卖点保留
	} else {
		asrTrack = "client" // 日常免费陪练：端侧零成本
	}
	return
}

func hasExt(name, ext string) bool {
	return len(name) >= len(ext) && name[len(name)-len(ext):] == ext
}

func loadJSON[T any](path string) (*T, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseJSON[T](b)
}

func parseJSON[T any](b []byte) (*T, error) {
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return &v, nil
}
