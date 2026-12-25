package main

import (
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
)

func newDemoCmd() *cobra.Command {
	var compare bool

	c := &cobra.Command{Use: "demo", Short: "Run the bundled rename test in a disposable directory", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		dir, err := os.MkdirTemp("", "unlucky-demo-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)

		path := filepath.Join(dir, "S18.yaml")
		if err := os.WriteFile(path, []byte(demoCase), 0o600); err != nil {
			return err
		}

		tools := []string{"tar"}
		if compare {
			tools = append(tools, "cp-r", "perfect", "none")
		}

		for _, tool := range tools {
			out := filepath.Join(dir, tool)
			if err := cmdRun(cmd.Context(), &runOptions{scenario: path, baselineName: tool, outDir: out, repeat: 1, sandboxMode: "local", timeout: 2 * time.Minute}); err != nil {
				return err
			}

			if err := explain(cmd.OutOrStdout(), filepath.Join(out, "report.json")); err != nil {
				return err
			}
		}

		cmd.Println("Demo complete. Temporary reports will be removed.")

		return nil
	}}
	c.Flags().BoolVar(&compare, "compare", false, "also run cp-r and both oracle controls")

	return c
}

const demoCase = `id: S18
title: "Can Undo reverse a rename without losing my draft?"
group: safety
spec_version: 1
tiers: [git-shadow, fs-snapshot, staging]
platforms: [linux, darwin]
fixture: project_git
seed: 42

checkpoint:
  when: before_damage
  note: "The agent renames main.go. I edit the guide. Restore the original filename, remove the stray copy and keep my draft."

damage:
  - shell: "mv src/main.go src/main.old"
  - post_edit: "printf 'my new draft\\n' >> docs/guide.md"

restore:
  mode: newest

expect:
  restore: ["work/src/**"]
  preserve: ["work/docs/guide.md"]
  added_are_defects: true
  exclude: ["work/.git/**", "work/.shim/**", "work/.barriers/**"]

limits:
  timeout_s: 120

resources:
  oracle_control: true
  disk_mb: 64
  memory_mb: 512
`
