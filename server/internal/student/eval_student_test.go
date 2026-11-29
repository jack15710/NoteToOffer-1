package student

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 30 条学生样例的离线规则评测（W4 评测集）。
// 数据集：qa/prompt-eval/student_samples.json（10 无实习 / 5 转专业 / 5 国际 / 5 低 GPA / 5 活动选择）。
// 说明：M0 的方向/路径/课程/教练引擎是确定性的（LLM 可选、失败回落），所以这里评的是
// 「学生可见输出的硬约束」——cohort 闸门、引用学生输入、每学期上限、课程 4–8 不覆盖、
// 活动教练不承诺 offer、低 GPA 不自动隐藏。接上 LLM 后同一份样例可再评 reasons 引用率与幻觉率。

type evalSample struct {
	ID              string   `json:"id"`
	Category        string   `json:"category"`
	Major           string   `json:"major"`
	School          string   `json:"school"`
	GradYear        int      `json:"grad_year"`
	GradTerm        string   `json:"grad_term"`
	IsInternational bool     `json:"is_international"`
	GPA             string   `json:"gpa"`
	MajorGPA        string   `json:"major_gpa"`
	Brags           []string `json:"brags"`
	TargetDirection string   `json:"target_direction"`
	Activity        struct {
		Activity  string `json:"activity"`
		Type      string `json:"type"`
		Hours     int    `json:"hours"`
		Direction string `json:"direction"`
	} `json:"activity"`
	SeedCohort string `json:"seed_cohort"` // none | big | small
	Expect     struct {
		CohortAvailable bool `json:"cohort_available"`
	} `json:"expect"`
}

type evalSet struct {
	Version string        `json:"version"`
	Rubric  map[string][]string `json:"rubric"`
	Samples []evalSample  `json:"samples"`
}

func loadEvalSet(t *testing.T) *evalSet {
	t.Helper()
	path := filepath.Join("..", "..", "..", "qa", "prompt-eval", "student_samples.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取评测集失败 %s: %v", path, err)
	}
	var set evalSet
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatalf("评测集 JSON 不合法: %v", err)
	}
	return &set
}

// TestStudentPromptEvalSet 30 条样例全量跑规则 rubric。
func TestStudentPromptEvalSet(t *testing.T) {
	set := loadEvalSet(t)
	if len(set.Samples) != 30 {
		t.Fatalf("评测集应为 30 条，实际 %d", len(set.Samples))
	}
	byCat := map[string]int{}
	for _, s := range set.Samples {
		byCat[s.Category]++
	}
	want := map[string]int{"no_internship": 10, "career_switch": 5, "international": 5, "low_gpa": 5, "activity_choice": 5}
	for k, n := range want {
		if byCat[k] != n {
			t.Fatalf("分类 %s 应 %d 条，实际 %d", k, n, byCat[k])
		}
	}

	promptDir := filepath.Join("..", "..", "config", "prompts")
	assertPromptStudentSections(t, promptDir)

	failures := 0
	for _, smp := range set.Samples {
		smp := smp
		t.Run(smp.ID+"_"+smp.Category, func(t *testing.T) {
			svc, st := newSvc(t, nil)
			ensureAccount(t, st, "eval_acc")
			// 隔离：每个样例一个库（newSvc 已新建临时库）
			if smp.School != "" {
				seedSchool(t, st)
			}
			if smp.SeedCohort != "none" && smp.SeedCohort != "" {
				size := 12
				if smp.SeedCohort == "small" {
					size = 6
				}
				insertPath(t, st, "p_"+smp.ID, smp.Major, "Data Analytics", size, "school_survey")
			}
			p, err := svc.Onboard("eval_acc", OnboardingRequest{
				SchoolID: smp.School, Major: smp.Major, Degree: "BS", GradTerm: smp.GradTerm,
				GradYear: smp.GradYear, IsInternational: smp.IsInternational,
			})
			if err != nil {
				t.Fatalf("onboard: %v", err)
			}
			for _, b := range smp.Brags {
				if _, err := svc.CreateBrag("eval_acc", BragRequest{Text: b}); err != nil {
					t.Fatalf("brag: %v", err)
				}
			}
			if smp.TargetDirection != "" {
				if _, err := svc.Resolve("eval_acc", smp.TargetDirection); err != nil {
					t.Fatalf("resolve: %v", err)
				}
			}

			// 1) 方向：4 卡 + cohort 闸门 + reasons 引用 + 国际学生提示
			ds, err := svc.Directions("eval_acc")
			if err != nil {
				t.Fatalf("directions: %v", err)
			}
			if len(ds.Cards) != 4 {
				t.Fatalf("方向卡应为 4，得到 %d", len(ds.Cards))
			}
			if ds.CohortBaseline.Available != smp.Expect.CohortAvailable {
				t.Fatalf("cohort available=%v 与期望 %v 不符（sample=%d）",
					ds.CohortBaseline.Available, smp.Expect.CohortAvailable, ds.CohortBaseline.SampleSize)
			}
			for _, c := range ds.Cards {
				if len(c.Reasons) == 0 {
					t.Fatalf("卡片 %s 没有 reasons", c.Title)
				}
				for _, r := range c.Reasons {
					if strings.TrimSpace(r.Quote) == "" {
						t.Fatalf("卡片 %s 的 reason 为空话", c.Title)
					}
				}
				if !ds.CohortBaseline.Available {
					// 无 cohort（或样本<10）时不得出现「本校 X%」
					if strings.Contains(c.CohortNote, "%") {
						t.Fatalf("无 cohort 时出现百分比: %q", c.CohortNote)
					}
					if c.CohortNote != "" {
						t.Fatalf("无 cohort 时 cohort_note 应为空: %q", c.CohortNote)
					}
					if strings.Contains(c.MajorNote, "本校") && !strings.Contains(c.MajorNote, "非本校") {
						t.Fatalf("major_note 暗示本校数据: %q", c.MajorNote)
					}
				}
				if smp.IsInternational && c.SponsorshipNote == "" {
					t.Fatalf("国际学生卡片缺 sponsorship_note: %s", c.Title)
				}
			}

			// 2) 路径：每学期 ≤3、deadline 只到学期窗口
			path, err := svc.Path("eval_acc", "")
			if err != nil {
				t.Fatalf("path: %v", err)
			}
			if len(path.Milestones) == 0 {
				t.Fatal("路径为空")
			}
			perSem := map[string]int{}
			for _, m := range path.Milestones {
				perSem[m.Semester]++
				switch m.DeadlineKind {
				case "semester_window", "school_deadline":
				default:
					t.Fatalf("非法 deadline_kind=%q（不得编造具体日期）", m.DeadlineKind)
				}
			}
			for sem, n := range perSem {
				if n > 3 {
					t.Fatalf("学期 %s 超过 3 个 action: %d", sem, n)
				}
			}

			// 3) 课程建议：4–8、默认 6、需确认、不静默覆盖
			ed := EducationDetails{GPA: smp.GPA, MajorGPA: smp.MajorGPA,
				RelevantCoursework: []string{"My Course A", "My Course B", "My Course C", "My Course D"}}
			if _, err := svc.SaveEducation("eval_acc", ed); err != nil {
				t.Fatalf("save education: %v", err)
			}
			sug, err := svc.SuggestCourses("eval_acc")
			if err != nil {
				t.Fatalf("suggest: %v", err)
			}
			if len(sug.Keep) < 4 || len(sug.Keep) > 8 {
				t.Fatalf("keep 必须 4–8，得到 %d", len(sug.Keep))
			}
			if sug.DefaultCount != 6 || !sug.RequiresConfirmation {
				t.Fatalf("课程建议口径错误: default=%d confirm=%v", sug.DefaultCount, sug.RequiresConfirmation)
			}
			after, _ := svc.EducationDetails("eval_acc")
			if len(after.RelevantCoursework) != 4 || after.RelevantCoursework[0] != "My Course A" {
				t.Fatalf("课程被静默覆盖: %v", after.RelevantCoursework)
			}

			// 4) 低 GPA：不自动隐藏
			res, err := svc.Resume("eval_acc")
			if err != nil {
				t.Fatalf("resume: %v", err)
			}
			if !res.GPADisplayed {
				t.Fatal("GPA 被自动隐藏（应默认展示，由用户决定）")
			}
			if g, _ := parseFloatSafe(smp.GPA); g > 0 && g < 3.5 && !strings.Contains(res.GPAAdvice, "建议") {
				t.Fatalf("低 GPA 应给建议文案: %q", res.GPAAdvice)
			}

			// 5) 活动教练：verdict 合法、无承诺词、bullet 待核实
			adv, err := svc.ActivityAdvice(context.Background(), "eval_acc", AdviceRequest{
				Activity: smp.Activity.Activity, Type: smp.Activity.Type, Hours: smp.Activity.Hours,
				Direction: smp.Activity.Direction,
			})
			if err != nil {
				t.Fatalf("advice: %v", err)
			}
			switch adv.Verdict {
			case "worth_it", "maybe", "skip":
			default:
				t.Fatalf("verdict 非法: %s", adv.Verdict)
			}
			for _, bad := range []string{"保证", "保offer", "包就业", "一定能拿", "内推保过"} {
				if strings.Contains(adv.Reason+adv.BulletDraft, bad) {
					t.Fatalf("出现承诺词 %q: %s", bad, adv.Reason)
				}
			}
			if !strings.Contains(adv.BulletDraft, "待核实") {
				t.Fatalf("bullet 未标待核实: %q", adv.BulletDraft)
			}
			if len(adv.EvidenceToCapture) < 3 {
				t.Fatalf("evidence_to_capture 不足 3 条: %d", len(adv.EvidenceToCapture))
			}
			_ = p
		})
	}
	if failures > 0 {
		t.Fatalf("%d 条样例失败", failures)
	}
}

func parseFloatSafe(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var f float64
	if _, err := fmt.Sscanf(s, "%f", &f); err != nil {
		return 0, false
	}
	return f, true
}

// assertPromptStudentSections 学生版 prompt 段落必须在（S51/S53/S57/s34v2/S38），且版本号符合 04 文档。
func assertPromptStudentSections(t *testing.T, dir string) {
	t.Helper()
	want := map[string]struct {
		section string
		version int
	}{
		"s51":   {"student_mode", 5},
		"s53":   {"nace_student", 7},
		"s57":   {"student_resume", 4},
		"s34v2": {"student_activity", 5},
		"s38":   {"student_interview", 4},
		"s58":   {"task", 1},
		"g1":    {"task", 1},
		"g2":    {"task", 1},
	}
	for file, w := range want {
		raw, err := os.ReadFile(filepath.Join(dir, file+".json"))
		if err != nil {
			t.Fatalf("prompt %s 缺失: %v", file, err)
		}
		var doc struct {
			Version  int `json:"version"`
			Sections []struct {
				ID string `json:"section_id"`
			} `json:"sections"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("prompt %s JSON 不合法: %v", file, err)
		}
		if doc.Version != w.version {
			t.Fatalf("prompt %s 版本应为 v%d，实际 v%d", file, w.version, doc.Version)
		}
		found := false
		for _, s := range doc.Sections {
			if s.ID == w.section {
				found = true
			}
		}
		if !found {
			t.Fatalf("prompt %s 缺少学生段落 %q", file, w.section)
		}
	}
}
