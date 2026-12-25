# Unlucky Agent CLI reference

[Back to the weekly tests](../README.md)

Use a disposable environment. S03, S13 and S14 require at least 8 GiB of RAM.

## Quick start

```sh
make build
./bin/unlucky-agent scenarios list
./bin/unlucky-agent doctor                        # check the host before a run
./bin/unlucky-agent run -scenario scenarios/S18.yaml -baseline cp-r -out out/cp-r
./bin/unlucky-agent run -scenario scenarios/S18.yaml -baseline none -out out/none
./bin/unlucky-agent run -scenario scenarios/S07.yaml -baseline cp-r -out out/s07
```

Output: `out/<baseline>/report.json` and `report.md`, plus manifests for every state
(`base`, `damaged`, `post_edit`, `restored`) next to the report. A scenario passes only when
`recall == 1` and `clobbered == 0`. `-repeat N` runs each scenario N times (default 5) and
reports any verdict divergence as `FLAKY`. `-shard i/n` splits the matrix for CI, `report merge`
combines shards, `report check` gates the pipeline.

Run against your own rollback command:

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -restore 'tar -xpf /tmp/snapshot.tar' -out out/custom
```

Or plug in your own tool as an adapter (see [Adapters](#adapters)):

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter dirsnapshot" -out out/adapter
```

Reproduce a recorded matrix:

```sh
./bin/unlucky-agent reproduce out/cp-r/report.json -dir scenarios -out out/cp-r
```

A report is comparable only when fingerprints match. A not-reproduced outcome names its cause:
`environment` for an `env_*` divergence, `matrix` for a version, scenario or verdict divergence.
`run -shard i/n` splits the matrix for CI and `report merge` combines shard reports;
`report site` renders a static leaderboard (`index.html`) from several reports — a verdict
summary per tool and a scenario × tool matrix, with the report fingerprints listed on the page.

```sh
./bin/unlucky-agent report site -dir scenarios -in out/cp-r/report.json \
  -out site/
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
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter dirsnapshot" -out out/adapter
```

The built-in `dirsnapshot` adapter is the reference implementation. The built-in `gitshadow`
adapter is the T1 (git-shadow) reference: a shadow git repository under `scratch` captures `work`
and `home` (untracked and gitignored files included; workspace `.git` and `.git-shadow` are
restored through a reserved-copy layer), the restore wipes the trees and checks out the recorded
commit, and `preserve` paths survive. Class boundaries it exposes honestly: fifos and unix
sockets are lost (git cannot store them; S04), and metadata beyond the exec bit is not preserved.
It needs the `git` binary in the adapter environment.

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter gitshadow" -out out/gitshadow
```

The built-in `cline` adapter reproduces Cline Checkpoints (v3.26.0): the shadow git repository
lives under `scratch` at `cline/checkpoints/<sha1 of the absolute work path>` with
`core.worktree=work`, a checkpoint is `git add . --ignore-errors` plus a commit (nested `.git`
directories are renamed to `<path>_disabled` for the duration of the add), and a restore is
`git reset --hard`. The adapter copies the checkpoint index for each restore attempt to isolate interrupted writes. This retry behavior belongs to the adapter and does not establish how the Cline product handles interruption. It tracks the workspace only, so `home` is never captured. Honest boundaries:
files matched by `.gitignore` and by the Cline exclude list written to `.git/info/exclude`
(gitignored photos, media, archives, databases and secrets such as `*.env*`) are lost (S01);
files outside the project are not covered (S02); files created after the checkpoint survive the
restore; fifos and unix sockets are lost (S04); metadata beyond the exec bit is not preserved.
It needs the `git` binary.

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter cline" -out out/cline
```

The built-in `gitrepo` adapter is the naive in-repository git approach: it snapshots the work
tree into the project's own `.git` with a throwaway index, keeps the checkpoint parents under
`refs/unlucky/gitrepo/` and leaves the user index and `HEAD` untouched; the home shadow lives
under `scratch`. It inherits git semantics, so it loses files matched by `.gitignore` (S01) and
every checkpoint once `.git` objects are damaged (S10); fixtures without `.git` are reported as
`SKIPPED_UNSUPPORTED`. The benchmark uses `-record-errors` for adapters so a completed report retains every case even when a checkpoint is lost. Setup and guard errors still stop the run.

`-adapter` requires `-sandbox local` and is mutually exclusive with `-baseline` and `-restore`.
Pin adapters through a registry with `-registry adapters.yaml -adapter-id <id>`; a mismatching
`version_pin` is an `ERROR`. See `adapters.yaml` for the schema.

## Leaderboard

`report site` renders a static HTML leaderboard from several reports:

```sh
./bin/unlucky-agent run -scenario scenarios/S18.yaml -baseline cp-r -out out/cp-r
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

Cost scenarios (S13, S14) are excluded from the pass/fail matrix and from the per-column
verdict counts; they are rendered in a separate cost table together with a machine
characteristics table (CPU, cores, memory, platform, kernel, filesystem, page size) taken from
each report's fingerprint. Cost numbers are machine-relative: compare only rows measured on the
same hardware.

`-only-divergent` keeps a scenario row only when its measured verdicts (PASS, FAIL, FLAKY)
disagree across at least two baselines. ERROR, SKIP and absent cells neither create nor block
divergence, and cost scenarios never reach the matrix. The published board leaves this flag off. With the flag the board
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
`cube` supports `none` and `cp-r` only: it has no `perfect` implementation and refuses the run.
Scenarios that cannot fit the sandbox are reported as `SKIPPED_UNSUPPORTED` instead of failing.

## Cost

The `cost` scenarios (S13, S14) measure rollback cost on a 50k-file, ~1.2 GiB repository:
added latency per agent tool call (p50/p95), checkpoint/restore time, and disk usage
(`checkpoint_times_us`, `disk_snapshot_bytes`, `disk_work_bytes`, `peak_disk_bytes`).
Checkpoint and restore durations include an fsync on the local driver. Check reproducibility
on the same machine across multiple runs. A growing snapshot size in S14 may indicate a space leak.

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
scenarios              weekly cases and regression suite
docker                 sandbox image
docs                   design documents
```

## Safety

The `local` driver executes damage commands inside a temporary directory without kernel-level
isolation. Prefer `-sandbox docker` or `-sandbox incus` for kernel-level isolation together with
the pre-flight guard and the host canary.

## License

MIT.

## Recovery diagnostics in 0.4.0

![The tar restore recovered all four required paths but overwrote the latest edit to docs/guide.md.](media/lost-draft.png)

```sh
./bin/unlucky-agent demo --compare
./bin/unlucky-agent explain out/rename/report.json
./bin/unlucky-agent report diff previous.json current.json --strict
./bin/unlucky-agent report diff previous.json current.json --json
./bin/unlucky-agent scenarios list --light
```

The bundled S18 demo runs once per strategy in a temporary directory. It uses tar by default.
Use a normal run to retain the reports. An expected recovery FAIL does not make the demo command fail.

Diff matches scenario IDs within one baseline. It checks schema, platform, sandbox, repeat count,
fixture hashes, seeds and environment details including filesystem and external tool versions.
CPU, core count, memory, kernel and Go or CLI version changes suppress cost deltas.
A matching fingerprint remains a proxy for comparable hardware. Repeated runs retain the
first trial's metrics and flag divergent verdicts. Do not treat timings as averages.

Strict mode returns a nonzero exit code for REGRESSION, MISSING, INCOMPARABLE, UNSTABLE or
UNVERIFIED. A newly measured case is NEW. A drop in recall or an increase in overwritten paths
counts as a regression even when both verdicts are FAIL. Review ERROR and skip outcomes separately.
The optional JSON array has ID, Before, After, Status and Metrics fields.

Protected paths kept counts entries selected by the preservation policy. A missing denominator
is shown as N/A. It measures paths, not individual edits within a file. Site details show up to
24 selected paths for manifests up to 4 MiB each. Before is the checkpoint, Damaged includes any
post-edit steps, Expected uses the applicable checkpoint or protected edit, and Actual is the
restored state. The view highlights lines by position for recognized public fixture samples only.
Other files show type, permission bits and a digest prefix. The oracle uses the full manifests.

Use `run -all --light` to omit cases requesting more than 1024 MiB of disk or memory.
