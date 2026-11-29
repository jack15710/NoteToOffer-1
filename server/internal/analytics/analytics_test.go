// analytics_test.go — v7.1 埋点白名单 / Ingest 接受性 / 漏斗定义（r19 P0-2）。
package analytics

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

// v71RequiredEvents P0-2 要求必须支持的事件（命名最终以此为准；resume_exported 为基线复用）。
var v71RequiredEvents = []string{
	"resume_snapshot_created", "review_started", "review_completed", "review_failed",
	"report_viewed", "confirmation_submitted", "template_selected",
	"resume_generated", "resume_generation_failed", "resume_exported",
	"merge_created", "merge_confirmed", "brag_organized",
	"variant_created", "direction_explored", "diagnostic_completed",
}

// v71RetainedEvents iOS/服务端已有事件（必须原样保留，不能因扩展白名单被删/改名）。
var v71RetainedEvents = []string{
	"app_open", "feature_used", "paywall_viewed", "purchase_started", "purchase_succeeded",
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "analytics.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB
}

// 白名单：16 个 v7.1 事件 + 5 个保留事件都在 EventNames，且没有重复（改名/重复会断漏斗或让 Ingest 拒绝）。
func TestEventNamesV71Whitelist(t *testing.T) {
	have := map[string]bool{}
	for _, n := range EventNames {
		if have[n] {
			t.Fatalf("EventNames 重复：%s", n)
		}
		have[n] = true
	}
	for _, n := range append(append([]string{}, v71RequiredEvents...), v71RetainedEvents...) {
		if !have[n] {
			t.Errorf("EventNames 缺事件：%s", n)
		}
	}
	if got, want := len(EventNames), 20+len(v71RequiredEvents)-1; got != want {
		// 16 个 v7.1 事件里 resume_exported 已在基线 20 个内 → 净增 15。
		t.Errorf("EventNames 数量 = %d，期望 %d（基线 20 + v7.1 净增 15）", got, want)
	}
}

// Ingest 必须接受每个 v7.1 事件（含 resume_exported），且 event_id 幂等（重复不重复计数）。
func TestIngestAcceptsV71Events(t *testing.T) {
	db := openTestDB(t)
	at := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	for _, name := range v71RequiredEvents {
		props := map[string]any{"review_id": "rv_probe", "tier": "standard", "counts": 1}
		in := EventInput{EventID: "probe_" + name, EventName: name, OccurredAt: at,
			AccountID: "acc_probe", Source: "server", Platform: "server", Properties: props}
		if err := Ingest(db, in); err != nil {
			t.Fatalf("Ingest(%s) 被拒绝：%v", name, err)
		}
		var n int
		var pj string
		if err := db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(properties_json),'') FROM fact_event WHERE event_name=?`, name).Scan(&n, &pj); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("%s 写入行数 = %d，期望 1", name, n)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(pj), &m); err != nil || m["review_id"] != "rv_probe" {
			t.Fatalf("%s properties 落库异常：%q（err=%v）", name, pj, err)
		}
		// 幂等：同 event_id 再写一次不重复计数。
		if err := Ingest(db, in); err != nil {
			t.Fatalf("重复 Ingest(%s) 报错：%v", name, err)
		}
		_ = db.QueryRow(`SELECT COUNT(*) FROM fact_event WHERE event_name=?`, name).Scan(&n)
		if n != 1 {
			t.Fatalf("%s 重复写入后行数 = %d，期望 1（event_id 幂等失效）", name, n)
		}
	}
}

// 未知事件必须被拒绝（白名单纪律）。
func TestIngestRejectsUnknownEvent(t *testing.T) {
	db := openTestDB(t)
	err := Ingest(db, EventInput{EventID: "probe_unknown", EventName: "not_in_whitelist", AccountID: "acc_probe"})
	if err == nil || !strings.Contains(err.Error(), "未知事件") {
		t.Fatalf("未知事件未拒绝：%v", err)
	}
}

// 漏斗定义：固定 12 行、ord 连续、事件名都在白名单内；旧 5 步中的 4 个名字保留。
func TestFunnelStepsDefinition(t *testing.T) {
	if len(FunnelSteps) != 12 {
		t.Fatalf("FunnelSteps = %d 步，期望 12", len(FunnelSteps))
	}
	wantOrder := []string{"open", "onboarding", "snapshot", "review_started", "review_completed",
		"report_viewed", "confirmation", "template", "generated", "exported", "paywall", "purchase"}
	have := map[string]bool{}
	for _, n := range EventNames {
		have[n] = true
	}
	for i, st := range FunnelSteps {
		if st.Ord != i+1 {
			t.Errorf("第 %d 步 ord = %d，期望 %d", i+1, st.Ord, i+1)
		}
		if st.Step != wantOrder[i] {
			t.Errorf("第 %d 步 = %q，期望 %q", i+1, st.Step, wantOrder[i])
		}
		if st.EventName == "" || !have[st.EventName] {
			t.Errorf("第 %d 步 %s 的事件 %q 不在 EventNames 白名单", i+1, st.Step, st.EventName)
		}
		if st.Label == "" {
			t.Errorf("第 %d 步 %s 缺中文 label", i+1, st.Step)
		}
		if FunnelOrd(st.Step) != st.Ord || FunnelLabel(st.Step) != st.Label {
			t.Errorf("FunnelOrd/FunnelLabel(%s) 不一致", st.Step)
		}
	}
	for _, legacy := range []string{"open", "onboarding", "paywall", "purchase"} {
		if FunnelOrd(legacy) == 999 {
			t.Errorf("旧 step 名 %s 未保留", legacy)
		}
	}
	if FunnelOrd("unknown_step") != 999 {
		t.Error("未知 step 的 FunnelOrd 应为 999")
	}
	if FunnelLabel("unknown_step") != "unknown_step" {
		t.Error("未知 step 的 FunnelLabel 应原样返回")
	}
}
