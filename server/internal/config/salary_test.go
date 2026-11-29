package config

import "testing"

/* ---------- v3.6 钱途档位（能力分 → 薪资档可感知主线） ---------- */

// TestSalaryLadderFromConfig 从真实 server.json 装载档位梯子并验证升序与查询
func TestSalaryLadderFromConfig(t *testing.T) {
	m, err := New("../../config")
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	bands := m.SalaryLadder()
	if len(bands) != 5 {
		t.Fatalf("档位梯子应为 5 档（P1-P5），实际 %d", len(bands))
	}
	for i := 1; i < len(bands); i++ {
		if bands[i].MinAbility <= bands[i-1].MinAbility {
			t.Fatalf("梯子 min_ability 应严格递增：[%d]=%.0f <= [%d]=%.0f", i, bands[i].MinAbility, i-1, bands[i-1].MinAbility)
		}
	}
	cases := []struct {
		ability float64
		want    string
	}{
		{0, "P1"}, {44, "P1"}, {45, "P2"}, {52, "P2"}, {57.9, "P2"},
		{58, "P3"}, {71, "P3"}, {72, "P4"}, {85, "P4"}, {86, "P5"}, {100, "P5"},
	}
	for _, c := range cases {
		b, _, ok := m.SalaryBandAt(c.ability)
		if !ok {
			t.Fatalf("SalaryBandAt(%.1f) 应命中", c.ability)
		}
		if b.Band != c.want {
			t.Fatalf("SalaryBandAt(%.1f) 应为 %s，实际 %s", c.ability, c.want, b.Band)
		}
	}
	if m.SalaryNote() == "" {
		t.Fatal("口径说明不应为空")
	}
}

// TestSalaryBandViewNextGaps 下一档缺口：优先级降序取前 2 条 + 差距分 + 顶层无 next
func TestSalaryBandViewNextGaps(t *testing.T) {
	m, _ := New("../../config")
	gaps := []map[string]any{
		{"title": "行业洞察", "priority": "mid"},
		{"title": "谈判素材", "priority": "low"},
		{"title": "量化成果表达", "priority": "high"},
		{"title": "深水区难题", "priority": "high"},
		{"title": "叙事结构", "priority": "mid"},
	}
	v := SalaryBandView(m, 52, gaps)
	if v == nil {
		t.Fatal("视图不应为空")
	}
	cur, _ := v["current"].(map[string]any)
	if cur == nil || cur["band"] != "P2" || cur["range"] == "" {
		t.Fatalf("当前档应为 P2 带区间，实际 %v", cur)
	}
	nxt, _ := v["next"].(map[string]any)
	if nxt == nil || nxt["band"] != "P3" {
		t.Fatalf("下一档应为 P3，实际 %v", nxt)
	}
	if need, _ := nxt["ability_needed"].(float64); need != 6 {
		t.Fatalf("52 分到 P3（58）差 6 分，实际 %v", nxt["ability_needed"])
	}
	items, _ := nxt["gaps"].([]string)
	if len(items) != 2 {
		t.Fatalf("升档缺口应取前 2 条，实际 %d", len(items))
	}
	for _, it := range items {
		if it != "量化成果表达" && it != "深水区难题" {
			t.Fatalf("缺口应优先取 high 条目，实际 %q", it)
		}
	}
	ladder, _ := v["ladder"].([]SalaryBandCfg)
	if len(ladder) != 5 {
		t.Fatalf("梯子应随视图下发（5 档），实际 %d", len(ladder))
	}
	// 顶层档位（P5）没有 next
	top := SalaryBandView(m, 95, gaps)
	if _, has := top["next"]; has {
		t.Fatal("顶层档位不应有 next")
	}
	// 空梯子 → nil（防御）
	empty := &Manager{}
	if SalaryBandView(empty, 50, nil) != nil {
		t.Fatal("空梯子应返回 nil")
	}
}
