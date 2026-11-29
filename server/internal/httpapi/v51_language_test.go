package httpapi

import "testing"

// TestDiscoverySlotForLanguage r63：S51 多语言槽位选择（可扩展）：
// S51_<LANG> 存在则用；否则 zh→S51_ZH、其余→S51_EN；再缺回退语言中立的 S51。
func TestDiscoverySlotForLanguage(t *testing.T) {
	all := map[string]bool{"S51": true, "S51_EN": true, "S51_ZH": true, "S51_JA": true}
	existsAll := func(slot string) bool { return all[slot] }
	cases := []struct{ lang, want string }{
		{"en", "S51_EN"},
		{"zh", "S51_ZH"},
		{"zh-CN", "S51_ZH"},
		{"ja", "S51_JA"},
		{"ja-JP", "S51_JA"},
		{"es", "S51_EN"}, // 尚无 S51_ES → 回落英文
		{"", "S51"},      // 无语言 → 语言中立兜底
	}
	for _, tc := range cases {
		if got := discoverySlotForLanguage(tc.lang, existsAll); got != tc.want {
			t.Errorf("discoverySlotForLanguage(%q)=%q，期望 %q", tc.lang, got, tc.want)
		}
	}

	// 双语 prompt 全部缺失 → S51。
	none := func(string) bool { return false }
	for _, lang := range []string{"en", "zh", "ja"} {
		if got := discoverySlotForLanguage(lang, none); got != "S51" {
			t.Errorf("%s 槽位全缺时应回退 S51，实际 %q", lang, got)
		}
	}
	// 只有 S51_EN（尚未补 S51_ZH）：中文也回退语言中立的 S51，而不是英文。
	onlyEN := func(slot string) bool { return slot == "S51_EN" }
	if got := discoverySlotForLanguage("zh", onlyEN); got != "S51" {
		t.Errorf("中文缺少 S51_ZH 时应回退 S51，实际 %q", got)
	}
	if got := discoverySlotForLanguage("ja", onlyEN); got != "S51_EN" {
		t.Errorf("日文缺少 S51_JA 时应回退 S51_EN，实际 %q", got)
	}
}

// TestDiscoveryLanguageOfText r63：语言来源是简历原文（不新增 DB 查询）。
func TestDiscoveryLanguageOfText(t *testing.T) {
	cases := []struct{ text, want string }{
		{"", ""},
		{"Built Go services and led a team of 4.", "en"},
		{"张三\n教育背景\n示例大学 计算机科学学士\n用 Go 和 SQL 完成课程项目。", "zh"},
		{"山田太郎\n学歴\n東京大学 情報工学\nPythonでAPIを開発しました。", "ja"},
		{"김철수\n학력\n서울대학교 컴퓨터공학\nPython으로 API를 개발했습니다.", "ko"},
		{"Иван Петров\nОбразование\nМГУ, компьютерные науки", "ru"},
		{"Senior backend engineer. Built payments APIs for a fintech company.", "en"},
	}
	for _, tc := range cases {
		if got := discoveryLanguageOfText(tc.text); got != tc.want {
			t.Errorf("discoveryLanguageOfText(%.20q)=%q，期望 %q", tc.text, got, tc.want)
		}
	}
}

// TestDiscoverySlotForResumeUsesConfig r63：真实 config 下有 S51_EN/S51_ZH，英文/中文简历各选各的。
func TestDiscoverySlotForResumeUsesConfig(t *testing.T) {
	s, _ := testServer(t)
	cases := []struct{ resume, slot, lang string }{
		{"Built Go services and led a team of 4.", "S51_EN", "en"},
		{"张三\n教育背景\n示例大学 计算机科学学士\n用 Go 和 SQL 完成课程项目。", "S51_ZH", "zh"},
		{"", "S51", ""},
		{"山田太郎\n東京大学\nPythonでAPIを開発しました。", "S51_EN", "ja"}, // 暂无 S51_JA → 英文兜底
	}
	for _, tc := range cases {
		slot, lang := s.discoverySlotForResume(tc.resume)
		if slot != tc.slot || lang != tc.lang {
			t.Errorf("discoverySlotForResume(%.16q)=(%q,%q)，期望 (%q,%q)", tc.resume, slot, lang, tc.slot, tc.lang)
		}
	}
}

// TestPromptLineGroupingForNewSlots r63：S51_EN/ZH 归简历线；四个学生槽位归学生线。
func TestPromptLineGroupingForNewSlots(t *testing.T) {
	for _, slot := range []string{"S51", "S51_EN", "S51_ZH"} {
		if got := promptLineOf(slot, "config"); got != promptLineResume {
			t.Errorf("%s 应归简历线，实际 %q", slot, got)
		}
	}
	for _, slot := range []string{"P1_STUDENT_EN", "P2_STUDENT_EN", "P1_STUDENT_ZH", "P2_STUDENT_ZH"} {
		if got := promptLineOf(slot, "student"); got != promptLineStudent {
			t.Errorf("%s 应归学生线，实际 %q", slot, got)
		}
	}
}
