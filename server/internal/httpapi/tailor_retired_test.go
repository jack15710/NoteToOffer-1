package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTailorRoutesRetired r68：投递版四条路由全部 410 Gone + ENDPOINT_RETIRED，
// 不鉴权、不落库；服务层代码保留但不再可达。
func TestTailorRoutesRetired(t *testing.T) {
	s, _ := testServer(t)
	s.routesTailor()
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/resume/tailor"},
		{http.MethodGet, "/api/resume/tailor/tr_x"},
		{http.MethodGet, "/api/resume/tailor/tr_x/export?format=pdf"},
		{http.MethodGet, "/api/resume/tailors"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusGone {
			t.Errorf("%s %s = %d，期望 410", tc.method, tc.path, rec.Code)
			continue
		}
		if !strings.Contains(rec.Body.String(), `"error_code":"ENDPOINT_RETIRED"`) {
			t.Errorf("%s %s 缺 ENDPOINT_RETIRED: %s", tc.method, tc.path, rec.Body.String())
		}
	}
}
