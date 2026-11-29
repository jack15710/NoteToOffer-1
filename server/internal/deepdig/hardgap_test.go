// hardgap_test.go — v3.10.2 确定性硬缺口架构单元测试（纯代码零 LLM——存在性判定本就不该依赖模型）。
// 覆盖：关键词提取 / 简历命中 / 硬缺口计算（四态过滤+命中排除）/ 覆盖对账 /
// 最邻近锚点句 / 确定性模板合成（锚点必过 quote 硬闸 + 锚点≠证据声明 + unwritten 分流）。
package deepdig

import (
	"strings"
	"testing"
)

const testResume = `张三 · 后端开发 3 年
工作经历
华东建材 · 后端工程师 2023.03-至今
- 负责订单系统的设计与迭代，参与 MySQL 分库分表（按商户 ID 16 分片），支撑日均 10 万单
- 配合搭建 CI 流水线，部署脚本从 40 分钟压缩到 12 分钟
- 优化慢 SQL，核心接口 P99 从 800ms 降至 210ms
个人项目
- 简历体检工具：Go + React 单机版，GitHub 300 star
技能
Go、MySQL、Redis、CI/CD`

func TestTopicTokens(t *testing.T) {
	toks := topicTokens("容器化运维经验（K8s/Docker）")
	joined := strings.Join(toks, "|")
	for _, want := range []string{"k8s", "docker", "容器化运维经验"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("topicTokens 缺 %q：got %v", want, toks)
		}
	}
	// 长中文段的 2 字滑窗（≥4 字段才开窗）
	if !strings.Contains(joined, "容器") {
		t.Fatalf("长段 2 字滑窗缺失：got %v", toks)
	}
	// 短段（<4 字）不开窗：整段即可
	toks2 := topicTokens("量化")
	if len(toks2) != 1 || toks2[0] != "量化" {
		t.Fatalf("短段应只有整段 token：got %v", toks2)
	}
}

func TestResumeHit(t *testing.T) {
	// 命中：ASCII 词（大小写不敏感）
	if !resumeHit(testResume, "高并发架构（Redis）") {
		t.Fatal("Redis 应命中")
	}
	if !resumeHit(testResume, "MySQL 调优经验") {
		t.Fatal("MySQL 应命中")
	}
	// 命中：中文 2 字滑窗（「容器」都不在——本题用「订单」）
	if !resumeHit(testResume, "电商订单履约设计") {
		t.Fatal("订单 滑窗应命中")
	}
	// 未命中：真缺
	if resumeHit(testResume, "Kubernetes 生产运维") {
		t.Fatal("Kubernetes 简历中不存在，不应命中")
	}
	if resumeHit(testResume, "量化交易策略回测") {
		t.Fatal("量化交易不在简历（只有「简历体检工具」），「量化」两字未出现——应未命中")
	}
}

func TestComputeHardGaps(t *testing.T) {
	bench := []BenchmarkItem{
		{Topic: "MySQL 调优", State: "have", Action: "织入"},
		{Topic: "Kubernetes 生产运维", State: "gap", Action: "3 个月内完成 CKA 并在生产集群落地一次发布"},
		{Topic: "量化交易策略回测", State: "gap", Action: "补一个小型回测项目"},
		{Topic: "架构评审与技术债治理", State: "unwritten", Action: "确认是否参与过架构评审并补写"},
		{Topic: "K8s 叫法对齐", State: "terminology", Action: "术语对齐"},
		// have 态但简历其实没写 → 不算硬缺口（have/terminology 态不参与——写法/叫法问题不是缺失）
		{Topic: "技术演讲与布道", State: "have", Action: "织入"},
		// gap 态但简历命中（CI/CD 在场）→ 不算硬缺口（代码复核剔除模型误判）
		{Topic: "CI/CD 流水线搭建", State: "gap", Action: "补齐"},
		// unwritten 态但滑窗命中（「系统」在简历高频出现）→ 命中判定宁松勿紧，不算硬缺口——
		// 这类「部分在场」的语义边缘交给 LLM gap 卡与 benchmark 原文呈现，不靠硬缺口清单穷举
		{Topic: "系统设计文档沉淀", State: "unwritten", Action: "补写"},
	}
	got := ComputeHardGaps(bench, testResume)
	if len(got) != 3 {
		t.Fatalf("应得 3 条硬缺口（K8s 运维 + 量化回测 + 架构评审），got %d: %+v", len(got), got)
	}
	if got[0].Topic != "Kubernetes 生产运维" || got[0].State != "gap" {
		t.Fatalf("第 1 条应为 K8s gap 态: %+v", got[0])
	}
	if got[2].Topic != "架构评审与技术债治理" || got[2].State != "unwritten" {
		t.Fatalf("第 3 条应为架构评审 unwritten 态: %+v", got[2])
	}
	// 空输入
	if ComputeHardGaps(nil, testResume) != nil {
		t.Fatal("空 benchmark 应返回 nil")
	}
}

func TestGapCoverage(t *testing.T) {
	hards := []HardGap{
		{Topic: "Kubernetes 生产运维", State: "gap"},
		{Topic: "量化交易策略回测", State: "gap"},
	}
	// 卡覆盖了 K8s，没覆盖量化
	segs := []SegmentLLM{
		{SuggestionClass: "gap", Issues: []string{"真缺：Kubernetes 生产运维经验"}, Suggestion: "考 CKA + 生产落地", Question: "需要补齐吗"},
		{SuggestionClass: "safe", Issues: []string{"量化"}, Suggestion: "补写提案", Question: "确认"}, // safe 卡不算覆盖
	}
	missed := GapCoverage(hards, segs)
	if len(missed) != 1 || missed[0].Topic != "量化交易策略回测" {
		t.Fatalf("应只漏「量化交易策略回测」: %+v", missed)
	}
	// 全覆盖 → nil
	segs2 := append(segs, SegmentLLM{SuggestionClass: "gap", Issues: []string{"缺量化交易回测"}, Suggestion: "补回测项目", Question: "补齐吗"})
	if missed2 := GapCoverage(hards, segs2); len(missed2) != 0 {
		t.Fatalf("应全覆盖: %+v", missed2)
	}
	// 无 gap 卡 → 全漏
	if missed3 := GapCoverage(hards, nil); len(missed3) != 2 {
		t.Fatalf("无 gap 卡应全漏: %+v", missed3)
	}
}

func TestNearestSentence(t *testing.T) {
	// 重叠锚点：「容器化部署经验（K8s）」与部署句共享「部署」→ 取该句
	got := NearestSentence(testResume, "容器化部署经验（K8s）")
	if got == "" {
		t.Fatal("应能找到重叠锚点（部署句）")
	}
	if !strings.Contains(testResume, got) {
		t.Fatalf("锚点必须是简历原文逐字片段（quote 硬闸前提）: %q", got)
	}
	if !strings.Contains(got, "部署") {
		t.Fatalf("重叠锚点应命中部署句: %q", got)
	}
	// 零重叠 → 位置锚点（技能清单行：标题「技能」太短取下一句清单内容）
	pos := NearestSentence(testResume, "Kubernetes 生产运维")
	if pos == "" {
		t.Fatal("零重叠应回退位置锚点（技能清单在场）")
	}
	if !strings.Contains(testResume, pos) {
		t.Fatalf("位置锚点也必须逐字来自简历: %q", pos)
	}
	if !strings.Contains(pos, "Go") && !strings.Contains(pos, "MySQL") {
		t.Fatalf("位置锚点应为技能清单内容句: %q", pos)
	}
	// 连位置锚点都没有（无技能行的文本）→ 空串
	if got2 := NearestSentence("只写了一句负责拉新", "量化交易策略回测"); got2 != "" {
		t.Fatalf("无重叠且无技能行应返回空: %q", got2)
	}
	// 40 字封口
	long := strings.Repeat("运维部署发布上线监控告警", 20)
	if got3 := NearestSentence(long+"。", "运维部署"); len([]rune(got3)) > 40 {
		t.Fatalf("锚点应 40 字封口: %d 字", len([]rune(got3)))
	}
}

func TestSynthesizeGapSegment(t *testing.T) {
	// gap 态：重叠锚点在场（「容器化部署」与部署句重叠）
	hg := HardGap{Topic: "容器化部署经验（K8s）", State: "gap", Action: "3 个月考 CKA + 生产落地一次发布"}
	sg := SynthesizeGapSegment(hg, testResume)
	if sg.SuggestionClass != "gap" || sg.DefaultAction != "none" {
		t.Fatalf("gap 卡类目/默认动作错误: %+v", sg)
	}
	if sg.Quote != "" && !strings.Contains(testResume, sg.Quote) {
		t.Fatalf("锚点必须逐字来自简历（构造上必过硬闸）: %q", sg.Quote)
	}
	if !strings.Contains(sg.Issues[0], "容器化部署经验（K8s）") {
		t.Fatalf("issues 首条应点名缺口: %+v", sg.Issues)
	}
	if !strings.Contains(strings.Join(sg.Issues, " "), "锚点≠证据") {
		t.Fatalf("重叠锚点必须声明锚点≠证据: %+v", sg.Issues)
	}
	if sg.Suggestion != hg.Action {
		t.Fatalf("suggestion 应为 benchmark action 原文（不代写）: %q", sg.Suggestion)
	}
	// gap 态零重叠：位置锚点（补齐落点语义）
	hg1b := HardGap{Topic: "Kubernetes 生产运维", State: "gap", Action: "CKA"}
	sg1b := SynthesizeGapSegment(hg1b, testResume)
	if !strings.Contains(strings.Join(sg1b.Issues, " "), "补齐落点") {
		t.Fatalf("位置锚点应声明补齐落点语义: %+v", sg1b.Issues)
	}
	// unwritten 态：问句确认语义；无重叠无技能行 → 无锚点不声明
	hg2 := HardGap{Topic: "zzz完全无关主题zzz", State: "unwritten", Action: ""}
	sg2 := SynthesizeGapSegment(hg2, "只写了一句负责拉新")
	if sg2.Quote != "" {
		t.Fatalf("无邻近句且无技能行时锚点应留空: %q", sg2.Quote)
	}
	if !strings.Contains(sg2.Issues[0], "疑似有但没写出来") {
		t.Fatalf("unwritten 应走问句确认语义: %+v", sg2.Issues)
	}
	if len(sg2.Issues) != 1 {
		t.Fatalf("无锚点不应加锚点声明: %+v", sg2.Issues)
	}
	if !strings.Contains(sg2.Suggestion, "zzz完全无关主题zzz") {
		t.Fatalf("action 空时应给确定性补齐路径: %q", sg2.Suggestion)
	}
}

// TestHardGapProductGuarantee 产品行为断言（QA 纪律改版的核心）：
// 硬缺口清单非空时，无论 LLM 返回什么（全 safe / 部分漏），最终呈现必须覆盖全部硬缺口。
func TestHardGapProductGuarantee(t *testing.T) {
	bench := []BenchmarkItem{
		{Topic: "Kubernetes 生产运维", State: "gap", Action: "CKA"},
		{Topic: "量化交易策略回测", State: "gap", Action: "回测项目"},
		{Topic: "架构评审与技术债治理", State: "unwritten", Action: "补写"},
	}
	hards := ComputeHardGaps(bench, testResume)
	if len(hards) != 3 {
		t.Fatalf("3 条硬缺口: %d", len(hards))
	}
	// 情形 A：LLM 全 safe（v3.10.1 实测翻车场景）
	llmSegs := []SegmentLLM{
		{SuggestionClass: "safe", Quote: "负责订单系统的设计与迭代", Issues: []string{"缺结果"}, Suggestion: "补写", Question: "确认"},
	}
	missed := GapCoverage(hards, llmSegs)
	// run() 会为 missed 逐条合成——模拟 run() 的行为
	final := append(append([]SegmentLLM{}, llmSegs...), func() []SegmentLLM {
		out := make([]SegmentLLM, 0, len(missed))
		for _, hg := range missed {
			out = append(out, SynthesizeGapSegment(hg, testResume))
		}
		return out
	}()...)
	// 断言：最终产物覆盖全部硬缺口（产品行为，不是模型行为）
	if m := GapCoverage(hards, final); len(m) != 0 {
		t.Fatalf("产品保证被打破：仍有 %d 条硬缺口未呈现: %+v", len(m), m)
	}
	// 情形 B：LLM 覆盖了 1 条，剩 2 条合成
	llmSegsB := append(llmSegs, SegmentLLM{SuggestionClass: "gap", Issues: []string{"真缺：Kubernetes 生产运维"}, Suggestion: "CKA", Question: "补齐吗"})
	missedB := GapCoverage(hards, llmSegsB)
	if len(missedB) != 2 {
		t.Fatalf("应剩 2 条未覆盖: %+v", missedB)
	}
	finalB := append(append([]SegmentLLM{}, llmSegsB...), func() []SegmentLLM {
		out := make([]SegmentLLM, 0, len(missedB))
		for _, hg := range missedB {
			out = append(out, SynthesizeGapSegment(hg, testResume))
		}
		return out
	}()...)
	if m := GapCoverage(hards, finalB); len(m) != 0 {
		t.Fatalf("产品保证被打破（情形B）: %+v", m)
	}
	// 情形 C：硬缺口清单为空（简历全命中）→ 不合成任何卡，呈现 LLM 原样
	benchC := []BenchmarkItem{{Topic: "MySQL 调优", State: "gap", Action: "x"}}
	if hardsC := ComputeHardGaps(benchC, testResume); len(hardsC) != 0 {
		t.Fatalf("命中的 gap 态不应算硬缺口: %+v", hardsC)
	}
}
