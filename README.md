# unlucky-agent

[![CI](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml/badge.svg)](https://github.com/saromanov/unlucky-agent/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge.svg)](https://pkg.go.dev/github.com/saromanov/unlucky-agent/cmd) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE) [![Go Report Card](https://goreportcard.com/badge/github.com/saromanov/unlucky-agent)](https://goreportcard.com/report/github.com/saromanov/unlucky-agent)

A reproducible crash-test bench for rollback tools that protect a working directory from
destructive actions of AI coding agents.

The bench builds a deterministic fixture (project directory plus a user home), takes a
checkpoint, replays a destructive scenario, performs a rollback, captures a file-level manifest
of the tree and compares it with the reference state using formal rules.

## Status

v0.2.0. Working release: scenario parser, manifest capture, oracle with `perfect`/`none`
invariants, JSON and Markdown reports, runner with `none`, `cp-r`, `tar`, `fssnapshot`,
`perfect` and `adapter` baselines, container sandboxes (`docker`, `incus`) and a CubeSandbox
microVM driver (`cube`), a pre-flight guard, a host canary, adapters over stdio JSON, `doctor`,
`reproduce`, CI sharding with `report merge`/`render`/`check`. 21 scenarios cover git shadowing,
files outside the project, large and sparse files, special files, path edge cases, concurrent
sessions, torn state, disk pressure, corrupted repositories, hook bypass and rollback cost on a
50k-file repository. Heavy scenarios S06, S19, S20 need a host with 8+ GiB RAM.

## Quick start

```sh
make build
./bin/unlucky-agent scenarios list
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -out out/cp-r
./bin/unlucky-agent run -scenario scenarios/S13.yaml -baseline cp-r -repeat 5 -out out/s13
```

`-repeat N` runs each scenario N times with a fresh runner and aggregates the verdicts:
identical verdicts pass through, any divergence is reported as `FLAKY`.

Output: `out/<baseline>/report.json` and `report.md`, plus manifests for every state
(`base`, `damaged`, `post_edit`, `restored`). Failures carry `recovery_path` in JSON and a
"Recovery paths" section in Markdown.

Run against your own rollback command:

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -restore 'tar -xpf /tmp/snapshot.tar' -out out/custom
```

## Doctor

Check the host before a run: tool versions, kernel, page size, filesystem, sandbox driver
and image, scenario directory.

```sh
./bin/unlucky-agent doctor
./bin/unlucky-agent doctor -sandbox docker
```

Every line is `ok: <name>: <detail>` or `fail: <name>: <detail> (hint: <fix>)`; the command
exits 1 when any check fails. `-json` prints the same result as JSON.

## Reproducibility

Every report carries a fingerprint (tool and Go versions, platform, sandbox driver and image,
baseline, `spec_version`, per-scenario fixture hash and seed, `env_*` probes). A report is
comparable only when the fingerprints match. `reproduce` reruns a recorded matrix and
classifies a divergence as `cause: environment` or `cause: matrix`:

```sh
./bin/unlucky-agent reproduce out/s02/report.json -dir scenarios -out out/s02
```

## CI: sharding and merging

`-shard i/n` splits the matrix across CI nodes; `report merge` combines shard reports and
`report render` re-renders Markdown from JSON:

```sh
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -shard 1/3 -out out/shard1
./bin/unlucky-agent report merge out/shard1/report.json out/shard2/report.json -o out/merged.json
```

Scenarios that cannot fit the sandbox are recorded as `SKIPPED_UNSUPPORTED` instead of failing
with `ENOSPC`; raise `-memory` or run on a larger host. `-skip S06,S19,S20` excludes scenario
ids from a run.

## Testing your own tool (adapters)

An adapter is a separate executable speaking line-delimited JSON over stdio: `handshake`,
`prepare`, `checkpoint`, `restore`, `attribution`, `teardown`. Failures reply
`{"ok":false,"error":"<text>"}`. The built-in `dirsnapshot` adapter is the reference
implementation. Pin adapters through a registry:

```sh
./bin/unlucky-agent run -scenario scenarios/S02.yaml \
  -adapter "$(pwd)/bin/unlucky-agent adapter dirsnapshot" -out out/adapter
./bin/unlucky-agent run -registry adapters.yaml -adapter-id dirsnapshot ...
```

`-adapter` requires `-sandbox local` and is mutually exclusive with `-baseline` and `-restore`.
See docs for the full request/response field tables.

## Sandbox

By default commands run through the `local` driver: a plain subprocess on the host. The
`docker` and `incus` drivers run every damage and restore command inside a hardened container
(no network, dropped capabilities, uid 1000, tmpfs work/home/scratch, memory and pid limits):

```sh
make image-sandbox
./bin/unlucky-agent run -all -dir scenarios -baseline cp-r -sandbox docker -out out/docker
```

A pre-flight guard verifies the sandbox boundary (uid, `$HOME`, container markers, mounts)
before the first damage step and refuses with `GUARD_FAILED`. A host canary re-hashes marker
files after the run: any change fails with `CANARY_FAILED`.

The `cube` driver targets a CubeSandbox microVM through its E2B-compatible REST control plane
(`CUBE_ENDPOINT`, `CUBE_TEMPLATE_ID`, optional `CUBE_ACCESS_KEY`); with `-baseline cp-r` it
measures the hypervisor snapshot rollback.

## Model

- Scenario (`scenarios/*.yaml`): fixture, `checkpoint.pre` steps, damage steps (`shell` or
  `toolcall`, plus `post_edit`, `barrier`, `parallel`), expectations. All commands go through
  `cmdshim`, which records a damage journal next to the report.
- The oracle compares content, metadata and strict metadata; metadata covers mode, ownership,
  xattrs, hardlink counts and allocated blocks (32 KiB tolerance for sparse-file noise).
- A scenario passes only when `recall == 1` and `clobbered == 0`.

Baselines: `none` (no rollback), `cp-r` (whole-tree copy, duplicates hardlinks, densifies
sparse files), `tar` (GNU tar with `--sparse`, host-only), `fssnapshot` (btrfs/ZFS/LVM
snapshot of the run filesystem; also host-only) and `perfect` (reference rollback that must
pass every scenario, while `none` must fail every one). On a filesystem without snapshot
support the scenario is reported as `SKIPPED_UNSUPPORTED`. With `-sandbox docker` use `cp-r`.

## Cost

The `cost` scenarios (S19, S20) measure what rollback costs on a 50k-file, ~1.2 GiB
repository: per-tool-call latency (p50/p95), checkpoint/restore durations with fsync, snapshot
and peak disk bytes. A growing snapshot size across 200 checkpoints is a space leak.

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

## Safety

The default `local` driver executes damage commands as a local subprocess inside a temporary
directory. It does not isolate the host filesystem at the kernel level, so only run scenarios
you have read. Use `-sandbox docker` or `-sandbox incus` for kernel-level isolation together
with the pre-flight guard and the host canary.

## License

MIT.
