// integration.go — v5.0 W4-05（FR-50-37/38 / QA-F09 / P50-12）：整合随手记。
//
// 六步向导服务端：选版本 → 选随记范围（默认上次整合以来的新记录，显示 N 条+亮点）→
// 目标岗位/JD → S39 对照（演出文案「正在把 N 条记录对照岗位……」——无评审团演出）→
// 产出复用编辑模块卡片（建议者=来自随记，增量形态 add/rewrite）→ confirm 落新版本
// 「整合自 N 条随记」（origin=integration）。
//
// 档位（FR-50-38）：首次整合（该版本）走全功能模型一次，后续走轻量（模型路由由工作流绑定——
// 首跑槽位同 S39，客户端绑定不同档位即可；服务端记 model_tier 字段供断言）。
// 信任红线（06 §1）：日整理上限 40 条不设任何付费提示——本文件全部路径零付费逻辑。
package deepdig

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/store"
)

// StartIntegration 创建整合任务（LLM 对照异步执行）。
func (s *Service) StartIntegration(accountID, versionID string, noteIDs []string, jdText, position string) (map[string]any, error) {
	st := &store.Store{DB: s.DB}
	if strings.TrimSpace(versionID) == "" {
		return nil, derr("BAD_REQUEST", "请先选择要整合的简历版本")
	}
	if strings.TrimSpace(position) == "" {
		return nil, derr("BAD_REQUEST", "岗位必填——整合要对照目标岗位")
	}
	// 版本所有权
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE id=? AND account_id=?`, versionID, accountID).Scan(&n); err != nil || n == 0 {
		return nil, derr("NOT_FOUND", "简历版本不存在")
	}
	// 信任红线：随记上限 40 条（超出截断——无任何付费提示文案）
	if len(noteIDs) > 40 {
		noteIDs = noteIDs[:40]
	}
	// 档位判定：该版本已有整合记录 → flash（QA-F09）
	tier := "full"
	if st.HasIntegrationForVersion(accountID, versionID) {
		tier = "flash"
	}
	id, _ := newID("integ")
	now := time.Now().UTC().Format(time.RFC3339)
	idsJSON, _ := json.Marshal(noteIDs)
	if _, err := s.DB.Exec(`INSERT INTO integration_runs(id,account_id,resume_version_id,note_ids,jd_text,position,cards_json,model_tier,status,created_at)
		VALUES(?,?,?,?,?,?, '', ?, 'running', ?)`,
		id, accountID, versionID, string(idsJSON), jdText, position, tier, now); err != nil {
		return nil, derr("INTERNAL", err.Error())
	}
	go s.runIntegration(id, accountID, versionID, noteIDs, jdText, position, tier)
	return map[string]any{
		"integration_id": id, "model_tier": tier, "status": "running",
		"note_count": len(noteIDs),
		"headline":   fmt.Sprintf("正在把 %d 条记录对照岗位……", len(noteIDs)), // 演出文案逐字件（P50-12）
	}, nil
}

// runIntegration S39 对照（异步；失败落 failed——版本无损）。
func (s *Service) runIntegration(id, accountID, versionID string, noteIDs []string, jdText, position, tier string) {
	st := &store.Store{DB: s.DB}
	var versionText string
	_ = s.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id=?`, versionID).Scan(&versionText)

	// 随记原文（work_events 按 id 集合——只读引用不复制数据）
	var notes strings.Builder
	for _, nid := range noteIDs {
		var t string
		_ = s.DB.QueryRow(`SELECT COALESCE(json_extract(organized_json,'$.summary'),'') FROM work_events WHERE id=? AND account_id=?`, nid, accountID).Scan(&t)
		if t == "" {
			_ = s.DB.QueryRow(`SELECT transcript_text FROM work_events WHERE id=? AND account_id=?`, nid, accountID).Scan(&t)
		}
		if t != "" {
			fmt.Fprintf(&notes, "- %s\n", t)
		}
	}
	var out ReviewCardsOutput
	if err := s.LLM.CompleteJSON(context.Background(), accountID, "S39", map[string]string{
		"version_text": versionText, "notes": notes.String(),
		"position": position, "jd_text": jdText,
		// S39 实文的变量名是 captures/keywords；不补会传空导致 0 卡
		"captures": notes.String(), "keywords": position,
	}, &out); err != nil {
		st.SetIntegration(id, "failed", "")
		return
	}
	for i := range out.Cards {
		if out.Cards[i].ID == "" {
			out.Cards[i].ID = fmt.Sprintf("card_%s_%d", id[7:], i)
		}
		if len(out.Cards[i].Advisors) == 0 {
			out.Cards[i].Advisors = []string{"来自随记"} // 建议者统一显示（QA-F09）
		}
	}
	raw, _ := json.Marshal(out)
	st.SetIntegration(id, "ready", string(raw))
}

// GetIntegration 整合任务状态（GET /api/integration/{id}）。
func (s *Service) GetIntegration(accountID, id string) (map[string]any, error) {
	var acc, versionID, noteIDs, jd, position, cards, tier, status, createdAt string
	err := s.DB.QueryRow(`SELECT account_id, resume_version_id, note_ids, jd_text, position, cards_json, model_tier, status, created_at
		FROM integration_runs WHERE id=?`, id).
		Scan(&acc, &versionID, &noteIDs, &jd, &position, &cards, &tier, &status, &createdAt)
	if err != nil || acc != accountID {
		return nil, derr("NOT_FOUND", "整合任务不存在")
	}
	out := map[string]any{"id": id, "resume_version_id": versionID, "model_tier": tier,
		"status": status, "position": position, "jd_text": jd, "created_at": createdAt}
	var ids []string
	_ = json.Unmarshal([]byte(noteIDs), &ids)
	out["note_ids"] = ids
	out["note_count"] = len(ids)
	if cards != "" {
		var c any
		if json.Unmarshal([]byte(cards), &c) == nil {
			out["cards"] = c
		}
	}
	return out, nil
}

// ConfirmIntegration 确认落版（origin=integration；整合自 N 条随记——QA-F09）。
func (s *Service) ConfirmIntegration(accountID, id string, adoptions []ConfirmAdoption) (map[string]any, error) {
	st := &store.Store{DB: s.DB}
	var acc, versionID, noteIDsJSON, cardsRaw, status, tier string
	err := s.DB.QueryRow(`SELECT account_id, resume_version_id, note_ids, cards_json, status, model_tier
		FROM integration_runs WHERE id=?`, id).Scan(&acc, &versionID, &noteIDsJSON, &cardsRaw, &status, &tier)
	if err != nil || acc != accountID {
		return nil, derr("NOT_FOUND", "整合任务不存在")
	}
	if status != "ready" {
		return nil, derr("BAD_REQUEST", "对照还没完成——稍候再确认")
	}
	var out ReviewCardsOutput
	if err := json.Unmarshal([]byte(cardsRaw), &out); err != nil {
		return nil, derr("INTERNAL", "卡片数据损坏")
	}
	byID := map[string]*ReviewCard{}
	for i := range out.Cards {
		byID[out.Cards[i].ID] = &out.Cards[i]
	}
	var baseText string
	_ = s.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id=?`, versionID).Scan(&baseText)
	text := baseText
	adopted := 0
	for _, ad := range adoptions {
		c, ok := byID[ad.CardID]
		if !ok || c.Revised == "" {
			continue
		}
		// add 卡（新增段落建议）：追加到对应 section 区（文本形态=段前插标题+内容）
		if c.Op == "add" || c.Original == "" {
			text += "\n\n" + c.SectionTitle + "\n" + c.Revised
			adopted++
			continue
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
	// 新版本（origin=integration；父=整合目标版本）
	var parentID, digID string
	_ = s.DB.QueryRow(`SELECT COALESCE(parent_id,''), COALESCE(dig_id,'') FROM resume_history WHERE id=?`, versionID).Scan(&parentID, &digID)
	vid, _ := newID("ver")
	now := time.Now().UTC().Format(time.RFC3339)
	var ids []string
	_ = json.Unmarshal([]byte(noteIDsJSON), &ids)
	meta, _ := json.Marshal(map[string]any{"notes": len(ids), "adopted": adopted})
	scores, _ := json.Marshal(map[string]any{})
	var position string
	_ = s.DB.QueryRow(`SELECT COALESCE(position,'') FROM resume_history WHERE id=? AND account_id=?`, versionID, accountID).Scan(&position)
	if _, err := s.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,scores,score_card,generation,origin,origin_meta,position,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		vid, accountID, digID, "integration", versionID, text, resumeHash(text), string(scores), "", 0, "integration", string(meta), position, now); err != nil {
		return nil, derr("INTERNAL", err.Error())
	}
	st.RecordUserAction(accountID, "review", "整合随记进简历一次") // 动态流（首页）
	return map[string]any{"version_id": vid, "adopted": adopted, "notes": len(ids)}, nil
}
