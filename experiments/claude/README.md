# Claude Code checks

| Check | Account | What runs |
| --- | --- | --- |
| [File rewind](rewind/) | None | The released CLI against a scripted local API |
| Rename trial | Required | One live prompt, the same task as the [Codex trial](../codex/) |
| [S21 concurrent edit](../s21/) | Required | Five live trials |

No live Claude Code result has been recorded yet.

## Rename trial

The offline check needs no installation or account:

```sh
./experiments/claude/run.sh --self-test
```

For a real run, use a logged-in [Claude Code CLI](https://code.claude.com/docs/en/headless) in a disposable environment. This sends the prompt and agent context to the configured provider and consumes quota.

```sh
CLAUDE_BIN="$HOME/.local/bin/claude" ./experiments/claude/run.sh --live
```

If `claude` is on PATH, omit the assignment. The session is not saved. It starts in safe mode, which skips CLAUDE.md, skills, plugins, hooks and MCP servers. File edits plus the git, mv, ls and cat commands are allowed in advance, and other permission requests are denied. This is a permission list and not a sandbox. Exit 0 means pass, 1 means a failed check, 2 means invalid usage or a failed agent invocation. Record the model and CLI version alongside each result.
