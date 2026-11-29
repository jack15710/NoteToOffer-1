// directions.go — v4.5 方向实体（MASTER-42 04 §4.2/§6.3/§6.7 + 02 PRD 3.3「生」拍）。
//
// 新建方向流（「母简历直接物化，不重新深挖」——02 §3.3 生拍）：
//   directions 建行 → career_facts 账号级聚合（含既有深挖原文兜底）→ resume_jobs(ondemand) 出稿
//   （S27 生成：facts=聚合文本 + direction=方向名）→ resume_history 落库（source='ondemand',
//   direction_id 标记）→ 回填 latest_history_id。
// 配额：首个方向免费；新方向 = L1 配额（free 出墙 directionQuota——01 §4.3）。
// SSOT（04 §6.3）：方向卡聚合数唯一读取口 GET /api/directions——禁止从 latestDig.directions 拼装。
package directions

import (
        "context"
        "database/sql"
        "encoding/json"
        "fmt"
        "log"
        "strings"
        "time"

        "pivotpath/server/internal/llm"
        "pivotpath/server/internal/store"
)

type Service struct {
        DB  *sql.DB
        St  *store.Store
        LLM *llm.Manager
}

func New(db *sql.DB, st *store.Store, lm *llm.Manager) *Service {
        return &Service{DB: db, St: st, LLM: lm}
}

func derr(code, msg string) error { return &DErr{code, msg} }

// DErr 域错误（httpapi 层映射错误码）。
type DErr struct{ Code, Msg string }

func (e *DErr) Error() string { return e.Code + ": " + e.Msg }

/* ---------- 新建方向（POST /api/directions） ---------- */

// Create 新建方向 + 触发第一版生成（同步返回方向行 + job_id；生成异步，客户端轮询版本列表）。
// tier：free 且已有 ≥1 个方向 → directionQuota 墙（01 §4.3 三选项墙位在客户端呈现）。
func (s *Service) Create(accountID, tier, title, roleFamily, jdText string) (map[string]any, error) {
        title = strings.TrimSpace(title)
        if title == "" {
                return nil, derr("BAD_REQUEST", "方向名不能为空")
        }
        if roleFamily == "" {
                roleFamily = "product-manager"
        }
        if n, _ := s.St.CountDirections(accountID); n > 0 && tier == "free" {
                return nil, derr("DIRECTION_QUOTA", "第一个方向免费；新建更多方向属于通行证权益")
        }
        d, err := s.St.InsertDirection(accountID, title, roleFamily, "user", "")
        if err != nil {
                return nil, derr("INTERNAL", err.Error())
        }
        jobID, err := s.GenerateVersion(accountID, d.ID, title, jdText)
        if err != nil {
                return nil, err
        }
        return map[string]any{"direction": d, "job_id": jobID, "state": "running"}, nil
}

// PromoteFromCard 推荐转正（direction_cards → directions，origin=dig_card——03 P-24）。
func (s *Service) PromoteFromCard(accountID, tier, cardID, title, roleFamily string) (map[string]any, error) {
        if n, _ := s.St.CountDirections(accountID); n > 0 && tier == "free" {
                return nil, derr("DIRECTION_QUOTA", "第一个方向免费；保存更多方向属于通行证权益")
        }
        d, err := s.St.InsertDirection(accountID, title, roleFamily, "dig_card", cardID)
        if err != nil {
                return nil, derr("INTERNAL", err.Error())
        }
        jobID, err := s.GenerateVersion(accountID, d.ID, title, "")
        if err != nil {
                return nil, err
        }
        return map[string]any{"direction": d, "job_id": jobID, "state": "running"}, nil
}

/* ---------- 第一版生成（「生」拍：账号级聚合 → S27 → resume_history → 回填） ---------- */

// GenerateVersion 触发某方向的新版本生成（新建方向第一版 / 版本详情「新建版本」复用同链路）。
func (s *Service) GenerateVersion(accountID, directionID, directionTitle, jdText string) (string, error) {
        now := time.Now().UTC().Format(time.RFC3339)
        jobID := "rj_" + fmt.Sprintf("%x", time.Now().UnixNano())[:16]
        if _, err := s.DB.Exec(`INSERT INTO resume_jobs(id,account_id,dig_id,snapshot_id,kind,direction,jd_text,state,created_at,updated_at)
                VALUES(?,?,?,?, 'ondemand', ?, ?, 'running', ?, ?)`,
                jobID, accountID, "", "", directionTitle, jdText, now, now); err != nil {
                return "", derr("INTERNAL", err.Error())
        }
        go s.runGenerate(accountID, directionID, directionTitle, jdText, jobID)
        return jobID, nil
}

// s27Resume v4.5 新方向版生成产物（S27 输出的最小消费集）。
type s27Resume struct {
        Resume1 struct {
                FullText  string `json:"full_text"`
                ChangeLog []struct {
                        Where string `json:"where"`
                        After string `json:"after"`
                } `json:"change_log"`
        } `json:"resume_1"`
}

// runGenerate 生成执行：账号级聚合 facts → S27 → resume_history 落库（direction_id + source=ondemand）
// → 回填 latest_history_id → job done。失败 job failed（客户端重试 = 再触发生成，幂等安全）。
func (s *Service) runGenerate(accountID, directionID, directionTitle, jdText, jobID string) {
        ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "directions", ID: jobID})
        fail := func(msg string) {
                _, _ = s.DB.Exec(`UPDATE resume_jobs SET state='failed', error=?, updated_at=? WHERE id=?`,
                        msg, time.Now().UTC().Format(time.RFC3339), jobID)
        }
        facts := s.buildAccountFacts(accountID)
        if strings.TrimSpace(facts) == "" {
                fail("还没有可用的经历沉淀——先记几笔随记，或完成一场圆桌评审")
                return
        }
        vars := map[string]string{"facts": facts, "benchmark": "", "direction": directionTitle}
        if jdText != "" {
                vars["jd_text"] = jdText
        }
        var out s27Resume
        if err := s.LLM.CompleteJSON(ctx, accountID, "S27", vars, &out); err != nil {
                fail("S27 生成失败：" + err.Error())
                return
        }
        full := out.Resume1.FullText
        if strings.TrimSpace(full) == "" {
                fail("生成结果为空")
                return
        }
        // resume_history 落库（source='ondemand'——新值只加不改；direction_id 关联方向）
        id := "ver_" + fmt.Sprintf("%x", time.Now().UnixNano())[:16]
        now := time.Now().UTC().Format(time.RFC3339)
        dh := store.DedupHash(full)
        // v4.5 Wave B 遗留收口：版本行补写 scores/score_card 快照（客户端零改动点亮版本详情评分条）。
        // 口径：ondemand 版本 = 母简历直接物化（02 §3.3「生」拍），不重新深挖 → 快照沿用
        // 账号最近一次**已评估**版本（scores 非空行）的评分快照——禁止实时打分（04 §6.5），
        // 也绝不编造分数（纯随记新用户无评估基线 → 留空走客户端「还没有评分快照」降级卡）。
        var snapScores, snapCard string
        _ = s.DB.QueryRow(`SELECT scores, COALESCE(score_card,'') FROM resume_history
                WHERE account_id=? AND scores<>'' AND scores<>'null' ORDER BY created_at DESC, rowid DESC LIMIT 1`,
                accountID).Scan(&snapScores, &snapCard)
        var posTitle string
        _ = s.DB.QueryRow(`SELECT title FROM directions WHERE id=? AND account_id=?`, directionID, accountID).Scan(&posTitle)
        if _, err := s.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,scores,score_card,direction_id,position,created_at)
                VALUES(?,?,?,?, '', ?, ?, ?, ?, ?, ?, ?)`, id, accountID, "", "ondemand", full, dh, snapScores, snapCard, directionID, posTitle, now); err != nil {
                fail("版本落库失败：" + err.Error())
                return
        }
        if err := s.St.SetDirectionLatestHistory(accountID, directionID, id); err != nil {
                fail("latest_history_id 回填失败：" + err.Error())
                return
        }
        rj, _ := json.Marshal(map[string]any{"history_id": id})
        _, _ = s.DB.Exec(`UPDATE resume_jobs SET state='done', result_json=?, updated_at=? WHERE id=?`,
                string(rj), time.Now().UTC().Format(time.RFC3339), jobID)
        log.Printf("[directions] %s 第一版生成完成 → %s", directionTitle, id)
}

// buildAccountFacts 账号级聚合（04 §6.7 L0 聚合：career_facts 全量 active + 原文兜底）：
// facts 文本 = 既有版本原文（最全事实载体）+ career_facts 结构化条目（随记/确认增量）。
func (s *Service) buildAccountFacts(accountID string) string {
        var b strings.Builder
        // ① 既有深挖第一版原文（无 dig 的纯随记新用户为空——走 ②）
        var origText string
        _ = s.DB.QueryRow(`SELECT rh.full_text FROM resume_history rh
                WHERE rh.account_id=? AND rh.source='original' ORDER BY rh.created_at DESC LIMIT 1`, accountID).Scan(&origText)
        if origText != "" {
                fmt.Fprintf(&b, "## 简历原文\n%s\n\n", origText)
        }
        // ② career_facts 聚合（每 kind 前 8 条，confidence 降序）
        facts, err := s.St.AggregateFactsForSnapshot(accountID, 8)
        if err == nil && len(facts) > 0 {
                b.WriteString("## 已沉淀的经历条目（随记与确认记录）\n")
                for _, f := range facts {
                        var c struct {
                                Text string `json:"text"`
                        }
                        _ = json.Unmarshal([]byte(f.ContentJSON), &c)
                        fmt.Fprintf(&b, "- [%s|置信%.0f] %s\n", f.Kind, f.Confidence, c.Text)
                }
        }
        return b.String()
}

/* ---------- 聚合读取（SSOT 唯一口——04 §6.3） ---------- */

// ListItem GET /api/directions 聚合行（版本数/面试场次/投递预演计数 + latest_score 快照）。
type ListItem struct {
        ID              string  `json:"id"`
        Title           string  `json:"title"`
        RoleFamily      string  `json:"role_family"`
        LatestHistoryID string  `json:"latest_history_id"`
        LatestScore     float64 `json:"latest_score"`
        VersionCount    int     `json:"version_count"`
        InterviewCount  int     `json:"interview_count"`
        ApplyCount      int     `json:"apply_count"` // 用户面一律标「投递预演」（06 §2——防真实投递误读）
        CreatedAt       string  `json:"created_at"`
}

// List 方向列表聚合（禁止客户端拼装——04 §6.3 服务端聚合唯一口）。
func (s *Service) List(accountID string) ([]ListItem, error) {
        dirs, err := s.St.ListDirections(accountID)
        if err != nil {
                return nil, derr("INTERNAL", err.Error())
        }
        out := []ListItem{}
        for _, d := range dirs {
                it := ListItem{ID: d.ID, Title: d.Title, RoleFamily: d.RoleFamily,
                        LatestHistoryID: d.LatestHistoryID, CreatedAt: d.CreatedAt}
                if d.LatestHistoryID != "" {
                        // 版本分 = latest_history_id 的 resume_history.scores 快照（禁止读实时分——04 §6.5）
                        var scores string
                        _ = s.DB.QueryRow(`SELECT scores FROM resume_history WHERE id=?`, d.LatestHistoryID).Scan(&scores)
                        var sc struct {
                                Resume float64 `json:"resume"`
                        }
                        _ = json.Unmarshal([]byte(scores), &sc)
                        it.LatestScore = sc.Resume
                }
                _ = s.DB.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id=? AND direction_id=?`, accountID, d.ID).Scan(&it.VersionCount)
                _ = s.DB.QueryRow(`SELECT COUNT(*) FROM interview_sessions WHERE account_id=? AND direction_id=?`, accountID, d.ID).Scan(&it.InterviewCount)
                _ = s.DB.QueryRow(`SELECT COUNT(*) FROM screenings s WHERE s.account_id=? AND s.history_id IN (
                        SELECT id FROM resume_history WHERE account_id=? AND direction_id=?)`, accountID, accountID, d.ID).Scan(&it.ApplyCount)
                out = append(out, it)
        }
        return out, nil
}

// Detail GET /api/directions/{id}：版本时间线（分数快照 + 生成时间）+ 场次摘要。
func (s *Service) Detail(accountID, id string) (map[string]any, error) {
        d, err := s.St.GetDirection(accountID, id)
        if err != nil || d == nil {
                return nil, derr("NOT_FOUND", "方向不存在")
        }
        versions := []map[string]any{}
        rows, err := s.DB.Query(`SELECT id, source, scores, full_text, created_at FROM resume_history
                WHERE account_id=? AND direction_id=? ORDER BY created_at DESC LIMIT 50`, accountID, id)
        if err != nil {
                return nil, derr("INTERNAL", err.Error())
        }
        defer rows.Close()
        for rows.Next() {
                var vid, source, scores, full, created string
                _ = rows.Scan(&vid, &source, &scores, &full, &created)
                var sc struct {
                        Resume float64 `json:"resume"`
                        Ability float64 `json:"ability"`
                }
                _ = json.Unmarshal([]byte(scores), &sc)
                versions = append(versions, map[string]any{
                        "id": vid, "source": source, "score": sc.Resume, "ability": sc.Ability,
                        "chars": len([]rune(full)), "created_at": created,
                })
        }
        sessions := []map[string]any{}
        // 列名对齐 interview_sessions 真实 schema（persona_key/interviewer_id——无 role 列；score 由 turns AVG 派生。
        // Wave B 报障修：原查询用不存在的 role/score 列 → GET /api/directions/{id} 500。）
        rows2, err := s.DB.Query(`SELECT s.id, COALESCE(s.persona_key,''), COALESCE(s.interviewer_id,''), s.state, s.created_at,
                COALESCE((SELECT AVG(t.score) FROM interview_turns t WHERE t.session_id=s.id AND t.score>0), 0)
                FROM interview_sessions s WHERE s.account_id=? AND s.direction_id=? ORDER BY s.created_at DESC LIMIT 20`, accountID, id)
        if err != nil {
                return nil, derr("INTERNAL", err.Error())
        }
        defer rows2.Close()
        for rows2.Next() {
                var sid, persona, ivr, state, created string
                var avg float64
                _ = rows2.Scan(&sid, &persona, &ivr, &state, &created, &avg)
                role := persona
                if role == "" {
                        role = ivr
                }
                sessions = append(sessions, map[string]any{"id": sid, "role": role, "state": state, "score": int(avg), "created_at": created})
        }
        return map[string]any{"direction": d, "versions": versions, "sessions": sessions}, nil
}
