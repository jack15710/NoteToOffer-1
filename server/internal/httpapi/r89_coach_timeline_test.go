package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// r89：建议被「补进记录」后从教练卡删除并持久化——同一条建议第二次 consume 应 404，
// 重新 GET 卡片也不再包含该条（修「点 3 次记录区多 3 条重复内容」）。
func TestR89CoachConsumeRemovesSuggestion(t *testing.T) {
	s, db, _, tok, accID := coachSetup(t)
	coachBrag(t, db, accID, "we_89", "我在支付团队做了结算服务，把对账失败率从 2% 降到 0.5%")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	code, _, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_89/coach", map[string]any{})
	if code != 200 {
		t.Fatalf("ask code=%d raw=%s", code, raw)
	}

	code2, body, raw2 := v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_89/coach/consume",
		map[string]any{"text": "跟踪转化率变化"})
	if code2 != 200 || body["consumed"] != true {
		t.Fatalf("consume code=%d body=%s raw=%s", code2, body, raw2)
	}
	// 再消费同一条 → 不在卡上（404），不可能重复。
	code3, _, _ := v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_89/coach/consume",
		map[string]any{"text": "跟踪转化率变化"})
	if code3 != 404 {
		t.Fatalf("重复 consume 应 404，实际 code=%d", code3)
	}
	// 重新读卡：该条已消失，其它建议仍在。
	code4, body2, _ := v71JSON(t, ts, tok, http.MethodGet, "/api/brag/we_89/coach", nil)
	if code4 != 200 {
		t.Fatalf("get code=%d", code4)
	}
	latest := body2["latest"].(map[string]any)
	mets, _ := latest["metrics_to_track"].([]any)
	for _, m := range mets {
		if m.(string) == "跟踪转化率变化" {
			t.Fatalf("consume 后 metrics_to_track 仍包含该条: %v", mets)
		}
	}
	if len(mets) != 0 {
		t.Fatalf("metrics_to_track 应只剩 0 条，实际 %v", mets)
	}
	acts, _ := latest["next_actions"].([]any)
	if len(acts) != 1 || acts[0].(string) != "本周补结论" {
		t.Fatalf("next_actions 应保留其它建议: %v", acts)
	}
}

// r89：timeline capture 行下发 has_coach（已问过教练 → 列表「已问过教练」置灰态）。
func TestR89TimelineHasCoach(t *testing.T) {
	s, db, _, tok, accID := coachSetup(t)
	s.mux.HandleFunc("GET /api/timeline", s.requireAuthOrDevice(s.handleTimeline)) // coachSetup 的 mux 只注册了教练路由
	coachBrag(t, db, accID, "we_asked", "我在支付团队做了结算服务，把对账失败率从 2% 降到 0.5%")
	coachBrag(t, db, accID, "we_plain", "今天陪团队做了一次故障复盘，梳理了值班升级路径。")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	code, _, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/brag/we_asked/coach", map[string]any{})
	if code != 200 {
		t.Fatalf("ask code=%d raw=%s", code, raw)
	}

	code2, tlBody, raw2 := v71JSON(t, ts, tok, http.MethodGet, "/api/timeline?limit=20&kinds=capture", nil)
	if code2 != 200 {
		t.Fatalf("timeline code=%d raw=%s", code2, raw2)
	}
	events, _ := tlBody["events"].([]any)
	askedFound, plainFound := false, false
	for _, eAny := range events {
		e, _ := eAny.(map[string]any)
		id, _ := e["id"].(string)
		switch id {
		case "we_asked":
			askedFound = true
			if e["has_coach"] != true {
				t.Fatalf("we_asked 应 has_coach=true: %v", e)
			}
		case "we_plain":
			plainFound = true
			if v, ok := e["has_coach"]; ok && v == true {
				t.Fatalf("we_plain 不应 has_coach: %v", e)
			}
		}
	}
	if !askedFound || !plainFound {
		t.Fatalf("时间线缺 capture 行 asked=%v plain=%v", askedFound, plainFound)
	}
}
