// similarity.go — r43b：简历相似比对（Jaccard 0.85；拉丁词 + 中文双字组）。
//
// 用途：POST /api/resume/reviews 的「相似确认」闸（在扣额度之前）。命中（exact 或 ≥0.85）
// 返回 requires_confirmation，不扣额、不建 run；用户确认后带 confirm_similar=true 重发。
//
// 纪律：不 import deepdig（避免包环）；与 deepdig/similarity.go 的阈值同口径（0.85），
// 但实现独立（deepdig 用 tokenBag+jaccard 的另一套；两处都不改对方）。
package resume

import (
	"math"
	"strings"
	"unicode"
)

// SimilarityThreshold 相似确认阈值（与 deepdig 同口径）。
const SimilarityThreshold = 0.85

// similarityTokens 拉丁词（小写、≥2 字符）+ 中文双字组（Han rune 连续段）。
func similarityTokens(s string) map[string]struct{} {
	out := map[string]struct{}{}
	var word strings.Builder
	var han []rune
	flushWord := func() {
		w := strings.ToLower(word.String())
		word.Reset()
		if len([]rune(w)) >= 2 {
			out["w:"+w] = struct{}{}
		}
	}
	flushHan := func() {
		if len(han) >= 2 {
			for i := 0; i+1 < len(han); i++ {
				out["h:"+string(han[i:i+2])] = struct{}{}
			}
		}
		han = han[:0]
	}
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			han = append(han, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushHan()
			word.WriteRune(r)
		default:
			flushWord()
			flushHan()
		}
	}
	flushWord()
	flushHan()
	return out
}

// Jaccard 两个 token 集合的交并比（空集 → 0）。
func Jaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// Similarity 两段简历文本的相似度（0..1；完全相同 → 1）。
func Similarity(a, b string) float64 {
	na, nb := normResumeForCompare(a), normResumeForCompare(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1
	}
	return Jaccard(similarityTokens(na), similarityTokens(nb))
}

// normResumeForCompare 归一化：小写、去项目符号、压缩空白（不比标点，避免格式差异）。
func normResumeForCompare(s string) string {
	t := strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(t))
	for _, r := range t {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// SimilarInfo 相似命中（API: similar_to）。
type SimilarInfo struct {
	HistoryID  string  `json:"history_id"`
	SnapshotID string  `json:"snapshot_id,omitempty"`
	CreatedAt  string  `json:"created_at"`
	Title      string  `json:"title"`
	Score      float64 `json:"score"`
	Similarity float64 `json:"similarity"`
	Source     string  `json:"source,omitempty"` // history | snapshot
}

// simTitle 相似卡片标题兜底（按优先级取第一个非空；全空 → Master resume）。
// 客户端按自己的语言本地化「主简历」，服务端只保证非空英文兜底。
func simTitle(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return "Master resume"
}

// round2 相似度展示到两位小数（0.92）。
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// FindSimilarResume 在「账号历史」与「已完成评审的快照」中找相似简历（只读）。
//
// 语料口径（2026-11-20 实测修正，避免第一次评审误弹 + 保证同快照二次评审会弹）：
//   - resume_snapshots：只取 **已有 done 评审** 的快照（JOIN review_runs.status='done'）。
//     join 本身已保证「刚 parse 出来、还没评审完的快照」不会命中自己 —— 因此**不要**再按
//     snapshot_id 排除当前快照：parse 去重后同一份简历第二次评审用的是同一个 snapshot_id，
//     排除它会导致“再评一次”直接扣额、不弹确认（正是要防的场景）。
//   - resume_history：跳过 source='upload' 的旧行（r43b 解析不再写 upload；旧库 upload 行
//     是解析前历史，首次评审时会与当前文本 exact 命中自己）。
//
// 命中返回最高分（exact=1 优先），带 history_id/snapshot_id/created_at/title/similarity。
func (s *Service) FindSimilarResume(accountID, text string) *SimilarInfo {
	norm := normResumeForCompare(text)
	if norm == "" {
		return nil
	}
	var best *SimilarInfo
	consider := func(historyID, snapshotID, createdAt, title, source, candidate string) {
		nc := normResumeForCompare(candidate)
		if nc == "" {
			return
		}
		var sim float64
		if nc == norm {
			sim = 1
		} else {
			if best != nil && best.Similarity >= 1 {
				return // 已有 exact，不再算
			}
			sim = Similarity(text, candidate)
		}
		if sim < SimilarityThreshold {
			return
		}
		if best == nil || sim > best.Similarity {
			best = &SimilarInfo{HistoryID: historyID, SnapshotID: snapshotID, CreatedAt: createdAt,
				Title: title, Similarity: round2(sim), Source: source}
		}
	}
	// 1) 已完成评审的快照（同一 snapshot 第二次评审时，第一次已在语料里 → 命中）。
	// title 兜底优先级：target_role → company_name → "Master resume"（UI 不能显示空标题）。
	if rows, err := s.DB.Query(`SELECT s.id, COALESCE(s.source_history_id,''), COALESCE(s.cleaned_text,''),
		COALESCE(r.target_role,''), COALESCE(r.company_name,''), r.created_at
		FROM review_runs r JOIN resume_snapshots s ON s.id=r.snapshot_id
		WHERE r.account_id=? AND r.status='done'
		ORDER BY r.created_at DESC, r.rowid DESC LIMIT 100`, accountID); err == nil {
		for rows.Next() {
			var sid, histID, body, role, company, created string
			if rows.Scan(&sid, &histID, &body, &role, &company, &created) == nil {
				consider(histID, sid, created, simTitle(role, company), "snapshot", body)
			}
		}
		rows.Close()
	}
	// 2) 历史版本（跳过旧 upload 行）。title = position（空则 Master resume）。
	if best == nil || best.Similarity < 1 {
		if rows, err := s.DB.Query(`SELECT id, COALESCE(full_text,''), COALESCE(position,''), created_at
			FROM resume_history WHERE account_id=? AND COALESCE(full_text,'')<>'' AND COALESCE(source,'')<>'upload'
			ORDER BY created_at DESC, rowid DESC LIMIT 100`, accountID); err == nil {
			for rows.Next() {
				var id, body, title, created string
				if rows.Scan(&id, &body, &title, &created) == nil {
					consider(id, "", created, simTitle(title), "history", body)
				}
			}
			rows.Close()
		}
	}
	return best
}
