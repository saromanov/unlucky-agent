//go:build linux

package baseline

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func withStatfs(t *testing.T, magic uint32) {
	t.Helper()

	orig := statfsFn
	statfsFn = func(string) (uint32, error) { return magic, nil }

	t.Cleanup(func() { statfsFn = orig })
}

func TestNamesIncludesFSSnapshot(t *testing.T) {
	if !slices.Contains(Names(), "fssnapshot") {
		t.Fatalf("Names must list fssnapshot: %v", Names())
	}
}

func TestDetect(t *testing.T) {
	tests := []struct {
		name     string
		magic    uint32
		kind     Kind
		wantErr  bool
		contains string
	}{
		{name: "btrfs", magic: magicBtrfs, kind: KindBtrfs},
		{name: "tmpfs", magic: magicTmpfs, wantErr: true, contains: "does not support snapshots"},
		{name: "overlayfs", magic: magicOverlayfs, wantErr: true, contains: "does not support snapshots"},
		{name: "unknown", magic: 0xDEADBEEF, wantErr: true, contains: "does not support snapshots"},
		{name: "zfs without dataset", magic: magicZFS, wantErr: true, contains: "UNLUCKY_ZFS_DATASET"},
		{name: "ext4", magic: magicExt4, wantErr: true, contains: ""},
		{name: "xfs", magic: magicXFS, wantErr: true, contains: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("UNLUCKY_ZFS_DATASET", "")
			withStatfs(t, tt.magic)

			kind, err := Detect("/nonexistent/fssnapshot-root")
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("Detect must accept %s, got %v", tt.name, err)
				}

				if kind != tt.kind {
					t.Fatalf("kind=%q want %q", kind, tt.kind)
				}

				return
			}

			if err == nil {
				t.Fatalf("Detect must reject %s", tt.name)
			}

			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("the error must wrap ErrUnsupported, got %v", err)
			}

			if err.Error() == "" {
				t.Fatal("an unsupported verdict must carry a reason")
			}

			if tt.contains != "" && !strings.Contains(err.Error(), tt.contains) {
				t.Fatalf("reason %q must contain %q", err.Error(), tt.contains)
			}
		})
	}
}

func TestSplitDMName(t *testing.T) {
	tests := []struct {
		name string
		vg   string
		lv   string
		ok   bool
	}{
		{name: "vg-lv", vg: "vg", lv: "lv", ok: true},
		{name: "vg--with--dash-lv", vg: "vg-with-dash", lv: "lv", ok: true},
		{name: "vg-lv--with--dash", vg: "vg", lv: "lv-with-dash", ok: true},
		{name: "nohyphen", ok: false},
		{name: "-lv", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vg, lv, ok := splitDMName(tt.name)
			if ok != tt.ok {
				t.Fatalf("ok=%v want %v", ok, tt.ok)
			}

			if tt.ok && (vg != tt.vg || lv != tt.lv) {
				t.Fatalf("vg=%q lv=%q want %q/%q", vg, lv, tt.vg, tt.lv)
			}
		})
	}
}

func TestFSSnapshotBtrfsRoundTrip(t *testing.T) {
	if os.Getenv("UNLUCKY_FSSNAP_TESTS") != "1" {
		t.Skip("set UNLUCKY_FSSNAP_TESTS=1")
	}

	root := t.TempDir()

	lay, err := Prepare(KindBtrfs, root)
	if err != nil {
		t.Skipf("btrfs snapshot storage is not available: %v", err)
	}

	t.Cleanup(func() { Cleanup(lay) })

	for _, dir := range []string{lay.Work, lay.Home} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeFile(t, lay.Work, "a.txt", "a\n")
	writeFile(t, lay.Work, "sub/b.txt", "b\n")
	writeFile(t, lay.Home, ".config/app/config.toml", "debug = true\n")

	sparse := filepath.Join(lay.Work, "sparse.bin")

	f, err := os.Create(sparse)
	if err != nil {
		t.Fatal(err)
	}

	block := make([]byte, 4<<10)
	for i := range block {
		block[i] = 0x5a
	}

	for _, off := range []int64{0, 512 << 10} {
		if _, err := f.WriteAt(block, off); err != nil {
			t.Fatal(err)
		}
	}

	if err := f.Truncate(1 << 20); err != nil {
		t.Fatal(err)
	}

	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Link(filepath.Join(lay.Work, "a.txt"), filepath.Join(lay.Work, "a.link")); err != nil {
		t.Fatal(err)
	}

	before := statOf(t, sparse)

	if err := Checkpoint(lay, 0); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(sparse); err != nil {
		t.Fatal(err)
	}

	writeFile(t, lay.Work, "a.txt", "damaged\n")
	writeFile(t, lay.Work, "extra.txt", "extra\n")

	if err := os.RemoveAll(filepath.Join(lay.Home, ".config")); err != nil {
		t.Fatal(err)
	}

	if err := Restore(lay, lay.Work, lay.Home, 0); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, filepath.Join(lay.Work, "a.txt")); got != "a\n" {
		t.Fatalf("a.txt must be restored byte-for-byte, got %q", got)
	}

	if got := readFile(t, filepath.Join(lay.Home, ".config/app/config.toml")); got != "debug = true\n" {
		t.Fatalf("the home tree must be restored, got %q", got)
	}

	if _, err := os.Stat(filepath.Join(lay.Work, "extra.txt")); !os.IsNotExist(err) {
		t.Fatalf("the restore must remove files created after the checkpoint, stat err=%v", err)
	}

	after := statOf(t, sparse)
	if after.Size != 1<<20 {
		t.Fatalf("sparse.bin size=%d", after.Size)
	}

	if after.Blocks > before.Blocks+64 {
		t.Fatalf("the restore densified the sparse file: %d -> %d blocks", before.Blocks, after.Blocks)
	}

	if after.Blocks*512 >= 1<<20/10 {
		t.Fatalf("the restore dropped the holes: %d blocks", after.Blocks)
	}

	infoA, err := os.Stat(filepath.Join(lay.Work, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}

	infoLink, err := os.Stat(filepath.Join(lay.Work, "a.link"))
	if err != nil {
		t.Fatal(err)
	}

	if !os.SameFile(infoA, infoLink) {
		t.Fatal("the restore must keep the hardlink as one inode")
	}

	if err := Restore(lay, lay.Work, lay.Home, 0); err != nil {
		t.Fatal(err)
	}

	again := statOf(t, sparse)
	if again.Ino != after.Ino || again.Blocks != after.Blocks {
		t.Fatalf("a repeated restore must be idempotent: ino %d -> %d, blocks %d -> %d",
			after.Ino, again.Ino, after.Blocks, again.Blocks)
	}

	if got := readFile(t, filepath.Join(lay.Work, "a.txt")); got != "a\n" {
		t.Fatalf("a repeated restore must keep the content, got %q", got)
	}
}
