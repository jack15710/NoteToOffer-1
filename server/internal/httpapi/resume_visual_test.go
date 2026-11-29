package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/resumeexport"
)

const visualP2Output = `{"schema_version":"4.3","status":"ok","resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"location":{"city":"Shanghai"},"contacts":[{"value":"alex@example.com"}]},"sections":[{"id":"summary","type":"summary","title":"Summary","items":["Backend engineer focused on reliable payment systems."]},{"id":"skills","type":"skills","title":"Skills","groups":[{"label":"Languages","items":["Go","Python"]}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Acme Payments","role":"Senior Backend Engineer","period":"2021 - Present","bullets":["Cut p99 latency by 40 percent."]}]},{"id":"education","type":"education","title":"Education","entries":[{"institution":"State University","credential":"B.S. Computer Science","period":"2012 - 2016"}]}]},"applied_operations":[],"warnings":[]}`

func TestRewriteVisualAllTemplates(t *testing.T) {
	s, db := testServer(t)
	s.Accounts = account.New(db)
	s.Resume = &resume.Service{DB: db}
	s.routesResumeV71()
	acc, pair, err := s.Accounts.LoginDevice("dev_visual_r70", "iPhone")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,p2_output_json,output_language,created_at)
		VALUES('rw_visual_r70',?,'rv_visual_r70','sub_visual_r70','t01','done',?,'en',?)`, acc.ID, visualP2Output, now); err != nil {
		t.Fatal(err)
	}
	call := func(query string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/resume/rewrites/rw_visual_r70/visual"+query, nil)
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	infos := resumeexport.AllVisualTemplateInfos()
	if len(infos) != 20 {
		t.Fatalf("视觉模板注册表应有 20 个，实际 %d", len(infos))
	}
	// 注册表列表接口：6 基础 + 4 变体 + 10 Kimi = 20。
	reqList := httptest.NewRequest(http.MethodGet, "/api/resume/visuals", nil)
	reqList.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	recList := httptest.NewRecorder()
	s.mux.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/resume/visuals = %d: %s", recList.Code, recList.Body.String())
	}
	listData := decodeEnvelope(t, recList)["data"].(map[string]any)
	list, _ := listData["templates"].([]any)
	if len(list) != len(infos) || int(listData["count"].(float64)) != len(infos) {
		t.Fatalf("视觉模板列表 count=%v len=%d，注册表=%d", listData["count"], len(list), len(infos))
	}
	for _, tpl := range infos {
		rec := call("?template=" + tpl.ID + "&paper=a4")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", tpl.ID, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("%s Content-Type=%q", tpl.ID, ct)
		}
		html := rec.Body.String()
		// r118：模板 CSS 已落地的走打印引擎（纸张边距交给 .pg，paper=a4 时 @page margin:0），
		// 其余 19 套仍走旧渲染器（@page 带 14mm margin）。
		mustHave := []string{"Alex Chen", "Experience", "Acme Payments", "Education", "State University"}
		if resumeexport.PrintTemplateAvailable(tpl.ID) {
			mustHave = append(mustHave, "@page{size:A4;margin:0}", `class="pg pg1"`)
		} else {
			mustHave = append(mustHave, "@page { size: A4; margin: 14mm; }")
		}
		for _, want := range mustHave {
			if !strings.Contains(html, want) {
				t.Errorf("%s 缺 %q", tpl.ID, want)
			}
		}
		// 引擎会内联分页均衡器（<script data-pp-balancer>），只禁止**外链**脚本。
		for _, forbidden := range []string{"http://", "https://", "<link", "@import", "url(", "<script src"} {
			if strings.Contains(strings.ToLower(html), forbidden) {
				t.Errorf("%s 含外部资源 %q", tpl.ID, forbidden)
			}
		}
	}
	// r118：模板 CSS 落地的走打印引擎（@page margin:0，纸张由 .pg 尺寸决定），
	// 其余仍是旧渲染器（@page 带 14mm margin）。两者都算 Letter 正确。
	letterContains := func(html string) bool {
		return strings.Contains(html, "@page { size: Letter; margin: 14mm; }") ||
			strings.Contains(html, "@page{size:Letter;margin:0}")
	}
	letter := call("?template=classic_serif&paper=letter")
	if letter.Code != http.StatusOK || !letterContains(letter.Body.String()) {
		t.Fatalf("Letter 渲染失败: %d %s", letter.Code, letter.Body.String())
	}
	variantLetter := call("?template=classic_serif_navy&paper=letter")
	if variantLetter.Code != http.StatusOK || !letterContains(variantLetter.Body.String()) {
		t.Fatalf("配色变体 Letter 渲染失败: %d %s", variantLetter.Code, variantLetter.Body.String())
	}
	// Kimi 模板也要能按 paper 选择切换 @page（其内部默认 A4）。
	kimiLetter := call("?template=kimi_teal_sidebar&paper=letter")
	if kimiLetter.Code != http.StatusOK || !strings.Contains(kimiLetter.Body.String(), "@page { size: Letter;") {
		t.Fatalf("Kimi Letter 渲染失败: %d %s", kimiLetter.Code, kimiLetter.Body.String())
	}
	// 无 token 不能读别人简历（视觉版也必须 owner 校验）。
	req := httptest.NewRequest(http.MethodGet, "/api/resume/rewrites/rw_visual_r70/visual?template=classic_serif", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("无 token 不应返回视觉版")
	}
}
