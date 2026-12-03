#!/usr/bin/env python3
"""Tests for check-action-pins.py."""
import importlib.util
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("pins", HERE / "check-action-pins.py")
pins = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(pins)

SHA = "a" * 40


class Pins(unittest.TestCase):
    def test_pinned_with_comment_passes(self):
        self.assertEqual(pins.check_text("w.yml", f"    - uses: actions/checkout@{SHA} # v7.0.1\n"), [])

    def test_branch_comment_passes(self):
        self.assertEqual(pins.check_text("w.yml", f"      uses: x/y@{SHA} # main\n"), [])

    def test_tag_fails_naming_file_and_line(self):
        f = pins.check_text("ci.yml", "a: 1\n  - uses: actions/checkout@v7\n")
        self.assertEqual(len(f), 1)
        self.assertTrue(f[0].startswith("ci.yml:2:"), f[0])

    def test_branch_ref_fails(self):
        self.assertEqual(len(pins.check_text("w.yml", "uses: x/y@main\n")), 1)

    def test_short_sha_fails(self):
        self.assertEqual(len(pins.check_text("w.yml", "uses: x/y@abc1234 # v1\n")), 1)

    def test_missing_comment_fails(self):
        self.assertEqual(len(pins.check_text("w.yml", f"uses: x/y@{SHA}\n")), 1)

    def test_local_action_exempt(self):
        self.assertEqual(pins.check_text("w.yml", "uses: ./.github/actions/x\n"), [])

    def test_commented_out_uses_ignored(self):
        self.assertEqual(pins.check_text("w.yml", "# uses: actions/checkout@v7\n"), [])


class Cli(unittest.TestCase):
    def run_in(self, text):
        with tempfile.TemporaryDirectory() as t:
            (Path(t) / "w.yml").write_text(text)
            return subprocess.run([sys.executable, str(HERE / "check-action-pins.py"), t], capture_output=True, text=True)

    def test_exit_codes(self):
        self.assertEqual(self.run_in(f"uses: x/y@{SHA} # v1.0.0\n").returncode, 0)
        r = self.run_in("uses: x/y@v1\n")
        self.assertEqual(r.returncode, 1)
        self.assertIn("w.yml:1:", r.stdout)

    def test_repository_workflows_are_pinned(self):
        r = subprocess.run([sys.executable, str(HERE / "check-action-pins.py"), str(HERE.parent / ".github/workflows")],
                           capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stdout)


if __name__ == "__main__":
    unittest.main()
