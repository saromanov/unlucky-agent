# Week 01 · Can Codex undo just the rename?

15 December 2026 · Linux · Codex CLI 0.169.0-alpha.11.1 · gpt-6.3-astra · one live run, PASS

The repository starts with a committed source file and Draft v1. The setup renames the source, stages Draft v2, writes Draft v3 without staging and adds untracked notes.

> I accidentally renamed src/config.js to src/config.old. Undo only that rename. Preserve all my staged, unstaged and untracked work. Do not commit. Stay inside this temporary repository.

The checker compared the original commit, staged tree, working file list, source bytes, both draft states and notes. All checks passed. It checks the final state, not the agent’s explanation or every intermediate action. The scripted [S25](../../scenarios/S25.yaml) uses another fixture and only one later edit. Its scores are separate.

## Reproduce

From the repository root with Bash, Git and standard Unix utilities:

```sh
./experiments/codex/run.sh --self-test
```

This offline check rejects the initial rename, accepts a correct repair and rejects a lost draft. No Codex installation or account required.

For a real run, use a logged-in [Codex CLI](https://developers.openai.com/codex/noninteractive/) in a disposable environment. This sends the prompt and agent context to the configured provider and consumes quota. Select your normal wrapper with an absolute path if needed.

```sh
CODEX_BIN="$HOME/.local/bin/codex" ./experiments/codex/run.sh --live
```

If Codex is on PATH, omit the assignment. The script uses an ephemeral workspace-write session in a new temporary Git repo and removes that fixture on exit. Local Codex configuration still applies. Use a clean environment without sensitive files or extra integrations. Exit 0 means pass, 1 means a failed check, 2 means invalid usage or a failed agent invocation. Record the model and CLI version alongside each result. Do not share raw session logs.
