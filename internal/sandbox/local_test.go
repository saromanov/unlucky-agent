package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func preparedLocal(t *testing.T) (*Local, string) {
	t.Helper()

	work := t.TempDir()

	drv := NewLocal()
	if err := drv.Prepare(context.Background(), HostDirs{Work: work, Home: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	return drv, work
}

func TestLocalTimeoutKillsChildren(t *testing.T) {
	const script = "sleep 2; echo late > marker"

	calls := map[string]func(*Local) error{
		"exec": func(l *Local) error {
			_, err := l.Exec(context.Background(), script, 200*time.Millisecond)

			return err
		},
		"exec interrupt": func(l *Local) error {
			_, err := l.ExecInterrupt(context.Background(), script, 200*time.Millisecond, time.Minute)

			return err
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			drv, work := preparedLocal(t)
			start := time.Now()

			if err := call(drv); err == nil {
				t.Fatal("a timed out script must fail")
			}

			if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
				t.Fatalf("the timeout must stop child processes, took %s", elapsed)
			}

			time.Sleep(2500*time.Millisecond - time.Since(start))

			if _, err := os.Stat(filepath.Join(work, "marker")); !os.IsNotExist(err) {
				t.Fatalf("the script kept running after the timeout, err=%v", err)
			}
		})
	}
}

func TestLocalTimeoutIsNamed(t *testing.T) {
	drv, _ := preparedLocal(t)

	_, err := drv.Exec(context.Background(), "sleep 5; true", 100*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the error must report the timeout, got %v", err)
	}
}
