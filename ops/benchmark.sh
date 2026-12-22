#!/usr/bin/env bash
set -euo pipefail
tool=$1
ua=bin/unlucky-agent
case "$tool" in
  cp-r|tar) args=(-baseline "$tool") ;;
  gitshadow|gitrepo|cline) args=(-record-errors -registry adapters.yaml -adapter-id "$tool") ;;
  *) exit 2 ;;
esac
out="out/$tool"
"$ua" run -all -light -skip S05,S11 -repeat 3 "${args[@]}" -out "$out"
python3 ops/check-matrix.py "$out/report.json" S05 S11
if [[ ${HEAVY:-false} == true ]]; then
  awk '/^MemTotal:/ {exit ($2 < 8000000)}' /proc/meminfo
  inputs=("$out/report.json")
  for id in S13 S14; do
    "$ua" run -scenario "scenarios/$id.yaml" -timeout 15m -repeat 1 "${args[@]}" -out "$out-$id"
    inputs+=("$out-$id/report.json")
  done
  "$ua" report merge "${inputs[@]}" -o "$out/merged.json"
  mv "$out/merged.json" "$out/report.json"
fi
mkdir -p out/reports
cp "$out/report.json" "out/reports/$tool.json"
