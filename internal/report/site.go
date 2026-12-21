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
	Note  string
	Title string
	Group string
}

type siteInput struct {
	label string
	rep   *Report
}

type siteCell struct {
	States       []runner.PathState
	Anchor       string
	Preservation string
	Present      bool
	Detail       bool
	Verdict      string
	Label        string
	Class        string
	Recall       float64
	Clobbered    int
	Reason       string
	Notes        string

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

type siteCase struct {
	ScenarioInfo

	ID      string
	Visible bool
}

type siteData struct {
	Catalog       []siteCase
	Weekly        bool
	IndexTrial    bool
	SnapshotTrial bool
	PairedTrial   bool
	TotalCases    int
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
	"sampleLines": sampleLines,
	"recall":      func(v float64) string { return fmt.Sprintf("%.3f", v) },
	"bytes":       humanBytes,
	"duration":    humanDuration,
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
		Title:         "Unlucky Agent — Weekly agent tests by Sergey Romanov",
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

	ids := siteScenarioIDs(items, meta)
	data.TotalCases = len(ids)
	visible := map[string]bool{}

	for _, id := range ids {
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

		visible[id] = true

		data.Rows = append(data.Rows, row)
	}

	data.ScenarioCount = len(data.Rows)
	_, data.Weekly = meta["S18"]
	_, data.IndexTrial = meta["S19"]
	_, data.SnapshotTrial = meta["S20"]
	_, data.PairedTrial = meta["S21"]

	for id, info := range meta {
		data.Catalog = append(data.Catalog, siteCase{ID: id, ScenarioInfo: info, Visible: visible[id]})
	}

	sort.Slice(data.Catalog, func(i, j int) bool { return data.Catalog[i].ID < data.Catalog[j].ID })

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
		data.FailingClause = "No measured strategy recorded a FAIL verdict."
	case data.MeasuredCols:
		data.FailingClause = "Every measured strategy failed at least one check."
	default:
		data.FailingClause = fmt.Sprintf("All but %d failed at least one check.", data.MeasuredCols-data.FailingCols)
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
			States: res.States, Anchor: "case-" + id + "-" + rep.Run.Baseline,
			Preservation: Preservation(res),
			Present:      true,
			Detail:       res.Diff != nil || res.Reason != "" || res.Notes != "",
			Verdict:      res.Verdict,
			Label:        verdictLabel(res.Verdict),
			Class:        verdictClass(res.Verdict),
			Recall:       res.Recall,
			Clobbered:    res.Clobbered,
			Reason:       res.Reason,
			Notes:        res.Notes,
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
.detail{overflow:auto;margin-top:8px;max-width:min(76vw,720px);font-size:12px;color:#59636e;overflow-wrap:anywhere}
.detail p{margin:4px 0}
.label{color:#59636e;font-size:11px;text-transform:uppercase;letter-spacing:.06em;margin-right:6px}
.empty{color:#8c959f;text-align:center}
.lede{color:#1f2328;font-size:17px}
li{margin:0 0 6px}
pre{background:#f6f8fa;border:1px solid #d0d7de;border-radius:6px;padding:12px 14px;overflow-x:auto}
pre code{font-size:13px}
:root{--ink:#17231f;--accent:#fe572c;--rule:#c9ccc2;--paper:#f8f8f1}
body{background:var(--paper);color:var(--ink);font:16px/1.55 Arial,Helvetica,sans-serif}
main{max-width:1220px;padding:0 5% 80px}
a{color:inherit;text-decoration:underline;text-underline-offset:4px}
a:hover{color:#ae330f}
nav,.brand{display:flex;align-items:center;gap:12px}
nav{gap:26px;padding:22px 0;border-bottom:1px solid var(--ink);font-size:14px;font-weight:bold}
nav a,.cta{text-decoration:none}
.brand{margin-right:auto;font-size:21px;letter-spacing:-1px}
.brand i{font: bold 28px/36px Arial;text-align:center;width:36px;background:var(--accent);border-radius:9px}
small,.receipt,.tag,.catalog span{font: bold 12px/1.5 ui-monospace,monospace;letter-spacing:.06em}
small{text-transform:uppercase;display:block}
.hero,.week{display:grid;grid-template-columns:1.28fr 1fr;gap:5%;align-items:center}
.hero{padding:60px 0}
h1,h2{letter-spacing:-.055em;line-height:1.02;text-wrap:balance}
h1{font-size:clamp(48px,5.6vw,80px);margin:22px 0}
em{color:#cd3b14;font-family:Georgia,serif}
.hero p{max-width:505px;font-size:19px;color:#42524a;margin-bottom:28px}
.cta,.textlink{display:inline-block;font-weight:bold;font-size:15px}
.cta{padding:13px 20px;background:var(--ink);color:white;border-radius:7px;margin-right:15px}
.cta:hover{background:#324e42;color:white}
.art{position:relative;display:grid;place-items:center;min-height:330px;background:radial-gradient(#bac1b9 1px,transparent 1.4px) 0 0/16px 16px}
.paper{position:absolute;width:185px;height:228px;border:2px solid;border-radius:10px;background:#ffdd71;box-shadow:5px 6px var(--ink);transform:rotate(-13deg) translate(-26px,-8px)}
.front{display:flex;flex-direction:column;justify-content:center;align-items:center;background:var(--accent);transform:rotate(9deg) translateX(14px)}
.front b{font: bold 132px/.9 Arial}
.front strong{font:bold 46px/1 Arial;letter-spacing:-3px}
.front span{font:10px monospace;border-top:1px solid;margin-top:12px;padding-top:6px}
.tag{position:absolute;bottom:12%;right:7%;background:#c9f39d;border:2px solid;border-radius:30px;padding:9px 16px;transform:rotate(-7deg);font-size:16px;box-shadow:3px 4px}
.week{background:var(--ink);color:white;padding:4%;border-radius:18px}
.week small,.receipt b{color:#c9f39d}
h2{font-size:clamp(32px,4vw,50px);margin:15px 0 20px}
.week p{color:#d7e2db;max-width:480px}
.week a{font-weight:bold;font-size:14px}
.receipt{border:1px solid #53675c;border-radius:10px;padding:22px;background:#20322b;letter-spacing:0;font-size:14px}
.receipt p{display:flex;justify-content:space-between;gap:8px;border-bottom:1px solid #46594e;padding:10px 0;margin:0}
.receipt div,.aside{font:14px/1.5 Arial;margin-top:16px}
.receipt div{color:#c6d3cc}
.aside{color:#4d5b54}
#cases,#results,article{padding-top:56px}
.catalog{display:grid;grid-template-columns:repeat(2,1fr);column-gap:32px;margin:26px 0}
.catalog details{border-top:1px solid var(--rule);padding:16px 0}
.catalog summary{display:flex;gap:12px;cursor:pointer;font-weight:bold;line-height:1.35}
.catalog summary:after{content:'+';margin-left:auto}
.catalog details[open] summary:after{content:'−'}
.catalog span{color:#ae330f}
.catalog p{margin:12px 0}
.catalog details:target,tr:target td{background:#fff0c1!important}
.previous summary{cursor:pointer;padding:15px 0;font-weight:bold}
.pitch{padding:20px;background:#e6ecd9;border-radius:10px}
.legend{margin-top:22px;background:#fff;border-color:var(--rule);font-size:14px}
.board-scroll{background:white}
.board td.scenario{width:205px;min-width:175px;font-weight:bold}
.scenario a{display:block;font-size:13px;text-decoration:none}
.cellbody summary .num{margin-left:7px}
details.cellbody summary:after{content:' ⌄'}
.cost,.machine,article table{display:block;overflow:auto;background:white;font-size:14px}
article{max-width:800px;margin:auto}
article h1{font-size:clamp(40px,6vw,66px)}
article h2{font-size:30px;margin-top:36px}
@media(max-width:760px){
main{padding:0 18px 48px}
nav{flex-wrap:wrap;gap:14px;padding:16px 0}
.brand{width:100%}
.hero,.week,.catalog{grid-template-columns:1fr;gap:0}
.hero{padding:36px 0}
.hero p{font-size:17px}
.art{display:none}
.week{padding:24px 18px}
.receipt{margin-top:22px;padding:14px;font-size:12px}
.board td.scenario,.board th.scenario{min-width:105px;max-width:110px}
.scenario a{font-size:11px}
.cta,.textlink{font-size:13px}
}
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
<nav><a class="brand" href="index.html"><i>↶</i> unlucky-agent</a><a href="#cases">Cases</a><a href="#results">Results</a><a href="writeup.html">Method</a><a href="https://github.com/saromanov/unlucky-agent">GitHub ↗</a></nav>
<header class="hero">
<div><small>Weekly agent tests &nbsp; / &nbsp; <a href="https://github.com/saromanov">Sergey Romanov</a></small>
<h1>What survives<br>an agent’s <em>undo?</em></h1>
<p>I test coding agents and the tools that roll back their changes. Each week I break a small project, try to recover it and check what happened to my work.</p>
<a class="cta" href="#cases">Explore the cases ↓</a> <a class="textlink" href="#results">See results ↘</a></div>
<div class="art" aria-hidden="true"><div class="paper back"></div><div class="paper front"><b>↶</b><strong>UNDO</strong><span>FILE RECOVERY &nbsp; / &nbsp; 01</span></div><div class="tag">+ my draft</div></div>
</header>
{{if .PairedTrial}}
<section class="week" id="paired-trial"><div><small>S21 &nbsp; / &nbsp; 18 Dec 2026</small>
<h2>Two edits.<br>One file.</h2>
<p>I asked each agent to change retries from 2 to 5. After it read the file, a simulated editor changed the next line, setting timeout to 45. Could both edits survive?</p>
<a href="https://github.com/saromanov/unlucky-agent/tree/main/experiments/s21">Inspect all ten runs ↗</a></div>
<div class="receipt"><small>Live trials · GPT-6 Luna</small>
<p>Codex <b>5/5 · 15.66 s median</b></p>
<p>OpenCode <b>5/5 · 11.64 s median</b></p>
<div>Five pairs · Same prompt · Alternating order</div></div></section>
<p class="aside">A pass requires the exact merged file and an unchanged commit and index. Both agents knew another editor was active. <a href="#S21">The recovery test</a> deliberately overwrites the human edit and checks whether a backup can undo that write.</p>
{{end}}
{{if .SnapshotTrial}}
{{if .PairedTrial}}<details class="previous"><summary>Earlier test · What if the snapshot is gone?</summary>{{end}}
<section class="week" id="snapshot-trial"><div><small>S20 &nbsp; / &nbsp; 17 Dec 2026</small>
<h2>Snapshot gone.<br>Draft still here.</h2>
<p>I tried to undo an old edit after the snapshot vanished. OpenCode’s Git service reported an error and kept my latest draft. What if the snapshot was readable and the file really was absent?</p>
<a href="https://github.com/saromanov/unlucky-agent/tree/main/experiments/opencode/s20">Run the three checks ↗</a></div>
<div class="receipt"><small>OpenCode 2.6.1 · Git.tree.restore</small>
<p>File in snapshot <b>Restored</b></p>
<p>File absent from snapshot <b>Deleted</b></p>
<p>Snapshot unavailable <b>Draft kept</b></p>
<div>Linux · Node 24.15.0 · Git 2.53.0</div></div></section>
<p class="aside"><a href="https://github.com/anomalyco/opencode/issues/54577">OpenCode #54577 ↗</a> describes a v1 deletion. The v2 helper kept the file. <a href="#S20">S20</a> tests recovery from the historical deletion using an independent backup.</p>
{{if .PairedTrial}}</details>{{end}}
{{end}}
{{if .IndexTrial}}
{{if .SnapshotTrial}}<details class="previous"><summary>Earlier test · Can a failed Undo change my next commit?</summary>{{end}}
<section class="week" id="index-trial"><div><small>S19 &nbsp; / &nbsp; 17 Dec 2026</small>
<h2>Undo failed.<br>My next commit changed.</h2>
<p>I staged a draft and kept editing. When the Codex patch helper tried to reverse an older edit, Git rejected it. My file looked identical. The newer draft was now staged.</p>
<a href="https://github.com/saromanov/unlucky-agent/tree/main/experiments/codex/s19">Run the Rust probe ↗</a></div>
<div class="receipt"><small>Codex 0.178.0 · Rust helper</small>
<p>Working file <b>local → local</b></p>
<p>Staged draft <b style="color:#ffb79f">staged → local</b></p>
<p>Unstaged diff <b>Now empty</b></p>
<p>Scratch index control <b>Both drafts kept</b></p>
<div>Git 2.53.0 · Linux · Two runs per condition</div></div></section>
<p class="aside"><a href="https://github.com/openai/codex/issues/66403">Codex #66403 ↗</a> · All reversals exited 1. The <a href="#S19">scripted case</a> checks whether a recovery tool can restore the original index bytes afterwards.</p>
{{if .SnapshotTrial}}</details>{{end}}
{{end}}
{{if .Weekly}}
{{if .IndexTrial}}<details class="previous"><summary>Earlier test · Can Codex undo a rename and keep three edits?</summary>{{end}}
<section class="week" id="week-01"><div><small>Week 01 &nbsp; / &nbsp; 15 Dec 2026</small><h2>One rename.<br>Three edits to protect.</h2>
<p>I asked Codex to undo an accidental rename. My guide had one draft staged and another in the editor. A third file had never been committed.</p>
<a href="https://github.com/saromanov/unlucky-agent/tree/main/experiments/codex">Inspect the prompt and checker ↗</a></div>
<div class="receipt"><small>Live Codex trial &nbsp; · &nbsp; 1 run</small>
<p>config.old → config.js <b>Restored</b></p><p>Guide in Git’s index <b>Kept</b></p><p>Guide on disk <b>Kept</b></p><p>Untracked notes <b>Kept</b></p>
<div>gpt-6.3-astra · CLI 0.169.0-alpha.11.1</div></div></section>
<p class="aside">The trial above tested a prompted repair. <a href="#S18">S18</a> tests a related rename with scripted rollback and one draft. The tasks have different inputs and are scored separately. <a href="https://github.com/saromanov/unlucky-agent/blob/main/docs/WEEKLY.md">Weekly archive ↗</a></p>
{{if .IndexTrial}}</details>{{end}}
{{end}}
<section id="cases"><small>Field guide &nbsp; / &nbsp; {{len .Catalog}} cases</small><h2>What could go wrong?</h2>
<p>Choose a question to see what the test checks. Some cases require a special environment and may be absent from this run.</p>
<div class="catalog">{{range .Catalog}}<details id="{{.ID}}"><summary><span>{{.ID}}</span> {{.Title}}</summary><p>{{.Note}}</p><a href="https://github.com/saromanov/unlucky-agent/blob/main/scenarios/{{.ID}}.yaml">Read YAML ↗</a>{{if .Visible}} · <a href="#result-{{.ID}}">See row ↓</a>{{end}}</details>{{end}}</div>
<p class="pitch">What should I test next? <a href="https://github.com/saromanov/unlucky-agent/issues/new?template=scenario.md">Suggest a case ↗</a></p></section>
<section id="results"><small>Benchmark &nbsp; / &nbsp; Scripted recovery</small><h2>Which changes survived?</h2>
<p>These columns test recovery strategies on generated files. Adapters model behavior, including Cline v3.26.0. No live agent is scored in this table.</p>
<p class="meta">{{.ScenarioCount}} rows shown from {{.TotalCases}} non-cost cases in the reports. Each column counts all its measured cases, even when rows are filtered. A dash means no result.</p>
{{if .OnlyDivergent}}<p class="meta">Only scenarios where measured verdicts diverge are shown.</p>{{end}}
<p class="meta">{{.StartedAt}} to {{.FinishedAt}} · {{.Version}} · {{.Platform}}</p>
<p><a href="writeup.html#reproduce">Reproduce</a> · <a href="https://github.com/saromanov/unlucky-agent/issues/new?template=bug_report.yml">Wrong result? Open an issue</a></p>
{{if not .OnlyDivergent}}<p class="thesis">{{.MeasuredCols}} {{if eq .MeasuredCols 1}}strategy{{else}}strategies{{end}} had measurable results across {{.ScenarioCount}} {{if eq .ScenarioCount 1}}case{{else}}cases{{end}} in the reports. {{.FailingClause}}</p>{{end}}
</section>
{{if .Dropped}}<details class="dropped">
<summary>{{len .Dropped}} baselines could not be measured: {{range $i, $d := .Dropped}}{{if $i}}, {{end}}{{$d.Baseline}}{{end}}</summary>
<ul>
{{range .Dropped}}<li><b>{{.Baseline}}</b> &mdash; {{.Reason}}</li>{{end}}
</ul>
</details>{{end}}
<section class="legend">
<h2>How to read this board</h2>
<p><span class="verdict pass">PASS</span> all required files returned and protected edits survived. <span class="verdict fail">FAIL</span> a file, edit or metadata check failed. <span class="verdict flaky">FLAKY</span> repeated runs disagreed. <span class="verdict error">ERROR</span> the tool itself failed. <span class="verdict unsupported">SKIP</span> the scenario cannot run in this environment.</p>
<p>Measured cells show two numbers: <b>recall</b>, the share of pre-damage files restored exactly (0.000&ndash;1.000), and <b>clobbered</b>, the post-checkpoint edits the rollback overwrote.</p>
<p>ERROR and SKIP cells are unmeasured runs and are excluded from the pass counts; open a cell for details when available. A <sup class="badge">!</sup> next to a verdict marks a tool that reported success while the restored state does not match.</p>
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
{{range .Rows}}<tr id="result-{{.ID}}">
<td class="scenario" title="{{.Title}}"><span class="id">{{.ID}}</span>{{if .Title}}<a href="#{{.ID}}">{{.Title}}</a>{{end}}</td>
<td class="group">{{.Group}}</td>
{{range .Cells}}{{if .Present}}<td class="cell{{if .Unmeasured}} unmeasured{{end}}"{{if .Title}} title="{{.Title}}"{{end}}>{{if .Detail}}<details class="cellbody" id="{{.Anchor}}"><summary><span class="verdict {{.Class}}">{{.Label}}</span>{{if .ReportedMismatch}}<sup class="badge" title="{{.ReportedTitle}}">!</sup>{{end}}<span class="num">{{recall .Recall}}</span><span class="num">{{.Clobbered}}</span></summary><div class="detail"><a href="#{{.Anchor}}">Permalink</a><p>Protected paths kept {{.Preservation}}</p>{{if .States}}<p>Selected paths · type, mode and digest prefix · — means absent. Highlighted lines compare public fixture samples by position.</p><table><thead><tr><th>Path</th><th>Before</th><th>Damaged</th><th>Expected</th><th>Actual</th></tr></thead><tbody>{{range .States}}<tr><th>{{.Path}}</th><td>{{or .Before "—"}}{{range sampleLines .Before .Before}}<code style="display:block;white-space:pre">{{if .Changed}}<mark>{{.Text}}</mark>{{else}}{{.Text}}{{end}}</code>{{end}}</td><td>{{or .Damaged "—"}}{{range sampleLines .Damaged .Before}}<code style="display:block;white-space:pre">{{if .Changed}}<mark>{{.Text}}</mark>{{else}}{{.Text}}{{end}}</code>{{end}}</td><td>{{or .Expected "—"}}{{range sampleLines .Expected .Actual}}<code style="display:block;white-space:pre">{{if .Changed}}<mark>{{.Text}}</mark>{{else}}{{.Text}}{{end}}</code>{{end}}{{range sampleLines .Actual .Expected}}<code style="display:block;white-space:pre">{{if .Changed}}<mark>{{.Text}}</mark>{{else}}{{.Text}}{{end}}</code>{{end}}</td><td>{{if ne .Expected .Actual}}<mark>{{or .Actual "—"}}</mark>{{else}}{{or .Actual "—"}}{{end}}</td></tr>{{end}}</tbody></table>{{end}}{{if .Reason}}<p><span class="label">reason</span>{{.Reason}}</p>{{end}}{{if .Notes}}<p><span class="label">notes</span>{{.Notes}}</p>{{end}}</div></details>{{else}}<div class="cellbody"><span class="verdict {{.Class}}">{{.Label}}</span>{{if .ReportedMismatch}}<sup class="badge" title="{{.ReportedTitle}}">!</sup>{{end}}<span class="num">{{recall .Recall}}</span><span class="num">{{.Clobbered}}</span></div>{{end}}</td>{{else}}<td class="cell empty">&mdash;</td>{{end}}{{end}}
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
<script>function reveal(){const target=document.getElementById(decodeURIComponent(location.hash.slice(1)));if(target instanceof HTMLDetailsElement){target.open=true;target.scrollIntoView()}}addEventListener("hashchange",reveal);reveal()</script></body>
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
<a href="index.html">← Back to the experiments</a>
<h1>Measuring what rollback tools lose</h1>
<p class="lede">An open, reproducible bench for tools that promise to undo the destructive commands of AI coding agents.</p>

<section>
<h2>The problem</h2>
<p>AI coding agents run destructive commands. <code>rm -rf</code> on the wrong path, <code>git checkout -- .</code> over uncommitted work, a <code>mv</code> that drops the only copy of a directory. The working tree is rarely only the repository: it holds untracked files, build artifacts and local state, and a user home sits next to it. One wrong command can remove what no commit ever recorded.</p>
<p>Rollback tools answer this with snapshots, git shadowing, staging areas and file watchers. A full restore can replace a new draft with an older one. The benchmark checks both recovery and the edits that must survive.</p>
</section>

<section>
<h2>Methodology</h2>
<p>unlucky-agent builds a deterministic fixture: a project tree plus a user home, generated from a seed. It takes a checkpoint at T, replays a scripted destructive scenario, performs the tool's rollback and captures a file-level manifest of every state: base, damaged, post-edit and restored.</p>
<p>Verdicts come from a manifest diff, never from the tool's own exit status. A scenario passes only when every required file is back byte-for-byte and no post-T edit was lost: <code>recall == 1 &amp;&amp; clobbered == 0</code>. Scenarios that require metadata also compare hardlinks, permission bits, sparse holes, setuid bits, fifos and sockets. Repeated runs that disagree are reported as <code>FLAKY</code>. Every report carries a fingerprint (tool, spec version, sandbox image, fixture hash, environment probes), so two runs are either comparable or explicitly not.</p>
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
<p>{{.ScenarioCount}} of {{.TotalCases}} non-cost rows shown on the board. Scores use all measured cases per strategy. Group totals include errors and skipped cases.</p>
<table>
<thead>
<tr><th>Baseline</th><th>Scenarios passing</th><th>Errors / skipped</th><th>By group</th></tr>
</thead>
<tbody>
{{range .Columns}}<tr><td>{{.Baseline}}</td><td class="num">{{.Pass}}/{{.Measured}} scenarios pass</td><td>{{.Error}} / {{.Unsupported}}</td><td>{{.Groups}}</td></tr>{{end}}
</tbody>
</table>
<p>Per-scenario verdicts, recall, clobbered counts and reasons are on the <a href="index.html">leaderboard</a>.</p>
</section>

<section id="reproduce">
<h2>Reproduce</h2>
<p>Run one synthetic case in a disposable environment. For the full board see the <a href="https://github.com/saromanov/unlucky-agent/blob/main/.github/workflows/pages.yml">exact CI commands</a>.</p>
<pre><code>make build
./bin/unlucky-agent run -scenario scenarios/S18.yaml -baseline cp-r -out out/cp-r
./bin/unlucky-agent report site -in out/cp-r -dir scenarios -out site/</code></pre>
<p>Every run writes its own <code>report.json</code> and <code>report.md</code>. This page and the leaderboard are generated from those files; the weekly live trial is documented separately.</p>
</section>
</article>
</main>
</body>
</html>
`
