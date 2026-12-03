#!/usr/bin/env python3
"""Fail a commit range that touches a TCB path without a `TCB-Audit:` trailer.

The TCB paths come ONLY from .github/CODEOWNERS (a pattern ending in "/" is a directory prefix,
any other pattern is one file). Each non-merge commit in BASE..HEAD that touches one needs a
`TCB-Audit:` trailer naming the invariant or breakout check run; a pull request body carrying the
trailer satisfies the whole range. Runs in CI only (no local hook, by ruling).

    check-tcb-audit.py --base SHA --head SHA [--pr-body-file FILE]

An all-zero BASE (a push that created a branch) checks HEAD against main instead.
"""
import argparse
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CODEOWNERS = ROOT / ".github" / "CODEOWNERS"
TRAILER = re.compile(r"^TCB-Audit:[ \t]*\S", re.MULTILINE)
ZERO = re.compile(r"^0+$")


def tcb_patterns(text):
    pats = []
    for line in text.splitlines():
        line = line.split("#", 1)[0].strip()
        if line:
            pats.append(line.split()[0].lstrip("/"))
    return pats


def is_tcb(path, patterns):
    return any(path.startswith(p) if p.endswith("/") else path == p for p in patterns)


def has_trailer(text):
    return bool(TRAILER.search(text or ""))


def git(*args, cwd=ROOT):
    return subprocess.run(["git", *args], cwd=cwd, check=True, capture_output=True, text=True).stdout


def resolve_base(base, head, cwd=ROOT):
    if not ZERO.match(base):
        return base
    for ref in ("origin/main", "main"):
        try:
            return git("merge-base", ref, head, cwd=cwd).strip()
        except subprocess.CalledProcessError:
            continue
    raise SystemExit("check-tcb-audit: base is all zeros and neither origin/main nor main exists; "
                     "fetch main (actions/checkout with fetch-depth: 0) and re-run.")


def offenders(base, head, patterns, cwd=ROOT):
    """Return [(sha, subject, [tcb paths])] for commits missing the trailer."""
    bad = []
    for sha in git("rev-list", "--no-merges", f"{base}..{head}", cwd=cwd).split():
        files = git("diff-tree", "--root", "-r", "--no-commit-id", "--name-only", sha, cwd=cwd).splitlines()
        hit = [f for f in files if is_tcb(f, patterns)]
        if hit and not has_trailer(git("log", "-1", "--format=%B", sha, cwd=cwd)):
            bad.append((sha, git("log", "-1", "--format=%s", sha, cwd=cwd).strip(), hit))
    return bad


def main(argv=None, cwd=ROOT):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--base", required=True)
    ap.add_argument("--head", required=True)
    ap.add_argument("--pr-body-file")
    ap.add_argument("--codeowners", default=str(CODEOWNERS))
    a = ap.parse_args(argv)
    patterns = tcb_patterns(Path(a.codeowners).read_text())
    if a.pr_body_file and has_trailer(Path(a.pr_body_file).read_text()):
        print("check-tcb-audit: the pull request body carries a TCB-Audit trailer; range accepted.")
        return 0
    bad = offenders(resolve_base(a.base, a.head, cwd), a.head, patterns, cwd)
    if not bad:
        print("check-tcb-audit: ok")
        return 0
    for sha, subject, hit in bad:
        print(f"{sha[:12]} {subject}: touches TCB path(s) {', '.join(hit)} without a TCB-Audit trailer")
    print("Add a line `TCB-Audit: <the invariant or breakout check you ran>` to each commit message "
          "above, or to the pull request body to cover the whole range.")
    return 1


if __name__ == "__main__":
    sys.exit(main())
