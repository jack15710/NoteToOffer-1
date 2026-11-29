package resume

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/store"
)

// wantSeedCount 从 catalog 目录实时推导期望种子数，避免每次加配置键都改测试。
func wantSeedCount() int {
	n := 0
	for _, d := range configcatalog.All() {
		if d.Seed {
			n++
		}
	}
	return n
}

func budgetSvc(t *testing.T) (*Service, func(key string, val any)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "budget.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st.DB, nil, nil, "")
	set := func(key string, val any) {
		b, _ := json.Marshal(val)
		if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
			string(b), time.Now().UTC().Format(time.RFC3339), key); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	return svc, set
}

func TestEnsureV71ConfigIdempotent(t *testing.T) {
	svc, _ := budgetSvc(t)
	n1 := svc.EnsureV71Config()
	if want := wantSeedCount(); n1 != want {
		t.Fatalf("首次种子写入 %d 键，期望 %d（configcatalog.Seed 目录）", n1, want)
	}
	if n2 := svc.EnsureV71Config(); n2 != 0 {
		t.Fatalf("第二次种子写入 %d，期望 0（幂等）", n2)
	}
	var count int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM config_items`).Scan(&count)
	if want := wantSeedCount(); count != want {
		t.Fatalf("config_items = %d 键，期望 %d", count, want)
	}
}

func TestP1P2BudgetHotRead(t *testing.T) {
	svc, set := budgetSvc(t)
	svc.EnsureV71Config()
	if got := svc.p1BudgetOut(); got != 300000 {
		t.Fatalf("默认 P1 输出预算 = %d，期望 300000", got)
	}
	if got := svc.p2BudgetOut(); got != 300000 {
		t.Fatalf("默认 P2 输出预算 = %d，期望 300000", got)
	}
	// 验收口径：改 model.p1_budget_out 300000→60000，下一次直接用 60000
	set("model.p1_budget_out", 60000)
	if got := svc.p1BudgetOut(); got != 60000 {
		t.Fatalf("改后 P1 输出预算 = %d，期望 60000（必须同进程热生效）", got)
	}
	set("model.p2_budget_out", 50000)
	if got := svc.p2BudgetOut(); got != 50000 {
		t.Fatalf("改后 P2 输出预算 = %d，期望 50000", got)
	}
	// 输入硬上限
	if got := svc.p1BudgetIn(); got != 100000 {
		t.Fatalf("默认 P1 输入预算 = %d", got)
	}
	set("model.p1_budget_in", 120000)
	if got := svc.p1BudgetIn(); got != 120000 {
		t.Fatalf("改后 P1 输入预算 = %d", got)
	}
	// 越界钳制（防止误配把单次成本放大/缩到不可用）
	set("model.p1_budget_out", 10)
	if got := svc.p1BudgetOut(); got != budgetMin {
		t.Fatalf("低于下限应钳制到 %d，实际 %d", budgetMin, got)
	}
	set("model.p2_budget_out", 9999999)
	if got := svc.p2BudgetOut(); got != budgetMax {
		t.Fatalf("高于上限应钳制到 %d，实际 %d", budgetMax, got)
	}
}

func TestCapInputPromptTruncatesWithMarker(t *testing.T) {
	svc, _ := budgetSvc(t)
	svc.EnsureV71Config()
	long := strings.Repeat("英文简历段落 ", 500)     // ~3000 字符
	out := svc.capInputPrompt("P1", long, 100) // 100 tokens ≈ 400 字符
	if len([]rune(out)) > 400 {
		t.Fatalf("截断后仍超预算：%d 字符", len([]rune(out)))
	}
	if !strings.Contains(out, "[INPUT TRUNCATED") {
		t.Fatalf("截断必须带显式标记：%q", out[len(out)-120:])
	}
	// 未超预算不截断
	short := "短输入"
	if got := svc.capInputPrompt("P2", short, 100000); got != short {
		t.Fatalf("未超预算不应改动：%q", got)
	}
}

func TestTierDelegatesToEntitlements(t *testing.T) {
	svc, _ := budgetSvc(t)
	svc.EnsureV71Config()
	now := time.Now().UTC()
	if _, err := svc.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@test.local',?,?)`,
		now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('e1','a1','brag_monthly','test',1,?,?)`,
		now.Add(30*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if tier, err := svc.Tier("a1"); err != nil || tier != "brag" {
		t.Fatalf("Tier = %s, %v（必须与 entitlements 同一实现）", tier, err)
	}
	// 配额键映射：standard → quota.std.*（历史键名）
	if got := entitlements.Key("standard", "review", "month"); got != "quota.std.review_per_month" {
		t.Fatalf("standard 配额键 = %s", got)
	}
	// 目录缺口：configcatalog 能覆盖所有种子键（反向由 configcatalog 测试覆盖）
	var n int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM config_items`).Scan(&n)
	if want := wantSeedCount(); n != want {
		t.Fatalf("config_items = %d，期望 %d", n, want)
	}
}
