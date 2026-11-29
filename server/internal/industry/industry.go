// Package industry 行业动态库（v3.5 需求 1b）：
//
//      SQLite 库表（industry_events）+ AI 摘编日更（S25 槽位）+ admin 过审 + 首页轮播。
//
// 红线（评审纪要 §2.2，产品信任基线）：
//  1. AI 只做摘编不做编造——每条必带真实信源（source_name 必填，无信源不得过审）；
//  2. 仅招聘/裁员两类事件，不碰其他题材；
//  3. App 内摘要不跳外链（source_url 仅服务端存证，永不下发）；
//  4. 每条带"行动尾巴"（焦虑→三步内可点动作）与可迁移解读；
//  5. 离线/信源空窗 → 保持既有数据（三层降级：库表 → 静态种子 → 空轮播）。
//
// 数据流：白名单信源尽力抓取（5s 超时，离线静默）→ S25 摘编（必须绑定真实模型）→
// draft（auto_approve=false 人工过审；true 自动过）→ brief 只下发 approved。
package industry

import (
        "context"
        "database/sql"
        "crypto/rand"
        "encoding/hex"
        "fmt"
        "io"
        "log"
        "net/http"
        "regexp"
        "strings"
        "time"

        "pivotpath/server/internal/config"
        "pivotpath/server/internal/llm"
)

// Service 行业动态库
type Service struct {
        DB  *sql.DB
        Cfg *config.Manager
        LLM *llm.Manager
}

// New 构造
func New(db *sql.DB, cfg *config.Manager, llmM *llm.Manager) *Service {
        return &Service{DB: db, Cfg: cfg, LLM: llmM}
}

// whitelistSources 白名单信源（MVP；正式运营可迁库表热配）
var whitelistSources = []struct{ Name, URL string }{
        {"36氪", "https://36kr.com/feed"},
        {"虎嗅", "https://www.huxiu.com/rss/0.xml"},
        {"TechCrunch 中文", "https://techcrunch.com/feed/"},
}

/* ---------- 首页 brief（公开） ---------- */

// Brief 行业风向：benchmark + 轮播（carousel_count 条）+ 事件列表（approved）
func (s *Service) Brief() map[string]any {
        ind := s.Cfg.Server().Industry
        all := s.approvedEvents(ind.MaxEvents)
        carouselN := ind.CarouselCount
        if carouselN > len(all) {
                carouselN = len(all)
        }
        carousel := make([]map[string]any, 0, carouselN)
        for _, e := range all[:carouselN] {
                carousel = append(carousel, publicView(e))
        }
        rest := make([]map[string]any, 0, len(all))
        for _, e := range all {
                rest = append(rest, publicView(e))
        }
        return map[string]any{
                "benchmark": map[string]any{
                        "resume":  ind.Benchmark.Resume,
                        "ability": ind.Benchmark.Ability,
                        "sample":  ind.Benchmark.Sample,
                },
                "carousel":    carousel,
                "events":      rest,
                "updated_at":  time.Now().Format("2006-01-02"),
        }
}

// publicView 下发视图（source_url 永不下发——不跳外链红线）
func publicView(e EventRow) map[string]any {
        return map[string]any{
                "id":           e.ID,
                "company":      e.Company,
                "direction":    e.Direction,
                "kind":         e.Kind,
                "number_label": e.NumberLabel,
                "note":         e.Note,
                "summary":      e.Summary,
                "source_name":  e.SourceName,
                "action_hint":  e.ActionHint,
                "relevance":    e.Relevance,
                "at":           e.At,
        }
}

// EventRow 库表行
type EventRow struct {
        ID          string
        Company     string
        Direction   string
        Kind        string
        NumberLabel string
        Note        string
        Summary     string
        SourceName  string
        SourceURL   string
        ActionHint  string
        Relevance   string
        Status      string
        At          string
        CreatedAt    string
}

// approvedEvents approved 事件（库表空 → 静态种子降级）
func (s *Service) approvedEvents(limit int) []EventRow {
        out := []EventRow{}
        rows, qerr := s.DB.Query(`SELECT id, company, COALESCE(direction,''), kind, COALESCE(number_label,''), COALESCE(note,''),
                COALESCE(summary,''), COALESCE(source_name,''), COALESCE(source_url,''), COALESCE(action_hint,''), COALESCE(relevance,''), status, at, COALESCE(created_at,'')
                FROM industry_events WHERE status='approved' ORDER BY at DESC, created_at DESC LIMIT ?`, limit)
        if qerr == nil {
                defer rows.Close()
                for rows.Next() {
                        var e EventRow
                        _ = rows.Scan(&e.ID, &e.Company, &e.Direction, &e.Kind, &e.NumberLabel, &e.Note,
                                &e.Summary, &e.SourceName, &e.SourceURL, &e.ActionHint, &e.Relevance, &e.Status, &e.At, &e.CreatedAt)
                        out = append(out, e)
                }
        }
        if len(out) == 0 {
                // 三层降级第二层：server.json 静态种子（运营手动维护的保底数据）
                ind := s.Cfg.Server().Industry
                for i, e := range ind.Events {
                        if i >= limit {
                                break
                        }
                        out = append(out, EventRow{
                                ID: fmt.Sprintf("seed_%d", i+1), Company: e.Company, Direction: e.Direction,
                                Kind: e.Kind, NumberLabel: e.NumberLabel, Note: e.Note,
                                Summary: e.Note, SourceName: "运营手动录入", ActionHint: "", Relevance: "",
                                Status: "approved", At: e.At,
                        })
                }
        }
        return out
}

/* ---------- 启动种子（库表首次空时导入静态种子） ---------- */

// SeedIfEmpty 库表空 → 把 server.json industry.events 导入为 approved（幂等；演示与线下保底）
func (s *Service) SeedIfEmpty() {
        var n int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM industry_events`).Scan(&n)
        if n > 0 {
                return
        }
        ind := s.Cfg.Server().Industry
        now := time.Now().UTC().Format(time.RFC3339)
        for _, e := range ind.Events {
                id, _ := newID("ind")
                _, _ = s.DB.Exec(`INSERT INTO industry_events(id,company,direction,kind,number_label,note,summary,source_name,source_url,action_hint,relevance,status,at,created_at,updated_at)
                        VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
                        id, e.Company, e.Direction, e.Kind, e.NumberLabel, e.Note, e.Note,
                        "运营手动录入", "", "静态种子：来源为运营录入", "", "approved", e.At, now, now)
        }
        log.Printf("[industry] 种子导入 %d 条（静态 → 库表）", len(ind.Events))
}

/* ---------- AI 日更 ---------- */

// Refresh 白名单抓取（尽力）→ S25 摘编 → 过审/草稿落库 → runs 审计。
// 抓取为零就跳过摘编并如实记账，绝不拿旧数据伪装新产出。
func (s *Service) Refresh(trigger string) map[string]any {
        start := time.Now()
        day := time.Now().Format("2006-01-02")
        feeds := s.fetchFeeds()
        if len(feeds) == 0 {
                // 无信源 → 不调用模型、不落事件，runs 如实记录（红线：无信源不得过审）
                now := time.Now().UTC().Format(time.RFC3339)
                note := "信源抓取为空——跳过摘编（无信源不得伪造产出；离线回灌已移除）"
                _, _ = s.DB.Exec(`INSERT INTO industry_runs(day,trigger,fetched,drafted,approved,ok,note,created_at) VALUES(?,?,?,?,?,?,?,?)`,
                        day, trigger, 0, 0, 0, 0, note, now)
                log.Printf("[industry] refresh(%s) 信源为空，跳过", trigger)
                return map[string]any{
                        "fetched": 0, "drafted": 0, "approved": 0,
                        "ok": false, "note": note,
                }
        }
        raw := strings.Join(feeds, "\n")
        var dig struct {
                Events []struct {
                        Company     string `json:"company"`
                        Direction   string `json:"direction"`
                        Kind        string `json:"kind"`
                        NumberLabel string `json:"number_label"`
                        Note        string `json:"note"`
                        Summary     string `json:"summary"`
                        SourceName  string `json:"source_name"`
                        SourceURL   string `json:"source_url"`
                        ActionHint  string `json:"action_hint"`
                        Relevance   string `json:"relevance"`
                        At          string `json:"at"`
                } `json:"events"`
        }
        ind := s.Cfg.Server().Industry
        digestCtx := llm.WithBiz(context.Background(), llm.Biz{Type: "industry", ID: day}) // 每场成本归因（按日聚合）
        derr := s.LLM.CompleteJSON(digestCtx, "", ind.DigestSlot, map[string]string{
                "raw_feeds": raw,
                "date":      day,
        }, &dig)
        drafted, approved := 0, 0
        status := "draft"
        if ind.AutoApprove {
                status = "approved"
        }
        now := time.Now().UTC().Format(time.RFC3339)
        if derr == nil {
                for _, e := range dig.Events {
                        // 红线 1：无信源不落库；红线 2：题材过滤
                        if strings.TrimSpace(e.SourceName) == "" {
                                continue
                        }
                        if e.Kind != "hiring" && e.Kind != "layoff" {
                                continue
                        }
                        if strings.TrimSpace(e.Company) == "" {
                                continue
                        }
                        id, _ := newID("ind")
                        if e.At == "" {
                                e.At = day
                        }
                        st, _ := s.DB.Exec(`INSERT INTO industry_events(id,company,direction,kind,number_label,note,summary,source_name,source_url,action_hint,relevance,status,at,created_at,updated_at)
                                VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
                                id, e.Company, e.Direction, e.Kind, e.NumberLabel, e.Note, e.Summary,
                                e.SourceName, e.SourceURL, e.ActionHint, e.Relevance, status, e.At, now, now)
                        if st != nil {
                                drafted++
                                if status == "approved" {
                                        approved++
                                }
                        }
                }
        }
        note := ""
        if derr != nil {
                note = "digest: " + derr.Error()
        }
        _, _ = s.DB.Exec(`INSERT INTO industry_runs(day,trigger,fetched,drafted,approved,ok,note,created_at) VALUES(?,?,?,?,?,?,?,?)`,
                day, trigger, len(feeds), drafted, approved, b2i(derr == nil), note, now)
        log.Printf("[industry] refresh(%s) 抓取=%d 摘编=%d 过审=%d 耗时=%s", trigger, len(feeds), drafted, approved, time.Since(start).Round(time.Millisecond))
        return map[string]any{
                "fetched": len(feeds), "drafted": drafted, "approved": approved,
                "ok": derr == nil, "note": note,
        }
}

// fetchFeeds 白名单信源尽力抓取（每个 5s 超时；失败静默——三层降级其一）
func (s *Service) fetchFeeds() []string {
        var out []string
        hc := &http.Client{Timeout: 5 * time.Second}
        for _, src := range whitelistSources {
                resp, err := hc.Get(src.URL)
                if err != nil {
                        continue
                }
                body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
                resp.Body.Close()
                if resp.StatusCode != http.StatusOK || len(body) == 0 {
                        continue
                }
                for _, item := range rssTitles(string(body)) {
                        out = append(out, src.Name+"|"+src.URL+"|"+item)
                        if len(out) >= 20 {
                                return out
                        }
                }
        }
        return out
}

var rssTitleRe = regexp.MustCompile(`(?s)<title>([^<]{4,180}?)</title>`)

// rssTitles RSS/Atom 标题抽取（正则轻实现；feed 异常时静默空）
func rssTitles(body string) []string {
        // 跳过 channel 标题：只取 item/entry 内 title——简化：从第一个 </title> 后开始
        if i := strings.Index(body, "</title>"); i > 0 {
                body = body[i+8:]
        }
        matches := rssTitleRe.FindAllStringSubmatch(body, -1)
        out := make([]string, 0, len(matches))
        for _, m := range matches {
                t := strings.TrimSpace(strings.ReplaceAll(m[1], "\n", " "))
                if t != "" {
                        out = append(out, t)
                }
        }
        return out
}

/* ---------- 日更调度 ---------- */

// StartDaily 每小时心跳：refresh_hour 到点且当日未成功运行 → Refresh("daily")
func (s *Service) StartDaily(ctx context.Context) {
        go func() {
                for {
                        select {
                        case <-ctx.Done():
                                return
                        case <-time.After(time.Hour):
                                ind := s.Cfg.Server().Industry
                                if !ind.DailyRefresh {
                                        continue
                                }
                                hour := time.Now().Hour()
                                if hour != ind.RefreshHour {
                                        continue
                                }
                                day := time.Now().Format("2006-01-02")
                                var ran int
                                _ = s.DB.QueryRow(`SELECT COUNT(*) FROM industry_runs WHERE day=? AND ok=1 AND trigger='daily'`, day).Scan(&ran)
                                if ran > 0 {
                                        continue
                                }
                                s.Refresh("daily")
                        }
                }
        }()
}

/* ---------- Admin 面 ---------- */

// AdminList 全量事件（含 draft/rejected；运营过审台用）
func (s *Service) AdminList() []map[string]any {
        rows, qerr := s.DB.Query(`SELECT id, company, COALESCE(direction,''), kind, COALESCE(number_label,''), COALESCE(note,''),
                COALESCE(summary,''), COALESCE(source_name,''), COALESCE(source_url,''), COALESCE(action_hint,''), COALESCE(relevance,''), status, at
                FROM industry_events ORDER BY status='draft' DESC, at DESC LIMIT 100`)
        if qerr != nil {
                return []map[string]any{}
        }
        defer rows.Close()
        out := []map[string]any{}
        for rows.Next() {
                var e EventRow
                _ = rows.Scan(&e.ID, &e.Company, &e.Direction, &e.Kind, &e.NumberLabel, &e.Note,
                        &e.Summary, &e.SourceName, &e.SourceURL, &e.ActionHint, &e.Relevance, &e.Status, &e.At)
                item := publicView(e)
                item["source_url"] = e.SourceURL // admin 面可见存证 URL（App 下发视图永不含）
                item["status"] = e.Status        // admin 过审台需要状态列（App 下发视图不需要）
                out = append(out, item)
        }
        return out
}

// SetStatus 过审/驳回/隐藏（admin）
func (s *Service) SetStatus(id, status string) error {
        if status != "approved" && status != "rejected" && status != "hidden" {
                return fmt.Errorf("status 只允许 approved/rejected/hidden")
        }
        // 红线：无信源条目不得过审
        if status == "approved" {
                var src string
                _ = s.DB.QueryRow(`SELECT COALESCE(source_name,'') FROM industry_events WHERE id=?`, id).Scan(&src)
                if strings.TrimSpace(src) == "" {
                        return fmt.Errorf("无信源不得过审（信任红线）")
                }
        }
        _, err := s.DB.Exec(`UPDATE industry_events SET status=?, updated_at=? WHERE id=?`,
                status, time.Now().UTC().Format(time.RFC3339), id)
        return err
}

// RunsList 日更审计（admin）
func (s *Service) RunsList() []map[string]any {
        rows, qerr := s.DB.Query(`SELECT id, day, trigger, fetched, drafted, approved, ok, COALESCE(note,''), created_at FROM industry_runs ORDER BY id DESC LIMIT 30`)
        if qerr != nil {
                return []map[string]any{}
        }
        defer rows.Close()
        out := []map[string]any{}
        for rows.Next() {
                var id int
                var day, trigger string
                var fetched, drafted, approved, ok int
                var note, created string
                _ = rows.Scan(&id, &day, &trigger, &fetched, &drafted, &approved, &ok, &note, &created)
                out = append(out, map[string]any{
                        "id": id, "day": day, "trigger": trigger, "fetched": fetched,
                        "drafted": drafted, "approved": approved, "ok": ok == 1, "note": note, "at": created,
                })
        }
        return out
}

func newID(prefix string) (string, error) {
        b := make([]byte, 10)
        if _, err := rand.Read(b); err != nil {
                return "", err
        }
        return prefix + "_" + hex.EncodeToString(b), nil
}

func b2i(b bool) int {
        if b {
                return 1
        }
        return 0
}

var _ = sql.ErrNoRows
