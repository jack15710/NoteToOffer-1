package jobs

import "testing"

func TestCandidateFromATSURL(t *testing.T) {
	cases := []struct {
		url, ats, token string
		ok              bool
	}{
		{"https://boards.greenhouse.io/esri/jobs/5219796007", SourceGreenhouse, "esri", true},
		{"https://job-boards.greenhouse.io/databricks/jobs/8374611002", SourceGreenhouse, "databricks", true},
		{"https://jobs.lever.co/spotify/abc", SourceLever, "spotify", true},
		{"https://www.linkedin.com/jobs/view/1", "", "", false},
		{"https://boards.greenhouse.io/embed/job_board?for=x", "", "", false},
	}
	for _, c := range cases {
		got, ok := candidateFromATSURL(c.url)
		if ok != c.ok || (ok && (got.ATS != c.ats || got.Token != c.token)) {
			t.Fatalf("%s => %+v %v", c.url, got, ok)
		}
	}
}
