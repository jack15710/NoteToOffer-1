package httpapi

import (
	"strings"
	"testing"

	"pivotpath/server/internal/config"
)

// 本文件锁住 P0-1「面试线完整数据流」的验收：
//  1. 节点数 ≥ 代码里真实步骤（建场校验/配额/题目来源/S14/TTS/ASR/落题/评估/追问/推进/报告/S38/投影）；
//  2. 每个非起止节点都有字段级 in/out + 调用点；
//  3. 每个槽位都在节点目录里、Lane=interview，且有槽位的 LLM 节点能取到提示词原文；
//  4. S38 是面试终评真实调用点（不再被当退役节点隐藏）。

// interviewRealSteps 代码真实步骤清单（逐行核对 internal/interview/*.go + interview_routes.go）。
// 只增不减：新增步骤时同时补 flowFor("interview") 与 flowFor 测试。
var interviewRealSteps = []string{
	"GET /api/interview/catalog",
	"POST /api/interview/sessions",
	"配额闸",
	"主张池", "题库",
	"S14 缺口出题",
	"generic 兜底",
	"落库",
	"iv_tts",
	"首题下发",
	"作答提交",
	"iv_asr",
	"Answer() 落题",
	"evalOne",
	"S22",
	"S23",
	"advanceAfterTurn",
	"终场报告",
	"S38",
	"报告投影",
}

func TestInterviewFlowCoversRealDataFlow(t *testing.T) {
	steps := flowFor("interview")
	if len(steps) < len(interviewRealSteps) {
		t.Fatalf("面试线节点数 %d < 真实步骤数 %d——P0-1 要求节点数 ≥ 实际步骤数", len(steps), len(interviewRealSteps))
	}
	if steps[0].Kind != "start" {
		t.Fatalf("第一步应是 start，got %q", steps[0].Kind)
	}
	if steps[len(steps)-1].Kind != "end" {
		t.Fatalf("最后一步应是 end，got %q", steps[len(steps)-1].Kind)
	}
	for i, st := range steps {
		if strings.TrimSpace(st.Title) == "" {
			t.Fatalf("第 %d 步缺标题", i+1)
		}
		if st.Kind == "proc" || st.Kind == "decision" {
			if strings.TrimSpace(st.Call) == "" {
				t.Errorf("%q：缺调用点", st.Title)
			}
			if strings.TrimSpace(st.In) == "" {
				t.Errorf("%q：缺输入字段", st.Title)
			}
			if strings.TrimSpace(st.Out) == "" {
				t.Errorf("%q：缺输出字段", st.Title)
			}
		}
		if st.Kind == "decision" && (strings.TrimSpace(st.Yes) == "" || strings.TrimSpace(st.No) == "") {
			t.Errorf("%q：判断节点必须有 Yes/No 分支", st.Title)
		}
	}
	// 真实流程的每一步都应能在图上找到对应节点（按标题/子标题关键词）。
	joined := ""
	for _, st := range steps {
		joined += st.Title + " " + st.Sub + " " + st.Call + " " + st.Slot + "\n"
	}
	for _, want := range interviewRealSteps {
		if !strings.Contains(joined, want) {
			t.Errorf("流程缺少真实步骤 %q", want)
		}
	}
}

func TestInterviewFlowSlotsAreRealAndPrompted(t *testing.T) {
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	seen := map[string]bool{}
	for _, st := range flowFor("interview") {
		if st.Slot == "" {
			continue
		}
		seen[st.Slot] = true
		nd, ok := config.NodeDescByID(strings.ToLower(st.Slot))
		if !ok {
			t.Fatalf("槽位 %s 不在节点目录", st.Slot)
		}
		if nd.Lane != "interview" {
			t.Errorf("槽位 %s 的 Lane=%s，应为 interview", st.Slot, nd.Lane)
		}
		switch nd.Kind {
		case "llm":
			pt := slotPromptText(cfg, st.Slot)
			if strings.TrimSpace(pt) == "" {
				t.Errorf("槽位 %s（llm）取不到提示词原文——验收要求有槽位的节点显示提示词", st.Slot)
			}
		case "tts", "asr":
			if pt := slotPromptText(cfg, st.Slot); pt != "" {
				t.Errorf("语音节点 %s 不应有提示词，got %d 字符", st.Slot, len(pt))
			}
		default:
			t.Errorf("槽位 %s 类型未知：%q", st.Slot, nd.Kind)
		}
	}
	for _, want := range []string{"S14", "S22", "S23", "S38", "iv_tts", "iv_asr"} {
		if !seen[want] {
			t.Errorf("面试线流程图缺槽位节点 %s", want)
		}
	}
}

func TestS38IsInterviewFinalReviewNotRetired(t *testing.T) {
	nd, ok := config.NodeDescByID("s38")
	if !ok {
		t.Fatal("s38 不在节点目录")
	}
	if nd.Lane != "interview" {
		t.Fatalf("s38 应为面试线终评（Lane=interview），got %q（旧目录把它当方向画像）", nd.Lane)
	}
	if nd.Kind != "llm" || nd.Slot != "S38" {
		t.Fatalf("s38 kind/slot 不对：%s/%s", nd.Kind, nd.Slot)
	}
	if !strings.Contains(nd.Calls, "InterviewReportV50") {
		t.Fatalf("s38 调用点应指向面试终评，got %q", nd.Calls)
	}
	if retiredNodeIDs["s38"] {
		t.Fatal("s38 仍被当作退役节点——它运行时仍在被 interview/report_v50.go 调用")
	}
	found := false
	for _, a := range activeNodeCatalog() {
		if a.ID == "s38" {
			found = true
		}
	}
	if !found {
		t.Fatal("activeNodeCatalog 应包含 s38（面试终评）")
	}
	// 图 API 数据源同样必须包含 s38 且有字段级 detail。
	var ov, has = nodeOverlay["s38"]
	if !has || len(ov.FieldsIn) == 0 || len(ov.FieldsOut) == 0 {
		t.Fatal("s38 缺字段级 overlay（in/out）")
	}
}

func TestFlowSlotKindClassifiesVoiceNodes(t *testing.T) {
	cases := map[string]string{
		"S14": "llm", "s22": "llm", "S38": "llm",
		"iv_tts": "tts", "iv_asr": "asr",
		"__nope__": "",
	}
	for slot, want := range cases {
		if got := flowSlotKind(slot); got != want {
			t.Errorf("flowSlotKind(%q)=%q, want %q", slot, got, want)
		}
	}
}

// TestInterviewFlowSlotPromptsAreLoaded 逐个面试槽位确认提示词来自真实 prompt 文件（非空且含任务正文）。
func TestInterviewFlowSlotPromptsAreLoaded(t *testing.T) {
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	for slot, must := range map[string]string{
		"s14": "questions",
		"s22": "qa_pairs",
		"s23": "followup",
		"s38": "transcript",
	} {
		pt := slotPromptText(cfg, slot)
		if !strings.Contains(pt, must) {
			t.Errorf("槽位 %s 提示词缺关键字段 %q（前 120 字：%.120s）", slot, must, pt)
		}
	}
}
