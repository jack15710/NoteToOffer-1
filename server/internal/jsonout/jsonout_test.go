package jsonout

import (
	"encoding/json"
	"strings"
	"testing"
)

// ① 严格：正常单对象 + 多个顶层对象合并（模型把根对象拆成两段）。
func TestParseStrictAndMerged(t *testing.T) {
	m, rep, err := Parse(`{"schema_version":"4.3","panel":[1,2,3,4,5]}`, []string{"schema_version", "panel"})
	if err != nil || rep.Level != LevelStrict || rep.NeedRetry {
		t.Fatalf("严格解析应直接成功: %v %+v %v", m, rep, err)
	}
	if len(m) != 2 {
		t.Fatalf("字段丢失: %v", m)
	}

	// 两个顶层对象：第二个补缺第一个没有的键（先出现者优先）
	two := `{"schema_version":"4.3","panel":[1,2,3,4,5],"synthesis":{"a":1}}` +
		`{"synthesis":{"b":2},"revision_operations":[{"revision_id":"E001"}]}`
	m2, rep2, err := Parse(two, []string{"schema_version", "panel", "synthesis", "revision_operations"})
	if err != nil {
		t.Fatalf("多对象合并应成功: %v", err)
	}
	if rep2.Level != LevelStrict || rep2.Objects != 2 || rep2.NeedRetry {
		t.Fatalf("应识别为 2 个顶层对象合并: %+v", rep2)
	}
	sy, _ := m2["synthesis"].(map[string]any)
	if sy["a"] == nil || sy["b"] == nil {
		t.Fatalf("嵌套对象应递归合并，实际 %v", sy)
	}
}

// ② 分隔符级畸形：多余闭合符 / 缺逗号 → 确定性修复即可，不需宽容解析、不需重发。
func TestParseRepairStructural(t *testing.T) {
	broken := `{"schema_version":"4.3","panel":[1,2,3,4,5]]}`
	m, rep, err := Parse(broken, []string{"schema_version", "panel"})
	if err != nil {
		t.Fatalf("结构修复应救回: %v", err)
	}
	if rep.NeedRetry {
		t.Fatalf("字段齐全时不应要求重发: %+v", rep)
	}
	if rep.Level != LevelRepaired && rep.Level != LevelLenient {
		t.Fatalf("应走修复/宽容级，实际 %s", rep.Level)
	}
	if len(m["panel"].([]any)) != 5 {
		t.Fatalf("panel 内容损坏: %v", m["panel"])
	}
}

// ③ 字符串未闭合（r61 真实 P1 失败形态）：宽容解析要救回前缀，但必须标记 Truncated
// （r61d：半截值不能当成功交付；P1 报告类调用方仍按原策略不因截断重发）。
func TestParseLenientUnterminatedString(t *testing.T) {
	broken := `{"schema_version":"4.3","panel":[1,2,3,4,5],"synthesis":{"overall_recommendation":"advance_with` // 字符串在 EOF 处未闭合
	m, rep, err := Parse(broken, []string{"schema_version", "panel", "synthesis"})
	if err != nil {
		t.Fatalf("未闭合字符串应被宽容解析救回: %v", err)
	}
	if !rep.Truncated {
		t.Fatalf("EOF 时字符串未闭合必须标记 Truncated: %+v", rep)
	}
	if rep.NeedRetry || len(rep.Missing) > 0 {
		t.Fatalf("必需字段都在，P1 报告类不应因截断重发: %+v", rep)
	}
	sy, _ := m["synthesis"].(map[string]any)
	if !strings.HasPrefix(str(sy["overall_recommendation"]), "advance_with") {
		t.Fatalf("未闭合字符串应保留原文前缀: %v", sy)
	}
}

// ③' 完整内容不得误报 Truncated（含根对象已闭合 + 尾部解释文字里有未配对引号的真实形态）。
func TestParseCompleteNotTruncated(t *testing.T) {
	m, rep, err := Parse(`{"schema_version":"4.3","note":"all done with an escaped \"quote\" inside"}`, []string{"schema_version", "note"})
	if err != nil || rep.Truncated || rep.NeedRetry {
		t.Fatalf("完整 JSON 不应标记截断: err=%v %+v", err, rep)
	}
	if !strings.Contains(str(m["note"]), `escaped "quote" inside`) {
		t.Fatalf("转义引号解析错误: %v", m["note"])
	}
	// 根对象闭合后的散文（甚至带未闭合引号）不是 JSON 截断。
	_, rep2, err := Parse(`{"schema_version":"4.3"} 说明：模型后面还会补一句 "half sentence`, []string{"schema_version"})
	if err != nil || rep2.Truncated {
		t.Fatalf("尾部散文不应误判截断: err=%v %+v", err, rep2)
	}
}

// ③” 合法 P2 JSON 在最后一个 bullet 字符串中间截断：宽容解析仍返回 resume，
// 但必须标记 Truncated=true，让交付路径（P2/variant/tailor）据此重发而不是交付半截词。
func TestParseP2TruncatedInLastBullet(t *testing.T) {
	full := `{"schema_version":"4.3","status":"ok","resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[],"links":[]},"sections":[{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt checkout, cutting p99 latency by 40 percent."},{"text":"Designed inventory reservation system handling 50,000 orders per day."}]}]}]},"applied_operations":[],"dropped_units":[],"warnings":[]}`
	cut := strings.Index(full, "Designed inventory") + len("Designed inventory reservation sys")
	broken := full[:cut]

	m, rep, err := Parse(broken, []string{"resume"})
	if err != nil {
		t.Fatalf("合法 P2 截断应被宽容解析救回（再由调用方重发）: %v", err)
	}
	if !rep.Truncated {
		t.Fatalf("P2 最后一个 bullet 被截断必须标记 Truncated: %+v", rep)
	}
	if rep.NeedRetry {
		t.Fatalf("resume 字段已拿到，NeedRetry 不应被截断强行打开（P1 兼容）: %+v", rep)
	}
	if _, ok := m["resume"].(map[string]any); !ok {
		t.Fatalf("宽容解析应拿到 resume 对象: %v", m)
	}
	// 反证：完整 JSON 不标记截断。
	if _, repOK, err := Parse(full, []string{"resume"}); err != nil || repOK.Truncated {
		t.Fatalf("完整 P2 JSON 不应标记截断: err=%v %+v", err, repOK)
	}
}

// ④ 字段级宽提取：结构整体不可解析，但必需字段能单独抓到（不编造，值来自原文）。
func TestParseFieldExtraction(t *testing.T) {
	// 真实形态：正文里先有一个能独立解析的小对象，真正的根对象被截断（panel 数组没闭合）
	broken := "模型先在正文里解释了一堆：好的，这里是结果。\n" +
		`{"note":"预览片段"} 然后是正式输出：` +
		`"schema_version": "4.3", "panel": [ {"seat":"HR_EXPERT"}, {"seat":"AI_SCREENING_EXPERT"`
	m, rep, err := Parse(broken, []string{"schema_version", "panel"})
	if err != nil {
		t.Fatalf("字段级提取应拿到关键字段: %v", err)
	}
	if rep.Level != LevelFields {
		t.Fatalf("应走字段级，实际 %s（note=%s）", rep.Level, rep.Note)
	}
	if got := m["schema_version"]; got != "4.3" {
		t.Fatalf("schema_version 提取错: %v", got)
	}
	if p, ok := m["panel"].([]any); !ok || len(p) != 2 {
		t.Fatalf("panel 应提取到 2 项: %v", m["panel"])
	}
	if rep.NeedRetry {
		t.Fatalf("必需字段已齐，不应重发: %+v", rep)
	}
}

// ⑤ 只有必需字段真的拿不到时，才允许调用方重发。
func TestParseNeedRetryOnlyWhenRequiredMissing(t *testing.T) {
	broken := `{"schema_version":"4.3"` // 只有 schema_version，缺 panel/synthesis
	m, rep, err := Parse(broken, []string{"schema_version", "panel", "synthesis"})
	if err != nil {
		t.Fatalf("能拿到部分字段时不应直接报错: %v", err)
	}
	if m["schema_version"] != "4.3" {
		t.Fatalf("已拿到的字段不该丢: %v", m)
	}
	if !rep.NeedRetry {
		t.Fatalf("缺必需字段时应标记需要重发: %+v", rep)
	}
	if strings.Join(rep.Missing, ",") != "panel,synthesis" {
		t.Fatalf("Missing 列表不对: %v", rep.Missing)
	}
}

// ⑥ 纯垃圾：解析不出来 → 返回 error（调用方必须重发/失败），不伪造对象。
func TestParseGarbageFails(t *testing.T) {
	if _, _, err := Parse("抱歉，我无法完成这个请求。", []string{"schema_version"}); err == nil {
		t.Fatal("垃圾输入应报错，不能伪造空对象")
	}
}

// ⑦ 字段提取不得臆造内容：原文没有的键不能凭空出现。
func TestFieldExtractionNoInvention(t *testing.T) {
	m, rep, _ := Parse(`"schema_version": "4.3"`, []string{"schema_version", "panel"})
	if _, exists := m["panel"]; exists {
		t.Fatal("原文没有 panel，不得虚构")
	}
	if !rep.NeedRetry {
		t.Fatal("缺 panel 应标记重发")
	}
	// 值必须能被 JSON round-trip（保证是模型原文，不是拼接垃圾）
	if b, err := json.Marshal(m); err != nil {
		t.Fatalf("提取结果应可序列化: %v", err)
	} else if !strings.Contains(string(b), "4.3") {
		t.Fatalf("提取结果丢了原文值: %s", b)
	}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// r63c（审查 P2-10）：多个顶层对象时，不能让「示例对象」盖住正文答案。
// 根对象 = 命中 required 最多/体量最大者；其它对象只补缺键。
func TestParseMultiObjectPrefersRequiredRootOverExample(t *testing.T) {
	text := `示例：{"note":"preview","panel":["example"],"a":1,"b":2,"c":3,"d":4,"e":5} ` +
		`正式结果：{"schema_version":"4.3","panel":[{"expert_id":"REAL"}],"synthesis":{"overall_recommendation":"real"}}`
	m, rep, err := Parse(text, []string{"schema_version", "panel", "synthesis"})
	if err != nil {
		t.Fatalf("应解析出对象: %v", err)
	}
	if rep.Level != LevelStrict || rep.Objects != 2 {
		t.Fatalf("应识别 2 个顶层对象（strict），实际 %+v", rep)
	}
	panel, _ := m["panel"].([]any)
	if len(panel) != 1 || str(strMapForTest(panel[0])["expert_id"]) != "REAL" {
		t.Fatalf("正文 panel 被示例对象盖住: %v", m["panel"])
	}
	if _, ok := m["schema_version"]; !ok {
		t.Fatalf("正文对象的键丢失: %v", m)
	}
	if _, ok := m["note"]; !ok {
		t.Fatalf("示例对象的缺键应被补进合并结果: %v", m)
	}
}

// r63c（审查 P2-11）：字段级宽提取只认根对象第一层，嵌套同名键不得当必需字段。
func TestFieldExtractionIgnoresNestedKeys(t *testing.T) {
	text := `{"schema_version":"4.3","outer":{"panel":["nested-example"]}}`
	if fields, got := extractFields(text, []string{"schema_version", "panel"}); len(got) != 1 || fields["panel"] != nil {
		t.Fatalf("嵌套 panel 不应被字段级提取: got=%v fields=%v", got, fields)
	}
	m, rep, err := Parse(text, []string{"schema_version", "panel"})
	if err != nil {
		t.Fatalf("能解析对象时不应报错: %v", err)
	}
	if _, ok := m["panel"]; ok {
		t.Fatalf("顶层不应出现 panel（只有嵌套）: %v", m)
	}
	if !rep.NeedRetry || strings.Join(rep.Missing, ",") != "panel" {
		t.Fatalf("缺少顶层 panel 应标记重发: %+v", rep)
	}
}

// r63c（审查 P2-18）：根是数组时必须显式报错，不能静默返回数组第一个元素。
func TestParseRejectsRootArray(t *testing.T) {
	for _, text := range []string{
		`[{"panel":[{"expert_id":"REAL"}]}]`,
		"```json\n[{\"panel\":[1]}]\n```",
	} {
		if _, _, err := Parse(text, []string{"panel"}); err == nil {
			t.Fatalf("根数组应报错（不能静默取首元素）: %s", text)
		}
	}
	// 即使 required 为空，也不做隐式数组 unwrap（所有调用方都期望对象）。
	if _, _, err := Parse(`[{"panel":[1]}]`, nil); err == nil {
		t.Fatal("required=nil 时根数组也应显式报错")
	}
}

func strMapForTest(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
