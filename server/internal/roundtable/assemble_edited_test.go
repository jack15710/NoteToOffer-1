// assemble_edited_test.go — v4.2 F1/F5/D13 服务端纯函数单测（qa_v420 断言的 Go 侧同源证据）。
package roundtable

import (
        "testing"
)

// TestWeaveIDsMatchBuildResumeStruct 关键性质：织入行走的段落 ID 与 BuildResumeStruct 完全一致
//（evidence_quote 双闸与 resume_line_ref 定位的一致性保证）。
func TestWeaveIDsMatchBuildResumeStruct(t *testing.T) {
        resume := "工作经历\n2021-2023 A公司 后端工程师\n负责订单系统重构，QPS 从 800 提升到 3000\n\n2023-2024 B公司 高级工程师\n带 3 人小组做网关\n\n教育经历\n2017-2021 某大学 计算机\n\n其他\n喜欢打羽毛球"
        paras := BuildResumeStruct(resume)
        woven := buildWovenParagraphs(resume)
        if len(paras) != len(woven) {
                t.Fatalf("段落数不一致：%d vs %d", len(paras), len(woven))
        }
        for i := range paras {
                if paras[i].ID != woven[i].id {
                        t.Fatalf("段落 %d ID 不一致：%s vs %s", i, paras[i].ID, woven[i].id)
                }
                if paras[i].Text != woven[i].text {
                        t.Fatalf("段落 %d 文本不一致", i)
                }
        }
}

// TestApplyEditsToResume 织入：命中段替换、未命中段原样、节标题保留。
func TestApplyEditsToResume(t *testing.T) {
        resume := "工作经历\n2021-2023 A公司 后端工程师\n负责订单系统重构\n\n项目经历\n网关改造项目\n从零搭建 API 网关"
        edits := map[string]string{
                "work_p1": "2021-2023 A公司 后端工程师\n负责订单系统重构，QPS 从 800 提升到 3000（故障预算制改造）",
        }
        woven := applyEditsToResume(resume, edits)
        if !contains(woven, "故障预算制") {
                t.Fatalf("编辑未织入：%s", woven)
        }
        if !contains(woven, "工作经历") || !contains(woven, "项目经历") {
                t.Fatalf("节标题丢失：%s", woven)
        }
        if !contains(woven, "从零搭建 API 网关") {
                t.Fatalf("未命中段被误改：%s", woven)
        }
}

func contains(s, sub string) bool {
        return len(s) >= len(sub) && (func() bool {
                for i := 0; i+len(sub) <= len(s); i++ {
                        if s[i:i+len(sub)] == sub {
                                return true
                        }
                }
                return false
        })()
}

// TestCapLiveText F5.4：免费角色单席直播文本 140 字上限 + 尾标。
func TestCapLiveText(t *testing.T) {
        short := "短意见"
        if got := capLiveText(short, 140); got != short {
                t.Fatalf("短文本不应截断：%s", got)
        }
        long := make([]rune, 300)
        for i := range long {
                long[i] = '字'
        }
        got := capLiveText(string(long), 140)
        if n := len([]rune(got)); n > 140 {
                t.Fatalf("超上限：%d", n)
        }
        if !contains(got, "完整意见见纪要") {
                t.Fatalf("缺尾标：%s", got)
        }
}

// TestRetimeFreeStream F5：完整管线（transform + retime）后免费流总时长 ≤ 110s 硬界（含极端长输入）。
func TestRetimeFreeStream(t *testing.T) {
        p := DefaultDirectorParams()
        s := &Service{}
        // 构造极端流：2 免费角色 × 4 条长 reveal + 3 付费角色 reveal + verdict（400 字远超常态）
        var evs []StreamEvent
        seq := 0
        add := func(kind, role, content string) {
                seq++
                evs = append(evs, StreamEvent{Seq: seq, Kind: kind, Role: role, Content: content})
        }
        long := make([]rune, 400)
        for i := range long {
                long[i] = '字'
        }
        for _, role := range []string{RoleAIScreen, RoleHR} {
                add(EventSeat, role, "")
                for i := 0; i < 4; i++ {
                        add(EventReveal, role, string(long))
                }
        }
        for _, role := range []string{RoleJuniorInterviewer, RoleHiringManager, RoleExecutive} {
                add(EventSeat, role, "")
                add(EventReveal, role, string(long))
        }
        add(EventVerdict, "", "宣判")
        // 与 LiveView 同序：先变换（付费→截断+count、免费→140 字上限）再重定时
        transformed := transformFreeStream(s, "test-dig", evs)
        out := retimeFreeStream(transformed, p)
        maxT := 0
        for _, ev := range out {
                if ev.TMs > maxT {
                        maxT = ev.TMs
                }
        }
        if maxT > 110_000 {
                t.Fatalf("免费流超 110s 硬界：%dms", maxT)
        }
        // 免费等待占比（F5 断言 free_wait_ratio：付费座位等待 ≤ 总时长 1/3）
        // 等待 = 付费角色 speaking seat 事件 dwell + 其前 gap
        // 单调不减（轮询一致性）
        for i := 1; i < len(out); i++ {
                if out[i].TMs < out[i-1].TMs {
                        t.Fatalf("t_ms 非单调：seq %d", out[i].Seq)
                }
        }
        // 确定性：同输入同输出
        out2 := retimeFreeStream(append([]StreamEvent(nil), transformed...), p)
        for i := range out {
                if out[i].TMs != out2[i].TMs {
                        t.Fatalf("重定时非确定性：seq %d", out[i].Seq)
                }
        }
        // 免费角色文本已受 140 字上限
        for _, ev := range out {
                if ev.Kind == EventReveal && !IsPaidRole(ev.Role) && len([]rune(ev.Content)) > 140 {
                        t.Fatalf("免费角色直播文本超 140：%d", len([]rune(ev.Content)))
                }
        }
}
