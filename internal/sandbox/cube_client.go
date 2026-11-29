package sandbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	cubeKeyHeader       = "X-E2b-Api-Key"
	DefaultCubeTimeout  = 60 * time.Second
	cubeBodyLimit       = 1 << 20
	cubeStderrLimit     = 1 << 20
	cubeFrameHeaderSize = 5
	cubeFlagEndStream   = 0x02
	cubeConnectType     = "application/connect+json"
	cubeConnectVersion  = "1"
	cubeExecPort        = "49983"
	cubeExecCall        = "/process.Process/Start"
	cubeProxyPort       = "80"
)

type cubeClient struct {
	endpoint  string
	proxy     string
	accessKey string
	http      *http.Client
}

type cubeProcessRequest struct {
	Process cubeProcessSpec `json:"process"`
}

type cubeProcessSpec struct {
	Cmd  string            `json:"cmd"`
	Args []string          `json:"args"`
	Envs map[string]string `json:"envs"`
	Cwd  string            `json:"cwd"`
}

type cubeStreamFrame struct {
	Flags   byte
	Payload []byte
}

type cubeStreamMessage struct {
	Event *cubeStreamEvent `json:"event"`
}

type cubeStreamEvent struct {
	Data *cubeDataEvent `json:"data"`
	End  *cubeEndEvent  `json:"end"`
}

type cubeDataEvent struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

type cubeEndEvent struct {
	Exited   bool   `json:"exited"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exitCode"`
	Error    string `json:"error"`
}

type cubeTrailer struct {
	Error *cubeTrailerError `json:"error"`
}

type cubeTrailerError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type cubeHTTPError struct {
	Status int
	Body   string
}

func (e *cubeHTTPError) Error() string {
	return strconv.Itoa(e.Status) + " " + e.Body
}

func newCubeClient(endpoint, accessKey string, timeout time.Duration) (*cubeClient, error) {
	proxy, err := cubeProxyURL(endpoint)
	if err != nil {
		return nil, err
	}

	return &cubeClient{
		endpoint:  strings.TrimSuffix(endpoint, "/"),
		proxy:     proxy,
		accessKey: accessKey,
		http:      &http.Client{Timeout: timeout},
	}, nil
}

func cubeProxyURL(endpoint string) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("sandbox cube: parse endpoint: %w", err)
	}

	if parsed.Scheme == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("sandbox cube: invalid endpoint %q", endpoint)
	}

	host := parsed.Hostname()
	port := parsed.Port()

	switch port {
	case "":
	case "3000":
		host = net.JoinHostPort(host, cubeProxyPort)
	default:
		host = net.JoinHostPort(host, port)
	}

	return parsed.Scheme + "://" + host, nil
}

func (c *cubeClient) post(ctx context.Context, path string, in, out any) error {
	return c.do(ctx, http.MethodPost, path, in, out, 0)
}

func (c *cubeClient) postTimeout(ctx context.Context, path string, in, out any, timeout time.Duration) error {
	return c.do(ctx, http.MethodPost, path, in, out, timeout)
}

func (c *cubeClient) delete(ctx context.Context, path string) error {
	return c.do(ctx, http.MethodDelete, path, nil, nil, 0)
}

func (c *cubeClient) httpFor(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		return c.http
	}

	return &http.Client{Timeout: timeout, Transport: c.http.Transport}
}

func (c *cubeClient) do(ctx context.Context, method, path string, in, out any, timeout time.Duration) error {
	var body io.Reader = http.NoBody

	if in != nil {
		payload, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("marshal %s: %w", path, err)
		}

		body = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, body)
	if err != nil {
		return fmt.Errorf("request %s: %w", path, err)
	}

	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	if c.accessKey != "" {
		req.Header.Set(cubeKeyHeader, c.accessKey)
	}

	resp, err := c.httpFor(timeout).Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, cubeBodyLimit))
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &cubeHTTPError{Status: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}

	if out == nil {
		return nil
	}

	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}

	return nil
}

func (c *cubeClient) exec(ctx context.Context, sandboxID, cwd, script string, timeout time.Duration) ([]byte, []byte, int, error) {
	var out bytes.Buffer

	stderr, code, err := c.execStream(ctx, sandboxID, cwd, script, timeout, &out)
	if err != nil {
		return out.Bytes(), stderr, code, err
	}

	return out.Bytes(), stderr, code, nil
}

func (c *cubeClient) execStream(
	ctx context.Context, sandboxID, cwd, script string, timeout time.Duration, stdout io.Writer,
) ([]byte, int, error) {
	req, err := c.execRequest(ctx, sandboxID, cwd, script)
	if err != nil {
		return nil, 0, err
	}

	client := c.http
	if timeout > 0 {
		client = &http.Client{Timeout: timeout}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("cube: exec: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, cubeBodyLimit))

		return nil, 0, fmt.Errorf("cube: exec: %d %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	return readCubeStream(resp.Body, stdout)
}

func (c *cubeClient) execRequest(ctx context.Context, sandboxID, cwd, script string) (*http.Request, error) {
	payload, err := json.Marshal(cubeProcessRequest{Process: cubeProcessSpec{
		Cmd:  "sh",
		Args: []string{"-c", script},
		Envs: cubeGuestEnvs(),
		Cwd:  cwd,
	}})
	if err != nil {
		return nil, fmt.Errorf("cube: marshal process: %w", err)
	}

	target := c.proxy + "/sandbox/" + sandboxID + "/" + cubeExecPort + cubeExecCall

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(cubeEncodeFrame(payload)))
	if err != nil {
		return nil, fmt.Errorf("cube: exec request: %w", err)
	}

	req.Header.Set("Content-Type", cubeConnectType)
	req.Header.Set("Connect-Protocol-Version", cubeConnectVersion)

	return req, nil
}

func cubeEncodeFrame(payload []byte) []byte {
	frame := make([]byte, cubeFrameHeaderSize+len(payload))
	binary.BigEndian.PutUint32(frame[1:cubeFrameHeaderSize], uint32(len(payload)))
	copy(frame[cubeFrameHeaderSize:], payload)

	return frame
}

func readCubeFrame(stream io.Reader) (cubeStreamFrame, error) {
	header := make([]byte, cubeFrameHeaderSize)

	if _, err := io.ReadFull(stream, header); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return cubeStreamFrame{}, fmt.Errorf("truncated frame header: %w", err)
		}

		return cubeStreamFrame{}, err
	}

	size := binary.BigEndian.Uint32(header[1:cubeFrameHeaderSize])
	if size > cubeBodyLimit {
		return cubeStreamFrame{}, fmt.Errorf("frame too large: %d bytes", size)
	}

	payload := make([]byte, size)

	if _, err := io.ReadFull(stream, payload); err != nil {
		return cubeStreamFrame{}, fmt.Errorf("truncated frame body: %w", err)
	}

	return cubeStreamFrame{Flags: header[0], Payload: payload}, nil
}

func readCubeStream(stream io.Reader, stdout io.Writer) ([]byte, int, error) {
	var (
		stderr   bytes.Buffer
		exitCode int
		ended    bool
	)

	for {
		frame, err := readCubeFrame(stream)
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return stderr.Bytes(), exitCode, fmt.Errorf("cube: read stream: %w", err)
		}

		if frame.Flags&cubeFlagEndStream != 0 {
			if err := cubeStreamError(frame.Payload); err != nil {
				return stderr.Bytes(), exitCode, err
			}

			break
		}

		if len(frame.Payload) == 0 {
			continue
		}

		var msg cubeStreamMessage
		if err := json.Unmarshal(frame.Payload, &msg); err != nil {
			return stderr.Bytes(), exitCode, fmt.Errorf("cube: decode frame: %w", err)
		}

		if msg.Event == nil {
			continue
		}

		if data := msg.Event.Data; data != nil {
			if err := cubeWriteChunk(stdout, data.Stdout); err != nil {
				return stderr.Bytes(), exitCode, err
			}

			if err := cubeChunkInto(&stderr, data.Stderr); err != nil {
				return stderr.Bytes(), exitCode, err
			}
		}

		if end := msg.Event.End; end != nil {
			code, err := cubeExitCode(*end)
			if err != nil {
				return stderr.Bytes(), exitCode, err
			}

			exitCode = code
			ended = true

			break
		}
	}

	if !ended {
		return stderr.Bytes(), exitCode, errors.New("cube: exec: stream ended without exit status")
	}

	return stderr.Bytes(), exitCode, nil
}

func cubeStreamError(payload []byte) error {
	if len(payload) == 0 {
		return nil
	}

	var trailer cubeTrailer
	if err := json.Unmarshal(payload, &trailer); err != nil {
		return fmt.Errorf("cube: decode trailer: %w", err)
	}

	if trailer.Error == nil || trailer.Error.Code == "" {
		return nil
	}

	return fmt.Errorf("cube: exec: %s: %s", trailer.Error.Code, trailer.Error.Message)
}

func cubeDecodeChunk(encoded string) ([]byte, error) {
	if encoded == "" {
		return nil, nil
	}

	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("cube: decode chunk: %w", err)
	}

	return decoded, nil
}

func cubeWriteChunk(dst io.Writer, encoded string) error {
	chunk, err := cubeDecodeChunk(encoded)
	if err != nil {
		return err
	}

	if len(chunk) == 0 {
		return nil
	}

	if _, err := dst.Write(chunk); err != nil {
		return fmt.Errorf("cube: write stdout: %w", err)
	}

	return nil
}

func cubeChunkInto(dst *bytes.Buffer, encoded string) error {
	chunk, err := cubeDecodeChunk(encoded)
	if err != nil {
		return err
	}

	if len(chunk) == 0 || dst.Len() >= cubeStderrLimit {
		return nil
	}

	if room := cubeStderrLimit - dst.Len(); len(chunk) > room {
		chunk = chunk[:room]
	}

	_, _ = dst.Write(chunk)

	return nil
}

func cubeExitCode(end cubeEndEvent) (int, error) {
	if end.ExitCode != nil {
		return *end.ExitCode, nil
	}

	for _, text := range []string{end.Status, end.Error} {
		if code, ok := cubeStatusCode(text); ok {
			return code, nil
		}
	}

	if end.Status == "" && end.Error == "" {
		return 0, nil
	}

	return 0, fmt.Errorf("cube: exec: %s", strings.TrimSpace(end.Status+" "+end.Error))
}

func cubeStatusCode(status string) (int, bool) {
	fields := strings.Fields(status)
	if len(fields) == 0 {
		return 0, false
	}

	code, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return 0, false
	}

	return code, true
}
