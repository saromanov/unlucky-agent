package report

import (
	"fmt"
	"strings"
)

func Check(r *Report, failOn []string) []string {
	if len(failOn) == 0 {
		failOn = []string{"FLAKY", "ERROR"}
	}

	fail := make(map[string]bool, len(failOn))

	for _, verdict := range failOn {
		fail[strings.ToUpper(strings.TrimSpace(verdict))] = true
	}

	var offending []string

	for _, result := range r.Results {
		if !fail[result.Verdict] {
			continue
		}

		line := fmt.Sprintf("%s: %s", result.ScenarioID, result.Verdict)

		if result.Reason != "" {
			line += ": " + result.Reason
		}

		offending = append(offending, line)
	}

	return offending
}
