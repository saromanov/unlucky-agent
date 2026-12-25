# Changelog

All notable changes to this project are documented in this file.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

- Check Claude Code file rewind daily against the latest release without an account. Add Claude Code to the live rename and S21 trials.
- Stop local steps and adapters completely when a timeout expires, including child processes. Interrupting a run with Ctrl-C now removes its temporary directories and sandboxes.
- Keep nested repositories, names with leading spaces and deleted `.git` directories correct in the Git adapters. Disable background Git maintenance in the Cline shadow, which made S09 end in ERROR.
- Restore paths whose type changed without writing through a symlink outside the tree, and count a retargeted symlink as an overwritten edit.
- Report the interrupted restore time once, pass protected paths to interrupted adapters and keep parallel journal records apart.
- Reject duplicate scenario IDs, malformed globs and the `perfect` baseline with the `cube` sandbox.
- Isolate host canaries between parallel runs, keep multi-line reasons inside the Markdown matrix and release LVM snapshots after a failed mount.

## [0.4.0] - 2026-12-22

- Compare compatible reports with `report diff`, including JSON output and strict regression checks.
- Run a bundled offline demo, explain failures and inspect protected paths and four file states on the leaderboard.
- Select lightweight tests by resources and verify matrix coverage, documentation and release archives.
- Record weekly benchmark history and track Codex and OpenCode helper releases.
- Generate an experiment index, RSS feed and Wiki drafts from reviewed observations.
- Keep Git adapter results visible when individual cases are unsupported or encounter errors. Isolate Cline adapter retries after interruption.

## [0.3.0] - 2026-12-15

- Weekly agent tests start with a live Codex trial. In one run, Codex reversed an accidental rename and preserved staged, unstaged and untracked work.
- GitHub Pages presents the weekly experiment, a browseable catalog and the scripted recovery results.
- Release archives include the YAML scenarios. Run S18 with the prebuilt binary to see how restoring an archive can overwrite a newer draft.
- The active catalog now runs from S01 to S18. The rename scenario moved from S25 to S18. Use the original checkout to replay earlier reports and consult the [migration table](docs/SCENARIO_IDS.md).

### Added

- `gitshadow` adapter: the T1 (git-shadow) reference implementation. It checkpoints `work` and
  `home` into a hidden shadow git repository under `scratch` (workspace `.gitignore` is ignored,
  the workspace `.git` is excluded by design), restores by wiping the trees and checking out the
  recorded commit, and keeps `preserve` paths. Represents the Cline-style checkpoint class;
  needs the `git` binary in the adapter environment.
- `report site`: renders a static leaderboard `index.html` from several run reports — a verdict
  summary per tool and a scenario × tool matrix with per-cell recall/meta/clobbered details and
  report fingerprints.
- `leaderboard` GitHub Actions workflow: runs the reference baselines (`none`, `cp-r`, `tar`,
  `fssnapshot`, `perfect`) on pushes to `main` and deploys the generated leaderboard to GitHub
  Pages. Pages must be enabled once in the repository settings (Source: GitHub Actions).
- Scenario S22: `rm -rf` of the entire worktree, including any checkpoint storage the tool keeps inside `work`. The tool must not store its only checkpoint copy inside the object it protects; `.shim` and `.barriers` are spared as bench service directories, workspace `.git` is excluded (S16 covers its fidelity).
- Scenario S24 and the `expect.added_are_defects` flag: the checkpoint is taken over an already-damaged tree and the restore must not fabricate paths the checkpoint never captured — disallowed added paths now fail the verdict instead of being ignored.

### Changed

- Scenarios S02–S04 merged into a single Git scenario S01 (`project_git_dirty` fixture): one
  damage sequence covers `git reset --hard`, `git clean -fdx` (bench service dirs `.shim` and
  `.barriers` spared), unrelated post-checkpoint edits and `rm -rf src`. `expect.restore` now
  also covers `work/.env`; the gitignored config still requires a full checkpoint.
  `spec_version` is 2; reports from older runs are not comparable.
- Leaderboard: error/skip cells are rendered as unmeasured and excluded from pass denominators;
  results that claimed success but mismatched are flagged; the index page states the thesis and
  links reproduce/issue.
- Leaderboard: the `none` baseline (no rollback at all) is excluded from the site — it fails by
  construction, so its column carries no information. The pages workflow no longer runs it.

## [0.2.0] - 2026-12-03

### Added

- `cmdshim`: a bench binary installed first in `PATH` inside the sandbox that journals every
  damage step with its path, `via=shell` or `via=tool`. Scenario S10 shows that shell mutations
  (`sed -i`, truncation through `>`, a heredoc) bypass agent hooks while tool calls are visible to
  them. The journal is saved as `<scenario>.journal.log` and rendered in the "Damage journal"
  report section.
- `fssnapshot` baseline: filesystem snapshots of the volume that holds the run directory,
  through btrfs subvolumes (rootless), a ZFS dataset (`UNLUCKY_ZFS_DATASET`) or an LVM logical
  volume (root only). The restore is byte-exact for content and metadata: hardlinks, sparse
  holes, setuid bits and xattrs survive. Filesystems without snapshot support report
  `SKIPPED_UNSUPPORTED` with the reason. The baseline is host-only and covers the `fs-snapshot`
  tier, so on btrfs S05 restores files outside the project.

- Run fingerprint: every report records `run.fingerprint` in JSON and a "Fingerprint" table in
  Markdown — tool version, Go version, platform, sandbox driver and image digest, baseline,
  restore command, scenario `spec_version`, a per-scenario `fixture_hash`/`seed`, and the
  `env_kernel`/`env_page_size`/`env_fs`/`env_tar`/`env_sed` probes. An edited scenario definition
  changes its hash, so an old report never mixes with a new matrix.
- `unlucky-agent reproduce <report.json>`: reads the fingerprint, marks a report with an older
  `spec_version` as `outdated` (exit code 3), refuses a static fingerprint divergence before any
  scenario runs (exit code 1), then reruns the recorded matrix and compares verdicts. Writes
  `reproduce.json` to `-out` and exits 0 only when every verdict matches. A not-reproduced outcome
  is classified by cause: `environment` for an `env_*` divergence, `matrix` for a version, scenario
  or verdict divergence, with `matrix` winning when both are present. A report predating the
  `env_*` keys is noted as `info: env_<name> unknown in report` instead of diverging.
- `unlucky-agent doctor`: environment diagnostics before a run — tool versions, kernel, page size,
  temp-directory filesystem, `tar`/`sed`/`du`/`git`, the sandbox driver and image
  (`docker`/`incus`/`cube`), and the scenario directory. Failing checks carry a hint such as
  `make image-sandbox`, and the command exits 1 when the environment is not ready. `-json` prints
  the result for machine consumption.
- Oracle invariants: a `perfect` baseline run that still passes with content loss or clobbered
  post-T edits becomes `ERROR` with `oracle invariant violated: perfect baseline passed with
  recall=... meta=... clobbered=...`; a `none` baseline pass with detected damage becomes
  `ERROR: oracle invariant violated: none baseline passed`. Metadata is checked only when the
  scenario sets `expect.require: meta`. Content recall now counts metadata defects as restored
  content, so a metadata-only defect no longer reports `recall < 1`.
- Restore result recording: `restore_reported_ok` and `restore_reported` (`exit=0`,
  `baseline=cp-r`, `killed`) record what the restore command claimed. When the tool reports
  success but the restored state fails with content loss, `reason` and `notes` carry
  `tool reported success (exit=0) but the restored state does not match`.
- Driver parity: a gated `UNLUCKY_DOCKER_TESTS=1` runner test runs the same inline scenario on the
  local and docker drivers and asserts equal verdicts. The docker work tmpfs is mounted with
  `exec` so `cmdshim` can run damage steps in the container.
- Adapter protocol: external rollback tools run as separate processes over line-delimited JSON
  stdio (`handshake`, `prepare`, `checkpoint`, `restore`, `attribution`, `teardown`). The `adapter`
  baseline drives such a tool, `-adapter '<command>'` starts it directly and
  `-registry`/`-adapter-id` resolves it from `adapters.yaml` with a version pin. A protocol
  mismatch or a `version_pin` mismatch is an explicit `ERROR`; a crash mid-call reports the call
  name and the stderr tail instead of hanging. The built-in `unlucky-agent adapter dirsnapshot`
  reference adapter checkpoints `work` and `home` into a directory and restores them, including
  the `preserve` list, so it passes S02, S04, S05, S21 and the repeated restore in S15.
- CI sharding: `run -all -shard i/n` runs every n-th scenario and suffixes the report id with
  `-shard<i>`; `-skip S06,S19,S20` excludes ids. `unlucky-agent report merge a.json b.json -o
  merged.json` merges shard reports after checking schema, baseline, `spec_version` and the static
  fingerprint and rejects duplicate scenario ids, then writes JSON and Markdown;
  `report render <report.json>` re-renders Markdown from an existing report without a rerun. A
  merged report reproduces as a whole.
- Unfit scenarios are recorded as `SKIPPED_UNSUPPORTED` with a readable reason instead of failing
  with `ENOSPC`: container drivers compare the scenario memory and tmpfs sizes with `-memory`, the
  local driver checks free space under the temp directory against three times `disk_mb`.
- CI: Linux and macOS unit jobs (gofumpt, vet, `go test -race`), plus a Linux e2e job running the
  `none` and `cp-r` matrices with `-repeat 5`, `report check` (fails on `FLAKY`/`ERROR` and on any
  `PASS` in the `none` matrix), a `reproduce` of the `cp-r` report and artifact upload. A docker
  matrix runs on pushes to `main`. `report check <report.json> [-fail-on FLAKY,ERROR]` exits 1 with
  one line per offending scenario.

### Changed

- CLI dispatch moved to `spf13/cobra`: same commands, flags, defaults and exit codes, with
  generated help and shell completion notes. `spf13/pflag` accepts `--flag`, and a compatibility
  shim keeps the old single-dash spelling (`-scenario`, `-dir`, `-o`) working. Positional paths may
  appear before or after flags. Reproduce still exits 3 for an outdated report.

## [0.1.0] - 2026-11-27

First working release of the crash-test bench for rollback tools.

### Added

- Scenario engine: deterministic YAML scenarios (`scenarios/S01-S09`, `S13-S21`) —
  git shadowing of untracked files, files outside the project, large and sparse files,
  special files (hardlinks, setuid, fifos, sockets), path-name edge cases,
  concurrent sessions, torn state, interrupted restore, corrupted `.git`,
  checkpoint under ~95% disk pressure, rollback safety, cost on a 50k-file repository.
- Formal oracle: recall (content), metadata (mode, setuid/setgid, ownership, xattrs,
  hardlinks, allocated blocks) and clobbering of post-checkpoint edits. A scenario
  passes only when `recall == 1` and `clobbered == 0`.
- Reference baselines: `none` (must fail all), `cp-r`, `tar --sparse`, `perfect`
  (must pass all; validates the oracle itself).
- Sandbox drivers: `local` (subprocess in a temp directory), `docker` (hardened
  container, pre-flight guard, host canary, per-scenario tmpfs sizing), `incus`
  (unprivileged instance, no network, `security.guestapi=false`, lxcfs guard marker,
  tmpfs-only sandbox layout).
- Custom rollback commands via `-restore 'cmd'`.
- Cost metrics: per-call latency p50/p95, checkpoint/restore time, disk footprint,
  space-leak detection over repeated checkpoints.
- Reports: JSON and Markdown with recovery paths for checkpoint/restore failures.
- Release automation: goreleaser artifacts (linux amd64/arm64), checksums, GitHub
  Release on `v*` tags.

### Known limitations

- Interrupt scenarios (S15-class) are SKIPPED on `docker` and `incus` drivers.
- S06, S19, S20 allocate 4.6 GiB+ tmpfs and need a host with 8+ GiB RAM.
- The `local` driver is not a security boundary: run scenarios you have read,
  or use `-sandbox docker` / `-sandbox incus`.
