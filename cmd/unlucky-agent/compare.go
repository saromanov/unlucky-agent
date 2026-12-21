package main

import (
	"errors"
	"fmt"

	"github.com/saromanov/unlucky-agent/internal/report"
	"github.com/spf13/cobra"
)

func newCompareCmd() *cobra.Command {
	var strict bool

	c := &cobra.Command{Use: "diff PREVIOUS CURRENT", Short: "Compare recovery outcomes", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		a, err := report.Load(args[0])
		if err != nil {
			return err
		}

		b, err := report.Load(args[1])
		if err != nil {
			return err
		}

		rows, err := report.Compare(a, b)
		if err != nil {
			return err
		}

		failed := false

		cmd.Println("Case  Before  After  Status  Changes")

		for _, d := range rows {
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s -> %s %s %s\n", d.ID, d.Before, d.After, d.Status, d.Metrics)

			switch d.Status {
			case "REGRESSION", "MISSING", "UNSTABLE", "UNVERIFIED", "INCOMPARABLE":
				failed = true
			}
		}

		if failed && strict {
			return errors.New("regression or incomplete comparison")
		}

		return nil
	}}
	c.Flags().BoolVar(&strict, "strict", false, "fail on regressions or incomplete comparisons")

	return c
}
