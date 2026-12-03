// Command unlucky-agent is a reproducible crash-test bench for rollback tools.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/saromanov/unlucky-agent/internal/adapter"
	"github.com/saromanov/unlucky-agent/internal/baseline"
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
var version = "0.1.0-dev"

var errOutdated = errors.New("report outdated")

func main() {
	err := run(os.Args[1:])
	if err == nil {
		return
	}

	if errors.Is(err, errOutdated) {
		os.Exit(3)
	}

	fmt.Fprintln(os.Stderr, "unlucky-agent:", err)
	os.Exit(1)
}

func run(args []string) error {
	if len(args) == 0 {
		usage()

		return errors.New("no command given")
	}

	switch args[0] {
	case "version":
		fmt.Println(version)

		return nil
	case "scenarios":
		return cmdScenarios(args[1:])
	case "manifest":
		return cmdManifest(args[1:])
	case "diff":
		return cmdDiff(args[1:])
	case "run":
		return cmdRun(args[1:])
	case "reproduce":
		return cmdReproduce(args[1:])
	case "doctor":
		return cmdDoctor(args[1:])
	case "adapter":
		return cmdAdapter(args[1:])
	case "baselines":
		fmt.Println(strings.Join(baseline.Names(), "\n"))

		return nil
	case "help", "-h", "--help":
		usage()

		return nil
	default:
		usage()

		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `unlucky-agent is a crash-test bench for rollback tools

  unlucky-agent scenarios list|validate [-dir scenarios]
  unlucky-agent baselines
  unlucky-agent manifest -root DIR [-name work] -o out.jsonl
  unlucky-agent diff -base a.jsonl -observed b.jsonl [-exclude glob]... [-require meta]
  unlucky-agent run -scenario scenarios/S02.yaml -baseline cp-r -out out/
  unlucky-agent run -scenario scenarios/S13.yaml -baseline cp-r -repeat 5 -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox docker -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox incus -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox cube -out out/
  unlucky-agent reproduce out/report.json -dir scenarios -out out/
  unlucky-agent doctor [-sandbox local|docker|incus|cube] [-json]
  unlucky-agent adapter dirsnapshot
  unlucky-agent run -scenario scenarios/S02.yaml -adapter '<command>' -out out/
  unlucky-agent version
`)
}

func cmdScenarios(args []string) error {
	if len(args) == 0 {
		return errors.New("scenarios: expected subcommand list or validate")
	}

	fs := flag.NewFlagSet("scenarios", flag.ExitOnError)

	dir := fs.String("dir", "scenarios", "scenario directory")

	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	list, err := scenario.LoadDir(*dir)
	if err != nil {
		return err
	}

	switch args[0] {
	case "list":
		for _, s := range list {
			fmt.Printf("%s  %-10s %-14s %s\n", s.ID, s.Group, s.Tiers, s.Title)
		}

		fmt.Printf("total: %d\n", len(list))

		return nil
	case "validate":
		for _, s := range list {
			fmt.Printf("%s ok\n", s.ID)
		}

		fmt.Printf("valid scenarios: %d\n", len(list))

		return nil
	default:
		return fmt.Errorf("scenarios: unknown subcommand %q", args[0])
	}
}

func cmdManifest(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ExitOnError)
	root := fs.String("root", "", "tree root")
	name := fs.String("name", "work", "root name in the manifest")

	out := fs.String("o", "", "output file")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if *root == "" || *out == "" {
		return errors.New("manifest: -root and -o are required")
	}

	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}

	tmp := *out + ".tmp"

	f, err := os.Create(tmp)
	if err != nil {
		return err
	}

	stats, err := manifest.Capture([]manifest.Root{{Name: *name, Dir: *root}}, f)
	if err != nil {
		f.Close()

		return err
	}

	if err := f.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmp, *out); err != nil {
		return err
	}

	fmt.Printf("%s: %d entries, %d bytes\n", *out, stats.Entries, stats.Bytes)

	return nil
}

type globList []string

func (g *globList) String() string { return strings.Join(*g, ",") }
func (g *globList) Set(v string) error {
	*g = append(*g, v)

	return nil
}

func cmdDiff(args []string) error {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	base := fs.String("base", "", "expected-state manifest")
	obs := fs.String("observed", "", "observed-state manifest")
	require := fs.String("require", "content", "content or meta")

	var exclude globList

	fs.Var(&exclude, "exclude", "exclusion glob (repeatable)")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if *base == "" || *obs == "" {
		return errors.New("diff: -base and -observed are required")
	}

	pol := oracle.Policy{Exclude: exclude, RequireMeta: *require == "meta"}

	res, err := oracle.DiffFiles(*base, *obs, pol)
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

func cmdAdapter(args []string) error {
	if len(args) == 0 || args[0] != "dirsnapshot" {
		return errors.New("adapter: expected the dirsnapshot subcommand")
	}

	return adapter.ServeDirsnapshot(os.Stdin, os.Stdout)
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	scenarioPath := fs.String("scenario", "", "scenario file")
	baselineName := fs.String("baseline", "none", "baseline: none, cp-r, tar, fssnapshot or perfect")
	outDir := fs.String("out", "out", "output directory")
	restoreCmd := fs.String("restore", "", "restore command; overrides the baseline")
	keep := fs.Bool("keep", false, "keep the temporary directory")
	timeout := fs.Duration("timeout", 5*time.Minute, "per-step timeout")
	repeat := fs.Int("repeat", 1, "consecutive runs per scenario; divergent verdicts become FLAKY")
	all := fs.Bool("all", false, "run every scenario from -dir")
	dir := fs.String("dir", "scenarios", "scenario directory for -all")
	sandboxMode := fs.String("sandbox", "local", "sandbox driver: local, docker, incus or cube")
	image := fs.String("image", sandbox.DefaultImage, "sandbox image (docker driver)")
	incusImage := fs.String("incus-image", sandbox.DefaultIncusImage, "sandbox image (incus driver)")
	adapterCmd := fs.String("adapter", "", "adapter command; replaces -baseline and -restore")
	registryPath := fs.String("registry", "", "adapter registry file")
	adapterID := fs.String("adapter-id", "", "adapter id from the registry")

	memory := fs.Int("memory", sandbox.DefaultMemoryMB, "sandbox memory floor in MB (container drivers, scenarios may raise it)")

	if err := fs.Parse(args); err != nil {
		return err
	}

	cubeCfg, err := resolveSandbox(*sandboxMode)
	if err != nil {
		return err
	}

	if *repeat < 1 {
		return errors.New("run: -repeat must be >= 1")
	}

	adapterCommand, baselineLabel, versionPin, err := resolveAdapter(*adapterCmd, *registryPath, *adapterID)
	if err != nil {
		return err
	}

	if len(adapterCommand) > 0 {
		if *restoreCmd != "" {
			return errors.New("run: -adapter and -restore are mutually exclusive")
		}

		if *baselineName != "none" {
			return errors.New("run: -adapter and -baseline are mutually exclusive")
		}

		if *sandboxMode != "local" {
			return errors.New("run: -adapter requires -sandbox local")
		}

		*baselineName = "adapter"
	} else {
		baselineLabel = *baselineName
	}

	if err := checkBaseline(*sandboxMode, *baselineName); err != nil {
		return err
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}

	scenarios, err := loadScenarios(*scenarioPath, *all, *dir)
	if err != nil {
		return err
	}

	started := time.Now()
	imageDigest := ""

	if *sandboxMode == "docker" {
		imageDigest, err = sandbox.ImageDigest(*image)
		if err != nil {
			return err
		}
	}

	fp := report.BuildFingerprint(version, scenarios, *sandboxMode,
		sandboxImageName(*sandboxMode, *image, *incusImage, cubeCfg.TemplateID), imageDigest, baselineLabel, *restoreCmd)

	var can *sandbox.Canary

	if containerMode(*sandboxMode) {
		can, err = newCanary(*outDir)
		if err != nil {
			return err
		}

		defer can.Close()
	}

	results, err := runScenarioList(scenarios, runSpec{
		baseline:    *baselineName,
		restoreCmd:  *restoreCmd,
		outDir:      *outDir,
		keep:        *keep,
		timeout:     *timeout,
		repeat:      *repeat,
		sandboxMode: *sandboxMode,
		image:       *image,
		incusImage:  *incusImage,
		memory:      *memory,
		cube:        cubeCfg,
		adapterCmd:  adapterCommand,
		adapterPin:  versionPin,
	})
	if err != nil {
		return err
	}

	rep := report.New(fmt.Sprintf("run-%d", started.Unix()), version, baselineLabel, started, results, fp)

	jsonPath := filepath.Join(*outDir, "report.json")

	if err := report.WriteJSON(jsonPath, rep); err != nil {
		return err
	}

	mdPath := filepath.Join(*outDir, "report.md")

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
		if r.Verdict == runner.VerdictError {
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

func runScenarioList(scenarios []*scenario.Scenario, spec runSpec) ([]runner.Result, error) {
	dockerMode := spec.sandboxMode == "docker"
	incusMode := spec.sandboxMode == "incus"
	cubeMode := spec.sandboxMode == "cube"

	results := make([]runner.Result, 0, len(scenarios))

	for _, s := range scenarios {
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

			res, err := runner.Run(context.Background(), cfg)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", s.ID, err)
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

func cmdReproduce(args []string) error {
	fs := flag.NewFlagSet("reproduce", flag.ExitOnError)
	dir := fs.String("dir", "scenarios", "scenario directory")
	outDir := fs.String("out", "", "output directory")
	image := fs.String("image", sandbox.DefaultImage, "sandbox image (docker driver)")
	incusImage := fs.String("incus-image", sandbox.DefaultIncusImage, "sandbox image (incus driver)")
	memory := fs.Int("memory", sandbox.DefaultMemoryMB, "sandbox memory floor in MB (container drivers)")
	timeout := fs.Duration("timeout", 5*time.Minute, "per-step timeout")

	var reportPath string

	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		reportPath = args[0]
		args = args[1:]
	}

	if err := fs.Parse(args); err != nil {
		return err
	}

	if reportPath == "" && fs.NArg() > 0 {
		reportPath = fs.Arg(0)
	}

	if reportPath == "" {
		return errors.New("reproduce: report path is required")
	}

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

	if *outDir != "" {
		if err := os.MkdirAll(*outDir, 0o755); err != nil {
			return err
		}
	}

	rep, outcome, rerun, err := reproduce.Run(reproduce.Plan{
		ReportPath:   reportPath,
		ScenarioDir:  *dir,
		ToolVersion:  version,
		SandboxImage: sandboxImageName(mode, *image, *incusImage, cubeCfg.TemplateID),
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

		if err := writeOutcome(*outDir, outcome); err != nil {
			return err
		}

		return errors.New("reproduce: fingerprint diverged")
	}

	local, err := scenario.LoadDir(*dir)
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

	runDir := *outDir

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

	results, err := runScenarioList(toRun, runSpec{
		baseline:    baselineName,
		restoreCmd:  rep.Run.Fingerprint["restore_cmd"],
		outDir:      runDir,
		timeout:     *timeout,
		repeat:      1,
		sandboxMode: mode,
		image:       *image,
		incusImage:  *incusImage,
		memory:      *memory,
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

	if err := writeOutcome(*outDir, outcome); err != nil {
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

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	sandboxMode := fs.String("sandbox", "local", "sandbox driver: local, docker, incus or cube")
	image := fs.String("image", sandbox.DefaultImage, "sandbox image (docker driver)")
	incusImage := fs.String("incus-image", sandbox.DefaultIncusImage, "sandbox image (incus driver)")
	dir := fs.String("dir", "scenarios", "scenario directory")
	jsonOut := fs.Bool("json", false, "print the result as JSON")

	if err := fs.Parse(args); err != nil {
		return err
	}

	result := doctor.Run(doctor.Options{
		ToolVersion: version,
		Sandbox:     *sandboxMode,
		Image:       *image,
		IncusImage:  *incusImage,
		Dir:         *dir,
	})

	if *jsonOut {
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
