// Package qbank 题库（契约增量 F：题库沉淀与复用；519 题种子来自三个方向族）。
//
// 设计纪律（继承契约 F 节）：
//   - 题卡永不携带用户身份/简历内容/JD 原文（隐私红线 F4）
//   - 抽题策展函数零 LLM：layer 过滤 → 场景高权重维命中优先 → 方向匹配 → usage 升序 → 随机扰动
//   - approved 才可被 bank 抽用；usage_count/last_used_at 回填（触达率统计副产品）
//   - bank 复用 = 出题 LLM 调用归零（免费陪练场稳态；实战场 live 永远 llm 现场生成）
package qbank

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"
)

// Question 题卡（契约附录 E 字段子集；curation 状态机内化为 status 列）
type Question struct {
	ID             string   `json:"id"`
	Text           string   `json:"text"`
	Intent         string   `json:"intent"`
	TestPoints     []string `json:"test_points"`
	DimensionHints []string `json:"dimension_hints"`
	Difficulty     string   `json:"difficulty"`   // L1-L4
	DirectionID    string   `json:"direction_id"` // backend | data | pm | ...
	RoleFamily     string   `json:"role_family"`
	Status         string   `json:"status"` // approved | candidate | rejected
	UsageCount     int      `json:"usage_count"`
	LastUsedAt     string   `json:"last_used_at"`
}

// seedQ 种子文件条目（种子 schema：无 id/status，导入时补）
type seedQ struct {
	Text           string   `json:"text"`
	Intent         string   `json:"intent"`
	TestPoints     []string `json:"test_points"`
	DimensionHints []string `json:"dimension_hints"`
	Difficulty     string   `json:"difficulty"`
	DirectionID    string   `json:"direction_id"`
	RoleFamily     string   `json:"role_family"`
}

// Service 题库服务
type Service struct{ DB *sql.DB }

// New 构造
func New(db *sql.DB) *Service { return &Service{DB: db} }

// EnsureTable 幂等建表（迁移 v3 同步执行；此处兜底独立部署）
func (s *Service) EnsureTable() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS qbank_questions (
		id           TEXT PRIMARY KEY,
		text         TEXT NOT NULL,
		intent       TEXT NOT NULL DEFAULT '',
		test_points_json  TEXT NOT NULL DEFAULT '[]',
		dim_hints_json    TEXT NOT NULL DEFAULT '[]',
		difficulty   TEXT NOT NULL DEFAULT 'L2',
		direction_id TEXT NOT NULL DEFAULT '',
		role_family  TEXT NOT NULL DEFAULT '',
		status       TEXT NOT NULL DEFAULT 'approved',
		usage_count  INTEGER NOT NULL DEFAULT 0,
		last_used_at TEXT NOT NULL DEFAULT '',
		dedup_hash   TEXT NOT NULL DEFAULT '',
		created_at   TEXT NOT NULL
	)`)
	return err
}

// ImportSeeds 导入种子目录（幂等：dedup_hash 去重；只补 approved 缺口）
func (s *Service) ImportSeeds(dir string) (int, error) {
	entries, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return 0, err
	}
	// 种子文件内容 hash：内容不变且库已有题时直接返回，避免 Neon 上 65 次 SELECT/INSERT。
	h := sha256.New()
	for _, f := range entries {
		h.Write([]byte(filepath.Base(f)))
		if b, rerr := os.ReadFile(f); rerr == nil {
			h.Write(b)
		}
	}
	seedHash := hex.EncodeToString(h.Sum(nil))
	var stored string
	_ = s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "qbank.seed.hash").Scan(&stored)
	if stored == seedHash {
		return 0, nil
	}
	if len(entries) == 0 {
		return 0, nil
	}
	if stored == "" {
		// 先探已有表/数据；生产已导入时连 EnsureTable 的 DDL RTT 也省掉。
		var have int
		if err := s.DB.QueryRow(`SELECT COUNT(1) FROM qbank_questions`).Scan(&have); err == nil && have > 0 {
			_, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
				ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "qbank.seed.hash", seedHash)
			return 0, nil
		}
	}
	if err := s.EnsureTable(); err != nil {
		return 0, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	imported := 0
	for _, f := range entries {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var qs []seedQ
		if json.Unmarshal(b, &qs) != nil {
			continue
		}
		for _, q := range qs {
			h := hash(q.Text)
			var exists int
			_ = s.DB.QueryRow(`SELECT COUNT(*) FROM qbank_questions WHERE dedup_hash=?`, h).Scan(&exists)
			if exists > 0 {
				continue
			}
			id := fmt.Sprintf("qb_%s", h[:10])
			tp, _ := json.Marshal(q.TestPoints)
			dh, _ := json.Marshal(q.DimensionHints)
			if _, err := s.DB.Exec(`INSERT INTO qbank_questions(id,text,intent,test_points_json,dim_hints_json,difficulty,direction_id,role_family,status,dedup_hash,created_at)
				VALUES(?,?,?,?,?,?,?,?, 'approved', ?, ?)`,
				id, q.Text, q.Intent, string(tp), string(dh), q.Difficulty, q.DirectionID, q.RoleFamily, h, now); err == nil {
				imported++
			}
		}
	}
	_, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "qbank.seed.hash", seedHash)
	return imported, nil
}

// Pick 场景感知抽题（零 LLM）：
// 排序键 = 场景高权重维命中(desc) + 方向匹配(desc) + usage_count(asc) + 随机扰动。
// exclude 里的题面文本跳过（跨会话语义去重的粗粒度代理）。
// v4.5 D3-4：directionID/roleFamily 真正传进 SQL 过滤（替换全表扫描+内存加权——04 §4.4「现状全表扫描」）；
// 两者都空 = 全量（向后兼容：旧客户端方向自由文本经 directionToBank 归一后传入）。
func (s *Service) Pick(directionID, roleFamily, sceneWeights string, n int, exclude []string) []Question {
	where := `SELECT id, text, intent, test_points_json, dim_hints_json, difficulty, direction_id, role_family, usage_count FROM qbank_questions WHERE status='approved'`
	args := []any{}
	if directionID != "" && roleFamily != "" {
		where += ` AND (direction_id=? OR role_family=?)`
		args = append(args, directionID, roleFamily)
	} else if directionID != "" {
		where += ` AND direction_id=?`
		args = append(args, directionID)
	} else if roleFamily != "" {
		where += ` AND role_family=?`
		args = append(args, roleFamily)
	}
	rows, err := s.DB.Query(where, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	skip := map[string]bool{}
	for _, e := range exclude {
		skip[e] = true
	}
	weights := map[string]bool{}
	for _, w := range splitCSV(sceneWeights) {
		weights[w] = true
	}
	var all []Question
	for rows.Next() {
		var q Question
		var tp, dh string
		_ = rows.Scan(&q.ID, &q.Text, &q.Intent, &tp, &dh, &q.Difficulty, &q.DirectionID, &q.RoleFamily, &q.UsageCount)
		_ = json.Unmarshal([]byte(tp), &q.TestPoints)
		_ = json.Unmarshal([]byte(dh), &q.DimensionHints)
		if skip[q.Text] {
			continue
		}
		all = append(all, q)
	}
	rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	score := func(q Question) (int, int, int) {
		hit := 0
		for _, d := range q.DimensionHints {
			if weights[d] {
				hit++
			}
		}
		dirMatch := 0
		if directionID != "" && q.DirectionID == directionID {
			dirMatch = 1
		}
		return hit, dirMatch, q.UsageCount
	}
	// 插入排序（题量千级足够）：命中 > 方向 > 低使用（随机扰动已打乱同分序）
	for i := 1; i < len(all); i++ {
		for j := i; j > 0; j-- {
			hi, di, ui := score(all[j-1])
			hj, dj, uj := score(all[j])
			if hj > hi || (hj == hi && dj > di) || (hj == hi && dj == di && uj < ui) {
				break
			}
			all[j-1], all[j] = all[j], all[j-1]
		}
	}
	if n > len(all) {
		n = len(all)
	}
	return all[:n]
}

// MarkUsed 回填使用计数（触达率统计）
func (s *Service) MarkUsed(ids []string) {
	now := time.Now().UTC().Format(time.RFC3339)
	for _, id := range ids {
		_, _ = s.DB.Exec(`UPDATE qbank_questions SET usage_count=usage_count+1, last_used_at=? WHERE id=?`, now, id)
	}
}

// Stats 题库厚度（管理台观察：各方向 approved 数）
func (s *Service) Stats() map[string]int {
	rows, err := s.DB.Query(`SELECT direction_id, COUNT(*) FROM qbank_questions WHERE status='approved' GROUP BY direction_id`)
	if err != nil {
		return map[string]int{}
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var d string
		var n int
		_ = rows.Scan(&d, &n)
		out[d] = n
	}
	return out
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func splitCSV(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' || r == ' ' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
