package resume

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/runtimecfg"
	"pivotpath/server/internal/store"
)

// newRuntimeTestService 每个用例独立临时库；全局缓存用前用后都清空，避免跨用例串味。
func newRuntimeTestService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	runtimecfg.InvalidateAll()
	t.Cleanup(func() {
		runtimecfg.InvalidateAll()
		_ = st.Close()
	})
	return &Service{DB: st.DB}, st
}

func p1TestSnapshot() *Snapshot {
	return &Snapshot{
		ID:                 "snap_test",
		CleanedText:        "Built billing pipeline",
		PreprocessingNotes: "cleaned",
		Units:              []Unit{{ID: "R001", Seq: 1, Section: "experience", Kind: "bullet", Text: "Built billing pipeline"}},
	}
}

func p1TestArgs() (targetRole, company, jd, candidateContext string) {
	return "Staff Platform Engineer", "Acme", "Own the billing platform", "8 years backend"
}

func sampleP2Input() P2Input {
	return P2Input{
		ResumeUnits:        "[R001] Built billing pipeline",
		Profile:            Profile{Name: "Ada Lovelace", Location: "Boston"},
		Target:             map[string]any{"target_title": "Staff Platform Engineer"},
		ApprovedOperations: []any{map[string]any{"revision_id": "E001"}},
		CandidateAnswers:   []any{},
		DoNotChange:        []any{},
		TermsNotToClaim:    []any{},
		KeywordGuidance:    []any{},
		StructureGuidance:  map[string]any{},
		EmphasisHints:      map[string]any{},
	}
}

func blockContent(t *testing.T, prompt, key string) string {
	t.Helper()
	open, close := "<"+key+">", "</"+key+">"
	i := strings.Index(prompt, open)
	j := strings.LastIndex(prompt, close)
	if i < 0 || j < i {
		t.Fatalf("prompt 缺少 %s 块", key)
	}
	return strings.TrimSpace(prompt[i+len(open) : j])
}

func orderOf(t *testing.T, prompt string, keys ...string) []int {
	t.Helper()
	out := make([]int, len(keys))
	for i, k := range keys {
		out[i] = strings.Index(prompt, "<"+k+">")
		if out[i] < 0 {
			t.Fatalf("prompt 缺少 %s", k)
		}
	}
	return out
}

// TestP1PromptRuntimeDBOverrideAndFallback 覆盖需求：
// active prompt body 覆盖 embed；admin 发布后切换；空 body 回退 embed；旧 active 只 retired 不删。
func TestP1PromptRuntimeDBOverrideAndFallback(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	sn := p1TestSnapshot()
	role, company, jd, ctx := p1TestArgs()

	// 1) 没有任何 prompt_versions 行 → go:embed
	base := svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(base, "five-member SIMULATED resume review panel") {
		t.Fatalf("空表应回退 embed 模板")
	}
	if !strings.Contains(base, "Staff Platform Engineer") || !strings.Contains(base, "Built billing pipeline") {
		t.Fatalf("embed 模板未渲染变量")
	}

	// 2) active body 覆盖 embed
	now := "2026-11-16T00:00:00Z"
	v1 := "CUSTOM-P1-V1 target={{JOB_TITLE}} units={{CANDIDATE_RESUME_UNITS}}"
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_p1_review_en_v1','P1_REVIEW_EN',1,'active','','','tester',?,?)`, now, v1); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidateAll()
	got := svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(got, "CUSTOM-P1-V1 target=Staff Platform Engineer") {
		t.Fatalf("active body 未覆盖 embed: %q", got[:min(len(got), 200)])
	}
	if strings.Contains(got, "five-member SIMULATED resume review panel") {
		t.Fatalf("覆盖后不应再出现 embed 正文")
	}

	// 3) 缓存已建立后再发布 v2 → 下一次调用必须用 v2（admin publish 失效缓存）
	v2 := "CUSTOM-P1-V2 target={{JOB_TITLE}}"
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_p1_review_en_v2','P1_REVIEW_EN',2,'draft','','','tester',?,?)`, now, v2); err != nil {
		t.Fatal(err)
	}
	if _, err := admin2.New(st.DB).PublishPromptVersion("pv_p1_review_en_v2", "tester"); err != nil {
		t.Fatalf("PublishPromptVersion: %v", err)
	}
	got = svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(got, "CUSTOM-P1-V2") || strings.Contains(got, "CUSTOM-P1-V1") {
		t.Fatalf("发布后运行时未切到 v2")
	}
	// 旧 active 只 retired，行与正文保留
	var status, body string
	if err := st.DB.QueryRow(`SELECT status,body FROM prompt_versions WHERE id='pv_p1_review_en_v1'`).Scan(&status, &body); err != nil {
		t.Fatal(err)
	}
	if status != "retired" || body != v1 {
		t.Fatalf("旧 active 行被破坏: status=%s body=%q", status, body)
	}

	// 4) active body 为空 → 回退 embed
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_p1_review_en_v3','P1_REVIEW_EN',3,'draft','','','tester',?,'')`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := admin2.New(st.DB).PublishPromptVersion("pv_p1_review_en_v3", "tester"); err != nil {
		t.Fatalf("PublishPromptVersion(empty): %v", err)
	}
	got = svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(got, "five-member SIMULATED resume review panel") {
		t.Fatalf("空 body 应回退 embed")
	}
}

// TestPromptRuntimeQueryFailureFallsBack 查询失败（表不可用/连接关掉）时回退 embed，不阻断主链路。
func TestPromptRuntimeQueryFailureFallsBack(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	runtimecfg.InvalidateAll()
	t.Cleanup(runtimecfg.InvalidateAll)
	svc := &Service{DB: st.DB}
	sn := p1TestSnapshot()
	role, company, jd, ctx := p1TestArgs()
	got := svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(got, "five-member SIMULATED resume review panel") {
		t.Fatalf("查询失败应回退 embed")
	}
	p2 := svc.RenderP2Input(sampleP2Input())
	if !strings.Contains(p2, "senior resume editor and finalizer") {
		t.Fatalf("P2 查询失败应回退 embed")
	}
}

func TestP2PromptRuntimeDBOverride(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	in := sampleP2Input()
	base := svc.RenderP2Input(in)
	if !strings.Contains(base, "senior resume editor and finalizer") {
		t.Fatalf("空表应回退 embed P2 模板")
	}
	now := "2026-11-16T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_p2_rewrite_en_v1','P2_REWRITE_EN',1,'active','','','tester',?,?)`, now,
		"CUSTOM-P2-V1 profile={{PROFILE}}"); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidateAll()
	got := svc.RenderP2Input(in)
	if !strings.Contains(got, "CUSTOM-P2-V1") || !strings.Contains(got, "Ada Lovelace") {
		t.Fatalf("P2 active body 未生效")
	}
	if strings.Contains(got, "senior resume editor and finalizer") {
		t.Fatalf("P2 覆盖后不应再出现 embed 正文")
	}
}

// TestP2InputMapRuntimeOrderDisableSource 覆盖需求：map 顺序、enable/disable、source 生效；
// admin 发布 v2 后下一次渲染立即变化（无需重启/手工清缓存）。
func TestP2InputMapRuntimeOrderDisableSource(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	adm := admin2.New(st.DB)
	adm.EnsureP2InputMapSeed() // v1 published
	runtimecfg.InvalidateAll()
	in := sampleP2Input()

	v1 := svc.RenderP2Input(in)
	if o := orderOf(t, v1, "RESUME_UNITS", "PROFILE", "TARGET"); !(o[0] < o[1] && o[1] < o[2]) {
		t.Fatalf("v1 顺序应为 RESUME_UNITS→PROFILE→TARGET，实际 %v", o)
	}
	if !strings.Contains(v1, "Ada Lovelace") {
		t.Fatalf("v1 应包含 PROFILE 内容")
	}

	blocks := `[
		{"key":"TARGET","source":"target","required":true},
		{"key":"RESUME_UNITS","source":"resume_units"},
		{"key":"PROFILE","enabled":false},
		{"key":"APPROVED_OPERATIONS","source":"resume_units"},
		{"key":"CANDIDATE_ANSWERS","source":"answers"},
		{"key":"DO_NOT_CHANGE"},
		{"key":"TERMS_NOT_TO_CLAIM"},
		{"key":"KEYWORD_GUIDANCE"},
		{"key":"STRUCTURE_GUIDANCE"},
		{"key":"EMPHASIS_HINTS","source":"target"}
	]`
	d, err := adm.CreateP2InputMapDraft("tester", json.RawMessage(blocks))
	if err != nil {
		t.Fatalf("CreateP2InputMapDraft: %v", err)
	}
	if _, err := adm.PublishP2InputMap(d.ID, "tester"); err != nil {
		t.Fatalf("PublishP2InputMap: %v", err)
	}
	v2 := svc.RenderP2Input(in)
	if o := orderOf(t, v2, "TARGET", "RESUME_UNITS"); !(o[0] < o[1]) {
		t.Fatalf("v2 顺序应为 TARGET→RESUME_UNITS，实际 %v", o)
	}
	if strings.Contains(v2, "<PROFILE>") || strings.Contains(v2, "Ada Lovelace") {
		t.Fatalf("禁用 PROFILE 后不应再渲染该块")
	}
	// source 重映射：APPROVED_OPERATIONS 用 resume_units 的内容；EMPHASIS_HINTS 用 target 的内容
	if got := blockContent(t, v2, "APPROVED_OPERATIONS"); got != "[R001] Built billing pipeline" {
		t.Fatalf("source 重映射失败 APPROVED_OPERATIONS=%q", got)
	}
	if got := blockContent(t, v2, "EMPHASIS_HINTS"); !strings.Contains(got, "Staff Platform Engineer") {
		t.Fatalf("source 重映射失败 EMPHASIS_HINTS=%q", got)
	}
	// 旧 published 版本只 archived，不删行
	old, err := adm.P2InputMap("p2map_v1")
	if err != nil || old.Status != "archived" {
		t.Fatalf("旧 map 版本应 archived 且保留: %+v err=%v", old, err)
	}
}

// TestP2InputMapInvalidFallsBack 覆盖需求：缺失/空/非法 map 回退代码内默认 10-block。
func TestP2InputMapInvalidFallsBack(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	adm := admin2.New(st.DB)
	adm.EnsureP2InputMapSeed()
	in := sampleP2Input()

	// 缺表/无 published：先全部 archive，模拟“没有任何可用版本”
	if _, err := st.DB.Exec(`UPDATE p2_input_map_versions SET status='archived'`); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidateAll()
	out := svc.RenderP2Input(in)
	if o := orderOf(t, out, "PROFILE", "TARGET", "RESUME_UNITS"); !(o[0] < o[1] && o[1] < o[2]) {
		t.Fatalf("无可用 map 应回退模板默认顺序，实际 %v", o)
	}
	if !strings.Contains(out, "Ada Lovelace") {
		t.Fatalf("回退默认 10-block 应包含 PROFILE")
	}

	// 非法 JSON：直接入库（绕过 admin 校验，模拟脏数据）→ 运行时回退默认
	now := "2026-11-16T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO p2_input_map_versions(id,version,blocks_json,status,created_at)
		VALUES('p2map_bad_json',9,'{"not":"an array"}','published',?)`, now); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidateAll()
	out = svc.RenderP2Input(in)
	if o := orderOf(t, out, "PROFILE", "TARGET", "RESUME_UNITS"); !(o[0] < o[1] && o[1] < o[2]) {
		t.Fatalf("非法 JSON 应回退模板默认顺序，实际 %v", o)
	}

	// 未知 key：同样回退（整张 map 不部分应用）
	if _, err := st.DB.Exec(`UPDATE p2_input_map_versions SET status='archived' WHERE id='p2map_bad_json'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO p2_input_map_versions(id,version,blocks_json,status,created_at)
		VALUES('p2map_bad_key',10,'[{"key":"TARGET"},{"key":"NOT_A_BLOCK"}]','published',?)`, now); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidateAll()
	out = svc.RenderP2Input(in)
	if !strings.Contains(out, "<PROFILE>") || !strings.Contains(out, "<EMPHASIS_HINTS>") {
		t.Fatalf("非法 key 应回退完整默认 10-block")
	}

	// 空数组：同样回退
	if _, err := st.DB.Exec(`UPDATE p2_input_map_versions SET status='archived' WHERE id='p2map_bad_key'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO p2_input_map_versions(id,version,blocks_json,status,created_at)
		VALUES('p2map_empty',11,'[]','published',?)`, now); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidateAll()
	out = svc.RenderP2Input(in)
	if !strings.Contains(out, "<PROFILE>") || !strings.Contains(out, "<EMPHASIS_HINTS>") {
		t.Fatalf("空 blocks 应回退完整默认 10-block")
	}
}

// TestP2InputMapPublishSwitchAlreadyCached 先渲染 v1 再发布 v2：下一次渲染必须用 v2。
func TestP2InputMapPublishSwitchAlreadyCached(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	adm := admin2.New(st.DB)
	adm.EnsureP2InputMapSeed()
	runtimecfg.InvalidateAll()
	in := sampleP2Input()
	_ = svc.RenderP2Input(in) // 建立 v1 缓存

	d, err := adm.CreateP2InputMapDraft("tester", json.RawMessage(`[
		{"key":"DO_NOT_CHANGE"},{"key":"TARGET"},{"key":"RESUME_UNITS"},{"key":"PROFILE"},
		{"key":"APPROVED_OPERATIONS"},{"key":"CANDIDATE_ANSWERS"},{"key":"TERMS_NOT_TO_CLAIM"},
		{"key":"KEYWORD_GUIDANCE"},{"key":"STRUCTURE_GUIDANCE"},{"key":"EMPHASIS_HINTS"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adm.PublishP2InputMap(d.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	out := svc.RenderP2Input(in)
	if o := orderOf(t, out, "DO_NOT_CHANGE", "TARGET"); !(o[0] < o[1]) {
		t.Fatalf("发布 v2 后仍用旧缓存，DO_NOT_CHANGE=%d TARGET=%d", o[0], o[1])
	}
}
