package sandbox

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type cubeRecorder struct {
	mu       sync.Mutex
	status   int
	calls    []string
	key      string
	scripts  []string
	content  string
	version  string
	create   map[string]any
	extend   map[string]any
	snapshot map[string]any
	rollback map[string]any

	createFailures int
}

type cubeReply struct {
	stdout []string
	stderr []string
	exit   int
	noEnd  bool
	block  bool
}

func (r *cubeRecorder) store(req *http.Request, body map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = append(r.calls, req.Method+" "+req.URL.Path)
	r.key = req.Header.Get(cubeKeyHeader)

	switch {
	case req.URL.Path == "/sandboxes":
		r.create = body
	case strings.HasSuffix(req.URL.Path, "/timeout"):
		r.extend = body
	case strings.HasSuffix(req.URL.Path, "/snapshots"):
		r.snapshot = body
	case strings.HasSuffix(req.URL.Path, "/rollback"):
		r.rollback = body
	}
}

func (r *cubeRecorder) storeExec(req *http.Request, script string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = append(r.calls, req.Method+" "+req.URL.Path)
	r.scripts = append(r.scripts, script)
	r.content = req.Header.Get("Content-Type")
	r.version = req.Header.Get("Connect-Protocol-Version")
}

func (r *cubeRecorder) get(field *map[string]any) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()

	return *field
}

func (r *cubeRecorder) callList() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string(nil), r.calls...)
}

func (r *cubeRecorder) scriptList() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string(nil), r.scripts...)
}

func (r *cubeRecorder) connect() (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.content, r.version
}

func (r *cubeRecorder) header() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.key
}

func (r *cubeRecorder) setCreateFailures(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.createFailures = n
}

func (r *cubeRecorder) takeCreateFailure() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.createFailures <= 0 {
		return false
	}

	r.createFailures--

	return true
}

func newCubeTestServer(t *testing.T, createStatus int) (*httptest.Server, *cubeRecorder) {
	t.Helper()

	return newCubeServer(t, createStatus, cubeReply{stdout: []string{"ok\n"}})
}

func newCubeServer(t *testing.T, createStatus int, reply cubeReply) (*httptest.Server, *cubeRecorder) {
	t.Helper()

	rec := &cubeRecorder{status: createStatus}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.URL.Path, cubeExecCall) {
			cubeServeExec(t, w, req, rec, reply)

			return
		}

		body := map[string]any{}

		if req.Body != nil {
			_ = json.NewDecoder(req.Body).Decode(&body)
		}

		rec.store(req, body)

		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/sandboxes":
			if rec.takeCreateFailure() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"code":500,"message":"no more resource"}`))

				return
			}

			if rec.status != http.StatusCreated {
				w.WriteHeader(rec.status)
				_, _ = w.Write([]byte(`{"message":"boom"}`))

				return
			}

			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"sandboxID":"sb-1","templateID":"tpl-1","clientID":"c-1"}`))
		case strings.HasSuffix(req.URL.Path, "/timeout"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(req.URL.Path, "/snapshots"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"snapshotID":"snap-1","names":["bench-1"],"mode":"full"}`))
		case strings.HasSuffix(req.URL.Path, "/rollback"):
			_, _ = w.Write([]byte(`{"sandboxID":"sb-1","snapshotID":"snap-1","operationID":"op-1","status":"completed"}`))
		case req.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	t.Cleanup(srv.Close)

	return srv, rec
}

func cubeServeExec(t *testing.T, w http.ResponseWriter, req *http.Request, rec *cubeRecorder, reply cubeReply) {
	t.Helper()

	raw, err := io.ReadAll(req.Body)
	if err != nil {
		t.Errorf("read exec body: %v", err)

		return
	}

	rec.storeExec(req, cubeTestScript(t, raw))

	if reply.block {
		<-req.Context().Done()

		return
	}

	w.Header().Set("Content-Type", cubeConnectType)
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)

	write := func(frame []byte) {
		if _, err := w.Write(frame); err != nil {
			return
		}

		if flusher != nil {
			flusher.Flush()
		}
	}

	write(cubeEncodeFrame([]byte(`{"event":{"start":{"pid":27}}}`)))

	for _, chunk := range reply.stdout {
		write(cubeTestData(t, chunk, ""))
	}

	for _, chunk := range reply.stderr {
		write(cubeTestData(t, "", chunk))
	}

	if !reply.noEnd {
		write(cubeTestEnd(t, reply.exit))
	}

	write(cubeTestTrailer(t, `{}`))
}

func cubeTestScript(t *testing.T, raw []byte) string {
	t.Helper()

	if len(raw) < cubeFrameHeaderSize {
		t.Fatalf("exec body: %d bytes, want frame header", len(raw))
	}

	size := binary.BigEndian.Uint32(raw[1:cubeFrameHeaderSize])
	if int(size) > len(raw)-cubeFrameHeaderSize {
		t.Fatalf("exec body: frame size %d exceeds %d bytes", size, len(raw)-cubeFrameHeaderSize)
	}

	var body cubeProcessRequest
	if err := json.Unmarshal(raw[cubeFrameHeaderSize:cubeFrameHeaderSize+size], &body); err != nil {
		t.Fatalf("decode exec body: %v", err)
	}

	if body.Process.Cmd != "sh" || len(body.Process.Args) != 2 || body.Process.Args[0] != "-c" {
		t.Fatalf("exec process: got %+v", body.Process)
	}

	return body.Process.Args[1]
}

func cubeTestMessage(t *testing.T, msg cubeStreamMessage) []byte {
	t.Helper()

	payload, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}

	return cubeEncodeFrame(payload)
}

func cubeTestData(t *testing.T, stdout, stderr string) []byte {
	t.Helper()

	return cubeTestMessage(t, cubeStreamMessage{Event: &cubeStreamEvent{Data: &cubeDataEvent{
		Stdout: base64.StdEncoding.EncodeToString([]byte(stdout)),
		Stderr: base64.StdEncoding.EncodeToString([]byte(stderr)),
	}}})
}

func cubeTestEnd(t *testing.T, code int) []byte {
	t.Helper()

	return cubeTestMessage(t, cubeStreamMessage{Event: &cubeStreamEvent{End: &cubeEndEvent{
		Exited:   true,
		Status:   "exit status " + strconv.Itoa(code),
		ExitCode: &code,
	}}})
}

func cubeTestTrailer(t *testing.T, body string) []byte {
	t.Helper()

	frame := cubeEncodeFrame([]byte(body))
	frame[0] = cubeFlagEndStream

	return frame
}

func newCubeDriver(t *testing.T, endpoint string) *Cube {
	t.Helper()

	drv, err := NewCube(CubeConfig{
		Endpoint:   endpoint,
		TemplateID: "tpl-1",
		AccessKey:  "secret",
	})
	if err != nil {
		t.Fatal(err)
	}

	return drv
}

func newCubeReady(t *testing.T, endpoint string) *Cube {
	t.Helper()

	drv := newCubeDriver(t, endpoint)
	drv.id = "sb-1"
	drv.started = true

	return drv
}

func cubeHostDirs(t *testing.T) HostDirs {
	t.Helper()

	root := t.TempDir()

	return HostDirs{
		Root: root,
		Work: t.TempDir(),
		Home: t.TempDir(),
	}
}

func TestCubeLifecycle(t *testing.T) {
	srv, rec := newCubeTestServer(t, http.StatusCreated)
	drv := newCubeDriver(t, srv.URL)

	ctx := context.Background()

	if drv.Name() != "cube" {
		t.Fatalf("Name: got %q, want cube", drv.Name())
	}

	if err := drv.Prepare(ctx, cubeHostDirs(t)); err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	if err := drv.Guard(ctx); err != nil {
		t.Fatalf("Guard: %v", err)
	}

	out, err := drv.Exec(ctx, "true", time.Second)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}

	if string(out) != "ok\n" {
		t.Fatalf("Exec out: got %q, want ok", out)
	}

	if err := drv.CPSnapshot(ctx, time.Minute); err != nil {
		t.Fatalf("CPSnapshot: %v", err)
	}

	if err := drv.CPRestore(ctx, time.Minute); err != nil {
		t.Fatalf("CPRestore: %v", err)
	}

	if err := drv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if err := drv.Close(); err != nil {
		t.Fatalf("Close twice: %v", err)
	}

	if got := rec.get(&rec.create)["templateID"]; got != "tpl-1" {
		t.Fatalf("create templateID: got %v, want tpl-1", got)
	}

	if got := rec.get(&rec.extend)["timeout"]; got != float64(DefaultCubeLifetime/time.Second) {
		t.Fatalf("extend timeout: got %v, want %v", got, DefaultCubeLifetime/time.Second)
	}

	snap := rec.get(&rec.snapshot)

	if got := snap["mode"]; got != cubeSnapshotMode {
		t.Fatalf("snapshot mode: got %v, want %s", got, cubeSnapshotMode)
	}

	if name, _ := snap["name"].(string); !strings.HasPrefix(name, cubeSnapshotPrefix) {
		t.Fatalf("snapshot name: got %q, want prefix %s", name, cubeSnapshotPrefix)
	}

	if got := rec.get(&rec.rollback)["snapshotID"]; got != "snap-1" {
		t.Fatalf("rollback snapshotID: got %v, want snap-1", got)
	}

	if got := rec.header(); got != "secret" {
		t.Fatalf("auth header: got %q, want secret", got)
	}

	want := []string{
		"POST /sandboxes",
		"POST /sandboxes/sb-1/timeout",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandbox/sb-1/49983/process.Process/Start",
		"POST /sandboxes/sb-1/snapshots",
		"POST /sandboxes/sb-1/rollback",
		"DELETE /sandboxes/sb-1",
	}

	if got := rec.callList(); !slices.Equal(got, want) {
		t.Fatalf("calls: got %v, want %v", got, want)
	}

	scripts := rec.scriptList()

	if len(scripts) != 8 {
		t.Fatalf("exec scripts: got %v, want 8 calls", scripts)
	}

	if !strings.Contains(scripts[0], "mkdir -p "+containerWork) {
		t.Fatalf("prepare script: got %q", scripts[0])
	}

	if scripts[7] != "true" {
		t.Fatalf("exec script: got %q, want true", scripts[7])
	}
}

func cubeCountCalls(calls []string, want string) int {
	count := 0

	for _, call := range calls {
		if call == want {
			count++
		}
	}

	return count
}

func TestCubeCreateRetryNoResource(t *testing.T) {
	srv, rec := newCubeTestServer(t, http.StatusCreated)
	rec.setCreateFailures(2)

	drv := newCubeDriver(t, srv.URL)
	drv.createDelay = []time.Duration{time.Millisecond, time.Millisecond}

	if err := drv.Prepare(context.Background(), cubeHostDirs(t)); err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	if creates := cubeCountCalls(rec.callList(), "POST /sandboxes"); creates != 3 {
		t.Fatalf("create calls: got %d, want 3", creates)
	}

	if drv.id != "sb-1" || !drv.started {
		t.Fatalf("sandbox: got id %q, started %v", drv.id, drv.started)
	}
}

func TestCubeCreateRetryContextDone(t *testing.T) {
	srv, rec := newCubeTestServer(t, http.StatusInternalServerError)
	drv := newCubeDriver(t, srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := drv.Prepare(ctx, cubeHostDirs(t))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Prepare: got %v, want deadline exceeded", err)
	}

	if creates := cubeCountCalls(rec.callList(), "POST /sandboxes"); creates != 1 {
		t.Fatalf("create calls: got %d, want 1", creates)
	}
}

func TestCubePrepareCopyIn(t *testing.T) {
	srv, rec := newCubeServer(t, http.StatusCreated, cubeReply{stdout: []string{"ok\n"}})
	drv := newCubeDriver(t, srv.URL)

	host := cubeHostDirs(t)

	big := strings.Repeat("unlucky-fixture-payload-012345\n", 24000)

	files := map[string]string{
		"notes.txt":         "hello\n",
		"nested/deep.bin":   big,
		"nested/empty.file": "",
	}

	for name, body := range files {
		path := filepath.Join(host.Work, name)

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := drv.Prepare(context.Background(), host); err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	scripts := rec.scriptList()

	if len(scripts) < 4 {
		t.Fatalf("scripts: got %v", scripts)
	}

	if !strings.HasPrefix(scripts[0], "mkdir -p "+containerWork) {
		t.Fatalf("trees script: got %q", scripts[0])
	}

	workScripts := scripts[1:]

	reset := "rm -rf '" + containerWork + "' && mkdir -p '" + containerWork + "' && : >"
	if !strings.HasPrefix(workScripts[0], reset) {
		t.Fatalf("reset script: got %q", workScripts[0])
	}

	chunks := cubeTestChunks(t, workScripts[1:])
	if len(chunks) < 2 {
		t.Fatalf("chunks: got %d, want more than one", len(chunks))
	}

	extract := workScripts[len(chunks)+1]
	if !strings.HasPrefix(extract, "base64 -d ") {
		t.Fatalf("extract script: got %q", extract)
	}

	if !strings.Contains(extract, "tar -xpf - -C '"+containerWork+"'") {
		t.Fatalf("extract script: got %q", extract)
	}

	if !strings.Contains(extract, "rm -f '"+containerScratch+"/"+cubeFixtureName+"'") {
		t.Fatalf("extract script: got %q, want fixture cleanup", extract)
	}

	archive, err := base64.StdEncoding.DecodeString(strings.Join(chunks, ""))
	if err != nil {
		t.Fatalf("decode chunks: %v", err)
	}

	got := cubeTestTarFiles(t, archive)

	if len(got) != len(files) {
		t.Fatalf("tar entries: got %v, want %v", got, len(files))
	}

	for name, body := range files {
		if got[name] != body {
			t.Fatalf("tar entry %s: got %d bytes, want %d", name, len(got[name]), len(body))
		}
	}

	homeScripts := workScripts[len(chunks)+2:]
	if len(homeScripts) == 0 || !strings.HasPrefix(homeScripts[0], "rm -rf '"+containerHome+"'") {
		t.Fatalf("home reset script: got %v", homeScripts)
	}
}

func cubeTestChunks(t *testing.T, scripts []string) []string {
	t.Helper()

	suffix := "' >> '" + containerScratch + "/" + cubeFixtureName + "'"
	limit := base64.StdEncoding.EncodedLen(cubeChunkBytes)

	var chunks []string

	for _, script := range scripts {
		if !strings.HasPrefix(script, "printf %s '") {
			break
		}

		chunk := strings.TrimSuffix(strings.TrimPrefix(script, "printf %s '"), suffix)

		if len(chunk) > limit {
			t.Fatalf("chunk: %d chars, want at most %d", len(chunk), limit)
		}

		chunks = append(chunks, chunk)
	}

	return chunks
}

func cubeTestTarFiles(t *testing.T, archive []byte) map[string]string {
	t.Helper()

	reader := tar.NewReader(bytes.NewReader(archive))
	files := map[string]string{}

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			t.Fatalf("read tar: %v", err)
		}

		if header.Typeflag != tar.TypeReg {
			continue
		}

		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read %s: %v", header.Name, err)
		}

		files[strings.TrimPrefix(header.Name, "./")] = string(body)
	}

	return files
}

func TestCubeExecStitchesChunks(t *testing.T) {
	srv, rec := newCubeServer(t, http.StatusCreated, cubeReply{
		stdout: []string{"hello ", "", "world"},
		stderr: []string{"warn"},
	})
	drv := newCubeReady(t, srv.URL)

	out, err := drv.Exec(context.Background(), "echo hello", time.Second)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}

	if string(out) != "hello world" {
		t.Fatalf("Exec: got %q, want hello world", out)
	}

	if got := rec.scriptList(); len(got) != 1 || got[0] != "echo hello" {
		t.Fatalf("scripts: got %v", got)
	}

	content, version := rec.connect()
	if content != cubeConnectType {
		t.Fatalf("content type: got %q, want %q", content, cubeConnectType)
	}

	if version != cubeConnectVersion {
		t.Fatalf("connect version: got %q, want %q", version, cubeConnectVersion)
	}
}

func TestCubeExecNonZeroExit(t *testing.T) {
	srv, _ := newCubeServer(t, http.StatusCreated, cubeReply{
		stdout: []string{"partial"},
		stderr: []string{"boom"},
		exit:   7,
	})
	drv := newCubeReady(t, srv.URL)

	out, err := drv.Exec(context.Background(), "false", time.Second)
	if err == nil {
		t.Fatal("Exec: want error, got nil")
	}

	if !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("Exec: got %q, want exit status 7", err)
	}

	if string(out) != "partial" {
		t.Fatalf("Exec out: got %q, want partial", out)
	}
}

func TestCubeExecWithoutEnd(t *testing.T) {
	srv, _ := newCubeServer(t, http.StatusCreated, cubeReply{
		stdout: []string{"partial"},
		noEnd:  true,
	})
	drv := newCubeReady(t, srv.URL)

	out, err := drv.Exec(context.Background(), "cat", time.Second)
	if err == nil {
		t.Fatal("Exec: want error, got nil")
	}

	if !strings.Contains(err.Error(), "without exit status") {
		t.Fatalf("Exec: got %q, want missing exit status", err)
	}

	if string(out) != "partial" {
		t.Fatalf("Exec out: got %q, want partial", out)
	}
}

func TestCubeExecTimeout(t *testing.T) {
	srv, _ := newCubeServer(t, http.StatusCreated, cubeReply{block: true})
	drv := newCubeReady(t, srv.URL)

	if _, err := drv.Exec(context.Background(), "sleep 60", 50*time.Millisecond); err == nil {
		t.Fatal("Exec: want timeout error, got nil")
	} else if !strings.Contains(err.Error(), "timeout after") {
		t.Fatalf("Exec: got %q, want timeout", err)
	}
}

func TestCubeCaptureRoots(t *testing.T) {
	archive := cubeTestTar(t, map[string]string{"notes.txt": "hello\n", "nested/deep.txt": "deep\n"})

	srv, rec := newCubeServer(t, http.StatusCreated, cubeReply{
		stdout: cubeSplitChunks(string(archive), 7),
	})
	drv := newCubeReady(t, srv.URL)

	hostDir := t.TempDir()

	roots, undo, err := drv.CaptureRoots(hostDir)
	if err != nil {
		t.Fatalf("CaptureRoots: %v", err)
	}

	if len(roots) != 2 || roots[0].Name != "work" || roots[1].Name != "home" {
		t.Fatalf("roots: got %+v", roots)
	}

	for _, root := range roots {
		data, err := os.ReadFile(root.Dir + "/notes.txt")
		if err != nil {
			t.Fatalf("%s notes: %v", root.Name, err)
		}

		if string(data) != "hello\n" {
			t.Fatalf("%s notes: got %q", root.Name, data)
		}
	}

	scripts := rec.scriptList()
	if len(scripts) != 2 || !strings.HasPrefix(scripts[0], "tar --sparse -C "+containerWork) {
		t.Fatalf("capture scripts: got %v", scripts)
	}

	undo()

	if _, err := os.ReadFile(hostDir + "/work/notes.txt"); err == nil {
		t.Fatal("undo: work tree still present")
	}
}

func TestCubeSnapshotContextDeadline(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}

		<-release
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	drv := newCubeReady(t, srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	begin := time.Now()

	err := drv.CPSnapshot(ctx, time.Minute)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CPSnapshot: got %v, want deadline exceeded", err)
	}

	if elapsed := time.Since(begin); elapsed > 5*time.Second {
		t.Fatalf("CPSnapshot: blocked %s, want short context to win", elapsed)
	}

	select {
	case <-started:
	default:
		t.Fatal("CPSnapshot: server did not receive request")
	}
}

func TestCubeSnapshotOutlastsDefaultTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		time.Sleep(300 * time.Millisecond)

		switch {
		case strings.HasSuffix(req.URL.Path, "/snapshots"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"snapshotID":"snap-1","names":["bench-1"],"mode":"full"}`))
		case strings.HasSuffix(req.URL.Path, "/rollback"):
			_, _ = w.Write([]byte(`{"sandboxID":"sb-1","snapshotID":"snap-1","operationID":"op-1","status":"ok"}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)

	drv := newCubeReady(t, srv.URL)
	drv.client.http.Timeout = 50 * time.Millisecond

	if err := drv.client.post(context.Background(), "/sandboxes/sb-1/timeout", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("default post: got %v, want deadline exceeded", err)
	}

	if err := drv.CPSnapshot(context.Background(), time.Minute); err != nil {
		t.Fatalf("CPSnapshot: %v", err)
	}

	if err := drv.CPRestore(context.Background(), time.Minute); err != nil {
		t.Fatalf("CPRestore: %v", err)
	}
}

func TestCubeProxyURL(t *testing.T) {
	cases := []struct {
		endpoint string
		want     string
	}{
		{endpoint: "http://127.0.0.1:3000", want: "http://127.0.0.1:80"},
		{endpoint: "http://127.0.0.1:80", want: "http://127.0.0.1:80"},
		{endpoint: "http://cube.example", want: "http://cube.example"},
		{endpoint: "http://cube.example/", want: "http://cube.example"},
		{endpoint: "http://cube.example:9999", want: "http://cube.example:9999"},
	}

	for _, tc := range cases {
		got, err := cubeProxyURL(tc.endpoint)
		if err != nil {
			t.Fatalf("%s: %v", tc.endpoint, err)
		}

		if got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.endpoint, got, tc.want)
		}
	}

	if _, err := cubeProxyURL("::"); err == nil {
		t.Fatal("cubeProxyURL: want error for invalid endpoint")
	}
}

func cubeTestTar(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer

	writer := tar.NewWriter(&buf)

	for name, body := range files {
		header := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}

		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if _, err := writer.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func cubeSplitChunks(body string, size int) []string {
	chunks := make([]string, 0, len(body)/size+1)

	for len(body) > 0 {
		n := min(size, len(body))
		chunks = append(chunks, body[:n])
		body = body[n:]
	}

	return chunks
}
