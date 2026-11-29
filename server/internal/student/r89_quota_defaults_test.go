package student

import "testing"

// r89：免费档权益默认全部 50（代码兜底值；线上以配置中心为准）。
func TestR89FreeQuotaDefaults50(t *testing.T) {
	for _, k := range []string{
		"free.ai_actions_per_month", "free.direction_per_90d",
		"free.resume_exports_per_month", "free.interviews_per_month", "free.template_count",
	} {
		if v, ok := ParamDefaults[k].(int); !ok || v != 50 {
			t.Fatalf("%s 默认=%v，期望 50", k, ParamDefaults[k])
		}
	}
}
