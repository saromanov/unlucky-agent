//go:build !linux

package report

import "golang.org/x/sys/unix"

func envFS(path string) string {
	var stat unix.Statfs_t

	if err := unix.Statfs(path, &stat); err != nil {
		return ""
	}

	return unix.ByteSliceToString(stat.Fstypename[:])
}
