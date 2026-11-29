package resume

import (
	"strings"
	"testing"
)

// r63 回归：手机号规则抽取必须排除年份/日期区间，且保留完整括号。

func TestExtractPhoneAcceptsRealNumbers(t *testing.T) {
	cases := []struct{ in, want string }{
		{"+91-9800567487", "+91-9800567487"},
		{"(415) 555-0100", "(415) 555-0100"},
		{"415.555.0100", "415.555.0100"},
		{"415 555 0100", "415 555 0100"},
		{"+1 (415) 555-0100", "+1 (415) 555-0100"},
	}
	for _, tc := range cases {
		if got := extractPhone("call me at " + tc.in); got != tc.want {
			t.Fatalf("extractPhone(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExtractPhoneRejectsDatesAndNonPhones(t *testing.T) {
	cases := []string{
		"2023 - 2024",
		"2018-2022",
		"2027",
		"8.2 CGPA",
		"09/2023 - 06/2024",
		"2018.09—2022.06",
		"123456",        // 6 位数字：不足 7 位
		"415) 555-0100", // 括号不成对（不能把残号当电话）
	}
	for _, in := range cases {
		if got := extractPhone(in); got != "" {
			t.Fatalf("extractPhone(%q) = %q, 期望空（不是电话号码）", in, got)
		}
	}
	// 同一条线上「日期在前、真电话在后」时不能因为日期而漏掉真电话。
	if got := extractPhone("2018 - 2022 | +91-9800567487"); got != "+91-9800567487" {
		t.Fatalf("日期后的真电话被漏掉: %q", got)
	}
}

func phoneValues(p Profile) []string {
	var out []string
	for _, c := range p.Contacts {
		if c.Type == "phone" {
			out = append(out, c.Value)
		}
	}
	if strings.TrimSpace(p.Phone) != "" {
		out = append(out, p.Phone)
	}
	return out
}

// 带教育年份的简历：contacts 不能出现日期，教育行本身要留在正文里。
func TestCleanEducationYearsDoNotBecomeContacts(t *testing.T) {
	raw := `Shovon Halder
shovon@example.com | +91-9800567487

教育经历
2018 - 2022 B.Tech in Computer Science
2023 - 2024 Higher Secondary

技能
Go, Python
`
	clean, _, prof := Clean(raw)
	phones := phoneValues(prof)
	if len(phones) == 0 {
		t.Fatalf("真实手机号应被抽到: contacts=%+v", prof.Contacts)
	}
	foundReal := false
	for _, v := range phones {
		if v == "+91-9800567487" {
			foundReal = true
		}
		for _, bad := range []string{"2018", "2022", "2023", "2024"} {
			if strings.Contains(v, bad) {
				t.Fatalf("教育年份进了 contacts: %+v", prof.Contacts)
			}
		}
	}
	if !foundReal {
		t.Fatalf("真实手机号未保留: %+v", prof.Contacts)
	}
	for _, keep := range []string{"2018 - 2022", "2023 - 2024"} {
		if !strings.Contains(clean, keep) {
			t.Fatalf("教育年份不应被当电话删掉，缺 %q：%s", keep, clean)
		}
	}
}

// 没有任何真电话、只有教育年份：不能产出 phone contact。
func TestCleanOnlyEducationYearsHasNoPhoneContact(t *testing.T) {
	raw := `Jane Doe
jane@example.com

Education
2018 - 2022 Bachelor of Technology
2023 - 2024 Higher Secondary
`
	_, _, prof := Clean(raw)
	if got := phoneValues(prof); len(got) != 0 {
		t.Fatalf("只有教育年份时不应有 phone contact: %+v", got)
	}
}
