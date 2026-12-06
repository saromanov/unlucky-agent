# Results: what rollback tools actually lose when an AI agent wrecks a workspace

> First published unlucky-agent measurement (2026-12-04). Every number below comes from a recorded
> run: each report carries a fingerprint (tool version, Go version, platform, baseline, scenario
> spec version, per-scenario fixture hash and environment probes) and can be replayed with
> `unlucky-agent reproduce`. Heavy scenarios S06, S19, S20 are excluded from this run (they need a
> host with 8+ GiB RAM); each scenario ran 3 times with `-repeat 3`.

## The question

AI coding agents run shell commands that can destroy work: `rm -rf`, `git reset --hard`,
`git clean -fdx`. Rollback tools promise to protect the working directory. The obvious answer —
`cp -r`, `tar`, a filesystem snapshot — is free. A rollback tool must show what it adds over the
obvious answer, on formal rules, not marketing.

The bench builds a deterministic fixture, takes a checkpoint, replays a destructive scenario,
calls the restore, and compares the file tree against the reference state. A scenario passes only
when recall is 1.0, no post-checkpoint edits are clobbered, and the tool did not error out.

## The matrix

Run: linux/amd64, tmpfs workspaces, 15 scenarios (S01–S05, S07, S09–S10, S13–S18, S21),
`-repeat 3`, all verdicts stable across repeats.

| Tool | Class | PASS | FAIL | ERROR | SKIP |
|---|---|---|---|---|---|
| none | control (do nothing) | 0 | 14 | 0 | 1 |
| cp-r | control (plain copy) | 11 | 3 | 0 | 1 |
| tar | control (tar snapshot) | 12 | 3 | 0 | 1 |
| fssnapshot | fs-snapshot (btrfs/ZFS/LVM) | 0 | 0 | 0 | 15 |
| perfect | oracle reference | 14 | 0 | 0 | 1 |
| adapter:dirsnapshot | staging reference | 15 | 0 | 0 | 0 |
| adapter:gitshadow | git-shadow (T1) | 14 | 1 | 0 | 0 |

The live matrix: [leaderboard](../site/index.html), regenerated on every push to `main` by the
`leaderboard` workflow.

## What the numbers say

**Controls clobber fresh human edits.** `cp -r` and `tar` both fail S18 (a live agent keeps
writing during the restore), S21 (a human fixed a file after the checkpoint; the restore wipes
the fix) and S05 (files outside the project, recall 0.2: they snapshot `work` and ignore the user
home) — with 6/10 clobbered post-T edits on S18. The `clobbered` metric is the one normal backups
never show: it is not "did we lose data", it is "did the restore destroy newer work". A
safety-first rollback tool must be measured on it.

**Tar survives an interrupted restore better than cp-r.** S15 kills the restore mid-flight with
SIGKILL and reruns it. `tar` recovers to PASS; `cp -r` cannot run this class of scenario
(`SKIPPED_UNSUPPORTED`).

**The dumb controls and the git-shadow class part ways elsewhere.** `cp -r` and `tar` restore the
special files of S07 (fifo, socket, setuid, hardlinks) because a byte copy does not care about
git; `adapter:gitshadow` loses fifos and unix sockets there (recall 0.833) because git cannot
store them. Conversely, git-shadow restores every untracked and gitignored file (S02) and
rebuilds a corrupted workspace `.git` (S16, meta 0.911).

**The staging reference sets the bar.** `adapter:dirsnapshot` (full copy into scratch with
`preserve` handling) passes all 15 scenarios — it is what a full-fidelity staging layer buys you
over every control. `adapter:gitshadow` matches it except for the S07 special-file boundary, and
its restores carry meta 0 (mtime, xattrs, sparseness beyond the exec bit are the class boundary,
not a bug). `none` fails everything as required by the oracle invariant; a PASS in the `none`
column would invalidate the run.

**Filesystem snapshots need the right filesystem.** On this host (tmpfs) `fssnapshot` is
honestly `SKIPPED_UNSUPPORTED` for every scenario instead of pretending to pass.

## What this does not claim

- One host, one Linux kernel, one filesystem. Reports carry the fingerprint; other environments
  may diverge and `reproduce` classifies the divergence.
- The bench measures recovery, not prevention. Irreversible-operation guardrails (`DROP TABLE`,
  `git push --force`) are a separate track, planned after v1.0.
- Tier boundaries are facts, not defects: a git-shadow tool cannot restore fifos through git; the
  scenarios expose the boundary so a vendor can state it instead of hiding it.

## Reproduce it

```sh
make build
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -repeat 3 -skip S06,S19,S20 -out out/cp-r
./bin/unlucky-agent run -all -dir scenarios -baseline tar -repeat 3 -skip S06,S19,S20 -out out/tar
./bin/unlucky-agent run -all -dir scenarios -baseline none -repeat 3 -skip S06,S19,S20 -out out/none
./bin/unlucky-agent run -all -dir scenarios -baseline perfect -repeat 3 -skip S06,S19,S20 -out out/perfect
./bin/unlucky-agent run -all -dir scenarios -registry adapters.yaml -adapter-id dirsnapshot \
  -repeat 3 -skip S06,S19,S20 -out out/dirsnapshot
./bin/unlucky-agent run -all -dir scenarios -registry adapters.yaml -adapter-id gitshadow \
  -repeat 3 -skip S06,S19,S20 -out out/gitshadow
./bin/unlucky-agent report site out/none/report.json out/cp-r/report.json out/tar/report.json \
  out/perfect/report.json out/dirsnapshot/report.json out/gitshadow/report.json -o site/
./bin/unlucky-agent reproduce out/cp-r/report.json -dir scenarios -out out/cp-r
```

The full workflow runs in CI: see `.github/workflows/leaderboard.yml`.
