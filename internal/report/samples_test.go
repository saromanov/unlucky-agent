package report

import "testing"

func TestPublicSamples(t *testing.T) {
	lines := sampleLines("file 0644 8c2c90b0ff29", "file 0644 1b7bc7eb4a7b")
	if len(lines) != 2 || lines[0].Changed || !lines[1].Changed || lines[1].Text != "my new draft" {
		t.Fatalf("lines: %+v", lines)
	}

	if len(publicSample("file 0600 000000000000")) != 0 {
		t.Fatal("unexpected preview")
	}
}
