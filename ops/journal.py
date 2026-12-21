"""Generate reviewed experiment indexes and local Wiki drafts."""
import datetime as dt
import json
import statistics
import sys
from email.utils import format_datetime
from html import escape
from pathlib import Path
from xml.etree import ElementTree as ET

base = "https://github.com/saromanov/unlucky-agent"
out = Path(sys.argv[1])
wiki = out / "wiki"
wiki.mkdir(parents=True, exist_ok=True)
records = json.loads(Path("experiments/catalog.json").read_text())
weekly = Path("docs/WEEKLY.md")
text = weekly.read_text()
prefix, body = text.split("| --- | --- | --- |\n", 1)
tail = body[body.index("\n## Next questions"):]
table = [prefix + "| --- | --- | --- |\n"]
cards = []
home = ["# Weekly agent tests\n"]
seen = set()
for case in records:
    key, src = case["id"], case["source"]
    date = dt.date.fromisoformat(case["date"])
    if key in seen or not Path(f"scenarios/{key}.yaml").is_file() or not Path(f"experiments/{src}/README.md").is_file():
        raise SystemExit(f"Duplicate or missing evidence for {key}")
    seen.add(key)
    title, label, finding = case["title"], case["label"], case["finding"]
    url = f"{base}/tree/main/experiments/{src}"
    table.append(f"| {case['week']:02} · {date:%d %b %Y} | {title} | [{label}](../experiments/{src}/) · [{key}](../scenarios/{key}.yaml) |\n")
    cards.append(f'<article><small>{key} · {date} · {escape(label)}</small><h2>{escape(title)}</h2><p>{escape(finding)}</p><a href="{url}">Inspect evidence ↗</a></article>')
    home.append(f"- {date} · [{title}]({key})")
    (wiki / f"{key}.md").write_text(f"# {title}\n\n{date} · {label}\n\n{finding}\n\n[Protocol and evidence]({url}) · [Scripted case]({base}/blob/main/scenarios/{key}.yaml)\n")
generated = "".join(table) + tail
if "--update" in sys.argv:
    weekly.write_text(generated)
elif generated != text:
    raise SystemExit("Stale weekly index. Run make publish-preview")
(wiki / "Home.md").write_text("\n".join(home) + "\n")
(out / "experiments.html").write_text("""<!doctype html><html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>Weekly agent tests</title>
<style>body{font:17px/1.5 system-ui;color:#172d32;max-width:740px;margin:5vw auto;padding:1rem}
article{border-top:1px solid #ccd7d3;padding:2rem 0}a,small{color:#006755}h2{line-height:1.2}</style>
<a href="https://saromanov.github.io/unlucky-agent/">Recovery results</a> · <a href="feed.xml">RSS</a>
<h1>Weekly agent tests</h1>""" + "".join(reversed(cards)) + "</html>")
index = out / "index.html"
if index.exists():
    page = index.read_text()
    if 'href="experiments.html"' not in page:
        index.write_text(page.replace("</nav>", '<a href="experiments.html">Experiments</a></nav>', 1))

feed = ET.Element("rss", version="2.0")
channel = ET.SubElement(feed, "channel")
ET.SubElement(channel, "title").text = "Unlucky Agent · Weekly tests"
ET.SubElement(channel, "link").text = "https://saromanov.github.io/unlucky-agent/experiments.html"
ET.SubElement(channel, "description").text = "Reviewed agent trials and helper checks"
for case in reversed(records):
    item = ET.SubElement(channel, "item")
    url = f"{base}/tree/main/experiments/{case['source']}"
    ET.SubElement(item, "title").text = case["title"]
    ET.SubElement(item, "link").text = url
    ET.SubElement(item, "guid").text = url
    ET.SubElement(item, "description").text = case["label"] + " · " + case["finding"]
    day = dt.datetime.fromisoformat(case["date"]).replace(tzinfo=dt.timezone.utc)
    ET.SubElement(item, "pubDate").text = format_datetime(day, usegmt=True)
ET.ElementTree(feed).write(out / "feed.xml", encoding="utf-8", xml_declaration=True)

trials = json.loads(Path("experiments/s21/results.json").read_text())
template = Path("internal/report/site.go").read_text()
if len(trials) != 10:
    raise SystemExit("Expected five pairs for S21")
for agent in ("codex", "opencode"):
    sample = [r for r in trials if r["agent"] == agent]
    if sorted(r["pair"] for r in sample) != list(range(1, 6)):
        raise SystemExit(f"Incomplete pairs for {agent}")
    if not all(all(r[k] is True for k in ("synchronized", "retries", "timeout", "exact", "head", "index")) for r in sample):
        raise SystemExit(f"Review S21 findings for {agent}")
    median = statistics.median(r["seconds"] for r in sample)
    if f"{'Codex' if agent == 'codex' else 'OpenCode'} <b>5/5 · {median:.2f} s median" not in template:
        raise SystemExit(f"Stale S21 figures for {agent}")
