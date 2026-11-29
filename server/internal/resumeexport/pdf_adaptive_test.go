package resumeexport

import (
	"strings"
	"testing"
)

func adaptiveResume(nBullets int) *Resume {
	bullets := make([]string, 0, nBullets)
	for i := 0; i < nBullets; i++ {
		bullets = append(bullets, "Built and operated a reliable backend service that processed customer payment events, reduced p99 latency, and improved reconciliation accuracy across multiple markets.")
	}
	return &Resume{
		Name:     "Alex Chen",
		Headline: "Senior Backend Engineer",
		Contacts: []string{"alex@example.com", "+1 415 555 0100"},
		Sections: []Section{
			{ID: "summary", Type: "paragraphs", Title: "Summary", Items: []string{
				"Backend engineer with eight years of experience building payment and reconciliation systems for global commerce platforms.",
			}},
			{ID: "experience", Type: "experience", Title: "Experience", Entries: []Entry{
				{Organization: "Northwind Commerce", Role: "Senior Backend Engineer", Period: "2021 - Present", Bullets: bullets},
			}},
			{ID: "skills", Type: "skills", Title: "Skills", Groups: []SkillGroup{
				{Label: "Languages", Items: []string{"Go", "Python", "SQL"}},
				{Label: "Systems", Items: []string{"PostgreSQL", "Kafka", "Redis"}},
			}},
			{ID: "education", Type: "education", Title: "Education", Entries: []Entry{
				{Institution: "Example University", Credential: "B.S. Computer Science", Period: "2012 - 2016"},
			}},
		},
	}
}

func TestRenderPDFAdaptiveFitsSmallTarget(t *testing.T) {
	// 先找一个“基准明显超过 1 页、但收版式后能塞进 1 页”的体量。
	var r *Resume
	var basePages int
	for n := 8; n <= 80; n += 4 {
		cand := adaptiveResume(n)
		base := RenderPDFAdaptive(cand, "t01", 1000)
		if base.Pages > 1 {
			r, basePages = cand, base.Pages
			break
		}
	}
	if r == nil {
		t.Fatal("fixture 未溢出 1 页，测试无效")
	}
	fit := RenderPDFAdaptive(r, "t01", 1)
	t.Logf("adaptive fit: base=%d pages, target=1, result=%d pages, style margin=%.1f gap=%.2f line=%.2f body=%.1f, steps=%v",
		basePages, fit.Pages, fit.Style.Margin, fit.Style.GapFactor, fit.Style.LineHeight, fit.Style.BodySize, fit.Steps)
	if fit.Pages > 1 {
		t.Fatalf("自适应后仍 %d 页（base=%d，steps=%v）", fit.Pages, basePages, fit.Steps)
	}
	if fit.OverLength {
		t.Fatalf("已排进 1 页却标记 over_length，steps=%v", fit.Steps)
	}
	if !strings.HasPrefix(string(fit.Data), "%PDF") {
		t.Fatal("自适应结果不是 PDF")
	}
	if fit.Style.BodySize < adaptiveMinBody || fit.Style.BodySize > 12 {
		t.Fatalf("正文字号越界: %.2f", fit.Style.BodySize)
	}
	if fit.Style.LineHeight > 0 && fit.Style.LineHeight < adaptiveMinLine {
		t.Fatalf("行距低于下限: %.2f", fit.Style.LineHeight)
	}
}

func TestRenderPDFAdaptiveFloorAndOverLength(t *testing.T) {
	r := adaptiveResume(400) // 无论怎么收版式都排不进 1 页
	fit := RenderPDFAdaptive(r, "t01", 1)
	t.Logf("adaptive floor: result=%d pages, over=%v, style margin=%.1f gap=%.2f line=%.2f body=%.1f",
		fit.Pages, fit.OverLength, fit.Style.Margin, fit.Style.GapFactor, fit.Style.LineHeight, fit.Style.BodySize)
	if !fit.OverLength {
		t.Fatalf("排到下限仍应 over_length，实际 pages=%d style=%+v", fit.Pages, fit.Style)
	}
	if fit.Pages <= 1 {
		t.Fatalf("超大 fixture 不应只有 %d 页", fit.Pages)
	}
	if fit.Style.BodySize != adaptiveMinBody {
		t.Errorf("应到正文字号下限 %.1f，实际 %.2f", adaptiveMinBody, fit.Style.BodySize)
	}
	if fit.Style.LineHeight != adaptiveMinLine {
		t.Errorf("应到行距下限 %.1f，实际 %.2f", adaptiveMinLine, fit.Style.LineHeight)
	}
	if fit.Style.Margin != adaptiveMinMargin {
		t.Errorf("应到边距下限 %.1f，实际 %.2f", adaptiveMinMargin, fit.Style.Margin)
	}
	if fit.Style.GapFactor != adaptiveMinGap {
		t.Errorf("应到段间距下限 %.1f，实际 %.2f", adaptiveMinGap, fit.Style.GapFactor)
	}
}
