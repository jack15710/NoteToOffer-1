package jobs

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// seedIngestCapture 记录 AsyncIngest 钩子收到的源（测试不触发真实网络）。
type seedIngestCapture struct {
	calls   int
	sources []Source
}

// seedService 真实种子文件 + 一个不重叠的底源，保证全量加载可精确断言 +490。
func seedService(t *testing.T) (*Service, *sql.DB, *seedIngestCapture) {
	t.Helper()
	svc, db := testSvc(t)
	svc.SeedFile = filepath.Join("..", "..", "config", "jobs", "seed_companies.json")
	if err := saveSources(db, []Source{{Type: SourceGreenhouse, Token: "pivotpath-baseline",
		Company: "PivotPath Baseline", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	capture := &seedIngestCapture{}
	svc.AsyncIngest = func(sources []Source) {
		capture.calls++
		capture.sources = append(capture.sources, sources...)
	}
	return svc, db, capture
}

func countEnabled(sources []Source) int {
	n := 0
	for _, src := range sources {
		if src.Enabled {
			n++
		}
	}
	return n
}

// TestSeedLoadAllAdds490AndIsIdempotent 加载全量：enabled 源 +490；重复加载幂等。
func TestSeedLoadAllAdds490AndIsIdempotent(t *testing.T) {
	svc, db, capture := seedService(t)

	page, err := svc.SeedCatalog(1, SeedPageSize)
	if err != nil {
		t.Fatalf("SeedCatalog: %v", err)
	}
	if page.Total != 490 {
		t.Fatalf("种子总数 want 490, got %d", page.Total)
	}
	if page.TotalPages != 10 || len(page.Items) != 50 {
		t.Fatalf("分页 want 10 页/每页 50, got %d 页 / %d 行", page.TotalPages, len(page.Items))
	}

	before, _ := LoadSources(db)
	res, err := svc.LoadSeedCompanies("all", 1, nil, "ops")
	if err != nil {
		t.Fatalf("LoadSeedCompanies(all): %v", err)
	}
	if res.Added != 490 || res.Skipped != 0 || res.Invalid != 0 {
		t.Fatalf("全量加载结果 want added=490/skipped=0, got %+v", res)
	}
	after, _ := LoadSources(db)
	if len(after) != len(before)+490 {
		t.Fatalf("源数量 want %d, got %d", len(before)+490, len(after))
	}
	if got := countEnabled(after); got != countEnabled(before)+490 {
		t.Fatalf("enabled 源 want %d, got %d", countEnabled(before)+490, got)
	}
	if capture.calls != 1 || len(capture.sources) != 490 {
		t.Fatalf("后台 ingest 应触发 1 次 / 490 源, got %d 次 / %d 源", capture.calls, len(capture.sources))
	}

	// 审计：actor + 数量。
	ev, err := LatestAudit(db, ActionSeedLoad)
	if err != nil || ev == nil {
		t.Fatalf("LatestAudit: %v / %v", ev, err)
	}
	if ev.Actor != "ops" {
		t.Fatalf("audit actor want ops, got %q", ev.Actor)
	}
	var audit SeedLoadResult
	if err := json.Unmarshal(ev.Data, &audit); err != nil {
		t.Fatalf("audit data: %v", err)
	}
	if audit.Added != 490 || audit.TotalSeeds != 490 {
		t.Fatalf("audit 数量错误: %+v", audit)
	}

	// 页面视图：490 家全部已上线。
	page2, _ := svc.SeedCatalog(1, SeedPageSize)
	if page2.Online != 490 {
		t.Fatalf("已上线 want 490, got %d", page2.Online)
	}

	// 幂等：重复加载不重复添加，也不重复触发 ingest。
	res2, err := svc.LoadSeedCompanies("all", 1, nil, "ops")
	if err != nil {
		t.Fatalf("repeat LoadSeedCompanies(all): %v", err)
	}
	if res2.Added != 0 || res2.Skipped != 490 {
		t.Fatalf("重复加载 want added=0/skipped=490, got %+v", res2)
	}
	after2, _ := LoadSources(db)
	if len(after2) != len(after) {
		t.Fatalf("重复加载后源数量不应变化: %d → %d", len(after), len(after2))
	}
	if capture.calls != 1 {
		t.Fatalf("没有新增时不应触发 ingest, got %d 次", capture.calls)
	}
}

// TestSeedLoadPageAndSelected 本页只加 50；选中只加勾选数量（逗号形式）。
func TestSeedLoadPageAndSelected(t *testing.T) {
	svc, db, capture := seedService(t)

	res, err := svc.LoadSeedCompanies("page", 2, nil, "ops")
	if err != nil {
		t.Fatalf("LoadSeedCompanies(page=2): %v", err)
	}
	if res.Added != 50 || res.Skipped != 0 {
		t.Fatalf("本页加载 want added=50, got %+v", res)
	}
	list, _ := LoadSources(db)
	if len(list) != 51 {
		t.Fatalf("本页加载后源数量 want 51, got %d", len(list))
	}

	// 从第 3 页取 3 家，用 tokens=a,b,c 形态加载。
	page3, err := svc.SeedCatalog(3, SeedPageSize)
	if err != nil || len(page3.Items) != 50 {
		t.Fatalf("SeedCatalog(3): err=%v items=%d", err, len(page3.Items))
	}
	tokens := []string{page3.Items[0].Token, page3.Items[1].Token, page3.Items[2].Token}
	joined := strings.Join(tokens, ",")
	res2, err := svc.LoadSeedCompanies("selected", 3, []string{joined}, "ops")
	if err != nil {
		t.Fatalf("LoadSeedCompanies(selected): %v", err)
	}
	if res2.Added != 3 || res2.Requested != 3 {
		t.Fatalf("选中加载 want added=3, got %+v", res2)
	}
	list2, _ := LoadSources(db)
	if len(list2) != 54 {
		t.Fatalf("选中加载后源数量 want 54, got %d", len(list2))
	}
	index := sourceIndex(list2)
	for _, tok := range tokens {
		if _, ok := index[SourceGreenhouse+"|"+tok]; !ok {
			if _, ok := index[SourceLever+"|"+tok]; !ok {
				t.Fatalf("勾选 token %q 未写入源", tok)
			}
		}
	}
	if page3.Items[3].Token != "" {
		key := page3.Items[3].ATS + "|" + page3.Items[3].Token
		if _, ok := index[key]; ok {
			t.Fatalf("未勾选的 %s 不应被加载", key)
		}
	}

	// 幂等：再加载同样 3 家 → 0 新增。
	res3, err := svc.LoadSeedCompanies("selected", 3, tokens, "ops")
	if err != nil || res3.Added != 0 {
		t.Fatalf("重复选中加载 want added=0: %+v err=%v", res3, err)
	}
	if len(capture.sources) != 53 || capture.calls != 2 {
		t.Fatalf("ingest 应累计 53 源 / 2 次，got %d 源 / %d 次", len(capture.sources), capture.calls)
	}

	// 参数校验。
	if _, err := svc.LoadSeedCompanies("bogus", 1, nil, "ops"); err == nil {
		t.Fatal("非法 mode 应报错")
	}
	if _, err := svc.LoadSeedCompanies("selected", 1, nil, "ops"); err == nil {
		t.Fatal("未勾选 token 应报错")
	}
}

// TestSeedCatalogStatusAndPaging 状态标注（已上线/已停用）与分页边界。
func TestSeedCatalogStatusAndPaging(t *testing.T) {
	svc, db, _ := seedService(t)
	first, err := svc.SeedCatalog(1, SeedPageSize)
	if err != nil || len(first.Items) == 0 {
		t.Fatalf("SeedCatalog(1): err=%v items=%d", err, len(first.Items))
	}
	row := first.Items[0]
	if row.Online {
		t.Fatalf("底源不含种子公司，%s 不应已上线", row.Token)
	}

	// 已存在但 enabled=false → 已停用，不计入已上线。
	if err := saveSources(db, []Source{
		{Type: SourceGreenhouse, Token: "pivotpath-baseline", Company: "PivotPath Baseline", Enabled: true},
		{Type: row.ATS, Token: row.Token, Company: row.Name, Enabled: false},
	}); err != nil {
		t.Fatal(err)
	}
	page, _ := svc.SeedCatalog(1, SeedPageSize)
	item := page.Items[row.Index-1]
	if item.Online || !item.Disabled {
		t.Fatalf("enabled=false 的源应显示已停用: %+v", item)
	}
	if page.Online != 0 {
		t.Fatalf("停用源不应计入已上线, got %d", page.Online)
	}

	// 改回 enabled=true → 已上线。
	if err := saveSources(db, []Source{
		{Type: SourceGreenhouse, Token: "pivotpath-baseline", Company: "PivotPath Baseline", Enabled: true},
		{Type: row.ATS, Token: row.Token, Company: row.Name, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	page, _ = svc.SeedCatalog(1, SeedPageSize)
	item = page.Items[row.Index-1]
	if !item.Online || item.Disabled {
		t.Fatalf("enabled=true 的源应显示已上线: %+v", item)
	}
	if page.Online != 1 {
		t.Fatalf("已上线 want 1, got %d", page.Online)
	}

	// 第 10 页 40 家；越界页钳制到最后一页。
	last, _ := svc.SeedCatalog(10, SeedPageSize)
	if len(last.Items) != 40 || last.Page != 10 {
		t.Fatalf("第 10 页 want 40 家, got %d 行 / page=%d", len(last.Items), last.Page)
	}
	clamped, _ := svc.SeedCatalog(99, SeedPageSize)
	if clamped.Page != 10 {
		t.Fatalf("越界页应钳制到 10, got %d", clamped.Page)
	}
}
