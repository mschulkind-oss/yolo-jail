#!/usr/bin/env python3
"""Fail on any workflow `uses:` that is not pinned to a 40-character commit SHA.

A tag or branch is mutable: whoever controls the action's repository can move it, and every
workflow that names it runs the new code with this repository's token. A commit SHA cannot move.
Each pin carries a `# vX.Y.Z` (or `# <branch>`, for an action with no release) comment so a
human can tell which release it is; a pin with no comment is refused too.

Local actions (`uses: ./path`) are exempt. Usage: check-action-pins.py [workflows-dir ...]
(default: .github/workflows). Exit 0 clean, 1 on a finding; each finding names file:line.
"""
import re
import sys
from pathlib import Path

USES = re.compile(r"^\s*(?:-\s+)?uses:\s*(?P<ref>[^\s#]+)\s*(?:#\s*(?P<comment>.*?))?\s*$")
SHA = re.compile(r"^[^@]+@[0-9a-f]{40}$")


def check_text(name, text):
    """Return a list of 'file:line: message' findings for one workflow's text."""
    out = []
    for n, line in enumerate(text.splitlines(), 1):
        if line.lstrip().startswith("#"):
            continue
        m = USES.match(line)
        if not m:
            continue
        ref = m.group("ref").strip("'\"")
        if ref.startswith("./"):
            continue
        if not SHA.match(ref):
            out.append(
                f"{name}:{n}: `uses: {ref}` is not pinned to a 40-character commit SHA; "
                f"resolve the tag with `git ls-remote https://github.com/<owner>/<repo> <tag>` "
                f"and write `uses: <owner>/<repo>@<sha> # <tag>`"
            )
        elif not m.group("comment"):
            out.append(f"{name}:{n}: `uses: {ref}` has no `# vX.Y.Z` (or `# <branch>`) comment naming what the SHA is")
    return out


def main(argv):
    dirs = [Path(a) for a in argv] or [Path(".github/workflows")]
    findings = []
    files = 0
    for d in dirs:
        for f in sorted(d.glob("*.yml")) + sorted(d.glob("*.yaml")):
            files += 1
            findings += check_text(str(f), f.read_text())
    if files == 0:
        print("check-action-pins: no workflow files found in " + ", ".join(map(str, dirs)), file=sys.stderr)
        return 1
    for f in findings:
        print(f)
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
