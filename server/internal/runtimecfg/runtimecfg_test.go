package runtimecfg

import (
	"strings"
	"testing"
)

func TestParseP2MapValid(t *testing.T) {
	raw := `[
		{"key":"target","source":"JD","required":true},
		{"key":"RESUME_UNITS","disabled":true},
		{"key":"APPROVED_OPERATIONS","source":"approved operations","enabled":true},
		{"key":"PROFILE","source":"profile","enabled":false,"disabled":false}
	]`
	m, err := ParseP2Map("p2map_v2", 2, raw)
	if err != nil {
		t.Fatalf("ParseP2Map: %v", err)
	}
	if m.ID != "p2map_v2" || m.Version != 2 {
		t.Fatalf("map meta = %+v", m)
	}
	if len(m.Blocks) != 4 {
		t.Fatalf("blocks = %d", len(m.Blocks))
	}
	// key 归一化为大写；enabled 缺省 true；disabled=true → Enabled=false
	if m.Blocks[0].Key != "TARGET" || !m.Blocks[0].Enabled {
		t.Fatalf("target block = %+v", m.Blocks[0])
	}
	if m.Blocks[0].Source != "jd" {
		t.Fatalf("source 归一化 = %q", m.Blocks[0].Source)
	}
	if m.Blocks[1].Key != "RESUME_UNITS" || m.Blocks[1].Enabled {
		t.Fatalf("disabled 未生效: %+v", m.Blocks[1])
	}
	if m.Blocks[2].Source != "approved_operations" {
		t.Fatalf("source 空格未归一化 = %q", m.Blocks[2].Source)
	}
	if m.Blocks[3].Enabled {
		t.Fatalf("explicit enabled 未生效: %+v", m.Blocks[3])
	}
}

func TestParseP2MapInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"not json", `{"key":"PROFILE"}`, "合法 JSON 数组"},
		{"empty", `[]`, "为空"},
		{"not object", `["PROFILE"]`, "不是对象"},
		{"missing key", `[{"source":"profile"}]`, "缺少 key"},
		{"unknown key", `[{"key":"JD_TEXT"}]`, "key 未知"},
		{"duplicate", `[{"key":"PROFILE"},{"key":"profile"}]`, "key 重复"},
		{"all disabled", `[{"key":"PROFILE","enabled":false}]`, "全部 disabled"},
		{"enabled not bool", `[{"key":"PROFILE","enabled":"yes"}]`, "必须是布尔"},
		{"source not string", `[{"key":"PROFILE","source":1}]`, "必须是字符串"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseP2Map("bad", 1, c.raw); err == nil {
				t.Fatalf("期望报错（%s），实际通过", c.want)
			} else if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("错误信息 = %q，应包含 %q", err.Error(), c.want)
			}
		})
	}
}

func TestNormalizeP2Source(t *testing.T) {
	for in, want := range map[string]string{
		"Resume Units":      "resume_units",
		"do-not-change":     "do_not_change",
		"  answers  ":       "answers",
		"B1 snapshot units": "b1_snapshot_units",
	} {
		if got := NormalizeP2Source(in); got != want {
			t.Fatalf("NormalizeP2Source(%q) = %q, want %q", in, got, want)
		}
	}
}
