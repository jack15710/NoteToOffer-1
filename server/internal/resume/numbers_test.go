package resume

import "testing"

func TestNumberWarningsExamples(t *testing.T) {
	cases := []struct {
		name       string
		source     string
		output     string
		wantWarn   bool
		wantNumber string
	}{
		{
			name:   "derived percent from latency pair is allowed",
			source: "Reduced P95 latency from 800ms to 300ms.",
			output: "Cut P95 latency by 62.5%, from 800ms to 300ms.",
		},
		{
			name:   "derived years from date span is allowed",
			source: "Backend Engineer 2019 - 2023 at Acme.",
			output: "4 years of backend experience.",
		},
		{
			name:       "unsourced percent is a warning",
			source:     "Built REST APIs with Spring Boot.",
			output:     "Improved throughput by 35% across the platform.",
			wantWarn:   true,
			wantNumber: "35%",
		},
		{
			name:       "approx count is a warning",
			source:     "Owned internal tooling.",
			output:     "约 50 次线上问题排查。",
			wantWarn:   true,
			wantNumber: "50 次",
		},
		{
			name:   "quantity conversion 5万 equals 50,000",
			source: "Owned inventory sync service handling 50,000 messages per day.",
			output: "Owned inventory sync for 5万 messages per day.",
		},
		{
			name:   "quantity conversion 1.2亿 equals 120,000,000",
			source: "Served 120,000,000 requests in 2024.",
			output: "Served 1.2亿 requests in 2024.",
		},
		{
			name:   "sourced percent is allowed",
			source: "Cut backlog by 90% in one quarter.",
			output: "Cut backlog by 90%.",
		},
		{
			name:   "structural template count is not warned",
			source: "Built resume templates.",
			output: "Choose from 3 templates and 2 sections.",
		},
		{
			name:   "unsourced year is not a performance warning",
			source: "Worked at Acme.",
			output: "Joined in 2018.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ValidateNumberClaims(tc.output, []string{tc.source})
			if !tc.wantWarn {
				if len(got) != 0 {
					t.Fatalf("want no warnings, got %+v", got)
				}
				return
			}
			found := false
			for _, w := range got {
				if w.Number == tc.wantNumber || w.Number == "35%" {
					found = true
				}
			}
			if !found {
				t.Fatalf("want warning for %q, got %+v", tc.wantNumber, got)
			}
		})
	}
}

func TestNumberWarningsApproxAndUnitMismatchAreNotFatal(t *testing.T) {
	got := ValidateNumberClaims("About 50 users, roughly 2x faster.", []string{"Worked on internal tools."})
	if len(got) == 0 {
		t.Fatal("expected warnings for unsourced approx/performance numbers")
	}
	for _, w := range got {
		if w.Reason == "" || w.Context == "" {
			t.Fatalf("warning must be structured: %+v", w)
		}
	}
}

func TestValidateP2NumberWarningsNeverFail(t *testing.T) {
	out := map[string]any{
		"schema_version": "1.0",
		"resume": map[string]any{
			"header": map[string]any{"name": "Alex Chen"},
			"sections": []any{
				map[string]any{"title": "SUMMARY", "type": "paragraphs", "items": []any{
					map[string]any{"text": "Improved throughput by 35% across the platform."},
				}},
			},
		},
		"applied_operations": []any{},
		"dropped_units":      []any{},
	}
	units := []Unit{{ID: "R001", Seq: 1, Section: "SUMMARY", Kind: "bullet", Text: "Built REST APIs with Spring Boot."}}
	validation, err := validateP2(out, units, Profile{Name: "Alex Chen"}, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("number warning must not fail validateP2: %v", err)
	}
	nw, ok := validation["number_warnings"].([]NumberWarning)
	if !ok || len(nw) == 0 {
		t.Fatalf("expected structured number_warnings, got %#v", validation["number_warnings"])
	}
}
