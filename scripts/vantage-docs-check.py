#!/usr/bin/env python3
"""Run scripts/vantage-check.sh on changed Markdown paths for the fast gate, or on the
repository's documentation targets when invoked without a git diff range.
"""
import subprocess
import sys
from pathlib import Path

WRAPPER = Path(__file__).resolve().parent / "vantage-check.sh"
DEFAULT_TARGETS = ("docs", "userguide", "README.md", "CHANGELOG.md")
EXCLUDE_PATHSPECS = (
    ":!vendor/",
    ":!.claude/",
    ":!.yolo/",
    ":!swarf/",
    ":!scratch/",
    ":!node_modules/",
    ":!dist-go/",
    ":!result/",
)


def run_wrapper(paths: list[str]) -> int:
    if not paths:
        return 0
    return subprocess.run(["sh", str(WRAPPER), *paths]).returncode


def run_all_targets() -> int:
    targets = [t for t in DEFAULT_TARGETS if Path(t).exists()]
    return run_wrapper(targets)


def git_diff_names(base: str, head: str, *pathspecs: str) -> list[str]:
    res = subprocess.run(
        [
            "git",
            "-c",
            "core.quotePath=false",
            "diff",
            "--name-only",
            "--diff-filter=ACMR",
            "-z",
            base,
            head,
            "--",
            *pathspecs,
        ],
        capture_output=True,
        text=True,
        check=True,
    )
    return [p for p in res.stdout.split("\0") if p]


def main(argv: list[str]) -> int:
    base = argv[1] if len(argv) > 1 else ""
    head = argv[2] if len(argv) > 2 else ""

    if base and head:
        if git_diff_names(base, head, ".vantage.toml"):
            return run_all_targets()
        files = git_diff_names(base, head, "*.md", *EXCLUDE_PATHSPECS)
        return run_wrapper(files)

    return run_all_targets()


if __name__ == "__main__":
    sys.exit(main(sys.argv))
