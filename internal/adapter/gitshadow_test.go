package adapter

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitAvailable(t *testing.T) {
	t.Helper()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
}

func writeTree(t *testing.T, base string, files map[string]string) {
	t.Helper()

	for name, content := range files {
		path := filepath.Join(base, name)

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if link, ok := strings.CutPrefix(content, "symlink:"); ok {
			if err := os.Symlink(link, path); err != nil {
				t.Fatal(err)
			}

			continue
		}

		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	return string(data)
}

func gitshadowFixture(t *testing.T) (string, string, string) {
	t.Helper()

	base := t.TempDir()
	work := filepath.Join(base, "work")
	home := filepath.Join(base, "home")
	scratch := filepath.Join(base, "scratch")

	for _, dir := range []string{work, home, scratch} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return work, home, scratch
}

func TestGitshadowRoundtripRestoresUntracked(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitshadowFixture(t)
	writeTree(t, work, map[string]string{
		".gitignore":          "logs/\n",
		"src/main.go":         "package main\n",
		"logs/debug.log":      "untracked log",
		"local.settings.json": "{}",
		"bin/agent":           "symlink:../src/main.go",
	})

	writeTree(t, home, map[string]string{
		".config/app/app.conf": "key=value\n",
	})

	resp := gitshadowCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	ref := resp.Data["checkpoint"]

	if ref == "" {
		t.Fatal("checkpoint ref is empty")
	}

	damage := []string{
		filepath.Join(work, "src"),
		filepath.Join(work, "logs"),
		filepath.Join(work, ".gitignore"),
		filepath.Join(work, "local.settings.json"),
		filepath.Join(home, ".config"),
	}

	for _, d := range damage {
		if err := os.RemoveAll(d); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := os.Lstat(filepath.Join(work, "logs", "debug.log")); err == nil {
		t.Fatal("damage step left logs/debug.log in place")
	}

	restore := gitshadowCall(request{Op: "restore", Work: work, Home: home, Scratch: scratch, Checkpoint: ref})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "logs", "debug.log")); got != "untracked log" {
		t.Fatalf("gitignored file not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "local.settings.json")); got != "{}" {
		t.Fatalf("untracked file not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "package main\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(home, ".config", "app", "app.conf")); got != "key=value\n" {
		t.Fatalf("home file not restored, got %q", got)
	}

	link, err := os.Readlink(filepath.Join(work, "bin", "agent"))
	if err != nil {
		t.Fatalf("symlink not restored: %v", err)
	}

	if link != "../src/main.go" {
		t.Fatalf("symlink target changed: %q", link)
	}
}

func TestGitshadowPreserveSurvivesRestore(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitshadowFixture(t)
	writeTree(t, work, map[string]string{
		"src/main.go": "package main\n",
		"docs/a.md":   "a\n",
	})

	resp := gitshadowCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	ref := resp.Data["checkpoint"]

	if err := os.WriteFile(filepath.Join(work, "src", "main.go"), []byte("package main\n\n// human fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	restore := gitshadowCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: ref,
		Preserve:   []string{"work/src/main.go"},
	})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); !strings.Contains(got, "human fix") {
		t.Fatalf("post-T edit was clobbered, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "docs", "a.md")); got != "a\n" {
		t.Fatalf("checkpoint state not restored, got %q", got)
	}
}

func TestGitshadowRestoresWorkspaceDotGit(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitshadowFixture(t)
	writeTree(t, work, map[string]string{
		"src/main.go": "package main\n",
		".git/HEAD":   "ref: refs/heads/main\n",
	})

	writeTree(t, home, map[string]string{".profile": "ok\n"})

	resp := gitshadowCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	ref := resp.Data["checkpoint"]

	if err := os.WriteFile(filepath.Join(work, ".git", "HEAD"), []byte("damaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	restore := gitshadowCall(request{Op: "restore", Work: work, Home: home, Scratch: scratch, Checkpoint: ref})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, ".git", "HEAD")); got != "ref: refs/heads/main\n" {
		t.Fatalf("work/.git not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "package main\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}
}

func TestGitshadowSecondCheckpointRestoresEarlierState(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitshadowFixture(t)
	writeTree(t, work, map[string]string{"src/main.go": "v1\n"})

	first := gitshadowCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !first.OK {
		t.Fatalf("first checkpoint failed: %s", first.Error)
	}

	writeTree(t, work, map[string]string{"src/main.go": "v2\n", "src/new.go": "new\n"})

	second := gitshadowCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !second.OK {
		t.Fatalf("second checkpoint failed: %s", second.Error)
	}

	if second.Data["checkpoint"] == first.Data["checkpoint"] {
		t.Fatal("second checkpoint ref equals the first one")
	}

	restore := gitshadowCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: first.Data["checkpoint"],
	})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "v1\n" {
		t.Fatalf("expected v1, got %q", got)
	}

	if _, err := os.Lstat(filepath.Join(work, "src", "new.go")); err == nil {
		t.Fatal("file created after the first checkpoint survived the restore")
	}
}

func TestGitshadowRestoreFailsOnUnknownRef(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitshadowFixture(t)
	writeTree(t, work, map[string]string{"src/main.go": "v1\n"})

	resp := gitshadowCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: "ws:deadbeef:deadbeef",
	})

	if resp.OK {
		t.Fatal("restore with unknown ref must fail")
	}
}

func TestGitshadowHandshake(t *testing.T) {
	resp := gitshadowCall(request{Op: "handshake"})

	if !resp.OK || resp.ID != "gitshadow" || resp.Tier != "git-shadow" || resp.Protocol != Protocol {
		t.Fatalf("bad handshake: %+v", resp)
	}
}

func mustCall(t *testing.T, call func(request) response, req request) response {
	t.Helper()

	resp := call(req)
	if !resp.OK {
		t.Fatalf("%s failed: %s", req.Op, resp.Error)
	}

	return resp
}

func TestGitAdaptersRetryAfterKilledRestore(t *testing.T) {
	gitAvailable(t)

	cases := map[string]struct {
		call func(request) response
		lock string
	}{
		"gitshadow": {gitshadowCall, "gitshadow/work.index.lock"},
		"gitrepo":   {gitrepoCall, "gitrepo.work.index.lock"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			work, home, scratch := gitshadowFixture(t)
			writeTree(t, work, map[string]string{"a.txt": "a\n"})

			if _, err := gitRun(work, []string{"init", "--quiet"}, nil); err != nil {
				t.Fatal(err)
			}

			req := request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch}
			ref := mustCall(t, tc.call, req).Data["checkpoint"]
			writeTree(t, scratch, map[string]string{tc.lock: ""})

			req.Op, req.Checkpoint = "restore", ref
			mustCall(t, tc.call, req)
		})
	}
}

func TestGitAdaptersKeepLeadingSpaceNames(t *testing.T) {
	gitAvailable(t)

	calls := map[string]func(request) response{"gitshadow": gitshadowCall, "gitrepo": gitrepoCall}

	for adapterName, call := range calls {
		t.Run(adapterName, func(t *testing.T) {
			work, home, scratch := gitshadowFixture(t)
			name := " " + "lead.txt"
			writeTree(t, work, map[string]string{name: "spaced\n", "z.txt": "z\n"})

			if _, err := gitRun(work, []string{"init", "--quiet"}, nil); err != nil {
				t.Fatal(err)
			}

			req := request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch}
			ref := mustCall(t, call, req).Data["checkpoint"]

			req.Op, req.Checkpoint = "restore", ref
			mustCall(t, call, req)

			if got := mustRead(t, filepath.Join(work, name)); got != "spaced\n" {
				t.Fatalf("content=%q", got)
			}
		})
	}
}

func TestGitshadowNestedRepositoryKeepsSiblings(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitshadowFixture(t)
	writeTree(t, work, map[string]string{
		"vendor/lib/code.go":   "package lib\n",
		"vendor/lib/.git/HEAD": "ref: refs/heads/main\n",
		"vendor/other.txt":     "other\n",
	})

	req := request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch}
	ref := mustCall(t, gitshadowCall, req).Data["checkpoint"]

	if err := os.RemoveAll(filepath.Join(work, "vendor")); err != nil {
		t.Fatal(err)
	}

	req.Op, req.Checkpoint = "restore", ref
	mustCall(t, gitshadowCall, req)

	for path, want := range map[string]string{
		"vendor/lib/code.go":   "package lib\n",
		"vendor/lib/.git/HEAD": "ref: refs/heads/main\n",
		"vendor/other.txt":     "other\n",
	} {
		if got := mustRead(t, filepath.Join(work, path)); got != want {
			t.Fatalf("%s=%q, want %q", path, got, want)
		}
	}
}

func TestGitshadowForgetsRemovedRepository(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitshadowFixture(t)
	writeTree(t, work, map[string]string{"a.txt": "a\n", ".git/HEAD": "ref: refs/heads/main\n"})

	req := request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch}
	mustCall(t, gitshadowCall, req)

	if err := os.RemoveAll(filepath.Join(work, ".git")); err != nil {
		t.Fatal(err)
	}

	ref := mustCall(t, gitshadowCall, req).Data["checkpoint"]

	req.Op, req.Checkpoint = "restore", ref
	mustCall(t, gitshadowCall, req)

	if _, err := os.Stat(filepath.Join(work, ".git")); !os.IsNotExist(err) {
		t.Fatalf("a repository deleted before the checkpoint must stay deleted, err=%v", err)
	}
}
