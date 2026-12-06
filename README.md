# unlucky-agent

[![CI](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml/badge.svg)](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge.svg)](https://pkg.go.dev/github.com/saromanov/unlucky-agent/cmd) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE) [![Go Report Card](https://goreportcard.com/badge/github.com/saromanov/unlucky-agent)](https://goreportcard.com/report/github.com/saromanov/unlucky-agent)

A reproducible crash-test bench for rollback tools that protect a working directory from
destructive actions of AI coding agents.

The bench builds a deterministic fixture (project directory plus a user home), takes a
checkpoint, replays a destructive scenario, performs a rollback, captures a file-level manifest
of the tree and compares it with the reference state using formal rules.

- **Baselines** (`none`, `cp-r`, `tar`, `fssnapshot`, `perfect`) make it visible what a tool adds
  over the obvious answer. External tools plug in as adapters over line-delimited JSON stdio,
  including the built-in T1 (git-shadow) `gitshadow` reference.
- **Leaderboard**: `report site` renders a static scenario × tool matrix from several reports;
  a CI workflow regenerates and publishes it to GitHub Pages on every push to `main`.
- **Sandboxes**: `local` (plain subprocess), `docker`, `incus` (hardened containers), `cube`
  (microVM), with a pre-flight guard and a host canary.
- **Scenarios** (S01–S21): git shadowing of untracked files, files outside the project, large and
  sparse files, hardlinks/setuid/fifos/sockets, path edge cases, concurrent and torn state,
  corrupted `.git`, ~95% disk pressure, hook bypass by shell mutations, and rollback cost on a
  50k-file repository (S06, S19, S20 need 8+ GiB RAM).
- **Reproducibility**: every report carries a fingerprint (tool, spec version, sandbox image,
  fixture hash, environment probes); `reproduce` reruns a recorded matrix and classifies a
  divergence as `environment` or `matrix`.

## Quick start

```sh
make build
./bin/unlucky-agent scenarios list
./bin/unlucky-agent doctor                        # check the host before a run
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent run -all -dir scenarios -baseline none -out out/none
./bin/unlucky-agent run -scenario scenarios/S13.yaml -baseline cp-r -repeat 5 -out out/s13
```

Output: `out/<baseline>/report.json` and `report.md`, plus manifests for every state
(`base`, `damaged`, `post_edit`, `restored`) next to the report. A scenario passes only when
`recall == 1` and `clobbered == 0`. `-repeat N` runs each scenario N times and reports any
verdict divergence as `FLAKY`. `-shard i/n` splits the matrix for CI, `report merge` combines
shards, `report check` gates the pipeline.

Run against your own rollback command:

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -restore 'tar -xpf /tmp/snapshot.tar' -out out/custom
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

## Leaderboard

`report site` renders a static HTML leaderboard from several reports:

```sh
./bin/unlucky-agent run -all -dir scenarios -baseline none -out out/none
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent report site -in out/none -in out/cp-r -out site/
```

`-in` takes a report directory or a `report.json` file and repeats per baseline. `-out`
receives `index.html` (scenario × baseline matrix with PASS/FAIL/FLAKY/ERROR counts, recall,
clobbered and an optional cost table) and `writeup.html` (methodology and generated results).
The output is self-contained: the CSS is inline, there are no external assets, and the directory
can be served as-is by GitHub Pages.

## Testing your own tool (adapters)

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
sockets are lost (git cannot store them; S07), and metadata beyond the exec bit is not preserved.
It needs the `git` binary in the adapter environment.

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter gitshadow" -out out/gitshadow
```

`-adapter` requires `-sandbox local` and is mutually exclusive with `-baseline` and `-restore`.
Pin adapters through a registry with `-registry adapters.yaml -adapter-id <id>`; a mismatching
`version_pin` is an `ERROR`. See `adapters.yaml` for the schema.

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
scenarios              S01-S21
docker                 sandbox image
docs                   design documents
```

## Safety

The `local` driver executes damage commands inside a temporary directory without kernel-level
isolation. Prefer `-sandbox docker` or `-sandbox incus` for kernel-level isolation together with
the pre-flight guard and the host canary.

## License

MIT.
