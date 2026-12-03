//go:build linux

package report

import (
	"strconv"

	"golang.org/x/sys/unix"
)

func envFS(path string) string {
	var stat unix.Statfs_t

	if err := unix.Statfs(path, &stat); err != nil {
		return ""
	}

	return "0x" + strconv.FormatUint(uint64(stat.Type), 16)
}
