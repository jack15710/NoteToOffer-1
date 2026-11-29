// Package cfgver 配置版本中心（v3.5.1）。
//
// 需求原话口径：配置模块特别重要的作用是成本核算——我选定了方案以后在下面形成一条
// 配置的记录，我随时可以直接使用这个配置设置的历史版本，并且使用这个版本面试以及
// 简历挖掘的每场成本是多少要算出来，让我随时切换并对成本核算。
//
// 落地：
//   - 每次保存 server.json 自动存档一条版本（auto=1）；也可把当前配置具名快照成"方案"；
//   - Activate(id) 一键启用历史版本：原子写回 server.json → 热重载 → 严校验 → 失败回滚；
//   - Stamp() 返回当前生效版本 id——llm/asr/tts 每条调用记账都带 config_version，
//     运营端按版本 × 业务聚合出"每场成本"（实测口径）；
//   - 自动存档滚动裁剪（默认留 100 条），具名方案永不自动删除。
package cfgver

import (
        "database/sql"
        "fmt"
        "os"
        "path/filepath"
        "sync"
        "time"

        "pivotpath/server/internal/config"
)

// Service 配置版本中心
type Service struct {
        DB  *sql.DB
        Cfg *config.Manager

        mu       sync.Mutex
        activeID int64
}

// New 构造（首启建基线版本——归因从第一行账本就有锚点）
func New(db *sql.DB, cfg *config.Manager) *Service {
        s := &Service{DB: db, Cfg: cfg}
        var id int64
        _ = db.QueryRow(`SELECT COALESCE(MAX(id),0) FROM config_versions WHERE active=1`).Scan(&id)
        s.activeID = id
        if id == 0 {
                if n := len(cfg.ServerRaw()); n > 0 {
                        _, _, _ = s.Snapshot("基线（首启自动）", "系统初始化时当前生效配置", true)
                }
        }
        return s
}

// Stamp 当前生效版本 id（llm/asr/tts 记账注入用；0=版本化未启用）
func (s *Service) Stamp() int64 {
        s.mu.Lock()
        defer s.mu.Unlock()
        return s.activeID
}

// Snapshot 把当前生效配置存成一条版本并激活（label 空=自动存档）
func (s *Service) Snapshot(label, note string, auto bool) (int64, string, error) {
        raw := s.Cfg.ServerRaw()
        now := time.Now().UTC().Format(time.RFC3339)
        a := 0
        if auto {
                a = 1
        }
        res, err := s.DB.Exec(`INSERT INTO config_versions(label,note,config_json,auto,active,created_at,activated_at)
                VALUES(?,?,?,?,1,?,?)`, label, note, string(raw), a, now, now)
        if err != nil {
                return 0, "", err
        }
        id, _ := res.LastInsertId()
        _, _ = s.DB.Exec(`UPDATE config_versions SET active=0 WHERE id != ?`, id)
        s.mu.Lock()
        s.activeID = id
        s.mu.Unlock()
        s.pruneAutos()
        return id, string(raw), nil
}

// Version 历史版本记录
type Version struct {
        ID          int64  `json:"id"`
        Label       string `json:"label"`
        Note        string `json:"note"`
        Auto        bool   `json:"auto"`
        Active      bool   `json:"active"`
        CreatedAt   string `json:"created_at"`
        ActivatedAt string `json:"activated_at"`
}

// List 版本列表（新的在前；limit 缺省 50）
func (s *Service) List(limit int) []Version {
        if limit <= 0 || limit > 500 {
                limit = 50
        }
        rows, err := s.DB.Query(`SELECT id,label,note,auto,active,created_at,COALESCE(activated_at,'')
                FROM config_versions ORDER BY id DESC LIMIT ?`, limit)
        if err != nil {
                return nil
        }
        defer rows.Close()
        out := []Version{}
        for rows.Next() {
                var v Version
                var auto, active int
                if err := rows.Scan(&v.ID, &v.Label, &v.Note, &auto, &active, &v.CreatedAt, &v.ActivatedAt); err != nil {
                        continue
                }
                v.Auto, v.Active = auto == 1, active == 1
                out = append(out, v)
        }
        return out
}

// ConfigJSON 取某版本快照原文（测算器按版本算每场成本用）
func (s *Service) ConfigJSON(id int64) (string, bool) {
        var raw string
        err := s.DB.QueryRow(`SELECT config_json FROM config_versions WHERE id=?`, id).Scan(&raw)
        if err != nil || raw == "" {
                return "", false
        }
        return raw, true
}

// Activate 一键启用历史版本：原子写回 server.json → 热重载 → 严校验 → 失败回滚。
// 返回激活后的配置原文；失败时原配置保持不变（返回 error）。
func (s *Service) Activate(id int64) (string, error) {
        var raw string
        err := s.DB.QueryRow(`SELECT config_json FROM config_versions WHERE id=?`, id).Scan(&raw)
        if err != nil {
                return "", fmt.Errorf("版本 %d 不存在", id)
        }
        full := filepath.Join(s.Cfg.Dir(), "server.json")
        before, _ := os.ReadFile(full)
        tmp := full + ".tmp"
        if err := os.WriteFile(tmp, append([]byte(raw), '\n'), 0o644); err != nil {
                return "", fmt.Errorf("写入失败: %w", err)
        }
        if err := os.Rename(tmp, full); err != nil {
                _ = os.Remove(tmp)
                return "", fmt.Errorf("替换失败: %w", err)
        }
        s.Cfg.ForceReload()
        if loadErr := s.Cfg.LastLoadError(); loadErr != nil {
                // 快照本身坏（理论不可能——保存时已过严校验）：回滚现场
                _ = os.WriteFile(full, before, 0o644)
                s.Cfg.ForceReload()
                return "", fmt.Errorf("版本 %d 重载校验失败，已回滚: %w", id, loadErr)
        }
        now := time.Now().UTC().Format(time.RFC3339)
        _, _ = s.DB.Exec(`UPDATE config_versions SET active=0 WHERE active=1`)
        _, _ = s.DB.Exec(`UPDATE config_versions SET active=1, activated_at=? WHERE id=?`, now, id)
        s.mu.Lock()
        s.activeID = id
        s.mu.Unlock()
        return raw, nil
}

// Delete v3.9：删除一条配置记录（用户需求：配置记录应该可以删除）。
// 纪律：启用中的版本不可删（先切到别的版本）；不存在/不可删返回 error。
func (s *Service) Delete(id int64) error {
        var active int
        err := s.DB.QueryRow(`SELECT active FROM config_versions WHERE id=?`, id).Scan(&active)
        if err != nil {
                return fmt.Errorf("版本 %d 不存在", id)
        }
        if active == 1 {
                return fmt.Errorf("版本 %d 正在启用中——先启用其他版本再删除", id)
        }
        res, err := s.DB.Exec(`DELETE FROM config_versions WHERE id=?`, id)
        if err != nil {
                return err
        }
        if n, _ := res.RowsAffected(); n == 0 {
                return fmt.Errorf("版本 %d 删除失败", id)
        }
        return nil
}

// pruneAutos 自动存档滚动裁剪：只留最近 keepAuto 条（默认 100）；具名方案与当前激活版本不动
func (s *Service) pruneAutos() {
        const keepAuto = 100
        rows, err := s.DB.Query(`SELECT id FROM config_versions WHERE auto=1 AND active=0 ORDER BY id DESC LIMIT -1 OFFSET ?`, keepAuto)
        if err != nil {
                return
        }
        defer rows.Close()
        var ids []any
        for rows.Next() {
                var id int64
                if err := rows.Scan(&id); err == nil {
                        ids = append(ids, id)
                }
        }
        if len(ids) == 0 {
                return
        }
        // DELETE ... WHERE id IN (...)
        q := `DELETE FROM config_versions WHERE id IN (` + placeholders(len(ids)) + `)`
        if _, err := s.DB.Exec(q, ids...); err != nil {
                return // 裁剪失败不影响主流程（下次再裁）
        }
}

func placeholders(n int) string {
        s := ""
        for i := 0; i < n; i++ {
                if i > 0 {
                        s += ","
                }
                s += "?"
        }
        return s
}
