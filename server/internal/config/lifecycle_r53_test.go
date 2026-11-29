package config

import "testing"

func TestR53RetiredNodes(t *testing.T) {
	for _, id := range []string{"s27", "s34", "s36"} {
		if got := NodeLifecycle(id); got != "retired" {
			t.Fatalf("%s lifecycle=%q，期望 retired", id, got)
		}
	}
	// 主链仍 active。
	// r55：当前产品线仍 active 的代表节点（面试/学生/结构）。
	for _, id := range []string{"s14", "s22", "s51", "s57"} {
		if got := NodeLifecycle(id); got != "active" {
			t.Fatalf("%s lifecycle=%q，期望 active", id, got)
		}
	}
}
