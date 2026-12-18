#!/usr/bin/env python3
"""Run the short Go suite for only the packages a diff can affect.

    python3 scripts/go-affected-test.py [base] [head]

The diff is `git diff --name-only --no-renames base head`, so a deleted or renamed .go file
still names its old package. Without arguments, base is `merge-base HEAD origin/main` (else
`main`), or HEAD~1 when that is HEAD itself or neither branch exists; head is HEAD.

* No .go file, no file under a directory holding Go source (embedded files, testdata) and no
  global Go build input changed: print a skip notice and exit 0 without running `go`.
* A global input changed (go.mod, go.sum, vendor/, and the scripts this one runs through): test
  every package.
* Otherwise: test each directly changed package plus every in-module package whose build or
  tests reach one (Deps, TestImports, XTestImports and their Deps), through tmp-leak-gate.py.

Run from inside the checkout to test; the helper scripts are imported from this file's directory.
"""
import importlib.util
import os
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

from go_packages import SHORT_TEST_TIMEOUT, package_patterns  # noqa: E402

GLOBAL_FILES = {"go.mod", "go.sum", "scripts/go_packages.py", "scripts/tmp-leak-gate.py"}
GLOBAL_PREFIXES = ("vendor/",)
# Packages per `go test` process, the same size `just test-fast` uses (go_packages.py run
# --batch-size 40).
TEST_BATCH_SIZE = 40


def _completion_check():
    spec = importlib.util.spec_from_file_location("completion_check", HERE / "completion-check.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def git(root, *args, check=True):
    r = subprocess.run(["git", "-C", str(root), *args], capture_output=True, text=True)
    if check and r.returncode:
        raise RuntimeError(f"git {' '.join(args)}: {r.stderr.strip()}")
    return r


def toplevel():
    r = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True)
    if r.returncode:
        raise RuntimeError("not inside a Git checkout")
    return Path(r.stdout.strip())


def default_base(root, head):
    """merge-base with origin/main, else main; HEAD~1 when neither gives an older commit."""
    head_sha = git(root, "rev-parse", head).stdout.strip()
    for ref in ("origin/main", "main"):
        r = git(root, "merge-base", head, ref, check=False)
        base = r.stdout.strip()
        if r.returncode == 0 and base and base != head_sha:
            return base
    return f"{head}~1"


def changed_paths(root, base, head):
    out = git(root, "diff", "--name-only", "--no-renames", "-z", base, head).stdout
    return [p for p in out.split("\0") if p]


def is_global(path):
    return path in GLOBAL_FILES or path.startswith(GLOBAL_PREFIXES)


def select(root, paths, cc):
    """('skip', None) | ('all', None) | ('some', [package patterns])."""
    if any(is_global(p) for p in paths):
        return "all", None
    relevant = [p for p in paths if p.endswith(".go") or cc._under_go_dir(root, p)]
    if not relevant:
        return "skip", None
    graph = cc.go_graph(root, os.environ.get("GOOS") or _goos())
    if graph is None:
        return "all", None
    dirs = {p["rel"]: ip for ip, p in graph.items()}
    changed = set()
    for p in relevant:
        d = cc.owner(p, set(dirs))
        if d is not None:
            changed.add(dirs[d])
    if not changed:
        return "skip", None
    hit = cc.affected(graph, changed)
    return "some", sorted("." if graph[ip]["rel"] == "." else "./" + Path(graph[ip]["rel"]).as_posix()
                          for ip in hit)


def _goos():
    r = subprocess.run(["go", "env", "GOOS"], capture_output=True, text=True)
    return r.stdout.strip() or sys.platform


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if len(argv) > 2:
        print("usage: go-affected-test.py [base] [head]", file=sys.stderr)
        return 2
    try:
        root = toplevel()
        head = argv[1] if len(argv) > 1 else "HEAD"
        base = argv[0] if argv else default_base(root, head)
        paths = changed_paths(root, base, head)
        cc = _completion_check()
        mode, pkgs = select(root, paths, cc)
        if mode == "skip":
            print(f"go-affected: no Go source or Go build input changed between {base} and {head}; skipping")
            return 0
        if mode == "all":
            pkgs = package_patterns(root)
        if not pkgs:
            print("go-affected: no Go packages selected; skipping")
            return 0
    except (OSError, RuntimeError) as exc:
        print(f"go-affected: {exc}", file=sys.stderr)
        return 1
    print(f"go-affected: testing {len(pkgs)} package(s) ({mode})")
    # Batched as `just test-fast` batches (--batch-size 40): Go deletes each batch's test-binary tree
    # when the batch ends, so one run over every affected package does not fill TMPDIR (the shared
    # /tmp) with them all at once. Every batch runs; the first failing exit code is returned.
    rc = 0
    for i in range(0, len(pkgs), TEST_BATCH_SIZE):
        batch = pkgs[i:i + TEST_BATCH_SIZE]
        code = subprocess.call(["python3", str(HERE / "tmp-leak-gate.py"), "go", "test", "-short",
                                "-trimpath", f"-timeout={SHORT_TEST_TIMEOUT}", *batch], cwd=root)
        if code and not rc:
            rc = code
    return rc


if __name__ == "__main__":
    sys.exit(main())
