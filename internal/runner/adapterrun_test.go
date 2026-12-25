package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/scenario"
)

func writeAdapter(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "adapter.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}

	return path
}

const replyScript = `reply() { echo '{"ok":true,"protocol":1,"id":"fake","version":"1","data":{"checkpoint":"ref"}}'; }
`

func TestStalledAdapterHonorsTimeout(t *testing.T) {
	cases := map[string]string{
		"prepare":    replyScript + "read l; reply; sleep 20\n",
		"checkpoint": replyScript + "read l; reply; read l; reply; sleep 20\n",
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			start := time.Now()

			res, err := Run(ctx, Config{
				Scenario:   loadScenario(t, "S02"),
				Baseline:   "adapter",
				OutDir:     t.TempDir(),
				Timeout:    500 * time.Millisecond,
				AdapterCmd: []string{writeAdapter(t, body)},
			})
			if err != nil {
				t.Fatal(err)
			}

			if res.Verdict != VerdictError || !strings.Contains(res.Reason, name) {
				t.Fatalf("verdict=%s reason=%s", res.Verdict, res.Reason)
			}

			if elapsed := time.Since(start); elapsed > 8*time.Second {
				t.Fatalf("a stalled adapter must respect the step timeout, took %s", elapsed)
			}
		})
	}
}

func TestInterruptedAdapterRestoreTime(t *testing.T) {
	s := loadScenario(t, "S09")
	s.Fixture = "project_basic"
	s.Damage[0].Shell = "rm -rf src"
	s.Expect.Restore = []string{"work/src/**"}

	body := replyScript + `while read -r l; do
  case "$l" in *'"op":"restore"'*) sleep 0.4;; esac
  reply
done
`
	start := time.Now()

	res, err := Run(context.Background(), Config{
		Scenario:   s,
		Baseline:   "adapter",
		OutDir:     t.TempDir(),
		Timeout:    10 * time.Second,
		AdapterCmd: []string{writeAdapter(t, body)},
	})
	if err != nil {
		t.Fatal(err)
	}

	if res.RestoreMS < 700 || res.RestoreMS >= 1000 {
		t.Fatalf("restore_ms=%d, want the interrupted 300 ms plus the repeated 400 ms (run took %s, reason=%s)",
			res.RestoreMS, time.Since(start), res.Reason)
	}
}

func TestInterruptedAdapterRestoreKeepsPreservePaths(t *testing.T) {
	s := loadScenario(t, "S15")
	s.Restore.Interrupt = &scenario.InterruptSpec{KillAfterMS: 200}

	log := filepath.Join(t.TempDir(), "requests")
	body := replyScript + `while read -r l; do
  printf '%s\n' "$l" >> ` + shellQuote(log) + `
  reply
done
`

	if _, err := Run(context.Background(), Config{
		Scenario:   s,
		Baseline:   "adapter",
		OutDir:     t.TempDir(),
		Timeout:    10 * time.Second,
		AdapterCmd: []string{writeAdapter(t, body)},
	}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Count(string(data), `"preserve":["work/src/HUMAN.md"]`); got != 2 {
		t.Fatalf("both restore attempts must receive the protected paths, got %d:\n%s", got, data)
	}
}
