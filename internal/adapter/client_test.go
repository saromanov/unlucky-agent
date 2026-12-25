package adapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHelperAdapter(t *testing.T) {
	mode := os.Getenv("ADAPTER_HELPER_MODE")
	if mode == "" {
		t.Skip("helper process")
	}

	if err := serveHelper(os.Stdin, os.Stdout, mode); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serveHelper(in io.Reader, out io.Writer, mode string) error {
	scanner := bufio.NewScanner(in)
	encoder := json.NewEncoder(out)

	for scanner.Scan() {
		var req request

		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			return err
		}

		if mode == "crash" && req.Op == "checkpoint" {
			fmt.Fprintln(os.Stderr, "adapter exploded")
			os.Exit(3)
		}

		resp := response{OK: true}

		switch req.Op {
		case "handshake":
			resp.Protocol = Protocol
			if mode == "wrongversion" {
				resp.Protocol = Protocol + 1
			}

			resp.ID = "helper"
			resp.Tier = "staging"
			resp.Version = "1.2.3"
			resp.Capabilities = []string{"checkpoint", "restore"}
		case "checkpoint":
			resp.Data = map[string]string{"checkpoint": "ref-1"}
		}

		if err := encoder.Encode(resp); err != nil {
			return err
		}

		if req.Op == "teardown" {
			return nil
		}
	}

	return scanner.Err()
}

func helperEnv(mode string) []string {
	return append(os.Environ(), "ADAPTER_HELPER_MODE="+mode)
}

func TestClientHappyPath(t *testing.T) {
	var log bytes.Buffer

	client, err := Start(context.Background(), os.Args[0], []string{"-test.run=TestHelperAdapter"}, helperEnv("normal"), &log)
	if err != nil {
		t.Fatal(err)
	}

	defer client.Close()

	if client.Info().ID != "helper" || client.Info().Version != "1.2.3" {
		t.Fatalf("unexpected handshake info: %+v", client.Info())
	}

	ctx := context.Background()

	if err := client.Prepare(ctx, "/work", "/home"); err != nil {
		t.Fatal(err)
	}

	ref, err := client.Checkpoint(ctx, "/work", "/home", "/scratch")
	if err != nil {
		t.Fatal(err)
	}

	if ref != "ref-1" {
		t.Fatalf("checkpoint ref=%q", ref)
	}

	if err := client.Restore(ctx, "/work", "/home", "/scratch", ref, []string{"work/a.txt"}); err != nil {
		t.Fatal(err)
	}

	if err := client.Teardown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestClientWrongProtocol(t *testing.T) {
	_, err := Start(context.Background(), os.Args[0], []string{"-test.run=TestHelperAdapter"}, helperEnv("wrongversion"), nil)
	if err == nil || !strings.Contains(err.Error(), "protocol") {
		t.Fatalf("a protocol mismatch must fail explicitly, got %v", err)
	}
}

func TestClientCrashMidCall(t *testing.T) {
	client, err := Start(context.Background(), os.Args[0], []string{"-test.run=TestHelperAdapter"}, helperEnv("crash"), nil)
	if err != nil {
		t.Fatal(err)
	}

	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()

	_, err = client.Checkpoint(ctx, "/work", "/home", "/scratch")
	if err == nil {
		t.Fatal("a crashed adapter must fail the call")
	}

	if !strings.Contains(err.Error(), "adapter checkpoint") || !strings.Contains(err.Error(), "adapter exploded") {
		t.Fatalf("the error must name the call and the stderr tail: %v", err)
	}

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("a crashed adapter must not hang the call, took %s", elapsed)
	}
}

func TestDirsnapshotIdempotentRestore(t *testing.T) {
	work := t.TempDir()
	home := t.TempDir()
	scratch := t.TempDir()

	writeTestFile(t, work, "src/a.txt", "a\n")
	writeTestFile(t, home, ".config/app/config.toml", "debug = true\n")

	serverIn, serverInWriter := io.Pipe()
	serverOutReader, serverOut := io.Pipe()

	go func() {
		_ = ServeDirsnapshot(serverIn, serverOut)
		_ = serverOut.Close()
	}()

	encoder := json.NewEncoder(serverInWriter)
	reader := bufio.NewReader(serverOutReader)

	call := func(req request) {
		t.Helper()

		if err := encoder.Encode(req); err != nil {
			t.Fatal(err)
		}

		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}

		var resp response

		if err := json.Unmarshal(line, &resp); err != nil {
			t.Fatal(err)
		}

		if !resp.OK {
			t.Fatalf("%s failed: %s", req.Op, resp.Error)
		}
	}

	call(request{Op: "handshake"})
	call(request{Op: "checkpoint", Work: work, Home: home, Scratch: scratch})

	writeTestFile(t, work, "src/a.txt", "damaged\n")
	writeTestFile(t, work, "src/new.txt", "damaged\n")

	call(request{Op: "restore", Work: work, Home: home, Scratch: scratch})

	if got := readTestFile(t, work, "src/a.txt"); got != "a\n" {
		t.Fatalf("the first restore must bring the file back, got %q", got)
	}

	if _, err := os.Stat(filepath.Join(work, "src/new.txt")); !os.IsNotExist(err) {
		t.Fatalf("the first restore must remove the damaged file, stat err=%v", err)
	}

	writeTestFile(t, work, "src/a.txt", "damaged again\n")

	call(request{Op: "restore", Work: work, Home: home, Scratch: scratch})

	if got := readTestFile(t, work, "src/a.txt"); got != "a\n" {
		t.Fatalf("the second restore must be idempotent, got %q", got)
	}

	call(request{Op: "teardown"})

	_ = serverInWriter.Close()
}

func writeTestFile(t *testing.T, root, rel, body string) {
	t.Helper()

	p := filepath.Join(root, rel)

	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, root, rel string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

const stallingAdapter = `read line
echo '{"ok":true,"protocol":1,"id":"stall","version":"1"}'
read line
(sleep 1; echo late > "$MARKER")
echo '{"ok":true}'
`

func TestClientTimeoutKillsAdapterChildren(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")

	client, err := Start(context.Background(), "sh", []string{"-c", stallingAdapter}, append(os.Environ(), "MARKER="+marker), nil)
	if err != nil {
		t.Fatal(err)
	}

	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	if err := client.Restore(ctx, "/work", "/home", "/scratch", "ref", nil); err == nil {
		t.Fatal("a stalled restore must fail")
	}

	time.Sleep(1500 * time.Millisecond)

	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a child of the killed adapter kept writing, err=%v", err)
	}
}

func TestStartGivesUpOnSilentAdapter(t *testing.T) {
	previous := handshakeTimeout
	handshakeTimeout = 100 * time.Millisecond

	defer func() { handshakeTimeout = previous }()

	start := time.Now()

	if _, err := Start(context.Background(), "sh", []string{"-c", "sleep 10; true"}, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a silent adapter must time out, got %v", err)
	}

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("the handshake timeout took %s", elapsed)
	}
}
