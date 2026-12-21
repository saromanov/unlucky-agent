"""Append one compact snapshot and compare it with the same benchmark lane."""
import json
import subprocess
import sys
from pathlib import Path

root, source, lane, run, sha = sys.argv[1:]
directory = Path(root) / lane
directory.mkdir(parents=True, exist_ok=True)
events = []
for tool in ("cp-r", "tar", "gitshadow", "gitrepo", "cline"):
    path = Path(source) / f"{tool}.json"
    previous = directory / path.name
    if not path.exists():
        events.append(dict(tool=tool, error="UNAVAILABLE · benchmark failed"))
        continue
    report = json.loads(path.read_text())
    fields = "scenario_id verdict recall clobbered restore_ms peak_disk_bytes"
    compact = dict(schema=report["schema"], run=report["run"], results=[
        {key: row[key] for key in fields.split()} for row in report["results"]])
    changes = []
    if previous.exists():
        changes = json.loads(subprocess.check_output([
            "bin/unlucky-agent", "report", "diff", str(previous), str(path), "--json"]))
    previous.write_text(json.dumps(compact, separators=(",", ":")) + "\n")
    for d in changes:
        if d["Status"] in ("REGRESSION", "UNSTABLE", "MISSING"):
            print(f"::warning::{tool} {d['ID']} {d['Status']}")
    events.append(dict(tool=tool, rows=compact["results"], changes=changes,
                       date=report["run"]["started_at"]))
history = Path(root) / "runs"
history.mkdir(exist_ok=True)
(history / f"{run}.json").write_text(json.dumps(
    dict(run=run, sha=sha, lane=lane, events=events), separators=(",", ":")) + "\n")
