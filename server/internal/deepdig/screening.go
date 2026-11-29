// screening.go — v4.2 D13 投递预演（岗位级高频对照：JD 要求 × 简历证据三向对照）。
//
// 架构（PRD §4.5）：
//   - 新提示词槽位 S33（config/prompts/s33.json + WorkflowNodeCatalog 注册；出厂建议绑 flash 快档）；
//   - resume_text = AssembleEditedResume 的织入修订稿（与 F1 共用——roundtable.AssembleEditedResumeDB
//     单一实现；dig 来源织入 / history 来源直取）；used_text + used_text_hash 落库（R8 对账基准）；
//   - 吻合度 = score.ScreenFitScore 纯函数（hard=3/core=2/plus=1、weak 半权、redundant 不进分母——
//     零 LLM 计分红线：同表同分，单元测试可穷举）；
//   - 闸门键 = used_text_hash（实际对照对象）：每对象首次全程免费；同对象第二次起免费层给
//     头部+缺失词名单+计数白盒（§4.6 区级定案）；pro 全量（公平使用 100 次/月）；
//   - 已生成的报告永久全量可见（full_visible 列——D5 教训前置规避，不随权益到期回收）；
//   - 复用协议：同 (used_text_hash, jd_norm_hash) 7 天内 → 不新建直接返回既有报告（reused: true）；
//   - 状态机：screening → reported / failed（失败额度回补 + 同参重提交真重启，纪律同深挖）；
//   - 防刷：≥3s 提交间隔、≤20 次/小时（失败行不计）、pro ≤100 次/月（每月 1 日重置）；
//   - 灰度键 deepdig.screening_enabled（false → 端点 NOT_FOUND，三入口隐藏）。
package deepdig

import (
        "context"
        "crypto/sha256"
        "database/sql"
        "encoding/hex"
        "encoding/json"
        "fmt"
        "log"
        "strings"
        "time"
        "unicode"

        "pivotpath/server/internal/config"
        "pivotpath/server/internal/llm"
        "pivotpath/server/internal/roundtable"
        "pivotpath/server/internal/score"
)

/* ---------- S33 输出结构（一次大 JSON，延续 S30 架构模式） ---------- */

type S33Requirement struct {
        Term       string `json:"term"`
        Class      string `json:"class"`      // hard | core | plus
        JDEvidence string `json:"jd_evidence"`
}

type S33Match struct {
        Term          string `json:"term"`
        EvidenceQuote string `json:"evidence_quote"` // 逐字命中 used_text（R8 纪律）
        Strength      string `json:"strength"`       // strong | weak
}

type S33Missing struct {
        Term     string `json:"term"`
        Severity string `json:"severity"` // high | mid | low
        EverDid  bool   `json:"ever_did"` // true → 「你其实做过但没写出来」模板族
        FixHint  string `json:"fix_hint"`
}

type S33Redundant struct {
        Term string `json:"term"`
        Note string `json:"note"`
}

type S33ParseCheck struct {
        DateFormat string   `json:"date_format"` // ok | warn
        Contact    string   `json:"contact"`     // ok | warn
        Structure  string   `json:"structure"`   // ok | warn
        Notes      []string `json:"notes"`
}

type S33Output struct {
        JDRequirements []S33Requirement `json:"jd_requirements"`
        Matches        []S33Match       `json:"matches"`
        Missing        []S33Missing     `json:"missing"`
        Redundant      []S33Redundant   `json:"redundant"`
        ParseCheck     S33ParseCheck    `json:"parse_check"`
        VerdictComment string           `json:"verdict_comment"`
}

// ScreeningDisclaimer 免责声明（每份报告必带；「机器初筛」四字白名单仅此与 MeView 披露行两处）
const ScreeningDisclaimer = "预演为模拟机器初筛视角的对照分析，不对应任何招聘系统的真实结果。"

// ScreeningScoreFormula 分值口径行（报告头部明示）
const ScreeningScoreFormula = "吻合度 = 你的简历证据覆盖本 JD 要求的加权比例"

/* ---------- 启动 ---------- */

// ScreeningStartInput 预演启动入参
type ScreeningStartInput struct {
        AccountID string
        Tier      string // free | pro
        DigID     string // 来源 dig（与 HistoryID 二选一）
        HistoryID string // 来源 resume_history 版本 id（ver_ 前缀）
        JDText    string
        Intent    string
}

// StartScreening 启动一次投递预演（异步；返回 201 荷荷包含 screening_id/task_id/reused）
func (s *Service) StartScreening(in ScreeningStartInput) (map[string]any, error) {
        dd := s.Cfg.Server().DeepDig
        if !dd.ScreeningEnabled {
                return nil, derr("NOT_FOUND", "投递预演暂未开放")
        }
        jd := strings.TrimSpace(in.JDText)
        if n := len([]rune(jd)); n < dd.ScreeningJdMinChars {
                return nil, derr("INVALID_JD", "再贴完整一点的 JD，对照才准")
        }
        if n := len([]rune(jd)); n > dd.JDMaxChars {
                jd = string([]rune(jd)[:dd.JDMaxChars]) // 入参防滥用：超长截断再进业务（深挖同款纪律）
        }

        // —— 来源解析 → used_text（实际对照对象）——
        var usedText, digID, historyID, prior string
        if strings.TrimSpace(in.DigID) != "" {
                digID = strings.TrimSpace(in.DigID)
                var s30Raw string
                if err := s.DB.QueryRow(`SELECT COALESCE(s30_json,'') FROM deep_digs WHERE id=? AND account_id=?`, digID, in.AccountID).Scan(&s30Raw); err != nil {
                        if err == sql.ErrNoRows {
                                return nil, derr("NOT_FOUND", "找不到这份简历对应的圆桌评审")
                        }
                        return nil, derr("INTERNAL", err.Error())
                }
                if s30Raw == "" {
                        return nil, derr("BAD_REQUEST", "这份简历还没完成圆桌评审——先完成一场评审再预演")
                }
                er, aerr := roundtable.AssembleEditedResumeDB(s.DB, digID)
                if aerr != nil {
                        return nil, aerr
                }
                usedText = er.Text
                prior, _ = s.SnapshotFacts(in.AccountID, digID) // S11 八段素材（可选：做过但没写出来的推断）
        } else if strings.TrimSpace(in.HistoryID) != "" {
                historyID = strings.TrimSpace(in.HistoryID)
                var fullText string
                if err := s.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id=? AND account_id=?`, historyID, in.AccountID).Scan(&fullText); err != nil {
                        if err == sql.ErrNoRows {
                                return nil, derr("NOT_FOUND", "找不到这个简历版本")
                        }
                        return nil, derr("INTERNAL", err.Error())
                }
                usedText = fullText // history 来源直取（F1 裁决：织入只适用 dig 管线）
                prior = "（无）"
        } else {
                return nil, derr("BAD_REQUEST", "缺少简历来源（source.dig_id 或 source.history_id）")
        }
        if strings.TrimSpace(usedText) == "" {
                return nil, derr("BAD_REQUEST", "对照对象为空")
        }

        usedHash := roundtable.ResumeHashOf(usedText)   // 与 deep_digs.resume_hash 同算法（24 hex）
        jdNorm := NormalizeJD(jd)
        jdNormHash := jdNormHashOf(jdNorm)              // SHA-256 前 16 位
        jdDigest := jdDigestOf(jd)
        now := time.Now().UTC()

        // —— 复用协议：同 (used_text_hash, jd_norm_hash) 7 天内 reported → 直接返回既有报告 ——
        var reuseID, reuseAtRaw string
        qerr := s.DB.QueryRow(`SELECT id, created_at FROM screenings
                WHERE used_text_hash=? AND jd_norm_hash=? AND status='reported' AND account_id=?
                ORDER BY created_at DESC, rowid DESC LIMIT 1`, usedHash, jdNormHash, in.AccountID).Scan(&reuseID, &reuseAtRaw)
        if qerr == nil {
                if reuseAt, perr := time.Parse(time.RFC3339, reuseAtRaw); perr == nil && now.Sub(reuseAt) <= 7*24*time.Hour {
                        view, verr := s.ScreeningStatus(in.AccountID, reuseID, in.Tier)
                        if verr == nil {
                                view["reused"] = true
                                return view, nil // 7 天复用：不新建、无新 LLM 调用（复用判定先于限流门）
                        }
                }
        }

        // —— 防刷限额（公平使用）——
        if err := s.screeningRateGate(in.AccountID, in.Tier, dd); err != nil {
                return nil, err
        }

        // —— 失败重启（空载荷真重启纪律同深挖）：同参 failed 行 → 重置重跑 ——
        var failID string
        if qerr := s.DB.QueryRow(`SELECT id FROM screenings
                WHERE used_text_hash=? AND jd_norm_hash=? AND status='failed' AND account_id=?
                ORDER BY created_at DESC, rowid DESC LIMIT 1`, usedHash, jdNormHash, in.AccountID).Scan(&failID); qerr == nil {
                if _, uerr := s.DB.Exec(`UPDATE screenings SET status='screening', error='', updated_at=? WHERE id=?`,
                        now.Format(time.RFC3339), failID); uerr == nil {
                        go s.runScreening(failID, in.AccountID, usedText, jd, in.Intent, prior)
                        return map[string]any{"screening_id": failID, "task_id": failID, "state": "screening", "restarted": true}, nil
                }
        }

        // —— 首免判定（闸门键 = used_text_hash：该账号下同对照对象历史行数 = 0 → 首次全程免费）——
        var sameObjectCount int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM screenings WHERE account_id=? AND used_text_hash=?`, in.AccountID, usedHash).Scan(&sameObjectCount)
        firstFree := sameObjectCount == 0
        fullVisible := in.Tier == "pro" || firstFree // 生成时即全量（grandfather 落点：不随权益到期回收）

        id, _ := newID("scr")
        nowStr := now.Format(time.RFC3339)
        if _, ierr := s.DB.Exec(`INSERT INTO screenings(id,account_id,dig_id,history_id,used_text_hash,jd_norm_hash,jd_digest,status,score,full_visible,result_json,error,used_text,created_at,updated_at)
                VALUES(?,?,?,?,?,?,?,?,?,?, '','', ?, ?, ?)`,
                id, in.AccountID, digID, historyID, usedHash, jdNormHash, jdDigest, "screening", -1, b2i(fullVisible), usedText, nowStr, nowStr); ierr != nil {
                return nil, derr("INTERNAL", ierr.Error())
        }
        go s.runScreening(id, in.AccountID, usedText, jd, in.Intent, prior)
        return map[string]any{"screening_id": id, "task_id": id, "state": "screening", "first_free": firstFree}, nil
}

// screeningRateGate 防刷：≥3s 提交间隔 + ≤20 次/小时（失败行不计）+ pro ≤100 次/月（每月 1 日重置）
func (s *Service) screeningRateGate(accountID, tier string, dd config.DeepDigCfg) error {
        now := time.Now().UTC()
        // 3s 提交间隔
        var lastAt string
        if err := s.DB.QueryRow(`SELECT created_at FROM screenings WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&lastAt); err == nil {
                if t, perr := time.Parse(time.RFC3339, lastAt); perr == nil {
                        if now.Sub(t) < time.Duration(dd.ScreeningMinIntervalMs)*time.Millisecond {
                                return derr("RATE_LIMITED", "提交太频繁了——喝口水，几秒后再试")
                        }
                }
        }
        // 小时限额（20/hour，失败行不计）
        hourAgo := now.Add(-time.Hour).Format(time.RFC3339)
        var hourly int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM screenings WHERE account_id=? AND status!='failed' AND created_at >= ?`, accountID, hourAgo).Scan(&hourly)
        if hourly >= dd.ScreeningHourlyLimit {
                return derr("QUOTA_EXCEEDED", fmt.Sprintf("预演太密集了（每小时最多 %d 次）——稍后再试", dd.ScreeningHourlyLimit))
        }
        // pro 月度公平使用（100 次/月，每月 1 日重置；免费层同对象第二次起出闸但不限次——每次都消耗 LLM 调用，进小时限额管控）
        if tier == "pro" {
                monthStart := now.Format("2006-01") + "-01T00:00:00Z"
                var monthly int
                _ = s.DB.QueryRow(`SELECT COUNT(*) FROM screenings WHERE account_id=? AND status!='failed' AND created_at >= ?`, accountID, monthStart).Scan(&monthly)
                if monthly >= dd.ScreeningMonthlyLimit {
                        return derr("QUOTA_EXCEEDED", fmt.Sprintf("本月预演额度已用完（%d 次），每月 1 日重置。如需更多，联系支持可申请提升。", dd.ScreeningMonthlyLimit))
                }
        }
        return nil
}

/* ---------- 后台执行 ---------- */

// runScreening S33 调用 → validateScreening（含 R8 服务端先行比对）→ 吻合度纯函数 → 落库
func (s *Service) runScreening(id, accountID, usedText, jd, intent, prior string) {
        ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "screening", ID: id})
        if strings.TrimSpace(prior) == "" {
                prior = "（无）"
        }
        vars := map[string]string{
                "resume_text": usedText,
                "jd_text":     jd,
                "intent":      orDefault(intent, "（未填写）"),
                "prior":       prior,
        }
        var out S33Output
        if err := s.LLM.CompleteJSON(ctx, accountID, "S33", vars, &out); err != nil {
                s.screeningFail(id, err.Error())
                return
        }
        if verr := validateScreening(&out, usedText); verr != nil {
                var out2 S33Output
                if err2 := s.LLM.RegenerateJSON(ctx, accountID, "S33", vars, &out, verr.Error(), &out2); err2 != nil {
                        s.screeningFail(id, fmt.Sprintf("校验不过且修复二发失败：%v（首轮：%v）", err2, verr))
                        return
                }
                out = out2
                if verr2 := validateScreening(&out, usedText); verr2 != nil {
                        s.screeningFail(id, "校验失败："+verr2.Error())
                        return
                }
        }
        // 吻合度（服务端纯函数——零 LLM 计分；同表同分）
        fit := score.ScreenFitScore(s33Reqs(out), s33Matches(out))
        result := s.assembleScreeningResult(&out, fit, usedText)
        raw, _ := json.Marshal(result)
        if _, err := s.DB.Exec(`UPDATE screenings SET status='reported', score=?, result_json=?, error='', updated_at=? WHERE id=?`,
                fit, string(raw), time.Now().UTC().Format(time.RFC3339), id); err != nil {
                s.screeningFail(id, err.Error())
                return
        }
        log.Printf("[screening] 预演完成 id=%s score=%d hits=%d misses=%d redundant=%d",
                id, fit, len(out.Matches), len(out.Missing), len(out.Redundant))
}

func (s *Service) screeningFail(id, msg string) {
        _, _ = s.DB.Exec(`UPDATE screenings SET status='failed', error=?, updated_at=? WHERE id=?`,
                msg, time.Now().UTC().Format(time.RFC3339), id)
        log.Printf("[screening] 预演失败 id=%s：%s", id, msg)
}

// assembleScreeningResult 报告组装（全量形态；GET 层再做免费可见集裁剪）
func (s *Service) assembleScreeningResult(out *S33Output, fit int, usedText string) map[string]any {
        // Top3 快改：severity × class 权重排序（§4.6 区 7；high=3/mid=2/low=1 × hard=3/core=2/plus=1）
        classOf := map[string]string{}
        for _, r := range out.JDRequirements {
                classOf[r.Term] = r.Class
        }
        fixes := make([]quickFixItem, 0, len(out.Missing))
        for _, m := range out.Missing {
                fixes = append(fixes, quickFixItem{Term: m.Term, Severity: m.Severity, Class: classOf[m.Term], EverDid: m.EverDid, FixHint: m.FixHint})
        }
        sortQuickFixList(fixes)
        if len(fixes) > 3 {
                fixes = fixes[:3]
        }
        return map[string]any{
                "jd_requirements": out.JDRequirements,
                "matches":         out.Matches,
                "missing":         out.Missing,
                "redundant":       out.Redundant,
                "parse_check":     out.ParseCheck,
                "verdict_comment": out.VerdictComment,
                "counts": map[string]any{
                        "hits":      len(out.Matches),
                        "misses":    len(out.Missing),
                        "redundant": len(out.Redundant),
                },
                "quick_fixes":    fixes,
                "score":          fit,
                "score_formula":  ScreeningScoreFormula,
                "disclaimer":     ScreeningDisclaimer,
                "used_text_hash": roundtable.ResumeHashOf(usedText),
        }
}

// quickFixItem Top3 快改条目（§4.6 区 7：severity × class 影响排序 + fix_hint + 去润色预填词）
type quickFixItem struct {
        Term     string `json:"term"`
        Severity string `json:"severity"`
        Class    string `json:"class"`
        EverDid  bool   `json:"ever_did"`
        FixHint  string `json:"fix_hint"`
}

// sortQuickFixList Top3 影响排序：severity 权重 × class 权重降序（同分按 term 稳定序）
func sortQuickFixList(fixes []quickFixItem) {
        weight := func(f quickFixItem) int {
                sev := map[string]int{"high": 3, "mid": 2, "low": 1}[f.Severity]
                cls := map[string]int{"hard": 3, "core": 2, "plus": 1}[f.Class]
                return sev * cls
        }
        for i := 1; i < len(fixes); i++ {
                for j := i; j > 0 && weight(fixes[j]) > weight(fixes[j-1]); j-- {
                        fixes[j], fixes[j-1] = fixes[j-1], fixes[j]
                }
        }
}

/* ---------- 查询 ---------- */

// ScreeningStatus 预演状态机 + 结果（免费层按 §4.6 可见集裁剪；grandfather：full_visible 行永久全量）
// screeningID 为空时取该账号最近一条（客户端兜底动线）。
func (s *Service) ScreeningStatus(accountID, screeningID, tier string) (map[string]any, error) {
        dd := s.Cfg.Server().DeepDig
        if !dd.ScreeningEnabled {
                return nil, derr("NOT_FOUND", "投递预演暂未开放")
        }
        var id, digID, historyID, usedHash, jdDigest, status, resultRaw, errCol, createdAt string
        var scoreVal, fullVisible int
        var qerr error
        if strings.TrimSpace(screeningID) != "" {
                qerr = s.DB.QueryRow(`SELECT id,COALESCE(dig_id,''),COALESCE(history_id,''),used_text_hash,jd_digest,status,score,full_visible,COALESCE(result_json,''),COALESCE(error,''),created_at
                        FROM screenings WHERE id=? AND account_id=?`, screeningID, accountID).
                        Scan(&id, &digID, &historyID, &usedHash, &jdDigest, &status, &scoreVal, &fullVisible, &resultRaw, &errCol, &createdAt)
        } else {
                qerr = s.DB.QueryRow(`SELECT id,COALESCE(dig_id,''),COALESCE(history_id,''),used_text_hash,jd_digest,status,score,full_visible,COALESCE(result_json,''),COALESCE(error,''),created_at
                        FROM screenings WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).
                        Scan(&id, &digID, &historyID, &usedHash, &jdDigest, &status, &scoreVal, &fullVisible, &resultRaw, &errCol, &createdAt)
        }
        if qerr == sql.ErrNoRows {
                return nil, derr("NOT_FOUND", "还没有投递预演记录")
        }
        if qerr != nil {
                return nil, derr("INTERNAL", qerr.Error())
        }
        out := map[string]any{
                "screening_id": id, "task_id": id, "state": status,
                "used_text_hash": usedHash, "jd_digest": jdDigest, "created_at": createdAt,
                "source": map[string]any{"dig_id": digID, "history_id": historyID},
        }
        if status == "failed" {
                out["error"] = orDefault(errCol, "预演未完成——点击重试")
                return out, nil
        }
        if status != "reported" || resultRaw == "" {
                return out, nil // screening 进行中
        }
        var full map[string]any
        if jerr := json.Unmarshal([]byte(resultRaw), &full); jerr != nil {
                return nil, derr("INTERNAL", "预演结果解析失败")
        }
        out["score"] = scoreVal
        // 可见性裁决：pro 全量；free → full_visible（生成时即全量：pro 生成或同对象首免）全量，否则 §4.6 免费可见集
        gated := tier == "free" && fullVisible == 0
        if !gated {
                out["gated"] = false
                out["report"] = full
                return out, nil
        }
        // —— 免费可见集（区 1 头部 + 区 4 缺失词名单 + 计数收口；评语/命中/冗余/诊断/快改上锁）——
        counts, _ := full["counts"].(map[string]any)
        missingTerms := []string{}
        if missing, ok := full["missing"].([]any); ok {
                // 纯词名单、按 severity 排序（无 fix_hint/severity 徽标/ever_did）
                type mt struct {
                        term string
                        rank int
                }
                list := make([]mt, 0, len(missing))
                for _, m := range missing {
                        if mm, ok := m.(map[string]any); ok {
                                t, _ := mm["term"].(string)
                                sev, _ := mm["severity"].(string)
                                r := 1
                                if sev == "high" {
                                        r = 3
                                } else if sev == "mid" {
                                        r = 2
                                }
                                if t != "" {
                                        list = append(list, mt{t, r})
                                }
                        }
                }
                for i := 1; i < len(list); i++ {
                        for j := i; j > 0 && list[j].rank > list[j-1].rank; j-- {
                                list[j], list[j-1] = list[j-1], list[j]
                        }
                }
                for _, m := range list {
                        missingTerms = append(missingTerms, m.term)
                }
        }
        hits, _ := counts["hits"].(float64)
        misses, _ := counts["misses"].(float64)
        redundant, _ := counts["redundant"].(float64)
        // fix_hint teaser：缺失区最高 severity 第一条的一句话改法（付费墙情境卡白盒）
        fixTeaser := ""
        if missing, ok := full["missing"].([]any); ok && len(missing) > 0 {
                if mm, ok := missing[0].(map[string]any); ok {
                        fixTeaser, _ = mm["fix_hint"].(string)
                }
        }
        gateView := map[string]any{
                "score":          scoreVal,
                "score_formula":  ScreeningScoreFormula,
                "disclaimer":     ScreeningDisclaimer,
                "used_text_hash": usedHash,
                "missing_terms":  missingTerms,
                "counts":         counts,
                "gate_line":      fmt.Sprintf("命中 %d · 缺失 %d · 冗余 %d——完整对照、逐条改法与 AI 初筛官评语，解锁后本轮立即呈现", int(hits), int(misses), int(redundant)),
                "locked_sections": []string{"verdict_comment", "matches", "redundant", "parse_check", "quick_fixes", "missing_details"},
                "paywall_reason": "screening_full",
                "paywall_payload": map[string]any{
                        "hits":              int(hits),
                        "misses":            int(misses),
                        "redundant":         int(redundant),
                        "missing_terms":     missingTerms,
                        "fix_hint_teaser":   fixTeaser,
                },
        }
        out["gated"] = true
        out["report"] = gateView
        return out, nil
}

// ScreeningResumes 可预演对象列表（E1/E3 选择器数据源）：dig 织入修订稿 + resume_history 版本，
// 服务端按文本哈希去重；默认行 = 最近完成圆桌的 dig 修订稿。
func (s *Service) ScreeningResumes(accountID string) ([]map[string]any, error) {
        dd := s.Cfg.Server().DeepDig
        if !dd.ScreeningEnabled {
                return nil, derr("NOT_FOUND", "投递预演暂未开放")
        }
        seen := map[string]bool{}
        out := []map[string]any{}
        // ① 完成圆桌的 dig → 织入修订稿（F1 共用函数）
        rows, err := s.DB.Query(`SELECT id, COALESCE(roundtable_started_at,''), created_at FROM deep_digs
                WHERE account_id=? AND COALESCE(s30_json,'') != '' ORDER BY created_at DESC, rowid DESC LIMIT 10`, accountID)
        if err != nil {
                return nil, derr("INTERNAL", err.Error())
        }
        type digRow struct {
                id, started, created string
        }
        var digs []digRow
        for rows.Next() {
                var dr digRow
                _ = rows.Scan(&dr.id, &dr.started, &dr.created)
                digs = append(digs, dr)
        }
        rows.Close()
        for i, dr := range digs {
                er, aerr := roundtable.AssembleEditedResumeDB(s.DB, dr.id)
                if aerr != nil {
                        continue
                }
                if seen[er.Hash] {
                        continue
                }
                seen[er.Hash] = true
                label := "圆桌评审 · 原始稿"
                if er.Edited {
                        label = "圆桌评审 · 最新评审稿" // v4.5：织入稿标签口径（04 §4.2）
                }
                lastRT := orDefault(dr.started, dr.created)
                out = append(out, map[string]any{
                        "kind": "dig", "dig_id": dr.id, "history_id": "",
                        "source": "dig_revision", "label": label,
                        "edited_count": len(er.AppliedIDs), "last_roundtable_at": lastRT,
                        "text_hash": er.Hash, "is_default": i == 0, // 默认行 = 最近完成圆桌的 dig 修订稿
                })
        }
        // ② resume_history 版本（original / resume_1 / resume_2 / user_import）
        hrows, herr := s.DB.Query(`SELECT id, source, full_text, text_hash, created_at FROM resume_history
                WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 30`, accountID)
        if herr == nil {
                defer hrows.Close()
                srcName := map[string]string{
                        "original": "原始版本", "resume_1": "1+1 · 现方向增强版",
                        "resume_2": "1+1 · 转向定制版", "user_import": "导入版本",
                        "ondemand": "新方向第一版", // v4.5：directions 生成流落库源
                }
                for hrows.Next() {
                        var id, source, fullText, textHash, createdAt string
                        _ = hrows.Scan(&id, &source, &fullText, &textHash, &createdAt)
                        if seen[textHash] {
                                continue
                        }
                        seen[textHash] = true
                        out = append(out, map[string]any{
                                "kind": "history", "dig_id": "", "history_id": id,
                                "source": source, "label": orDefault(srcName[source], "历史版本"),
                                "edited_count": 0, "last_roundtable_at": createdAt,
                                "text_hash": textHash, "is_default": false,
                        })
                }
        }
        return out, nil
}

/* ---------- 校验与工具 ---------- */

// validateScreening 逐字段校验（照 validateS32 模式）+ matches.evidence_quote 服务端先行 R8 比对
func validateScreening(out *S33Output, usedText string) error {
        if len(out.JDRequirements) == 0 {
                return derr("VALIDATE", "jd_requirements 为空")
        }
        for _, r := range out.JDRequirements {
                if strings.TrimSpace(r.Term) == "" || strings.TrimSpace(r.JDEvidence) == "" {
                        return derr("VALIDATE", "jd_requirements.term / jd_evidence 不能为空")
                }
                switch r.Class {
                case "hard", "core", "plus":
                default:
                        return derr("VALIDATE", "jd_requirements.class 非法：" + r.Class)
                }
        }
        for _, m := range out.Matches {
                if strings.TrimSpace(m.Term) == "" {
                        return derr("VALIDATE", "matches.term 为空")
                }
                switch m.Strength {
                case "strong", "weak":
                default:
                        return derr("VALIDATE", "matches.strength 非法：" + m.Strength)
                }
                // R8 纪律：evidence_quote 逐字命中 used_text（编造即红）
                if strings.TrimSpace(m.EvidenceQuote) == "" || !strings.Contains(usedText, m.EvidenceQuote) {
                        return derr("VALIDATE", "matches.evidence_quote 未逐字命中对照文本（R8）："+m.Term)
                }
        }
        for _, m := range out.Missing {
                if strings.TrimSpace(m.Term) == "" || strings.TrimSpace(m.FixHint) == "" {
                        return derr("VALIDATE", "missing.term / fix_hint 不能为空")
                }
                switch m.Severity {
                case "high", "mid", "low":
                default:
                        return derr("VALIDATE", "missing.severity 非法：" + m.Severity)
                }
        }
        for _, r := range out.Redundant {
                if strings.TrimSpace(r.Term) == "" || strings.TrimSpace(r.Note) == "" {
                        return derr("VALIDATE", "redundant.term / note 不能为空")
                }
        }
        switch out.ParseCheck.DateFormat {
        case "ok", "warn":
        default:
                return derr("VALIDATE", "parse_check.date_format 非法")
        }
        switch out.ParseCheck.Contact {
        case "ok", "warn":
        default:
                return derr("VALIDATE", "parse_check.contact 非法")
        }
        switch out.ParseCheck.Structure {
        case "ok", "warn":
        default:
                return derr("VALIDATE", "parse_check.structure 非法")
        }
        if strings.TrimSpace(out.VerdictComment) == "" {
                return derr("VALIDATE", "verdict_comment 为空")
        }
        return nil
}

// NormalizeJD JD 归一化（PRD §4.5 精确规则）：去除全部空白符（含全角空格与换行）→
// 删除中英文标点（，。、；：？！“”‘’（）【】《》·,.!?;:()[]{}-–—/）→ 全角转半角 → 英文字母小写化。
func NormalizeJD(jd string) string {
        var b strings.Builder
        for _, r := range jd {
                if unicode.IsSpace(r) {
                        continue // ① 全部空白（含全角空格 U+3000 与换行）
                }
                if strings.ContainsRune("，。、；：？！“”‘’（）【】《》·,.!?;:()[]{}-–—/", r) {
                        continue // ② 中英文标点
                }
                // ③ 全角转半角（U+FF01-U+FF5E 区间偏移 -0xFEE0）
                if r >= 0xFF01 && r <= 0xFF5E {
                        r = r - 0xFEE0
                }
                // ④ 英文字母小写化
                if r >= 'A' && r <= 'Z' {
                        r = rune(strings.ToLower(string(r))[0])
                }
                b.WriteRune(r)
        }
        return b.String()
}

func jdNormHashOf(norm string) string {
        sum := sha256.Sum256([]byte(norm))
        return hex.EncodeToString(sum[:8]) // 前 16 位 hex
}

func jdDigestOf(jd string) string {
        r := []rune(strings.TrimSpace(jd))
        if len(r) <= 48 {
                return string(r)
        }
        return string(r[:48]) + "…"
}

func orDefault(s, fb string) string {
        if strings.TrimSpace(s) == "" {
                return fb
        }
        return s
}

func b2i(b bool) int {
        if b {
                return 1
        }
        return 0
}

func s33Reqs(out S33Output) []score.ScreenRequirement {
        reqs := make([]score.ScreenRequirement, 0, len(out.JDRequirements))
        for _, r := range out.JDRequirements {
                reqs = append(reqs, score.ScreenRequirement{Term: r.Term, Class: r.Class})
        }
        return reqs
}

func s33Matches(out S33Output) []score.ScreenMatch {
        ms := make([]score.ScreenMatch, 0, len(out.Matches))
        for _, m := range out.Matches {
                ms = append(ms, score.ScreenMatch{Term: m.Term, Strength: m.Strength})
        }
        return ms
}

// ScreeningList 预演记录列表（E3 简历中枢「投递预演记录」分区数据源：JD 摘要 + 吻合度 + 日期）。
// 注：PRD §4.5 定案三端点为启动/状态/对象列表；E3 分区「历次报告列表」为 PRD §4.3 自身需求，
// 本端点为最小增量（只读列表，不改既有三端点契约）——偏差已登记交付报告「异议登记」节。
func (s *Service) ScreeningList(accountID string) ([]map[string]any, error) {
        dd := s.Cfg.Server().DeepDig
        if !dd.ScreeningEnabled {
                return nil, derr("NOT_FOUND", "投递预演暂未开放")
        }
        rows, err := s.DB.Query(`SELECT id, jd_digest, score, status, used_text_hash, created_at FROM screenings
                WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 50`, accountID)
        if err != nil {
                return nil, derr("INTERNAL", err.Error())
        }
        defer rows.Close()
        out := []map[string]any{}
        for rows.Next() {
                var id, jdDigest, status, usedHash, createdAt string
                var scoreVal int
                _ = rows.Scan(&id, &jdDigest, &scoreVal, &status, &usedHash, &createdAt)
                out = append(out, map[string]any{
                        "screening_id": id, "jd_digest": jdDigest, "score": scoreVal,
                        "status": status, "used_text_hash": usedHash, "created_at": createdAt,
                })
        }
        return out, nil
}
