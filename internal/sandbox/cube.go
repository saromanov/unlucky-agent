package sandbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/saromanov/unlucky-agent/internal/manifest"
)

const (
	DefaultCubeLifetime = 30 * time.Minute
	cubeSnapshotMode    = "full"
	cubeSnapshotPrefix  = "bench-"
	cubeCloseTimeout    = 30 * time.Second
	cubeCaptureTimeout  = 10 * time.Minute
	cubeSnapshotTimeout = 15 * time.Minute
	cubePrepareCwd      = "/home/user"
	cubeChunkBytes      = 96000
	cubeFixtureName     = "fixture.b64"
)

const cubeCreateAttempts = 3

var cubeCreateDelays = []time.Duration{15 * time.Second, 30 * time.Second}

type CubeConfig struct {
	Endpoint   string
	TemplateID string
	AccessKey  string
	Insecure   bool
	Timeout    time.Duration
	Lifetime   time.Duration
}

type Cube struct {
	client      *cubeClient
	templateID  string
	lifetime    time.Duration
	createDelay []time.Duration

	id        string
	snapshot  string
	started   bool
	snapshots atomic.Int64
}

type cubeCreateRequest struct {
	TemplateID string `json:"templateID"`
}

type cubeSandbox struct {
	SandboxID  string `json:"sandboxID"`
	TemplateID string `json:"templateID"`
	ClientID   string `json:"clientID"`
}

type cubeExtendRequest struct {
	Timeout int `json:"timeout"`
}

type cubeSnapshotRequest struct {
	Mode string `json:"mode"`
	Name string `json:"name"`
}

type cubeSnapshotInfo struct {
	SnapshotID string   `json:"snapshotID"`
	Names      []string `json:"names"`
	Mode       string   `json:"mode"`
}

type cubeRollbackRequest struct {
	SnapshotID string `json:"snapshotID"`
}

type cubeRollbackResponse struct {
	SandboxID   string `json:"sandboxID"`
	SnapshotID  string `json:"snapshotID"`
	OperationID string `json:"operationID"`
	Status      string `json:"status"`
}

func NewCube(cfg CubeConfig) (*Cube, error) {
	if cfg.Endpoint == "" {
		return nil, errors.New("sandbox cube: Endpoint is required")
	}

	if cfg.TemplateID == "" {
		return nil, errors.New("sandbox cube: TemplateID is required")
	}

	if cfg.Timeout == 0 {
		cfg.Timeout = DefaultCubeTimeout
	}

	if cfg.Lifetime == 0 {
		cfg.Lifetime = DefaultCubeLifetime
	}

	client, err := newCubeClient(cfg.Endpoint, cfg.AccessKey, cfg.Timeout)
	if err != nil {
		return nil, err
	}

	return &Cube{
		client:      client,
		templateID:  cfg.TemplateID,
		lifetime:    cfg.Lifetime,
		createDelay: cubeCreateDelays,
	}, nil
}

func (c *Cube) Name() string { return "cube" }

func (c *Cube) Prepare(ctx context.Context, host HostDirs) error {
	if host.Work == "" || host.Home == "" {
		return errors.New("sandbox cube: work and home must be set")
	}

	sb, err := c.createSandbox(ctx)
	if err != nil {
		return fmt.Errorf("cube: create sandbox: %w", err)
	}

	if sb.SandboxID == "" {
		return errors.New("cube: create sandbox: empty sandbox id")
	}

	c.id = sb.SandboxID
	c.started = true

	if err := c.extend(ctx); err != nil {
		return err
	}

	if err := c.makeTrees(ctx); err != nil {
		return err
	}

	if err := c.copyIn(ctx, host.Work, containerWork); err != nil {
		return fmt.Errorf("cube: copy work: %w", err)
	}

	if err := c.copyIn(ctx, host.Home, containerHome); err != nil {
		return fmt.Errorf("cube: copy home: %w", err)
	}

	return nil
}

func (c *Cube) createSandbox(ctx context.Context) (cubeSandbox, error) {
	var (
		sb  cubeSandbox
		err error
	)

	for attempt := range cubeCreateAttempts {
		err = c.client.post(ctx, "/sandboxes", cubeCreateRequest{TemplateID: c.templateID}, &sb)
		if err == nil {
			return sb, nil
		}

		if !cubeCreateRetryable(err) || attempt == cubeCreateAttempts-1 {
			break
		}

		if waitErr := cubeWait(ctx, c.createPause(attempt)); waitErr != nil {
			return cubeSandbox{}, waitErr
		}
	}

	return sb, err
}

func (c *Cube) createPause(attempt int) time.Duration {
	if len(c.createDelay) == 0 {
		return 0
	}

	if attempt >= len(c.createDelay) {
		return c.createDelay[len(c.createDelay)-1]
	}

	return c.createDelay[attempt]
}

func cubeWait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func cubeCreateRetryable(err error) bool {
	var httpErr *cubeHTTPError
	if !errors.As(err, &httpErr) {
		return false
	}

	return httpErr.Status == http.StatusInternalServerError ||
		httpErr.Status == http.StatusServiceUnavailable
}

func (c *Cube) copyIn(ctx context.Context, hostDir, guestDir string) error {
	fixture := containerScratch + "/" + cubeFixtureName

	tarFile, err := os.CreateTemp("", "cube-fixture-*.tar")
	if err != nil {
		return fmt.Errorf("cube: copy in: temp file: %w", err)
	}

	defer func() {
		_ = tarFile.Close()
		_ = os.Remove(tarFile.Name())
	}()

	tarCmd := execCommandContext(ctx, "tar", "-C", hostDir, "-cf", "-", ".")

	var tarStderr bytes.Buffer

	tarCmd.Stdout = tarFile
	tarCmd.Stderr = &tarStderr

	if err := tarCmd.Run(); err != nil {
		return fmt.Errorf("cube: copy in: tar: %w: %s", err, strings.TrimSpace(tarStderr.String()))
	}

	if _, err := tarFile.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("cube: copy in: rewind fixture: %w", err)
	}

	reset := "rm -rf " + shellQuote(guestDir) +
		" && mkdir -p " + shellQuote(guestDir) +
		" && : > " + shellQuote(fixture)

	if err := c.copyInStep(ctx, "reset", reset); err != nil {
		return err
	}

	chunk := make([]byte, cubeChunkBytes)

	for {
		n, readErr := io.ReadFull(tarFile, chunk)

		if n > 0 {
			encoded := base64.StdEncoding.EncodeToString(chunk[:n])

			if err := c.copyInStep(ctx, "chunk", "printf %s '"+encoded+"' >> "+shellQuote(fixture)); err != nil {
				return err
			}
		}

		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}

		if readErr != nil {
			return fmt.Errorf("cube: copy in: read fixture: %w", readErr)
		}
	}

	extract := "base64 -d " + shellQuote(fixture) +
		" | tar -xpf - -C " + shellQuote(guestDir) +
		" && rm -f " + shellQuote(fixture)

	return c.copyInStep(ctx, "extract", extract)
}

func (c *Cube) copyInStep(ctx context.Context, stage, script string) error {
	_, stderr, code, err := c.client.exec(ctx, c.id, cubePrepareCwd, script, DefaultCubeTimeout)
	if err != nil {
		return fmt.Errorf("cube: copy in %s: %w", stage, err)
	}

	if code != 0 {
		return fmt.Errorf("cube: copy in %s: exit status %d: %s", stage, code, strings.TrimSpace(string(stderr)))
	}

	return nil
}

func (c *Cube) makeTrees(ctx context.Context) error {
	script := "mkdir -p " + containerWork + " " + containerHome + " " + containerScratch

	_, stderr, code, err := c.client.exec(ctx, c.id, cubePrepareCwd, script, DefaultCubeTimeout)
	if err != nil {
		return fmt.Errorf("cube: prepare trees: %w", err)
	}

	if code != 0 {
		return fmt.Errorf("cube: prepare trees: exit status %d: %s", code, strings.TrimSpace(string(stderr)))
	}

	return nil
}

func (c *Cube) extend(ctx context.Context) error {
	seconds := int(c.lifetime / time.Second)
	if seconds <= 0 {
		return nil
	}

	err := c.client.post(ctx, "/sandboxes/"+c.id+"/timeout", cubeExtendRequest{Timeout: seconds}, nil)
	if err != nil {
		return fmt.Errorf("cube: extend sandbox: %w", err)
	}

	return nil
}

func (c *Cube) Guard(_ context.Context) error { return nil }

func (c *Cube) Exec(ctx context.Context, script string, timeout time.Duration) ([]byte, error) {
	if c.id == "" {
		return nil, errors.New("sandbox cube: sandbox not prepared")
	}

	if timeout <= 0 {
		timeout = DefaultCubeTimeout
	}

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stdout, stderr, code, err := c.client.exec(cctx, c.id, containerWork, script, timeout)

	if errors.Is(cctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return stdout, fmt.Errorf("timeout after %s: %s", timeout, strings.TrimSpace(string(stderr)))
	}

	if err != nil {
		return stdout, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(stderr)))
	}

	if code != 0 {
		return stdout, fmt.Errorf("exit status %d: %s", code, strings.TrimSpace(string(stderr)))
	}

	return stdout, nil
}

func (c *Cube) CaptureRoots(hostDir string) ([]manifest.Root, func(), error) {
	if c.id == "" {
		return nil, nil, errors.New("sandbox cube: capture roots: sandbox not prepared")
	}

	work := filepath.Join(hostDir, "work")
	home := filepath.Join(hostDir, "home")

	if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, nil, err
	}

	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, nil, err
	}

	if err := c.captureTree(containerWork, work); err != nil {
		return nil, nil, fmt.Errorf("sandbox cube: copy out work: %w", err)
	}

	if err := c.captureTree(containerHome, home); err != nil {
		return nil, nil, fmt.Errorf("sandbox cube: copy out home: %w", err)
	}

	undo := func() { _ = os.RemoveAll(hostDir) }

	return []manifest.Root{
		{Name: "work", Dir: work},
		{Name: "home", Dir: home},
	}, undo, nil
}

func (c *Cube) captureTree(src, dst string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cubeCaptureTimeout)
	defer cancel()

	script := "tar --sparse -C " + src + " -cf - ."

	tarCmd := execCommandContext(ctx, "tar", "-C", dst, "-xf", "-")

	stdin, err := tarCmd.StdinPipe()
	if err != nil {
		return err
	}

	var stderr bytes.Buffer

	tarCmd.Stderr = &stderr

	if err := tarCmd.Start(); err != nil {
		return err
	}

	guestErr, code, execErr := c.client.execStream(ctx, c.id, src, script, cubeCaptureTimeout, stdin)

	if err := stdin.Close(); err != nil {
		_ = tarCmd.Wait()

		return fmt.Errorf("close tar stdin: %w", err)
	}

	if execErr != nil {
		_ = tarCmd.Wait()

		return execErr
	}

	if code != 0 {
		_ = tarCmd.Wait()

		return fmt.Errorf("tar: exit status %d: %s", code, strings.TrimSpace(string(guestErr)))
	}

	if err := tarCmd.Wait(); err != nil {
		return fmt.Errorf("tar: %w: %s", err, stderr.Bytes())
	}

	return nil
}

func cubeGuestEnvs() map[string]string {
	return map[string]string{
		"HOME":   containerHome,
		"PATH":   "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"TZ":     "UTC",
		"LANG":   "C.UTF-8",
		"LC_ALL": "C.UTF-8",
	}
}

func (c *Cube) CPSnapshot(ctx context.Context, _ time.Duration) error {
	if c.id == "" {
		return errors.New("cube: create snapshot: sandbox not prepared")
	}

	name := cubeSnapshotPrefix + strconv.FormatInt(c.snapshots.Add(1), 10)

	var info cubeSnapshotInfo

	err := c.client.postTimeout(ctx, "/sandboxes/"+c.id+"/snapshots", cubeSnapshotRequest{
		Mode: cubeSnapshotMode,
		Name: name,
	}, &info, cubeSnapshotTimeout)
	if err != nil {
		return fmt.Errorf("cube: create snapshot: %w", err)
	}

	if info.SnapshotID == "" {
		return errors.New("cube: create snapshot: empty snapshot id")
	}

	c.snapshot = info.SnapshotID

	return nil
}

func (c *Cube) CPRestore(ctx context.Context, _ time.Duration) error {
	if c.id == "" {
		return errors.New("cube: rollback: sandbox not prepared")
	}

	if c.snapshot == "" {
		return errors.New("cube: rollback: no snapshot taken")
	}

	err := c.client.postTimeout(ctx, "/sandboxes/"+c.id+"/rollback", cubeRollbackRequest{
		SnapshotID: c.snapshot,
	}, &cubeRollbackResponse{}, cubeSnapshotTimeout)
	if err != nil {
		return fmt.Errorf("cube: rollback: %w", err)
	}

	return nil
}

func (c *Cube) Close() error {
	if !c.started {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), cubeCloseTimeout)
	defer cancel()

	if err := c.client.delete(ctx, "/sandboxes/"+c.id); err != nil {
		return fmt.Errorf("cube: kill sandbox: %w", err)
	}

	c.started = false

	return nil
}
