package adapter

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type RegistryEntry struct {
	ID          string   `yaml:"id"`
	Tier        string   `yaml:"tier"`
	Binary      string   `yaml:"binary"`
	Args        []string `yaml:"args"`
	VersionPin  string   `yaml:"version_pin"`
	ImageDigest string   `yaml:"image_digest"`
}

type Registry struct {
	Adapters []RegistryEntry `yaml:"adapters"`
}

func LoadRegistry(path string) (*Registry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)

	var registry Registry

	if err := dec.Decode(&registry); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	seen := make(map[string]bool, len(registry.Adapters))

	for _, entry := range registry.Adapters {
		if entry.ID == "" {
			return nil, fmt.Errorf("%s: adapter id is empty", path)
		}

		if entry.Binary == "" {
			return nil, fmt.Errorf("%s: adapter %s has no binary", path, entry.ID)
		}

		if seen[entry.ID] {
			return nil, fmt.Errorf("%s: duplicate adapter id %s", path, entry.ID)
		}

		seen[entry.ID] = true
	}

	return &registry, nil
}

func (r *Registry) Find(id string) (RegistryEntry, error) {
	for _, entry := range r.Adapters {
		if entry.ID == id {
			return entry, nil
		}
	}

	return RegistryEntry{}, fmt.Errorf("adapter id %q is not in the registry", id)
}

func (e RegistryEntry) Command() []string {
	return append([]string{e.Binary}, e.Args...)
}
