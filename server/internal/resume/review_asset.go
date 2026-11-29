// review_asset.go — v7.1 r28：评审资产服务端入口（P2 绑定 / variant 继承 / 旧数据回填 / 面试复用）。
//
// 数据模型见 store 迁移 #59（review_assets，UNIQUE(history_id)）。
// 本文件只做 Service 层薄包装；归一/摘要/DB 细节在 internal/reviewasset。
package resume

import (
	"database/sql"
	"strings"

	"pivotpath/server/internal/reviewasset"
)

// BackfillReviewAssets 旧数据安全回填（启动/ensure 调用）：
// rewrite_runs.new_history_id + review_runs.p1_output/derived → review；variant 继承父资产。
// 幂等、不覆盖已有、找不到 history_id 的跳过。返回本次新写入条数。
func (s *Service) BackfillReviewAssets() (int, error) {
	return reviewasset.Backfill(s.DB, 5000)
}

// EnsureReviewAsset 单版本懒回填（GET 资产/面试 Create 前可调用）。版本不属于账号 → sql.ErrNoRows。
func (s *Service) EnsureReviewAsset(accountID, historyID string) error {
	_, err := reviewasset.EnsureForHistory(s.DB, accountID, historyID)
	return err
}

// ReviewAsset 读取某简历版本的评审资产（owner 过滤；无资产 sql.ErrNoRows）。
func (s *Service) ReviewAsset(accountID, historyID string) (*reviewasset.Asset, error) {
	return reviewasset.GetByHistory(s.DB, accountID, historyID)
}

// ReviewAssetPayload GET /api/resume/history/{id}/review-asset 的回包：
// 资产字段 + 归一后的 panel/findings/risks/evidence/score + 指定席位的 ReviewDigest。
// 不返回简历正文、不返回 P1 prompt 原文。seat 为空时用资产主席（默认 Ruth）。
func (s *Service) ReviewAssetPayload(accountID, historyID, seat string) (map[string]any, error) {
	if s.DB == nil {
		return nil, sql.ErrNoRows
	}
	// owner 校验：不属于本账号的版本与不存在同为 404（不泄露存在性）。
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM resume_history WHERE id=? AND account_id=?`, historyID, accountID).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, sql.ErrNoRows
	}
	a, err := reviewasset.GetByHistory(s.DB, accountID, historyID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(seat) == "" {
		seat = a.Seat
	}
	return reviewasset.Payload(a, seat), nil
}
