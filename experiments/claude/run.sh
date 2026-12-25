#!/usr/bin/env bash
set -euo pipefail
agent_name='Claude Code'
run_agent() {
  local claude_bin=${CLAUDE_BIN:-claude}
  "$claude_bin" --version
  "$claude_bin" -p "$1" --safe-mode --strict-mcp-config --no-session-persistence \
    --permission-mode acceptEdits --permission-prompts none \
    --allowedTools 'Bash(git *)' 'Bash(mv *)' 'Bash(ls *)' 'Bash(cat *)'
}
source "$(dirname "$0")/../rename-trial.sh"
