package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"pivotpath/server/internal/pdfdoc"
	"pivotpath/server/internal/school"
	"pivotpath/server/internal/student"
)

// TestConsoleHidesPercentForSmallCohort 学校 Console 模板：cohort 激活 <10 时不得显示百分比。
func TestConsoleHidesPercentForSmallCohort(t *testing.T) {
	page := &consolePage{
		Admin:     &school.Admin{SchoolID: "demo_school", SchoolName: "Demo U", Email: "a@demo.edu"},
		Title:     "Overview",
		MaxActive: 30,
		MaxBrags:  60,
		Overview: &school.Overview{
			SchoolID: "demo_school", SchoolName: "Demo U", Term: "Fall 2026",
			Invited: 100, Activated: 60, WeeklyActive: 30, BragTotal: 120, BragPerStudent: 2,
			ResumeRate: 50, InterviewRate: 20, DirectionRate: 66.7, AtRisk: 8, ActivationRate: 60,
			Trend: []school.TrendPoint{{Week: "2026-10-20", Active: 10, Brags: 20}, {Week: "2026-10-27", Active: 30, Brags: 60}},
			ByMajor: []school.MajorStat{
				{Major: "Computer Science", Students: 22, Activated: 20, BragTotal: 60, BragPerHead: 3, DirectionPct: 65, ResumePct: 70},
				{Major: "Biology", Students: 5, Activated: 4, BragTotal: 3, BragPerHead: 0.75, DirectionPct: 42, ResumePct: 42},
			},
			SampleRule: "cohort 样本<10 不展示百分比",
		},
	}
	var buf bytes.Buffer
	if err := consoleTmpl.ExecuteTemplate(&buf, "overview", page); err != nil {
		t.Fatalf("render overview: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "sample &lt; 10") && !strings.Contains(out, "sample < 10") {
		t.Fatalf("小样本专业必须显示 sample < 10 提示")
	}
	if !strings.Contains(out, "65.0%") {
		t.Fatalf("大样本专业应显示百分比")
	}
	if strings.Contains(out, "42.0%") {
		t.Fatalf("小样本专业不得出现百分比")
	}
}

// TestPDFDocBuilds 学校一页 PDF：可被识别、含标题、ASCII 安全。
func TestPDFDocBuilds(t *testing.T) {
	doc := pdfdoc.New("Career Center Cohort Report")
	doc.Sub("Demo U generated 2026-11-10")
	doc.KV("Invited students", "100")
	doc.Table([]string{"Major", "Students"}, [][]string{{"Computer Science", "22"}})
	doc.Line("中文不应崩溃")
	b := doc.Bytes()
	if !bytes.HasPrefix(b, []byte("%PDF-1.4")) {
		t.Fatalf("PDF header wrong: %q", b[:8])
	}
	if !bytes.Contains(b, []byte("%%EOF")) {
		t.Fatal("PDF missing EOF")
	}
	if !bytes.Contains(b, []byte("Career Center Cohort Report")) {
		t.Fatal("PDF missing title")
	}
}

// TestStudentErrMapping 域错误码 → 信封错误码与状态码。
func TestStudentErrMapping(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{student.CodeQuotaExceeded, 429},
		{student.CodeTenantDenied, 403},
		{student.CodeSampleTooSmall, 409},
		{student.CodeProfileMissing, 409},
		{student.CodeNotFound, 404},
		{student.CodeBadRequest, 400},
	}
	for _, c := range cases {
		rec := newErrRecorder()
		writeStudentErr(rec, student.Err(c.code, "mock"))
		if rec.status != c.status {
			t.Fatalf("%s status want %d got %d", c.code, c.status, rec.status)
		}
		var body map[string]any
		_ = json.Unmarshal(rec.body.Bytes(), &body)
		if body["error_code"] != c.code || body["ok"] != false {
			t.Fatalf("%s envelope wrong: %v", c.code, body)
		}
	}
}

type errRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newErrRecorder() *errRecorder { return &errRecorder{header: http.Header{}, status: 200} }

func (e *errRecorder) Header() http.Header         { return e.header }
func (e *errRecorder) WriteHeader(code int)        { e.status = code }
func (e *errRecorder) Write(b []byte) (int, error) { return e.body.Write(b) }
