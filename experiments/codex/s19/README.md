# S19 · Can a failed Undo change my next commit?

17 December 2026 · Linux · Git 2.53.0 · Rust 1.99.1 · [Codex 0.178.0](https://github.com/openai/codex/releases/tag/rust-v0.178.0)

I staged one draft of a file and continued editing it. Then I tried to reverse an earlier patch. Git rejected the patch. My editor still showed exactly what I had typed. The next commit would have included the later draft.

[Codex #66403](https://github.com/openai/codex/issues/66403) describes the Git command sequence. I compiled the [release’s apply.rs](https://github.com/openai/codex/blob/1009efd55b938f3e7c7e04d2ca19e4e54b2d389d/codex-rs/git-utils/src/apply.rs) unchanged in an isolated Rust harness and called `apply_git_patch` with `revert=true` and `preflight=false`. The harness imports the release’s environment scrubber and Git configuration constant. This measures the helper directly. Which UI actions reach this path remains unverified.

| State | Before | After using a scratch index | After using the real index |
| --- | --- | --- | --- |
| HEAD version | old | old | old |
| Real index | staged | staged | local |
| Working file | local | local | local |
| Git status | `MM a.txt` | `MM a.txt` | `M  a.txt` |
| Unstaged diff | present | unchanged | empty |

Two runs per condition produced the same result. All reverse patches returned 1 with “patch does not apply” and no applied or conflicted paths. The helper stages the working file before calling Git. The old patch was generated from an unstaged edit, so Git lacked the blob for the three-way merge. Direct application failed too. The preparatory staging persisted.

## Repeat the helper test

On Linux with Bash, Git, curl, sha256sum and a Rust 2024 toolchain, run from the project root:

```sh
./experiments/codex/s19/run.sh
```

The script downloads three pinned source files, checks their hashes and builds a temporary probe with Cargo. It checks the real staged blob, working bytes and both diffs after the control. The final line `FAIL: staged became local, the working file stayed local` and exit 1 reproduce the regression. A compiler error or an unexpected Git diagnostic is inconclusive.

## Can a checkpoint recover the original index?

[The YAML case](../../../scenarios/S19.yaml) replays the two Git operations and then tests recovery. Use a checkout containing S19. The v0.3.0 archive ends at S18.

```sh
make build
./bin/unlucky-agent run -scenario scenarios/S19.yaml -baseline tar -repeat 3 -out out/s19
```

In three repeats each, tar and the perfect reference passed. With no recovery, the working file survived and the index differed. The YAML compares raw index bytes, which can include Git cache metadata. A tool that rebuilds an equivalent index can fail that stricter check. Use the helper probe above to assess partial staging semantically.
