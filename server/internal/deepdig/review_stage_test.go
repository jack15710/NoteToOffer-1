package deepdig

import "testing"

// v5.0.4：S35 输入不含随手记，模型会幻觉「另见随记」——跨模块引用卡必须被丢弃。
func TestFilterCrossModuleCards(t *testing.T) {
	out := &ReviewCardsOutput{Cards: []ReviewCard{
		{ID: "ok", Revised: "把 P99 从 1.2s 降到 180ms", Reason: "补量化"},
		{ID: "bad", Revised: "（口径：稳定运行期日均，峰值另见随记）", Reason: "标注口径"},
		{ID: "bad2", SectionTitle: "随手记", Revised: "把随记里的项目补进来", Reason: "整合"},
		{ID: "ok2", Revised: "补充学习笔记与复盘方法", Reason: "体现学习方法"},
	}}
	if n := filterCrossModuleCards(out); n != 2 {
		t.Fatalf("应丢弃 2 张跨模块卡，实得 %d", n)
	}
	if len(out.Cards) != 2 || out.Cards[0].ID != "ok" || out.Cards[1].ID != "ok2" {
		t.Fatalf("应保留 ok/ok2 卡，实得 %+v", out.Cards)
	}
}
