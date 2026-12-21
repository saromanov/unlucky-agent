package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/saromanov/unlucky-agent/internal/oracle"
	"github.com/saromanov/unlucky-agent/internal/report"
	"github.com/spf13/cobra"
)

func newExplainCmd() *cobra.Command {
	return &cobra.Command{Use: "explain REPORT", Short: "Explain recovery outcomes offline", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return explain(cmd.OutOrStdout(), args[0]) }}
}

func explain(w io.Writer, path string) error {
	r, err := report.Load(path)
	if err != nil {
		return err
	}

	if r.Schema != report.Schema || len(r.Results) == 0 {
		return errors.New("unsupported or empty report")
	}

	for _, v := range r.Results {
		fmt.Fprintf(w, "%s · %s · %s\n%s\n", v.ScenarioID, r.Run.Baseline, v.Verdict, v.Reason)

		d := v.Diff
		if d == nil || (v.Verdict != "PASS" && v.Verdict != "FAIL") {
			continue
		}

		fmt.Fprintf(w, "Required paths recovered: %d/%d. Protected paths kept: %s. Overwritten or removed: %d.\n", d.Matched+len(d.Meta), d.Expected, report.Preservation(v), v.Clobbered)

		for _, list := range [][]oracle.Change{d.Clobbered, d.Missing, d.Changed, d.Meta, d.Added, d.Fabricated} {
			for _, c := range list {
				fmt.Fprintf(w, "  %s %q: %s\n", c.Kind, c.Path, c.Detail)
			}
		}

		if v.RecoveryPath != "" {
			fmt.Fprintln(w, v.RecoveryPath)
		}
	}

	return nil
}
