package contentintel

import (
	"strings"
	"testing"
)

// v9.15.2（ADMIN-CONSOLE-FINAL-REQUIREMENT §7）：默认 3 个 RSS = r/college、r/cscareerquestions、
// r/EngineeringStudents；F5Bot 邮件监控 5 个关键词作为互补真实来源（不依赖用户创建 Reddit App）。
func TestRecommendedSourcesAreThreeRSS(t *testing.T) {
	srcs := RecommendedSources()
	if len(srcs) != 3 {
		t.Fatalf("默认 RSS 应 3 个，got %d", len(srcs))
	}
	want := map[string]bool{"r/college": false, "r/cscareerquestions": false, "r/EngineeringStudents": false}
	for _, s := range srcs {
		if s.Type != "reddit_rss" {
			t.Fatalf("默认来源必须 reddit_rss：%+v", s)
		}
		if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.URL) == "" {
			t.Fatalf("推荐来源字段不完整：%+v", s)
		}
		if _, ok := want[s.URL]; ok {
			want[s.URL] = true
		}
	}
	for k, found := range want {
		if !found {
			t.Errorf("缺默认 RSS：%s", k)
		}
	}
}

func TestF5BotKeywordsFive(t *testing.T) {
	if len(F5BotKeywords) != 5 {
		t.Fatalf("F5Bot 关键词应 5 个，got %d", len(F5BotKeywords))
	}
	if strings.TrimSpace(F5BotMailbox()) == "" {
		t.Fatal("F5Bot 邮箱不应为空")
	}
}
