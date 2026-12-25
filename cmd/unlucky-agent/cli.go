package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/saromanov/unlucky-agent/internal/baseline"
	"github.com/saromanov/unlucky-agent/internal/sandbox"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const rootLong = `unlucky-agent is a crash-test bench for rollback tools

  unlucky-agent scenarios list|validate [-dir scenarios]
  unlucky-agent baselines
  unlucky-agent demo [--compare]
  unlucky-agent explain out/report.json
  unlucky-agent manifest -root DIR [-name work] -o out.jsonl
  unlucky-agent diff -base a.jsonl -observed b.jsonl [-exclude glob]... [-require meta]
  unlucky-agent run -scenario scenarios/S02.yaml -baseline cp-r -out out/
  unlucky-agent run -scenario scenarios/S07.yaml -baseline cp-r -repeat 5 -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox docker -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox incus -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox cube -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -shard 1/3 -out out/shard1
  unlucky-agent report diff previous.json current.json [--strict]
  unlucky-agent report render out/report.json [-o report.md]
  unlucky-agent report merge out/shard1/report.json out/shard2/report.json -o out/merged.json
  unlucky-agent report check out/report.json [-fail-on FLAKY,ERROR]
  unlucky-agent report site -in out/cp-r -out site/
  unlucky-agent reproduce out/report.json -dir scenarios -out out/
  unlucky-agent doctor [-sandbox local|docker|incus|cube] [-json]
  unlucky-agent adapter dirsnapshot
  unlucky-agent run -scenario scenarios/S02.yaml -adapter '<command>' -out out/
  unlucky-agent version`

type runOptions struct {
	recordErrors bool
	light        bool
	scenario     string
	baselineName string
	outDir       string
	restoreCmd   string
	keep         bool
	timeout      time.Duration
	repeat       int
	all          bool
	dir          string
	sandboxMode  string
	image        string
	incusImage   string
	adapter      string
	registry     string
	adapterID    string
	shard        string
	skip         string
	memory       int
}

type reproduceOptions struct {
	dir        string
	outDir     string
	image      string
	incusImage string
	memory     int
	timeout    time.Duration
}

type doctorOptions struct {
	sandboxMode string
	image       string
	incusImage  string
	dir         string
	json        bool
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "unlucky-agent",
		Short:         "A reproducible crash-test bench for rollback tools",
		Long:          rootLong,
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	root.AddCommand(
		newDemoCmd(),
		newExplainCmd(),
		newVersionCmd(),
		newScenariosCmd(),
		newBaselinesCmd(),
		newManifestCmd(),
		newDiffCmd(),
		newRunCmd(),
		newReproduceCmd(),
		newDoctorCmd(),
		newReportCmd(),
		newAdapterCmd(),
	)

	return root
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run: func(*cobra.Command, []string) {
			fmt.Println(version)
		},
	}
}

func newBaselinesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "baselines",
		Short: "List the reference baselines",
		Args:  cobra.NoArgs,
		Run: func(*cobra.Command, []string) {
			fmt.Println(strings.Join(baseline.Names(), "\n"))
		},
	}
}

func newScenariosCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scenarios",
		Short: "List or validate the scenario catalog",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("scenarios: expected subcommand list or validate")
		},
	}

	dir := "scenarios"

	var light bool

	list := &cobra.Command{
		Use:   "list",
		Short: "List the scenarios",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdScenariosList(dir, light)
		},
	}
	list.Flags().StringVar(&dir, "dir", "scenarios", "scenario directory")
	list.Flags().BoolVar(&light, "light", false, "list only lightweight scenarios")

	validate := &cobra.Command{
		Use:   "validate",
		Short: "Validate the scenarios",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdScenariosValidate(dir)
		},
	}
	validate.Flags().StringVar(&dir, "dir", "scenarios", "scenario directory")

	cmd.AddCommand(list, validate)

	return cmd
}

func newManifestCmd() *cobra.Command {
	var root, name, out string

	cmd := &cobra.Command{
		Use:   "manifest",
		Short: "Capture a file-level manifest of a tree",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdManifest(root, name, out)
		},
	}

	cmd.Flags().StringVar(&root, "root", "", "tree root")
	cmd.Flags().StringVar(&name, "name", "work", "root name in the manifest")
	cmd.Flags().StringVarP(&out, "o", "o", "", "output file")

	return cmd
}

func newDiffCmd() *cobra.Command {
	var base, observed, require string

	var exclude []string

	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Diff two manifests",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdDiff(base, observed, require, exclude)
		},
	}

	cmd.Flags().StringVar(&base, "base", "", "expected-state manifest")
	cmd.Flags().StringVar(&observed, "observed", "", "observed-state manifest")
	cmd.Flags().StringVar(&require, "require", "content", "content or meta")
	cmd.Flags().StringArrayVar(&exclude, "exclude", nil, "exclusion glob (repeatable)")

	return cmd
}

func newRunCmd() *cobra.Command {
	opts := &runOptions{}

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the scenario matrix",
		Long: `Run the scenario matrix against a baseline, an adapter or a custom restore command.

  unlucky-agent run -scenario scenarios/S02.yaml -baseline cp-r -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox docker -out out/
  unlucky-agent run -all -dir scenarios -baseline cp-r -shard 1/3 -out out/shard1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmdRun(cmd.Context(), opts)
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.scenario, "scenario", "", "scenario file")
	flags.StringVar(&opts.baselineName, "baseline", "none", "baseline: none, cp-r, tar, fssnapshot or perfect")
	flags.StringVar(&opts.outDir, "out", "out", "output directory")
	flags.StringVar(&opts.restoreCmd, "restore", "", "restore command; overrides the baseline")
	flags.BoolVar(&opts.keep, "keep", false, "keep the temporary directory")
	flags.DurationVar(&opts.timeout, "timeout", 5*time.Minute, "per-step timeout")
	flags.IntVar(&opts.repeat, "repeat", 5, "consecutive runs per scenario; divergent verdicts become FLAKY")
	flags.BoolVar(&opts.all, "all", false, "run every scenario from -dir")
	flags.BoolVar(&opts.light, "light", false, "omit scenarios requesting more than 1 GiB of disk or memory")
	flags.BoolVar(&opts.recordErrors, "record-errors", false, "retain per-case ERROR verdicts without failing a completed run")
	flags.StringVar(&opts.dir, "dir", "scenarios", "scenario directory for -all")
	flags.StringVar(&opts.sandboxMode, "sandbox", "local", "sandbox driver: local, docker, incus or cube")
	flags.StringVar(&opts.image, "image", sandbox.DefaultImage, "sandbox image (docker driver)")
	flags.StringVar(&opts.incusImage, "incus-image", sandbox.DefaultIncusImage, "sandbox image (incus driver)")
	flags.StringVar(&opts.adapter, "adapter", "", "adapter command; replaces -baseline and -restore")
	flags.StringVar(&opts.registry, "registry", "", "adapter registry file")
	flags.StringVar(&opts.adapterID, "adapter-id", "", "adapter id from the registry")
	flags.StringVar(&opts.shard, "shard", "", "run shard i/n of the scenario matrix (requires -all)")
	flags.StringVar(&opts.skip, "skip", "", "comma-separated scenario ids to skip")
	flags.IntVar(&opts.memory, "memory", sandbox.DefaultMemoryMB,
		"sandbox memory floor in MB (container drivers, scenarios may raise it)")

	return cmd
}

func newReproduceCmd() *cobra.Command {
	opts := &reproduceOptions{}

	cmd := &cobra.Command{
		Use:   "reproduce <report.json>",
		Short: "Rerun a recorded matrix and compare verdicts",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errors.New("reproduce: report path is required")
			}

			return cmdReproduce(cmd.Context(), opts, args[0])
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.dir, "dir", "scenarios", "scenario directory")
	flags.StringVar(&opts.outDir, "out", "", "output directory")
	flags.StringVar(&opts.image, "image", sandbox.DefaultImage, "sandbox image (docker driver)")
	flags.StringVar(&opts.incusImage, "incus-image", sandbox.DefaultIncusImage, "sandbox image (incus driver)")
	flags.IntVar(&opts.memory, "memory", sandbox.DefaultMemoryMB, "sandbox memory floor in MB (container drivers)")
	flags.DurationVar(&opts.timeout, "timeout", 5*time.Minute, "per-step timeout")

	return cmd
}

func newDoctorCmd() *cobra.Command {
	opts := &doctorOptions{}

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the host environment before a run",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdDoctor(opts)
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.sandboxMode, "sandbox", "local", "sandbox driver: local, docker, incus or cube")
	flags.StringVar(&opts.image, "image", sandbox.DefaultImage, "sandbox image (docker driver)")
	flags.StringVar(&opts.incusImage, "incus-image", sandbox.DefaultIncusImage, "sandbox image (incus driver)")
	flags.StringVar(&opts.dir, "dir", "scenarios", "scenario directory")
	flags.BoolVar(&opts.json, "json", false, "print the result as JSON")

	return cmd
}

func newReportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Render, merge, check or publish reports",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("report: expected subcommand render, merge, check or site")
		},
	}

	cmd.AddCommand(newCompareCmd(), newReportRenderCmd(), newReportMergeCmd(), newReportCheckCmd(), newReportSiteCmd())

	return cmd
}

func newReportRenderCmd() *cobra.Command {
	var out string

	cmd := &cobra.Command{
		Use:   "render <report.json>",
		Short: "Re-render the Markdown report from JSON",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errors.New("report render: report path is required")
			}

			return cmdReportRender(args[0], out)
		},
	}

	cmd.Flags().StringVarP(&out, "o", "o", "", "markdown output path")

	return cmd
}

func newReportMergeCmd() *cobra.Command {
	var out, mdOut, id string

	cmd := &cobra.Command{
		Use:   "merge <report.json>...",
		Short: "Merge shard reports into one",
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			return cmdReportMerge(args, out, mdOut, id)
		},
	}

	flags := cmd.Flags()
	flags.StringVarP(&out, "o", "o", "", "merged JSON output path")
	flags.StringVar(&mdOut, "md", "", "merged Markdown output path")
	flags.StringVar(&id, "id", "", "merged report id")

	return cmd
}

func newReportCheckCmd() *cobra.Command {
	var failOn string

	cmd := &cobra.Command{
		Use:   "check <report.json>",
		Short: "Fail on verdicts that must not appear",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errors.New("report check: report path is required")
			}

			return cmdReportCheck(args[0], failOn)
		},
	}

	cmd.Flags().StringVar(&failOn, "fail-on", "FLAKY,ERROR", "comma-separated verdicts that fail the check")

	return cmd
}

func newReportSiteCmd() *cobra.Command {
	var in []string

	var out, dir string

	var onlyDivergent bool

	cmd := &cobra.Command{
		Use:   "site",
		Short: "Render the static leaderboard site",
		Long: `Render a static HTML leaderboard and writeup from several reports.

  unlucky-agent report site -in out/cp-r -out site/`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdReportSite(in, out, dir, onlyDivergent)
		},
	}

	flags := cmd.Flags()
	flags.StringArrayVar(&in, "in", nil, "report directory or report.json (repeatable)")
	flags.StringVar(&out, "out", "site", "output directory")
	flags.StringVar(&dir, "dir", "scenarios", "scenario directory")
	flags.BoolVar(&onlyDivergent, "only-divergent", false, "show only scenarios whose measured verdicts diverge")

	return cmd
}

func newAdapterCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "adapter",
		Short: "Run a built-in adapter",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("adapter: expected the dirsnapshot, gitshadow, gitrepo or cline subcommand")
		},
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "dirsnapshot",
		Short: "Reference adapter that snapshots work and home into a directory",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdAdapterDirsnapshot()
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "gitshadow",
		Short: "Shadow git adapter that checkpoints work and home into a hidden repository",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdAdapterGitshadow()
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "gitrepo",
		Short: "Naive git adapter that checkpoints the work tree inside its own .git",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdAdapterGitrepo()
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "cline",
		Short: "Cline Checkpoints adapter that checkpoints the work tree into a shadow repository under scratch",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdAdapterCline()
		},
	})

	return cmd
}

func normalizeArgs(root *cobra.Command, args []string) []string {
	names := make(map[string]bool)

	var walk func(*cobra.Command)

	walk = func(cmd *cobra.Command) {
		cmd.Flags().VisitAll(func(flag *pflag.Flag) {
			names[flag.Name] = true
		})

		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}

	walk(root)

	out := make([]string, 0, len(args))

	for _, arg := range args {
		if len(arg) > 2 && arg[0] == '-' && arg[1] != '-' {
			name := arg[1:]
			if i := strings.IndexByte(name, '='); i >= 0 {
				name = name[:i]
			}

			if names[name] && name != "help" {
				out = append(out, "-"+arg)

				continue
			}
		}

		out = append(out, arg)
	}

	return out
}
