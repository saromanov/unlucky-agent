package report

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime"
	"sort"
	"strconv"

	"github.com/saromanov/unlucky-agent/internal/scenario"
	"gopkg.in/yaml.v3"
)

func BuildFingerprint(toolVersion string, scenarios []*scenario.Scenario, sandboxName, sandboxImage, imageDigest, baseline, restoreCmd string) map[string]string {
	if sandboxName == "" {
		sandboxName = "local"
	}

	fp := map[string]string{
		"tool_version": toolVersion,
		"go_version":   runtime.Version(),
		"platform":     runtime.GOOS + "/" + runtime.GOARCH,
		"sandbox":      sandboxName,
		"image_digest": imageDigest,
		"baseline":     baseline,
		"spec_version": specVersion(scenarios),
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
