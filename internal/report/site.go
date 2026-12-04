package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
	"time"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

// siteVerdicts is the fixed verdict display order.
var siteVerdicts = []string{"PASS", "FAIL", "ERROR", "FLAKY", "SKIPPED_UNSUPPORTED"}

type siteCell struct {
	Verdict string
	Detail  string
	Reason  string
	Class   string
	Active  bool
}

type siteTool struct {
	Name   string
	Counts map[string]int
	Total  int
	Note   string
	Order  int
}

type siteRow struct {
	ScenarioID string
	Title      string
	Cells      []siteCell
}

type siteData struct {
	Generated string
	Tools     []siteTool
	Rows      []siteRow
	Verdicts  []string
	Labels    []string
	Footnotes []string
}

// LoadReports reads report JSON files and returns them in the given order.
func LoadReports(paths []string) ([]*Report, error) {
	reports := make([]*Report, 0, len(paths))

	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}

		var r Report
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}

		if r.Schema != Schema {
			return nil, fmt.Errorf("%s: report schema %d, want %d", path, r.Schema, Schema)
		}

		reports = append(reports, &r)
	}

	return reports, nil
}

// WriteSite renders a static leaderboard HTML from multiple run reports.
func WriteSite(dir string, reports []*Report) error {
	if len(reports) == 0 {
		return errors.New("site: no reports given")
	}

	tools := make([]siteTool, 0, len(reports))
	cells := make([]map[string]siteCell, 0, len(reports))
	scenarioIDs := make([]string, 0, len(reports[0].Results))
	scenarioTitles := map[string]string{}
	seen := map[string]bool{}
	footnotes := make([]string, 0, len(reports))

	used := map[string]bool{}

	for i, r := range reports {
		name := r.Run.Baseline
		if name == "" {
			name = fmt.Sprintf("tool%d", i)
		}

		if used[name] {
			name = fmt.Sprintf("%s #%d", name, i)
		}

		used[name] = true

		counts := map[string]int{}

		for _, v := range siteVerdicts {
			counts[v] = 0
		}

		byScenario := map[string]siteCell{}

		for _, res := range r.Results {
			verdict := res.Verdict
			counts[verdict]++
			byScenario[res.ScenarioID] = siteResultCell(res)

			if !seen[res.ScenarioID] {
				seen[res.ScenarioID] = true
				scenarioIDs = append(scenarioIDs, res.ScenarioID)
			}

			if res.Title != "" {
				scenarioTitles[res.ScenarioID] = res.Title
			}
		}

		tools = append(tools, siteTool{
			Name:   name,
			Counts: counts,
			Total:  len(r.Results),
			Note:   firstSentence(r.Run.Fingerprint["spec_version"]),
			Order:  i,
		})

		cells = append(cells, byScenario)

		footnotes = append(footnotes, siteFootnote(name, r))
	}

	sort.Strings(scenarioIDs)

	rows := make([]siteRow, 0, len(scenarioIDs))

	for _, id := range scenarioIDs {
		row := siteRow{ScenarioID: id, Title: scenarioTitles[id], Cells: make([]siteCell, len(tools))}

		for i := range tools {
			row.Cells[i] = cells[i][id]
		}

		rows = append(rows, row)
	}

	data := siteData{
		Generated: time.Now().UTC().Format("2006-01-02 15:04 UTC"),
		Tools:     tools,
		Rows:      rows,
		Verdicts:  siteVerdicts,
		Labels:    []string{"PASS", "FAIL", "ERROR", "FLAKY", "SKIP"},
		Footnotes: footnotes,
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("site: %w", err)
	}

	out := filepath.Join(dir, "index.html")

	f, err := os.Create(out)
	if err != nil {
		return fmt.Errorf("site: %w", err)
	}

	defer f.Close()

	if err := siteTemplate.Execute(f, data); err != nil {
		return fmt.Errorf("site: %w", err)
	}

	return nil
}

func siteResultCell(res runner.Result) siteCell {
	cell := siteCell{
		Verdict: res.Verdict,
		Class:   "v-" + strings.ToLower(strings.ReplaceAll(res.Verdict, "_", "-")),
		Active:  true,
	}

	switch res.Verdict {
	case "SKIPPED_UNSUPPORTED":
		cell.Detail = firstSentence(res.Reason)
	case "PASS":
		cell.Detail = fmt.Sprintf("recall %.3f · meta %.3f · clobbered %d", res.Recall, res.MetaScore, res.Clobbered)
	default:
		cell.Detail = firstSentence(res.Reason)
	}

	return cell
}

func siteFootnote(name string, r *Report) string {
	fp := r.Run.Fingerprint

	parts := []string{
		name,
		r.Run.Platform,
		"sandbox=" + fp["sandbox"],
		"image=" + fp["sandbox_image"],
		"spec=" + fp["spec_version"],
	}

	return strings.Join(nonEmpty(parts), " · ")
}

func nonEmpty(parts []string) []string {
	out := make([]string, 0, len(parts))

	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}

	return out
}

const siteHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>unlucky-agent leaderboard</title>
<style>
body { font-family: -apple-system, "Segoe UI", Roboto, sans-serif; margin: 2rem auto; max-width: 96rem; padding: 0 1rem; color: #1b1f24; }
h1 { font-size: 1.5rem; } h2 { font-size: 1.15rem; margin-top: 2rem; }
table { border-collapse: collapse; width: 100%; font-size: 0.85rem; }
th, td { border: 1px solid #d0d7de; padding: 0.35rem 0.5rem; text-align: left; vertical-align: top; }
th { background: #f6f8fa; }
td.v-pass { background: #d8f5d8; font-weight: 600; }
td.v-fail { background: #ffd8d8; font-weight: 600; }
td.v-error { background: #ffe3bd; font-weight: 600; }
td.v-flaky { background: #eee0ff; font-weight: 600; }
td.v-skipped-unsupported { background: #eceff1; color: #57606a; font-weight: 600; }
.cell .detail { display: block; font-weight: 400; font-size: 0.72rem; color: #424a53; }
footer { margin-top: 2rem; color: #57606a; font-size: 0.8rem; }
</style>
</head>
<body>
<h1>unlucky-agent leaderboard</h1>
<p>Verdicts of one rollback tool on one destructive scenario. Verdicts are comparable only
within the same tool class and the same fingerprint. The <code>perfect</code> baseline must
PASS every scenario, the <code>none</code> baseline must FAIL: otherwise the run is invalid.</p>
<h2>Summary</h2>
<table>
<tr><th></th>{{range .Tools}}<th>{{.Name}}</th>{{end}}</tr>
{{range $i, $v := .Verdicts}}<tr><th style="background:#fff">{{index $.Labels $i}}</th>
{{- range $t := $.Tools}}<td>{{index $t.Counts $v}}</td>{{end}}</tr>
{{end}}<tr><th style="background:#fff">Total</th>{{- range $t := $.Tools}}<td>{{$t.Total}}</td>{{end}}</tr>
</table>
<h2>Matrix</h2>
<table>
<tr><th>Scenario</th>{{range .Tools}}<th>{{.Name}}</th>{{end}}</tr>
{{range .Rows}}<tr><th style="background:#fff;font-weight:400"><strong>{{.ScenarioID}}</strong> {{.Title}}</th>
{{- range .Cells}}{{if .Active}}<td class="{{.Class}}{{if .Detail}} cell{{end}}">{{if eq .Verdict "SKIPPED_UNSUPPORTED"}}SKIP{{else}}{{.Verdict}}{{end}}{{if .Detail}}<span class="detail">{{.Detail}}</span>{{end}}</td>{{else}}<td></td>{{end}}{{end}}</tr>
{{end}}
</table>
<h2>Fingerprints</h2>
<ul>
{{range .Footnotes}}<li>{{.}}</li>
{{end}}
</ul>
<footer>Generated {{.Generated}} by <code>unlucky-agent report site</code>.</footer>
</body>
</html>
`

var siteTemplate = template.Must(template.New("site").Parse(siteHTML))
