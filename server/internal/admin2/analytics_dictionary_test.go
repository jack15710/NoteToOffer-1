// analytics_dictionary_test.go — v7.1 事件字典契约（r19 P0-2）。
//
// 口径：EventNames（Ingest 白名单）与 event_dictionary（后台展示/契约）必须同步；
// 每个 v7.1 事件都要有 label + 触发点说明，缺失会让 Ingest 拒绝或后台看不到字段口径。
package admin2

import (
	"testing"

	"pivotpath/server/internal/analytics"
)

// v71DictionaryEvents 本次必须进字典的事件（16 个 v7.1 + 5 个保留 + 漏斗第 2 步 onboarding_completed）。
var v71DictionaryEvents = []string{
	"resume_snapshot_created", "review_started", "review_completed", "review_failed",
	"report_viewed", "confirmation_submitted", "template_selected",
	"resume_generated", "resume_generation_failed", "resume_exported",
	"merge_created", "merge_confirmed", "brag_organized",
	"variant_created", "direction_explored", "diagnostic_completed",
	"app_open", "feature_used", "onboarding_completed",
	"paywall_viewed", "purchase_started", "purchase_succeeded",
}

func TestV71EventDictionary(t *testing.T) {
	svc, _ := testSvc(t)
	es, err := svc.Events()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]map[string]any{}
	for _, e := range es {
		name, _ := e["name"].(string)
		byName[name] = e
	}
	whitelist := map[string]bool{}
	for _, n := range analytics.EventNames {
		whitelist[n] = true
	}
	for _, name := range v71DictionaryEvents {
		e, ok := byName[name]
		if !ok {
			t.Errorf("event_dictionary 缺事件 %s", name)
			continue
		}
		if !whitelist[name] {
			t.Errorf("事件 %s 在字典里但不在 analytics.EventNames 白名单（Ingest 会拒绝）", name)
		}
		if label, _ := e["label"].(string); label == "" {
			t.Errorf("事件 %s 缺 label", name)
		}
		if trigger, _ := e["trigger"].(string); trigger == "" {
			t.Errorf("事件 %s 缺触发点说明", name)
		}
		props, _ := e["props"].([]string)
		if len(props) == 0 {
			t.Errorf("事件 %s 缺属性列表", name)
		}
		if scope, _ := e["scope"].(string); scope == "" {
			t.Errorf("事件 %s 缺 scope", name)
		}
	}
	// 反向：字典里的 resume/core/monetization 事件必须都在白名单内（避免出现“只展示不可上报”的死条目）。
	for name, e := range byName {
		if scope, _ := e["scope"].(string); scope == "resume" || scope == "core" || scope == "monetization" {
			if !whitelist[name] {
				t.Errorf("字典事件 %s（scope=%s）不在白名单", name, scope)
			}
		}
	}
}
