//go:build linux

package report

import (
	"strconv"

	"golang.org/x/sys/unix"
)

func envFS(path string) string {
	value, _ := ProbeFS(path)

	return value
}

func ProbeFS(path string) (string, error) {
	var stat unix.Statfs_t

	if err := unix.Statfs(path, &stat); err != nil {
		return "", err
	}

	return "0x" + strconv.FormatUint(uint64(stat.Type), 16), nil
}
