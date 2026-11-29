package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// r69：面试报告参考回答槽位 + 面试默认语速/沉默超时配置。
func TestInterviewReportSlotsAndDefaults(t *testing.T) {
	m, err := New(filepath.Join("..", "..", "config"))
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	iv := m.Server().Interview
	if iv.TTS.Speed != 0.77 {
		t.Fatalf("interview.tts.speed=%v，期望 0.77", iv.TTS.Speed)
	}
	if iv.IdlePromptSeconds != 20 || iv.IdleAbandonSeconds != 20 {
		t.Fatalf("idle 默认值=%d/%d，期望 20/20", iv.IdlePromptSeconds, iv.IdleAbandonSeconds)
	}
	for _, tc := range []struct{ slot, lang string }{
		{"INTERVIEW_REPORT_EN", "en"},
		{"INTERVIEW_REPORT_ZH", "zh"},
	} {
		sl := m.Slot(tc.slot)
		if sl == nil {
			t.Fatalf("%s 未注册", tc.slot)
		}
		if sl.Language != tc.lang || sl.Status != "active" {
			t.Fatalf("%s language=%q status=%q", tc.slot, sl.Language, sl.Status)
		}
		body := ""
		for _, sec := range sl.Sections {
			body += sec.Body + "\n"
		}
		for _, want := range []string{"reference_answer", "growth_advice", "${qa}", "${language}"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s 正文缺 %q", tc.slot, want)
			}
		}
	}
	for _, tc := range []struct{ id, slot string }{
		{"interview_report_en", "INTERVIEW_REPORT_EN"},
		{"interview_report_zh", "INTERVIEW_REPORT_ZH"},
	} {
		nd, ok := NodeDescByID(tc.id)
		if !ok {
			t.Fatalf("节点目录缺 %s", tc.id)
		}
		if nd.Slot != tc.slot || nd.Lane != "interview" || nd.Kind != "llm" || !nd.Wired {
			t.Fatalf("%s 节点属性不对: %+v", tc.id, nd)
		}
	}
}
