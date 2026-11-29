package httpapi

// profile_merge_patch_test.go — r63：PUT /api/resume/profile 的 RFC 7386 merge patch 回归。
//
// 语义：出现键才更新；显式 "" / [] 表示清空；未出现的键保持原值。
// 旧客户端「全字段 PUT」行为不变（下方 full PUT 断言）。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type profileContactJSON struct{ Type, Value string }
type profileLinkJSON struct{ Label, URL string }
type profileJSON struct {
	Name, HeadlineOverride, Email, Phone, Location, WorkAuthorization string
	Contacts                                                          []profileContactJSON
	Links                                                             []profileLinkJSON
}

func TestProfilePutMergePatchSemantics(t *testing.T) {
	s, _, _ := testV71Server(t)
	_, pair, err := s.Accounts.LoginDevice("profile-patch-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	tok := pair.AccessToken

	// 1) 全字段 PUT：行为与旧实现一致（email/phone/location 自动补 contacts）。
	full := map[string]any{
		"name": "Alex Chen", "headline_override": "Staff Engineer",
		"email": "alex@example.com", "phone": "+1 415 555 0100",
		"contacts": []any{map[string]any{"type": "portfolio", "value": "https://alex.dev"}},
		"links":    []any{map[string]any{"label": "LinkedIn", "url": "linkedin.com/in/alex"}},
		"location": "San Francisco, CA", "work_authorization": "OPT",
	}
	code, body, raw := v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile", full)
	if code != http.StatusOK {
		t.Fatalf("全字段 PUT = %d %s", code, raw)
	}
	first := snapshotProfile(t, body)
	if first.Email != "alex@example.com" || first.Phone != "+1 415 555 0100" ||
		first.WorkAuthorization != "OPT" || first.HeadlineOverride != "Staff Engineer" {
		t.Fatalf("全字段 PUT 读回不符: %+v", first)
	}

	// 2) 只传 name：email/phone/contacts/links/headline/work auth 全部保持原值。
	code, _, raw = v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile", map[string]any{"name": "李雷"})
	if code != http.StatusOK {
		t.Fatalf("只传 name = %d %s", code, raw)
	}
	code, body, raw = v71JSON(t, ts, tok, http.MethodGet, "/api/resume/profile", nil)
	if code != http.StatusOK {
		t.Fatalf("GET profile = %d %s", code, raw)
	}
	got := snapshotProfile(t, body)
	if got.Name != "李雷" {
		t.Fatalf("name 未更新: %q", got.Name)
	}
	if got.Email != "alex@example.com" || got.Phone != "+1 415 555 0100" ||
		got.Location != "San Francisco, CA" || got.WorkAuthorization != "OPT" ||
		got.HeadlineOverride != "Staff Engineer" {
		t.Fatalf("未出现的标量键被清空: %+v", got)
	}
	if !hasProfileContact(got.Contacts, "email", "alex@example.com") ||
		!hasProfileContact(got.Contacts, "phone", "+1 415 555 0100") ||
		!hasProfileContact(got.Contacts, "portfolio", "https://alex.dev") {
		t.Fatalf("contacts 被覆盖/丢失: %+v", got.Contacts)
	}
	if len(got.Links) != 1 || got.Links[0].URL != "linkedin.com/in/alex" {
		t.Fatalf("links 被覆盖/丢失: %+v", got.Links)
	}

	// 3) 显式 email:"" 清空：列清空，且旧 email contact 不能把它「推导回来」。
	code, body, raw = v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile", map[string]any{"email": ""})
	if code != http.StatusOK {
		t.Fatalf("清空 email = %d %s", code, raw)
	}
	got = snapshotProfile(t, body)
	if got.Email != "" {
		t.Fatalf("email 未清空（可能被旧 contact 推导回来）: %q", got.Email)
	}
	if hasProfileContact(got.Contacts, "email", "") || hasProfileContactType(got.Contacts, "email") {
		t.Fatalf("email 清空后 contacts 仍残留 email 项: %+v", got.Contacts)
	}
	if got.Phone != "+1 415 555 0100" || !hasProfileContactType(got.Contacts, "phone") {
		t.Fatalf("清空 email 不应影响 phone: %+v", got)
	}

	// 4) 显式 links:[] 清空；未出现的 scalar 仍保持。
	code, body, raw = v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile", map[string]any{"links": []any{}})
	if code != http.StatusOK {
		t.Fatalf("清空 links = %d %s", code, raw)
	}
	got = snapshotProfile(t, body)
	if len(got.Links) != 0 || got.Phone != "+1 415 555 0100" || got.Name != "李雷" {
		t.Fatalf("links 清空/其余字段保持不符: %+v", got)
	}

	// 5) 全部字段再 PUT 一次：恢复旧值（证明清空不是不可逆/不是整行默认值）。
	code, body, raw = v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile", full)
	if code != http.StatusOK {
		t.Fatalf("再次全字段 PUT = %d %s", code, raw)
	}
	got = snapshotProfile(t, body)
	if got.Email != "alex@example.com" || got.Phone != "+1 415 555 0100" || len(got.Links) != 1 {
		t.Fatalf("再次全字段 PUT 未恢复: %+v", got)
	}
	if got.Name != "Alex Chen" {
		t.Fatalf("再次全字段 PUT name 不符: %q", got.Name)
	}
	// 空 patch：不写库、不报错、原值返回。
	code, body, raw = v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("空 patch = %d %s", code, raw)
	}
	if snapshotProfile(t, body).Email != "alex@example.com" {
		t.Fatalf("空 patch 改动了 profile: %s", raw)
	}
	// 字段类型不合法 → 400（协议错误，不是用户内容问题）。
	code, _, raw = v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile", map[string]any{"email": 123})
	if code != http.StatusBadRequest {
		t.Fatalf("email 非字符串 = %d %s，期望 400", code, raw)
	}
}

// 这些断言直接按 JSON 键读，避免依赖 resume.Profile 的具体字段类型。
func snapshotProfile(t *testing.T, body map[string]any) profileJSON {
	t.Helper()
	var out profileJSON
	out.Name = apiString(body["name"])
	out.HeadlineOverride = apiString(body["headline_override"])
	out.Email = apiString(body["email"])
	out.Phone = apiString(body["phone"])
	out.Location = apiString(body["location"])
	out.WorkAuthorization = apiString(body["work_authorization"])
	if cs, ok := body["contacts"].([]any); ok {
		for _, c := range cs {
			m, _ := c.(map[string]any)
			if m == nil {
				continue
			}
			out.Contacts = append(out.Contacts, profileContactJSON{apiString(m["type"]), apiString(m["value"])})
		}
	}
	if ls, ok := body["links"].([]any); ok {
		for _, l := range ls {
			m, _ := l.(map[string]any)
			if m == nil {
				continue
			}
			out.Links = append(out.Links, profileLinkJSON{apiString(m["label"]), apiString(m["url"])})
		}
	}
	return out
}

func hasProfileContactType(cs []profileContactJSON, typ string) bool {
	for _, c := range cs {
		if strings.EqualFold(strings.TrimSpace(c.Type), typ) {
			return true
		}
	}
	return false
}

func hasProfileContact(cs []profileContactJSON, typ, value string) bool {
	for _, c := range cs {
		if strings.EqualFold(strings.TrimSpace(c.Type), typ) && strings.TrimSpace(c.Value) == value {
			return true
		}
	}
	return false
}
