#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
if [[ -n ${CLAUDE_BIN:-} ]]; then
  exec python3 "$here/probe.py" "$CLAUDE_BIN"
fi
tag=${HELPER_TAG:-v2.1.358}
[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64) platform=linux-x64 ;;
  *) echo 'Set CLAUDE_BIN to an installed Claude Code executable on this platform' >&2; exit 2 ;;
esac
lab=$(mktemp -d)
trap 'rm -rf -- "$lab"' EXIT
echo '{"private":true}' > "$lab/package.json"
npm install --prefix "$lab" --cache "$lab/cache" --ignore-scripts --no-audit --no-fund "@anthropic-ai/claude-code-$platform@${tag#v}"
binary=$lab/node_modules/@anthropic-ai/claude-code-$platform/claude
sha256sum "$binary"
python3 "$here/probe.py" "$binary"
