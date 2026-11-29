// roundtable 包单测：director 截断规则（§10.5）、resume_struct 切分（D1）、
// 维度展示分单调不减（§5.6.1/§10.10）、S30 校验闸（§7.2）。
package roundtable

import (
        "strings"
        "testing"
)

/* ---------- TruncateContent（§5.3 定案 + §10.5） ---------- */

func TestTruncateContent(t *testing.T) {
        cases := []struct {
                in, want string
        }{
                // 首句末标点后 12 字 + ……（12 字 = 从多少优化到多少？用了多）
                {"你说『负责性能优化』。从多少优化到多少？用了多长时间？", "你说『负责性能优化』。从多少优化到多少？用了多……"},
                // 无句末标点：截前 12 字
                {"这段经历写了三行但没有一个数字而且全是形容词堆砌", "这段经历写了三行但没有一……"},
                // 短内容原样 + ……
                {"没有一个数字。", "没有一个数字。……"},
        }
        for _, c := range cases {
                got := TruncateContent(c.in)
                if got != c.want {
                        t.Errorf("Truncate(%q)\n  want %q\n  got  %q", c.in, c.want, got)
                }
        }
}

func TestTruncateAlwaysShorter(t *testing.T) {
        long := strings.Repeat("很长的一段意见内容。", 20)
        if tr := TruncateContent(long); len([]rune(tr)) >= len([]rune(long)) {
                t.Error("截断结果必须短于原文")
        }
}

/* ---------- BuildResumeStruct（D1 定案算法） ---------- */

func TestBuildResumeStruct(t *testing.T) {
        resume := "何强 · 大区销售总监 · 10 年\n\n工作经历\n- 带 32 人销售团队，年营收 1.2 亿\n- 搭建大客户分级体系，TOP20 客户贡献占比从 41% 提到 63%\n\n项目经历 2023\n- 推动 CRM 落地，人效提升 28%"
        paras := BuildResumeStruct(resume)
        if len(paras) == 0 {
                t.Fatal("切分为空")
        }
        ids := map[string]bool{}
        for _, p := range paras {
                if p.ID == "" || p.Text == "" {
                        t.Fatalf("段落缺 ID/文本：%+v", p)
                }
                if ids[p.ID] {
                        t.Fatalf("段落 ID 重复：%s", p.ID)
                }
                ids[p.ID] = true
        }
        // 词典开节：工作经历 → work；项目经历 2023 → proj_2023
        if !ids["work_p1"] {
                t.Errorf("工作经历首段应为 work_p1，实得 IDs：%v", ids)
        }
        if !ids["proj_2023_p1"] {
                t.Errorf("项目经历 2023 首段应为 proj_2023_p1（年份中段），实得 IDs：%v", ids)
        }
        // 证据双闸落点：opinion 的 quote 逐字命中段落文本
        if text, ok := ParagraphTextByID(paras, "work_p1"); !ok || !strings.Contains(text, "带 32 人销售团队") {
                t.Error("work_p1 段落文本不含预期内容")
        }
}

func TestBuildResumeStructDeterministic(t *testing.T) {
        resume := "总结\n十年销售管理经验\n\n技能\nCRM · 渠道拓展"
        a := BuildResumeStruct(resume)
        b := BuildResumeStruct(resume)
        if len(a) != len(b) {
                t.Fatal("同输入两次切分结果长度不同（确定性破坏）")
        }
        for i := range a {
                if a[i].ID != b[i].ID || a[i].Text != b[i].Text {
                        t.Fatalf("切分不确定：%v vs %v", a[i], b[i])
                }
        }
}

/* ---------- DimScoresDisplayB（§5.6.1 单调不减） ---------- */

func TestDimScoresDisplayMonotonic(t *testing.T) {
        dimRaw := 52.0
        prev := DimScoresDisplayB(dimRaw, 0, 0)
        // 模拟逐条正向处理：B_dim 递增、n 递增
        for n := 1; n <= 8; n++ {
                b := float64(n) * 2
                cur := DimScoresDisplayB(dimRaw, b, n)
                if cur < prev-1e-9 {
                        t.Fatalf("维度展示分下降：n=%d prev=%v cur=%v（单调不减红线）", n, prev, cur)
                }
                prev = cur
        }
        // B_dim 上限 +12：超限封顶
        if v := DimScoresDisplayB(52, 100, 5); v != 52+12*5.0/7 {
                t.Errorf("B_dim 上限 +12 失效：%v", v)
        }
        // 拒绝不涨分：n 不计 rejected/deferred/converted（由调用侧保证 w=0 → 不进 n）；
        // 同 B_dim 下 n 增大只升不降
        if DimScoresDisplayB(52, 6, 1) > DimScoresDisplayB(52, 6, 2) {
                t.Error("同 B_dim 下 n 增大不应下降")
        }
}

/* ---------- ValidateS30（§7.2 结构级 + 条目级） ---------- */

func validS30() (*S30Output, []StructParagraph) {
        paras := []StructParagraph{
                {ID: "work_p1", Section: "工作经历", Text: "- 负责华东大区渠道拓展，年度新增签约商户 214 家"},
                {ID: "work_p2", Section: "工作经历", Text: "- 负责性能优化，无量化数据"},
        }
        tpl := &Template{Pattern: "主导【模块】的【优化】，将【指标】从【起点】优化至【终点】", SlotsHint: []string{"模块", "指标"}, ExampleFilled: "示例"}
        op := func(id, role, typ, dim, quote, ref string, impact string) Opinion {
                return Opinion{ID: id, Seq: 1, Role: role, Type: typ, Dimension: dim,
                        Content: "观察→影响→出口的测试意见正文。", EvidenceQuote: quote, ResumeLineRef: ref,
                        IndustryBand: "中位", Impact: impact, Template: tpl}
        }
        out := &S30Output{
                RoleReviews: map[string]*RoleReview{
                        RoleAIScreen:          {DimensionScores: map[string]float64{"D1": 62}, Opinions: []Opinion{op("op_0001", RoleAIScreen, "disadvantage", "D1", "- 负责华东大区渠道拓展", "work_p1", "high"), op("op_0001b", RoleAIScreen, "advantage", "D1", "- 负责华东大区渠道拓展", "work_p1", "low")}},
                        RoleHR:                {DimensionScores: map[string]float64{"D2": 58, "D3": 71}, Opinions: []Opinion{op("op_0002", RoleHR, "disadvantage", "D2", "- 负责性能优化", "work_p2", "mid"), op("op_0003", RoleHR, "advantage", "D3", "- 负责华东大区渠道拓展", "work_p1", "low"), op("op_0003b", RoleHR, "disadvantage", "D3", "- 负责华东大区渠道拓展", "work_p1", "mid")}},
                        RoleJuniorInterviewer: {DimensionScores: map[string]float64{"D4": 55, "D5": 60, "D6": 48}, Opinions: []Opinion{op("op_0004", RoleJuniorInterviewer, "disadvantage", "D5", "- 负责性能优化", "work_p2", "high"), op("op_0004b", RoleJuniorInterviewer, "disadvantage", "D4", "- 负责性能优化", "work_p2", "mid"), op("op_0004c", RoleJuniorInterviewer, "advantage", "D6", "- 负责华东大区渠道拓展", "work_p1", "mid"), op("op_0004d", RoleJuniorInterviewer, "disadvantage", "D6", "- 负责性能优化", "work_p2", "low")}},
                        RoleHiringManager:     {DimensionScores: map[string]float64{"D4": 52, "D6": 50, "D7": 66, "D8": 44}, Opinions: []Opinion{op("op_0005", RoleHiringManager, "disadvantage", "D8", "- 负责性能优化", "work_p2", "high"), op("op_0005b", RoleHiringManager, "disadvantage", "D4", "- 负责性能优化", "work_p2", "mid"), op("op_0005c", RoleHiringManager, "disadvantage", "D7", "- 负责华东大区渠道拓展", "work_p1", "mid"), op("op_0005d", RoleHiringManager, "advantage", "D6", "- 负责华东大区渠道拓展", "work_p1", "low")}},
                        RoleExecutive:         {DimensionScores: map[string]float64{"D1": 60, "D2": 56, "D3": 69, "D4": 53, "D5": 58, "D6": 49, "D7": 64, "D8": 45}, Opinions: []Opinion{op("op_0006", RoleExecutive, "disadvantage", "D4", "- 负责性能优化", "work_p2", "high"), op("op_0006b", RoleExecutive, "advantage", "D7", "- 负责华东大区渠道拓展", "work_p1", "mid"), op("op_0006c", RoleExecutive, "disadvantage", "D8", "- 负责性能优化", "work_p2", "mid")}, Closing: "素材扎实但量化不足，修好 D4 档位上移。"},
                },
                IndustryBands: map[string]*IndustryBand{
                        "D1": {Band: "中位", Range: []float64{58, 67}}, "D2": {Band: "上游", Range: []float64{68, 78}},
                        "D3": {Band: "中位", Range: []float64{58, 67}}, "D4": {Band: "偏下", Range: []float64{45, 55}},
                        "D5": {Band: "中位", Range: []float64{58, 67}}, "D6": {Band: "偏下", Range: []float64{44, 54}},
                        "D7": {Band: "上游", Range: []float64{68, 78}}, "D8": {Band: "偏下", Range: []float64{40, 50}},
                },
                Headline: "量化不足是全场共识，D4 是最大杠杆。",
        }
        return out, paras
}

func TestValidateS30OK(t *testing.T) {
        out, paras := validS30()
        if _, err := ValidateS30(out, paras); err != nil {
                t.Fatalf("合法产物不应报错：%v", err)
        }
}

func TestValidateS30DropsBadEvidence(t *testing.T) {
        out, paras := validS30()
        // evidence_quote 未逐字命中段落 → 条目级丢弃（宁缺毋假）
        out.RoleReviews[RoleAIScreen].Opinions[0].EvidenceQuote = "不存在的引用文本"
        drops, err := ValidateS30(out, paras)
        if err == nil && len(drops) == 0 {
                t.Fatal("伪证据意见应被丢弃")
        }
        if err != nil {
                // 丢弃后数量低于下限 → 结构级错误（也合法：触发修复二发）——本用例 ai_screen 只剩 0 条
                if !strings.Contains(err.Error(), "ai_screen") {
                        t.Fatalf("意外错误：%v", err)
                }
        }
}

func TestValidateS30DimensionClaim(t *testing.T) {
        out, paras := validS30()
        // AI 初筛的意见跑到 D5（越出认领集）→ 丢弃
        out.RoleReviews[RoleAIScreen].Opinions[0].Dimension = "D5"
        drops, err := ValidateS30(out, paras)
        if err == nil && len(drops) == 0 {
                t.Fatal("越出认领矩阵的意见应被丢弃")
        }
        _ = drops
}

func TestValidateS30StructureLevel(t *testing.T) {
        out, paras := validS30()
        out.Headline = ""
        if _, err := ValidateS30(out, paras); err == nil {
                t.Fatal("headline 为空应结构级报错")
        }
        out2, _ := validS30()
        delete(out2.IndustryBands, "D8")
        if _, err := ValidateS30(out2, paras); err == nil {
                t.Fatal("industry_bands 不齐应结构级报错")
        }
        out3, _ := validS30()
        out3.RoleReviews[RoleExecutive].Closing = strings.Repeat("长", 61)
        if _, err := ValidateS30(out3, paras); err == nil {
                t.Fatal("closing_statement 超 60 字应结构级报错")
        }
}

/* ---------- BuildTimeline（§5.3 / §10.6 节奏） ---------- */

func TestBuildTimelineShape(t *testing.T) {
        out, _ := validS30()
        ops := NormalizeOpinions(out)
        dimScores := map[string]map[string]float64{}
        for role, rr := range out.RoleReviews {
                dimScores[role] = rr.DimensionScores
        }
        tl := BuildTimeline(ops, out.Headline, out.RoleReviews[RoleExecutive].Closing, dimScores, DefaultDirectorParams())
        if len(tl.Events) == 0 {
                t.Fatal("时间轴为空")
        }
        // verdict 必为最后一条事件（§10.6）
        last := tl.Events[len(tl.Events)-1]
        if last.Kind != EventVerdict || last.Headline == "" || last.Closing == "" {
                t.Fatalf("verdict 必为尾事件且带 headline/closing：%+v", last)
        }
        // seq 全场单调递增（1 起）
        for i, ev := range tl.Events {
                if ev.Seq != i+1 {
                        t.Fatalf("seq 不单调：%d 号事件 seq=%d", i, ev.Seq)
                }
        }
        // 严格流水线序：reveal 的 role 顺序 = RoleOrder
        var revealRoles []string
        for _, ev := range tl.Events {
                if ev.Kind == EventReveal {
                        revealRoles = append(revealRoles, ev.Role)
                }
        }
        seen := map[string]int{}
        lastIdx := -1
        for _, r := range revealRoles {
                idx := -1
                for i, ro := range RoleOrder {
                        if ro == r {
                                idx = i
                                break
                        }
                }
                if idx < lastIdx {
                        t.Fatalf("角色乱序：%v", revealRoles)
                }
                seen[r]++
                if idx == lastIdx {
                        continue
                }
                lastIdx = idx
        }
        // 免费角色 reveal ≤ 4；总长 ∈ 硬封顶内
        for role, n := range seen {
                if FreeRoles[role] && n > 4 {
                        t.Errorf("%s reveal %d 条超上限", role, n)
                }
        }
        if tl.TotalMs > 180_000 {
                t.Errorf("总长 %dms 超硬封顶", tl.TotalMs)
        }
        // 每条 dwell ≥ 字数/5.5+1s（§10.6）
        for i := 0; i+1 < len(tl.Events); i++ {
                if tl.Events[i].Kind == EventReveal && tl.Events[i+1].Kind != EventVerdict {
                        gap := tl.Events[i+1].TMs - tl.Events[i].TMs
                        minDwell := int(float64(len([]rune(tl.Events[i].Content)))/5.5)*1000 + 1000
                        if gap < minDwell {
                                t.Errorf("reveal dwell %dms < 最小 %dms", gap, minDwell)
                        }
                }
        }
}

func TestCountEventText(t *testing.T) {
        if got := CountEventText(RoleHiringManager, 7); !strings.Contains(got, "7 条意见") || !strings.Contains(got, "解锁后基于你的最新修改重新评议") {
                t.Errorf("count 事件文案不合 §5.3 逐字：%s", got)
        }
        if got := CountEventText(RoleHiringManager, 0); !strings.Contains(got, "本轮无新增意见") {
                t.Errorf("零意见降级文案不合附录 B.4：%s", got)
        }
}

/* ---------- selectForLive 类型保底 ---------- */

func TestSelectForLiveTypeBalance(t *testing.T) {
        ops := []Opinion{
                {ID: "a", Type: "disadvantage", Impact: "high", Seq: 1},
                {ID: "b", Type: "disadvantage", Impact: "high", Seq: 2},
                {ID: "c", Type: "disadvantage", Impact: "mid", Seq: 3},
                {ID: "d", Type: "advantage", Impact: "low", Seq: 4},
        }
        sel := selectForLive(ops, 2)
        hasAdv, hasDis := false, false
        for _, op := range sel {
                if op.Type == "advantage" {
                        hasAdv = true
                } else {
                        hasDis = true
                }
        }
        if !hasAdv || !hasDis {
                t.Errorf("类型保底失效（应尽量各 1 条）：%v", sel)
        }
        // 池中只有单类型 → 跳过约束（禁止造条）
        onlyDis := []Opinion{{ID: "x", Type: "disadvantage", Impact: "high", Seq: 1}, {ID: "y", Type: "disadvantage", Impact: "mid", Seq: 2}, {ID: "z", Type: "disadvantage", Impact: "low", Seq: 3}}
        sel2 := selectForLive(onlyDis, 2)
        if len(sel2) != 2 {
                t.Errorf("单类型池选择数异常：%d", len(sel2))
        }
}

/* ---------- factsSubset（S31 事实守卫） ---------- */

func TestFactsSubset(t *testing.T) {
        if !factsSubset("主导性能优化，人效提升 28%", "负责人效提升 28% 的优化") {
                t.Error("原文数字应通过")
        }
        if factsSubset("将 P99 从 1.2s 降至 180ms", "负责人效提升 28%") {
                t.Error("编造数字必须拦截（润色红线）")
        }
}

/* ---------- v4.4.1 D0-1：防冻心跳合成（S30 生成期 Seq:0 透传契约） ---------- */

// 客户端透传分支消费的服务端契约：Seq=0、kind=seat、state=speaking、
// content=「评议仍在进行——{角色} 正在形成意见」（文案轮转防死页）。
func TestHeartbeatEventText(t *testing.T) {
        for _, role := range RoleOrder {
                got := HeartbeatEventText(role)
                want := "评议仍在进行——" + RoleShort[role] + " 正在形成意见"
                if got != want {
                        t.Errorf("HeartbeatEventText(%q) = %q, want %q", role, got, want)
                }
        }
}

func TestHeartbeatSynthContract(t *testing.T) {
        // eventJSON(StreamEvent) 序列化四字段契约（客户端 RTEvent 解码依赖）
        hb := StreamEvent{Seq: 0, TMs: 4200, Kind: EventSeat, Role: RoleOrder[0], State: SeatSpeaking, Content: HeartbeatEventText(RoleOrder[0])}
        m := eventJSON(hb)
        if m["seq"].(float64) != 0 {
                t.Errorf("心跳 seq 必须 = 0（透传键），实得 %v", m["seq"])
        }
        if m["kind"] != "seat" || m["state"] != "speaking" {
                t.Errorf("心跳 kind/state 契约破坏：%v/%v", m["kind"], m["state"])
        }
        if !strings.Contains(m["content"].(string), "评议仍在进行") {
                t.Errorf("心跳文案缺失轮转前缀：%v", m["content"])
        }
}
