//go:build linux

package report

import (
	"os"
	"strconv"
	"strings"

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

func envCPU() string {
	value, _ := ProbeCPU()

	return value
}

func ProbeCPU() (string, error) {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "", err
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) != "model name" {
			continue
		}

		if model := strings.TrimSpace(value); model != "" {
			return model, nil
		}
	}

	return "", nil
}

func envMem() string {
	value, _ := ProbeMem()

	return value
}

func ProbeMem() (string, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return "", err
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			return "", nil
		}

		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return "", err
		}

		return formatMiB(kb * 1024), nil
	}

	return "", nil
}
