package ledger

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// addEntryFull 插入一条 work_events（可分别控制 tags / student_tags_json / evidence_json / organized_json）。
func addEntryFull(t *testing.T, svc *Service, accountID, id, occurred, text, tagsCol, studentTags,
	evidence, organized, origin, status string) {
	t.Helper()
	if _, err := svc.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,tags,
		student_tags_json,evidence_json,organized_json,sensitive_level,dedup_hash,status,origin,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,'normal',?,?,?,?)`,
		id, accountID, occurred, occurred, text, tagsCol, studentTags, evidence, organized,
		id+"-dedup", status, origin, occurred); err != nil {
		t.Fatalf("insert %s: %v", id, err)
	}
}

func TestListEntriesSearchAndFilters(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	addAccount(t, svc, "acct_b")

	addEntryFull(t, svc, "acct_a", "we_a1", "2026-11-10", "带队参加校级黑客松，负责后端", "[]", `["teamwork"]`,
		`{"role":"Lead"}`, "", "brag", "active")
	addEntryFull(t, svc, "acct_a", "we_a2", "2026-11-11", "团建活动组织与经费结算", `["leadership"]`, `["leadership"]`,
		`{}`, "", "capture", "active")
	addEntryFull(t, svc, "acct_a", "we_a3", "2026-11-12", "Billing migration 上线", "[]", `["backend"]`,
		`{"role":"Owner","number":"3 services"}`, `{"title":"Billing 迁移","summary":"把账单服务拆开"}`, "brag", "active")
	addEntryFull(t, svc, "acct_a", "we_deleted", "2026-11-12", "团建旧记录（已删）", "[]", `["leadership"]`,
		`{}`, "", "capture", "deleted")
	addEntryFull(t, svc, "acct_b", "we_b1", "2026-11-13", "团建（别人的记录）", "[]", `["leadership"]`,
		`{}`, "", "capture", "active")

	// q：原文（中文）、标题/摘要（organized_json）、标签（student_tags_json）都能命中；
	// 只返回本人 active 行。
	items, next, total, err := svc.ListEntries("acct_a", EntryFilter{Q: "团建"})
	if err != nil || total != 1 || next != "" || len(items) != 1 || items[0].ID != "we_a2" {
		t.Fatalf("q=团建: items=%+v next=%q total=%d err=%v", items, next, total, err)
	}
	items, _, _, _ = svc.ListEntries("acct_a", EntryFilter{Q: "billing"}) // 大小写不敏感
	if len(items) != 1 || items[0].ID != "we_a3" {
		t.Fatalf("q=billing(标题): %+v", items)
	}
	items, _, _, _ = svc.ListEntries("acct_a", EntryFilter{Q: "teamwork"}) // 标签命中
	if len(items) != 1 || items[0].ID != "we_a1" {
		t.Fatalf("q=teamwork(标签): %+v", items)
	}
	// LIKE 通配符必须转义：% / _ 不应变成全量匹配。
	if items, _, total, _ := svc.ListEntries("acct_a", EntryFilter{Q: "%"}); len(items) != 0 || total != 0 {
		t.Fatalf("q=%% 应无命中（通配符已转义）: %+v", items)
	}

	// kind：brag / capture 按 origin 归类（别人 + 已删不算）。
	if items, _, total, _ := svc.ListEntries("acct_a", EntryFilter{Kind: "brag"}); total != 2 || len(items) != 2 {
		t.Fatalf("kind=brag total=%d items=%+v", total, items)
	} else {
		for _, it := range items {
			if it.Kind != "brag" {
				t.Fatalf("kind=brag 返回了 %s", it.Kind)
			}
		}
	}
	if items, _, total, _ := svc.ListEntries("acct_a", EntryFilter{Kind: "capture"}); total != 1 || len(items) != 1 || items[0].ID != "we_a2" {
		t.Fatalf("kind=capture total=%d items=%+v", total, items)
	}

	// tag：大小写不敏感、两个标签列都认。
	if items, _, total, _ := svc.ListEntries("acct_a", EntryFilter{Tag: "Leadership"}); total != 1 || items[0].ID != "we_a2" {
		t.Fatalf("tag=Leadership total=%d items=%+v", total, items)
	}

	// from/to 闭区间（含首尾）。
	items, _, total, _ = svc.ListEntries("acct_a", EntryFilter{From: "2026-11-11", To: "2026-11-12"})
	if total != 2 || len(items) != 2 {
		t.Fatalf("from/to total=%d items=%+v", total, items)
	}

	// 非法参数：逐项 422（BAD_REQUEST）。
	cases := []EntryFilter{
		{Kind: "note"}, {Missing: "star"}, {From: "2026/11/01"}, {To: "20261101"},
		{From: "2026-11-12", To: "2026-11-01"}, {Q: string(make([]rune, 101))},
	}
	for _, c := range cases {
		if _, _, _, err := svc.ListEntries("acct_a", c); err == nil {
			t.Fatalf("非法参数应失败: %+v", c)
		} else if le, ok := err.(*Error); !ok || le.Code != "BAD_REQUEST" {
			t.Fatalf("应为 BAD_REQUEST，实际 %T %v", err, err)
		}
	}

	// 跨账号：acct_b 只看到自己的一条（owner 隔离）。
	if items, _, total, _ := svc.ListEntries("acct_b", EntryFilter{}); total != 1 || items[0].ID != "we_b1" {
		t.Fatalf("acct_b 隔离失败: %+v", items)
	}
}

func TestListEntriesPagination(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	// 同一 occurred_at 的 5 条：复合游标 (occurred_at,id) 不能跳也不能重。
	for i := 1; i <= 5; i++ {
		addEntryFull(t, svc, "acct_a", fmt.Sprintf("we_p%d", i), "2026-11-10", fmt.Sprintf("第 %d 条", i),
			"[]", `["x"]`, `{}`, "", "capture", "active")
	}
	seen := []string{}
	cursor := ""
	for page := 0; page < 5; page++ {
		items, next, total, err := svc.ListEntries("acct_a", EntryFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if total != 5 {
			t.Fatalf("total_estimate 应恒为 5，实际 %d", total)
		}
		for _, it := range items {
			seen = append(seen, it.ID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 5 {
		t.Fatalf("分页收集到 %d 条，期望 5（%v）", len(seen), seen)
	}
	uniq := map[string]bool{}
	for _, id := range seen {
		if uniq[id] {
			t.Fatalf("分页重复: %s（%v）", id, seen)
		}
		uniq[id] = true
	}
	// 首尾顺序 = id DESC（occurred_at 相同时）。
	if seen[0] != "we_p5" || seen[4] != "we_p1" {
		t.Fatalf("分页顺序不对: %v", seen)
	}
	// limit 上限 50、默认 40（用 > 上限值验证不报错且返回全部 5 条）。
	if items, _, _, err := svc.ListEntries("acct_a", EntryFilter{Limit: 999}); err != nil || len(items) != 5 {
		t.Fatalf("limit 上限钳制失败: n=%d err=%v", len(items), err)
	}
	if _, _, _, err := svc.ListEntries("acct_a", EntryFilter{Cursor: "bad"}); err == nil {
		t.Fatalf("非法 cursor 应 400")
	}
}

func TestMissingEvidenceAndNumber(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")

	rows := []struct {
		id, evidence string
		wantMissing  []string
	}{
		{"we_m1", "", []string{"evidence"}},
		{"we_m2", "{}", []string{"evidence"}},
		{"we_m3", "[]", []string{"evidence"}},
		{"we_m4", `{"tags":["leadership"]}`, []string{"evidence"}}, // 只有标签 ≠ 有效证据
		{"we_m5", `{"role":"Lead"}`, []string{"number"}},
		{"we_m6", `{"role":"Lead","number":"三人"}`, []string{"number"}}, // 中文数字不算数字
		{"we_m7", `{"role":"Lead","number":"3 人"}`, []string{}},
		{"we_m8", `{"number":"20"}`, []string{}},
	}
	for i, r := range rows {
		addEntryFull(t, svc, "acct_a", r.id, fmt.Sprintf("2026-11-%02d", 1+i), "记录 "+r.id,
			"[]", `["x"]`, r.evidence, "", "capture", "active")
	}

	items, _, total, err := svc.ListEntries("acct_a", EntryFilter{Missing: "evidence"})
	if err != nil || total != 4 || len(items) != 4 {
		t.Fatalf("missing=evidence total=%d items=%+v err=%v", total, items, err)
	}
	for _, it := range items {
		if len(it.Missing) != 1 || it.Missing[0] != "evidence" {
			t.Fatalf("%s missing=%v", it.ID, it.Missing)
		}
	}
	items, _, total, err = svc.ListEntries("acct_a", EntryFilter{Missing: "number"})
	if err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("missing=number total=%d items=%+v err=%v", total, items, err)
	}
	for _, it := range items {
		if len(it.Missing) != 1 || it.Missing[0] != "number" {
			t.Fatalf("%s missing=%v", it.ID, it.Missing)
		}
	}

	// GetEntry 的单条 missing/evidence 也要对。
	e, err := svc.GetEntry("acct_a", "we_m7")
	if err != nil || len(e.Missing) != 0 || e.Evidence.Number != "3 人" || e.Evidence.Role != "Lead" {
		t.Fatalf("we_m7: %+v err=%v", e, err)
	}
	if e.Tags == nil || e.Evidence.Tags == nil {
		t.Fatalf("tags 不应为 null: entry=%+v evidence=%+v", e.Tags, e.Evidence.Tags)
	}
}

func TestUpdateEntryEvidenceAndOwner404(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	addAccount(t, svc, "acct_b")
	addEntryFull(t, svc, "acct_a", "we_e1", "2026-11-10", "社团招新", "[]", `["leadership"]`,
		`{"role":"Lead","tags":["leadership"]}`, "", "brag", "active")
	addEntryFull(t, svc, "acct_a", "we_del", "2026-11-10", "已删", "[]", `[]`, `{}`, "", "capture", "deleted")
	addEntryFull(t, svc, "acct_b", "we_b1", "2026-11-10", "别人的", "[]", `[]`, `{}`, "", "brag", "active")

	// 补全：六字段齐全 + 数字 → missing 清空。
	upd, err := svc.UpdateEntryEvidence("acct_a", "we_e1", Evidence{
		Role: "Lead", Scale: "12 人团队", Action: "拆解招新流程", Result: "报名 +40%", Number: "40%", Artifact: "https://x",
	})
	if err != nil {
		t.Fatalf("UpdateEntryEvidence: %v", err)
	}
	if len(upd.Missing) != 0 || upd.Evidence.Result != "报名 +40%" || upd.Evidence.Number != "40%" {
		t.Fatalf("补全结果不对: %+v", upd)
	}
	// Tags 传 nil（请求体没带）→ 保留原能力标签，不误清空。
	if len(upd.Evidence.Tags) != 1 || upd.Evidence.Tags[0] != "leadership" {
		t.Fatalf("tags 应保留: %+v", upd.Evidence.Tags)
	}
	// 落库后重新读取一致（只更新 evidence_json，其它字段不动）。
	got, _ := svc.GetEntry("acct_a", "we_e1")
	if got.Text != "社团招新" || got.Kind != "brag" || got.Evidence.Scale != "12 人团队" {
		t.Fatalf("重读不一致: %+v", got)
	}
	// missing=evidence 队列减少到 0。
	if _, _, total, _ := svc.ListEntries("acct_a", EntryFilter{Missing: "evidence"}); total != 0 {
		t.Fatalf("补全后 missing=evidence 仍有 %d 条", total)
	}

	// owner 404：别人的记录 / 已删除 / 不存在，一律 NOT_FOUND（不泄漏存在性）。
	for _, id := range []string{"we_b1", "we_del", "we_nope"} {
		if _, err := svc.UpdateEntryEvidence("acct_a", id, Evidence{Role: "x"}); err == nil {
			t.Fatalf("%s 应 404", id)
		} else if le, ok := err.(*Error); !ok || le.Code != "NOT_FOUND" {
			t.Fatalf("%s 应为 NOT_FOUND，实际 %T %v", id, err, err)
		}
	}
	if _, err := svc.GetEntry("acct_a", "we_b1"); err == nil {
		t.Fatalf("GetEntry 跨账号应 404")
	}
	// 非法输入：单字段超长。
	if _, err := svc.UpdateEntryEvidence("acct_a", "we_e1", Evidence{Role: string(make([]rune, 501))}); err == nil {
		t.Fatalf("超长证据应 400")
	}
}

func TestActivityHeatmap(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	addAccount(t, svc, "acct_b")

	today := time.Now().UTC()
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format("2006-01-02") }
	// 今天 2 条、昨天 1 条、前天 1 条、断 1 天、5 天前 1 条、窗口外 100 天前 1 条。
	addEntryFull(t, svc, "acct_a", "we_t1", day(0), "今天 1", "[]", `[]`, `{}`, "", "capture", "active")
	addEntryFull(t, svc, "acct_a", "we_t2", day(0), "今天 2", "[]", `[]`, `{}`, "", "brag", "active")
	addEntryFull(t, svc, "acct_a", "we_y1", day(-1), "昨天", "[]", `[]`, `{}`, "", "capture", "active")
	addEntryFull(t, svc, "acct_a", "we_d2", day(-2), "前天", "[]", `[]`, `{}`, "", "capture", "active")
	addEntryFull(t, svc, "acct_a", "we_d5", day(-5), "五天前", "[]", `[]`, `{}`, "", "capture", "active")
	addEntryFull(t, svc, "acct_a", "we_old", day(-100), "窗口外", "[]", `[]`, `{}`, "", "capture", "active")
	addEntryFull(t, svc, "acct_a", "we_del", day(0), "已删", "[]", `[]`, `{}`, "", "capture", "deleted")
	addEntryFull(t, svc, "acct_b", "we_b1", day(0), "别人的", "[]", `[]`, `{}`, "", "capture", "active")

	a, err := svc.Activity("acct_a", 90)
	if err != nil {
		t.Fatalf("Activity: %v", err)
	}
	if a.Days != 90 || len(a.Series) != 90 {
		t.Fatalf("days/series: %d/%d", a.Days, len(a.Series))
	}
	if a.Series[len(a.Series)-1].Date != day(0) || a.Series[0].Date != day(-89) {
		t.Fatalf("series 边界不对: first=%s last=%s", a.Series[0].Date, a.Series[len(a.Series)-1].Date)
	}
	byDate := map[string]int{}
	for _, d := range a.Series {
		byDate[d.Date] = d.Count
	}
	if byDate[day(0)] != 2 || byDate[day(-1)] != 1 || byDate[day(-2)] != 1 || byDate[day(-5)] != 1 {
		t.Fatalf("按日计数不对: %+v", byDate)
	}
	if byDate[day(-3)] != 0 || byDate[day(-4)] != 0 {
		t.Fatalf("空日应为 0: %+v", byDate)
	}
	if a.Streak != 3 {
		t.Fatalf("streak 应为 3（今天/昨天/前天），实际 %d", a.Streak)
	}
	// total = 全部 active（含窗口外 100 天那条），且与 Summary 的 captures_total 同口径。
	if a.Total != 6 {
		t.Fatalf("total 应为 6（不含已删/别人的），实际 %d", a.Total)
	}
	sum, err := svc.Summary("acct_a")
	if err != nil || sum.CapturesTotal != a.Total {
		t.Fatalf("total 与 summary 不一致: activity=%d summary=%d err=%v", a.Total, sum.CapturesTotal, err)
	}

	// days 参数：7 天窗口；0 → 默认 90；超上限 → BAD_REQUEST。
	if a7, _ := svc.Activity("acct_a", 7); a7.Days != 7 || len(a7.Series) != 7 || a7.Streak != 3 {
		t.Fatalf("days=7: %+v", a7)
	}
	if a0, _ := svc.Activity("acct_a", 0); a0.Days != 90 {
		t.Fatalf("days=0 应默认 90: %d", a0.Days)
	}
	if _, err := svc.Activity("acct_a", 400); err == nil {
		t.Fatalf("days=400 应 400")
	}
	// 别人的账号只看到自己的数据。
	if ab, _ := svc.Activity("acct_b", 90); ab.Total != 1 || ab.Streak != 1 {
		t.Fatalf("acct_b activity 隔离失败: %+v", ab)
	}

	// 空账号：series 全 0、streak 0、total 0（无数据友好空态）。
	addAccount(t, svc, "acct_empty")
	if ae, _ := svc.Activity("acct_empty", 90); ae.Total != 0 || ae.Streak != 0 || len(ae.Series) != 90 {
		t.Fatalf("空账号 activity: %+v", ae)
	}
}

// 证据 JSON 必须始终编码成对象（iOS 侧 evidence 六字段非可选），空证据也要是 {} 而不是 null。
func TestEvidenceJSONShape(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	addEntryFull(t, svc, "acct_a", "we_s1", "2026-11-10", "无证据", "[]", `[]`, ``, "", "capture", "active")
	e, err := svc.GetEntry("acct_a", "we_s1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(e)
	if !json.Valid(b) || e.Missing[0] != "evidence" {
		t.Fatalf("entry json: %s missing=%v", b, e.Missing)
	}
	if e.Evidence.Role != "" || e.Evidence.Tags == nil || e.Tags == nil {
		t.Fatalf("空证据应零值且 tags=[]: %+v", e)
	}
}
