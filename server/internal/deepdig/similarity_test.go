package deepdig

import "testing"

// v5.0 单测（07 §1 断言金字塔·单元层）：similarity 阈值判定纯函数族。

func TestJaccardIdentical(t *testing.T) {
	a := tokenBag("负责分布式事务系统的设计与落地，使用 Kafka 与 gRPC，主导三次大促扩容")
	if jaccard(a, a) != 1 {
		t.Fatalf("同文本相似度应为 1，got %v", jaccard(a, a))
	}
}

func TestJaccardDisjoint(t *testing.T) {
	a := tokenBag("前端 React 组件开发，负责营销活动页面")
	b := tokenBag("后端 Kafka 分布式事务，大促扩容与告警治理")
	if jaccard(a, b) > 0.5 {
		t.Fatalf("无关文本相似度过高：%v", jaccard(a, b))
	}
}

func TestJaccardEmptySafe(t *testing.T) {
	if jaccard(map[string]struct{}{}, tokenBag("hello world")) != 0 {
		t.Fatal("空袋相似度应为 0")
	}
}

func TestTokenBagCJKBigrams(t *testing.T) {
	bag := tokenBag("分布式事务")
	if _, ok := bag["分布"]; !ok {
		t.Fatal("中文双字组缺失：分布")
	}
	if _, ok := bag["式事"]; !ok {
		t.Fatal("中文双字组缺失：式事")
	}
	if _, ok := tokenBag("gRPC 服务")["grpc"]; !ok {
		t.Fatal("拉丁词应归一化小写：grpc")
	}
}

func TestTokenBagNormalization(t *testing.T) {
	a := tokenBag("Kafka，大促扩容！")
	b := tokenBag("kafka 大促扩容")
	if jaccard(a, b) < 0.99 {
		t.Fatalf("标点/大小写归一化后应近似 1，got %v", jaccard(a, b))
	}
}

// 阈值语义冒烟：微调（≥0.85 方向）vs 大改（<0.85）的相对关系
func TestThresholdSemantics(t *testing.T) {
	base := "负责分布式事务系统的设计与落地，使用 Kafka 与 gRPC，主导三次大促扩容，业绩超额完成 120%。"
	tweak := base + " 获得年度优秀员工。" // 加一句话——相似度应仍很高
	major := "餐饮连锁门店运营管理，负责 30 家门店的排班与供应链，年营收 4000 万。"
	simTweak := jaccard(tokenBag(base), tokenBag(tweak))
	simMajor := jaccard(tokenBag(base), tokenBag(major))
	if simTweak <= simMajor {
		t.Fatalf("微调相似度应高于大改：%v vs %v", simTweak, simMajor)
	}
	if simTweak < SimilarityThreshold {
		t.Logf("提示：加句微调相似度 %v 低于阈值 %v——阈值语义以走查为准（06 §6 可调）", simTweak, SimilarityThreshold)
	}
}
