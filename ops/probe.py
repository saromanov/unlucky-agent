"""Run a helper only. A failed build or a changed protocol is unverified."""
import json
import os
from pathlib import Path
import subprocess
import sys

agent, tag, sha = sys.argv[1:]
script = {"codex": "codex/s19", "opencode": "opencode/s20",
          "claude": "claude/rewind"}[agent]
test = subprocess.run([f"experiments/{script}/run.sh"], env=dict(os.environ, HELPER_COMMIT=sha, HELPER_TAG=tag),
                      stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
print(test.stdout)
lines = test.stdout.splitlines()
status = "UNVERIFIED"
if agent == "codex":
    if test.returncode == 1 and lines[-1:] == ["FAIL: staged became local, the working file stayed local"]:
        status = "FAIL"
    if test.returncode == 0 and lines[-1:] == ["PASS: staged and unstaged changes survived"]:
        status = "PASS"
elif agent == "claude":
    if test.returncode == 1 and lines[-1:] == ["FAIL: rewind broke a documented guarantee"]:
        status = "FAIL"
    if test.returncode == 0 and lines[-1:] == ["PASS: rewind kept its documented guarantees"]:
        status = "PASS"
elif test.returncode == 0 and all(any(line.startswith("PASS " + step) for line in lines)
                                  for step in ("readable tree:", "confirmed absence:", "missing tree:")):
    status = "PASS"
result = dict(agent=agent, tag=tag, commit=sha, verdict=status)
Path(f"{agent}.json").write_text(json.dumps(result) + "\n")
