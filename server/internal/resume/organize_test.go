package resume

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/runtimecfg"
	"pivotpath/server/internal/store"
)

// fakeLLM 记录调用次数/提示词，返回预置文本（organize 只走 CompleteText）。
type fakeLLM struct {
	calls  int
	prompt string
	maxTok int
	text   string
	err    error
}

func (f *fakeLLM) CompleteText(_ context.Context, _, slot, _, user string, maxTokens int, _ float64) (llm.Resp, error) {
	f.calls++
	f.prompt = user
	f.maxTok = maxTokens
	if f.err != nil {
		return llm.Resp{}, f.err
	}
	return llm.Resp{Text: f.text}, nil
}

// organizeSvc 造一个带 brag 记录的最小库（tier = free|brag|standard）。
func organizeSvc(t *testing.T, tier string, entryTexts ...string) (*Service, *fakeLLM) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "organize.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st.DB, nil, nil, "")
	if n := svc.EnsureV71Config(); n != wantSeedCount() {
		t.Fatalf("config seed=%d, want %d", n, wantSeedCount())
	}
	fake := &fakeLLM{}
	svc.LLM = fake
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@test.local',?,?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	if tier == "standard" || tier == "brag" {
		sku := "std_monthly"
		if tier == "brag" {
			sku = "brag_monthly"
		}
		if _, err := st.DB.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
			VALUES(?,?,?,'test',1,?,?)`, "e1", "a1", sku, now.Add(30*24*time.Hour).Format(time.RFC3339), ts); err != nil {
			t.Fatal(err)
		}
	}
	for i, text := range entryTexts {
		id := "we_" + itoa(i+1)
		if _, err := st.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,tags,
			sensitive_level,dedup_hash,status,origin,created_at) VALUES(?,?,?,?,?,'["backend"]','normal',?, 'active','capture',?)`,
			id, "a1", "2026-10-0"+itoa(i+1)+"T00:00:00Z", ts, text, "h"+itoa(i+1), ts); err != nil {
			t.Fatal(err)
		}
	}
	return svc, fake
}

func organizeJSON(materials string, notRec string) string {
	if notRec == "" {
		notRec = "[]"
	}
	return `{"schema_version":"brag_organize_v1","target_direction":"Backend Engineer",
		"fit_summary":{"overall":"partial","direction_fit":"Some payments evidence, thin on scale.","gaps":["ownership scope"]},
		"materials":[` + materials + `],"not_recommended":[` + notRec + `],"warnings":[]}`
}

// TestOrganizeFreeIsPaywallNoLLM 免费层：402 且一次模型都不调（核心验收）。
func TestOrganizeFreeIsPaywallNoLLM(t *testing.T) {
	svc, fake := organizeSvc(t, "free", "Built billing pipeline for payments team")
	// r91：测试期免费默认额度已放大（organize 0→50），本用例钉回 0 以覆盖 402 机制。
	pinQuota(t, svc, "quota.free.organize_per_month", 0)
	_, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil)
	ee, ok := entitlements.AsError(err)
	if !ok || ee.Code != entitlements.CodePaywallRequired || ee.HTTPStatus() != 402 {
		t.Fatalf("免费应 402 PAYWALL_REQUIRED，实际 %#v", err)
	}
	if fake.calls != 0 {
		t.Fatalf("免费层不应调用模型，实际 %d 次", fake.calls)
	}
}

// TestOrganizeQuotaExceeded429 Brag 1 次/月、标准 3 次/月；用尽 → 429 且不再调模型。
func TestOrganizeQuotaExceeded429(t *testing.T) {
	svc, fake := organizeSvc(t, "brag", "Built billing pipeline for payments team")
	fake.text = organizeJSON(`{"brag_id":"we_1","section":"experience","bullet":"Built a billing pipeline for the payments team.","why_fit":"The entry shows you built the billing pipeline for the payments team.","strength":"high","missing_facts":["scale"]}`, "")
	if _, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil); err != nil {
		t.Fatalf("第 1 次应成功: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("第 1 次调用数 = %d", fake.calls)
	}
	_, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil)
	ee, ok := entitlements.AsError(err)
	if !ok || ee.Code != entitlements.CodeQuotaExceeded || ee.HTTPStatus() != 429 {
		t.Fatalf("用尽应 429 QUOTA_EXCEEDED，实际 %#v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("用尽后不应再调模型，实际 %d 次", fake.calls)
	}
	if got := svc.Remaining("a1", entitlements.FeatureOrganize); got != 0 {
		t.Fatalf("剩余 = %d，期望 0", got)
	}
	// 标准默认 1 次/月（r17：quota.std.organize_per_month 默认取灰度 SKU grants.organize）。
	svc2, _ := organizeSvc(t, "standard", "x")
	if got := svc2.Remaining("a1", entitlements.FeatureOrganize); got != 1 {
		t.Fatalf("标准默认剩余 = %d，期望 1", got)
	}
}

// TestOrganizeValidationBeforeQuota 缺目标方向 / 无记录 → 422，且不扣配额、不调模型。
func TestOrganizeValidationBeforeQuota(t *testing.T) {
	svc, fake := organizeSvc(t, "brag", "Built billing pipeline for payments team")
	if _, err := svc.OrganizeMaterials("a1", "  ", "", "", "", nil); err == nil {
		t.Fatal("缺 target_direction 应报错")
	} else if _, ok := err.(*BadInputError); !ok {
		t.Fatalf("应为 BadInputError（422），实际 %#v", err)
	}
	svc2, fake2 := organizeSvc(t, "brag") // 没有记录
	_, err := svc2.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil)
	be, ok := err.(*BadInputError)
	if !ok || !strings.Contains(be.Msg, "先记一笔") {
		t.Fatalf("无记录应 422 并提示先记一笔，实际 %#v", err)
	}
	if fake.calls != 0 || fake2.calls != 0 {
		t.Fatalf("校验失败不应调模型: %d/%d", fake.calls, fake2.calls)
	}
	if got := svc.Remaining("a1", entitlements.FeatureOrganize); got != 1 {
		t.Fatalf("校验失败不应扣配额，剩余 = %d", got)
	}
}

// TestOrganizeFailureRefunds 模型失败 → 退款（幂等），重试可用。
func TestOrganizeFailureRefunds(t *testing.T) {
	svc, fake := organizeSvc(t, "brag", "Built billing pipeline for payments team")
	fake.err = context.DeadlineExceeded
	if _, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil); err == nil {
		t.Fatal("模型失败应返回错误")
	}
	if got := svc.Remaining("a1", entitlements.FeatureOrganize); got != 1 {
		t.Fatalf("失败退款后剩余 = %d，期望 1", got)
	}
	// JSON 坏 → 也退款。
	fake.err = nil
	fake.text = "not json"
	if _, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil); err == nil {
		t.Fatal("坏 JSON 应返回错误")
	}
	if got := svc.Remaining("a1", entitlements.FeatureOrganize); got != 1 {
		t.Fatalf("坏 JSON 退款后剩余 = %d，期望 1", got)
	}
	// 模型返回 0 条素材 → 视为失败并退款（不交付空结果）。
	fake.text = organizeJSON("", "")
	if _, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil); err == nil {
		t.Fatal("空素材应返回错误")
	}
	if got := svc.Remaining("a1", entitlements.FeatureOrganize); got != 1 {
		t.Fatalf("空素材退款后剩余 = %d，期望 1", got)
	}
}

// TestOrganizeFiltersFabrication 服务端收敛：不存在的 brag_id/空 why_fit 丢弃；
// 未覆盖条目进 not_recommended；无来源数字进 number_issues + warnings（不阻断）。
func TestOrganizeFiltersFabrication(t *testing.T) {
	svc, fake := organizeSvc(t, "brag",
		"Rebuilt the billing pipeline and cut invoice errors",
		"Ran the design review for the mobile app")
	fake.text = organizeJSON(strings.Join([]string{
		`{"brag_id":"we_1","section":"experience","bullet":"Rebuilt the billing pipeline and cut invoice errors by 35%.","why_fit":"You rebuilt the billing pipeline and cut invoice errors.","strength":"high","missing_facts":["exact error reduction"]}`,
		`{"brag_id":"we_999","section":"experience","bullet":"Led a team of 12.","why_fit":"Invented.","strength":"high","missing_facts":[]}`,
		`{"brag_id":"we_2","section":"design","bullet":"Ran the design review for the mobile app.","why_fit":"","strength":"high","missing_facts":[]}`,
	}, ","), "")
	out, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil)
	if err != nil {
		t.Fatalf("整理失败: %v", err)
	}
	if len(out.Materials) != 1 {
		t.Fatalf("materials = %d，期望 1（仅 we_1）: %+v", len(out.Materials), out.Materials)
	}
	m := out.Materials[0]
	if m.BragID != "we_1" || !m.Grounded {
		t.Fatalf("素材字段不对: %+v", m)
	}
	if len(m.NumberIssues) != 1 || m.NumberIssues[0] != "35%" {
		t.Fatalf("无来源数字应进 number_issues，实际 %+v", m.NumberIssues)
	}
	joined := strings.Join(out.Warnings, "\n")
	if !strings.Contains(joined, "we_999") {
		t.Fatalf("不存在的 brag_id 应有 warning: %s", joined)
	}
	if !strings.Contains(joined, "缺少 bullet 或 why_fit") {
		t.Fatalf("空 why_fit 应有 warning: %s", joined)
	}
	if len(out.NotRecommended) != 1 || out.NotRecommended[0].BragID != "we_2" {
		t.Fatalf("未覆盖条目应进 not_recommended: %+v", out.NotRecommended)
	}
	if out.FitSummary.Overall != "partial" || out.FitSummary.DirectionFit == "" {
		t.Fatalf("fit_summary 不对: %+v", out.FitSummary)
	}
	if out.EntriesUsed != 2 || out.Quota.Feature != entitlements.FeatureOrganize {
		t.Fatalf("entries/quota 不对: %+v", out)
	}
	if out.PromptSource != "embed" { // 未注册 prompt_versions 时回退 embed
		t.Fatalf("prompt_source = %s", out.PromptSource)
	}
	if !strings.Contains(fake.prompt, "we_1") || !strings.Contains(fake.prompt, "Backend Engineer") {
		t.Fatalf("prompt 缺少证据 id / 目标方向")
	}
	if fake.maxTok != 8000 {
		t.Fatalf("默认输出预算 = %d，期望 8000", fake.maxTok)
	}
}

// TestOrganizePromptDBOverride 走 r10 机制：启动注册 BRAG_ORGANIZE_EN → 后台改正文 → 下一次立即生效。
func TestOrganizePromptDBOverride(t *testing.T) {
	svc, fake := organizeSvc(t, "brag", "Built billing pipeline for payments team")
	runtimecfg.InvalidateAll()
	t.Cleanup(runtimecfg.InvalidateAll)
	setCfg(t, svc, "quota.brag.organize_per_month", 5) // 本用例会调用两次
	if n, err := svc.EnsureRuntimePromptSlots(); err != nil || n != len(EmbeddedRuntimePromptSlots()) {
		t.Fatalf("注册运行时槽位 n=%d err=%v", n, err)
	}
	var id string
	if err := svc.DB.QueryRow(`SELECT id FROM prompt_versions WHERE slot='BRAG_ORGANIZE_EN' AND status='active'`).Scan(&id); err != nil {
		t.Fatalf("BRAG_ORGANIZE_EN 未注册: %v", err)
	}
	body := bragOrganizeTemplate + "\n<!-- ADMIN-MARKER-9f2 -->"
	if _, err := svc.DB.Exec(`UPDATE prompt_versions SET body=? WHERE id=?`, body, id); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidatePrompt("BRAG_ORGANIZE_EN")
	fake.text = organizeJSON(`{"brag_id":"we_1","section":"experience","bullet":"Built the billing pipeline for payments.","why_fit":"You built the billing pipeline for the payments team.","strength":"medium","missing_facts":[]}`, "")
	out, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.PromptSource, "db:pv_") {
		t.Fatalf("应从 DB 读正文，实际 %s", out.PromptSource)
	}
	if !strings.Contains(fake.prompt, "ADMIN-MARKER-9f2") {
		t.Fatal("后台改的正文没有生效")
	}
	// 输出预算热改：改配置后下一次即生效。
	setCfg(t, svc, "model.brag_organize_budget_out", 5000)
	fake.text = organizeJSON(`{"brag_id":"we_1","section":"experience","bullet":"Built the billing pipeline.","why_fit":"You built the billing pipeline for payments.","strength":"medium","missing_facts":[]}`, "")
	if _, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil); err != nil {
		t.Fatal(err)
	}
	if fake.maxTok != 5000 {
		t.Fatalf("输出预算热改后 = %d，期望 5000", fake.maxTok)
	}
}

// TestOrganizeSensitiveHighSkipped 自动取记录时跳过 sensitive_level=high。
func TestOrganizeSensitiveHighSkipped(t *testing.T) {
	svc, fake := organizeSvc(t, "brag", "Built billing pipeline", "Private health note")
	if _, err := svc.DB.Exec(`UPDATE work_events SET sensitive_level='high' WHERE id='we_2'`); err != nil {
		t.Fatal(err)
	}
	fake.text = organizeJSON(`{"brag_id":"we_1","section":"experience","bullet":"Built the billing pipeline.","why_fit":"You built the billing pipeline.","strength":"medium","missing_facts":[]}`, "")
	out, err := svc.OrganizeMaterials("a1", "Backend Engineer", "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.EntriesUsed != 1 || strings.Contains(fake.prompt, "Private health note") {
		t.Fatalf("sensitive=high 应被跳过: entries=%d prompt=%q", out.EntriesUsed, tailRunes(fake.prompt, 200))
	}
}
