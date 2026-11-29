package resume

// edit.go — v7.1 r16 P2 结果的「无模型编辑」（数字 warning 的 inline 修改/删除）。
//
// 用户口径（r16）：
//   - 结果页「以下数字没有来源」每条 warning 提供「修改」→ 输入替换值/删除 → 调本端点；
//   - 只替换 p2_output_json.resume 里的精确文本（不调 LLM、不扣配额、不改版本线）；
//   - 同步更新 resume_history.full_text（用同一渲染器重渲染，导出 PDF/DOCX 立即用新文本）；
//   - 重算 number_warnings（来源仍取 p2_input_json 快照，不改证据），返回新 full_text + warnings。

import (
	"encoding/json"
	"strings"
)

// TextEdit 一条精确替换（from 为空/相同则跳过；to 为空 = 删除）。
type TextEdit struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// EditResult 编辑后的结果（客户端直接刷新页面，不用再 GET 一次）。
type EditResult struct {
	RewriteID      string          `json:"rewrite_id"`
	NewHistoryID   string          `json:"new_history_id,omitempty"`
	TemplateID     string          `json:"template_id,omitempty"`
	FullText       string          `json:"full_text"`
	EditsApplied   int             `json:"edits_applied"`
	NumberWarnings []NumberWarning `json:"number_warnings"`
	Warnings       []string        `json:"warnings"`      // 本次编辑的业务提示（空 = 干净）
	QuotaCounted   bool            `json:"quota_counted"` // 恒 false：编辑不扣配额
}

const (
	maxEditItems   = 20
	maxEditTextLen = 600
)

// EditRewriteText 对已完成 P2 结果做精确文本替换（无 LLM、无配额、幂等按内容）。
//
// 行为：
//  1. owner 校验（他人/不存在 → 404 语义由 handler 处理）；
//  2. 只允许 done / needs_attention（P2 未完成 → 409）；
//  3. 递归替换 p2_output_json.resume 下的所有字符串（from → to），统计命中次数；
//  4. 一条都没命中 → 422（明确的 VALIDATION_FAILED，不让用户以为改成功）；
//  5. 重渲染 full_text → 更新 resume_history.full_text/text_hash（同一事务）；
//  6. 重算 number_warnings（来源 = p2_input_json 快照）并写回 validation_json。
func (s *Service) EditRewriteText(accountID, rewriteID string, edits []TextEdit) (*EditResult, error) {
	w, err := s.GetRewrite(accountID, rewriteID)
	if err != nil {
		return nil, err
	}
	if w.Status != "done" && w.Status != "needs_attention" {
		return nil, &ConflictError{Msg: "该重写尚未生成完成，不能编辑"}
	}
	if strings.TrimSpace(w.P2OutputJSON) == "" {
		return nil, &ConflictError{Msg: "该重写没有可编辑的结果"}
	}
	clean := make([]TextEdit, 0, len(edits))
	for _, e := range edits {
		// from 逐字匹配（不 trim，允许替换/删除前后空格）；只拒绝纯空白。
		from := e.From
		to := e.To
		if strings.TrimSpace(from) == "" || from == to {
			continue
		}
		if len([]rune(from)) > maxEditTextLen || len([]rune(to)) > maxEditTextLen {
			return nil, &BadInputError{Msg: "替换文本过长（单条 ≤600 字）"}
		}
		clean = append(clean, TextEdit{From: from, To: to})
		if len(clean) > maxEditItems {
			return nil, &BadInputError{Msg: "一次最多提交 20 条替换"}
		}
	}
	if len(clean) == 0 {
		return nil, &BadInputError{Msg: "edits 不能为空（from 必填；to 为空表示删除）"}
	}
	raw, err := parseJSONObjectRequired(w.P2OutputJSON, requiredP2Keys)
	if err != nil {
		return nil, errf("P2 结果不可读：%v", err)
	}
	resumeAny, ok := raw["resume"]
	if !ok || resumeAny == nil {
		return nil, errf("P2 结果缺少 resume")
	}
	applied := 0
	newResume := replaceInJSON(resumeAny, clean, &applied)
	if applied == 0 {
		return nil, &BadInputError{Msg: "没有在简历正文里找到要替换的原文（请按 warning 里的数字原样输入，注意全/半角）"}
	}
	raw["resume"] = newResume
	newOut, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	text := renderResumeText(newResume)
	if strings.TrimSpace(text) == "" {
		return nil, &BadInputError{Msg: "替换后简历正文为空，已拒绝本次编辑"}
	}

	// 重算数字 warning：来源仍取 P2 输入快照（证据没变，只是正文数字变了）。
	numWarnings := s.numberWarningsFromP2Input(w.P2InputJSON, text)
	validation := map[string]any{"warnings": []string{}, "errors": []string{}}
	if strings.TrimSpace(w.ValidationJSON) != "" {
		if v, verr := parseJSONObject(w.ValidationJSON); verr == nil {
			validation = v
		}
	}
	validation["number_warnings"] = numWarnings
	if ws, ok := validation["warnings"].([]any); ok {
		kept := make([]any, 0, len(ws))
		for _, x := range ws {
			if strings.HasPrefix(str(x), "number_not_sourced:") {
				continue
			}
			kept = append(kept, x)
		}
		for _, ns := range numberWarningStrings(numWarnings) {
			kept = append(kept, ns)
		}
		validation["warnings"] = kept
	} else {
		validation["warnings"] = numberWarningStrings(numWarnings)
	}
	validation["manual_edits"] = toInt(validation["manual_edits"]) + len(clean)
	newValidation, err := json.Marshal(validation)
	if err != nil {
		return nil, err
	}

	// 同一事务：rewrite_runs 结果 + resume_history 交付文本。
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE rewrite_runs SET p2_output_json=?, validation_json=? WHERE id=? AND account_id=?`,
		string(newOut), string(newValidation), w.ID, accountID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(w.NewHistoryID) != "" {
		if _, err := tx.Exec(`UPDATE resume_history SET full_text=?, text_hash=? WHERE id=? AND account_id=?`,
			text, hashText(text), w.NewHistoryID, accountID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &EditResult{
		RewriteID: w.ID, NewHistoryID: w.NewHistoryID, TemplateID: w.TemplateID,
		FullText: text, EditsApplied: applied, NumberWarnings: numWarnings,
		Warnings: []string{}, QuotaCounted: false,
	}, nil
}

// replaceInJSON 递归替换 JSON 结构里的字符串；返回新结构（不修改入参 map/slice 的元素）。
func replaceInJSON(v any, edits []TextEdit, applied *int) any {
	switch x := v.(type) {
	case string:
		out := x
		for _, e := range edits {
			if n := strings.Count(out, e.From); n > 0 {
				*applied += n
				out = strings.ReplaceAll(out, e.From, e.To)
			}
		}
		return out
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = replaceInJSON(val, edits, applied)
		}
		return m
	case []any:
		a := make([]any, len(x))
		for i, it := range x {
			a[i] = replaceInJSON(it, edits, applied)
		}
		return a
	default:
		return v
	}
}

// numberWarningsFromP2Input 用 p2_input_json（P2 输入快照）重算数字 warning。
// 与 RunRewrite 的 validateP2 口径一致：units/answers/profile/approved ops 作为来源。
func (s *Service) numberWarningsFromP2Input(p2InputJSON, text string) []NumberWarning {
	sources := []string{}
	if strings.TrimSpace(p2InputJSON) != "" {
		var in P2Input
		if err := json.Unmarshal([]byte(p2InputJSON), &in); err == nil {
			sources = append(sources, in.ResumeUnits)
			if in.Profile != nil {
				sources = append(sources, marshal(in.Profile))
			}
			for _, a := range arr(in.CandidateAnswers) {
				if v := str(strMap(a)["answer"]); v != "" {
					sources = append(sources, v)
				}
			}
			var b strings.Builder
			collectStrings(in.ApprovedOperations, &b)
			if b.Len() > 0 {
				sources = append(sources, b.String())
			}
		}
	}
	if len(sources) == 0 {
		// 输入快照缺失（旧数据）：至少不能拿空来源把全篇数字都标成无源。
		return []NumberWarning{}
	}
	return ValidateNumberClaims(text, sources)
}

// toInt 宽松转 int（validation_json 里的计数）。
func toInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	}
	return 0
}
