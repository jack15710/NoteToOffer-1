package config

import "testing"

// r89：免费档权益默认全部 50（测试期不输邀请码）；追问档位默认「基本」。
func TestR89Defaults(t *testing.T) {
	cfg, err := New("../../config")
	if err != nil {
		t.Fatal(err)
	}
	iv := cfg.Server().Interview
	if iv.DefaultFollowupTier != "basic" {
		t.Fatalf("default_followup_tier=%q，期望 basic", iv.DefaultFollowupTier)
	}
	found := false
	for _, tr := range iv.FollowupTiers {
		if tr.Default {
			found = true
			if tr.Key != "basic" {
				t.Fatalf("出厂 Default 标志在 %q，期望 basic", tr.Key)
			}
		}
	}
	if !found {
		t.Fatal("followup_tiers 缺 Default 标志")
	}
}
