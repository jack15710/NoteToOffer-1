// score 包测试：赋分公式与 R12 三重校验（PRD 第 6 章验收 12/13/16 的可执行口径）。
package score

import (
	"fmt"
	"testing"
)

const fakeResume = "张伟，Java后端开发工程师。负责推荐系统优化，将订单查询接口的P95响应时间从800ms降到200ms。牵头处理2023年黑五大促期间的下单超卖事故，引入了分布式锁加幂等表的双重防护方案。"

func TestValidateScoreCardOK(t *testing.T) {
	card := &ScoreCard{Total: 74, Dimensions: []Dim{
		{Name: "方向匹配", Max: 20, Score: 10, Items: []Item{{Quote: "负责推荐系统优化", Type: "deduction", Reason: "有动作无结果", Points: -4}}},
		{Name: "成果证据", Max: 20, Score: 16, Items: []Item{{Quote: "牵头处理", Type: "strength", Reason: "ownership 明确", Points: 0}}},
		{Name: "叙事力度", Max: 20, Score: 15, Items: nil},
		{Name: "结构与首屏", Max: 20, Score: 16, Items: nil},
		{Name: "关键词实证", Max: 20, Score: 17, Items: nil},
	}}
	if err := ValidateScoreCard(card, fakeResume, ResumeDimNames); err != nil {
		t.Fatalf("合法卡被拒：%v", err)
	}
}

func TestValidateScoreCardRejects(t *testing.T) {
	// ① 维度和 ≠ 总分
	bad1 := &ScoreCard{Total: 80, Dimensions: []Dim{
		{Name: "方向匹配", Max: 20, Score: 10}, {Name: "成果证据", Max: 20, Score: 16},
		{Name: "叙事力度", Max: 20, Score: 15}, {Name: "结构与首屏", Max: 20, Score: 16},
		{Name: "关键词实证", Max: 20, Score: 17},
	}}
	if err := ValidateScoreCard(bad1, fakeResume, ResumeDimNames); err == nil {
		t.Fatal("维度和≠总分未被拒（R12 ①失效）")
	}
	// ② quote 不在原文
	bad2 := &ScoreCard{Total: 74, Dimensions: []Dim{
		{Name: "方向匹配", Max: 20, Score: 10, Items: []Item{{Quote: "负责量子计算系统优化", Type: "deduction", Reason: "捏造", Points: -4}}},
		{Name: "成果证据", Max: 20, Score: 16}, {Name: "叙事力度", Max: 20, Score: 15},
		{Name: "结构与首屏", Max: 20, Score: 16}, {Name: "关键词实证", Max: 20, Score: 17},
	}}
	if err := ValidateScoreCard(bad2, fakeResume, ResumeDimNames); err == nil {
		t.Fatal("quote 逐字校验失效（R12 ②失效）")
	}
	// ③ 维度缺失
	bad3 := &ScoreCard{Total: 74, Dimensions: []Dim{
		{Name: "方向匹配", Max: 20, Score: 20}, {Name: "成果证据", Max: 20, Score: 20},
		{Name: "叙事力度", Max: 20, Score: 17}, {Name: "结构与首屏", Max: 20, Score: 17},
	}}
	if err := ValidateScoreCard(bad3, fakeResume, ResumeDimNames); err == nil {
		t.Fatal("维度缺失未被拒（R12 ③失效）")
	}
	// ④ 维度名不对（自创口径）
	bad4 := &ScoreCard{Total: 74, Dimensions: []Dim{
		{Name: "量化程度", Max: 20, Score: 10}, {Name: "成果证据", Max: 20, Score: 16},
		{Name: "叙事力度", Max: 20, Score: 15}, {Name: "结构与首屏", Max: 20, Score: 16},
		{Name: "关键词实证", Max: 20, Score: 17},
	}}
	if err := ValidateScoreCard(bad4, fakeResume, ResumeDimNames); err == nil {
		t.Fatal("自创维度名未被拒")
	}
	// ⑤ 裸分数（nil 卡）
	if err := ValidateScoreCard(nil, fakeResume, ResumeDimNames); err == nil {
		t.Fatal("裸分数未被拒（R12 红线）")
	}
}

func TestResumeBonus(t *testing.T) {
	// ≤10 条：每条采纳 +2
	segs := []SegmentState{
		{Class: ClassSafe, Status: StatusAdopted},
		{Class: ClassSafe, Status: StatusAdopted},
		{Class: ClassSafe, Status: StatusEdited},
		{Class: ClassSafe, Status: StatusRejected},
		{Class: ClassGap, Status: StatusAdopted}, // gap 永不计分
	}
	bonus, lines := ResumeBonus(segs)
	if bonus != 5 { // 2+2+1+0
		t.Fatalf("bonus=%v want 5", bonus)
	}
	if len(lines) != 4 {
		t.Fatalf("ledger lines=%d want 4（gap 不入账本计分行）", len(lines))
	}
	// 封顶 +20：11 条全采纳 → w=20/11 → 总 = 20
	var many []SegmentState
	for i := 0; i < 12; i++ {
		many = append(many, SegmentState{Class: ClassSafe, Status: StatusAdopted})
	}
	bonus2, _ := ResumeBonus(many)
	if bonus2 != 20 {
		t.Fatalf("N>10 归一化后 bonus=%v want 20", bonus2)
	}
	// 终值封顶 100
	if f := ResumeFinal(95, 20); f != 100 {
		t.Fatalf("ResumeFinal=%v want 100", f)
	}
}

func TestAbilityScore(t *testing.T) {
	a0 := 74.0
	// 10 问：5 好 3 中 2 差 → Σ=10-4=6 → m=80
	tiers := []string{"good", "good", "good", "good", "good", "fair", "fair", "fair", "poor", "poor"}
	m := SessionScore(a0, tiers)
	if m != 80 {
		t.Fatalf("m=%v want 80", m)
	}
	// 地板 40
	m2 := SessionScore(45, []string{"poor", "poor", "poor", "poor", "poor", "poor", "poor", "poor", "poor", "poor"})
	if m2 != 40 {
		t.Fatalf("地板失效：m=%v want 40", m2)
	}
	// 官方分 = (74 + 86 + 71)/3 = 77（PRD FR8.3 示例）
	off := OfficialAbility(74, []float64{86, 71})
	if fmt.Sprintf("%.1f", off) != "77.0" {
		t.Fatalf("official=%v want 77.0", off)
	}
	// 基准永不重置：只加一场 86 → (74+86)/2 = 80
	off1 := OfficialAbility(74, []float64{86})
	if fmt.Sprintf("%.1f", off1) != "80.0" {
		t.Fatalf("official(1场)=%v want 80.0", off1)
	}
	// 未面试 = 基准
	if off0 := OfficialAbility(74, nil); off0 != 74 {
		t.Fatalf("official(0场)=%v want 74", off0)
	}
}

func TestEnforceM2(t *testing.T) {
	if _, enforced := EnforceM2(95, 94); enforced {
		t.Fatal("M2≥简历1 不应触发硬保证")
	}
	m2, enforced := EnforceM2(90, 94)
	if !enforced || m2 != 94 {
		t.Fatalf("硬保证失效：m2=%v enforced=%v want 94/true", m2, enforced)
	}
}

func TestSampleClaims(t *testing.T) {
	claims := []Claim{
		{ID: "c1", Status: ClaimFair, Dimension: "技能实证"},
		{ID: "c2", Status: ClaimUntested, Dimension: "项目深度"},
		{ID: "c3", Status: ClaimPoor, Dimension: "成果规模"},
		{ID: "c4", Status: ClaimUntested, Dimension: "职责跨度"},
		{ID: "c5", Status: ClaimGood, Dimension: "成长轨迹"},
	}
	got := SampleClaims(claims, 3)
	want := []string{"c2", "c4", "c3"} // untested(入库序) > poor > 其余
	for i, w := range want {
		if got[i].ID != w {
			t.Fatalf("抽样优先级错误：pos%d=%s want %s（顺序 %v）", i, got[i].ID, w, ids(got))
		}
	}
}

func ids(cs []Claim) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

func TestMatchFactors(t *testing.T) {
	f := MatchFactors{
		Coverage:  CoverageFactor([]string{"a", "b", "c", "d"}, []string{"a", "b", "c"}, map[string]string{"d": "素材无证据，不硬写"}),
		Focus:     FocusFactor(0.9, "删除 3 段纯技术实现细节"),
		Structure: StructureFactor([]bool{true, true, true, true, true}, nil),
	}
	if f.Coverage.Score != 45 {
		t.Fatalf("coverage=%d want 45（3/4×60）", f.Coverage.Score)
	}
	if f.Focus.Score != 18 {
		t.Fatalf("focus=%d want 18", f.Focus.Score)
	}
	if f.Structure.Score != 20 {
		t.Fatalf("structure=%d want 20", f.Structure.Score)
	}
	if total := MatchTotal(f); total != 83 {
		t.Fatalf("M2=%d want 83", total)
	}
}
