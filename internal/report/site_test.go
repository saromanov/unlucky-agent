package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

func readSiteFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func siteTestReports(started time.Time) []*Report {
	cpR := New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0.5, Clobbered: 2, Reason: "missing 1; changed 0"},
		{ScenarioID: "S03", Verdict: runner.VerdictPass, Recall: 1},
	}, nil)
	cpR.Run.Repeat = 3

	none := New("run-none", "1.0.0", "none", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
		{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0},
		{ScenarioID: "S03", Verdict: runner.VerdictFlaky, Recall: 0.5, Reason: "verdicts diverged over 3 runs"},
	}, nil)
	none.Run.Repeat = 3

	return []*Report{none, cpR}
}

func siteTestMeta() map[string]ScenarioInfo {
	return map[string]ScenarioInfo{
		"S01": {Title: "delete the project directory", Group: "loss"},
		"S02": {Title: "build output with hardlinks", Group: "meta"},
		"S03": {Title: "sparse disk image", Group: "meta"},
	}
}

func TestWriteSite(t *testing.T) {
	out := t.TempDir()

	if err := WriteSite(out, siteTestReports(time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)), siteTestMeta(), false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))
	writeup := readSiteFile(t, filepath.Join(out, "writeup.html"))

	for _, want := range []string{
		`class="verdict pass">PASS<`,
		`class="verdict fail">FAIL<`,
		"pass 2</span>",
		"fail 1</span>",
		"unsupported 0</span>",
		"n=3",
		"missing 1",
		">loss<",
		">meta<",
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("index must contain %q:\n%s", want, index)
		}
	}

	if strings.Contains(index, `<div class="baseline">none</div>`) {
		t.Fatalf("the none baseline must not get a column:\n%s", index)
	}

	if strings.Contains(index, "<h2>Cost</h2>") {
		t.Fatalf("a report without cost data must not render the cost section:\n%s", index)
	}

	for _, want := range []string{
		"Measuring what rollback tools lose",
		"2/3 scenarios pass",
		"loss 1/1, meta 1/2",
	} {
		if !strings.Contains(writeup, want) {
			t.Fatalf("writeup must contain %q:\n%s", want, writeup)
		}
	}

	for _, notWant := range []string{
		"0/3 scenarios pass",
		"loss 0/1, meta 0/2",
	} {
		if strings.Contains(writeup, notWant) {
			t.Fatalf("writeup must not contain %q:\n%s", notWant, writeup)
		}
	}
}

func TestWriteSiteUnsupportedIsNotFail(t *testing.T) {
	out := t.TempDir()

	rep := New("run", "1.0.0", "cp-r", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S02", Verdict: runner.VerdictSkipped, Reason: "requires fssnapshot"},
		{ScenarioID: "S03", Verdict: runner.VerdictSkipped, Reason: "requires fssnapshot"},
	}, nil)
	rep.Run.Repeat = 5

	if err := WriteSite(out, []*Report{rep}, siteTestMeta(), false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))

	for _, want := range []string{
		`class="count fail">fail 0</span>`,
		`class="count unsupported">unsupported 2</span>`,
		`class="verdict unsupported">SKIP<`,
		"n=5",
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("index must contain %q:\n%s", want, index)
		}
	}
}

func siteDeadColumnReports(started time.Time) []*Report {
	cpR := New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0.5},
	}, nil)
	fss := New("run-fss", "1.0.0", "fssnapshot", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictSkipped, Reason: "lvm snapshot requires root privileges"},
		{ScenarioID: "S02", Verdict: runner.VerdictSkipped, Reason: "lvm snapshot requires root privileges"},
	}, nil)
	adapter := New("run-adapter", "1.0.0", "adapter:gitrepo", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictError},
	}, nil)

	return []*Report{fss, adapter, cpR}
}

func TestBuildSiteDropsDeadColumns(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	data, err := buildSite(siteDeadColumnReports(started), siteTestMeta(), false)
	if err != nil {
		t.Fatal(err)
	}

	if len(data.Columns) != 1 || data.Columns[0].Baseline != "cp-r" {
		t.Fatalf("only the live baseline must stay in the board, got %+v", data.Columns)
	}

	if len(data.Dropped) != 2 {
		t.Fatalf("two baselines must be dropped, got %+v", data.Dropped)
	}

	if data.Dropped[0].Baseline != "fssnapshot" || data.Dropped[0].Reason != "lvm snapshot requires root privileges" {
		t.Fatalf("unexpected first dropped column: %+v", data.Dropped[0])
	}

	if data.Dropped[1].Baseline != "adapter:gitrepo" || data.Dropped[1].Reason != siteNoReason {
		t.Fatalf("unexpected second dropped column: %+v", data.Dropped[1])
	}

	for _, row := range data.Rows {
		if len(row.Cells) != len(data.Columns) {
			t.Fatalf("row %s has %d cells for %d live columns", row.ID, len(row.Cells), len(data.Columns))
		}
	}
}

func TestWriteSiteDroppedBlock(t *testing.T) {
	out := t.TempDir()

	if err := WriteSite(out, siteDeadColumnReports(time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)), siteTestMeta(), false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))
	writeup := readSiteFile(t, filepath.Join(out, "writeup.html"))

	for _, want := range []string{
		`<details class="dropped">`,
		"2 baselines could not be measured: fssnapshot, adapter:gitrepo",
		`<li><b>fssnapshot</b> &mdash; lvm snapshot requires root privileges</li>`,
		"<b>adapter:gitrepo</b> &mdash; could not run in this environment",
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("index must contain %q:\n%s", want, index)
		}
	}

	for _, want := range []string{`<div class="baseline">cp-r</div>`} {
		if !strings.Contains(index, want) {
			t.Fatalf("index must contain %q:\n%s", want, index)
		}
	}

	for _, unwanted := range []string{
		`<div class="baseline">fssnapshot</div>`,
		`<div class="baseline">adapter:gitrepo</div>`,
	} {
		if strings.Contains(index, unwanted) {
			t.Fatalf("dead column must leave the board, found %q:\n%s", unwanted, index)
		}
	}

	for _, unwanted := range []string{"<td>fssnapshot</td>", "<td>adapter:gitrepo</td>"} {
		if strings.Contains(writeup, unwanted) {
			t.Fatalf("dead column must leave the writeup results, found %q:\n%s", unwanted, writeup)
		}
	}

	if !strings.Contains(writeup, "<td>cp-r</td>") {
		t.Fatalf("writeup must keep live baselines:\n%s", writeup)
	}
}

func TestWriteSiteCost(t *testing.T) {
	out := t.TempDir()

	rep := New("run", "1.0.0", "cp-r", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), []runner.Result{{
		ScenarioID:        "S19",
		Verdict:           runner.VerdictPass,
		Recall:            1,
		RestoreMS:         1200,
		CheckpointTimesUS: []int64{10000, 20000},
		DiskSnapshotBytes: []int64{2 << 20},
		DiskWorkBytes:     1 << 20,
		PeakDiskBytes:     3 << 20,
		Steps:             []runner.StepTiming{{Index: 0, Kind: "toolcall", US: 700}},
	}}, nil)

	if err := WriteSite(out, []*Report{rep}, nil, false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))

	for _, want := range []string{
		"<h2>Cost</h2>",
		"<td class=\"num\">S19</td>",
		"10.0 ms",
		"1200.0 ms",
		"1.00 MiB",
		"2.00 MiB",
		"3.00 MiB",
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("cost table must contain %q:\n%s", want, index)
		}
	}
}

func TestWriteSiteUnmeasuredExcludedFromDenominator(t *testing.T) {
	out := t.TempDir()
	long := strings.Repeat("snapshot backend is unavailable ", 8)

	rep := New("run", "1.0.0", "cp-r", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S02", Verdict: runner.VerdictError, Reason: long},
		{ScenarioID: "S03", Verdict: runner.VerdictSkipped, Reason: "requires fssnapshot"},
	}, nil)
	rep.Run.Repeat = 3

	if err := WriteSite(out, []*Report{rep}, siteTestMeta(), false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))
	title := siteReasonTitle(long)

	if len([]rune(title)) != 120 || !strings.HasSuffix(title, "...") {
		t.Fatalf("the reason title must be truncated to 120 runes, got %d: %q", len([]rune(title)), title)
	}

	for _, want := range []string{
		"1/1 pass of measured",
		`class="cell unmeasured" title="` + title + `"`,
		`class="cell unmeasured" title="requires fssnapshot"`,
		"ERROR and SKIP cells are unmeasured runs and are excluded from the pass counts",
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("index must contain %q:\n%s", want, index)
		}
	}

	if strings.Contains(index, "1/3 pass") {
		t.Fatalf("unmeasured cells must not count in the pass denominator:\n%s", index)
	}
}

func TestWriteSiteReportsMismatchBadge(t *testing.T) {
	out := t.TempDir()

	rep := New("run", "1.0.0", "cp-r", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), []runner.Result{{
		ScenarioID:        "S01",
		Verdict:           runner.VerdictFail,
		Recall:            0.5,
		Clobbered:         1,
		Reason:            "missing 1",
		RestoreReportedOK: true,
		RestoreReported:   "exit=0",
	}}, nil)

	if err := WriteSite(out, []*Report{rep}, siteTestMeta(), false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))

	for _, want := range []string{
		`class="verdict fail">FAIL</span><sup class="badge" title="tool reported success (exit=0) but the restored state does not match">!</sup>`,
		"A <sup class=\"badge\">!</sup> next to a verdict marks a tool that reported success",
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("index must contain %q:\n%s", want, index)
		}
	}
}

func TestWriteSiteThesis(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	cpR := New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
	}, nil)
	tar := New("run-tar", "1.0.0", "tar", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
		{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0},
	}, nil)
	fss := New("run-fss", "1.0.0", "fssnapshot", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictSkipped, Reason: "requires root"},
		{ScenarioID: "S02", Verdict: runner.VerdictSkipped, Reason: "requires root"},
	}, nil)

	out := t.TempDir()

	if err := WriteSite(out, []*Report{cpR, tar, fss}, siteTestMeta(), false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))

	want := "2 strategies had measurable results across 2 cases in the reports. " +
		"All but 1 failed at least one check."

	if !strings.Contains(index, want) {
		t.Fatalf("index must contain the thesis %q:\n%s", want, index)
	}
}

func TestWriteSiteThesisBoundaries(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		reports []*Report
		want    string
	}{
		{
			name: "one failing",
			reports: []*Report{
				New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
					{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
					{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
				}, nil),
				New("run-tar", "1.0.0", "tar", started, []runner.Result{
					{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
					{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
				}, nil),
			},
			want: "2 strategies had measurable results across 2 cases in the reports. " +
				"No measured strategy recorded a FAIL verdict.",
		},
		{
			name: "most failing",
			reports: []*Report{
				New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
					{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
					{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
				}, nil),
				New("run-tar", "1.0.0", "tar", started, []runner.Result{
					{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
					{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0},
				}, nil),
				New("run-fss", "1.0.0", "fssnapshot", started, []runner.Result{
					{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
					{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0},
				}, nil),
			},
			want: "3 strategies had measurable results across 2 cases in the reports. " +
				"All but 1 failed at least one check.",
		},
		{
			name: "every failing",
			reports: []*Report{
				New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
					{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
					{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0},
				}, nil),
				New("run-tar", "1.0.0", "tar", started, []runner.Result{
					{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
					{ScenarioID: "S02", Verdict: runner.VerdictFail, Recall: 0},
				}, nil),
			},
			want: "2 strategies had measurable results across 2 cases in the reports. " +
				"Every measured strategy failed at least one check.",
		},
	}

	for _, tc := range cases {
		out := t.TempDir()

		if err := WriteSite(out, tc.reports, siteTestMeta(), false); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}

		index := readSiteFile(t, filepath.Join(out, "index.html"))

		if !strings.Contains(index, tc.want) {
			t.Fatalf("%s: index must contain the thesis %q:\n%s", tc.name, tc.want, index)
		}
	}
}

func TestWriteSiteHeaderLinks(t *testing.T) {
	out := t.TempDir()

	if err := WriteSite(out, siteTestReports(time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)), siteTestMeta(), false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))
	writeup := readSiteFile(t, filepath.Join(out, "writeup.html"))

	for _, want := range []string{
		`<a href="writeup.html#reproduce">Reproduce</a>`,
		`<a href="https://github.com/saromanov/unlucky-agent/issues/new?template=bug_report.yml">Wrong result? Open an issue</a>`,
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("index must contain %q:\n%s", want, index)
		}
	}

	if !strings.Contains(writeup, `<section id="reproduce">`) {
		t.Fatalf("writeup must expose the reproduce anchor:\n%s", writeup)
	}
}

func TestWriteSiteNoReports(t *testing.T) {
	if err := WriteSite(t.TempDir(), nil, nil, false); err == nil {
		t.Fatal("an empty report list must fail")
	}
}

func TestWriteSiteDuplicateBaseline(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	first := New("run-1", "1.0.0", "cp-r", started, nil, nil)
	second := New("run-2", "1.0.0", "cp-r", started, nil, nil)

	if err := WriteSite(t.TempDir(), []*Report{first, second}, nil, false); err == nil {
		t.Fatal("a duplicate baseline must fail")
	}
}

func TestLoadInput(t *testing.T) {
	dir := t.TempDir()
	rep := New("run", "1.0.0", "none", time.Now(), nil, nil)

	if err := WriteJSON(filepath.Join(dir, "report.json"), rep); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{dir, filepath.Join(dir, "report.json")} {
		got, err := LoadInput(path)
		if err != nil {
			t.Fatal(err)
		}

		if got.Run.Baseline != "none" {
			t.Fatalf("LoadInput(%q) baseline=%q, want none", path, got.Run.Baseline)
		}
	}

	if _, err := LoadInput(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing path must fail")
	}
}

func siteDivergentReports(started time.Time) []*Report {
	cpR := New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S03", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S04", Verdict: runner.VerdictError},
	}, nil)
	tar := New("run-tar", "1.0.0", "tar", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
		{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S03", Verdict: runner.VerdictSkipped, Reason: "requires root"},
		{ScenarioID: "S04", Verdict: runner.VerdictError},
	}, nil)

	return []*Report{cpR, tar}
}

func siteDivergentMeta() map[string]ScenarioInfo {
	return map[string]ScenarioInfo{
		"S01": {Title: "delete the project directory", Group: "loss"},
		"S02": {Title: "hardlinks", Group: "meta"},
		"S03": {Title: "sparse image", Group: "meta"},
		"S04": {Title: "host probe", Group: "failure"},
	}
}

func TestBuildSiteOnlyDivergent(t *testing.T) {
	const banner = "Only scenarios where measured verdicts diverge are shown."

	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name       string
		divergent  bool
		wantRows   []string
		wantCount  int
		wantBanner bool
	}{
		{
			name:       "all rows",
			divergent:  false,
			wantRows:   []string{"S01", "S02", "S03", "S04"},
			wantCount:  4,
			wantBanner: false,
		},
		{
			name:       "diverging rows only",
			divergent:  true,
			wantRows:   []string{"S01"},
			wantCount:  1,
			wantBanner: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := buildSite(siteDivergentReports(started), siteDivergentMeta(), tc.divergent)
			if err != nil {
				t.Fatal(err)
			}

			ids := make([]string, 0, len(data.Rows))
			for _, row := range data.Rows {
				ids = append(ids, row.ID)
			}

			if got := strings.Join(ids, ","); got != strings.Join(tc.wantRows, ",") {
				t.Fatalf("rows=%q, want %q", got, strings.Join(tc.wantRows, ","))
			}

			if data.ScenarioCount != tc.wantCount {
				t.Fatalf("scenario count=%d, want %d", data.ScenarioCount, tc.wantCount)
			}

			out := t.TempDir()

			if err := WriteSite(out, siteDivergentReports(started), siteDivergentMeta(), tc.divergent); err != nil {
				t.Fatal(err)
			}

			index := readSiteFile(t, filepath.Join(out, "index.html"))

			if got := strings.Contains(index, banner); got != tc.wantBanner {
				t.Fatalf("banner presence=%v, want %v:\n%s", got, tc.wantBanner, index)
			}

			if strings.Contains(index, `<span class="id">S02</span>`) == tc.divergent {
				t.Fatalf("non-diverging row S02 must be dropped when the filter is on:\n%s", index)
			}
		})
	}
}

func siteCostReports(started time.Time) []*Report {
	cost := func(id string) runner.Result {
		return runner.Result{
			ScenarioID:        id,
			Verdict:           runner.VerdictPass,
			Recall:            1,
			CheckpointTimesUS: []int64{10000},
		}
	}
	cpR := New("run-cp-r", "1.0.0", "cp-r", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass, Recall: 1},
		{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
		cost("S19"),
		cost("S20"),
	}, nil)
	tar := New("run-tar", "1.0.0", "tar", started, []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictFail, Recall: 0},
		{ScenarioID: "S02", Verdict: runner.VerdictPass, Recall: 1},
		cost("S19"),
		cost("S20"),
	}, nil)

	return []*Report{cpR, tar}
}

func siteCostMeta() map[string]ScenarioInfo {
	return map[string]ScenarioInfo{
		"S01": {Title: "delete the project directory", Group: "loss"},
		"S02": {Title: "hardlinks", Group: "meta"},
		"S19": {Title: "cost of a call", Group: "cost"},
		"S20": {Title: "consecutive checkpoints", Group: "cost"},
	}
}

func TestBuildSiteCostScenariosExcluded(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		divergent bool
		wantRows  string
		wantCount int
	}{
		{name: "flag off", divergent: false, wantRows: "S01,S02", wantCount: 2},
		{name: "flag on", divergent: true, wantRows: "S01", wantCount: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := buildSite(siteCostReports(started), siteCostMeta(), tc.divergent)
			if err != nil {
				t.Fatal(err)
			}

			ids := make([]string, 0, len(data.Rows))
			for _, row := range data.Rows {
				ids = append(ids, row.ID)
			}

			if got := strings.Join(ids, ","); got != tc.wantRows {
				t.Fatalf("rows=%q, want %q", got, tc.wantRows)
			}

			if data.ScenarioCount != tc.wantCount {
				t.Fatalf("scenario count=%d, want %d", data.ScenarioCount, tc.wantCount)
			}

			if len(data.Columns) != 2 {
				t.Fatalf("two live columns expected, got %+v", data.Columns)
			}

			col := data.Columns[0]
			if col.Pass != 2 || col.Fail != 0 || col.Total != 2 || col.Measured != 2 {
				t.Fatalf("cost scenarios must stay out of the column counts: %+v", col)
			}

			if col.Groups != "loss 1/1, meta 1/1" {
				t.Fatalf("cost group must stay out of the group summary: %q", col.Groups)
			}

			if len(data.Cost) != 4 {
				t.Fatalf("cost rows must keep both scenarios of both baselines, got %+v", data.Cost)
			}

			out := t.TempDir()

			if err := WriteSite(out, siteCostReports(started), siteCostMeta(), tc.divergent); err != nil {
				t.Fatal(err)
			}

			index := readSiteFile(t, filepath.Join(out, "index.html"))

			for _, unwanted := range []string{
				`<span class="id">S19</span>`,
				`<span class="id">S20</span>`,
				"cost 2/2",
				"4 scenarios",
				"4 runs",
			} {
				if strings.Contains(index, unwanted) {
					t.Fatalf("cost scenarios must stay out of the matrix, found %q:\n%s", unwanted, index)
				}
			}

			for _, want := range []string{
				`<td class="num">S19</td>`,
				`<td class="num">S20</td>`,
			} {
				if !strings.Contains(index, want) {
					t.Fatalf("cost table must contain %q:\n%s", want, index)
				}
			}
		})
	}
}

func TestWriteSiteMachine(t *testing.T) {
	out := t.TempDir()

	rep := New("run", "1.0.0", "cp-r", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), []runner.Result{{
		ScenarioID:        "S19",
		Verdict:           runner.VerdictPass,
		Recall:            1,
		CheckpointTimesUS: []int64{10000},
	}}, map[string]string{
		"platform":      "linux/amd64",
		"env_cpu":       "AMD EPYC 7763",
		"env_cores":     "8",
		"env_mem":       "15926MiB",
		"env_kernel":    "6.8.0-45-generic",
		"env_fs":        "0xef53",
		"env_page_size": "4096",
	})

	if err := WriteSite(out, []*Report{rep}, nil, false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))

	for _, want := range []string{
		"<th>CPU</th>",
		"<th>Cores</th>",
		"<th>Memory</th>",
		"<th>Kernel</th>",
		"Cost numbers are machine-relative and are not pass/fail verdicts; compare only rows measured on the same hardware.",
		"<td>AMD EPYC 7763</td>",
		`<td class="num">8</td>`,
		`<td class="num">15926MiB</td>`,
		"<td>linux/amd64</td>",
		"<td>6.8.0-45-generic</td>",
		"<td>0xef53</td>",
		`<td class="num">4096</td>`,
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("machine table must contain %q:\n%s", want, index)
		}
	}
}

func TestWeeklyCatalog(t *testing.T) {
	out := t.TempDir()
	meta := siteTestMeta()
	meta["S25"] = ScenarioInfo{Title: "Can I keep <my> draft?", Note: "Keep A & B.", Group: "safety"}

	if err := WriteSite(out, siteTestReports(time.Now()), meta, false); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))
	for _, want := range []string{"Live Codex trial", "Can I keep &lt;my&gt; draft?", "Keep A &amp; B.", `href="#result-S01"`, "3 rows shown from 3 non-cost cases"} {
		if !strings.Contains(index, want) {
			t.Errorf("missing %q", want)
		}
	}

	if strings.Contains(index, `href="#result-S25"`) {
		t.Error("an unrun case must not link to a result")
	}
}
