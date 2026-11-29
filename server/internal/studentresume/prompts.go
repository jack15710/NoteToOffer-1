package studentresume

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"strings"

	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/runtimecfg"
)

//go:embed prompts/p1_student_en.txt
var p1StudentTemplate string

//go:embed prompts/p2_student_en.txt
var p2StudentTemplate string

//go:embed prompts/p1_student_zh.txt
var p1StudentTemplateZH string

//go:embed prompts/p2_student_zh.txt
var p2StudentTemplateZH string

type PromptSlot struct {
	Slot, Body, Source, Purpose, Caller, Node, Stage string
	Language                                         string // en/zh；空=中立
	UserFlow                                         string
}

// PromptSlots 学生线独立槽位；不进入普通 P1/P2/ALIGN 注册表，也不读普通节点绑定。
func PromptSlots() []PromptSlot {
	return []PromptSlot{
		{Slot: "P1_STUDENT_EN", Body: p1StudentTemplate, Source: "embed:p1_student_en.txt",
			Purpose: "学生简历评审 P1：教育/活动/项目/课程证据 → findings/questions/operations/scorecard",
			Caller:  "studentresume.Service.RunReview", Node: "P1_STUDENT_EN", Stage: "学生评审", Language: "en", UserFlow: "学生线 · 解析后评审"},
		{Slot: "P2_STUDENT_EN", Body: p2StudentTemplate, Source: "embed:p2_student_en.txt",
			Purpose: "学生简历重写 P2：按用户确认的 operations 生成教育在前的学生简历",
			Caller:  "studentresume.Service.RunRewrite", Node: "P2_STUDENT_EN", Stage: "学生重写", Language: "en", UserFlow: "学生线 · 确认后生成"},
		{Slot: "P1_STUDENT_ZH", Body: p1StudentTemplateZH, Source: "embed:p1_student_zh.txt",
			Purpose: "学生简历评审 P1（中文）：教育/活动/项目/课程证据 → findings/questions/operations/scorecard",
			Caller:  "studentresume.Service.RunReview（zh）", Node: "P1_STUDENT_ZH", Stage: "学生评审", Language: "zh", UserFlow: "学生线 · 解析后评审（中文）"},
		{Slot: "P2_STUDENT_ZH", Body: p2StudentTemplateZH, Source: "embed:p2_student_zh.txt",
			Purpose: "学生简历重写 P2（中文）：按用户确认的 operations 生成教育在前的学生简历",
			Caller:  "studentresume.Service.RunRewrite（zh）", Node: "P2_STUDENT_ZH", Stage: "学生重写", Language: "zh", UserFlow: "学生线 · 确认后生成（中文）"},
	}
}

func DefaultBody(slot string) (string, bool) {
	slot = strings.ToUpper(strings.TrimSpace(slot))
	for _, p := range PromptSlots() {
		if strings.ToUpper(p.Slot) == slot {
			return p.Body, true
		}
	}
	return "", false
}

// studentSlotExists 学生线槽位是否有可用的 embed 默认正文。
// 当前四个槽位都由 embed 提供；后台发布只覆盖正文，不会让槽位“消失”。
func studentSlotExists(slot string) bool {
	_, ok := DefaultBody(slot)
	return ok
}

// ReviewSlotForLanguage 学生评审 P1 槽位：zh→P1_STUDENT_ZH、en→P1_STUDENT_EN；
// 对应学生槽位缺失时回退专业线 P1_REVIEW_ZH / P1_REVIEW_EN（同报告 schema，不阻塞链路）。
func ReviewSlotForLanguage(lang string) string {
	return reviewSlotForLanguage(lang, studentSlotExists)
}

func reviewSlotForLanguage(lang string, exists func(string) bool) string {
	lang = studentLangOr(lang)
	slot := "P1_STUDENT_" + strings.ToUpper(lang)
	if exists != nil && exists(slot) {
		return slot
	}
	return resume.P1SlotForLanguage(lang)
}

// RewriteSlotForLanguage 学生重写 P2 槽位：zh→P2_STUDENT_ZH、en→P2_STUDENT_EN；
// 对应学生槽位缺失时回退专业线 P2_REWRITE_ZH / P2_REWRITE_EN。
func RewriteSlotForLanguage(lang string) string {
	return rewriteSlotForLanguage(lang, studentSlotExists)
}

func rewriteSlotForLanguage(lang string, exists func(string) bool) string {
	lang = studentLangOr(lang)
	slot := "P2_STUDENT_" + strings.ToUpper(lang)
	if exists != nil && exists(slot) {
		return slot
	}
	return resume.P2SlotForLanguage(lang)
}

func sum16(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:16]
}

// EnsurePromptSlots 只补缺失的学生槽位（v1 active）；已有行/版本绝不覆盖。
func EnsurePromptSlots(db *sql.DB) (int, error) {
	if db == nil {
		return 0, nil
	}
	slots := PromptSlots()
	ph := make([]string, len(slots))
	args := make([]any, len(slots))
	for i, p := range slots {
		ph[i] = "?"
		args[i] = p.Slot
	}
	existing := map[string]bool{}
	if len(slots) > 0 {
		rows, err := db.Query(`SELECT DISTINCT slot FROM prompt_versions WHERE slot IN (`+strings.Join(ph, ",")+`)`, args...)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var slot string
			if rows.Scan(&slot) == nil {
				existing[strings.ToUpper(slot)] = true
			}
		}
		rows.Close()
	}
	n := 0
	insertPh := []string{}
	insertArgs := []any{}
	for _, p := range slots {
		if existing[strings.ToUpper(p.Slot)] {
			continue
		}
		id := "pv_" + strings.ToLower(p.Slot) + "_v1"
		insertPh = append(insertPh, "(?,?,1,'active',?,?,?,?,?)")
		insertArgs = append(insertArgs, id, p.Slot, sum16(p.Body), p.Source, "studentresume", nowISO(), p.Body)
		n++
	}
	if n == 0 {
		return 0, nil
	}
	if _, err := db.Exec(`INSERT INTO prompt_versions
		(id,slot,version,status,checksum,notes,promoted_by,created_at,body) VALUES `+
		strings.Join(insertPh, ",")+` ON CONFLICT(slot,version) DO NOTHING`, insertArgs...); err != nil {
		return 0, err
	}
	return n, nil
}

// ActiveBody 返回当前 active 正文/版本 ID；无 active 时回退学生线 embed。
func ActiveBody(db *sql.DB, slot string) (string, string) {
	if db != nil {
		if body, id, ok := runtimecfg.ActivePromptBody(db, strings.ToUpper(slot)); ok && strings.TrimSpace(body) != "" {
			return body, id
		}
	}
	body, _ := DefaultBody(slot)
	return body, "embed:" + strings.ToLower(slot)
}
