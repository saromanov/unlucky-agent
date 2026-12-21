package report

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/saromanov/unlucky-agent/internal/runner"
)

type Delta struct {
	ID      string `json:"ID"`
	Before  string `json:"Before"`
	After   string `json:"After"`
	Status  string `json:"Status"`
	Metrics string `json:"Metrics"`
}

func variableHostField(key string) bool {
	switch key {
	case "env_cpu", "env_cores", "env_mem", "env_kernel", "tool_version", "go_version":
		return true
	default:
		return false
	}
}

func Compare(a, b *Report) ([]Delta, error) {
	if a.Schema != Schema || b.Schema != Schema || a.Run.Baseline == "" || a.Run.Baseline != b.Run.Baseline {
		return nil, fmt.Errorf("expected matching baselines and schema %d", Schema)
	}

	ids := map[string]bool{}

	index := [2]map[string]runner.Result{}
	for i, r := range []*Report{a, b} {
		index[i] = map[string]runner.Result{}

		for _, v := range r.Results {
			id := v.ScenarioID
			if _, ok := index[i][id]; ok || id == "" {
				return nil, fmt.Errorf("invalid or duplicate scenario %q", id)
			}

			ids[id] = true
			index[i][id] = v
		}
	}

	if len(ids) == 0 {
		return nil, errors.New("empty reports")
	}

	x, y := staticFingerprint(a.Run.Fingerprint), staticFingerprint(b.Run.Fingerprint)
	for k := range x {
		if variableHostField(k) {
			delete(x, k)
		}
	}

	for k := range y {
		if variableHostField(k) {
			delete(y, k)
		}
	}

	same := maps.Equal(x, y) && a.Run.Platform == b.Run.Platform && a.Run.Repeat == b.Run.Repeat && x["sandbox"] != ""
	costs := maps.Equal(staticFingerprint(a.Run.Fingerprint), staticFingerprint(b.Run.Fingerprint)) && a.Run.Fingerprint["env_cpu"] != ""

	rows := make([]Delta, 0, len(ids))
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		p, q := index[0][id], index[1][id]
		d := Delta{ID: id, Before: p.Verdict, After: q.Verdict, Status: "UNCHANGED"}

		key := "fixture_hash:" + id
		switch {
		case p.ScenarioID == "":
			d.Status = "NEW"
		case q.ScenarioID == "":
			d.Status = "MISSING"
		case !same || a.Run.Fingerprint[key] == "" || a.Run.Fingerprint[key] != b.Run.Fingerprint[key] || a.Run.Fingerprint["seed:"+id] != b.Run.Fingerprint["seed:"+id]:
			d.Status = "INCOMPARABLE"
		case q.Verdict == runner.VerdictFlaky:
			d.Status = "UNSTABLE"
		case !measuredPair(p.Verdict, q.Verdict):
			d.Status = "UNVERIFIED"
		default:
			d.Metrics = fmt.Sprintf("recall %+.3f, clobbered %+d", q.Recall-p.Recall, q.Clobbered-p.Clobbered)
			if costs {
				d.Metrics += fmt.Sprintf(", restore %+d ms", q.RestoreMS-p.RestoreMS)
				if p.PeakDiskBytes > 0 && q.PeakDiskBytes > 0 {
					d.Metrics += fmt.Sprintf(", peak %+d B", q.PeakDiskBytes-p.PeakDiskBytes)
				}
			}

			switch {
			case p.Verdict == "PASS" && q.Verdict == "FAIL" || q.Clobbered > p.Clobbered || q.Recall < p.Recall:
				d.Status = "REGRESSION"
			case p.Verdict == "FAIL" && q.Verdict == "PASS":
				d.Status = "FIXED"
			case q.Recall > p.Recall || q.Clobbered < p.Clobbered:
				d.Status = "IMPROVED"
			}
		}

		rows = append(rows, d)
	}

	return rows, nil
}

func measuredPair(a, b string) bool {
	return (a == "PASS" || a == "FAIL") && (b == "PASS" || b == "FAIL")
}
