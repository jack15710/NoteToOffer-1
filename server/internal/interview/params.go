// params.go — r43a：面试「语速 / 难度」滑块的归一化与量纲换算（纯函数，便于单测）。
//
// 背景（2026-11-20 r43a 决策）：
//   - 旧客户端把 UI 标签（中文/英文）直接当枚举发给服务端，英文界面 "Approachable/Normal/Balanced"
//     会被旧白名单判 400——英文界面开不了完整面试的 P0 根因；
//   - 语速有两个不同量纲，必须分端计算，绝不能把端侧基准带进云端：
//   - 端侧 AVSpeechUtterance.rate ∈ [0,1]，0.5 = 正常（AVSpeechUtteranceDefaultSpeechRate）；
//     历史端侧实现是固定 0.8×persona（0.8 远快于系统 0.5），这是“极快”的主因；
//   - 云端 TTS provider（字节 audio.speed_ratio / Azure <prosody rate>）是倍率，1.0 = 正常。
package interview

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// DefaultPace / DefaultDifficulty 滑块缺省（0.5 = 中性）。
	DefaultPace       = 0.5
	DefaultDifficulty = 0.5

	// 云端 TTS 倍率（provider 量纲：1.0 = 正常）：
	//   providerSpeed = (0.85 + 0.30*pace) × persona.TTSRate
	// pace=0 → 0.85×persona（慢），pace=0.5 → 1.00×persona（= 现状，字节/Azure 音频行为不变），
	// pace=1 → 1.15×persona（快）。persona.TTSRate 本身是 0.95–1.15 的倍率（config.defaultPersonas），
	// 与 provider 同量纲，所以这里直接相乘；缺省 pace=0.5 时 provider 拿到的就是 persona 原值。
	providerPaceBase = 0.85
	providerPaceSpan = 0.30

	// 端侧 AVSpeech rate（端侧量纲：0.5 = 正常，clamp [0.35,1.0]）：
	//   clientRate = 0.35 + 0.30*pace      （pace=0 → 0.35；0.5 → 0.50；1 → 0.65）
	// iOS 必须用这一条，不要用 provider 倍率，也不要用历史的 0.8 基准。
	clientPaceBase = 0.35
	clientPaceSpan = 0.30
)

// talkSpeedLabels 语速标签（中/英）→ 0/0.5/1。
var talkSpeedLabels = map[string]float64{
	"慢": 0, "慢速": 0, "slow": 0,
	"标准": 0.5, "normal": 0.5, "standard": 0.5, "medium": 0.5, "中等": 0.5,
	"快": 1, "快速": 1, "fast": 1,
}

// pressureLabels 压力/难度标签（中/英）→ 0/0.5/1。
var pressureLabels = map[string]float64{
	"温和": 0, "gentle": 0, "mild": 0, "low": 0, "easy": 0,
	"标准": 0.5, "balanced": 0.5, "normal": 0.5, "standard": 0.5, "medium": 0.5,
	"压力面": 1, "stress": 1, "stress interview": 1, "pressure": 1, "high": 1, "hard": 1,
}

// timbreLabels 音色标签（中/英）→ 规范中文值（DB/config 只存规范值）。
var timbreLabels = map[string]string{
	"甜美": "甜美", "warm": "甜美", "sweet": "甜美",
	"严厉": "严厉", "strict": "严厉",
	"沉稳": "沉稳", "calm": "沉稳",
	"亲和": "亲和", "approachable": "亲和", "friendly": "亲和",
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return DefaultPace
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// parseSliderValue 解析「标签 / 数字字符串」：
// 标签表命中 → 对应档位；纯数字字符串 → clamp 到 [0,1]；其它 → false（调用方退默认）。
func parseSliderValue(raw string, labels map[string]float64) (float64, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	if v, ok := labels[s]; ok {
		return v, true
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return clamp01(f), true
	}
	return 0, false
}

// numericSlider 新字段（*float64）优先：nil/NaN/Inf → false（调用方回退旧标签）。
func numericSlider(v *float64) (float64, bool) {
	if v == nil {
		return 0, false
	}
	f := *v
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return clamp01(f), true
}

// NormalizePace 语速归一化：新 pace 数值优先；否则旧 talk_speed（中/英标签或数字字符串）；
// 都没有/非法 → DefaultPace(0.5)。永不报错（r43a：非法值退默认，不再 400）。
func NormalizePace(pace *float64, talkSpeed string) float64 {
	if v, ok := numericSlider(pace); ok {
		return v
	}
	if v, ok := parseSliderValue(talkSpeed, talkSpeedLabels); ok {
		return v
	}
	return DefaultPace
}

// NormalizeDifficulty 难度归一化：新 difficulty 数值优先；否则旧 pressure（中/英标签或数字）；
// 缺省/非法 → DefaultDifficulty(0.5)。永不报错。
func NormalizeDifficulty(difficulty *float64, pressure string) float64 {
	if v, ok := numericSlider(difficulty); ok {
		return v
	}
	if v, ok := parseSliderValue(pressure, pressureLabels); ok {
		return v
	}
	return DefaultDifficulty
}

// resolveDifficulty 读已归一化的 request（Create 会把结果写回 req.Difficulty）。
// 直接调用 seatQuestionVars 的单测/旧调用方没走归一化时，用旧 pressure 兜底。
func resolveDifficulty(req CreateRequest) float64 {
	return NormalizeDifficulty(req.Difficulty, req.Pressure)
}

// normalizeTimbre 音色标签（中/英）→ 规范中文值；未知/空 → 亲和（默认）。
// 注意：r43a 只对已知中英标签做映射；仍未知的值回落默认，避免再次 400。
func normalizeTimbre(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "亲和"
	}
	if v, ok := timbreLabels[s]; ok {
		return v
	}
	return "亲和"
}

// TalkSpeedLabel 归一化值 → 规范中文标签（落 interview_sessions.talk_speed，保持旧读法可用）。
func TalkSpeedLabel(pace float64) string {
	switch {
	case pace < 0.25:
		return "慢"
	case pace < 0.75:
		return "标准"
	default:
		return "快"
	}
}

// PressureLabel 归一化值 → 规范中文标签（落 interview_sessions.pressure）。
func PressureLabel(d float64) string {
	switch {
	case d < 0.25:
		return "温和"
	case d < 0.75:
		return "标准"
	default:
		return "压力面"
	}
}

// ProviderSpeechRate 云端 TTS 语速倍率（provider 量纲：1.0 = 正常）。
// pace=0.5 时严格等于 personaScale（现状不变），因此旧场次/不传 pace 的音频行为不变。
func ProviderSpeechRate(pace, personaScale float64) float64 {
	if personaScale <= 0 || math.IsNaN(personaScale) || math.IsInf(personaScale, 0) {
		personaScale = 1
	}
	r := (providerPaceBase + providerPaceSpan*clamp01(pace)) * personaScale
	// provider 安全区间（字节 speed_ratio 0.2–3.0；Azure 相对倍率同样接受 0.5–2.0）。
	if r < 0.5 {
		return 0.5
	}
	if r > 2.0 {
		return 2.0
	}
	return r
}

// ClientSpeechRate 端侧 AVSpeech rate（端侧量纲：0.5 = 正常，clamp [0.35,1.0]）。
// iOS 侧同源实现：rate = clamp(0.35 + 0.30*pace, 0.35, 1.0)；不要叠加 persona 倍率。
func ClientSpeechRate(pace float64) float64 {
	r := clientPaceBase + clientPaceSpan*clamp01(pace)
	if r < 0.35 {
		return 0.35
	}
	if r > 1.0 {
		return 1.0
	}
	return r
}

// difficultyLevel 0..1 → 1..3 三档（1=最浅/最松，3=最深/最严）。
func difficultyLevel(d float64) int {
	switch {
	case d < 0.34:
		return 1
	case d < 0.67:
		return 2
	default:
		return 3
	}
}

var (
	depthHint = map[int]string{
		1: "不主动追问；答完即走，只在空白处问一句澄清",
		2: "每题最多追 1 层（先要口径，再要一个反例）",
		3: "每题追 2 层：先要口径，再交叉核对，再要反例/边界",
	}
	challengeHint = map[int]string{
		1: "先认可再问；不质疑数字，只请补充背景",
		2: "对关键数字与技能宣称要证据，语气对事不对人",
		3: "逐条质疑声明与口径，允许连续施压，但不得人身否定",
	}
	interruptHint = map[int]string{
		1: "不打断；候选人说完再问",
		2: "答偏 60 秒后打断并拉回主线",
		3: "答偏 40 秒即打断；重复/空话立即追问具体动作",
	}
)

// DifficultyLabel 难度三档展示标签（报告/场次视图用；只解释“本场强度”，不参与评分）。
func DifficultyLabel(d float64) string {
	switch difficultyLevel(d) {
	case 1:
		return "轻松"
	case 2:
		return "标准"
	default:
		return "高强度"
	}
}

// SpeechPaceContract 语速/难度契约（/api/interview/catalog 下发，端侧同源实现用）。
// 两端的 rate 量纲不同，客户端必须按 track 取不同字段：
//   - client（AVSpeech）：0..1，0.5 = 正常；公式 clamp(0.35+0.30*pace, 0.35, 1.0)；
//   - server（云 TTS）：倍率，1.0 = 正常；公式 clamp((0.85+0.30*pace)*persona_tts_rate, 0.5, 2.0)。
func SpeechPaceContract() map[string]any {
	return map[string]any{
		"default": DefaultPace,
		"min":     0.0,
		"max":     1.0,
		"client":  map[string]any{"unit": "avspeech_rate_0_to_1", "normal": 0.5, "formula": "clamp(0.35 + 0.30*pace, 0.35, 1.0)"},
		"server":  map[string]any{"unit": "provider_multiplier_1_is_normal", "normal": 1.0, "formula": "clamp((0.85 + 0.30*pace) * persona.tts_rate, 0.5, 2.0)"},
		"difficulty": map[string]any{
			"default": DefaultDifficulty, "min": 0.0, "max": 1.0,
			"levels": []string{"轻松", "标准", "高强度"},
			"note":   "只影响提问/追问力度；默认不改变评分口径与 rubric。",
		},
	}
}

// DifficultyBlock S14 的 ${difficulty_block} 变量正文（3 维映射，1–3）。
//
// 纪律（2026-11-20 拍板）：只影响**提问/追问力度**，默认不改变评分口径——
// 「评分严格度」不进提示词（r43a 之前草案会让模型“按档位上限给分/证据缺失即判
// not_evaluated”，那等于改分数，已删除）。评分维度/权重/rubric/公式一律不动；
// 严格评分若将来要做，必须走独立开关并在报告显式标注，不能藏在难度滑块里。
func DifficultyBlock(d float64) string {
	d = clamp01(d)
	lv := difficultyLevel(d)
	return fmt.Sprintf("difficulty=%.2f（0–1 滑块；1–3 档：1=最浅/最松，3=最深/最严）\n"+
		"- 追问深度：%d/3 %s\n"+
		"- 质疑强度：%d/3 %s\n"+
		"- 打断频率：%d/3 %s\n"+
		"（只影响提问与追问的力度；默认不改变评分口径、rubric、维度与权重——不要据此加减分。）",
		d, lv, depthHint[lv], lv, challengeHint[lv], lv, interruptHint[lv])
}
