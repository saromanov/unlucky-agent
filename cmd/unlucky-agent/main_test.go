package main

import (
	"strings"
	"testing"
	"time"

	"github.com/saromanov/unlucky-agent/internal/scenario"
)

func testScenarios() []*scenario.Scenario {
	var out []*scenario.Scenario

	for _, id := range []string{"S01", "S02", "S03", "S04", "S05"} {
		out = append(out, &scenario.Scenario{ID: id})
	}

	return out
}

func scenarioIDs(list []*scenario.Scenario) string {
	ids := make([]string, 0, len(list))

	for _, s := range list {
		ids = append(ids, s.ID)
	}

	return strings.Join(ids, ",")
}

func TestParseShard(t *testing.T) {
	cases := []struct {
		spec    string
		index   int
		count   int
		wantErr bool
	}{
		{spec: "", index: 0, count: 0},
		{spec: "1/3", index: 1, count: 3},
		{spec: "3/3", index: 3, count: 3},
		{spec: "1", wantErr: true},
		{spec: "0/1", wantErr: true},
		{spec: "1/0", wantErr: true},
		{spec: "3/2", wantErr: true},
		{spec: "a/b", wantErr: true},
		{spec: "1/2/3", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.spec, func(t *testing.T) {
			index, count, err := parseShard(tc.spec)

			if tc.wantErr {
				if err == nil {
					t.Fatalf("spec %q must fail", tc.spec)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if index != tc.index || count != tc.count {
				t.Fatalf("index=%d count=%d, want %d/%d", index, count, tc.index, tc.count)
			}
		})
	}
}

func TestShardFilter(t *testing.T) {
	cases := []struct {
		index int
		count int
		want  string
	}{
		{index: 1, count: 3, want: "S01,S04"},
		{index: 2, count: 3, want: "S02,S05"},
		{index: 3, count: 3, want: "S03"},
		{index: 1, count: 1, want: "S01,S02,S03,S04,S05"},
	}

	for _, tc := range cases {
		got := shardFilter(testScenarios(), tc.index, tc.count)
		if scenarioIDs(got) != tc.want {
			t.Fatalf("%d/%d: got %s, want %s", tc.index, tc.count, scenarioIDs(got), tc.want)
		}
	}
}

func TestSkipScenarios(t *testing.T) {
	got := skipScenarios(testScenarios(), " S02, S05 ")

	if scenarioIDs(got) != "S01,S03,S04" {
		t.Fatalf("got %s", scenarioIDs(got))
	}

	if got := skipScenarios(testScenarios(), ""); len(got) != 5 {
		t.Fatalf("an empty skip list must keep every scenario, got %d", len(got))
	}
}

func TestReportIDFor(t *testing.T) {
	started := time.Unix(1000, 0).UTC()

	if id := reportIDFor(started, 0, 0); id != "run-1000" {
		t.Fatalf("id=%q", id)
	}

	if id := reportIDFor(started, 2, 3); id != "run-1000-shard2" {
		t.Fatalf("id=%q", id)
	}
}
