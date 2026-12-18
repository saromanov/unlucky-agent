# Weekly agent tests

| Week | Case | Evidence |
| --- | --- | --- |
| 01 · 15 Dec 2026 | Can I undo a rename and keep two drafts? | [Live Codex trial](../experiments/codex/) · [S18](../scenarios/S18.yaml) |
| 01 · 17 Dec 2026 | Can a failed Undo change my next commit? | [Codex 0.178.0 helper](../experiments/codex/s19/) · [S19](../scenarios/S19.yaml) |
| 01 · 17 Dec 2026 | What if Undo cannot read the snapshot? | [OpenCode 2.6.1 helper](../experiments/opencode/s20/) · [S20](../scenarios/S20.yaml) |
| 01 · 18 Dec 2026 | Can two edits survive in one file? | [Codex and OpenCode](../experiments/s21/) · [S21](../scenarios/S21.yaml) |

## Next questions

- 29 Dec · What happens when both edit the same line?
- 5 Jan · Can a repair respect a deletion the user intended?

## Publishing a case

1. Choose one reader question. Write down what to restore, what to preserve and what counts as a conflict before running anything.
2. Add a new YAML with a question for the title and a short story in checkpoint.note. Keep older IDs stable. Test with perfect and none. Add the ID to the runner regression test.
3. Save the command, versions, sample size and observed failure. For live trials, include the exact prompt and a separate final-state check. Never present a simulation as a product result.
4. Add a dated entry above, publish the write-up in the GitHub Wiki, link it from Wiki Home and update the weekly section in internal/report/site.go. Link the archived case and propose the next question. Preview the generated page and verify its links.
5. Publish only verified observations. If the experiment failed to run, report that separately from a failed recovery.
