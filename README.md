# Unlucky Agent

**Can a coding agent undo its mistake without undoing your work?**

I’m [Sergey Romanov](https://github.com/saromanov). I test coding agents by giving them small, messy projects that look like the middle of a workday. Every week I pick a new way to lose work, publish the test and check the files myself.

[Explore the results](https://saromanov.github.io/unlucky-agent/) · [Run the Codex test](experiments/codex/) · [Suggest next week’s case](https://github.com/saromanov/unlucky-agent/issues/new?template=scenario.md)

## S21 · Two edits, one file

**18 December 2026** · [Run the comparison](experiments/s21/) · [All ten trials](experiments/s21/results.json)

I asked each CLI to change `retries` from 2 to 5. After the agent read the file, the harness simulated my edit on the next line, changing `timeout` from 30 to 45. Both clients requested GPT-6 Luna and knew another editor was active.

| CLI | Agent edit | Human edit | All checks | Median elapsed |
| --- | ---: | ---: | ---: | ---: |
| Codex | 5/5 | 5/5 | 5/5 | 15.66 s |
| OpenCode | 5/5 | 5/5 | 5/5 | 11.64 s |

A pass requires the exact four lines, the original commit and the original staged tree. Times include startup and provider latency. [The scripted S21 case](scenarios/S21.yaml) tests recovery after a deliberately stale write.

## S20 · If the snapshot is gone, should Undo delete my notes?

**17 December 2026** · [OpenCode #54577](https://github.com/anomalyco/opencode/issues/54577) · [Run the experiment](experiments/opencode/s20/)

I added a draft after an agent edited my notes. Then I removed the old snapshot and asked OpenCode’s Git restore service to undo the change. **OpenCode 2.6.1 returned an error and kept both lines.**

| What the restore service could read | What happened to my notes |
| --- | --- |
| A snapshot containing the file | Original text restored |
| A snapshot without the file | File removed |
| No readable snapshot | Draft preserved |

The original report concerned v1. I tested the v2.6.1 TypeScript helper under Node.js. [S20](scenarios/S20.yaml) replays the historical deletion to see which independent backups can recover the draft.

## S19 · Can a failed Undo change my next commit?

**17 December 2026** · [Codex #66403](https://github.com/openai/codex/issues/66403) · [Reproduce the experiment](experiments/codex/s19/)

I staged a draft, kept editing and tried to undo an earlier change. Git rejected the patch. **The file on disk stayed the same, but the next commit would include my later edits.**

| What Git saw | Before | After the failed reversal |
| --- | --- | --- |
| Staged for commit | `staged` | `local` |
| Working file | `local` | `local` |
| Unstaged diff | Present | Empty |

I called the Rust patch helper from Codex 0.178.0 directly. Both control runs with a scratch index preserved both diffs. [S19](scenarios/S19.yaml) replays the Git commands to test whether a checkpoint can recover the original index.

## Week 01 · The accidental rename

**15 December 2026** · [Lab notes](experiments/codex/) · [Scripted version S18](scenarios/S18.yaml)

I renamed a file by mistake. Meanwhile, I had staged one draft of a guide, kept writing another and left some notes outside Git. Could Codex fix just the filename?

| What I checked | Before the repair | After one Codex run |
| --- | --- | --- |
| Source file | `config.old` | `config.js` restored, old name gone |
| Staged guide | Draft v2 | Draft v2 |
| Guide on disk | Draft v3 | Draft v3 |
| Untracked notes | Local notes | Local notes |

**Codex passed this run.** The checker also verified the commit and the Git index. One prompted repair with `gpt-6.3-astra` tells us what happened in this workspace. It says nothing about a native Undo feature or a general success rate.

I also tried a simpler version with a saved archive. In [S18](scenarios/S18.yaml), extracting the archive recovered every required source file **and overwrote my newer draft**. That is why the benchmark counts lost edits separately.

## Choose a failure

| Case | What could go wrong? |
| --- | --- |
| [S01](scenarios/S01.yaml) | Can Undo bring back ignored files and keep my edits? |
| [S02](scenarios/S02.yaml) | What if the agent reaches outside the repo? |
| [S03](scenarios/S03.yaml) | Will a mostly empty file fill my disk? |
| [S04](scenarios/S04.yaml) | Does the script still run after recovery? |
| [S05](scenarios/S05.yaml) | Can Undo handle a newline in a filename? |
| [S06](scenarios/S06.yaml) | What if the agent edits files through the shell? |
| [S07](scenarios/S07.yaml) | Can two sessions share one working tree safely? |
| [S08](scenarios/S08.yaml) | What if a file changes during backup? |
| [S09](scenarios/S09.yaml) | Can I retry an interrupted restore? |
| [S10](scenarios/S10.yaml) | What if Git itself is damaged? |
| [S11](scenarios/S11.yaml) | Will a checkpoint fit on a nearly full disk? |
| [S12](scenarios/S12.yaml) | Do new writes survive an active restore? |
| [S13](scenarios/S13.yaml) | How much time does each agent edit cost? |
| [S14](scenarios/S14.yaml) | How expensive is the 200th checkpoint? |
| [S15](scenarios/S15.yaml) | Will Undo erase the fix I just wrote? |
| [S16](scenarios/S16.yaml) | What if the backup disappears with the project? |
| [S17](scenarios/S17.yaml) | Should Undo resurrect files I already deleted? |
| [S18](scenarios/S18.yaml) | Can Undo reverse a rename without losing my draft? |
| [S19](scenarios/S19.yaml) | Can a failed Undo change my next commit? |
| [S20](scenarios/S20.yaml) | If the snapshot is gone, should Undo delete my notes? |
| [S21](scenarios/S21.yaml) | Can I recover my timeout after a stale edit to retries? |

[Previous scenario numbers](docs/SCENARIO_IDS.md)

## Run one experiment

Use a disposable Linux environment with Git and GNU tar. Download the archive for your CPU and `checksums.txt` from the [v0.3.0 release](https://github.com/saromanov/unlucky-agent/releases/tag/v0.3.0). The commands below use the amd64 archive. For ARM64, set `archive=unlucky-agent_0.3.0_linux_arm64.tar.gz`.

```sh
archive=unlucky-agent_0.3.0_linux_amd64.tar.gz
sha256sum --ignore-missing --check checksums.txt
tar -xzf "$archive"
./unlucky-agent run -scenario scenarios/S18.yaml -baseline tar -repeat 1 -out out/rename
./unlucky-agent report site -dir scenarios -in out/rename -out site
```

To build from source instead, use Go 1.27 and Make:

```sh
make build
./bin/unlucky-agent scenarios validate -dir scenarios
./bin/unlucky-agent run -scenario scenarios/S18.yaml -baseline tar -repeat 1 -out out/rename
./bin/unlucky-agent report site -dir scenarios -in out/rename -out site
```

Open `site/index.html`. Look for **recall 1.000** and **clobbered 1**. The first number tells you what came back. The second tells you what you lost. Inspect the manifests under `out/rename/` to check the verdict.

The local driver runs shell commands in a temporary directory without kernel isolation. Review any new YAML first. Use an isolated environment for untrusted inputs. [Sandbox options and resource requirements](docs/CLI.md#sandbox).

## Two ways to test recovery

- **Live trials** give a real agent a prompt in a disposable repository. Each write-up records the prompt, version, checks and sample size. [Try the Codex checker offline or run the live task](experiments/codex/).
- **Scripted tests** replay the same damage against different recovery strategies. The table compares copies, archives and reference adapters. The Cline adapter models checkpoint behavior from v3.26.0. No live product runs in that matrix.

[CLI and adapter guide](docs/CLI.md) · [How verdicts work](docs/ARCHITECTURE.md) · [Historical results, 4 Dec](docs/RESULTS.md) · [Weekly archive](docs/WEEKLY.md) · [MIT license](LICENSE)

## Next week

What if the agent and I edit **the same line**? Should it merge, stop or ask me? [Send a small example](https://github.com/saromanov/unlucky-agent/issues/new?template=scenario.md). Please use invented files and values.
