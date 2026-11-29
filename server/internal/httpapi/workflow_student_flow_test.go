package httpapi

import (
	"strings"
	"testing"

	"pivotpath/server/internal/config"
)

// 本文件锁住 v9.15 学生线精度验收：
//  1. flowFor("student") 节点数 ≥ 代码真实步骤（onboarding/home/方向 S51S/路径/计划/brag/教练 S34S/
//     简历/课程/S57 结构化/导出/Career Record）；
//  2. 每个非起止节点都有字段级 in/out + 调用点，判断节点带 Yes/No；
//  3. S51S / S34S / S57 的提示词真实可加载（学生模式/AI 教练/结构化 JSON 契约）；
//  4. 学生线合成节点（graph API）每个都有字段级 overlay。

var studentRealSteps = []string{
	"/api/student/entry", "/api/student/options", "onboarding", "verification",
	"/api/student/home", "方向匹配", "S51S", "resolve", "/api/student/paths", "paths/plan",
	"brags", "activity-advice", "S34V2", "resume/education", "课程建议", "entitlements",
	"S57", "resume/export", "模拟面试", "applications", "offer", "share-card", "referral", "record",
}

func TestStudentFlowCoversRealDataFlow(t *testing.T) {
	steps := flowFor("student")
	if len(steps) < len(studentRealSteps) {
		t.Fatalf("学生线节点数 %d < 真实步骤数 %d", len(steps), len(studentRealSteps))
	}
	if steps[0].Kind != "start" || steps[len(steps)-1].Kind != "end" {
		t.Fatalf("首尾节点类型不对：%s…%s", steps[0].Kind, steps[len(steps)-1].Kind)
	}
	for i, st := range steps {
		if strings.TrimSpace(st.Title) == "" {
			t.Fatalf("第 %d 步缺标题", i+1)
		}
		if st.Kind == "proc" || st.Kind == "decision" {
			if st.Call == "" || st.In == "" || st.Out == "" {
				t.Errorf("%q：缺字段级 in/out/call", st.Title)
			}
		}
		if st.Kind == "decision" && (st.Yes == "" || st.No == "") {
			t.Errorf("%q：判断节点必须有 Yes/No", st.Title)
		}
	}
	joined := ""
	for _, st := range steps {
		joined += st.Title + " " + st.Sub + " " + st.Call + " " + st.Slot + "\n"
	}
	for _, want := range studentRealSteps {
		if !strings.Contains(joined, want) {
			t.Errorf("学生线流程缺真实步骤 %q", want)
		}
	}
}

func TestStudentFlowSlotPrompts(t *testing.T) {
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	seen := map[string]bool{}
	for _, st := range flowFor("student") {
		if st.Slot == "" {
			continue
		}
		seen[st.Slot] = true
		pt := slotPromptText(cfg, st.Slot)
		if strings.TrimSpace(pt) == "" {
			t.Errorf("学生线槽位 %s 取不到提示词原文", st.Slot)
		}
	}
	for _, want := range []string{"S51S", "S34V2", "S57"} {
		if !seen[want] {
			t.Errorf("学生线流程图缺槽位 %s", want)
		}
	}
	// S51S / S34V2 的学生模式变量必须在提示词里（JSON 契约的一部分）
	if pt := slotPromptText(cfg, "S51S"); !strings.Contains(pt, "student_initial_match") {
		t.Errorf("S51S 提示词缺 student_initial_match 模式约束")
	}
	if pt := slotPromptText(cfg, "S34V2"); !strings.Contains(pt, "student_activity") {
		t.Errorf("S34V2 提示词缺 student_activity 模式约束")
	}
}

func TestStudentGraphNodesHaveDetail(t *testing.T) {
	if len(studentGraphNodes) < 18 {
		t.Fatalf("学生线合成节点 %d < 18（v9.15.2 应覆盖入口/模式/验证/方向/教练/brag/路径/计划/简历/课程/付费/结构化/导出/投递/offer/分享/记录）", len(studentGraphNodes))
	}
	wantSlots := map[string]bool{"S51": false, "S34V2": false, "S57": false}
	for _, n := range studentGraphNodes {
		ov, ok := nodeOverlay[n.ID]
		if !ok || len(ov.FieldsIn) == 0 || len(ov.FieldsOut) == 0 {
			t.Errorf("学生节点 %s 缺字段级 overlay（in/out）", n.ID)
		}
		if _, ok := wantSlots[n.Slot]; ok {
			wantSlots[n.Slot] = true
		}
	}
	for slot, found := range wantSlots {
		if !found {
			t.Errorf("学生线图 API 缺槽位节点 %s", slot)
		}
	}
}
