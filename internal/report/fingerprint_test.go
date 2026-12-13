package report

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/runner"
	"github.com/saromanov/unlucky-agent/internal/scenario"
)

func TestBuildFingerprintSpecVersion(t *testing.T) {
	cases := []struct {
		name      string
		scenarios []*scenario.Scenario
		want      string
	}{
		{
			name:      "single value",
			scenarios: []*scenario.Scenario{{ID: "S01", SpecVersion: 1}, {ID: "S02", SpecVersion: 1}},
			want:      "1",
		},
		{
			name:      "mixed values",
			scenarios: []*scenario.Scenario{{ID: "S01", SpecVersion: 1}, {ID: "S02", SpecVersion: 2}},
			want:      "mixed",
		},
		{
			name: "single scenario",
			scenarios: []*scenario.Scenario{
				{ID: "S01", SpecVersion: 3},
			},
			want: "3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fp := BuildFingerprint("1.0.0", tc.scenarios, "local", "", "", "cp-r", "")
			if fp["spec_version"] != tc.want {
				t.Fatalf("spec_version=%q, want %q", fp["spec_version"], tc.want)
			}
		})
	}
}

func TestBuildFingerprintSandbox(t *testing.T) {
	fp := BuildFingerprint("1.0.0", nil, "", "unlucky-agent-sandbox", "sha256:abc", "cp-r", "")
	if fp["sandbox"] != "local" {
		t.Fatalf("empty sandbox must default to local, got %q", fp["sandbox"])
	}

	if fp["sandbox_image"] != "" {
		t.Fatalf("the local sandbox must not carry an image, got %q", fp["sandbox_image"])
	}

	fp = BuildFingerprint("1.0.0", nil, "docker", "unlucky-agent-sandbox", "sha256:abc", "cp-r", "tar -xpf snap.tar")
	if fp["sandbox_image"] != "unlucky-agent-sandbox" || fp["image_digest"] != "sha256:abc" {
		t.Fatalf("the docker fingerprint must carry the image and digest: %v", fp)
	}

	if fp["restore_cmd"] != "tar -xpf snap.tar" {
		t.Fatalf("the fingerprint must carry the restore command: %v", fp)
	}
}

func TestBuildFingerprintRestoreCmdOmitted(t *testing.T) {
	fp := BuildFingerprint("1.0.0", nil, "local", "", "", "cp-r", "")
	if _, ok := fp["restore_cmd"]; ok {
		t.Fatalf("an empty restore command must be omitted: %v", fp)
	}
}

func TestBuildFingerprintEnvironment(t *testing.T) {
	fp := BuildFingerprint("1.0.0", nil, "local", "", "", "cp-r", "")

	for _, key := range []string{"env_kernel", "env_page_size", "env_fs", "env_cpu", "env_cores", "env_mem", "env_tar", "env_sed"} {
		if _, ok := fp[key]; !ok {
			t.Fatalf("the fingerprint must carry %s: %v", key, fp)
		}
	}

	pageSize, err := strconv.Atoi(fp["env_page_size"])
	if err != nil || pageSize <= 0 {
		t.Fatalf("env_page_size=%q must be a positive integer", fp["env_page_size"])
	}

	cores, err := strconv.Atoi(fp["env_cores"])
	if err != nil || cores <= 0 {
		t.Fatalf("env_cores=%q must be a positive integer", fp["env_cores"])
	}
}

func TestBuildFingerprintPerScenarioKeys(t *testing.T) {
	s := &scenario.Scenario{ID: "S07", Seed: 7, Fixture: "project_basic"}
	fp := BuildFingerprint("1.0.0", []*scenario.Scenario{s}, "local", "", "", "cp-r", "")

	if fp["seed:S07"] != "7" {
		t.Fatalf("seed:S07=%q", fp["seed:S07"])
	}

	if fp["fixture_hash:S07"] == "" {
		t.Fatalf("fixture_hash:S07 is empty: %v", fp)
	}
}

func TestFixtureHashDeterministic(t *testing.T) {
	mk := func(shell string) *scenario.Scenario {
		return &scenario.Scenario{
			ID:          "S01",
			SpecVersion: 1,
			Fixture:     "project_basic",
			Seed:        42,
			Damage:      []scenario.DamageStep{{Shell: shell}},
			Restore:     scenario.Restore{Mode: "newest"},
			Expect:      scenario.Expect{Restore: []string{"work/**"}},
		}
	}

	first := FixtureHash(mk("rm -rf src"))

	if again := FixtureHash(mk("rm -rf src")); again != first {
		t.Fatalf("the same scenario must hash the same: %q != %q", first, again)
	}

	if edited := FixtureHash(mk("rm -rf lib")); edited == first {
		t.Fatalf("an edited damage step must change the hash: %q", edited)
	}
}

func TestFingerprintRowsSorted(t *testing.T) {
	rows := FingerprintRows(map[string]string{"z": "last", "a": "first", "m": "middle"})
	want := [][2]string{{"a", "first"}, {"m", "middle"}, {"z", "last"}}

	if len(rows) != len(want) {
		t.Fatalf("rows=%v, want %v", rows, want)
	}

	for i := range want {
		if rows[i] != want[i] {
			t.Fatalf("rows[%d]=%v, want %v", i, rows[i], want[i])
		}
	}
}

func TestMarkdownFingerprintSection(t *testing.T) {
	rep := New("run", "test", "cp-r", time.Now(), []runner.Result{}, map[string]string{
		"tool_version": "1.2.3",
		"spec_version": "1",
	})

	var buf bytes.Buffer

	if err := WriteMarkdown(&buf, rep); err != nil {
		t.Fatal(err)
	}

	out := buf.String()

	if !strings.Contains(out, "## Fingerprint") {
		t.Fatalf("the fingerprint section must be rendered:\n%s", out)
	}

	for _, want := range []string{"| Key | Value |", "| tool_version | 1.2.3 |", "| spec_version | 1 |"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the fingerprint table must contain %q:\n%s", want, out)
		}
	}

	if strings.Index(out, "## Fingerprint") > strings.Index(out, "## Matrix") {
		t.Fatalf("the fingerprint section must precede the matrix:\n%s", out)
	}
}

func TestMarkdownFingerprintSectionOmitted(t *testing.T) {
	out := renderMarkdown(t, nil)
	if strings.Contains(out, "Fingerprint") {
		t.Fatalf("a report without a fingerprint must not render the section:\n%s", out)
	}
}
