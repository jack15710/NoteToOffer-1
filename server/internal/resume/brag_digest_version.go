package resume

// brag_digest_version.go — r63：Brag 会员把 digest 里选中的成果保存成「方向版本」。
//
// 用户动线：Brag 整理（digest）→ 勾选材料 → Save as direction version →
// 评审输入页「从已保存素材导入」把全文写进 candidate_context（不新建评审、不覆盖用户已填内容）。
//
// 纪律：
//   - 确定性聚合，不调 LLM、不扣权益、不写 quota_ledger；
//   - 只写 resume_history（source='brag_digest'），不动已有 merge/digest 语义；
//   - 文本形态对齐 resume.Units（"[R001] text"，见 prompts.go unitsText），
//     让下游 P1/P2 与已有行号约定一致。

import (
	"fmt"
	"strings"
)

// BragSelectedNote 是已通过 owner/边界校验的 digest 摘要条目（渲染输入）。
type BragSelectedNote struct {
	Title   string
	Summary string
	Metrics []string
	Skills  []string
}

// BragDigestVersion 保存结果（HTTP 响应体）。
type BragDigestVersion struct {
	VersionID string `json:"version_id"`
	Chars     int    `json:"chars"`
	LineCount int    `json:"line_count"`
}

// RenderBragDigestText 把选中的 brag 材料渲染成标准简历单元文本（确定性、无模型）。
//
// 形态：
//
//	Selected brag materials · <direction>
//	[R001] <title>
//	[R002] <summary>
//	[R003] Metrics: m1 · m2
//	[R004] Skills: s1, s2
//	[R005] ...
//
// 空字段整行省略；行号从 R001 连续递增，方便客户端/评审按 [Rxxx] 定位。
// 返回 (全文, 总行数)；总行数含顶部标题行。
func RenderBragDigestText(direction string, notes []BragSelectedNote) (string, int) {
	title := "Selected brag materials"
	if d := strings.TrimSpace(direction); d != "" {
		title += " · " + d
	}
	var b strings.Builder
	b.WriteString(title)
	seq := 0
	for _, n := range notes {
		for _, line := range bragNoteLines(n) {
			seq++
			b.WriteString("\n")
			b.WriteString(fmt.Sprintf("[R%03d] %s", seq, line))
		}
	}
	return b.String(), seq + 1
}

// bragNoteLines 单条材料的行序列：title → summary → Metrics → Skills（空值跳过）。
func bragNoteLines(n BragSelectedNote) []string {
	lines := []string{}
	if v := strings.TrimSpace(n.Title); v != "" {
		lines = append(lines, v)
	}
	if v := strings.TrimSpace(n.Summary); v != "" {
		lines = append(lines, v)
	}
	if v := joinBragItems(n.Metrics, " · "); v != "" {
		lines = append(lines, "Metrics: "+v)
	}
	if v := joinBragItems(n.Skills, ", "); v != "" {
		lines = append(lines, "Skills: "+v)
	}
	return lines
}

// joinBragItems 去空白/空项后用 sep 拼接（保持输入顺序，不去重——素材原样呈现）。
func joinBragItems(items []string, sep string) string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if v := strings.TrimSpace(it); v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, sep)
}

// SaveBragDigestVersion 把渲染文本写入 resume_history（source='brag_digest'）。
// 不调用 LLM、不扣权益；position 存方向，dig_id 固定为空（不是 deep_dig）。
func (s *Service) SaveBragDigestVersion(accountID, direction string, notes []BragSelectedNote) (*BragDigestVersion, error) {
	if strings.TrimSpace(accountID) == "" {
		return nil, &BadInputError{Msg: "账号缺失"}
	}
	if len(notes) == 0 {
		return nil, &BadInputError{Msg: "至少选择一条素材"}
	}
	text, lineCount := RenderBragDigestText(direction, notes)
	histID := newID("ver_")
	// text_hash 与 rewrite/variant 的版本行一致：完整 sha256(全文)。
	if _, err := s.DB.Exec(`INSERT INTO resume_history
		(id,account_id,dig_id,source,parent_id,full_text,text_hash,position,created_at)
		VALUES(?,?,'','brag_digest','',?,?,?,?)`,
		histID, accountID, text, hashText(text), strings.TrimSpace(direction), nowISO()); err != nil {
		return nil, errf("保存素材版本失败: %v", err)
	}
	return &BragDigestVersion{VersionID: histID, Chars: len([]rune(text)), LineCount: lineCount}, nil
}
