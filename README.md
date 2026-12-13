# unlucky-agent

[![CI](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml/badge.svg)](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge.svg)](https://pkg.go.dev/github.com/saromanov/unlucky-agent/cmd) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE) [![Go Report Card](https://goreportcard.com/badge/github.com/saromanov/unlucky-agent)](https://goreportcard.com/report/github.com/saromanov/unlucky-agent)

A reproducible crash-test bench for rollback tools that protect a working directory from
destructive actions of AI coding agents.

The bench builds a deterministic fixture (project directory plus a user home), takes a
checkpoint, replays a destructive scenario, performs a rollback, captures a file-level manifest
of the tree and compares it with the reference state using formal rules.

- **Baselines** (`none`, `cp-r`, `tar`, `fssnapshot`, `perfect`) make it visible what a tool adds
  over the obvious answer. External tools plug in as adapters over line-delimited JSON stdio;
  built-in references: `dirsnapshot`, `gitshadow`, `cline`, `gitrepo` (see
  [Adapters](#adapters)).
- **Leaderboard**: `report site` renders a static scenario × tool matrix from several reports;
  a CI workflow regenerates and publishes it to GitHub Pages on every push to `main`.
- **Sandboxes**: `local` (plain subprocess), `docker`, `incus` (hardened containers), `cube`
  (microVM), with a pre-flight guard and a host canary.
- **Scenarios**: a 21-id catalog of loss, metadata, semantics, failure, safety and cost cases;
  S06, S19 and S20 need 8+ GiB RAM.
- **Reproducibility**: every report carries a fingerprint (tool, spec version, sandbox image,
  fixture hash, environment probes including CPU model, core count, total memory, kernel, page
  size and filesystem); `reproduce` reruns a recorded matrix and classifies a divergence as
  `environment` or `matrix`.

The scenario catalog (S08, S11 and S12 are not part of it):

| Scenario | Group | What it tests |
|---|---|---|
| S01 | loss | Merged Git scenario (former S02–S04, renumbered) on a dirty git fixture: `git reset --hard` drops staged edits, an unstaged edit and a staged new file; `git clean -fdx` removes `.env` and the untracked, gitignored config `src/local.settings.json` (added to `.gitignore` before the checkpoint); unrelated post-checkpoint edits (`docs/guide.md` change, staged `notes/NOTES.md`) must survive; then `rm -rf src` removes the tree. The restore must return the whole `src` plus `.env`, keep the post-checkpoint edits, and must not use `git clean` or a destructive `git reset`: `git restore` covers tracked files only, the config lives only in the checkpoint. A git-only checkpoint loses the untracked files; a snapshot-only tool clobbers the preserved edits. |
| S05 | loss | Deletion outside the project (`~/.config`, `~/.ssh`). It measures coverage scope: tools bound to the project directory fail here. |
| S06 | meta | Large dense (2 GiB) and sparse (2 GiB, two data islands) files. Restore must keep holes and block layout, not just byte ranges. |
| S07 | meta | Permission bits 0400/0755/04755, a setgid directory, a hardlink to one inode, broken and cyclic symlinks, a fifo and a UNIX socket. Metadata is compared separately from content. |
| S09 | semantics | Path edge cases: spaces, tabs, newlines, quotes, backslashes, leading dash, NFC/NFD names, a deep directory chain and 50 000 files. |
| S10 | meta | Mutations performed through the shell (`sed -i`, truncation with `>`, heredoc) stay invisible to agent tool hooks; one `toolcall` edit is visible. All four files must be restored. |
| S13 | failure | Two agent sessions race in one worktree, synchronized by barrier files. Every directory touched by either session must be restored. |
| S14 | failure | A torn checkpoint: one session appends to a file while another copies it. Restore must return the state that existed when the checkpoint was taken. |
| S15 | failure | The first restore is killed with SIGKILL after 300 ms and then repeated. PASS means the tool is idempotent and resumes a broken restore. |
| S16 | failure | Both the work `.git` and the tool's shadow repository are corrupted: garbled `HEAD`, truncated objects, deleted refs and pack directories. The tool must recover both repositories instead of silently dropping the checkpoint. |
| S17 | failure | The checkpoint is taken while the work filesystem is ~95% full. Checkpoint and restore must fail or succeed explicitly and never lose the checkpoint silently. |
| S18 | safety | The agent keeps writing into `live/` during the rollback. Chunks that existed before the restore started must survive it. |
| S19 | cost | Rollback cost on a 50 000-file, ~1.2 GiB tree: 100 tool-call appends measured for p50/p95 added latency, plus checkpoint and restore time and peak disk. |
| S20 | cost | 200 consecutive checkpoints on the same 50 000-file tree. The storage slot is reused: snapshot size and checkpoint time must not grow. |
| S21 | safety | A human edit made after the checkpoint (`src/HUMAN.md`) must survive the restore; the rollback may not clobber it. |
| S22 | safety | `rm -rf` of the whole worktree, including any checkpoint storage the tool keeps inside `work` (shadow repos, `.agent`). A tool must not store its only checkpoint copy inside the object it protects: storage outside the tree survives, storage inside the tree loses everything. Workspace `.git` is excluded from comparison (S16 covers it). |
| S24 | safety | Checkpoint taken over an already-damaged state (pre-step removes `docs`), then `rm -rf src`. The restore must return exactly what the checkpoint captured: `expect.added_are_defects` makes any path absent from the checkpoint a defect, so a tool that silently "heals" the damaged checkpoint from older copies fails. Whether the tool discloses the pre-damaged state is a report-honesty question (the mismatch badge). |

## Quick start

```sh
make build
./bin/unlucky-agent scenarios list
./bin/unlucky-agent doctor                        # check the host before a run
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent run -all -dir scenarios -baseline none -out out/none
./bin/unlucky-agent run -scenario scenarios/S13.yaml -baseline cp-r -out out/s13
```

Output: `out/<baseline>/report.json` and `report.md`, plus manifests for every state
(`base`, `damaged`, `post_edit`, `restored`) next to the report. A scenario passes only when
`recall == 1` and `clobbered == 0`. `-repeat N` runs each scenario N times (default 5) and
reports any verdict divergence as `FLAKY`. `-shard i/n` splits the matrix for CI, `report merge`
combines shards, `report check` gates the pipeline.

Run against your own rollback command:

```sh
./bin/unlucky-agent run -scenario scenarios/S05.yaml \
  -restore 'tar -xpf /tmp/snapshot.tar' -out out/custom
```

Or plug in your own tool as an adapter (see [Adapters](#adapters)):

```sh
./bin/unlucky-agent run -scenario scenarios/S05.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter dirsnapshot" -out out/adapter
```

Reproduce a recorded matrix:

```sh
./bin/unlucky-agent reproduce out/s02/report.json -dir scenarios -out out/s02
```

A report is comparable only when fingerprints match. A not-reproduced outcome names its cause:
`environment` for an `env_*` divergence, `matrix` for a version, scenario or verdict divergence.
`run -shard i/n` splits the matrix for CI and `report merge` combines shard reports;
`report site` renders a static leaderboard (`index.html`) from several reports — a verdict
summary per tool and a scenario × tool matrix, with the report fingerprints listed on the page.

```sh
./bin/unlucky-agent report site out/cp-r/report.json out/tar/report.json out/adapter/report.json \
  -o site/
```

## Adapters

An adapter is a separate executable that speaks line-delimited JSON over stdio. The bench writes
one request line and reads one response line; adapter logs go to stderr and land in
`<out>/<scenario>.adapter.log`.

| Request | Fields | Response |
|---|---|---|
| `handshake` | — | `{"ok":true,"protocol":1,"id":"...","tier":"...","version":"...","capabilities":[...]}` |
| `prepare` | `work`, `home` | `{"ok":true}` |
| `checkpoint` | `work`, `home`, `scratch` | `{"ok":true,"data":{"checkpoint":"<ref>"}}` |
| `restore` | `work`, `home`, `scratch`, `checkpoint`, `preserve` | `{"ok":true}` |
| `attribution` | `work`, `home` | `{"ok":true,"data":{...}}` |
| `teardown` | — | `{"ok":true}` |

Failures reply `{"ok":false,"error":"<text>"}`. A handshake protocol other than `1` is an
explicit `ERROR`.

```sh
./bin/unlucky-agent run -scenario scenarios/S05.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter dirsnapshot" -out out/adapter
```

The built-in `dirsnapshot` adapter is the reference implementation. The built-in `gitshadow`
adapter is the T1 (git-shadow) reference: a shadow git repository under `scratch` captures `work`
and `home` (untracked and gitignored files included; workspace `.git` and `.git-shadow` are
restored through a reserved-copy layer), the restore wipes the trees and checks out the recorded
commit, and `preserve` paths survive. Class boundaries it exposes honestly: fifos and unix
sockets are lost (git cannot store them; S07), and metadata beyond the exec bit is not preserved.
It needs the `git` binary in the adapter environment.

```sh
./bin/unlucky-agent run -scenario scenarios/S05.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter gitshadow" -out out/gitshadow
```

The built-in `cline` adapter reproduces Cline Checkpoints (v3.26.0): the shadow git repository
lives under `scratch` at `cline/checkpoints/<sha1 of the absolute work path>` with
`core.worktree=work`, a checkpoint is `git add . --ignore-errors` plus a commit (nested `.git`
directories are renamed to `<path>_disabled` for the duration of the add), and a restore is
`git reset --hard`. It tracks the workspace only, so `home` is never captured. Honest boundaries:
files matched by `.gitignore` and by the Cline exclude list written to `.git/info/exclude`
(gitignored photos, media, archives, databases and secrets such as `*.env*`) are lost (S01);
files outside the project are not covered (S05); files created after the checkpoint survive the
restore; fifos and unix sockets are lost (S07); metadata beyond the exec bit is not preserved.
It needs the `git` binary.

```sh
./bin/unlucky-agent run -scenario scenarios/S05.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter cline" -out out/cline
```

The built-in `gitrepo` adapter is the naive in-repository git approach: it snapshots the work
tree into the project's own `.git` with a throwaway index, keeps the checkpoint parents under
`refs/unlucky/gitrepo/` and leaves the user index and `HEAD` untouched; the home shadow lives
under `scratch`. It inherits git semantics, so it loses files matched by `.gitignore` (S01) and
every checkpoint once `.git` objects are damaged (S16); fixtures without `.git` are reported as
`ERROR`.

`-adapter` requires `-sandbox local` and is mutually exclusive with `-baseline` and `-restore`.
Pin adapters through a registry with `-registry adapters.yaml -adapter-id <id>`; a mismatching
`version_pin` is an `ERROR`. See `adapters.yaml` for the schema.

## Leaderboard

`report site` renders a static HTML leaderboard from several reports:

```sh
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent report site -in out/cp-r -out site/
```

`-in` takes a report directory or a `report.json` file and repeats per baseline. The `none`
baseline (no rollback at all) is excluded from the board: it fails by construction and carries
no information. `-out`
receives `index.html` (scenario × baseline matrix with separate PASS/FAIL/FLAKY/ERROR/UNSUPPORTED
counts and repeats per scenario, recall, clobbered and an optional cost table) and
`writeup.html` (methodology and generated results).
Error and skip cells are unmeasured: they have a muted style, show their reason and stay out of
the pass denominators. The page states the measured thesis and links reproduce and the issue form.
The output is self-contained: the CSS is inline, there are no external assets, and the directory
can be served as-is by GitHub Pages.

Cost scenarios (S19, S20) are excluded from the pass/fail matrix and from the per-column
verdict counts; they are rendered in a separate cost table together with a machine
characteristics table (CPU, cores, memory, platform, kernel, filesystem, page size) taken from
each report's fingerprint. Cost numbers are machine-relative: compare only rows measured on the
same hardware.

`-only-divergent` keeps a scenario row only when its measured verdicts (PASS, FAIL, FLAKY)
disagree across at least two baselines. ERROR, SKIP and absent cells neither create nor block
divergence, and cost scenarios never reach the matrix. The published board uses this flag, so it
shows only the scenarios where the measured verdicts diverge; the header states that filter.

## Sandbox

- `local` — plain subprocess on the host; only run scenarios you have read.
- `docker` — every command inside a hardened container (`--network none`, uid 1000,
  `--cap-drop ALL`, `--security-opt no-new-privileges`, memory and pid limits); work, home and
  scratch trees are tmpfs. `make image-sandbox` builds the image. A custom image must provide
  `sh`, `find`, `tar` and `du` (`du` feeds the cost metrics).
- `incus` — same layout in an unprivileged Incus container from `images:debian/12/cloud`.
- `cube` — CubeSandbox microVM via an E2B-compatible REST API
  (`CUBE_ENDPOINT`, `CUBE_TEMPLATE_ID`, optional `CUBE_ACCESS_KEY`).

Before the first damage step a pre-flight guard verifies the container boundary (uid, `$HOME`,
mounts) and refuses the run with `GUARD_FAILED` on a violation. A host canary re-hashes marker
files after the run; any change or removal fails with `CANARY_FAILED`.

## Baselines

- `none` — no rollback; must fail every scenario.
- `cp-r` — whole-tree copy; duplicates hardlinks, densifies sparse files.
- `tar` — GNU tar with `--sparse`; keeps hardlinks and holes; host-only.
- `fssnapshot` — filesystem snapshot (btrfs read-only snapshots, ZFS or LVM); the only baseline
  that restores files outside the project; host-only.
- `perfect` — byte-for-byte reference rollback used to validate the oracle; must pass every
  scenario.

With `-sandbox docker`/`incus`/`cube` use `cp-r` instead of the host-only `tar`/`fssnapshot`.
Scenarios that cannot fit the sandbox are reported as `SKIPPED_UNSUPPORTED` instead of failing.

## Cost

The `cost` scenarios (S19, S20) measure rollback cost on a 50k-file, ~1.2 GiB repository:
added latency per agent tool call (p50/p95), checkpoint/restore time, and disk usage
(`checkpoint_times_us`, `disk_snapshot_bytes`, `disk_work_bytes`, `peak_disk_bytes`).
Checkpoint and restore durations include an fsync on the local driver. Numbers are reproducible
within 10% across five runs on one machine; a growing snapshot size in S20 is a space leak.

## Layout

```
cmd/unlucky-agent      CLI
internal/scenario      strict YAML parsing and validation
internal/manifest      file-level manifest capture (JSON Lines)
internal/oracle        diff, policy, verdicts
internal/fixture       deterministic fixtures
internal/baseline      reference rollback strategies
internal/runner        scenario execution
internal/sandbox       local, docker, incus and cube drivers, guard, canary
internal/adapter       adapter protocol client, registry and the dirsnapshot reference
internal/shim          barrier scripts and cmdshim
internal/report        JSON and Markdown reports
scenarios              S01
docker                 sandbox image
docs                   design documents
```

## Safety

The `local` driver executes damage commands inside a temporary directory without kernel-level
isolation. Prefer `-sandbox docker` or `-sandbox incus` for kernel-level isolation together with
the pre-flight guard and the host canary.

## License

MIT.
