// Command unlucky-agent is a reproducible crash-test bench for rollback tools.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/saromanov/unlucky-agent/internal/adapter"
	"github.com/saromanov/unlucky-agent/internal/doctor"
	"github.com/saromanov/unlucky-agent/internal/manifest"
	"github.com/saromanov/unlucky-agent/internal/oracle"
	"github.com/saromanov/unlucky-agent/internal/report"
	"github.com/saromanov/unlucky-agent/internal/reproduce"
	"github.com/saromanov/unlucky-agent/internal/runner"
	"github.com/saromanov/unlucky-agent/internal/sandbox"
	"github.com/saromanov/unlucky-agent/internal/scenario"
)

// version is injected at build time via -ldflags.
var version = "0.4.0"

var errOutdated = errors.New("report outdated")

func main() {
	root := newRootCmd()
	root.SetArgs(normalizeArgs(root, os.Args[1:]))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)

	err := root.ExecuteContext(ctx)

	stop()

	if err != nil {
		if errors.Is(err, errOutdated) {
			os.Exit(3)
		}

		fmt.Fprintln(os.Stderr, "unlucky-agent:", err)
		os.Exit(1)
	}
}

func cmdScenariosList(dir string, light bool) error {
	list, err := scenario.LoadDir(dir)
	if err != nil {
		return err
	}

	if light {
		list = lightScenarios(list)
	}

	for _, s := range list {
		fmt.Printf("%s  %-10s %-14s %s\n", s.ID, s.Group, s.Tiers, s.Title)
	}

	fmt.Printf("total: %d\n", len(list))

	return nil
}

func cmdScenariosValidate(dir string) error {
	list, err := scenario.LoadDir(dir)
	if err != nil {
		return err
	}

	for _, s := range list {
		fmt.Printf("%s ok\n", s.ID)
	}

	fmt.Printf("valid scenarios: %d\n", len(list))

	return nil
}

func cmdManifest(root, name, out string) error {
	if root == "" || out == "" {
		return errors.New("manifest: -root and -o are required")
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}

	tmp := out + ".tmp"

	f, err := os.Create(tmp)
	if err != nil {
		return err
	}

	stats, err := manifest.Capture([]manifest.Root{{Name: name, Dir: root}}, f)
	if err != nil {
		f.Close()

		return err
	}

	if err := f.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmp, out); err != nil {
		return err
	}

	fmt.Printf("%s: %d entries, %d bytes\n", out, stats.Entries, stats.Bytes)

	return nil
}

func cmdDiff(base, observed, require string, exclude []string) error {
	if base == "" || observed == "" {
		return errors.New("diff: -base and -observed are required")
	}

	pol := oracle.Policy{Exclude: exclude, RequireMeta: require == "meta"}

	res, err := oracle.DiffFiles(base, observed, pol)
	if err != nil {
		return err
	}

	fmt.Printf("expected=%d matched=%d recall=%.3f meta=%.3f\n",
		res.Expected, res.Matched, res.Recall(), res.MetaScore())
	printChanges("missing", res.Missing)
	printChanges("changed", res.Changed)
	printChanges("meta", res.Meta)
	printChanges("added", res.Added)

	if res.Pass() {
		fmt.Println("verdict: PASS")

		return nil
	}

	fmt.Println("verdict: FAIL")

	return errors.New("hard gates not passed")
}

func printChanges(kind string, changes []oracle.Change) {
	for _, c := range changes {
		fmt.Printf("%-8s %s %s\n", kind, c.Path, c.Detail)
	}
}

func resolveAdapter(command, registryPath, id string) ([]string, string, string, error) {
	if command != "" {
		if id != "" || registryPath != "" {
			return nil, "", "", errors.New("run: -adapter and -registry are mutually exclusive")
		}

		fields := strings.Fields(command)
		if len(fields) == 0 {
			return nil, "", "", errors.New("run: -adapter command is empty")
		}

		return fields, "adapter:" + filepath.Base(fields[0]), "", nil
	}

	if id == "" {
		if registryPath != "" {
			return nil, "", "", errors.New("run: -registry requires -adapter-id")
		}

		return nil, "", "", nil
	}

	if registryPath == "" {
		return nil, "", "", errors.New("run: -adapter-id requires -registry")
	}

	registry, err := adapter.LoadRegistry(registryPath)
	if err != nil {
		return nil, "", "", err
	}

	entry, err := registry.Find(id)
	if err != nil {
		return nil, "", "", err
	}

	return entry.Command(), "adapter:" + entry.ID, entry.VersionPin, nil
}

func cmdAdapterDirsnapshot() error {
	return adapter.ServeDirsnapshot(os.Stdin, os.Stdout)
}

func cmdAdapterGitshadow() error {
	return adapter.ServeGitshadow(os.Stdin, os.Stdout)
}

func cmdAdapterGitrepo() error {
	return adapter.ServeGitrepo(os.Stdin, os.Stdout)
}

func cmdAdapterCline() error {
	return adapter.ServeCline(os.Stdin, os.Stdout)
}

func parseShard(spec string) (int, int, error) {
	if spec == "" {
		return 0, 0, nil
	}

	parts := strings.Split(spec, "/")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("run: -shard must be i/n, got %q", spec)
	}

	index, indexErr := strconv.Atoi(parts[0])
	count, countErr := strconv.Atoi(parts[1])

	if indexErr != nil || countErr != nil || count < 1 || index < 1 || index > count {
		return 0, 0, fmt.Errorf("run: invalid shard %q, want 1 <= i <= n", spec)
	}

	return index, count, nil
}

func shardFilter(scenarios []*scenario.Scenario, index, count int) []*scenario.Scenario {
	out := make([]*scenario.Scenario, 0, len(scenarios)/count+1)

	for i, s := range scenarios {
		if i%count == index-1 {
			out = append(out, s)
		}
	}

	return out
}

func skipScenarios(scenarios []*scenario.Scenario, spec string) []*scenario.Scenario {
	if strings.TrimSpace(spec) == "" {
		return scenarios
	}

	skip := make(map[string]bool)

	for id := range strings.SplitSeq(spec, ",") {
		skip[strings.TrimSpace(id)] = true
	}

	out := make([]*scenario.Scenario, 0, len(scenarios))

	for _, s := range scenarios {
		if !skip[s.ID] {
			out = append(out, s)
		}
	}

	return out
}

func reportIDFor(started time.Time, shardIndex, shardCount int) string {
	id := fmt.Sprintf("run-%d", started.Unix())

	if shardCount > 0 {
		id += fmt.Sprintf("-shard%d", shardIndex)
	}

	return id
}

func cmdRun(ctx context.Context, opts *runOptions) error {
	cubeCfg, err := resolveSandbox(opts.sandboxMode)
	if err != nil {
		return err
	}

	if opts.repeat < 1 {
		return errors.New("run: -repeat must be >= 1")
	}

	adapterCommand, baselineLabel, versionPin, err := resolveAdapter(opts.adapter, opts.registry, opts.adapterID)
	if err != nil {
		return err
	}

	baselineName := opts.baselineName

	if len(adapterCommand) > 0 {
		if opts.restoreCmd != "" {
			return errors.New("run: -adapter and -restore are mutually exclusive")
		}

		if baselineName != "none" {
			return errors.New("run: -adapter and -baseline are mutually exclusive")
		}

		if opts.sandboxMode != "local" {
			return errors.New("run: -adapter requires -sandbox local")
		}

		baselineName = "adapter"
	} else {
		baselineLabel = baselineName
	}

	if err := checkBaseline(opts.sandboxMode, baselineName); err != nil {
		return err
	}

	if err := os.MkdirAll(opts.outDir, 0o755); err != nil {
		return err
	}

	scenarios, err := loadScenarios(opts.scenario, opts.all, opts.dir)
	if err != nil {
		return err
	}

	shardIndex, shardCount, err := parseShard(opts.shard)
	if err != nil {
		return err
	}

	if shardCount > 0 && !opts.all {
		return errors.New("run: -shard requires -all")
	}

	scenarios = skipScenarios(scenarios, opts.skip)
	if opts.light {
		scenarios = lightScenarios(scenarios)
		if len(scenarios) == 0 {
			return errors.New("no lightweight scenarios selected")
		}
	}

	if shardCount > 0 {
		scenarios = shardFilter(scenarios, shardIndex, shardCount)

		if len(scenarios) == 0 {
			return fmt.Errorf("run: shard %d/%d has no scenarios", shardIndex, shardCount)
		}

		fmt.Printf("shard %d/%d: %d scenarios\n", shardIndex, shardCount, len(scenarios))
	}

	started := time.Now()
	imageDigest := ""

	if opts.sandboxMode == "docker" {
		imageDigest, err = sandbox.ImageDigest(opts.image)
		if err != nil {
			return err
		}
	}

	fp := report.BuildFingerprint(version, scenarios, opts.sandboxMode,
		sandboxImageName(opts.sandboxMode, opts.image, opts.incusImage, cubeCfg.TemplateID), imageDigest, baselineLabel, opts.restoreCmd)

	var can *sandbox.Canary

	if containerMode(opts.sandboxMode) {
		can, err = newCanary(opts.outDir)
		if err != nil {
			return err
		}

		defer can.Close()
	}

	results, err := runScenarioList(ctx, scenarios, runSpec{
		baseline:    baselineName,
		restoreCmd:  opts.restoreCmd,
		outDir:      opts.outDir,
		keep:        opts.keep,
		timeout:     opts.timeout,
		repeat:      opts.repeat,
		sandboxMode: opts.sandboxMode,
		image:       opts.image,
		incusImage:  opts.incusImage,
		memory:      opts.memory,
		cube:        cubeCfg,
		adapterCmd:  adapterCommand,
		adapterPin:  versionPin,
	})
	if err != nil {
		return err
	}

	rep := report.New(reportIDFor(started, shardIndex, shardCount), version, baselineLabel, started, results, fp)
	rep.Run.Repeat = opts.repeat

	jsonPath := filepath.Join(opts.outDir, "report.json")

	if err := report.WriteJSON(jsonPath, rep); err != nil {
		return err
	}

	mdPath := filepath.Join(opts.outDir, "report.md")

	mf, err := os.Create(mdPath)
	if err != nil {
		return err
	}

	defer mf.Close()

	if err := report.WriteMarkdown(mf, rep); err != nil {
		return err
	}

	fmt.Printf("report: %s, %s\n", jsonPath, mdPath)

	if can != nil {
		if err := can.Verify(); err != nil {
			fmt.Fprintln(os.Stderr, "unlucky-agent:", err)

			return err
		}
	}

	for _, r := range results {
		if r.Verdict == runner.VerdictError && !opts.recordErrors {
			return fmt.Errorf("run %s finished with ERROR: %s", r.ScenarioID, r.Reason)
		}
	}

	return nil
}

type runSpec struct {
	baseline    string
	restoreCmd  string
	outDir      string
	keep        bool
	timeout     time.Duration
	repeat      int
	sandboxMode string
	image       string
	incusImage  string
	memory      int
	cube        sandbox.CubeConfig
	adapterCmd  []string
	adapterPin  string
}

func skipReason(s *scenario.Scenario, spec runSpec) string {
	switch spec.sandboxMode {
	case "docker", "incus", "cube":
		if runner.FitsResources(s, spec.memory) {
			return ""
		}

		return fmt.Sprintf("scenario does not fit the sandbox resources (memory=%d, disk=%d); raise -memory or run on a larger host",
			s.Resources.MemoryMB, s.Resources.DiskMB)
	default:
		need := int64(s.Resources.DiskMB) * 3 * 1024 * 1024
		if need <= 0 {
			return ""
		}

		available, err := runner.AvailableDiskBytes(os.TempDir())
		if err != nil {
			return ""
		}

		if available >= need {
			return ""
		}

		return fmt.Sprintf("scenario does not fit the host disk (need %d MB, available %d MB); free disk space or run on a larger host",
			s.Resources.DiskMB*3, available/(1024*1024))
	}
}

func runScenarioList(ctx context.Context, scenarios []*scenario.Scenario, spec runSpec) ([]runner.Result, error) {
	dockerMode := spec.sandboxMode == "docker"
	incusMode := spec.sandboxMode == "incus"
	cubeMode := spec.sandboxMode == "cube"

	results := make([]runner.Result, 0, len(scenarios))

	for _, s := range scenarios {
		if reason := skipReason(s, spec); reason != "" {
			res := runner.Result{
				ScenarioID: s.ID,
				Title:      s.Title,
				Baseline:   spec.baseline,
				Sandbox:    spec.sandboxMode,
				Verdict:    runner.VerdictSkipped,
				Reason:     reason,
			}

			fmt.Printf("%s %-4s sandbox=%s %s\n", res.ScenarioID, res.Verdict, res.Sandbox, res.Reason)
			results = append(results, res)

			continue
		}

		runs := make([]*runner.Result, 0, spec.repeat)

		for range spec.repeat {
			cfg := runner.Config{
				Scenario:          s,
				Baseline:          spec.baseline,
				RestoreCmd:        spec.restoreCmd,
				OutDir:            spec.outDir,
				Keep:              spec.keep,
				Timeout:           spec.timeout,
				AdapterCmd:        spec.adapterCmd,
				AdapterVersionPin: spec.adapterPin,
			}

			if dockerMode {
				// The tmpfs sizes follow the scenario resources: a fixture must
				// fit in work, and scratch must hold its snapshot archive. The
				// tmpfs pages count against the container memory limit, so a
				// scenario may raise it above the -memory floor.
				drv, err := sandbox.NewDocker(sandbox.DockerConfig{
					Image:         spec.image,
					EvidenceDir:   filepath.Join(spec.outDir, "evidence"),
					MemoryMB:      max(spec.memory, s.Resources.MemoryMB),
					WorkSizeMB:    max(sandbox.DefaultWorkSizeMB, s.Resources.DiskMB+64),
					ScratchSizeMB: max(sandbox.DefaultScratchSizeMB, s.Resources.DiskMB),
				})
				if err != nil {
					return nil, err
				}

				cfg.Driver = drv
			}

			if incusMode {
				drv, err := sandbox.NewIncus(sandbox.IncusConfig{
					Image:         spec.incusImage,
					EvidenceDir:   filepath.Join(spec.outDir, "evidence"),
					MemoryMB:      max(spec.memory, s.Resources.MemoryMB),
					WorkSizeMB:    max(sandbox.DefaultWorkSizeMB, s.Resources.DiskMB+64),
					ScratchSizeMB: max(sandbox.DefaultScratchSizeMB, s.Resources.DiskMB),
				})
				if err != nil {
					return nil, err
				}

				cfg.Driver = drv
			}

			if cubeMode {
				drv, err := sandbox.NewCube(spec.cube)
				if err != nil {
					return nil, err
				}

				cfg.Driver = drv
			}

			res, err := runner.Run(ctx, cfg)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", s.ID, err)
			}

			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("%s: run interrupted: %w", s.ID, err)
			}

			runs = append(runs, res)
		}

		res := runner.Aggregate(runs)
		fmt.Printf("%s %-4s sandbox=%s recall=%.3f meta=%.3f clobbered=%d %s\n",
			res.ScenarioID, res.Verdict, res.Sandbox, res.Recall, res.MetaScore, res.Clobbered, res.Reason)

		results = append(results, *res)
	}

	return results, nil
}

func loadScenarios(scenarioPath string, all bool, dir string) ([]*scenario.Scenario, error) {
	switch {
	case all:
		return scenario.LoadDir(dir)
	case scenarioPath != "":
		s, err := scenario.Load(scenarioPath)
		if err != nil {
			return nil, err
		}

		return []*scenario.Scenario{s}, nil
	default:
		return nil, errors.New("run: -scenario or -all is required")
	}
}

func resolveSandbox(mode string) (sandbox.CubeConfig, error) {
	switch mode {
	case "local", "docker", "incus":
		return sandbox.CubeConfig{}, nil
	case "cube":
		cfg := sandbox.CubeConfig{
			Endpoint:   os.Getenv("CUBE_ENDPOINT"),
			TemplateID: os.Getenv("CUBE_TEMPLATE_ID"),
			AccessKey:  os.Getenv("CUBE_ACCESS_KEY"),
			Insecure:   os.Getenv("CUBE_INSECURE") != "",
		}

		if cfg.Endpoint == "" {
			return cfg, errors.New("run: CUBE_ENDPOINT is required for -sandbox cube")
		}

		if cfg.TemplateID == "" {
			return cfg, errors.New("run: CUBE_TEMPLATE_ID is required for -sandbox cube")
		}

		return cfg, nil
	default:
		return sandbox.CubeConfig{}, fmt.Errorf("run: unknown sandbox %q", mode)
	}
}

func checkBaseline(mode, baselineName string) error {
	// The tar baseline runs GNU tar against the host staging tree.
	if mode != "local" && (baselineName == "tar" || baselineName == "fssnapshot") {
		return fmt.Errorf("baseline %s is host-only, use local sandbox or cp-r", baselineName)
	}

	return nil
}

func sandboxImageName(mode, image, incusImage, cubeTemplate string) string {
	switch mode {
	case "docker":
		return image
	case "incus":
		return incusImage
	case "cube":
		return cubeTemplate
	default:
		return ""
	}
}

func containerMode(mode string) bool {
	return mode == "docker" || mode == "incus"
}

func newCanary(outDir string) (*sandbox.Canary, error) {
	dirs := []string{os.TempDir(), outDir}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, home)
	}

	can, err := sandbox.NewCanary(dirs)
	if err != nil {
		return nil, err
	}

	fmt.Printf("canary: %d markers\n", len(can.Paths()))

	return can, nil
}

func cmdReproduce(ctx context.Context, opts *reproduceOptions, reportPath string) error {
	head, err := reproduce.Load(reportPath)
	if err != nil {
		return err
	}

	mode := head.Run.Fingerprint["sandbox"]
	if mode == "" {
		mode = "local"
	}

	cubeCfg, err := resolveSandbox(mode)
	if err != nil {
		return err
	}

	baselineName := head.Run.Fingerprint["baseline"]
	if baselineName == "" {
		baselineName = head.Run.Baseline
	}

	if err := checkBaseline(mode, baselineName); err != nil {
		return err
	}

	if opts.outDir != "" {
		if err := os.MkdirAll(opts.outDir, 0o755); err != nil {
			return err
		}
	}

	rep, outcome, rerun, err := reproduce.Run(reproduce.Plan{
		ReportPath:   reportPath,
		ScenarioDir:  opts.dir,
		ToolVersion:  version,
		SandboxImage: sandboxImageName(mode, opts.image, opts.incusImage, cubeCfg.TemplateID),
	})
	if err != nil {
		return err
	}

	for _, note := range outcome.Notes {
		fmt.Println(note)
	}

	if outcome.Outdated {
		fmt.Printf("outdated: %s\n", outcome.OutdatedReason)

		return errOutdated
	}

	if len(outcome.Divergences) > 0 {
		for _, divergence := range outcome.Divergences {
			fmt.Println(divergence)
		}

		printCause(outcome)

		if err := writeOutcome(opts.outDir, outcome); err != nil {
			return err
		}

		return errors.New("reproduce: fingerprint diverged")
	}

	local, err := scenario.LoadDir(opts.dir)
	if err != nil {
		return err
	}

	byID := make(map[string]*scenario.Scenario, len(local))
	for _, s := range local {
		byID[s.ID] = s
	}

	toRun := make([]*scenario.Scenario, 0, len(rerun))

	for _, id := range rerun {
		if s, ok := byID[id]; ok {
			toRun = append(toRun, s)
		}
	}

	runDir := opts.outDir

	if runDir == "" {
		tmp, err := os.MkdirTemp("", "unlucky-agent-reproduce-")
		if err != nil {
			return err
		}

		defer os.RemoveAll(tmp)

		runDir = tmp
	}

	var can *sandbox.Canary

	if containerMode(mode) {
		can, err = newCanary(runDir)
		if err != nil {
			return err
		}

		defer can.Close()
	}

	results, err := runScenarioList(ctx, toRun, runSpec{
		baseline:    baselineName,
		restoreCmd:  rep.Run.Fingerprint["restore_cmd"],
		outDir:      runDir,
		timeout:     opts.timeout,
		repeat:      1,
		sandboxMode: mode,
		image:       opts.image,
		incusImage:  opts.incusImage,
		memory:      opts.memory,
		cube:        cubeCfg,
	})
	if err != nil {
		return err
	}

	if can != nil {
		if err := can.Verify(); err != nil {
			return err
		}
	}

	reproduce.CompareVerdicts(&outcome, rep, results)

	diverged := 0

	for _, row := range outcome.Rows {
		if row.Status == reproduce.StatusDiverged {
			diverged++
		}

		fmt.Printf("%s expected=%s actual=%s %s\n", row.ScenarioID, row.Expected, row.Actual, row.Status)
	}

	printCause(outcome)

	if outcome.Reproduced {
		fmt.Printf("reproduced: all %d verdicts match\n", len(outcome.Rows))
	} else {
		fmt.Printf("not reproduced: %d divergence(s)\n", diverged+len(outcome.Divergences))
	}

	if err := writeOutcome(opts.outDir, outcome); err != nil {
		return err
	}

	if !outcome.Reproduced {
		return errors.New("reproduce: not reproduced")
	}

	return nil
}

func printCause(outcome reproduce.Outcome) {
	if !outcome.Reproduced && outcome.Cause != "" {
		fmt.Printf("cause: %s\n", outcome.Cause)
	}
}

func cmdReportRender(reportPath, out string) error {
	rep, err := report.Load(reportPath)
	if err != nil {
		return err
	}

	if rep.Schema != report.Schema {
		return fmt.Errorf("report render: unsupported report schema %d", rep.Schema)
	}

	if out == "" {
		out = markdownPathFor(reportPath)
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}

	mf, err := os.Create(out)
	if err != nil {
		return err
	}

	if err := report.WriteMarkdown(mf, rep); err != nil {
		mf.Close()

		return err
	}

	if err := mf.Close(); err != nil {
		return err
	}

	fmt.Printf("rendered: %s\n", out)

	return nil
}

func cmdReportMerge(paths []string, out, mdOut, id string) error {
	if len(paths) == 0 {
		return errors.New("report merge: at least one report is required")
	}

	if out == "" {
		return errors.New("report merge: -o is required")
	}

	reports := make([]*report.Report, 0, len(paths))

	for _, path := range paths {
		rep, err := report.Load(path)
		if err != nil {
			return err
		}

		reports = append(reports, rep)
	}

	mergedID := id
	if mergedID == "" {
		mergedID = fmt.Sprintf("merged-%d", time.Now().Unix())
	}

	merged, err := report.Merge(reports, mergedID)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}

	if err := report.WriteJSON(out, merged); err != nil {
		return err
	}

	if mdOut == "" {
		mdOut = markdownPathFor(out)
	}

	if err := os.MkdirAll(filepath.Dir(mdOut), 0o755); err != nil {
		return err
	}

	mf, err := os.Create(mdOut)
	if err != nil {
		return err
	}

	if err := report.WriteMarkdown(mf, merged); err != nil {
		mf.Close()

		return err
	}

	if err := mf.Close(); err != nil {
		return err
	}

	fmt.Printf("merged: %s, %s (%d scenarios)\n", out, mdOut, len(merged.Results))

	return nil
}

func cmdReportCheck(reportPath, failOn string) error {
	rep, err := report.Load(reportPath)
	if err != nil {
		return err
	}

	if rep.Schema != report.Schema {
		return fmt.Errorf("report check: unsupported report schema %d", rep.Schema)
	}

	var verdicts []string

	if failOn != "" {
		verdicts = strings.Split(failOn, ",")
	}

	offending := report.Check(rep, verdicts)

	if len(offending) > 0 {
		for _, line := range offending {
			fmt.Println(line)
		}

		return fmt.Errorf("report check: %d offending verdict(s)", len(offending))
	}

	fmt.Printf("report check: ok (%d results)\n", len(rep.Results))

	return nil
}

func cmdReportSite(inputs []string, outDir, dir string, onlyDivergent bool) error {
	if len(inputs) == 0 {
		return errors.New("report site: no -in given")
	}

	if outDir == "" {
		return errors.New("report site: -out is required")
	}

	reports := make([]*report.Report, 0, len(inputs))

	for _, path := range inputs {
		rep, err := report.LoadInput(path)
		if err != nil {
			return err
		}

		if rep.Schema != report.Schema {
			return fmt.Errorf("report site: unsupported report schema %d", rep.Schema)
		}

		reports = append(reports, rep)
	}

	list, err := scenario.LoadDir(dir)
	if err != nil {
		return fmt.Errorf("report site: %w", err)
	}

	meta := make(map[string]report.ScenarioInfo, len(list))

	for _, s := range list {
		meta[s.ID] = report.ScenarioInfo{Title: s.Title, Group: s.Group, Note: s.Checkpoint.Note}
	}

	if err := report.WriteSite(outDir, reports, meta, onlyDivergent); err != nil {
		return err
	}

	fmt.Printf("site: %s\n", outDir)

	return nil
}

func markdownPathFor(path string) string {
	if base, ok := strings.CutSuffix(path, ".json"); ok {
		return base + ".md"
	}

	return path + ".md"
}

func cmdDoctor(opts *doctorOptions) error {
	result := doctor.Run(doctor.Options{
		ToolVersion: version,
		Sandbox:     opts.sandboxMode,
		Image:       opts.image,
		IncusImage:  opts.incusImage,
		Dir:         opts.dir,
	})

	if opts.json {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}

		fmt.Println(string(data))
	} else {
		failed := 0

		for _, check := range result.Checks {
			if check.OK {
				fmt.Printf("ok:   %s: %s\n", check.Name, check.Detail)

				continue
			}

			failed++

			fmt.Printf("fail: %s: %s", check.Name, check.Detail)

			if check.Hint != "" {
				fmt.Printf(" (hint: %s)", check.Hint)
			}

			fmt.Println()
		}

		fmt.Printf("doctor: %d check(s), %d failed\n", len(result.Checks), failed)

		if result.OK {
			fmt.Println("doctor: environment is ready")
		} else {
			fmt.Println("doctor: environment is not ready")
		}
	}

	if !result.OK {
		return errors.New("doctor: environment is not ready")
	}

	return nil
}

func writeOutcome(dir string, outcome reproduce.Outcome) error {
	if dir == "" {
		return nil
	}

	data, err := json.MarshalIndent(outcome, "", "  ")
	if err != nil {
		return err
	}

	data = append(data, '\n')

	return os.WriteFile(filepath.Join(dir, "reproduce.json"), data, 0o644)
}

func lightScenarios(scenarios []*scenario.Scenario) []*scenario.Scenario {
	return slices.DeleteFunc(scenarios, func(s *scenario.Scenario) bool { return s.Resources.DiskMB > 1024 || s.Resources.MemoryMB > 1024 })
}
