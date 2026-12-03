//go:build !linux

package report

import "golang.org/x/sys/unix"

func envFS(path string) string {
	value, _ := ProbeFS(path)

	return value
}

func ProbeFS(path string) (string, error) {
	var stat unix.Statfs_t

	if err := unix.Statfs(path, &stat); err != nil {
		return "", err
	}

	return unix.ByteSliceToString(stat.Fstypename[:]), nil
}
