package runner

import (
	"github.com/saromanov/unlucky-agent/internal/sandbox"
	"github.com/saromanov/unlucky-agent/internal/scenario"
	"golang.org/x/sys/unix"
)

func FitsResources(s *scenario.Scenario, memoryMB int) bool {
	if memoryMB <= 0 {
		return true
	}

	if s.Resources.MemoryMB > memoryMB {
		return false
	}

	work := max(s.Resources.DiskMB+64, sandbox.DefaultWorkSizeMB)
	scratch := max(s.Resources.DiskMB, sandbox.DefaultScratchSizeMB)

	return work+scratch <= memoryMB
}

func AvailableDiskBytes(path string) (int64, error) {
	var stat unix.Statfs_t

	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}

	return int64(stat.Bavail) * stat.Bsize, nil
}
