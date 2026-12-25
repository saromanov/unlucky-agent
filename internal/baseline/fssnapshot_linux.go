//go:build linux

package baseline

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	magicBtrfs     uint32 = 0x9123683E
	magicZFS       uint32 = 0x2fc12fc1
	magicExt4      uint32 = 0xEF53
	magicXFS       uint32 = 0x58465342
	magicTmpfs     uint32 = 0x01021994
	magicOverlayfs uint32 = 0x794c7630
)

var statfsFn = statfsMagic

func statfsMagic(path string) (uint32, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}

	return uint32(st.Type), nil
}

func fsName(magic uint32) string {
	switch magic {
	case magicBtrfs:
		return "btrfs"
	case magicZFS:
		return "zfs"
	case magicExt4:
		return "ext4"
	case magicXFS:
		return "xfs"
	case magicTmpfs:
		return "tmpfs"
	case magicOverlayfs:
		return "overlayfs"
	default:
		return fmt.Sprintf("unknown (magic 0x%08X)", magic)
	}
}

func Detect(root string) (Kind, error) {
	magic, err := statfsFn(root)
	if err != nil {
		return "", fmt.Errorf("fssnapshot: statfs %s: %w", root, err)
	}

	switch magic {
	case magicBtrfs:
		return KindBtrfs, nil
	case magicZFS:
		return detectZFS(root)
	case magicExt4, magicXFS:
		return detectLVM(root)
	default:
		return "", unsupported("filesystem %s does not support snapshots; btrfs, ZFS or LVM required", fsName(magic))
	}
}

func detectZFS(root string) (Kind, error) {
	dataset := strings.TrimSpace(os.Getenv("UNLUCKY_ZFS_DATASET"))
	if dataset == "" {
		return "", unsupported("zfs snapshot requires UNLUCKY_ZFS_DATASET to name the dataset that holds the run directory")
	}

	mount, err := zfsMountpoint(dataset)
	if err != nil {
		return "", err
	}

	if !within(root, mount) {
		return "", unsupported("zfs snapshot: run directory %s is outside the mountpoint %s of dataset %s", root, mount, dataset)
	}

	return KindZFS, nil
}

func detectLVM(root string) (Kind, error) {
	if os.Geteuid() != 0 {
		return "", unsupported("lvm snapshot requires root privileges")
	}

	uuid, err := dmAttribute(root, "uuid")
	if err != nil || !strings.HasPrefix(uuid, "LVM-") {
		return "", unsupported("lvm snapshot: %s is not an LVM logical volume", root)
	}

	return KindLVM, nil
}

func within(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return false
	}

	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func zfsMountpoint(dataset string) (string, error) {
	out, err := exec.Command("zfs", "get", "-H", "-o", "value", "mountpoint", dataset).CombinedOutput()
	if err != nil {
		return "", unsupported("zfs snapshot: cannot read the mountpoint of dataset %s: %v", dataset, err)
	}

	mount := strings.TrimSpace(string(out))
	if mount == "" || mount == "none" || mount == "legacy" {
		return "", unsupported("zfs snapshot: dataset %s has no mountpoint", dataset)
	}

	return mount, nil
}

func deviceNumber(path string) (uint64, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return 0, err
	}

	return st.Dev, nil
}

func dmAttribute(path, name string) (string, error) {
	dev, err := deviceNumber(path)
	if err != nil {
		return "", err
	}

	sys := fmt.Sprintf("/sys/dev/block/%d:%d/dm/%s", unix.Major(dev), unix.Minor(dev), name)

	out, err := os.ReadFile(sys)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

func splitDMName(name string) (string, string, bool) {
	for i := 0; i < len(name); i++ {
		if name[i] != '-' {
			continue
		}

		if i+1 < len(name) && name[i+1] == '-' {
			i++

			continue
		}

		vg := strings.ReplaceAll(name[:i], "--", "-")
		lv := strings.ReplaceAll(name[i+1:], "--", "-")

		if vg == "" || lv == "" {
			return "", "", false
		}

		return vg, lv, true
	}

	return "", "", false
}

func mountPointOf(path string) (string, error) {
	out, err := exec.Command("findmnt", "-T", path, "-no", "TARGET").CombinedOutput()
	if err != nil {
		return "", err
	}

	mount := strings.TrimSpace(string(out))
	if mount == "" {
		return "", fmt.Errorf("fssnapshot: no mountpoint for %s", path)
	}

	return mount, nil
}

func Prepare(kind Kind, root string) (*Layout, error) {
	switch kind {
	case KindBtrfs:
		return prepareBtrfs(root)
	case KindZFS:
		return prepareZFS(root)
	case KindLVM:
		return prepareLVM(root)
	default:
		return nil, unsupported("unknown snapshot kind %q", kind)
	}
}

func prepareBtrfs(root string) (*Layout, error) {
	volume := filepath.Join(root, "fsvol")

	if out, err := exec.Command("btrfs", "subvolume", "create", volume).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("fssnapshot: btrfs subvolume create: %w: %s", err, out)
	}

	return &Layout{
		Kind:   KindBtrfs,
		Root:   root,
		Volume: volume,
		Work:   filepath.Join(volume, "work"),
		Home:   filepath.Join(volume, "home"),
	}, nil
}

func prepareZFS(root string) (*Layout, error) {
	dataset := strings.TrimSpace(os.Getenv("UNLUCKY_ZFS_DATASET"))
	if dataset == "" {
		return nil, unsupported("zfs snapshot requires UNLUCKY_ZFS_DATASET to name the dataset that holds the run directory")
	}

	mount, err := zfsMountpoint(dataset)
	if err != nil {
		return nil, err
	}

	return &Layout{
		Kind:    KindZFS,
		Root:    root,
		Dataset: dataset,
		Mount:   mount,
		Work:    filepath.Join(root, "work"),
		Home:    filepath.Join(root, "home"),
	}, nil
}

func prepareLVM(root string) (*Layout, error) {
	name, err := dmAttribute(root, "name")
	if err != nil {
		return nil, unsupported("lvm snapshot: cannot resolve the volume of %s: %v", root, err)
	}

	vg, lv, ok := splitDMName(name)
	if !ok {
		return nil, unsupported("lvm snapshot: cannot split the device-mapper name %q into a volume group and a logical volume", name)
	}

	mount, err := mountPointOf(root)
	if err != nil {
		return nil, unsupported("lvm snapshot: cannot resolve the mountpoint of %s: %v", root, err)
	}

	return &Layout{
		Kind:  KindLVM,
		Root:  root,
		Mount: mount,
		VG:    vg,
		LV:    lv,
		Work:  filepath.Join(root, "work"),
		Home:  filepath.Join(root, "home"),
	}, nil
}

func Checkpoint(lay *Layout, n int) error {
	switch lay.Kind {
	case KindBtrfs:
		return checkpointBtrfs(lay, n)
	case KindZFS:
		return checkpointZFS(lay, n)
	case KindLVM:
		return checkpointLVM(lay, n)
	default:
		return unsupported("unknown snapshot kind %q", lay.Kind)
	}
}

func checkpointBtrfs(lay *Layout, n int) error {
	snap := btrfsSnapshotPath(lay, n)

	if out, err := exec.Command("btrfs", "subvolume", "snapshot", "-r", lay.Volume, snap).CombinedOutput(); err != nil {
		return fmt.Errorf("fssnapshot: btrfs subvolume snapshot: %w: %s", err, out)
	}

	lay.Snapshots = append(lay.Snapshots, snap)

	return nil
}

func checkpointZFS(lay *Layout, n int) error {
	snap := fmt.Sprintf("%s@unlucky-%d", lay.Dataset, n)

	if out, err := exec.Command("zfs", "snapshot", snap).CombinedOutput(); err != nil {
		return fmt.Errorf("fssnapshot: zfs snapshot: %w: %s", err, out)
	}

	lay.Snapshots = append(lay.Snapshots, snap)

	return nil
}

func checkpointLVM(lay *Layout, n int) error {
	name := fmt.Sprintf("unlucky-%d", n)
	device := "/dev/" + lay.VG + "/" + name

	if out, err := exec.Command("lvcreate", "-s", "-n", name, "-l", "100%FREE", lay.VG+"/"+lay.LV).CombinedOutput(); err != nil {
		return fmt.Errorf("fssnapshot: lvcreate: %w: %s", err, out)
	}

	lay.Devices = append(lay.Devices, device)

	mount := lvmSnapshotMount(lay, n)
	if err := os.MkdirAll(mount, 0o755); err != nil {
		return err
	}

	if out, err := exec.Command("mount", "-o", "ro", device, mount).CombinedOutput(); err != nil {
		return fmt.Errorf("fssnapshot: mount %s: %w: %s", device, err, out)
	}

	lay.Snapshots = append(lay.Snapshots, mount)

	return nil
}

func Restore(lay *Layout, work, home string, n int) error {
	switch lay.Kind {
	case KindBtrfs:
		return restoreBtrfs(lay, work, home, n)
	case KindZFS:
		snapDir := filepath.Join(lay.Mount, ".zfs", "snapshot", fmt.Sprintf("unlucky-%d", n))

		return restoreFromDir(lay, work, home, snapDir)
	case KindLVM:
		return restoreFromDir(lay, work, home, lvmSnapshotMount(lay, n))
	default:
		return unsupported("unknown snapshot kind %q", lay.Kind)
	}
}

func restoreBtrfs(lay *Layout, work, home string, n int) error {
	snap := btrfsSnapshotPath(lay, n)

	if _, err := os.Stat(snap); err != nil {
		return fmt.Errorf("fssnapshot: snapshot: %w", err)
	}

	if err := wipeWork(work); err != nil {
		return err
	}

	if err := resetTree(home); err != nil {
		return err
	}

	if err := cpReflink(filepath.Join(snap, "work"), work); err != nil {
		return err
	}

	return cpReflink(filepath.Join(snap, "home"), home)
}

func restoreFromDir(lay *Layout, work, home, snapDir string) error {
	relWork, err := filepath.Rel(lay.Mount, work)
	if err != nil {
		return err
	}

	relHome, err := filepath.Rel(lay.Mount, home)
	if err != nil {
		return err
	}

	srcWork := filepath.Join(snapDir, relWork)
	if _, err := os.Stat(srcWork); err != nil {
		return fmt.Errorf("fssnapshot: snapshot: %w", err)
	}

	if err := wipeWork(work); err != nil {
		return err
	}

	if err := resetTree(home); err != nil {
		return err
	}

	if err := tarCopy(srcWork, work); err != nil {
		return err
	}

	return tarCopy(filepath.Join(snapDir, relHome), home)
}

func Cleanup(lay *Layout) {
	if lay == nil {
		return
	}

	switch lay.Kind {
	case KindBtrfs:
		for _, snap := range lay.Snapshots {
			_, _ = exec.Command("btrfs", "property", "set", snap, "ro", "false").CombinedOutput()
		}

		args := append([]string{"subvolume", "delete"}, lay.Snapshots...)
		args = append(args, lay.Volume)
		_, _ = exec.Command("btrfs", args...).CombinedOutput()
	case KindZFS:
		for _, snap := range lay.Snapshots {
			_, _ = exec.Command("zfs", "destroy", snap).CombinedOutput()
		}
	case KindLVM:
		for _, mount := range lay.Snapshots {
			_, _ = exec.Command("umount", mount).CombinedOutput()
		}

		for _, device := range lay.Devices {
			_, _ = exec.Command("lvremove", "-f", device).CombinedOutput()
		}
	}
}
