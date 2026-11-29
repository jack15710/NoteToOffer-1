package httpapi

import (
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestPromptsPageRendersEachSlotOnce r62 回归：
//  1. 每个槽位只能渲染一次（r61 旧实现：非工具退役槽先在“产品线折叠区”渲染，
//     又被旧的“全局退役/兼容”折叠块渲染一次；重复的 id="slot-XXX" 会让抽屉/锚点取错）；
//  2. 顶部两个统计卡片与“每条产品线 Active + 退役/兼容”的分组实际数量一致。
func TestPromptsPageRendersEachSlotOnce(t *testing.T) {
	s, _ := testServer(t)
	req := httptest.NewRequest("GET", "/admin/platform/prompts?lang=all", nil)
	rec := httptest.NewRecorder()
	s.renderPromptsPage(rec, req)
	if rec.Code != 200 {
		t.Fatalf("prompts page status=%d", rec.Code)
	}
	body := rec.Body.String()

	// 1) 槽位 DOM id 必须唯一。
	idRe := regexp.MustCompile(`id="slot-([A-Z0-9_]+)"`)
	seen := map[string]int{}
	for _, m := range idRe.FindAllStringSubmatch(body, -1) {
		seen[m[1]]++
	}
	if len(seen) < 50 {
		t.Fatalf("槽位数量异常：只渲染了 %d 个", len(seen))
	}
	for slot, n := range seen {
		if n != 1 {
			t.Errorf("槽位 %s 渲染了 %d 次（应恰好 1 次；检查是否还有全局退役块与产品线折叠区重复）", slot, n)
		}
	}
	if n := seen["REPAIR_EN"]; n != 1 {
		t.Errorf(`id="slot-REPAIR_EN" 出现 %d 次，应恰好 1 次`, n)
	}

	// 2) 顶部统计卡片。
	stat := func(label string) int {
		t.Helper()
		re := regexp.MustCompile(`<b>(\d+)</b><div class="pp-muted">` + regexp.QuoteMeta(label))
		m := re.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("顶部统计卡片缺 %q", label)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("统计 %q 不是数字: %v", label, err)
		}
		return n
	}
	runtimeN := stat("运行时槽位（")
	configN := stat("Active 配置槽位")
	studentN := stat("学生槽位（")
	retiredN := stat("退役/兼容（")

	// 分组标题里的 Active / 退役数量求和（如“简历线（Active 18 · 退役/兼容 26）”）。
	groupRe := regexp.MustCompile(`<h3>[^<]+（Active (\d+)(?: · 退役/兼容 (\d+))?）</h3>`)
	activeSum, retiredSum := 0, 0
	for _, m := range groupRe.FindAllStringSubmatch(body, -1) {
		a, _ := strconv.Atoi(m[1])
		activeSum += a
		if m[2] != "" {
			r, _ := strconv.Atoi(m[2])
			retiredSum += r
		}
	}
	if activeSum == 0 {
		t.Fatal("没有解析到产品线分组的 Active 数量")
	}
	if got := runtimeN + configN + studentN; got != activeSum {
		t.Errorf("Active 统计口径不一致：卡片合计 %d（运行时 %d + 配置 %d + 学生 %d），分组标题合计 %d",
			got, runtimeN, configN, studentN, activeSum)
	}
	if retiredN != retiredSum {
		t.Errorf("退役/兼容统计口径不一致：卡片 %d，分组折叠区合计 %d", retiredN, retiredSum)
	}

	totalRe := regexp.MustCompile(`共 (\d+) 个槽位`)
	tm := totalRe.FindStringSubmatch(body)
	if tm == nil {
		t.Fatal("分组说明缺“共 N 个槽位”")
	}
	total, _ := strconv.Atoi(tm[1])
	if total != len(seen) {
		t.Errorf("“共 %d 个槽位”与实际渲染的唯一槽位数 %d 不一致", total, len(seen))
	}
	if total != runtimeN+configN+studentN+retiredN {
		t.Errorf("槽位总数 %d 与四类卡片合计 %d 不一致", total, runtimeN+configN+studentN+retiredN)
	}

	// 3) 新多语言槽位必须落在正确产品线分组：S51_EN/ZH → 简历线；四个学生槽位 → 学生线。
	groupBlock := func(headingPrefix string) string {
		t.Helper()
		marker := `<div class="pp-card"><h3>` + headingPrefix
		i := strings.Index(body, marker)
		if i < 0 {
			t.Fatalf("页面找不到分组 %q", headingPrefix)
		}
		rest := body[i+len(marker):]
		if j := strings.Index(rest, `<div class="pp-card"><h3>`); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	resumeBlock := groupBlock("简历线（")
	for _, slot := range []string{"S51_EN", "S51_ZH", "CONDENSE_EN", "CONDENSE_ZH"} {
		if !strings.Contains(resumeBlock, `id="slot-`+slot+`"`) {
			t.Errorf("%s 未出现在简历线分组", slot)
		}
	}
	studentBlock := groupBlock("学生线（")
	for _, slot := range []string{"P1_STUDENT_EN", "P2_STUDENT_EN", "P1_STUDENT_ZH", "P2_STUDENT_ZH"} {
		if !strings.Contains(studentBlock, `id="slot-`+slot+`"`) {
			t.Errorf("%s 未出现在学生线分组（应有 4 个学生槽位）", slot)
		}
	}
	if got := strings.Count(studentBlock, `id="slot-P`); got != 4 {
		t.Errorf("学生线分组槽位数=%d，期望 4（P1/P2 × EN/ZH）", got)
	}
}
