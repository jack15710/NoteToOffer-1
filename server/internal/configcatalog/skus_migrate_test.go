package configcatalog

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

/* ---------- helpers ---------- */

// r20CatalogItems 构造 r20 形态的 SKU（默认目录 11 个，学生订阅保持默认 grants）：
//   - 6 个订阅只有 7/8 项旧 grants（无 interview_full/interview_quick）；
//   - interview_pack 用旧键 interview:5；
//   - gray_invite 只有七项月配额。
func r20CatalogItems() []CatalogSKU {
	std := map[string]int{"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1}
	brag := map[string]int{"review": 0, "generate": 0, "align": 1, "diag": 1, "direction": 0, "coach": 50, "coach_day": 10, "organize": 1}
	items := DefaultCatalogSKUs()
	for i := range items {
		switch {
		case items[i].ID == InviteSKUID:
			items[i].Grants = cloneGrants(std)
		case items[i].ID == "interview_pack":
			items[i].Description = "一次性购买 5 场模拟面试；用完后可再买，不自动续费。"
			items[i].Grants = map[string]int{"interview": 5}
		case items[i].ID == "review_single":
			// r20 的 review_single 只有 review:1，保持默认。
		case items[i].Tier == "brag":
			items[i].Grants = cloneGrants(brag)
		default:
			items[i].Grants = cloneGrants(std)
		}
	}
	return items
}

func openMigrateStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "skus-migrate.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// putCatalogStored 写入 catalog.skus（wrapped=true 时模拟 config_items 的 JSON 字符串包装）。
func putCatalogStored(t *testing.T, db *sql.DB, raw string, wrapped bool) {
	t.Helper()
	stored := raw
	if wrapped {
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		stored = string(b)
	}
	now := "2026-11-17T00:00:00Z"
	res, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`, stored, now, SKUsKey)
	if err != nil {
		t.Fatalf("update catalog.skus: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := db.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)`, SKUsKey, stored, now); err != nil {
			t.Fatalf("insert catalog.skus: %v", err)
		}
	}
}

func putCatalogItems(t *testing.T, db *sql.DB, items []CatalogSKU, wrapped bool) string {
	t.Helper()
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	putCatalogStored(t, db, string(raw), wrapped)
	return string(raw)
}

func storedCatalog(t *testing.T, db *sql.DB) string {
	t.Helper()
	var stored string
	if err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, SKUsKey).Scan(&stored); err != nil {
		t.Fatalf("读 catalog.skus: %v", err)
	}
	return stored
}

// innerCatalogJSON 去掉 config_items 的 JSON 字符串包装（裸数组则原样返回）。
func innerCatalogJSON(t *testing.T, stored string) string {
	t.Helper()
	raw := strings.TrimSpace(stored)
	var inner string
	if json.Unmarshal([]byte(raw), &inner) == nil && strings.TrimSpace(inner) != "" {
		return strings.TrimSpace(inner)
	}
	return raw
}

func catalogGrantsByID(t *testing.T, stored string) map[string]map[string]int {
	t.Helper()
	items, err := ParseCatalogSKUs(stored)
	if err != nil {
		t.Fatalf("迁移后 catalog.skus 不可解析: %v", err)
	}
	out := map[string]map[string]int{}
	for _, it := range items {
		out[it.ID] = it.Grants
	}
	return out
}

// catalogWithoutGrants 返回 id → 除 grants 外的全部字段（语义比较，忽略键顺序）。
func catalogWithoutGrants(t *testing.T, stored string) map[string]map[string]any {
	t.Helper()
	raw := strings.TrimSpace(stored)
	var inner string
	if json.Unmarshal([]byte(raw), &inner) == nil && strings.TrimSpace(inner) != "" {
		raw = inner
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatalf("catalog.skus 解析失败: %v", err)
	}
	out := map[string]map[string]any{}
	for _, it := range items {
		id, _ := it["id"].(string)
		delete(it, "grants")
		out[id] = it
	}
	return out
}

func assertGrants(t *testing.T, grants map[string]map[string]int, id string, want map[string]int) {
	t.Helper()
	got := grants[id]
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s grants.%s = %d，期望 %d（全部 grants: %v）", id, k, got[k], v, got)
		}
	}
}

func assertNoInterviewKeys(t *testing.T, grants map[string]map[string]int, id string) {
	t.Helper()
	for _, k := range []string{"interview_full", "interview_quick"} {
		if _, ok := grants[id][k]; ok {
			t.Fatalf("%s 不应补 %s（未知 SKU 不猜），实际 grants=%v", id, k, grants[id])
		}
	}
}

/* ---------- 默认映射 ---------- */

func TestInterviewGrantDefaultsForSKU(t *testing.T) {
	cases := []struct {
		id    string
		full  int
		quick int
		hasF  bool
		hasQ  bool
	}{
		{"gray_invite", 1, 1, true, true},
		{"std_monthly", 1, 1, true, true},
		{"std_quarterly", 1, 1, true, true},
		{"std_annual", 1, 1, true, true},
		{"brag_monthly", 0, 1, true, true},
		{"brag_intro_first_month", 0, 1, true, true},
		{"brag_annual", 0, 1, true, true},
		{"interview_pack", 5, 0, true, false},
		{"review_single", 0, 0, false, false},
		{"mystery_promo", 0, 0, false, false},
		{"", 0, 0, false, false},
	}
	for _, c := range cases {
		got := InterviewGrantDefaultsForSKU(c.id)
		if c.hasF {
			if v, ok := got["interview_full"]; !ok || v != c.full {
				t.Fatalf("%s interview_full = %d/%v，期望 %d", c.id, v, ok, c.full)
			}
		} else if _, ok := got["interview_full"]; ok {
			t.Fatalf("%s 不应有 interview_full: %v", c.id, got)
		}
		if c.hasQ {
			if v, ok := got["interview_quick"]; !ok || v != c.quick {
				t.Fatalf("%s interview_quick = %d/%v，期望 %d", c.id, v, ok, c.quick)
			}
		} else if _, ok := got["interview_quick"]; ok {
			t.Fatalf("%s 不应有 interview_quick: %v", c.id, got)
		}
	}
}

/* ---------- 存量 r20 目录迁移 ---------- */

func TestEnsureCatalogSKUInterviewGrantsFromR20(t *testing.T) {
	st := openMigrateStore(t)
	if n := Seed(st.DB); n < 80 {
		t.Fatalf("干净库 Seed 写入 %d 键，期望 >=80", n)
	}
	items := r20CatalogItems()
	if len(items) != 11 {
		t.Fatalf("r20 形态 SKU 数 = %d，期望 11（含 r46b 学生订阅）", len(items))
	}
	for _, it := range items {
		if _, ok := it.Grants["interview_full"]; ok {
			t.Fatalf("r20 形态不应有 interview_full: %s", it.ID)
		}
		if _, ok := it.Grants["interview_quick"]; ok {
			t.Fatalf("r20 形态不应有 interview_quick: %s", it.ID)
		}
	}
	foundPack := false
	for _, it := range items {
		if it.ID == "interview_pack" {
			foundPack = true
			if _, ok := it.Grants["interview"]; !ok {
				t.Fatalf("r20 的 interview_pack 应保留旧 interview 键: %+v", it)
			}
		}
	}
	if !foundPack {
		t.Fatal("r20 形态缺 interview_pack")
	}
	// 模拟运营在旧库自定义过的价格/上下架/排序/未知字段：迁移必须原样保留。
	for i := range items {
		if items[i].ID != "std_monthly" {
			continue
		}
		items[i].Price = 17.77
		items[i].StoreProductID = "com.pivotpath.std.monthly.custom"
		items[i].Active = false
		items[i].Sort = 41
		items[i].Badge = "旧库自定义"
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

	m, err := EnsureCatalogSKUInterviewGrants(st.DB)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if m.SKUsChanged != 8 || m.GrantsAdded != 15 {
		t.Fatalf("迁移结果 = %d SKU / %d 键，期望 8 / 15（%+v）", m.SKUsChanged, m.GrantsAdded, m.Changes)
	}
	if !strings.HasPrefix(m.ReleaseID, "cfgitemrel_mig_") {
		t.Fatalf("release id = %q，期望 cfgitemrel_mig_*", m.ReleaseID)
	}
	afterStored := storedCatalog(t, st.DB)
	if afterStored == beforeStored {
		t.Fatal("有缺失键但 catalog.skus 未变化")
	}

	// 1) 默认值按 SKU id 补齐。
	grants := catalogGrantsByID(t, afterStored)
	for _, id := range []string{"gray_invite", "std_monthly", "std_quarterly", "std_annual"} {
		assertGrants(t, grants, id, map[string]int{"interview_full": 1, "interview_quick": 1})
	}
	for _, id := range []string{"brag_monthly", "brag_intro_first_month", "brag_annual"} {
		assertGrants(t, grants, id, map[string]int{"interview_full": 0, "interview_quick": 1})
	}
	assertGrants(t, grants, "interview_pack", map[string]int{"interview_full": 5})
	if _, ok := grants["interview_pack"]["interview_quick"]; ok {
		t.Fatalf("interview_pack 不应补 interview_quick: %v", grants["interview_pack"])
	}
	assertNoInterviewKeys(t, grants, "review_single")

	// 2) 旧 interview 键原样保留，不转换成 full（pack 的 5 与新 full 5 并存）。
	if grants["interview_pack"]["interview"] != 5 {
		t.Fatalf("interview_pack 旧 interview 键被改写: %v", grants["interview_pack"])
	}

	// 3) 价格/store_product_id/active/sort/badge/自定义字段全部保留。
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

	// 4) 走现有发布机制：一条 published 发布单 + 一条审计，old/new 与库内值一致。
	var releaseID, status, note, oldJSON, newJSON, createdBy string
	if err := st.DB.QueryRow(`SELECT id,status,note,created_by FROM config_releases WHERE id=?`, m.ReleaseID).
		Scan(&releaseID, &status, &note, &createdBy); err != nil {
		t.Fatalf("没有 config_releases 行: %v", err)
	}
	if status != "published" || createdBy != interviewGrantMigrationActor || !strings.Contains(note, "面试") {
		t.Fatalf("发布单 = %s/%s/%s", status, createdBy, note)
	}
	if err := st.DB.QueryRow(`SELECT old_json,new_json FROM config_release_items WHERE release_id=? AND key=?`,
		m.ReleaseID, SKUsKey).Scan(&oldJSON, &newJSON); err != nil {
		t.Fatalf("没有 config_release_items 行: %v", err)
	}
	if oldJSON != beforeStored || newJSON != afterStored {
		t.Fatalf("发布单 old/new 与库内值不一致")
	}
	var auditBefore, auditAfter string
	if err := st.DB.QueryRow(`SELECT before_json,after_json FROM admin_audit
		WHERE action='config_item_migrate' AND target=?`, SKUsKey).Scan(&auditBefore, &auditAfter); err != nil {
		t.Fatalf("没有 admin_audit 行: %v", err)
	}
	if auditBefore != beforeStored {
		t.Fatal("audit before_json 与迁移前值不一致")
	}
	var auditPayload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(auditAfter), &auditPayload); err != nil {
		t.Fatalf("audit after_json 不是合法 JSON: %v", err)
	}
	if _, ok := auditPayload["changes"]; !ok {
		t.Fatalf("audit after_json 缺 changes: %s", auditAfter)
	}

	// 5) 幂等：第二次 0 变化，不再写发布单/审计，值字节级不变。
	m2, err := EnsureCatalogSKUInterviewGrants(st.DB)
	if err != nil || m2.SKUsChanged != 0 || m2.GrantsAdded != 0 || m2.ReleaseID != "" {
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

	// 6) 再跑一次启动 Seed（ensure 路径）：0 新增键、0 迁移；发布单仍只有 1 条。
	if n := Seed(st.DB); n != 0 {
		t.Fatalf("第二次 Seed 新增 %d 键，期望 0", n)
	}
	if storedCatalog(t, st.DB) != afterStored {
		t.Fatal("Seed 幂等路径改动了 catalog.skus")
	}
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE id LIKE 'cfgitemrel_mig_%'`).Scan(&releases)
	if releases != 1 {
		t.Fatalf("第二次 Seed 后发布单 = %d，期望 1", releases)
	}

	// 7) 迁移后的目录仍能通过严格校验，且 invite 投影带面试两键。
	if _, err := ParseCatalogSKUs(afterStored); err != nil {
		t.Fatalf("迁移后目录校验失败: %v", err)
	}
	g, ok := LoadInviteSKU(st.DB)
	if !ok {
		t.Fatal("迁移后读不到 gray_invite")
	}
	if g.Grants["interview_full"] != 1 || g.Grants["interview_quick"] != 1 {
		t.Fatalf("gray_invite 面试键 = %v", g.Grants)
	}
}

/* ---------- 自定义 grants / 已有 0 不覆盖 / 未知 SKU ---------- */

func TestEnsureCatalogSKUInterviewGrantsKeepsCustomValues(t *testing.T) {
	st := openMigrateStore(t)
	Seed(st.DB)

	items := r20CatalogItems()
	for i := range items {
		switch items[i].ID {
		case "std_monthly":
			items[i].Grants["review"] = 7
			items[i].Grants["coach"] = 99
		case "std_quarterly":
			// 部分迁移过的库：interview_full 已由运营显式设为 0，绝不能被默认 1 覆盖。
			items[i].Grants["interview_full"] = 0
		case "brag_monthly":
			// 管理员自定义快面 10 次：已有键不覆盖。
			items[i].Grants["interview_quick"] = 10
		case "review_single":
			// 旧订单目录里的 interview 键（review_single 不在默认映射内）：原样保留。
			items[i].Grants["interview"] = 3
		}
	}
	// 未知 SKU：不补面试键。
	items = append(items, CatalogSKU{
		ID: "mystery_promo", Name: "运营自建促销", Kind: "one_off", Tier: "pack",
		Price: 1, Currency: "USD", Active: true, Sort: 95,
		Grants: map[string]int{"review": 2},
	})
	putCatalogItems(t, st.DB, items, true)

	m, err := EnsureCatalogSKUInterviewGrants(st.DB)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if m.SKUsChanged != 8 || m.GrantsAdded != 13 {
		t.Fatalf("迁移结果 = %d/%d，期望 8/13（%+v）", m.SKUsChanged, m.GrantsAdded, m.Changes)
	}
	grants := catalogGrantsByID(t, storedCatalog(t, st.DB))

	// 自定义 grants 保留 + 只补缺失键。
	assertGrants(t, grants, "std_monthly", map[string]int{
		"review": 7, "coach": 99, "interview_full": 1, "interview_quick": 1,
	})
	// 已有 interview_full:0 不被覆盖，缺的 quick 补 1。
	assertGrants(t, grants, "std_quarterly", map[string]int{"interview_full": 0, "interview_quick": 1})
	// 已有 interview_quick:10 不被覆盖，缺的 full 补 0。
	assertGrants(t, grants, "brag_monthly", map[string]int{"interview_full": 0, "interview_quick": 10})
	// 未知 SKU / 非映射 SKU 不补面试键，旧 interview 保留。
	assertNoInterviewKeys(t, grants, "mystery_promo")
	assertNoInterviewKeys(t, grants, "review_single")
	if grants["review_single"]["interview"] != 3 {
		t.Fatalf("review_single 旧 interview 键被改: %v", grants["review_single"])
	}
	// interview_pack 旧键保留。
	if grants["interview_pack"]["interview"] != 5 {
		t.Fatalf("interview_pack 旧 interview 键被改: %v", grants["interview_pack"])
	}

	// 第二次 0 变化。
	if m2, err := EnsureCatalogSKUInterviewGrants(st.DB); err != nil || m2.SKUsChanged != 0 {
		t.Fatalf("第二次迁移 = %+v / %v，期望 0", m2, err)
	}
}

/* ---------- 缺键 / 坏 JSON：不写、不破坏 ---------- */

func TestEnsureCatalogSKUInterviewGrantsNoKeyOrBadJSON(t *testing.T) {
	st := openMigrateStore(t)

	// 1) 键不存在：0 变化、不创建（Seed 会写带两键的出厂默认）。
	m, err := EnsureCatalogSKUInterviewGrants(st.DB)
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
	if _, err := EnsureCatalogSKUInterviewGrants(st.DB); err == nil {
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
	if _, err := EnsureCatalogSKUInterviewGrants(st.DB); err == nil {
		t.Fatal("空目录应返回错误")
	}
	if got := storedCatalog(t, st.DB); got != `"[]"` {
		t.Fatalf("空目录被改写: %q", got)
	}
}

/* ---------- 裸数组存储（非 JSON 字符串包装）也能迁移 ---------- */

func TestEnsureCatalogSKUInterviewGrantsUnwrappedStorage(t *testing.T) {
	st := openMigrateStore(t)
	Seed(st.DB)
	putCatalogItems(t, st.DB, r20CatalogItems(), false)

	if _, err := EnsureCatalogSKUInterviewGrants(st.DB); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	got := storedCatalog(t, st.DB)
	if strings.HasPrefix(strings.TrimSpace(got), `"`) {
		t.Fatalf("裸数组存储被改成 JSON 字符串包装: %.80s", got)
	}
	grants := catalogGrantsByID(t, got)
	assertGrants(t, grants, "std_monthly", map[string]int{"interview_full": 1, "interview_quick": 1})
}
