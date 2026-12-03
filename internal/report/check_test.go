package report

import (
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

func TestCheck(t *testing.T) {
	rep := New("run", "1.0", "cp-r", time.Now(), []runner.Result{
		{ScenarioID: "S01", Verdict: runner.VerdictPass},
		{ScenarioID: "S02", Verdict: runner.VerdictFail, Reason: "missing 4"},
		{ScenarioID: "S03", Verdict: runner.VerdictFlaky, Reason: "verdicts diverged"},
		{ScenarioID: "S04", Verdict: runner.VerdictError, Reason: "boom"},
		{ScenarioID: "S05", Verdict: runner.VerdictSkipped, Reason: "does not fit"},
	}, nil)

	got := Check(rep, nil)
	if len(got) != 2 || !strings.HasPrefix(got[0], "S03: FLAKY") || !strings.HasPrefix(got[1], "S04: ERROR") {
		t.Fatalf("default fail-on must flag FLAKY and ERROR: %v", got)
	}

	got = Check(rep, []string{"pass", "skipped_unsupported"})
	if len(got) != 2 || !strings.HasPrefix(got[0], "S01: PASS") || !strings.HasPrefix(got[1], "S05: SKIPPED_UNSUPPORTED") {
		t.Fatalf("the fail-on list must be honoured case-insensitively: %v", got)
	}

	if got := Check(rep, []string{"NONE"}); len(got) != 0 {
		t.Fatalf("a verdict outside the list must not be flagged: %v", got)
	}
}
