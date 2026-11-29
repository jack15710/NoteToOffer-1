// report_reference.go — 面试报告 A4：为每一道题生成「参考回答 + 能力积累建议」。
//
// 用户拍板（r69）：
//   - 报告 answers[] 每题必须有 question / answer（完整，不截 60 字）/ score /
//     reference_answer / growth_advice；
//   - Finish 后一次调用新槽位 INTERVIEW_REPORT_EN/ZH，对**所有题**生成参考回答与建议；
//   - 调用失败只降级（两字段置空 + warning），绝不影响报告生成；
//   - 无总超时（流式纪律：只有 LLM 层断流 60s 才失败）。
package interview

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"pivotpath/server/internal/llm"
)

const interviewReportMaxTokens = 4000

// InterviewReportSlotForLanguage 报告语言 → 槽位（en/zh 单语言）。
func InterviewReportSlotForLanguage(lang string) string {
	if lang == "zh" {
		return "INTERVIEW_REPORT_ZH"
	}
	return "INTERVIEW_REPORT_EN"
}

// reportLanguageOf 报告语言启发：题目/回答里出现汉字 → zh，否则 en。
func reportLanguageOf(turns []turnRow) string {
	for _, t := range turns {
		if containsHan(t.Question) || containsHan(t.Answer) {
			return "zh"
		}
	}
	return "en"
}

func containsHan(s string) bool {
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

// referenceAnswer 单题参考回答 + 建议。
type referenceAnswer struct {
	Qid             string
	ReferenceAnswer string
	GrowthAdvice    string
	Score           float64
	Comment         string
}

// generateReferenceAnswers 调一次报告槽位，为所有题生成参考回答与成长建议。
// 返回 qid → referenceAnswer（失败返回空 map + warning，不阻塞报告）。
func (s *Service) generateReferenceAnswers(accountID string, sess sessRow, turns []turnRow) (map[string]referenceAnswer, []string) {
	out := map[string]referenceAnswer{}
	if len(turns) == 0 {
		return out, nil
	}
	if s.LLM == nil && s.reportLLM == nil {
		return out, []string{"interview_report_skipped: llm unavailable"}
	}
	lang := strings.ToLower(strings.TrimSpace(sess.QuestionLanguage))
	if lang != "zh" && lang != "en" {
		lang = reportLanguageOf(turns)
	}
	slot := InterviewReportSlotForLanguage(lang)
	if s.Cfg == nil || s.Cfg.Slot(slot) == nil {
		log.Printf("[interview] report slot=%s 未配置，降级（参考答案/建议置空）", slot)
		return out, []string{"interview_report_skipped: slot " + slot + " not configured"}
	}
	qa := make([]any, 0, len(turns))
	for _, t := range turns {
		if strings.TrimSpace(t.Question) == "" {
			continue
		}
		qa = append(qa, map[string]any{
			"qid": t.Qid, "question": t.Question, "answer": t.Answer, "score": t.Score,
		})
	}
	if len(qa) == 0 {
		return out, nil
	}
	sl := s.Cfg.Slot(slot)
	prompt := llm.Assemble(sl, s.Cfg, map[string]string{
		"position": sanitizePromptText(sess.Direction),
		"language": lang,
		"qa":       sanitizePromptText(mustJSON(qa)),
	})
	// 流式纪律：不设总超时（只有断流 60s 判失败）；报告已入库前失败也只降级。
	var text string
	var err error
	if s.reportLLM != nil {
		text, err = s.reportLLM(context.Background(), accountID, slot, prompt, interviewReportMaxTokens)
	} else {
		var resp llm.Resp
		resp, err = s.LLM.CompleteText(context.Background(), accountID, slot, "", prompt, interviewReportMaxTokens, 0.3)
		text = resp.Text
	}
	if err != nil {
		log.Printf("[interview] report slot=%s 调用失败，降级: %v", slot, err)
		return out, []string{"interview_report_llm_failed: " + err.Error()}
	}
	parsed, perr := parseJSONMap(text)
	if perr != nil {
		log.Printf("[interview] report slot=%s 输出非法 JSON，降级: %v", slot, perr)
		return out, []string{"interview_report_invalid_json: " + perr.Error()}
	}
	for _, x := range asAnySlice(parsed["answers"]) {
		m, _ := x.(map[string]any)
		if m == nil {
			continue
		}
		qid := strings.TrimSpace(asString(m["qid"]))
		if qid == "" {
			continue
		}
		out[qid] = referenceAnswer{
			Qid:             qid,
			ReferenceAnswer: strings.TrimSpace(asString(m["reference_answer"])),
			GrowthAdvice:    strings.TrimSpace(asString(m["growth_advice"])),
			Score:           asFloat(m["score"]),
			Comment:         strings.TrimSpace(asString(m["comment"])),
		}
	}
	warns := []string{}
	for _, t := range turns {
		if strings.TrimSpace(t.Question) == "" {
			continue
		}
		if _, ok := out[t.Qid]; !ok {
			warns = append(warns, "interview_report_missing_qid: "+t.Qid)
		}
	}
	return out, warns
}

// sanitizePromptText 防 prompt 注入：闭合标签转义（与 resume 的 sanitize 同口径的轻量版）。
func sanitizePromptText(s string) string {
	for _, tag := range []string{"QA", "POSITION", "LANGUAGE"} {
		s = strings.ReplaceAll(s, "</"+tag+">", "&lt;/"+tag+">")
	}
	return s
}

/* ---------- 轻量 JSON 工具（避免把 jsonout 引入面试包） ---------- */

func parseJSONMap(text string) (map[string]any, error) {
	t := strings.TrimSpace(text)
	if i := strings.Index(t, "```"); i >= 0 {
		t = t[i+3:]
		if j := strings.Index(t, "```"); j >= 0 {
			t = t[:j]
		}
	}
	start, end := strings.Index(t, "{"), strings.LastIndex(t, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("no JSON object")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(t[start:end+1]), &m); err != nil {
		return nil, err
	}
	return m, nil
}

func asAnySlice(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

func asFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		var f float64
		_, _ = fmt.Sscanf(x, "%f", &f)
		return f
	}
	return 0
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}
