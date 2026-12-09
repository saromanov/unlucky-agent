package reproduce

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"

	"github.com/saromanov/unlucky-agent/internal/report"
	"github.com/saromanov/unlucky-agent/internal/runner"
	"github.com/saromanov/unlucky-agent/internal/scenario"
)

const (
	StatusMatch    = "MATCH"
	StatusDiverged = "DIVERGED"

	CauseEnvironment = "environment"
	CauseMatrix      = "matrix"
)

var comparedKeys = []string{"tool_version", "sandbox", "sandbox_image", "baseline", "restore_cmd"}

var infoKeys = []string{"go_version", "platform"}

var envKeys = []string{"env_kernel", "env_page_size", "env_fs", "env_tar", "env_sed"}

type Plan struct {
	ReportPath   string
	ScenarioDir  string
	ToolVersion  string
	SandboxImage string
}

type Row struct {
	ScenarioID string `json:"scenario_id"`
	Expected   string `json:"expected"`
	Actual     string `json:"actual"`
	Status     string `json:"status"`
}

type Outcome struct {
	Outdated       bool     `json:"outdated"`
	OutdatedReason string   `json:"outdated_reason,omitempty"`
	Cause          string   `json:"cause,omitempty"`
	Notes          []string `json:"notes,omitempty"`
	Divergences    []string `json:"divergences,omitempty"`
	Rows           []Row    `json:"rows,omitempty"`
	Reproduced     bool     `json:"reproduced"`
}

func Run(p Plan) (*report.Report, Outcome, []string, error) {
	var outcome Outcome

	rep, err := Load(p.ReportPath)
	if err != nil {
		return nil, outcome, nil, err
	}

	fp := rep.Run.Fingerprint

	local, err := scenario.LoadDir(p.ScenarioDir)
	if err != nil {
		return nil, outcome, nil, err
	}

	localImage := p.SandboxImage
	if localImage == "" {
		localImage = fp["sandbox_image"]
	}

	sandboxName := fp["sandbox"]
	if sandboxName == "" {
		sandboxName = "local"
	}

	localFP := report.BuildFingerprint(p.ToolVersion, local, sandboxName, localImage, "", fp["baseline"], fp["restore_cmd"])

	outdated, incomparable := compareSpecVersion(fp["spec_version"], localFP["spec_version"], &outcome)
	if outdated || incomparable {
		return rep, outcome, nil, nil
	}

	matrixDiverged := false

	for _, key := range comparedKeys {
		if fp[key] != localFP[key] {
			outcome.Divergences = append(outcome.Divergences, fmt.Sprintf("%s: report=%s local=%s", key, fp[key], localFP[key]))
			matrixDiverged = true
		}
	}

	for _, key := range infoKeys {
		if fp[key] != localFP[key] {
			outcome.Notes = append(outcome.Notes, fmt.Sprintf("info: %s report=%s local=%s", key, fp[key], localFP[key]))
		}
	}

	envDiverged := envDivergences(fp, localFP, &outcome)

	scenarioOut := scenarioDivergences(rep, local, &outcome)
	if len(scenarioOut) > 0 {
		matrixDiverged = true
	}

	outcome.Divergences = append(outcome.Divergences, scenarioOut...)

	if matrixDiverged {
		outcome.Cause = CauseMatrix
	} else if envDiverged {
		outcome.Cause = CauseEnvironment
	}

	return rep, outcome, rerunIDs(rep, local), nil
}

func envDivergences(reportFP, localFP map[string]string, outcome *Outcome) bool {
	var diverged bool

	for _, key := range envKeys {
		if reportFP[key] == "" {
			outcome.Notes = append(outcome.Notes, fmt.Sprintf("info: %s unknown in report", key))

			continue
		}

		if reportFP[key] != localFP[key] {
			outcome.Divergences = append(outcome.Divergences, fmt.Sprintf("env: %s: report=%s local=%s", key, reportFP[key], localFP[key]))
			diverged = true
		}
	}

	return diverged
}

func compareSpecVersion(fromReport, local string, outcome *Outcome) (bool, bool) {
	if fromReport == local {
		return false, false
	}

	reportVersion, reportErr := strconv.Atoi(fromReport)
	localVersion, localErr := strconv.Atoi(local)

	if reportErr == nil && localErr == nil && reportVersion < localVersion {
		outcome.Outdated = true
		outcome.OutdatedReason = fmt.Sprintf(
			"report spec_version %d is older than local %d; reports are never mixed", reportVersion, localVersion)

		return true, false
	}

	if reportErr != nil || localErr != nil || reportVersion != localVersion {
		outcome.Divergences = append(outcome.Divergences,
			fmt.Sprintf("spec_version: report=%s local=%s", fromReport, local))
		outcome.Cause = CauseMatrix

		return false, true
	}

	return false, false
}

func scenarioDivergences(rep *report.Report, local []*scenario.Scenario, outcome *Outcome) []string {
	var out []string

	out = append(out, fixtureDivergences(rep.Run.Fingerprint, local)...)

	known := make(map[string]bool, len(local))
	for _, s := range local {
		known[s.ID] = true
	}

	seen := make(map[string]bool, len(rep.Results))

	for _, res := range rep.Results {
		if seen[res.ScenarioID] {
			out = append(out, res.ScenarioID+": duplicate scenario id in report")

			continue
		}

		seen[res.ScenarioID] = true

		if !known[res.ScenarioID] {
			out = append(out, res.ScenarioID+": scenario not found in -dir")
			outcome.Rows = append(outcome.Rows, Row{
				ScenarioID: res.ScenarioID,
				Expected:   res.Verdict,
				Actual:     "missing",
				Status:     StatusDiverged,
			})
		}
	}

	return out
}

func fixtureDivergences(fp map[string]string, local []*scenario.Scenario) []string {
	var out []string

	for _, s := range local {
		id := s.ID

		if _, ok := fp["fixture_hash:"+id]; !ok {
			continue
		}

		keys := map[string]string{
			"fixture_hash:" + id: report.FixtureHash(s),
			"seed:" + id:         strconv.FormatInt(s.Seed, 10),
		}

		for _, key := range []string{"fixture_hash:" + id, "seed:" + id} {
			if fp[key] != keys[key] {
				out = append(out, fmt.Sprintf("%s: report=%s local=%s", key, fp[key], keys[key]))
			}
		}
	}

	return out
}

func rerunIDs(rep *report.Report, local []*scenario.Scenario) []string {
	known := make(map[string]bool, len(local))
	for _, s := range local {
		known[s.ID] = true
	}

	var ids []string

	for _, res := range rep.Results {
		if known[res.ScenarioID] {
			ids = append(ids, res.ScenarioID)
		}
	}

	return ids
}

func CompareVerdicts(outcome *Outcome, rep *report.Report, results []runner.Result) {
	actual := make(map[string]string, len(results))
	for _, res := range results {
		actual[res.ScenarioID] = res.Verdict
	}

	rows := make([]Row, 0, len(rep.Results))

	for _, res := range rep.Results {
		got, ok := actual[res.ScenarioID]
		if !ok {
			got = "missing"
		}

		status := StatusDiverged
		if ok && got == res.Verdict {
			status = StatusMatch
		}

		rows = append(rows, Row{
			ScenarioID: res.ScenarioID,
			Expected:   res.Verdict,
			Actual:     got,
			Status:     status,
		})
	}

	outcome.Rows = rows
	outcome.Reproduced = len(outcome.Divergences) == 0 && allMatch(rows)

	if !outcome.Reproduced && outcome.Cause == "" {
		outcome.Cause = CauseMatrix
	}
}

func allMatch(rows []Row) bool {
	for _, row := range rows {
		if row.Status != StatusMatch {
			return false
		}
	}

	return true
}

func Load(path string) (*report.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var rep report.Report

	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if rep.Schema != report.Schema {
		return nil, fmt.Errorf("unsupported report schema %d", rep.Schema)
	}

	return &rep, nil
}
