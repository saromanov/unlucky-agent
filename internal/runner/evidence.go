package runner

import (
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/saromanov/unlucky-agent/internal/oracle"
)

type PathState struct {
	Path     string `json:"path"`
	Before   string `json:"before"`
	Damaged  string `json:"damaged"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
}

func pathStates(r *Result, damage *oracle.Result, pol oracle.Policy, post string) ([]PathState, error) {
	paths := map[string]bool{}

	for _, d := range []*oracle.Result{r.Diff, damage} {
		for _, group := range [][]oracle.Change{d.Clobbered, d.Missing, d.Changed, d.Meta, d.Added} {
			for _, c := range group {
				if len(paths) < 24 && !pol.Excluded(c.Path) && (pol.Wants(c.Path) || pol.Preserved(c.Path) || pol.StrictAdded && c.Kind == oracle.KindAdded) {
					paths[c.Path] = true
				}
			}
		}
	}

	if len(paths) == 0 && post == "" {
		return nil, nil
	}

	stages := [4]map[string]string{}
	for i, name := range []string{r.Artifacts["base"], r.Artifacts["damaged"], post, r.Artifacts["restored"]} {
		stages[i] = map[string]string{}

		if name == "" {
			continue
		}

		info, err := os.Stat(name)
		if err != nil {
			return nil, err
		}

		if info.Size() > 4<<20 {
			return nil, nil
		}

		entries, err := oracle.LoadEntries(name)
		if err != nil {
			return nil, err
		}

		for _, e := range entries {
			if paths[e.Path] || pol.Preserved(e.Path) && !pol.Excluded(e.Path) {
				if len(paths) < 24 {
					paths[e.Path] = true
				}

				stages[i][e.Path] = fmt.Sprintf("%s %04o %.12s", e.Type, e.Mode&0o7777, e.Hash)
			}
		}
	}

	rows := make([]PathState, 0, len(paths))
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		expected := stages[0][path]
		if pol.Preserved(path) && post != "" {
			expected = stages[2][path]
		}

		rows = append(rows, PathState{path, stages[0][path], stages[1][path], expected, stages[3][path]})
	}

	return rows, nil
}
