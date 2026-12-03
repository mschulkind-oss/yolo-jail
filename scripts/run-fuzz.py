#!/usr/bin/env python3
"""Run every Go fuzz target for a bounded time, one target per `go test` invocation.

    python3 scripts/run-fuzz.py [--fuzztime 10s] [--pkg ./internal/x ...]

Packages come from scripts/go_packages.py (the Git-aware selection every gate shares), and
targets from `go test -short -list '^Fuzz' <pkg>`, so a new Fuzz* function joins with no list to
edit. Go refuses -fuzz when the pattern matches more than one function in a package, so each
target gets its own `-fuzz='^Name$'` run, under scripts/tmp-leak-gate.py like the short suite.
A failing target does not stop the others; the exit status is nonzero and names every one that
failed. `just fuzz` and .github/workflows/fuzz-nightly.yml both run this. -timeout is only a
hang guard.
"""
import argparse
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(HERE))
import go_packages  # noqa: E402

LEAK_GATE = str(HERE / "tmp-leak-gate.py")


def list_targets(pkg):
    """Return (targets, ok) for one package."""
    result = subprocess.run(["go", "test", "-short", "-list", "^Fuzz", pkg], cwd=ROOT,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    if result.returncode:
        sys.stderr.write(result.stdout + result.stderr)
        return [], False
    return [ln.strip() for ln in result.stdout.splitlines() if ln.startswith("Fuzz")], True


def fuzz_command(pkg, target, fuzztime):
    return [sys.executable, LEAK_GATE, "go", "test", "-short", "-timeout=30m", "-run=^$",
            f"-fuzz=^{target}$", f"-fuzztime={fuzztime}", pkg]


def run(fuzztime, requested=None, packages=None):
    """Fuzz every target; return the list of failures, each named `<pkg> <target>`."""
    selected = go_packages.package_patterns() if packages is None else packages
    if requested:
        unknown = sorted(set(requested) - set(selected))
        if unknown:
            raise ValueError("requested package is not selected by Git-visible Go files: "
                             + ", ".join(unknown))
        selected = requested
    failed = []
    for pkg in selected:
        targets, ok = list_targets(pkg)
        if not ok:
            failed.append(f"{pkg} (listing targets)")
            continue
        for target in targets:
            print(f"== fuzz {pkg} {target} ({fuzztime})", flush=True)
            if subprocess.call(fuzz_command(pkg, target, fuzztime), cwd=ROOT):
                failed.append(f"{pkg} {target}")
    return failed


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--fuzztime", default="10s")
    parser.add_argument("--pkg", action="append", default=[],
                        help="restrict to this package (./internal/x); repeatable")
    args = parser.parse_args(argv)
    try:
        failed = run(args.fuzztime, args.pkg)
    except (OSError, RuntimeError, ValueError) as exc:
        print(f"run-fuzz: {exc}", file=sys.stderr)
        return 1
    if failed:
        print("run-fuzz: FAILED targets:", file=sys.stderr)
        for name in failed:
            print(f"  {name}", file=sys.stderr)
        print("Reproduce one with `go test -short -run='^FuzzName/<hash>$' <pkg>` against the "
              "crash file under <pkg>/testdata/fuzz/.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
