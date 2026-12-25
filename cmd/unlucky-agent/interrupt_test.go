package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const slowCase = `id: S99
title: "slow damage"
group: loss
spec_version: 1
tiers: [staging]
platforms: [linux, darwin]
fixture: project_basic
seed: 1
checkpoint:
  when: before_damage
damage:
  - shell: "exec sleep 30"
restore:
  mode: newest
expect:
  restore: ["work/**"]
`

func TestInterruptedRunCleansUp(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)

	dir := t.TempDir()
	path := filepath.Join(dir, "S99.yaml")

	if err := os.WriteFile(path, []byte(slowCase), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	start := time.Now()

	err := cmdRun(ctx, &runOptions{
		scenario: path, baselineName: "none", outDir: filepath.Join(dir, "out"),
		repeat: 3, sandboxMode: "local", timeout: time.Minute,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("an interrupted run must report the cancellation, got %v", err)
	}

	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("an interrupted run took %s", elapsed)
	}

	left, err := filepath.Glob(filepath.Join(temp, "unlucky-*"))
	if err != nil || len(left) > 0 {
		t.Fatalf("temporary run directories leaked: %v err=%v", left, err)
	}
}
