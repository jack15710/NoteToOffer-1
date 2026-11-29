// director.go — 直播调度器（Stream Director，§5.3 服务端核心新组件）。
//
// 设计本质：内容真实、节奏导演。输入 = S30 的 opinions（权威存储）+ 节奏参数表；
// 输出 = 确定性的 StreamEvent 时间轴（t_ms 相对 roundtable_started_at，可重算——
// 服务重启不丢直播，回放语义）。
//
// 时间轴为「权威全量」（pro 视角：全部 reveal）；free 层的 truncated/count 变换
// 发生在响应组装层（assemble.go）——DB 与时间轴永远存权威，paid 裁剪不出服务端存储层。
package roundtable

import (
        "math"
        "sort"
        "strings"
)

// DirectorParams 节奏参数（服务端常量，进 config 可调——§5.3）
type DirectorParams struct {
        TargetMs    int // 目标总时长 90_000（75-100s 区间内）
        MaxMs       int // 硬封顶 180_000
        MinMs       int // 验收区间下沿 75_000
        DwellMinMs  int // 单条最小停留 2500
        DwellPadMs  int // 读完缓冲 1000
        CPS         float64 // 每秒字符数 5.5
        GapMs       int // 角色交接呼吸 1500
        OpeningMs   int // 开场入座窗 6000（五座位依次入座，盖住生成空窗）
        HeartbeatMs int // 防冻心跳间隔 3000
        FreeRevealMax int // 每免费角色 reveal 上限 4
        FreeRevealMin int // 每免费角色 reveal 下限 2
}

// DefaultDirectorParams §5.3 定案缺省
func DefaultDirectorParams() DirectorParams {
        return DirectorParams{
                TargetMs: 90_000, MaxMs: 180_000, MinMs: 75_000,
                DwellMinMs: 2_500, DwellPadMs: 1_000, CPS: 5.5,
                GapMs: 1_500, OpeningMs: 6_000, HeartbeatMs: 3_000,
                FreeRevealMax: 4, FreeRevealMin: 2,
        }
}

// DirectorTimeline 一场圆桌的权威时间轴（canonical）
type DirectorTimeline struct {
        Events []StreamEvent
        TotalMs int
}

// BuildTimeline 构建 canonical 时间轴（pro 视角全 reveal；确定性：同输入同输出）。
// 输入：全量意见（已过校验清洗）、S30 headline + executive closing、各角色 dimension_scores
//（seat 事件「已表态」徽章 pro 层携带，free 层在组装层剔除）。
func BuildTimeline(opinions []Opinion, headline, closing string, dimScores map[string]map[string]float64, p DirectorParams) *DirectorTimeline {
        byRole := map[string][]Opinion{}
        for _, op := range opinions {
                byRole[op.Role] = append(byRole[op.Role], op)
        }

        // 自适应预计算（D10）：先按每角色最多 4 条估算总长
        selected := map[string][]Opinion{}
        for _, role := range RoleOrder {
                selected[role] = selectForLive(byRole[role], p.FreeRevealMax)
        }
        total := estimateTotal(selected, p)
        // > 100s → 每免费角色 reveal 降为 2 条（付费角色本就只出 1 条截断，不降）
        if total > 100_000 {
                for _, role := range RoleOrder {
                        if FreeRoles[role] && len(selected[role]) > 2 {
                                selected[role] = selectForLive(byRole[role], 2)
                        }
                }
                total = estimateTotal(selected, p)
        }
        // > 硬封顶（极端长内容）→ dwell 等比压缩到封顶内（保序不保节奏——诚实收束优先）
        dwellScale := 1.0
        if total > float64(p.MaxMs) {
                dwellScale = float64(p.MaxMs) / total
                if dwellScale < 0.35 {
                        dwellScale = 0.35 // 打字机可读性下沿：再压缩客户端动画已不可读，宁可提前收束
                }
        }
        // < 75s → gap 比例拉伸至达标（验收区间 [75s,110s]）
        gapScale := 1.0
        if total < float64(p.MinMs) {
                need := float64(p.MinMs) - total
                gapCount := float64(len(RoleOrder)) // 角色间 gap 数
                if gapCount > 0 {
                        gapScale = 1 + need/(gapCount*float64(p.GapMs))
                }
        }

        t := 0
        var evs []StreamEvent
        add := func(kind, role, opID, content, dim, impact string, atMs int) {
                evs = append(evs, StreamEvent{Kind: kind, Role: role, OpinionID: opID, Content: content, Dimension: dim, Impact: impact, TMs: atMs})
        }

        // 开场入座：五座位按序入座（AI 初筛作为机器角色入座更快、更「扫描」感——400ms 即坐，其余均分）
        seatStep := (p.OpeningMs - 400) / (len(RoleOrder) - 1)
        at := 0
        for i, role := range RoleOrder {
                if i == 0 {
                        at = 400
                } else {
                        at = 400 + seatStep*i
                }
                evs = append(evs, StreamEvent{Kind: EventSeat, Role: role, State: SeatSeated, TMs: at})
        }
        t = p.OpeningMs

        // 评议主体：严格流水线序，角色内按 impact 降序（disadvantage 优先——selectForLive 已排）
        for _, role := range RoleOrder {
                evs = append(evs, StreamEvent{Kind: EventSeat, Role: role, State: SeatSpeaking, TMs: t})
                for _, op := range selected[role] {
                        dwell := dwellMs(op.Content, p)
                        if dwellScale < 1.0 {
                                dwell = int(float64(dwell) * dwellScale)
                        }
                        add(EventReveal, role, op.ID, op.Content, op.Dimension, op.Impact, t)
                        t += dwell
                }
                // 已表态（pro 层带认领维度分徽章数据；free 层组装时剔除 dimension_scores）
                ev := StreamEvent{Kind: EventSeat, Role: role, State: SeatVerdictDone, TMs: t}
                if ds, ok := dimScores[role]; ok && len(ds) > 0 {
                        ev.DimensionScores = ds
                }
                evs = append(evs, ev)
                t += int(float64(p.GapMs) * gapScale)
        }

        // verdict 必为最后一条事件（§10.6）
        evs = append(evs, StreamEvent{Kind: EventVerdict, TMs: t, Headline: headline, Closing: closing})

        // seq 全场单调递增（1 起）
        for i := range evs {
                evs[i].Seq = i + 1
        }
        return &DirectorTimeline{Events: evs, TotalMs: t}
}

// selectForLive 每角色按 impact 降序选 N 条进直播（尽量 advantage ≥1、disadvantage ≥1；
// 某类型为 0 时跳过该约束——禁止造条凑数；组内排序：disadvantage 优先、impact 降序）
func selectForLive(ops []Opinion, n int) []Opinion {
        if len(ops) == 0 || n <= 0 {
                return nil
        }
        less := func(a, b Opinion) bool {
                ri, rj := impactRank(a.Impact), impactRank(b.Impact)
                if ri != rj {
                        return ri < rj
                }
                ti, tj := typeRank(a.Type), typeRank(b.Type)
                if ti != tj {
                        return ti < tj
                }
                return a.Seq < b.Seq
        }
        pool := append([]Opinion(nil), ops...)
        sort.SliceStable(pool, func(i, j int) bool { return less(pool[i], pool[j]) })
        if len(pool) <= n {
                return pool
        }
        chosen := append([]Opinion(nil), pool[:n]...)
        // 类型保底：所选丢光某类型而池中有时，用所选末位（锐度最低）换入该类型池内最高锐度一条
        ensureType := func(want string) {
                has := false
                for _, op := range chosen {
                        if op.Type == want {
                                has = true
                                break
                        }
                }
                if has {
                        return
                }
                poolIdx := -1
                for j := n; j < len(pool); j++ {
                        if pool[j].Type == want {
                                poolIdx = j
                                break
                        }
                }
                if poolIdx < 0 {
                        return // 池中本无该类型（§5.3：某类型为 0 时跳过该约束，禁止造条凑数）
                }
                chosen[n-1] = pool[poolIdx]
        }
        ensureType("disadvantage")
        ensureType("advantage")
        sort.SliceStable(chosen, func(i, j int) bool { return less(chosen[i], chosen[j]) })
        return chosen
}

func impactRank(s string) int {
        switch s {
        case "high":
                return 0
        case "mid":
                return 1
        default:
                return 2
        }
}

func typeRank(t string) int {
        if t == "disadvantage" {
                return 0
        }
        return 1
}

// dwellMs 单条停留：max(字数 / CPS 秒, 最小停留) + 读毕缓冲（保证用户读完再出下一条）
func dwellMs(content string, p DirectorParams) int {
        chars := len([]rune(content))
        ms := int(float64(chars)/p.CPS) * 1000
        if ms < p.DwellMinMs {
                ms = p.DwellMinMs
        }
        return ms + p.DwellPadMs
}

func estimateTotal(selected map[string][]Opinion, p DirectorParams) float64 {
        t := p.OpeningMs
        for _, role := range RoleOrder {
                for _, op := range selected[role] {
                        t += dwellMs(op.Content, p)
                }
                t += p.GapMs
        }
        return float64(t)
}

// TruncateContent 截断规则（§5.3 定案 + §10.5）：content 截至第一个句末标点（。！？；）
// 后的第 12 字 + 「……」。无句末标点时截前 12 字 + 「……」；不足 12 字时原样 + 「……」。
func TruncateContent(content string) string {
        r := []rune(strings.TrimSpace(content))
        cut := -1
        for i, c := range r {
                if c == '。' || c == '！' || c == '？' || c == '；' {
                        cut = i + 1 // 句末标点后
                        break
                }
        }
        if cut < 0 {
                cut = 0
        }
        rest := r[cut:]
        n := 12
        if len(rest) <= n {
                if cut == 0 && len(r) <= n {
                        return string(r) + "……"
                }
                return string(r[:cut]) + string(rest) + "……"
        }
        return string(r[:cut]) + string(rest[:n]) + "……"
}

// CountEventText count 事件文案（§5.3 逐字 + 附录 B.4 零意见降级）
func CountEventText(role string, totalOpinions int) string {
        if totalOpinions <= 0 {
                return RoleShort[role] + "本轮无新增意见"
        }
        return RoleShort[role] + "形成了 " + itoa(totalOpinions) + " 条意见，解锁后基于你的最新修改重新评议"
}

// HeartbeatEventText 防冻心跳文案（§5.3：「评议仍在进行——{role} 正在形成意见」）
func HeartbeatEventText(role string) string {
        return "评议仍在进行——" + RoleShort[role] + " 正在形成意见"
}

// SeatsFromEvents 由事件流推座位状态（事件按 seq 升序；取每角色最后一个 seat 事件）
func SeatsFromEvents(evs []StreamEvent) map[string]string {
        seats := map[string]string{}
        for _, role := range RoleOrder {
                seats[role] = SeatEmpty
        }
        for _, e := range evs {
                if e.Kind == EventSeat && e.Role != "" {
                        seats[e.Role] = e.State
                }
        }
        return seats
}

// DimScoresDisplayB 维度展示分（§5.6.1，纯函数、单调不减；qa 单测同源）：
// dimension_display = dim_raw + B_dim · n/(n+m)，m=2；
// B_dim = 该维度已处理意见的权重和（上限每维 +12）；n = 正向处理数（accepted/edited 且 w>0）。
func DimScoresDisplayB(dimRaw float64, bDim float64, n int) float64 {
        if bDim > 12 {
                bDim = 12
        }
        m := 2
        return dimRaw + bDim*float64(n)/float64(n+m)
}

// Round1 一位小数（score 包同款口径）
func Round1(v float64) float64 {
        return math.Round(v*10) / 10
}
