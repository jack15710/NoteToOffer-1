package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/bragcoach"
)

type coachStub struct {
	calls int
	vars  []map[string]string
	err   error
}

func (c *coachStub) CompleteJSON(_ context.Context, _, slot string, vars map[string]string, out any) error {
	c.calls++
	c.vars = append(c.vars, vars)
	if c.err != nil {
		return c.err
	}
	*(out.(*bragcoach.Output)) = bragcoach.Output{
		MetricsToTrack:     []string{"跟踪转化率变化"},
		HowToComplete:      []string{"补齐实验样本"},
		CareerContribution: "证明增长实验能力",
		NextActions:        []string{"本周补结论"},
		EditableNote:       "我独立做了一次增长实验。",
	}
	return nil
}

func coachBrag(t *testing.T, db *sql.DB, acc, id, text string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO work_events
		(id,account_id,occurred_at,captured_at,transcript_text,dedup_hash,created_at)
		VALUES(?,?,?,?,?,?,?)`, id, acc, now, now, text, "h_"+id, now); err != nil {
		t.Fatal(err)
	}
}

func coachSetup(t *testing.T) (*Server, *sql.DB, *coachStub, string, string) {
	t.Helper()
	s, db := testServer(t)
	s.Accounts = account.New(db)
	s.mux = http.NewServeMux()
	stub := &coachStub{}
	s.BragCoach = bragcoach.New(db, stub, s.Entitlements)
	s.BragCoach.ModelOf = func(string) string { return "stub-model" }
	s.routesBragCoach()
	// 旧入口（v51_routes.go 内）单独注册，避免拉起整个 v5.1 注册表。
	s.mux.HandleFunc("POST /api/coach/generate", s.requireAuthOrDevice(s.handleCoachGenerate))
	s.mux.HandleFunc("GET /api/coach/card", s.requireAuthOrDevice(s.handleCoachGet))
	s.mux.HandleFunc("POST /api/coach/check", s.requireAuthOrDevice(s.handleCoachCheck))
	acc, pair, err := s.Accounts.LoginDevice("coach-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	return s, db, stub, pair.AccessToken, acc.ID
}

func TestBragCoachHTTPFlow(t *testing.T) {
	s, db, stub, tok, accID := coachSetup(t)
	coachBrag(t, db, accID, "we_1", "我在支付团队做了结算服务，把对账失败率从 2% 降到 0.5%")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	code, body, raw := v71JSON(t, ts, tok, http.MethodGet, "/api/brag/we_1/coach", nil)
	if code != 200 {
		t.Fatalf("GET 空 thread code=%d raw=%s", code, raw)
	}
	if vs, _ := body["versions"].([]any); len(vs) != 0 {
		t.Fatalf("空 thread 不应有版本: %v", body["versions"])
	}

	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_1/coach", map[string]any{})
	if code != 200 || body["generated"] != true {
		t.Fatalf("POST code=%d body=%s", code, raw)
	}
	latest, _ := body["latest"].(map[string]any)
	if latest == nil || latest["version"].(float64) != 1 {
		t.Fatalf("POST latest 不符: %v", body["latest"])
	}
	if latest["metrics_to_track"] == nil || latest["editable_note"] == "" {
		t.Fatalf("POST 输出字段缺失: %v", latest)
	}
	if latest["model"] != "stub-model" {
		t.Fatalf("版本 model 未记录: %v", latest["model"])
	}

	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_1/coach", map[string]any{"user_update": "补充：这是我和两个同事一起做的"})
	if code != 200 || body["current_version"].(float64) != 2 {
		t.Fatalf("第二次 POST code=%d raw=%s", code, raw)
	}
	if stub.calls != 2 || stub.vars[1]["user_update"] == "" {
		t.Fatalf("第二次 POST 未把 user_update 传给模型: %v", stub.vars[1])
	}

	code, body, raw = v71JSON(t, ts, tok, http.MethodPut, "/api/brag/we_1/coach", map[string]any{"edited_text": "我手改后的教练笔记"})
	if code != 200 || body["saved"] != true {
		t.Fatalf("PUT code=%d raw=%s", code, raw)
	}
	latest, _ = body["latest"].(map[string]any)
	if latest["source"] != "user" || latest["edited_text"] != "我手改后的教练笔记" {
		t.Fatalf("PUT 未保存编辑: %v", latest)
	}

	code, body, raw = v71JSON(t, ts, tok, http.MethodGet, "/api/brag/we_1/coach/versions", nil)
	if code != 200 {
		t.Fatalf("versions code=%d raw=%s", code, raw)
	}
	if vs, _ := body["versions"].([]any); len(vs) < 1 {
		t.Fatalf("versions 应有 >=1 版: %v", body["versions"])
	}
}

// TestBragCoachRetentionKeepsInputUserVersion 复现用户实测场景：
// v1 AI → PUT(v2 user) → POST(v3 AI, previous_note=编辑文本) → POST(v4 AI, previous_note=编辑文本)。
// 期望保留 [4, 2, 1]（latest + 输入 user 版 + v1），而不是 [4, 3, 1]。
func TestBragCoachRetentionKeepsInputUserVersion(t *testing.T) {
	s, db, _, tok, accID := coachSetup(t)
	coachBrag(t, db, accID, "we_1", "我在校园活动里负责拉赞助，谈了 3 家本地商户")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	code, _, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_1/coach", map[string]any{})
	if code != 200 {
		t.Fatalf("v1 code=%d raw=%s", code, raw)
	}
	edit := "我谈下 3 家商户共 5000 元赞助，并整理了复盘。"
	code, body, raw := v71JSON(t, ts, tok, http.MethodPut, "/api/brag/we_1/coach", map[string]any{"edited_text": edit})
	if code != 200 {
		t.Fatalf("PUT code=%d raw=%s", code, raw)
	}
	latest, _ := body["latest"].(map[string]any)
	_ = latest // 编辑版落库（version_id 不再参与保留策略断言）
	for i := 0; i < 2; i++ {
		code, _, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_1/coach", map[string]any{"previous_note": edit})
		if code != 200 {
			t.Fatalf("POST %d code=%d raw=%s", i+1, code, raw)
		}
	}
	code, body, raw = v71JSON(t, ts, tok, http.MethodGet, "/api/brag/we_1/coach/versions", nil)
	if code != 200 {
		t.Fatalf("versions code=%d raw=%s", code, raw)
	}
	vs, _ := body["versions"].([]any)
	// r90：只保留最新一版。
	if len(vs) != 1 {
		t.Fatalf("应保留 1 版（只留最新），实际 %d: %v", len(vs), vs)
	}
	nums := []float64{}
	for _, it := range vs {
		nums = append(nums, it.(map[string]any)["version"].(float64))
	}
	// r90：只留最新一版；用户编辑原文保留在最新版的 input.previous_note 里。
	if len(nums) != 1 || nums[0] != 4 {
		t.Fatalf("期望只保留 [4]（最新版），实际 %v", nums)
	}
	latestV := vs[0].(map[string]any)
	in, _ := latestV["input"].(map[string]any)
	if in["previous_note"] != edit {
		t.Fatalf("latest.input.previous_note=%v，期望用户编辑原文 %q", in["previous_note"], edit)
	}
}

func TestBragCoachRetentionHTTP(t *testing.T) {
	s, db, _, tok, accID := coachSetup(t)
	coachBrag(t, db, accID, "we_1", "我负责的结算服务把对账失败率从 2% 降到 0.5%，并补了自动化测试")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	for i := 0; i < 4; i++ {
		code, _, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_1/coach", map[string]any{})
		if code != 200 {
			t.Fatalf("第 %d 次 POST code=%d raw=%s", i+1, code, raw)
		}
	}
	code, body, raw := v71JSON(t, ts, tok, http.MethodGet, "/api/brag/we_1/coach/versions", nil)
	if code != 200 {
		t.Fatalf("versions code=%d raw=%s", code, raw)
	}
	vs, _ := body["versions"].([]any)
	// r90：只保留最新一版。
	if len(vs) != 1 {
		t.Fatalf("只应保留 1 版（只留最新），实际 %d: %v", len(vs), vs)
	}
	nums := []float64{}
	for _, it := range vs {
		nums = append(nums, it.(map[string]any)["version"].(float64))
	}
	// r90：只保留最新一版。
	if len(nums) != 1 || nums[0] != 4 {
		t.Fatalf("保留策略期望 [4]（最新版），实际 %v", nums)
	}
}

func TestOldCoachEndpointsStillWork(t *testing.T) {
	s, db, _, tok, accID := coachSetup(t)
	coachBrag(t, db, accID, "we_1", "我做了转化率实验，把注册转化率从 3% 提升到 3.5%")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/coach/generate", map[string]any{"note_id": "we_1", "text": "我做了转化率实验，把注册转化率从 3% 提升到 3.5%"})
	if code != 200 || body["generated"] != true {
		t.Fatalf("旧 generate 首次 code=%d raw=%s", code, raw)
	}
	if body["attention"] == "" || body["approach"] == "" {
		t.Fatalf("旧 generate 应返回 attention/approach: %v", body)
	}

	code, body, raw = v71JSON(t, ts, tok, http.MethodGet, "/api/coach/card?note_id=we_1", nil)
	if code != 200 || body["card"] == nil {
		t.Fatalf("旧 card code=%d raw=%s", code, raw)
	}

	// r45a 关键回归：同一条 brag 第二次问不再 PK 500。
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/coach/generate", map[string]any{"note_id": "we_1", "text": "我做了转化率实验，把注册转化率从 3% 提升到 3.5%"})
	if code != 200 || body["generated"] != true {
		t.Fatalf("旧 generate 第二次 code=%d raw=%s", code, raw)
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM notes_coach_cards WHERE note_id='we_1' AND account_id=?`, accID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("r72 起旧卡片表不再新增，实际 %d", rows)
	}

	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/coach/check", map[string]any{"note_id": "we_1", "index": 0, "done": true})
	if code != 200 || body["saved"] != true {
		t.Fatalf("旧 check code=%d raw=%s", code, raw)
	}
}

func TestBragCoachOwnershipHTTP(t *testing.T) {
	s, db, _, tok, accID := coachSetup(t)
	coachBrag(t, db, accID, "we_1", "我负责的项目上线后，客服工单下降了 20%")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	_, otherPair, err := s.Accounts.LoginDevice("coach-device-2", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	code, _, raw := v71JSON(t, ts, otherPair.AccessToken, http.MethodPost, "/api/brag/we_1/coach", map[string]any{})
	if code != http.StatusNotFound {
		t.Fatalf("越权应 404，实际 code=%d raw=%s", code, raw)
	}
	code, _, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_missing/coach", map[string]any{})
	if code != http.StatusNotFound {
		t.Fatalf("不存在应 404，实际 code=%d raw=%s", code, raw)
	}
}
