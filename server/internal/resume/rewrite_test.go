package resume

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/store"
)

// rewriteSvc 构造带一个标准/免费账号 + 已完成评审 + 档案的最小库；异步 P2 替换为 no-op，
// 只测 StartRewrite 的配额/幂等与 finalizeRewrite 的事务不变量。
func rewriteSvc(t *testing.T, tier string) (*Service, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "rewrite.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st.DB, nil, nil, "")
	if n := svc.EnsureV71Config(); n != wantSeedCount() {
		t.Fatalf("config seed=%d, want %d", n, wantSeedCount())
	}
	svc.asyncRewrite = func(string) {} // 测试不跑真实 P2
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
	if _, err := st.DB.Exec(`INSERT INTO resume_profiles(account_id,name,contacts_json,links_json,updated_at)
		VALUES('a1','Alex Chen','[]','[]',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES('rv_1','a1','sn_1','hash','professional','Backend Engineer','done',?)`, ts); err != nil {
		t.Fatal(err)
	}
	return svc, "rv_1"
}

func setCfg(t *testing.T, svc *Service, key string, val any) {
	t.Helper()
	b, _ := json.Marshal(val)
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(b), time.Now().UTC().Format(time.RFC3339), key); err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
}

func TestStartRewriteChargesNewSubmissionOnly(t *testing.T) {
	svc, reviewID := rewriteSvc(t, "standard")
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 3 {
		t.Fatalf("初始剩余 = %d，期望 3", got)
	}
	rw1, err := svc.StartRewrite("a1", reviewID, "sub_1", "modern", "en")
	if err != nil {
		t.Fatalf("首次生成失败: %v", err)
	}
	if rw1.QuotaCounted != 1 {
		t.Fatalf("首次 quota_counted = %d，期望 1", rw1.QuotaCounted)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 2 {
		t.Fatalf("首次生成后剩余 = %d，期望 2", got)
	}
	// 同 submission 重复点击：返回同一 rewrite，不扣费。
	rw2, err := svc.StartRewrite("a1", reviewID, "sub_1", "modern", "en")
	if err != nil || rw2.ID != rw1.ID {
		t.Fatalf("同 submission 幂等失败: rw2=%v err=%v", rw2, err)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 2 {
		t.Fatalf("同 submission 重试后剩余 = %d，期望仍 2（免费）", got)
	}
	// done 同 submission 仍幂等返回同一条。
	if _, err := svc.DB.Exec(`UPDATE rewrite_runs SET status='done' WHERE id=?`, rw1.ID); err != nil {
		t.Fatal(err)
	}
	rwDone, err := svc.StartRewrite("a1", reviewID, "sub_1", "modern", "en")
	if err != nil || rwDone.ID != rw1.ID || rwDone.Status != "done" {
		t.Fatalf("done 幂等失败: rw=%+v err=%v", rwDone, err)
	}
	// 新 submission = 新版本：再扣 1 次。
	rw3, err := svc.StartRewrite("a1", reviewID, "sub_2", "executive", "en")
	if err != nil || rw3.ID == rw1.ID {
		t.Fatalf("新 submission 应生成新 rewrite: rw3=%v err=%v", rw3, err)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 1 {
		t.Fatalf("新 submission 后剩余 = %d，期望 1", got)
	}
	var n int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM rewrite_runs WHERE review_id=?`, reviewID).Scan(&n)
	if n != 2 {
		t.Fatalf("rewrite_runs=%d，期望 2（同 submission 不新增）", n)
	}
}

func TestStartRewriteQuotaExceededAndPaywall(t *testing.T) {
	svc, reviewID := rewriteSvc(t, "standard")
	setCfg(t, svc, "quota.std.generate_per_month", 1)
	if _, err := svc.StartRewrite("a1", reviewID, "sub_1", "modern", "en"); err != nil {
		t.Fatalf("第 1 次应成功: %v", err)
	}
	_, err := svc.StartRewrite("a1", reviewID, "sub_2", "modern", "en")
	ee, ok := entitlements.AsError(err)
	if !ok || ee.Code != entitlements.CodeQuotaExceeded {
		t.Fatalf("第 2 个 submission 应 QUOTA_EXCEEDED，实际 %#v", err)
	}
	if ee.HTTPStatus() != 429 {
		t.Fatalf("标准额度用尽 HTTP = %d，期望 429", ee.HTTPStatus())
	}
	var n int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM rewrite_runs WHERE account_id='a1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("超限不应插入 rewrite_runs：%d", n)
	}

	// 免费账号 generate_per_month=0：PAYWALL_REQUIRED 402。
	// r91：测试期免费默认额度已放大（generate 0→50），此处钉回 0 覆盖 402 机制。
	svc2, review2 := rewriteSvc(t, "free")
	pinQuota(t, svc2, "quota.free.generate_per_month", 0)
	_, err = svc2.StartRewrite("a1", review2, "sub_1", "modern", "en")
	ee, ok = entitlements.AsError(err)
	if !ok || ee.Code != entitlements.CodePaywallRequired {
		t.Fatalf("免费账号应 PAYWALL_REQUIRED，实际 %#v", err)
	}
	if ee.HTTPStatus() != 402 {
		t.Fatalf("免费账号 HTTP = %d，期望 402", ee.HTTPStatus())
	}
}

func TestStartRewriteFailedRetryIsFree(t *testing.T) {
	svc, reviewID := rewriteSvc(t, "standard")
	rw, err := svc.StartRewrite("a1", reviewID, "sub_1", "modern", "en")
	if err != nil {
		t.Fatal(err)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 2 {
		t.Fatalf("首次后剩余 = %d", got)
	}
	// 模拟 P2 失败（RunRewrite 已退款）。
	if _, err := svc.DB.Exec(`UPDATE rewrite_runs SET status='failed', error='llm down' WHERE id=?`, rw.ID); err != nil {
		t.Fatal(err)
	}
	svc.ent().Refund("a1", entitlements.FeatureGenerate, rw.ID)
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 3 {
		t.Fatalf("失败退款后剩余 = %d，期望 3", got)
	}
	// 同 submission 重试：failed 行不能复用，必须新建 row；仍不扣费（quota_counted=0）。
	retry, err := svc.StartRewrite("a1", reviewID, "sub_1", "modern", "en")
	if err != nil {
		t.Fatalf("失败重试失败: %v", err)
	}
	if retry.ID == rw.ID || retry.Status != "queued" || retry.QuotaCounted != 0 {
		t.Fatalf("失败重试应新建 queued/quota_counted=0 的 rewrite，实际 %+v（旧 id=%s）", retry, rw.ID)
	}
	var n int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM rewrite_runs WHERE review_id=? AND submission_id='sub_1'`, reviewID).Scan(&n)
	if n != 1 {
		t.Fatalf("失败重试后 rewrite_runs=%d，期望 1（failed 旧行被新 row 替换）", n)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 3 {
		t.Fatalf("失败重试后剩余 = %d，期望仍 3（不重复扣）", got)
	}
}

func TestRunRewriteFailureRefunds(t *testing.T) {
	svc, _ := rewriteSvc(t, "standard")
	id := "rw_fail"
	if _, err := svc.ent().Consume("a1", entitlements.FeatureGenerate, id); err != nil {
		t.Fatalf("预扣失败: %v", err)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 2 {
		t.Fatalf("预扣后剩余 = %d", got)
	}
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := svc.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,status,quota_counted,created_at)
		VALUES(?,?,?,?, 'queued', 1, ?)`, id, "a1", "rv_missing", "sub_missing", ts); err != nil {
		t.Fatal(err)
	}
	svc.RunRewrite(id) // review 不存在 → fail → 退款
	var status string
	_ = svc.DB.QueryRow(`SELECT status FROM rewrite_runs WHERE id=?`, id).Scan(&status)
	if status != "failed" {
		t.Fatalf("RunRewrite 失败状态 = %s", status)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 3 {
		t.Fatalf("失败退款后剩余 = %d，期望 3", got)
	}
	// 再跑一次仍 failed：Refund 幂等，不重复加额度。
	svc.RunRewrite(id)
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 3 {
		t.Fatalf("重复失败后剩余 = %d，期望 3（退款幂等）", got)
	}
}

func TestFinalizeRewriteKeepsSingleMaster(t *testing.T) {
	svc, _ := rewriteSvc(t, "standard")
	ts := func(min int) string {
		return time.Date(2026, 11, 16, 10, min, 0, 0, time.UTC).Format(time.RFC3339)
	}
	// 旧数据最坏情况：同一账号两条 is_master=1（r13 审计证据）。
	if _, err := svc.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at) VALUES
		('ver_old1','a1','','review_rewrite','',1,'OLD TEXT 1','h1',?),
		('ver_old2','a1','','review_rewrite','ver_old1',1,'OLD TEXT 2','h2',?)`, ts(1), ts(2)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,status,quota_counted,created_at)
		VALUES('rw_final','a1','rv_1','sub_final','queued',1,?)`, ts(3)); err != nil {
		t.Fatal(err)
	}
	histID, err := svc.finalizeRewrite(rewriteFinalize{
		RewriteID: "rw_final", AccountID: "a1", TemplateID: "modern", ParentFallback: "ver_upload",
		Text: "NEW MASTER", Status: "done", P2Input: "{}", P2Output: "{}", Validation: "{}",
		Applied: 3, Skipped: 1, CostUSD: 0.01,
	})
	if err != nil {
		t.Fatalf("finalizeRewrite: %v", err)
	}
	var masters int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='a1' AND is_master=1`).Scan(&masters)
	if masters != 1 {
		t.Fatalf("is_master=1 行数 = %d，期望 1", masters)
	}
	var oldMaster int
	_ = svc.DB.QueryRow(`SELECT is_master FROM resume_history WHERE id='ver_old2'`).Scan(&oldMaster)
	if oldMaster != 0 {
		t.Fatalf("旧 master 未置 0：%d", oldMaster)
	}
	var parent, full, source, template string
	var newMaster int
	if err := svc.DB.QueryRow(`SELECT parent_id,full_text,source,is_master,template_id FROM resume_history WHERE id=?`, histID).
		Scan(&parent, &full, &source, &newMaster, &template); err != nil {
		t.Fatal(err)
	}
	if parent != "ver_old2" || full != "NEW MASTER" || source != "review_rewrite" || newMaster != 1 || template != "modern" {
		t.Fatalf("新版本行字段错误: parent=%s full=%s source=%s master=%d template=%s", parent, full, source, newMaster, template)
	}
	// 旧行正文不改。
	var oldFull string
	_ = svc.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id='ver_old1'`).Scan(&oldFull)
	if oldFull != "OLD TEXT 1" {
		t.Fatalf("旧行正文被改：%s", oldFull)
	}
	var status, newHist string
	_ = svc.DB.QueryRow(`SELECT status,new_history_id FROM rewrite_runs WHERE id='rw_final'`).Scan(&status, &newHist)
	if status != "done" || newHist != histID {
		t.Fatalf("rewrite_runs 未同事务完成: status=%s hist=%s", status, newHist)
	}
}

// TestRenderResumeTextProjects r18：projects entries 必须出现在 full_text（此前漏渲染，
// 导致 API/iOS 结果页看不到项目经历；PDF/DOCX 不受影响）。
func TestRenderResumeTextProjects(t *testing.T) {
	resume := map[string]any{
		"header": map[string]any{"name": "Yu Chen"},
		"sections": []any{
			map[string]any{"id": "projects", "type": "projects", "title": "Projects", "entries": []any{
				map[string]any{"organization": "Inventory Sync System", "role": nil, "period": nil,
					"summary": []any{map[string]any{"text": "Tech stack: Java"}},
					"bullets": []any{map[string]any{"text": "Designed idempotency checks"}}},
			}},
		},
	}
	got := renderResumeText(resume)
	for _, want := range []string{"Inventory Sync System", "Tech stack: Java", "Designed idempotency checks"} {
		if !strings.Contains(got, want) {
			t.Fatalf("projects missing %q in full_text:\n%s", want, got)
		}
	}
}

// TestRenderResumeTextVariantFlatSchema r66-qa：variant P2 的 skills items 是纯字符串、
// education entries 用 organization/role（review P2 用 {text} 与 institution/credential）。
// 旧实现两种都读不到正文，技能行渲染为 " ·  ·  ·"、教育行渲染为 " ·  · 2027"。
func TestRenderResumeTextVariantFlatSchema(t *testing.T) {
	resume := map[string]any{
		"header": map[string]any{"name": "Daniel Carter"},
		"sections": []any{
			map[string]any{"type": "skills", "title": "Technical Skills", "groups": []any{
				map[string]any{"label": nil, "items": []any{"Python", "Java", "SQL"}},
			}},
			map[string]any{"type": "education", "title": "Education", "entries": []any{
				map[string]any{"organization": "Adamas University", "role": "B.Tech, Computer Science", "period": "2027"},
			}},
		},
	}
	got := renderResumeText(resume)
	for _, want := range []string{"Python · Java · SQL", "Adamas University · B.Tech, Computer Science · 2027"} {
		if !strings.Contains(got, want) {
			t.Fatalf("variant flat schema missing %q in full_text:\n%s", want, got)
		}
	}
	if strings.Contains(got, "·  ·") {
		t.Fatalf("variant full_text still contains empty separators:\n%s", got)
	}
}

// TestStartRewriteRejectsChineseProfileName r18：英文简历不允许中文姓名直接进正文；
// 返回 422 语义的 BadInputError，且**不扣生成配额**（用户改完拼音后可再生成）。
func TestStartRewriteRejectsChineseProfileName(t *testing.T) {
	svc, reviewID := rewriteSvc(t, "standard")
	if _, err := svc.DB.Exec(`UPDATE resume_profiles SET name='陈宇' WHERE account_id='a1'`); err != nil {
		t.Fatal(err)
	}
	_, err := svc.StartRewrite("a1", reviewID, "sub_cn", "modern", "en")
	if err == nil {
		t.Fatal("中文 profile.name 应拒绝生成")
	}
	if _, ok := err.(*BadInputError); !ok {
		t.Fatalf("应为 BadInputError（422），实际 %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "英文/拼音") {
		t.Fatalf("错误提示应引导填写拼音/英文名: %v", err)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != 3 {
		t.Fatalf("拒绝后不应扣生成配额，剩余=%d", got)
	}
}

// pinQuota（r91）：把某个额度键钉成指定值（UPSERT——键不存在也能写）。
// 测试期默认额度统一放大到 50 后，验证「额度用尽 / 降级为付费墙」的机制用例需要显式钉住旧值。
func pinQuota(t *testing.T, svc *Service, key string, val any) {
	t.Helper()
	b, _ := json.Marshal(val)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := svc.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
		key, string(b), now); err != nil {
		t.Fatalf("pin %s: %v", key, err)
	}
}
