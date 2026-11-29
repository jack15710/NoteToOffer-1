// diff_test.go — v3.14.0 FR-B B1 单测（验收断言 25/26）：
// 空文本 / 全同 / 全异 / 乱序重排 / 相邻 remove+add 合并 rewrite / confirmed 归类注入 /
// explained 编辑距离 / 无解释差异零例外（每块 reason_kind ∈ 四类且 reason 非空）。
package deepdig

import (
	"strings"
	"testing"
)

var cl = []ChangeLogItem{
	{SegmentID: "seg-1", Before: "负责华东大区渠道拓展", After: "牵头华东大区渠道拓展，年度新增签约商户 214 家", Reason: "动词就高 + 量化补全（你确认过的补写）"},
	{SegmentID: "seg-2", Before: "推动 CRM 落地", After: "推动 CRM 落地，人效提升 28%", Reason: "量化改写"},
}

func TestDiffEmpty(t *testing.T) {
	d := ComputeDiff("", "第一行\n第二行", nil, nil, false)
	if d.Stats.Kept != 0 || d.Stats.Added != 2 || d.Stats.OrigLines != 0 || d.Stats.NewLines != 2 {
		t.Fatalf("空原文：got %+v", d.Stats)
	}
	d2 := ComputeDiff("第一行\n第二行", "", nil, nil, false)
	if d2.Stats.Removed != 2 || d2.Stats.OrigLines != 2 || d2.Stats.NewLines != 0 {
		t.Fatalf("空交付：got %+v", d2.Stats)
	}
	d3 := ComputeDiff("", "", nil, nil, false)
	if d3 == nil || len(d3.Blocks) != 0 {
		t.Fatalf("双空：got %+v", d3)
	}
}

func TestDiffIdentical(t *testing.T) {
	txt := "a 行\n\nb 行（全角　空白）\nc 行"
	d := ComputeDiff(txt, txt, nil, nil, false)
	if d.Stats.Kept != 3 || d.Stats.Added+d.Stats.Removed+d.Stats.Rewritten != 0 {
		t.Fatalf("全同应为 3 keep：got %+v", d.Stats)
	}
	for _, b := range d.Blocks {
		if b.Op != "keep" {
			t.Fatalf("全同出现非 keep 块：%+v", b)
		}
	}
}

func TestDiffFullDiff(t *testing.T) {
	d := ComputeDiff("旧一\n旧二\n旧三", "新一\n新二\n新三", nil, nil, false)
	// 三对相邻 remove+add → 3 rewrite
	if d.Stats.Rewritten != 3 || d.Stats.Kept != 0 {
		t.Fatalf("全异应为 3 rewrite：got %+v", d.Stats)
	}
}

func TestDiffReorder(t *testing.T) {
	// 乱序重排：LCS 保序——公共子序列 [C,D,E] keep；交错序（A/B 换位）不构成公共子序列
	d := ComputeDiff(
		"A\nB\nC\nD\nE",
		"C\nD\nE\nA\nB",
		nil, nil, false)
	if d.Stats.Kept != 3 || d.Stats.Removed != 2 || d.Stats.Added != 2 {
		t.Fatalf("乱序重排应为 3 keep + 2 remove + 2 add：got %+v", d.Stats)
	}
	if d.Stats.Kept+d.Stats.Rewritten+d.Stats.Added+d.Stats.Removed != d.Stats.NewLines+d.Stats.OrigLines-3 {
		// keep 计一次、remove+add 各计一次（3 keep 与 2+2 改动 = 7 块 ≤ 10 行）
		t.Fatalf("块数守恒破坏：stats=%+v", d.Stats)
	}
}

func TestDiffRewriteMerge(t *testing.T) {
	// 相邻 remove+add 必须合并为 rewrite（成对消耗）；落单的按 remove/add
	d := ComputeDiff("一\n二\n三", "一\n改写二\n三\n新尾巴", nil, nil, false)
	if d.Stats.Rewritten != 1 || d.Stats.Added != 1 || d.Stats.Kept != 2 {
		t.Fatalf("rewrite 合并：got %+v", d.Stats)
	}
	found := false
	for _, b := range d.Blocks {
		if b.Op == "rewrite" && b.Before == "二" && b.After == "改写二" {
			found = true
		}
	}
	if !found {
		t.Fatalf("rewrite 块 before/after 不对：%+v", d.Blocks)
	}
}

func TestDiffConfirmedClassified(t *testing.T) {
	confirmed := []string{"渠道收入占比提升至 38%"}
	d := ComputeDiff("原文行",
		"原文行\n负责渠道拓展，渠道收入占比提升至 38%",
		confirmed, nil, false)
	var hit *DiffBlock
	for i, b := range d.Blocks {
		if b.Op == "add" {
			hit = &d.Blocks[i]
		}
	}
	if hit == nil {
		t.Fatalf("confirmed 用例缺 add 块：%+v", d.Blocks)
	}
	if hit.ReasonKind != "confirmed" || !strings.Contains(hit.Reason, "账本 +2") {
		t.Fatalf("confirmed 归类失败：%+v", hit)
	}
}

func TestDiffExplainedEditDistance(t *testing.T) {
	// change_log.after 与块文本编辑距离比 <0.3 → explained（挂 LLM reason）
	d := ComputeDiff("旧表述：推动 CRM 落地",
		"新表述：推动 CRM 落地，人效提升 28%",
		nil, cl, false)
	var hit *DiffBlock
	for i, b := range d.Blocks {
		if b.Op == "rewrite" {
			hit = &d.Blocks[i]
		}
	}
	if hit == nil {
		t.Fatalf("explained 用例缺 rewrite 块：%+v", d.Blocks)
	}
	if hit.ReasonKind != "explained" || hit.Reason != cl[1].Reason {
		t.Fatalf("explained 归类失败：%+v", hit)
	}
}

func TestDiffPivotCutForResume2(t *testing.T) {
	// 简历 2 孤立 remove → pivot_cut；简历 1 同形状 → minor_rewrite 兜底
	d2 := ComputeDiff("保留行\n要删的噪声行", "保留行", nil, nil, true)
	var rm *DiffBlock
	for i, b := range d2.Blocks {
		if b.Op == "remove" {
			rm = &d2.Blocks[i]
		}
	}
	if rm == nil || rm.ReasonKind != "pivot_cut" || !strings.Contains(rm.Reason, "转向裁剪") {
		t.Fatalf("resume_2 孤立 remove 应归 pivot_cut：%+v", d2.Blocks)
	}
	d1 := ComputeDiff("保留行\n要删的噪声行", "保留行", nil, nil, false)
	for _, b := range d1.Blocks {
		if b.Op == "remove" && b.ReasonKind != "minor_rewrite" {
			t.Fatalf("resume_1 remove 兜底口径： %+v", b)
		}
	}
}

func TestDiffNoUnexplainedBlocks(t *testing.T) {
	// 验收 26：blocks 中 op∈{add,rewrite,remove} 每块 reason_kind ∈ 四类且 reason 非空——零例外
	cases := []struct{ orig, deliver string }{
		{"a\nb\nc", "a\nb2\nc\n新行"},
		{"只有一行", "完全不同的一行"},
		{"x\ny\nz", "z\ny\nx"},
		{"", "空原文新增"},
		{"被删行", ""},
	}
	kinds := map[string]bool{"confirmed": true, "explained": true, "minor_rewrite": true, "pivot_cut": true}
	for _, c := range cases {
		for _, isR2 := range []bool{false, true} {
			d := ComputeDiff(c.orig, c.deliver, []string{"完全不同的一行"}, cl, isR2)
			for _, b := range d.Blocks {
				if b.Op == "keep" {
					continue
				}
				if !kinds[b.ReasonKind] || strings.TrimSpace(b.Reason) == "" {
					t.Fatalf("无解释差异（isR2=%v）：%+v", isR2, b)
				}
			}
			// stats 守恒：块数 = 行数关系
			if d.Stats.Kept+d.Stats.Added+d.Stats.Removed+d.Stats.Rewritten > d.Stats.NewLines+d.Stats.OrigLines {
				t.Fatalf("块数守恒破坏：%+v", d.Stats)
			}
		}
	}
}

func TestDiffPreviewFreeTier(t *testing.T) {
	d := ComputeDiff("旧一\n旧二\n旧三", "旧一\n新一\n新二\n新三", nil, nil, false)
	p := DiffPreview(d)
	if p == nil {
		t.Fatal("preview nil")
	}
	stats, _ := p["stats"].(DiffStats)
	if stats.Rewritten+stats.Added != 3 {
		t.Fatalf("preview stats：%+v", stats)
	}
	titles, _ := p["titles"].([]string)
	if len(titles) > 3 {
		t.Fatalf("免费层标题最多 3 条：%v", titles)
	}
	if len(titles) == 0 {
		t.Fatal("preview 标题不应为空（本例有 3 处改动）")
	}
	for _, ttl := range titles {
		if len([]rune(ttl)) > 60 {
			t.Fatalf("标题过长（含全文风险）：%q", ttl)
		}
	}
}

func TestDiffNormFullWidth(t *testing.T) {
	// 全半角空白统一：全角空格/连续空白不影响 keep 匹配
	d := ComputeDiff("华东大区　渠道拓展　214 家", "华东大区 渠渠拓展 214 家\n华东大区 渠道拓展 214 家", nil, nil, false)
	if d.Stats.Kept != 1 {
		t.Fatalf("全半角空白归一化 keep 失败：%+v", d.Stats)
	}
}
