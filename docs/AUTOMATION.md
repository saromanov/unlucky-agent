# Continuous checks in 0.4.0

All times are UTC. No scheduled task starts a paid agent session.

| Workflow | Trigger | Evidence |
| --- | --- | --- |
| ci | PR, main, manual | Race tests, oracle controls, offline publication smoke test, matrix summaries and artifacts |
| benchmark | Code changes on main, Monday 02:15, manual on main | Five strategies measured sequentially on one host. Scheduled and manual runs add S13 and S14. |
| pages | Completed benchmark, documentation changes, manual | Leaderboard, per-result links, history, reviewed experiments and RSS |
| agent-versions | Daily 04:35, manual | S19, S20 and Claude Code rewind logs, version timeline and draft Markdown artifacts |
| documentation | PR, main, manual | Weekly index and S21 evidence checks, Wiki drafts and feed |
| release | Version tag | Four checked archives, Linux amd64 smoke test and checksums |

## Setup and data retention

Enable GitHub Pages with GitHub Actions as its source. Allow the benchmark record job to
write the dedicated `benchmark-history` branch. Its first successful run creates the branch.
Run benchmark manually on main to seed a full weekly measurement. Pages waits for the first
recorded run. It reads the latest snapshots even after temporary artifacts expire.
The light and weekly lanes each use their last available measurement per tool for comparisons.
Warnings identify regressions. A failed optional strategy is marked UNAVAILABLE.
If cp-r or tar cannot run, publication stops and the last successful site remains online.

The published matrix excludes S05 and S11 and skips S03 under the lightweight resource filter.
The weekly run adds the two cost cases once on a host with at least 8 GB of memory.
S03 remains available separately. Lightweight cases run three times. Cost rows are single samples.
Check Actions logs for errors before interpreting a change in coverage.

## Agent helpers

The version watcher resolves stable GitHub releases to commits. It downloads the helper source
and runs it on an ephemeral runner with read-only permissions and no provider credentials.
Claude Code is checked as a released npm binary. A local scripted API replaces the provider.
Unchanged confirmed results carry forward. Manual runs force a recheck. Each 30-day artifact
contains the accumulated timeline from the previous artifact. A gap longer than retention can
reset that timeline. A build or protocol mismatch yields UNVERIFIED. Review upstream changes
before interpreting helper transitions as product fixes. The default local scripts still
check their original pinned sources. Live S18 and S21 trials remain manual.

## Editorial workflow

Update `experiments/catalog.json` only after reviewing the trial. Run `make publish-preview`
to refresh the weekly index and write the local preview under `out/preview`. Inspect the RSS
items, experiment links and Wiki drafts. Run `make verify-docs` to check the tracked index,
evidence files and recorded S21 measurements. Publish Wiki drafts manually after review.
The site publishes only catalog entries and scripted reports. Helper drafts stay in Actions.

## Release verification

Run `bash ops/verify-release.sh dist` on Linux amd64 after packaging. The release workflow
publishes the same archives that passed verification. Download the matching release archive
and checksums, run `sha256sum --ignore-missing --check checksums.txt`, extract it, then use
`./unlucky-agent demo --compare` from the extracted directory.

## Repository topics

The discovery keywords live in [.github/topics.txt](../.github/topics.txt).
Maintainers can apply them from the repository root with GitHub CLI. This preserves
topics added in the GitHub UI.

```sh
gh repo edit saromanov/unlucky-agent --add-topic "$(paste -sd, .github/topics.txt)"
```
