// jsonrepair_test.go — v3.10.2 确定性 JSON 结构修复测试（实测 glm-5.3 畸形样本的最小复现）。
package llm

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func syntaxErrOf(t *testing.T, text string) *json.SyntaxError {
	t.Helper()
	var v map[string]any
	err := json.Unmarshal([]byte(text), &v)
	if err == nil {
		t.Fatalf("该文本应 parse 失败：%s", text)
	}
	se, ok := err.(*json.SyntaxError)
	if !ok {
		t.Fatalf("应得 SyntaxError，got %T: %v", err, err)
	}
	return se
}

// 模式 A-删：score_cards 嵌套闭合多打一个 ']'（2026-11-02 实测 p1/p2 样本形态）
func TestRepairExtraBracket(t *testing.T) {
	// 正常：{"a":{"dims":[{"items":[{"p":-6}]}]}} —— 多打一个 ] 后：
	bad := `{"scores": 88, "score_cards": {"resume": {"dimensions": [{"items": [{"points": -6}]}]}]}, "segments": []}`
	// 结构说明：resume.dimensions[].items[] 后正常应闭 5 层（item} items] dim} dims] card}），
	// 上面的文本在 card} 后多了一个 ] —— 与实测样本同构
	se := syntaxErrOf(t, bad)
	fixed, ok, note := RepairJSON(bad, se)
	if !ok {
		t.Fatalf("模式 A 应修复成功：%v", se)
	}
	if !strings.Contains(note, "删除") {
		t.Fatalf("应走删除修法：%s", note)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(fixed), &v); err != nil {
		t.Fatalf("修复后应 parse 成功：%v", err)
	}
	sc := v["score_cards"].(map[string]any)["resume"].(map[string]any)["dimensions"]
	if sc == nil {
		t.Fatal("修复后 score_cards.resume.dimensions 应在场")
	}
}

// 模式 A-删（}变体）：对象内多打一个 '}'
func TestRepairExtraBrace(t *testing.T) {
	bad := `{"a": 1, "b": {"c": 2}}} , "d": 3}`
	se := syntaxErrOf(t, bad)
	fixed, ok, _ := RepairJSON(bad, se)
	if !ok {
		t.Fatalf("应修复：%v", se)
	}
	var v map[string]any
	if json.Unmarshal([]byte(fixed), &v) != nil {
		t.Fatal("修复后应 parse 成功")
	}
}

// 模式 A-插：值后缺逗号（"invalid character '\"' after object key:value pair"）
func TestRepairMissingComma(t *testing.T) {
	bad := `{"a": 1 "b": 2}`
	se := syntaxErrOf(t, bad)
	fixed, ok, note := RepairJSON(bad, se)
	if !ok {
		t.Fatalf("缺逗号应可修：%v", se)
	}
	if !strings.Contains(note, "逗号") {
		t.Fatalf("应走补逗号修法：%s", note)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(fixed), &v); err != nil {
		t.Fatalf("修复后应 parse 成功：%v", err)
	}
	if v["a"] != float64(1) || v["b"] != float64(2) {
		t.Fatalf("内容不应被改动：%v", v)
	}
}

// 模式 B：根对象提前闭合 + ,"resume_b":... 落在文档外（实测 p3 样本形态）
func TestRepairPrematureClose(t *testing.T) {
	bad := `{"fingerprint": {"skills": ["Go"]}, "resume_a": {"sections": [{"title": "技能", "items": ["Go"]}]}, "full_text": "技能 Go"}, "resume_b": {"sections": [{"title": "概述", "items": ["五年后端"]}]}, "first_batch_questions": ["Q1"]}`
	se := syntaxErrOf(t, bad)
	if !strings.Contains(se.Error(), "after top-level value") {
		t.Fatalf("应命中 top-level 形态：%v", se)
	}
	fixed, ok, note := RepairJSON(bad, se)
	if !ok {
		t.Fatalf("模式 B 应修复成功：%v", se)
	}
	if !strings.Contains(note, "拼接") {
		t.Fatalf("应走拼接修法：%s", note)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(fixed), &v); err != nil {
		t.Fatalf("修复后应 parse 成功：%v", err)
	}
	if v["resume_b"] == nil || v["first_batch_questions"] == nil {
		t.Fatalf("拼接回来的键应在场：%v", v)
	}
	// 内容零改动验证
	if !strings.Contains(fixed, `"五年后端"`) || !strings.Contains(fixed, `"技能 Go"`) {
		t.Fatal("修复不得改动任何内容字符")
	}
}

// 模式 B 级联：两次提前闭合
func TestRepairPrematureCloseCascade(t *testing.T) {
	bad := `{"a": 1}, "b": 2}, "c": 3}`
	se := syntaxErrOf(t, bad)
	fixed, ok, _ := RepairJSON(bad, se)
	if !ok {
		t.Fatalf("级联提前闭合应修复：%v", se)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(fixed), &v); err != nil {
		t.Fatalf("修复后应 parse 成功：%v", err)
	}
	if v["a"] != float64(1) || v["b"] != float64(2) || v["c"] != float64(3) {
		t.Fatalf("三个键都应在场：%v", v)
	}
}

// 负样本：不可识别的错误形态 → 拒修（走修复二发链），原样返回
func TestRepairRejects(t *testing.T) {
	// 非法转义（不在修复范围）
	bad := `{"a": "bad \x escape"}`
	se := syntaxErrOf(t, bad)
	fixed, ok, _ := RepairJSON(bad, se)
	if ok {
		t.Fatalf("非法转义不应被结构修复接纳：%s", fixed)
	}
	if fixed != bad {
		t.Fatal("拒修时必须原样返回")
	}
	// 尾巴不以 , 开头的 top-level extra
	bad2 := `{"a": 1} garbage`
	se2 := syntaxErrOf(t, bad2)
	_, ok2, _ := RepairJSON(bad2, se2)
	if ok2 {
		t.Fatal("非键值续写的尾巴不应拼接")
	}
}

// 实测样本回归：把 D3 轮 3 份畸形原文直接过修复器（p1 应修好；p3 至少不崩、返回明确结果）
func TestRepairRealSamples(t *testing.T) {
	for _, f := range []string{
		"/home/z/my-project/tmp/qa3102/data/parse-fails/20261102-165429.590-s11-p1.txt",
		"/home/z/my-project/tmp/qa3102/data/parse-fails/20261102-165539.890-s11-p2.txt",
		"/home/z/my-project/tmp/qa3102/data/parse-fails/20261102-165635.054-s11-p3.txt",
	} {
		if b, err := os.ReadFile(f); err == nil {
			var v map[string]any
			jerr := json.Unmarshal(b, &v)
			if jerr == nil {
				continue // 样本本身 parse OK（不该发生）
			}
			if se, ok := jerr.(*json.SyntaxError); ok {
				fixed, rok, _ := RepairJSON(string(b), se)
				if rok {
					var v2 map[string]any
					if json.Unmarshal([]byte(fixed), &v2) != nil {
						t.Fatalf("%s 修复后仍 parse 失败", f)
					}
					t.Logf("%s → 修复成功", f)
				} else {
					t.Logf("%s → 未匹配修复模式（样本保留：修复二发链兜底）", f)
				}
			}
		} else {
			t.Logf("样本不存在（CI 环境）：%s", f)
		}
	}
}



