// skus_migrate.go — 存量 SKU 面试权益迁移（r27）。
//
// 背景：r26 在 catalog.skus.grants 里新增 interview_full / interview_quick，但只写进了
// “干净库”的出厂目录；存量库（r20 形态的 9 个 SKU）里没有这两个键，部署 r26 后老账号
// 不会按新 SKU 面试额度工作。
//
// 口径（父任务 r27）：
//   - 服务端启动/ensure 配置时对**已存在**的 catalog.skus 做幂等、非破坏性补齐；
//   - 保留所有已有字段/价格/store_product_id/active/sort/自定义 grants（连未知字段也不丢，
//     解析用 map[string]json.RawMessage 保留原始值）；
//   - 只补缺失的 interview_full / interview_quick，按 SKU id 取默认值：
//     gray_invite 1/1、std_* 1/1、brag_* 0/1、interview_pack full 5；其他未知 SKU 不猜；
//   - 已有键（包括管理员自定义的 0/2/10）绝不覆盖；旧 interview 键原样保留，不转换；
//   - 幂等：第二次启动 0 变化（不写 config_items、不新增 release/audit 行）；
//   - 走现有配置中心发布机制：一次变更 = config_releases(status=published) +
//     config_release_items(old/new) + admin_audit(config_item_migrate)，后台可回滚；
//   - 并发安全：UPDATE ... WHERE value_json=旧值 的 CAS + 重读重试，多副本启动不会互相覆盖。
package configcatalog

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// migration 审计/发布单的固定身份。
const (
	interviewGrantMigrationActor   = "system:r27-sku-migration"
	interviewGrantMigrationNote    = "r27 存量 SKU 面试权益自动补齐：只补 catalog.skus.grants 缺失的 interview_full/interview_quick，不覆盖已有键/价格/上下架/排序"
	interviewGrantMigrationRelease = "cfgitemrel_mig_"
)

// InterviewGrantAddition 一个 SKU 本次新增的面试额度键（审计/日志用）。
type InterviewGrantAddition struct {
	SKU   string         `json:"sku"`
	Added map[string]int `json:"added"`
}

// InterviewGrantMigration 迁移结果。SKUsChanged=0 表示无变化（幂等）。
type InterviewGrantMigration struct {
	SKUsChanged int                      `json:"skus_changed"`
	GrantsAdded int                      `json:"grants_added"`
	ReleaseID   string                   `json:"release_id,omitempty"`
	Changes     []InterviewGrantAddition `json:"changes,omitempty"`
}

// InterviewGrantDefaultsForSKU 按 SKU id 返回 r26 口径的面试额度默认键。
// 只覆盖已知/可推导的 SKU 家族；其他未知 SKU 返回 nil（不猜，避免给运营自建商品乱发权益）。
//
//	gray_invite     → interview_full 1 / interview_quick 1
//	std_*           → interview_full 1 / interview_quick 1
//	brag_*          → interview_full 0 / interview_quick 1（显式 0 = 不含完整面试）
//	interview_pack  → interview_full 5（一次性 5 场完整面试，不抵快面）
func InterviewGrantDefaultsForSKU(id string) map[string]int {
	id = strings.ToLower(strings.TrimSpace(id))
	switch {
	case id == InviteSKUID:
		return map[string]int{"interview_full": 1, "interview_quick": 1}
	case id == "interview_pack":
		return map[string]int{"interview_full": 5}
	case strings.HasPrefix(id, "std_"):
		return map[string]int{"interview_full": 1, "interview_quick": 1}
	case strings.HasPrefix(id, "brag_"):
		return map[string]int{"interview_full": 0, "interview_quick": 1}
	default:
		return nil
	}
}

// EnsureCatalogSKUInterviewGrants 对已存在的 catalog.skus 幂等补齐面试额度键。
//
//   - 键不存在（干净库/旧库尚未 seed）→ 0 变化；出厂默认由 Seed 负责写入（已含两键）；
//   - JSON 非法/校验失败 → 返回错误且**不改原值**（启动日志告警，下次启动重试）；
//   - 有变更 → 同一事务内写 config_items + 发布单 + 审计；CAS 失败（并发启动/后台同时在改）重读重试。
func EnsureCatalogSKUInterviewGrants(db *sql.DB) (InterviewGrantMigration, error) {
	var res InterviewGrantMigration
	if db == nil {
		return res, nil
	}
	// 最多重试 5 次：每次都是“基于最新值重算 + CAS 写”。
	for attempt := 0; attempt < 5; attempt++ {
		var stored string
		err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, SKUsKey).Scan(&stored)
		if err == sql.ErrNoRows {
			return res, nil // 没有存量目录：交给 Seed 的出厂默认（本身已带面试两键）
		}
		if err != nil {
			return res, err
		}
		newStored, changes, perr := planCatalogSKUInterviewGrants(stored)
		if perr != nil {
			return res, perr
		}
		if len(changes) == 0 || newStored == stored {
			return res, nil // 幂等：第二次启动 0 变化
		}

		now := time.Now().UTC().Format(time.RFC3339)
		releaseID := fmt.Sprintf("%s%d", interviewGrantMigrationRelease, time.Now().UnixNano())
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
		if err := writeInterviewGrantMigrationRelease(tx, releaseID, stored, newStored, changes, now); err != nil {
			_ = tx.Rollback()
			return res, fmt.Errorf("写配置发布单/审计失败（迁移未生效，下次启动重试）: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return res, err
		}
		res = InterviewGrantMigration{
			SKUsChanged: len(changes),
			GrantsAdded: countAddedGrants(changes),
			ReleaseID:   releaseID,
			Changes:     changes,
		}
		return res, nil
	}
	return res, fmt.Errorf("catalog.skus 并发写入冲突，本次未迁移（下次启动重试）")
}

// planCatalogSKUInterviewGrants 计算“补齐后的存储值”；不改库。
// stored 为 config_items.value_json 原样（可能是 JSON 字符串包装，也可能是裸数组）。
// 无变化时返回原 stored 字符串（保证第二次启动字节级不变）。
func planCatalogSKUInterviewGrants(stored string) (string, []InterviewGrantAddition, error) {
	raw := strings.TrimSpace(stored)
	wrapped := false
	var inner string
	if json.Unmarshal([]byte(raw), &inner) == nil && strings.TrimSpace(inner) != "" {
		raw, wrapped = strings.TrimSpace(inner), true
	}
	// 先按运行时同一套规则严格校验：坏目录不碰（非破坏性），避免把运营正在编辑的值改坏。
	if _, err := ParseCatalogSKUs(raw); err != nil {
		return "", nil, fmt.Errorf("catalog.skus 当前不可解析，跳过自动补齐（保留原值）: %w", err)
	}
	var objs []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &objs); err != nil {
		return "", nil, fmt.Errorf("catalog.skus 结构解析失败: %w", err)
	}

	changes := make([]InterviewGrantAddition, 0, len(objs))
	for _, obj := range objs {
		var id string
		if rawID, ok := obj["id"]; ok {
			_ = json.Unmarshal(rawID, &id)
		}
		defaults := InterviewGrantDefaultsForSKU(id)
		if len(defaults) == 0 {
			continue // 未知 SKU：不猜
		}
		grants := map[string]json.RawMessage{}
		if rawGrants, ok := obj["grants"]; ok {
			trimmed := strings.TrimSpace(string(rawGrants))
			if trimmed != "" && trimmed != "null" {
				if err := json.Unmarshal(rawGrants, &grants); err != nil {
					return "", nil, fmt.Errorf("SKU %s 的 grants 不是对象: %w", strings.ToLower(strings.TrimSpace(id)), err)
				}
			}
		}
		// 已有键按“归一化后”判断：大小写/空格不同的同义键也算已配置，绝不重复添加。
		present := map[string]bool{}
		for k := range grants {
			present[strings.ToLower(strings.TrimSpace(k))] = true
		}
		added := map[string]int{}
		for key, val := range defaults {
			if present[key] {
				continue
			}
			grants[key] = json.RawMessage(strconv.Itoa(val))
			added[key] = val
		}
		if len(added) == 0 {
			continue
		}
		gb, err := marshalNoHTMLEscape(grants)
		if err != nil {
			return "", nil, err
		}
		obj["grants"] = gb
		changes = append(changes, InterviewGrantAddition{
			SKU:   strings.ToLower(strings.TrimSpace(id)),
			Added: added,
		})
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

// writeInterviewGrantMigrationRelease 在迁移事务内写发布单 + 审计（复用配置中心既有表，
// 后台“配置项草稿”列表可见，status=published 可直接走既有 rollback）。
func writeInterviewGrantMigrationRelease(tx *sql.Tx, id, oldJSON, newJSON string,
	changes []InterviewGrantAddition, now string) error {
	diff, err := marshalNoHTMLEscape(map[string]any{
		"key": SKUsKey, "migration": "r27_interview_grants", "changes": changes,
	})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO config_releases
		(id,status,note,diff_json,simulation_json,approvals_json,canary_pct,created_by,published_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, "published", interviewGrantMigrationNote, string(diff), "{}", "[]", 0,
		interviewGrantMigrationActor, now, now, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO config_release_items(id,release_id,key,old_json,new_json) VALUES(?,?,?,?,?)`,
		"cfgitem_"+id+"_0", id, SKUsKey, oldJSON, newJSON); err != nil {
		return err
	}
	after, err := marshalNoHTMLEscape(map[string]any{
		"value":   json.RawMessage(newJSON),
		"changes": changes,
		"note":    interviewGrantMigrationNote,
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, interviewGrantMigrationActor, "config_item_migrate", SKUsKey, oldJSON, string(after), now)
	return err
}

// marshalNoHTMLEscape 序列化但不转义 <>&（目录里有中文文案，保持可读）。
func marshalNoHTMLEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func countAddedGrants(changes []InterviewGrantAddition) int {
	n := 0
	for _, c := range changes {
		n += len(c.Added)
	}
	return n
}
