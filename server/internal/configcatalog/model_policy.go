// model_policy.go — SKU 级模型策略（r69）：P1/P2/关键词补句/面试报告用哪个模型，
// 由账号当前生效 SKU 在 catalog.skus.<sku>.model_policy 里声明；缺省/空对象 = 走现有
// 节点绑定 → wf_global_default → server.json 默认。
//
// 值 = 模型库条目 id（wf_models.id，形如 wm_DeepSeek___Chat）。运行时解析时若条目缺失/
// 禁用/供应商 key 未配置，自动回落现有全局路由，并在 validation 记 model_fallback。
package configcatalog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 模型策略槽位键（后台 SKU 页四个下拉；都是小写稳定键）。
const (
	ModelPolicyP1              = "p1"
	ModelPolicyP2              = "p2"
	ModelPolicyKeywordFamiliar = "keyword_familiar"
	ModelPolicyInterviewReport = "interview_report"
)

// 默认模型库条目 id（由 httpapi.ensureModelTables 预置；与 seedMainstreamModels 的命名规则一致）。
const (
	ModelIDDeepSeekChat = "wm_DeepSeek___Chat"
	ModelIDClaudeSonnet = "wm_Anthropic___Claude_Sonnet_4"
)

// ModelPolicyKeys 固定顺序（后台表单/审计/测试用）。
func ModelPolicyKeys() []string {
	return []string{ModelPolicyP1, ModelPolicyP2, ModelPolicyKeywordFamiliar, ModelPolicyInterviewReport}
}

// CloneModelPolicy 深拷贝（避免 catalog 默认 map 被调用方改坏）。
func CloneModelPolicy(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// DefaultFreeModelPolicy 免费账号（无 SKU）默认全 DeepSeek。
// 免费没有 SKU 行，因此这是运行时兜底，不属于某个 catalog SKU。
func DefaultFreeModelPolicy() map[string]string {
	return map[string]string{
		ModelPolicyP1:              ModelIDDeepSeekChat,
		ModelPolicyP2:              ModelIDDeepSeekChat,
		ModelPolicyKeywordFamiliar: ModelIDDeepSeekChat,
		ModelPolicyInterviewReport: ModelIDDeepSeekChat,
	}
}

// DefaultBragModelPolicy brag（$3.99）全 DeepSeek（用户拍板）。
func DefaultBragModelPolicy() map[string]string {
	return DefaultFreeModelPolicy()
}

// DefaultStandardModelPolicy standard：P1/P2 Claude Sonnet 4（可运营改）；
// 关键词补句/面试报告默认仍走 DeepSeek，避免辅助槽位无谓烧贵模型。
func DefaultStandardModelPolicy() map[string]string {
	return map[string]string{
		ModelPolicyP1:              ModelIDClaudeSonnet,
		ModelPolicyP2:              ModelIDClaudeSonnet,
		ModelPolicyKeywordFamiliar: ModelIDDeepSeekChat,
		ModelPolicyInterviewReport: ModelIDDeepSeekChat,
	}
}

// DefaultModelPolicyForSKU 按 SKU id 返回默认策略；未知/单次包返回 nil（不猜）。
//
//	gray_invite / brag_* → 全 DeepSeek
//	std_* / student_*    → P1/P2 Claude Sonnet 4，其余 DeepSeek
func DefaultModelPolicyForSKU(id string) (map[string]string, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	switch {
	case id == InviteSKUID, strings.Contains(id, "invite"), strings.HasPrefix(id, "brag_"):
		return DefaultBragModelPolicy(), true
	case strings.HasPrefix(id, "std_"), strings.HasPrefix(id, "student_"):
		return DefaultStandardModelPolicy(), true
	default:
		return nil, false
	}
}

// NormalizeModelPolicy 归一化：只保留四个已知键、去空格、丢掉空值。
func NormalizeModelPolicy(in map[string]string) map[string]string {
	out := map[string]string{}
	known := map[string]bool{}
	for _, k := range ModelPolicyKeys() {
		known[k] = true
	}
	for k, v := range in {
		key := strings.ToLower(strings.TrimSpace(k))
		if !known[key] {
			continue
		}
		v = strings.TrimSpace(v)
		if v != "" {
			out[key] = v
		}
	}
	return out
}

// ValidateModelPolicy 严格校验（Admin 保存/目录解析时展示给人看）。
func ValidateModelPolicy(id string, policy map[string]string) error {
	known := map[string]bool{}
	for _, k := range ModelPolicyKeys() {
		known[k] = true
	}
	for k, v := range policy {
		key := strings.ToLower(strings.TrimSpace(k))
		if !known[key] {
			return fmt.Errorf("SKU %s model_policy 键 %q 非法（只允许 p1/p2/keyword_familiar/interview_report）", id, k)
		}
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("SKU %s model_policy.%s 不能为空（不配置请删除该键）", id, key)
		}
		if len(v) > 128 {
			return fmt.Errorf("SKU %s model_policy.%s 过长（>128）", id, key)
		}
	}
	return nil
}

// EnsureCatalogSKUModelPolicies 对已存在的 catalog.skus 幂等补齐 model_policy：
//   - 只补**缺失整个 model_policy 键**的已知 SKU 家族（std_/student_/brag_/gray_invite）；
//   - 已有对象（包括运营清空后的 {}）绝不覆盖；未知 SKU 不猜；
//   - 走 admin_audit 留痕；CAS 写避免与后台并发保存互相覆盖。
//
// 返回本次补齐的 SKU 数（0 = 幂等）。
func EnsureCatalogSKUModelPolicies(db *sql.DB) (int, error) {
	if db == nil {
		return 0, nil
	}
	for attempt := 0; attempt < 5; attempt++ {
		var stored string
		err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, SKUsKey).Scan(&stored)
		if err == sql.ErrNoRows {
			return 0, nil // 干净库由 Seed 的默认目录负责（已带 model_policy）
		}
		if err != nil {
			return 0, err
		}
		newStored, added, perr := planCatalogSKUModelPolicies(stored)
		if perr != nil {
			return 0, perr
		}
		if added == 0 || newStored == stored {
			return 0, nil
		}
		now := nowRFC3339()
		tx, err := db.Begin()
		if err != nil {
			return 0, err
		}
		res, err := tx.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=? AND value_json=?`,
			newStored, now, SKUsKey, stored)
		if err != nil {
			_ = tx.Rollback()
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			_ = tx.Rollback()
			continue
		}
		if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
			VALUES(?,?,?,?,?,?)`, "system:r69-model-policy", "config_item_migrate", SKUsKey,
			truncateForAudit(stored), truncateForAudit(newStored), now); err != nil {
			_ = tx.Rollback()
			return 0, err
		}
		if err := tx.Commit(); err != nil {
			return 0, err
		}
		return added, nil
	}
	return 0, fmt.Errorf("catalog.skus 并发写入冲突，模型策略补齐本次未生效（下次启动重试）")
}

func planCatalogSKUModelPolicies(stored string) (string, int, error) {
	raw := strings.TrimSpace(stored)
	wrapped := false
	var inner string
	if json.Unmarshal([]byte(raw), &inner) == nil && strings.TrimSpace(inner) != "" {
		raw, wrapped = strings.TrimSpace(inner), true
	}
	if _, err := ParseCatalogSKUs(raw); err != nil {
		return "", 0, fmt.Errorf("catalog.skus 当前不可解析，跳过模型策略补齐（保留原值）: %w", err)
	}
	var objs []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &objs); err != nil {
		return "", 0, fmt.Errorf("catalog.skus 结构解析失败: %w", err)
	}
	added := 0
	for _, obj := range objs {
		if rawPol, ok := obj["model_policy"]; ok {
			// 键存在即视为运营已声明（{} = 明确走全局，不再补默认）。
			if strings.TrimSpace(string(rawPol)) != "" && strings.TrimSpace(string(rawPol)) != "null" {
				continue
			}
			// null 视作未配置，继续补。
		}
		var id string
		if rawID, ok := obj["id"]; ok {
			_ = json.Unmarshal(rawID, &id)
		}
		policy, ok := DefaultModelPolicyForSKU(id)
		if !ok {
			continue
		}
		pb, err := marshalNoHTMLEscape(policy)
		if err != nil {
			return "", 0, err
		}
		obj["model_policy"] = pb
		added++
	}
	if added == 0 {
		return stored, 0, nil
	}
	nb, err := marshalNoHTMLEscape(objs)
	if err != nil {
		return "", 0, err
	}
	out := string(nb)
	if wrapped {
		wb, err := marshalNoHTMLEscape(out)
		if err != nil {
			return "", 0, err
		}
		out = string(wb)
	}
	return out, added, nil
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

func truncateForAudit(s string) string {
	const limit = 4000
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}
