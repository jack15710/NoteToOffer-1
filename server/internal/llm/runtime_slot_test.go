package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"pivotpath/server/internal/runtimecfg"
)

// TestCompleteJSONUsesDBPromptBody r10 统一运行时：
// CompleteJSON 优先读 prompt_versions active body（整份 slot JSON）；发布开关后同进程切换；
// 无 active 行 / 坏 JSON 时回退 config/prompts 文件。
func TestCompleteJSONUsesDBPromptBody(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		prompts = append(prompts, string(raw))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(okBody(`{"ok":true}`))
	}, nil)
	// 真实 prompt_versions 表（runtimecfg 只读它）
	if _, err := m.DB.Exec(`CREATE TABLE prompt_versions(
		id TEXT PRIMARY KEY, slot TEXT NOT NULL, version INTEGER NOT NULL, status TEXT NOT NULL,
		checksum TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '', promoted_by TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL, body TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	m.SetPromptResolver(runtimecfg.Resolver(m.DB))
	t.Cleanup(runtimecfg.InvalidateAll)

	run := func() string {
		t.Helper()
		var out map[string]any
		if err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
			"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
			"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
		}, &out); err != nil {
			t.Fatalf("CompleteJSON: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(prompts) == 0 {
			t.Fatalf("网关未收到请求")
		}
		last := prompts[len(prompts)-1]
		prompts = prompts[:len(prompts)-1]
		return last
	}

	// 1) 无 DB 行 → config/prompts/s22.json（文件里有中文“分轮评估”字样）
	filePrompt := run()
	if strings.Contains(filePrompt, "DB-S22-MARKER") {
		t.Fatalf("无 DB 行时不应出现 DB 正文")
	}

	// 2) active body（DB 正文）→ 覆盖文件
	body := `{"slot_id":"S22","version":9,"status":"active","sections":[{"section_id":"db","body":"DB-S22-MARKER qa_pairs=${qa_pairs}"}]}`
	if _, err := m.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_s22_v9','S22',9,'active','','r10','tester','2026-11-16T00:00:00Z',?)`, body); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidatePrompt("S22")
	dbPrompt := run()
	if !strings.Contains(dbPrompt, "DB-S22-MARKER") || !strings.Contains(dbPrompt, "问：x") {
		t.Fatalf("DB active body 未生效（变量也未注入）")
	}

	// 3) 新增 v10 draft 不影响；发布后（旧 v9 retired）下一次调用用 v10
	if _, err := m.DB.Exec(`UPDATE prompt_versions SET status='retired' WHERE id='pv_s22_v9'`); err != nil {
		t.Fatal(err)
	}
	body2 := `{"slot_id":"S22","version":10,"status":"active","sections":[{"section_id":"db2","body":"DB-S22-V10-MARKER"}]}`
	if _, err := m.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_s22_v10','S22',10,'active','','r10','tester','2026-11-16T00:00:00Z',?)`, body2); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidatePrompt("S22")
	if got := run(); !strings.Contains(got, "DB-S22-V10-MARKER") || strings.Contains(got, "DB-S22-MARKER qa_pairs") {
		t.Fatalf("发布 v10 后未切换")
	}

	// 4) 坏 JSON body → 回退文件，不阻断调用
	if _, err := m.DB.Exec(`UPDATE prompt_versions SET body='not-a-json-slot' WHERE id='pv_s22_v10'`); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidatePrompt("S22")
	fallback := run()
	if strings.Contains(fallback, "not-a-json-slot") || strings.Contains(fallback, "DB-S22-V10-MARKER") {
		t.Fatalf("坏 JSON 应回退文件")
	}

	// 5) 空 body → 回退文件
	if _, err := m.DB.Exec(`UPDATE prompt_versions SET body='' WHERE id='pv_s22_v10'`); err != nil {
		t.Fatal(err)
	}
	runtimecfg.InvalidatePrompt("S22")
	if got := run(); strings.Contains(got, "DB-S22") {
		t.Fatalf("空 body 应回退文件")
	}
}
