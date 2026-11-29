package configcatalog

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

/* ---------- helpers（r30 商品 ID 改名） ---------- */

// legacyStoreCatalogItems 返回 r29 形态的 9 个 SKU：字段/权益完整，但 8 个非学生
// SKU 仍是改名前旧商品 ID，gray_invite 保持空。
func legacyStoreCatalogItems() []CatalogSKU {
	items := DefaultCatalogSKUs()
	for i := range items {
		if target, ok := storeProductIDMigrationTargets[items[i].ID]; ok {
			items[i].StoreProductID = target.Old
		}
	}
	return items
}

func catalogStoreIDsByID(t *testing.T, stored string) map[string]string {
	t.Helper()
	items, err := ParseCatalogSKUs(stored)
	if err != nil {
		t.Fatalf("迁移后 catalog.skus 不可解析: %v", err)
	}
	out := map[string]string{}
	for _, it := range items {
		out[it.ID] = it.StoreProductID
	}
	return out
}

func assertStoreProductIDs(t *testing.T, got map[string]string, want map[string]string) {
	t.Helper()
	for id, w := range want {
		if got[id] != w {
			t.Fatalf("%s store_product_id = %q，期望 %q（全部: %v）", id, got[id], w, got)
		}
	}
}

/* ---------- 默认映射 ---------- */

func TestDefaultStoreProductIDsRenamed(t *testing.T) {
	want := map[string]string{
		"brag_monthly":           storeProductIDBragMonthly,
		"brag_intro_first_month": storeProductIDBragIntro,
		"brag_annual":            storeProductIDBragAnnual,
		"std_monthly":            storeProductIDStdMonthly,
		"std_quarterly":          storeProductIDStdQuarterly,
		"std_annual":             storeProductIDStdAnnual,
		"interview_pack":         storeProductIDInterviewPack,
		"review_single":          storeProductIDReviewSingle,
	}
	if len(storeProductIDMigrationTargets) != len(want) {
		t.Fatalf("迁移映射 %d 个 SKU，期望 %d", len(storeProductIDMigrationTargets), len(want))
	}
	items := DefaultCatalogSKUs()
	got := map[string]string{}
	for _, it := range items {
		got[it.ID] = it.StoreProductID
		if it.ID == InviteSKUID && it.StoreProductID != "" {
			t.Fatalf("gray_invite 默认商品 ID 应为空，实际 %q", it.StoreProductID)
		}
	}
	assertStoreProductIDs(t, got, want)
	for id, target := range storeProductIDMigrationTargets {
		if got[id] != target.New {
			t.Fatalf("%s 默认 ID = %q，与迁移目标 %q 不一致", id, got[id], target.New)
		}
	}
	// 出厂 JSON（Seed 写入值）里不能再有旧前缀。
	if strings.Contains(DefaultCatalogSKUsJSON, "com.pivotpath.") {
		t.Fatalf("出厂 catalog.skus JSON 仍含 com.pivotpath.*: %s", DefaultCatalogSKUsJSON)
	}
	// SKUs() 是订阅默认值的唯一来源，也必须同步。
	for _, def := range SKUs() {
		if w, ok := want[def.ID]; ok && def.StoreProductID != w {
			t.Fatalf("SKUs() %s 商品 ID = %q，期望 %q", def.ID, def.StoreProductID, w)
		}
	}
	// 新 ID 唯一。
	seen := map[string]bool{}
	for _, it := range items {
		if it.StoreProductID == "" {
			continue
		}
		if seen[it.StoreProductID] {
			t.Fatalf("默认目录商品 ID 重复: %s", it.StoreProductID)
		}
		seen[it.StoreProductID] = true
	}
}

/* ---------- 旧库 9 SKU 全旧 ID → 新 ID ---------- */

func TestEnsureCatalogSKUStoreProductIDsFromLegacy(t *testing.T) {
	st := openMigrateStore(t)
	if n := Seed(st.DB); n < 80 {
		t.Fatalf("干净库 Seed 写入 %d 键，期望 >=80", n)
	}
	items := legacyStoreCatalogItems()
	if len(items) != 11 {
		t.Fatalf("旧库形态 SKU 数 = %d，期望 11", len(items))
	}
	for id, target := range storeProductIDMigrationTargets {
		found := false
		for _, it := range items {
			if it.ID == id && it.StoreProductID == target.Old {
				found = true
			}
		}
		if !found {
			t.Fatalf("旧库构造缺 %s → %s", id, target.Old)
		}
	}
	// 模拟运营在旧库自定义的价格/上下架/排序/权益：迁移必须原样保留。
	for i := range items {
		if items[i].ID != "std_monthly" {
			continue
		}
		items[i].Price = 17.77
		items[i].Active = false
		items[i].Sort = 41
		items[i].Grants["review"] = 7
	}
	putCatalogItems(t, st.DB, items, true)

	// 额外塞一个未知字段，验证迁移不做结构化重写而丢掉它。
	var obj []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(innerCatalogJSON(t, storedCatalog(t, st.DB))), &obj); err != nil {
		t.Fatalf("解包 catalog.skus: %v", err)
	}
	for _, o := range obj {
		var id string
		_ = json.Unmarshal(o["id"], &id)
		if id == "std_monthly" {
			o["custom_note"] = json.RawMessage(`"keep-me"`)
		}
	}
	nb, _ := json.Marshal(obj)
	putCatalogStored(t, st.DB, string(nb), true)

	beforeStored := storedCatalog(t, st.DB)
	beforeFields := catalogWithoutGrants(t, beforeStored)
	beforeGrants := catalogGrantsByID(t, beforeStored)

	m, err := EnsureCatalogSKUStoreProductIDs(st.DB)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if m.SKUsChanged != 8 || len(m.Changes) != 8 {
		t.Fatalf("迁移结果 = %d SKU / %d changes，期望 8（%+v）", m.SKUsChanged, len(m.Changes), m.Changes)
	}
	if !strings.HasPrefix(m.ReleaseID, storeProductIDMigrationRelease) {
		t.Fatalf("release id = %q，期望 %s*", m.ReleaseID, storeProductIDMigrationRelease)
	}
	afterStored := storedCatalog(t, st.DB)
	if afterStored == beforeStored {
		t.Fatal("有旧 ID 但 catalog.skus 未变化")
	}

	// 1) 8 个非学生 SKU 全部新 ID；gray_invite 仍为空。
	got := catalogStoreIDsByID(t, afterStored)
	want := map[string]string{}
	for id, target := range storeProductIDMigrationTargets {
		want[id] = target.New
	}
	assertStoreProductIDs(t, got, want)
	if got[InviteSKUID] != "" {
		t.Fatalf("gray_invite 商品 ID 被改: %q", got[InviteSKUID])
	}

	// 2) 价格/grants/active/sort/未知字段全部保留（只允许 store_product_id 变化）。
	afterFields := catalogWithoutGrants(t, afterStored)
	if len(afterFields) != len(beforeFields) {
		t.Fatalf("SKU 数变化：%d → %d", len(beforeFields), len(afterFields))
	}
	for id, before := range beforeFields {
		after, ok := afterFields[id]
		if !ok {
			t.Fatalf("迁移后丢失 SKU %s", id)
		}
		for k, bv := range before {
			if k == "store_product_id" {
				continue // 本轮唯一允许变化的字段
			}
			av, ok := after[k]
			if !ok {
				t.Fatalf("%s 迁移后丢失字段 %s", id, k)
			}
			bj, _ := json.Marshal(bv)
			aj, _ := json.Marshal(av)
			if string(bj) != string(aj) {
				t.Fatalf("%s.%s = %s，期望保留 %s", id, k, aj, bj)
			}
		}
	}
	if afterFields["std_monthly"]["custom_note"] != "keep-me" {
		t.Fatalf("未知字段 custom_note 丢失: %v", afterFields["std_monthly"])
	}
	if afterFields["std_monthly"]["price"] != 17.77 {
		t.Fatalf("std_monthly 价格被改: %v", afterFields["std_monthly"]["price"])
	}
	if afterFields["std_monthly"]["active"] != false {
		t.Fatalf("std_monthly active 被改: %v", afterFields["std_monthly"]["active"])
	}
	if afterFields["std_monthly"]["sort"] != float64(41) {
		t.Fatalf("std_monthly sort 被改: %v", afterFields["std_monthly"]["sort"])
	}
	afterGrants := catalogGrantsByID(t, afterStored)
	for id, before := range beforeGrants {
		if !reflect.DeepEqual(before, afterGrants[id]) {
			t.Fatalf("%s grants 被改：%v → %v", id, before, afterGrants[id])
		}
	}

	// 3) 走现有发布机制：一条 published 发布单 + 一条审计，old/new 与库内值一致。
	var releaseStatus, note, createdBy string
	if err := st.DB.QueryRow(`SELECT status,note,created_by FROM config_releases WHERE id=?`, m.ReleaseID).
		Scan(&releaseStatus, &note, &createdBy); err != nil {
		t.Fatalf("没有 config_releases 行: %v", err)
	}
	if releaseStatus != "published" || createdBy != storeProductIDMigrationActor || !strings.Contains(note, "商品 ID") {
		t.Fatalf("发布单 = %s/%s/%s", releaseStatus, createdBy, note)
	}
	var oldJSON, newJSON string
	if err := st.DB.QueryRow(`SELECT old_json,new_json FROM config_release_items WHERE release_id=? AND key=?`,
		m.ReleaseID, SKUsKey).Scan(&oldJSON, &newJSON); err != nil {
		t.Fatalf("没有 config_release_items 行: %v", err)
	}
	if oldJSON != beforeStored || newJSON != afterStored {
		t.Fatal("发布单 old/new 与库内值不一致")
	}
	var auditBefore, auditAfter string
	if err := st.DB.QueryRow(`SELECT before_json,after_json FROM admin_audit
		WHERE action='config_item_migrate' AND target=?`, SKUsKey).Scan(&auditBefore, &auditAfter); err != nil {
		t.Fatalf("没有 admin_audit 行: %v", err)
	}
	if auditBefore != beforeStored {
		t.Fatal("audit before_json 与迁移前值不一致")
	}
	var auditPayload struct {
		Changes []StoreProductIDChange `json:"changes"`
	}
	if err := json.Unmarshal([]byte(auditAfter), &auditPayload); err != nil {
		t.Fatalf("audit after_json 不是合法 JSON: %v", err)
	}
	if len(auditPayload.Changes) != 8 {
		t.Fatalf("audit changes = %d，期望 8: %s", len(auditPayload.Changes), auditAfter)
	}

	// 4) 幂等：第二次 0 变化，不新增发布单/审计，值字节级不变。
	m2, err := EnsureCatalogSKUStoreProductIDs(st.DB)
	if err != nil || m2.SKUsChanged != 0 || m2.ReleaseID != "" || len(m2.Changes) != 0 {
		t.Fatalf("第二次迁移 = %+v / %v，期望 0 变化", m2, err)
	}
	if storedCatalog(t, st.DB) != afterStored {
		t.Fatal("第二次迁移改动了 catalog.skus")
	}
	var releases, audits int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE id LIKE 'cfgitemrel_mig_%'`).Scan(&releases)
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='config_item_migrate'`).Scan(&audits)
	if releases != 1 || audits != 1 {
		t.Fatalf("幂等后 release/audit = %d/%d，期望 1/1", releases, audits)
	}

	// 5) 再跑一次启动 Seed（ensure 路径）：0 新增键、0 迁移；发布单仍只有 1 条。
	if n := Seed(st.DB); n != 0 {
		t.Fatalf("第二次 Seed 新增 %d 键，期望 0", n)
	}
	if storedCatalog(t, st.DB) != afterStored {
		t.Fatal("Seed 幂等路径改动了 catalog.skus")
	}
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE id LIKE 'cfgitemrel_mig_%'`).Scan(&releases)
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='config_item_migrate'`).Scan(&audits)
	if releases != 1 || audits != 1 {
		t.Fatalf("第二次 Seed 后 release/audit = %d/%d，期望 1/1", releases, audits)
	}

	// 6) 迁移后的目录仍能通过严格校验，运行时读到的就是新 ID。
	if _, err := ParseCatalogSKUs(afterStored); err != nil {
		t.Fatalf("迁移后目录校验失败: %v", err)
	}
	sku, ok := LoadCatalogSKU(st.DB, "std_monthly")
	if !ok || sku.StoreProductID != storeProductIDStdMonthly {
		t.Fatalf("LoadCatalogSKU(std_monthly) = %+v/%v", sku, ok)
	}
}

/* ---------- 已是新 ID / 自定义 ID / 空值 / 未知 SKU 不覆盖 ---------- */

func TestEnsureCatalogSKUStoreProductIDsKeepsCustomIDs(t *testing.T) {
	st := openMigrateStore(t)
	Seed(st.DB)

	items := legacyStoreCatalogItems()
	for i := range items {
		switch items[i].ID {
		case "brag_monthly":
			// 已迁移/已是新 ID：不重复改。
			items[i].StoreProductID = storeProductIDBragMonthly
		case "brag_annual":
			// 运营自定义（非旧 ID、非新 ID）：绝不覆盖。
			items[i].StoreProductID = "com.example.brag.annual.custom"
		case "std_monthly":
			// 空值（不售卖/待建商品）：保持空。
			items[i].StoreProductID = ""
		}
	}
	// 未知/自建 SKU 即使商品 ID 长得像旧 ID 也不改（其他 SKU 不改）。
	items = append(items, CatalogSKU{
		ID: "mystery_promo", Name: "运营自建促销", Kind: "one_off", Tier: "pack",
		Price: 1, Currency: "USD", Active: true, Sort: 95,
		StoreProductID: legacyStoreProductIDBragMonthly,
		Grants:         map[string]int{"review": 2},
	})
	putCatalogItems(t, st.DB, items, true)

	m, err := EnsureCatalogSKUStoreProductIDs(st.DB)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// 8 个已知 SKU 中：brag_monthly 已是新 ID、brag_annual 自定义、std_monthly 空，
	// 只剩 5 个旧 ID 需要迁移。
	wantChanged := map[string]bool{
		"brag_intro_first_month": true,
		"std_quarterly":          true,
		"std_annual":             true,
		"interview_pack":         true,
		"review_single":          true,
	}
	if m.SKUsChanged != len(wantChanged) {
		t.Fatalf("迁移 %d 个 SKU，期望 %d（%+v）", m.SKUsChanged, len(wantChanged), m.Changes)
	}
	changed := map[string]bool{}
	for _, c := range m.Changes {
		changed[c.SKU] = true
		if c.New == "" || c.Old == c.New {
			t.Fatalf("变更记录非法: %+v", c)
		}
	}
	if !reflect.DeepEqual(changed, wantChanged) {
		t.Fatalf("变更 SKU = %v，期望 %v", changed, wantChanged)
	}

	got := catalogStoreIDsByID(t, storedCatalog(t, st.DB))
	assertStoreProductIDs(t, got, map[string]string{
		"brag_monthly":           storeProductIDBragMonthly,
		"brag_annual":            "com.example.brag.annual.custom",
		"std_monthly":            "",
		"brag_intro_first_month": storeProductIDBragIntro,
		"std_quarterly":          storeProductIDStdQuarterly,
		"std_annual":             storeProductIDStdAnnual,
		"interview_pack":         storeProductIDInterviewPack,
		"review_single":          storeProductIDReviewSingle,
		"mystery_promo":          legacyStoreProductIDBragMonthly,
		InviteSKUID:              "",
	})

	if m2, err := EnsureCatalogSKUStoreProductIDs(st.DB); err != nil || m2.SKUsChanged != 0 {
		t.Fatalf("第二次迁移 = %+v / %v，期望 0", m2, err)
	}
}

/* ---------- 缺键 / 坏 JSON：不写、不破坏 ---------- */

func TestEnsureCatalogSKUStoreProductIDsNoKeyOrBadJSON(t *testing.T) {
	st := openMigrateStore(t)

	// 1) 键不存在：0 变化、不创建（Seed 会写出厂默认，已是新 ID）。
	m, err := EnsureCatalogSKUStoreProductIDs(st.DB)
	if err != nil || m.SKUsChanged != 0 {
		t.Fatalf("缺键迁移 = %+v / %v，期望 0/nil", m, err)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_items WHERE key=?`, SKUsKey).Scan(&n)
	if n != 0 {
		t.Fatal("迁移不应凭空创建 catalog.skus")
	}

	// 2) 坏 JSON：返回错误但原值一字不改、不写发布单。
	putCatalogStored(t, st.DB, `"{bad json"`, false)
	if _, err := EnsureCatalogSKUStoreProductIDs(st.DB); err == nil {
		t.Fatal("坏 JSON 应返回错误（启动日志告警）")
	}
	if got := storedCatalog(t, st.DB); got != `"{bad json"` {
		t.Fatalf("坏 JSON 被改写: %q", got)
	}
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE id LIKE 'cfgitemrel_mig_%'`).Scan(&n)
	if n != 0 {
		t.Fatalf("坏 JSON 不应写发布单，实际 %d", n)
	}

	// 3) 合法 JSON 但目录非法（空数组）：同样不写。
	putCatalogStored(t, st.DB, `[]`, true)
	if _, err := EnsureCatalogSKUStoreProductIDs(st.DB); err == nil {
		t.Fatal("空目录应返回错误")
	}
	if got := storedCatalog(t, st.DB); got != `"[]"` {
		t.Fatalf("空目录被改写: %q", got)
	}
}

/* ---------- 裸数组存储（非 JSON 字符串包装）也能迁移 ---------- */

func TestEnsureCatalogSKUStoreProductIDsUnwrappedStorage(t *testing.T) {
	st := openMigrateStore(t)
	Seed(st.DB)
	putCatalogItems(t, st.DB, legacyStoreCatalogItems(), false)

	if _, err := EnsureCatalogSKUStoreProductIDs(st.DB); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	got := storedCatalog(t, st.DB)
	if strings.HasPrefix(strings.TrimSpace(got), `"`) {
		t.Fatalf("裸数组存储被改成 JSON 字符串包装: %.80s", got)
	}
	ids := catalogStoreIDsByID(t, got)
	assertStoreProductIDs(t, ids, map[string]string{
		"std_monthly":    storeProductIDStdMonthly,
		"interview_pack": storeProductIDInterviewPack,
	})
}

/* ---------- 启动 Seed 挂迁移：存量库自动补，干净库 0 变化 ---------- */

func TestSeedMigratesLegacyStoreProductIDs(t *testing.T) {
	st := openMigrateStore(t)
	if n := Seed(st.DB); n < 80 {
		t.Fatalf("干净库 Seed 写入 %d 键，期望 >=80", n)
	}
	// 干净库启动：第二次 Seed 0 新增键、不产生迁移发布单。
	if n := Seed(st.DB); n != 0 {
		t.Fatalf("干净库第二次 Seed 新增 %d 键，期望 0", n)
	}
	var releases int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE id LIKE 'cfgitemrel_mig_%'`).Scan(&releases)
	if releases != 0 {
		t.Fatalf("干净库启动不应写迁移发布单，实际 %d", releases)
	}

	// 存量 r29 形态（旧 ID）：Seed（启动 ensure 同一路径）自动补成新 ID。
	putCatalogItems(t, st.DB, legacyStoreCatalogItems(), true)
	if n := Seed(st.DB); n != 0 {
		t.Fatalf("存量库 Seed 新增 %d 键，期望 0（只做目录迁移）", n)
	}
	ids := catalogStoreIDsByID(t, storedCatalog(t, st.DB))
	if ids["std_monthly"] != storeProductIDStdMonthly || ids["review_single"] != storeProductIDReviewSingle {
		t.Fatalf("Seed 后商品 ID 未迁移: %v", ids)
	}
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE id LIKE 'cfgitemrel_mig_%'`).Scan(&releases)
	if releases != 1 {
		t.Fatalf("Seed 后迁移发布单 = %d，期望 1", releases)
	}
	// 再启动一次：0 变化、不新增发布单。
	if n := Seed(st.DB); n != 0 {
		t.Fatalf("迁移后 Seed 新增 %d 键，期望 0", n)
	}
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE id LIKE 'cfgitemrel_mig_%'`).Scan(&releases)
	if releases != 1 {
		t.Fatalf("第二次 Seed 后迁移发布单 = %d，期望 1", releases)
	}
}
