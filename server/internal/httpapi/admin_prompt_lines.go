package httpapi

// admin_prompt_lines.go — r61：Prompt 页按**产品线**分组（用户口径）。
//
// 为什么不再只按 Kind/状态分组：后台运营想知道「这条 Prompt 属于哪条业务线」，
// 而不是「它是 runtime 还是 config」。所以每一行按业务线归档：
//   简历线（评审/写作/解析/变体/挖掘/结构化/润色/投递预演…）
//   面试线（出题/分轮评估/追问/终评/押题/速记卡/投递预演）
//   Brag 线（digest/教练/整理/盘点/成长账本）
//   学生线（学生 P1/P2、学生旧圆桌）
//   运营线（行业日更、岗位源发现）
//   其它（无法归类的历史槽位；默认折叠）
//
// 退役/兼容状态仍在每个分组内单独折叠，不删除历史。

import (
	"fmt"
	"strings"
)

const (
	promptLineResume    = "简历线"
	promptLineInterview = "面试线"
	promptLineBrag      = "Brag 线"
	promptLineStudent   = "学生线"
	promptLineOps       = "运营线"
	promptLineOther     = "其它"
)

// promptLineOrder 页面固定顺序（先主流程，再旁支，最后其它）。
func promptLineOrder() []string {
	return []string{promptLineResume, promptLineInterview, promptLineBrag, promptLineStudent, promptLineOps, promptLineOther}
}

// promptLineDesc 每个分组的一句话说明（页面副标题）。
func promptLineDesc(line string) string {
	switch line {
	case promptLineResume:
		return "简历主流程：解析 → 五席评审（P1）→ 定稿写作（P2）→ 模板/导出；变体对齐、方向挖掘、结构化、投递预演与 JSON 修复也在这一线。"
	case promptLineInterview:
		return "面试线：建场出题（S14）→ 分轮评估（S22）→ 追问（S23）→ 终场终评（S38），以及押题/速记卡等面试准备槽位。"
	case promptLineBrag:
		return "Brag 线：30 条批量摘要（digest）、单条教练卡、旧整理/盘点/成长账本相关槽位。"
	case promptLineStudent:
		return "学生线独立槽位：学生评审/重写独立服务使用，表/路由/模型绑定与普通 P1/P2 分离（学生圆桌已下线）。"
	case promptLineOps:
		return "运营线：行业日更、岗位源发现等后台运营槽位。"
	}
	return "未归类的历史/兼容槽位（默认折叠，保留便于恢复）。"
}

// sectionTitle 分组标题：带上「Active/退役」计数，运营一眼看出这条线有多少在用。
func sectionTitle(line string, activeN, retiredN int) string {
	if retiredN > 0 {
		return fmt.Sprintf("%s（Active %d · 退役/兼容 %d）", line, activeN, retiredN)
	}
	return fmt.Sprintf("%s（Active %d）", line, activeN)
}

// 业务线归属表（显式列出，避免靠名字猜）。
var (
	promptBragSlots = map[string]bool{
		"BRAG_DIGEST_EN": true, "BRAG_DIGEST_ZH": true, "BRAG_COACH_EN": true, "BRAG_ORGANIZE_EN": true,
		"S34": true, "S34S": true, "S34V2": true, // 随手记整理 / 学生 brag / brag 整理 v2
		"S39": true, "S40": true, "S41": true, // 触发式盘点 / brag 深度分析 / Ava 教练卡
		"S54": true, "S55": true, // 周度盘点 / 深度分析
	}
	promptInterviewSlots = map[string]bool{
		"S14": true, "S22": true, "S23": true, "S38": true, // 主链路
		"S17": true, "S19": true, // 押题二十 / 速记卡
		"S33": true, // 投递预演（面试准备动作）
	}
	promptStudentSlots = map[string]bool{
		"P1_STUDENT_EN": true, "P2_STUDENT_EN": true,
		"P1_STUDENT_ZH": true, "P2_STUDENT_ZH": true,
		"ROUNDTABLE_STUDENT": true,
		"S51S":               true,
	}
	promptOpsSlots = map[string]bool{
		"S25": true, "JOB_SOURCE_DISCOVERY_EN": true,
		"G1": true, "G2": true, "L1": true,
	}
	promptResumeSlots = map[string]bool{
		"S11": true, "S12": true, "S13": true, "S15": true, "S16": true, "S18": true,
		"S20": true, "S21": true, "S26": true, "S27": true, "S30": true, "S31": true,
		"S32": true, "S35": true, "S36": true, "S36A": true, "S36B": true, "S36D": true,
		"S37": true, "S51": true, "S51_EN": true, "S51_ZH": true, "S53": true, "S57": true, "REPAIR": true,
		"CONDENSE_EN": true, "CONDENSE_ZH": true,
	}
)

// promptLineOf 槽位 → 产品线。优先级：显式表 > 前缀 > kind > 其它。
func promptLineOf(slot, kind string) string {
	s := strings.ToUpper(strings.TrimSpace(slot))
	switch {
	case promptStudentSlots[s] || kind == "student" || strings.Contains(s, "STUDENT"):
		return promptLineStudent
	case promptBragSlots[s] || strings.HasPrefix(s, "BRAG_"):
		return promptLineBrag
	case promptInterviewSlots[s]:
		return promptLineInterview
	case promptOpsSlots[s]:
		return promptLineOps
	case promptResumeSlots[s]:
		return promptLineResume
	}
	// 运行时槽位按前缀归档（P1/P2/parse/align/direction/tailor/repair）。
	for _, p := range []string{"P1_REVIEW_", "P2_REWRITE_", "RESUME_PARSE_", "ALIGN_JD_", "ALIGN_LIGHT_",
		"DIRECTION_", "TAILOR_JD_", "REPAIR_", "CONDENSE_"} {
		if strings.HasPrefix(s, p) {
			return promptLineResume
		}
	}
	// 旧资产工坊（S13/S15/S16/S17/S18/S19/S20/S21/S26 之外的 S*）默认进简历线：
	// 这些 S* 历史上都服务于简历/面试内容生产，归到“其它”会让运营找不到。
	if strings.HasPrefix(s, "S") && len(s) >= 2 {
		return promptLineResume
	}
	if strings.HasPrefix(s, "JOB_") {
		return promptLineOps
	}
	return promptLineOther
}
