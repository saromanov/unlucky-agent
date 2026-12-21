"""Render historical measurements without embedding raw manifests."""
import json
import sys
from html import escape
from pathlib import Path

root, site = map(Path, sys.argv[1:])
runs = [json.loads(p.read_text()) for p in (root / "runs").glob("*.json")]
runs.sort(key=lambda r: tuple(map(int, r["run"].split("-"))), reverse=True)
parts = ['''<!doctype html><html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Recovery history · Unlucky Agent</title>
<style>body{font:16px/1.6 system-ui;color:#172d32;max-width:980px;margin:4vw auto;padding:1rem}
a{color:#006755}nav{display:flex;gap:1em;flex-wrap:wrap}summary{cursor:pointer}
table{width:100%;text-align:left}td,th{border-bottom:1px solid #ddd;padding:.4em}
section{overflow:auto}mark{background:#ffdfca}details{margin:.8em 0}</style>
<nav><a href="index.html#results">Results</a><a href="#regression">Regressions</a>
<a href="#fixed">Fixed</a><a href="#history">History</a><a href="writeup.html">Method</a></nav>
<h1>Recovery history</h1><p>Scripted checks. Light and weekly runs are compared separately.</p>''']
for status in ("REGRESSION", "FIXED"):
    parts.append(f'<h2 id="{status.lower()}">{status.title()}</h2>')
    links = []
    for r in runs:
        for e in r["events"]:
            for d in e.get("changes", []):
                if d["Status"] == status:
                    links.append(f'<li><a href="#run-{escape(r["run"])}">{escape(e["date"][:10])} · {escape(e["tool"])} · {escape(d["ID"])}</a> {escape(d["Metrics"])}</li>')
    parts.append("<ul>" + "".join(links) + "</ul>" if links else "<p>No recorded changes.</p>")
parts.append('<h2 id="history">History</h2>')
for r in runs:
    date = next(e["date"][:10] for e in r["events"] if "date" in e)
    parts.append(f'<section id="run-{escape(r["run"])}"><h3>{escape(date)} · {escape(r["lane"])} · <a href="https://github.com/saromanov/unlucky-agent/commit/{escape(r["sha"])}">{escape(r["sha"][:8])}</a></h3>')
    for e in r["events"]:
        tool = escape(e["tool"])
        if "error" in e:
            parts.append(f'<p>{tool} <mark>{escape(e["error"])}</mark></p>')
            continue
        changes = {d["ID"]: d for d in e["changes"]}
        parts.append(f'<details><summary>{tool} · {len(e["rows"])} cases</summary><table><tr><th>Case</th><th>Verdict</th><th>Recall</th><th>Lost paths</th><th>Change</th></tr>')
        for row in e["rows"]:
            key = row["scenario_id"]
            change = changes.get(key, {}).get("Status", "First observation")
            measured = row["verdict"] in ("PASS", "FAIL")
            cells = [key, row["verdict"], row["recall"] if measured else "—", row["clobbered"] if measured else "—", change]
            parts.append("<tr>" + "".join(f"<td>{escape(str(x))}</td>" for x in cells) + "</tr>")
        parts.append("</table></details>")
    parts.append("</section>")
(site / "history.html").write_text("".join(parts) + "</html>")
index = site / "index.html"
missing = [escape(e["tool"]) for e in runs[0]["events"] if "error" in e]
notice = f'<p>UNAVAILABLE · benchmark failed for {", ".join(missing)}</p>' if missing else ""
index.write_text(index.read_text().replace("</nav>", '<a href="history.html">History</a></nav>' + notice, 1))
