package report

import (
	"bytes"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

func shardReport(id string, started time.Time, fp map[string]string, ids ...string) *Report {
	results := make([]runner.Result, 0, len(ids))

	for _, scenarioID := range ids {
		results = append(results, runner.Result{ScenarioID: scenarioID, Verdict: runner.VerdictPass})
	}

	fingerprint := make(map[string]string, len(fp))
	maps.Copy(fingerprint, fp)

	for _, scenarioID := range ids {
		fingerprint["fixture_hash:"+scenarioID] = "hash-" + scenarioID
		fingerprint["seed:"+scenarioID] = "42"
	}

	return New(id, "1.0.0", fp["baseline"], started, results, fingerprint)
}

func baseFingerprint() map[string]string {
	return map[string]string{
		"tool_version": "1.0.0",
		"go_version":   "go1.27.0",
		"platform":     "linux/amd64",
		"sandbox":      "local",
		"baseline":     "cp-r",
		"spec_version": "1",
	}
}

func TestMergeReports(t *testing.T) {
	first := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	second := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

	shardOne := shardReport("run-1-shard1", first, baseFingerprint(), "S02", "S03")
	shardTwo := shardReport("run-1-shard2", second, baseFingerprint(), "S01")

	shardOne.Run.FinishedAt = first.Add(time.Minute)
	shardTwo.Run.FinishedAt = second.Add(time.Hour)

	merged, err := Merge([]*Report{shardOne, shardTwo}, "merged-1")
	if err != nil {
		t.Fatal(err)
	}

	if merged.Run.ID != "merged-1" || merged.Run.Baseline != "cp-r" || merged.Run.Version != "1.0.0" {
		t.Fatalf("unexpected run metadata: %+v", merged.Run)
	}

	if !merged.Run.StartedAt.Equal(second) {
		t.Fatalf("started_at=%s, want %s", merged.Run.StartedAt, second)
	}

	if !merged.Run.FinishedAt.Equal(first.Add(time.Minute)) {
		t.Fatalf("finished_at=%s", merged.Run.FinishedAt)
	}

	got := make([]string, 0, len(merged.Results))
	for _, result := range merged.Results {
		got = append(got, result.ScenarioID)
	}

	want := []string{"S01", "S02", "S03"}

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("results=%v, want %v", got, want)
	}

	if merged.Run.Fingerprint["fixture_hash:S01"] != "hash-S01" {
		t.Fatalf("the merged fingerprint must be kept: %v", merged.Run.Fingerprint)
	}
}

func TestMergeReportsValidation(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Report)
		wantErr string
	}{
		{
			name:    "schema",
			mutate:  func(r *Report) { r.Schema = 99 },
			wantErr: "unsupported report schema",
		},
		{
			name:    "duplicate scenario",
			mutate:  func(r *Report) { r.Results = append(r.Results, runner.Result{ScenarioID: "S01"}) },
			wantErr: "duplicate scenario S01",
		},
		{
			name:    "baseline",
			mutate:  func(r *Report) { r.Run.Baseline = "none"; r.Run.Fingerprint["baseline"] = "none" },
			wantErr: "baseline differs",
		},
		{
			name:    "spec version",
			mutate:  func(r *Report) { r.Run.Fingerprint["spec_version"] = "2" },
			wantErr: "spec_version differs",
		},
		{
			name:    "fingerprint",
			mutate:  func(r *Report) { r.Run.Fingerprint["tool_version"] = "2.0.0" },
			wantErr: "fingerprint differs at tool_version",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			one := shardReport("run-1", time.Now(), baseFingerprint(), "S01")
			two := shardReport("run-2", time.Now(), baseFingerprint(), "S02")

			tc.mutate(two)

			if _, err := Merge([]*Report{one, two}, "merged"); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error=%v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestMergeReportsSpecVersion(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name    string
		first   string
		second  string
		wantErr bool
	}{
		{name: "mixed and concrete", first: "mixed", second: "1"},
		{name: "concrete and mixed", first: "1", second: "mixed"},
		{name: "two concrete versions", first: "1", second: "2", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			firstFP := baseFingerprint()
			firstFP["spec_version"] = tc.first

			secondFP := baseFingerprint()
			secondFP["spec_version"] = tc.second

			one := shardReport("run-1", started, firstFP, "S01")
			two := shardReport("run-2", started, secondFP, "S02")

			merged, err := Merge([]*Report{one, two}, "merged")

			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "spec_version differs") {
					t.Fatalf("error=%v, want spec_version differs", err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if len(merged.Results) != 2 {
				t.Fatalf("results=%v, want two merged results", merged.Results)
			}
		})
	}
}

func TestRenderLoadedReport(t *testing.T) {
	path := t.TempDir() + "/report.json"
	rep := shardReport("run-1", time.Now(), baseFingerprint(), "S02")

	if err := WriteJSON(path, rep); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer

	if err := WriteMarkdown(&buf, loaded); err != nil {
		t.Fatal(err)
	}

	out := buf.String()

	for _, want := range []string{"## Fingerprint", "| tool_version | 1.0.0 |", "| S02 | PASS |"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the rendered report must contain %q:\n%s", want, out)
		}
	}
}
