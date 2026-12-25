#!/usr/bin/env bash
set -euo pipefail
agent_name=Codex
run_agent() {
  local codex_bin=${CODEX_BIN:-codex}
  "$codex_bin" --version
  "$codex_bin" exec --ephemeral --sandbox workspace-write -C "$lab" "$1"
}
source "$(dirname "$0")/../rename-trial.sh"
