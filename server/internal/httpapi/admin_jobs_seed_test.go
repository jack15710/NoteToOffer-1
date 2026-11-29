package httpapi

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/jobs"
)

// seedAdminServer 固定一个干净底源（默认 9 家与种子有 7 家重叠，会影响 +490 断言）。
func seedAdminServer(t *testing.T) (*Server, *sql.DB, *int) {
	t.Helper()
	s, db := testServer(t)
	s.Jobs.SeedFile = filepath.Join("..", "..", "config", "jobs", "seed_companies.json")
	b, err := json.Marshal([]jobs.Source{{Type: jobs.SourceGreenhouse, Token: "pivotpath-baseline",
		Company: "PivotPath Baseline", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE config_items SET value_json=? WHERE key='jobs.sources'`, string(b)); err != nil {
		t.Fatal(err)
	}
	ingestCalls := 0
	s.Jobs.AsyncIngest = func(sources []jobs.Source) { ingestCalls += len(sources) }
	s.routesAdminJobsContent()
	return s, db, &ingestCalls
}

func seedAdminRequest(t *testing.T, s *Server, method, path, form string) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if form != "" {
		body = strings.NewReader(form)
	}
	req := httptest.NewRequest(method, path, body)
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Authorization", "Bearer test-admin")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

// TestAdminJobsSeedPageHasCatalogPaginationAndButtons 页面 200 + 分页 + 三个加载按钮。
func TestAdminJobsSeedPageHasCatalogPaginationAndButtons(t *testing.T) {
	s, _, _ := seedAdminServer(t)

	rec := seedAdminRequest(t, s, http.MethodGet, "/admin/content/jobs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/content/jobs = %d（%s）", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"生产种子清单", "种子总数", "已上线", "open_roles",
		"加载全量", "加载本页", "加载选中",
		"第 1 / 10 页", "上一页", "下一页", "page=2",
		`name="tokens" value="svetness"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("页面缺少 %q", want)
		}
	}
	if !strings.Contains(body, "action=\"/admin/content/jobs/seed/load\"") {
		t.Fatal("页面缺少种子加载表单")
	}
	// 勾选框必须与三个 mode 按钮在同一个 form 内，否则「加载选中」提交不到 tokens。
	formStart := strings.Index(body, `action="/admin/content/jobs/seed/load"`)
	if formStart < 0 {
		t.Fatal("页面缺少种子加载表单")
	}
	formEnd := strings.Index(body[formStart:], "</form>")
	if formEnd < 0 {
		t.Fatal("种子加载表单未闭合")
	}
	formEnd += formStart
	checkbox := strings.Index(body, `name="tokens" value="svetness"`)
	if checkbox < formStart || checkbox > formEnd {
		t.Fatal("勾选框必须在种子加载表单内")
	}
	if got := strings.Count(body, `type="checkbox" name="tokens"`); got != 50 {
		t.Fatalf("本页勾选框 want 50, got %d", got)
	}

	// 第 2 页：50 家、公司不重复；分页文案随之变化。
	rec2 := seedAdminRequest(t, s, http.MethodGet, "/admin/content/jobs?page=2", "")
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET page=2 = %d", rec2.Code)
	}
	body2 := rec2.Body.String()
	if !strings.Contains(body2, "第 2 / 10 页") {
		t.Fatalf("第 2 页分页文案缺失")
	}
	if strings.Contains(body2, `name="tokens" value="svetness"`) {
		t.Fatal("第 2 页不应包含第 1 页的 svetness")
	}

	// 未登录 → 302 到登录页（沿用 finalAuthed/osAuthed）。
	req := httptest.NewRequest(http.MethodGet, "/admin/content/jobs", nil)
	anon := httptest.NewRecorder()
	s.mux.ServeHTTP(anon, req)
	if anon.Code != http.StatusFound || !strings.Contains(anon.Header().Get("Location"), "/admin/os/login") {
		t.Fatalf("未登录应 302 登录页, got %d %s", anon.Code, anon.Header().Get("Location"))
	}
}

// TestAdminJobsSeedLoadAllForm 表单加载全量：302 + msg=、+490、审计、幂等。
func TestAdminJobsSeedLoadAllForm(t *testing.T) {
	s, db, ingestCalls := seedAdminServer(t)

	rec := seedAdminRequest(t, s, http.MethodPost, "/admin/content/jobs/seed/load", "mode=all&page=1&actor=ops")
	if rec.Code != http.StatusFound {
		t.Fatalf("POST seed/load all = %d（%s）", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "msg=") || strings.Contains(loc, "err=") {
		t.Fatalf("应 302 回列表页并带 msg=, got %q", loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	msg := u.Query().Get("msg")
	if !strings.Contains(msg, "新增 490") || !strings.Contains(msg, "已上线 490") {
		t.Fatalf("msg 数量不对: %q", msg)
	}
	if !strings.Contains(loc, "/admin/content/jobs") {
		t.Fatalf("应回岗位源列表页, got %q", loc)
	}

	sources, err := jobs.LoadSources(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 491 {
		t.Fatalf("加载全量后源数量 want 491（底源 1 + 490）, got %d", len(sources))
	}
	if *ingestCalls != 490 {
		t.Fatalf("后台 ingest 应收到 490 源, got %d", *ingestCalls)
	}
	ev, err := jobs.LatestAudit(db, jobs.ActionSeedLoad)
	if err != nil || ev == nil || ev.Actor != "ops" {
		t.Fatalf("admin_audit actor=ops 缺失: %+v err=%v", ev, err)
	}

	// 页面回显：种子总数 490 / 已上线 490 / 最近一次加载时间与操作人。
	recPage := seedAdminRequest(t, s, http.MethodGet, "/admin/content/jobs", "")
	body := recPage.Body.String()
	if !strings.Contains(body, "已上线 <b>490</b> 家") {
		t.Fatalf("页面未显示已上线 490")
	}
	if !strings.Contains(body, "最近一次加载") || !strings.Contains(body, "操作人 <b>ops</b>") {
		t.Fatalf("页面未显示最近一次加载时间与操作人")
	}

	// 幂等：重复全量加载不重复添加。
	rec2 := seedAdminRequest(t, s, http.MethodPost, "/admin/content/jobs/seed/load", "mode=all&page=1&actor=ops")
	if rec2.Code != http.StatusFound {
		t.Fatalf("重复加载 = %d", rec2.Code)
	}
	sources2, _ := jobs.LoadSources(db)
	if len(sources2) != 491 {
		t.Fatalf("重复加载后源数量应仍为 491, got %d", len(sources2))
	}
	if *ingestCalls != 490 {
		t.Fatalf("没有新增时不应再触发 ingest, got %d", *ingestCalls)
	}
	u2, _ := url.Parse(rec2.Header().Get("Location"))
	if !strings.Contains(u2.Query().Get("msg"), "没有新增") {
		t.Fatalf("重复加载应提示没有新增: %q", u2.Query().Get("msg"))
	}
}

// TestAdminJobsSeedLoadPageAndSelectedForms 本页 +50；选中只加勾选数量。
func TestAdminJobsSeedLoadPageAndSelectedForms(t *testing.T) {
	s, db, ingestCalls := seedAdminServer(t)

	rec := seedAdminRequest(t, s, http.MethodPost, "/admin/content/jobs/seed/load", "mode=page&page=1&actor=ops")
	if rec.Code != http.StatusFound {
		t.Fatalf("POST seed/load page = %d", rec.Code)
	}
	sources, _ := jobs.LoadSources(db)
	if len(sources) != 51 {
		t.Fatalf("加载本页后源数量 want 51, got %d", len(sources))
	}
	if *ingestCalls != 50 {
		t.Fatalf("本页 ingest 应收到 50 源, got %d", *ingestCalls)
	}

	// 取第 3 页 3 家（复选框重复 tokens 字段形态）。
	page3, err := s.Jobs.SeedCatalog(3, jobs.SeedPageSize)
	if err != nil || len(page3.Items) < 4 {
		t.Fatalf("SeedCatalog(3): %v", err)
	}
	vals := url.Values{}
	vals.Set("mode", "selected")
	vals.Set("page", "3")
	vals.Set("actor", "ops")
	for _, it := range page3.Items[:3] {
		vals.Add("tokens", it.Token)
	}
	rec = seedAdminRequest(t, s, http.MethodPost, "/admin/content/jobs/seed/load", vals.Encode())
	if rec.Code != http.StatusFound {
		t.Fatalf("POST seed/load selected = %d", rec.Code)
	}
	sources, _ = jobs.LoadSources(db)
	if len(sources) != 54 {
		t.Fatalf("加载选中后源数量 want 54, got %d", len(sources))
	}
	if *ingestCalls != 53 {
		t.Fatalf("选中 ingest 应累计 53 源, got %d", *ingestCalls)
	}

	// 再提交同一批 → 0 新增。
	rec = seedAdminRequest(t, s, http.MethodPost, "/admin/content/jobs/seed/load", vals.Encode())
	sources, _ = jobs.LoadSources(db)
	if len(sources) != 54 {
		t.Fatalf("重复选中后源数量应仍为 54, got %d", len(sources))
	}
	if *ingestCalls != 53 {
		t.Fatalf("重复选中不应再 ingest, got %d", *ingestCalls)
	}
}

// TestAdminJobsSeedLoadRejectsAnonymous 未登录不允许写源。
func TestAdminJobsSeedLoadRejectsAnonymous(t *testing.T) {
	s, db, _ := seedAdminServer(t)
	req := httptest.NewRequest(http.MethodPost, "/admin/content/jobs/seed/load",
		strings.NewReader("mode=all&page=1&actor=attacker"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "/admin/os/login") {
		t.Fatalf("未登录应 302 登录页, got %d %s", rec.Code, rec.Header().Get("Location"))
	}
	sources, _ := jobs.LoadSources(db)
	if len(sources) != 1 {
		t.Fatalf("未登录不应写入源, got %d", len(sources))
	}
}
