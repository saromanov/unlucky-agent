package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
