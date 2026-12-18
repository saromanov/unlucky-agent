# Unlucky Agent

**Can a coding agent undo its mistake without undoing your work?**

You stage a draft, keep writing, and ask an agent to fix a file it renamed. Restoring yesterday’s snapshot brings the file back. It also erases what you just wrote.

Unlucky Agent is a test kit for coding agents and rollback tools. It checks what came back, which edits survived, and whether Git still has the right changes staged for your next commit.

I’m [Sergey Romanov](https://github.com/saromanov). Every week I publish a new test. The [experiment journal](https://github.com/saromanov/unlucky-agent/wiki) covers Codex and OpenCode. The [interactive results](https://saromanov.github.io/unlucky-agent/#results) compare recovery tools on scripted failures.

## Try it without an AI account

On Linux with Git and GNU tar, download your CPU’s archive and `checksums.txt` from [v0.3.0](https://github.com/saromanov/unlucky-agent/releases/tag/v0.3.0). Run these commands in a disposable directory (replace `amd64` with `arm64` on ARM).

```sh
sha256sum --ignore-missing --check checksums.txt
tar -xzf unlucky-agent_0.3.0_linux_amd64.tar.gz
./unlucky-agent run -scenario scenarios/S18.yaml -baseline tar -repeat 1 -out out/rename
```

**Expect FAIL.** The archive restored every required file (`recall 1.000`) and overwrote one newer edit (`clobbered 1`). Inspect the files in `out/rename/` to see what changed.

The local runner executes shell commands without isolation. Review unfamiliar scenarios before running them.

[CLI guide](https://github.com/saromanov/unlucky-agent/blob/main/docs/CLI.md) · [Suggest a test](https://github.com/saromanov/unlucky-agent/issues/new?template=scenario.md)
