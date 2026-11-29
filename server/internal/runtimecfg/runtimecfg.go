// Package runtimecfg 把后台配置中心里“已发布”的内容接到运行时读取路径：
//
//   - prompt_versions.body（status=active，同 slot 取最高 version）
//   - p2_input_map_versions.blocks_json（status=published/active，取最高 version）
//
// 纪律：
//   - 进程内缓存，**不在每次模型调用时扫表**；后台发布后调用 InvalidatePrompt /
//     InvalidateP2Map 立即失效，下一次调用读到新版本（旧 active/旧 published 行保留）。
//   - prompt body 为空、无 active 行、查询失败 → 调用方回退 go:embed（ActivePromptBody 返回 ok=false）。
//   - P2 map 缺失/为空/非法（JSON 坏、空数组、key 未知/重复、全部 disabled）→ 返回 error/nil，
//     调用方回退代码内默认 10-block；非法内容不会被“部分应用”。
//   - 只读：本包不写任何表；schema 不变（仍 54）。
//
// 多实例部署时各进程各自持有缓存；后台发布只失效当前进程，其它实例需重启或后续加
// 广播失效（本版单实例运维，不引入新表/迁移）。
package runtimecfg

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
)

/* ---------- prompt_versions.body ---------- */

type promptEntry struct {
	ID   string
	Body string
}

var promptCache sync.Map // slot -> promptEntry（只缓存成功解析到的 active 行）

// ActivePromptBody 读取 slot 当前 active 版本的非空 body。
// 返回 (body, versionID, true)；无行/body 为空/查询失败时返回 ("", "", false)。
// 结果进程内缓存，admin 发布后由 InvalidatePrompt(slot) 失效。
func ActivePromptBody(db *sql.DB, slot string) (body, versionID string, ok bool) {
	slot = strings.TrimSpace(slot)
	if db == nil || slot == "" {
		return "", "", false
	}
	if v, hit := promptCache.Load(slot); hit {
		e := v.(promptEntry)
		return e.Body, e.ID, true
	}
	var id, raw string
	err := db.QueryRow(`SELECT id, COALESCE(body,'') FROM prompt_versions
		WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&id, &raw)
	if err == sql.ErrNoRows {
		return "", "", false // 不缓存“没有行”：R7 之前注册表没有 P1/P2 槽位，不能永久记住缺失
	}
	if err != nil {
		log.Printf("[runtimecfg] prompt_versions 查询失败 slot=%s: %v（回退 go:embed）", slot, err)
		return "", "", false // 查询失败不缓存，下一次重试
	}
	if strings.TrimSpace(raw) == "" {
		return "", "", false // 空 body 不缓存：后台补正文/发布后无需重启
	}
	promptCache.Store(slot, promptEntry{ID: id, Body: raw})
	return raw, id, true
}

// InvalidatePrompt 让某 slot 的 prompt 缓存失效（admin 发布后调用）。
func InvalidatePrompt(slot string) {
	slot = strings.TrimSpace(slot)
	if slot == "" {
		return
	}
	promptCache.Delete(slot)
}

// InvalidateAllPrompts 清空全部 prompt 缓存（启动种子/回填后或测试用）。
func InvalidateAllPrompts() {
	promptCache.Range(func(k, _ any) bool {
		promptCache.Delete(k)
		return true
	})
}

/* ---------- p2_input_map_versions ---------- */

// P2Block 一个 P2 输入块（已归一化：key 大写、enabled 默认 true）。
type P2Block struct {
	Key      string `json:"key"`
	Source   string `json:"source"`
	Enabled  bool   `json:"enabled"`
	Required bool   `json:"required,omitempty"`
}

// P2Map 当前发布的 P2 Input Map。
type P2Map struct {
	ID      string    `json:"id"`
	Version int       `json:"version"`
	Blocks  []P2Block `json:"blocks"`
}

// CanonicalP2Keys P2 运行时支持的 10 个 block key（与 P2Input struct 字段一一对应）。
var CanonicalP2Keys = []string{
	"RESUME_UNITS", "PROFILE", "TARGET", "APPROVED_OPERATIONS", "CANDIDATE_ANSWERS",
	"DO_NOT_CHANGE", "TERMS_NOT_TO_CLAIM", "KEYWORD_GUIDANCE", "STRUCTURE_GUIDANCE", "EMPHASIS_HINTS",
}

var canonicalP2Key = func() map[string]bool {
	m := make(map[string]bool, len(CanonicalP2Keys))
	for _, k := range CanonicalP2Keys {
		m[k] = true
	}
	return m
}()

var (
	p2MapMu     sync.Mutex
	p2MapLoaded bool
	p2MapValue  *P2Map
	p2MapErr    error
)

// PublishedP2Map 读取当前 published/active 的 P2 Input Map（最高 version）。
// 返回 (nil, nil) 表示没有可用版本（调用方回退代码内默认 10-block）。
// 返回非 nil error 表示版本存在但非法（调用方回退默认 10-block 并记录日志）。
// 结果进程内缓存，admin 发布后由 InvalidateP2Map() 失效。
func PublishedP2Map(db *sql.DB) (*P2Map, error) {
	if db == nil {
		return nil, nil
	}
	p2MapMu.Lock()
	defer p2MapMu.Unlock()
	if p2MapLoaded {
		return p2MapValue, p2MapErr
	}
	var id, blocksJSON string
	var version int
	err := db.QueryRow(`SELECT id, version, blocks_json FROM p2_input_map_versions
		WHERE status IN ('published','active') ORDER BY version DESC LIMIT 1`).Scan(&id, &version, &blocksJSON)
	if err == sql.ErrNoRows {
		p2MapValue, p2MapErr, p2MapLoaded = nil, nil, true
		return nil, nil
	}
	if err != nil {
		log.Printf("[runtimecfg] p2_input_map_versions 查询失败: %v（回退代码内默认 10-block）", err)
		return nil, nil // 查询失败不缓存，下一次重试
	}
	m, perr := ParseP2Map(id, version, blocksJSON)
	if perr != nil {
		log.Printf("[runtimecfg] P2 Input Map %s(v%d) 非法: %v（回退代码内默认 10-block）", id, version, perr)
		p2MapValue, p2MapErr, p2MapLoaded = nil, perr, true
		return nil, perr
	}
	p2MapValue, p2MapErr, p2MapLoaded = m, nil, true
	return m, nil
}

// InvalidateP2Map 让 P2 Input Map 缓存失效（admin 发布后调用）。
func InvalidateP2Map() {
	p2MapMu.Lock()
	defer p2MapMu.Unlock()
	p2MapLoaded, p2MapValue, p2MapErr = false, nil, nil
}

// InvalidateAll 同时失效 prompt 与 P2 map 缓存。
func InvalidateAll() {
	InvalidateAllPrompts()
	InvalidateP2Map()
}

// Resolver 返回可直接注入 llm.Manager.SetPromptResolver 的解析器：
// 读 prompt_versions 当前 active 的非空 body（进程内缓存，admin 发布后失效）。
// DB 为 nil 或查询失败时返回 ok=false，由 llm 层回退 config/prompts 文件。
func Resolver(db *sql.DB) func(slot string) (body, versionID string, ok bool) {
	return func(slot string) (string, string, bool) {
		return ActivePromptBody(db, slot)
	}
}

// ParseP2Map 解析并严格校验 blocks_json。非法时返回 error，绝不返回“部分可用”的 map。
//
// 合法块：{"key":"RESUME_UNITS","source":"resume_units","enabled":true,"required":true}
//   - key 必填，必须是 10 个 canonical key 之一（大小写不敏感）；重复 key 非法；
//   - enabled 缺省为 true；也接受 disabled（true 表示禁用）；两者同时出现以 enabled 为准；
//   - source 可省略；省略时用 canonical key 对应的数据源；未知 source 在运行时按 key 回退；
//   - 至少一个 enabled=true 的块，否则整张 map 非法（回退默认 10-block）。
func ParseP2Map(id string, version int, blocksJSON string) (*P2Map, error) {
	var raw []any
	if err := json.Unmarshal([]byte(blocksJSON), &raw); err != nil {
		return nil, fmt.Errorf("blocks_json 不是合法 JSON 数组: %w", err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("blocks 为空")
	}
	if len(raw) > 50 {
		return nil, fmt.Errorf("blocks 数量 %d 超过上限 50", len(raw))
	}
	seen := map[string]bool{}
	blocks := make([]P2Block, 0, len(raw))
	enabledCount := 0
	for i, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("blocks[%d] 不是对象", i)
		}
		key, _ := m["key"].(string)
		key = strings.ToUpper(strings.TrimSpace(key))
		if key == "" {
			return nil, fmt.Errorf("blocks[%d] 缺少 key", i)
		}
		if !canonicalP2Key[key] {
			return nil, fmt.Errorf("blocks[%d] key 未知: %s", i, key)
		}
		if seen[key] {
			return nil, fmt.Errorf("blocks[%d] key 重复: %s", i, key)
		}
		seen[key] = true

		b := P2Block{Key: key, Enabled: true}
		if sv, exists := m["source"]; exists && sv != nil {
			s, ok := sv.(string)
			if !ok {
				return nil, fmt.Errorf("blocks[%d].source 必须是字符串", i)
			}
			b.Source = NormalizeP2Source(s)
		}
		if ev, exists := m["enabled"]; exists && ev != nil {
			bv, ok := ev.(bool)
			if !ok {
				return nil, fmt.Errorf("blocks[%d].enabled 必须是布尔", i)
			}
			b.Enabled = bv
		} else if dv, exists := m["disabled"]; exists && dv != nil {
			bv, ok := dv.(bool)
			if !ok {
				return nil, fmt.Errorf("blocks[%d].disabled 必须是布尔", i)
			}
			b.Enabled = !bv
		}
		if rv, exists := m["required"]; exists && rv != nil {
			bv, ok := rv.(bool)
			if !ok {
				return nil, fmt.Errorf("blocks[%d].required 必须是布尔", i)
			}
			b.Required = bv
		}
		if b.Enabled {
			enabledCount++
		}
		blocks = append(blocks, b)
	}
	if enabledCount == 0 {
		return nil, fmt.Errorf("blocks 全部 disabled（至少保留一个）")
	}
	return &P2Map{ID: id, Version: version, Blocks: blocks}, nil
}

// P2CanonicalSource 返回 canonical key 对应的数据源名。
func P2CanonicalSource(key string) string {
	return strings.ToLower(strings.TrimSpace(key))
}

// NormalizeP2Source 归一化 source：小写、空格/连字符转下划线。
func NormalizeP2Source(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	for strings.Contains(s, "__") {
		s = strings.ReplaceAll(s, "__", "_")
	}
	return strings.Trim(s, "_")
}
