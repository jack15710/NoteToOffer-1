// r72_report.go — 终场逐题分聚合 8 维 + 难度分组。
package interview

import "strings"

func turnsDifficulty(t turnRow) float64 {
	if t.Difficulty > 0 {
		return clamp01(t.Difficulty)
	}
	return 0.5
}

// deriveDimensionsFromScores 用终场逐题分（0-10）聚合 8 维；无有效逐题分返回 nil。
func (s *Service) deriveDimensionsFromScores(sess sessRow, turns []turnRow) []map[string]any {
	sum, n := 0.0, 0
	for _, t := range turns {
		if t.Answer != "" && t.Score > 0 {
			sum += t.Score
			n++
		}
	}
	if n == 0 {
		return nil
	}
	overall := clampScore(sum / float64(n) * 10)
	// 维度关键词映射（S14/题库把 dimension 写在 intent）。
	dimFor := func(t turnRow) string {
		k := strings.ToLower(t.Intent + " " + t.Question)
		switch {
		case containsAny(k, "structure", "结构", "story", "narrative"):
			return "structure"
		case containsAny(k, "evidence", "证据", "metric", "指标", "data", "数据"):
			return "evidence"
		case containsAny(k, "direction", "方向", "motivation", "动机", "match", "匹配"):
			return "direction_alignment"
		case containsAny(k, "reason", "推理", "technical", "技术", "tradeoff", "取舍"):
			return "reasoning_agility"
		case containsAny(k, "collab", "协作", "conflict", "冲突", "stakeholder", "跨部门"):
			return "collaboration"
		case containsAny(k, "delivery", "表达", "communication", "沟通"):
			return "delivery"
		case containsAny(k, "pressure", "抗压", "failure", "失败", "composure", "韧性"):
			return "composure"
		}
		return ""
	}
	byDim := map[string][2]float64{}
	for _, t := range turns {
		if t.Answer == "" || t.Score <= 0 {
			continue
		}
		d := dimFor(t)
		if d == "" {
			continue
		}
		v := byDim[d]
		v[0] += t.Score * 10
		v[1]++
		byDim[d] = v
	}
	level := func(score float64) string {
		switch {
		case score >= 80:
			return "L4"
		case score >= 65:
			return "L3"
		case score >= 45:
			return "L2"
		case score >= 25:
			return "L1"
		default:
			return "L0"
		}
	}
	dimSet := func(key string) map[string]any {
		score := overall
		ev := "终场逐题评分聚合（全题均分）"
		if v, ok := byDim[key]; ok && v[1] > 0 {
			score = clampScore(v[0] / v[1])
			ev = "终场逐题评分聚合（该维度题均分）"
		}
		if !sess.Voice && (key == "delivery" || key == "composure") {
			return map[string]any{"dim": key, "name": dimNames[key], "level": "not_evaluated",
				"score": nil, "evidence": "文本输入会话——无音频凭据"}
		}
		if key == "presence" {
			return map[string]any{"dim": key, "name": dimNames[key], "level": "not_evaluated",
				"score": nil, "evidence": "本场未开启视频（video_addon 未启用）"}
		}
		return map[string]any{"dim": key, "name": dimNames[key], "level": level(score), "score": score, "evidence": ev}
	}
	out := make([]map[string]any, 0, len(dimOrder))
	for _, k := range dimOrder {
		out = append(out, dimSet(k))
	}
	return out
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// difficultyGroups 按难度三档统计均分（高/中/低）。
func difficultyGroups(turns []turnRow) map[string]any {
	type agg struct {
		sum float64
		n   int
	}
	g := map[string]*agg{"high": {}, "medium": {}, "low": {}}
	for _, t := range turns {
		if t.Answer == "" || t.Score <= 0 {
			continue
		}
		d := turnsDifficulty(t)
		key := "low"
		if d >= 0.68 {
			key = "high"
		} else if d >= 0.4 {
			key = "medium"
		}
		g[key].sum += t.Score
		g[key].n++
	}
	out := map[string]any{}
	for k, v := range g {
		avg := 0.0
		if v.n > 0 {
			avg = clampScore(v.sum / float64(v.n) * 10)
		}
		out[k] = map[string]any{"count": v.n, "avg_score": avg}
	}
	return out
}
