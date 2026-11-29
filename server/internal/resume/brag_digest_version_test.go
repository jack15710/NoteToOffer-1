package resume

// brag_digest_version_test.go — r63：brag 素材聚合渲染 + resume_history 落库。

import (
	"strings"
	"testing"
	"time"
)

func TestRenderBragDigestTextLineNumbers(t *testing.T) {
	text, lines := RenderBragDigestText("Backend Engineer", []BragSelectedNote{
		{Title: "支付平台迁移", Summary: "主导迁移", Metrics: []string{"0.5%", " "}, Skills: []string{"Go", "SQL"}},
		{Title: "  ", Summary: ""}, // 空标题/摘要：整条材料被跳过，不产生空行
		{Title: "团队协作", Skills: []string{"Leadership"}},
	})
	want := "Selected brag materials · Backend Engineer\n" +
		"[R001] 支付平台迁移\n" +
		"[R002] 主导迁移\n" +
		"[R003] Metrics: 0.5%\n" +
		"[R004] Skills: Go, SQL\n" +
		"[R005] 团队协作\n" +
		"[R006] Skills: Leadership"
	if text != want {
		t.Fatalf("聚合文本不符：\n got=%q\nwant=%q", text, want)
	}
	if lines != 7 {
		t.Fatalf("line_count=%d，期望 7（标题 + 6 个单元行）", lines)
	}
	if got := strings.Count(text, "[R"); got != 6 {
		t.Fatalf("单元行数=%d，期望 6", got)
	}
}

func TestSaveBragDigestVersionPersistsRow(t *testing.T) {
	svc, _ := parseSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := svc.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc-brag-ver','brag@local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	out, err := svc.SaveBragDigestVersion("acc-brag-ver", "Backend Engineer", []BragSelectedNote{
		{Title: "支付平台迁移", Summary: "主导迁移，失败率降到 0.5%", Metrics: []string{"0.5%"}},
	})
	if err != nil {
		t.Fatalf("SaveBragDigestVersion: %v", err)
	}
	if !strings.HasPrefix(out.VersionID, "ver_") {
		t.Fatalf("version_id 前缀不符: %q", out.VersionID)
	}
	var full, source, digID, position, hash string
	if err := svc.DB.QueryRow(`SELECT full_text,source,dig_id,position,text_hash FROM resume_history WHERE id=?`,
		out.VersionID).Scan(&full, &source, &digID, &position, &hash); err != nil {
		t.Fatalf("resume_history 未写入: %v", err)
	}
	if source != "brag_digest" || digID != "" || position != "Backend Engineer" {
		t.Fatalf("元数据不符: source=%q dig=%q position=%q", source, digID, position)
	}
	if !strings.HasPrefix(full, "Selected brag materials · Backend Engineer\n[R001] 支付平台迁移") {
		t.Fatalf("全文格式不符:\n%s", full)
	}
	if out.Chars != len([]rune(full)) || out.LineCount != 4 || hash == "" {
		t.Fatalf("chars/line_count/hash 不符: %+v full=%q", out, full)
	}
}
