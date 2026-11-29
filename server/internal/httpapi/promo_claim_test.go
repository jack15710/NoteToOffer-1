package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// r131：发帖截图入口层限 64KB；handler 在解析前拦截 >60KB，避免 ACA ingress 截断后只报模糊错误。
func TestPromoClaimContentLengthLimit(t *testing.T) {
	s, _ := newAuthHTTPServer(t)
	_, pair, err := s.Accounts.LoginDevice("promo-claim-device", "ios")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/promo/claim/post"

	// 1) ContentLength 超限：不进入 multipart 解析，直接 413 PAYLOAD_TOO_LARGE。
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(""))
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	req.ContentLength = 60<<10 + 1
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限应 413，实际 %d %s", rec.Code, rec.Body.String())
	}
	var env authEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.ErrorCode != "PAYLOAD_TOO_LARGE" || !strings.Contains(env.Message, "60KB") {
		t.Fatalf("超限错误码/提示不符合契约: %+v", env)
	}

	// 2) 未超限但 multipart 损坏：区分「传坏了」与「没传」，提示压缩上限。
	req = httptest.NewRequest(http.MethodPost, path, strings.NewReader("not-a-multipart-body"))
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("损坏 multipart 应 400，实际 %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if !strings.Contains(env.Message, "上传失败") || !strings.Contains(env.Message, "60KB") {
		t.Fatalf("multipart 失败提示不符合契约: %+v", env)
	}
}
