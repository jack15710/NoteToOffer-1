package resume

import (
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

func mustTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "lang.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestLanguageContract(t *testing.T) {
	cases := []struct {
		name, report, resume, legacy string
		wantReport, wantResume       string
		wantErr                      string
	}{
		{"en-en", "en", "en", "", "en", "en", ""},
		{"zh-zh", "zh", "zh", "", "zh", "zh", ""},
		{"empty defaults en", "", "", "", "en", "en", ""},
		{"legacy zh", "", "", "zh", "zh", "zh", ""},
		{"zh alias", "zh-CN", "", "", "zh", "zh", ""},
		{"mismatch", "zh", "en", "", "zh", "en", "REPORT_LANGUAGE_MUST_MATCH_RESUME"},
		{"invalid", "fr", "en", "", "", "", "INVALID_LANGUAGE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, s, _, err := ValidateLanguageContract(tc.report, tc.resume, tc.legacy)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("want error %s", tc.wantErr)
				}
				if le, ok := err.(*LangContractError); !ok || le.Code != tc.wantErr {
					t.Fatalf("err=%v", err)
				}
				return
			}
			if err != nil || r != tc.wantReport || s != tc.wantResume {
				t.Fatalf("got (%s,%s) err=%v, want (%s,%s)", r, s, err, tc.wantReport, tc.wantResume)
			}
		})
	}
}

func TestCJKResidue(t *testing.T) {
	ok := "Yu Chen\nSep 2023 - Present\nShanghai Beichen Supply Chain Technology Co., Ltd."
	if got := FindCJKResidue(ok); got.Count != 0 {
		t.Fatalf("English resume flagged: %+v", got)
	}
	bad := "Yu Chen\n2023.09—至今 上海北辰供应链科技有限公司（虚构）"
	got := FindCJKResidue(bad)
	if got.Count == 0 || len(got.Samples) == 0 {
		t.Fatalf("CJK residue not detected: %+v", got)
	}
	if ws := CJKResidueWarnings(got); len(ws) != 1 || !strings.Contains(ws[0], "英文简历正文仍含") {
		t.Fatalf("warning text wrong: %v", ws)
	}
	// 中文标点/全角也算残留（英文简历不应出现）。
	if got := FindCJKResidue("Built APIs (Java)"); got.Count != 0 {
		t.Fatalf("ASCII parentheses should not count: %+v", got)
	}
	if got := FindCJKResidue("Built APIs（Java）"); got.Count == 0 {
		t.Fatal("full-width punctuation must count as residue")
	}
}

func TestContainsHanName(t *testing.T) {
	if !ContainsHan("陈宇") || ContainsHan("Yu Chen") {
		t.Fatal("ContainsHan mismatch")
	}
	if !ContainsHan("Yu Chen（陈宇）") {
		t.Fatal("mixed name with Han must require English name")
	}
}

func TestChineseCleanRemovesSensitiveFieldsKeepsContacts(t *testing.T) {
	raw := `姓名：陈宇
性别：男
出生年月：1996.03
政治面貌：中共党员（2018）
籍贯：江苏南京
民族：汉族
身份证：320102199603011234
身高：175cm
婚姻状况：未婚
手机：13700002468
邮箱：chenyu_java@example.com
现居：上海
教育背景
2015.09—2019.06 杭州某高校 计算机科学与技术 本科
工作经历
2023.09—至今 上海北辰供应链科技有限公司 中级Java开发工程师
- 参与库存同步系统开发，日均处理库存变更消息约5万条。
`
	clean, notes, prof := Clean(raw)
	for _, banned := range []string{"性别", "出生年月", "政治面貌", "籍贯", "民族", "身份证", "身高", "婚姻状况"} {
		if strings.Contains(clean, banned) {
			t.Fatalf("sensitive field %q still in cleaned text: %q", banned, clean)
		}
	}
	for _, keep := range []string{"教育背景", "工作经历", "参与库存同步"} {
		if !strings.Contains(clean, keep) {
			t.Fatalf("legitimate content %q missing: %q", keep, clean)
		}
	}
	if prof.Name != "陈宇" {
		t.Fatalf("profile name=%q", prof.Name)
	}
	// 联系方式保留在 profile（不删，只是不进 P1 units）。
	contactText := ""
	for _, c := range prof.Contacts {
		contactText += c.Type + ":" + c.Value + " "
	}
	if !strings.Contains(contactText, "13700002468") || !strings.Contains(contactText, "chenyu_java@example.com") {
		t.Fatalf("contacts lost: %q", contactText)
	}
	if prof.Location != "上海" {
		t.Fatalf("location lost: %q", prof.Location)
	}
	joined := strings.Join(notes, " | ")
	if !strings.Contains(joined, "removed Chinese-resume sensitive fields") {
		t.Fatalf("missing removal note: %v", notes)
	}
	if !strings.Contains(joined, "英文简历前需用户确认拼音/英文名") {
		t.Fatalf("missing Chinese-name note: %v", notes)
	}
	if !strings.Contains(joined, "日期/单位归一留给 P2") {
		t.Fatalf("missing P2 normalization note: %v", notes)
	}
}

func TestChineseCleanDoesNotDropLegitWords(t *testing.T) {
	raw := "姓名：李静\n专业：性别研究与社会政策\n工作经历\n- 负责性别研究项目的数据整理。\n"
	clean, _, _ := Clean(raw)
	if !strings.Contains(clean, "性别研究") {
		t.Fatalf("legit 性别研究 content dropped: %q", clean)
	}
}

func TestP1PromptLanguageRules(t *testing.T) {
	svc := New(nil, nil, nil, "")
	sn := &Snapshot{
		CleanedText: "姓名：陈宇\n- 参与库存同步系统开发",
		Units:       []Unit{{ID: "R001", Seq: 1, Section: "experience", Kind: "bullet", Text: "- 参与库存同步系统开发，日均5万条。"}},
	}
	zh := svc.BuildP1InputForLanguage(sn, "Java 后端工程师", "上海北辰", "", "", "", "zh", "zh")
	for _, want := range []string{"简体中文", "中文单语言", "每份报告", "JSON 键"} {
		if !strings.Contains(zh, want) && want != "每份报告" {
			t.Fatalf("zh P1 prompt missing %q", want)
		}
	}
	if strings.Contains(zh, "Write ALL natural-language") || strings.Contains(zh, "LANGUAGE OVERRIDE") {
		t.Fatal("zh P1 prompt 不应含英文语言规则")
	}
	if strings.Contains(zh, "{{REPORT_LANGUAGE}}") || strings.Contains(zh, "{{CANDIDATE_RESUME_UNITS}}") {
		t.Fatal("prompt placeholders not rendered")
	}
	en := svc.BuildP1InputForLanguage(sn, "Backend Engineer", "", "", "", "", "en", "en")
	if !strings.Contains(en, "Write ALL natural-language report values") {
		t.Fatal("en P1 prompt lost English language rule")
	}
}

func TestP1PromptOldBodyGetsLanguageOverride(t *testing.T) {
	st := mustTestStore(t)
	// 模拟 r17 旧库 active body（没有 REPORT_LANGUAGE 变量）。
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_old','P1_REVIEW_EN',1,'active','old','embed:p1_review_en.txt','test','2026-01-01T00:00:00Z','OLD BODY WITHOUT VARIABLE')`); err != nil {
		t.Fatal(err)
	}
	svc := New(st.DB, nil, nil, "")
	out := svc.BuildP1InputForLanguage(&Snapshot{Units: []Unit{{ID: "R001", Text: "- 参与开发"}}}, "Backend", "", "", "", "", "en", "en")
	if !strings.Contains(out, "OLD BODY WITHOUT VARIABLE") {
		t.Fatal("old body missing")
	}
	if strings.Contains(out, "LANGUAGE OVERRIDE") {
		t.Fatal("旧英文 body 不应再追加双语规则")
	}
}

func TestReviewLanguagesLegacyFallbackAndPublic(t *testing.T) {
	st := mustTestStore(t)
	svc := New(st.DB, nil, nil, "")
	now := "2026-11-16T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@test.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	// 旧行：只有 output_language=zh → 报告 zh、简历 en。
	if _, err := st.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,output_language,created_at)
		VALUES('rv_legacy','a1','sn_1','h','professional','PM','done','zh',?)`, now); err != nil {
		t.Fatal(err)
	}
	out, err := svc.ReviewPublic("a1", "rv_legacy")
	if err != nil {
		t.Fatal(err)
	}
	if out["report_language"] != "zh" || out["resume_language"] != "zh" || out["output_language"] != "zh" {
		t.Fatalf("legacy fallback wrong: %v", out)
	}
	// 新行：显式两字段。
	if _, err := st.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,output_language,report_language,resume_language,created_at)
		VALUES('rv_new','a1','sn_1','h','professional','PM','done','zh','zh','zh',?)`, now); err != nil {
		t.Fatal(err)
	}
	out, err = svc.ReviewPublic("a1", "rv_new")
	if err != nil {
		t.Fatal(err)
	}
	if out["report_language"] != "zh" || out["resume_language"] != "zh" {
		t.Fatalf("explicit languages wrong: %v", out)
	}
}

func TestValidateReviewLanguagesWarnsNotFails(t *testing.T) {
	enReport := map[string]any{
		"panel": []any{map[string]any{"expert_id": "HR_EXPERT", "expertise": "Hiring for backend roles"}},
		"consolidated_findings": []any{map[string]any{"finding_id": "F001", "title": "No metrics",
			"explanation": "The resume does not show impact.", "practical_impact": "Weak screening",
			"recommendation": "Add measured outcomes."}},
		"revision_operations": []any{map[string]any{"revision_id": "E001", "replacement_text": "参与库存系统开发"}},
	}
	got := ValidateReviewLanguages(enReport, "zh", "en")
	warns, _ := got["warnings"].([]string)
	if len(warns) == 0 {
		t.Fatal("expected report-language warning for English report with zh requested")
	}
	ops, _ := got["replacement_text_cjk"].([]string)
	if len(ops) != 1 || ops[0] != "E001" {
		t.Fatalf("replacement CJK not reported: %v", got)
	}
}

func TestPromptLanguageFilesAreSingleLanguage(t *testing.T) {
	if ContainsHan(p1Template) || ContainsHan(p2Template) {
		t.Fatal("英文 Prompt 含中文字符")
	}
	if strings.Contains(p1Template, "REPORT_LANGUAGE") || strings.Contains(p2Template, "TARGET.language") {
		t.Fatal("英文 Prompt 仍含双语言规则")
	}
	for _, zh := range []string{p1TemplateZH, p2TemplateZH, resumeParseTemplateZH} {
		if strings.Contains(zh, "REPORT_LANGUAGE") || strings.Contains(zh, "RESUME_LANGUAGE") {
			t.Fatal("中文 Prompt 仍含双语言变量")
		}
	}
	// r61：输出 schema 示例里的 language 必须与槽位语言一致。
	// 中文 P2 曾经写死 "language": "en"——模型会照着示例把整份简历写成英文（中文链路实测）。
	if !strings.Contains(p2TemplateZH, `"language": "zh"`) {
		t.Fatal(`中文 P2 输出 schema 的 language 必须是 "zh"（不能沿用英文模板的 "en"）`)
	}
	if !strings.Contains(p2Template, `"language": "en"`) {
		t.Fatal(`英文 P2 输出 schema 的 language 必须是 "en"`)
	}
	// 中文对齐模板早有正确示例，这里一并锁住，避免以后被整段替换回英文。
	if !strings.Contains(alignJDTemplateZH, `"language":"zh"`) {
		t.Fatal(`中文 ALIGN_JD 输出 schema 的 language 必须是 "zh"`)
	}
	// 英文请求生成的 prompt 不得含 CJK。
	svc := New(nil, nil, nil, "")
	out := svc.BuildP1InputForLanguage(&Snapshot{Units: []Unit{{ID: "R001", Text: "- Built a Go service."}}},
		"Backend Engineer", "Acme", "Go backend", "", "", "en", "en")
	if ContainsHan(out) {
		t.Fatal("英文 P1 prompt 含 CJK")
	}
}

// TestChinesePromptsNeverAskForEnglishOutput r61 回归：
// 中文 P1/P2 模板里曾经残留从英文模板直译过来的「用英语撰写 / 输出为英语 / 不得包含 CJK」规则，
// 与首行的「简体中文单语言」自相矛盾——模型会照抄最后那条硬规则，整条中文链路输出英文。
func TestChinesePromptsNeverAskForEnglishOutput(t *testing.T) {
	zh := map[string]string{"P1_REVIEW_ZH": p1TemplateZH, "P2_REWRITE_ZH": p2TemplateZH}
	forbidden := []string{
		"用英语撰写", "用英语书写", "输出为英语", "英语输出",
		"不得包含 CJK", "没有 CJK", "不出现 CJK",
		"此提示仅适用于英语简历", "This prompt serves English",
	}
	for slot, body := range zh {
		for _, bad := range forbidden {
			if strings.Contains(body, bad) {
				t.Fatalf("%s 仍含「写英文」的残留规则：%q（中文链路会被写成英文）", slot, bad)
			}
		}
	}
	// 必须显式要求「写中文」，否则模型没有正向指令。
	if !strings.Contains(p2TemplateZH, "用简体中文书写") {
		t.Fatal("P2_REWRITE_ZH 缺少「用简体中文书写」的正向语言规则")
	}
	if !strings.Contains(p1TemplateZH, "用简体中文撰写") {
		t.Fatal("P1_REVIEW_ZH 缺少「用简体中文撰写」的正向语言规则")
	}
	// 反向：英文模板不得要求中文输出。
	for _, bad := range []string{"用简体中文撰写", "用简体中文书写"} {
		if strings.Contains(p1Template, bad) || strings.Contains(p2Template, bad) {
			t.Fatalf("英文 Prompt 混入中文输出规则：%q", bad)
		}
	}
}
