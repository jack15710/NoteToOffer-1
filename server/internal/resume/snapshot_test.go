package resume

import (
	"strings"
	"testing"
)

const sampleResume = `陈宇
中级 Java 后端开发工程师 | 上海 | candidate@example.com | 13800000000

工作经历
2023.09—至今 上海北辰供应链科技有限公司 中级 Java 开发工程师
- 负责库存同步与异常补偿系统，日均处理库存变更消息约 5 万条，消息积压率下降 90%。
- 使用 Spring Boot、MySQL、Redis、RabbitMQ 开发后端接口，接口 P95 响应从 800ms 降至 300ms。

教育背景
2015.09—2019.06 杭州某高校 计算机科学与技术 本科

技能
Java、Spring Boot、MySQL、Redis
`

func TestCleanSplitProfile(t *testing.T) {
	clean, notes, prof := Clean(sampleResume)
	if prof.Name != "陈宇" {
		t.Fatalf("name=%q", prof.Name)
	}
	if len(prof.Contacts) < 2 {
		t.Fatalf("contacts=%v", prof.Contacts)
	}
	if strings.Contains(clean, "candidate@example.com") || strings.Contains(clean, "13800000000") {
		t.Fatalf("contact leaked into review text: %s", clean)
	}
	if !strings.Contains(clean, "# 工作经历") || !strings.Contains(clean, "# 教育背景") {
		t.Fatalf("sections not normalized: %s", clean)
	}
	units := Split(clean)
	if len(units) < 6 {
		t.Fatalf("units=%d", len(units))
	}
	seenExp := false
	for _, u := range units {
		if u.Section == "experience" {
			seenExp = true
		}
		if u.Kind == "bullet" && !strings.HasPrefix(u.Text, "- ") {
			t.Fatalf("bullet lost marker: %q", u.Text)
		}
	}
	if !seenExp {
		t.Fatalf("no experience section: %+v", units)
	}
	if len(notes) == 0 {
		t.Fatalf("expected preprocessing notes")
	}
}

func TestTextQualityGate(t *testing.T) {
	if issue := TextQualityIssue(sampleResume); issue != "" {
		t.Fatalf("clean text rejected: %s", issue)
	}
	scrambled := strings.Join([]string{
		"负责订单履约模块的后端开发，包括订单状态流转、发货单创建、物流单号回传和异常",
		"订单查询。",
		" Spring Cloud MyBatis MySQL Redis 使用 、 、 、 开发内部管理接口，支持运营人员日常",
		"订单处理。 RBAC 参与权限中心改造，基于 模型维护用户、角色、菜单权限接口。",
		"编写接口文档和单元测试，配合前端联调，参与版本上线支持。",
		"2019.07—2021.06 Java 杭州云禾软件有限公司（虚构） 开发工程师",
		"参与企业后台管理系统开发，负责基础数据维护、导出报表和登录鉴权等模块。",
		" Spring Boot MyBatis MySQL CRUD 使用 、 、 完成 接",
	}, "\n")
	if issue := TextQualityIssue(scrambled); issue == "" {
		t.Fatalf("scrambled text accepted")
	}
}
