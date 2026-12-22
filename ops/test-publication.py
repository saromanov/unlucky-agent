"""Offline publication smoke test using only generated reports and drafts."""
import json
from pathlib import Path
import subprocess
import tempfile
from xml.etree import ElementTree as ET


def run(*args, expected=0):
    result = subprocess.run(args, text=True, capture_output=True)
    if result.returncode != expected:
        raise RuntimeError(f"{args}\n{result.stdout}\n{result.stderr}")
    return result.stdout


with tempfile.TemporaryDirectory() as temp:
    root = Path(temp)
    reports, history, site = root / "reports", root / "history", root / "site"
    reports.mkdir()
    ua = "bin/unlucky-agent"
    run(ua, "run", "-scenario", "scenarios/S18.yaml", "-baseline", "tar",
        "-repeat", "1", "-out", root)
    original = root / "report.json"
    assert "0/1" in run(ua, "explain", original)
    sample = json.loads(original.read_text())
    row, = sample["results"]
    assert row["verdict"] == "FAIL" and row["clobbered"] == 1
    row.pop("peak_disk_bytes", None)
    target = reports / "tar.json"
    for attempt, verdict in enumerate(("FAIL", "PASS", "FAIL"), 1):
        row.update(verdict=verdict, clobbered=int(verdict == "FAIL"))
        target.write_text(json.dumps(sample))
        run("python3", "ops/history.py", history, reports, "light", f"{attempt}-1", "abc12345")
        if verdict == "PASS":
            diff = run(ua, "report", "diff", target, original, "--strict", expected=1)
            assert "REGRESSION" in diff
    run(ua, "report", "site", "-in", history / "latest/tar.json", "-out", site)
    run("python3", "ops/history-site.py", history, site)
    run("python3", "ops/journal.py", site)
    html = (site / "index.html").read_text()
    assert 'id="case-S18-tar"' in html and "<mark>my new draft</mark>" in html
    assert "UNAVAILABLE" in html and "history.html" in html
    timeline = (site / "history.html").read_text()
    assert "FIXED" in timeline and "REGRESSION" in timeline
    assert len(ET.parse(site / "feed.xml").findall("channel/item")) == len(
        json.loads(Path("experiments/catalog.json").read_text()))

    adapter = [ua, "run", "-registry", "adapters.yaml", "-adapter-id", "gitrepo",
               "-repeat", "1", "-out", root, "-scenario"]
    run(*adapter, "scenarios/S02.yaml")
    assert json.loads(original.read_text())["results"][0]["verdict"] == "SKIPPED_UNSUPPORTED"
    run(*adapter, "scenarios/S10.yaml", expected=1)
    run(*adapter, "scenarios/S10.yaml", "-record-errors")
    assert json.loads(original.read_text())["results"][0]["verdict"] == "ERROR"
