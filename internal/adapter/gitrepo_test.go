package adapter

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitrepoFixture(t *testing.T) (string, string, string) {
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

func gitrepoSeed(t *testing.T, work string, files map[string]string) {
	t.Helper()

	writeTree(t, work, files)

	env := append(os.Environ(),
		"GIT_AUTHOR_NAME=fixture",
		"GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=fixture",
		"GIT_COMMITTER_EMAIL=fixture@example.com",
	)

	steps := [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "-A"},
		{"-c", "commit.gpgsign=false", "commit", "-q", "-m", "fixture"},
	}

	for _, args := range steps {
		cmd := exec.Command("git", args...)
		cmd.Dir = work
		cmd.Env = env

		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

func TestGitrepoRoundtrip(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitrepoFixture(t)

	gitrepoSeed(t, work, map[string]string{
		".gitignore":  "logs/\n",
		"README.md":   "readme\n",
		"src/main.go": "package main\n",
	})

	writeTree(t, work, map[string]string{
		"logs/debug.log": "ignored log\n",
		"notes.txt":      "untracked note\n",
	})

	writeTree(t, home, map[string]string{
		".config/app/app.conf": "key=value\n",
	})

	indexPath := filepath.Join(work, ".git", "index")
	indexBefore := mustRead(t, indexPath)

	resp := gitrepoCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	ref := resp.Data["checkpoint"]

	if !strings.HasPrefix(ref, "gitrepo:") {
		t.Fatalf("checkpoint ref %q lacks the gitrepo prefix", ref)
	}

	if got := mustRead(t, indexPath); got != indexBefore {
		t.Fatal("checkpoint rewrote the user index")
	}

	if err := os.RemoveAll(filepath.Join(work, "src")); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("damaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{
		filepath.Join(work, "notes.txt"),
		filepath.Join(work, "logs"),
		filepath.Join(home, ".config"),
	} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}

	writeTree(t, work, map[string]string{
		"junk.txt":       "junk\n",
		"logs/new.log":   "new ignored log\n",
		"src/agent.tmp":  "agent scratch\n",
		"docs/guide2.md": "guide 2\n",
	})

	restore := gitrepoCall(request{Op: "restore", Work: work, Home: home, Scratch: scratch, Checkpoint: ref})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "package main\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "README.md")); got != "readme\n" {
		t.Fatalf("modified tracked file not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "notes.txt")); got != "untracked note\n" {
		t.Fatalf("untracked non-ignored file not restored, got %q", got)
	}

	if got := mustRead(t, filepath.Join(home, ".config", "app", "app.conf")); got != "key=value\n" {
		t.Fatalf("home file not restored, got %q", got)
	}

	for _, p := range []string{
		filepath.Join(work, "junk.txt"),
		filepath.Join(work, "src", "agent.tmp"),
		filepath.Join(work, "docs", "guide2.md"),
		filepath.Join(work, "logs", "new.log"),
		filepath.Join(work, "logs", "debug.log"),
	} {
		if _, err := os.Lstat(p); err == nil {
			t.Fatalf("%s survived the restore", p)
		}
	}

	if got := mustRead(t, indexPath); got != indexBefore {
		t.Fatal("restore rewrote the user index")
	}
}

func TestGitrepoSecondCheckpointRestoresEarlierState(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitrepoFixture(t)

	gitrepoSeed(t, work, map[string]string{"src/main.go": "v1\n"})

	first := gitrepoCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !first.OK {
		t.Fatalf("first checkpoint failed: %s", first.Error)
	}

	writeTree(t, work, map[string]string{"src/main.go": "v2\n", "src/new.go": "new\n"})

	second := gitrepoCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !second.OK {
		t.Fatalf("second checkpoint failed: %s", second.Error)
	}

	if second.Data["checkpoint"] == first.Data["checkpoint"] {
		t.Fatal("second checkpoint ref equals the first one")
	}

	restore := gitrepoCall(request{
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

func TestGitrepoRestoreFailsWhenGitObjectsLost(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitrepoFixture(t)

	gitrepoSeed(t, work, map[string]string{"src/main.go": "package main\n"})
	writeTree(t, home, map[string]string{".profile": "ok\n"})

	resp := gitrepoCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	ref := resp.Data["checkpoint"]
	objects := filepath.Join(work, ".git", "objects")

	if err := os.Rename(objects, objects+".gone"); err != nil {
		t.Fatal(err)
	}

	restore := gitrepoCall(request{Op: "restore", Work: work, Home: home, Scratch: scratch, Checkpoint: ref})

	if restore.OK {
		t.Fatal("restore must fail when the work .git objects are gone")
	}

	if restore.Error == "" {
		t.Fatal("restore error is empty")
	}
}

func TestGitrepoCheckpointRequiresDotGit(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitrepoFixture(t)

	writeTree(t, work, map[string]string{"src/main.go": "package main\n"})

	resp := gitrepoCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if resp.OK {
		t.Fatal("checkpoint without a work .git must fail")
	}

	if !resp.Unsupported || resp.Error != "no .git in work tree" {
		t.Fatalf("unexpected error: %q", resp.Error)
	}
}

func TestGitrepoRestorePreservesPostCheckpointFile(t *testing.T) {
	gitAvailable(t)

	work, home, scratch := gitrepoFixture(t)

	gitrepoSeed(t, work, map[string]string{"src/main.go": "package main\n"})

	resp := gitrepoCall(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	if !resp.OK {
		t.Fatalf("checkpoint failed: %s", resp.Error)
	}

	writeTree(t, work, map[string]string{"src/HUMAN.md": "human fix\n"})

	restore := gitrepoCall(request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: resp.Data["checkpoint"],
		Preserve:   []string{"work/src/HUMAN.md"},
	})

	if !restore.OK {
		t.Fatalf("restore failed: %s", restore.Error)
	}

	if got := mustRead(t, filepath.Join(work, "src", "HUMAN.md")); got != "human fix\n" {
		t.Fatalf("preserved file was clobbered, got %q", got)
	}

	if got := mustRead(t, filepath.Join(work, "src", "main.go")); got != "package main\n" {
		t.Fatalf("tracked file not restored, got %q", got)
	}
}

func TestGitrepoHandshake(t *testing.T) {
	resp := gitrepoCall(request{Op: "handshake"})

	if !resp.OK || resp.ID != "gitrepo" || resp.Tier != "git-shadow" || resp.Protocol != Protocol {
		t.Fatalf("bad handshake: %+v", resp)
	}

	if resp.Version != "1.0.0" {
		t.Fatalf("unexpected version %q", resp.Version)
	}
}
