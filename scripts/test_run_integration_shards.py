#!/usr/bin/env python3
"""Offline tests for scripts/run-integration-shards.py and its Justfile wiring."""

import importlib.util
import json
import os
import re
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
SCRIPT = HERE / "run-integration-shards.py"
JUSTFILE = ROOT / "Justfile"

spec = importlib.util.spec_from_file_location("run_integration_shards", SCRIPT)
runner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)

FAKE_GO = """#!{python}
import json, os, re, sys

args = sys.argv[1:]
if "-list" in args:
    tests = json.loads(os.environ["FAKE_TESTS"])
    for t in tests:
        print(t)
    print("ok  \\tgithub.com/mschulkind-oss/yolo-jail/integration\\t0.01s")
    sys.exit(0)

run_pat = None
for i, a in enumerate(args):
    if a == "-run" and i + 1 < len(args):
        run_pat = args[i + 1]
        break

record = {{
    "args": args,
    "run": run_pat,
    "real_pack_installs": os.environ.get("YOLO_TEST_REAL_PACK_INSTALLS"),
}}
log_dir = os.environ["FAKE_LOG_DIR"]
with open(os.path.join(log_dir, f"call-{{os.getpid()}}.json"), "w", encoding="utf-8") as f:
    json.dump(record, f)

fail_tests = set(json.loads(os.environ.get("FAKE_FAIL_TESTS", "[]")))
matched = []
if run_pat:
    rx = re.compile(run_pat)
    for t in json.loads(os.environ["FAKE_TESTS"]):
        if rx.match(t):
            matched.append(t)

rc = 0
for t in matched:
    print(f"=== RUN   {{t}}")
    if t in fail_tests:
        print(f"--- FAIL: {{t}} (0.05s)")
        rc = 1
    else:
        print(f"--- PASS: {{t}} (0.01s)")
print("FAIL" if rc else "PASS")
sys.exit(rc)
"""


class RunIntegrationShardsTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="ris")
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)
        self.bin_dir = self.dir / "bin"
        self.bin_dir.mkdir()
        self.log_dir = self.dir / "calls"
        self.log_dir.mkdir()

        go = self.bin_dir / "go"
        go.write_text(FAKE_GO.format(python=sys.executable), encoding="utf-8")
        go.chmod(go.stat().st_mode | stat.S_IXUSR)

        self.durations = self.dir / "durations.txt"
        self.durations.write_text(
            "TestA 100\nTestB 80\nTestC 60\nTestD 40\nTestE 20\nTestF 10\nTestG 5\n",
            encoding="utf-8",
        )

    def _run(self, extra_args, tests, fail_tests=None, env_overrides=None):
        # Clear call records from any prior invocation in the same test.
        for p in self.log_dir.glob("call-*.json"):
            p.unlink()

        env = os.environ.copy()
        env["PATH"] = f"{self.bin_dir}{os.pathsep}{env.get('PATH', '')}"
        env["FAKE_TESTS"] = json.dumps(tests)
        env["FAKE_LOG_DIR"] = str(self.log_dir)
        env["FAKE_FAIL_TESTS"] = json.dumps(fail_tests or [])
        env.pop("YOLO_TEST_REAL_PACK_INSTALLS", None)
        if env_overrides:
            env.update(env_overrides)

        proc = subprocess.run(
            [sys.executable, str(SCRIPT), *extra_args],
            capture_output=True,
            text=True,
            env=env,
            cwd=str(ROOT),
        )
        calls = [json.loads(p.read_text(encoding="utf-8")) for p in sorted(self.log_dir.glob("call-*.json"))]
        return proc, calls

    @staticmethod
    def _tests_from_run_pattern(pattern):
        m = re.fullmatch(r"\^\((.+)\)\$", pattern)
        assert m, f"unexpected -run pattern: {pattern!r}"
        return m.group(1).split("|")

    def test_exhaustive_disjoint_sharding_and_default_env(self):
        tests = ["TestA", "TestB", "TestC", "TestD", "TestE", "TestF", "TestG"]
        proc, calls = self._run(["--shards", "3", "--durations", str(self.durations)], tests)
        self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
        self.assertEqual(len(calls), 3)

        assigned = []
        for c in calls:
            self.assertEqual(c["args"][:4], ["test", "-count=1", "-timeout", "0"])
            self.assertEqual(c["args"][-1], "./integration")
            self.assertEqual(c["real_pack_installs"], "1")
            assigned.extend(self._tests_from_run_pattern(c["run"]))

        self.assertEqual(len(assigned), len(tests))
        self.assertEqual(sorted(assigned), sorted(tests))
        self.assertIn("Shard summary:", proc.stdout)
        self.assertIn("PASS", proc.stdout)

    def test_preserves_caller_yolo_test_real_pack_installs(self):
        tests = ["TestA", "TestB"]
        proc, calls = self._run(
            ["--shards", "2", "--durations", str(self.durations)],
            tests,
            env_overrides={"YOLO_TEST_REAL_PACK_INSTALLS": "0"},
        )
        self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
        self.assertTrue(all(c["real_pack_installs"] == "0" for c in calls))

    def test_os_default_duration_tables_and_override(self):
        self.assertEqual(
            runner.default_durations_path("Linux"),
            ROOT / ".github" / "linux-integration-durations.txt",
        )
        self.assertEqual(
            runner.default_durations_path("Darwin"),
            ROOT / ".github" / "nightly-macos-durations.txt",
        )
        self.assertTrue(runner.default_durations_path("Linux").is_file())
        self.assertTrue(runner.default_durations_path("Darwin").is_file())

        # Verify --durations overrides the OS default and drives the partition.
        custom = self.dir / "custom-durations.txt"
        custom.write_text("TestHeavy1 1000\nTestHeavy2 1000\nTestLight 1\n", encoding="utf-8")
        proc, calls = self._run(
            ["--shards", "2", "--durations", str(custom)],
            ["TestHeavy1", "TestHeavy2", "TestLight"],
        )
        self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
        bins = [set(self._tests_from_run_pattern(c["run"])) for c in calls]
        self.assertTrue(
            any("TestHeavy1" in b and "TestHeavy2" not in b for b in bins),
            f"expected heavy tests separated by --durations table, got {bins}",
        )

    def test_refuses_shards_less_than_one(self):
        for bad in ("0", "-1"):
            proc, calls = self._run(["--shards", bad, "--durations", str(self.durations)], ["TestA"])
            self.assertNotEqual(proc.returncode, 0)
            self.assertEqual(calls, [])
            self.assertIn("--shards must be >= 1", proc.stderr)

    def test_caps_effective_shards_to_test_count(self):
        tests = ["TestA", "TestB", "TestC"]
        proc, calls = self._run(["--shards", "10", "--durations", str(self.durations)], tests)
        self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
        self.assertEqual(len(calls), 3)
        assigned = [t for c in calls for t in self._tests_from_run_pattern(c["run"])]
        self.assertEqual(sorted(assigned), sorted(tests))

    def test_nonzero_exit_and_summary_on_shard_failure(self):
        tests = ["TestA", "TestB", "TestC", "TestD"]
        proc, calls = self._run(
            ["--shards", "2", "--durations", str(self.durations)],
            tests,
            fail_tests=["TestB"],
        )
        self.assertNotEqual(proc.returncode, 0)
        self.assertEqual(len(calls), 2)
        self.assertIn("FAIL (exit 1)", proc.stdout)
        self.assertIn("failed: TestB", proc.stdout)

    def test_justfile_wiring_and_serial_default(self):
        jf = JUSTFILE.read_text(encoding="utf-8")
        self.assertRegex(
            jf,
            re.compile(
                r'^test-integration-sharded\s+shards="4"\s+\*args:\n'
                r'\s+python3 scripts/run-integration-shards\.py',
                re.MULTILINE,
            ),
        )
        self.assertIn("python3 scripts/test_run_integration_shards.py", jf)
        # Keep `just test` serial as the default.
        self.assertIn("go test -count=1 -timeout 0 -- ./integration", jf)


if __name__ == "__main__":
    unittest.main()
