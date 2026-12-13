package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/saromanov/unlucky-agent/internal/scenario"
	"gopkg.in/yaml.v3"
)

const envProbeTimeout = 5 * time.Second

func BuildFingerprint(toolVersion string, scenarios []*scenario.Scenario, sandboxName, sandboxImage, imageDigest, baseline, restoreCmd string) map[string]string {
	if sandboxName == "" {
		sandboxName = "local"
	}

	fp := map[string]string{
		"tool_version":  toolVersion,
		"go_version":    runtime.Version(),
		"platform":      runtime.GOOS + "/" + runtime.GOARCH,
		"sandbox":       sandboxName,
		"image_digest":  imageDigest,
		"baseline":      baseline,
		"spec_version":  specVersion(scenarios),
		"env_kernel":    envKernel(),
		"env_page_size": strconv.Itoa(os.Getpagesize()),
		"env_cpu":       envCPU(),
		"env_cores":     strconv.Itoa(runtime.NumCPU()),
		"env_mem":       envMem(),
		"env_fs":        envFS(os.TempDir()),
		"env_tar":       envVersion("tar"),
		"env_sed":       envVersion("sed"),
	}

	if sandboxName == "local" {
		fp["sandbox_image"] = ""
	} else {
		fp["sandbox_image"] = sandboxImage
	}

	if restoreCmd != "" {
		fp["restore_cmd"] = restoreCmd
	}

	for _, s := range scenarios {
		fp["fixture_hash:"+s.ID] = FixtureHash(s)
		fp["seed:"+s.ID] = strconv.FormatInt(s.Seed, 10)
	}

	return fp
}

func FingerprintRows(fp map[string]string) [][2]string {
	rows := make([][2]string, 0, len(fp))

	for k, v := range fp {
		rows = append(rows, [2]string{k, v})
	}

	sort.Slice(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })

	return rows
}

func specVersion(scenarios []*scenario.Scenario) string {
	if len(scenarios) == 0 {
		return "mixed"
	}

	version := scenarios[0].SpecVersion

	for _, s := range scenarios[1:] {
		if s.SpecVersion != version {
			return "mixed"
		}
	}

	return strconv.Itoa(version)
}

func FixtureHash(s *scenario.Scenario) string {
	data, err := yaml.Marshal(s)
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func envKernel() string {
	value, _ := ProbeKernel()

	return value
}

func envVersion(name string) string {
	value, _ := ProbeTool(name)

	return value
}

func formatMiB(bytes int64) string {
	const mib = 1024 * 1024

	return strconv.FormatInt((bytes+mib/2)/mib, 10) + "MiB"
}

func ProbeKernel() (string, error) {
	return probeOutput("uname", "-r")
}

func ProbeTool(name string) (string, error) {
	return probeOutput(name, "--version")
}

func probeOutput(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), envProbeTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", err
	}

	return firstLine(string(out)), nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return strings.TrimSpace(line)
}
