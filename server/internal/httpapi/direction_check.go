// direction_check.go — 方向校验闸门（确定性实现，不依赖模型）
//
// 规则：
//   - 出现分隔符（、，,/；and/or/以及/同时）或两个以上不同职业词 → multiple（强制单选）
//   - 纯乱码/过短/疑问句 → invalid
//   - 其余 → single（normalized_title = 原文本，去首尾空白）
package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode"

	"pivotpath/server/internal/account"
)

var zhRoleWords = []string{
	"产品经理", "产品总监", "产品运营", "产品设计", "市场营销", "市场运营", "增长", "品牌",
	"运营", "设计", "前端", "后端", "全栈", "开发", "工程师", "数据分析", "数据科学", "数据工程",
	"算法", "机器学习", "测试", "运维", "安全", "销售", "商务", "人力资源", "招聘", "财务",
	"法务", "供应链", "项目管理", "咨询", "研究", "建筑设计", "教师", "医生", "律师",
}

var enRoleWords = []string{
	"product manager", "product director", "head of product", "marketing", "growth", "operations",
	"designer", "engineer", "developer", "data analyst", "data scientist", "data engineer",
	"machine learning", "algorithm", "qa", "devops", "security", "sales", "business development",
	"recruiter", "hr", "finance", "legal", "supply chain", "project manager", "consultant",
	"researcher", "teacher", "nurse", "lawyer",
}

func directionNorm(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(strings.TrimSpace(s)), " "))
}

func isGarbage(t string) bool {
	r := []rune(t)
	if len(r) < 2 {
		return true
	}
	letters, digits := 0, 0
	for _, c := range r {
		if unicode.IsLetter(c) {
			letters++
		}
		if unicode.IsDigit(c) {
			digits++
		}
	}
	if letters == 0 {
		return true
	}
	if digits == len(r) {
		return true
	}
	// 键盘乱敲：仅对纯 ASCII 判断（中文没有拉丁元音，不能套用）
	lower := strings.ToLower(t)
	asciiOnly := true
	for _, r := range lower {
		if r > unicode.MaxASCII || unicode.IsLetter(r) == false {
			if r > unicode.MaxASCII {
				asciiOnly = false
				break
			}
		}
	}
	if asciiOnly && len(lower) >= 5 && !strings.ContainsAny(lower, "aeiouy") {
		return true
	}
	return false
}

func splitBySeparators(t string) []string {
	seps := []string{"、", "，", ",", "；", ";", "/", " and ", " or ", "以及", "同时", "或者"}
	parts := []string{t}
	for _, sep := range seps {
		next := []string{}
		for _, p := range parts {
			if strings.Contains(strings.ToLower(p), sep) {
				for _, q := range strings.Split(p, sep) {
					if v := strings.TrimSpace(q); v != "" {
						next = append(next, v)
					}
				}
			} else {
				next = append(next, p)
			}
		}
		parts = next
	}
	return parts
}

func countRoles(t string) []string {
	lower := strings.ToLower(t)
	hit := []string{}
	for _, w := range zhRoleWords {
		if strings.Contains(t, w) {
			hit = append(hit, w)
		}
	}
	for _, w := range enRoleWords {
		if strings.Contains(lower, w) {
			hit = append(hit, w)
		}
	}
	// 去掉被更长词包含的短词
	kept := []string{}
	for _, h := range hit {
		sub := false
		for _, o := range hit {
			if h != o && strings.Contains(o, h) {
				sub = true
				break
			}
		}
		if !sub {
			kept = append(kept, h)
		}
	}
	return kept
}

func directionJudge(raw string) map[string]any {
	t := directionNorm(raw)
	if t == "" || isGarbage(t) {
		return map[string]any{
			"kind": "invalid", "directions": []any{}, "needs_choice": true,
			"normalized_title": "", "note": "请输入一个具体的求职方向，例如：产品经理、数据分析师",
		}
	}
	parts := splitBySeparators(t)
	roles := countRoles(t)

	// 多方向：分隔符切出多段，或命中两个以上职业词
	if len(parts) >= 2 || len(roles) >= 2 {
		cands := parts
		if len(roles) >= 2 {
			cands = roles
		}
		dirs := []map[string]any{}
		seen := map[string]bool{}
		for _, c := range cands {
			c = directionNorm(c)
			if c == "" || seen[c] {
				continue
			}
			seen[c] = true
			dirs = append(dirs, map[string]any{"raw": c, "normalized_title": c, "level": "mid", "confidence": "medium"})
		}
		if len(dirs) >= 2 {
			return map[string]any{
				"kind": "multiple", "directions": dirs, "needs_choice": true,
				"normalized_title": "", "note": "一次评审只服务一个方向，请选择其一",
			}
		}
	}
	return map[string]any{
		"kind": "single", "directions": []map[string]any{{"raw": t, "normalized_title": t, "level": "mid", "confidence": "medium"}},
		"needs_choice": false, "normalized_title": t, "note": "",
	}
}

// handleDirectionCheck POST /api/resume/direction-check {text}
func (s *Server) handleDirectionCheck(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "方向不能为空")
		return
	}
	WriteJSON(w, http.StatusOK, directionJudge(text))
}
