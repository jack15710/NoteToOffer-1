package studentresume

import (
	"strings"
	"testing"
)

// TestStudentSlotForLanguage r63：学生线按简历语言选 P1/P2 槽位（zh→ZH、en→EN）。
func TestStudentSlotForLanguage(t *testing.T) {
	cases := []struct {
		lang, p1, p2 string
	}{
		{"en", "P1_STUDENT_EN", "P2_STUDENT_EN"},
		{"zh", "P1_STUDENT_ZH", "P2_STUDENT_ZH"},
		{"", "P1_STUDENT_EN", "P2_STUDENT_EN"},   // 旧行缺语言 → en
		{"fr", "P1_STUDENT_EN", "P2_STUDENT_EN"}, // 学生线只支持 en/zh；未知按 en
	}
	for _, tc := range cases {
		if got := ReviewSlotForLanguage(tc.lang); got != tc.p1 {
			t.Errorf("ReviewSlotForLanguage(%q)=%q，期望 %q", tc.lang, got, tc.p1)
		}
		if got := RewriteSlotForLanguage(tc.lang); got != tc.p2 {
			t.Errorf("RewriteSlotForLanguage(%q)=%q，期望 %q", tc.lang, got, tc.p2)
		}
	}
}

// TestStudentSlotFallbackToProfessional r63：学生槽位缺失时回退专业线（不阻塞链路）。
func TestStudentSlotFallbackToProfessional(t *testing.T) {
	missing := func(string) bool { return false }
	if got := reviewSlotForLanguage("en", missing); got != "P1_REVIEW_EN" {
		t.Errorf("en 学生 P1 缺失应回退 P1_REVIEW_EN，实际 %q", got)
	}
	if got := reviewSlotForLanguage("zh", missing); got != "P1_REVIEW_ZH" {
		t.Errorf("zh 学生 P1 缺失应回退 P1_REVIEW_ZH，实际 %q", got)
	}
	if got := rewriteSlotForLanguage("en", missing); got != "P2_REWRITE_EN" {
		t.Errorf("en 学生 P2 缺失应回退 P2_REWRITE_EN，实际 %q", got)
	}
	if got := rewriteSlotForLanguage("zh", missing); got != "P2_REWRITE_ZH" {
		t.Errorf("zh 学生 P2 缺失应回退 P2_REWRITE_ZH，实际 %q", got)
	}
}

// TestStudentPromptSlotsLanguageAndBody r63：四个学生槽位都注册 embed、标对 language、正文非空。
func TestStudentPromptSlotsLanguageAndBody(t *testing.T) {
	want := map[string]string{
		"P1_STUDENT_EN": "en", "P2_STUDENT_EN": "en",
		"P1_STUDENT_ZH": "zh", "P2_STUDENT_ZH": "zh",
	}
	seen := map[string]PromptSlot{}
	for _, p := range PromptSlots() {
		seen[p.Slot] = p
	}
	for slot, lang := range want {
		p, ok := seen[slot]
		if !ok {
			t.Fatalf("学生槽位 %s 未注册", slot)
		}
		if p.Language != lang {
			t.Errorf("%s language=%q，期望 %q", slot, p.Language, lang)
		}
		if !strings.Contains(p.Source, "embed:") {
			t.Errorf("%s source=%q，期望 embed 默认正文", slot, p.Source)
		}
		body, ok := DefaultBody(slot)
		if !ok || strings.TrimSpace(body) == "" {
			t.Errorf("%s DefaultBody 为空", slot)
		}
		if len(body) < 1000 {
			t.Errorf("%s 正文只有 %d 字节，疑似空模板", slot, len(body))
		}
	}
	if _, ok := DefaultBody("P1_STUDENT_ZH"); !ok {
		t.Fatal("P1_STUDENT_ZH DefaultBody 未注册")
	}
	if !strings.Contains(seen["P1_STUDENT_ZH"].Body, "学生简历评审版") {
		t.Fatal("P1_STUDENT_ZH 不是中文学生评审模板")
	}
	if !strings.Contains(seen["P2_STUDENT_ZH"].Body, `"language": "zh"`) {
		t.Fatal("P2_STUDENT_ZH 输出 schema 的 language 必须是 zh")
	}
	if strings.Contains(seen["P2_STUDENT_ZH"].Body, "work_authorization") {
		t.Fatal("P2_STUDENT_ZH 不应包含专业线的 work_authorization 字段")
	}
}

// TestStudentZhPromptsNeverAskForEnglish r63：中文学生模板不得残留「用英语写 / 输出为英语」
// （r61 中文专业线踩过同坑：模板自相矛盾会把整份中文简历带成英文）。
func TestStudentZhPromptsNeverAskForEnglish(t *testing.T) {
	for _, slot := range []string{"P1_STUDENT_ZH", "P2_STUDENT_ZH"} {
		body, _ := DefaultBody(slot)
		for _, bad := range []string{"都是英语", "用英语撰写", "用英语书写", "输出为英语", "不得包含 CJK", `"language": "en"`} {
			if strings.Contains(body, bad) {
				t.Errorf("%s 仍含英文输出残留：%q", slot, bad)
			}
		}
		if !strings.Contains(body, "简体中文") {
			t.Errorf("%s 未声明简体中文输出", slot)
		}
	}
}

// TestEnsurePromptSlotsSeedsZhSlots r63：启动 seed 必须注册中文学生槽位（后台可见、可热改）。
func TestEnsurePromptSlotsSeedsZhSlots(t *testing.T) {
	svc, _ := newTestService(t)
	for _, slot := range []string{"P1_STUDENT_ZH", "P2_STUDENT_ZH"} {
		var n int
		if err := svc.DB.QueryRow(`SELECT COUNT(*) FROM prompt_versions WHERE slot=? AND status='active'`, slot).Scan(&n); err != nil {
			t.Fatalf("%s 查询失败: %v", slot, err)
		}
		if n != 1 {
			t.Fatalf("%s active 版本数=%d，期望 1（启动 seed）", slot, n)
		}
	}
	for _, slot := range []string{"P1_STUDENT_EN", "P2_STUDENT_EN", "P1_STUDENT_ZH", "P2_STUDENT_ZH"} {
		if _, ok := DefaultBody(slot); !ok {
			t.Fatalf("%s DefaultBody 缺失", slot)
		}
	}
}
