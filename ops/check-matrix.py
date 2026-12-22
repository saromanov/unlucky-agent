"""Validate the expected selection independently of report contents."""
import collections
import json
import subprocess
import sys
from pathlib import Path

catalog = subprocess.check_output(["bin/unlucky-agent", "scenarios", "list", "--light"], text=True)
expected = {line.split()[0] for line in catalog.splitlines() if line.startswith("S")} - set(sys.argv[2:])
data = json.loads(Path(sys.argv[1]).read_text())
actual = [r["scenario_id"] for r in data["results"]]
if not expected or sorted(expected) != sorted(actual):
    raise SystemExit(f"Expected {sorted(expected)}, got {sorted(actual)}")
counts = collections.Counter(r["verdict"] for r in data["results"])
print(f"### {data['run']['baseline']} · {len(actual)} cases")
print(" · ".join(f"{key} {counts[key]}" for key in sorted(counts)))
print()
for r in data["results"]:
    if r["verdict"] in ("ERROR", "SKIPPED_UNSUPPORTED"):
        print(f"- {r['scenario_id']} · {r['verdict']} · unmeasured")
        continue
    if r["verdict"] != "PASS":
        print(f"- {r['scenario_id']} · {r['verdict']} · {r['clobbered']} overwritten")
print()
