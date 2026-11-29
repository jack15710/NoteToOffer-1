// prompt_sync_test.go — r104：embed 提示词与 DB active 版本同步。
package resume

import (
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func newPromptSyncSvc(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/ps.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st.DB, nil, nil, ""), st
}

func activeBody(t *testing.T, st *store.Store, slot string) (int, string, string) {
	t.Helper()
	var v int
	var body, promoted string
	if err := st.DB.QueryRow(`SELECT version, COALESCE(body,''), COALESCE(promoted_by,'') FROM prompt_versions
		WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&v, &body, &promoted); err != nil {
		t.Fatalf("active %s: %v", slot, err)
	}
	return v, body, promoted
}

func TestSyncSeededPromptsPublishesNewEmbed(t *testing.T) {
	svc, st := newPromptSyncSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	// 模拟旧种子：正文缺少 keyword_suggestions。
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_p1_review_zh_v1','P1_REVIEW_ZH',1,'active','x','old','startup-embed',?,'old body')`, now); err != nil {
		t.Fatal(err)
	}
	n, err := svc.syncSeededPrompts()
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("应至少升级 P1_REVIEW_ZH 一个槽位，实际 %d", n)
	}
	v, body, promoted := activeBody(t, st, "P1_REVIEW_ZH")
	if v < 2 || promoted != "embed-sync" {
		t.Fatalf("应发布新版本: v=%d promoted=%s", v, promoted)
	}
	if !strings.Contains(body, "keyword_suggestions") || !strings.Contains(body, "suggested_answer") {
		t.Fatalf("新正文应包含建议回答/项目锚点规范")
	}
	// 幂等：再跑一次不应再发版
	before := v
	if _, err := svc.syncSeededPrompts(); err != nil {
		t.Fatal(err)
	}
	v2, _, _ := activeBody(t, st, "P1_REVIEW_ZH")
	if v2 != before {
		t.Fatalf("重复同步不应再发版: %d → %d", before, v2)
	}
}

func TestSyncSeededPromptsNeverOverwritesAdminPrompt(t *testing.T) {
	svc, st := newPromptSyncSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	// 后台自定义：正文不同，但 promoted_by=admin → 不能覆盖。
	if _, err := st.DB.Exec(`INSERT INTO prompt_versions(id,slot,version,status,checksum,notes,promoted_by,created_at,body)
		VALUES('pv_p1_review_zh_v9','P1_REVIEW_ZH',9,'active','x','custom','admin',?,'my customized prompt')`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.syncSeededPrompts(); err != nil {
		t.Fatal(err)
	}
	v, body, promoted := activeBody(t, st, "P1_REVIEW_ZH")
	if v != 9 || promoted != "admin" || body != "my customized prompt" {
		t.Fatalf("后台自定义被覆盖了: v=%d promoted=%s body=%q", v, promoted, body)
	}
}
