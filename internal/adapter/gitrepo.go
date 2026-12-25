package adapter

import (
	"bufio"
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
)

const gitrepoVersion = "1.0.0"

const gitrepoRefPrefix = "gitrepo:"

type gitrepoRoot struct {
	name   string
	root   string
	gitdir string
	index  string
	keep   string
	create bool
}

func ServeGitrepo(in io.Reader, out io.Writer) error {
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

		resp := gitrepoCall(req)

		if err := encoder.Encode(resp); err != nil {
			return err
		}

		if req.Op == "teardown" && resp.OK {
			return nil
		}
	}

	return scanner.Err()
}

func gitrepoCall(req request) response {
	switch req.Op {
	case "handshake":
		return response{
			OK:           true,
			Protocol:     Protocol,
			ID:           "gitrepo",
			Tier:         "git-shadow",
			Version:      gitrepoVersion,
			Capabilities: []string{"prepare", "checkpoint", "restore", "attribution"},
		}
	case "prepare":
		return gitrepoPrepare()
	case "checkpoint":
		return gitrepoCheckpoint(req)
	case "restore":
		return gitrepoRestore(req)
	case "attribution":
		return response{OK: true, Data: map[string]string{"adapter": "gitrepo", "attribution": "none"}}
	case "teardown":
		return response{OK: true}
	default:
		return response{Error: fmt.Sprintf("unknown op %q", req.Op)}
	}
}

func gitrepoPrepare() response {
	if _, err := exec.LookPath("git"); err != nil {
		return response{Error: "git binary not found in PATH; the gitrepo adapter needs git"}
	}

	return response{OK: true}
}

func gitrepoRoots(req request) []gitrepoRoot {
	base := filepath.Join(req.Scratch, "gitrepo")

	return []gitrepoRoot{
		{
			name:   "work",
			root:   req.Work,
			gitdir: filepath.Join(req.Work, ".git"),
			index:  filepath.Join(req.Scratch, "gitrepo.work.index"),
			keep:   filepath.Join(base, "keep", "work"),
		},
		{
			name:   "home",
			root:   req.Home,
			gitdir: filepath.Join(base, "home"),
			index:  filepath.Join(req.Scratch, "gitrepo.home.index"),
			keep:   filepath.Join(base, "keep", "home"),
			create: true,
		},
	}
}

func gitrepoCheckpoint(req request) response {
	if req.Work == "" || req.Home == "" || req.Scratch == "" {
		return response{Error: "checkpoint needs work, home and scratch"}
	}

	if resp := gitrepoPrepare(); resp.Error != "" {
		return resp
	}

	info, err := os.Stat(filepath.Join(req.Work, ".git"))
	if err != nil && !os.IsNotExist(err) {
		return response{Error: err.Error()}
	}

	if err != nil || !info.IsDir() {
		return response{Unsupported: true, Error: "no .git in work tree"}
	}

	base := filepath.Join(req.Scratch, "gitrepo")

	if err := os.MkdirAll(base, 0o755); err != nil {
		return response{Error: fmt.Sprintf("scratch: %v", err)}
	}

	refs := make([]string, 0, 2)

	for _, r := range gitrepoRoots(req) {
		sha, err := gitrepoCommit(r)
		if err != nil {
			return response{Error: fmt.Sprintf("checkpoint %s: %v", r.name, err)}
		}

		refs = append(refs, sha)
	}

	return response{OK: true, Data: map[string]string{
		"checkpoint": gitrepoRefPrefix + refs[0] + ":" + refs[1],
	}}
}

func gitrepoCommit(r gitrepoRoot) (string, error) {
	if err := os.MkdirAll(r.root, 0o755); err != nil {
		return "", fmt.Errorf("root: %w", err)
	}

	if r.create {
		if _, err := os.Stat(filepath.Join(r.gitdir, "HEAD")); err != nil {
			if err := os.MkdirAll(filepath.Dir(r.gitdir), 0o755); err != nil {
				return "", fmt.Errorf("gitdir: %w", err)
			}

			if _, err := gitRun("", []string{"--git-dir", r.gitdir, "init", "--quiet", "--object-format=sha1"}, nil); err != nil {
				return "", fmt.Errorf("init: %w", err)
			}
		}
	}

	if _, err := gitRun(r.root, []string{"add", "-A"}, gitrepoEnv(r)); err != nil {
		return "", fmt.Errorf("add: %w", err)
	}

	tree, err := gitRun(r.root, []string{"write-tree"}, gitrepoEnv(r))
	if err != nil {
		return "", fmt.Errorf("write-tree: %w", err)
	}

	ref := "refs/unlucky/gitrepo/" + r.name
	args := []string{"commit-tree", tree, "-m", "unlucky-agent checkpoint"}

	if parent := gitrepoParent(r, ref); parent != "" {
		args = append(args, "-p", parent)
	}

	commit, err := gitRun(r.root, args, gitrepoEnv(r))
	if err != nil {
		return "", fmt.Errorf("commit-tree: %w", err)
	}

	if _, err := gitRun("", []string{"--git-dir", r.gitdir, "update-ref", ref, commit}, nil); err != nil {
		return "", fmt.Errorf("update-ref: %w", err)
	}

	return commit, nil
}

func gitrepoParent(r gitrepoRoot, ref string) string {
	out, err := gitRun("", []string{"--git-dir", r.gitdir, "rev-parse", "--verify", "--quiet", ref}, nil)
	if err != nil {
		return ""
	}

	return out
}

func gitrepoRestore(req request) response {
	if req.Work == "" || req.Home == "" || req.Home == req.Work || req.Scratch == "" {
		return response{Error: "restore needs work, home and scratch"}
	}

	if req.Checkpoint == "" {
		return response{Error: "restore needs checkpoint"}
	}

	if resp := gitrepoPrepare(); resp.Error != "" {
		return resp
	}

	refs := strings.TrimPrefix(req.Checkpoint, gitrepoRefPrefix)
	parts := strings.Split(refs, ":")

	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return response{Error: fmt.Sprintf("malformed checkpoint ref %q", req.Checkpoint)}
	}

	for i, r := range gitrepoRoots(req) {
		if err := gitrepoRestoreRoot(r, parts[i], req.Preserve); err != nil {
			return response{Error: fmt.Sprintf("restore %s: %v", r.name, err)}
		}
	}

	return response{OK: true}
}

func gitrepoRestoreRoot(r gitrepoRoot, sha string, preserve []string) error {
	if _, err := gitRun(r.gitdir, []string{"rev-parse", "--verify", sha + "^{commit}"}, nil); err != nil {
		return fmt.Errorf("unknown checkpoint %s: %w", sha, err)
	}

	if err := os.MkdirAll(filepath.Dir(r.index), 0o755); err != nil {
		return fmt.Errorf("index dir: %w", err)
	}

	kept, err := gitrepoKeep(r, preserve)
	if err != nil {
		return err
	}

	if err := os.Remove(r.index + ".lock"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stale index lock: %w", err)
	}

	if _, err := gitRun(r.root, []string{"read-tree", sha}, gitrepoEnv(r)); err != nil {
		return fmt.Errorf("read-tree: %w", err)
	}

	if _, err := gitRun(r.root, []string{"checkout-index", "-a", "-f", "-q"}, gitrepoEnv(r)); err != nil {
		return fmt.Errorf("checkout-index: %w", err)
	}

	skip := make(map[string]bool, len(kept))

	for _, rel := range kept {
		skip[rel] = true
	}

	if err := gitrepoPrune(r, sha, skip); err != nil {
		return err
	}

	for _, rel := range kept {
		src, err := under(r.keep, rel)
		if err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}

		dst, err := under(r.root, rel)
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

func gitrepoKeep(r gitrepoRoot, preserve []string) ([]string, error) {
	if err := os.MkdirAll(r.keep, 0o755); err != nil {
		return nil, fmt.Errorf("keep dir: %w", err)
	}

	prefix := r.name + "/"
	kept := make([]string, 0, len(preserve))

	for _, p := range preserve {
		rel, ok := strings.CutPrefix(p, prefix)

		if !ok || rel == "" {
			continue
		}

		src, err := under(r.root, rel)
		if err != nil {
			return nil, fmt.Errorf("preserve %s: %w", rel, err)
		}

		if _, err := os.Lstat(src); err != nil {
			continue
		}

		dst, err := under(r.keep, rel)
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

func gitrepoPrune(r gitrepoRoot, sha string, keep map[string]bool) error {
	out, err := gitRunRaw("", []string{"--git-dir", r.gitdir, "ls-tree", "-r", "-t", "-z", "--name-only", sha}, nil)
	if err != nil {
		return fmt.Errorf("ls-tree: %w", err)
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

		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		if d.IsDir() {
			dirs = append(dirs, rel)

			return nil
		}

		if keep[rel] || listed[rel] {
			return nil
		}

		return os.Remove(path)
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

func gitrepoEnv(r gitrepoRoot) []string {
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
