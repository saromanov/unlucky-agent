package adapter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const gitshadowVersion = "1.0.0"

const gitshadowRefPrefix = "ws:"

func ServeGitshadow(in io.Reader, out io.Writer) error {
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

		resp := gitshadowCall(req)

		if err := encoder.Encode(resp); err != nil {
			return err
		}

		if req.Op == "teardown" && resp.OK {
			return nil
		}
	}

	return scanner.Err()
}

func gitshadowCall(req request) response {
	switch req.Op {
	case "handshake":
		return response{
			OK:           true,
			Protocol:     Protocol,
			ID:           "gitshadow",
			Tier:         "git-shadow",
			Version:      gitshadowVersion,
			Capabilities: []string{"prepare", "checkpoint", "restore", "attribution"},
		}
	case "prepare":
		return gitshadowPrepare()
	case "checkpoint":
		return gitshadowCheckpoint(req)
	case "restore":
		return gitshadowRestore(req)
	case "attribution":
		return response{OK: true, Data: map[string]string{"adapter": "gitshadow", "attribution": "none"}}
	case "teardown":
		return response{OK: true}
	default:
		return response{Error: fmt.Sprintf("unknown op %q", req.Op)}
	}
}

func gitshadowPrepare() response {
	if _, err := exec.LookPath("git"); err != nil {
		return response{Error: "git binary not found in PATH; the gitshadow adapter needs git"}
	}

	return response{OK: true}
}

type gitroot struct {
	name   string
	root   string
	gitdir string
	index  string
}

func gitshadowRoots(req request) []gitroot {
	base := filepath.Join(req.Scratch, "gitshadow")

	return []gitroot{
		{
			name:   "work",
			root:   req.Work,
			gitdir: filepath.Join(base, "work"),
			index:  filepath.Join(base, "work.index"),
		},
		{
			name:   "home",
			root:   req.Home,
			gitdir: filepath.Join(base, "home"),
			index:  filepath.Join(base, "home.index"),
		},
	}
}

func gitshadowCheckpoint(req request) response {
	if req.Work == "" || req.Home == "" || req.Scratch == "" {
		return response{Error: "checkpoint needs work, home and scratch"}
	}

	if resp := gitshadowPrepare(); resp.Error != "" {
		return resp
	}

	base := filepath.Join(req.Scratch, "gitshadow")

	if err := os.MkdirAll(base, 0o755); err != nil {
		return response{Error: fmt.Sprintf("scratch: %v", err)}
	}

	refs := make([]string, 0, 2)

	for _, r := range gitshadowRoots(req) {
		sha, err := gitshadowCommit(r)
		if err != nil {
			return response{Error: fmt.Sprintf("checkpoint %s: %v", r.name, err)}
		}

		refs = append(refs, sha)
	}

	return response{OK: true, Data: map[string]string{
		"checkpoint": gitshadowRefPrefix + refs[0] + ":" + refs[1],
	}}
}

type stagedEntry struct {
	rel  string
	mode string
	sha  string
}

func gitshadowCommit(r gitroot) (string, error) {
	if err := os.MkdirAll(r.root, 0o755); err != nil {
		return "", fmt.Errorf("root: %w", err)
	}

	if _, err := os.Stat(filepath.Join(r.gitdir, "HEAD")); err != nil {
		if err := os.MkdirAll(filepath.Dir(r.gitdir), 0o755); err != nil {
			return "", fmt.Errorf("gitdir: %w", err)
		}

		if _, err := gitRun("", []string{"--git-dir", r.gitdir, "init", "--quiet", "--object-format=sha1"}, nil); err != nil {
			return "", fmt.Errorf("init: %w", err)
		}
	}

	if _, err := gitRun(r.gitdir, []string{"read-tree", "--empty"}, envFor(r)); err != nil {
		return "", fmt.Errorf("reset index: %w", err)
	}

	entries, reserved, err := stageRoot(r)
	if err != nil {
		return "", err
	}

	if err := writeIndex(r, entries); err != nil {
		return "", err
	}

	if err := copyReserved(r, reserved); err != nil {
		return "", err
	}

	tree, err := gitRun(r.gitdir, []string{"write-tree"}, envFor(r))
	if err != nil {
		return "", fmt.Errorf("write-tree: %w", err)
	}

	args := []string{"commit-tree", tree, "-m", "unlucky-agent checkpoint"}

	if _, err := gitRun(r.gitdir, []string{"rev-parse", "--verify", "HEAD"}, envFor(r)); err == nil {
		args = append(args, "-p", "HEAD")
	}

	commit, err := gitRun(r.gitdir, args, envFor(r))
	if err != nil {
		return "", fmt.Errorf("commit-tree: %w", err)
	}

	if _, err := gitRun(r.gitdir, []string{"update-ref", "refs/heads/unlucky", commit}, envFor(r)); err != nil {
		return "", fmt.Errorf("update-ref: %w", err)
	}

	return commit, nil
}

func stageRoot(r gitroot) ([]stagedEntry, []string, error) {
	entries := make([]stagedEntry, 0, 1024)
	fileIdx := make([]int, 0, 1024)
	reserved := make([]string, 0, 4)

	err := filepath.WalkDir(r.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(r.root, path)
		if err != nil {
			return err
		}

		if rel == "." {
			return nil
		}

		if d.IsDir() && isReserved(d.Name()) {
			reserved = append(reserved, rel)

			return fs.SkipDir
		}

		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}

			sha, err := hashString(r, target)
			if err != nil {
				return err
			}

			entries = append(entries, stagedEntry{rel: rel, mode: "120000", sha: sha})

			return nil
		case info.Mode().IsDir():
			return nil
		case info.Mode().IsRegular():
			mode := "100644"
			if info.Mode().Perm()&0o111 != 0 {
				mode = "100755"
			}

			fileIdx = append(fileIdx, len(entries))
			entries = append(entries, stagedEntry{rel: rel, mode: mode, sha: ""})

			return nil
		default:
			return nil
		}
	})
	if err != nil {
		return nil, nil, fmt.Errorf("walk: %w", err)
	}

	if len(fileIdx) > 0 {
		files := make([]stagedEntry, len(fileIdx))

		for i, idx := range fileIdx {
			files[i] = entries[idx]
		}

		shas, err := hashPaths(r, files)
		if err != nil {
			return nil, nil, err
		}

		for i, idx := range fileIdx {
			entries[idx].sha = shas[i]
		}
	}

	return entries, reserved, nil
}

func copyReserved(r gitroot, reserved []string) error {
	keepRoot := filepath.Join(filepath.Dir(r.gitdir), "reserved", r.name)

	if err := os.RemoveAll(keepRoot); err != nil {
		return fmt.Errorf("reserved cleanup: %w", err)
	}

	if len(reserved) == 0 {
		return nil
	}

	if err := os.MkdirAll(keepRoot, 0o755); err != nil {
		return fmt.Errorf("reserved dir: %w", err)
	}

	for _, rel := range reserved {
		keepRel, err := under(keepRoot, rel)
		if err != nil {
			return fmt.Errorf("reserved %s: %w", rel, err)
		}

		if err := copyPath(filepath.Join(r.root, rel), keepRel); err != nil {
			return fmt.Errorf("reserved %s: %w", rel, err)
		}
	}

	return nil
}

func restoreReserved(r gitroot, reserved []string) error {
	keepRoot := filepath.Join(filepath.Dir(r.gitdir), "reserved", r.name)

	for _, rel := range reserved {
		dst := filepath.Join(r.root, rel)

		if err := os.RemoveAll(dst); err != nil {
			return fmt.Errorf("reserved cleanup %s: %w", rel, err)
		}

		if err := copyPath(filepath.Join(keepRoot, rel), dst); err != nil {
			return fmt.Errorf("reserved restore %s: %w", rel, err)
		}
	}

	return nil
}

func isReserved(name string) bool {
	return name == ".git" || name == ".git-shadow"
}

func reservedPaths(r gitroot) ([]string, error) {
	keepRoot := filepath.Join(filepath.Dir(r.gitdir), "reserved", r.name)

	var paths []string

	err := filepath.WalkDir(keepRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() || !isReserved(d.Name()) {
			return nil
		}

		rel, err := filepath.Rel(keepRoot, path)
		if err != nil {
			return err
		}

		paths = append(paths, rel)

		return fs.SkipDir
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reserved dir: %w", err)
	}

	return paths, nil
}

func pruneExtras(r gitroot, skip map[string]bool) error {
	out, err := gitRunRaw(r.root, []string{"ls-files", "-z"}, envFor(r))
	if err != nil {
		return fmt.Errorf("ls-files: %w", err)
	}

	listed := make(map[string]bool)

	for p := range strings.SplitSeq(out, "\x00") {
		if p != "" {
			listed[p] = true
		}
	}

	var dirs []string

	err = filepath.WalkDir(r.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(r.root, path)
		if err != nil {
			return err
		}

		if rel == "." {
			return nil
		}

		if skip[rel] {
			if d.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		if d.IsDir() {
			dirs = append(dirs, rel)

			return nil
		}

		if !listed[rel] {
			return os.Remove(path)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("prune: %w", err)
	}

	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))

	for _, rel := range dirs {
		_ = os.Remove(filepath.Join(r.root, rel))
	}

	return nil
}

func hashPaths(r gitroot, files []stagedEntry) ([]string, error) {
	result := make([]string, len(files))

	var batchIdx []int

	for i, f := range files {
		if strings.Contains(f.rel, "\n") {
			content, err := os.ReadFile(filepath.Join(r.root, f.rel))
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", f.rel, err)
			}

			sha, err := hashContent(r, content)
			if err != nil {
				return nil, err
			}

			result[i] = sha

			continue
		}

		batchIdx = append(batchIdx, i)
	}

	const batch = 1024

	for start := 0; start < len(batchIdx); start += batch {
		end := min(start+batch, len(batchIdx))

		part := batchIdx[start:end]

		var stdin bytes.Buffer

		for _, idx := range part {
			stdin.WriteString(files[idx].rel)
			stdin.WriteString("\n")
		}

		cmd := exec.Command("git", "hash-object", "-w", "--stdin-paths")
		cmd.Dir = r.root
		cmd.Stdin = &stdin
		cmd.Env = gitEnv(r.gitdir)

		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("hash-object: %w: %s", err, strings.TrimSpace(string(out)))
		}

		fields := strings.Split(strings.Trim(string(out), "\n"), "\n")
		if len(fields) != len(part) {
			return nil, fmt.Errorf("hash-object: got %d shas for %d paths", len(fields), len(part))
		}

		for i, idx := range part {
			result[idx] = fields[i]
		}
	}

	return result, nil
}

func hashContent(r gitroot, content []byte) (string, error) {
	cmd := exec.Command("git", "hash-object", "-w", "--stdin")
	cmd.Dir = r.root
	cmd.Stdin = bytes.NewReader(content)
	cmd.Env = gitEnv(r.gitdir)

	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("hash-object: %w: %s", err, strings.TrimSpace(string(out)))
	}

	return strings.TrimSpace(string(out)), nil
}

func hashString(r gitroot, s string) (string, error) {
	return hashContent(r, []byte(s))
}

func writeIndex(r gitroot, entries []stagedEntry) error {
	const chunk = 512

	for start := 0; start < len(entries); start += chunk {
		end := min(start+chunk, len(entries))

		args := make([]string, 0, 2+3*(end-start))
		args = append(args, "update-index", "--add")

		for _, e := range entries[start:end] {
			args = append(args, "--cacheinfo", e.mode+","+e.sha+","+e.rel)
		}

		if _, err := gitRun(r.root, args, envFor(r)); err != nil {
			return fmt.Errorf("update-index: %w", err)
		}
	}

	return nil
}

func gitEnv(gitdir string) []string {
	return append(os.Environ(),
		"GIT_DIR="+gitdir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=core.autocrlf",
		"GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=core.filemode",
		"GIT_CONFIG_VALUE_1=true",
		"GIT_CONFIG_KEY_2=safe.directory",
		"GIT_CONFIG_VALUE_2=*",
	)
}

func envFor(r gitroot) []string {
	return []string{
		"GIT_DIR=" + r.gitdir,
		"GIT_WORK_TREE=" + r.root,
		"GIT_INDEX_FILE=" + r.index,
		"GIT_AUTHOR_NAME=unlucky-agent",
		"GIT_AUTHOR_EMAIL=unlucky-agent@invalid",
		"GIT_COMMITTER_NAME=unlucky-agent",
		"GIT_COMMITTER_EMAIL=unlucky-agent@invalid",
	}
}

func gitRun(dir string, args []string, extraEnv []string) (string, error) {
	out, err := gitRunRaw(dir, args, extraEnv)

	return strings.TrimSpace(out), err
}

func gitRunRaw(dir string, args []string, extraEnv []string) (string, error) {
	full := append([]string{
		"-c", "core.autocrlf=false",
		"-c", "core.filemode=true",
		"-c", "safe.directory=*",
	}, args...)

	cmd := exec.Command("git", full...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.Env = append(cmd.Env, extraEnv...)

	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
		}

		return "", err
	}

	return string(out), nil
}

func gitshadowRestore(req request) response {
	if req.Work == "" || req.Home == "" || req.Home == req.Work {
		return response{Error: "restore needs work and home"}
	}

	if req.Checkpoint == "" {
		return response{Error: "restore needs checkpoint"}
	}

	if resp := gitshadowPrepare(); resp.Error != "" {
		return resp
	}

	refs := strings.TrimPrefix(req.Checkpoint, gitshadowRefPrefix)
	parts := strings.Split(refs, ":")

	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return response{Error: fmt.Sprintf("malformed checkpoint ref %q", req.Checkpoint)}
	}

	roots := gitshadowRoots(req)

	for i, r := range roots {
		keepDir := filepath.Join(filepath.Dir(r.gitdir), "keep", r.name)

		if err := restoreRoot(r, parts[i], keepDir, req.Preserve); err != nil {
			return response{Error: fmt.Sprintf("restore %s: %v", r.name, err)}
		}
	}

	return response{OK: true}
}

func restoreRoot(r gitroot, sha string, keepDir string, preserve []string) error {
	if _, err := gitRun(r.gitdir, []string{"rev-parse", "--verify", sha + "^{commit}"}, nil); err != nil {
		return fmt.Errorf("unknown checkpoint %s: %w", sha, err)
	}

	if err := os.MkdirAll(keepDir, 0o755); err != nil {
		return fmt.Errorf("keep dir: %w", err)
	}

	prefix := r.name + "/"

	kept := make([]string, 0, len(preserve))

	for _, p := range preserve {
		rel, ok := strings.CutPrefix(p, prefix)

		if !ok || rel == "" {
			continue
		}

		keptRel, err := under(r.root, rel)
		if err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}

		keepRel, err := under(keepDir, rel)
		if err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}

		src, dst := keptRel, keepRel

		if _, err := os.Lstat(src); err != nil {
			continue
		}

		if err := os.RemoveAll(dst); err != nil {
			return fmt.Errorf("keep cleanup: %w", err)
		}

		if err := copyPath(src, dst); err != nil {
			return fmt.Errorf("keep %s: %w", rel, err)
		}

		kept = append(kept, rel)
	}

	if err := wipeTree(r.root); err != nil {
		return fmt.Errorf("wipe: %w", err)
	}

	if err := os.Remove(r.index + ".lock"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stale index lock: %w", err)
	}

	if _, err := gitRun(r.root, []string{"read-tree", sha}, envFor(r)); err != nil {
		return fmt.Errorf("read-tree: %w", err)
	}

	if _, err := gitRun(r.root, []string{"checkout-index", "-a", "-f", "-q"}, envFor(r)); err != nil {
		return fmt.Errorf("checkout-index: %w", err)
	}

	reserved, err := reservedPaths(r)
	if err != nil {
		return err
	}

	skip := make(map[string]bool, len(kept)+len(reserved))

	for _, rel := range kept {
		skip[rel] = true
	}

	for _, rel := range reserved {
		skip[rel] = true
	}

	if err := pruneExtras(r, skip); err != nil {
		return err
	}

	if err := restoreReserved(r, reserved); err != nil {
		return err
	}

	for _, rel := range kept {
		keepRel, err := under(keepDir, rel)
		if err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}

		rootRel, err := under(r.root, rel)
		if err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}

		src, dst := keepRel, rootRel

		if err := os.RemoveAll(dst); err != nil {
			return fmt.Errorf("preserve cleanup: %w", err)
		}

		if err := copyPath(src, dst); err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}
	}

	return nil
}

func wipeTree(root string) error {
	var lastErr error

	for range 100 {
		entries, err := os.ReadDir(root)

		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}

		var failed bool

		for _, e := range entries {
			if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
				failed = true
				lastErr = err
			}
		}

		if !failed {
			return nil
		}

		time.Sleep(100 * time.Millisecond)
	}

	return lastErr
}

func under(base, rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q must be relative", rel)
	}

	clean := filepath.Clean(rel)

	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes %s", rel, base)
	}

	return filepath.Join(base, clean), nil
}

func copyPath(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}

		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}

		_ = os.Remove(dst)

		return os.Symlink(target, dst)
	case info.IsDir():
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}

		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}

		for _, e := range entries {
			if err := copyPath(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}

		return nil
	default:
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}

		if err := copyFile(src, dst, info.Mode().Perm()); err != nil {
			return err
		}

		return nil
	}
}

func copyFile(src, dst string, perm os.FileMode) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}

	defer srcFile.Close()

	dstFile, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}

	defer dstFile.Close()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return err
	}

	return nil
}
