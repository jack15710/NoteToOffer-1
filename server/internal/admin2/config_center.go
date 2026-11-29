// config_center.go — v7.1 配置中心（config_items 生效值 + 草稿发布/回滚）。
//
// 口径（r2 06 §9）：
//   - config_items 是业务真正读取的生效值（resume 域 quota / pricing / model 预算直接读它）；
//   - 草稿复用既有 config_releases / config_release_items（不新建 config_versions 表，schema 保持 54）；
//   - 每次直接改值/建草稿/发布/回滚都写 admin_audit（运营审计唯一入口）；
//   - 发布 = 把草稿 new_json 写入 config_items；回滚 = 把 old_json 写回 config_items。
package admin2

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/runtimecfg"
)

// cfgItemReleasePrefix 配置项草稿的 ID 前缀。发布单与 admin2 参数发布单共用
// config_releases 表，用前缀隔离两类发布单，避免误走 admin2.Publish（它只写 config_parameters）。
const cfgItemReleasePrefix = "cfgitemrel_"

// ConfigItem config_items 一行（生效值 + 类型 + 更新时间）。
type ConfigItem struct {
	Key       string `json:"key"`
	Value     any    `json:"value"`
	ValueJSON string `json:"value_json"`
	Type      string `json:"type"`
	UpdatedAt string `json:"updated_at"`
}

// ConfigDraft 配置项草稿（落 config_releases + config_release_items）。
type ConfigDraft struct {
	ID           string            `json:"id"`
	Status       string            `json:"status"` // draft | published | rolled_back
	Note         string            `json:"note"`
	Items        []ConfigDraftItem `json:"items"`
	CreatedBy    string            `json:"created_by"`
	PublishedAt  string            `json:"published_at,omitempty"`
	RolledBackAt string            `json:"rolled_back_at,omitempty"`
	CreatedAt    string            `json:"created_at"`
	UpdatedAt    string            `json:"updated_at"`
}

// ConfigDraftItem 一条 key 的新旧值（old 为建草稿时的生效值）。
type ConfigDraftItem struct {
	Key     string `json:"key"`
	Old     any    `json:"old"`
	New     any    `json:"new"`
	OldJSON string `json:"old_json"`
	NewJSON string `json:"new_json"`
	Type    string `json:"type"`
	Changed bool   `json:"changed"`
}

/* ---------- 生效值 ---------- */

// ConfigItems 全部 config_items（按 key 排序）。
func (s *Service) ConfigItems() ([]ConfigItem, error) {
	rows, err := s.DB.Query(`SELECT key, value_json, updated_at FROM config_items ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConfigItem{}
	for rows.Next() {
		var it ConfigItem
		if err := rows.Scan(&it.Key, &it.ValueJSON, &it.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(it.ValueJSON), &it.Value)
		it.Type = valueKind(it.Value)
		out = append(out, it)
	}
	return out, rows.Err()
}

// ConfigItem 单个生效值。
func (s *Service) ConfigItem(key string) (*ConfigItem, error) {
	var it ConfigItem
	err := s.DB.QueryRow(`SELECT key, value_json, updated_at FROM config_items WHERE key=?`, key).
		Scan(&it.Key, &it.ValueJSON, &it.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "配置项不存在: "+key)
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(it.ValueJSON), &it.Value)
	it.Type = valueKind(it.Value)
	return &it, nil
}

// SetConfigItem 直接改生效值（紧急/演示路径；正规路径是草稿→发布）。
// 写 admin_audit：admin_id/action/target/before_json/after_json。
func (s *Service) SetConfigItem(actor, key string, value any, note string) (*ConfigItem, error) {
	cur, err := s.ConfigItem(key)
	if err != nil {
		return nil, err
	}
	if err := validateConfigValue(key, cur.Value, value); err != nil {
		return nil, err
	}
	nj, err := json.Marshal(value)
	if err != nil {
		return nil, Err("BAD_REQUEST", "值不是合法 JSON")
	}
	now := s.nowStr()
	if _, err := s.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`, string(nj), now, key); err != nil {
		return nil, err
	}
	s.adminAudit(actor, "config_item_set", key, cur.ValueJSON, auditJSON(value, note))
	return s.ConfigItem(key)
}

/* ---------- 草稿 ---------- */

// CreateConfigDraft 建配置项草稿（只写 config_releases/items，不改生效值）。
func (s *Service) CreateConfigDraft(actor, note string, items map[string]any) (*ConfigDraft, error) {
	if len(items) == 0 {
		return nil, Err("BAD_REQUEST", "草稿至少包含一个配置项")
	}
	keys := make([]string, 0, len(items))
	for k := range items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	draftItems := make([]ConfigDraftItem, 0, len(keys))
	for _, k := range keys {
		cur, err := s.ConfigItem(k)
		if err != nil {
			return nil, err // NOT_FOUND 直接上抛（不允许凭空造 key）
		}
		if err := validateConfigValue(k, cur.Value, items[k]); err != nil {
			return nil, err
		}
		oj, _ := json.Marshal(cur.Value)
		nj, _ := json.Marshal(items[k])
		draftItems = append(draftItems, ConfigDraftItem{Key: k, Old: cur.Value, New: items[k],
			OldJSON: string(oj), NewJSON: string(nj), Type: cur.Type, Changed: string(oj) != string(nj)})
	}
	id := cfgItemReleasePrefix + fmt.Sprintf("%d", time.Now().UnixNano())
	now := s.nowStr()
	d := &ConfigDraft{ID: id, Status: "draft", Note: note, Items: draftItems, CreatedBy: actor,
		CreatedAt: now, UpdatedAt: now}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO config_releases
		(id,status,note,diff_json,simulation_json,approvals_json,canary_pct,created_by,created_at,updated_at)
		VALUES(?,'draft',?,?,'{}','[]',0,?,?,?)`, id, note, mustJSON(draftItems), actor, now, now); err != nil {
		return nil, err
	}
	for i, it := range draftItems {
		if _, err := tx.Exec(`INSERT INTO config_release_items(id,release_id,key,old_json,new_json) VALUES(?,?,?,?,?)`,
			fmt.Sprintf("cfgitem_%s_%d", id, i), id, it.Key, it.OldJSON, it.NewJSON); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.adminAudit(actor, "config_item_draft", id, "", auditJSON(draftItems, note))
	return d, nil
}

// GetConfigDraft 读配置项草稿（含逐项 old/new）。
func (s *Service) GetConfigDraft(id string) (*ConfigDraft, error) {
	if !strings.HasPrefix(id, cfgItemReleasePrefix) {
		return nil, Err("NOT_FOUND", "配置项草稿不存在: "+id)
	}
	var d ConfigDraft
	err := s.DB.QueryRow(`SELECT id,status,note,created_by,COALESCE(published_at,''),
		COALESCE(rolled_back_at,''),created_at,updated_at FROM config_releases WHERE id=?`, id).
		Scan(&d.ID, &d.Status, &d.Note, &d.CreatedBy, &d.PublishedAt, &d.RolledBackAt, &d.CreatedAt, &d.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "配置项草稿不存在: "+id)
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT key,old_json,new_json FROM config_release_items WHERE release_id=? ORDER BY key`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	d.Items = []ConfigDraftItem{}
	for rows.Next() {
		var it ConfigDraftItem
		if err := rows.Scan(&it.Key, &it.OldJSON, &it.NewJSON); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(it.OldJSON), &it.Old)
		_ = json.Unmarshal([]byte(it.NewJSON), &it.New)
		it.Type = valueKind(it.New)
		it.Changed = it.OldJSON != it.NewJSON
		d.Items = append(d.Items, it)
	}
	return &d, rows.Err()
}

// ListConfigDrafts 最近配置项草稿（默认 20）。
func (s *Service) ListConfigDrafts(limit int) ([]ConfigDraft, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.DB.Query(`SELECT id FROM config_releases WHERE id LIKE ? ORDER BY created_at DESC, id DESC LIMIT ?`,
		cfgItemReleasePrefix+"%", limit)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []ConfigDraft{}
	for _, id := range ids {
		if d, err := s.GetConfigDraft(id); err == nil {
			out = append(out, *d)
		}
	}
	return out, nil
}

// PublishConfigDraft 发布草稿：new_json → config_items（生效），并写 admin_audit。
func (s *Service) PublishConfigDraft(id, actor string) (*ConfigDraft, error) {
	d, err := s.GetConfigDraft(id)
	if err != nil {
		return nil, err
	}
	if d.Status != "draft" {
		return nil, Err("BAD_REQUEST", "只有 draft 状态的配置项草稿可以发布（当前 "+d.Status+"）")
	}
	now := s.nowStr()
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, it := range d.Items {
		res, err := tx.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`, it.NewJSON, now, it.Key)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, Err("NOT_FOUND", "配置项已不存在: "+it.Key)
		}
	}
	if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "config_item_publish", id, "", auditJSON(d.Items, ""), now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE config_releases SET status='published',published_at=?,updated_at=? WHERE id=?`,
		now, now, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetConfigDraft(id)
}

// RollbackConfigDraft 回滚已发布草稿：old_json → config_items，并写 admin_audit。
func (s *Service) RollbackConfigDraft(id, actor, reason string) (*ConfigDraft, error) {
	d, err := s.GetConfigDraft(id)
	if err != nil {
		return nil, err
	}
	if d.Status != "published" {
		return nil, Err("BAD_REQUEST", "只有已发布的配置项草稿可以回滚（当前 "+d.Status+"）")
	}
	now := s.nowStr()
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, it := range d.Items {
		if _, err := tx.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`, it.OldJSON, now, it.Key); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "config_item_rollback", id, "", auditJSON(d.Items, reason), now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE config_releases SET status='rolled_back',rolled_back_at=?,updated_at=? WHERE id=?`,
		now, now, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetConfigDraft(id)
}

/* ---------- P2 Input Map ---------- */

// P2InputMapVersion p2_input_map_versions 一行。
type P2InputMapVersion struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Blocks    any    `json:"blocks"`
	BlocksRaw string `json:"blocks_json"`
	Status    string `json:"status"` // draft | published | archived
	CreatedAt string `json:"created_at"`
}

// 默认 10 个 P2 input block（与 resume.RenderP2Input 的 10 块一一对应）。
const defaultP2BlocksJSON = `[
 {"key":"RESUME_UNITS","required":true,"source":"B1 snapshot units"},
 {"key":"PROFILE","required":true,"source":"resume profile"},
 {"key":"TARGET","required":true,"source":"target role/company/JD"},
 {"key":"APPROVED_OPERATIONS","required":true,"source":"P1 approved revision_operations"},
 {"key":"CANDIDATE_ANSWERS","required":false,"source":"confirmation answers"},
 {"key":"DO_NOT_CHANGE","required":true,"source":"P1 do_not_change"},
 {"key":"TERMS_NOT_TO_CLAIM","required":true,"source":"P1 terms/blocked claims"},
 {"key":"KEYWORD_GUIDANCE","required":true,"source":"P1 keyword_plan"},
 {"key":"STRUCTURE_GUIDANCE","required":true,"source":"P1 structure_recommendations"},
 {"key":"EMPHASIS_HINTS","required":false,"source":"user emphasis hints"}
]`

// EnsureP2InputMapSeed 空表时写入 v1 已发布版本（幂等）。
func (s *Service) EnsureP2InputMapSeed() {
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM p2_input_map_versions`).Scan(&n); err != nil || n > 0 {
		return
	}
	if _, err := s.DB.Exec(`INSERT INTO p2_input_map_versions(id,version,blocks_json,status,created_at)
		VALUES(?,1,?,'published',?)`, "p2map_v1", defaultP2BlocksJSON, s.nowStr()); err == nil {
		runtimecfg.InvalidateP2Map() // 启动种子后让运行时读到 v1（而非空表缓存）
	}
}

// P2InputMaps 版本列表（version 降序）。
func (s *Service) P2InputMaps() ([]P2InputMapVersion, error) {
	rows, err := s.DB.Query(`SELECT id,version,blocks_json,status,created_at FROM p2_input_map_versions ORDER BY version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []P2InputMapVersion{}
	for rows.Next() {
		v, err := scanP2Map(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// P2InputMap 单个版本。
func (s *Service) P2InputMap(id string) (*P2InputMapVersion, error) {
	row := s.DB.QueryRow(`SELECT id,version,blocks_json,status,created_at FROM p2_input_map_versions WHERE id=?`, id)
	v, err := scanP2Map(row)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "P2 Input Map 版本不存在: "+id)
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// CreateP2InputMapDraft 新版本（draft）：blocks 必须是非空 JSON 数组。
func (s *Service) CreateP2InputMapDraft(actor string, blocks json.RawMessage) (*P2InputMapVersion, error) {
	var arr []any
	if len(blocks) == 0 || json.Unmarshal(blocks, &arr) != nil || len(arr) == 0 {
		return nil, Err("BAD_REQUEST", "blocks 必须是非空 JSON 数组")
	}
	keys := map[string]bool{}
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, Err("BAD_REQUEST", "blocks 每项必须是对象")
		}
		k, _ := m["key"].(string)
		if strings.TrimSpace(k) == "" {
			return nil, Err("BAD_REQUEST", "blocks 每项必须有 key")
		}
		if keys[k] {
			return nil, Err("BAD_REQUEST", "blocks key 重复: "+k)
		}
		keys[k] = true
	}
	v := 1
	_ = s.DB.QueryRow(`SELECT COALESCE(MAX(version),0)+1 FROM p2_input_map_versions`).Scan(&v)
	id := fmt.Sprintf("p2map_v%d_%d", v, time.Now().UnixNano())
	now := s.nowStr()
	if _, err := s.DB.Exec(`INSERT INTO p2_input_map_versions(id,version,blocks_json,status,created_at)
		VALUES(?,?,?,'draft',?)`, id, v, string(blocks), now); err != nil {
		return nil, err
	}
	s.adminAudit(actor, "p2_input_map_draft", id, "", auditJSON(json.RawMessage(blocks), fmt.Sprintf("version=%d", v)))
	return s.P2InputMap(id)
}

// PublishP2InputMap 发布版本：target=published，旧的 published → archived。
func (s *Service) PublishP2InputMap(id, actor string) (*P2InputMapVersion, error) {
	v, err := s.P2InputMap(id)
	if err != nil {
		return nil, err
	}
	if v.Status == "published" {
		return v, nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE p2_input_map_versions SET status='archived' WHERE status='published' AND id<>?`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE p2_input_map_versions SET status='published' WHERE id=?`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "p2_input_map_publish", id, "", auditJSON(v.Blocks, ""), s.nowStr()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// 发布成功后立即失效运行时缓存：下一次 P2 构建输入即按新顺序/启用项渲染。
	runtimecfg.InvalidateP2Map()
	return s.P2InputMap(id)
}

func scanP2Map(sc scanner) (P2InputMapVersion, error) {
	var v P2InputMapVersion
	if err := sc.Scan(&v.ID, &v.Version, &v.BlocksRaw, &v.Status, &v.CreatedAt); err != nil {
		return v, err
	}
	_ = json.Unmarshal([]byte(v.BlocksRaw), &v.Blocks)
	return v, nil
}

/* ---------- Prompt 版本 body ---------- */

// PromptVersionDetail prompt_versions 一行 + 可编辑 body。
type PromptVersionDetail struct {
	PromptVersion
	Body string `json:"body"`
}

// PromptVersionDetail 读单版本（body 为空时尝试从配置目录补正文）。
func (s *Service) PromptVersionDetail(id string) (*PromptVersionDetail, error) {
	var p PromptVersionDetail
	err := s.DB.QueryRow(`SELECT id,slot,version,status,checksum,notes,promoted_by,created_at,COALESCE(body,'')
		FROM prompt_versions WHERE id=?`, id).
		Scan(&p.ID, &p.Slot, &p.Version, &p.Status, &p.Checksum, &p.Notes, &p.PromotedBy, &p.CreatedAt, &p.Body)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "Prompt 版本不存在: "+id)
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// CreatePromptVersion 新建一个 prompt 版本（r10 热改闭环）。
//
// 口径：
//   - slot 必填（大写归一，允许 A-Z0-9_），body 必填且 ≤1MB；version = 同 slot 现有最大 +1；
//   - 默认建 draft（不影响线上）；publish=true 时在同一事务内发布：新行 active，同 slot 旧 active
//     → retired（行与正文保留，不硬删历史）；
//   - 写 admin_audit（action=prompt_version_create）与 sha256 前 16 位 checksum；
//   - publish=true 提交后立即失效运行时 prompt 缓存 → 下一次 P1/P2/align/direction 用新正文。
func (s *Service) CreatePromptVersion(actor, slot, body, note string, publish bool) (*PromptVersionDetail, error) {
	slot = strings.ToUpper(strings.TrimSpace(slot))
	if slot == "" {
		return nil, Err("BAD_REQUEST", "slot 必填")
	}
	if len(slot) > 64 {
		return nil, Err("BAD_REQUEST", "slot 超过 64 字符")
	}
	for _, r := range slot {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return nil, Err("BAD_REQUEST", "slot 只能包含 A-Z/0-9/_")
		}
	}
	if strings.TrimSpace(body) == "" {
		return nil, Err("BAD_REQUEST", "body 不能为空")
	}
	if len(body) > 1<<20 {
		return nil, Err("BAD_REQUEST", "body 超过 1MB")
	}
	// 格式一致性：S*/G*/REPAIR 的 body 是整份 slot JSON（sections 数组）。若该 slot 现有正文
	// 是 slot JSON，新 body 也必须可解析为 slot JSON——否则运行时会静默回退文件，后台看起来
	// “发布了但没生效”。P1/P2/ALIGN/DIRECTION 的正文是普通 prompt 文本，不做该限制。
	if curBody := s.activePromptBody(slot); curBody != "" {
		if err := validatePromptBodyFormat(curBody, body); err != nil {
			return nil, err
		}
	}
	var next int
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0)+1 FROM prompt_versions WHERE slot=?`, slot).Scan(&next); err != nil {
		return nil, err
	}
	id := fmt.Sprintf("pv_%s_v%d", strings.ToLower(slot), next)
	checksum := sha16(body)
	now := s.nowStr()
	status := "draft"
	if publish {
		status = "active"
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO prompt_versions
		(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES(?,?,?,?,?,?,?,?,?)`, id, slot, next, status, checksum, strings.TrimSpace(note), actor, now, body); err != nil {
		return nil, err
	}
	if publish {
		if _, err := tx.Exec(`UPDATE prompt_versions SET status='retired' WHERE slot=? AND id<>? AND status='active'`, slot, id); err != nil {
			return nil, err
		}
	}
	after := fmt.Sprintf(`{"slot":%q,"version":%d,"status":%q,"checksum":%q,"length":%d,"note":%q}`,
		slot, next, status, checksum, len(body), strings.TrimSpace(note))
	if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "prompt_version_create", id, "", after, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if publish {
		runtimecfg.InvalidatePrompt(slot)
	}
	return s.PromptVersionDetail(id)
}

// sha16 body 的 sha256 前 16 位（与 SeedPromptVersions 的 checksum 口径一致）。
func sha16(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

// activePromptBody 当前 slot 的 active 正文（没有则空）。
func (s *Service) activePromptBody(slot string) string {
	var body string
	_ = s.DB.QueryRow(`SELECT COALESCE(body,'') FROM prompt_versions
		WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&body)
	return body
}

// isSlotJSONBody 是否是整份 slot JSON（有 slot_id 或非空 sections）。
func isSlotJSONBody(s string) bool {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") {
		return false
	}
	var probe struct {
		SlotID   string            `json:"slot_id"`
		Sections []json.RawMessage `json:"sections"`
	}
	if json.Unmarshal([]byte(s), &probe) != nil {
		return false
	}
	return strings.TrimSpace(probe.SlotID) != "" || len(probe.Sections) > 0
}

// validatePromptBodyFormat 若原正文是 slot JSON，则新正文也必须是合法 slot JSON。
func validatePromptBodyFormat(oldBody, newBody string) error {
	if !isSlotJSONBody(oldBody) {
		return nil
	}
	if !isSlotJSONBody(newBody) {
		return Err("BAD_REQUEST", "该槽位的正文是整份 slot JSON（含 sections 数组）；新 body 必须也是合法 slot JSON，否则运行时会回退文件、发布不生效")
	}
	return nil
}

// UpdatePromptVersionBody 编辑 body（只改正文，不改 slot/version；已有版本行不被替换）。
func (s *Service) UpdatePromptVersionBody(id, body, actor string) (*PromptVersionDetail, error) {
	cur, err := s.PromptVersionDetail(id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(body) == "" {
		return nil, Err("BAD_REQUEST", "body 不能为空")
	}
	if len(body) > 1<<20 {
		return nil, Err("BAD_REQUEST", "body 超过 1MB")
	}
	if err := validatePromptBodyFormat(cur.Body, body); err != nil {
		return nil, err
	}
	before := fmt.Sprintf(`{"checksum":%q,"length":%d}`, cur.Checksum, len(cur.Body))
	after := fmt.Sprintf(`{"length":%d}`, len(body))
	// 标记 embed 种子行已被人工编辑：启动时的“旧默认升级”不得再覆盖它。
	if _, err := s.DB.Exec(`UPDATE prompt_versions SET body=?,
		notes=CASE WHEN notes LIKE 'embed:%' AND notes NOT LIKE '% | edited' THEN notes || ' | edited' ELSE notes END
		WHERE id=?`, body, id); err != nil {
		return nil, err
	}
	// 若编辑的是当前 active 版本，正文变化必须让运行时缓存失效（否则要等重启/发布才生效）。
	if cur.Status == "active" {
		runtimecfg.InvalidatePrompt(cur.Slot)
	}
	s.adminAudit(actor, "prompt_body_update", id, before, after)
	return s.PromptVersionDetail(id)
}

// PublishPromptVersion 发布版本：target=active，同 slot 其它 active → retired（不删行、不改正文）。
func (s *Service) PublishPromptVersion(id, actor string) (*PromptVersionDetail, error) {
	cur, err := s.PromptVersionDetail(id)
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE prompt_versions SET status='retired' WHERE slot=? AND id<>? AND status='active'`, cur.Slot, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE prompt_versions SET status='active' WHERE id=?`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "prompt_version_publish", id,
		fmt.Sprintf(`{"status":%q}`, cur.Status), `{"status":"active"}`, s.nowStr()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// 发布成功后立即失效该 slot 的运行时 prompt 缓存：下一次 P1/P2/align/direction
	// 调用即读新 active body；旧 active 行仅 retired，不删正文。
	runtimecfg.InvalidatePrompt(cur.Slot)
	return s.PromptVersionDetail(id)
}

// BackfillPromptBodies 把已有版本行的空 body 用配置目录里的 prompt 文件补齐（只填空，不覆盖）。
// notes 列存的就是注册时的文件名（s51.json 等）。
func (s *Service) BackfillPromptBodies(dir string) (int, error) {
	if strings.TrimSpace(dir) == "" {
		return 0, nil
	}
	rows, err := s.DB.Query(`SELECT id,notes FROM prompt_versions WHERE COALESCE(body,'')=''`)
	if err != nil {
		return 0, err
	}
	type row struct{ id, notes string }
	var todo []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.notes) == nil && r.notes != "" {
			todo = append(todo, r)
		}
	}
	rows.Close()
	n := 0
	for _, r := range todo {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.Base(r.notes)))
		if err != nil || len(raw) == 0 {
			continue
		}
		if _, err := s.DB.Exec(`UPDATE prompt_versions SET body=? WHERE id=?`, string(raw), r.id); err == nil {
			n++
		}
	}
	if n > 0 {
		runtimecfg.InvalidateAllPrompts() // 回填后运行时立即能读到正文（只填空，不覆盖）
	}
	return n, nil
}

/* ---------- 内部 ---------- */

func (s *Service) adminAudit(actor, action, target, before, after string) {
	_, _ = s.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, action, target, before, after, s.nowStr())
}

// auditJSON 审计载荷始终是合法 JSON（note 单独一个字段，不拼进 JSON 文本）。
func auditJSON(v any, note string) string {
	payload := map[string]any{"value": v}
	if strings.TrimSpace(note) != "" {
		payload["note"] = strings.TrimSpace(note)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// valueKind 值类型（用于 admin 列表与写值类型校验）。
func valueKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case float64, float32, int, int64, json.Number:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "unknown"
}

// validateConfigValue 类型稳定：已有 number/bool/string/array/object 的 key 不允许换类型，
// 价格类 key 必须是正数。防止把 pricing.brag_monthly 写成字符串导致计费/付费墙读到 0。
func validateConfigValue(key string, oldVal, newVal any) error {
	ot, nt := valueKind(oldVal), valueKind(newVal)
	if ot != "null" && nt != ot {
		return Err("BAD_REQUEST", fmt.Sprintf("%s 类型必须保持 %s（收到 %s）", key, ot, nt))
	}
	if ot == "number" || strings.HasPrefix(key, "pricing.") {
		f, ok := toFloat(newVal)
		if !ok {
			return Err("BAD_REQUEST", key+" 需要数值")
		}
		if strings.HasPrefix(key, "pricing.") && f <= 0 {
			return Err("BAD_REQUEST", key+" 价格必须大于 0")
		}
	}
	// r11：按键目录校验类型/范围（min/max），未登记键拒绝改值——避免后台“看起来能改”但运行时没人读。
	if err := configcatalog.CheckValue(key, newVal); err != nil {
		return Err("BAD_REQUEST", err.Error())
	}
	return nil
}

/* ---------- Prompt 槽位总览（r10 统一运行时） ---------- */

// PromptSlotSummary 一个槽位的运行时概览：哪个版本 active、正文大小、运行时读 DB 还是文件。
type PromptSlotSummary struct {
	Slot          string `json:"slot"`
	ActiveID      string `json:"active_id,omitempty"`
	ActiveVersion int    `json:"active_version"`
	ActiveStatus  string `json:"active_status"`
	Versions      int    `json:"versions"`
	BodyBytes     int    `json:"body_bytes"`
	Notes         string `json:"notes"`
	RuntimeSource string `json:"runtime_source"` // db | file | embed | missing
}

// PromptSlotSummaries 全部槽位（含启动时新注册的 P1/P2/ALIGN/DIRECTION）的运行时概览。
// 只读；按 slot 排序，便于后台/自检看到“所有 LLM 槽位都有配置入口”。
func (s *Service) PromptSlotSummaries() ([]PromptSlotSummary, error) {
	rows, err := s.DB.Query(`SELECT slot, COUNT(1) FROM prompt_versions GROUP BY slot ORDER BY slot`)
	if err != nil {
		return nil, err
	}
	type agg struct {
		slot string
		vers int
	}
	list := []agg{}
	for rows.Next() {
		var a agg
		if err := rows.Scan(&a.slot, &a.vers); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, a)
	}
	rows.Close()
	out := make([]PromptSlotSummary, 0, len(list))
	for _, a := range list {
		var id, notes, body string
		var version int
		sum := PromptSlotSummary{Slot: a.slot, Versions: a.vers}
		err := s.DB.QueryRow(`SELECT id,version,notes,COALESCE(body,'') FROM prompt_versions
			WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, a.slot).
			Scan(&id, &version, &notes, &body)
		if err == sql.ErrNoRows {
			// 没有 active 版本：运行时实际回退文件（若该 slot 有配置文件）或 embed；这里给出
			// 最高版本的状态便于排查（例如被全部 retire）。
			_ = s.DB.QueryRow(`SELECT id,version,status,notes,COALESCE(body,'') FROM prompt_versions
				WHERE slot=? ORDER BY version DESC LIMIT 1`, a.slot).Scan(&id, &version, &sum.ActiveStatus, &notes, &body)
			sum.ActiveID, sum.ActiveVersion, sum.Notes, sum.BodyBytes = id, version, notes, len(body)
			switch {
			case strings.HasPrefix(notes, "embed:"):
				sum.RuntimeSource = "embed"
			case strings.Contains(notes, ".json"):
				sum.RuntimeSource = "file"
			default:
				sum.RuntimeSource = "missing"
			}
			out = append(out, sum)
			continue
		}
		if err != nil {
			return nil, err
		}
		sum.ActiveID, sum.ActiveVersion, sum.ActiveStatus = id, version, "active"
		sum.Notes, sum.BodyBytes = notes, len(body)
		switch {
		case body != "":
			sum.RuntimeSource = "db" // 启动注册/后台发布后运行时读 DB
		case strings.HasPrefix(notes, "embed:"):
			sum.RuntimeSource = "embed"
		default:
			sum.RuntimeSource = "file"
		}
		out = append(out, sum)
	}
	return out, nil
}
