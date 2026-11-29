// resume_meta_r25.go — v7.1 r25（IV-P0-02）：旧简历版本岗位/方向安全回填。
//
// 背景：v7.1 早期 review_rewrite / variant / upload 三种新版本都没有写 resume_history.position /
// direction_id，导致面试 Create 对「13 个 v7.1 版本」全部 400。修复分两层：
//  1. 新版本写入（resume/rewrite.go、resume/variant.go 已落）——position 取评审目标岗位/对齐目标岗位；
//  2. 旧版本回填（本文件）——只从确定性来源推导，拿不到就留空，不猜；留空版本由面试首页
//     「绑定岗位/方向」修复卡（PUT /api/resume/history/{id}/direction）人工补写。
//
// 本文件独立于 prior.go（r25 并发边界：避免与 DB pool agent 冲突）；ResumeHistory 读取入口调用
// BackfillResumeHistoryMeta 后再下发，列表即带修复后的岗位/方向。
package deepdig

import "strings"

// BackfillResumeHistoryMeta 对账号下岗位/方向缺失的简历版本做一次性懒回填（最多 50 条，与版本史同口径）。
// 返回本次补写的行数；任何错误都静默（读列表不能因回填失败而失败）。
func (s *Service) BackfillResumeHistoryMeta(accountID string) int {
	rows, err := s.DB.Query(`SELECT id, COALESCE(dig_id,''), source, COALESCE(position,''), COALESCE(direction_id,'')
		FROM resume_history WHERE account_id=? AND (COALESCE(position,'')='' OR COALESCE(direction_id,'')='')
		ORDER BY created_at DESC, rowid DESC LIMIT 50`, accountID)
	if err != nil {
		return 0
	}
	type pending struct{ id, digID, source, position, directionID string }
	var items []pending
	for rows.Next() {
		var p pending
		if rows.Scan(&p.id, &p.digID, &p.source, &p.position, &p.directionID) == nil {
			items = append(items, p)
		}
	}
	rows.Close()
	n := 0
	for _, p := range items {
		pos, dir := s.deriveResumeMeta(accountID, p.id, p.digID, p.source, p.directionID, p.position)
		if strings.TrimSpace(p.position) == pos && strings.TrimSpace(p.directionID) == dir {
			continue
		}
		if strings.TrimSpace(pos) == "" && strings.TrimSpace(dir) == "" {
			continue // 找不到就留空，不猜
		}
		if _, err := s.DB.Exec(`UPDATE resume_history SET position=?, direction_id=? WHERE id=? AND account_id=?`,
			pos, dir, p.id, accountID); err == nil {
			n++
		}
	}
	return n
}

// deriveResumeMeta 旧版本岗位/方向安全回填来源（IV-P0-02）。只从确定性数据推导：
//   - review_rewrite：review_runs.target_role（评审目标岗位）+ 评审快照来源版本同名方向；
//   - variant：variant_runs.master_history_id 的岗位/方向 → company_name（对齐目标公司）；
//   - 任意来源：directions.title（已锁方向）→ direction_cards 首卡。
//
// 任一来源拿不到就返回空——旧版本留空由面试首页修复卡补写，不猜。
func (s *Service) deriveResumeMeta(accountID, historyID, digID, source, directionID, position string) (string, string) {
	position = strings.TrimSpace(position)
	directionID = strings.TrimSpace(directionID)
	if directionID != "" && position == "" {
		_ = s.DB.QueryRow(`SELECT COALESCE(title,'') FROM directions WHERE id=? AND account_id=?`, directionID, accountID).Scan(&position)
		position = strings.TrimSpace(position)
	}
	switch source {
	case "review_rewrite":
		var role, snapshotID string
		_ = s.DB.QueryRow(`SELECT COALESCE(r.target_role,''), COALESCE(r.snapshot_id,'')
			FROM rewrite_runs w JOIN review_runs r ON r.id=w.review_id
			WHERE w.new_history_id=? AND w.account_id=? AND r.account_id=?
			ORDER BY w.completed_at DESC LIMIT 1`, historyID, accountID, accountID).Scan(&role, &snapshotID)
		if position == "" {
			position = strings.TrimSpace(role)
		}
		if directionID == "" && snapshotID != "" {
			var dir, title string
			if s.DB.QueryRow(`SELECT COALESCE(h.direction_id,''), COALESCE(d.title,'')
				FROM resume_snapshots sn
				JOIN resume_history h ON h.id=sn.source_history_id AND h.account_id=sn.account_id
				LEFT JOIN directions d ON d.id=h.direction_id AND d.account_id=h.account_id
				WHERE sn.id=? AND sn.account_id=?`, snapshotID, accountID).Scan(&dir, &title) == nil {
				if dir != "" && (position == "" || strings.TrimSpace(title) == position) {
					directionID = dir
				}
			}
		}
	case "variant":
		var masterID, company string
		_ = s.DB.QueryRow(`SELECT COALESCE(master_history_id,''), COALESCE(company_name,'')
			FROM variant_runs WHERE output_history_id=? AND account_id=? ORDER BY completed_at DESC LIMIT 1`,
			historyID, accountID).Scan(&masterID, &company)
		var masterPos, masterDir string
		if masterID != "" {
			_ = s.DB.QueryRow(`SELECT COALESCE(position,''), COALESCE(direction_id,'') FROM resume_history WHERE id=? AND account_id=?`,
				masterID, accountID).Scan(&masterPos, &masterDir)
		}
		masterPos = strings.TrimSpace(masterPos)
		if position == "" {
			position = masterPos
		}
		if position == "" {
			position = strings.TrimSpace(company)
		}
		if directionID == "" && masterDir != "" && (masterPos == "" || position == masterPos) {
			directionID = masterDir
		}
	}
	if position == "" && digID != "" {
		var t string
		if s.DB.QueryRow(`SELECT title FROM direction_cards WHERE deep_dig_id=? ORDER BY rank LIMIT 1`, digID).Scan(&t) == nil {
			position = strings.TrimSpace(t)
		}
	}
	if directionID == "" && position != "" {
		_ = s.DB.QueryRow(`SELECT id FROM directions WHERE account_id=? AND status='active' AND title=? ORDER BY created_at DESC LIMIT 1`,
			accountID, position).Scan(&directionID)
	}
	if position == "" && directionID != "" {
		_ = s.DB.QueryRow(`SELECT COALESCE(title,'') FROM directions WHERE id=? AND account_id=?`, directionID, accountID).Scan(&position)
		position = strings.TrimSpace(position)
	}
	return position, strings.TrimSpace(directionID)
}
