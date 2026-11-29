package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestPromptDirsInSync r43a 回归：仓库里有两份 prompt 目录——
//   - server/config/prompts   （源码/测试/后台 seed 用）
//   - onekey/config/prompts   （一键包与 deploy/Dockerfile 实际挂载的 config）
//
// 历史坑：只改 server/config 不改 onekey/config，本地 18081 重启也看不到新版本；
// 镜像（COPY onekey/config /app/config）更不会带上改动。
// 这个测试在两个目录都存在时逐文件比对；打包/裁剪环境缺目录则跳过。
func TestPromptDirsInSync(t *testing.T) {
	serverDir := filepath.Join("..", "..", "config", "prompts")
	bundleDir := filepath.Join("..", "..", "..", "onekey", "config", "prompts")
	if _, err := os.Stat(serverDir); err != nil {
		t.Skipf("server prompt dir absent: %v", err)
	}
	if _, err := os.Stat(bundleDir); err != nil {
		t.Skipf("bundle prompt dir absent: %v", err)
	}

	read := func(dir string) map[string][]byte {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		out := map[string][]byte{}
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatalf("read %s: %v", e.Name(), err)
			}
			out[e.Name()] = b
		}
		return out
	}

	a, b := read(serverDir), read(bundleDir)
	for name, body := range a {
		other, ok := b[name]
		if !ok {
			t.Errorf("prompt file %s exists in server/config but missing in onekey/config", name)
			continue
		}
		if string(body) != string(other) {
			t.Errorf("prompt file %s differs: server/config vs onekey/config (sync both; deploy uses onekey/config)", name)
		}
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			t.Errorf("prompt file %s exists in onekey/config but missing in server/config", name)
		}
	}
}

// TestRepairSlotsDeclareLanguage r62 回归（P2-8）：REPAIR_EN / REPAIR_ZH 必须声明 language。
// 缺这个属性时后台 Prompt 语言筛选会把它们当“语言中立”——选 English 也会显示 REPAIR_ZH。
func TestRepairSlotsDeclareLanguage(t *testing.T) {
	dir := filepath.Join("..", "..", "config", "prompts")
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("prompt dir absent: %v", err)
	}
	for _, tc := range []struct{ file, want string }{
		{"repair_en.json", "en"},
		{"repair_zh.json", "zh"},
	} {
		raw, err := os.ReadFile(filepath.Join(dir, tc.file))
		if err != nil {
			t.Fatalf("read %s: %v", tc.file, err)
		}
		var slot Slot
		if err := json.Unmarshal(raw, &slot); err != nil {
			t.Fatalf("%s 不是合法槽位 JSON: %v", tc.file, err)
		}
		if slot.Language != tc.want {
			t.Errorf("%s language=%q，应为 %q（后台语言筛选依赖该属性）", tc.file, slot.Language, tc.want)
		}
	}
}
