// prompts.go — Prompt 版本注册表（Sprint 0：S51 v5 / S53 v7 / S57 v4 / S58 v1 / s59 v1 /
// s34v2 v5 / S14 v5 / S23 / S38 v4 + Growth G1/G2；双目录必须同步）。
package admin2

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// PromptVersion 注册行。
type PromptVersion struct {
	ID         string `json:"id"`
	Slot       string `json:"slot"`
	Version    int    `json:"version"`
	Status     string `json:"status"`
	Checksum   string `json:"checksum"`
	Notes      string `json:"notes"`
	PromotedBy string `json:"promoted_by"`
	CreatedAt  string `json:"created_at"`
}

// promptFile 只解出注册需要的字段。
type promptFile struct {
	SlotID  string `json:"slot_id"`
	Version int    `json:"version"`
	Status  string `json:"status"`
}

// SeedPromptVersions 扫描 prompt 目录 → 注册缺失版本（幂等）。
//
// r10 纪律：**已有行一律不动**（不覆盖 status/checksum/正文）。原因是 prompt_versions 已成为
// 运行时唯一来源：后台发布新版本后旧 active 会被 retire，若启动时再按文件里的 "status":"active"
// 把旧行写回 active，就等于“重启复活旧版本”。文件只做首次注册的种子；后续变更请走后台发布
// （PUT .../prompt-versions/{id} 或 POST .../prompt-versions）。
func (s *Service) SeedPromptVersions(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	now := s.nowStr()
	// 批量一次 INSERT：65 个 prompt 文件逐条 Exec 在 Neon 上约 65 个 RTT。
	// ON CONFLICT(slot,version) DO NOTHING 保持幂等；参数上限 8×65 远低于 PG 限制。
	args := make([]any, 0, len(entries)*8)
	placeholders := make([]string, 0, len(entries))
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || e.Name() == "l1.json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var pf promptFile
		if json.Unmarshal(raw, &pf) != nil || pf.SlotID == "" {
			continue
		}
		sum := sha256.Sum256(raw)
		checksum := hex.EncodeToString(sum[:])[:16]
		status := pf.Status
		if status == "" {
			status = "active"
		}
		id := "pv_" + strings.ToLower(pf.SlotID) + "_v" + strconv.Itoa(pf.Version)
		placeholders = append(placeholders, "(?,?,?,?,?,?,?,?)")
		args = append(args, id, pf.SlotID, pf.Version, status, checksum, e.Name(), "sprint0", now)
		n++
	}
	if n == 0 {
		return 0, nil
	}
	q := `INSERT INTO prompt_versions (id,slot,version,status,checksum,notes,promoted_by,created_at) VALUES ` +
		strings.Join(placeholders, ",") + ` ON CONFLICT(slot,version) DO NOTHING`
	if _, err := s.DB.Exec(q, args...); err != nil {
		return 0, err
	}
	return n, nil
}

// PromptVersions 列表。
func (s *Service) PromptVersions() ([]PromptVersion, error) {
	rows, err := s.DB.Query(`SELECT id,slot,version,status,checksum,notes,promoted_by,created_at
		FROM prompt_versions ORDER BY slot, version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PromptVersion{}
	for rows.Next() {
		var p PromptVersion
		if err := rows.Scan(&p.ID, &p.Slot, &p.Version, &p.Status, &p.Checksum, &p.Notes, &p.PromotedBy, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// VerifyPromptSync 双目录一致性（改一处必须同步两处，否则真机不生效）。
func VerifyPromptSync(dirA, dirB string) ([]string, error) {
	read := func(dir string) (map[string]string, error) {
		out := map[string]string{}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(b)
			out[e.Name()] = hex.EncodeToString(sum[:])
		}
		return out, nil
	}
	a, err := read(dirA)
	if err != nil {
		return nil, err
	}
	b, err := read(dirB)
	if err != nil {
		return nil, err
	}
	var diffs []string
	names := map[string]bool{}
	for k := range a {
		names[k] = true
	}
	for k := range b {
		names[k] = true
	}
	sorted := make([]string, 0, len(names))
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		if a[k] != b[k] {
			diffs = append(diffs, k)
		}
	}
	return diffs, nil
}
