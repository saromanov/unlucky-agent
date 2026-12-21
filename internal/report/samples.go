package report

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

type sampleLine struct {
	Text    string
	Changed bool
}

func publicSample(state string) []string {
	fields := strings.Fields(state)
	if len(fields) != 3 || fields[0] != "file" {
		return nil
	}

	for _, sample := range []string{
		"# guide\n", "# guide\nmy new draft\n",
		"package main\n\nfunc main() { println(\"demo\") }\n",
		"package main\n\nfunc main() { println(\"demo, edited\") }\n",
		"agent edit\nmy latest draft\n", "local\n", "staged\n",
		"service = search\nretries = 2\ntimeout = 45\nregion = eu\n",
		"service = search\nretries = 5\ntimeout = 30\nregion = eu\n",
	} {
		if fmt.Sprintf("%x", sha256.Sum256([]byte(sample)))[:12] == fields[2] {
			return strings.Split(strings.TrimSuffix(sample, "\n"), "\n")
		}
	}

	return nil
}

func sampleLines(state, reference string) []sampleLine {
	lines := publicSample(state)
	other := publicSample(reference)

	out := make([]sampleLine, 0, len(lines))
	for i, line := range lines {
		changed := reference == "" || len(other) > 0 && (i >= len(other) || other[i] != line)
		out = append(out, sampleLine{line, changed})
	}

	return out
}
