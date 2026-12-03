package adapter

import (
	"os"
	"path/filepath"
	"testing"
)

func writeRegistry(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "adapters.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestLoadRegistry(t *testing.T) {
	path := writeRegistry(t, `adapters:
  - id: dirsnapshot
    tier: staging
    binary: bin/unlucky-agent
    args: ["adapter", "dirsnapshot"]
    version_pin: "1.0.0"
  - id: plain
    tier: git-shadow
    binary: /usr/local/bin/tool
`)

	registry, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}

	entry, err := registry.Find("dirsnapshot")
	if err != nil {
		t.Fatal(err)
	}

	if entry.Tier != "staging" || entry.VersionPin != "1.0.0" {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	command := entry.Command()
	if len(command) != 3 || command[1] != "adapter" || command[2] != "dirsnapshot" {
		t.Fatalf("unexpected command: %v", command)
	}

	if _, err := registry.Find("missing"); err == nil {
		t.Fatal("an unknown id must fail")
	}
}

func TestLoadRegistryStrictFields(t *testing.T) {
	path := writeRegistry(t, `adapters:
  - id: dirsnapshot
    tier: staging
    binary: bin/unlucky-agent
    unknown_field: x
`)

	if _, err := LoadRegistry(path); err == nil {
		t.Fatal("an unknown field must fail")
	}
}

func TestLoadRegistryRejectsDuplicates(t *testing.T) {
	path := writeRegistry(t, `adapters:
  - id: a
    tier: staging
    binary: one
  - id: a
    tier: staging
    binary: two
`)

	if _, err := LoadRegistry(path); err == nil {
		t.Fatal("a duplicate id must fail")
	}
}
