package runner

import (
	"testing"

	"github.com/saromanov/unlucky-agent/internal/scenario"
)

func TestFitsResources(t *testing.T) {
	cases := []struct {
		name     string
		memoryMB int
		res      scenario.Resources
		want     bool
	}{
		{
			name:     "tiny scenario",
			memoryMB: 512,
			res:      scenario.Resources{DiskMB: 64, MemoryMB: 512},
			want:     true,
		},
		{
			name:     "scenario memory above the floor",
			memoryMB: 512,
			res:      scenario.Resources{DiskMB: 64, MemoryMB: 4096},
			want:     false,
		},
		{
			name:     "disk above the memory budget",
			memoryMB: 512,
			res:      scenario.Resources{DiskMB: 4608, MemoryMB: 512},
			want:     false,
		},
		{
			name:     "large host",
			memoryMB: 16384,
			res:      scenario.Resources{DiskMB: 4608, MemoryMB: 4096},
			want:     true,
		},
		{
			name:     "no memory limit",
			memoryMB: 0,
			res:      scenario.Resources{DiskMB: 4608, MemoryMB: 4096},
			want:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &scenario.Scenario{Resources: tc.res}
			if got := FitsResources(s, tc.memoryMB); got != tc.want {
				t.Fatalf("FitsResources=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestAvailableDiskBytes(t *testing.T) {
	available, err := AvailableDiskBytes(t.TempDir())
	if err != nil {
		t.Skipf("statfs unavailable: %v", err)
	}

	if available <= 0 {
		t.Fatalf("available=%d", available)
	}
}
