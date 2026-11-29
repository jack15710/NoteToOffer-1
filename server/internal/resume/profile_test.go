package resume

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestFillProfileOnlyKeepsUserValues(t *testing.T) {
	existing := Profile{Name: "李雷", Email: "user@example.com", Location: "Shanghai"}
	parsed := Profile{
		Name: "Alex Chen", Email: "alex@example.com", Phone: "+1 415 555 0100",
		Location: "San Francisco, CA, US", WorkAuthorization: "OPT",
		Contacts: []Contact{{Type: "email", Value: "alex@example.com"}},
		Links:    []Link{{Label: "linkedin", URL: "linkedin.com/in/alex"}},
	}
	got, changed := fillProfileOnly(existing, parsed)
	if !changed {
		t.Fatal("应检测到 phone/work_authorization/links 变化")
	}
	if got.Name != "李雷" {
		t.Fatalf("已有姓名被覆盖: %q", got.Name)
	}
	if got.Email != "user@example.com" {
		t.Fatalf("已有邮箱被覆盖: %q", got.Email)
	}
	if got.Phone != "+1 415 555 0100" {
		t.Fatalf("空 phone 未回填: %q", got.Phone)
	}
	if got.Location != "Shanghai" {
		t.Fatalf("已有 location 被覆盖: %q", got.Location)
	}
	if got.WorkAuthorization != "OPT" {
		t.Fatalf("空 work_authorization 未回填: %q", got.WorkAuthorization)
	}
	if len(got.Links) != 1 {
		t.Fatalf("links 未回填: %+v", got.Links)
	}
}

func TestMergeParseProfileFromContact(t *testing.T) {
	p := mergeParseProfile(Profile{Name: "规则名"}, map[string]any{
		"full_name":          "Alex Chen",
		"email":              "alex@example.com",
		"phone":              "(415) 555-0100",
		"location":           map[string]any{"city": "San Francisco", "state": "CA", "country": "US"},
		"links":              []any{map[string]any{"type": "linkedin", "url": "linkedin.com/in/alex"}},
		"work_authorization": map[string]any{"status": "OPT", "requires_sponsorship": false},
	})
	if p.Name != "规则名" {
		t.Fatalf("规则姓名不应被模型覆盖: %q", p.Name)
	}
	if p.Email != "alex@example.com" || p.Phone != "(415) 555-0100" {
		t.Fatalf("email/phone 未合并: %+v", p)
	}
	if p.Location != "San Francisco, CA, US" {
		t.Fatalf("location 未合并: %q", p.Location)
	}
	if len(p.Links) != 1 || p.Links[0].URL != "linkedin.com/in/alex" {
		t.Fatalf("links 未合并: %+v", p.Links)
	}
	if p.WorkAuthorization != "OPT" {
		t.Fatalf("work_authorization 未合并: %q", p.WorkAuthorization)
	}
}

func TestSaveProfileRoundTripFields(t *testing.T) {
	svc, _ := parseSvc(t)
	in := Profile{Name: "Alex Chen", Email: "alex@example.com", Phone: "+1 415 555 0100",
		Location: "San Francisco, CA", WorkAuthorization: "OPT", Links: []Link{{Label: "linkedin", URL: "linkedin.com/in/alex"}}}
	if err := svc.SaveProfile("acc-profile", in); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetProfile("acc-profile")
	if err != nil {
		t.Fatal(err)
	}
	if got.Email != in.Email || got.Phone != in.Phone || got.WorkAuthorization != in.WorkAuthorization || got.Location != in.Location {
		t.Fatalf("profile 字段未落库/读回: %+v", got)
	}
	// contacts_json 兼容：email/phone 自动补进 contacts。
	hasEmail, hasPhone := false, false
	for _, c := range got.Contacts {
		if c.Type == "email" && c.Value == in.Email {
			hasEmail = true
		}
		if c.Type == "phone" && c.Value == in.Phone {
			hasPhone = true
		}
	}
	if !hasEmail || !hasPhone {
		t.Fatalf("contacts 未补 email/phone: %+v", got.Contacts)
	}
}

func TestParseAndSnapshotFillsProfileFieldsOnly(t *testing.T) {
	svc, stub := parseSvc(t)
	stubReplies(t, stub, "standard_en.json")
	if err := svc.SaveProfile("acc-parse", Profile{Name: "李雷"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ParseAndSnapshot(context.Background(), "acc-parse", "paste", "", fixture(t, "standard_en.txt")); err != nil {
		t.Fatalf("ParseAndSnapshot: %v", err)
	}
	p, err := svc.GetProfile("acc-parse")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "李雷" {
		t.Fatalf("已有 name 被覆盖: %q", p.Name)
	}
	if p.Email != "alex@example.com" {
		t.Fatalf("email 未回填: %q", p.Email)
	}
	if p.Phone == "" {
		t.Fatal("phone 未回填")
	}
	if !strings.Contains(p.Location, "San Francisco") {
		t.Fatalf("location 未回填: %q", p.Location)
	}
	if len(p.Links) == 0 {
		t.Fatal("links 未回填")
	}
}

func TestBuildParsePayloadKeepsContactFields(t *testing.T) {
	raw := map[string]any{
		"schema_version": "us_resume_1.0",
		"contact": map[string]any{
			"full_name": "Alex Chen", "email": "alex@example.com", "phone": "(415) 555-0100",
			"location":           map[string]any{"city": "San Francisco", "state": "CA", "country": "US"},
			"links":              []any{map[string]any{"type": "linkedin", "url": "linkedin.com/in/alex"}},
			"work_authorization": map[string]any{"status": "OPT"},
		},
		"sections": []any{},
	}
	payload := buildParsePayload(raw, nil, false)
	c, _ := payload["contact"].(map[string]any)
	if c == nil {
		t.Fatal("parse payload 丢失 contact")
	}
	for _, k := range []string{"email", "phone", "location", "links", "work_authorization"} {
		if c[k] == nil {
			t.Fatalf("contact.%s 丢失: %+v", k, c)
		}
	}
	b, _ := json.Marshal(payload)
	if !strings.Contains(string(b), "alex@example.com") || !strings.Contains(string(b), "OPT") {
		t.Fatalf("序列化后 contact 字段丢失: %s", string(b))
	}
}

func TestP2PromptAllowsProfileLocationAndWorkAuth(t *testing.T) {
	for _, want := range []string{"PROFILE.location", "PROFILE.work_authorization", `"location": ""`, `"work_authorization": ""`} {
		if !strings.Contains(p2Template, want) {
			t.Fatalf("P2 prompt 缺少 %q", want)
		}
	}
}

func hasContactType(cs []Contact, typ string) bool {
	for _, c := range cs {
		if strings.EqualFold(strings.TrimSpace(c.Type), typ) && strings.TrimSpace(c.Value) != "" {
			return true
		}
	}
	return false
}

// r62 回归：同一份简历解析两次，第二次走快照复用（reused=true）也必须把解析出的
// 联系方式回填进账号 profile。修前复用分支直接 return，跳过 fillProfileOnly，
// 账号 profile 被清空后就永远补不回来，最终导出的 PDF 丢 email/phone/links。
func TestParseAndSnapshotReuseBackfillsProfile(t *testing.T) {
	svc, stub := parseSvc(t)
	text := fixture(t, "standard_en.txt")
	stubReplies(t, stub, "standard_en.json")
	// 用户手改过的姓名：两条路径都不许被解析结果覆盖。
	if err := svc.SaveProfile("acc-reuse", Profile{Name: "李雷"}); err != nil {
		t.Fatal(err)
	}
	first, err := svc.ParseAndSnapshot(context.Background(), "acc-reuse", "paste", "", text)
	if err != nil {
		t.Fatalf("首次解析: %v", err)
	}
	if first.Reused {
		t.Fatal("首次解析不应 reused")
	}
	// 模拟「上次没写进去」：账号 profile 的联系方式被清空（快照仍在）。
	if _, err := svc.DB.Exec(`UPDATE resume_profiles SET email='', phone='', contacts_json='[]', links_json='[]' WHERE account_id='acc-reuse'`); err != nil {
		t.Fatalf("清空账号 profile: %v", err)
	}
	second, err := svc.ParseAndSnapshot(context.Background(), "acc-reuse", "paste", "", text)
	if err != nil {
		t.Fatalf("二次解析: %v", err)
	}
	if !second.Reused || second.SnapshotID != first.SnapshotID {
		t.Fatalf("第二次应复用同一快照：reused=%v id=%s/%s", second.Reused, first.SnapshotID, second.SnapshotID)
	}
	if stub.calls != 1 {
		t.Fatalf("复用快照不应再调模型，实际 %d 次", stub.calls)
	}
	p, err := svc.GetProfile("acc-reuse")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "李雷" {
		t.Fatalf("用户手改的 name 被解析结果覆盖: %q", p.Name)
	}
	if p.Email != "alex@example.com" {
		t.Fatalf("复用路径未回填 email: %q", p.Email)
	}
	if !strings.Contains(p.Phone, "415") {
		t.Fatalf("复用路径未回填 phone: %q", p.Phone)
	}
	if !hasContactType(p.Contacts, "email") || !hasContactType(p.Contacts, "phone") {
		t.Fatalf("复用路径未回填 contacts: %+v", p.Contacts)
	}
	if len(p.Links) == 0 {
		t.Fatal("复用路径未回填 links")
	}
	// 响应里的 profile 也要完整：客户端拿它预填并保存。
	if second.Profile.Email == "" || second.Profile.Phone == "" || len(second.Profile.Links) == 0 {
		t.Fatalf("复用响应的 profile 缺联系方式: %+v", second.Profile)
	}
}

// r62 回归（旧快照兜底）：profile_json 只存了 name（r45b 之前写入/上一轮写失败），
// 复用时应从 parse_json.contact 把联系方式补回来——仍然只填空。
func TestParseAndSnapshotReuseBackfillsFromParseContact(t *testing.T) {
	svc, stub := parseSvc(t)
	text := fixture(t, "standard_en.txt")
	stubReplies(t, stub, "standard_en.json")
	if _, err := svc.ParseAndSnapshot(context.Background(), "acc-old", "paste", "", text); err != nil {
		t.Fatalf("首次解析: %v", err)
	}
	// 模拟旧数据：快照 profile 只有 name。
	if _, err := svc.DB.Exec(`UPDATE resume_snapshots SET profile_json='{"name":"Alex Chen","contacts":[],"links":[]}' WHERE account_id='acc-old'`); err != nil {
		t.Fatalf("改写快照 profile: %v", err)
	}
	if _, err := svc.DB.Exec(`UPDATE resume_profiles SET email='', phone='', contacts_json='[]', links_json='[]' WHERE account_id='acc-old'`); err != nil {
		t.Fatalf("清空账号 profile: %v", err)
	}
	second, err := svc.ParseAndSnapshot(context.Background(), "acc-old", "paste", "", text)
	if err != nil {
		t.Fatalf("二次解析: %v", err)
	}
	if !second.Reused {
		t.Fatal("第二次应复用快照")
	}
	if stub.calls != 1 {
		t.Fatalf("复用快照不应再调模型，实际 %d 次", stub.calls)
	}
	p, err := svc.GetProfile("acc-old")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Alex Chen" {
		t.Fatalf("快照里的 name 应保留: %q", p.Name)
	}
	if p.Email != "alex@example.com" {
		t.Fatalf("旧快照复用未从 parse.contact 回填 email: %q", p.Email)
	}
	if !strings.Contains(p.Phone, "415") {
		t.Fatalf("旧快照复用未回填 phone: %q", p.Phone)
	}
	if !hasContactType(p.Contacts, "email") || len(p.Links) == 0 {
		t.Fatalf("旧快照复用未回填 contacts/links: contacts=%+v links=%+v", p.Contacts, p.Links)
	}
}

// fillProfileOnly 的姓名契约：只有空 name 才写，用户手改过的 name 永不被解析结果覆盖。
func TestFillProfileOnlyKeepsEditedName(t *testing.T) {
	got, changed := fillProfileOnly(Profile{Name: "李雷"}, Profile{
		Name: "Alex Chen", Email: "alex@example.com",
		Contacts: []Contact{{Type: "email", Value: "alex@example.com"}},
	})
	if !changed {
		t.Fatal("应检测到 email/contacts 变化")
	}
	if got.Name != "李雷" {
		t.Fatalf("用户手改的 name 被覆盖: %q", got.Name)
	}
	if got.Email != "alex@example.com" {
		t.Fatalf("空 email 未回填: %q", got.Email)
	}
}

// r62 回归（P1-2）：ParseAndSnapshot 返回的 profile 必须是「合并后」的账号 profile，
// 不是纯解析结果。用户在库里已有的 name/headline_override/email/phone/links 一律保留，
// 解析值只补空——客户端拿响应回存时才不会把用户手改值回滚。
func TestParseAndSnapshotReturnsMergedProfile(t *testing.T) {
	svc, stub := parseSvc(t)
	stubReplies(t, stub, "standard_en.json")
	// 模拟用户在个人信息卡里手改过并已保存的资料。
	userProfile := Profile{
		Name:              "李雷",
		HeadlineOverride:  "Staff Engineer",
		Email:             "kept@example.com",
		Phone:             "+86 138 0000 0000",
		Location:          "Shanghai",
		WorkAuthorization: "citizen",
		Contacts:          []Contact{{Type: "email", Value: "kept@example.com"}},
		Links:             []Link{{Label: "portfolio", URL: "portfolio.example.com"}},
	}
	if err := svc.SaveProfile("acc-merged", userProfile); err != nil {
		t.Fatal(err)
	}
	snap, err := svc.ParseAndSnapshot(context.Background(), "acc-merged", "paste", "", fixture(t, "standard_en.txt"))
	if err != nil {
		t.Fatalf("ParseAndSnapshot: %v", err)
	}
	stored, err := svc.GetProfile("acc-merged")
	if err != nil {
		t.Fatal(err)
	}
	// 响应 profile 必须等于合并后的账号 profile（这正是客户端 PUT 回去的对象）。
	if !reflect.DeepEqual(snap.Profile, stored) {
		t.Fatalf("parse 响应 profile 应等于合并后的账号 profile\n got=%+v\nwant=%+v", snap.Profile, stored)
	}
	if snap.Profile.Email != "kept@example.com" {
		t.Fatalf("用户已有 email 被解析值覆盖: %q", snap.Profile.Email)
	}
	if strings.Contains(snap.Profile.Phone, "415") {
		t.Fatalf("用户已有 phone 被解析值覆盖: %q", snap.Profile.Phone)
	}
	if snap.Profile.Name != "李雷" || snap.Profile.HeadlineOverride != "Staff Engineer" {
		t.Fatalf("用户已有 name/headline 被覆盖: %+v", snap.Profile)
	}
	if snap.Profile.WorkAuthorization != "citizen" {
		t.Fatalf("用户已有 work_authorization 被覆盖: %q", snap.Profile.WorkAuthorization)
	}
	if len(snap.Profile.Links) != 1 || snap.Profile.Links[0].URL != "portfolio.example.com" {
		t.Fatalf("用户手工加的 links 被解析值覆盖: %+v", snap.Profile.Links)
	}
	for _, c := range snap.Profile.Contacts {
		if strings.Contains(strings.ToLower(c.Value), "alex@example.com") {
			t.Fatalf("解析出的 email 混进了响应 contacts: %+v", snap.Profile.Contacts)
		}
	}
	// 复用快照（reused=true）走的也是同一套合并语义：响应仍是账号当前 profile。
	second, err := svc.ParseAndSnapshot(context.Background(), "acc-merged", "paste", "", fixture(t, "standard_en.txt"))
	if err != nil {
		t.Fatalf("二次解析: %v", err)
	}
	if !second.Reused {
		t.Fatal("第二次应复用快照")
	}
	if !reflect.DeepEqual(second.Profile, stored) {
		t.Fatalf("复用快照的响应 profile 应等于账号 profile\n got=%+v\nwant=%+v", second.Profile, stored)
	}
}
