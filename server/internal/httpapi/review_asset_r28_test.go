package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resume"
)

// r28：GET /api/resume/history/{id}/review-asset —— auth+owner，无资产/他人版本 404。
func TestHistoryReviewAssetRouteR28(t *testing.T) {
	s, db := ivR26Server(t)
	s.Resume = resume.New(db, nil, s.Cfg, t.TempDir())
	ts := time.Now().UTC().Format(time.RFC3339)
	// acc_pay 的 ver_r26 有资产（Vera 席）；acc_two 的 ver_two 也有，但跨账号不可读。
	panel := `{"seats":{"vera":{"seat":"vera","expert_id":"INITIAL_INTERVIEWER","seat_name":"Vera · 测谎仪","description":"ROUTE-DESC 技术真实度","focus":"ROUTE-FOCUS 指标矛盾","conclusion":"request_clarification"},"dean":{"seat":"dean","expert_id":"HIRING_MANAGER","seat_name":"Dean · Bar Raiser","description":"ROUTE-DEAN 管理落地","focus":"ROUTE-DEAN-FOCUS 90 天","conclusion":"advance_with_reservations"}}}`
	findings := `[{"finding_id":"F001","seat":"vera","seats":["vera"],"type":"inconsistency","severity":"P0","problem":"ROUTE-PROBLEM 指标自相矛盾","evidence":"R001"}]`
	if _, err := db.Exec(`INSERT INTO review_assets(id,account_id,review_id,history_id,snapshot_id,target_role,company_name,jd_hash,seat,seat_description,seat_focus,findings_json,risks_json,evidence_json,panel_json,score_json,source,created_at)
		VALUES('ra_http','acc_pay','rv_http','ver_r26','snap_http','Backend Engineer','Acme','jd_http','vera','ROUTE-DESC','ROUTE-FOCUS',?, '[]','[]',?,'{}','review',?)`,
		findings, panel, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO review_assets(id,account_id,review_id,history_id,seat,findings_json,source,created_at)
		VALUES('ra_other','acc_two','rv_two','ver_two','ruth','[]','review',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// 同账号无资产版本（上传版本）→ 404。
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
		VALUES('ver_noasset','acc_pay','','upload','',0,'无资产正文','hn','Backend Engineer','dir_r26',?)`, ts); err != nil {
		t.Fatal(err)
	}

	get := func(acc, id, seat string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/resume/history/"+id+"/review-asset?seat="+seat, nil)
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		s.handleHistoryReviewAsset(rec, req, &account.Account{ID: acc})
		return rec
	}

	// 1) owner + 有资产：200，带该席摘要，不回传简历正文/P1 原文。
	rec := get("acc_pay", "ver_r26", "vera")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	data := decodeIVBox(t, rec)
	if data["id"] != "ra_http" || data["history_id"] != "ver_r26" || data["findings_count"] != float64(1) {
		t.Fatalf("回包 = %v", data)
	}
	digest, _ := data["digest_text"].(string)
	if !strings.Contains(digest, "ROUTE-PROBLEM") || !strings.Contains(digest, "Vera · 测谎仪") {
		t.Fatalf("digest_text 缺该席问题：%s", digest)
	}
	body := rec.Body.String()
	for _, bad := range []string{"简历正文", "CANDIDATE_RESUME_UNITS", "P1_REVIEW_EN"} {
		if strings.Contains(body, bad) {
			t.Fatalf("回包泄漏 %q：%s", bad, body)
		}
	}
	// 2) 同资产换席：Dean 摘要用 Dean 描述（seat 查询参数生效）。
	rec = get("acc_pay", "ver_r26", "dean")
	data = decodeIVBox(t, rec)
	if !strings.Contains(data["digest_text"].(string), "ROUTE-DEAN") || strings.Contains(data["digest_text"].(string), "ROUTE-PROBLEM") {
		t.Fatalf("Dean 摘要未按席过滤：%v", data["digest_text"])
	}
	// 3) 跨账号：他人版本 404（不泄露存在性）。
	if rec := get("acc_pay", "ver_two", "ruth"); rec.Code != http.StatusNotFound {
		t.Fatalf("跨账号状态码 = %d，期望 404：%s", rec.Code, rec.Body.String())
	}
	// 4) 无资产 404。
	if rec := get("acc_pay", "ver_noasset", "ruth"); rec.Code != http.StatusNotFound {
		t.Fatalf("无资产状态码 = %d，期望 404：%s", rec.Code, rec.Body.String())
	}
	// 5) 不存在的版本 404。
	if rec := get("acc_pay", "ver_missing", "ruth"); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在版本状态码 = %d，期望 404", rec.Code)
	}
}
