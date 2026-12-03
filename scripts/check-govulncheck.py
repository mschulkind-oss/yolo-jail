#!/usr/bin/env python3
"""Judge `govulncheck -mode=source -format=json ./...` output against expiring waivers.

Reads govulncheck's JSON stream on stdin (or a file given as the first argument). A finding is
REACHABLE when its trace's first frame names a function: govulncheck found a call path from this
module's code to the vulnerable symbol. Findings at package or module level (imported but never
called) are not reachable and do not fail.

A reachable finding fails unless `.govulncheck-waivers.toml` carries an unexpired waiver for its
OSV id or one of its aliases (a CVE or GHSA id). Each waiver is an `[[waiver]]` table with
`id`, `reason` and `expires` (ISO date, the last day it holds). A malformed waiver, a bad date or
an expired waiver FAILS CLOSED: the check never ignores a waiver it cannot read.

Usage: check-govulncheck.py [--waivers FILE] [--today YYYY-MM-DD] [govulncheck.json]
Exit 0 clean, 1 on any reachable unwaived finding or bad waiver file.
"""
import argparse
import datetime
import json
import sys
import tomllib
from pathlib import Path

DEFAULT_WAIVERS = ".govulncheck-waivers.toml"
HOW = (
    "to waive it, add to .govulncheck-waivers.toml:\n"
    "    [[waiver]]\n"
    '    id = "{id}"\n'
    '    reason = "why this is acceptable"\n'
    '    expires = "YYYY-MM-DD"   # the last day the waiver holds; then it fails again'
)


def parse_stream(text):
    """Return the JSON values concatenated in govulncheck's output."""
    dec = json.JSONDecoder()
    out, i = [], 0
    while True:
        while i < len(text) and text[i].isspace():
            i += 1
        if i >= len(text):
            return out
        obj, i = dec.raw_decode(text, i)
        out.append(obj)


def load_waivers(path, today):
    """Return (active {id: reason}, problems [str]). A missing file is no waivers."""
    p = Path(path)
    if not p.exists():
        return {}, []
    try:
        data = tomllib.loads(p.read_text())
    except tomllib.TOMLDecodeError as e:
        return {}, [f"{path}: not valid TOML: {e}"]
    rows = data.get("waiver", [])
    if not isinstance(rows, list):
        return {}, [f"{path}: `waiver` must be an array of tables ([[waiver]])"]
    active, problems = {}, []
    for n, w in enumerate(rows, 1):
        if not isinstance(w, dict):
            problems.append(f"{path}: waiver #{n} is not a table")
            continue
        missing = [k for k in ("id", "reason", "expires") if not isinstance(w.get(k), (str, datetime.date)) or w.get(k) == ""]
        if missing:
            problems.append(f"{path}: waiver #{n} ({w.get('id', '?')}) is missing {', '.join(missing)}; each waiver needs id, reason and expires")
            continue
        exp = w["expires"]
        if isinstance(exp, str):
            try:
                exp = datetime.date.fromisoformat(exp)
            except ValueError:
                problems.append(f"{path}: waiver {w['id']} has expires = {exp!r}, which is not an ISO date (YYYY-MM-DD)")
                continue
        if exp < today:
            problems.append(f"{path}: waiver {w['id']} expired on {exp.isoformat()}; fix the vulnerability or renew the waiver with a new `expires`")
            continue
        active[w["id"]] = w["reason"]
    return active, problems


def judge(stream_text, waivers_path, today):
    """Return (exit code, report lines)."""
    active, problems = load_waivers(waivers_path, today)
    aliases, reached = {}, {}
    for obj in parse_stream(stream_text):
        if "osv" in obj:
            aliases[obj["osv"]["id"]] = obj["osv"].get("aliases", [])
        f = obj.get("finding")
        if not f:
            continue
        trace = f.get("trace") or []
        if trace and trace[0].get("function"):
            reached.setdefault(f["osv"], f)
    report = list(problems)
    for osv, f in sorted(reached.items()):
        ids = [osv, *aliases.get(osv, [])]
        if any(i in active for i in ids):
            continue
        first = f["trace"][0]
        where = f"{first.get('package', first.get('module', '?'))}.{first['function']}"
        fix = f.get("fixed_version")
        report.append(
            f"reachable vulnerability {osv} ({', '.join(ids[1:]) or 'no aliases'}) in {where}"
            + (f"; fixed in {fix}" if fix else "; no fix released")
            + f"\n  https://pkg.go.dev/vuln/{osv}\n  " + HOW.format(id=osv).replace("\n", "\n  ")
        )
    return (1 if report else 0), report


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--waivers", default=DEFAULT_WAIVERS)
    ap.add_argument("--today", default=None)
    ap.add_argument("input", nargs="?")
    a = ap.parse_args(argv)
    today = datetime.date.fromisoformat(a.today) if a.today else datetime.date.today()
    text = Path(a.input).read_text() if a.input else sys.stdin.read()
    if not text.strip():
        print("check-govulncheck: no govulncheck output to judge (did govulncheck run?)", file=sys.stderr)
        return 1
    try:
        code, report = judge(text, a.waivers, today)
    except (json.JSONDecodeError, KeyError) as e:
        print(f"check-govulncheck: cannot read govulncheck JSON: {e!r}", file=sys.stderr)
        return 1
    for line in report:
        print(line)
    if code == 0:
        print("govulncheck: no reachable unwaived vulnerabilities")
    return code


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
