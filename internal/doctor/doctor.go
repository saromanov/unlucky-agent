package doctor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/saromanov/unlucky-agent/internal/report"
	"github.com/saromanov/unlucky-agent/internal/sandbox"
	"github.com/saromanov/unlucky-agent/internal/scenario"
)

const probeTimeout = 5 * time.Second

type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

type Result struct {
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`
}

type Options struct {
	ToolVersion string
	Sandbox     string
	Image       string
	IncusImage  string
	Dir         string

	lookPath func(string) (string, error)
	outputFn func(string, ...string) (string, error)
	digestFn func(string) (string, error)
}

func Run(opts Options) Result {
	sandboxName := opts.Sandbox
	if sandboxName == "" {
		sandboxName = "local"
	}

	checks := []Check{
		{
			Name:   "tool",
			OK:     true,
			Detail: "unlucky-agent " + opts.ToolVersion,
		},
		kernelCheck(),
		{
			Name:   "page_size",
			OK:     true,
			Detail: strconv.Itoa(os.Getpagesize()),
		},
		fsCheck(),
		toolCheck(opts, "tar", "needed by the tar baseline and the cp-r checkpoint archive"),
		toolCheck(opts, "sed", "needed by damage steps that rewrite files in place"),
		toolCheck(opts, "du", "needed for disk metrics in cost scenarios"),
		toolCheck(opts, "git", "needed by git-shadow fixtures"),
		sandboxCheck(opts, sandboxName),
		scenariosCheck(opts.Dir),
	}

	result := Result{OK: true, Checks: checks}

	for _, check := range checks {
		if !check.OK {
			result.OK = false
		}
	}

	return result
}

func kernelCheck() Check {
	check := Check{Name: "kernel"}

	value, err := report.ProbeKernel()
	if err != nil {
		check.Detail = err.Error()
		check.Hint = "run uname -r and check the output"

		return check
	}

	check.OK = value != ""
	check.Detail = value

	if !check.OK {
		check.Hint = "run uname -r and check the output"
	}

	return check
}

func fsCheck() Check {
	check := Check{Name: "fs"}

	dir := os.TempDir()

	value, err := report.ProbeFS(dir)
	if err != nil {
		check.Detail = err.Error()
		check.Hint = "check that " + dir + " exists and is readable"

		return check
	}

	check.OK = value != ""
	check.Detail = value

	return check
}

func toolCheck(opts Options, name, hint string) Check {
	check := Check{Name: name}

	value, err := opts.output(name, "--version")
	if err == nil && value != "" {
		check.OK = true
		check.Detail = value

		return check
	}

	if path, lookErr := opts.lookup(name); lookErr == nil {
		if probed, probeErr := opts.output(path, "--version"); probeErr == nil && probed != "" {
			check.OK = true
			check.Detail = probed

			return check
		}

		check.OK = true
		check.Detail = path

		return check
	}

	for _, candidate := range []string{"/usr/bin/" + name, "/bin/" + name, "/usr/local/bin/" + name} {
		if probed, probeErr := opts.output(candidate, "--version"); probeErr == nil && probed != "" {
			check.OK = true
			check.Detail = probed

			return check
		}
	}

	check.Detail = name + " is not available"
	check.Hint = hint

	return check
}

func sandboxCheck(opts Options, name string) Check {
	switch name {
	case "local":
		return Check{Name: "sandbox:local", OK: true, Detail: "subprocess on host"}
	case "docker":
		return dockerCheck(opts)
	case "incus":
		return incusCheck(opts)
	case "cube":
		return cubeCheck()
	default:
		return Check{
			Name:   "sandbox:" + name,
			Detail: "unknown sandbox " + name,
			Hint:   "use local, docker, incus or cube",
		}
	}
}

func dockerCheck(opts Options) Check {
	check := Check{Name: "sandbox:docker"}

	if _, err := opts.lookup("docker"); err != nil {
		check.Detail = "docker binary not found"
		check.Hint = "install Docker, then run make image-sandbox"

		return check
	}

	server, err := opts.output("docker", "version", "--format", "{{.Server.Version}}")
	if err != nil {
		check.Detail = "docker daemon is not reachable"
		check.Hint = "start the Docker daemon"

		return check
	}

	digest, err := opts.imageDigest(opts.Image)
	if err != nil {
		check.Detail = "image " + opts.Image + " is missing"
		check.Hint = "make image-sandbox"

		return check
	}

	check.OK = true
	check.Detail = "server " + server

	if opts.Image != "" {
		check.Detail += ", image " + opts.Image + " " + digest
	}

	return check
}

func incusCheck(opts Options) Check {
	check := Check{Name: "sandbox:incus"}

	if _, err := opts.lookup("incus"); err != nil {
		check.Detail = "incus binary not found"
		check.Hint = "install Incus and make the " + opts.IncusImage + " image available"

		return check
	}

	version, err := opts.output("incus", "--version")
	if err != nil {
		check.Detail = "incus is not usable"
		check.Hint = "check the incus daemon and permissions"

		return check
	}

	if _, err := opts.output("incus", "image", "info", opts.IncusImage); err != nil {
		check.Detail = "image " + opts.IncusImage + " is not available"
		check.Hint = "incus image copy " + opts.IncusImage + " local:"

		return check
	}

	check.OK = true
	check.Detail = version + ", image " + opts.IncusImage

	return check
}

func cubeCheck() Check {
	check := Check{Name: "sandbox:cube"}
	endpoint := os.Getenv("CUBE_ENDPOINT")

	if endpoint == "" {
		check.Detail = "CUBE_ENDPOINT is not set"
		check.Hint = "export CUBE_ENDPOINT and CUBE_TEMPLATE_ID"

		return check
	}

	check.OK = true
	check.Detail = endpoint

	return check
}

func scenariosCheck(dir string) Check {
	check := Check{Name: "scenarios"}

	list, err := scenario.LoadDir(dir)
	if err != nil {
		check.Detail = err.Error()
		check.Hint = "pass -dir with a directory of scenario YAML files"

		return check
	}

	check.OK = true
	check.Detail = fmt.Sprintf("%d scenarios", len(list))

	return check
}

func (opts Options) lookup(name string) (string, error) {
	if opts.lookPath != nil {
		return opts.lookPath(name)
	}

	return exec.LookPath(name)
}

func (opts Options) output(name string, args ...string) (string, error) {
	if opts.outputFn != nil {
		return opts.outputFn(name, args...)
	}

	return commandOutput(name, args...)
}

func (opts Options) imageDigest(image string) (string, error) {
	if opts.digestFn != nil {
		return opts.digestFn(image)
	}

	return sandbox.ImageDigest(image)
}

func commandOutput(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", err
	}

	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")

	return strings.TrimSpace(line), nil
}
