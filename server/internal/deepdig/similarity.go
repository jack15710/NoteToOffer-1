// similarity.go — v5.0.0 FR-50-26（06 §2.6）：每简历一次全功能的阈值制判定。
//
// 纯本地零 LLM（04 §4.3）：词袋 Jaccard——拉丁词（≥2 字符）+ 中文双字组，
// 归一化（小写/去标点空白）。阈值 0.85（06 §6：首版定 0.85，走查后可调）。
//
// 判定取代 fingerprintReuseWithin 的 30 天窗口语义（04 §4.3：函数保留兼容旧调用，
// 新调用走本文件）；该函数的 exact-hash 复用保留原 reuse_kind="fingerprint"
//（qa_v420 回归底线），阈值命中返回新 reuse_kind="fingerprint_threshold"。
//
// 语料源（指纹入册自动累积，04 §4.4）：deep_digs.reported 的 resume_text（首挖输入）
// ∪ resume_history 全部 full_text（评审落版/整合落版/首挖定稿——confirm 即入册，
// 用户改完实质变化的新简历可再次全功能，阈值本身就是闸门）。
package deepdig

import (
	"database/sql"
	"log"
	"strings"
)

// SimilarityThreshold 指纹阈值（06 §6 待拍板项：首版 0.85）
const SimilarityThreshold = 0.85

// tokenBag 词袋：归一化 → 拉丁词 + 中文双字组
func tokenBag(text string) map[string]struct{} {
	bag := map[string]struct{}{}
	var word strings.Builder
	flush := func() {
		if word.Len() >= 2 {
			bag[word.String()] = struct{}{}
		}
		word.Reset()
	}
	runes := []rune(strings.ToLower(text))
	for i, r := range runes {
		switch {
		case r >= 'a' && r <= 'z':
			word.WriteRune(r)
		case r >= '0' && r <= '9':
			word.WriteRune(r)
		case r >= 0x4e00 && r <= 0x9fff: // CJK 统一表意文字：双字组
			flush() // 先收掉前面攒的拉丁词
			if i > 0 {
				prev := runes[i-1]
				if prev >= 0x4e00 && prev <= 0x9fff {
					bag[string([]rune{prev, r})] = struct{}{}
				}
			}
		default: // 标点/空白/全角
			flush()
		}
	}
	flush()
	return bag
}

// jaccard 词袋 Jaccard 相似度 |A∩B|/|A∪B|；空袋对任意 = 0（不误放行也不误拒）
func jaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for t := range a {
		if _, ok := b[t]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// fingerprintThresholdHit 新简历与账号历史语料逐一比对（最近 100 份）。
// 命中（≥0.85）返回关联语料的 dig 锚（评审报告/版本详情路由依据）。
// 顺序：先查 deep_digs（按时间倒序）再 resume_history（origin 非空的新口径行）。
func (s *Service) fingerprintThresholdHit(accountID, resumeText string) (string, bool) {
	bag := tokenBag(resumeText)
	if len(bag) == 0 {
		return "", false
	}

	// ① deep_digs 首挖输入（state='reported' 才有完整段一产物——进行中/失败单不构成「已评审」）
	rows, err := s.DB.Query(`SELECT id, resume_text FROM deep_digs
		WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 100`, accountID)
	if err == nil {
		hitID, hit := scanThreshold(rows, bag)
		if hit {
			return hitID, true
		}
	}

	// ② resume_history 落版行（评审修改/整合/首挖定稿——confirm 即入册）
	rows2, err := s.DB.Query(`SELECT h.id, h.full_text FROM resume_history h
		WHERE h.account_id=? ORDER BY h.created_at DESC, h.rowid DESC LIMIT 100`, accountID)
	if err == nil {
		hitID, hit := scanThreshold(rows2, bag)
		if hit {
			// 版本行反查其所属 dig（无 dig 关联的导入行退回版本 id——客户端按 id 路由）
			var digID string
			_ = s.DB.QueryRow(`SELECT dig_id FROM resume_history WHERE id=? LIMIT 1`, hitID).Scan(&digID)
			if digID != "" {
				return digID, true
			}
			return hitID, true
		}
	}
	return "", false
}

func scanThreshold(rows *sql.Rows, bag map[string]struct{}) (string, bool) {
	defer rows.Close()
	for rows.Next() {
		var id, text string
		if err := rows.Scan(&id, &text); err != nil {
			continue
		}
		if jaccard(bag, tokenBag(text)) >= SimilarityThreshold {
			log.Printf("[deepdig] 指纹阈值命中（≥%.2f）：关联 %s——不开新全功能名额", SimilarityThreshold, id)
			return id, true
		}
	}
	return "", false
}
