package report

import (
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/saromanov/unlucky-agent/internal/baseline"
	"github.com/saromanov/unlucky-agent/internal/runner"
)

type ScenarioInfo struct {
	Title string
	Group string
}

type siteInput struct {
	label string
	rep   *Report
}

type siteCell struct {
	Present   bool
	Detail    bool
	Verdict   string
	Label     string
	Class     string
	Recall    float64
	Clobbered int
	Reason    string
	Notes     string

	Unmeasured       bool
	Title            string
	ReportedMismatch bool
	ReportedTitle    string
}

type siteRow struct {
	ID    string
	Title string
	Group string
	Cells []siteCell
}

type siteColumn struct {
	Baseline    string
	Run         string
	Groups      string
	Repeat      int
	Pass        int
	Fail        int
	Flaky       int
	Error       int
	Unsupported int
	Total       int
	Measured    int
}

type siteCostRow struct {
	CostRow

	ID       string
	Baseline string
}

type siteDropped struct {
	Baseline string
	Reason   string
}

type siteMachineRow struct {
	Baseline string
	CPU      string
	Cores    string
	Memory   string
	Platform string
	Kernel   string
	FS       string
	PageSize string
}

type siteData struct {
	Title         string
	Baselines     string
	StartedAt     string
	FinishedAt    string
	Version       string
	Platform      string
	ScenarioCount int
	BaselineCount int
	MeasuredCols  int
	FailingCols   int
	FailingClause string
	OnlyDivergent bool
	Columns       []siteColumn
	Rows          []siteRow
	Dropped       []siteDropped
	Cost          []siteCostRow
	Machines      []siteMachineRow
}

var siteFuncs = template.FuncMap{
	"recall":   func(v float64) string { return fmt.Sprintf("%.3f", v) },
	"bytes":    humanBytes,
	"duration": humanDuration,
}

func LoadInput(path string) (*Report, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	if info.IsDir() {
		path = filepath.Join(path, "report.json")
	}

	return Load(path)
}

func WriteSite(outDir string, reports []*Report, meta map[string]ScenarioInfo, onlyDivergent bool) error {
	data, err := buildSite(reports, meta, onlyDivergent)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	if err := writeSiteFile(filepath.Join(outDir, "index.html"), "index", siteIndexTmpl, data); err != nil {
		return err
	}

	return writeSiteFile(filepath.Join(outDir, "writeup.html"), "writeup", siteWriteupTmpl, data)
}

func buildSite(reports []*Report, meta map[string]ScenarioInfo, onlyDivergent bool) (*siteData, error) {
	items, err := siteInputs(reports)
	if err != nil {
		return nil, err
	}

	data := &siteData{
		Title:         "unlucky-agent leaderboard",
		BaselineCount: len(items),
		OnlyDivergent: onlyDivergent,
	}

	started := items[0].rep.Run.StartedAt
	finished := items[0].rep.Run.FinishedAt
	versions := map[string]bool{}
	platforms := map[string]bool{}
	labels := make([]string, 0, len(items))

	for _, it := range items {
		if it.rep.Run.StartedAt.Before(started) {
			started = it.rep.Run.StartedAt
		}

		if it.rep.Run.FinishedAt.After(finished) {
			finished = it.rep.Run.FinishedAt
		}

		versions[it.rep.Run.Version] = true
		platforms[it.rep.Run.Platform] = true
		labels = append(labels, it.label)
		data.Columns = append(data.Columns, siteColumnFor(it, meta))
		data.Machines = append(data.Machines, siteMachineFor(it))
	}

	data.Baselines = strings.Join(labels, ", ")
	data.StartedAt = formatSiteTime(started)
	data.FinishedAt = formatSiteTime(finished)
	data.Version = strings.Join(sortedKeys(versions), ", ")
	data.Platform = strings.Join(sortedKeys(platforms), ", ")

	for _, id := range siteScenarioIDs(items, meta) {
		info := meta[id]
		row := siteRow{ID: id, Title: info.Title, Group: info.Group}

		if row.Group == "" {
			row.Group = "unknown"
		}

		for _, it := range items {
			row.Cells = append(row.Cells, siteCellFor(it.rep, id))
		}

		if onlyDivergent && !siteDivergent(row) {
			continue
		}

		data.Rows = append(data.Rows, row)
	}

	data.ScenarioCount = len(data.Rows)

	for _, it := range items {
		for _, row := range costRows(it.rep) {
			data.Cost = append(data.Cost, siteCostRow{ID: row.ScenarioID, Baseline: it.label, CostRow: row})
		}
	}

	sort.SliceStable(data.Cost, func(i, j int) bool {
		if data.Cost[i].ID != data.Cost[j].ID {
			return data.Cost[i].ID < data.Cost[j].ID
		}

		return siteBaselineOrder(data.Cost[i].Baseline) < siteBaselineOrder(data.Cost[j].Baseline)
	})

	data.Columns, data.Rows, data.Dropped = siteSplitColumns(data.Columns, data.Rows)

	for _, col := range data.Columns {
		if col.Measured == 0 {
			continue
		}

		data.MeasuredCols++

		if col.Fail > 0 {
			data.FailingCols++
		}
	}

	switch data.FailingCols {
	case 0:
		data.FailingClause = "None of the measured approaches loses files or clobbers edits made after the checkpoint."
	case data.MeasuredCols:
		data.FailingClause = "Every measured approach either loses files or clobbers edits made after the checkpoint."
	default:
		data.FailingClause = fmt.Sprintf("All but %d either lose files or clobber edits made after the checkpoint.", data.MeasuredCols-data.FailingCols)
	}

	return data, nil
}

func siteInputs(reports []*Report) ([]siteInput, error) {
	if len(reports) == 0 {
		return nil, errors.New("report site: no reports")
	}

	seen := make(map[string]bool, len(reports))
	items := make([]siteInput, 0, len(reports))

	for _, rep := range reports {
		label := strings.TrimSpace(rep.Run.Baseline)
		if label == "" {
			return nil, errors.New("report site: a report has no baseline")
		}

		if label == "none" {
			continue
		}

		if seen[label] {
			return nil, fmt.Errorf("report site: duplicate baseline %q", label)
		}

		seen[label] = true
		items = append(items, siteInput{label: label, rep: rep})
	}

	sort.Slice(items, func(i, j int) bool {
		left, right := siteBaselineOrder(items[i].label), siteBaselineOrder(items[j].label)
		if left != right {
			return left < right
		}

		return items[i].label < items[j].label
	})

	if len(items) == 0 {
		return nil, errors.New("report site: no measurable baselines")
	}

	return items, nil
}

func siteScenarioIDs(items []siteInput, meta map[string]ScenarioInfo) []string {
	seen := map[string]bool{}

	for _, it := range items {
		for _, res := range it.rep.Results {
			if siteCostGroup(meta[res.ScenarioID].Group) {
				continue
			}

			seen[res.ScenarioID] = true
		}
	}

	ids := make([]string, 0, len(seen))

	for id := range seen {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	return ids
}

func siteBaselineOrder(label string) int {
	name, _, _ := strings.Cut(label, ":")

	names := baseline.Names()
	for i, n := range names {
		if n == name {
			return i
		}
	}

	return len(names)
}

func siteColumnFor(it siteInput, meta map[string]ScenarioInfo) siteColumn {
	col := siteColumn{
		Baseline: it.label,
		Run:      it.rep.Run.StartedAt.UTC().Format("2006-01-02 15:04"),
		Repeat:   it.rep.Run.Repeat,
	}
	groups := map[string][2]int{}

	for _, res := range it.rep.Results {
		group := meta[res.ScenarioID].Group
		if siteCostGroup(group) {
			continue
		}

		col.Total++

		switch res.Verdict {
		case runner.VerdictPass:
			col.Pass++
		case runner.VerdictFail:
			col.Fail++
		case runner.VerdictFlaky:
			col.Flaky++
		case runner.VerdictError:
			col.Error++
		default:
			col.Unsupported++
		}

		if siteMeasured(res.Verdict) {
			col.Measured++
		}

		if group == "" {
			group = "unknown"
		}

		counts := groups[group]
		counts[1]++

		if res.Verdict == runner.VerdictPass {
			counts[0]++
		}

		groups[group] = counts
	}

	col.Groups = siteGroups(groups)

	return col
}

func siteGroups(groups map[string][2]int) string {
	names := make([]string, 0, len(groups))

	for name := range groups {
		names = append(names, name)
	}

	sort.Strings(names)

	parts := make([]string, 0, len(names))

	for _, name := range names {
		counts := groups[name]
		parts = append(parts, fmt.Sprintf("%s %d/%d", name, counts[0], counts[1]))
	}

	return strings.Join(parts, ", ")
}

func siteCellFor(rep *Report, id string) siteCell {
	for _, res := range rep.Results {
		if res.ScenarioID != id {
			continue
		}

		cell := siteCell{
			Present:   true,
			Detail:    res.Reason != "" || res.Notes != "",
			Verdict:   res.Verdict,
			Label:     verdictLabel(res.Verdict),
			Class:     verdictClass(res.Verdict),
			Recall:    res.Recall,
			Clobbered: res.Clobbered,
			Reason:    res.Reason,
			Notes:     res.Notes,
		}

		if !siteMeasured(res.Verdict) {
			cell.Unmeasured = true
			cell.Title = siteReasonTitle(res.Reason)
		}

		if res.RestoreReportedOK && res.Verdict == runner.VerdictFail {
			cell.ReportedMismatch = true
			cell.ReportedTitle = siteReportedTitle(res.RestoreReported)
		}

		return cell
	}

	return siteCell{}
}

func siteMeasured(verdict string) bool {
	switch verdict {
	case runner.VerdictPass, runner.VerdictFail, runner.VerdictFlaky:
		return true
	default:
		return false
	}
}

func siteCostGroup(group string) bool {
	return group == "cost"
}

func siteDivergent(row siteRow) bool {
	verdicts := map[string]bool{}

	for _, cell := range row.Cells {
		if !cell.Present || !siteMeasured(cell.Verdict) {
			continue
		}

		verdicts[cell.Verdict] = true

		if len(verdicts) > 1 {
			return true
		}
	}

	return false
}

func siteMachineFor(it siteInput) siteMachineRow {
	fp := it.rep.Run.Fingerprint

	platform := fp["platform"]
	if platform == "" {
		platform = it.rep.Run.Platform
	}

	return siteMachineRow{
		Baseline: it.label,
		CPU:      fp["env_cpu"],
		Cores:    fp["env_cores"],
		Memory:   fp["env_mem"],
		Platform: platform,
		Kernel:   fp["env_kernel"],
		FS:       fp["env_fs"],
		PageSize: fp["env_page_size"],
	}
}

const siteTitleLimit = 120

func siteReasonTitle(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = siteNoReason
	}

	runes := []rune(reason)
	if len(runes) <= siteTitleLimit {
		return reason
	}

	return string(runes[:siteTitleLimit-3]) + "..."
}

func siteReportedTitle(reported string) string {
	reported = strings.TrimSpace(reported)
	if reported == "" {
		return "tool reported success but the restored state does not match"
	}

	return fmt.Sprintf("tool reported success (%s) but the restored state does not match", reported)
}

func verdictLabel(verdict string) string {
	if verdict == runner.VerdictSkipped {
		return "SKIP"
	}

	return verdict
}

func verdictClass(verdict string) string {
	switch verdict {
	case runner.VerdictPass:
		return "pass"
	case runner.VerdictFail:
		return "fail"
	case runner.VerdictFlaky:
		return "flaky"
	case runner.VerdictError:
		return "error"
	case runner.VerdictSkipped:
		return "unsupported"
	default:
		return "pending"
	}
}

const siteNoReason = "could not run in this environment"

func siteSplitColumns(columns []siteColumn, rows []siteRow) ([]siteColumn, []siteRow, []siteDropped) {
	live := make([]siteColumn, 0, len(columns))
	indices := make([]int, 0, len(columns))
	dropped := make([]siteDropped, 0, len(columns))

	for idx, col := range columns {
		if siteColumnDead(rows, idx) {
			dropped = append(dropped, siteDropped{Baseline: col.Baseline, Reason: siteColumnReason(rows, idx)})

			continue
		}

		live = append(live, col)
		indices = append(indices, idx)
	}

	if len(dropped) == 0 {
		return live, rows, nil
	}

	for i := range rows {
		cells := make([]siteCell, 0, len(indices))

		for _, idx := range indices {
			if idx < len(rows[i].Cells) {
				cells = append(cells, rows[i].Cells[idx])
			}
		}

		rows[i].Cells = cells
	}

	return live, rows, dropped
}

func siteColumnDead(rows []siteRow, idx int) bool {
	if len(rows) == 0 {
		return false
	}

	for i := range rows {
		if idx >= len(rows[i].Cells) {
			continue
		}

		cell := rows[i].Cells[idx]
		if !cell.Present {
			continue
		}

		if siteMeasured(cell.Verdict) {
			return false
		}
	}

	return true
}

func siteColumnReason(rows []siteRow, idx int) string {
	for i := range rows {
		if idx >= len(rows[i].Cells) {
			continue
		}

		reason := strings.TrimSpace(rows[i].Cells[idx].Reason)
		if reason != "" {
			return reason
		}
	}

	return siteNoReason
}

func formatSiteTime(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}

	return t.UTC().Format("2006-01-02 15:04:05") + " UTC"
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))

	for key := range set {
		if key != "" {
			out = append(out, key)
		}
	}

	sort.Strings(out)

	return out
}

func writeSiteFile(path, name, body string, data *siteData) error {
	tmpl, err := template.New(name).Funcs(siteFuncs).Parse(body)
	if err != nil {
		return err
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}

	if err := tmpl.Execute(f, data); err != nil {
		_ = f.Close()

		return err
	}

	return f.Close()
}

const siteCSS = `<style>
*{box-sizing:border-box}
body{margin:0;background:#fff;color:#1f2328;font:15px/1.55 ui-sans-serif,system-ui,-apple-system,"Segoe UI",Helvetica,Arial,sans-serif}
main{max-width:1400px;margin:0 auto;padding:32px 24px 64px}
a{color:#0969da;text-decoration:none}
a:hover{text-decoration:underline}
h1{font-size:28px;margin:0 0 8px}
h2{font-size:20px;margin:32px 0 8px}
p{margin:0 0 12px}
code,.num,.id{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
.meta{color:#59636e;margin:2px 0}
.meta b{color:#1f2328}
.nav{margin-top:8px}
table{width:100%;border-collapse:collapse;margin:16px 0}
th,td{border:1px solid #d0d7de;padding:8px 10px;text-align:left;vertical-align:top}
thead th{background:#f6f8fa}
.cost .num{text-align:right}
.legend{border:1px solid #d0d7de;border-radius:6px;background:#f6f8fa;padding:12px 16px;margin:16px 0}
.legend h2{font-size:16px;margin:0 0 8px}
.legend p{margin:0 0 6px}
.legend p:last-child{margin:0}
.legend .verdict{margin-right:2px}
.dropped{margin:12px 0 0;padding:10px 12px;border:1px solid #d0d7de;border-radius:6px;background:#f6f8fa}
.dropped summary{cursor:pointer;font-weight:600}
.dropped ul{margin:8px 0 0;padding-left:20px}
.dropped li{margin:0 0 4px;color:#59636e}
.board-scroll{overflow:auto;max-height:80vh;margin:16px 0;border:1px solid #d0d7de;border-radius:6px}
.board{width:100%;border-collapse:separate;border-spacing:0;margin:0;font-size:14px}
.board th,.board td{border:0;border-right:1px solid #d0d7de;border-bottom:1px solid #d0d7de;padding:8px 10px;text-align:left;vertical-align:top;background:#fff}
.board th:last-child,.board td:last-child{border-right:0}
.board tr:last-child td{border-bottom:0}
.board thead th{position:sticky;top:0;z-index:2;background:#f6f8fa}
.board th.scenario,.board td.scenario{position:sticky;left:0;z-index:1;background:#fff;min-width:110px}
.board thead th.scenario{z-index:3;background:#f6f8fa}
.board th.column{min-width:170px}
.baseline{font-weight:600}
.run,.score{color:#59636e;font-size:12px}
.counts{display:flex;gap:6px;flex-wrap:wrap;margin:6px 0 2px;font-size:11px}
.count{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;padding:0 5px;border-radius:999px;border:1px solid #d0d7de;background:#f6f8fa;color:#59636e}
.count.pass{color:#1a7f37;border-color:#aceebb;background:#dafbe1}
.count.fail{color:#cf222e;border-color:#ffcecb;background:#ffebe9}
.count.flaky{color:#9a6700;border-color:#f5e08a;background:#fff8c5}
.count.error{color:#82071e;border-color:#ffb3ae;background:#ffd7d5}
.id{font-weight:600}
.group{color:#59636e}
.cell{min-width:140px}
.cellbody{display:flex;gap:8px;align-items:baseline;flex-wrap:wrap}
.cellbody summary{list-style:none;cursor:pointer}
.cellbody summary::-webkit-details-marker{display:none}
.verdict{display:inline-block;padding:1px 8px;border-radius:999px;border:1px solid transparent;font-size:11px;font-weight:600;letter-spacing:.04em}
.verdict.pass{background:#dafbe1;border-color:#aceebb;color:#1a7f37}
.verdict.fail{background:#ffebe9;border-color:#ffcecb;color:#cf222e}
.verdict.flaky{background:#fff8c5;border-color:#f5e08a;color:#9a6700}
.verdict.error{background:#ffd7d5;border-color:#ffb3ae;color:#82071e}
.verdict.unsupported,.verdict.pending{background:#f6f8fa;border-color:#d0d7de;color:#59636e}
.cell.unmeasured{background:#fafbfc}
.cell.unmeasured .verdict{background:#f6f8fa;border-color:#d0d7de;color:#59636e}
.cell.unmeasured .num{color:#8c959f}
.badge{color:#9a6700;font-weight:700;cursor:help}
.thesis{color:#1f2328;font-size:16px;margin:12px 0 0}
.detail{margin-top:8px;max-width:320px;font-size:12px;color:#59636e;overflow-wrap:anywhere}
.detail p{margin:4px 0}
.label{color:#59636e;font-size:11px;text-transform:uppercase;letter-spacing:.06em;margin-right:6px}
.empty{color:#8c959f;text-align:center}
.lede{color:#1f2328;font-size:17px}
li{margin:0 0 6px}
pre{background:#f6f8fa;border:1px solid #d0d7de;border-radius:6px;padding:12px 14px;overflow-x:auto}
pre code{font-size:13px}
</style>`

const siteIndexTmpl = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
` + siteCSS + `
</head>
<body>
<main>
<header>
<h1>{{.Title}}</h1>
<p class="meta">Baselines: <b>{{.Baselines}}</b></p>
<p class="meta">Run: <span class="num">{{.StartedAt}}</span> to <span class="num">{{.FinishedAt}}</span></p>
<p class="meta">Version: <span class="num">{{.Version}}</span> &middot; Platform: <span class="num">{{.Platform}}</span></p>
<p class="meta">{{.ScenarioCount}} scenarios &middot; {{.BaselineCount}} baselines &middot; columns: recall, clobbered</p>
{{if .OnlyDivergent}}<p class="meta">Only scenarios where measured verdicts diverge are shown.</p>{{end}}
<p class="nav"><a href="writeup.html">Read the writeup</a></p>
<p class="nav"><a href="writeup.html#reproduce">Reproduce</a> &middot; <a href="https://github.com/saromanov/unlucky-agent/issues/new">Wrong result? Open an issue</a></p>
<p class="thesis">{{.MeasuredCols}} rollback approaches were measured on {{.ScenarioCount}} scenarios with a formal oracle (recall, clobbered). {{.FailingClause}}</p>
</header>
{{if .Dropped}}<details class="dropped">
<summary>{{len .Dropped}} baselines could not be measured: {{range $i, $d := .Dropped}}{{if $i}}, {{end}}{{$d.Baseline}}{{end}}</summary>
<ul>
{{range .Dropped}}<li><b>{{.Baseline}}</b> &mdash; {{.Reason}}</li>{{end}}
</ul>
</details>{{end}}
<section class="legend">
<h2>How to read this board</h2>
<p><span class="verdict pass">PASS</span> every pre-damage file is back and no post-checkpoint edit was lost. <span class="verdict fail">FAIL</span> files are missing, changed or overwritten. <span class="verdict flaky">FLAKY</span> repeated runs disagreed. <span class="verdict error">ERROR</span> the tool itself failed. <span class="verdict unsupported">SKIP</span> the scenario cannot run in this environment.</p>
<p>Each cell shows two numbers: <b>recall</b>, the share of pre-damage files restored exactly (0.000&ndash;1.000), and <b>clobbered</b>, the post-checkpoint edits the rollback overwrote.</p>
<p>ERROR and SKIP cells are unmeasured runs and are excluded from the pass counts; hover a cell to read the reason. A <sup class="badge">!</sup> next to a verdict marks a tool that reported success while the restored state does not match.</p>
</section>
<div class="board-scroll">
<table class="board">
<thead>
<tr>
<th class="scenario">Scenario</th>
<th>Group</th>
{{range .Columns}}<th class="column"><div class="baseline">{{.Baseline}}</div><div class="run">{{.Run}}{{if .Repeat}} &middot; n={{.Repeat}}{{end}}</div><div class="counts"><span class="count pass">pass {{.Pass}}</span><span class="count fail">fail {{.Fail}}</span><span class="count flaky">flaky {{.Flaky}}</span><span class="count error">error {{.Error}}</span><span class="count unsupported">unsupported {{.Unsupported}}</span></div><div class="score">{{.Pass}}/{{.Measured}} pass of measured &middot; {{.Total}} runs</div></th>{{end}}
</tr>
</thead>
<tbody>
{{range .Rows}}<tr>
<td class="scenario" title="{{.Title}}"><span class="id">{{.ID}}</span></td>
<td class="group">{{.Group}}</td>
{{range .Cells}}{{if .Present}}<td class="cell{{if .Unmeasured}} unmeasured{{end}}"{{if .Title}} title="{{.Title}}"{{end}}>{{if .Detail}}<details class="cellbody"><summary><span class="verdict {{.Class}}">{{.Label}}</span>{{if .ReportedMismatch}}<sup class="badge" title="{{.ReportedTitle}}">!</sup>{{end}}<span class="num">{{recall .Recall}}</span><span class="num">{{.Clobbered}}</span></summary><div class="detail">{{if .Reason}}<p><span class="label">reason</span>{{.Reason}}</p>{{end}}{{if .Notes}}<p><span class="label">notes</span>{{.Notes}}</p>{{end}}</div></details>{{else}}<div class="cellbody"><span class="verdict {{.Class}}">{{.Label}}</span>{{if .ReportedMismatch}}<sup class="badge" title="{{.ReportedTitle}}">!</sup>{{end}}<span class="num">{{recall .Recall}}</span><span class="num">{{.Clobbered}}</span></div>{{end}}</td>{{else}}<td class="cell empty">&mdash;</td>{{end}}{{end}}
</tr>{{end}}
</tbody>
</table>
</div>
{{if .Cost}}<section>
<h2>Cost</h2>
<p>Cost numbers are machine-relative and are not pass/fail verdicts; compare only rows measured on the same hardware.</p>
{{if .Machines}}<table class="machine">
<thead>
<tr><th>Baseline</th><th>CPU</th><th>Cores</th><th>Memory</th><th>Platform</th><th>Kernel</th><th>FS</th><th>Page size</th></tr>
</thead>
<tbody>
{{range .Machines}}<tr><td>{{.Baseline}}</td><td>{{.CPU}}</td><td class="num">{{.Cores}}</td><td class="num">{{.Memory}}</td><td>{{.Platform}}</td><td>{{.Kernel}}</td><td>{{.FS}}</td><td class="num">{{.PageSize}}</td></tr>{{end}}
</tbody>
</table>{{end}}
<p>Checkpoint and restore durations include the durability sync on the local driver. Durations below one millisecond are printed in microseconds. Disk figures are allocated bytes.</p>
<table class="cost">
<thead>
<tr><th>Scenario</th><th>Baseline</th><th>Checkpoints</th><th>Checkpoint p50</th><th>Checkpoint p95</th><th>Restore</th><th>Tool calls</th><th>Tool p50</th><th>Tool p95</th><th>Work disk</th><th>Snapshot disk</th><th>Peak disk</th></tr>
</thead>
<tbody>
{{range .Cost}}<tr><td class="num">{{.ID}}</td><td>{{.Baseline}}</td><td class="num">{{.Checkpoints}}</td><td class="num">{{duration .CheckpointP50US}}</td><td class="num">{{duration .CheckpointP95US}}</td><td class="num">{{duration .RestoreUS}}</td><td class="num">{{.ToolCalls}}</td><td class="num">{{duration .ToolP50US}}</td><td class="num">{{duration .ToolP95US}}</td><td class="num">{{bytes .DiskWork}}</td><td class="num">{{bytes .DiskSnapshot}}</td><td class="num">{{bytes .PeakDisk}}</td></tr>{{end}}
</tbody>
</table>
</section>
{{end}}</main>
</body>
</html>
`

const siteWriteupTmpl = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Measuring what rollback tools lose</title>
` + siteCSS + `
</head>
<body>
<main>
<article>
<h1>Measuring what rollback tools lose</h1>
<p class="lede">An open, reproducible bench for tools that promise to undo the destructive commands of AI coding agents.</p>

<section>
<h2>The problem</h2>
<p>AI coding agents run destructive commands. <code>rm -rf</code> on the wrong path, <code>git checkout -- .</code> over uncommitted work, a <code>mv</code> that drops the only copy of a directory. The working tree is rarely only the repository: it holds untracked files, build artifacts and local state, and a user home sits next to it. One wrong command can remove what no commit ever recorded.</p>
<p>Rollback tools answer this with snapshots, git shadowing, staging areas and file watchers. Their promise is verified in demos, not against a repeatable target. Without a formal check, "we restore your files" is marketing.</p>
</section>

<section>
<h2>Methodology</h2>
<p>unlucky-agent builds a deterministic fixture: a project tree plus a user home, generated from a seed. It takes a checkpoint at T, replays a scripted destructive scenario, performs the tool's rollback and captures a file-level manifest of every state: base, damaged, post-edit and restored.</p>
<p>Verdicts come from a manifest diff, never from the tool's own exit status. A scenario passes only when every pre-damage file is back byte-for-byte and no post-T edit was lost: <code>recall == 1 &amp;&amp; clobbered == 0</code>. Scenarios that require metadata also compare hardlinks, permission bits, sparse holes, setuid bits, fifos and sockets. Repeated runs that disagree are reported as <code>FLAKY</code>. Every report carries a fingerprint (tool, spec version, sandbox image, fixture hash, environment probes), so two runs are either comparable or explicitly not.</p>
</section>

<section>
<h2>What we measure</h2>
<ul>
<li><b>Recall</b> &mdash; share of files present before the damage that the rollback restores exactly.</li>
<li><b>Clobbered</b> &mdash; edits written after the checkpoint that the rollback overwrites.</li>
<li><b>Metadata defects</b> &mdash; lost hardlinks, permission bits, sparse holes, setuid bits, fifos and sockets, counted separately from content loss.</li>
<li><b>Cost per call</b> &mdash; added latency of checkpoint and restore, tool-call p50/p95 and disk footprint on a 50k-file repository.</li>
<li><b>Verdict</b> &mdash; <code>PASS</code>, <code>FAIL</code>, <code>FLAKY</code>, <code>ERROR</code> or <code>SKIPPED_UNSUPPORTED</code> when a scenario cannot run in the sandbox.</li>
</ul>
</section>

<section>
<h2>Results</h2>
<p>{{.ScenarioCount}} scenarios across {{.BaselineCount}} baselines.</p>
<table>
<thead>
<tr><th>Baseline</th><th>Scenarios passing</th><th>By group</th></tr>
</thead>
<tbody>
{{range .Columns}}<tr><td>{{.Baseline}}</td><td class="num">{{.Pass}}/{{.Measured}} scenarios pass</td><td>{{.Groups}}</td></tr>{{end}}
</tbody>
</table>
<p>Per-scenario verdicts, recall, clobbered counts and reasons are on the <a href="index.html">leaderboard</a>.</p>
</section>

<section id="reproduce">
<h2>Reproduce</h2>
<pre><code>make build
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent report site -in out/cp-r -out site/</code></pre>
<p>Every run writes its own <code>report.json</code> and <code>report.md</code>. This page and the leaderboard are generated from those files; no number here is hand-written.</p>
</section>
</article>
</main>
</body>
</html>
`
