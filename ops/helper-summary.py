"""Draft a helper observation for manual review."""
import json
import sys
from pathlib import Path

agent = sys.argv[1]
ref = Path("previous", f"{agent}.json")
old = json.loads(ref.read_text()) if ref.exists() else {}
new = json.loads(Path(f"{agent}.json").read_text())
transition = (old.get("verdict"), new["verdict"])
label = {("FAIL", "PASS"): "FIXED", ("PASS", "FAIL"): "REGRESSION",
         ("FAIL", "FAIL"): "STILL AFFECTED", ("PASS", "PASS"): "UNCHANGED"}.get(transition, new["verdict"])
print(f"### {agent} helper · {label}")
print(f"{old.get('tag', 'No previous release')} → {new['tag']} · {new['commit']}")
print(f"\nObserved helper outcome: {new['verdict']}. Review before publication. No live agent trial.")
