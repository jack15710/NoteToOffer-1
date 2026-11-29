package jsonflex

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestStringsAcceptsGroupedObjects 回归：S12 真实输出 counter_asks 为
// [{"round":"一面","questions":[...]}]，旧 []string 会整单解析失败（v9.14 真实走查复现）。
func TestStringsAcceptsGroupedObjects(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"plain array", `["a","b"]`, []string{"a", "b"}},
		{"single string", `"a"`, []string{"a"}},
		{"grouped questions", `[{"round":"一面","questions":["q1","q2"]},{"round":"二面","items":["q3"]}]`, []string{"q1", "q2", "q3"}},
		{"object with question", `[{"question":"q1"},{"text":"q2"}]`, []string{"q1", "q2"}},
		{"wrapped items", `{"items":["q1","q2"]}`, []string{"q1", "q2"}},
		{"mixed + empty", `["a","",{"ask":"b"},null]`, []string{"a", "b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got Strings
			if err := json.Unmarshal([]byte(c.raw), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if !reflect.DeepEqual([]string(got), c.want) {
				t.Fatalf("got %v want %v", []string(got), c.want)
			}
		})
	}
}

// TestStringsMarshalStaysArray 输出侧不变形（仍然序列化回字符串数组）。
func TestStringsMarshalStaysArray(t *testing.T) {
	b, err := json.Marshal(Strings{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `["a","b"]` {
		t.Fatalf("marshal got %s", b)
	}
}
