package httpapi

import (
	"net/http/httptest"
	"testing"
)

// v5.0.1 旧客户端兼容：%3F 被解码进 Path 时必须还原为 query；正常请求不动。
func TestNormalizeLegacyQuery(t *testing.T) {
	r := httptest.NewRequest("GET", "http://x/api/deepdig/roundtable%3Fcursor=21", nil)
	if !normalizeLegacyQuery(r) {
		t.Fatal("应识别旧客户端的 percent-3F 编码 query")
	}
	if r.URL.Path != "/api/deepdig/roundtable" || r.URL.RawQuery != "cursor=21" {
		t.Fatalf("还原错误：path=%q query=%q", r.URL.Path, r.URL.RawQuery)
	}

	normal := httptest.NewRequest("GET", "http://x/api/deepdig/roundtable?cursor=7", nil)
	if normalizeLegacyQuery(normal) {
		t.Fatal("正常请求不应被改写")
	}
	if normal.URL.Path != "/api/deepdig/roundtable" || normal.URL.RawQuery != "cursor=7" {
		t.Fatalf("正常请求被破坏：%q?%q", normal.URL.Path, normal.URL.RawQuery)
	}

	noQuery := httptest.NewRequest("GET", "http://x/api/deepdig/roundtable", nil)
	if normalizeLegacyQuery(noQuery) {
		t.Fatal("无 query 请求不应被改写")
	}
}
