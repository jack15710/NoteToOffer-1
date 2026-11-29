// review_confirm.go — v5.0.0 评审报告读取与确认落版（FR-50-21 / QA-F08）。
//
// GET /api/review/report/{id}        → ReviewReport（免费完整可看——看免费导出付费，06 §2.2）
// POST /api/review/report/{id}/confirm {adoptions:[{card_id, metric_value?}]}
//
//	→ 应用采纳卡改写 → 新 resume_history（origin=review_edit + origin_meta）→
//	  r53：S36 已退役，直接使用段一分数（score_source=stage1_fallback）→ score_snapshot 快照 → 版本指纹自动入册
//	  → user_actions「简历评审一次」（首页动态流，D50-W2-04）。
//
// 红线：原版任意可回（只加不改——新行非改写）；0 采纳=原样定稿（P50-04 验收两态）；
// 跳过项不被批量路径触碰（客户端只上送采纳卡 id——服务端不做全量应用）。
package deepdig

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"pivotpath/server/internal/store"
)

// ConfirmAdoption 采纳载荷（card_id 锚；metric_value 覆盖——「改指标」用户真实数值）
type ConfirmAdoption struct {
	CardID      string `json:"card_id"`
	MetricValue string `json:"metric_value,omitempty"` // 用户改指标后的数值（空=维持卡片值）
}

// ReviewReport 评审报告全文（免费可看）。
func (s *Service) ReviewReport(accountID, id string) (map[string]any, error) {
	st := &store.Store{DB: s.DB}
	acc, ver, fp, s1, s2, s2s, score, createdAt, err := st.ReviewReportRow(id)
	if err != nil {
		return nil, derr("NOT_FOUND", "评审报告不存在")
	}
	if acc != accountID {
		return nil, derr("NOT_FOUND", "评审报告不存在") // 越权同形响应（不泄露存在性）
	}
	out := map[string]any{
		"id": id, "resume_version_id": ver, "stage2_status": s2s,
		"score_snapshot": score, "created_at": createdAt,
	}
	if s1 != "" {
		var stage1 any
		if json.Unmarshal([]byte(s1), &stage1) == nil {
			out["stage1"] = stage1
		}
	}
	if s2 != "" {
		// v5.0.4：读取时也过滤跨模块引用（存量报告里的「另见随记」幻觉卡不再展示）
		var cards ReviewCardsOutput
		if json.Unmarshal([]byte(s2), &cards) == nil {
			filterCrossModuleCards(&cards)
			out["stage2"] = cards
			if len(cards.Cards) == 0 {
				out["stage2_status"] = "failed"
			}
		}
	} else {
		out["stage2"] = map[string]any{"cards": []any{}}
		out["stage2_status"] = s2s // pending/streaming/failed 原样透传（P50-03 微字态）
	}
	if fp != "" {
		out["fingerprint"] = json.RawMessage(fp)
	}
	return out, nil
}

// ConfirmReview 确认修改，生成简历（P50-04 底部 CTA 逐字件对应的服务端语义）。
func (s *Service) ConfirmReview(accountID, id string, adoptions []ConfirmAdoption) (map[string]any, error) {
	st := &store.Store{DB: s.DB}
	acc, _, _, s1raw, s2raw, s2status, _, _, err := st.ReviewReportRow(id)
	if err != nil || acc != accountID {
		return nil, derr("NOT_FOUND", "评审报告不存在")
	}
	if s2status != "ready" {
		return nil, derr("BAD_REQUEST", "修改建议还未生成完成——稍候再确认（当前态："+s2status+"）")
	}

	var cardsOut ReviewCardsOutput
	if err := json.Unmarshal([]byte(s2raw), &cardsOut); err != nil {
		return nil, derr("INTERNAL", "意见卡数据损坏")
	}
	filterCrossModuleCards(&cardsOut) // 确认落版同样禁止跨模块引用卡被采纳
	byID := map[string]*ReviewCard{}
	for i := range cardsOut.Cards {
		byID[cardsOut.Cards[i].ID] = &cardsOut.Cards[i]
	}

	// 底稿：该报告所属 dig 的原始简历文本（stage1.dig_id 锚；只加不改——新行，原版永在）
	var stage1 struct {
		DigID      string `json:"dig_id"`
		Directions []struct {
			Title   string `json:"title"`
			Primary bool   `json:"primary"`
		} `json:"directions"`
	}
	_ = json.Unmarshal([]byte(s1raw), &stage1)
	var baseText string
	if stage1.DigID != "" {
		_ = s.DB.QueryRow(`SELECT resume_text FROM deep_digs WHERE id=?`, stage1.DigID).Scan(&baseText)
	}
	if strings.TrimSpace(baseText) == "" {
		return nil, derr("INTERNAL", "底稿缺失——无法落版")
	}

	// 应用采纳卡（原句→改写句 首次出现替换；用户改指标数值覆盖卡片指标表述）
	adopted := 0
	text := baseText
	for _, ad := range adoptions {
		c, ok := byID[ad.CardID]
		if !ok || c.Original == "" {
			continue // 未知卡/空原句：跳过不中断（幂等——重复上送同卡只应用一次已含）
		}
		revised := c.Revised
		if ad.MetricValue != "" && c.MetricValue != "" && strings.Contains(revised, c.MetricValue) {
			revised = strings.Replace(revised, c.MetricValue, ad.MetricValue, 1)
		}
		if strings.Contains(text, c.Original) {
			text = strings.Replace(text, c.Original, revised, 1)
			adopted++
		}
	}
	if strings.TrimSpace(text) == "" || text == baseText && len(adoptions) > 0 && adopted == 0 {
		// 采纳了但一处都没替换成功（原句漂移）——诚实拒绝，不让用户拿静默未生效的版本
		return nil, derr("BAD_REQUEST", "简历原文已变化，建议未能套用——请重新评审后再试")
	}

	// S36 轻量重评分一次（落版快照分——版本分=快照、禁读实时分，规格 v2 §7；不占全功能名额）。
	// S36 失败不静默编分：回退段一分数并在返回标注口径（score_source 诚实字段）。
	scores := map[string]float64{"resume": 0, "ability": 0}
	var s1Map struct {
		Scores struct {
			Resume  float64 `json:"resume"`
			Ability float64 `json:"ability"`
		} `json:"scores"`
	}
	if json.Unmarshal([]byte(s1raw), &s1Map) == nil {
		scores["resume"], scores["ability"] = s1Map.Scores.Resume, s1Map.Scores.Ability
	}
	// r53：S36 下线，不再调用 LLM；固定用段一分数并诚实标注 stage1_fallback。
	scoreSource := "stage1_fallback"

	// 落新版本（origin=review_edit；meta 记采纳 x/N；指纹经 full_text 自动入册 similarity 语料②）
	vid, _ := newID("ver")
	now := time.Now().UTC().Format(time.RFC3339)
	scoresJSON, _ := json.Marshal(scores)
	var parentID string
	if stage1.DigID != "" {
		parentID = s.originalHistoryID(stage1.DigID)
	}
	gen := 0
	_ = s.DB.QueryRow(`SELECT COALESCE(MAX(generation),0)+1 FROM resume_history WHERE dig_id=? AND source='review_edit'`, stage1.DigID).Scan(&gen)
	meta, _ := json.Marshal(map[string]any{"adopted": adopted, "total": len(cardsOut.Cards)})
	digID := stage1.DigID
	position := ""
	for _, d := range stage1.Directions {
		if d.Primary && strings.TrimSpace(d.Title) != "" {
			position = strings.TrimSpace(d.Title)
			break
		}
	}
	if position == "" && len(stage1.Directions) > 0 {
		position = strings.TrimSpace(stage1.Directions[0].Title)
	}
	if position == "" {
		_ = s.DB.QueryRow(`SELECT COALESCE(position,'') FROM resume_history WHERE dig_id=? AND COALESCE(position,'')<>'' LIMIT 1`, digID).Scan(&position)
	}
	if _, err := s.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,scores,score_card,generation,origin,origin_meta,position,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		vid, accountID, digID, "review_edit", parentID, text, resumeHash(text), string(scoresJSON), "", gen, "review_edit", string(meta), position, now); err != nil {
		return nil, derr("INTERNAL", err.Error())
	}

	// 快照回填 + 动态流
	st.BindReviewVersion(id, vid, scores["resume"])
	st.RecordUserAction(accountID, "review", "简历评审一次")

	return map[string]any{
		"version_id":   vid,
		"scores":       scores,
		"score_source": scoreSource, // light_rescore=轻量重评分 / stage1_fallback=S36 失败回退（诚实口径）
		"adopted":      adopted,
		"total":        len(cardsOut.Cards),
	}, nil
}

// CardFollowup 编辑卡追问（S37 轻量——请求体仅 {section_title, original, revised, instruction}，
// 不含简历全文/JD 全文——规格 v2 §10-12 隐私+成本双断言）。
func (s *Service) CardFollowup(accountID, sectionTitle, original, revised, instruction string) (map[string]any, error) {
	var out struct {
		Revised string `json:"revised"`
	}
	if err := s.LLM.CompleteJSON(context.Background(), accountID, "S37", map[string]string{
		"section_title": sectionTitle, "original": original, "revised": revised, "instruction": instruction,
	}, &out); err != nil {
		return nil, derr("INTERNAL", "追问改写失败——稍后再试")
	}
	if strings.TrimSpace(out.Revised) == "" {
		return nil, derr("INTERNAL", "改写为空——换个说法再试")
	}
	return map[string]any{"revised": out.Revised}, nil
}
