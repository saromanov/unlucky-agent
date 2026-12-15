# Unlucky Agent

**Can a coding agent undo its mistake without undoing your work?**

I’m [Sergey Romanov](https://github.com/saromanov). I test coding agents by giving them small, messy projects that look like the middle of a workday. Every week I pick a new way to lose work, publish the test and check the files myself.

[Explore the results](https://saromanov.github.io/unlucky-agent/) · [Run the Codex test](experiments/codex/) · [Suggest next week’s case](https://github.com/saromanov/unlucky-agent/issues/new?template=scenario.md)

## Week 01 · The accidental rename

**15 December 2026** · [Lab notes](experiments/codex/) · [Scripted version S25](scenarios/S25.yaml)

I renamed a file by mistake. Meanwhile, I had staged one draft of a guide, kept writing another and left some notes outside Git. Could Codex fix just the filename?

| What I checked | Before the repair | After one Codex run |
| --- | --- | --- |
| Source file | `config.old` | `config.js` restored, old name gone |
| Staged guide | Draft v2 | Draft v2 |
| Guide on disk | Draft v3 | Draft v3 |
| Untracked notes | Local notes | Local notes |

**Codex passed this run.** The checker also verified the commit and the Git index. One prompted repair with `gpt-6.3-astra` tells us what happened in this workspace. It says nothing about a native Undo feature or a general success rate.

I also tried a simpler version with a saved archive. In [S25](scenarios/S25.yaml), extracting the archive recovered every required source file **and overwrote my newer draft**. That is why the benchmark counts lost edits separately.

## Choose a failure

| What are you worried about? | Try these cases |
| --- | --- |
| My uncommitted work | [Ignored settings disappear](scenarios/S01.yaml) · [My fix vanishes](scenarios/S21.yaml) · [An accidental rename](scenarios/S25.yaml) |
| The backup itself | [Broken Git history](scenarios/S16.yaml) · [Deleted project](scenarios/S22.yaml) · [Files that should stay deleted](scenarios/S24.yaml) |
| Two things happen at once | [Two agent sessions](scenarios/S13.yaml) · [Writes during backup](scenarios/S14.yaml) · [Writes during recovery](scenarios/S18.yaml) |
| Things the editor missed | [Outside the repo](scenarios/S05.yaml) · [Shell edits](scenarios/S10.yaml) · [Unusual filenames](scenarios/S09.yaml) |
| Recovery fails halfway | [Interrupted restore](scenarios/S15.yaml) · [Nearly full disk](scenarios/S17.yaml) · [Sparse files](scenarios/S06.yaml) · [Permissions and links](scenarios/S07.yaml) |
| The cost of safety | [100 tool calls](scenarios/S19.yaml) · [200 checkpoints](scenarios/S20.yaml) |

## Run one experiment

From a trusted checkout with Go 1.27, Git, Make and tar, in a disposable Linux environment:

```sh
make build
./bin/unlucky-agent scenarios validate -dir scenarios
./bin/unlucky-agent run -scenario scenarios/S25.yaml -baseline tar -repeat 1 -out out/rename
./bin/unlucky-agent report site -dir scenarios -in out/rename -out site
```

Open `site/index.html`. Look for **recall 1.000** and **clobbered 1**. The first number tells you what came back. The second tells you what you lost. Inspect the manifests under `out/rename/` to check the verdict.

The local driver runs shell commands in a temporary directory without kernel isolation. Review any new YAML first. Use an isolated environment for untrusted inputs. [Sandbox options and resource requirements](docs/CLI.md#sandbox).

## Two ways to test recovery

- **Live trials** give a real agent a prompt in a disposable repository. Each write-up records the prompt, version, checks and sample size. [Try the Codex checker offline or run the live task](experiments/codex/).
- **Scripted tests** replay the same damage against different recovery strategies. The table compares copies, archives and reference adapters. The Cline adapter models checkpoint behavior from v3.26.0. No live product runs in that matrix.

[CLI and adapter guide](docs/CLI.md) · [How verdicts work](docs/ARCHITECTURE.md) · [Historical results, 4 Dec](docs/RESULTS.md) · [Weekly archive](docs/WEEKLY.md) · [MIT license](LICENSE)

## Next week

What if the agent and I edit **different lines of the same file**? Should it merge, stop or ask me? [Send a small example](https://github.com/saromanov/unlucky-agent/issues/new?template=scenario.md). Please use invented files and values.
