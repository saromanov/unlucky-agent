"""Keep a release timeline in each daily artifact for editorial review."""
import json
import sys
from pathlib import Path

agent = sys.argv[1]
ref = Path("previous", f"{agent}.json")
path = Path(f"{agent}.json")
old = json.loads(ref.read_text()) if ref.exists() else {}
new = json.loads(path.read_text())
history = old.get("history", [])
if not history and old:
    history.append({k: old[k] for k in ("tag", "commit", "verdict")})
entry = {k: new[k] for k in ("tag", "commit", "verdict")}
if history[-1:] != [entry]:
    history.append(entry)
new["history"] = history
path.write_text(json.dumps(new, indent=2) + "\n")
print(f"### {agent} helper · review draft")
print("\n| Release | Commit | Outcome | Change |\n|---|---|---|---|")
previous = None
for row in history:
    status = row["verdict"]
    label = {("FAIL", "PASS"): "FIXED", ("PASS", "FAIL"): "REGRESSION",
             ("FAIL", "FAIL"): "STILL AFFECTED", ("PASS", "PASS"): "UNCHANGED"}.get(
                 (previous, status), "UNVERIFIED" if status == "UNVERIFIED" else "FIRST MEASUREMENT")
    print(f"| {row['tag']} | {row['commit'][:12]} | {status} | {label} |")
    if status in ("PASS", "FAIL"):
        previous = status
print("\nThese observations cover the helper only. Review the probe logs before publication.")
