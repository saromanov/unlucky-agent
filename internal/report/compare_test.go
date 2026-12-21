package report

import (
	"testing"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

func TestCompare(t *testing.T) {
	makeReport := func(v, h string) *Report {
		return &Report{Schema: Schema, Run: Run{Baseline: "tar", Fingerprint: map[string]string{"sandbox": "local", "fixture_hash:S18": h}}, Results: []runner.Result{{ScenarioID: "S18", Verdict: v}}}
	}
	for _, tc := range []struct{ a, b, h, want string }{
		{"PASS", "FAIL", "a", "REGRESSION"}, {"FAIL", "PASS", "a", "FIXED"}, {"ERROR", "PASS", "a", "UNVERIFIED"}, {"PASS", "FLAKY", "a", "UNSTABLE"}, {"PASS", "FAIL", "b", "INCOMPARABLE"},
	} {
		rows, err := Compare(makeReport(tc.a, "a"), makeReport(tc.b, tc.h))
		if err != nil || len(rows) != 1 || rows[0].Status != tc.want {
			t.Fatalf("%v: %v %v", tc, rows, err)
		}
	}
}

func TestComparisonCoverage(t *testing.T) {
	a := &Report{Schema: Schema, Run: Run{Baseline: "tar", Fingerprint: map[string]string{"sandbox": "local", "fixture_hash:S18": "a", "env_fs": "ext4"}}, Results: []runner.Result{{ScenarioID: "S18", Verdict: "PASS"}}}
	b := *a
	b.Results = []runner.Result{{ScenarioID: "S19", Verdict: "PASS"}}

	rows, err := Compare(a, &b)
	if err != nil || len(rows) != 2 || rows[0].Status != "MISSING" || rows[1].Status != "NEW" {
		t.Fatalf("coverage: %v %v", rows, err)
	}

	b.Results = a.Results
	b.Run.Fingerprint = map[string]string{"sandbox": "local", "fixture_hash:S18": "a", "env_fs": "tmpfs"}

	rows, err = Compare(a, &b)
	if err != nil || len(rows) != 1 || rows[0].Status != "INCOMPARABLE" {
		t.Fatalf("filesystem: %v %v", rows, err)
	}

	b.Results = append(b.Results, b.Results[0])
	if _, err := Compare(a, &b); err == nil {
		t.Fatal("duplicate case accepted")
	}
}
