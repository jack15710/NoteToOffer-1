// validate.go — S30 逐字段验收（§7.2，qa 套件断言同源）。
//
// 两级错误：
//   - 结构级（role_reviews 缺键 / headline 空 / industry_bands 不齐）→ 返回错误，
//     调用方走 RegenerateJSON 修复二发一次，仍不过整单 fail()（附录 B.5 同款）；
//   - 条目级（某条 opinion 双闸不过 / dimension 越出认领集 / impact 非法）→ 丢弃该条 +
//     trace 告警（P1 可辩护性高于意见数量——附录 B.3），不整单失败。
package roundtable

import (
        "fmt"
        "strings"
)

// 意见计数区间（§5.2）
var opinionCountRange = map[string][2]int{
        RoleAIScreen:          {2, 4},
        RoleHR:                {3, 5},
        RoleJuniorInterviewer: {4, 6},
        RoleHiringManager:     {4, 8},
        RoleExecutive:         {3, 5},
}

// ValidateS30 结构级校验（§7.2-1/5/6/7）；条目级清洗在同一遍完成（返回被丢弃的条目告警）。
// paras 为 resume_struct 段落数组（双闸依据）。
func ValidateS30(out *S30Output, paras []StructParagraph) (drops []string, err error) {
        if out == nil {
                return nil, rtErr("VALIDATE", "S30 输出为空")
        }
        // 1. role_reviews 五键齐全，角色键名与枚举一致
        if out.RoleReviews == nil {
                return nil, rtErr("VALIDATE", "role_reviews 缺失")
        }
        for _, role := range RoleOrder {
                rr, ok := out.RoleReviews[role]
                if !ok || rr == nil {
                        return nil, rtErr("VALIDATE", "role_reviews 缺角色键：" + role)
                }
                // 每角色认领维度的 dimension_scores 必填
                for _, d := range RoleDimensions[role] {
                        if _, ok := rr.DimensionScores[d]; !ok {
                                return nil, rtErr("VALIDATE", fmt.Sprintf("%s dimension_scores 缺 %s", role, d))
                        }
                }
        }
        // 5. industry_bands 恰 8 维
        if len(out.IndustryBands) != 8 {
                return nil, rtErr("VALIDATE", fmt.Sprintf("industry_bands 须恰 8 维，实得 %d", len(out.IndustryBands)))
        }
        for _, d := range DimensionOrder {
                b := out.IndustryBands[d]
                if b == nil {
                        return nil, rtErr("VALIDATE", "industry_bands 缺 " + d)
                }
                if !ValidBands[b.Band] {
                        return nil, rtErr("VALIDATE", d + " 档位非法：" + b.Band)
                }
                if len(b.Range) != 2 || b.Range[1] < b.Range[0] {
                        return nil, rtErr("VALIDATE", d + " 区间非法")
                }
                if w := b.Range[1] - b.Range[0]; w < 8 || w > 12 {
                        return nil, rtErr("VALIDATE", fmt.Sprintf("%s 区间宽度 %.0f 须在 8-12", d, w))
                }
        }
        // 5. headline 非空；executive closing_statement 非空且 ≤ 60 字
        if strings.TrimSpace(out.Headline) == "" {
                return nil, rtErr("VALIDATE", "headline 为空")
        }
        if exec := out.RoleReviews[RoleExecutive]; exec == nil || strings.TrimSpace(exec.Closing) == "" {
                return nil, rtErr("VALIDATE", "executive closing_statement 为空")
        }
        if n := len([]rune(out.RoleReviews[RoleExecutive].Closing)); n > 60 {
                return nil, rtErr("VALIDATE", fmt.Sprintf("closing_statement %d 字超上限 60", n))
        }
        // 7. 无提示词泄漏字段 / 元话语（轻量扫描：JSON 产物不含提示词标记）
        if leak := scanLeakage(out); leak != "" {
                return nil, rtErr("VALIDATE", "输出含元话语/提示词泄漏：" + leak)
        }

        // 2/3/4/6. 条目级清洗（丢弃 + 告警，不整单失败）
        for _, role := range RoleOrder {
                rr := out.RoleReviews[role]
                kept := make([]Opinion, 0, len(rr.Opinions))
                for _, op := range rr.Opinions {
                        if why := validateOpinion(role, op, paras); why != "" {
                                drops = append(drops, fmt.Sprintf("%s/%s: %s", role, op.ID, why))
                                continue
                        }
                        kept = append(kept, op)
                }
                rr.Opinions = kept
                // 6. 数量区间（清洗后仍要满足下限；不满足为结构级错误 → 修复二发）
                lo, hi := opinionCountRange[role][0], opinionCountRange[role][1]
                if len(kept) < lo || len(kept) > hi {
                        return drops, rtErr("VALIDATE", fmt.Sprintf("%s 意见数 %d 超出区间 [%d,%d]", role, len(kept), lo, hi))
                }
        }
        return drops, nil
}

// validateOpinion 单条意见校验（十一键在场且非空 + 双闸 + 认领矩阵 + 枚举值）
func validateOpinion(role string, op Opinion, paras []StructParagraph) string {
        // 十一键在场且非空（template 仅 disadvantage 必填；weight 非 S30 输出不算）
        if strings.TrimSpace(op.ID) == "" {
                return "id 为空"
        }
        if op.Seq <= 0 {
                return "seq 非法"
        }
        if op.Role != role {
                return "role 与所属角色键不一致：" + op.Role
        }
        if !ValidOpinionType[op.Type] {
                return "type 非法：" + op.Type
        }
        if _, ok := DimensionName[op.Dimension]; !ok {
                return "dimension 越界：" + op.Dimension
        }
        if !RoleClaimDimension(role, op.Dimension) {
                return "dimension 越出 " + role + " 认领集：" + op.Dimension
        }
        if strings.TrimSpace(op.Content) == "" {
                return "content 为空"
        }
        if strings.TrimSpace(op.EvidenceQuote) == "" {
                return "evidence_quote 为空"
        }
        if strings.TrimSpace(op.ResumeLineRef) == "" {
                return "resume_line_ref 为空"
        }
        if !ValidBands[op.IndustryBand] {
                return "industry_band 非法：" + op.IndustryBand
        }
        if !ValidImpact[op.Impact] {
                return "impact 非法：" + op.Impact
        }
        if op.Type == "disadvantage" {
                if op.Template == nil || strings.TrimSpace(op.Template.Pattern) == "" {
                        return "disadvantage 缺 template.pattern"
                }
                if len(op.Template.SlotsHint) == 0 {
                        return "disadvantage 缺 template.slots_hint"
                }
        }
        // 3. evidence_quote 双闸：①逐字命中 resume_line_ref 所指段落文本；②逐字命中简历全文
        ptext, ok := ParagraphTextByID(paras, op.ResumeLineRef)
        if !ok {
                return "resume_line_ref 不在段落 ID 集合：" + op.ResumeLineRef
        }
        if !strings.Contains(ptext, op.EvidenceQuote) {
                return "evidence_quote 未逐字命中段落文本：" + clip(op.EvidenceQuote, 24)
        }
        return ""
}

// scanLeakage 元话语/提示词泄漏扫描（§7.2-7）。
// 注意：「我无法」是意见正文的合法句式（§5.1 示例意见「我无法判断这件事的量级」——
// 观察→影响→出口三段式的「影响」段），不算元话语；不列入扫描。
func scanLeakage(out *S30Output) string {
        bad := []string{"作为AI", "作为一个AI", "抱歉", "以下是", "```", "提示词", "系统提示"}
        probe := out.Headline + " " + out.RoleReviews[RoleExecutive].Closing
        for _, role := range RoleOrder {
                for _, op := range out.RoleReviews[role].Opinions {
                        probe += " " + op.Content
                }
        }
        for _, b := range bad {
                if strings.Contains(probe, b) {
                        return b
                }
        }
        return ""
}

func clip(s string, n int) string {
        r := []rune(s)
        if len(r) <= n {
                return s
        }
        return string(r[:n]) + "…"
}

// NormalizeOpinions S30 输出 → 权威存储形态：补 id/seq/weight/status 交互列默认值。
// id 全局唯一化：模型给的短 id（op_0001）跨 dig 会撞主键——落库形态 = op_{digID后8位}_{原id}。
// opinion_id 在事件/交互/纪要中均用落库形态（所见即所存，全链路一致）。
func NormalizeOpinions(out *S30Output) []Opinion {
        var all []Opinion
        seqAuto := map[string]int{}
        for _, role := range RoleOrder {
                rr := out.RoleReviews[role]
                for i := range rr.Opinions {
                        op := rr.Opinions[i]
                        op.Role = role
                        if op.Seq <= 0 {
                                op.Seq = i + 1
                        }
                        if op.ID == "" {
                                seqAuto[role]++
                                op.ID = fmt.Sprintf("op_%s_%02d", roleShortSlug(role), seqAuto[role])
                        } else if !strings.HasPrefix(op.ID, "op_") {
                                op.ID = "op_" + op.ID
                        }
                        op.Weight = WeightZero
                        op.Status = StatusPending
                        all = append(all, op)
                }
        }
        return all
}

// ScopedOpinionIDs 按 dig 幂等键重写 id（落库前的最后一步——id 全表唯一）
func ScopedOpinionIDs(ops []Opinion, digID string) []Opinion {
        suffix := digID
        if len(suffix) > 8 {
                suffix = suffix[len(suffix)-8:]
        }
        for i := range ops {
                ops[i].ID = "op_" + suffix + "_" + ops[i].ID
        }
        return ops
}

func roleShortSlug(role string) string {
        switch role {
        case RoleAIScreen:
                return "ais"
        case RoleHR:
                return "hr"
        case RoleJuniorInterviewer:
                return "jun"
        case RoleHiringManager:
                return "mgr"
        case RoleExecutive:
                return "exe"
        }
        return "rt"
}
