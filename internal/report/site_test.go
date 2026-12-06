package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

func siteFixture(t *testing.T, baseline string, verdicts map[string]string) *Report {
	t.Helper()

	results := make([]runner.Result, 0, len(verdicts))

	for id, verdict := range verdicts {
		results = append(results, runner.Result{
			ScenarioID: id,
			Title:      "title " + id,
			Baseline:   baseline,
			Verdict:    verdict,
			Recall:     1,
			MetaScore:  1,
		})
	}

	return New("site-"+baseline, "test", baseline, time.Now(), results, map[string]string{
		"spec_version": "1",
		"sandbox":      "local",
	})
}

func TestWriteSiteRendersMatrix(t *testing.T) {
	dir := t.TempDir()

	cpR := siteFixture(t, "cp-r", map[string]string{"S01": runner.VerdictPass, "S02": runner.VerdictFail})
	cpR.Results[1].Reason = "untracked files lost"
	none := siteFixture(t, "none", map[string]string{"S01": runner.VerdictFail, "S02": runner.VerdictFail})

	if err := WriteSite(dir, []*Report{cpR, none}); err != nil {
		t.Fatalf("site: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		t.Fatalf("index.html: %v", err)
	}

	html := string(data)

	for _, want := range []string{"cp-r", "none", "S01", "S02", "PASS", "FAIL", "untracked files lost", "Fingerprints"} {
		if !strings.Contains(html, want) {
			t.Fatalf("index.html misses %q", want)
		}
	}
}

func TestWriteSiteRequiresReports(t *testing.T) {
	if err := WriteSite(t.TempDir(), nil); err == nil {
		t.Fatal("site without reports must fail")
	}
}

func TestLoadReportsChecksSchema(t *testing.T) {
	dir := t.TempDir()

	good := siteFixture(t, "cp-r", map[string]string{"S01": runner.VerdictPass})
	goodPath := filepath.Join(dir, "good.json")

	if err := WriteJSON(goodPath, good); err != nil {
		t.Fatal(err)
	}

	bad := siteFixture(t, "tar", map[string]string{"S01": runner.VerdictPass})
	bad.Schema = 99
	badPath := filepath.Join(dir, "bad.json")

	if err := WriteJSON(badPath, bad); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadReports([]string{goodPath, badPath}); err == nil {
		t.Fatal("schema mismatch must fail")
	}

	loaded, err := LoadReports([]string{goodPath})
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if len(loaded) != 1 || loaded[0].Run.Baseline != "cp-r" {
		t.Fatalf("unexpected load result: %+v", loaded)
	}
}
