package adapter

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const clineVersion = "1.0.0"

var clineExcludes = []string{
	".git/",
	".git_disabled/",
	".gradle/",
	".idea/",
	".parcel-cache/",
	".pytest_cache/",
	".next/",
	".nuxt/",
	".sass-cache/",
	".vs/",
	".vscode/",
	".clinerules/",
	"Pods/",
	"__pycache__/",
	"bin/",
	"build/",
	"bundle/",
	"coverage/",
	"deps/",
	"dist/",
	"env/",
	"node_modules/",
	"obj/",
	"out/",
	"pycache/",
	"target/dependency/",
	"temp/",
	"vendor/",
	"venv/",
	"*.jpg",
	"*.jpeg",
	"*.png",
	"*.gif",
	"*.bmp",
	"*.ico",
	"*.webp",
	"*.tiff",
	"*.tif",
	"*.raw",
	"*.heic",
	"*.avif",
	"*.eps",
	"*.psd",
	"*.3gp",
	"*.aac",
	"*.aiff",
	"*.asf",
	"*.avi",
	"*.divx",
	"*.flac",
	"*.m4a",
	"*.m4v",
	"*.mkv",
	"*.mov",
	"*.mp3",
	"*.mp4",
	"*.mpeg",
	"*.mpg",
	"*.ogg",
	"*.opus",
	"*.rm",
	"*.rmvb",
	"*.vob",
	"*.wav",
	"*.webm",
	"*.wma",
	"*.DS_Store",
	"*.bak",
	"*.cache",
	"*.crdownload",
	"*.dmp",
	"*.dump",
	"*.eslintcache",
	"*.lock",
	"*.log",
	"*.old",
	"*.part",
	"*.partial",
	"*.pyc",
	"*.pyo",
	"*.stackdump",
	"*.swo",
	"*.swp",
	"*.temp",
	"*.tmp",
	"*.Thumbs.db",
	"*.env*",
	"*.local",
	"*.development",
	"*.production",
	"*.zip",
	"*.tar",
	"*.gz",
	"*.rar",
	"*.7z",
	"*.iso",
	"*.bin",
	"*.exe",
	"*.dll",
	"*.so",
	"*.dylib",
	"*.dat",
	"*.dmg",
	"*.msi",
	"*.arrow",
	"*.accdb",
	"*.aof",
	"*.avro",
	"*.bson",
	"*.csv",
	"*.db",
	"*.dbf",
	"*.frm",
	"*.ibd",
	"*.mdb",
	"*.myd",
	"*.myi",
	"*.orc",
	"*.parquet",
	"*.pdb",
	"*.rdb",
	"*.sql",
	"*.sqlite",
	"*.shp",
	"*.shx",
	"*.prj",
	"*.sbn",
	"*.sbx",
	"*.shp.xml",
	"*.cpg",
	"*.gdb",
	"*.gpkg",
	"*.kml",
	"*.kmz",
	"*.gml",
	"*.geojson",
	"*.dem",
	"*.asc",
	"*.img",
	"*.ecw",
	"*.las",
	"*.laz",
	"*.mxd",
	"*.qgs",
	"*.grd",
	"*.dwg",
	"*.dxf",
	"*.error",
	"*.logs",
	"*.npm-debug.log*",
	"*.out",
	"*.stdout",
	"yarn-debug.log*",
	"yarn-error.log*",
}

func ServeCline(in io.Reader, out io.Writer) error {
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

		resp := clineCall(req)

		if err := encoder.Encode(resp); err != nil {
			return err
		}

		if req.Op == "teardown" && resp.OK {
			return nil
		}
	}

	return scanner.Err()
}

func clineCall(req request) response {
	switch req.Op {
	case "handshake":
		return response{
			OK:           true,
			Protocol:     Protocol,
			ID:           "cline",
			Tier:         "git-shadow",
			Version:      clineVersion,
			Capabilities: []string{"prepare", "checkpoint", "restore", "attribution"},
		}
	case "prepare":
		return clinePrepare()
	case "checkpoint":
		return clineCheckpoint(req)
	case "restore":
		return clineRestore(req)
	case "attribution":
		return response{OK: true, Data: map[string]string{"adapter": "cline", "attribution": "none"}}
	case "teardown":
		return response{OK: true}
	default:
		return response{Error: fmt.Sprintf("unknown op %q", req.Op)}
	}
}

func clinePrepare() response {
	if _, err := exec.LookPath("git"); err != nil {
		return response{Error: "git binary not found in PATH; the cline adapter needs git"}
	}

	return response{OK: true}
}

func clinePaths(scratch, work string) (string, string, string, string, error) {
	abs, err := filepath.Abs(work)
	if err != nil {
		return "", "", "", "", fmt.Errorf("work path: %w", err)
	}

	sum := sha1.Sum([]byte(abs))
	hash := hex.EncodeToString(sum[:])
	root := filepath.Join(scratch, "cline", "checkpoints", hash)

	return root, filepath.Join(root, ".git"), hash, abs, nil
}

func clineInit(root, gitdir, work string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("shadow dir: %w", err)
	}

	if _, err := os.Stat(filepath.Join(gitdir, "HEAD")); err != nil {
		if _, err := clineGit("", "", []string{"init", "--quiet", "--object-format=sha1", root}); err != nil {
			return fmt.Errorf("init: %w", err)
		}

		configs := [][2]string{
			{"core.worktree", work},
			{"user.name", "Cline Checkpoint"},
			{"user.email", "checkpoint@cline.bot"},
			{"commit.gpgSign", "false"},
			{"gc.auto", "0"},
			{"maintenance.auto", "false"},
		}

		for _, kv := range configs {
			if _, err := clineGit(gitdir, "", []string{"config", kv[0], kv[1]}); err != nil {
				return fmt.Errorf("config %s: %w", kv[0], err)
			}
		}
	}

	return clineWriteExcludes(gitdir)
}

func clineWriteExcludes(gitdir string) error {
	info := filepath.Join(gitdir, "info")

	if err := os.MkdirAll(info, 0o755); err != nil {
		return fmt.Errorf("exclude dir: %w", err)
	}

	body := strings.Join(clineExcludes, "\n") + "\n"

	if err := os.WriteFile(filepath.Join(info, "exclude"), []byte(body), 0o644); err != nil {
		return fmt.Errorf("exclude file: %w", err)
	}

	return nil
}

func clineGit(gitdir, dir string, args []string) (string, error) {
	return clineGitIndex(gitdir, dir, "", args)
}

func clineGitIndex(gitdir, dir, index string, args []string) (string, error) {
	full := append([]string{"-c", "core.autocrlf=false", "-c", "safe.directory=*"}, args...)

	cmd := exec.Command("git", full...)
	if dir != "" {
		cmd.Dir = dir
	}

	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}

	if gitdir != "" {
		cmd.Env = append(cmd.Env, "GIT_DIR="+gitdir)
	}

	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
		}

		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

func clineDisableNestedGits(work string) []string {
	rootGit := filepath.Join(work, ".git")
	disabled := make([]string, 0, 4)

	_ = filepath.WalkDir(work, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() || d.Name() != ".git" {
			return nil
		}

		if path != rootGit {
			if renameErr := os.Rename(path, path+"_disabled"); renameErr == nil {
				disabled = append(disabled, path)
			}
		}

		return fs.SkipDir
	})

	return disabled
}

func clineEnableNestedGits(disabled []string) {
	for _, path := range disabled {
		_ = os.Rename(path+"_disabled", path)
	}
}

func clineCheckpoint(req request) response {
	if req.Work == "" || req.Scratch == "" {
		return response{Error: "checkpoint needs work and scratch"}
	}

	if resp := clinePrepare(); resp.Error != "" {
		return resp
	}

	root, gitdir, hash, work, err := clinePaths(req.Scratch, req.Work)
	if err != nil {
		return response{Error: err.Error()}
	}

	if err := clineInit(root, gitdir, work); err != nil {
		return response{Error: fmt.Sprintf("prepare shadow: %v", err)}
	}

	disabled := clineDisableNestedGits(work)
	defer clineEnableNestedGits(disabled)

	if _, err := clineGit(gitdir, work, []string{"add", ".", "--ignore-errors"}); err != nil {
		return response{Error: fmt.Sprintf("checkpoint add: %v", err)}
	}

	if _, err := clineGit(gitdir, work, []string{"commit", "-m", "checkpoint-" + hash + "-bench", "--allow-empty", "--no-verify"}); err != nil {
		return response{Error: fmt.Sprintf("checkpoint commit: %v", err)}
	}

	sha, err := clineGit(gitdir, work, []string{"rev-parse", "HEAD"})
	if err != nil {
		return response{Error: fmt.Sprintf("checkpoint rev-parse: %v", err)}
	}

	return response{OK: true, Data: map[string]string{"checkpoint": sha}}
}

func clineRestore(req request) response {
	if req.Work == "" || req.Home == "" || req.Home == req.Work || req.Scratch == "" {
		return response{Error: "restore needs work, home and scratch"}
	}

	if req.Checkpoint == "" {
		return response{Error: "restore needs checkpoint"}
	}

	if resp := clinePrepare(); resp.Error != "" {
		return resp
	}

	_, gitdir, _, work, err := clinePaths(req.Scratch, req.Work)
	if err != nil {
		return response{Error: err.Error()}
	}

	if _, err := os.Stat(filepath.Join(gitdir, "HEAD")); err != nil {
		return response{Error: fmt.Sprintf("cline shadow repository is missing: %v", err)}
	}

	if _, err := clineGit(gitdir, work, []string{"rev-parse", "--verify", req.Checkpoint + "^{commit}"}); err != nil {
		return response{Error: fmt.Sprintf("unknown checkpoint %s: %v", req.Checkpoint, err)}
	}

	keepDir := filepath.Join(req.Scratch, "cline", "keep", "work")

	kept, err := clineKeep(work, keepDir, req.Preserve)
	if err != nil {
		return response{Error: err.Error()}
	}

	attempt, err := os.MkdirTemp(req.Scratch, "cline-restore-")
	if err != nil {
		return response{Error: err.Error()}
	}
	defer os.RemoveAll(attempt)

	index := filepath.Join(attempt, "index")
	if err := copyFile(filepath.Join(gitdir, "index"), index, 0o600); err != nil {
		return response{Error: fmt.Sprintf("restore index: %v", err)}
	}

	if _, err := clineGitIndex(gitdir, work, index, []string{"reset", "--hard", req.Checkpoint}); err != nil {
		return response{Error: fmt.Sprintf("restore reset: %v", err)}
	}

	if err := clineRestoreKept(work, keepDir, kept); err != nil {
		return response{Error: err.Error()}
	}

	return response{OK: true}
}

func clineKeep(work, keepDir string, preserve []string) ([]string, error) {
	if err := os.MkdirAll(keepDir, 0o755); err != nil {
		return nil, fmt.Errorf("keep dir: %w", err)
	}

	kept := make([]string, 0, len(preserve))

	for _, p := range preserve {
		rel, ok := strings.CutPrefix(p, "work/")

		if !ok || rel == "" {
			continue
		}

		src, err := under(work, rel)
		if err != nil {
			return nil, fmt.Errorf("preserve %s: %w", rel, err)
		}

		if _, err := os.Lstat(src); err != nil {
			continue
		}

		dst, err := under(keepDir, rel)
		if err != nil {
			return nil, fmt.Errorf("preserve %s: %w", rel, err)
		}

		if err := os.RemoveAll(dst); err != nil {
			return nil, fmt.Errorf("keep cleanup: %w", err)
		}

		if err := copyPath(src, dst); err != nil {
			return nil, fmt.Errorf("keep %s: %w", rel, err)
		}

		kept = append(kept, rel)
	}

	return kept, nil
}

func clineRestoreKept(work, keepDir string, kept []string) error {
	for _, rel := range kept {
		src, err := under(keepDir, rel)
		if err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}

		dst, err := under(work, rel)
		if err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}

		if err := os.RemoveAll(dst); err != nil {
			return fmt.Errorf("preserve cleanup: %w", err)
		}

		if err := copyPath(src, dst); err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}
	}

	return nil
}
