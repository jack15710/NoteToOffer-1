package configcatalog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// r48a：存量库 catalog.skus 缺失新默认 SKU（如 student_season/student_annual）时，
// 启动幂等追加缺失项（只追加 ID，不覆盖已有价格/grants/active），走 config_releases + admin_audit。
// 失败只告警、下次启动重试（与 r27/r30 迁移同纪律）。

const addDefaultSKUsMigration = "r48a_add_default_skus"
const addDefaultSKUsActor = "system:add-default-skus"
const addDefaultSKUsNote = "r48a：追加 catalog.skus 缺失的默认 SKU（student_season/student_annual 等），不覆盖已有值"

// AddDefaultSKUsResult 迁移结果。
type AddDefaultSKUsResult struct {
	Added     []string `json:"added"`
	ReleaseID string   `json:"release_id,omitempty"`
}

// EnsureCatalogSKUMissingDefaults 把 DefaultCatalogSKUs() 中存在、但存量目录缺失的 SKU 追加进去。
// 返回追加的 SKU id（幂等：第二次启动 0）。
func EnsureCatalogSKUMissingDefaults(db *sql.DB) (AddDefaultSKUsResult, error) {
	var res AddDefaultSKUsResult
	if db == nil {
		return res, nil
	}
	for attempt := 0; attempt < 5; attempt++ {
		var stored string
		err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, SKUsKey).Scan(&stored)
		if err == sql.ErrNoRows {
			return res, nil // 无存量目录：Seed 直接写完整默认目录
		}
		if err != nil {
			return res, err
		}
		items, perr := ParseCatalogSKUs(stored)
		if perr != nil {
			return res, perr
		}
		have := map[string]bool{}
		for _, it := range items {
			have[it.ID] = true
		}
		added := []string{}
		merged := append([]CatalogSKU{}, items...)
		for _, def := range DefaultCatalogSKUs() {
			if have[def.ID] {
				continue
			}
			merged = append(merged, def)
			have[def.ID] = true
			added = append(added, def.ID)
		}
		if len(added) == 0 {
			return res, nil
		}
		newJSON, merr := marshalNoHTMLEscape(merged)
		if merr != nil {
			return res, merr
		}
		newStored := string(newJSON)
		now := time.Now().UTC().Format(time.RFC3339)
		releaseID := fmt.Sprintf("%s_%d", addDefaultSKUsMigration, time.Now().UnixNano())
		tx, err := db.Begin()
		if err != nil {
			return res, err
		}
		upd, err := tx.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=? AND value_json=?`,
			newStored, now, SKUsKey, stored)
		if err != nil {
			_ = tx.Rollback()
			return res, err
		}
		if n, _ := upd.RowsAffected(); n == 0 {
			// 并发写入：回滚后按最新值重算，不覆盖别人的写入。
			_ = tx.Rollback()
			continue
		}
		diff, _ := marshalNoHTMLEscape(map[string]any{
			"key": SKUsKey, "migration": addDefaultSKUsMigration, "added": added,
		})
		if _, err := tx.Exec(`INSERT INTO config_releases
			(id,status,note,diff_json,simulation_json,approvals_json,canary_pct,created_by,published_at,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			releaseID, "published", addDefaultSKUsNote, string(diff), "{}", "[]", 0,
			addDefaultSKUsActor, now, now, now); err != nil {
			_ = tx.Rollback()
			return res, fmt.Errorf("写配置发布单失败（下次启动重试）: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO config_release_items(id,release_id,key,old_json,new_json) VALUES(?,?,?,?,?)`,
			"cfgitem_"+releaseID+"_0", releaseID, SKUsKey, stored, newStored); err != nil {
			_ = tx.Rollback()
			return res, fmt.Errorf("写配置发布项失败（下次启动重试）: %w", err)
		}
		after, _ := json.Marshal(map[string]any{"added": added, "note": addDefaultSKUsNote})
		if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
			VALUES(?,?,?,?,?,?)`, addDefaultSKUsActor, "config_item_migrate", SKUsKey, stored, string(after), now); err != nil {
			_ = tx.Rollback()
			return res, fmt.Errorf("写审计失败（下次启动重试）: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return res, err
		}
		return AddDefaultSKUsResult{Added: added, ReleaseID: releaseID}, nil
	}
	return res, fmt.Errorf("catalog.skus 并发写入冲突，本次未追加缺失 SKU（下次启动重试）")
}
