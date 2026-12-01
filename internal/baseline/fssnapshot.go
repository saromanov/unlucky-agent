package baseline

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/saromanov/unlucky-agent/internal/shim"
)

var ErrUnsupported = errors.New("fssnapshot unsupported")

type Kind string

const (
	KindBtrfs Kind = "btrfs"
	KindZFS   Kind = "zfs"
	KindLVM   Kind = "lvm"
)

type Layout struct {
	Kind      Kind
	Root      string
	Volume    string
	Dataset   string
	Mount     string
	VG        string
	LV        string
	Work      string
	Home      string
	Snapshots []string
	Devices   []string
}

func SnapshotPaths(root string) []string {
	var paths []string

	for _, pattern := range []string{"fsvol-snap-*", "lvm-snap-*"} {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			continue
		}

		paths = append(paths, matches...)
	}

	return paths
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, args...))
}

func btrfsSnapshotPath(lay *Layout, n int) string {
	return filepath.Join(lay.Root, fmt.Sprintf("fsvol-snap-%d", n))
}

func lvmSnapshotMount(lay *Layout, n int) string {
	return filepath.Join(lay.Root, fmt.Sprintf("lvm-snap-%d", n))
}

func resetTree(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}

	return os.MkdirAll(dir, 0o755)
}

func wipeWork(work string) error {
	entries, err := os.ReadDir(work)
	if err != nil {
		return err
	}

	for _, e := range entries {
		if e.Name() == shim.Dir() {
			continue
		}

		if err := os.RemoveAll(filepath.Join(work, e.Name())); err != nil {
			return err
		}
	}

	return nil
}

func cpReflink(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}

	out, err := exec.Command("cp", "-a", "--reflink=auto", src+"/.", dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("fssnapshot: cp %s: %w: %s", src, err, out)
	}

	return nil
}

func tarCopy(src, dst string) error {
	tmp, err := os.CreateTemp("", "unlucky-fssnapshot-*.tar")
	if err != nil {
		return err
	}

	archive := tmp.Name()

	if err := tmp.Close(); err != nil {
		return err
	}

	defer func() { _ = os.Remove(archive) }()

	if out, err := exec.Command("tar", "--sparse", "-C", src, "-cf", archive, ".").CombinedOutput(); err != nil {
		return fmt.Errorf("fssnapshot: tar snapshot: %w: %s", err, out)
	}

	if out, err := exec.Command("tar", "-C", dst, "-xpf", archive).CombinedOutput(); err != nil {
		return fmt.Errorf("fssnapshot: tar restore: %w: %s", err, out)
	}

	return nil
}
