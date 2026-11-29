// smooth_test.go — v3.13.0 FR-A A8-1 单测：n=0→C / raw 单调 / n 单调（raw>C）/
// 100 渐近线（含 n=10⁶ 边界）/ raw 预钳 [0,100] / 禁用直出 / 无效配置直出。
package score

import (
	"math"
	"testing"
)

var tc = SmoothingCfg{Enabled: true, PriorC: 65, PriorM: 2}

func TestSmoothN0EqualsC(t *testing.T) {
	if got := Smooth(84, 0, tc); got != 65 {
		t.Fatalf("n=0 ⇒ display=C：got %v want 65", got)
	}
	if got := Smooth(100, 0, tc); got != 65 {
		t.Fatalf("n=0 raw=100 ⇒ display=C：got %v want 65", got)
	}
}

func TestSmoothRawMonotonic(t *testing.T) {
	prev := -1.0
	for raw := 0.0; raw <= 100; raw += 2.5 {
		got := Smooth(raw, 5, tc)
		if got < prev-1e-9 {
			t.Fatalf("raw 单调破坏：raw=%v display=%v < prev %v", raw, got, prev)
		}
		prev = got
	}
}

func TestSmoothNMonotonicWhenRawAboveC(t *testing.T) {
	prev := -1.0
	for n := 1; n <= 200; n++ {
		got := Smooth(84, n, tc)
		if got < prev-1e-9 {
			t.Fatalf("n 单调破坏（raw>C）：n=%v display=%v < prev %v", n, got, prev)
		}
		prev = got
	}
}

func TestSmooth100Asymptote(t *testing.T) {
	// 任何有限 n 下 display < 100（含 n=10⁶ 边界）
	for _, n := range []int{1, 5, 13, 15, 100, 10000, 1000000} {
		if got := Smooth(100, n, tc); got >= 100 {
			t.Fatalf("100 渐近线破坏：n=%v display=%v ≥ 100", n, got)
		} else {
			t.Logf("raw=100 n=%v ⇒ display=%.6f", n, Smooth(100, n, tc))
		}
	}
	// raw=100 n=5 ⇒ 90.0（A3 表：单次判分满分只显示 90）
	if got, want := Smooth(100, 5, tc), 90.0; math.Abs(got-want) > 1e-9 {
		t.Fatalf("raw=100 n=5：got %v want %v", got, want)
	}
}

func TestSmoothRawPreclamp(t *testing.T) {
	if got := Smooth(120, 5, tc); got != Smooth(100, 5, tc) {
		t.Fatalf("raw 预钳 [0,100]：120 未被钳到 100（got %v）", got)
	}
	if got := Smooth(-30, 5, tc); got != Smooth(0, 5, tc) {
		t.Fatalf("raw 预钳 [0,100]：-30 未被钳到 0（got %v）", got)
	}
	if got := Smooth(math.NaN(), 5, tc); got != Smooth(0, 5, tc) {
		t.Fatalf("NaN 输入按 0 处理（got %v）", got)
	}
}

func TestSmoothDisabledPassthrough(t *testing.T) {
	off := SmoothingCfg{Enabled: false, PriorC: 65, PriorM: 2}
	for _, raw := range []float64{0, 45, 84, 100, 120} {
		if got := Smooth(raw, 5, off); got != clamp0to100(raw) {
			t.Fatalf("enabled=false 直出 raw：raw=%v got=%v", raw, got)
		}
	}
}

func TestSmoothInvalidCfgPassthrough(t *testing.T) {
	badM := SmoothingCfg{Enabled: true, PriorC: 65, PriorM: 0}  // m≤0 退化
	badC := SmoothingCfg{Enabled: true, PriorC: 100, PriorM: 2} // C≥100 破坏渐近线
	badC2 := SmoothingCfg{Enabled: true, PriorC: 130, PriorM: 2}
	for _, cfg := range []SmoothingCfg{badM, badC, badC2} {
		if cfg.Valid() {
			t.Fatalf("无效配置被判 Valid：%+v", cfg)
		}
		if got := Smooth(84, 5, cfg); got != 84 {
			t.Fatalf("无效配置须直出 raw：cfg=%+v got=%v", cfg, got)
		}
	}
	edge := SmoothingCfg{Enabled: true, PriorC: 99.9, PriorM: 2} // C<100 边界（应可平滑）
	if badC.Valid() {
		t.Fatal("Valid 边界：C=100 应不可平滑")
	}
	if !edge.Valid() {
		t.Fatal("Valid 边界：C=99.9 应可平滑")
	}
}

func TestSmoothA3Table(t *testing.T) {
	// A3 校验表逐行（C=65, m=2）
	cases := []struct {
		name      string
		raw       float64
		n         int
		want      float64
		tolerance float64
	}{
		{"简历分 84 n=5", 84, 5, 78.571, 0.01},
		{"方向 79 n=5", 79, 5, 75.0, 0.01},
		{"方向 78 n=5", 78, 5, 74.286, 0.01},
		{"顶格 100 n=13", 100, 13, 95.333, 0.01},
		{"顶格 100 n=15", 100, 15, 95.882, 0.01},
		{"低分回归 45 n=5", 45, 5, 50.714, 0.01},
	}
	for _, c := range cases {
		got := Smooth(c.raw, c.n, tc)
		if math.Abs(got-c.want) > c.tolerance {
			t.Fatalf("%s：got %.4f want %.3f", c.name, got, c.want)
		}
	}
	// 展示增量（A8-3 核心口径）：84 + 8×采纳(+16 raw) ⇒ 78.571 → 95.333 · +16.762
	delta := SmoothDiff(100, 13, 84, 5, tc)
	if math.Abs(delta-16.762) > 0.01 {
		t.Fatalf("已确认增量：got %.4f want 16.762", delta)
	}
	if d := Round1(delta); math.Abs(d-16.8) > 1e-9 {
		t.Fatalf("Round1(16.762)=%v want 16.8", d)
	}
}

func TestSmoothRoundHelpers(t *testing.T) {
	if got := Round1(78.571); math.Abs(got-78.6) > 1e-9 {
		t.Fatalf("Round1(78.571)=%v want 78.6", got)
	}
	if got := RoundInt(78.571); got != 79 {
		t.Fatalf("RoundInt(78.571)=%v want 79", got)
	}
	if got := RoundInt(78.499); got != 78 {
		t.Fatalf("RoundInt(78.499)=%v want 78（不得二次舍入）", got)
	}
}
