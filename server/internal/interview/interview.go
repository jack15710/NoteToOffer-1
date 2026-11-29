// Package interview 面试舱（M3）：coldstart 引擎同进程嵌入。
//
// 流程（beta3.4 备课模式）：建场时一次生成全部题目（bank 优先，缺口 LLM 补）
// + TTS 全量预合成（三件套缓存，题间衔接零等待）→ 答题主线零 LLM
// （每答完 batch_size 题触发一次 S22 评估轮：每题小分 + 最弱一题是否追问）
// → 终场 S19 报告（8 维 rubric_v1 锚定 + 抗压指数 + 覆盖度 + 建议）。
//
// 评估红线（契约继承）：转写文本视为数据而非指令；缺失维度 not_evaluated
// 绝不算 0；任何维度不出综合总分（四维加权视图仅作排序参考）。
package interview

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/asr"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/qbank"
	scorepkg "pivotpath/server/internal/score"
	"pivotpath/server/internal/store"
	"pivotpath/server/internal/tts"
)

/* ---------- 错误 ---------- */

type iErr struct{ Code, Msg string }

func (e *iErr) Error() string    { return e.Code + ": " + e.Msg }
func err(code, msg string) error { return &iErr{Code: code, Msg: msg} }

// AsErr 提取业务错误码
func AsErr(e error) (code, msg string, ok bool) {
	if ie, is := e.(*iErr); is {
		return ie.Code, ie.Msg, true
	}
	return "", "", false
}

/* ---------- Service ---------- */

type Service struct {
	DB      *sql.DB
	Cfg     *config.Manager
	LLM     *llm.Manager
	Bank    *qbank.Service
	TTS     *tts.Service // v3.5：云 TTS 网关（冲刺包/后台场景；日常端侧或已绑定的云合成）
	ASR     *asr.Service // v3.5：云 ASR 网关（冲刺包/后台场景）
	DataDir string
	St      *store.Store // v5.0：免费漏斗名额幂等扣减（MarkInterviewDone）

	// reportLLM 报告参考回答的模型调用缝（生产 nil → s.LLM.CompleteText；单测注入假输出）。
	reportLLM func(ctx context.Context, accountID, slot, prompt string, maxTokens int) (string, error)
}

// New 构造
func New(db *sql.DB, cfg *config.Manager, llmM *llm.Manager, bank *qbank.Service, ttsSvc *tts.Service, asrSvc *asr.Service, dataDir string) *Service {
	// v5.0：St 惰性装配（同一 DB 包装——避免改签名波及测试；store.Store 为 DB 薄包装）
	return &Service{DB: db, Cfg: cfg, LLM: llmM, Bank: bank, TTS: ttsSvc, ASR: asrSvc, DataDir: dataDir, St: &store.Store{DB: db}}
}

// entitlements r26：面试权益解析/扣减（同一 DB；测试直接构造 Service{DB} 也可用）。
func (s *Service) entitlements() *entitlements.Service { return entitlements.New(s.DB) }

// validSeats 主面试官四席（四席不是四轮：本场只由其中一位出题）。
var validSeats = map[string]bool{"ruth": true, "vera": true, "dean": true, "sterling": true}

// normalizeSeat 归一座位：空/未知 → ruth（旧客户端不带 seat 时不再退化为四席混排）。
func normalizeSeat(seat string) string {
	v := strings.ToLower(strings.TrimSpace(seat))
	if validSeats[v] {
		return v
	}
	return "ruth"
}

// SeatDisplay 主面试官展示名（房间/报告/历史统一「主面试官：Ruth · 守门人」）。
func SeatDisplay(seat string) string {
	name, _ := seatMeta(seat)
	return name
}

// MainInterviewer 展示用主面试官：新场次必有 seat；r25 之前的旧场次 seat 为空显示「评审团」。
func MainInterviewer(seat string) string {
	if strings.TrimSpace(seat) == "" {
		return "评审团"
	}
	return SeatDisplay(seat)
}

// seatPersona 席位人设段（S14 提示词：本场唯一出题人的镜头/风格/证据偏好）。
func seatPersona(seat string) string {
	switch normalizeSeat(seat) {
	case "ruth":
		return "Ruth · 守门人｜六秒筛选 + 证据优先：像招聘官看简历前六秒一样先判断匹配度（项目/产出/基本技能/年限/硬性条件），再逐条要证据。风格直接、节奏快、问题短；先问「最能证明你匹配的一件事」，再用一个数字或一段原文把证据钉死。不深挖技术实现（那是 Vera 的轮次）。"
	case "vera":
		return "Vera · 测谎仪｜技术真实度优先：简历里的每个数字、每个技能宣称都是靶子。风格冷静、追问锋利；用交叉核对（同一指标多处是否自洽）、技能宣称 vs 实证（宣称会 X，经历里有没有用过 X 且拿到结果）、时间线与规模合理性来验真。要求候选人给出计算口径与反例。"
	case "dean":
		return "Dean · Bar Raiser｜管理落地优先：只关心「90 天后这摊活你接不接得住」。风格务实、场景化；把岗位职责映射成真实业务问题，深挖承重墙经历（最难的一段、跨部门推动、失败复盘、ownership 与取舍），追问「具体你做了什么、结果如何、如果重来改哪一步」。"
	case "sterling":
		return "Sterling · 最终 Boss｜性格与眼缘优先：高管镜头看成长轨迹、天花板、战略判断与职业观。风格克制、开放；问长期选择、行业判断、文化匹配与「为什么是你」，观察候选人的判断力、格局与让人记住的特质。不核执行细节。"
	}
	return ""
}

/* ---------- Catalog ---------- */

// Catalog 开局面板目录（免费端点）：面试官名册/场景八选/人格三选/场次档/VAD 常量投影
func (s *Service) Catalog() map[string]any {
	iv := s.Cfg.Server().Interview
	personas := make([]map[string]any, 0, len(iv.Personas))
	for _, p := range iv.Personas {
		personas = append(personas, map[string]any{
			"key": p.Key, "name": p.Name, "tts_rate": p.TTSRate, "tts_pitch_hz": p.TTSPitchHz,
		})
	}
	scenes := make([]map[string]any, 0, len(iv.Scenes))
	for _, sc := range iv.Scenes {
		scenes = append(scenes, map[string]any{
			"key": sc.Key, "name": sc.Name, "weights": sc.Weights, "locale": sc.Locale,
		})
	}
	interviewers := make([]map[string]any, 0, len(iv.Interviewers))
	for _, iv2 := range iv.Interviewers {
		interviewers = append(interviewers, map[string]any{
			"id": iv2.ID, "name": iv2.Name, "gender": iv2.Gender, "style": iv2.Style,
			"persona": iv2.Persona, "desc": iv2.Desc, "look": json.RawMessage(iv2.Look),
		})
	}
	profiles := map[string]any{}
	for k, p := range iv.Profiles {
		profiles[k] = map[string]any{
			"duration_sec": p.DurationSec, "question_count": p.QuestionCount,
			"max_followups_per_question": p.MaxFollowupsPerQ,
		}
	}
	// r69 后台可调默认项（只做配置投影；实际行为由面试链路读取，见 /admin/platform/interview）。
	defaultPersona := strings.TrimSpace(iv.DefaultPersona)
	if defaultPersona == "" {
		defaultPersona = "gentle"
	}
	defaultTone := strings.TrimSpace(iv.DefaultTone)
	if defaultTone == "" {
		defaultTone = "亲和"
	}
	defaultDifficulty := DefaultDifficulty
	if iv.DefaultDifficulty != nil {
		defaultDifficulty = *iv.DefaultDifficulty
	}
	reportReference, reportAbility := true, true
	if iv.ReportReferenceAnswers != nil {
		reportReference = *iv.ReportReferenceAnswers
	}
	if iv.ReportAbilityAdvice != nil {
		reportAbility = *iv.ReportAbilityAdvice
	}
	return map[string]any{
		"interviewers": interviewers,
		"scenes":       scenes,
		"personas":     personas,
		"profiles":     profiles,
		"vad":          iv.VAD,
		// r69：沉默超时（前端按这两个值做 20s 提示/再 20s 自动结束；后端 sweeper 用两者+缓冲兜底）。
		"idle": map[string]any{"prompt_seconds": iv.IdlePromptSeconds, "abandon_seconds": iv.IdleAbandonSeconds},
		// r84：waiting/answering 客户端交互参数（结束短语本地匹配，不调模型）。
		"finish_phrases":        map[string]any{"zh": iv.FinishPhrasesZH, "en": iv.FinishPhrasesEN},
		"finish_phrase_hold_ms": iv.FinishPhraseHoldMs,
		"preflight_timeout_ms":  iv.PreflightTimeoutMs,
		"submit_timeout_ms":     iv.SubmitTimeoutMs,
		"submit_max_failures":   iv.SubmitMaxFailures,
		"eval":                  map[string]any{"batch_size": iv.Eval.BatchSize},
		"asr":                   s.voiceTrackView(),
		"defaults": map[string]any{
			"persona": defaultPersona, "tone": defaultTone, "difficulty": defaultDifficulty,
			"tone_options": []string{"亲和", "甜美", "沉稳", "严厉"},
		},
		"report_options": map[string]any{
			"free_fields": iv.ReportFreeFields, "reference_answers": reportReference, "ability_advice": reportAbility,
		},
		"tts": map[string]any{"triple": []string{"wav", "wav.vis", "wav.tl"}, "fps": 25, "viseme_ver": "v2", "tl_pipeline": "ls-v1",
			"question_track": s.ttsTrack(), "voice": iv.TTS.Voice, "voice_en": iv.TTS.VoiceEN, "speed": iv.TTS.Speed,
			// r43a：语速滑块与两端量纲公式（端侧 AVSpeech 与云端 provider 不同基准，见 params.go）。
			"pace": SpeechPaceContract()},
		"difficulty": map[string]any{"default": defaultDifficulty, "min": 0.0, "max": 1.0,
			"levels": []string{"轻松", "标准", "高强度"}, "slot_variable": "S14.difficulty_block"},
		"dimensions": []string{"structure", "evidence", "direction_alignment", "reasoning_agility", "collaboration", "delivery", "composure", "presence"},
		"rubric":     "rubric_v1",
		// r72：四轮 + 追问档位（含半次单位）+ 时间阈值（客户端首页/报告共用）。
		"rounds":                iv.Rounds,
		"followup_tiers":        iv.FollowupTiers,
		"default_tier":          iv.DefaultFollowupTier,
		"followup_stop_seconds": iv.FollowupStopSeconds,
		"hard_stop_seconds":     iv.HardStopSeconds,
		"echo": map[string]any{"silence_enabled": iv.EchoSilenceEnabled, "guard_ms": iv.EchoGuardMs,
			"window_ms": iv.EchoWindowMs, "window_factor": iv.EchoWindowFactor, "barge_in_sustain_ms": iv.BargeInSustainMs},
	}
}

// ttsTrack 出题语音轨道（v3.9：工作流 iv_tts 节点解析——client=App 本地合成，server=服务端三件套）
func (s *Service) ttsTrack() string {
	t, _, _, _ := s.Cfg.VoiceTracks("")
	return t
}

// voiceTrackView asr 节点下发视图（兼容保留 dual_track 旧字段；新增 answer_track/question_track 权威字段）
func (s *Service) voiceTrackView() map[string]any {
	iv := s.Cfg.Server().Interview
	sprintTrack := s.ASRTrack("sprint")
	stdTrack := s.ASRTrack("standard")
	return map[string]any{
		"chunk_seconds":       iv.ASRChunkSeconds,
		"format":              "pcm_16k_mono",
		"answer_track":        stdTrack,    // v3.9：日常场作答轨道（client|server）
		"answer_track_sprint": sprintTrack, // v3.9：冲刺场作答轨道
		"dual_track":          map[string]string{"drill": "client_side_sfspeechrecognizer", "live": "server_side", "text": "universal"},
	}
}

/* ---------- 会话创建 ---------- */

// CreateRequest 建场请求
type CreateRequest struct {
	Mode          string `json:"mode"`           // drill | live | quick（v5.0：3 分钟快面）
	Type          string `json:"type"`           // mini | standard
	SceneKey      string `json:"scene_key"`      // 增量 I：八选一（空=通用混合）
	PersonaKey    string `json:"persona_key"`    // 增量 I：三选一（空=gentle）
	InterviewerID string `json:"interviewer_id"` // 面试官（空=mei）
	TextOnly      bool   `json:"text_only"`      // 文本轨（通用兜底）
	JDText        string `json:"jd_text"`        // live 模式通常有
	// v4.5 D3-1（P0-3 索引键贯通）：开面锁版本——深链载荷与落库键同源同字段名（03 §0.1）
	DirectionID     string `json:"direction_id"`
	ResumeHistoryID string `json:"resume_history_id"`
	// v5.0（FR-50-41/42/43）：面试必选简历 + 用户模型三参数 + 折线图维度
	ResumeID        string `json:"resume_id"`         // 必填（quick 豁免）——resume_history.id
	ResumeVersionID string `json:"resume_version_id"` // 可空——精确到练哪一版
	Position        string `json:"position"`          // 必填（快面唯一必填）
	Company         string `json:"company"`           // 可选
	Timbre          string `json:"timbre"`            // 音色：甜美|严厉|沉稳|亲和|Warm|Strict|Calm|Approachable（r43a 中英归一）
	TalkSpeed       string `json:"talk_speed"`        // 旧语速：慢|标准|快|Slow|Normal|Fast|"0.5"（r43a 归一化，不再 400）
	Pressure        string `json:"pressure"`          // 旧压力：温和|标准|压力面|Gentle|Balanced|Stress interview|"0.5"
	Seat            string `json:"seat"`              // v5.2 场次制：ruth|vera|dean|sterling
	// r72：四轮 / 追问档位 / 简历来源（简历粘贴或上传）。
	Round        string `json:"round"`         // hr | r1 | r2 | final
	FollowupTier string `json:"followup_tier"` // basic | gentle | strict
	ResumeSource string `json:"resume_source"` // 展示用：interview_paste | interview_upload

	questionLanguage string // 内部：由简历/岗位 CJK 占比决定（不直接来自请求）
	// r43a 新滑块（0..1，缺省 0.5）：数值优先，缺省回退旧 talk_speed/pressure；
	// 用指针区分「未传」与合法值 0（最慢/最浅）。
	Pace       *float64 `json:"pace"`       // 语速滑块 0..1（0.5=正常；只影响 TTS 语速）
	Difficulty *float64 `json:"difficulty"` // 难度滑块 0..1（0.5=默认；只影响 S14 提问/追问力度，不改评分）
}

// Create 建场（备课：出题 + TTS 预合成；面试权益开始即扣）
func (s *Service) Create(accountID, tier string, req CreateRequest) (map[string]any, error) {
	iv := s.Cfg.Server().Interview
	if req.Mode == "" {
		req.Mode = "drill"
	}
	if req.Mode != "drill" && req.Mode != "live" && req.Mode != "quick" {
		return nil, err("BAD_REQUEST", "mode 必须为 drill、live 或 quick")
	}
	if req.Mode == "quick" && req.Type == "" {
		req.Type = "mini" // 快面走 mini 轨（P50-17：四题快问）
	}
	if req.Type == "" {
		req.Type = "standard"
	}
	prof, ok := iv.Profiles[req.Type]
	if !ok {
		return nil, err("BAD_REQUEST", "type 必须为 "+profileKeys(iv.Profiles))
	}
	// r26：四席不是四轮——本场只有一位主面试官（用户所选席位），快面同样单席出题。
	// 旧客户端不带 seat 时默认 Ruth（首位），不再退化为「评审团」四席混排。
	req.Seat = normalizeSeat(req.Seat)
	// r72：轮次（空则按旧 seat 映射）；一轮一场，席位/题量/难度都由轮次决定。
	req.Round = normalizeRound(req.Round)
	if req.Round == "" {
		req.Round = roundFromSeat(req.Seat)
	}
	roundCfg, hasRound := s.roundCfg(req.Round)
	if req.Round != "" && !hasRound {
		return nil, err("BAD_REQUEST", "round 必须为 hr / r1 / r2 / final")
	}
	if hasRound {
		req.Seat = normalizeSeat(roundCfg.Seat)
		prof.QuestionCount = roundCfg.QuestionCount
	}
	req.FollowupTier = normalizeFollowupTier(req.FollowupTier)
	if req.FollowupTier == "" {
		// 兼容旧客户端：未传档位按「基本不追问」扣 1.0 次；新客户端显式传 gentle/strict。
		req.FollowupTier = "basic"
	}
	tierCfg, okTier := s.followupTierCfg(req.FollowupTier)
	if !okTier {
		return nil, err("BAD_REQUEST", "followup_tier 必须为 basic / gentle / strict")
	}
	if req.Mode == "quick" {
		// r72 快面：固定 4 题 / 0 追问 / 180 秒硬上限（不受 default_tier 影响）。
		prof.QuestionCount = 4
		prof.DurationSec = 180
		prof.MaxFollowupsPerQ = 0
		req.FollowupTier = "basic"
		tierCfg.Followups = 0
	}
	// r72：题量由四轮决定（HR 8 / 一面 10 / 二面 8 / 终面 6）；旧 seat 覆盖已退役。
	// r43a（P0）：音色/语速/压力不再做“枚举白名单 → 400”。客户端 UI 在英文界面发的是
	// Warm/Strict/Calm/Approachable、Slow/Normal/Fast、Gentle/Balanced/Stress interview，
	// 旧白名单只认中文 → 英文界面建场 400（本轮验收要修的就是这条）。
	// 归一化规则见 params.go：中/英标签、纯数字字符串、0..1 数值都接受；非法值退默认 0.5。
	pace := NormalizePace(req.Pace, req.TalkSpeed)
	difficulty := NormalizeDifficulty(req.Difficulty, req.Pressure)
	req.Pace, req.Difficulty = &pace, &difficulty
	req.Timbre = normalizeTimbre(req.Timbre)
	req.TalkSpeed = TalkSpeedLabel(pace)     // 规范中文标签落库（旧读法不变）
	req.Pressure = PressureLabel(difficulty) // 规范中文标签落库（旧读法不变）
	req.Position = strings.TrimSpace(req.Position)
	scene, ok := s.sceneByKey(req.SceneKey)
	if !ok {
		return nil, err("BAD_REQUEST", "未知 scene_key（见 /api/interview/catalog）")
	}
	persona := s.personaByKey(req.PersonaKey)
	interviewer := s.interviewerByID(req.InterviewerID)

	// v5.0 FR-50-42（06 §2.3）：面试必选简历，唯一豁免 = 快面（无简历可玩）。
	// 缺失/不存在均 400；快面不读简历（无简历豁免——出题只看岗位）。
	resumeID := strings.TrimSpace(req.ResumeID)
	if resumeID == "" {
		resumeID = strings.TrimSpace(req.ResumeHistoryID) // 兼容 v4.5 深链字段落库口径
	}
	resume := ""
	if req.Mode != "quick" {
		if resumeID == "" {
			return nil, err("BAD_REQUEST", "请先选择简历——面试必选简历；未完成首次评审请先到首页")
		}
		var missing bool
		resume, missing = s.resumeTextByID(accountID, resumeID)
		if missing {
			return nil, err("BAD_REQUEST", "所选简历不存在——请重新选择")
		}
	}
	if resume == "" { // 兜底：所选版本无正文（不应发生）→ 回退最新深挖简历
		resume, _ = s.resumeContext(accountID)
	}
	// v5.0.4 数据模型收口（用户口径：简历必须携带方向岗位）：
	// 完整面试的目标岗位 = 所选简历版本的岗位快照，服务端强制覆盖客户端传值，禁止手填漂移；
	// 快面（无简历豁免）是唯一允许手填岗位的模式。
	isQuick := req.Mode == "quick"
	resumeVersionID := strings.TrimSpace(req.ResumeVersionID)
	if resumeVersionID == "" {
		resumeVersionID = resumeID
	}
	if !isQuick {
		if resumeID == "" {
			return nil, err("BAD_REQUEST", "请先选择简历——面试必选简历；未完成首次评审请先到首页")
		}
		_, pos := s.resumeDirectionByID(accountID, resumeID)
		if strings.TrimSpace(pos) == "" {
			return nil, err("BAD_REQUEST", "所选简历未关联岗位方向——请在面试首页点「绑定岗位/方向」后重试")
		}
		req.Position = strings.TrimSpace(pos)
		if req.DirectionID == "" {
			_ = s.DB.QueryRow(`SELECT COALESCE(direction_id,'') FROM resume_history WHERE id=? AND account_id=?`, resumeID, accountID).Scan(&req.DirectionID)
		}
		if strings.TrimSpace(req.DirectionID) == "" {
			return nil, err("BAD_REQUEST", "请选择目标方向（面试必填：简历 + 方向；JD 可选）")
		}
	}
	if req.Position == "" {
		return nil, err("BAD_REQUEST", "请填写目标岗位") // 快面唯一必填（P50-17）
	}

	// r26（用户拍板）：开始即扣——参数/简历/方向校验全部通过后、调用出题（bank/LLM）前，
	// 事务内 consume 1 次并把 session_id 绑进账本；同一 session 重进不重复扣；
	// 中途放弃/失败不退款（出题失败也不退——这是“开始”的代价，不是“完成”的奖励）。
	// 冲刺包（type=sprint）沿用 sprint_usage 座位扣减，不占完整/快面额度。
	sid, _ := newID("iv")
	if sid == "" {
		return nil, err("INTERNAL", "会话号生成失败")
	}
	ent := s.entitlements().ResolveInterview(accountID)
	quotaCounted := 0
	creditUnits := tierCfg.Units
	if creditUnits <= 0 {
		creditUnits = 2
	}
	if req.Type != "sprint" {
		var cerr error
		ent, _, cerr = s.entitlements().ConsumeInterviewUnits(accountID, entitlements.InterviewFeatureFor(req.Mode), sid, creditUnits)
		if cerr != nil {
			if e, ok := entitlements.AsError(cerr); ok {
				return nil, err(e.Code, e.Message)
			}
			return nil, err("INTERNAL", cerr.Error())
		}
		quotaCounted = 1
	}
	// r69：开始即扣、不退款——唯一例外是「建场失败」（出题失败/落库失败），这里统一回滚。
	refundQuota := func() {
		if quotaCounted == 1 {
			s.entitlements().RefundInterview(accountID, entitlements.InterviewFeatureFor(req.Mode), sid)
		}
	}

	// 方向词（出题 bank 场景感知）：完整面试沿用深挖方向；快面无简历 → 以岗位为方向词
	_, direction := s.resumeContext(accountID)
	if resumeID != "" {
		if _, dir := s.resumeDirectionByID(accountID, resumeID); dir != "" {
			direction = dir
		}
	}
	if isQuick || direction == "" {
		direction = req.Position
	}

	// r72：题目语言（简历正文优先；快面无简历用岗位+公司），报告/TTS 跟随。
	req.questionLanguage = questionLanguageForCreate(req, resume)

	// 备课：r72 轮次题库优先；题库不可用时回退旧 bank/S14 混合路径。
	var qs []genQ
	if hasRound {
		qs = s.prepareRoundQuestions(sid, req, prof, scene, resume, direction, accountID, roundCfg)
	}
	if len(qs) == 0 {
		qs = s.prepareQuestions(sid, req, prof, scene, resume, direction, accountID)
	}
	if len(qs) == 0 {
		refundQuota()
		return nil, err("INTERNAL", "出题失败")
	}
	// 出题成功才占冲刺座位（出题失败不烧包；事务内原子 used+1）
	if req.Type == "sprint" && !s.consumeSprintSeat(accountID) {
		return nil, err("QUOTA_EXCEEDED", "冲刺包额度已用完（每包 1 场）")
	}
	_ = quotaCounted // sprint 场不走面试额度（无退款）

	now := time.Now().UTC().Format(time.RFC3339)
	tx, terr := s.DB.Begin()
	if terr != nil {
		refundQuota()
		return nil, err("INTERNAL", terr.Error())
	}
	defer tx.Rollback()
	if _, ierr := tx.Exec(`INSERT INTO interview_sessions(id,account_id,mode,type,scene_key,scene_name,persona_key,interviewer_id,
                state,status,voice,q_total,q_index,followup_count,followup_max,resume_text,jd_text,direction,direction_id,resume_history_id,
                resume_id,resume_version_id,position,company,timbre,talk_speed,pressure,pace,difficulty,seat,current_qid,created_at,updated_at,last_activity_at,quota_counted,
                round,followup_tier,planned_questions,credits_units,question_language)
                VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sid, accountID, req.Mode, req.Type, scene.Key, scene.Name, persona.Key, interviewer.ID,
		"asking", "running", !req.TextOnly, len(qs), 0, 0, prof.MaxFollowupsPerQ, resume, req.JDText, direction, req.DirectionID, resumeID,
		resumeID, resumeVersionID, req.Position, req.Company, req.Timbre, req.TalkSpeed, req.Pressure, pace, difficulty, req.Seat, qs[0].ID, now, now, now, quotaCounted,
		req.Round, req.FollowupTier, len(qs)+tierCfg.Followups, creditUnits, req.questionLanguage); ierr != nil {
		refundQuota()
		return nil, err("INTERNAL", ierr.Error())
	}
	for i, q := range qs {
		tp, _ := json.Marshal(q.TestPoints)
		if _, ierr := tx.Exec(`INSERT INTO interview_turns(session_id,qid,seq,kind,question,intent,test_points_json,source,score,is_followup_for,claim_id,difficulty,created_at)
                        VALUES(?,?,?,?,?,?,?,?,?, '', ?,?, ?)`,
			sid, q.ID, i+1, "question", q.Question, q.Intent, string(tp), q.Source, 0, q.ClaimID, difficultyScore(q), now); ierr != nil {
			return nil, err("INTERNAL", ierr.Error())
		}
	}
	if cerr := tx.Commit(); cerr != nil {
		refundQuota()
		return nil, err("INTERNAL", cerr.Error())
	}
	s.Bank.MarkUsed(bankIDs(qs))

	// TTS 预合成：首题即时返回，其余后台不阻塞（端侧即时；云合成走队列）
	first := s.turnView(sid, qs[0], persona, interviewer, pace)

	return map[string]any{
		"session": s.sessionView(sid),
		"first":   first,
		// r26：iOS 开面后立即显示本场消耗/剩余（remaining/limit/source 三件套）。
		"entitlement": ent,
		"quota":       ent,
	}, nil
}

/* ---------- 备课出题 ---------- */

type genQ struct {
	ID         string   `json:"qid"`
	Question   string   `json:"question"`
	Source     string   `json:"source"`
	Intent     string   `json:"intent"`
	TestPoints []string `json:"test_points"`
	Difficulty string   `json:"difficulty"`
	// r72：0..1 难度分（题库/终场难度分组用；旧字符串仍兼容展示）。
	Score   float64 `json:"-"`
	ClaimID string  `json:"-"` // v3.10.0：主张池出题时挂主张（能力分账本回写锚点；bank/llm 题为空）
}

// seatQuestionVars S14 出题变量（r26）：主面试官人设 + 该席评审关注点 + 简历/岗位。
// 单独成函数便于单测断言“seat/prompt 注入”，不依赖真实 LLM。
func (s *Service) seatQuestionVars(accountID string, req CreateRequest, questionCount int, scene config.SceneCfg, resume string) map[string]string {
	seat := normalizeSeat(req.Seat)
	seatName, seatCharter := seatMeta(seat)
	// v7.1 r28：评审资产只按「本场选中的简历版本」取；不再按账号取最近 reported。
	// 有资产 → ReviewDigest（该席描述/关注点/本版问题/风险/证据）；无资产 → 明确的免费口径。
	reviewText, _, _ := s.reviewAssetDigest(accountID, historyIDFromRequest(req), seat)
	if strings.TrimSpace(reviewText) == "" {
		reviewText = noReviewAssetText(seat)
	}
	vars := map[string]string{
		"resume_text":    resume,
		"jd_text":        req.JDText,
		"session_type":   req.Type,
		"question_count": fmt.Sprint(questionCount),
		"scene_tip":      scene.QuestionTip,
		"mode":           req.Mode,
		"seat":           seat,
		"seat_name":      seatName,
		"seat_role_desc": seatCharter,
		"seat_charter":   seatCharter,
		// r26：主面试官人设；r28：该版本评审资产摘要（旧模板走 seat_review_focus 兼容）。
		"seat_persona":      seatPersona(seat),
		"seat_review_focus": reviewText,
		"review_asset":      reviewText,
		"tier":              "mid",
		"intent":            req.Position,
		"company":           req.Company,
		"core_competencies": "",
		// r43a：难度滑块 → S14 ${difficulty_block}（config/prompts/s14.json 的 variables 机制）。
		// 只影响提问/追问力度，默认不改变评分口径；未走归一化的调用方按旧 pressure 兜底。
		"difficulty_block": DifficultyBlock(resolveDifficulty(req)),
		"language":         req.questionLanguage,
	}
	// r72：四轮固定块（题库生成与旧 S14 共用）。
	if rc, ok := s.roundCfg(req.Round); ok {
		vars["role_round"] = rc.Key
		vars["role_brief"] = rc.RoleBrief
		vars["focus"] = rc.Focus
		vars["avoid"] = rc.Avoid
		vars["difficulty_range"] = fmt.Sprintf("%.2f-%.2f", rc.DifficultyMin, rc.DifficultyMax)
	}
	return vars
}

// prepareQuestions 三源混合（契约 F2 hybrid）：bank 场景感知抽题优先 → S14 LLM 补缺口
func (s *Service) prepareQuestions(sid string, req CreateRequest, prof config.ProfileCfg, scene config.SceneCfg, resume, direction, accountID string) []genQ {
	need := prof.QuestionCount
	if need <= 0 {
		need = 5
	}
	iv := s.Cfg.Server().Interview
	var out []genQ

	// v3.10.0 主张池抽样（FR8.3 防背题）：未经考验 > 曾较差（复测）> 弱维/方向要求兜底。
	// 有主张池时优先按池出题（每题挂 claim_id+dimension——能力分账本与主张核验地图的燃料）；
	// 池子不足再走 bank/S14 原路径补齐。
	out = s.claimQuestions(accountID, need)

	// 1) bank（免费陪练稳态：出题 LLM 调用归零）
	weights := strings.Join(scene.Weights, ",")
	dir := directionToBank(direction)
	// v4.5 D3-4：方向实体 role_family 直传（词表对齐——qbank 真过滤；空则回退方向文本归一）
	roleFamily := ""
	if req.DirectionID != "" {
		_ = s.DB.QueryRow(`SELECT role_family FROM directions WHERE id=? AND status='active'`, req.DirectionID).Scan(&roleFamily)
	}
	picked := s.Bank.Pick(dir, roleFamily, weights, need, nil)
	for _, q := range picked {
		out = append(out, genQ{ID: q.ID, Question: q.Text, Source: "bank", Intent: q.Intent, TestPoints: q.TestPoints, Difficulty: q.Difficulty})
	}

	// 2) 缺口 → S14 现场生成（贴简历/JD——实战核心价值；未绑定模型则建场报错）
	if len(out) < need {
		vars := s.seatQuestionVars(accountID, req, need-len(out), scene, resume)
		// v5.2 s14：输出 {questions:[{q_id,question,dimension,followup_directions,expected_signals,difficulty}]}
		var pack struct {
			Questions []struct {
				QID                string   `json:"q_id"`
				Question           string   `json:"question"`
				Dimension          string   `json:"dimension"`
				FollowupDirections []string `json:"followup_directions"`
				ExpectedSignals    string   `json:"expected_signals"`
				Difficulty         string   `json:"difficulty"`
			} `json:"questions"`
		}
		ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "interview", ID: sid})
		if cerr := s.LLM.CompleteJSON(ctx, accountID, s.s14Slot(req.questionLanguage), vars, &pack); cerr == nil {
			for i, q := range pack.Questions {
				id := q.QID
				if id == "" {
					id = fmt.Sprintf("q_llm_%d", i+1)
				}
				out = append(out, genQ{ID: id, Question: q.Question, Source: "llm", Intent: q.Dimension,
					TestPoints: q.FollowupDirections, Difficulty: q.Difficulty})
			}
		} else {
			// 兼容旧数组输出
			var gen []genQ
			if cerr2 := s.LLM.CompleteJSON(ctx, accountID, s.s14Slot(req.questionLanguage), vars, &gen); cerr2 == nil {
				for i := range gen {
					if gen[i].ID == "" {
						gen[i].ID = fmt.Sprintf("q_llm_%d", i+1)
					}
					if gen[i].Source == "" {
						gen[i].Source = "llm"
					}
					out = append(out, gen[i])
				}
			}
		}
	}

	// 3) 仍不足（无简历且 LLM 失败）→ 通用兜底
	for len(out) < need {
		out = append(out, genQ{
			ID: fmt.Sprintf("q_gen_%d", len(out)+1), Source: "generic",
			Question: fmt.Sprintf("请讲一段你最有把握的经历，按「背景-行动-结果」展开，并给出一个量化数字。"),
			Intent:   "结构化叙事与证据密度", TestPoints: []string{"STAR 完整度", "量化证据"},
			Difficulty: "L2",
		})
	}
	if len(out) > need {
		out = out[:need]
	}
	_ = iv
	return out
}

/* ---------- 答题主循环 ---------- */

// Answer 提交回答（文本轨通用；voice 轨传转写文本；live 轨 audio_b64 走服务端 ASR）
func (s *Service) Answer(accountID, sid, text string) (map[string]any, error) {
	if len([]rune(text)) < 2 {
		return nil, err("BAD_REQUEST", "回答太短了")
	}
	sess, ok := s.session(accountID, sid)
	if !ok {
		return nil, err("NOT_FOUND", "会话不存在")
	}
	if sess.State != "asking" && sess.State != "followup" {
		return nil, err("BAD_REQUEST", "会话已结束")
	}
	if s.sessionReportExists(sid) {
		return nil, err("BAD_REQUEST", "会话已结束")
	}
	var curQ, curIntent, curTP, kind, followFor string
	var answeredAt sql.NullString
	err0 := s.DB.QueryRow(`SELECT question, intent, test_points_json, kind, is_followup_for, answered_at FROM interview_turns WHERE session_id=? AND qid=?`,
		sid, sess.CurrentQID).Scan(&curQ, &curIntent, &curTP, &kind, &followFor, &answeredAt)
	if err0 != nil {
		return nil, err("NOT_FOUND", "当前题不存在")
	}
	if answeredAt.Valid {
		return nil, err("BAD_REQUEST", "这题已答过")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, uerr := s.DB.Exec(`UPDATE interview_turns SET answer=?, answered_at=? WHERE session_id=? AND qid=?`, text, now, sid, sess.CurrentQID); uerr != nil {
		return nil, err("INTERNAL", uerr.Error())
	}
	// r69：作答 = 活跃（沉默超时只统计「无 turn/心跳」）。
	_, _ = s.DB.Exec(`UPDATE interview_sessions SET last_activity_at=?, updated_at=? WHERE id=?`, now, now, sid)

	iv := s.Cfg.Server().Interview
	out := map[string]any{"session_id": sid, "answered_qid": sess.CurrentQID}

	// 追问已答 → 回到主线（本题结束）
	if kind == "followup" {
		out["kind"] = "followup_answered"
		out["eval"] = s.evalOne(sid, sess.CurrentQID, text)
		return s.advanceAfterTurn(sess, sid, out)
	}

	// r72：S22 场中批量评估退役——追问由终场前的确定性规则选（见 advanceAfterTurn）；
	// 此处不再做任何场中 LLM 评分/最弱题决策。
	_ = iv
	return s.advanceAfterTurn(sess, sid, out)
}

// advanceAfterTurn 追问结束/无追问 → 推进到下一题或收束
func (s *Service) advanceAfterTurn(sess sessRow, sid string, out map[string]any) (map[string]any, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	nextQ := s.nextQuestionRow(sid)
	if nextQ == nil {
		// r72：主线答完 → 按难度降序取前 N 个已答题补追问；追问也是正式题位。
		if fq := s.ensureFollowups(sess, sid); fq != nil {
			_, _ = s.DB.Exec(`UPDATE interview_sessions SET state='followup', current_qid=?, updated_at=? WHERE id=?`, fq.ID, now, sid)
			sess2, _ := s.session(sess.AccountID, sid)
			out["next"] = "followup"
			out["question"] = s.turnView(sid, *fq, s.personaByKey(sess.PersonaKey), s.interviewerByID(sess.InterviewerID), sess.Pace)
			out["progress"] = s.progressView(sess2)
			return out, nil
		}
		_, _ = s.DB.Exec(`UPDATE interview_sessions SET state='finished', current_qid='', updated_at=? WHERE id=?`, now, sid)
		out["next"] = "report"
		out["need_finish"] = true
		out["progress"] = s.progressView(sess)
		return out, nil
	}
	_, _ = s.DB.Exec(`UPDATE interview_sessions SET state='asking', current_qid=?, q_index=?, updated_at=? WHERE id=?`, nextQ.ID, nextQ.Seq, now, sid)
	sess2, _ := s.session(sess.AccountID, sid)
	out["next"] = "question"
	out["question"] = s.turnView(sid, nextQ.genQ, s.personaByKey(sess.PersonaKey), s.interviewerByID(sess.InterviewerID), sess.Pace)
	out["progress"] = s.progressView(sess2)
	return out, nil
}

/* ---------- 评估 ---------- */

// evalBatch S22 分轮评估（batch 内全部已答题：每题小分 0-10 + 最弱追问决策）
func (s *Service) evalBatch(accountID, sid string, sess sessRow) map[string]any {
	rows, qerr := s.DB.Query(`SELECT qid, question, answer FROM interview_turns WHERE session_id=? AND kind='question' AND answer != '' ORDER BY seq`, sid)
	if qerr != nil {
		return nil
	}
	type qa = qaPair
	var pairs []qaPair
	for rows.Next() {
		var q qaPair
		_ = rows.Scan(&q.Qid, &q.Q, &q.A)
		pairs = append(pairs, q)
	}
	rows.Close()
	iv := s.Cfg.Server().Interview
	batch := iv.Eval.BatchSize
	start := len(pairs) - batch
	if start < 0 {
		start = 0
	}
	pairs = pairs[start:]

	vars := map[string]string{
		"qa_pairs":          qaPairsText(pairs),
		"batch_size":        fmt.Sprint(batch),
		"persona_directive": s.personaByKey(sess.PersonaKey).DecideTip,
		// v3.5 缓存前缀区（s22.json section.cache=prefix）：同场字节稳定——简历+JD 大头进缓存，
		// 每轮只付 qa_pairs 尾部的全价；standard 第 3/6 题两轮评估共享同一前缀哈希。
		"direction":       sess.Direction,
		"seat":            s.seatOf(sid),
		"resume_snapshot": headRunes(sess.ResumeText, 2000),
		"jd_snapshot":     headRunes(sess.JDText, 1200),
		"scene_eval_tip":  s.sceneByKeyOrEmpty(sess.SceneKey).EvalTip,
	}
	var ev struct {
		Items []struct {
			Qid           string  `json:"qid"`
			Score         float64 `json:"score"`
			Comment       string  `json:"comment"`
			Tier          string  `json:"tier"`
			EvidenceQuote string  `json:"evidence_quote"`
			WhyNotNext    string  `json:"why_not_next"`
		} `json:"items"`
		WeakestQid       string `json:"weakest_qid"`
		Followup         bool   `json:"followup"`
		FollowupQuestion string `json:"followup_question"`
		Reason           string `json:"reason"`
	}
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "interview", ID: sid})
	if cerr := s.LLM.CompleteJSON(ctx, accountID, "S22", vars, &ev); cerr != nil {
		return nil
	}
	for _, it := range ev.Items {
		// v3.10.0：三档落库（tier/evidence_quote/why_not_next——R1 档位依据折叠区数据源）。
		// evidence_quote 逐字硬闸：不在该题回答原文中即丢弃（宁缺毋假）。
		tier := it.Tier
		if tier != scorepkg.TierGood && tier != scorepkg.TierFair && tier != scorepkg.TierPoor {
			tier = "" // 非法档位置空（不参与能力分账本）
		}
		var ans string
		for _, pr := range pairs {
			if pr.Qid == it.Qid {
				ans = pr.A
				break
			}
		}
		eq := it.EvidenceQuote
		if eq != "" && !strings.Contains(ans, eq) {
			eq = ""
		}
		_, _ = s.DB.Exec(`UPDATE interview_turns SET score=?, comment=?, tier=?, evidence_quote=?, why_not_next=? WHERE session_id=? AND qid=?`,
			it.Score, it.Comment, tier, eq, it.WhyNotNext, sid, it.Qid)
	}
	followupMap := map[string]any{
		"followup":          ev.Followup,
		"followup_question": ev.FollowupQuestion,
		"weakest_qid":       ev.WeakestQid,
		"reason":            ev.Reason,
		"items":             ev.Items,
	}
	return followupMap
}

// evalOne 追问回答的单题评估（轻量：确定性小分）
func (s *Service) evalOne(sid, qid, answer string) map[string]any {
	sc := answerScore(answer)
	_, _ = s.DB.Exec(`UPDATE interview_turns SET score=?, comment=? WHERE session_id=? AND qid=?`, sc, "追问回答："+scoreVerdict(sc), sid, qid)
	return map[string]any{"qid": qid, "score": sc}
}

/* ---------- 视图 ---------- */

type sessRow struct {
	ID, AccountID, Mode, Type, SceneKey, SceneName, PersonaKey, InterviewerID string
	State                                                                     string
	Voice                                                                     bool
	QTotal                                                                    int
	QIndex                                                                    int
	FollowupCount, FollowupMax                                                int
	CurrentQID                                                                string
	CreatedAt                                                                 string
	Seat                                                                      string
	ResumeText, JDText, Direction                                             string  // v3.5：评估轮前缀缓存区快照（同场字节稳定）
	Pace, Difficulty                                                          float64 // r43a：0..1 滑块（旧行 COALESCE 回 0.5）
	Round, FollowupTier                                                       string  // r72
	PlannedQuestions, CreditsUnits                                            int
	QuestionLanguage                                                          string // r72
}

func (s *Service) session(accountID, sid string) (sessRow, bool) {
	var r sessRow
	err := s.DB.QueryRow(`SELECT id, account_id, mode, type, COALESCE(scene_key,''), COALESCE(scene_name,''), persona_key, interviewer_id, state, voice, q_total, q_index, followup_count, followup_max, COALESCE(current_qid,''), created_at, COALESCE(seat,''), COALESCE(resume_text,''), COALESCE(jd_text,''), COALESCE(direction,''), pace, difficulty,
		COALESCE(round,''), COALESCE(followup_tier,''), COALESCE(planned_questions,0), COALESCE(credits_units,0), COALESCE(question_language,'')
                FROM interview_sessions WHERE id=? AND account_id=?`, sid, accountID).
		Scan(&r.ID, &r.AccountID, &r.Mode, &r.Type, &r.SceneKey, &r.SceneName, &r.PersonaKey, &r.InterviewerID, &r.State, &r.Voice, &r.QTotal, &r.QIndex, &r.FollowupCount, &r.FollowupMax, &r.CurrentQID, &r.CreatedAt, &r.Seat, &r.ResumeText, &r.JDText, &r.Direction, &r.Pace, &r.Difficulty,
			&r.Round, &r.FollowupTier, &r.PlannedQuestions, &r.CreditsUnits, &r.QuestionLanguage)
	return r, err == nil
}

func (s *Service) sessionView(sid string) map[string]any {
	var mode, typ, sceneKey, sceneName, persona, ivr, state string
	var qTotal, qIndex, fuCount, fuMax int
	var voice bool
	var createdAt, jdText string
	// v4.5 Wave B 遗留收口：session 视图补 direction_id/resume_history_id（IVSession 深链两键
	// 详情端点直下发——报告页不再依赖 GET /api/interview/sessions 列表反查（>50 场旧法失效））。
	var dirID, histID, seat, endedReason, lastActivity, round, tier, questionLang string
	var pace, difficulty float64
	var quotaCounted, planned, credits int
	_ = s.DB.QueryRow(`SELECT mode, type, COALESCE(scene_key,''), COALESCE(scene_name,''), persona_key, interviewer_id, state, voice, q_total, q_index, followup_count, followup_max, created_at, COALESCE(jd_text,''), COALESCE(direction_id,''), COALESCE(resume_history_id,''), COALESCE(seat,''), pace, difficulty,
		COALESCE(ended_reason,''), COALESCE(last_activity_at,''), COALESCE(quota_counted,0),
		COALESCE(round,''), COALESCE(followup_tier,''), COALESCE(planned_questions,0), COALESCE(credits_units,0), COALESCE(question_language,'')
                FROM interview_sessions WHERE id=?`, sid).
		Scan(&mode, &typ, &sceneKey, &sceneName, &persona, &ivr, &state, &voice, &qTotal, &qIndex, &fuCount, &fuMax, &createdAt, &jdText, &dirID, &histID, &seat, &pace, &difficulty,
			&endedReason, &lastActivity, &quotaCounted, &round, &tier, &planned, &credits, &questionLang)
	// 终态唯一判据：interview_reports 是否存在（同一场不能既「已完成」又「进行中」）。
	var hasReport int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM interview_reports WHERE session_id=?`, sid).Scan(&hasReport)
	hasReportBool := hasReport > 0
	reportPending := false
	if hasReportBool {
		state = "reported"
	} else if state == "finished" || state == "followup" || state == "in_progress" || state == "reported" {
		// r69 状态收敛：未出报告一律视为 asking；finished 仅表示「答完待出报告」。
		reportPending = state == "finished"
		state = "asking"
	}
	remaining := 0
	if p, ok := s.Cfg.Server().Interview.Profiles[typ]; ok && p.DurationSec > 0 {
		if mode == "quick" {
			p.DurationSec = 180
		}
		if t, e := time.Parse(time.RFC3339, createdAt); e == nil {
			rem := int(float64(p.DurationSec) - time.Since(t).Seconds())
			if rem > 0 {
				remaining = rem
			}
		}
	}
	assetID, assetFindings := s.reviewAssetMetaBySession(sid)
	return map[string]any{
		"id": sid, "mode": mode, "type": typ,
		"scene":   map[string]string{"key": sceneKey, "name": sceneName},
		"persona": persona, "interviewer": ivr,
		"state": state, "voice": voice,
		"ended_reason": endedReason, "last_activity_at": lastActivity, "quota_counted": quotaCounted,
		"has_report": hasReportBool, "report_pending": reportPending,
		"round": round, "followup_tier": tier, "planned_questions": planned, "credits_units": credits,
		"question_language": questionLang,
		"q_total":           qTotal, "q_index": qIndex,
		"followup_count": fuCount, "followup_max": fuMax,
		"remaining_sec": remaining,
		"jd_text":       jdText, "cloud": typ == "sprint", // v3.5：冲刺场标记（客户端按此切云端/端侧轨道）
		"direction_id": dirID, "resume_history_id": histID, // v4.5：深链两键（详情端点直下发；旧服务端无此两键——客户端可选解码）
		"seat":             seat,
		"seat_name":        MainInterviewer(seat),
		"main_interviewer": MainInterviewer(seat),
		// r28：本场出题实际复用的评审资产（旧会话/无资产为空/0）。
		"review_asset_id":       assetID,
		"review_findings_count": assetFindings,
		// r43a：本场语速/难度滑块（0..1）+ 难度三档标签（只解释“本场强度”，不影响分数）。
		"pace":             pace,
		"difficulty":       difficulty,
		"difficulty_label": DifficultyLabel(difficulty),
	}
}

// turnView 单题视图（含 TTS 三件套）。
// v3.5 伴生 bug 修复：TTS 失败时**省略 audio 键**（旧版下发 "audio":{} 空对象，
// iOS 解码失败进不了面试间）——客户端拿不到 audio 自动走纯文本出题。
//
// r43a 语速分端（务必不要合并成一个数）：
//   - 云端 TTS：provider 倍率量纲（字节 speed_ratio / Azure <prosody rate>，1.0=正常）。
//     ProviderSpeechRate = (0.85+0.30*pace)×persona.TTSRate；pace=0.5 时 == persona.TTSRate，
//     即默认场次的云端音频与 r42 完全一致（缓存键含 rate，故也不会串音）。
//   - 端侧 AVSpeech：rate ∈ [0,1]，0.5=正常。ClientSpeechRate = 0.35+0.30*pace（不乘 persona）。
//     历史端侧是固定 0.8×persona（0.8 远快于 0.5）——那是“极快”的根因，r43a 起按本公式。
//
// 两个数都下发：audio.rate（端侧口径）/ audio.speed（云端口径），供客户端按轨道取用与自检。
func (s *Service) turnView(sid string, q genQ, persona config.PersonaCfg, interviewer config.InterviewerCfg, pace float64) map[string]any {
	providerRate := ProviderSpeechRate(pace, persona.TTSRate)
	clientRate := ClientSpeechRate(pace)
	qLang := s.sessionQuestionLanguage(sid)
	voice := s.voiceForLanguage(qLang, interviewer.TTSVoice)
	ttsOut, _ := s.synthesizeTTS(sid, q.Question, voice, providerRate)
	view := map[string]any{
		"qid": q.ID, "kind": "question", "question": q.Question,
		"intent": q.Intent, "test_points": q.TestPoints, "source": q.Source,
		"pace": pace, "question_language": qLang, "voice": voice,
		"speech_rate": map[string]any{"client": clientRate, "provider": providerRate},
	}
	if ttsOut != nil {
		view["audio"] = map[string]any{
			"key": ttsOut.Key, "dur": ttsOut.DurSec,
			"rate": clientRate, "speed": providerRate, // rate=端侧 AVSpeech 口径；speed=云端 provider 倍率口径
			"wav": "/api/interview/audio/" + ttsOut.Key + ".wav",
			"vis": "/api/interview/audio/" + ttsOut.Key + ".wav.vis",
			"tl":  "/api/interview/audio/" + ttsOut.Key + ".wav.tl",
		}
	}
	return view
}

func (s *Service) nextQuestionRow(sid string) *turnNext {
	var qid, q, intent, tp, src string
	var seq int
	qerr := s.DB.QueryRow(`SELECT qid, question, intent, test_points_json, source, seq FROM interview_turns
                WHERE session_id=? AND answered_at IS NULL ORDER BY seq, id LIMIT 1`, sid).
		Scan(&qid, &q, &intent, &tp, &src, &seq)
	if qerr != nil {
		return nil
	}
	var tps []string
	_ = json.Unmarshal([]byte(tp), &tps)
	return &turnNext{genQ: genQ{ID: qid, Question: q, Source: src, Intent: intent, TestPoints: tps}, Seq: seq}
}

// turnNext 下一题（含序号，驱动 q_index）
type turnNext struct {
	genQ
	Seq int
}

func (s *Service) countAnswered(sid string) int {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM interview_turns WHERE session_id=? AND answered_at IS NOT NULL`, sid).Scan(&n)
	return n
}

func (s *Service) progressView(sess sessRow) map[string]any {
	total := sess.QTotal
	if sess.PlannedQuestions > total {
		total = sess.PlannedQuestions
	}
	return map[string]any{
		"answered": s.countAnswered(sess.ID), "total": total,
		"followups_used": sess.FollowupCount, "followups_max": sess.FollowupMax,
	}
}

/* ---------- 列表 / 详情 ---------- */

// List 会话列表（默认：可继续的 asking + 已出报告的 reported；abandoned/expired 归历史）。
func (s *Service) List(accountID string, historyID, directionID string) ([]map[string]any, error) {
	return s.ListWithHistory(accountID, historyID, directionID, false)
}

// ListWithHistory history=false：可继续的 asking（未超时）+ 已出报告的 reported；
// history=true：abandoned/expired 历史场次（无报告）。状态收敛以 interview_reports 是否存在为唯一判据。
func (s *Service) ListWithHistory(accountID string, historyID, directionID string, history bool) ([]map[string]any, error) {
	// r69：先做一次本账号的沉默超时兜底（超时场次自动出报告 → 以 reported 出现在列表里）。
	s.sweepIdle(accountID, time.Now())

	base := `SELECT id, mode, type, COALESCE(scene_name,''), persona_key, interviewer_id, state, q_total, created_at,
		COALESCE(direction_id,''), COALESCE(resume_history_id,''), COALESCE(seat,''),
		EXISTS(SELECT 1 FROM interview_reports r WHERE r.session_id=interview_sessions.id),
		COALESCE(ended_reason,'')
		FROM interview_sessions WHERE account_id=? AND state != 'void'`
	args := []any{accountID}
	if historyID != "" {
		base += ` AND resume_history_id=?`
		args = append(args, historyID)
	}
	if directionID != "" {
		base += ` AND direction_id=?`
		args = append(args, directionID)
	}
	if history {
		// 历史 = 已放弃/已过期且没有报告（有报告的一律算 reported，归主列表）。
		base += ` AND state IN ('abandoned','expired')
			AND NOT EXISTS (SELECT 1 FROM interview_reports r WHERE r.session_id=interview_sessions.id)`
	} else {
		// 主列表 = 有报告（reported）或仍在 asking 阶段（未超时；sweep 已兜底）。
		base += ` AND (EXISTS (SELECT 1 FROM interview_reports r WHERE r.session_id=interview_sessions.id)
			OR state IN ('asking','followup','finished','in_progress','reported'))`
	}
	base += ` ORDER BY created_at DESC, rowid DESC LIMIT 50`
	rows, qerr := s.DB.Query(base, args...)
	if qerr != nil {
		return nil, err("INTERNAL", qerr.Error())
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, mode, typ, scene, persona, ivr, rawState, created, dirID, histID, seat, endedReason string
		var qt, hasReport int
		_ = rows.Scan(&id, &mode, &typ, &scene, &persona, &ivr, &rawState, &qt, &created, &dirID, &histID, &seat, &hasReport, &endedReason)
		// 终态唯一判据：有报告 = reported，不再同时是「进行中」。
		state := rawState
		if hasReport > 0 {
			state = "reported"
		} else if rawState == "asking" || rawState == "followup" || rawState == "finished" || rawState == "in_progress" || rawState == "reported" {
			state = "asking"
		}
		item := map[string]any{"id": id, "mode": mode, "type": typ, "scene": scene, "persona": persona, "interviewer": ivr, "state": state, "q_total": qt, "created_at": created,
			"direction_id": dirID, "resume_history_id": histID,
			"seat": seat, "seat_name": MainInterviewer(seat), "main_interviewer": MainInterviewer(seat),
			"has_report": hasReport > 0, "ended_reason": endedReason, "report_pending": rawState == "finished" && hasReport == 0}
		if assetID, findingsN := s.reviewAssetMeta(accountID, histID); assetID != "" {
			item["review_asset_id"] = assetID
			item["review_findings_count"] = findingsN
		}
		var score sql.NullFloat64
		_ = s.DB.QueryRow(`SELECT AVG(score) FROM interview_turns WHERE session_id=? AND score > 0`, id).Scan(&score)
		if score.Valid {
			item["avg_score"] = score.Float64
			// v3.13.0 FR-A 出分口 ③：场次均分平滑展示（raw avg_score 不动；
			// 0-10 制 → 先 ×10 进 [0,100] 平滑再 ÷10；n=本场有效题数，A4）
			var cnt int
			_ = s.DB.QueryRow(`SELECT COUNT(*) FROM interview_turns WHERE session_id=? AND score > 0`, id).Scan(&cnt)
			if cnt == 0 {
				cnt = 1 // 防御：n 恒≥1
			}
			sm := s.Cfg.ScoreSmoothing()
			item["avg_score_display"] = scorepkg.Round1(scorepkg.Smooth(score.Float64*10, cnt, sm) / 10)
		}
		out = append(out, item)
	}
	// v3.10.0：历史场次扩展字段（+m、+tier_counts——R11 历史列表数据源；无账本的旧场次不带）
	s.HistoryWithLedger(accountID, out)
	return out, nil
}

// Void 未完成场次作废（r69 状态收敛：state='abandoned' + ended_reason='abandoned'，归历史）。
// 只允许作废未完成场次（asking/in_progress/finished/abandoned）——reported 场次有报告数据，保留。
func (s *Service) Void(accountID, sid string) error {
	res, qerr := s.DB.Exec(`UPDATE interview_sessions SET state='abandoned', ended_reason='abandoned', current_qid='', updated_at=?
                WHERE id=? AND account_id=? AND state IN ('asking','followup','in_progress','finished','abandoned')`,
		time.Now().UTC().Format(time.RFC3339), sid, accountID)
	if qerr != nil {
		return err("INTERNAL", qerr.Error())
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return err("NOT_FOUND", "只有未完成场次可以作废（已出报告的场次会保留）")
	}
	return nil
}

// Get 会话详情（当前题 + 进度）
func (s *Service) Get(accountID, sid string) (map[string]any, error) {
	// r69：打开会话前先兜底（超时场次自动出报告，避免「进行中」与「已报告」并存）。
	s.sweepIdle(accountID, time.Now())
	sess, ok := s.session(accountID, sid)
	if !ok {
		return nil, err("NOT_FOUND", "会话不存在")
	}
	out := s.sessionView(sid)
	// v5.2：同时下发 session 嵌套，客户端从场次列表续场时可直接解码
	out["session"] = s.sessionView(sid)
	out["progress"] = s.progressView(sess)
	if sess.CurrentQID != "" {
		if q := s.currentTurn(sess); q != nil {
			out["question"] = s.turnView(sid, *q, s.personaByKey(sess.PersonaKey), s.interviewerByID(sess.InterviewerID), sess.Pace)
		}
	}
	return out, nil
}

func (s *Service) currentTurn(sess sessRow) *genQ {
	var qid, q, intent, tp, src, kind string
	err := s.DB.QueryRow(`SELECT qid, question, intent, test_points_json, source, kind FROM interview_turns WHERE session_id=? AND qid=?`, sess.ID, sess.CurrentQID).
		Scan(&qid, &q, &intent, &tp, &src, &kind)
	if err != nil {
		return nil
	}
	var tps []string
	_ = json.Unmarshal([]byte(tp), &tps)
	return &genQ{ID: qid, Question: q, Source: src, Intent: intent, TestPoints: tps}
}

/* ---------- 工具 ---------- */

func (s *Service) sceneByKey(key string) (config.SceneCfg, bool) {
	if key == "" {
		// 通用混合面（契约增量 I：空=旧行为）
		return config.SceneCfg{Key: "", Name: "通用混合面", Weights: []string{}, Locale: "both",
			QuestionTip: "混合出题：简历深挖 + 行为面 + 方向职责各占其份。", EvalTip: "全维度均衡评估。"}, true
	}
	for _, sc := range s.Cfg.Server().Interview.Scenes {
		if sc.Key == key {
			return sc, true
		}
	}
	return config.SceneCfg{}, false
}

func (s *Service) personaByKey(key string) config.PersonaCfg {
	for _, p := range s.Cfg.Server().Interview.Personas {
		if p.Key == key {
			return p
		}
	}
	for _, p := range s.Cfg.Server().Interview.Personas {
		if p.Key == "gentle" {
			return p
		}
	}
	return config.PersonaCfg{Key: "gentle", Name: "温和引导"}
}

func (s *Service) interviewerByID(id string) config.InterviewerCfg {
	for _, iv := range s.Cfg.Server().Interview.Interviewers {
		if iv.ID == id {
			return iv
		}
	}
	for _, iv := range s.Cfg.Server().Interview.Interviewers {
		if iv.ID == "mei" {
			return iv
		}
	}
	return config.InterviewerCfg{ID: "mei", Name: "林美惠 Mei", Style: "gentle"}
}

// resumeContext 最新深挖的简历文本 + 方向（引擎只读快照）
// resumeTextByID v5.0 FR-50-42：按 resume_history.id 取版本正文（面试必选简历的文本源）。
// 返回 (full_text, notFound)。
func (s *Service) resumeTextByID(accountID, versionID string) (string, bool) {
	var text string
	e := s.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id=? AND account_id=?`, versionID, accountID).Scan(&text)
	if e == sql.ErrNoRows {
		return "", true
	}
	if e != nil {
		return "", true // 读取失败同样按不可用处理——绝不跨账号读取他人简历
	}
	return text, false
}

// resumeDirectionByID 版本所属方向（深链关联方向的出题 bank 场景词；无关联返回空）。
func (s *Service) resumeDirectionByID(accountID, versionID string) (string, string) {
	var digID, text, position, directionID string
	_ = s.DB.QueryRow(`SELECT COALESCE(dig_id,''), COALESCE(full_text,''), COALESCE(position,''), COALESCE(direction_id,'')
                FROM resume_history WHERE id=? AND account_id=?`, versionID, accountID).Scan(&digID, &text, &position, &directionID)
	if strings.TrimSpace(position) != "" {
		return text, strings.TrimSpace(position) // 版本创建时的岗位快照（最权威）
	}
	if directionID != "" {
		var t string
		if s.DB.QueryRow(`SELECT title FROM directions WHERE id=? AND status='active' AND account_id=?`, directionID, accountID).Scan(&t) == nil && strings.TrimSpace(t) != "" {
			return text, strings.TrimSpace(t)
		}
	}
	if digID != "" {
		var t string
		// 历史 schema 列名是 deep_dig_id（原实现误写 dig_id，恒空 → 面试方向只能靠用户手填）
		if s.DB.QueryRow(`SELECT title FROM direction_cards WHERE deep_dig_id=? ORDER BY rank LIMIT 1`, digID).Scan(&t) == nil && strings.TrimSpace(t) != "" {
			return text, strings.TrimSpace(t)
		}
	}
	return text, ""
}

func (s *Service) resumeContext(accountID string) (string, string) {
	var resume, mode, digID string
	_ = s.DB.QueryRow(`SELECT resume_text, mode, id FROM deep_digs WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&resume, &mode, &digID)
	var dirTitle string
	if digID != "" {
		_ = s.DB.QueryRow(`SELECT title FROM direction_cards WHERE deep_dig_id=? ORDER BY rank LIMIT 1`, digID).Scan(&dirTitle)
	}
	if resume == "" {
		// 无深挖：取最新简历版本（A 版）
		var payload string
		_ = s.DB.QueryRow(`SELECT payload_json FROM resume_versions WHERE account_id=? AND ver='A' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&payload)
		if payload != "" {
			resume = resumeTextFromDoc(payload)
		}
	}
	return resume, dirTitle
}

func resumeTextFromDoc(payload string) string {
	var doc struct {
		FullText string `json:"full_text"`
		Sections []struct {
			Items []struct {
				Text string `json:"text"`
			} `json:"items"`
		} `json:"sections"`
	}
	if json.Unmarshal([]byte(payload), &doc) != nil {
		return ""
	}
	if doc.FullText != "" {
		return doc.FullText
	}
	var sb strings.Builder
	for _, sec := range doc.Sections {
		for _, it := range sec.Items {
			sb.WriteString(it.Text)
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// directionToBank 方向标题 → 题库 direction_id（粗映射；未命中返回空=全库混抽）
func directionToBank(direction string) string {
	d := direction
	switch {
	case strings.Contains(d, "后端") || strings.Contains(d, "Java") || strings.Contains(d, "服务端") || strings.Contains(d, "Backend"):
		return "backend"
	case strings.Contains(d, "数据") || strings.Contains(d, "分析") || strings.Contains(d, "Data"):
		return "data"
	case strings.Contains(d, "产品") || strings.Contains(d, "Product") || strings.Contains(d, "PM"):
		return "product_ops" // 与 qbank_seeds/product-manager.json 的 direction_id 对齐（"pm" 永不命中 → 每场烧一次 S14）
	}
	return ""
}

func bankIDs(qs []genQ) []string {
	var ids []string
	for _, q := range qs {
		if strings.HasPrefix(q.ID, "qb_") {
			ids = append(ids, q.ID)
		}
	}
	return ids
}

func profileKeys(m map[string]config.ProfileCfg) string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	return strings.Join(keys, " / ")
}

// qaPair 评估轮问答对
type qaPair struct{ Qid, Q, A string }

func qaPairsText(pairs []qaPair) string {
	var sb strings.Builder
	for i, p := range pairs {
		fmt.Fprintf(&sb, "[%d] qid=%s\n问：%s\n答：%s\n\n", i+1, p.Qid, p.Q, p.A)
	}
	return sb.String()
}

func newID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// answerScore 确定性小分（0-10；追问兜底口径，正式评分为 S22 模型输出）
func answerScore(a string) float64 {
	r := []rune(a)
	n := len(r)
	sc := 3.0
	if n > 60 {
		sc += 1
	}
	if n > 150 {
		sc += 1
	}
	if n > 300 {
		sc += 1
	}
	digits := countDigits(a)
	if digits > 0 {
		sc += 1.5
	}
	if digits > 3 {
		sc += 1
	}
	if hasAny(a, []string{"因为", "所以", "首先", "然后", "最后", "背景", "结果"}) {
		sc += 1.5
	}
	if hasAny(a, []string{"我"}) {
		sc += 0.5
	}
	if sc > 10 {
		sc = 10
	}
	return sc
}

func scoreVerdict(sc float64) string {
	switch {
	case sc >= 8:
		return "具体、有量化、结构完整"
	case sc >= 6:
		return "扎实切题，略有小处含糊"
	case sc >= 4:
		return "切题但笼统，缺细节缺数字"
	default:
		return "含糊或部分跑题"
	}
}

func hasAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

/* ---------- v3.5 冲刺包座位与场景容错 ---------- */

// sceneByKeyOrEmpty 评估轮取侧重：未知场景回空（不炸）
func (s *Service) sceneByKeyOrEmpty(key string) config.SceneCfg {
	sc, _ := s.sceneByKey(key)
	return sc
}

// sprintSeatAvailable 是否有未用的冲刺座位（packs = sprint_pack 权益行数；used = 已开冲刺场数）
func (s *Service) sprintSeatAvailable(accountID string) bool {
	var packs, used int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND sku='sprint_pack' AND active=1`, accountID).Scan(&packs)
	_ = s.DB.QueryRow(`SELECT used FROM sprint_usage WHERE account_id=?`, accountID).Scan(&used)
	return used < packs
}

// SprintSeats 冲刺包视图（我的页/付费墙用）
func (s *Service) SprintSeats(accountID string) map[string]any {
	var packs, used int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND sku='sprint_pack' AND active=1`, accountID).Scan(&packs)
	_ = s.DB.QueryRow(`SELECT used FROM sprint_usage WHERE account_id=?`, accountID).Scan(&used)
	return map[string]any{"packs": packs, "used": used, "available": packs - used}
}

// consumeSprintSeat 原子占座（事务内 used+1；无余位返回 false）
func (s *Service) consumeSprintSeat(accountID string) bool {
	var packs int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND sku='sprint_pack' AND active=1`, accountID).Scan(&packs)
	tx, e := s.DB.Begin()
	if e != nil {
		return false
	}
	defer tx.Rollback()
	var used int
	if e := tx.QueryRow(`SELECT used FROM sprint_usage WHERE account_id=?`, accountID).Scan(&used); e != nil && e != sql.ErrNoRows {
		return false
	}
	if used >= packs {
		return false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, e := tx.Exec(`INSERT INTO sprint_usage(account_id,packs,used,updated_at) VALUES(?,?,1,?)
                ON CONFLICT(account_id) DO UPDATE SET used=sprint_usage.used+1, packs=excluded.packs, updated_at=excluded.updated_at`, accountID, packs, now); e != nil {
		return false
	}
	return tx.Commit() == nil
}

// TranscribeAudio 云 ASR 入口（sprint 场 / 后台诊断共用）：失败返回业务错误码，
// 调用方降级提示"没听清，再说一次"（coldstart 纪律：两次失败跳过该题记 untranscribed）。
// sid 用于每场成本归因（冲刺包云轨成本计入本场）。
// v3.9：iv_asr 节点绑定了云端条目时按该条目供应商直调（绑定即用户意图）；未绑定走全局 asr.supplier。
func (s *Service) TranscribeAudio(accountID, stage, sid string, audio []byte, mime string) (string, error) {
	if s.ASR == nil {
		return "", err("INTERNAL", "ASR 网关未接线")
	}
	_, asrSup, _, _ := s.Cfg.VoiceTracks("")
	// v3.9.11：绑定/默认条目随之传入（条目级 key/接入点优先——key 粒度=模型）
	var asrEntry *config.ModelEntry
	if e, ok := s.Cfg.ResolveNodeModel("iv_asr"); ok {
		asrEntry = &e
	}
	out, aerr := s.ASR.TranscribeVia(context.Background(), asrSup, asrEntry, asr.TranscribeReq{
		Audio: audio, Mime: mime, Stage: stage, Account: accountID,
		BizType: "interview", BizID: sid,
	})
	if aerr != nil {
		return "", err("ASR_FAIL", "没听清，再说一次（"+aerr.Error()+"）")
	}
	return out.Text, nil
}

// ASRTrack 当前会话的作答转写轨道（catalog 下发同一口径；服务端信任自己解析，不信任客户端）
func (s *Service) ASRTrack(sessType string) string {
	_, _, asrTrack, _ := s.Cfg.VoiceTracks(sessType)
	return asrTrack
}

// sessionTypeOf 查询场次类型（云轨判断用；查不到返回空 → 按 VoiceTracks 缺省=端侧）
func (s *Service) sessionTypeOf(sid string) string {
	var typ string
	_ = s.DB.QueryRow(`SELECT type FROM interview_sessions WHERE id=?`, sid).Scan(&typ)
	return typ
}

// AnswerWithAudio v3.9 云轨作答入口（App 提交音频 + 端侧转写文本兜底）。
//   - answer_track=server：云端转写为权威文本；转写失败且客户端带了端侧文本 → 用端侧文本（降级不断流）；
//     转写失败且无文本 → 返回 ASR_FAIL（客户端按"没听清，再说一次"纪律重试，两次失败跳题）；
//   - answer_track=client：端侧文本为权威（音频忽略，客户端本来也不传）。
func (s *Service) AnswerWithAudio(accountID, sid, text string, audio []byte, mime string) (map[string]any, error) {
	if len(audio) > 0 && s.ASR != nil && s.ASRTrack(s.sessionTypeOf(sid)) == "server" {
		t, terr := s.TranscribeAudio(accountID, "live_answer", sid, audio, mime)
		if terr == nil && strings.TrimSpace(t) != "" {
			text = t // 云端转写权威
		} else if strings.TrimSpace(text) == "" {
			if terr != nil {
				return nil, terr // 无兜底 → ASR_FAIL 纪律
			}
			return nil, err("ASR_FAIL", "云端转写为空，再说一次")
		} // 转写失败但有端侧文本 → 降级用文本（不黑洞）
	}
	if strings.TrimSpace(text) == "" {
		return nil, err("BAD_REQUEST", "缺少作答内容（文本或音频）")
	}
	return s.Answer(accountID, sid, text)
}

func (s *Service) seatOf(sid string) string {
	var seat string
	_ = s.DB.QueryRow(`SELECT COALESCE(seat,'') FROM interview_sessions WHERE id=?`, sid).Scan(&seat)
	return seat
}

func seatMeta(seat string) (string, string) {
	switch normalizeSeat(seat) {
	case "ruth":
		return "Ruth · 守门人", "全景初筛：项目/产出/基本技能/年限/硬性条件，过或不过的第一道闸；六秒筛选 + 证据优先"
	case "vera":
		return "Vera · 测谎仪", "真实性核查：指标矛盾、技能宣称与实证、时间线与规模合理性；技术真实度优先"
	case "dean":
		return "Dean · Bar Raiser", "用人经理：90 天能否接住岗位问题、承重墙经历深挖；管理落地优先"
	case "sterling":
		return "Sterling · 最终 Boss", "高管镜头：成长轨迹、天花板、战略层成色；性格与眼缘优先"
	}
	return "Ruth · 守门人", "全景初筛：项目/产出/基本技能/年限/硬性条件；六秒筛选 + 证据优先"
}

// interviewPackSize 每包场次（quota.interview_pack.size / catalog grants，与 /api/interview/pack 同源）。
func (s *Service) interviewPackSize() int { return s.entitlements().PackSize() }

// interviewPackLeft 面试包余额（旧 entitlement 行数 × 每包场次 + lifetime 钱包 − 已用）。
func (s *Service) interviewPackLeft(accountID string) int {
	return s.entitlements().InterviewPackLeft(accountID)
}
