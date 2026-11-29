package resume

// profile_patch.go — r63：PUT /api/resume/profile 的 RFC 7386 merge-patch 语义。
//
// 背景：同一行 resume_profiles 有两个调用方——
//   - 解析回填：一次性写整行（fillProfileOnly 后 SaveProfile，保留整行覆盖语义）；
//   - 客户端 PUT：用户只改一两个字段时，旧实现按整行 upsert 会把没发来的列写成空串
//     （典型事故：saveProfile 漏发 work_authorization → 每次开始评审都清空）。
//
// 新语义：只有请求里出现的键才更新；显式 ""/[]/null 表示清空；未出现的键保持原值；
// 未知键忽略。旧的整行 SaveProfile 保持不变，供解析回填/内部调用继续使用。

import (
	"encoding/json"
	"strings"
)

// MergeProfile 把 merge patch 应用到当前账号 profile 并落库，返回落库后的完整 profile。
// patch 为 JSON 对象解析后的键值；键存在即参与更新（含显式空值）。
func (s *Service) MergeProfile(accountID string, patch map[string]json.RawMessage) (Profile, error) {
	cur, err := s.GetProfile(accountID)
	if err != nil {
		return Profile{}, err
	}
	has := func(key string) bool {
		_, ok := patch[key]
		return ok
	}
	setString := func(key string, dst *string) error {
		if !has(key) {
			return nil
		}
		if isJSONNull(patch[key]) {
			*dst = ""
			return nil
		}
		var v string
		if err := json.Unmarshal(patch[key], &v); err != nil {
			return errf("字段 %s 必须是字符串", key)
		}
		*dst = v
		return nil
	}

	// 1) 联系方式整组（显式出现才替换；[] / null = 清空）。
	if has("contacts") {
		if isJSONNull(patch["contacts"]) {
			cur.Contacts = []Contact{}
		} else {
			var cs []Contact
			if err := json.Unmarshal(patch["contacts"], &cs); err != nil {
				return Profile{}, errf("字段 contacts 必须是对象数组")
			}
			if cs == nil {
				cs = []Contact{}
			}
			cur.Contacts = cs
		}
	}
	if has("links") {
		if isJSONNull(patch["links"]) {
			cur.Links = []Link{}
		} else {
			var ls []Link
			if err := json.Unmarshal(patch["links"], &ls); err != nil {
				return Profile{}, errf("字段 links 必须是对象数组")
			}
			if ls == nil {
				ls = []Link{}
			}
			cur.Links = ls
		}
	}

	// 2) 标量字段。email/phone/location 与 contacts_json 有派生关系：
	// 改/清这几个列时先移除同类型 contact，再交给 SaveProfile 按新值补一条，
	// 否则清空 email 后 GetProfile 会从旧 contact 把 email 推导回来。
	for _, f := range []struct {
		key string
		dst *string
		typ string
	}{
		{"name", &cur.Name, ""},
		{"headline_override", &cur.HeadlineOverride, ""},
		{"email", &cur.Email, "email"},
		{"phone", &cur.Phone, "phone"},
		{"location", &cur.Location, "location"},
		{"work_authorization", &cur.WorkAuthorization, ""},
	} {
		if err := setString(f.key, f.dst); err != nil {
			return Profile{}, err
		}
		if f.typ != "" && has(f.key) {
			cur.Contacts = removeContactsByType(cur.Contacts, f.typ)
		}
	}

	// 3) 没出现任何已知键 = 空 patch，不写库（保持原值，幂等）。
	known := false
	for _, k := range []string{"name", "headline_override", "email", "phone", "contacts", "links", "location", "work_authorization"} {
		if has(k) {
			known = true
			break
		}
	}
	if !known {
		return cur, nil
	}
	if err := s.SaveProfile(accountID, cur); err != nil {
		return Profile{}, err
	}
	// SaveProfile 会把 email/phone/location 补进 contacts_json；回读保证响应 == 库内真实值。
	return s.GetProfile(accountID)
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

func removeContactsByType(cs []Contact, typ string) []Contact {
	out := make([]Contact, 0, len(cs))
	for _, c := range cs {
		if strings.EqualFold(strings.TrimSpace(c.Type), typ) {
			continue
		}
		out = append(out, c)
	}
	return out
}
