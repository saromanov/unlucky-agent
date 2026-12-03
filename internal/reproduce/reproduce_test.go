package reproduce

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/report"
	"github.com/saromanov/unlucky-agent/internal/runner"
	"github.com/saromanov/unlucky-agent/internal/scenario"
)

func writeScenario(t *testing.T, dir, id, shell string, specVersion int) {
	t.Helper()

	data := fmt.Sprintf("id: %s\ntitle: scenario\ngroup: loss\nspec_version: %d\nfixture: project_basic\nseed: 42\n"+
		"damage:\n  - shell: %q\nrestore:\n  mode: newest\n", id, specVersion, shell)

	if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func loadScenarios(t *testing.T, dir string) []*scenario.Scenario {
	t.Helper()

	list, err := scenario.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	return list
}

func writeReport(t *testing.T, path string, fp map[string]string, results []runner.Result) {
	t.Helper()

	if err := report.WriteJSON(path, report.New("run-test", "test", fp["baseline"], time.Now(), results, fp)); err != nil {
		t.Fatal(err)
	}
}

func TestRunOutdated(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 2)

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, map[string]string{"sandbox": "local", "baseline": "cp-r", "spec_version": "1"},
		[]runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if !outcome.Outdated {
		t.Fatalf("an older spec_version must be outdated: %+v", outcome)
	}

	if !strings.Contains(outcome.OutdatedReason, "older") {
		t.Fatalf("the reason must explain the age: %q", outcome.OutdatedReason)
	}

	if len(outcome.Rows) != 0 || len(rerun) != 0 {
		t.Fatalf("an outdated report must not be rerun: rows=%v rerun=%v", outcome.Rows, rerun)
	}
}

func TestRunMixedSpecVersion(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, map[string]string{"sandbox": "local", "baseline": "cp-r", "spec_version": "mixed"},
		[]runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if outcome.Outdated {
		t.Fatalf("a mixed matrix is not outdated: %+v", outcome)
	}

	if len(outcome.Divergences) == 0 || !strings.Contains(outcome.Divergences[0], "spec_version:") {
		t.Fatalf("a mixed matrix must diverge on spec_version: %v", outcome.Divergences)
	}

	if len(rerun) != 0 {
		t.Fatalf("a mixed matrix must not be rerun: %v", rerun)
	}
}

func TestRunMissingScenario(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass},
		{ScenarioID: "S02", Verdict: runner.VerdictPass},
	})

	_, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 1 || !strings.Contains(outcome.Divergences[0], "S02: scenario not found in -dir") {
		t.Fatalf("the missing scenario must diverge: %v", outcome.Divergences)
	}

	if len(outcome.Rows) != 1 || outcome.Rows[0].Actual != "missing" || outcome.Rows[0].Status != StatusDiverged {
		t.Fatalf("the missing scenario must be a divergent row: %v", outcome.Rows)
	}

	if len(rerun) != 1 || rerun[0] != "S01" {
		t.Fatalf("only the present scenario is rerun: %v", rerun)
	}
}

func TestRunIgnoresScenariosOutsideMatrix(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")

	writeScenario(t, dir, "S02", "rm -rf lib", 1)

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 0 {
		t.Fatalf("a scenario outside the matrix must be ignored: %v", outcome.Divergences)
	}

	if len(rerun) != 1 || rerun[0] != "S01" {
		t.Fatalf("only matrix scenarios are rerun: %v", rerun)
	}
}

func TestRunFixtureDivergence(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	writeScenario(t, dir, "S01", "rm -rf lib", 1)

	_, outcome, _, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 1 || !strings.HasPrefix(outcome.Divergences[0], "fixture_hash:S01:") {
		t.Fatalf("an edited fixture must diverge: %v", outcome.Divergences)
	}
}

func TestRunEnvironmentInfo(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")
	fp["go_version"] = "go1.0"
	fp["platform"] = "plan9/386"

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, _, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 0 {
		t.Fatalf("the go version and platform are not divergences: %v", outcome.Divergences)
	}

	if len(outcome.Notes) != 2 {
		t.Fatalf("the go version and platform must be reported as info: %v", outcome.Notes)
	}

	for _, note := range outcome.Notes {
		if !strings.HasPrefix(note, "info:") {
			t.Fatalf("an information line must start with info: %q", note)
		}
	}
}

func TestRunToolVersionDivergence(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("old", local, "local", "", "", "cp-r", "")

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, _, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "new"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 1 || !strings.HasPrefix(outcome.Divergences[0], "tool_version:") {
		t.Fatalf("a tool version change must diverge: %v", outcome.Divergences)
	}
}

func TestLoadUnsupportedSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")

	if err := os.WriteFile(path, []byte(`{"schema": 99}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "unsupported report schema 99") {
		t.Fatalf("an unknown schema must fail, got %v", err)
	}
}

func TestCompareVerdicts(t *testing.T) {
	rep := report.New("run-test", "test", "cp-r", time.Now(), []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass},
		{ScenarioID: "S02", Verdict: runner.VerdictFail},
	}, nil)

	cases := []struct {
		name       string
		results    []runner.Result
		reproduced bool
		statuses   []string
	}{
		{
			name: "all match",
			results: []runner.Result{
				{ScenarioID: "S01", Verdict: runner.VerdictPass},
				{ScenarioID: "S02", Verdict: runner.VerdictFail},
			},
			reproduced: true,
			statuses:   []string{StatusMatch, StatusMatch},
		},
		{
			name: "verdict diverged",
			results: []runner.Result{
				{ScenarioID: "S01", Verdict: runner.VerdictFail},
				{ScenarioID: "S02", Verdict: runner.VerdictFail},
			},
			reproduced: false,
			statuses:   []string{StatusDiverged, StatusMatch},
		},
		{
			name:       "missing result",
			results:    []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}},
			reproduced: false,
			statuses:   []string{StatusMatch, StatusDiverged},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcome := Outcome{}

			CompareVerdicts(&outcome, rep, tc.results)

			if outcome.Reproduced != tc.reproduced {
				t.Fatalf("Reproduced=%v, want %v", outcome.Reproduced, tc.reproduced)
			}

			for i, status := range tc.statuses {
				if outcome.Rows[i].Status != status {
					t.Fatalf("row %d status=%q, want %q", i, outcome.Rows[i].Status, status)
				}
			}
		})
	}
}

func TestRunThenCompareReproduces(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	rep, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 0 || len(rerun) != 1 || rerun[0] != "S01" {
		t.Fatalf("the matrix must be rerun: divergences=%v rerun=%v", outcome.Divergences, rerun)
	}

	CompareVerdicts(&outcome, rep, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	if !outcome.Reproduced {
		t.Fatalf("an identical verdict must reproduce: %+v", outcome)
	}

	if len(outcome.Rows) != 1 || outcome.Rows[0].Status != StatusMatch {
		t.Fatalf("the row must match: %v", outcome.Rows)
	}
}
