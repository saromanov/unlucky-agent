# S20 · What if Undo cannot read the snapshot?

17 December 2026 · [OpenCode 2.6.1](https://github.com/anomalyco/opencode/releases/tag/v2.6.1) · Linux x64 · Node 24.15.0 · Git 2.53.0

A user reported losing their notes after undoing an old turn in OpenCode 1.19.0. Git could no longer read the saved tree. The v1 fallback treated that error as evidence that the file had never existed. The maintainer closed [#54577](https://github.com/anomalyco/opencode/issues/54577) as a v1 issue.

I checked the release binary’s SHA-256 and version. For the experiment I called [Git.tree.restore](https://github.com/anomalyco/opencode/blob/v2.6.1/packages/core/src/git.ts#L1126) from that tag’s source. [Snapshot.restore](https://github.com/anomalyco/opencode/blob/v2.6.1/packages/core/src/snapshot.ts#L242) delegates file recovery to this function.

## Three calls in a temporary Git repository

Before each call I wrote the same two lines to notes.txt, an agent edit and a later draft. Only the availability and contents of the selected tree changed.

| Tree | Expected and observed |
| --- | --- |
| Contains notes.txt | Restored the original text |
| Readable, omits notes.txt | Removed the file |
| Unreachable tree pruned from the temporary store | Returned a restore error and preserved both lines byte for byte |

**The v1 deletion did not reproduce in this v2 helper test.** The forced prune simulates an unavailable tree. OpenCode v2 normally packs objects. This test covers the Git service branch used for a single ASCII filename. It does not exercise the UI, a live model or automatic retention.

## Reproduce

From the repository root on Linux with Node 24, npm, Git, curl, GNU tar and sha256sum:

```sh
./experiments/opencode/s20/run.sh
```

The script downloads tagged source, checks git.ts, installs dependencies under a temporary prefix and runs the three assertions. A preliminary Bun 1.4.2 run stopped on the readable-tree control with a Git checkout error. The results above use Node and tsx.

## How much can a second backup save?

[The scripted benchmark](../../../scenarios/S20.yaml) models the historical failure. It prunes a synthetic store and takes an independent checkpoint of the latest notes. After verifying the failed lookup, it replays the deletion. The recovery tool must bring back both lines. Its score measures recovery after deletion.

```sh
make build
./bin/unlucky-agent run -scenario scenarios/S20.yaml -baseline tar -repeat 3 -out out/s20
```

Local results across three repeats per strategy were PASS for tar, cp-r, perfect and the gitshadow, gitrepo and cline reference adapters. The none baseline returned FAIL. Use a checkout containing S20. The v0.3.0 archive includes S01–S18.
