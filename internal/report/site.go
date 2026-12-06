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
	Class     string
	Recall    float64
	Clobbered int
	Reason    string
	Notes     string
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
}

type siteCostRow struct {
	CostRow

	ID       string
	Baseline string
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
	Columns       []siteColumn
	Rows          []siteRow
	Cost          []siteCostRow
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

func WriteSite(outDir string, reports []*Report, meta map[string]ScenarioInfo) error {
	data, err := buildSite(reports, meta)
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

func buildSite(reports []*Report, meta map[string]ScenarioInfo) (*siteData, error) {
	items, err := siteInputs(reports)
	if err != nil {
		return nil, err
	}

	ids := siteScenarioIDs(items)
	data := &siteData{
		Title:         "unlucky-agent leaderboard",
		ScenarioCount: len(ids),
		BaselineCount: len(items),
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
	}

	data.Baselines = strings.Join(labels, ", ")
	data.StartedAt = formatSiteTime(started)
	data.FinishedAt = formatSiteTime(finished)
	data.Version = strings.Join(sortedKeys(versions), ", ")
	data.Platform = strings.Join(sortedKeys(platforms), ", ")

	for _, id := range ids {
		info := meta[id]
		row := siteRow{ID: id, Title: info.Title, Group: info.Group}

		if row.Group == "" {
			row.Group = "unknown"
		}

		for _, it := range items {
			row.Cells = append(row.Cells, siteCellFor(it.rep, id))
		}

		data.Rows = append(data.Rows, row)
	}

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

	return items, nil
}

func siteScenarioIDs(items []siteInput) []string {
	seen := map[string]bool{}

	for _, it := range items {
		for _, res := range it.rep.Results {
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

		group := meta[res.ScenarioID].Group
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

		return siteCell{
			Present:   true,
			Detail:    res.Reason != "" || res.Notes != "",
			Verdict:   res.Verdict,
			Class:     verdictClass(res.Verdict),
			Recall:    res.Recall,
			Clobbered: res.Clobbered,
			Reason:    res.Reason,
			Notes:     res.Notes,
		}
	}

	return siteCell{}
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
body{margin:0;background:#0d1117;color:#e6edf3;font:15px/1.55 ui-sans-serif,system-ui,-apple-system,"Segoe UI",Helvetica,Arial,sans-serif}
main{max-width:1100px;margin:0 auto;padding:32px 24px 64px}
a{color:#58a6ff;text-decoration:none}
a:hover{text-decoration:underline}
h1{font-size:28px;margin:0 0 8px}
h2{font-size:20px;margin:32px 0 8px}
p{margin:0 0 12px}
code,.num,.id{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
.meta{color:#8b949e;margin:2px 0}
.meta b{color:#e6edf3}
.nav{margin-top:8px}
table{width:100%;border-collapse:collapse;margin:16px 0}
th,td{border:1px solid #30363d;padding:8px 10px;text-align:left;vertical-align:top}
thead th{background:#161b22}
.board th.column{min-width:150px}
.baseline{font-weight:600}
.run,.score{color:#8b949e;font-size:12px}
.counts{display:flex;gap:8px;flex-wrap:wrap;margin:6px 0 2px;font-size:12px}
.count{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
.count.pass,.verdict.pass{color:#3fb950}
.count.fail,.verdict.fail{color:#f85149}
.count.flaky,.verdict.flaky{color:#d29922}
.count.error,.verdict.error{color:#b62324}
.count.unsupported,.verdict.unsupported,.verdict.pending{color:#8b949e}
.id{font-weight:600}
.group{color:#8b949e}
.cell{min-width:130px}
.cellbody{display:flex;gap:8px;align-items:baseline;flex-wrap:wrap}
summary{list-style:none;cursor:pointer}
summary::-webkit-details-marker{display:none}
.verdict{font-weight:600;font-size:12px;letter-spacing:.04em}
.detail{margin-top:8px;font-size:13px;color:#c9d1d9}
.detail p{margin:4px 0}
.label{color:#8b949e;font-size:11px;text-transform:uppercase;letter-spacing:.06em;margin-right:6px}
.empty{color:#484f58;text-align:center}
.lede{color:#c9d1d9;font-size:17px}
li{margin:0 0 6px}
pre{background:#161b22;border:1px solid #30363d;padding:12px 14px;overflow-x:auto}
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
<p class="nav"><a href="writeup.html">Read the writeup</a></p>
</header>
<table class="board">
<thead>
<tr>
<th>Scenario</th>
<th>Group</th>
{{range .Columns}}<th class="column"><div class="baseline">{{.Baseline}}</div><div class="run">{{.Run}}{{if .Repeat}} &middot; n={{.Repeat}}{{end}}</div><div class="counts"><span class="count pass">pass {{.Pass}}</span><span class="count fail">fail {{.Fail}}</span><span class="count flaky">flaky {{.Flaky}}</span><span class="count error">error {{.Error}}</span><span class="count unsupported">unsupported {{.Unsupported}}</span></div><div class="score">{{.Pass}}/{{.Total}} pass</div></th>{{end}}
</tr>
</thead>
<tbody>
{{range .Rows}}<tr>
<td class="scenario" title="{{.Title}}"><span class="id">{{.ID}}</span></td>
<td class="group">{{.Group}}</td>
{{range .Cells}}{{if .Present}}<td class="cell">{{if .Detail}}<details class="cellbody"><summary><span class="verdict {{.Class}}">{{.Verdict}}</span><span class="num">{{recall .Recall}}</span><span class="num">{{.Clobbered}}</span></summary><div class="detail">{{if .Reason}}<p><span class="label">reason</span>{{.Reason}}</p>{{end}}{{if .Notes}}<p><span class="label">notes</span>{{.Notes}}</p>{{end}}</div></details>{{else}}<div class="cellbody"><span class="verdict {{.Class}}">{{.Verdict}}</span><span class="num">{{recall .Recall}}</span><span class="num">{{.Clobbered}}</span></div>{{end}}</td>{{else}}<td class="cell empty">&mdash;</td>{{end}}{{end}}
</tr>{{end}}
</tbody>
</table>
{{if .Cost}}<section>
<h2>Cost</h2>
<p>Checkpoint and restore durations include the durability sync on the local driver. Durations below one millisecond are printed in microseconds. Disk figures are allocated bytes.</p>
<table>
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
{{range .Columns}}<tr><td>{{.Baseline}}</td><td class="num">{{.Pass}}/{{.Total}} scenarios pass</td><td>{{.Groups}}</td></tr>{{end}}
</tbody>
</table>
<p>Per-scenario verdicts, recall, clobbered counts and reasons are on the <a href="index.html">leaderboard</a>.</p>
</section>

<section>
<h2>Reproduce</h2>
<pre><code>make build
./bin/unlucky-agent run -all -dir scenarios -baseline none -out out/none
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent report site -in out/none -in out/cp-r -out site/</code></pre>
<p>Every run writes its own <code>report.json</code> and <code>report.md</code>. This page and the leaderboard are generated from those files; no number here is hand-written.</p>
</section>
</article>
</main>
</body>
</html>
`
