package resume

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

// parseStub 实现 LLMClient（CompleteText），按顺序返回预置回复；记录 prompt/参数供断言。
type parseStub struct {
	calls       int
	system      string
	user        string
	maxTokens   int
	temperature float64
	slot        string
	replies     []string
	err         error
}

func (p *parseStub) CompleteText(_ context.Context, _, slot, system, user string, maxTokens int, temperature float64) (llm.Resp, error) {
	p.calls++
	p.slot, p.system, p.user = slot, system, user
	p.maxTokens, p.temperature = maxTokens, temperature
	if p.err != nil {
		return llm.Resp{}, p.err
	}
	idx := p.calls - 1
	if idx >= len(p.replies) {
		idx = len(p.replies) - 1
	}
	if idx < 0 {
		return llm.Resp{}, nil
	}
	return llm.Resp{Text: p.replies[idx]}, nil
}

func parseSvc(t *testing.T) (*Service, *parseStub) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "parse.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := &Service{DB: st.DB}
	stub := &parseStub{}
	svc.LLM = stub
	return svc, stub
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "parse", name))
	if err != nil {
		t.Fatalf("读 fixture %s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func stubReplies(t *testing.T, stub *parseStub, names ...string) {
	t.Helper()
	for _, n := range names {
		stub.replies = append(stub.replies, fixture(t, n))
	}
}

// 解析调用契约：槽位/温度/max_tokens/user 句固定；正文走渲染后的提示词（含原文）。
func TestParseOnlyUsesParseSlotAndRendersPrompt(t *testing.T) {
	svc, stub := parseSvc(t)
	text := fixture(t, "standard_en.txt")
	stubReplies(t, stub, "standard_en.json")

	out, err := svc.ParseOnly(context.Background(), "a1", text)
	if err != nil {
		t.Fatalf("ParseOnly: %v", err)
	}
	if stub.slot != "RESUME_PARSE_EN" {
		t.Fatalf("slot = %q，期望 RESUME_PARSE_EN", stub.slot)
	}
	if stub.temperature != 0 {
		t.Fatalf("temperature = %v，期望 0", stub.temperature)
	}
	if stub.maxTokens != 8192 {
		t.Fatalf("max_tokens = %d，期望 8192", stub.maxTokens)
	}
	if stub.user != "Return the JSON now." {
		t.Fatalf("user = %q", stub.user)
	}
	if !strings.Contains(stub.system, "Alex Chen") || !strings.Contains(stub.system, "auto (detect") {
		t.Fatalf("提示词未渲染 RESUME_TEXT/LANGUAGE_HINT")
	}
	if out.Fallback {
		t.Fatal("正常解析不应 fallback")
	}
}

// 英文标准简历：section 顺序、bullet 数、parent_id、行号、display 连续编号。
func TestParseStandardEnglishFlatten(t *testing.T) {
	svc, stub := parseSvc(t)
	text := fixture(t, "standard_en.txt")
	stubReplies(t, stub, "standard_en.json")
	out, err := svc.ParseOnly(context.Background(), "a1", text)
	if err != nil {
		t.Fatalf("ParseOnly: %v", err)
	}
	// section 顺序（heading 文本）
	var headings []string
	for _, u := range out.Units {
		if u.Kind == "heading" {
			headings = append(headings, strings.TrimPrefix(u.Text, "# "))
		}
	}
	want := []string{"SUMMARY", "EXPERIENCE", "PROJECTS", "EDUCATION", "SKILLS", "CERTIFICATIONS", "AWARDS", "LANGUAGES"}
	if strings.Join(headings, ",") != strings.Join(want, ",") {
		t.Fatalf("section 顺序 = %v，期望 %v", headings, want)
	}
	// bullet 数 = 3 + 1 + 2
	bullets := 0
	for _, u := range out.Units {
		if u.Kind == "bullet" {
			bullets++
		}
	}
	if bullets != 6 {
		t.Fatalf("bullet 数 = %d，期望 6", bullets)
	}
	// parent_id：每条 bullet 指向所属 entry_heading
	entryID := map[string]string{} // heading text → id
	for _, u := range out.Units {
		if u.Kind == "entry_heading" {
			entryID[u.Text] = u.ID
		}
	}
	stripeID := entryID["Stripe — Software Engineer (Jun 2022 – Present)"]
	if stripeID == "" {
		t.Fatalf("Stripe entry_heading 未生成：%v", entryID)
	}
	for _, u := range out.Units {
		if u.Kind == "bullet" && strings.Contains(u.Text, "fraud scoring") {
			if u.ParentID != stripeID {
				t.Fatalf("bullet parent_id = %q，期望 %q", u.ParentID, stripeID)
			}
			if u.SourceStartLine == 0 {
				t.Fatalf("bullet 行号未命中：%+v", u)
			}
		}
	}
	// 行号命中率：summary/experience/bullet 都应命中（languages 同行两条现在共享行号）。
	hit, total := 0, 0
	for _, u := range out.Units {
		if u.Kind == "heading" || u.Kind == "entry_heading" || u.Kind == "entry" {
			continue
		}
		total++
		if u.SourceStartLine > 0 {
			hit++
		}
	}
	if total == 0 || hit*10 < total*9 {
		t.Fatalf("行号命中率不足 90%%：%d/%d", hit, total)
	}
	// display 连续编号 + 与 units 对齐
	rows, _ := out.Display["numbered_lines"].([]map[string]any)
	if len(rows) != len(out.Units) {
		t.Fatalf("display 行数 = %d，units = %d", len(rows), len(out.Units))
	}
	for i, r := range rows {
		if r["no"] != i+1 || r["unit_id"] != out.Units[i].ID {
			t.Fatalf("display[%d] = %+v，期望 no=%d id=%s", i, r, i+1, out.Units[i].ID)
		}
	}
	// P1 可直接消费
	if ut := unitsText(out.Units); !strings.HasPrefix(ut, "[R001] ") {
		t.Fatalf("unitsText 不以 [R001] 开头：%q", ut[:min(len(ut), 40)])
	}
}

func TestParseStandardChineseFlatten(t *testing.T) {
	svc, stub := parseSvc(t)
	stubReplies(t, stub, "standard_zh.json")
	out, err := svc.ParseOnly(context.Background(), "a1", fixture(t, "standard_zh.txt"))
	if err != nil {
		t.Fatalf("ParseOnly: %v", err)
	}
	bullets := 0
	for _, u := range out.Units {
		if u.Kind == "bullet" {
			bullets++
			if u.ParentID == "" {
				t.Fatalf("中文 bullet 缺 parent_id：%+v", u)
			}
		}
	}
	if bullets != 5 {
		t.Fatalf("中文 bullet 数 = %d，期望 5", bullets)
	}
	for _, u := range out.Units {
		if u.Kind == "bullet" && u.SourceStartLine == 0 {
			t.Fatalf("中文 bullet 行号未命中：%+v", u)
		}
	}
	if out.Parse["language"] != "zh" {
		t.Fatalf("parse.language = %v，期望 zh", out.Parse["language"])
	}
}

func TestParseMessyColumnsFlatten(t *testing.T) {
	svc, stub := parseSvc(t)
	stubReplies(t, stub, "messy_columns.json")
	out, err := svc.ParseOnly(context.Background(), "a1", fixture(t, "messy_columns.txt"))
	if err != nil {
		t.Fatalf("ParseOnly: %v", err)
	}
	bullets, zero := 0, 0
	for _, u := range out.Units {
		if u.Kind == "bullet" {
			bullets++
			if u.SourceStartLine == 0 {
				zero++
			}
		}
	}
	if bullets != 4 {
		t.Fatalf("messy bullet 数 = %d，期望 4", bullets)
	}
	if zero > 0 {
		t.Fatalf("messy 有 %d 条 bullet 行号未命中（日期/职位/公司错序也应能定位）", zero)
	}
}

func TestParseNotResumeReturnsError(t *testing.T) {
	svc, stub := parseSvc(t)
	stubReplies(t, stub, "not_resume.json")
	_, err := svc.ParseAndSnapshot(context.Background(), "a1", "paste", "", fixture(t, "not_resume.txt"))
	if err == nil {
		t.Fatal("not_resume 应返回 NotResumeError")
	}
	if _, ok := err.(*NotResumeError); !ok {
		t.Fatalf("错误类型 = %T，期望 *NotResumeError", err)
	}
	var snaps int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM resume_snapshots WHERE account_id='a1'`).Scan(&snaps)
	if snaps != 0 {
		t.Fatalf("not_resume 不应建快照，实际 %d", snaps)
	}
}

// JSON 两次失败 → 规则兜底（fallback=true），仍产出可被 P1 消费的 units。
func TestParseFallbackAfterTwoInvalidJSON(t *testing.T) {
	svc, stub := parseSvc(t)
	stub.replies = []string{"not json at all", "still not json"}
	out, err := svc.ParseOnly(context.Background(), "a1", fixture(t, "standard_en.txt"))
	if err != nil {
		t.Fatalf("fallback 不应返回错误：%v", err)
	}
	if !out.Fallback {
		t.Fatal("两次 JSON 失败应 fallback=true")
	}
	if stub.calls != 2 {
		t.Fatalf("应重试 1 次（共 2 次调用），实际 %d", stub.calls)
	}
	if len(out.Units) == 0 {
		t.Fatal("fallback 后 units 为空")
	}
	found := false
	for _, w := range out.Warnings {
		if w.Code == "parse_fallback" || w.Message == "parse_fallback" {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings 缺 parse_fallback：%+v", out.Warnings)
	}
}

// 解析即建快照：同账号同文本只 1 个快照、0 条 resume_history，第二次 reused=true。
func TestParseSnapshotDedupeAndNoHistory(t *testing.T) {
	svc, stub := parseSvc(t)
	text := fixture(t, "standard_en.txt")
	stubReplies(t, stub, "standard_en.json", "standard_en.json")

	first, err := svc.ParseAndSnapshot(context.Background(), "a1", "paste", "", text)
	if err != nil {
		t.Fatalf("首次解析: %v", err)
	}
	if first.Reused {
		t.Fatal("首次不应 reused")
	}
	second, err := svc.ParseAndSnapshot(context.Background(), "a1", "paste", "", text)
	if err != nil {
		t.Fatalf("二次解析: %v", err)
	}
	if !second.Reused || second.SnapshotID != first.SnapshotID {
		t.Fatalf("同文本应复用同一快照：first=%s second=%s reused=%v", first.SnapshotID, second.SnapshotID, second.Reused)
	}
	if stub.calls != 1 {
		t.Fatalf("复用时不应再调模型，实际调用 %d 次", stub.calls)
	}
	var snaps, history, units int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM resume_snapshots WHERE account_id='a1'`).Scan(&snaps)
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='a1'`).Scan(&history)
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM resume_units WHERE snapshot_id=?`, first.SnapshotID).Scan(&units)
	if snaps != 1 {
		t.Fatalf("快照数 = %d，期望 1", snaps)
	}
	if history != 0 {
		t.Fatalf("解析不应写 resume_history，实际 %d", history)
	}
	if units == 0 {
		t.Fatal("resume_units 未落库")
	}
	var parseJSON, textHash string
	_ = svc.DB.QueryRow(`SELECT parse_json, text_hash FROM resume_snapshots WHERE id=?`, first.SnapshotID).Scan(&parseJSON, &textHash)
	if !strings.Contains(parseJSON, "us_resume_1.0") || textHash == "" {
		t.Fatalf("parse_json/text_hash 未落库: parse=%d hash=%q", len(parseJSON), textHash)
	}
}

// 不同账号同文本各自一份快照（去重只在账号内）。
func TestParseSnapshotDedupeScopedToAccount(t *testing.T) {
	svc, stub := parseSvc(t)
	text := fixture(t, "standard_en.txt")
	stubReplies(t, stub, "standard_en.json", "standard_en.json")
	if _, err := svc.ParseAndSnapshot(context.Background(), "a1", "paste", "", text); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ParseAndSnapshot(context.Background(), "a2", "paste", "", text); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM resume_snapshots`).Scan(&n)
	if n != 2 {
		t.Fatalf("跨账号不应复用，快照数 = %d，期望 2", n)
	}
}

// fixture 文件必须都是合法 JSON（防止手写 fixture 坏掉）。
func TestParseFixturesAreValidJSON(t *testing.T) {
	for _, n := range []string{"standard_en.json", "standard_zh.json", "messy_columns.json", "not_resume.json"} {
		var m map[string]any
		if err := json.Unmarshal([]byte(fixture(t, n)), &m); err != nil {
			t.Fatalf("%s 不是合法 JSON: %v", n, err)
		}
		if m["schema_version"] != "us_resume_1.0" {
			t.Fatalf("%s schema_version = %v", n, m["schema_version"])
		}
	}
}

// r43b：行号必须精确（App 显示「第 N 行」；跨空行拼接会让 heading 命中前面无关行）。
func TestParseLineNumbersExact(t *testing.T) {
	cases := []struct {
		name string
		txt  string
		json string
		want map[string]int // unit id → source_start_line
	}{
		{"en", "standard_en.txt", "standard_en.json", map[string]int{
			"R001": 5, "R002": 6, "R003": 8, "R004": 9,
			"R005": 11, "R006": 12, "R007": 13, "R008": 15, "R009": 17,
		}},
		{"zh", "standard_zh.txt", "standard_zh.json", map[string]int{
			"R001": 5, "R002": 6, "R003": 8, "R004": 9,
			"R005": 11, "R006": 12, "R007": 13, "R008": 15, "R009": 17,
		}},
	}
	for _, c := range cases {
		svc, stub := parseSvc(t)
		stubReplies(t, stub, c.json)
		raw := fixture(t, c.txt)
		out, err := svc.ParseOnly(context.Background(), "a1", raw)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		byID := map[string]Unit{}
		for _, u := range out.Units {
			byID[u.ID] = u
		}
		for id, want := range c.want {
			u, ok := byID[id]
			if !ok {
				t.Fatalf("%s: 缺 %s", c.name, id)
			}
			if u.SourceStartLine != want {
				t.Fatalf("%s: %s(%s) start=%d，期望 %d（text=%q）",
					c.name, id, u.Kind, u.SourceStartLine, want, u.Text)
			}
			if u.SourceEndLine < u.SourceStartLine {
				t.Fatalf("%s: %s end < start", c.name, id)
			}
		}
		// 任何 unit 的行号区间都不能跨空行（跨空行=匹配到了错误段落）。
		lines := strings.Split(normalizeParseText(raw), "\n")
		for _, u := range out.Units {
			if u.SourceStartLine == 0 {
				continue
			}
			for ln := u.SourceStartLine; ln <= u.SourceEndLine && ln <= len(lines); ln++ {
				if strings.TrimSpace(lines[ln-1]) == "" {
					t.Fatalf("%s: %s(%s) 行号 %d-%d 跨越空行（%d）",
						c.name, u.ID, u.Kind, u.SourceStartLine, u.SourceEndLine, ln)
				}
			}
		}
	}
}

// r43b：超长简历不得静默截断——>24000 字符时给 truncated warning，且提示词按上限截断。
func TestParseTruncatedWarning(t *testing.T) {
	svc, stub := parseSvc(t)
	stubReplies(t, stub, "standard_en.json")
	long := fixture(t, "standard_en.txt") + strings.Repeat("\nExtra padding line to exceed the parser input cap.", 900) +
		"\nUNIQUE_TAIL_MARKER_9f3a"
	if n := len([]rune(long)); n <= 24000 {
		t.Fatalf("fixture 不够长：%d", n)
	}
	out, err := svc.ParseOnly(context.Background(), "a1", long)
	if err != nil {
		t.Fatalf("ParseOnly: %v", err)
	}
	found := false
	for _, w := range out.Warnings {
		if w.Code == "truncated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("超长输入缺 truncated warning：%+v", out.Warnings)
	}
	if out.Fallback {
		t.Fatal("截断不应触发 fallback")
	}
	if len(out.Units) == 0 {
		t.Fatal("截断后仍应有 units")
	}
	// 提示词 = 模板 + 最多 24000 字符简历（模板本身约 12KB，不能只比 24000）。
	if n, max := len([]rune(stub.system)), len([]rune(resumeParseTemplate))+24000+2000; n > max {
		t.Fatalf("提示词未按上限截断：%d 字符（上限 %d）", n, max)
	}
	if strings.Contains(stub.system, "UNIQUE_TAIL_MARKER_9f3a") {
		t.Fatal("提示词仍包含被截断的尾部内容")
	}
}
