package interview

import (
	"math"
	"strings"
	"testing"

	"pivotpath/server/internal/llm"
)

// r43a P0：面试参数（pace/difficulty + 旧 talk_speed/pressure/音色的中英标签）归一化。
// 验收：英文界面开完整面试不再 400；非法值退默认 0.5；数值/标签/数字字符串都可接受。

func fptr(v float64) *float64 { return &v }

func TestNormalizePace(t *testing.T) {
	cases := []struct {
		name  string
		pace  *float64
		label string
		want  float64
	}{
		{"default/empty", nil, "", DefaultPace},
		{"zh slow", nil, "慢", 0},
		{"zh normal", nil, "标准", 0.5},
		{"zh fast", nil, "快", 1},
		{"en slow", nil, "Slow", 0},
		{"en normal", nil, "Normal", 0.5},
		{"en fast", nil, "FAST", 1},
		{"numeric string", nil, "0.25", 0.25},
		{"numeric string out of range", nil, "9", 1},
		{"english phrase with spaces", nil, "  normal  ", 0.5},
		{"invalid falls back", nil, "warp-speed", DefaultPace},
		{"new numeric wins over label", fptr(0.9), "慢", 0.9},
		{"new numeric zero is legal", fptr(0), "快", 0},
		{"new numeric clamped high", fptr(2), "", 1},
		{"new numeric clamped low", fptr(-1), "", 0},
		{"new numeric NaN falls back to label", fptr(math.NaN()), "快", 1},
		{"new numeric NaN no label", fptr(math.NaN()), "", DefaultPace},
	}
	for _, c := range cases {
		if got := NormalizePace(c.pace, c.label); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("%s: NormalizePace(%v,%q)=%v，期望 %v", c.name, c.pace, c.label, got, c.want)
		}
	}
}

func TestNormalizeDifficulty(t *testing.T) {
	cases := []struct {
		name     string
		diff     *float64
		pressure string
		want     float64
	}{
		{"default/empty", nil, "", DefaultDifficulty},
		{"zh gentle", nil, "温和", 0},
		{"zh standard", nil, "标准", 0.5},
		{"zh stress", nil, "压力面", 1},
		{"en gentle", nil, "Gentle", 0},
		{"en balanced", nil, "Balanced", 0.5},
		{"en stress interview", nil, "Stress interview", 1},
		{"numeric string", nil, "0.8", 0.8},
		{"invalid falls back", nil, "unknown-level", DefaultDifficulty},
		{"new numeric wins", fptr(0.3), "压力面", 0.3},
	}
	for _, c := range cases {
		if got := NormalizeDifficulty(c.diff, c.pressure); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("%s: NormalizeDifficulty(%v,%q)=%v，期望 %v", c.name, c.diff, c.pressure, got, c.want)
		}
	}
}

func TestNormalizeTimbreI18n(t *testing.T) {
	cases := map[string]string{
		"":             "亲和",
		"亲和":           "亲和",
		"Approachable": "亲和",
		"Warm":         "甜美",
		"甜美":           "甜美",
		"Strict":       "严厉",
		"严厉":           "严厉",
		"Calm":         "沉稳",
		"???":          "亲和", // 未知值回落默认，不再 400
	}
	for in, want := range cases {
		if got := normalizeTimbre(in); got != want {
			t.Fatalf("normalizeTimbre(%q)=%q，期望 %q", in, got, want)
		}
	}
}

// 量纲必须分端：provider 1.0=正常；端侧 AVSpeech 0.5=正常。
func TestSpeechRateUnits(t *testing.T) {
	// 云端：pace=0.5 时严格等于 persona（现状不变），两端极值各 ±15%。
	for _, c := range []struct {
		pace, persona, want float64
	}{
		{0.5, 1.0, 1.0},
		{0.5, 0.95, 0.95},
		{0.0, 1.0, 0.85},
		{1.0, 1.0, 1.15},
		{1.0, 1.15, 1.3225},
	} {
		if got := ProviderSpeechRate(c.pace, c.persona); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("ProviderSpeechRate(%v,%v)=%v，期望 %v", c.pace, c.persona, got, c.want)
		}
	}
	// 端侧：0.35 + 0.30*pace，clamp [0.35,1.0]；0.5 = 系统正常值。
	for _, c := range []struct{ pace, want float64 }{
		{0, 0.35}, {0.5, 0.5}, {1, 0.65}, {-1, 0.35}, {2, 0.65},
	} {
		if got := ClientSpeechRate(c.pace); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("ClientSpeechRate(%v)=%v，期望 %v", c.pace, got, c.want)
		}
	}
}

// 默认 block 只含 3 个行为维度；「评分严格度」不得作为给模型的指令（否则等于改评分口径）。
func TestDifficultyBlockDoesNotChangeScoring(t *testing.T) {
	blk := DifficultyBlock(0.5)
	for _, want := range []string{"追问深度：2/3", "质疑强度：2/3", "打断频率：2/3", "默认不改变评分口径"} {
		if !strings.Contains(blk, want) {
			t.Fatalf("difficulty_block 缺 %q：\n%s", want, blk)
		}
	}
	if strings.Contains(blk, "评分严格度") {
		t.Fatalf("difficulty_block 不应含「评分严格度」（会改评分口径）：\n%s", blk)
	}
	if got := DifficultyLabel(0.9); got != "高强度" {
		t.Fatalf("DifficultyLabel(0.9)=%q", got)
	}
	if got := DifficultyLabel(0.1); got != "轻松" {
		t.Fatalf("DifficultyLabel(0.1)=%q", got)
	}
}

// S14 模板必须声明 difficulty_block 变量且真的渲染进去（不是“声明了但没注入”）。
func TestDifficultyBlockRenderedIntoS14(t *testing.T) {
	svc, _ := createP0Svc(t)
	sl := svc.Cfg.Slot("S14")
	if sl == nil {
		t.Fatal("S14 槽位未加载")
	}
	found := false
	for _, v := range sl.Variables {
		if v == "difficulty_block" {
			found = true
		}
	}
	if !found {
		t.Fatalf("S14.variables 缺 difficulty_block：%v", sl.Variables)
	}
	blk := DifficultyBlock(0.9)
	prompt := llm.Assemble(sl, svc.Cfg, map[string]string{"difficulty_block": blk, "question_count": "4"})
	if !strings.Contains(prompt, "追问深度：3/3") {
		t.Fatalf("S14 渲染后未注入 difficulty_block：\n%s", prompt)
	}
	if strings.Contains(prompt, "${difficulty_block}") {
		t.Fatalf("S14 渲染后仍残留 ${difficulty_block} 占位符")
	}
}

// 英文标签（iOS 英文界面实际发送值）不再 400，并落库为数值 + 规范中文标签。
func TestCreateAcceptsEnglishLabelsAndPersists(t *testing.T) {
	svc, db := createP0Svc(t)
	box, err := svc.Create("a1", "free", CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_a", Seat: "ruth",
		Timbre: "Strict", TalkSpeed: "Fast", Pressure: "Balanced",
	})
	if err != nil {
		t.Fatalf("英文标签建场不应 400: %v", err)
	}
	sid, _ := box["session"].(map[string]any)["id"].(string)
	var pace, difficulty float64
	var timbre, talk, pressure string
	if err := db.QueryRow(`SELECT pace, difficulty, timbre, talk_speed, pressure FROM interview_sessions WHERE id=?`, sid).
		Scan(&pace, &difficulty, &timbre, &talk, &pressure); err != nil {
		t.Fatal(err)
	}
	if math.Abs(pace-1) > 1e-9 || math.Abs(difficulty-0.5) > 1e-9 {
		t.Fatalf("pace/difficulty = %v/%v，期望 1/0.5", pace, difficulty)
	}
	if timbre != "严厉" || talk != "快" || pressure != "标准" {
		t.Fatalf("规范标签落库 = %q/%q/%q，期望 严厉/快/标准", timbre, talk, pressure)
	}
	// 视图回读：session 里带 pace/difficulty + 三档标签；题目视图带两端语速口径。
	sess, _ := svc.Get("a1", sid)
	if math.Abs(sess["difficulty"].(float64)-0.5) > 1e-9 || sess["difficulty_label"] != "标准" {
		t.Fatalf("session 视图 difficulty = %v/%v", sess["difficulty"], sess["difficulty_label"])
	}
	if q, ok := sess["question"].(map[string]any); ok {
		if sr, ok := q["speech_rate"].(map[string]any); ok {
			if math.Abs(sr["client"].(float64)-0.65) > 1e-9 {
				t.Fatalf("client rate = %v，期望 0.65（pace=1）", sr["client"])
			}
		} else {
			t.Fatalf("question 缺 speech_rate: %+v", q)
		}
	}
}

// 缺省/非法/数字字符串：不 400，落 0.5 或解析值。
func TestCreateDefaultsAndNumericStrings(t *testing.T) {
	svc, db := createP0Svc(t)
	box, err := svc.Create("a1", "free", CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_a", Seat: "ruth",
		TalkSpeed: "0.25", Pressure: "not-a-level",
	})
	if err != nil {
		t.Fatalf("非法值不应 400: %v", err)
	}
	sid, _ := box["session"].(map[string]any)["id"].(string)
	var pace, difficulty float64
	if err := db.QueryRow(`SELECT pace, difficulty FROM interview_sessions WHERE id=?`, sid).Scan(&pace, &difficulty); err != nil {
		t.Fatal(err)
	}
	if math.Abs(pace-0.25) > 1e-9 {
		t.Fatalf("数字字符串 pace = %v，期望 0.25", pace)
	}
	if math.Abs(difficulty-DefaultDifficulty) > 1e-9 {
		t.Fatalf("非法 pressure = %v，期望默认 0.5", difficulty)
	}
	// 新字段优先于旧标签。
	box2, err := svc.Create("a1", "free", CreateRequest{
		Mode: "quick", Type: "mini", Position: "Backend Engineer", Seat: "ruth",
		Pace: fptr(0.9), Difficulty: fptr(0.1), TalkSpeed: "慢", Pressure: "压力面",
	})
	if err != nil {
		t.Fatalf("quick Create: %v", err)
	}
	sid2, _ := box2["session"].(map[string]any)["id"].(string)
	if err := db.QueryRow(`SELECT pace, difficulty FROM interview_sessions WHERE id=?`, sid2).Scan(&pace, &difficulty); err != nil {
		t.Fatal(err)
	}
	if math.Abs(pace-0.9) > 1e-9 || math.Abs(difficulty-0.1) > 1e-9 {
		t.Fatalf("新字段未优先: pace=%v difficulty=%v，期望 0.9/0.1", pace, difficulty)
	}
}

// 报告只带难度注解（原值 + 三档标签 + strict_scoring=false），不改分数。
func TestReportCarriesDifficultyAnnotation(t *testing.T) {
	svc, _ := createP0Svc(t)
	box, err := svc.Create("a1", "free", CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_a", Seat: "ruth",
		Difficulty: fptr(0.8),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid, _ := box["session"].(map[string]any)["id"].(string)
	sess, ok := svc.session("a1", sid)
	if !ok {
		t.Fatal("session 未读到")
	}
	rep := svc.buildReport("a1", sess)
	if math.Abs(rep["difficulty"].(float64)-0.8) > 1e-9 {
		t.Fatalf("report.difficulty = %v，期望 0.8", rep["difficulty"])
	}
	if rep["difficulty_label"] != "高强度" {
		t.Fatalf("report.difficulty_label = %v，期望 高强度", rep["difficulty_label"])
	}
	if rep["strict_scoring"] != false {
		t.Fatalf("report.strict_scoring = %v，期望 false（默认不改评分口径）", rep["strict_scoring"])
	}
	// 评分本体不受难度影响：只有 rubric 版本与 8 维，不出现“按难度改分”的字段。
	if rep["rubric"] != "rubric_v1" {
		t.Fatalf("rubric = %v，期望 rubric_v1", rep["rubric"])
	}
}
