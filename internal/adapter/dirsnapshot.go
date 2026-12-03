package adapter

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"

	"github.com/saromanov/unlucky-agent/internal/baseline"
)

const dirsnapshotVersion = "1.0.0"

func ServeDirsnapshot(in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	encoder := json.NewEncoder(out)

	for scanner.Scan() {
		var req request

		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			if werr := encoder.Encode(response{Error: "invalid request: " + err.Error()}); werr != nil {
				return werr
			}

			continue
		}

		resp := dirsnapshotCall(req)

		if err := encoder.Encode(resp); err != nil {
			return err
		}

		if req.Op == "teardown" && resp.OK {
			return nil
		}
	}

	return scanner.Err()
}

func dirsnapshotCall(req request) response {
	switch req.Op {
	case "handshake":
		return response{
			OK:           true,
			Protocol:     Protocol,
			ID:           "dirsnapshot",
			Tier:         "staging",
			Version:      dirsnapshotVersion,
			Capabilities: []string{"prepare", "checkpoint", "restore", "attribution"},
		}
	case "prepare":
		return response{OK: true}
	case "checkpoint":
		return dirsnapshotCheckpoint(req)
	case "restore":
		return dirsnapshotRestore(req)
	case "attribution":
		return response{OK: true, Data: map[string]string{"adapter": "dirsnapshot"}}
	case "teardown":
		return response{OK: true}
	default:
		return response{Error: fmt.Sprintf("unknown op %q", req.Op)}
	}
}

func dirsnapshotCheckpoint(req request) response {
	if req.Work == "" || req.Home == "" || req.Scratch == "" {
		return response{Error: "checkpoint needs work, home and scratch"}
	}

	work := req.Scratch + "/work"
	home := req.Scratch + "/home"

	if err := baseline.PerfectSnapshot(req.Work, req.Home, work, home); err != nil {
		return response{Error: err.Error()}
	}

	return response{OK: true, Data: map[string]string{"checkpoint": "dirsnapshot"}}
}

func dirsnapshotRestore(req request) response {
	if req.Work == "" || req.Home == "" || req.Scratch == "" {
		return response{Error: "restore needs work, home and scratch"}
	}

	work := req.Scratch + "/work"
	home := req.Scratch + "/home"

	if err := baseline.PerfectRestore(work, home, req.Work, req.Home, req.Preserve); err != nil {
		return response{Error: err.Error()}
	}

	return response{OK: true}
}
