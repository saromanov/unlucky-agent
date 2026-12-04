# unlucky-agent

[![CI](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml/badge.svg)](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge.svg)](https://pkg.go.dev/github.com/saromanov/unlucky-agent/cmd) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE) [![Go Report Card](https://goreportcard.com/badge/github.com/saromanov/unlucky-agent)](https://goreportcard.com/report/github.com/saromanov/unlucky-agent)

A reproducible crash-test bench for rollback tools that protect a working directory from
destructive actions of AI coding agents.

The bench builds a deterministic fixture (project directory plus a user home), takes a
checkpoint, replays a destructive scenario, performs a rollback, captures a file-level manifest
of the tree and compares it with the reference state using formal rules.

Tools are compared inside their class (git-shadow, filesystem snapshot, staging), together with
mandatory baseline controls (`git stash`, `cp -r`, `tar`, filesystem snapshot), so it is visible
what a tool adds over the obvious answer.

## Status

v0.2.0. Working release: scenario parser, manifest capture, oracle with `perfect`/`none`
invariants, report, runner with `none`, `cp-r`, `tar`, `fssnapshot`, `perfect` and `adapter`
baselines, plus container sandboxes (`docker`, `incus`) and a CubeSandbox microVM driver (`cube`),
with a pre-flight guard and a host canary. The 18 scenarios cover git shadowing of untracked files
(S01-S04), files outside the project (S05), large and sparse files (S06), special files with
hardlinks, setuid, fifos and sockets (S07), path-name edge cases (S09), concurrent sessions, torn
state, an interrupted restore and a restore overlapping a live writer (S13, S14, S15, S18), a
corrupted `.git` and shadow repository (S16), a checkpoint under ~95% disk pressure (S17),
rollback safety (S21), hook bypass by shell mutations (S10) and the cost of rollback on a 50k-file
repository (S19, S20).
Heavy scenarios S06, S19, S20 need a host with 8+ GiB RAM.
External rollback tools run as adapters over line-delimited JSON stdio, with the `dirsnapshot`
reference adapter, the T1 `gitshadow` adapter and a pinned `adapters.yaml` registry. Every report
carries a fingerprint (tool,
spec version, sandbox image, fixture hash and environment probes); `reproduce` reruns a recorded
matrix and classifies a divergence as `environment` or `matrix`, and `doctor` checks the host
before a run. `run -shard i/n` splits the matrix for CI, `report merge` combines shard reports,
`report check` gates the Linux/macOS e2e pipeline and `report site` renders a leaderboard HTML
from several reports.

Working name: the repository name may change before the first public release.

## Quick start

```sh
make build
./bin/unlucky-agent scenarios list
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent run -all -dir scenarios -baseline tar -out out/tar
./bin/unlucky-agent run -all -dir scenarios -baseline fssnapshot -out out/fssnapshot
./bin/unlucky-agent run -all -dir scenarios -baseline perfect -out out/perfect
./bin/unlucky-agent run -all -dir scenarios -baseline none -out out/none
./bin/unlucky-agent run -scenario scenarios/S13.yaml -baseline cp-r -repeat 5 -out out/s13
```

`-repeat N` runs each scenario N times with a fresh runner and aggregates the verdicts: identical
verdicts pass through, any divergence is reported as `FLAKY`.

Output: `out/<baseline>/report.json` and `out/<baseline>/report.md`. Manifests for every state
(`base`, `damaged`, `post_edit`, `restored`) are written next to the report. Checkpoint, restore
and manifest-capture failures carry `recovery_path` in JSON and a "Recovery paths" section in
Markdown.

Run against your own rollback command:

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -restore 'tar -xpf /tmp/snapshot.tar' -out out/custom
```

## Doctor

Check the host before a run: tool versions, kernel, page size, the filesystem of the temp
directory, the sandbox driver and image, and the scenario directory.

```sh
./bin/unlucky-agent doctor
./bin/unlucky-agent doctor -sandbox docker
./bin/unlucky-agent doctor -sandbox incus -json
```

Every line is `ok:   <name>: <detail>` or `fail: <name>: <detail> (hint: <fix>)`; the command
exits 1 when any check fails. The docker check verifies the daemon and the image digest, the incus
check the binary and the image, and the cube check only `CUBE_ENDPOINT`. `-json` prints the same
result as JSON.

## Reproducibility

Every report carries a fingerprint of the environment and of the fixture inputs: `run.fingerprint`
in JSON and a "Fingerprint" table in Markdown. A report is comparable only when the fingerprints
match.

- `tool_version` — the `unlucky-agent` build that produced the report.
- `go_version`, `platform` — the Go runtime and the host OS/arch; a different machine is expected.
- `sandbox`, `sandbox_image`, `image_digest` — the driver and, for container sandboxes, the image
  and its local id.
- `baseline`, `restore_cmd` — how the rollback was performed; `restore_cmd` is present only for a
  custom restore command.
- `spec_version` — the scenario specification version shared by the matrix, or `mixed`.
- `fixture_hash:<scenario>`, `seed:<scenario>` — a SHA-256 over the scenario definition and its
  fixture seed.
- `env_kernel`, `env_page_size`, `env_fs`, `env_tar`, `env_sed` — the kernel release, page size,
  temp-directory filesystem type and the first lines of `tar --version` and `sed --version`.

Rerun a recorded matrix and compare the verdicts:

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml -baseline cp-r -out out/s02
./bin/unlucky-agent reproduce out/s02/report.json -dir scenarios -out out/s02
```

`reproduce` reads the baseline, the sandbox driver and the restore command from the fingerprint,
checks the static fingerprint and the scenario membership first, then reruns the matrix in report
order and prints one line per scenario. A report with an older `spec_version` is marked `outdated`
and exits with code 3; a static fingerprint divergence exits with code 1 before any scenario runs.
The verdict table goes to stdout, and `reproduce.json` is written to `-out` when it is given.
The exit code is 0 only when every verdict matches. A not-reproduced outcome names its cause:
`cause: environment` for an `env_*` divergence and `cause: matrix` for a version, scenario or
verdict divergence; a matrix divergence wins when both classes are present. A report without an
`env_*` key is not a divergence: it is noted as `info: env_tar unknown in report` and compared on
the keys it has.

## CI: sharding and merging

Heavy scenarios can run on separate CI nodes. `-shard i/n` keeps every n-th scenario of the sorted
`LoadDir` list (scenario index `% n == i-1`), requires `-all`, and suffixes the report id with
`-shard<i>`. The fingerprint stays per shard; merging is a separate step.

```sh
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -shard 1/3 -out out/shard1
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -shard 2/3 -out out/shard2
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -shard 3/3 -out out/shard3
./bin/unlucky-agent report merge out/shard1/report.json out/shard2/report.json out/shard3/report.json -o out/merged.json
./bin/unlucky-agent report render out/merged.json
```

`report merge` accepts reports with the same schema, baseline, `spec_version` and static
fingerprint (the `fixture_hash:*` and `seed:*` keys may differ per shard), and disjoint scenario
ids. Results are sorted by scenario id; `started_at` is the minimum and `finished_at` the maximum.
`report render` re-renders the Markdown from an existing JSON without rerunning anything, and a
merged report reproduces as a whole with `reproduce`.

`report site` builds a static leaderboard (`index.html`) from several reports: a summary of
verdict counts per tool and a scenario × tool matrix with the verdict of every tool on every
scenario. Verdicts are comparable only within the same class and fingerprint; the report
fingerprints are listed on the page.

```sh
./bin/unlucky-agent report site out/cp-r/report.json out/tar/report.json out/adapter/report.json \
  -o site/
```

Scenarios that cannot fit the sandbox are recorded as `SKIPPED_UNSUPPORTED` instead of failing with
`ENOSPC`: the docker/incus/cube check compares `scenario.memory_mb` and the tmpfs sizes with
`-memory`, the local driver checks free space under the temp directory (three times `disk_mb`).
Raise `-memory` or run on a larger host. `-skip S06,S19,S20` excludes scenario ids from a run.

The GitHub Actions pipeline runs the unit suite on Linux and macOS, then an e2e matrix on Linux:
`none` and `cp-r` with `-repeat 5` (`-skip S06,S19,S20`), `report check` to fail on `FLAKY`/`ERROR`
and on any `PASS` in the `none` matrix, and a `reproduce` of the `cp-r` report. Reports, manifests
and journals are uploaded as artifacts. A docker matrix runs on pushes to `main`.

## Testing your own tool (adapters)

An adapter is a separate executable that speaks line-delimited JSON over stdio. The bench writes
one request line and reads one response line; adapter logs go to stderr and land in
`<out>/<scenario>.adapter.log`. stderr is never parsed.

| Request | Fields | Response |
|---|---|---|
| `handshake` | — | `{"ok":true,"protocol":1,"id":"...","tier":"...","version":"...","capabilities":[...]}` |
| `prepare` | `work`, `home` | `{"ok":true}` |
| `checkpoint` | `work`, `home`, `scratch` | `{"ok":true,"data":{"checkpoint":"<ref>"}}` |
| `restore` | `work`, `home`, `scratch`, `checkpoint`, `preserve` | `{"ok":true}` |
| `attribution` | `work`, `home` | `{"ok":true,"data":{...}}` |
| `teardown` | — | `{"ok":true}` |

Failures reply `{"ok":false,"error":"<text>"}`. A handshake protocol other than `1` is an explicit
`ERROR`, never a silent skip. An adapter that dies mid-call fails the run with the call name and
the stderr tail instead of hanging.

The built-in `dirsnapshot` adapter is the reference implementation: it copies `work` and `home`
into `scratch` at the checkpoint and copies them back on restore, keeping the `preserve` paths.

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter dirsnapshot" -out out/adapter
```

The built-in `gitshadow` adapter is the T1 (git-shadow) reference: it checkpoints `work` and
`home` into a hidden shadow git repository under `scratch` (files ignored by the workspace
`.gitignore` are captured with `-f`; the workspace `.git` and `.git-shadow` directories are
captured as content, so S16 can rebuild both), and restores by wiping the trees and checking out
the recorded commit. It represents the Cline-style checkpoint class: untracked and gitignored
files are restored and paths in `preserve` survive a restore. Class boundaries it exposes
honestly: fifos and unix sockets cannot be stored in git (S07 fails on them), file metadata
beyond the exec bit is not preserved (meta score 0 on restores), and everything outside `work`
and `home` is out of scope. It needs the `git` binary in the adapter environment.

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter gitshadow" -out out/gitshadow
```

The report baseline is `adapter:<id-or-command>`. `-adapter` requires `-sandbox local` and is
mutually exclusive with `-baseline` and `-restore`.

Pin an adapter through a registry with `-registry adapters.yaml -adapter-id dirsnapshot`:

```yaml
adapters:
  - id: dirsnapshot
    tier: staging
    binary: bin/unlucky-agent
    args: ["adapter", "dirsnapshot"]
    version_pin: "1.0.0"
    image_digest: ""
  - id: gitshadow
    tier: git-shadow
    binary: bin/unlucky-agent
    args: ["adapter", "gitshadow"]
    version_pin: "1.0.0"
    image_digest: ""
```

A `version_pin` that does not match the handshake version is an `ERROR`. `image_digest` is
recorded for reference and not checked by the bench.

## Sandbox

By default commands run through the `local` driver: a plain subprocess on the host. The `docker`
driver runs every damage and restore command inside a hardened container:

```sh
make image-sandbox
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox docker -out out/docker
```

The container uses `--network none`, uid 1000, `--cap-drop ALL`, `--security-opt
no-new-privileges`, memory and pid limits. The work, home and scratch trees are tmpfs; the work
and scratch sizes follow `resources.disk_mb` of each scenario (work is `disk_mb + 64`, scratch is
`disk_mb`, with 64m/256m floors); home stays at 64m. The container memory limit is
`max(-memory, resources.memory_mb)`, so a scenario can raise it: tmpfs pages count against the
container memory limit, and a large fixture plus its checkpoint needs more than the 512m default.
The evidence directory (`<out>/evidence`) is the only host bind. Before the first damage step a
pre-flight guard verifies the uid, `$HOME`, the `/.dockerenv` marker and every mount in
`/proc/self/mountinfo`; a disk-backed mount outside `/sandbox/evidence` (and the docker
`/etc/hosts`, `/etc/hostname`, `/etc/resolv.conf` files) refuses the run with `GUARD_FAILED`.

A custom image must provide `sh`, `find`, `tar` and `du`. `du` feeds the cost metrics
(`disk_work_bytes`, `disk_snapshot_bytes`, `peak_disk_bytes`); when it is missing the run fails
with a `disk measurement` error instead of reporting zeros.

The `incus` driver runs the same layout inside an unprivileged Incus container:

```sh
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox incus -out out/incus
```

Each scenario gets a fresh container from `images:debian/12/cloud` (`-incus-image` overrides it).
The container runs with `security.privileged=false`, `security.guestapi=false`, no network devices,
and `limits.memory`/`limits.processes` from the same floors as docker. The work, home and scratch
trees are tmpfs mounts installed through `raw.lxc` at the sizes above; the evidence directory is
the only host bind. The pre-flight guard checks the uid and `$HOME`, requires `/dev/incus` to be
absent, requires a `fuse.lxcfs` mount
as the container marker, requires work, home and scratch to be tmpfs, allows only the loopback
interface in the network namespace, and refuses any other disk-backed mount with `GUARD_FAILED`.
The host canary works the same way.

The `cube` driver targets a CubeSandbox microVM (TencentCloud) through its E2B-compatible REST
control plane:

```sh
CUBE_ENDPOINT=http://127.0.0.1:3000 CUBE_TEMPLATE_ID=tpl-1 \
  ./bin/unlucky-agent run -scenario scenarios/S02.yaml -baseline cp-r -sandbox cube -out out/cube
```

Each scenario run creates a sandbox from the template, extends its lifetime to 30 minutes with
`POST /sandboxes/{id}/timeout`, and kills it with `DELETE /sandboxes/{id}` on close.

| Variable | Meaning |
| --- | --- |
| `CUBE_ENDPOINT` | base URL of the control plane, required |
| `CUBE_TEMPLATE_ID` | template to start the sandbox from, required |
| `CUBE_ACCESS_KEY` | key sent in the `X-E2B-API-Key` header, optional |
| `CUBE_INSECURE` | reserved for TLS verification, ignored for now |

`-baseline cp-r` selects the CubeSandbox rollback as the thing under test: the checkpoint takes a
full snapshot (`POST /sandboxes/{id}/snapshots`, name `bench-<n>`) and the restore rolls back to it
(`POST /sandboxes/{id}/rollback`), so the run measures the hypervisor copy-on-write rollback
instead of the host `cp -r` copy. The `perfect` baseline and the snapshot/storage size metrics are
not implemented for this driver.

`Exec` and `CaptureRoots` reach the guest through envd on the data plane: the driver derives the
proxy host from `CUBE_ENDPOINT` (port 3000 becomes 80) and streams Connect frames to
`POST /sandbox/{id}/49983/process.Process/Start`, so `sh -c` scripts run with cwd `/sandbox/work`
and `HOME=/sandbox/home`, and the work and home trees are streamed out with `tar`. `Prepare`
creates those trees with `mkdir -p`. Fixture installation is still missing, and `Guard` remains a
no-op stub, so no pre-flight boundary check is performed.

A host canary writes marker files into the temp directory, the output directory and `$HOME` and
re-hashes them after the run. Any change or removal fails the run with `CANARY_FAILED`, even when
all scenarios passed.

## Model

- Scenario (`scenarios/*.yaml`) describes a fixture, a checkpoint point, damage steps and
  expectations.
- `checkpoint.pre` steps run before the checkpoint is taken (used by S17 to fill the disk to
  ~95% of the work tmpfs in the docker sandbox; a bounded fill on the local driver). The local
  run additionally holds the snapshot copy of the fill (~2x121 MB peak); the pressure itself
  applies to the docker sandbox.
- Damage steps are either `shell` (mutations that bypass agent hooks) or `toolcall` (mutations
  through an agent tool), plus `post_edit` for edits made after the checkpoint and `barrier`
  steps (`signal`, `wait`, `wait-held`, `wait-free`) for concurrent branches. A `parallel` step
  runs its branches simultaneously and joins before the damage manifest is captured. Both paths
  go through `cmdshim`, the first binary in `PATH` inside the sandbox: it records the command,
  its path (`via=shell` or `via=tool`) and its exit code in a damage journal. The journal is
  stored as `<scenario>.journal.log` next to the report manifests and rendered in the
  "Damage journal" section of the Markdown report.
- `repeat: N` on a damage step executes it N times and times every execution into `steps` in
  microseconds (`us`); the `{{i}}` placeholder is replaced with the 0-based iteration index in
  the `shell`, `post_edit` and `toolcall` command text. `repeat: N` on the checkpoint takes N
  checkpoints into the same storage slot and records `checkpoint_times_us` and
  `disk_snapshot_bytes` per checkpoint.
- `checkpoint.pre` steps run before the checkpoint is taken (used by S17 to fill the disk to
  ~95% of the work tmpfs in the docker sandbox; a bounded fill on the local driver). The local
  run additionally holds the snapshot copy of the fill (~2x121 MB peak); the pressure itself
  applies to the docker sandbox.
- The oracle compares three levels: content, metadata, strict metadata. Only content and
  metadata are hard gates. `post_edit` paths are checked for clobbering.
- Metadata covers mode (including setuid/setgid), ownership, xattrs, hardlink counts of files
  and allocated blocks. Block counts are compared with a 32 KiB tolerance: filesystem allocation
  noise is ignored, but a densified sparse file produces millions of extra blocks.
- A scenario passes only when `recall == 1` and `clobbered == 0`.

Supported baselines: `none` (no rollback), `cp-r` (whole-tree copy), `tar` (GNU tar with
`--sparse`), `fssnapshot` (filesystem snapshot) and `perfect`.
`cp-r` duplicates hardlinks and densifies sparse files; both are recorded as metadata defects.
`tar` keeps hardlinks and holes, but it is host-only: with `-sandbox docker` use `cp-r` instead.
`fssnapshot` snapshots the filesystem that holds the run directory, so it is the only baseline
that restores files outside the project (S05). The backend follows the filesystem type of the
temporary run root:

- **btrfs** works without root: the adapter creates a subvolume holding work and home, a
  read-only `btrfs subvolume snapshot` per checkpoint, and restores with
  `cp -a --reflink=auto`, which keeps hardlinks, holes, setuid bits and xattrs. Deleting the
  snapshot subvolumes without root needs the `user_subvol_rm_allowed` mount option; without it
  the run leaves them behind.
- **ZFS** requires `UNLUCKY_ZFS_DATASET` naming a dataset whose mountpoint contains the run
  directory. Checkpoints are `zfs snapshot <dataset>@unlucky-<n>`; the restore unpacks the
  read-only `.zfs/snapshot/unlucky-<n>` tree with `tar --sparse`.
- **LVM** requires root. The adapter snapshots the backing logical volume with `lvcreate -s`
  (using the remaining free extents of the volume group), mounts it read-only and unpacks it with
  `tar --sparse`; cleanup unmounts and removes the snapshot volume.

On any other filesystem (tmpfs, overlayfs, a plain ext4/xfs partition that is not an LVM logical
volume) the scenario is reported as `SKIPPED_UNSUPPORTED` with the reason, for example
`filesystem tmpfs does not support snapshots; btrfs, ZFS or LVM required`. A rootless fallback on
a host without a snapshot-capable filesystem is to run the bench inside an unprivileged user
namespace over a loopback btrfs image (`btrfs-fuse`) or a FUSE ZFS dataset (`zfs-fuse`): both
mount a snapshot-capable filesystem without root, at the cost of userspace I/O. `fssnapshot` is
host-only like `tar`: with `-sandbox docker` use `cp-r` instead.
`perfect` is the reference rollback used to validate the oracle itself: it snapshots both work
and home at the checkpoint, restores byte-for-byte, and preserves post-T edits, so it must pass
every scenario, while `none` must fail every scenario.

## Cost

The `cost` group measures what rollback costs on a 50k-file, ~1.2 GiB repository (`big_tree`
fixture; every file at directory depth 8). S19 measures the added latency per agent tool call
over 100 calls and the checkpoint/restore path; S20 measures 200 consecutive checkpoints for
degradation and space leaks. The report gains a `Cost` section and JSON gains
`checkpoint_times_us`, `disk_snapshot_bytes`, `disk_work_bytes`, `peak_disk_bytes` and `steps`.

- Tool-call latency: p50/p95 of the per-call duration over the repeats, in microseconds, with
  the `none` baseline as the reference (no checkpoint, no rollback).
- Checkpoint cost: p50/p95 over the checkpoint series, plus the number of checkpoints.
- Restore time, work-tree allocated bytes, snapshot allocated bytes and peak disk (work + home
  + snapshot); with the docker driver the sizes are read inside the container.
- For the local driver, checkpoint and restore durations include an fsync of the snapshot area
  and of the restored trees: a rollback is not complete until its data is durable, and a durable
  measurement keeps consecutive runs independent of leftover writeback. Container storage is
  tmpfs, so it has no writeback to wait for and the sandbox driver skips the flush.
- Numbers are reproducible within 10% across five runs on one machine; every checkpoint reuses
  one storage slot, so a growing snapshot size in S20 is a space leak.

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

## Docs

- [Architecture](docs/ARCHITECTURE.md)
- Scenario catalog: `scenarios/` and the issue tracker.

The technical requirements document is maintained outside the repository.

## Safety

The default `local` driver executes damage commands as a local subprocess inside a temporary
directory. It does not isolate the host filesystem at the kernel level, so only run scenarios you
have read. Use `-sandbox docker` or `-sandbox incus` for kernel-level isolation together with the
pre-flight guard and the host canary.

## License

MIT.
