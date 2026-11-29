package resume

import (
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/jobs"
	"pivotpath/server/internal/runtimecfg"
	"pivotpath/server/internal/store"
)

// TestEnsureRuntimePromptSlotsIdempotentAndNonDestructive
// 覆盖 r10 需求：
//   - 缺失的运行时槽位以 v1 active 注册，body=go:embed，notes 记录来源 embed；
//   - 已有行（S*）完全不动：不改状态、不改正文、不改 checksum；
//   - 重复启动幂等（第二次 0 新增）。
func TestEnsureRuntimePromptSlotsIdempotentAndNonDestructive(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	now := "2026-11-16T00:00:00Z"
	legacyBody := `{"slot_id":"S11","version":3,"status":"active","sections":[{"section_id":"a","body":"LEGACY-S11"}]}`
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_s11_v3','S11',3,'active','deadbeefdeadbeef','s11.json','sprint0',?,?)`, now, legacyBody); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_s30_v1','S30',1,'retired','0badc0de0badc0de','s30.json','sprint0',?,'')`, now); err != nil {
		t.Fatal(err)
	}

	n, err := svc.EnsureRuntimePromptSlots()
	if err != nil {
		t.Fatalf("EnsureRuntimePromptSlots: %v", err)
	}
	if want := len(EmbeddedRuntimePromptSlots()); n != want {
		t.Fatalf("应注册 %d 个运行时槽位，实际 %d", want, n)
	}
	want := map[string]string{
		"P1_REVIEW_EN": p1Template, "P2_REWRITE_EN": p2Template,
		"ALIGN_JD_EN": alignJDTemplate, "ALIGN_LIGHT_EN": alignLightTemplate,
		"DIRECTION_EXPLORE": directionTemplate, "BRAG_ORGANIZE_EN": bragOrganizeTemplate,
		jobs.SourceDiscoverySlot: jobs.SourceDiscoveryPrompt(),
		"RESUME_PARSE_EN":        resumeParseTemplate,
		"P1_REVIEW_ZH":           p1TemplateZH,
		"P2_REWRITE_ZH":          p2TemplateZH,
		"RESUME_PARSE_ZH":        resumeParseTemplateZH,
		"ALIGN_JD_ZH":            alignJDTemplateZH,
		"ALIGN_LIGHT_ZH":         alignLightTemplateZH,
	}
	for slot, body := range want {
		var id, status, notes, got string
		var ver int
		if err := st.DB.QueryRow(`SELECT id,version,status,notes,body FROM prompt_versions WHERE slot=?`, slot).
			Scan(&id, &ver, &status, &notes, &got); err != nil {
			t.Fatalf("%s 未注册: %v", slot, err)
		}
		if id != "pv_"+strings.ToLower(slot)+"_v1" || ver != 1 || status != "active" {
			t.Fatalf("%s 注册行不对: id=%s v=%d status=%s", slot, id, ver, status)
		}
		if !strings.HasPrefix(notes, "embed:") {
			t.Fatalf("%s 未记录 embed 来源: notes=%q", slot, notes)
		}
		if got != body {
			t.Fatalf("%s body 与 embed 不一致（len %d != %d）", slot, len(got), len(body))
		}
	}

	// 原有 S11 行（含正文/checksum/状态）未被触碰；S30 的 retired 状态保持。
	var status, checksum, body string
	if err := st.DB.QueryRow(`SELECT status,checksum,body FROM prompt_versions WHERE id='pv_s11_v3'`).
		Scan(&status, &checksum, &body); err != nil {
		t.Fatal(err)
	}
	if status != "active" || checksum != "deadbeefdeadbeef" || body != legacyBody {
		t.Fatalf("已有 S11 行被修改: status=%s checksum=%s bodylen=%d", status, checksum, len(body))
	}
	if err := st.DB.QueryRow(`SELECT status FROM prompt_versions WHERE id='pv_s30_v1'`).Scan(&status); err != nil || status != "retired" {
		t.Fatalf("已有 S30 retired 状态被修改: %s err=%v", status, err)
	}

	// 幂等：第二次启动 0 新增
	if n2, err := svc.EnsureRuntimePromptSlots(); err != nil || n2 != 0 {
		t.Fatalf("重复注册应幂等: n=%d err=%v", n2, err)
	}
	var total int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM prompt_versions`).Scan(&total)
	if want := 2 + len(EmbeddedRuntimePromptSlots()); total != want {
		t.Fatalf("总行数应为 2 原有 + %d 运行时 = %d，实际 %d", len(EmbeddedRuntimePromptSlots()), want, total)
	}
}

// TestEnsureRuntimePromptSlotsCoversConfiguredSlots 配置目录里的槽位若缺行（如直接构造 httpapi
// 未跑 SeedPromptVersions），也以 v1 注册；状态沿用文件声明（S30 文件是 retired）。
func TestEnsureRuntimePromptSlotsCoversConfiguredSlots(t *testing.T) {
	cm, err := config.New("../../config")
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "slots.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	runtimecfg.InvalidateAll()
	t.Cleanup(runtimecfg.InvalidateAll)

	svc := &Service{DB: st.DB, Cfg: cm}
	n, err := svc.EnsureRuntimePromptSlots()
	if err != nil {
		t.Fatalf("EnsureRuntimePromptSlots: %v", err)
	}
	// 运行时槽位 + 配置目录里的槽位（l1.json 是 L1 片段，不算槽位）。
	// r45a 起新增 BRAG_COACH_EN，期望值由配置目录实时计算，避免每加一个槽位就改测试。
	// BRAG_COACH_EN 同时出现在运行时与前缀配置目录，按唯一 slot 计数。
	wantSet := map[string]bool{}
	for _, sl := range EmbeddedRuntimePromptSlots() {
		wantSet[sl.Slot] = true
	}
	for slot := range cm.Slots() {
		wantSet[slot] = true
	}
	want := len(wantSet)
	if n != want {
		t.Fatalf("应注册 %d 条（%d 运行时 + %d 配置槽位），实际 %d", want, len(EmbeddedRuntimePromptSlots()), len(cm.Slots()), n)
	}
	var total int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM prompt_versions`).Scan(&total)
	if total != want {
		t.Fatalf("注册后应为 %d 条，实际 %d", want, total)
	}
	// 配置文件正文原样入库，状态沿用文件（S30 = retired）
	var body, status, notes string
	if err := st.DB.QueryRow(`SELECT body,status,notes FROM prompt_versions WHERE id='pv_s30_v1'`).Scan(&body, &status, &notes); err != nil {
		t.Fatal(err)
	}
	if status != "retired" || notes != "config:s30.json" || !strings.Contains(body, `"slot_id"`) {
		t.Fatalf("配置槽位注册不对: status=%s notes=%s body=%q", status, notes, body[:min(len(body), 40)])
	}
	if n2, _ := svc.EnsureRuntimePromptSlots(); n2 != 0 {
		t.Fatalf("配置槽位注册应幂等，第二次=%d", n2)
	}
}

// TestCreatePromptVersionPublishSwitchesRuntime 覆盖 admin “任意 slot 创建新版本”：
// draft 不影响运行时；publish=true 后同进程下一次 P1 构建立即用新正文，旧 active 只 retired。
func TestCreatePromptVersionPublishSwitchesRuntime(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	if _, err := svc.EnsureRuntimePromptSlots(); err != nil {
		t.Fatal(err)
	}
	sn := p1TestSnapshot()
	role, company, jd, ctx := p1TestArgs()

	got := svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(got, "five-member SIMULATED resume review panel") {
		t.Fatalf("注册的 embed body 应该被运行时使用")
	}

	adm := admin2.New(st.DB)
	// 1) 默认 draft：不影响运行时
	d2, err := adm.CreatePromptVersion("tester", "p1_review_en", "CUSTOM-P1-V2 target={{JOB_TITLE}}", "r10 draft", false)
	if err != nil {
		t.Fatalf("CreatePromptVersion: %v", err)
	}
	if d2.Slot != "P1_REVIEW_EN" || d2.Version != 2 || d2.Status != "draft" {
		t.Fatalf("新版本字段不对: %+v", d2)
	}
	if strings.Contains(svc.BuildP1Input(sn, role, company, jd, ctx, ""), "CUSTOM-P1-V2") {
		t.Fatalf("draft 不应影响运行时")
	}
	// 2) 发布 v2 → 立即生效；v1 只 retired，正文保留
	if _, err := adm.PublishPromptVersion(d2.ID, "tester"); err != nil {
		t.Fatalf("PublishPromptVersion: %v", err)
	}
	got = svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(got, "CUSTOM-P1-V2 target=Staff Platform Engineer") {
		t.Fatalf("发布 v2 后运行时未切换: %q", capRunes(got, 120))
	}
	var status, body string
	if err := st.DB.QueryRow(`SELECT status,body FROM prompt_versions WHERE id='pv_p1_review_en_v1'`).Scan(&status, &body); err != nil {
		t.Fatal(err)
	}
	if status != "retired" || body != p1Template {
		t.Fatalf("旧 active 行被破坏: status=%s bodylen=%d", status, len(body))
	}
	// 3) 创建即发布（publish=true）→ v3 active，v2 retired
	d3, err := adm.CreatePromptVersion("tester", "P1_REVIEW_EN", "CUSTOM-P1-V3 {{JOB_TITLE}}", "r10 live", true)
	if err != nil {
		t.Fatalf("CreatePromptVersion(publish): %v", err)
	}
	if d3.Version != 3 || d3.Status != "active" {
		t.Fatalf("v3 应 active: %+v", d3)
	}
	got = svc.BuildP1Input(sn, role, company, jd, ctx, "")
	if !strings.Contains(got, "CUSTOM-P1-V3 Staff Platform Engineer") {
		t.Fatalf("创建即发布未生效")
	}
	var retired int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM prompt_versions WHERE slot='P1_REVIEW_EN' AND status='retired'`).Scan(&retired)
	if retired != 2 {
		t.Fatalf("旧 active 应全部 retired（v1/v2），实际 %d", retired)
	}
	// 4) audit 留痕
	var audits int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM admin_audit WHERE action IN ('prompt_version_create','prompt_version_publish')`).Scan(&audits)
	if audits < 3 {
		t.Fatalf("admin_audit 应记录 create/publish，实际 %d", audits)
	}
}

// TestUpgradeRuntimePromptDefaultsRewritesOldEmbedSeeds 覆盖“旧 active body 不能静默压过最新默认”：
// 旧库的 P1/P2 embed 种子行（checksum 不等于当前 embed）必须在启动升级为当前正文；
// 后台自定义正文（notes 非 embed）必须保留。
func TestUpgradeRuntimePromptDefaultsRewritesOldEmbedSeeds(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	if _, err := svc.EnsureRuntimePromptSlots(); err != nil {
		t.Fatal(err)
	}
	// P1：模拟旧版 embed 种子行（notes 仍是 embed，正文是旧版）。
	oldP1 := "OLD P1 BODY — not 4.3"
	if _, err := st.DB.Exec(`UPDATE prompt_versions SET body=?,checksum=?,notes='embed:p1_review_en.txt' WHERE slot='P1_REVIEW_EN' AND status='active'`, oldP1, sha256Hex(oldP1)[:16]); err != nil {
		t.Fatal(err)
	}
	// P2：模拟已知旧 checksum 的 active 行（notes 丢失；仍必须识别）。
	var p2ID string
	if err := st.DB.QueryRow(`SELECT id FROM prompt_versions WHERE slot='P2_REWRITE_EN' AND status='active'`).Scan(&p2ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE prompt_versions SET body='OLD P2 BODY',checksum='9c6354bdbf306b9f',notes='legacy-import' WHERE id=?`, p2ID); err != nil {
		t.Fatal(err)
	}
	n, err := svc.UpgradeRuntimePromptDefaults()
	if err != nil {
		t.Fatalf("UpgradeRuntimePromptDefaults: %v", err)
	}
	if n != 2 {
		t.Fatalf("应升级 P1+P2 两条旧默认，实际 %d", n)
	}
	for _, tc := range []struct{ slot, want string }{
		{"P1_REVIEW_EN", p1Template}, {"P2_REWRITE_EN", p2Template},
	} {
		var body, checksum, notes string
		if err := st.DB.QueryRow(`SELECT body,checksum,notes FROM prompt_versions WHERE slot=? AND status='active'`, tc.slot).Scan(&body, &checksum, &notes); err != nil {
			t.Fatalf("%s active: %v", tc.slot, err)
		}
		if body != tc.want || checksum != sha256Hex(tc.want)[:16] {
			t.Fatalf("%s 未升级到当前 embed: checksum=%s len=%d want=%d", tc.slot, checksum, len(body), len(tc.want))
		}
		if !strings.Contains(notes, "default-upgraded") {
			t.Fatalf("%s 升级未留审计标记: %s", tc.slot, notes)
		}
	}
	// 已经是当前默认 → 幂等不再升级。
	if n2, err := svc.UpgradeRuntimePromptDefaults(); err != nil || n2 != 0 {
		t.Fatalf("二次升级应幂等: n=%d err=%v", n2, err)
	}

	// 自定义正文必须保留（notes 非 embed，checksum 也不在旧清单）。
	if _, err := st.DB.Exec(`UPDATE prompt_versions SET body='CUSTOM OPERATOR BODY',checksum=?,notes='admin:manual' WHERE slot='P1_REVIEW_EN' AND status='active'`, sha256Hex("CUSTOM OPERATOR BODY")[:16]); err != nil {
		t.Fatal(err)
	}
	if n3, err := svc.UpgradeRuntimePromptDefaults(); err != nil || n3 != 0 {
		t.Fatalf("自定义正文不应被升级: n=%d err=%v", n3, err)
	}
	var got string
	if err := st.DB.QueryRow(`SELECT body FROM prompt_versions WHERE slot='P1_REVIEW_EN' AND status='active'`).Scan(&got); err != nil || got != "CUSTOM OPERATOR BODY" {
		t.Fatalf("自定义 P1 被改写: %q err=%v", got, err)
	}
}

// TestDefaultRuntimePromptBodiesP1P2 默认来源必须是当前 embed（P1 4.3 / P2 最新英文）。
func TestDefaultRuntimePromptBodiesP1P2(t *testing.T) {
	p1, ok := DefaultRuntimePromptBody("P1_REVIEW_EN")
	if !ok || !strings.Contains(p1, `"schema_version": "4.3"`) {
		t.Fatalf("P1 默认必须是 4.3：ok=%v len=%d", ok, len(p1))
	}
	p2, ok := DefaultRuntimePromptBody("P2_REWRITE_EN")
	if !ok || p2 != p2Template || len(strings.Split(strings.TrimSpace(p2), "\n")) < 100 {
		t.Fatalf("P2 默认必须是当前 embed 英文版：ok=%v len=%d", ok, len(p2))
	}
	for _, sl := range EmbeddedRuntimePromptSlots() {
		if strings.TrimSpace(sl.Purpose) == "" || strings.TrimSpace(sl.Caller) == "" {
			t.Fatalf("运行时槽位缺用途/调用方: %+v", sl)
		}
	}
}
