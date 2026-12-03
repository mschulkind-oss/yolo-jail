#!/usr/bin/env python3
"""Tests for scripts/run-fuzz.py with a fake `go` and fake leak gate: no real fuzz loop runs."""
import importlib.util
import io
import json
import os
import stat
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
spec = importlib.util.spec_from_file_location("run_fuzz", HERE / "run-fuzz.py")
run_fuzz = importlib.util.module_from_spec(spec)
spec.loader.exec_module(run_fuzz)

FAKE_GO = """#!{python}
import json, os, sys
a = sys.argv[1:]
if "-list" in a:
    print("FuzzA\\nFuzzB\\nTestNotFuzz\\nok  \\t" + a[-1] + "\\t0.01s")
    sys.exit(0)
with open(os.environ["CALL_LOG"], "a") as f:
    f.write(json.dumps(a) + "\\n")
fz = [x for x in a if x.startswith("-fuzz=")][0]
sys.exit(1 if fz == os.environ.get("FAIL_FUZZ") else 0)
"""


class RunFuzz(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="rf")
        self.addCleanup(self.tmp.cleanup)
        d = Path(self.tmp.name)
        go = d / "go"
        go.write_text(FAKE_GO.format(python=sys.executable))
        go.chmod(go.stat().st_mode | stat.S_IXUSR)
        self.log = d / "calls.log"
        self.old = dict(os.environ)
        os.environ.update(PATH=f"{d}{os.pathsep}{os.environ['PATH']}", CALL_LOG=str(self.log))
        os.environ.pop("FAIL_FUZZ", None)
        # Run the command directly, skipping the leak gate (it is pinned separately).
        self.orig = run_fuzz.fuzz_command
        run_fuzz.fuzz_command = lambda pkg, t, ft: self.orig(pkg, t, ft)[2:]
        self.addCleanup(lambda: (os.environ.clear(), os.environ.update(self.old)))
        self.addCleanup(lambda: setattr(run_fuzz, "fuzz_command", self.orig))

    def calls(self):
        return [json.loads(x) for x in self.log.read_text().splitlines()] if self.log.exists() else []

    def test_two_targets_two_invocations(self):
        self.assertEqual(run_fuzz.run("2s", packages=["./p"]), [])
        fz = [[x for x in c if x.startswith("-fuzz=")][0] for c in self.calls()]
        self.assertEqual(fz, ["-fuzz=^FuzzA$", "-fuzz=^FuzzB$"])
        self.assertIn("-fuzztime=2s", self.calls()[0])
        self.assertIn("-run=^$", self.calls()[0])

    def test_failure_continues_and_is_named(self):
        os.environ["FAIL_FUZZ"] = "-fuzz=^FuzzA$"
        self.assertEqual(run_fuzz.run("1s", packages=["./p", "./q"]), ["./p FuzzA", "./q FuzzA"])
        self.assertEqual(len(self.calls()), 4)

    def test_exit_status_reflects_failure(self):
        orig = run_fuzz.go_packages.package_patterns
        run_fuzz.go_packages.package_patterns = lambda: ["./p"]
        self.addCleanup(lambda: setattr(run_fuzz.go_packages, "package_patterns", orig))
        with redirect_stdout(io.StringIO()):
            self.assertEqual(run_fuzz.main(["--fuzztime", "1s", "--pkg", "./p"]), 0)
            os.environ["FAIL_FUZZ"] = "-fuzz=^FuzzB$"
            err = io.StringIO()
            with redirect_stderr(err):
                self.assertEqual(run_fuzz.main(["--pkg", "./p"]), 1)
        self.assertIn("./p FuzzB", err.getvalue())
        self.assertNotIn("./p FuzzA", err.getvalue())

    def test_unknown_package_refused(self):
        with self.assertRaises(ValueError):
            run_fuzz.run("1s", requested=["./nope"], packages=["./p"])

    def test_commands_run_under_the_leak_gate(self):
        cmd = self.orig("./p", "FuzzA", "5s")
        self.assertTrue(cmd[1].endswith("tmp-leak-gate.py"))
        self.assertEqual(cmd[2:5], ["go", "test", "-short"])
        self.assertIn("-timeout=30m", cmd)


if __name__ == "__main__":
    unittest.main()
