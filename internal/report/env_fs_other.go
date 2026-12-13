//go:build !linux

package report

import (
	"runtime"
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

	return unix.ByteSliceToString(stat.Fstypename[:]), nil
}

func envCPU() string {
	value, _ := ProbeCPU()

	return value
}

func ProbeCPU() (string, error) {
	if runtime.GOOS != "darwin" {
		return "", nil
	}

	return probeOutput("sysctl", "-n", "machdep.cpu.brand_string")
}

func envMem() string {
	value, _ := ProbeMem()

	return value
}

func ProbeMem() (string, error) {
	if runtime.GOOS != "darwin" {
		return "", nil
	}

	value, err := probeOutput("sysctl", "-n", "hw.memsize")
	if err != nil {
		return "", err
	}

	bytes, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return "", err
	}

	return formatMiB(bytes), nil
}
