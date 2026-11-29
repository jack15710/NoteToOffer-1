// service.go — 圆桌服务：S30 生成管线（deepdig 内嵌）、意见交互记账（B_dim）、
// 润色/方向重评/解锁重评 job 引擎、埋点通道。
package roundtable

import (
        "context"
        "database/sql"
        "encoding/json"
        "fmt"
        "log"
        "strings"
        "sync"
        "time"

        "pivotpath/server/internal/config"
        "pivotpath/server/internal/llm"
        "pivotpath/server/internal/trace"
)

// Service 圆桌评审服务
type Service struct {
        DB  *sql.DB
        Cfg *config.Manager
        LLM *llm.Manager
}

// New 构造
func New(db *sql.DB, cfg *config.Manager, llmM *llm.Manager) *Service {
        return &Service{DB: db, Cfg: cfg, LLM: llmM}
}

// Params director 参数表（config → DirectorParams）
func (s *Service) Params() DirectorParams {
        rt := s.Cfg.Server().DeepDig.Roundtable
        p := DefaultDirectorParams()
        if rt.TargetMs != 0 {
                p.TargetMs = rt.TargetMs
        }
        if rt.MaxMs != 0 {
                p.MaxMs = rt.MaxMs
        }
        if rt.MinMs != 0 {
                p.MinMs = rt.MinMs
        }
        if rt.DwellMinMs != 0 {
                p.DwellMinMs = rt.DwellMinMs
        }
        if rt.DwellPadMs != 0 {
                p.DwellPadMs = rt.DwellPadMs
        }
        if rt.CPS != 0 {
                p.CPS = rt.CPS
        }
        if rt.GapMs != 0 {
                p.GapMs = rt.GapMs
        }
        if rt.OpeningMs != 0 {
                p.OpeningMs = rt.OpeningMs
        }
        if rt.HeartbeatMs != 0 {
                p.HeartbeatMs = rt.HeartbeatMs
        }
        if rt.FreeRevealMax != 0 {
                p.FreeRevealMax = rt.FreeRevealMax
        }
        if rt.FreeRevealMin != 0 {
                p.FreeRevealMin = rt.FreeRevealMin
        }
        return p
}

// S30Input deepdig 侧透传（避免包循环：roundtable 不 import deepdig）
type S30Input struct {
        Resume  string // 用户原始简历全文（resume_struct 切分来源）
        JD      string
        Intent  string
        // 以下为 S11 产物序列化（deepdig 侧组装）
        FingerprintJSON string // {skills, achievements, experience}
        ScoreCardsJSON  string // 双基准分卡
        PriorJSON       string // 八段素材（segments）
}

// RunS30 S30 生成管线（fire1 与 fire2 之间内嵌调用；失败走既有 fail() 额度回补链路——附录 B.1）：
// 组装 resume_struct（D1 新组件）→ S30 一次大 JSON → 结构级校验（不过修复二发一次，仍不过整单失败）
// → 条目级清洗（丢弃 + 告警，宁缺毋假）→ 权威落库（opinions + director 时间轴 events 一次性）
// → 纪要消费与直播回放共用一份数据（一次生成、两个渲染上下文）。
func (s *Service) RunS30(ctx context.Context, accountID, digID string, in S30Input) error {
        // ①resume_struct：段落切分（D1 定案算法；幂等键 dig_id——重跑整组重建）
        paras := BuildResumeStruct(in.Resume)
        if len(paras) == 0 {
                return rtErr("S30", "简历结构化切分为空（简历过短或全是空白）")
        }
        parasJSON, _ := json.Marshal(paras)

        // ②S30 调用（Lane=resume；出厂 workflow 为空，绑定走 admin——与 S11/S12 同道纪律）
        var out S30Output
        vars := map[string]string{
                "resume_struct": string(parasJSON),
                "fingerprint":   orJSONString(in.FingerprintJSON),
                "score_cards":   orJSONString(in.ScoreCardsJSON),
                "intent":        orText(in.Intent, "（未填写）"),
                "jd":            orText(in.JD, "（无 JD——通用模式评审）"),
                "prior":         orJSONString(in.PriorJSON),
        }
        if err := s.LLM.CompleteJSON(ctx, accountID, "S30", vars, &out); err != nil {
                return err
        }
        // ③结构级校验：不过 → 修复二发一次（带违规明细）；仍不过 → 整单失败（裸意见不得入账）
        drops, verr := ValidateS30(&out, paras)
        if verr != nil {
                var out2 S30Output
                if err2 := s.LLM.RegenerateJSON(ctx, accountID, "S30", vars, &out, verr.Error(), &out2); err2 != nil {
                        return fmt.Errorf("S30 校验不过且修复二发失败：%v（首轮：%v）", err2, verr)
                }
                out = out2
                drops, verr = ValidateS30(&out, paras)
                if verr != nil {
                        return fmt.Errorf("S30 二轮校验仍不过（拒收，不入账）：%v", verr)
                }
        }
        for _, d := range drops {
                log.Printf("[roundtable] 意见丢弃（P1 可辩护性高于数量）dig=%s %s", digID, d)
        }

        // ④权威落库（幂等：同 dig 整组重建）
        if err := s.persistS30(digID, accountID, &out, paras); err != nil {
                return err
        }
        log.Printf("[roundtable] S30 落库 dig=%s 意见 %d 条（丢弃 %d）时间轴 %d 事件",
                digID, len(NormalizeOpinions(&out)), len(drops), -1)
        return nil
}

// persistS30 落库：s30_json（重评存货）+ opinions + director 时间轴（canonical 全量，一次写入）
func (s *Service) persistS30(digID, accountID string, out *S30Output, paras []StructParagraph) error {
        now := time.Now().UTC().Format(time.RFC3339)
        raw, _ := json.Marshal(out)

        ops := ScopedOpinionIDs(NormalizeOpinions(out), digID)
        // executive 分歧检测（附录 B.5：分差 >8 保留并在 headline 注明——分歧是真实感）
        headline := divergenceNote(out)

        tx, err := s.DB.Begin()
        if err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        defer tx.Rollback()

        if _, err := tx.Exec(`UPDATE deep_digs SET s30_json=?, updated_at=? WHERE id=?`, string(raw), now, digID); err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        if _, err := tx.Exec(`DELETE FROM roundtable_opinions WHERE dig_id=?`, digID); err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        if _, err := tx.Exec(`DELETE FROM roundtable_events WHERE dig_id=?`, digID); err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        for _, op := range ops {
                tj := ""
                if op.Template != nil {
                        b, _ := json.Marshal(op.Template)
                        tj = string(b)
                }
                if _, err := tx.Exec(`INSERT INTO roundtable_opinions(id,dig_id,account_id,seq,role,type,dimension,content,evidence_quote,resume_line_ref,industry_band,impact,template_json,weight,status,created_at)
                        VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
                        op.ID, digID, accountID, op.Seq, op.Role, op.Type, op.Dimension, op.Content, op.EvidenceQuote, op.ResumeLineRef, op.IndustryBand, op.Impact, tj, WeightZero, StatusPending, now); err != nil {
                        return rtErr("INTERNAL", err.Error())
                }
        }

        // director 时间轴：seat 事件「已表态」徽章 pro 层携带 dimension_scores
        dimScores := map[string]map[string]float64{}
        for role, rr := range out.RoleReviews {
                if rr != nil && len(rr.DimensionScores) > 0 {
                        dimScores[role] = rr.DimensionScores
                }
        }
        tl := BuildTimeline(ops, headline, out.RoleReviews[RoleExecutive].Closing, dimScores, s.Params())
        for _, ev := range tl.Events {
                payload, _ := json.Marshal(ev)
                if _, err := tx.Exec(`INSERT INTO roundtable_events(dig_id,seq,kind,role,opinion_id,payload_json,created_at) VALUES(?,?,?,?,?,?,?)`,
                        digID, ev.Seq, ev.Kind, ev.Role, ev.OpinionID, string(payload), now); err != nil {
                        return rtErr("INTERNAL", err.Error())
                }
        }
        if err := tx.Commit(); err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        s.traceNote(digID, fmt.Sprintf("S30 落库：%d 意见 / %d 事件 / 总长 %.1fs", len(ops), len(tl.Events), float64(tl.TotalMs)/1000))
        return nil
}

// divergenceNote 高层与各角色维度分差 >8 → headline 注明「评审团存在分歧」（附录 B.5）
func divergenceNote(out *S30Output) string {
        exec := out.RoleReviews[RoleExecutive]
        if exec == nil {
                return out.Headline
        }
        diverged := false
        for role, rr := range out.RoleReviews {
                if role == RoleExecutive || rr == nil {
                        continue
                }
                for d, v := range rr.DimensionScores {
                        if e, ok := exec.DimensionScores[d]; ok && abs64(e-v) > 8 {
                                diverged = true
                        }
                }
        }
        if diverged && !strings.Contains(out.Headline, "分歧") {
                return out.Headline + "（评审团存在分歧）"
        }
        return out.Headline
}

func abs64(v float64) float64 {
        if v < 0 {
                return -v
        }
        return v
}

func orJSONString(s string) string {
        if strings.TrimSpace(s) == "" {
                return "（空）"
        }
        return s
}

func orText(s, fb string) string {
        if strings.TrimSpace(s) == "" {
                return fb
        }
        return s
}

func (s *Service) traceNote(digID, msg string) {
        // 轻量留痕：直接服务端日志（trace.Rec 归 deepdig 主动线管，此处不重复开账）
        log.Printf("[roundtable] dig=%s %s", digID, msg)
}

/* ---------- 意见交互记账（§5.6.3 / D2 / D3：op_ 前缀走维度展示账本，不影响简历总分） ---------- */

// OpUpdate 意见交互提交（InteractUpdate 契约扩展：五 status + reason；weight 服务端赋值不进请求体）
type OpUpdate struct {
        ID         string `json:"id"`
        Status     string `json:"status"`
        EditedText string `json:"edited_text,omitempty"`
        Reason     string `json:"reason,omitempty"`
}

// SubmitOpinion 意见卡交互提交：五 status 状态机 + sticky weight（单调不减红线 §5.6.1）。
// 返回维度展示账本对账口径（dimension_scores_display）。
func (s *Service) SubmitOpinion(accountID, digID string, u OpUpdate) error {
        switch u.Status {
        case StatusAccepted, StatusEdited, StatusRejected, StatusDeferred, StatusConverted:
        default:
                return rtErr("BAD_REQUEST", "非法状态："+u.Status)
        }
        // 归属校验
        var typ, curStatus string
        var curWeight int
        qerr := s.DB.QueryRow(`SELECT type, status, weight FROM roundtable_opinions WHERE id=? AND account_id=? AND dig_id=?`,
                u.ID, accountID, digID).Scan(&typ, &curStatus, &curWeight)
        if qerr == sql.ErrNoRows {
                return rtErr("NOT_FOUND", "评审意见不存在："+u.ID)
        }
        if qerr != nil {
                return rtErr("INTERNAL", qerr.Error())
        }
        // reason 必填门（rejected / converted）
        if (u.Status == StatusRejected || u.Status == StatusConverted) && strings.TrimSpace(u.Reason) == "" {
                return rtErr("BAD_REQUEST", "该操作需写一句理由（说不通/其实没那么稳）")
        }
        if u.Status == StatusEdited && strings.TrimSpace(u.EditedText) == "" {
                return rtErr("BAD_REQUEST", "编辑落地不能为空")
        }
        // 残留【】拦截在客户端（编辑器校验），服务端再兜一道
        if u.Status == StatusAccepted || u.Status == StatusEdited {
                if strings.Contains(u.EditedText, "【") {
                        return rtErr("BAD_REQUEST", "还有未填的空：删掉这段或填上它")
                }
        }
        // weight 赋值规则（§5.6.3 定案）
        var w int
        switch u.Status {
        case StatusAccepted:
                if typ == "disadvantage" {
                        w = WeightAdopt // 模板直落 / 填槽提交 +2（advantage 确认 = w=0）
                } else {
                        w = WeightZero
                }
        case StatusEdited:
                w = WeightEdit // 改写模板结构落地 +1
        default:
                w = WeightZero
        }
        // sticky max（D2/D3 落地：多次提交取正向峰值计 B_dim——display 单调不减的工程保证）
        if w < curWeight {
                w = curWeight
        }
        now := time.Now().UTC().Format(time.RFC3339)
        if _, err := s.DB.Exec(`UPDATE roundtable_opinions SET status=?, edited_text=?, reason=?, weight=?, processed_at=? WHERE id=? AND account_id=?`,
                u.Status, u.EditedText, u.Reason, w, now, u.ID, accountID); err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        return nil
}

// DimensionLedger 维度展示账本（§5.6.1：dim_raw + B_dim·n/(n+m)；B_dim 每维上限 +12）
type DimensionLedger struct {
        Dim      string  `json:"dimension"`
        Name     string  `json:"name"`
        Raw      float64 `json:"raw"`
        B        float64 `json:"b"`
        N        int     `json:"n"`
        Display  float64 `json:"display"`
        Free     bool    `json:"free"`
}

// DimensionState 维度展示账本（interact 回包 / minutes 组装同源）
func (s *Service) DimensionState(digID string) ([]DimensionLedger, error) {
        var s30Raw string
        if err := s.DB.QueryRow(`SELECT s30_json FROM deep_digs WHERE id=?`, digID).Scan(&s30Raw); err != nil {
                return nil, rtErr("INTERNAL", err.Error())
        }
        var out S30Output
        if err := json.Unmarshal([]byte(s30Raw), &out); err != nil {
                return nil, rtErr("INTERNAL", "S30 产物解析失败")
        }
        // dim_raw：全维取 executive（全视角）为基准，缺时回落其余角色
        raw := map[string]float64{}
        if exec := out.RoleReviews[RoleExecutive]; exec != nil {
                for d, v := range exec.DimensionScores {
                        raw[d] = v
                }
        }
        for d := range raw {
                if raw[d] == 0 {
                        for _, role := range RoleOrder {
                                if rr := out.RoleReviews[role]; rr != nil {
                                        if v, ok := rr.DimensionScores[d]; ok {
                                                raw[d] = v
                                                break
                                        }
                                }
                        }
                }
        }
        // B_dim / n：从意见交互列重算（幂等：当前表态即账本）
        rows, qerr := s.DB.Query(`SELECT dimension, weight, status FROM roundtable_opinions WHERE dig_id=?`, digID)
        if qerr != nil {
                return nil, rtErr("INTERNAL", qerr.Error())
        }
        defer rows.Close()
        bDim := map[string]float64{}
        nPos := map[string]int{}
        for rows.Next() {
                var dim, status string
                var w int
                _ = rows.Scan(&dim, &w, &status)
                if (status == StatusAccepted || status == StatusEdited) && w > 0 {
                        bDim[dim] += float64(w)
                        nPos[dim]++
                }
        }
        ledgers := make([]DimensionLedger, 0, 8)
        for _, d := range DimensionOrder {
                b := bDim[d]
                if b > 12 {
                        b = 12 // 每维上限 +12（§5.6.1）
                }
                ledgers = append(ledgers, DimensionLedger{
                        Dim: d, Name: DimensionName[d], Raw: raw[d], B: b, N: nPos[d],
                        Display: Round1(DimScoresDisplayB(raw[d], bDim[d], nPos[d])),
                        Free:    FreeDimension(d),
                })
        }
        return ledgers, nil
}

/* ---------- job 引擎（润色 S31 / 方向重评 S32 / 解锁重评——异步轮询 4s 模式） ---------- */

var jobMu sync.Mutex

// StartPolish 润色任务（S31；pro 权益）。scope = 段落 ID 列表（已编辑落地的段落）。
func (s *Service) StartPolish(accountID, digID string, scope []string) (string, error) {
        // v4.2 F12.2：空 scope 数组拒绝（400 INVALID_SCOPE——空数组不再被当作「全量」处理）
        if len(scope) == 0 {
                return "", rtErr("INVALID_SCOPE", "先在纪要里落地至少一段修改")
        }
        jobID, _ := newRTID("pol")
        now := time.Now().UTC().Format(time.RFC3339)
        sections, err := s.polishSections(digID, scope)
        if err != nil {
                return "", err
        }
        if len(sections) == 0 {
                return "", rtErr("BAD_REQUEST", "所选段落没有可润色内容（先在纪要里落地几条修改）")
        }
        sj, _ := json.Marshal(sections)
        if _, err := s.DB.Exec(`INSERT INTO roundtable_jobs(id,dig_id,account_id,kind,scope_json,state,created_at,updated_at) VALUES(?,?,?,?,?, 'running', ?, ?)`,
                jobID, digID, accountID, "polish", string(sj), now, now); err != nil {
                return "", rtErr("INTERNAL", err.Error())
        }
        go s.runPolish(accountID, digID, jobID, sections)
        return jobID, nil
}

// polishSections 组装润色输入：已编辑落地段落（意见卡 op_* 的 accepted/edited 落地文本 + 旧素材卡兜底）
func (s *Service) polishSections(digID string, scope []string) ([]map[string]string, error) {
        want := map[string]bool{}
        for _, id := range scope {
                want[id] = true
        }
        sections := []map[string]string{}
        rows, err := s.DB.Query(`SELECT resume_line_ref, status, edited_text FROM roundtable_opinions WHERE dig_id=? AND status IN ('accepted','edited')`, digID)
        if err != nil {
                return nil, rtErr("INTERNAL", err.Error())
        }
        defer rows.Close()
        for rows.Next() {
                var ref, status, edited string
                _ = rows.Scan(&ref, &status, &edited)
                if edited == "" {
                        continue
                }
                if len(want) > 0 && !want[ref] {
                        continue
                }
                sections = append(sections, map[string]string{"id": ref, "text": edited})
        }
        // 去重（同段落多意见取先落地一条）
        seen := map[string]bool{}
        dedup := sections[:0]
        for _, sec := range sections {
                if !seen[sec["id"]] {
                        seen[sec["id"]] = true
                        dedup = append(dedup, sec)
                }
        }
        return dedup, nil
}

// runPolish S31 后台执行：润色 + 事实守卫（编造事实的段落整段丢弃——P1 诚实红线）
func (s *Service) runPolish(accountID, digID, jobID string, sections []map[string]string) {
        ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "roundtable_polish", ID: jobID})
        sj, _ := json.Marshal(sections)
        var out S31Output
        if err := s.LLM.CompleteJSON(ctx, accountID, "S31", map[string]string{"sections": string(sj)}, &out); err != nil {
                s.jobFail(jobID, err.Error())
                return
        }
        // 事实守卫：polished_text 中的数字实体必须来自原文（QA 抽查的服务端防线）
        kept := out.Polished[:0]
        for _, p := range out.Polished {
                src := ""
                for _, sec := range sections {
                        if sec["id"] == p.SectionID {
                                src = sec["text"]
                                break
                        }
                }
                if src == "" {
                        continue
                }
                if !factsSubset(p.PolishedText, src) {
                        log.Printf("[roundtable] 润色事实守卫丢弃段落 job=%s sec=%s（出现原文不存在的数字实体）", jobID, p.SectionID)
                        continue
                }
                kept = append(kept, p)
        }
        out.Polished = kept
        raw, _ := json.Marshal(out)
        s.jobDone(jobID, string(raw))
}

// factsSubset 数字实体子集校验（S31 硬约束：润色不编造——polished 中的连续数字串须在原文出现）
func factsSubset(polished, src string) bool {
        pNums := digitRuns(polished)
        sNums := map[string]bool{}
        for _, n := range digitRuns(src) {
                sNums[n] = true
        }
        for _, n := range pNums {
                if !sNums[n] {
                        return false
                }
        }
        return true
}

func digitRuns(s string) []string {
        var out []string
        var cur strings.Builder
        for _, c := range s {
                if c >= '0' && c <= '9' || c == '.' && cur.Len() > 0 {
                        cur.WriteRune(c)
                        continue
                }
                if cur.Len() > 0 {
                        // 剥尾部孤立小数点
                        t := strings.TrimSuffix(cur.String(), ".")
                        if t != "" {
                                out = append(out, t)
                        }
                        cur.Reset()
                }
        }
        if cur.Len() > 0 {
                t := strings.TrimSuffix(cur.String(), ".")
                if t != "" {
                        out = append(out, t)
                }
        }
        return out
}

// StartDirection 方向重评任务（S32；pro 权益 + 30 份/月公平使用额度）。
func (s *Service) StartDirection(accountID, digID, directionTitle, snapshotFacts, mainDigest string) (string, error) {
        directionTitle = strings.TrimSpace(directionTitle)
        if directionTitle == "" {
                return "", rtErr("BAD_REQUEST", "direction_title 必填")
        }
        // 额度：本月方向 job 计数（公平使用 30 份/月，下月 1 日重置——QUOTA_EXCEEDED 文案全局统一）
        quota := s.Cfg.Server().DeepDig.Roundtable.DirectionQuotaMonthly
        monthStart := time.Now().UTC().Format("2006-01") + "-01T00:00:00Z"
        var used int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM roundtable_jobs WHERE account_id=? AND kind='direction' AND created_at >= ?`,
                accountID, monthStart).Scan(&used)
        if used >= quota {
                return "", rtErr("QUOTA_EXCEEDED",
                        fmt.Sprintf("本月方向额度已用完（%d 份），每月 1 日重置。如需更多，联系支持可申请提升。", quota))
        }
        // 同方向重跑：回传落库权重（§5.6.4 消除循环依赖——首跑不收，重跑回传）
        var priorWeights string
        _ = s.DB.QueryRow(`SELECT result_json FROM roundtable_jobs WHERE account_id=? AND dig_id=? AND kind='direction' AND direction_title=? AND state='done'
                ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, digID, directionTitle).Scan(&priorWeights)
        if priorWeights != "" {
                var prev S32Output
                if json.Unmarshal([]byte(priorWeights), &prev) == nil && len(prev.DirectionWeights) == 8 {
                        b, _ := json.Marshal(prev.DirectionWeights)
                        priorWeights = string(b)
                } else {
                        priorWeights = ""
                }
        } else {
                priorWeights = ""
        }
        jobID, _ := newRTID("dir")
        now := time.Now().UTC().Format(time.RFC3339)
        if _, err := s.DB.Exec(`INSERT INTO roundtable_jobs(id,dig_id,account_id,kind,direction_title,state,created_at,updated_at) VALUES(?,?,?,?,?, 'running', ?, ?)`,
                jobID, digID, accountID, "direction", directionTitle, now, now); err != nil {
                return "", rtErr("INTERNAL", err.Error())
        }
        go s.runDirection(accountID, digID, jobID, directionTitle, priorWeights, snapshotFacts, mainDigest)
        return jobID, nil
}

func (s *Service) runDirection(accountID, digID, jobID, directionTitle, priorWeights, snapshotFacts, mainDigest string) {
        ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "roundtable_direction", ID: jobID})
        if priorWeights == "" {
                priorWeights = "（首跑：由你生成）"
        }
        var out S32Output
        if err := s.LLM.CompleteJSON(ctx, accountID, "S32", map[string]string{
                "direction_title":       directionTitle,
                "direction_weights":     priorWeights,
                "frozen_snapshot_facts": snapshotFacts,
                "main_review_digest":    mainDigest,
        }, &out); err != nil {
                s.jobFail(jobID, err.Error())
                return
        }
        if verr := validateS32(&out); verr != nil {
                s.jobFail(jobID, verr.Error())
                return
        }
        raw, _ := json.Marshal(out)
        s.jobDone(jobID, string(raw))
}

func validateS32(out *S32Output) error {
        if len(out.DirectionWeights) != 8 {
                return rtErr("VALIDATE", "direction_weights 须 D1-D8 全 8 维")
        }
        for _, d := range DimensionOrder {
                w, ok := out.DirectionWeights[d]
                if !ok || w < 0.5 || w > 2.0 {
                        return rtErr("VALIDATE", "direction_weights " + d + " 越界 [0.5, 2.0]")
                }
        }
        if len(out.DimensionScores) != 8 {
                return rtErr("VALIDATE", "dimension_scores 须全 8 维")
        }
        if len(out.TopFocus) == 0 || len(out.TopFocus) > 2 {
                return rtErr("VALIDATE", "top_focus 须 Top2 维度")
        }
        for _, dop := range out.DeltaOpinions {
                switch dop.Relation {
                case "reversed", "new", "stronger", "weaker":
                default:
                        return rtErr("VALIDATE", "delta_opinions.relation 非法：" + dop.Relation)
                }
        }
        return nil
}

// JobStatus job 状态/结果查询（polish ?task_id= / direction ?direction_title= 或 ?task_id=）
func (s *Service) JobStatus(accountID, taskID, directionTitle string) (map[string]any, error) {
        var jobID, kind, state, resultRaw, errCol, digID string
        var qerr error
        if taskID != "" {
                qerr = s.DB.QueryRow(`SELECT id, kind, state, COALESCE(result_json,''), COALESCE(error,''), dig_id FROM roundtable_jobs WHERE id=? AND account_id=?`, taskID, accountID).
                        Scan(&jobID, &kind, &state, &resultRaw, &errCol, &digID)
        } else {
                qerr = s.DB.QueryRow(`SELECT id, kind, state, COALESCE(result_json,''), COALESCE(error,''), dig_id FROM roundtable_jobs WHERE account_id=? AND kind='direction' AND direction_title=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, directionTitle).
                        Scan(&jobID, &kind, &state, &resultRaw, &errCol, &digID)
        }
        if qerr == sql.ErrNoRows {
                return nil, rtErr("NOT_FOUND", "任务不存在")
        }
        if qerr != nil {
                return nil, rtErr("INTERNAL", qerr.Error())
        }
        out := map[string]any{"task_id": jobID, "kind": kind, "state": state, "dig_id": digID}
        if errCol != "" {
                out["error"] = errCol
        }
        if resultRaw != "" {
                var payload any
                if json.Unmarshal([]byte(resultRaw), &payload) == nil {
                        out["result"] = payload
                }
        }
        return out, nil
}

func (s *Service) jobFail(jobID, msg string) {
        _, _ = s.DB.Exec(`UPDATE roundtable_jobs SET state='failed', error=?, updated_at=? WHERE id=?`,
                msg, time.Now().UTC().Format(time.RFC3339), jobID)
}

func (s *Service) jobDone(jobID, resultJSON string) {
        _, _ = s.DB.Exec(`UPDATE roundtable_jobs SET state='done', result_json=?, updated_at=? WHERE id=?`,
                resultJSON, time.Now().UTC().Format(time.RFC3339), jobID)
}

/* ---------- 埋点通道（§5.10：批量上报、失败静默丢弃、永不阻塞主流程） ---------- */

// AnalyticsBatch 批量上报（客户端 30s 或 20 条批量；单批上限 40 条防滥用）
func (s *Service) AnalyticsBatch(events []map[string]any) int {
        if len(events) > 40 {
                events = events[:40]
        }
        stored := 0
        now := time.Now().UTC().Format(time.RFC3339)
        for _, e := range events {
                name, _ := e["event_name"].(string)
                if name == "" {
                        continue
                }
                digID, _ := e["dig_id"].(string)
                role, _ := e["role"].(string)
                payload, _ := json.Marshal(e["payload"])
                if _, err := s.DB.Exec(`INSERT INTO analytics_events(event_name,dig_id,role,payload_json,created_at) VALUES(?,?,?,?,?)`,
                        name, digID, role, string(payload), now); err == nil {
                        stored++
                } // 失败静默丢弃——埋点永不阻塞主流程
        }
        return stored
}

/* ---------- 内部 ---------- */

func newRTID(prefix string) (string, error) {
        id := trace.NewID()
        if id == "" {
                return prefix + fmt.Sprintf("%d", time.Now().UnixNano()), nil
        }
        return prefix + "_" + id, nil
}

// MainDigest 主评审意见摘要（S32 输入）：headline + 各角色 top 意见截断
func (s *Service) MainDigest(digID string) (string, error) {
        var s30Raw string
        if err := s.DB.QueryRow(`SELECT COALESCE(s30_json,'') FROM deep_digs WHERE id=?`, digID).Scan(&s30Raw); err != nil {
                return "", rtErr("INTERNAL", err.Error())
        }
        if s30Raw == "" {
                return "（主评审尚未完成）", nil
        }
        var out S30Output
        if json.Unmarshal([]byte(s30Raw), &out) != nil {
                return "", rtErr("INTERNAL", "S30 产物解析失败")
        }
        var b strings.Builder
        b.WriteString("headline：" + out.Headline + "\n")
        for _, role := range RoleOrder {
                rr := out.RoleReviews[role]
                if rr == nil || len(rr.Opinions) == 0 {
                        continue
                }
                sortOpinions(rr.Opinions)
                b.WriteString(RoleShort[role] + "：" + TruncateContent(rr.Opinions[0].Content) + "\n")
        }
        return b.String(), nil
}

/* ---------- 解锁重评（§5.7：购买成功 → 对最新 FreezeSnapshot 重跑 S30 三付费角色段） ---------- */

// StartRereview 解锁重评 job（purchase 成功回调触发；仅 .roundtableRole 来源自动播续评）。
// D4 双阶段：阶段一 tier 立即生效（原 S30 存货只读可见——iOS 端实现）；阶段二本 job。
// v4.2 F1（P0-1）：重评输入 = AssembleEditedResume 的织入修订稿（原文 + 圆桌意见管线已落地编辑），
// 落库 eval_input_text + eval_input_snapshot_hash + applied_op_ids；零编辑（织入结果与原文一致）
// → 直接揭示原 S30 存货（响应标记 reused_inventory: true，不重跑——D4 定案）。
// 重评失败状态机沿用 §5.7：自动重试 RereviewRetryMax 次 → 仍失败 → 纪要页常驻重试卡（tier 不回滚）。
func (s *Service) StartRereview(accountID, digID string) (string, error) {
        // 织入：原始简历文本 + 圆桌意见管线已落地编辑（F1 裁决）
        er, aerr := s.AssembleEditedResume(digID)
        if aerr != nil {
                return "", aerr
        }
        appliedJSON := "[]"
        if len(er.AppliedIDs) > 0 {
                if b, merr := json.Marshal(er.AppliedIDs); merr == nil {
                        appliedJSON = string(b)
                }
        }
        jobID, _ := newRTID("rrv")
        now := time.Now().UTC().Format(time.RFC3339)
        kind := "rereview_zero_edit"
        if er.Edited {
                kind = "rereview"
        }
        if _, err := s.DB.Exec(`INSERT INTO roundtable_jobs(id,dig_id,account_id,kind,state,eval_input_text,eval_input_snapshot_hash,applied_op_ids,created_at,updated_at)
                VALUES(?,?,?,?, 'running', ?, ?, ?, ?, ?)`,
                jobID, digID, accountID, kind, er.Text, er.Hash, appliedJSON, now, now); err != nil {
                return "", rtErr("INTERNAL", err.Error())
        }
        go s.runRereview(accountID, digID, jobID, kind)
        return jobID, nil
}

// runRereview S30 参数化重入（只生成三付费角色段）；失败自动重试（RereviewRetryMax）。
func (s *Service) runRereview(accountID, digID, jobID, kind string) {
        maxRetry := s.Cfg.Server().DeepDig.Roundtable.RereviewRetryMax
        for attempt := 0; attempt <= maxRetry; attempt++ {
                err := s.attemptRereview(accountID, digID, jobID, kind)
                if err == nil {
                        if kind == "rereview_zero_edit" {
                                // F1.4：零编辑 → 直接揭示原 S30 存货（teaser 兑现；不产生新 LLM 调用计费事件）
                                s.jobDone(jobID, `{"rereview":"done","reused_inventory":true}`)
                        } else {
                                s.jobDone(jobID, `{"rereview":"done","reused_inventory":false}`)
                        }
                        return
                }
                log.Printf("[roundtable] 解锁重评第 %d 次尝试失败 job=%s：%v", attempt+1, jobID, err)
                if attempt == maxRetry {
                        s.jobFail(jobID, "续评未完成，点击重试（tier 已生效，购买不白花）："+err.Error())
                        return
                }
                time.Sleep(2 * time.Second)
        }
}

// attemptRereview 单次重评尝试：S30 重跑（编辑后织入快照——F1）→ 付费角色段新意见落库 + reveal 事件追加。
// 所见即所存：旧回合存货不删不替（D4「第二回合」分区——新旧共存；旧数据实录永久可查）。
func (s *Service) attemptRereview(accountID, digID, jobID, kind string) error {
        if kind == "rereview_zero_edit" {
                // 零编辑：直接揭示原 S30 存货（teaser 兑现；tier 已生效——可见性由组装层 tier 判定自动解锁）
                return nil
        }
        // F1（P0-1）：重评输入 = 织入修订稿（job 行落库的 eval_input_text；缺行时现算回退）
        var evalInput string
        if qerr := s.DB.QueryRow(`SELECT COALESCE(eval_input_text,'') FROM roundtable_jobs WHERE id=?`, jobID).Scan(&evalInput); qerr != nil || strings.TrimSpace(evalInput) == "" {
                er, aerr := s.AssembleEditedResume(digID)
                if aerr != nil {
                        return aerr
                }
                evalInput = er.Text
        }
        paras := BuildResumeStruct(evalInput)
        if len(paras) == 0 {
                return rtErr("S30", "简历结构化切分为空")
        }
        // F1：prior 如实描述织入事实（旧版 :772 的「基于用户已落地修改的最新快照」占位注释与事实不符——已修正）
        var appliedRaw, snapHash string
        _ = s.DB.QueryRow(`SELECT COALESCE(applied_op_ids,'[]'), COALESCE(eval_input_snapshot_hash,'') FROM roundtable_jobs WHERE id=?`, jobID).Scan(&appliedRaw, &snapHash)
        var appliedList []string
        _ = json.Unmarshal([]byte(appliedRaw), &appliedList)
        priorNote := fmt.Sprintf("重评输入为用户已落地修改的织入修订稿（快照哈希 %s，已应用 %d 条意见编辑；基于这份修订稿重新评议三付费角色段）", snapHash, len(appliedList))
        parasJSON, _ := json.Marshal(paras)
        vars := map[string]string{
                "resume_struct": string(parasJSON),
                "fingerprint":   "（重评：沿用首轮指纹）",
                "score_cards":   "（重评：沿用首轮双基准分卡）",
                "intent":        "（未填写）",
                "jd":            "（无 JD——通用模式评审）",
                "prior":         priorNote,
        }
        var out S30Output
        ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "roundtable_rereview", ID: jobID})
        if err := s.LLM.CompleteJSON(ctx, accountID, "S30", vars, &out); err != nil {
                return err
        }
        // 校验（三角色段；免费角色段空校验跳过——只重跑付费段）
        if verr := validateRereview(&out, paras); verr != nil {
                var out2 S30Output
                if err2 := s.LLM.RegenerateJSON(ctx, accountID, "S30", vars, &out, verr.Error(), &out2); err2 != nil {
                        return fmt.Errorf("重评校验不过且修复二发失败：%v（首轮：%v）", err2, verr)
                }
                out = out2
                if verr2 := validateRereview(&out, paras); verr2 != nil {
                        return fmt.Errorf("重评二轮校验仍不过：%v", verr2)
                }
        }
        // 落库：付费角色新意见（dop_ 前缀区分第二回合）+ reveal 事件追加（时间轴续接）
        return s.persistRereview(digID, accountID, &out, paras)
}

// validateRereview 重评校验（三付费角色段；意见数下限放宽——重评只要求质量不要求条数区间）
func validateRereview(out *S30Output, paras []StructParagraph) error {
        if out.RoleReviews == nil {
                return rtErr("VALIDATE", "role_reviews 缺失")
        }
        paidRoles := []string{RoleJuniorInterviewer, RoleHiringManager, RoleExecutive}
        for _, role := range paidRoles {
                rr, ok := out.RoleReviews[role]
                if !ok || rr == nil {
                        return rtErr("VALIDATE", "重评缺角色段：" + role)
                }
                for _, op := range rr.Opinions {
                        if why := validateOpinion(role, op, paras); why != "" {
                                // 条目级：丢弃 + 告警（不整单失败——宁缺毋假同款纪律）
                                log.Printf("[roundtable] 重评意见丢弃 dig=%s %s/%s: %s", "rereview", role, op.ID, why)
                        }
                }
        }
        if strings.TrimSpace(out.Headline) == "" {
                return rtErr("VALIDATE", "headline 为空")
        }
        return nil
}

// persistRereview 第二回合落库：dop_ 前缀意见（不删旧回合）+ reveal 事件追加（verdict 重发）。
// paras 透传证据双闸（与 attemptRereview 同源切分——nil 会让 ParagraphTextByID 必败丢弃全部意见）。
func (s *Service) persistRereview(digID, accountID string, out *S30Output, paras []StructParagraph) error {
        now := time.Now().UTC().Format(time.RFC3339)
        tx, err := s.DB.Begin()
        if err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        defer tx.Rollback()

        // 追加事件 seq = 当前 max(seq) 续接
        var maxSeq int
        _ = tx.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM roundtable_events WHERE dig_id=?`, digID).Scan(&maxSeq)

        paidRoles := []string{RoleJuniorInterviewer, RoleHiringManager, RoleExecutive}
        t := 0
        for _, role := range paidRoles {
                rr := out.RoleReviews[role]
                if rr == nil {
                        continue
                }
                ops := rr.Opinions
                sortOpinions(ops)
                for i, op := range ops {
                        if why := validateOpinion(role, op, paras); why != "" {
                                continue // 双闸不过丢弃（宁缺毋假）
                        }
                        // 第二回合意见：dop_ 前缀 + 独立编号
                        newID := "dop_" + digID[len(digID)-8:] + "_" + op.ID
                        tj := ""
                        if op.Template != nil {
                                b, _ := json.Marshal(op.Template)
                                tj = string(b)
                        }
                        if _, err := tx.Exec(`INSERT OR IGNORE INTO roundtable_opinions(id,dig_id,account_id,seq,role,type,dimension,content,evidence_quote,resume_line_ref,industry_band,impact,template_json,weight,status,created_at)
                                VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
                                newID, digID, accountID, i+1, role, op.Type, op.Dimension, op.Content, op.EvidenceQuote, op.ResumeLineRef, op.IndustryBand, op.Impact, tj, WeightZero, StatusPending, now); err != nil {
                                return rtErr("INTERNAL", err.Error())
                        }
                        maxSeq++
                        ev := StreamEvent{Seq: maxSeq, TMs: 0, Kind: EventReveal, Role: role, OpinionID: newID, Content: op.Content, Dimension: op.Dimension, Impact: op.Impact}
                        payload, _ := json.Marshal(ev)
                        if _, err := tx.Exec(`INSERT INTO roundtable_events(dig_id,seq,kind,role,opinion_id,payload_json,created_at) VALUES(?,?,?,?,?,?,?)`,
                                digID, maxSeq, ev.Kind, ev.Role, ev.OpinionID, string(payload), now); err != nil {
                                return rtErr("INTERNAL", err.Error())
                        }
                        t++
                }
        }
        // verdict 重发（第二回合收束）
        maxSeq++
        ev := StreamEvent{Seq: maxSeq, Kind: EventVerdict, Headline: out.Headline, Closing: out.RoleReviews[RoleExecutive].Closing}
        payload, _ := json.Marshal(ev)
        if _, err := tx.Exec(`INSERT INTO roundtable_events(dig_id,seq,kind,role,opinion_id,payload_json,created_at) VALUES(?,?,?,?,?,?,?)`,
                digID, maxSeq, ev.Kind, "", "", string(payload), now); err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        if err := tx.Commit(); err != nil {
                return rtErr("INTERNAL", err.Error())
        }
        log.Printf("[roundtable] 第二回合落库 dig=%s：追加 %d 条付费意见 + verdict", digID, t)
        return nil
}

// TierOf v4.0：账号 tier 判定（interact 回包裁剪用；与 commerce.View 同口径——
// pro 行 active 且未过期即 pro；否则 free。deepdig 侧经此委托避免包环）。
func (s *Service) TierOf(accountID string) string {
        var n int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND active=1 AND
                (sku LIKE 'pro%' OR sku='pro_legacy_grant_30d') AND (expires_at IS NULL OR expires_at > ?)`,
                accountID, time.Now().UTC().Format(time.RFC3339)).Scan(&n)
        if n > 0 {
                return "pro"
        }
        return "free"
}
