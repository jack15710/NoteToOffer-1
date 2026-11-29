package admin2

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"pivotpath/server/internal/store"
)

func TestConfigItemDraftPublishRollback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cfg.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	if _, err := st.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES
		('pricing.brag_monthly','3.99','2026-11-16T00:00:00Z'),
		('quota.std.review_per_month','13','2026-11-16T00:00:00Z'),
		('feature.merge','true','2026-11-16T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	svc := New(st.DB)

	items, err := svc.ConfigItems()
	if err != nil || len(items) != 3 {
		t.Fatalf("ConfigItems: n=%d err=%v", len(items), err)
	}
	if items[0].Type == "" {
		t.Fatalf("配置项缺少类型: %+v", items[0])
	}

	// 类型稳定：number 不能写成 string
	if _, err := svc.SetConfigItem("tester", "pricing.brag_monthly", "4.99", ""); err == nil {
		t.Fatal("number 写成 string 应被拒绝")
	}
	// 价格必须 > 0
	if _, err := svc.SetConfigItem("tester", "pricing.brag_monthly", 0.0, ""); err == nil {
		t.Fatal("价格 0 应被拒绝")
	}
	// 直接改值（紧急路径）也要落审计
	if _, err := svc.SetConfigItem("tester", "feature.merge", false, "紧急关闭"); err != nil {
		t.Fatalf("SetConfigItem: %v", err)
	}
	if v, _ := svc.ConfigItem("feature.merge"); v.Value.(bool) != false {
		t.Fatalf("直接改值未生效: %v", v.Value)
	}

	d, err := svc.CreateConfigDraft("tester", "调价试验", map[string]any{
		"pricing.brag_monthly":       4.99,
		"quota.std.review_per_month": 15,
	})
	if err != nil {
		t.Fatalf("CreateConfigDraft: %v", err)
	}
	if d.Status != "draft" || len(d.Items) != 2 {
		t.Fatalf("draft 状态/条目不对: %+v", d)
	}
	// 建草稿不修改生效值
	cur, _ := svc.ConfigItem("pricing.brag_monthly")
	if cur.Value.(float64) != 3.99 {
		t.Fatalf("建草稿不应修改生效值: %v", cur.Value)
	}

	pub, err := svc.PublishConfigDraft(d.ID, "tester")
	if err != nil {
		t.Fatalf("PublishConfigDraft: %v", err)
	}
	if pub.Status != "published" {
		t.Fatalf("发布后状态 = %s", pub.Status)
	}
	cur, _ = svc.ConfigItem("pricing.brag_monthly")
	if cur.Value.(float64) != 4.99 {
		t.Fatalf("发布后生效值 = %v，应 4.99", cur.Value)
	}
	cur, _ = svc.ConfigItem("quota.std.review_per_month")
	if cur.Value.(float64) != 15 {
		t.Fatalf("发布后配额 = %v，应 15", cur.Value)
	}

	rb, err := svc.RollbackConfigDraft(d.ID, "tester", "回滚测试")
	if err != nil {
		t.Fatalf("RollbackConfigDraft: %v", err)
	}
	if rb.Status != "rolled_back" {
		t.Fatalf("回滚后状态 = %s", rb.Status)
	}
	cur, _ = svc.ConfigItem("pricing.brag_monthly")
	if cur.Value.(float64) != 3.99 {
		t.Fatalf("回滚后生效值 = %v，应 3.99", cur.Value)
	}
	cur, _ = svc.ConfigItem("quota.std.review_per_month")
	if cur.Value.(float64) != 13 {
		t.Fatalf("回滚后配额 = %v，应 13", cur.Value)
	}

	// 审计必须进 admin_audit（而非 config_audit）
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action IN
		('config_item_set','config_item_draft','config_item_publish','config_item_rollback')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 4 {
		t.Fatalf("admin_audit 行数 = %d，期望 ≥4", n)
	}

	// 草稿列表只返回配置项草稿
	list, err := svc.ListConfigDrafts(10)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListConfigDrafts: n=%d err=%v", len(list), err)
	}
}

func TestP2InputMapSeedPublish(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "p2map.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := New(st.DB)
	svc.EnsureP2InputMapSeed()
	svc.EnsureP2InputMapSeed() // 幂等

	vs, err := svc.P2InputMaps()
	if err != nil || len(vs) != 1 {
		t.Fatalf("种后版本数 = %d err=%v", len(vs), err)
	}
	if vs[0].Status != "published" || vs[0].Version != 1 {
		t.Fatalf("种子版本不对: %+v", vs[0])
	}
	blocks := `[{"key":"RESUME_UNITS","required":true},{"key":"PROFILE","required":true}]`
	d, err := svc.CreateP2InputMapDraft("tester", json.RawMessage(blocks))
	if err != nil {
		t.Fatalf("CreateP2InputMapDraft: %v", err)
	}
	if d.Version != 2 || d.Status != "draft" {
		t.Fatalf("新版本不对: %+v", d)
	}
	pub, err := svc.PublishP2InputMap(d.ID, "tester")
	if err != nil {
		t.Fatalf("PublishP2InputMap: %v", err)
	}
	if pub.Status != "published" {
		t.Fatalf("发布后状态 = %s", pub.Status)
	}
	old, _ := svc.P2InputMap("p2map_v1")
	if old.Status != "archived" {
		t.Fatalf("旧版本应 archived，实际 %s", old.Status)
	}
	if _, err := svc.CreateP2InputMapDraft("tester", json.RawMessage(`[]`)); err == nil {
		t.Fatal("空 blocks 应被拒绝")
	}
}

func TestPromptVersionBodyAndPublish(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "pv.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := "2026-11-16T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at) VALUES
		('pv_s51_v5','S51',5,'active','abc','s51.json','seed',?),
		('pv_s51_v6','S51',6,'draft','def','s51.json','seed',?)`, now, now); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "s51.json"), []byte(`{"slot_id":"S51"}`), 0o644)
	svc := New(st.DB)
	n, err := svc.BackfillPromptBodies(dir)
	if err != nil || n != 2 {
		t.Fatalf("BackfillPromptBodies n=%d err=%v", n, err)
	}
	d, err := svc.PromptVersionDetail("pv_s51_v5")
	if err != nil || d.Body == "" {
		t.Fatalf("body 未回填: %+v err=%v", d, err)
	}
	edited := `{"slot_id":"S51","version":5,"sections":[{"section_id":"e","body":"edited body"}]}`
	if _, err := svc.UpdatePromptVersionBody("pv_s51_v5", edited, "tester"); err != nil {
		t.Fatalf("UpdatePromptVersionBody: %v", err)
	}
	if _, err := svc.PublishPromptVersion("pv_s51_v6", "tester"); err != nil {
		t.Fatalf("PublishPromptVersion: %v", err)
	}
	old, _ := svc.PromptVersionDetail("pv_s51_v5")
	if old.Status != "retired" {
		t.Fatalf("旧版本应 retired，实际 %s", old.Status)
	}
	nw, _ := svc.PromptVersionDetail("pv_s51_v6")
	if nw.Status != "active" {
		t.Fatalf("新版本应 active，实际 %s", nw.Status)
	}
	if d.ID != "pv_s51_v5" || d.Slot != "S51" {
		t.Fatalf("版本元数据被破坏: %+v", d)
	}
}

// TestCreatePromptVersionFormatsAndSummary r10：
//   - slot JSON 槽位（S57）拒绝纯文本 body（避免发布后静默回退文件）；
//   - 纯文本槽位（P1_REVIEW_EN）允许任意正文；
//   - PromptSlotSummaries 覆盖全部槽位并正确标注运行时来源。
func TestCreatePromptVersionFormatsAndSummary(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "pv.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	svc := New(st.DB)
	now := "2026-11-16T00:00:00Z"
	slotJSON := `{"slot_id":"S57","version":4,"status":"active","sections":[{"section_id":"a","body":"x"}]}`
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_s57_v4','S57',4,'active','','s57.json','sprint0',?,?),
		      ('pv_s30_v1','S30',1,'retired','','s30.json','sprint0',?,'')`, now, slotJSON, now); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.CreatePromptVersion("tester", "S57", "not json", "bad", false); err == nil {
		t.Fatalf("slot JSON 槽位应拒绝纯文本 body")
	} else if e, ok := err.(*CodedError); !ok || e.Code != "BAD_REQUEST" {
		t.Fatalf("错误码应为 BAD_REQUEST: %T %v", err, err)
	}
	v2, err := svc.CreatePromptVersion("tester", "s57", slotJSON, "same format", false)
	if err != nil {
		t.Fatalf("合法 slot JSON 应可创建: %v", err)
	}
	if v2.Slot != "S57" || v2.Version != 5 || v2.Status != "draft" {
		t.Fatalf("新版本字段不对: %+v", v2)
	}
	if _, err := svc.UpdatePromptVersionBody(v2.ID, "still not json", "tester"); err == nil {
		t.Fatalf("编辑 active 行为坏 JSON 也应拒绝")
	}

	// 纯文本槽位：任意正文可以创建
	p1, err := svc.CreatePromptVersion("tester", "p1_review_en", "RAW P1 BODY", "text slot", true)
	if err != nil {
		t.Fatalf("纯文本槽位应允许创建: %v", err)
	}
	if p1.Status != "active" {
		t.Fatalf("publish=true 应 active: %+v", p1)
	}
	slots, err := svc.PromptSlotSummaries()
	if err != nil {
		t.Fatalf("PromptSlotSummaries: %v", err)
	}
	bySlot := map[string]PromptSlotSummary{}
	for _, s := range slots {
		bySlot[s.Slot] = s
	}
	if len(slots) != 3 { // S57 / S30 / P1_REVIEW_EN
		t.Fatalf("应覆盖 3 个槽位，实际 %d: %+v", len(slots), slots)
	}
	if s := bySlot["S57"]; s.RuntimeSource != "db" || s.ActiveVersion != 4 || s.Versions != 2 {
		t.Fatalf("S57 summary 不对: %+v", s)
	}
	if s := bySlot["S30"]; s.RuntimeSource != "file" || s.ActiveStatus != "retired" {
		t.Fatalf("S30（无 active）应回退 file: %+v", s)
	}
	if s := bySlot["P1_REVIEW_EN"]; s.RuntimeSource != "db" || s.ActiveVersion != 1 {
		t.Fatalf("P1 summary 不对: %+v", s)
	}
}

// TestSeedPromptVersionsDoesNotResurrectRetired r10：启动种子只能补缺失版本，不能把已被后台
// retire 的旧版本按文件里的 status 写回 active（否则重启复活旧 active，违反“旧 active 只 retired”）。
func TestSeedPromptVersionsDoesNotResurrectRetired(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "seed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := New(st.DB)
	dir := t.TempDir()
	write := func(version int) {
		body := []byte(`{"slot_id":"S57","version":` + jsonInt(version) + `,"status":"active","sections":[{"section_id":"a","body":"x"}]}`)
		if err := os.WriteFile(filepath.Join(dir, "s57.json"), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(4)
	if _, err := svc.SeedPromptVersions(dir); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := st.DB.QueryRow(`SELECT status FROM prompt_versions WHERE id='pv_s57_v4'`).Scan(&status); err != nil || status != "active" {
		t.Fatalf("首次注册应 active: %s err=%v", status, err)
	}
	// 模拟后台发布 v5 后 v4 retired；文件仍写 active
	if _, err := st.DB.Exec(`UPDATE prompt_versions SET status='retired' WHERE id='pv_s57_v4'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SeedPromptVersions(dir); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT status FROM prompt_versions WHERE id='pv_s57_v4'`).Scan(&status); err != nil || status != "retired" {
		t.Fatalf("重启种子把 retired 写回 active: %s err=%v", status, err)
	}
	// 新版本文件 → 追加行，不动旧行
	write(5)
	if _, err := svc.SeedPromptVersions(dir); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM prompt_versions`).Scan(&n)
	if n != 2 {
		t.Fatalf("新版本应追加一行（共 2 行），实际 %d", n)
	}
	if err := st.DB.QueryRow(`SELECT status FROM prompt_versions WHERE id='pv_s57_v5'`).Scan(&status); err != nil || status != "active" {
		t.Fatalf("v5 应 active: %s err=%v", status, err)
	}
}

func jsonInt(n int) string {
	if n == 0 {
		return "0"
	}
	negative := n < 0
	if negative {
		n = -n
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if negative {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
