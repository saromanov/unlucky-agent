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

func TestCompareSpecVersion(t *testing.T) {
	tests := []struct {
		name             string
		fromReport       string
		local            string
		wantOutdated     bool
		wantIncomparable bool
		wantDivergence   bool
	}{
		{name: "identical mixed", fromReport: "mixed", local: "mixed"},
		{name: "same version", fromReport: "2", local: "2"},
		{name: "older report", fromReport: "1", local: "2", wantOutdated: true},
		{name: "report number against local mixed", fromReport: "2", local: "mixed", wantIncomparable: true, wantDivergence: true},
		{name: "report mixed against local number", fromReport: "mixed", local: "2", wantIncomparable: true, wantDivergence: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var outcome Outcome

			outdated, incomparable := compareSpecVersion(tc.fromReport, tc.local, &outcome)

			if outdated != tc.wantOutdated {
				t.Fatalf("outdated=%v, want %v (outcome=%+v)", outdated, tc.wantOutdated, outcome)
			}

			if incomparable != tc.wantIncomparable {
				t.Fatalf("incomparable=%v, want %v (outcome=%+v)", incomparable, tc.wantIncomparable, outcome)
			}

			if hasSpecDivergence := specDivergence(outcome.Divergences); hasSpecDivergence != tc.wantDivergence {
				t.Fatalf("spec_version divergence=%v, want %v: %v", hasSpecDivergence, tc.wantDivergence, outcome.Divergences)
			}

			if tc.wantIncomparable && outcome.Cause != CauseMatrix {
				t.Fatalf("an incomparable spec_version must blame the matrix: %q", outcome.Cause)
			}

			if !tc.wantOutdated && outcome.OutdatedReason != "" {
				t.Fatalf("a non-outdated comparison must not set a reason: %q", outcome.OutdatedReason)
			}
		})
	}
}

func specDivergence(divergences []string) bool {
	for _, d := range divergences {
		if strings.HasPrefix(d, "spec_version:") {
			return true
		}
	}

	return false
}

func TestRunMixedSpecVersionMatchesMixed(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 2)
	writeScenario(t, dir, "S02", "rm -rf src", 1)

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, map[string]string{"sandbox": "local", "baseline": "cp-r", "spec_version": "mixed", "tool_version": "test"},
		[]runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if outcome.Outdated {
		t.Fatalf("an equal mixed matrix is not outdated: %+v", outcome)
	}

	if outcome.Cause == CauseMatrix {
		t.Fatalf("an equal mixed matrix must not blame the matrix: %+v", outcome)
	}

	if specDivergence(outcome.Divergences) {
		t.Fatalf("an equal mixed matrix must not diverge on spec_version: %v", outcome.Divergences)
	}

	if len(rerun) != 1 || rerun[0] != "S01" {
		t.Fatalf("the matching matrix is rerun for the present scenario: %v", rerun)
	}
}

func TestRunNumberAgainstMixedSpecVersion(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 2)
	writeScenario(t, dir, "S02", "rm -rf src", 1)

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, map[string]string{"sandbox": "local", "baseline": "cp-r", "spec_version": "2"},
		[]runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if outcome.Outdated {
		t.Fatalf("a number against a mixed matrix is not outdated: %+v", outcome)
	}

	if !specDivergence(outcome.Divergences) {
		t.Fatalf("a number against a mixed matrix must diverge on spec_version: %v", outcome.Divergences)
	}

	if outcome.Cause != CauseMatrix {
		t.Fatalf("a spec_version divergence must blame the matrix: %q", outcome.Cause)
	}

	if len(rerun) != 0 {
		t.Fatalf("a spec_version divergence must not be rerun: %v", rerun)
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

	wantNotes := 2

	for _, key := range envKeys {
		if fp[key] == "" {
			wantNotes++
		}
	}

	if len(outcome.Notes) != wantNotes {
		t.Fatalf("notes=%v, want %d", outcome.Notes, wantNotes)
	}

	for _, prefix := range []string{"info: go_version", "info: platform"} {
		found := false

		for _, note := range outcome.Notes {
			if strings.HasPrefix(note, prefix) {
				found = true
			}
		}

		if !found {
			t.Fatalf("notes=%v, want %q", outcome.Notes, prefix)
		}
	}

	for _, note := range outcome.Notes {
		if !strings.HasPrefix(note, "info:") {
			t.Fatalf("an information line must start with info: %q", note)
		}
	}
}

func TestRunEnvSetSuppressesUnknownNote(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")
	fp["env_sed"] = "sed sentinel"

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, _, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	for _, note := range outcome.Notes {
		if strings.Contains(note, "env_sed unknown") {
			t.Fatalf("a report with env_sed set must not be noted as unknown: %v", outcome.Notes)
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

func TestRunEnvDivergence(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")
	fp["env_tar"] += "garbage"

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, _, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 1 || !strings.HasPrefix(outcome.Divergences[0], "env: env_tar:") {
		t.Fatalf("an environment change must diverge: %v", outcome.Divergences)
	}

	if outcome.Cause != CauseEnvironment {
		t.Fatalf("Cause=%q, want %q", outcome.Cause, CauseEnvironment)
	}
}

func TestEnvDivergences(t *testing.T) {
	cases := []struct {
		name           string
		report         map[string]string
		local          map[string]string
		diverged       bool
		wantNote       string
		wantNotes      int
		wantDivergence string
	}{
		{
			name:      "report without env keys",
			report:    map[string]string{},
			local:     map[string]string{"env_tar": "tar (GNU tar) 1.35"},
			diverged:  false,
			wantNote:  "info: env_tar unknown in report",
			wantNotes: len(envKeys),
		},
		{
			name:           "empty local value",
			report:         map[string]string{"env_tar": "tar (GNU tar) 1.35"},
			local:          map[string]string{"env_tar": ""},
			diverged:       true,
			wantNote:       "info: env_kernel unknown in report",
			wantNotes:      len(envKeys) - 1,
			wantDivergence: "env: env_tar: report=tar (GNU tar) 1.35 local=",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var outcome Outcome

			if got := envDivergences(tc.report, tc.local, &outcome); got != tc.diverged {
				t.Fatalf("diverged=%v, want %v", got, tc.diverged)
			}

			if len(outcome.Notes) != tc.wantNotes {
				t.Fatalf("notes=%v, want %d", outcome.Notes, tc.wantNotes)
			}

			found := false

			for _, note := range outcome.Notes {
				if note == tc.wantNote {
					found = true
				}
			}

			if !found {
				t.Fatalf("notes=%v, want %q", outcome.Notes, tc.wantNote)
			}

			if tc.wantDivergence != "" {
				if len(outcome.Divergences) != 1 || outcome.Divergences[0] != tc.wantDivergence {
					t.Fatalf("divergences=%v, want %q", outcome.Divergences, tc.wantDivergence)
				}
			}
		})
	}
}

func TestRunReportWithoutEnvKeys(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")

	for _, key := range envKeys {
		delete(fp, key)
	}

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, rerun, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 0 {
		t.Fatalf("a report without env keys must not diverge: %v", outcome.Divergences)
	}

	if len(outcome.Notes) != len(envKeys) {
		t.Fatalf("every missing env key must be noted: %v", outcome.Notes)
	}

	if len(rerun) != 1 || rerun[0] != "S01" {
		t.Fatalf("a report without env keys must be rerun: %v", rerun)
	}

	if outcome.Cause != "" {
		t.Fatalf("Cause=%q, want empty", outcome.Cause)
	}
}

func TestRunMatrixCauseOverridesEnvironment(t *testing.T) {
	dir := t.TempDir()
	writeScenario(t, dir, "S01", "rm -rf src", 1)

	local := loadScenarios(t, dir)
	fp := report.BuildFingerprint("test", local, "local", "", "", "cp-r", "")
	fp["env_tar"] += "garbage"
	fp["tool_version"] = "old"

	repPath := filepath.Join(t.TempDir(), "report.json")
	writeReport(t, repPath, fp, []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}})

	_, outcome, _, err := Run(Plan{ReportPath: repPath, ScenarioDir: dir, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if len(outcome.Divergences) != 2 {
		t.Fatalf("both classes must be listed: %v", outcome.Divergences)
	}

	if outcome.Cause != CauseMatrix {
		t.Fatalf("a matrix divergence must win: Cause=%q", outcome.Cause)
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
		cause      string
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
			cause:      CauseMatrix,
			statuses:   []string{StatusDiverged, StatusMatch},
		},
		{
			name:       "missing result",
			results:    []runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}},
			reproduced: false,
			cause:      CauseMatrix,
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

			if outcome.Cause != tc.cause {
				t.Fatalf("Cause=%q, want %q", outcome.Cause, tc.cause)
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

	if outcome.Cause != "" {
		t.Fatalf("a reproduced outcome must not carry a cause: %q", outcome.Cause)
	}

	if len(outcome.Rows) != 1 || outcome.Rows[0].Status != StatusMatch {
		t.Fatalf("the row must match: %v", outcome.Rows)
	}
}

func TestMergedReportReproduces(t *testing.T) {
	base := func() map[string]string {
		return map[string]string{
			"tool_version": "test",
			"sandbox":      "local",
			"baseline":     "cp-r",
			"spec_version": "1",
		}
	}

	one := report.New("run-1", "test", "cp-r", time.Now(),
		[]runner.Result{{ScenarioID: "S01", Verdict: runner.VerdictPass}}, base())
	two := report.New("run-2", "test", "cp-r", time.Now(),
		[]runner.Result{{ScenarioID: "S02", Verdict: runner.VerdictPass}}, base())

	merged, err := report.Merge([]*report.Report{one, two}, "merged-1")
	if err != nil {
		t.Fatal(err)
	}

	var outcome Outcome

	CompareVerdicts(&outcome, merged, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass},
		{ScenarioID: "S02", Verdict: runner.VerdictPass},
	})

	if !outcome.Reproduced || len(outcome.Rows) != 2 {
		t.Fatalf("a merged report must reproduce as a whole: %+v", outcome)
	}
}
