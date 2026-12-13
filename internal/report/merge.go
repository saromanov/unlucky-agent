package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"sort"
	"strings"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

func Load(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var rep Report

	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return &rep, nil
}

func Merge(reports []*Report, id string) (*Report, error) {
	if len(reports) == 0 {
		return nil, errors.New("merge: no reports")
	}

	first := reports[0]
	if first.Schema != Schema {
		return nil, fmt.Errorf("unsupported report schema %d", first.Schema)
	}

	static := staticFingerprint(first.Run.Fingerprint)
	delete(static, "spec_version")

	started, finished := first.Run.StartedAt, first.Run.FinishedAt
	seen := make(map[string]bool)
	results := make([]runner.Result, 0, len(first.Results))

	for _, rep := range reports {
		if rep.Schema != Schema {
			return nil, fmt.Errorf("unsupported report schema %d", rep.Schema)
		}

		if rep.Run.Baseline != first.Run.Baseline {
			return nil, fmt.Errorf("baseline differs: %q and %q", first.Run.Baseline, rep.Run.Baseline)
		}

		if !mergeableSpecVersion(first.Run.Fingerprint["spec_version"], rep.Run.Fingerprint["spec_version"]) {
			return nil, fmt.Errorf("spec_version differs: %q and %q",
				first.Run.Fingerprint["spec_version"], rep.Run.Fingerprint["spec_version"])
		}

		repStatic := staticFingerprint(rep.Run.Fingerprint)
		delete(repStatic, "spec_version")

		if key, got, want := fingerprintDiff(static, repStatic); key != "" {
			return nil, fmt.Errorf("fingerprint differs at %s: %q and %q", key, want, got)
		}

		for _, result := range rep.Results {
			if seen[result.ScenarioID] {
				return nil, fmt.Errorf("duplicate scenario %s", result.ScenarioID)
			}

			seen[result.ScenarioID] = true
			results = append(results, result)
		}

		if rep.Run.StartedAt.Before(started) {
			started = rep.Run.StartedAt
		}

		if rep.Run.FinishedAt.After(finished) {
			finished = rep.Run.FinishedAt
		}
	}

	sort.Slice(results, func(i, j int) bool { return results[i].ScenarioID < results[j].ScenarioID })

	fingerprint := make(map[string]string, len(first.Run.Fingerprint))
	maps.Copy(fingerprint, first.Run.Fingerprint)

	for _, rep := range reports {
		for k, v := range rep.Run.Fingerprint {
			if _, ok := fingerprint[k]; !ok {
				fingerprint[k] = v
			}
		}
	}

	return &Report{
		Schema: Schema,
		Run: Run{
			ID:          id,
			StartedAt:   started,
			FinishedAt:  finished,
			Version:     first.Run.Version,
			GoVersion:   first.Run.GoVersion,
			Platform:    first.Run.Platform,
			Baseline:    first.Run.Baseline,
			Repeat:      first.Run.Repeat,
			Fingerprint: fingerprint,
		},
		Results: results,
	}, nil
}

func mergeableSpecVersion(want, got string) bool {
	return want == got || want == "mixed" || got == "mixed"
}

func staticFingerprint(fp map[string]string) map[string]string {
	out := make(map[string]string, len(fp))

	for k, v := range fp {
		if strings.HasPrefix(k, "fixture_hash:") || strings.HasPrefix(k, "seed:") {
			continue
		}

		out[k] = v
	}

	return out
}

func fingerprintDiff(want, got map[string]string) (string, string, string) {
	keys := make([]string, 0, len(want))

	for k := range want {
		keys = append(keys, k)
	}

	for k := range got {
		if _, ok := want[k]; !ok {
			keys = append(keys, k)
		}
	}

	sort.Strings(keys)

	for _, key := range keys {
		if want[key] != got[key] {
			return key, got[key], want[key]
		}
	}

	return "", "", ""
}
