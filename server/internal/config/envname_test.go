package config

import "testing"

func TestValidEnvName(t *testing.T) {
	ok := []string{"ZHIPU_API_KEY", "ARK_API_KEY", "_X", "a1"}
	bad := []string{"", "sk-live-TESTONLY0000000000000000.deadbeef0000000000000000000000",
		"sk-abc", "with space", "有中文", "1LEADING", "A.B"}
	for _, s := range ok {
		if !ValidEnvName(s) {
			t.Fatalf("应合法: %q", s)
		}
	}
	for _, s := range bad {
		if ValidEnvName(s) {
			t.Fatalf("应拒绝: %q", s)
		}
	}
}
