// Package ops 运营分析（v3.5 完整交付）：账本聚合 + 看板取数。
//
// 数据面：llm_calls（含 cached_tokens/prefix_hash/cost_yuan）、asr_calls、tts_calls、
// purchases、ledger_entries、interview_sessions、deep_digs、accounts、sprint_usage。
// 端点面（admin 鉴权）：
//
//      GET /api/admin/ops/overview  总览卡（用户/深挖/面试/营收/冲刺包/今日活跃）
//      GET /api/admin/ops/llm       LLM 成本看板（槽位/供应商/日序列 + 缓存命中率与节省额）
//      GET /api/admin/ops/voice     语音账本（ASR/TTS 用量与成本）
//      GET /api/admin/ops/funnel    转化漏斗（注册→深挖→面试→付费）
//
// 所有查询只读；口径注释随查询给出（运营对账以 llm_calls 为准）。
package ops

import (
        "database/sql"
        "fmt"

        "pivotpath/server/internal/config"
)

// Service 运营分析
type Service struct {
        DB  *sql.DB
        Cfg *config.Manager
}

// New 构造
func New(db *sql.DB, cfg *config.Manager) *Service { return &Service{DB: db, Cfg: cfg} }

func dayExpr(col string) string { return fmt.Sprintf("substr(%s,1,10)", col) }

/* ---------- 总览 ---------- */

// Overview 总览卡
func (s *Service) Overview() map[string]any {
        q := func(sqlq string, args ...any) int {
                var n int
                _ = s.DB.QueryRow(sqlq, args...).Scan(&n)
                return n
        }
        var revenue float64
        _ = s.DB.QueryRow(`SELECT COALESCE(SUM(price_usd),0) FROM purchases`).Scan(&revenue)
        out := map[string]any{
                "accounts_total":     q(`SELECT COUNT(*) FROM accounts`),
                "accounts_today":     q(`SELECT COUNT(*) FROM accounts WHERE ` + dayExpr("created_at") + `=substr(datetime('now','localtime'),1,10)`),
                "digs_total":         q(`SELECT COUNT(*) FROM deep_digs`),
                "digs_today":         q(`SELECT COUNT(*) FROM deep_digs WHERE ` + dayExpr("created_at") + `=substr(datetime('now','localtime'),1,10)`),
                "iv_total":           q(`SELECT COUNT(*) FROM interview_sessions`),
                "iv_today":           q(`SELECT COUNT(*) FROM interview_sessions WHERE ` + dayExpr("created_at") + `=substr(datetime('now','localtime'),1,10)`),
                "iv_reported":        q(`SELECT COUNT(*) FROM interview_reports`),
                "purchases":          q(`SELECT COUNT(*) FROM purchases`),
                "revenue_yuan":       revenue,
                "llm_calls_today":    q(`SELECT COUNT(*) FROM llm_calls WHERE ` + dayExpr("created_at") + `=substr(datetime('now','localtime'),1,10)`),
                "llm_cost_today":     qFloat(s.DB, `SELECT COALESCE(SUM(cost_yuan),0) FROM llm_calls WHERE `+dayExpr("created_at")+`=substr(datetime('now','localtime'),1,10)`),
                "sprint_packs":       q(`SELECT COUNT(*) FROM entitlements WHERE sku='sprint_pack' AND active=1`),
                "sprint_used":        q(`SELECT COALESCE(SUM(used),0) FROM sprint_usage`),
                "pro_subs":           q(`SELECT COUNT(DISTINCT account_id) FROM entitlements WHERE sku LIKE 'pro%' AND active=1`),
        }
        out["conversion_note"] = "转化口径：注册→完成深挖→开过面试→付费；时点快照无归因"
        return out
}

func qFloat(db *sql.DB, sqlq string, args ...any) float64 {
        var v float64
        _ = db.QueryRow(sqlq, args...).Scan(&v)
        return v
}

/* ---------- LLM 成本看板 ---------- */

// LLMDashboard 槽位/供应商聚合 + 日序列 + 缓存命中
func (s *Service) LLMDashboard(days int) map[string]any {
        if days <= 0 || days > 90 {
                days = 14
        }
        bySlot := []map[string]any{}
        rows, err := s.DB.Query(`SELECT slot, COALESCE(provider,''), COUNT(*) calls,
                        SUM(tokens_in) tin, SUM(tokens_out) tout, SUM(cached_tokens) cached, SUM(cost_yuan) cost
                FROM llm_calls WHERE ` + dayExpr("created_at") + ` >= date('now','localtime','-' || ? || ' day')
                GROUP BY slot, provider ORDER BY cost DESC`, days)
        if err == nil {
                defer rows.Close()
                for rows.Next() {
                        var slot, provider string
                        var calls int
                        var tin, tout, cached int
                        var cost float64
                        _ = rows.Scan(&slot, &provider, &calls, &tin, &tout, &cached, &cost)
                        hitRate := 0.0
                        if tin > 0 {
                                hitRate = float64(cached) / float64(tin)
                        }
                        bySlot = append(bySlot, map[string]any{
                                "slot": slot, "provider": provider, "calls": calls,
                                "tokens_in": tin, "tokens_out": tout, "cached_tokens": cached,
                                "hit_rate": fmt.Sprintf("%.1f%%", hitRate*100), "cost_yuan": round2(cost),
                        })
                }
        }
        byDay := []map[string]any{}
        rows2, err2 := s.DB.Query(`SELECT ` + dayExpr("created_at") + ` day, COUNT(*) calls,
                        SUM(tokens_in) tin, SUM(cached_tokens) cached, SUM(cost_yuan) cost
                FROM llm_calls WHERE ` + dayExpr("created_at") + ` >= date('now','localtime','-' || ? || ' day')
                GROUP BY day ORDER BY day`, days)
        if err2 == nil {
                defer rows2.Close()
                for rows2.Next() {
                        var day string
                        var calls, tin, cached int
                        var cost float64
                        _ = rows2.Scan(&day, &calls, &tin, &cached, &cost)
                        byDay = append(byDay, map[string]any{
                                "day": day, "calls": calls, "tokens_in": tin,
                                "cached_tokens": cached, "cost_yuan": round2(cost),
                        })
                }
        }
        // 缓存节省额 = 命中 token 数 × (输入价 - 命中价)：无价目表的供应商按 80% 节省估
        var savedEst float64
        var cachedTotal int
        _ = s.DB.QueryRow(`SELECT COALESCE(SUM(cached_tokens),0) FROM llm_calls WHERE `+dayExpr("created_at")+` >= date('now','localtime','-' || ? || ' day')`, days).Scan(&cachedTotal)
        savedEst = float64(cachedTotal) / 1e6 * 0.8 // 0.8 元/M 的保守差价（纪要 §6.2：命中价普遍为输入价 10-20%）
        return map[string]any{
                "days":           days,
                "by_slot":        bySlot,
                "by_day":         byDay,
                "cached_tokens":  cachedTotal,
                "saved_yuan_est": roundFine(savedEst),
                "note":           "成本口径：pricing 表（元/百万 token，命中按 cache_hit 价）；模型价格以条目价优先",
        }
}

/* ---------- 语音账本 ---------- */

// VoiceDashboard ASR/TTS 用量
func (s *Service) VoiceDashboard(days int) map[string]any {
        if days <= 0 || days > 90 {
                days = 14
        }
        asr := []map[string]any{}
        rows, err := s.DB.Query(`SELECT supplier, COUNT(*), SUM(audio_ms)/1000, SUM(cost_yuan), SUM(ok) FROM asr_calls
                WHERE ` + dayExpr("created_at") + ` >= date('now','localtime','-' || ? || ' day') GROUP BY supplier`, days)
        if err == nil {
                for rows.Next() {
                        var sup string
                        var calls int
                        var secs, cost float64
                        var ok int
                        _ = rows.Scan(&sup, &calls, &secs, &cost, &ok)
                        asr = append(asr, map[string]any{"supplier": sup, "calls": calls, "audio_sec": int(secs), "cost_yuan": round2(cost), "ok": ok})
                }
                rows.Close()
        }
        tts := []map[string]any{}
        rows2, err2 := s.DB.Query(`SELECT supplier, COUNT(*), SUM(cached), SUM(text_chars), SUM(cost_yuan) FROM tts_calls
                WHERE ` + dayExpr("created_at") + ` >= date('now','localtime','-' || ? || ' day') GROUP BY supplier`, days)
        if err2 == nil {
                for rows2.Next() {
                        var sup string
                        var calls, cached int
                        var chars, cost float64
                        _ = rows2.Scan(&sup, &calls, &cached, &chars, &cost)
                        tts = append(tts, map[string]any{"supplier": sup, "calls": calls, "cached": cached, "text_chars": int(chars), "cost_yuan": round2(cost)})
                }
                rows2.Close()
        }
        return map[string]any{"days": days, "asr": asr, "tts": tts,
                "note": "云语音仅冲刺包/后台场景；日常面试端侧（SFSpeech + AVSpeech）零账本"}
}

/* ---------- 每场成本核算（v3.5.1：按配置版本 × 业务聚合） ---------- */

// BizCost 一个配置版本下某类业务的实测成本结构
type BizCost struct {
        Sessions       int     `json:"sessions"`        // 业务场次数（面试场/深挖次/行业日）
        Calls          int     `json:"calls"`           // LLM 调用次数
        TokensIn       int     `json:"tokens_in"`
        TokensOut      int     `json:"tokens_out"`
        CachedTokens   int     `json:"cached_tokens"`
        CostYuan       float64 `json:"cost_yuan"`       // LLM 成本
        VoiceCostYuan  float64 `json:"voice_cost_yuan"` // 云语音成本（冲刺包轨）
        VoiceSessions  int     `json:"voice_sessions"`  // 有云语音调用的场次数
        PerSessionYuan float64 `json:"per_session_yuan"`
        SavedYuanEst   float64 `json:"saved_yuan_est"`  // 缓存命中估算节省（按当前价目表）
}

// CostByVersions 按配置版本 × 业务类型的每场成本（实测账本；归因锚点：
// llm_calls/asr_calls/tts_calls 的 config_version + biz_type + biz_id）。
func (s *Service) CostByVersions() map[int64]map[string]*BizCost {
        out := map[int64]map[string]*BizCost{}
        get := func(ver int64, biz string) *BizCost {
                if out[ver] == nil {
                        out[ver] = map[string]*BizCost{}
                }
                if c, ok := out[ver][biz]; ok {
                        return c
                }
                c := &BizCost{}
                out[ver][biz] = c
                return c
        }

        // 场次基数：独立按 (版本 × 业务) DISTINCT biz_id——跨槽位多供应商也数得准
        rowsS, errS := s.DB.Query(`SELECT config_version, COALESCE(biz_type,''), COUNT(DISTINCT biz_id)
                FROM llm_calls WHERE ok=1 AND config_version > 0 AND biz_id != ''
                GROUP BY config_version, biz_type`)
        if errS == nil {
                for rowsS.Next() {
                        var ver int64
                        var biz string
                        var n int
                        if err := rowsS.Scan(&ver, &biz, &n); err == nil {
                                get(ver, biz).Sessions = n
                        }
                }
                rowsS.Close()
        }

        // LLM：按版本 × 业务 × 供应商/模型（供应商维度只为算节省，聚完即弃）
        rows, err := s.DB.Query(`SELECT config_version, COALESCE(biz_type,''), COALESCE(provider,''), COALESCE(model,''),
                        COUNT(*), SUM(tokens_in), SUM(tokens_out), SUM(cached_tokens), SUM(cost_yuan)
                FROM llm_calls WHERE ok=1 AND config_version > 0
                GROUP BY config_version, biz_type, provider, model`)
        if err == nil {
                for rows.Next() {
                        var ver int64
                        var biz, provider, model string
                        var calls, tin, tout, cached int
                        var cost float64
                        if err := rows.Scan(&ver, &biz, &provider, &model, &calls, &tin, &tout, &cached, &cost); err != nil {
                                continue
                        }
                        c := get(ver, biz)
                        c.Calls += calls
                        c.TokensIn += tin
                        c.TokensOut += tout
                        c.CachedTokens += cached
                        c.CostYuan += cost
                        // 缓存节省估算：命中 token × (输入价 − 命中价)——价目按当前配置（旧版本价目变动时为近似值）
                        c.SavedYuanEst += float64(cached) / 1e6 * s.priceDiffYuan(provider, model)
                }
                rows.Close()
        }

        // 云语音（ASR/TTS）：冲刺包轨按 biz 归并
        for _, tbl := range []string{"asr_calls", "tts_calls"} {
                rows, err := s.DB.Query(`SELECT config_version, COALESCE(biz_type,''), COUNT(*), SUM(cost_yuan),
                                COUNT(DISTINCT CASE WHEN biz_id != '' THEN biz_id END)
                        FROM ` + tbl + ` WHERE ok=1 AND config_version > 0
                        GROUP BY config_version, biz_type`)
                if err != nil {
                        continue
                }
                for rows.Next() {
                        var ver int64
                        var biz string
                        var calls, sessions int
                        var cost float64
                        if err := rows.Scan(&ver, &biz, &calls, &cost, &sessions); err != nil {
                                continue
                        }
                        c := get(ver, biz)
                        c.VoiceCostYuan += cost
                        if sessions > c.VoiceSessions {
                                c.VoiceSessions = sessions
                        }
                }
                rows.Close()
        }

        for _, byBiz := range out {
                for _, c := range byBiz {
                        c.CostYuan = roundFine(c.CostYuan)
                        c.VoiceCostYuan = roundFine(c.VoiceCostYuan)
                        c.SavedYuanEst = roundFine(c.SavedYuanEst)
                        if c.Sessions > 0 {
                                c.PerSessionYuan = roundFine((c.CostYuan + c.VoiceCostYuan) / float64(c.Sessions))
                        }
                }
        }
        return out
}

// priceDiffYuan 输入价与命中价之差（元/百万 token；无价目按 0.8 保守估）
func (s *Service) priceDiffYuan(provider, model string) float64 {
        for i := range s.Cfg.Server().Model.Pricing {
                p := s.Cfg.Server().Model.Pricing[i]
                if p.Provider == provider && (p.Model == model || p.Model == "" || model == "") {
                        return p.InYuanPerM - p.CacheHitYuanPerM
                }
        }
        return 0.8
}

/* ---------- 转化漏斗 ---------- */

// Funnel 注册→深挖→面试→付费
func (s *Service) Funnel() map[string]any {
        q := func(sqlq string, args ...any) int {
                var n int
                _ = s.DB.QueryRow(sqlq, args...).Scan(&n)
                return n
        }
        out := map[string]any{
                "registered":      q(`SELECT COUNT(*) FROM accounts`),
                "dig_started":      q(`SELECT COUNT(DISTINCT account_id) FROM deep_digs`),
                "dig_reported":     q(`SELECT COUNT(DISTINCT account_id) FROM deep_digs WHERE state='reported'`),
                "iv_started":       q(`SELECT COUNT(DISTINCT account_id) FROM interview_sessions`),
                "iv_reported":      q(`SELECT COUNT(DISTINCT account_id) FROM interview_reports`),
                "paid_any":         q(`SELECT COUNT(DISTINCT account_id) FROM entitlements WHERE active=1`),
                "pro_active":       q(`SELECT COUNT(DISTINCT account_id) FROM entitlements WHERE sku LIKE 'pro%' AND active=1`),
                "sprint_bought":    q(`SELECT COUNT(DISTINCT account_id) FROM entitlements WHERE sku='sprint_pack' AND active=1`),
        }
        return out
}

func round2(v float64) float64 {
        return float64(int(v*100+0.5)) / 100
}

// roundFine 小额保留 4 位（分级别成本对账要看到厘）
func roundFine(v float64) float64 {
        if v < 1 {
                return float64(int(v*10000+0.5)) / 10000
        }
        return round2(v)
}
