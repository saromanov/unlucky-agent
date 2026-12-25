package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clineFixture(t *testing.T) (string, string, string) {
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

func TestClineHandshake(t *testing.T) {
	resp := clineCall(request{Op: "handshake"})

	if !resp.OK || resp.ID != "cline" || resp.Tier != "git-shadow" || resp.Protocol != Protocol {
		t.Fatalf("bad handshake: %+v", resp)
	}

	if resp.Version != "1.0.0" {
		t.Fatalf("unexpected version %q", resp.Version)
	}
}

func TestClineRoundtripRestoresWorkOnly(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{
		"src/main.go": "package main\n",
		"docs/a.md":   "a\n",
	})

	writeTree(t, home, map[string]string{
		".config/app/app.conf": "key=value\n",
	})

	resp := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	ref := resp.Data["checkpoint"]

	if ref == "" {
		t.Fatal("checkpoint ref is empty")
	}

	for _, p := range []string{
		filepath.Join(work, "src"),
		filepath.Join(work, "docs"),
		filepath.Join(home, ".config"),
	} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}

	restore := clineCall(request{Op: "restore", Work: work, Home: home, Scratch: scratch, Checkpoint: ref})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "package main\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "docs", "a.md")); got != "a\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}

	if _, err := os.Lstat(filepath.Join(home, ".config", "app", "app.conf")); err == nil {
		t.Fatal("home file was restored; cline tracks only the workspace")
	}
}

func TestClineExcludedFileLost(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{
		"src/main.go": "package main\n",
		".env":        "SECRET=1\n",
	})

	resp := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	if err := os.Remove(filepath.Join(work, ".env")); err != nil {
		t.Fatal(err)
	}

	restore := clineCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: resp.Data["checkpoint"],
	})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if _, err := os.Lstat(filepath.Join(work, ".env")); err == nil {
		t.Fatal("excluded .env came back after restore")
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "package main\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}
}

func TestClinePreserveSurvivesRestore(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{
		"src/main.go": "package main\n",
		"docs/a.md":   "a\n",
	})

	resp := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	if err := os.WriteFile(filepath.Join(work, "src", "main.go"), []byte("package main\n\n// human fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	restore := clineCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: resp.Data["checkpoint"],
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

func TestClinePostCheckpointFileSurvivesRestore(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{"src/main.go": "v1\n"})

	resp := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	writeTree(t, work, map[string]string{
		"src/LATER.md": "created after the checkpoint\n",
		"src/main.go":  "damaged\n",
	})

	restore := clineCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: resp.Data["checkpoint"],
	})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "src", "LATER.md")); got != "created after the checkpoint\n" {
		t.Fatalf("untracked file created after the checkpoint did not survive, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "v1\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}
}

func TestClineSecondCheckpointRestoresEarlierState(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{"src/main.go": "v1\n"})

	first := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !first.OK {
		t.Fatalf("first checkpoint failed: %s", first.Error)
	}

	writeTree(t, work, map[string]string{"src/main.go": "v2\n", "src/new.go": "new\n"})

	second := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !second.OK {
		t.Fatalf("second checkpoint failed: %s", second.Error)
	}

	if second.Data["checkpoint"] == first.Data["checkpoint"] {
		t.Fatal("second checkpoint ref equals the first one")
	}

	restore := clineCall(request{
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

func TestClineIdempotentRestore(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{"src/main.go": "v1\n"})

	resp := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	ref := resp.Data["checkpoint"]

	if err := os.WriteFile(filepath.Join(work, "src", "main.go"), []byte("damaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		restore := clineCall(request{Op: "restore", Work: work, Home: home, Scratch: scratch, Checkpoint: ref})

		if !restore.OK {
			t.Fatalf("restore failed: %s", restore.Error)
		}

		if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "v1\n" {
			t.Fatalf("expected v1 after restore, got %q", got)
		}
	}
}

func TestClineRestoreFailsWithoutShadowRepo(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{"src/main.go": "v1\n"})

	resp := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	if err := os.RemoveAll(filepath.Join(scratch, "cline")); err != nil {
		t.Fatal(err)
	}

	restore := clineCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: resp.Data["checkpoint"],
	})

	if restore.OK {
		t.Fatal("restore must fail when the shadow repository is gone")
	}

	if restore.Error == "" {
		t.Fatal("restore error is empty")
	}
}

func TestClineNestedGitDirectorySurvivesCheckpoint(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{
		"src/main.go":   "package main\n",
		"sub/.git/HEAD": "ref: refs/heads/main\n",
		"sub/main.go":   "package sub\n",
	})

	resp := clineCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	if got := mustRead(t, filepath.Join(work, "sub", ".git", "HEAD")); got != "ref: refs/heads/main\n" {
		t.Fatalf("nested .git was not restored after the checkpoint, got %q", got)
	}

	if _, err := os.Lstat(filepath.Join(work, "sub", ".git_disabled")); err == nil {
		t.Fatal("nested .git_disabled left behind after the checkpoint")
	}

	if err := os.RemoveAll(filepath.Join(work, "sub")); err != nil {
		t.Fatal(err)
	}

	restore := clineCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: resp.Data["checkpoint"],
	})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "sub", "main.go")); got != "package sub\n" {
		t.Fatalf("tracked file inside the nested repository not restored, got %q", got)
	}
}

func TestClineRetryKeepsExistingIndexLock(t *testing.T) {
	gitAvailable(t)
	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{"draft": "before"})
	req := request{Work: work, Home: home, Scratch: scratch}

	cp := clineCheckpoint(req)
	if !cp.OK {
		t.Fatal(cp.Error)
	}

	req.Checkpoint = cp.Data["checkpoint"]

	root, gitdir, _, _, err := clinePaths(scratch, work)
	if err != nil {
		t.Fatal(err)
	}

	if filepath.Dir(gitdir) != root {
		t.Fatal("unexpected shadow directory")
	}

	writeTree(t, gitdir, map[string]string{"index.lock": "other attempt"})
	writeTree(t, work, map[string]string{"draft": "after"})

	if res := clineRestore(req); !res.OK {
		t.Fatal(res.Error)
	}

	if mustRead(t, filepath.Join(work, "draft")) != "before" || mustRead(t, filepath.Join(gitdir, "index.lock")) != "other attempt" {
		t.Fatal("restore changed the lock or failed to recover the draft")
	}
}

func TestClineDisablesBackgroundMaintenance(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := clineFixture(t)
	writeTree(t, work, map[string]string{"a.txt": "a\n"})
	mustCall(t, clineCall, request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	matches, err := filepath.Glob(filepath.Join(scratch, "cline", "checkpoints", "*", ".git"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("shadow repositories=%v err=%v", matches, err)
	}

	gitdir := matches[0]

	for key, want := range map[string]string{"gc.auto": "0", "maintenance.auto": "false"} {
		got, err := clineGit(gitdir, "", []string{"config", "--get", key})
		if err != nil || got != want {
			t.Fatalf("%s=%q err=%v, want %q", key, got, err, want)
		}
	}
}
