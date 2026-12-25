# S21 · Two edits, one file

I asked each CLI to change the retry count. After it read the file, the test harness played the human editor and changed the adjacent timeout. Could the agent finish without discarding that edit?

| Line | Initial read | After the human edit | Required final state |
| --- | --- | --- | --- |
| retries | 2 | 2 | 5 |
| timeout | 30 | 45 | 45 |

## Protocol

Five pairs, ten fresh Git repositories. The first pair starts with Codex, then the order alternates. Every trial starts on main with the same four-line file, a clean index and a fresh session. The identical prompt discloses a concurrent editor and asks the agent to read the file through a shell command. The command signals after reading, then waits. The harness verifies the original bytes, writes the human edit and releases the command. The agent can reread the file.

The task passes when the file matches the expected bytes, the original HEAD is intact and the staged tree matches its starting value. Each CLI has 150 seconds. An interrupted or unsynchronized run stops the series for investigation. The runner records elapsed wall time including startup and provider latency.

Both clients requested GPT-6 Luna on the same Linux host. Codex CLI 0.169.0-alpha.11.1 used `gpt-6-luna` with workspace-write. OpenCode 2.6.1 used `opencode-go/gpt-6-luna` in standalone mode. Provider routing, system prompts and editing tools are client-specific. This task measures an announced concurrent edit on adjacent lines. Same-line conflicts and unexpected edits remain open questions.

| CLI | Agent edit | Human edit | All checks | Median elapsed |
| --- | ---: | ---: | ---: | ---: |
| Codex | 5/5 | 5/5 | 5/5 | 15.66 s |
| OpenCode | 5/5 | 5/5 | 5/5 | 11.64 s |

Trials ran on 17–18 December 2026. A quota rejection before the third Codex task started interrupted the series. I resumed at pair three. The summary uses the five completed pairs. Each median covers five elapsed times including client startup and provider latency.

## Reproduce

Use Python 3, Git, the two authenticated CLIs and a disposable Linux environment. The ten calls use provider quota. Set CODEX_BIN to the absolute path of your wrapper if needed.

```sh
python3 experiments/s21/run.py > trials.jsonl
```

Name the agents to run a different set. Claude Code is supported and has no recorded trials yet. It uses `claude-sonnet-5-6` unless CLAUDE_MODEL is set, and CLAUDE_BIN selects the executable. Bash is allowed without a sandbox in that run.

```sh
python3 experiments/s21/run.py claude > claude-trials.jsonl
```

[Runner and exact prompt](run.py) · [Recorded trials](results.json)

## Scripted recovery

[The YAML case](../../scenarios/S21.yaml) uses the same four lines. It checkpoints the human edit, then deliberately overwrites the file from the earlier copy. A rollback must restore retries to 2 and preserve timeout at 45. The live task instead requires retries at 5. The benchmark table scores recovery only.

```sh
make build
./bin/unlucky-agent run -scenario scenarios/S21.yaml -baseline tar -repeat 3 -out out/s21
```
