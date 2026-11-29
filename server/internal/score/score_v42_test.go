// score_v42_test.go — v4.2 纯函数单测：D9 方向加权 + D13 吻合度（scr_score_deterministic 的 Go 侧穷举证据）。
package score

import "testing"

func TestDirectionWeightedScore(t *testing.T) {
        // D9 公式：Σ(w_i×dim_i)/Σ(w_i)
        weights := map[string]float64{"D1": 1.0, "D5": 2.0}
        dims := map[string]float64{"D1": 70, "D5": 85}
        got := DirectionWeightedScore(weights, dims)
        want := (1.0*70 + 2.0*85) / 3.0
        if got != want {
                t.Fatalf("D9 加权分不符：%v vs %v", got, want)
        }
        if DirectionWeightedScore(nil, dims) != 0 {
                t.Fatal("空权重应为 0")
        }
}

func TestScreenFitScore(t *testing.T) {
        reqs := []ScreenRequirement{
                {Term: "vLLM", Class: "hard"},
                {Term: "K8s", Class: "core"},
                {Term: "英语流利", Class: "plus"},
        }
        // 边界 100：全部 strong 命中
        all := []ScreenMatch{{Term: "vLLM", Strength: "strong"}, {Term: "K8s", Strength: "strong"}, {Term: "英语流利", Strength: "strong"}}
        if got := ScreenFitScore(reqs, all); got != 100 {
                t.Fatalf("全 strong 应 100：%d", got)
        }
        // 边界 0：零命中
        if got := ScreenFitScore(reqs, nil); got != 0 {
                t.Fatalf("零命中应 0：%d", got)
        }
        // weak 半权：hard(3)×0.5 + core(2)×1 → (1.5+2)/(3+2+1) = 58.33 → 58
        got := ScreenFitScore(reqs, []ScreenMatch{{Term: "vLLM", Strength: "weak"}, {Term: "K8s", Strength: "strong"}})
        if got != 58 {
                t.Fatalf("weak 半权应 58：%d", got)
        }
        // 同表同分（确定性穷举）
        m1 := []ScreenMatch{{Term: "vLLM", Strength: "strong"}}
        m2 := []ScreenMatch{{Term: "vLLM", Strength: "strong"}}
        if ScreenFitScore(reqs, m1) != ScreenFitScore(reqs, m2) {
                t.Fatal("同表不同分——非确定性")
        }
        // 分母为 0（JD 无任何要求）
        if got := ScreenFitScore(nil, all); got != 0 {
                t.Fatalf("空要求应 0：%d", got)
        }
        // 未知 class/strength 容错为 0 权/0 强
        if got := ScreenFitScore([]ScreenRequirement{{Term: "X", Class: "unknown"}}, nil); got != 0 {
                t.Fatalf("未知 class 分母 0 应 0：%d", got)
        }
}

func TestScreenFitRedundantNotInDenominator(t *testing.T) {
        // redundant 不进分母：多余的 match 不抬分也不该改分母语义
        reqs := []ScreenRequirement{{Term: "vLLM", Class: "hard"}}
        with := []ScreenMatch{{Term: "vLLM", Strength: "strong"}, {Term: "不相关词", Strength: "strong"}}
        without := []ScreenMatch{{Term: "vLLM", Strength: "strong"}}
        if ScreenFitScore(reqs, with) != ScreenFitScore(reqs, without) {
                t.Fatal("redundant 命中不应改变吻合度")
        }
}
