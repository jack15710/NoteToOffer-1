package llmlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 造一次留证（与 internal/llm.CallLogger 落盘格式一致的最小版）。
func writeCall(t *testing.T, root, date, base, slot, content string, status int, truncated bool) {
	t.Helper()
	dir := filepath.Join(root, date)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"deepseek-chat","messages":[{"role":"user","content":"你好"}]}`
	if err := os.WriteFile(filepath.Join(dir, base+"_body.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	res := `{"slot":"` + slot + `","model":"deepseek-chat","attempt":0,"started_at":"` + date + `T10:21:37+08:00",` +
		`"duration_ms":34604,"tokens_in":13559,"tokens_out":8083,"http_status":` + itoa(status) + `,` +
		`"finish_reason":"stop","content_chars":` + itoa(len(content)) + `,"truncated":` + b2s(truncated) + `,` +
		`"content":` + quote(content) + `,"body_file":"` + base + `_body.json"}`
	if err := os.WriteFile(filepath.Join(dir, base+"_res.json"), []byte(res), 0o644); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func b2s(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return `"` + r.Replace(s) + `"`
}

func TestListDatesAndFilter(t *testing.T) {
	root := t.TempDir()
	writeCall(t, root, "2026-11-26", "102102555_p1_review_zh_a0", "P1_REVIEW_ZH", `{"ok":true}`, 200, false)
	writeCall(t, root, "2026-11-26", "102137160_p2_rewrite_zh_a0", "P2_REWRITE_ZH", `{"status":"ok"}`, 200, false)
	writeCall(t, root, "2026-11-25", "090000000_p1_review_en_a0", "P1_REVIEW_EN", `{"bad":`, 500, false)

	dates := Dates(root)
	if len(dates) != 2 || dates[0] != "2026-11-26" {
		t.Fatalf("Dates=%v", dates)
	}

	all, err := List(root, "2026-11-26", "", 0)
	if err != nil || len(all) != 2 {
		t.Fatalf("List=%d err=%v", len(all), err)
	}
	// 按开始时间倒序：102137 > 102102
	if all[0].Base != "102137160_p2_rewrite_zh_a0" {
		t.Fatalf("排序不对: %+v", all[0])
	}
	if !all[0].OK {
		t.Fatalf("200 且未截断应判 OK: %+v", all[0])
	}

	onlyP1, _ := List(root, "2026-11-26", "p1_review", 0)
	if len(onlyP1) != 1 || onlyP1[0].Slot != "P1_REVIEW_ZH" {
		t.Fatalf("槽位过滤失败: %+v", onlyP1)
	}

	failed, _ := List(root, "2026-11-25", "", 0)
	if len(failed) != 1 || failed[0].OK {
		t.Fatalf("500 应判失败: %+v", failed)
	}

	empty, err := List(root, "2020-01-01", "", 0)
	if err != nil || len(empty) != 0 {
		t.Fatalf("不存在的日期应返回空且不报错: %d %v", len(empty), err)
	}
}

func TestLoadReturnsRequestAndContent(t *testing.T) {
	root := t.TempDir()
	content := `{"schema_version":"4.3","resume":{"header":{"name":"Alex"}}}`
	writeCall(t, root, "2026-11-26", "102137160_p2_rewrite_zh_a0", "P2_REWRITE_ZH", content, 200, false)

	d, err := Load(root, "2026-11-26", "102137160_p2_rewrite_zh_a0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.RequestJSON, "messages") {
		t.Fatalf("请求体没读到: %q", d.RequestJSON)
	}
	if !strings.Contains(d.Content, "schema_version") {
		t.Fatalf("响应正文没读到: %q", d.Content)
	}
	if !strings.Contains(d.ResponseJSON, "tokens_in") {
		t.Fatalf("元数据没读到: %q", d.ResponseJSON)
	}
}

func TestLoadRejectsPathTraversal(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"../etc/passwd", "a/b", "..", ""} {
		if _, err := Load(root, "2026-11-26", bad); err == nil {
			t.Fatalf("应拒绝非法 base: %q", bad)
		}
	}
	if _, err := Load(root, "../2026-11-26", "x"); err == nil {
		t.Fatal("应拒绝非法日期")
	}
}

func TestPrettyJSONAndClip(t *testing.T) {
	if got := PrettyJSON(`{"a":1}`); !strings.Contains(got, "\n") {
		t.Fatalf("应格式化: %q", got)
	}
	if got := PrettyJSON(`not json`); got != "not json" {
		t.Fatalf("非 JSON 应原样返回: %q", got)
	}
	long := strings.Repeat("x", 100)
	if got := Clip(long, 20); !strings.Contains(got, "已截断") {
		t.Fatalf("应截断: %q", got)
	}
}
