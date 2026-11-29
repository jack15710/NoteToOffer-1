package campaign

import (
	"strings"
	"testing"
)

// v9.15 回归：真实模型偶发 counter_asks 空数组（v9.14 真实走查），作战包「反问 12 问」不能空着。
func TestCounterAsksFallbackAlwaysTwelveUnique(t *testing.T) {
	got := counterAsksFallback("", "", nil, nil, "", nil)
	if len(got) != 12 {
		t.Fatalf("兜底应 12 问，got %d：%v", len(got), got)
	}
	seen := map[string]bool{}
	for _, a := range got {
		if strings.TrimSpace(a) == "" {
			t.Fatal("兜底问题不得为空")
		}
		if seen[a] {
			t.Fatalf("兜底问题重复：%s", a)
		}
		seen[a] = true
	}
	// 缺字段时不得编造公司内部数字/事实（只允许「基线/程度」这类不假设答案的问法）
	for _, a := range got {
		if strings.Contains(a, "%") || strings.Contains(a, "去年") || strings.Contains(a, "目前有") {
			t.Fatalf("兜底问题不应假设公司事实：%s", a)
		}
	}
}

func TestCounterAsksFallbackUsesDeepDigFacts(t *testing.T) {
	real := []jdRealItem{
		{JDSays: "负责支付/退款核心链路稳定性与容量规划", ActuallyWants: "出过事、扛过故障、能给出降级预案的人"},
		{JDSays: "精通分布式事务、幂等与对账", ActuallyWants: "能手写 TCC 并说出幂等键设计"},
	}
	grades := []itemGrade{
		{Item: "告警与值班机制", Grade: "red"},
		{Item: "Kafka 生产级调优", Grade: "gray"},
	}
	preds := []predictionItem{{Question: "讲讲一次线上故障定位"}, {Question: "对账不平怎么兜底"}}
	got := counterAsksFallback("补强支付稳定性", "团队处在扩张期", real, grades, "同资历支付后端池", preds)
	if len(got) != 12 {
		t.Fatalf("应 12 问，got %d", len(got))
	}
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "支付/退款核心链路") {
		t.Fatalf("应锚定 JD 原文：%v", got)
	}
	if !strings.Contains(joined, "告警与值班机制") {
		t.Fatalf("应优先用红区条目：%v", got)
	}
	if !strings.Contains(joined, "支付后端池") {
		t.Fatalf("应使用候选池事实：%v", got)
	}
}
