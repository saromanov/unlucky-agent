package doctor

import (
	"errors"
	"strings"
	"testing"
)

func checkByName(result Result, name string) (Check, bool) {
	for _, check := range result.Checks {
		if check.Name == name {
			return check, true
		}
	}

	return Check{}, false
}

func stubOptions(sandboxName string) Options {
	return Options{
		ToolVersion: "test",
		Sandbox:     sandboxName,
		Image:       "unlucky-agent-sandbox",
		IncusImage:  "images:debian/12/cloud",
		Dir:         "../../scenarios",
		lookPath:    func(string) (string, error) { return "/usr/bin/stub", nil },
		outputFn:    func(string, ...string) (string, error) { return "1.0.0", nil },
		digestFn:    func(string) (string, error) { return "sha256:abc", nil },
	}
}

func TestRunLocal(t *testing.T) {
	result := Run(Options{ToolVersion: "test", Sandbox: "local", Dir: "../../scenarios"})
	if !result.OK {
		t.Fatalf("a healthy local environment must pass: %+v", result.Checks)
	}

	for _, name := range []string{
		"tool", "kernel", "page_size", "fs", "tar", "sed", "du", "git", "sandbox:local", "scenarios",
	} {
		check, ok := checkByName(result, name)
		if !ok {
			t.Fatalf("the %s check is missing: %+v", name, result.Checks)
		}

		if check.Detail == "" {
			t.Fatalf("the %s check must carry a detail", name)
		}
	}
}

func TestRunMissingScenariosDir(t *testing.T) {
	result := Run(Options{ToolVersion: "test", Sandbox: "local", Dir: t.TempDir()})
	if result.OK {
		t.Fatalf("an empty scenario directory must fail the run: %+v", result.Checks)
	}

	check, ok := checkByName(result, "scenarios")
	if !ok || check.OK {
		t.Fatalf("the scenarios check must fail: %+v", check)
	}

	if check.Hint == "" {
		t.Fatalf("the scenarios check must name the fix: %+v", check)
	}
}

func TestRunUnknownSandbox(t *testing.T) {
	result := Run(Options{ToolVersion: "test", Sandbox: "weird", Dir: "../../scenarios"})

	check, ok := checkByName(result, "sandbox:weird")
	if !ok || check.OK {
		t.Fatalf("an unknown sandbox must fail: %+v", check)
	}

	if result.OK {
		t.Fatalf("an unknown sandbox must fail the run")
	}
}

func TestDockerCheck(t *testing.T) {
	cases := []struct {
		name       string
		opts       func() Options
		wantOK     bool
		wantDetail string
		wantHint   string
	}{
		{
			name: "binary missing",
			opts: func() Options {
				opts := stubOptions("docker")
				opts.lookPath = func(string) (string, error) { return "", errors.New("not found") }

				return opts
			},
			wantHint: "make image-sandbox",
		},
		{
			name: "daemon unreachable",
			opts: func() Options {
				opts := stubOptions("docker")
				opts.outputFn = func(_ string, args ...string) (string, error) {
					if len(args) > 0 && args[0] == "version" {
						return "", errors.New("cannot connect")
					}

					return "1.0.0", nil
				}

				return opts
			},
			wantHint: "start the Docker daemon",
		},
		{
			name: "image missing",
			opts: func() Options {
				opts := stubOptions("docker")
				opts.digestFn = func(string) (string, error) { return "", errors.New("no such image") }

				return opts
			},
			wantHint: "make image-sandbox",
		},
		{
			name:       "ready",
			opts:       func() Options { return stubOptions("docker") },
			wantOK:     true,
			wantDetail: "1.0.0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := Run(tc.opts())

			check, ok := checkByName(result, "sandbox:docker")
			if !ok {
				t.Fatalf("the docker check is missing: %+v", result.Checks)
			}

			if check.OK != tc.wantOK {
				t.Fatalf("OK=%v, want %v: %+v", check.OK, tc.wantOK, check)
			}

			if tc.wantDetail != "" && !strings.Contains(check.Detail, tc.wantDetail) {
				t.Fatalf("detail=%q must contain %q", check.Detail, tc.wantDetail)
			}

			if tc.wantHint != "" && !strings.Contains(check.Hint, tc.wantHint) {
				t.Fatalf("hint=%q must contain %q", check.Hint, tc.wantHint)
			}

			if check.OK && !strings.Contains(check.Detail, "unlucky-agent-sandbox") {
				t.Fatalf("the ready detail must name the image: %q", check.Detail)
			}
		})
	}
}

func TestIncusCheck(t *testing.T) {
	cases := []struct {
		name   string
		opts   func() Options
		wantOK bool
		want   string
	}{
		{
			name: "binary missing",
			opts: func() Options {
				opts := stubOptions("incus")
				opts.lookPath = func(string) (string, error) { return "", errors.New("not found") }

				return opts
			},
			want: "install Incus",
		},
		{
			name: "image missing",
			opts: func() Options {
				opts := stubOptions("incus")
				opts.outputFn = func(_ string, args ...string) (string, error) {
					if len(args) > 0 && args[0] == "image" {
						return "", errors.New("no such image")
					}

					return "6.0.0", nil
				}

				return opts
			},
			want: "incus image copy",
		},
		{
			name:   "ready",
			opts:   func() Options { return stubOptions("incus") },
			wantOK: true,
			want:   "1.0.0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := Run(tc.opts())

			check, ok := checkByName(result, "sandbox:incus")
			if !ok {
				t.Fatalf("the incus check is missing: %+v", result.Checks)
			}

			if check.OK != tc.wantOK {
				t.Fatalf("OK=%v, want %v: %+v", check.OK, tc.wantOK, check)
			}

			if tc.wantOK {
				if !strings.Contains(check.Detail, tc.want) {
					t.Fatalf("detail=%q must contain %q", check.Detail, tc.want)
				}

				return
			}

			if !strings.Contains(check.Hint, tc.want) {
				t.Fatalf("hint=%q must contain %q", check.Hint, tc.want)
			}
		})
	}
}

func TestCubeCheck(t *testing.T) {
	t.Setenv("CUBE_ENDPOINT", "")

	result := Run(stubOptions("cube"))

	check, ok := checkByName(result, "sandbox:cube")
	if !ok || check.OK {
		t.Fatalf("a cube sandbox without CUBE_ENDPOINT must fail: %+v", check)
	}

	if !strings.Contains(check.Hint, "CUBE_ENDPOINT") {
		t.Fatalf("the hint must name the variable: %q", check.Hint)
	}

	t.Setenv("CUBE_ENDPOINT", "https://cube.local")

	result = Run(stubOptions("cube"))

	check, ok = checkByName(result, "sandbox:cube")
	if !ok || !check.OK {
		t.Fatalf("a cube sandbox with CUBE_ENDPOINT must pass: %+v", check)
	}
}
