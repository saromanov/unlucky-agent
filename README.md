# Unlucky Agent

**Can a coding agent undo its mistake without undoing your work?**

You stage a draft, keep writing, and ask an agent to fix a file it renamed. Restoring yesterday’s snapshot brings the file back. It also erases what you just wrote.

Unlucky Agent is a test kit for coding agents and rollback tools. It checks what came back, which edits survived, and whether Git still has the right changes staged for your next commit.

I’m [Sergey Romanov](https://github.com/saromanov). Every week I publish a new test. The [experiment journal](https://github.com/saromanov/unlucky-agent/wiki) records the reviewed trials. The [interactive results](https://saromanov.github.io/unlucky-agent/#results) compare recovery tools on scripted failures.

## Supported agents

| Agent | Undo check, no account needed | Live trials with a model |
| --- | --- | --- |
| **Claude Code** | [File rewind in the released CLI](experiments/claude/rewind/) | [Rename](experiments/claude/) and [concurrent edit](experiments/s21/), ready to run, no results recorded yet |
| **Codex** | [Patch helper](experiments/codex/s19/) | [Rename](experiments/codex/) and [concurrent edit](experiments/s21/) |
| **OpenCode** | [Snapshot restore](experiments/opencode/s20/) | [Concurrent edit](experiments/s21/) |

The undo checks run daily against the latest release of each agent. To check Claude Code rewind yourself on Linux x64 with Python 3, Git and npm:

```sh
./experiments/claude/rewind/run.sh
```

## Try it without an AI account

Download the [latest release](https://github.com/saromanov/unlucky-agent/releases/latest) for Linux or macOS (amd64 or arm64). Verify the archive against `checksums.txt`, extract it in a disposable directory and run `./unlucky-agent demo --compare` with Git and GNU tar installed.

To build 0.4.0 from source with Go, run the following in a checkout.

```sh
make build
./bin/unlucky-agent demo --compare
```

![S18 demo summary. Tar and cp-r recover four paths but overwrite the draft. Only the perfect control passes.](docs/media/demo.gif)

The demo compares tar, cp-r, perfect and none. Its temporary reports are removed on exit. To keep evidence, use the following commands in a disposable checkout.

```sh
./bin/unlucky-agent run -scenario scenarios/S18.yaml -baseline tar -repeat 1 -out out/rename
./bin/unlucky-agent explain out/rename/report.json
```

**Expect FAIL.** The archive restored every required file (`recall 1.000`) and overwrote one newer edit (`clobbered 1`). [See the lost draft in the report](docs/media/lost-draft.png) or inspect the files in `out/rename/` to see what changed.

To compare two runs of the same tool, use `./bin/unlucky-agent report diff previous.json current.json`. See [continuous checks](docs/AUTOMATION.md) for scheduling, history and publication.

The local runner executes shell commands without isolation. Review unfamiliar scenarios before running them.

[CLI guide](https://github.com/saromanov/unlucky-agent/blob/main/docs/CLI.md) · [Suggest a test](https://github.com/saromanov/unlucky-agent/issues/new?template=scenario.md)
