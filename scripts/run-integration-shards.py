#!/usr/bin/env python3
"""Run `./integration` across concurrent `go test` shard processes (opt-in TS-D3).

Lists tests via `go test -list '.*' ./integration`, partitions them with
`scripts/nightly-shard.py` against the OS duration table (or `--durations`),
and runs one `go test -count=1 -timeout 0 -run '^(...)$' ./integration`
process per shard with isolated per-shard logs.
"""

import argparse
import importlib.util
import os
import platform
import re
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO_ROOT = HERE.parent

_shard_spec = importlib.util.spec_from_file_location("nightly_shard", HERE / "nightly-shard.py")
nightly_shard = importlib.util.module_from_spec(_shard_spec)
_shard_spec.loader.exec_module(nightly_shard)

FAIL_TOP_RE = re.compile(r"^--- FAIL:\s+(Test\S+)")
FAIL_ANY_RE = re.compile(r"^\s*--- FAIL:\s+(\S+)")


def default_durations_path(system: str | None = None) -> Path:
    sys_name = (system if system is not None else platform.system()).lower()
    if sys_name == "darwin":
        return REPO_ROOT / ".github" / "nightly-macos-durations.txt"
    if sys_name == "linux":
        return REPO_ROOT / ".github" / "linux-integration-durations.txt"
    raise SystemExit(
        f"unsupported OS {system or platform.system()!r} for default durations table; "
        "pass --durations <file>"
    )


def list_integration_tests() -> list[str]:
    res = subprocess.run(
        ["go", "test", "-list", ".*", "./integration"],
        capture_output=True,
        text=True,
        check=False,
    )
    if res.returncode != 0:
        msg = res.stderr.strip() or res.stdout.strip() or f"exit {res.returncode}"
        raise SystemExit(f"failed to list integration tests: {msg}")
    return [line.strip() for line in res.stdout.splitlines() if line.strip().startswith("Test")]


def extract_failing_tests(log_text: str) -> list[str]:
    found: list[str] = []
    seen: set[str] = set()
    for line in log_text.splitlines():
        m = FAIL_TOP_RE.match(line)
        if m and m.group(1) not in seen:
            seen.add(m.group(1))
            found.append(m.group(1))
    if found:
        return found
    for line in log_text.splitlines():
        m = FAIL_ANY_RE.match(line)
        if m and m.group(1) not in seen:
            seen.add(m.group(1))
            found.append(m.group(1))
    return found


def verify_exhaustive_disjoint(listed_tests: list[str], shards: list[list[str]]) -> None:
    expected = set(listed_tests)
    flat = [t for s in shards for t in s]
    seen: set[str] = set()
    dups: list[str] = []
    for t in flat:
        if t in seen:
            dups.append(t)
        seen.add(t)
    missing = sorted(expected - seen)
    extra = sorted(seen - expected)
    if dups or missing or extra:
        parts = []
        if dups:
            parts.append(f"duplicates={sorted(set(dups))}")
        if missing:
            parts.append(f"missing={missing}")
        if extra:
            parts.append(f"extra={extra}")
        raise SystemExit("shard verification failed: " + ", ".join(parts))


def parse_args(argv: list[str]) -> tuple[argparse.Namespace, list[str]]:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument(
        "--shards",
        type=int,
        default=4,
        help="Number of concurrent integration test shards (default: 4)",
    )
    ap.add_argument(
        "--durations",
        default=None,
        help="Path to duration table (defaults to OS-specific .github/*durations.txt)",
    )
    args, extra = ap.parse_known_args(argv)
    if extra and extra[0] == "--":
        extra = extra[1:]
    if args.shards < 1:
        raise SystemExit(f"error: --shards must be >= 1, got {args.shards}")
    return args, extra


def run_shards(
    shards: list[list[str]],
    extra_go_args: list[str],
    env: dict[str, str],
) -> list[dict]:
    total = len(shards)
    results: list[dict | None] = [None] * total

    with tempfile.TemporaryDirectory(prefix="yolo-integration-shards-") as tmpdir:
        threads: list[threading.Thread] = []
        procs: list[tuple[int, subprocess.Popen, Path, object, float]] = []

        for idx, shard_tests in enumerate(shards):
            shard_num = idx + 1
            log_path = Path(tmpdir) / f"shard-{shard_num}.log"
            pattern = f"^({'|'.join(shard_tests)})$"
            cmd = [
                "go",
                "test",
                "-count=1",
                "-timeout",
                "0",
                "-run",
                pattern,
                *extra_go_args,
                "./integration",
            ]
            log_file = open(log_path, "w", encoding="utf-8")
            started = time.monotonic()
            proc = subprocess.Popen(
                cmd,
                stdout=log_file,
                stderr=subprocess.STDOUT,
                text=True,
                env=env,
            )
            procs.append((idx, proc, log_path, log_file, started))

        def _wait_one(idx: int, proc: subprocess.Popen, log_path: Path, log_file, started: float) -> None:
            rc = proc.wait()
            elapsed = time.monotonic() - started
            log_file.close()
            log_text = log_path.read_text(encoding="utf-8", errors="replace")
            failing = extract_failing_tests(log_text) if rc != 0 else []
            results[idx] = {
                "shard": idx + 1,
                "total": total,
                "tests": shards[idx],
                "returncode": rc,
                "duration": elapsed,
                "failing": failing,
                "log": log_text,
            }

        for item in procs:
            t = threading.Thread(target=_wait_one, args=item, daemon=False)
            t.start()
            threads.append(t)

        for t in threads:
            t.join()

    return [r for r in results if r is not None]


def main(argv: list[str]) -> int:
    args, extra_go_args = parse_args(argv)
    durations_path = Path(args.durations) if args.durations else default_durations_path()
    if not durations_path.is_file():
        raise SystemExit(f"error: durations table not found: {durations_path}")

    tests = list_integration_tests()
    if not tests:
        raise SystemExit("error: `go test -list '.*' ./integration` returned no tests")

    unique_count = len(set(tests))
    effective_shards = min(args.shards, unique_count)
    table = nightly_shard.read_table(str(durations_path))
    shards = [s for s in nightly_shard.partition(tests, table, effective_shards) if s]

    env = os.environ.copy()
    env.setdefault("YOLO_TEST_REAL_PACK_INSTALLS", "1")

    print(
        f"Running {unique_count} integration tests across {len(shards)} shard(s) "
        f"(durations: {durations_path})",
        flush=True,
    )

    results = run_shards(shards, extra_go_args, env)
    verify_exhaustive_disjoint(tests, shards)

    print("\nShard summary:")
    any_failed = False
    for r in results:
        status = "PASS" if r["returncode"] == 0 else f"FAIL (exit {r['returncode']})"
        line = (
            f"  shard {r['shard']}/{r['total']}: {status} "
            f"({r['duration']:.1f}s, {len(r['tests'])} tests)"
        )
        if r["returncode"] != 0:
            any_failed = True
            if r["failing"]:
                line += " — failed: " + ", ".join(r["failing"])
        print(line)

    if any_failed:
        for r in results:
            if r["returncode"] != 0 and r["log"].strip():
                print(f"\n--- shard {r['shard']}/{r['total']} log ---")
                print(r["log"].rstrip())
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
