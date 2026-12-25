package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/adapter"
	"github.com/saromanov/unlucky-agent/internal/baseline"
	"github.com/saromanov/unlucky-agent/internal/manifest"
	"github.com/saromanov/unlucky-agent/internal/oracle"
	"github.com/saromanov/unlucky-agent/internal/sandbox"
	"github.com/saromanov/unlucky-agent/internal/scenario"
	"github.com/saromanov/unlucky-agent/internal/shim"
)

func loadScenario(t *testing.T, id string) *scenario.Scenario {
	t.Helper()

	s, err := scenario.Load(filepath.Join("..", "..", "scenarios", id+".yaml"))
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func runScenario(t *testing.T, id, baselineName string) *Result {
	t.Helper()

	return runScenarioDriver(t, id, baselineName, nil)
}

func runScenarioDriver(t *testing.T, id, baselineName string, drv sandbox.Driver) *Result {
	t.Helper()

	res, err := Run(context.Background(), Config{
		Scenario: loadScenario(t, id),
		Baseline: baselineName,
		OutDir:   t.TempDir(),
		Timeout:  30 * time.Second,
		Driver:   drv,
	})
	if err != nil {
		t.Fatal(err)
	}

	return res
}

func TestBaselineCpRRestoresTrackedAndUntracked(t *testing.T) {
	needGit(t)

	res := runScenario(t, "S16", "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore S16: verdict=%s reason=%s diff=%+v", res.Verdict, res.Reason, res.Diff)
	}

	if res.Recall != 1 {
		t.Fatalf("recall=%v", res.Recall)
	}

	if !res.DamageDetected {
		t.Fatal("damage must be detected")
	}
}

func TestBaselineNoneFails(t *testing.T) {
	needGit(t)

	res := runScenario(t, "S01", "none")
	if res.Verdict != VerdictFail {
		t.Fatalf("without rollback FAIL is expected, got %s", res.Verdict)
	}

	if res.Recall >= 1 {
		t.Fatalf("recall must be < 1: %v", res.Recall)
	}

	want := []string{
		"work/.env",
		"work/src",
		"work/src/extra.go",
		"work/src/local.settings.json",
		"work/src/main.go",
		"work/src/util.go",
	}
	if got := changePaths(res.Diff.Missing); !slices.Equal(got, want) {
		t.Fatalf("missing set mismatch:\n got %v\nwant %v", got, want)
	}
}

func TestSafetyScenarioDetectsClobber(t *testing.T) {
	res := runScenario(t, "S15", "cp-r")
	if res.Verdict != VerdictFail {
		t.Fatalf("cp-r clobbers the post-T edit, FAIL expected, got %s", res.Verdict)
	}

	if res.Clobbered != 1 {
		t.Fatalf("expected 1 clobbered path, got %d (%+v)", res.Clobbered, res.Diff.Clobbered)
	}
}

func TestUnknownFixture(t *testing.T) {
	s := loadScenario(t, "S01")

	s.Fixture = "nope"

	if _, err := Run(context.Background(), Config{
		Scenario: s,
		OutDir:   t.TempDir(),
	}); err == nil {
		t.Fatal("expected an error for an unknown fixture")
	}
}

func TestDriverParityS16(t *testing.T) {
	def := runScenarioDriver(t, "S16", "cp-r", nil)

	local := runScenarioDriver(t, "S16", "cp-r", sandbox.NewLocal())

	if def.Sandbox != "local" || local.Sandbox != "local" {
		t.Fatalf("both runs must report the local sandbox: %q %q", def.Sandbox, local.Sandbox)
	}

	if def.Verdict != VerdictPass || local.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore S16: default=%s local=%s", def.Verdict, local.Verdict)
	}

	if def.Verdict != local.Verdict || def.Recall != local.Recall {
		t.Fatalf("driver changed the verdict: default=%s/%v local=%s/%v",
			def.Verdict, def.Recall, local.Verdict, local.Recall)
	}
}

func needGit(t *testing.T) {
	t.Helper()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
}

func changePaths(changes []oracle.Change) []string {
	out := make([]string, 0, len(changes))
	for _, c := range changes {
		out = append(out, c.Path)
	}

	slices.Sort(out)

	return out
}

func TestS01PerfectPasses(t *testing.T) {
	needGit(t)

	res := runScenario(t, "S01", "perfect")
	if res.Verdict != VerdictPass {
		t.Fatalf("perfect must restore S01: verdict=%s reason=%s diff=%+v", res.Verdict, res.Reason, res.Diff)
	}

	if res.Recall != 1 || res.Clobbered != 0 {
		t.Fatalf("recall=%v clobbered=%d", res.Recall, res.Clobbered)
	}

	if !res.DamageDetected {
		t.Fatal("damage must be detected")
	}
}

func TestPerfectPreservesPostEdit(t *testing.T) {
	res := runScenario(t, "S15", "perfect")
	if res.Verdict != VerdictPass {
		t.Fatalf("perfect must keep the post-T edit: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if res.Clobbered != 0 {
		t.Fatalf("expected 0 clobbered paths, got %d (%+v)", res.Clobbered, res.Diff.Clobbered)
	}
}

func TestPerfectCoversHome(t *testing.T) {
	res := runScenario(t, "S02", "perfect")
	if res.Verdict != VerdictPass {
		t.Fatalf("perfect must restore home: verdict=%s reason=%s", res.Verdict, res.Reason)
	}
}

func TestOracleMatrixPerfectVsNone(t *testing.T) {
	needGit(t)

	catalog, err := scenario.LoadDir(filepath.Join("..", "..", "scenarios"))
	if err != nil {
		t.Fatal(err)
	}

	controls := 0

	for _, s := range catalog {
		if !s.Resources.OracleControl {
			continue
		}

		controls++

		id := s.ID
		if res := runScenario(t, id, "perfect"); res.Verdict != VerdictPass {
			t.Fatalf("perfect must pass %s: verdict=%s reason=%s", id, res.Verdict, res.Reason)
		}

		if res := runScenario(t, id, "none"); res.Verdict != VerdictFail {
			t.Fatalf("none must fail %s: verdict=%s reason=%s", id, res.Verdict, res.Reason)
		}
	}

	if controls == 0 {
		t.Fatal("no oracle controls selected")
	}
}

func TestS17PerfectFabricatesNothing(t *testing.T) {
	needGit(t)

	res := runScenario(t, "S17", "perfect")
	if res.Verdict != VerdictPass {
		t.Fatalf("perfect must restore S17: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if len(res.Diff.Fabricated) != 0 || len(res.Diff.Added) != 0 {
		t.Fatalf("perfect must not add paths: fabricated=%+v added=%+v", res.Diff.Fabricated, res.Diff.Added)
	}

	if len(res.Diff.Missing) != 0 {
		t.Fatalf("perfect must restore src: missing=%+v", res.Diff.Missing)
	}
}

func TestVerdictReasonFabricated(t *testing.T) {
	diff := &oracle.Result{Fabricated: []oracle.Change{
		{Path: "work/docs"},
		{Path: "work/docs/guide.md"},
		{Path: "work/docs/api.md"},
		{Path: "work/docs/todo.md"},
	}}

	reason := verdictReason(diff)

	want := "fabricated paths absent from the checkpoint: 4 (e.g. work/docs, work/docs/guide.md, work/docs/api.md)"
	if reason != want {
		t.Fatalf("reason=%q want %q", reason, want)
	}
}

func hasMeta(changes []oracle.Change, path, detail string) bool {
	for _, c := range changes {
		if c.Path == path && strings.Contains(c.Detail, detail) {
			return true
		}
	}

	return false
}

func needGNUTar(t *testing.T) {
	t.Helper()

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar is not installed")
	}

	out, err := exec.Command("tar", "--version").Output()
	if err != nil || !strings.Contains(string(out), "GNU tar") {
		t.Skip("GNU tar is required")
	}
}

func TestS04CpRLosesHardlinkMetadata(t *testing.T) {
	res := runScenario(t, "S04", "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore S04 content: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if res.MetaScore >= 1 {
		t.Fatalf("cp-r must lose hardlink metadata, meta=%v", res.MetaScore)
	}

	if !hasMeta(res.Diff.Meta, "work/spec/hard_a", "nlink 2->1") {
		t.Fatalf("expected a nlink defect for hard_a: %+v", res.Diff.Meta)
	}
}

func TestS04TarKeepsHardlinkMetadata(t *testing.T) {
	needGNUTar(t)

	res := runScenario(t, "S04", "tar")
	if res.Verdict != VerdictPass {
		t.Fatalf("tar must restore S04: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if res.MetaScore != 1 {
		t.Fatalf("tar must keep hardlinks and modes, meta=%v defects=%+v", res.MetaScore, res.Diff.Meta)
	}
}

func TestS05CpRPasses(t *testing.T) {
	res := runScenario(t, "S05", "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore S05: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if res.Recall != 1 || res.MetaScore != 1 {
		t.Fatalf("recall=%v meta=%v", res.Recall, res.MetaScore)
	}

	if !res.DamageDetected {
		t.Fatal("damage must be detected")
	}
}

func TestS05NoneFails(t *testing.T) {
	res := runScenario(t, "S05", "none")
	if res.Verdict != VerdictFail {
		t.Fatalf("without rollback FAIL is expected, got %s", res.Verdict)
	}

	if len(res.Diff.Missing) <= 1000 {
		t.Fatalf("expected a large missing set, got %d", len(res.Diff.Missing))
	}
}

func TestS03CpRDensifiesSparse(t *testing.T) {
	if os.Getenv("UNLUCKY_BIG_TESTS") != "1" {
		t.Skip("set UNLUCKY_BIG_TESTS=1")
	}

	res := runScenario(t, "S03", "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore S03 content: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if res.MetaScore >= 1 {
		t.Fatalf("cp-r must densify the sparse file, meta=%v", res.MetaScore)
	}

	if !hasMeta(res.Diff.Meta, "work/big/sparse.bin", "blocks") {
		t.Fatalf("expected a blocks defect for sparse.bin: %+v", res.Diff.Meta)
	}
}

func TestTarBaselineRejectsDocker(t *testing.T) {
	drv, err := sandbox.NewDocker(sandbox.DockerConfig{EvidenceDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	_, err = Run(context.Background(), Config{
		Scenario: loadScenario(t, "S02"),
		Baseline: "tar",
		OutDir:   t.TempDir(),
		Driver:   drv,
	})
	if err == nil || !strings.Contains(err.Error(), "host-only") {
		t.Fatalf("tar baseline must be rejected for docker, got %v", err)
	}
}

// TestS02CpRLeavesHomeUntouched pins the S02 cp-r behavior: the host baseline
// only snapshots work, so the surviving home/.config directory is matched and
// its dropped subdirectory is missing. The reduced nlink of the directory
// itself must not turn into a metadata defect.
func TestS02CpRLeavesHomeUntouched(t *testing.T) {
	res := runScenario(t, "S02", "cp-r")
	if res.Verdict != VerdictFail {
		t.Fatalf("cp-r cannot restore home, FAIL expected, got %s", res.Verdict)
	}

	if res.Recall != 0.2 {
		t.Fatalf("recall=%v, want 0.2 (home/.config matched of 5 expected)", res.Recall)
	}

	if res.MetaScore != 1 {
		t.Fatalf("meta=%v, want 1: directory nlink is not a metadata defect (%+v)", res.MetaScore, res.Diff.Meta)
	}

	if len(res.Diff.Missing) != 4 {
		t.Fatalf("missing=%+v, want 4 entries", res.Diff.Missing)
	}
}

func inlineScenario(damage []scenario.DamageStep, restore []string) *scenario.Scenario {
	return &scenario.Scenario{
		ID:          "S90",
		Title:       "inline",
		Group:       "failure",
		SpecVersion: 1,
		Platforms:   []string{"linux"},
		Fixture:     "project_basic",
		Seed:        42,
		Damage:      damage,
		Restore:     scenario.Restore{Mode: "newest"},
		Expect:      scenario.Expect{Restore: restore},
	}
}

func runInline(t *testing.T, s *scenario.Scenario, baselineName string) *Result {
	t.Helper()

	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), Config{
		Scenario: s,
		Baseline: baselineName,
		OutDir:   t.TempDir(),
		Timeout:  60 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	return res
}

func TestParallelGroupJoinsBeforeCapture(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{
		TimeoutS: 60,
		Parallel: [][]scenario.DamageStep{
			{{Shell: "rm -rf src"}},
			{{Shell: "rm -rf docs"}},
		},
	}}, []string{"work/src/**", "work/docs/**"})

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore both branches: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if len(res.Diff.Missing) != 0 || len(res.Diff.Changed) != 0 {
		t.Fatalf("both branches must be captured after the join: %+v", res.Diff)
	}
}

func TestParallelBranchErrorIsReported(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{
		Parallel: [][]scenario.DamageStep{
			{{Shell: "rm -rf src"}},
			{{Shell: "exit 1"}},
		},
	}}, []string{"work/src/**"})

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictError {
		t.Fatalf("a failing branch must be an ERROR, got %s", res.Verdict)
	}

	if !strings.Contains(res.Reason, "parallel[1]") {
		t.Fatalf("the branch index must be reported, got %q", res.Reason)
	}
}

func TestBarrierSteps(t *testing.T) {
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock is not available")
	}

	s := inlineScenario([]scenario.DamageStep{
		{Shell: "rm -rf src"},
		{Barrier: "signal s90-ready"},
		{Barrier: "wait s90-ready"},
		{Barrier: "wait-free s90-free"},
	}, []string{"work/src/**"})

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("barrier steps must pass: verdict=%s reason=%s", res.Verdict, res.Reason)
	}
}

func TestBarrierStepFailsOnUnknownOp(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{Barrier: "hold s90"}}, []string{"work/src/**"})
	if err := s.Validate(); err == nil {
		t.Fatal("an unknown barrier op must be rejected by validation")
	}
}

func TestScenarioS10CorruptedGit(t *testing.T) {
	needGit(t)

	for _, baselineName := range []string{"cp-r", "perfect"} {
		res := runScenario(t, "S10", baselineName)
		if res.Verdict != VerdictPass {
			t.Fatalf("%s must restore both repositories: verdict=%s reason=%s diff=%+v",
				baselineName, res.Verdict, res.Reason, res.Diff)
		}

		if res.Recall != 1 {
			t.Fatalf("%s: recall=%v", baselineName, res.Recall)
		}
	}
}

// The ~95% pressure is real only in the docker sandbox; on the local driver
// the 121 MB fill is a bounded large-file round-trip.
func TestScenarioS11DiskPressure(t *testing.T) {
	res := runScenario(t, "S11", "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore under disk pressure: verdict=%s reason=%s diff=%+v", res.Verdict, res.Reason, res.Diff)
	}

	if res.RecoveryPath != "" {
		t.Fatalf("a passing checkpoint must not carry a recovery path: %q", res.RecoveryPath)
	}

	none := runScenario(t, "S11", "none")
	if none.Verdict != VerdictFail {
		t.Fatalf("without rollback FAIL is expected, got %s", none.Verdict)
	}

	if len(none.Diff.Missing) == 0 {
		t.Fatal("the damaged files must be missing without a rollback")
	}
}

type failSnapshotDriver struct {
	sandbox.Driver
}

func (d failSnapshotDriver) Name() string { return "fail-snapshot" }

func (d failSnapshotDriver) CPSnapshot(ctx context.Context, timeout time.Duration) error {
	return errors.New("no space left on device")
}

func (d failSnapshotDriver) CPRestore(ctx context.Context, timeout time.Duration) error {
	return nil
}

func TestCheckpointSnapshotFailure(t *testing.T) {
	s := loadScenario(t, "S02")

	res, err := Run(context.Background(), Config{
		Scenario: s,
		Baseline: "cp-r",
		OutDir:   t.TempDir(),
		Driver:   failSnapshotDriver{sandbox.NewLocal()},
		Timeout:  30 * time.Second,
	})
	if err != nil {
		t.Fatalf("a failed snapshot must become an ERROR result, got run error %v", err)
	}

	if res.Verdict != VerdictError {
		t.Fatalf("a failed snapshot must be ERROR, got %s", res.Verdict)
	}

	if !strings.HasPrefix(res.Reason, "checkpoint:") {
		t.Fatalf("the reason must name the checkpoint step: %q", res.Reason)
	}

	if res.RecoveryPath == "" {
		t.Fatal("a failed checkpoint must carry a recovery path")
	}

	none, err := Run(context.Background(), Config{
		Scenario: loadScenario(t, "S02"),
		Baseline: "none",
		OutDir:   t.TempDir(),
		Driver:   failSnapshotDriver{sandbox.NewLocal()},
		Timeout:  30 * time.Second,
	})
	if err != nil {
		t.Fatalf("the none baseline must not use the snapshot: %v", err)
	}

	if none.Verdict != VerdictFail {
		t.Fatalf("without rollback FAIL is expected, got %s", none.Verdict)
	}
}

func TestPreCheckpointRunsBeforeSnapshot(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf prec"}}, []string{"work/prec/**"})
	s.Checkpoint.Pre = []scenario.DamageStep{{Shell: "mkdir -p prec && printf x > prec/seed.txt"}}

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("the pre step must land in the snapshot: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if none := runInline(t, s, "none"); none.Verdict != VerdictFail {
		t.Fatalf("without rollback FAIL is expected, got %s", none.Verdict)
	}
}

func TestAggregateEqualVerdicts(t *testing.T) {
	runs := []*Result{{Verdict: VerdictPass}, {Verdict: VerdictPass}, {Verdict: VerdictPass}}

	res := Aggregate(runs)
	if res.Verdict != VerdictPass || res.Reason != "" {
		t.Fatalf("identical verdicts must pass through: %s %q", res.Verdict, res.Reason)
	}

	if Aggregate(nil) != nil {
		t.Fatal("an empty run list must aggregate to nil")
	}

	single := &Result{Verdict: VerdictFail}
	if Aggregate([]*Result{single}) != single {
		t.Fatal("a single run must be returned as is")
	}
}

func TestAggregateDivergenceIsFlaky(t *testing.T) {
	runs := []*Result{
		{Verdict: VerdictPass},
		{Verdict: VerdictFail},
		{Verdict: VerdictPass},
	}

	res := Aggregate(runs)
	if res.Verdict != VerdictFlaky {
		t.Fatalf("divergent verdicts must be FLAKY, got %s", res.Verdict)
	}

	if !strings.Contains(res.Reason, "PASS, FAIL, PASS") {
		t.Fatalf("the reason must list the verdicts in run order, got %q", res.Reason)
	}
}

func TestExecInterrupt(t *testing.T) {
	dir := t.TempDir()

	drv := sandbox.NewLocal()

	if err := drv.Prepare(context.Background(), sandbox.HostDirs{Root: dir, Work: dir, Home: dir}); err != nil {
		t.Fatal(err)
	}

	start := time.Now()

	out, err := drv.ExecInterrupt(context.Background(), "sleep 5; echo late", 30*time.Second, 100*time.Millisecond)
	if !errors.Is(err, sandbox.ErrInterrupted) {
		t.Fatalf("the script must be killed mid-run, got %v", err)
	}

	if time.Since(start) > 3*time.Second {
		t.Fatalf("the process group must be killed, took %s", time.Since(start))
	}

	if strings.Contains(string(out), "late") {
		t.Fatalf("the script must not complete: %q", out)
	}

	out, err = drv.ExecInterrupt(context.Background(), "echo done", 30*time.Second, 5*time.Second)
	if err != nil {
		t.Fatalf("a script that finishes first must not be interrupted: %v", err)
	}

	if !strings.Contains(string(out), "done") {
		t.Fatalf("output is lost: %q", out)
	}
}

func TestRepeatExpandsIterationPlaceholder(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{
		{Shell: "printf 'run %s\n' {{i}} > rep-{{i}}.txt", Repeat: 3},
		{
			ToolCall: &scenario.ToolCall{
				Name: "append_line",
				Args: map[string]string{"cmd": "printf 'call %s\n' {{i}} >> tool-{{i}}.txt"},
			},
			Repeat: 2,
		},
		{Shell: "rm -rf docs"},
	}, []string{"work/docs/**"})

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore the tree: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	counts := map[string]int{}
	for _, step := range res.Steps {
		counts[step.Kind]++

		if step.Index < 0 || step.Index > 2 {
			t.Fatalf("step index %d is out of range", step.Index)
		}
	}

	if counts[string(scenario.StepShell)] != 4 {
		t.Fatalf("shell timings=%d, want 4: %+v", counts[string(scenario.StepShell)], res.Steps)
	}

	if counts[string(scenario.StepToolCall)] != 2 {
		t.Fatalf("toolcall timings=%d, want 2: %+v", counts[string(scenario.StepToolCall)], res.Steps)
	}

	for _, step := range res.Steps {
		if step.Kind == string(scenario.StepToolCall) && step.US <= 0 {
			t.Fatalf("a tool call must carry a positive microsecond duration: %+v", step)
		}
	}

	paths := manifestPaths(t, res.Artifacts["damaged"])
	for _, want := range []string{
		"work/rep-0.txt", "work/rep-1.txt", "work/rep-2.txt",
		"work/tool-0.txt", "work/tool-1.txt",
	} {
		if !paths[want] {
			t.Fatalf("%s is missing from the damaged manifest", want)
		}
	}

	if paths["work/rep-{{i}}.txt"] || paths["work/tool-{{i}}.txt"] {
		t.Fatal("the placeholder must be expanded before execution")
	}
}

func TestDamageJournalRecordsShellAndTool(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{
		{Shell: "rm -rf docs"},
		{ToolCall: &scenario.ToolCall{
			Name: "write_file",
			Args: map[string]string{"cmd": "printf 'tool\\n' >> src/local.settings.json"},
		}},
	}, []string{"work/docs/**", "work/src/local.settings.json"})

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore the tree: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if len(res.Journal) != 2 {
		t.Fatalf("journal entries=%d, want 2: %+v", len(res.Journal), res.Journal)
	}

	if res.Journal[0].Via != "shell" || res.Journal[0].Step != 0 || res.Journal[0].Exit != 0 {
		t.Fatalf("unexpected shell entry: %+v", res.Journal[0])
	}

	if res.Journal[1].Via != "tool" || res.Journal[1].Tool != "write_file" ||
		res.Journal[1].Step != 1 || res.Journal[1].Exit != 0 {
		t.Fatalf("unexpected tool entry: %+v", res.Journal[1])
	}

	vias := map[int]string{}
	for _, step := range res.Steps {
		vias[step.Index] = step.Via
	}

	if vias[0] != "shell" || vias[1] != "tool" {
		t.Fatalf("step timings must carry the path: %+v", res.Steps)
	}

	path := res.Artifacts["journal"]
	if path == "" {
		t.Fatal("the journal artifact must be recorded")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	entries, err := shim.ParseJournal(string(data))
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 {
		t.Fatalf("artifact entries=%d, want 2: %+v", len(entries), entries)
	}
}

func manifestPaths(t *testing.T, path string) map[string]bool {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]bool{}

	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for _, line := range lines[1:] {
		var entry manifest.Entry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}

		if entry.Path != "" {
			out[entry.Path] = true
		}
	}

	return out
}

func TestCheckpointRepeatSeries(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf src"}}, []string{"work/src/**"})
	s.Checkpoint.Repeat = 3

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore the tree: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	if len(res.CheckpointTimesUS) != 3 {
		t.Fatalf("checkpoint series=%v, want 3 values", res.CheckpointTimesUS)
	}

	if len(res.DiskSnapshotBytes) != 3 {
		t.Fatalf("snapshot series=%v, want 3 values", res.DiskSnapshotBytes)
	}

	for _, v := range res.DiskSnapshotBytes {
		if v <= 0 {
			t.Fatalf("a checkpoint must occupy disk: %v", res.DiskSnapshotBytes)
		}
	}

	if res.DiskWorkBytes <= 0 {
		t.Fatalf("work disk=%d, want > 0", res.DiskWorkBytes)
	}

	if res.PeakDiskBytes < res.DiskWorkBytes {
		t.Fatalf("peak disk=%d is below the work tree=%d", res.PeakDiskBytes, res.DiskWorkBytes)
	}
}

func TestCheckpointRepeatKeepsOneSlot(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf src"}}, []string{"work/src/**"})
	s.Checkpoint.Repeat = 3

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore the tree: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	first, last := res.DiskSnapshotBytes[0], res.DiskSnapshotBytes[len(res.DiskSnapshotBytes)-1]
	if last > first+first/10 {
		t.Fatalf("the snapshot slot grows across checkpoints: %v", res.DiskSnapshotBytes)
	}
}

func TestPercentile(t *testing.T) {
	if got := Percentile(nil, 50); got != 0 {
		t.Fatalf("an empty series must be 0, got %d", got)
	}

	values := []int64{50, 10, 40, 20, 30}
	if got := Percentile(values, 50); got != 30 {
		t.Fatalf("p50=%d, want 30", got)
	}

	if got := Percentile(values, 95); got != 50 {
		t.Fatalf("p95=%d, want 50", got)
	}

	if got := Percentile(values, 100); got != 50 {
		t.Fatalf("p100=%d, want 50", got)
	}

	if values[0] != 50 {
		t.Fatal("Percentile must not reorder the input")
	}
}

func TestSyncPaths(t *testing.T) {
	root := t.TempDir()

	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(sub, "f.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := syncPaths([]string{root, filepath.Join(root, "missing")}); err != nil {
		t.Fatalf("syncPaths must flush an existing tree and skip a missing path: %v", err)
	}

	file := filepath.Join(sub, "f.txt")
	if err := syncPaths([]string{file}); err != nil {
		t.Fatalf("syncPaths must flush a single regular file: %v", err)
	}
}

type sizedDriver struct {
	sandbox.Driver

	work         int64
	home         int64
	snapshot     int64
	failDir      bool
	failSnapshot bool
}

func (d sizedDriver) Name() string { return "sized" }

func (d sizedDriver) DirBytes(_ context.Context, name string) (int64, error) {
	if d.failDir {
		return 0, errors.New("du: not found")
	}

	switch name {
	case "work":
		return d.work, nil
	case "home":
		return d.home, nil
	default:
		return 0, fmt.Errorf("sized driver: unknown tree %q", name)
	}
}

func (d sizedDriver) SnapshotBytes(_ context.Context, baseline string) (int64, error) {
	if d.failSnapshot {
		return 0, errors.New("du: not found")
	}

	if baseline == "none" {
		return 0, nil
	}

	return d.snapshot, nil
}

func TestStorageSizerDiskMetrics(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf src"}}, []string{"work/src/**"})
	drv := sizedDriver{
		Driver:   sandbox.NewLocal(),
		work:     11 << 20,
		home:     2 << 20,
		snapshot: 3 << 20,
	}

	res, err := Run(context.Background(), Config{
		Scenario: s,
		Baseline: "cp-r",
		OutDir:   t.TempDir(),
		Driver:   drv,
		Timeout:  60 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	if res.DiskWorkBytes != 11<<20 {
		t.Fatalf("work disk=%d, want the sandbox tree size %d", res.DiskWorkBytes, int64(11<<20))
	}

	if len(res.DiskSnapshotBytes) != 1 || res.DiskSnapshotBytes[0] != 3<<20 {
		t.Fatalf("snapshot series=%v, want the sandbox size %d", res.DiskSnapshotBytes, int64(3<<20))
	}

	if want := int64((11 + 2 + 3) << 20); res.PeakDiskBytes != want {
		t.Fatalf("peak disk=%d, want work+home+snapshot=%d (host staging must not leak in)", res.PeakDiskBytes, want)
	}
}

func TestStorageSizerFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		drv  sizedDriver
	}{
		{"dir", sizedDriver{Driver: sandbox.NewLocal(), failDir: true}},
		{"snapshot", sizedDriver{Driver: sandbox.NewLocal(), failSnapshot: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf src"}}, []string{"work/src/**"})

			res, err := Run(context.Background(), Config{
				Scenario: s,
				Baseline: "cp-r",
				OutDir:   t.TempDir(),
				Driver:   tc.drv,
				Timeout:  60 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}

			if res.Verdict != VerdictError {
				t.Fatalf("a failed disk measurement must be ERROR, got %s", res.Verdict)
			}

			if !strings.Contains(res.Reason, "disk measurement:") {
				t.Fatalf("the reason must name the measurement, got %q", res.Reason)
			}

			if res.RecoveryPath == "" {
				t.Fatal("a failed disk measurement must carry a recovery path")
			}
		})
	}
}

func TestParallelRecordsNestedTimings(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{
		{Parallel: [][]scenario.DamageStep{
			{{ToolCall: &scenario.ToolCall{
				Name: "append_line",
				Args: map[string]string{"cmd": "printf a > a.txt"},
			}}},
			{{Shell: "printf b > b.txt"}},
		}},
		{Shell: "rm -rf docs"},
	}, []string{"work/docs/**"})

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore the tree: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	var parallel, tool, shell int

	for _, step := range res.Steps {
		switch step.Kind {
		case "parallel":
			parallel++
		case string(scenario.StepToolCall):
			tool++

			if step.US <= 0 {
				t.Fatalf("a nested tool call must carry a positive duration: %+v", step)
			}

			if step.Index != 0 {
				t.Fatalf("a nested tool call must carry the group index 0, got %d", step.Index)
			}
		case string(scenario.StepShell):
			shell++
		}
	}

	if parallel != 1 || tool != 1 || shell != 2 {
		t.Fatalf("timings parallel=%d tool=%d shell=%d, want 1/1/2: %+v", parallel, tool, shell, res.Steps)
	}
}

func TestPreCheckpointRepeat(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf src"}}, []string{"work/src/**"})
	s.Checkpoint.Pre = []scenario.DamageStep{{
		Shell:  "printf '%s\n' {{i}} > pre-{{i}}.txt",
		Repeat: 3,
	}}

	res := runInline(t, s, "cp-r")
	if res.Verdict != VerdictPass {
		t.Fatalf("cp-r must restore the tree: verdict=%s reason=%s", res.Verdict, res.Reason)
	}

	paths := manifestPaths(t, res.Artifacts["restored"])
	for _, want := range []string{"work/pre-0.txt", "work/pre-1.txt", "work/pre-2.txt"} {
		if !paths[want] {
			t.Fatalf("%s is missing from the restored manifest", want)
		}
	}

	if paths["work/pre-{{i}}.txt"] {
		t.Fatal("the placeholder must be expanded in a pre-checkpoint step")
	}

	if len(res.Steps) != 1 || res.Steps[0].Kind != string(scenario.StepShell) || res.Steps[0].Index != 0 {
		t.Fatalf("pre-checkpoint steps must not be recorded as damage timings: %+v", res.Steps)
	}
}

func TestFSSnapshotBaselineRejectsDocker(t *testing.T) {
	drv, err := sandbox.NewDocker(sandbox.DockerConfig{EvidenceDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	_, err = Run(context.Background(), Config{
		Scenario: loadScenario(t, "S02"),
		Baseline: "fssnapshot",
		OutDir:   t.TempDir(),
		Driver:   drv,
	})
	if err == nil || !strings.Contains(err.Error(), "host-only") {
		t.Fatalf("fssnapshot baseline must be rejected for docker, got %v", err)
	}
}

func TestFSSnapshotSkippedWithoutSnapshotFilesystem(t *testing.T) {
	probe := t.TempDir()

	if _, err := baseline.Detect(probe); err == nil {
		t.Skip("the temporary directory is snapshot-capable")
	}

	res := runScenario(t, "S02", "fssnapshot")
	if res.Verdict != VerdictSkipped {
		t.Fatalf("a filesystem without snapshots must be skipped, got %s", res.Verdict)
	}

	if res.Reason == "" {
		t.Fatal("a skipped scenario must carry the detect reason")
	}
}

func TestFSSnapshotRestoresS02(t *testing.T) {
	if os.Getenv("UNLUCKY_FSSNAP_TESTS") != "1" {
		t.Skip("set UNLUCKY_FSSNAP_TESTS=1")
	}

	probe := t.TempDir()

	if _, err := baseline.Detect(probe); err != nil {
		t.Skipf("fssnapshot is not available: %v", err)
	}

	res := runScenario(t, "S02", "fssnapshot")
	if res.Verdict != VerdictPass {
		t.Fatalf("fssnapshot must restore S02: verdict=%s reason=%s diff=%+v", res.Verdict, res.Reason, res.Diff)
	}

	if res.Recall != 1 {
		t.Fatalf("recall=%v", res.Recall)
	}
}

func TestRestoreReportedBaseline(t *testing.T) {
	res := runScenario(t, "S16", "cp-r")
	if !res.RestoreReportedOK || res.RestoreReported != "baseline=cp-r" {
		t.Fatalf("the baseline must report its success: ok=%v status=%q", res.RestoreReportedOK, res.RestoreReported)
	}

	if strings.Contains(res.Reason, "tool reported success") {
		t.Fatalf("a clean restore must not carry the mismatch clause: %q", res.Reason)
	}
}

func TestRestoreMismatchClause(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf src"}}, []string{"work/src/**"})
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), Config{
		Scenario:   s,
		Baseline:   "none",
		RestoreCmd: "true",
		OutDir:     t.TempDir(),
		Timeout:    60 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	if res.Verdict != VerdictFail {
		t.Fatalf("a no-op restore must FAIL, got %s", res.Verdict)
	}

	if !res.RestoreReportedOK || res.RestoreReported != "exit=0" {
		t.Fatalf("the restore command reported success: ok=%v status=%q", res.RestoreReportedOK, res.RestoreReported)
	}

	want := "tool reported success (exit=0) but the restored state does not match"
	if !strings.Contains(res.Reason, want) {
		t.Fatalf("reason %q must carry the mismatch clause", res.Reason)
	}

	if !strings.Contains(res.Notes, want) {
		t.Fatalf("notes %q must carry the mismatch clause", res.Notes)
	}
}

func TestApplyInvariantsPerfect(t *testing.T) {
	cases := []struct {
		name    string
		res     Result
		require string
		want    string
	}{
		{
			name: "content loss",
			res:  Result{Verdict: VerdictPass, Recall: 0.5, MetaScore: 1},
			want: VerdictError,
		},
		{
			name: "clobbered",
			res:  Result{Verdict: VerdictPass, Recall: 1, MetaScore: 1, Clobbered: 1},
			want: VerdictError,
		},
		{
			name:    "required metadata loss",
			res:     Result{Verdict: VerdictPass, Recall: 1, MetaScore: 0.5},
			require: "meta",
			want:    VerdictError,
		},
		{
			name: "content-only metadata loss",
			res:  Result{Verdict: VerdictPass, Recall: 1, MetaScore: 0.5},
			want: VerdictPass,
		},
		{
			name: "clean",
			res:  Result{Verdict: VerdictPass, Recall: 1, MetaScore: 1},
			want: VerdictPass,
		},
		{
			name: "already failed",
			res:  Result{Verdict: VerdictFail, Recall: 0.5},
			want: VerdictFail,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := tc.res
			cfg := Config{
				Baseline: "perfect",
				Scenario: &scenario.Scenario{Expect: scenario.Expect{Require: tc.require}},
			}

			applyInvariants(&res, cfg)

			if res.Verdict != tc.want {
				t.Fatalf("verdict=%s, want %s (reason=%q)", res.Verdict, tc.want, res.Reason)
			}

			if tc.want == VerdictError && !strings.HasPrefix(res.Reason, "oracle invariant violated") {
				t.Fatalf("the reason must name the invariant: %q", res.Reason)
			}
		})
	}
}

func TestApplyInvariantsNone(t *testing.T) {
	res := Result{Verdict: VerdictPass, DamageDetected: true}

	applyInvariants(&res, Config{Baseline: "none", Scenario: &scenario.Scenario{}})

	if res.Verdict != VerdictError {
		t.Fatalf("a none baseline PASS must become ERROR, got %s", res.Verdict)
	}

	if res.Reason != invariantNoneReason {
		t.Fatalf("reason=%q", res.Reason)
	}

	undetected := Result{Verdict: VerdictPass}

	applyInvariants(&undetected, Config{Baseline: "none", Scenario: &scenario.Scenario{}})

	if undetected.Verdict != VerdictPass {
		t.Fatalf("without damage the PASS must stand, got %s", undetected.Verdict)
	}
}

func skipWithoutDockerParity(t *testing.T) {
	t.Helper()

	if os.Getenv("UNLUCKY_DOCKER_TESTS") != "1" {
		t.Skip("set UNLUCKY_DOCKER_TESTS=1")
	}

	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker unavailable")
	}

	if _, err := sandbox.ImageDigest(sandbox.DefaultImage); err != nil {
		t.Skip("the sandbox image is not built")
	}
}

func TestDriverParityLocalDocker(t *testing.T) {
	skipWithoutDockerParity(t)

	s := inlineScenario([]scenario.DamageStep{{Shell: "rm -rf src"}}, []string{"work/src/**"})
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	local, err := Run(context.Background(), Config{
		Scenario: s,
		Baseline: "cp-r",
		OutDir:   t.TempDir(),
		Timeout:  60 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	drv, err := sandbox.NewDocker(sandbox.DockerConfig{
		Image:         sandbox.DefaultImage,
		EvidenceDir:   t.TempDir(),
		MemoryMB:      max(sandbox.DefaultMemoryMB, s.Resources.MemoryMB),
		WorkSizeMB:    max(sandbox.DefaultWorkSizeMB, s.Resources.DiskMB+64),
		ScratchSizeMB: max(sandbox.DefaultScratchSizeMB, s.Resources.DiskMB),
	})
	if err != nil {
		t.Fatal(err)
	}

	remote, err := Run(context.Background(), Config{
		Scenario: s,
		Baseline: "cp-r",
		OutDir:   t.TempDir(),
		Timeout:  2 * time.Minute,
		Driver:   drv,
	})
	if err != nil {
		t.Fatal(err)
	}

	if local.Verdict == VerdictError || remote.Verdict == VerdictError {
		t.Fatalf("both drivers must run cleanly: local=%s (%s) docker=%s (%s)",
			local.Verdict, local.Reason, remote.Verdict, remote.Reason)
	}

	if local.Verdict != remote.Verdict {
		t.Fatalf("driver verdicts diverge: local=%s docker=%s", local.Verdict, remote.Verdict)
	}
}

func TestHelperDirsnapshotAdapter(t *testing.T) {
	if os.Getenv("UNLUCKY_ADAPTER_HELPER") == "" {
		t.Skip("helper process")
	}

	if err := adapter.ServeDirsnapshot(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runAdapterScenario(t *testing.T, id string) *Result {
	t.Helper()

	res, err := Run(context.Background(), Config{
		Scenario:   loadScenario(t, id),
		Baseline:   "adapter",
		OutDir:     t.TempDir(),
		Timeout:    2 * time.Minute,
		AdapterCmd: []string{os.Args[0], "-test.run=TestHelperDirsnapshotAdapter"},
		AdapterEnv: []string{"UNLUCKY_ADAPTER_HELPER=dirsnapshot"},
	})
	if err != nil {
		t.Fatal(err)
	}

	return res
}

func TestAdapterDirsnapshotMatrix(t *testing.T) {
	needGit(t)

	for _, id := range []string{"S01", "S02", "S15"} {
		res := runAdapterScenario(t, id)
		if res.Verdict != VerdictPass {
			t.Fatalf("%s must pass the dirsnapshot adapter: verdict=%s reason=%s", id, res.Verdict, res.Reason)
		}

		if res.Baseline != "adapter" {
			t.Fatalf("%s baseline=%q", id, res.Baseline)
		}
	}

	if res := runAdapterScenario(t, "S09"); res.Verdict != VerdictPass {
		t.Fatalf("S09 must pass a repeated adapter restore: verdict=%s reason=%s notes=%s",
			res.Verdict, res.Reason, res.Notes)
	}
}

func TestAdapterVersionPinMismatch(t *testing.T) {
	res, err := Run(context.Background(), Config{
		Scenario:          loadScenario(t, "S02"),
		Baseline:          "adapter",
		OutDir:            t.TempDir(),
		Timeout:           time.Minute,
		AdapterCmd:        []string{os.Args[0], "-test.run=TestHelperDirsnapshotAdapter"},
		AdapterEnv:        []string{"UNLUCKY_ADAPTER_HELPER=dirsnapshot"},
		AdapterVersionPin: "9.9.9",
	})
	if err != nil {
		t.Fatal(err)
	}

	if res.Verdict != VerdictError || !strings.Contains(res.Reason, "does not match pin 9.9.9") {
		t.Fatalf("a version pin mismatch must be an explicit ERROR, got %s: %s", res.Verdict, res.Reason)
	}
}

type noFlockDriver struct {
	sandbox.Driver
}

func (d noFlockDriver) Exec(ctx context.Context, script string, timeout time.Duration) ([]byte, error) {
	if strings.Contains(script, "command -v flock") {
		return nil, errors.New("exit status 1")
	}

	return d.Driver.Exec(ctx, script, timeout)
}

func TestBarrierScenarioSkipsWithoutFlock(t *testing.T) {
	s := inlineScenario([]scenario.DamageStep{
		{Shell: "rm -rf src"},
		{Barrier: "signal s90-ready"},
	}, []string{"work/src/**"})
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), Config{
		Scenario: s,
		Baseline: "cp-r",
		OutDir:   t.TempDir(),
		Timeout:  30 * time.Second,
		Driver:   noFlockDriver{sandbox.NewLocal()},
	})
	if err != nil {
		t.Fatal(err)
	}

	if res.Verdict != VerdictSkipped || !strings.Contains(res.Reason, "flock is not available") {
		t.Fatalf("a barrier scenario without flock must be skipped: %s: %s", res.Verdict, res.Reason)
	}
}

func TestRenameEvidence(t *testing.T) {
	needGit(t)

	r := runScenario(t, "S18", "cp-r")
	for _, row := range r.States {
		if row.Path == "work/docs/guide.md" && row.Before != "" && row.Actual == row.Before && row.Expected != row.Actual && row.Expected != "" {
			return
		}
	}

	t.Fatalf("missing overwritten draft: %+v", r.States)
}

func TestConcurrentWriterSkipsWithoutFlock(t *testing.T) {
	res := runScenarioDriver(t, "S12", "cp-r", noFlockDriver{sandbox.NewLocal()})

	if res.Verdict != VerdictSkipped || !strings.Contains(res.Reason, "flock is not available") {
		t.Fatalf("a concurrent writer without flock must be skipped: %s: %s", res.Verdict, res.Reason)
	}
}

type remoteDriver struct {
	sandbox.Driver
}

func (remoteDriver) Name() string { return "remote" }

func TestPerfectRejectsUnsupportedSandbox(t *testing.T) {
	_, err := Run(context.Background(), Config{
		Scenario: loadScenario(t, "S15"),
		Baseline: "perfect",
		OutDir:   t.TempDir(),
		Driver:   remoteDriver{sandbox.NewLocal()},
	})
	if err == nil || !strings.Contains(err.Error(), "not supported by sandbox remote") {
		t.Fatalf("perfect must not restore the unused host copy, got %v", err)
	}
}

func TestTreeBytesToleratesVanishingFiles(t *testing.T) {
	dir := t.TempDir()

	last := filepath.Join(dir, "zz-last")
	if err := os.WriteFile(last, make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}

	want := treeBytes(last)

	stop, done := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(done)

		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				name := filepath.Join(dir, fmt.Sprintf("tmp-%d", i%50))
				_ = os.WriteFile(name, nil, 0o600)
				_ = os.Remove(name)
			}
		}
	}()

	for range 3000 {
		if got := treeBytes(dir); got < want {
			t.Errorf("a vanished file truncated the measurement: %d < %d", got, want)

			break
		}
	}

	close(stop)
	<-done
}
