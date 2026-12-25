//go:build linux

package baseline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanupRemovesVolumeAfterFailedMount(t *testing.T) {
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")

	for name, code := range map[string]string{"lvcreate": "0", "mount": "32", "umount": "0", "lvremove": "0"} {
		script := "#!/bin/sh\necho " + name + " \"$@\" >> \"$LVM_LOG\"\nexit " + code + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("LVM_LOG", log)

	lay := &Layout{Kind: KindLVM, Root: t.TempDir(), VG: "vg", LV: "lv"}

	if err := Checkpoint(lay, 0); err == nil {
		t.Fatal("a failed mount must fail the checkpoint")
	}

	Cleanup(lay)

	if got := readFile(t, log); !strings.Contains(got, "lvremove -f /dev/vg/unlucky-0") {
		t.Fatalf("the snapshot volume leaked:\n%s", got)
	}
}
