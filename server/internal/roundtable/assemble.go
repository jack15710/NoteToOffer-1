// assemble.go — 直播视图（GET roundtable?cursor=）与会议纪要（minutes）组装。
//
// 可见性铁律（§5.3 / §10.4，商业红线）：free 账号的 HTTP 响应里永远不出现付费角色的
// 完整意见文本与 D4-D8 任何数值——裁剪全部在本层完成（DB 存权威全量；entitlement
// 在响应组装层强制，非客户端遮挡）。豁免清单：headline / closing_statement（全场仪式
// 收束，不含逐维分值）、truncated / count 事件（截断本义）、付费概要 {count, dimensions, teaser}。
package roundtable

import (
        "database/sql"
        "encoding/json"
        "strings"
        "time"
)

// LiveView 直播事件流（§5.4 契约：events/seats/finished/cursor_max/headline + closed 扩展）
//
// 节奏释放模型（回放语义）：director 时间轴在 S30 完成时一次性权威落库（t_ms 相对
// roundtable_started_at）；本端点按墙钟只下发 t_ms ≤ 已流逝时长的事件——客户端 1s 轮询
// 取增量，视觉即「直播」。S30 生成期间下发防冻心跳（瞬态 seat 事件，不入库不进实录：
// 心跳是座位状态指示，非评议内容——P3「播出内容必归档」指意见与宣判）。
func (s *Service) LiveView(accountID, digID, tier string, cursor int) (map[string]any, error) {
        var state, startedAt, s30Raw string
        err := s.DB.QueryRow(`SELECT state, COALESCE(roundtable_started_at,''), COALESCE(s30_json,'') FROM deep_digs WHERE id=? AND account_id=?`,
                digID, accountID).Scan(&state, &startedAt, &s30Raw)
        if err == sql.ErrNoRows {
                return nil, rtErr("NOT_FOUND", "深挖单不存在")
        }
        if err != nil {
                return nil, rtErr("INTERNAL", err.Error())
        }
        if startedAt == "" {
                // §5.9：直播端点在 S30 未开始时被调用（fire1 未完成——客户端显示开场/等待态）
                return nil, rtErr("ROUNDTABLE_NOT_READY", "评审尚未开始，请稍后再试")
        }
        start, perr := time.Parse(time.RFC3339, startedAt)
        if perr != nil {
                return nil, rtErr("INTERNAL", "roundtable_started_at 解析失败")
        }
        elapsedMs := int(time.Since(start).Milliseconds())
        p := s.Params()
        free := tier == "free"

        seats := func() []map[string]any {
                out := make([]map[string]any, 0, len(RoleOrder))
                for _, role := range RoleOrder {
                        out = append(out, map[string]any{"role": role, "state": SeatEmpty})
                }
                return out
        }

        // —— 阶段一：S30 生成中（防冻心跳：每 HeartbeatMs 一条，按流水线序轮转「正在形成意见」的角色）——
        if s30Raw == "" {
                hbMs := p.HeartbeatMs
                if hbMs <= 0 {
                        hbMs = 3000
                }
                idx := (elapsedMs / hbMs) % len(RoleOrder)
                role := RoleOrder[idx]
                hb := StreamEvent{
                        Seq: 0, TMs: elapsedMs, Kind: EventSeat, Role: role, State: SeatSpeaking,
                        Content: HeartbeatEventText(role),
                }
                evts := []map[string]any{eventJSON(hb)}
                ss := seats()
                for i := range ss {
                        if ss[i]["role"] == role {
                                ss[i]["state"] = SeatSpeaking
                        } else {
                                ss[i]["state"] = SeatSeated
                        }
                }
                closed := elapsedMs > p.MaxMs // 强制收束（「评议段落已收束」——诚实优先，禁止「纪要已就绪」）
                return map[string]any{
                        "events": evts, "seats": ss, "finished": false, "cursor_max": cursor,
                        "headline": nil, "closed": closed, "heartbeat": true,
                        "rt_live_enabled": s.Cfg.Server().DeepDig.Roundtable.RtLiveEnabled,
                }, nil
        }

        // —— 阶段二：时间轴回放（权威事件按墙钟释放）——
        // v4.2 F5：免费流重定时发生在本组装层（DB/导演层永存 pro 全量权威时间轴——不变量不动）：
        // 付费座位段按截断句实际 dwell + gap ≤ 8s 重标 t_ms + 迭代式降条至 [75s,110s] 区间。
        all, err := s.loadEvents(digID)
        if err != nil {
                return nil, err
        }
        if free {
                all = transformFreeStream(s, digID, all)
                all = retimeFreeStream(all, p)
                // F4：pro 窗口内 reveal 置位（免费层不置——免费层看到的本就只有免费角色与截断钩子）
        } else {
                s.markRevealedPersist(digID)
        }
        visible := []StreamEvent{}
        cursorMax := cursor
        var headlineStr *string
        for _, ev := range all {
                if ev.TMs <= elapsedMs || closedForce(elapsedMs, p) {
                        if ev.Seq > cursorMax {
                                cursorMax = ev.Seq
                        }
                        if ev.Seq > cursor {
                                visible = append(visible, ev)
                        }
                        if ev.Kind == EventVerdict {
                                h := ev.Headline
                                headlineStr = &h
                        }
                }
        }
        // 座位状态（按已释放事件推导）
        seatMap := SeatsFromEvents(filterTMs(all, elapsedMs, p))
        ss := make([]map[string]any, 0, len(RoleOrder))
        for _, role := range RoleOrder {
                entry := map[string]any{"role": role, "state": seatMap[role]}
                ss = append(ss, entry)
        }
        // free 层裁剪（§5.4 定案：seat 事件/seats 摘要剔除 dimension_scores——锁住卖的分数不从座位漏）
        if !free {
                dimScores := s.seatDimScores(digID)
                for _, entry := range ss {
                        if entry["state"] == SeatVerdictDone {
                                if ds, ok := dimScores[entry["role"].(string)]; ok && len(ds) > 0 {
                                        entry["dimension_scores"] = ds
                                }
                        }
                }
        }

        // 输出事件（free 层变换已在 transformFreeStream 完成：付费角色 1 条 truncated + count、
        // 免费角色 140 字上限、seat 事件剔除 dimension_scores；此处仅按 cursor 过滤）
        outEvents := make([]map[string]any, 0, len(visible)*2)
        for _, ev := range visible {
                outEvents = append(outEvents, eventJSON(ev))
        }
        var headline any
        if headlineStr != nil {
                headline = *headlineStr
        }
        return map[string]any{
                "events": outEvents, "seats": ss, "finished": state == "reported",
                "cursor_max": cursorMax, "headline": headline,
                "closed": elapsedMs > p.MaxMs && state != "reported",
                "rt_live_enabled": s.Cfg.Server().DeepDig.Roundtable.RtLiveEnabled,
        }, nil
}

// closedForce 强制收束判定：墙钟超硬封顶后，未释放事件一次性放行（「评议段落已收束」——
// 客户端显示收束态并 1s 轮询至 finished；verdict 若已生成照常补发）
func closedForce(elapsedMs int, p DirectorParams) bool {
        return elapsedMs > p.MaxMs
}

func filterTMs(all []StreamEvent, elapsedMs int, p DirectorParams) []StreamEvent {
        out := make([]StreamEvent, 0, len(all))
        for _, ev := range all {
                if ev.TMs <= elapsedMs || closedForce(elapsedMs, p) {
                        out = append(out, ev)
                }
        }
        return out
}

// loadEvents 权威事件装载（payload_json 反序列化，seq 升序）
func (s *Service) loadEvents(digID string) ([]StreamEvent, error) {
        rows, err := s.DB.Query(`SELECT payload_json FROM roundtable_events WHERE dig_id=? ORDER BY seq ASC`, digID)
        if err != nil {
                return nil, rtErr("INTERNAL", err.Error())
        }
        defer rows.Close()
        var out []StreamEvent
        for rows.Next() {
                var raw string
                _ = rows.Scan(&raw)
                var ev StreamEvent
                if json.Unmarshal([]byte(raw), &ev) == nil {
                        out = append(out, ev)
                }
        }
        return out, nil
}

// seatDimScores 已表态徽章 pro 层数据（从 s30_json 角色维度分）
func (s *Service) seatDimScores(digID string) map[string]map[string]float64 {
        var s30Raw string
        _ = s.DB.QueryRow(`SELECT COALESCE(s30_json,'') FROM deep_digs WHERE id=?`, digID).Scan(&s30Raw)
        if s30Raw == "" {
                return nil
        }
        var out S30Output
        if json.Unmarshal([]byte(s30Raw), &out) != nil {
                return nil
        }
        m := map[string]map[string]float64{}
        for role, rr := range out.RoleReviews {
                if rr != nil && len(rr.DimensionScores) > 0 {
                        m[role] = rr.DimensionScores
                }
        }
        return m
}

// roleOpinionCount 该角色意见总数（count 事件如实报数——§5.3；nil DB 容错=0 供纯函数测试）
func (s *Service) roleOpinionCount(digID, role string) int {
        if s == nil || s.DB == nil {
                return 0
        }
        var n int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM roundtable_opinions WHERE dig_id=? AND role=?`, digID, role).Scan(&n)
        return n
}

func eventJSON(ev StreamEvent) map[string]any {
        b, _ := json.Marshal(ev)
        var m map[string]any
        _ = json.Unmarshal(b, &m)
        return m
}

/* ---------- 会议纪要（§5.4 minutes 端点组装） ---------- */

// MinutesView 会议纪要结构：headline/closing 常驻结论卡 + 座位分组意见 + 维度账本 + 最狠三条。
// free 层：免费角色意见全量（含模板）；付费角色仅 {count, dimensions, teaser} 概要；
// industry_bands 与 dimension 账本仅 D1-D3（§5.7 免费界线 = 行业基准带 D1-D3 可见）。
// v4.2 F2-server：响应新增 second_round 分区（dop_ 意见 + eval_input_snapshot_hash + based_on）；
// 存量第一回合组标记 based_on: "original"（角标「基于你修改前的版本」；二回合组「基于你的修改稿」）。
// v4.2 F4：revealed_persist 置位的意见永不出锁概要（grandfather——已看过的不再锁回）。
func (s *Service) MinutesView(accountID, digID, tier string) (map[string]any, error) {
        var state, s30Raw, startedAt string
        err := s.DB.QueryRow(`SELECT state, COALESCE(s30_json,''), COALESCE(roundtable_started_at,'') FROM deep_digs WHERE id=? AND account_id=?`,
                digID, accountID).Scan(&state, &s30Raw, &startedAt)
        if err == sql.ErrNoRows {
                return nil, rtErr("NOT_FOUND", "深挖单不存在")
        }
        if err != nil {
                return nil, rtErr("INTERNAL", err.Error())
        }
        if s30Raw == "" {
                return nil, rtErr("ROUNDTABLE_NOT_READY", "本次评议尚未完成")
        }
        var out S30Output
        if err := json.Unmarshal([]byte(s30Raw), &out); err != nil {
                return nil, rtErr("INTERNAL", "S30 产物解析失败")
        }
        free := tier == "free"

        ops := s.loadOpinions(digID) // 含交互列（status/edited_text/reason + revealed_persist）

        // F4 grandfather：pro 窗口内 reveal 置位（幂等——免费层不置位；置位不回退）
        if !free {
                s.markRevealedPersist(digID)
        }

        // F2-server：第一/第二回合分区（dop_ 前缀 = 第二回合续评存货）
        firstOps := make([]Opinion, 0, len(ops))
        var secondOps []Opinion
        for _, op := range ops {
                if strings.HasPrefix(op.ID, "dop_") {
                        secondOps = append(secondOps, op)
                } else {
                        firstOps = append(firstOps, op)
                }
        }

        // 维度展示账本（§5.6.1 四件套精神镜像：_display 优先；free 层仅 D1-D3）
        ledgers, _ := s.DimensionState(digID)
        dimOut := []map[string]any{}
        for _, l := range ledgers {
                if free && !l.Free {
                        continue // §10.4：free 层响应中 D4-D8 无任何数值
                }
                dimOut = append(dimOut, map[string]any{
                        "dimension": l.Dim, "name": l.Name, "raw": l.Raw,
                        "b": l.B, "n": l.N, "display": l.Display, "free": l.Free,
                })
        }

        // industry_bands（free → D1-D3）
        bands := map[string]any{}
        for _, d := range DimensionOrder {
                if free && !FreeDimension(d) {
                        continue
                }
                if b := out.IndustryBands[d]; b != nil {
                        bands[d] = map[string]any{"band": b.Band, "range": b.Range, "name": DimensionName[d]}
                }
        }

        // 座位分组意见（组内 impact 降序、disadvantage 优先——§6.3；v4.2：仅第一回合存货）
        byRole := map[string][]Opinion{}
        for _, op := range firstOps {
                byRole[op.Role] = append(byRole[op.Role], op)
        }
        rolesOut := []map[string]any{}
        var hottest []map[string]any
        for _, role := range RoleOrder {
                rops := byRole[role]
                sortOpinions(rops)
                entry := map[string]any{
                        "role": role, "title": RoleTitle[role], "short": RoleShort[role],
                        "dimensions": RoleDimensions[role], "count": len(rops),
                        "color": RoleColorToken[role], "free": FreeRoles[role],
                        "based_on": "original", // v4.2 F2：存量第一回合（角标「基于你修改前的版本」）
                        "round": 1,
                }
                // 处理进度
                processed := 0
                for _, op := range rops {
                        if op.Status != StatusPending {
                                processed++
                        }
                }
                entry["processed"] = processed
                revealedCount := 0
                for _, op := range rops {
                        if op.RevealedPersist {
                                revealedCount++
                        }
                }
                if FreeRoles[role] || !free {
                        // 意见全量（含模板 + 交互状态）
                        list := make([]map[string]any, 0, len(rops))
                        for _, op := range rops {
                                list = append(list, opinionJSON(op))
                                if op.Type == "disadvantage" {
                                        h := map[string]any{"role": role, "opinion_id": op.ID, "dimension": op.Dimension, "impact": op.Impact, "locked": false}
                                        if free || !IsPaidRole(role) {
                                                h["teaser"] = TruncateContent(op.Content)
                                        }
                                        hottest = append(hottest, h)
                                }
                        }
                        entry["opinions"] = list
                        if rr := out.RoleReviews[role]; rr != nil {
                                dims := map[string]float64{}
                                for _, d := range RoleDimensions[role] {
                                        if free && !FreeDimension(d) {
                                                continue
                                        }
                                        if v, ok := rr.DimensionScores[d]; ok {
                                                dims[d] = v
                                        }
                                }
                                if len(dims) > 0 {
                                        entry["dimension_scores"] = dims
                                }
                        }
                } else if revealedCount > 0 {
                        // v4.2 F4 grandfather：已 reveal 的付费意见永不出锁概要（到期不回收）；未见的照常裁剪
                        list := make([]map[string]any, 0, revealedCount)
                        var lockedTeaser string
                        for _, op := range rops {
                                if op.RevealedPersist {
                                        list = append(list, opinionJSON(op))
                                        if op.Type == "disadvantage" {
                                                hottest = append(hottest, map[string]any{"role": role, "opinion_id": op.ID, "dimension": op.Dimension, "impact": op.Impact, "locked": false, "teaser": TruncateContent(op.Content)})
                                        }
                                } else if lockedTeaser == "" {
                                        lockedTeaser = TruncateContent(op.Content)
                                }
                        }
                        entry["opinions"] = list
                        entry["locked_count"] = len(rops) - len(list)
                        if lockedTeaser != "" {
                                entry["teaser"] = lockedTeaser
                        }
                        if rr := out.RoleReviews[role]; rr != nil {
                                dims := map[string]float64{}
                                for _, d := range RoleDimensions[role] {
                                        if FreeDimension(d) {
                                                if v, ok := rr.DimensionScores[d]; ok {
                                                        dims[d] = v
                                                }
                                        }
                                }
                                if len(dims) > 0 {
                                        entry["dimension_scores"] = dims
                                }
                        }
                } else {
                        // 付费角色 free 概要：{count, dimensions, teaser}——决策层意见往往最狠，明写不藏
                        if len(rops) > 0 {
                                entry["teaser"] = TruncateContent(rops[0].Content)
                        }
                        hottest = append(hottest, map[string]any{
                                "role": role, "dimension": rops[0].Dimension, "impact": rops[0].Impact, "locked": true,
                        })
                        if len(rops) > 0 {
                                hottest[len(hottest)-1]["teaser"] = TruncateContent(rops[0].Content)
                        }
                }
                rolesOut = append(rolesOut, entry)
        }
        // 最狠三条：跨角色高 impact disadvantage Top3（impact 降序）
        sortHottest(hottest)
        if len(hottest) > 3 {
                hottest = hottest[:3]
        }

        // 实录引用计数（回放入口在直播端点；此处给统计）
        evs, _ := s.loadEvents(digID)

        // v4.2 F2-server：第二回合分区（dop_ 续评存货；based_on=snapshot 织入修订稿）
        secondRound := s.secondRoundView(digID, secondOps, free)

        res := map[string]any{
                "dig_id":            digID,
                "state":             state,
                "headline":          out.Headline,
                "closing_statement": out.RoleReviews[RoleExecutive].Closing,
                "roles":             rolesOut,
                "second_round":      secondRound,
                "industry_bands":    bands,
                "dimension_ledgers": dimOut,
                "hottest":           hottest,
                "events_total":      len(evs),
                "finished":          state == "reported",
                "rt_live_enabled":   s.Cfg.Server().DeepDig.Roundtable.RtLiveEnabled,
        }
        return res, nil
}

// secondRoundView 第二回合分区组装（F2-server）：items = dop_ 意见（每条带「较上一回合」差值标记）、
// eval_input_snapshot_hash（最新完成重评的织入快照哈希）、based_on: "snapshot"。
// 可见性同 F4：free 层仅 revealed_persist 意见全量 + locked_count；pro 全量。
func (s *Service) secondRoundView(digID string, secondOps []Opinion, free bool) map[string]any {
        out := map[string]any{"exists": len(secondOps) > 0, "based_on": "snapshot", "items": []map[string]any{}}
        if len(secondOps) == 0 {
                return out
        }
        var snapHash string
        _ = s.DB.QueryRow(`SELECT COALESCE(eval_input_snapshot_hash,'') FROM roundtable_jobs
                WHERE dig_id=? AND kind LIKE 'rereview%' AND state='done'
                ORDER BY created_at DESC, rowid DESC LIMIT 1`, digID).Scan(&snapHash)
        out["eval_input_snapshot_hash"] = snapHash
        // 排序：角色流水线序 → 组内 impact 降序
        sorted := append([]Opinion(nil), secondOps...)
        for i := 1; i < len(sorted); i++ {
                for j := i; j > 0 && secondRoundLess(sorted[j], sorted[j-1]); j-- {
                        sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
                }
        }
        items := []map[string]any{}
        locked := 0
        for _, op := range sorted {
                if free && !op.RevealedPersist {
                        locked++
                        continue
                }
                m := opinionJSON(op)
                m["round"] = 2
                m["delta_vs_first"] = true // 「较上一回合」差值标记（F2.2）
                items = append(items, m)
        }
        out["items"] = items
        if locked > 0 {
                out["locked_count"] = locked
                out["teaser"] = "续评已生成——解锁后查看全部第二回合意见"
        }
        return out
}

func secondRoundLess(a, b Opinion) bool {
        ra, rb := roleOrderRank(a.Role), roleOrderRank(b.Role)
        if ra != rb {
                return ra < rb
        }
        return opinionLess(a, b)
}

func roleOrderRank(role string) int {
        for i, r := range RoleOrder {
                if r == role {
                        return i
                }
        }
        return len(RoleOrder)
}

// markRevealedPersist F4：pro 窗口内 reveal 置位（幂等 UPDATE，不回退；任意 pro 窗口首次即永久）
func (s *Service) markRevealedPersist(digID string) {
        _, _ = s.DB.Exec(`UPDATE roundtable_opinions SET revealed_persist=1 WHERE dig_id=? AND revealed_persist=0`, digID)
}

// loadOpinions 权威意见装载（含交互列 + revealed_persist）
func (s *Service) loadOpinions(digID string) []Opinion {
        rows, err := s.DB.Query(`SELECT id,seq,role,type,dimension,content,evidence_quote,resume_line_ref,industry_band,impact,template_json,weight,status,COALESCE(edited_text,''),COALESCE(reason,''),COALESCE(processed_at,''),COALESCE(revealed_persist,0)
                FROM roundtable_opinions WHERE dig_id=? ORDER BY role, seq`, digID)
        if err != nil {
                return nil
        }
        defer rows.Close()
        var out []Opinion
        for rows.Next() {
                var op Opinion
                var tj string
                var rp int
                _ = rows.Scan(&op.ID, &op.Seq, &op.Role, &op.Type, &op.Dimension, &op.Content, &op.EvidenceQuote, &op.ResumeLineRef, &op.IndustryBand, &op.Impact, &tj, &op.Weight, &op.Status, &op.EditedText, &op.Reason, &op.ProcessedAt, &rp)
                op.RevealedPersist = rp != 0
                if tj != "" {
                        var t Template
                        if json.Unmarshal([]byte(tj), &t) == nil {
                                op.Template = &t
                        }
                }
                out = append(out, op)
        }
        return out
}

func opinionJSON(op Opinion) map[string]any {
        b, _ := json.Marshal(op)
        var m map[string]any
        _ = json.Unmarshal(b, &m)
        return m
}

// sortOpinions 组内排序：impact 降序、disadvantage 优先（§6.3）
func sortOpinions(ops []Opinion) {
        for i := 1; i < len(ops); i++ {
                for j := i; j > 0 && opinionLess(ops[j], ops[j-1]); j-- {
                        ops[j], ops[j-1] = ops[j-1], ops[j]
                }
        }
}

func opinionLess(a, b Opinion) bool {
        ra, rb := impactRank(a.Impact), impactRank(b.Impact)
        if ra != rb {
                return ra < rb
        }
        ta, tb := typeRank(a.Type), typeRank(b.Type)
        if ta != tb {
                return ta < tb
        }
        return a.Seq < b.Seq
}

func sortHottest(hs []map[string]any) {
        // impact 降序（locked 条垫底——免费态付费条只给 teaser）
        rank := func(m map[string]any) int {
                r := 9
                if v, ok := m["impact"].(string); ok {
                        r = impactRank(v)
                }
                if lk, _ := m["locked"].(bool); lk {
                        r += 10
                }
                return r
        }
        for i := 1; i < len(hs); i++ {
                for j := i; j > 0 && rank(hs[j]) < rank(hs[j-1]); j-- {
                        hs[j], hs[j-1] = hs[j-1], hs[j]
                }
        }
}

/* ---------- 直播结束后的重进视图（宣判定格卡数据） ---------- */

// VerdictSnapshot 直播已结束后重进本页的宣判定格卡（§6.2：不重播）
func (s *Service) VerdictSnapshot(digID string) (map[string]any, error) {
        evs, err := s.loadEvents(digID)
        if err != nil {
                return nil, err
        }
        var verdict *StreamEvent
        for i := range evs {
                if evs[i].Kind == EventVerdict {
                        v := evs[i]
                        verdict = &v
                }
        }
        if verdict == nil {
                return nil, rtErr("NOT_FOUND", "宣判尚未发布")
        }
        return map[string]any{
                "headline": verdict.Headline, "closing_statement": verdict.Closing,
                "t_ms": verdict.TMs, "seq": verdict.Seq,
        }, nil
}

/* ---------- v4.2 F5：免费流组装层变换与重定时（权威时间轴不变量不动） ---------- */

// transformFreeStream 免费层事件变换（在重定时之前对全流统一处理，确定性纯函数）：
// ①付费角色 reveal → 每角色仅 1 条 truncated + 伴随 count（§5.3「全场共 3 条截断，不在直播中段循环该模式」）；
// ②免费角色 reveal 文本上限 140 字，超出淡出 + 「完整意见见纪要」尾标（直播是预告片，纪要是正片）；
// ③seat 事件剔除 dimension_scores（§10.4 断言——free 层座位不漏分）。
func transformFreeStream(s *Service, digID string, evs []StreamEvent) []StreamEvent {
        out := make([]StreamEvent, 0, len(evs)*2)
        paidTruncSeen := map[string]bool{}
        for _, ev := range evs {
                if ev.Kind == EventReveal && IsPaidRole(ev.Role) {
                        if paidTruncSeen[ev.Role] {
                                continue // 该付费角色的截断额度已用（1 条/角色——截断是钩子，不是循环）
                        }
                        paidTruncSeen[ev.Role] = true
                        tr := ev
                        tr.Kind = EventTruncated
                        tr.Content = TruncateContent(ev.Content)
                        out = append(out, tr)
                        cnt := ev
                        cnt.Kind = EventCount
                        cnt.Content = CountEventText(ev.Role, s.roleOpinionCount(digID, ev.Role))
                        cnt.OpinionID = ""
                        cnt.Dimension = ""
                        cnt.Impact = ""
                        out = append(out, cnt)
                        continue
                }
                if ev.Kind == EventReveal {
                        ev.Content = capLiveText(ev.Content, 140) // F5.4：免费角色单席直播文本上限
                }
                if ev.Kind == EventSeat {
                        ev.DimensionScores = nil // free 层 seat 事件剔除 dimension_scores（§10.4）
                }
                out = append(out, ev)
        }
        return out
}

// capLiveText 直播文本上限（超出淡出 + 尾标；总长 ≤ cap 字）
func capLiveText(content string, cap int) string {
        r := []rune(strings.TrimSpace(content))
        if len(r) <= cap {
                return string(r)
        }
        const tail = "……（完整意见见纪要）"
        cut := cap - len([]rune(tail))
        if cut < 0 {
                cut = 0
        }
        return string(r[:cut]) + tail
}

// retimeFreeStream 免费流重定时（F5.2/F5.3）：付费座位段按截断句实际 dwell + gap ≤ 8s 重标 t_ms；
// D10 降条改迭代式——对组装后免费流复算总时长，仍 > 100s 则再降 inter-seat gap，循环至入区间或触底；
// 触底仍超 110s 硬界 → dwell 等比压缩（保序不保节奏——诚实收束优先，与 director 同下沿 0.35）。
// 确定性纯函数（同输入同输出——轮询一致性保证）。
func retimeFreeStream(evs []StreamEvent, p DirectorParams) []StreamEvent {
        if len(evs) == 0 {
                return evs
        }
        gap := p.GapMs
        if gap > 8000 {
                gap = 8000 // F5.2：gap ≤ 8s
        }
        const gapFloor = 500
        if gap < gapFloor {
                gap = gapFloor
        }
        dwellScale := 1.0
        compute := func(g int, ds float64) int {
                total := p.OpeningMs
                last := ""
                for _, ev := range evs {
                        total += int(float64(dwellOf(ev, p)) * ds)
                        if ev.Role != "" && ev.Role != last {
                                total += g
                                last = ev.Role
                        }
                }
                return total
        }
        // 迭代降条（F5.3）：> 100s → gap × 0.75，循环至入区间或触底
        for compute(gap, dwellScale) > 100_000 && gap > gapFloor {
                gap = int(float64(gap) * 0.75)
                if gap < gapFloor {
                        gap = gapFloor
                }
        }
        // 触底仍超 110s 硬界 → 只压缩 dwell（gap 已触底不动）：保证 opening + gapSum + Σ(dwell×scale) ≤ 110s
        // （缩放分母必须扣除 gapSum——否则压缩量被 gap 稀释，总长仍可能压不进界内[E2E 实测 110297ms 教训]）
        if total := compute(gap, dwellScale); total > 110_000 {
                gapSum, dwellSum := 0, 0
                last := ""
                for _, ev := range evs {
                        dwellSum += dwellOf(ev, p)
                        if ev.Role != "" && ev.Role != last {
                                gapSum += gap
                                last = ev.Role
                        }
                }
                if dwellSum > 0 {
                        room := 110_000 - p.OpeningMs - gapSum
                        if room < 0 {
                                room = 0
                        }
                        dwellScale = float64(room) / float64(dwellSum)
                        if dwellScale > 1 {
                                dwellScale = 1
                        }
                }
        }
        t := p.OpeningMs
        last := ""
        for i := range evs {
                if evs[i].Role != "" && evs[i].Role != last {
                        t += gap
                        last = evs[i].Role
                }
                evs[i].TMs = t
                t += int(float64(dwellOf(evs[i], p)) * dwellScale)
        }
        return evs
}

// dwellOf 事件停留（文本事件按 dwellMs；无文本事件（seat/verdict）占位 800ms）
func dwellOf(ev StreamEvent, p DirectorParams) int {
        if strings.TrimSpace(ev.Content) == "" {
                return 800
        }
        return dwellMs(ev.Content, p)
}
