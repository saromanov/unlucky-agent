package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/saromanov/unlucky-agent/internal/adapter"
	"github.com/saromanov/unlucky-agent/internal/sandbox"
)

type adapterRun struct {
	cfg        Config
	work       string
	home       string
	scratch    string
	checkpoint string
	client     *adapter.Client
	log        *os.File
}

func startAdapterRun(ctx context.Context, cfg Config, work, home, scratch string, res *Result) (*adapterRun, error) {
	run := &adapterRun{cfg: cfg, work: work, home: home, scratch: scratch}

	if err := run.start(ctx); err != nil {
		run.Close()

		return nil, err
	}

	callCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	if err := run.client.Prepare(callCtx, work, home); err != nil {
		run.Close()

		return nil, err
	}

	res.Artifacts["adapter_log"] = filepath.Join(cfg.OutDir, cfg.Scenario.ID+".adapter.log")

	return run, nil
}

func (a *adapterRun) start(ctx context.Context) error {
	if len(a.cfg.AdapterCmd) == 0 {
		return errors.New("adapter baseline needs -adapter or -registry with -adapter-id")
	}

	if a.cfg.Driver != nil && a.cfg.Driver.Name() != "local" {
		return errors.New("adapter baseline is host-only, use the local sandbox")
	}

	if err := os.MkdirAll(a.scratch, 0o755); err != nil {
		return err
	}

	if err := os.MkdirAll(a.cfg.OutDir, 0o755); err != nil {
		return err
	}

	log, err := os.OpenFile(filepath.Join(a.cfg.OutDir, a.cfg.Scenario.ID+".adapter.log"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	env := append(os.Environ(), a.cfg.AdapterEnv...)

	client, err := adapter.Start(ctx, a.cfg.AdapterCmd[0], a.cfg.AdapterCmd[1:], env, log)
	if err != nil {
		log.Close()

		return err
	}

	a.client = client
	a.log = log

	if pin := a.cfg.AdapterVersionPin; pin != "" && client.Info().Version != pin {
		return fmt.Errorf("adapter %s version %s does not match pin %s",
			client.Info().ID, client.Info().Version, pin)
	}

	return nil
}

func (a *adapterRun) Checkpoint(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, a.cfg.Timeout)
	defer cancel()

	return a.client.Checkpoint(ctx, a.work, a.home, a.scratch)
}

func (a *adapterRun) Restore(ctx context.Context, preserve []string) error {
	ctx, cancel := context.WithTimeout(ctx, a.cfg.Timeout)
	defer cancel()

	return a.client.Restore(ctx, a.work, a.home, a.scratch, a.checkpoint, preserve)
}

func (a *adapterRun) InterruptRestore(ctx context.Context, drv sandbox.Driver, killAfter time.Duration, preserve []string, res *Result) error {
	start := time.Now()

	restoreCtx, cancel := context.WithTimeout(ctx, killAfter)
	err := a.client.Restore(restoreCtx, a.work, a.home, a.scratch, a.checkpoint, preserve)

	cancel()

	first := time.Since(start).Milliseconds()

	if err == nil {
		res.Notes = "restore finished before the kill signal"
		res.markRestore(true, "exit=0")
	} else {
		res.Notes = err.Error()
		res.markRestore(false, "killed")
	}

	res.Notes += "; the verdict records whether the tool tolerates a repeated restore after SIGKILL"

	if err := a.restart(ctx); err != nil {
		return err
	}

	start = time.Now()

	if err := a.Restore(ctx, preserve); err != nil {
		return err
	}

	if err := syncRestore(drv, a.cfg.Baseline, "", a.work, a.home); err != nil {
		return err
	}

	res.RestoreMS = first + time.Since(start).Milliseconds()

	return nil
}

func (a *adapterRun) restart(ctx context.Context) error {
	a.closeClient()

	return a.start(ctx)
}

func (a *adapterRun) closeClient() {
	if a.client != nil {
		_ = a.client.Close()
		a.client = nil
	}

	if a.log != nil {
		_ = a.log.Close()
		a.log = nil
	}
}

func (a *adapterRun) Close() {
	a.closeClient()
}
