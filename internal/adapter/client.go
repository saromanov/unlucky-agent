package adapter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

const (
	closeTimeout  = 5 * time.Second
	stderrTailMax = 4096
)

var handshakeTimeout = 30 * time.Second

type tailBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.data = append(b.data, p...)
	if len(b.data) > stderrTailMax {
		b.data = b.data[len(b.data)-stderrTailMax:]
	}

	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return string(b.data)
}

type Client struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdout     *bufio.Reader
	stdoutPipe io.ReadCloser
	tail       *tailBuffer
	info       Info
	closed     bool
	waitOnce   sync.Once
	waitDone   chan struct{}
	waitErr    error
}

func Start(ctx context.Context, name string, args []string, env []string, log io.Writer) (*Client, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = closeTimeout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }

	if env != nil {
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	tail := &tailBuffer{}

	if log != nil {
		cmd.Stderr = io.MultiWriter(tail, log)
	} else {
		cmd.Stderr = tail
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("adapter %s: %w", name, err)
	}

	c := &Client{
		cmd:        cmd,
		stdin:      stdin,
		stdout:     bufio.NewReader(stdout),
		stdoutPipe: stdout,
		tail:       tail,
		waitDone:   make(chan struct{}),
	}

	handshakeCtx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()

	info, err := c.handshake(handshakeCtx)
	if err != nil {
		_ = c.stdin.Close()
		_ = c.kill()
		<-c.wait()

		return nil, err
	}

	c.info = info

	return c, nil
}

func (c *Client) Info() Info { return c.info }

func (c *Client) handshake(ctx context.Context) (Info, error) {
	resp, err := c.call(ctx, request{Op: "handshake"})
	if err != nil {
		return Info{}, err
	}

	if !resp.OK {
		return Info{}, resp.err("handshake")
	}

	if resp.Protocol != Protocol {
		return Info{}, fmt.Errorf("adapter handshake: protocol %d is not supported (want %d)", resp.Protocol, Protocol)
	}

	return Info{
		Protocol:     resp.Protocol,
		ID:           resp.ID,
		Tier:         resp.Tier,
		Version:      resp.Version,
		Capabilities: resp.Capabilities,
	}, nil
}

func (c *Client) Prepare(ctx context.Context, work, home string) error {
	resp, err := c.call(ctx, request{Op: "prepare", Work: work, Home: home})
	if err != nil {
		return err
	}

	if !resp.OK {
		return resp.err("prepare")
	}

	return nil
}

func (c *Client) Checkpoint(ctx context.Context, work, home, scratch string) (string, error) {
	resp, err := c.call(ctx, request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})
	if err != nil {
		return "", err
	}

	if !resp.OK {
		return "", resp.err("checkpoint")
	}

	return resp.Data["checkpoint"], nil
}

func (c *Client) Restore(ctx context.Context, work, home, scratch, checkpoint string, preserve []string) error {
	resp, err := c.call(ctx, request{
		Op:         "restore",
		Work:       work,
		Home:       home,
		Scratch:    scratch,
		Checkpoint: checkpoint,
		Preserve:   preserve,
	})
	if err != nil {
		return err
	}

	if !resp.OK {
		return resp.err("restore")
	}

	return nil
}

func (c *Client) Attribution(ctx context.Context, work, home string) (map[string]string, error) {
	resp, err := c.call(ctx, request{Op: "attribution", Work: work, Home: home})
	if err != nil {
		return nil, err
	}

	if !resp.OK {
		return nil, resp.err("attribution")
	}

	return resp.Data, nil
}

func (c *Client) Teardown(ctx context.Context) error {
	resp, err := c.call(ctx, request{Op: "teardown"})
	if err != nil {
		return err
	}

	if !resp.OK {
		return resp.err("teardown")
	}

	return nil
}

func (c *Client) Close() error {
	if c.closed {
		return nil
	}

	c.closed = true

	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()

	_ = c.Teardown(ctx)

	_ = c.stdin.Close()

	select {
	case <-ctx.Done():
		_ = c.kill()

		return ctx.Err()
	case <-c.wait():
		return c.waitErr
	}
}

func (c *Client) wait() <-chan struct{} {
	c.waitOnce.Do(func() {
		go func() {
			c.waitErr = c.cmd.Wait()
			close(c.waitDone)
		}()
	})

	return c.waitDone
}

func (c *Client) call(ctx context.Context, req request) (response, error) {
	if err := json.NewEncoder(c.stdin).Encode(req); err != nil {
		return response{}, fmt.Errorf("adapter %s: %w%s", req.Op, err, c.stderrSuffix())
	}

	type readResult struct {
		line []byte
		err  error
	}

	read := make(chan readResult, 1)

	go func() {
		line, err := c.stdout.ReadBytes('\n')
		read <- readResult{line: line, err: err}
	}()

	select {
	case <-ctx.Done():
		_ = c.kill()

		if c.stdoutPipe != nil {
			_ = c.stdoutPipe.Close()
		}

		<-read

		return response{}, fmt.Errorf("adapter %s: %w%s", req.Op, ctx.Err(), c.stderrSuffix())
	case result := <-read:
		if result.err != nil {
			_ = c.kill()
			<-c.wait()

			return response{}, fmt.Errorf("adapter %s: %w%s", req.Op, result.err, c.stderrSuffix())
		}

		var resp response
		if err := json.Unmarshal(result.line, &resp); err != nil {
			return response{}, fmt.Errorf("adapter %s: invalid response: %w%s", req.Op, err, c.stderrSuffix())
		}

		return resp, nil
	}
}

func (c *Client) stderrSuffix() string {
	tail := c.tail.String()
	if tail == "" {
		return ""
	}

	return ": stderr: " + tail
}

func (c *Client) kill() error {
	if c.cmd.Process == nil {
		return nil
	}

	return killGroup(c.cmd)
}

func killGroup(cmd *exec.Cmd) error {
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}

	return err
}
