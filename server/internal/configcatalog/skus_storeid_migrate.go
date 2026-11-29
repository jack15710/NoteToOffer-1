// skus_storeid_migrate.go — 非学生 SKU StoreKit 商品 ID 改名迁移（r30）。
//
// 背景：产品改名 NoteToOffer，bundle id 已改 com.notetooffer.app；干净库的
// catalog.skus 里非学生 SKU 的 store_product_id 仍是 com.pivotpath.brag.* /
// com.pivotpath.std.* / com.pivotpath.pack.*。App Store 商品 ID 上架后不可改，
// 现在尚未创建商品，是最后改名窗口。
//
// 口径（父任务 r30）：
//   - 只对**已存在**的 catalog.skus 做幂等、非破坏性迁移；键不存在时 0 变化
//     （出厂默认已含新 ID，由 Seed 负责写入）；
//   - 只替换“已知 SKU id + 旧商品 ID 精确匹配”的值；已是新 ID、自定义 ID、空值、
//     未知 SKU 一律不动（其他 SKU 不改）；
//   - 保留价格 / grants / active / sort / name / description 及未知字段；存储形态
//     （JSON 字符串包装 / 裸数组）保持不变；
//   - 幂等：第二次启动 0 变化（不写 config_items、不新增 release/audit 行）；
//   - 与 r27 相同：同一事务内 config_items CAS + config_releases/config_release_items +
//     admin_audit，走现有配置中心发布机制，后台可回滚；
//   - 并发安全：UPDATE ... WHERE value_json=旧值 的 CAS + 最多 5 次重读重试，
//     多副本启动不会互相覆盖。
package configcatalog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// r30 迁移的审计/发布单固定身份。
// 发布单 id 沿用 cfgitemrel_ 前缀，后台“配置项草稿”列表可见（published 可直接走既有 rollback）。
const (
	storeProductIDMigrationActor   = "system:r30-store-product-id"
	storeProductIDMigrationNote    = "r30 非学生 SKU StoreKit 商品 ID 改名：只把 catalog.skus 中已知旧 ID（com.pivotpath.*）精确替换为 com.notetooffer.app.*，不覆盖价格/权益/上下架/排序/自定义 ID"
	storeProductIDMigrationRelease = "cfgitemrel_mig_"
)

// r30 之前的旧商品 ID（只用于精确匹配；改名前值）。
const (
	legacyStoreProductIDBragMonthly   = "com.pivotpath.brag.monthly"
	legacyStoreProductIDBragIntro     = "com.pivotpath.brag.intro"
	legacyStoreProductIDBragAnnual    = "com.pivotpath.brag.annual"
	legacyStoreProductIDStdMonthly    = "com.pivotpath.std.monthly"
	legacyStoreProductIDStdQuarterly  = "com.pivotpath.std.quarterly"
	legacyStoreProductIDStdAnnual     = "com.pivotpath.std.annual"
	legacyStoreProductIDInterviewPack = "com.pivotpath.pack.interview"
	legacyStoreProductIDReviewSingle  = "com.pivotpath.pack.review"
)

// storeProductIDTarget 一个 SKU 的旧/新商品 ID（只有旧值精确匹配时才替换）。
type storeProductIDTarget struct {
	Old string
	New string
}

// storeProductIDMigrationTargets SKU id → 旧/新商品 ID。
// 只包含 8 个非学生、非邀请 SKU；gray_invite 不售卖、默认保持空，其他自建 SKU 不猜。
var storeProductIDMigrationTargets = map[string]storeProductIDTarget{
	"brag_monthly":           {Old: legacyStoreProductIDBragMonthly, New: storeProductIDBragMonthly},
	"brag_intro_first_month": {Old: legacyStoreProductIDBragIntro, New: storeProductIDBragIntro},
	"brag_annual":            {Old: legacyStoreProductIDBragAnnual, New: storeProductIDBragAnnual},
	"std_monthly":            {Old: legacyStoreProductIDStdMonthly, New: storeProductIDStdMonthly},
	"std_quarterly":          {Old: legacyStoreProductIDStdQuarterly, New: storeProductIDStdQuarterly},
	"std_annual":             {Old: legacyStoreProductIDStdAnnual, New: storeProductIDStdAnnual},
	"interview_pack":         {Old: legacyStoreProductIDInterviewPack, New: storeProductIDInterviewPack},
	"review_single":          {Old: legacyStoreProductIDReviewSingle, New: storeProductIDReviewSingle},
}

// StoreProductIDChange 一个 SKU 本次的商品 ID 变更（审计/日志用）。
type StoreProductIDChange struct {
	SKU string `json:"sku"`
	Old string `json:"old"`
	New string `json:"new"`
}

// StoreProductIDMigration 迁移结果。SKUsChanged=0 表示无变化（幂等）。
type StoreProductIDMigration struct {
	SKUsChanged int                    `json:"skus_changed"`
	ReleaseID   string                 `json:"release_id,omitempty"`
	Changes     []StoreProductIDChange `json:"changes,omitempty"`
}

// EnsureCatalogSKUStoreProductIDs 对已存在的 catalog.skus 幂等替换已知旧商品 ID。
//
//   - 键不存在（干净库/尚未 seed）→ 0 变化；出厂默认由 Seed 写入（已是新 ID）；
//   - JSON 非法/校验失败 → 返回错误且**不改原值**（启动日志告警，下次启动重试）；
//   - 有变更 → 同一事务内写 config_items + 发布单 + 审计；CAS 失败（并发启动/后台同时在改）
//     重读重试。
func EnsureCatalogSKUStoreProductIDs(db *sql.DB) (StoreProductIDMigration, error) {
	var res StoreProductIDMigration
	if db == nil {
		return res, nil
	}
	// 最多重试 5 次：每次都是“基于最新值重算 + CAS 写”。
	for attempt := 0; attempt < 5; attempt++ {
		var stored string
		err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, SKUsKey).Scan(&stored)
		if err == sql.ErrNoRows {
			return res, nil // 没有存量目录：交给 Seed 的出厂默认（本身已是新 ID）
		}
		if err != nil {
			return res, err
		}
		newStored, changes, perr := planCatalogSKUStoreProductIDs(stored)
		if perr != nil {
			return res, perr
		}
		if len(changes) == 0 || newStored == stored {
			return res, nil // 幂等：第二次启动 0 变化
		}

		now := time.Now().UTC().Format(time.RFC3339)
		releaseID := fmt.Sprintf("%s%d", storeProductIDMigrationRelease, time.Now().UnixNano())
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
			// 另一个副本/后台请求刚改过：回滚后按最新值重算，不覆盖别人的写入。
			_ = tx.Rollback()
			continue
		}
		if err := writeStoreProductIDMigrationRelease(tx, releaseID, stored, newStored, changes, now); err != nil {
			_ = tx.Rollback()
			return res, fmt.Errorf("写配置发布单/审计失败（商品 ID 迁移未生效，下次启动重试）: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return res, err
		}
		res = StoreProductIDMigration{
			SKUsChanged: len(changes),
			ReleaseID:   releaseID,
			Changes:     changes,
		}
		return res, nil
	}
	return res, fmt.Errorf("catalog.skus 并发写入冲突，本次商品 ID 未迁移（下次启动重试）")
}

// planCatalogSKUStoreProductIDs 计算“替换已知旧 ID 后的存储值”；不改库。
// stored 为 config_items.value_json 原样（可能是 JSON 字符串包装，也可能是裸数组）。
// 无变化时返回原 stored 字符串（保证第二次启动字节级不变）。
func planCatalogSKUStoreProductIDs(stored string) (string, []StoreProductIDChange, error) {
	raw := strings.TrimSpace(stored)
	wrapped := false
	var inner string
	if json.Unmarshal([]byte(raw), &inner) == nil && strings.TrimSpace(inner) != "" {
		raw, wrapped = strings.TrimSpace(inner), true
	}
	// 先按运行时同一套规则严格校验：坏目录不碰（非破坏性），避免把运营正在编辑的值改坏。
	if _, err := ParseCatalogSKUs(raw); err != nil {
		return "", nil, fmt.Errorf("catalog.skus 当前不可解析，跳过商品 ID 迁移（保留原值）: %w", err)
	}
	var objs []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &objs); err != nil {
		return "", nil, fmt.Errorf("catalog.skus 结构解析失败: %w", err)
	}

	changes := make([]StoreProductIDChange, 0, len(objs))
	for _, obj := range objs {
		var id string
		if rawID, ok := obj["id"]; ok {
			_ = json.Unmarshal(rawID, &id)
		}
		id = strings.ToLower(strings.TrimSpace(id))
		target, known := storeProductIDMigrationTargets[id]
		if !known {
			continue // 未知/自建 SKU：不改（即使 store_product_id 看起来像旧 ID）
		}
		rawSP, ok := obj["store_product_id"]
		if !ok {
			continue // 老目录缺该字段：不凭空补
		}
		var cur string
		if err := json.Unmarshal(rawSP, &cur); err != nil {
			return "", nil, fmt.Errorf("SKU %s 的 store_product_id 不是字符串: %w", id, err)
		}
		// 只有旧 ID 精确匹配才替换：已是新 ID / 自定义 ID / 空值一律保留。
		if strings.TrimSpace(cur) != target.Old {
			continue
		}
		nb, err := json.Marshal(target.New)
		if err != nil {
			return "", nil, err
		}
		obj["store_product_id"] = nb
		changes = append(changes, StoreProductIDChange{SKU: id, Old: target.Old, New: target.New})
	}
	if len(changes) == 0 {
		return stored, nil, nil
	}
	nb, err := marshalNoHTMLEscape(objs)
	if err != nil {
		return "", nil, err
	}
	out := string(nb)
	if wrapped {
		wb, err := marshalNoHTMLEscape(out)
		if err != nil {
			return "", nil, err
		}
		out = string(wb)
	}
	return out, changes, nil
}

// writeStoreProductIDMigrationRelease 在迁移事务内写发布单 + 审计（复用配置中心既有表，
// 后台“配置项草稿”列表可见，status=published 可直接走既有 rollback）。
func writeStoreProductIDMigrationRelease(tx *sql.Tx, id, oldJSON, newJSON string,
	changes []StoreProductIDChange, now string) error {
	diff, err := marshalNoHTMLEscape(map[string]any{
		"key": SKUsKey, "migration": "r30_store_product_ids", "changes": changes,
	})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO config_releases
		(id,status,note,diff_json,simulation_json,approvals_json,canary_pct,created_by,published_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, "published", storeProductIDMigrationNote, string(diff), "{}", "[]", 0,
		storeProductIDMigrationActor, now, now, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO config_release_items(id,release_id,key,old_json,new_json) VALUES(?,?,?,?,?)`,
		"cfgitem_"+id+"_0", id, SKUsKey, oldJSON, newJSON); err != nil {
		return err
	}
	after, err := marshalNoHTMLEscape(map[string]any{
		"value":   json.RawMessage(newJSON),
		"changes": changes,
		"note":    storeProductIDMigrationNote,
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, storeProductIDMigrationActor, "config_item_migrate", SKUsKey, oldJSON, string(after), now)
	return err
}
