package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// seedLLMLog 造一条留证，供页面测试。
func seedLLMLog(t *testing.T, dataDir, date, base, slot, content string) {
	t.Helper()
	dir := filepath.Join(dataDir, "llm_logs", date)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"deepseek-chat","messages":[{"role":"user","content":"请评审这份简历"}]}`
	if err := os.WriteFile(filepath.Join(dir, base+"_body.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	res := `{"slot":"` + slot + `","model":"deepseek-chat","attempt":0,"started_at":"` + date + `T10:21:37+08:00",` +
		`"duration_ms":34604,"tokens_in":13559,"tokens_out":8083,"http_status":200,"finish_reason":"stop",` +
		`"content_chars":` + strconv.Itoa(len(content)) + `,"truncated":false,"content":` + quoteTest(content) +
		`,"body_file":"` + base + `_body.json"}`
	if err := os.WriteFile(filepath.Join(dir, base+"_res.json"), []byte(res), 0o644); err != nil {
		t.Fatal(err)
	}
}

func quoteTest(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return `"` + r.Replace(s) + `"`
}

func TestLLMLogsPageAndDetail(t *testing.T) {
	dataDir := t.TempDir()
	seedLLMLog(t, dataDir, "2026-11-26", "102137160_p2_rewrite_zh_a0", "P2_REWRITE_ZH", `{"schema_version":"4.3"}`)
	seedLLMLog(t, dataDir, "2026-11-26", "102102555_p1_review_zh_a0", "P1_REVIEW_ZH", `{"score":88}`)

	s := &Server{AdminToken: "tok", DataDir: dataDir}

	// 未鉴权 → 跳登录
	req := httptest.NewRequest("GET", "/admin/os/llm-logs", nil)
	rec := httptest.NewRecorder()
	s.handleLLMLogsPage(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("未鉴权应 302，实际 %d", rec.Code)
	}

	// 列表
	req = httptest.NewRequest("GET", "/admin/os/llm-logs?date=2026-11-26", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	s.handleLLMLogsPage(rec, req)
	body := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("列表页 %d", rec.Code)
	}
	for _, want := range []string{"P1_REVIEW_ZH", "P2_REWRITE_ZH", "看请求/响应", "13559"} {
		if !strings.Contains(body, want) {
			t.Fatalf("列表页缺 %q", want)
		}
	}

	// 详情
	req = httptest.NewRequest("GET", "/admin/os/llm-logs/view?date=2026-11-26&base=102137160_p2_rewrite_zh_a0", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	s.handleLLMLogViewPage(rec, req)
	detail := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("详情页 %d", rec.Code)
	}
	for _, want := range []string{"① 请求", "② 响应正文", "请评审这份简历", "schema_version", "tokens_in"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("详情页缺 %q", want)
		}
	}

	// 非法 base → 页面报错但不 500
	req = httptest.NewRequest("GET", "/admin/os/llm-logs/view?date=2026-11-26&base=../secret", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	s.handleLLMLogViewPage(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "非法") {
		t.Fatalf("非法 base 应展示错误: %d %s", rec.Code, rec.Body.String()[:80])
	}
}
