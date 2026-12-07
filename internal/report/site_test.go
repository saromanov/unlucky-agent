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

	if err := WriteSite(out, siteTestReports(time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)), siteTestMeta()); err != nil {
		t.Fatal(err)
	}

	index := readSiteFile(t, filepath.Join(out, "index.html"))
	writeup := readSiteFile(t, filepath.Join(out, "writeup.html"))

	for _, want := range []string{
		`class="verdict pass">PASS<`,
		`class="verdict fail">FAIL<`,
		`class="verdict flaky">FLAKY<`,
		"pass 2</span>",
		"fail 2</span>",
		"flaky 1</span>",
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

	if strings.Index(index, `<div class="baseline">none</div>`) > strings.Index(index, `<div class="baseline">cp-r</div>`) {
		t.Fatalf("columns must follow the baseline order:\n%s", index)
	}

	if strings.Contains(index, "<h2>Cost</h2>") {
		t.Fatalf("a report without cost data must not render the cost section:\n%s", index)
	}

	for _, want := range []string{
		"Measuring what rollback tools lose",
		"2/3 scenarios pass",
		"0/3 scenarios pass",
		"loss 1/1, meta 1/2",
		"loss 0/1, meta 0/2",
	} {
		if !strings.Contains(writeup, want) {
			t.Fatalf("writeup must contain %q:\n%s", want, writeup)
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

	if err := WriteSite(out, []*Report{rep}, siteTestMeta()); err != nil {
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

	data, err := buildSite(siteDeadColumnReports(started), siteTestMeta())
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

	if err := WriteSite(out, siteDeadColumnReports(time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)), siteTestMeta()); err != nil {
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

	if err := WriteSite(out, []*Report{rep}, nil); err != nil {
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

func TestWriteSiteNoReports(t *testing.T) {
	if err := WriteSite(t.TempDir(), nil, nil); err == nil {
		t.Fatal("an empty report list must fail")
	}
}

func TestWriteSiteDuplicateBaseline(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	first := New("run-1", "1.0.0", "cp-r", started, nil, nil)
	second := New("run-2", "1.0.0", "cp-r", started, nil, nil)

	if err := WriteSite(t.TempDir(), []*Report{first, second}, nil); err == nil {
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
