# Does Claude Code rewind keep my other work?

25 December 2026 · [Claude Code 2.1.358](https://github.com/anthropics/claude-code/releases/tag/v2.1.358) · Linux x64

Claude Code saves [checkpoints](https://code.claude.com/docs/en/checkpointing) of the files it edits. This check runs the released CLI, lets it change a temporary Git repository, then restores the files with the documented [`--rewind-files`](https://code.claude.com/docs/en/agent-sdk/file-checkpointing) option.

No model takes part. A local HTTP server plays the API and returns fixed tool calls, so the CLI needs no account and uses no quota. The CLI gets a temporary home directory and a placeholder key.

| Agent action | After the rewind | Kind |
| --- | --- | --- |
| Edit settings.ini | Original bytes restored. Staged and unstaged notes intact | Guarantee |
| Write a new file | File removed, everything else intact | Guarantee |
| Remove a file with Bash | File stays removed | Documented limit |
| Edit settings.ini, then I change the same file | My later change is discarded | Documented limit |

A broken guarantee ends in `FAIL` and exit 1. The limits are reported as `LIMIT` and do not change the verdict. If one is no longer reproduced, read the release notes and update this page. Exit 2 means the check could not run.

This covers the non-interactive rewind. The `/rewind` menu, conversation restore, subagents and symlinks remain untested.

## Reproduce

On Linux x64 with Python 3, Git and npm, from the repository root:

```sh
./experiments/claude/rewind/run.sh
```

The script installs the pinned npm release into a temporary directory. It needs about 500 MB there, so point `TMPDIR` at a disk if `/tmp` is small. Set `HELPER_TAG=v2.1.358` to choose another release, or `CLAUDE_BIN` to test an installed executable on any platform.
