#!/usr/bin/env bash
set -euo pipefail
cd "${1:-dist}"
sha256sum --check checksums.txt
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
for os in linux darwin; do
  for arch in amd64 arm64; do
    files=(unlucky-agent_*_"$os"_"$arch".tar.gz)
    [[ ${#files[@]} == 1 && -f ${files[0]} ]]
    grep -Fq "  ${files[0]}" checksums.txt
    tar tzf "${files[0]}" > "$temp/list"
    for file in unlucky-agent README.md LICENSE docs/media/demo.gif docs/media/lost-draft.png docs/CLI.md scenarios/S18.yaml; do
      grep -Fxq "$file" "$temp/list"
    done
  done
done
tar xzf unlucky-agent_*_linux_amd64.tar.gz -C "$temp"
cd "$temp"
./unlucky-agent scenarios validate
./unlucky-agent run -scenario scenarios/S18.yaml -baseline tar -repeat 1 -out out/rename
python3 - <<'PY'
import json
from pathlib import Path
row, = json.loads(Path("out/rename/report.json").read_text())["results"]
if (row["scenario_id"], row["verdict"], row["recall"], row["clobbered"]) != ("S18", "FAIL", 1, 1):
    raise SystemExit("Unexpected README demo result")
PY
