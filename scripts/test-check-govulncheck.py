#!/usr/bin/env python3
"""Tests for check-govulncheck.py: reachable, waived, expired and malformed waivers."""
import datetime
import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("vuln", HERE / "check-govulncheck.py")
vuln = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(vuln)

TODAY = datetime.date(2026, 12, 3)


def stream(*, reachable=True):
    frame = {"module": "golang.org/x/text", "package": "golang.org/x/text/language"}
    if reachable:
        frame["function"] = "Parse"
    return "\n".join(
        json.dumps(o, indent=1)
        for o in (
            {"config": {"protocol_version": "v1.0.0"}},
            {"osv": {"id": "GO-2026-0001", "aliases": ["CVE-2026-0001", "GHSA-xxxx"]}},
            {"finding": {"osv": "GO-2026-0001", "fixed_version": "v0.30.0", "trace": [frame]}},
        )
    )


class Judge(unittest.TestCase):
    def setUp(self):
        self._t = tempfile.TemporaryDirectory()
        self.addCleanup(self._t.cleanup)
        self.w = Path(self._t.name) / "waivers.toml"

    def judge(self, out, waivers=None):
        if waivers is not None:
            self.w.write_text(waivers)
        return vuln.judge(out, str(self.w), TODAY)

    def test_reachable_finding_fails_and_says_how_to_waive(self):
        code, rep = self.judge(stream())
        self.assertEqual(code, 1)
        text = "\n".join(rep)
        self.assertIn("GO-2026-0001", text)
        self.assertIn("golang.org/x/text/language.Parse", text)
        self.assertIn("[[waiver]]", text)
        self.assertIn(".govulncheck-waivers.toml", text)

    def test_unreachable_finding_passes(self):
        self.assertEqual(self.judge(stream(reachable=False))[0], 0)

    def test_active_waiver_passes(self):
        w = '[[waiver]]\nid = "GO-2026-0001"\nreason = "r"\nexpires = "2026-12-31"\n'
        self.assertEqual(self.judge(stream(), w)[0], 0)

    def test_waiver_by_alias_passes(self):
        w = '[[waiver]]\nid = "CVE-2026-0001"\nreason = "r"\nexpires = "2026-12-03"\n'
        self.assertEqual(self.judge(stream(), w)[0], 0)

    def test_expired_waiver_fails(self):
        w = '[[waiver]]\nid = "GO-2026-0001"\nreason = "r"\nexpires = "2026-12-02"\n'
        code, rep = self.judge(stream(), w)
        self.assertEqual(code, 1)
        self.assertIn("expired on 2026-12-02", "\n".join(rep))

    def test_expired_waiver_fails_even_with_no_finding(self):
        w = '[[waiver]]\nid = "GO-1"\nreason = "r"\nexpires = "2020-01-01"\n'
        self.assertEqual(self.judge(stream(reachable=False), w)[0], 1)

    def test_malformed_waivers_fail(self):
        full = {"id": "GO-2026-0001", "reason": "r", "expires": "2026-12-31"}
        for drop in full:
            body = "".join(f'{k} = "{v}"\n' for k, v in full.items() if k != drop)
            code, rep = self.judge(stream(reachable=False), "[[waiver]]\n" + body)
            self.assertEqual(code, 1, drop)
            self.assertIn(drop, "\n".join(rep))

    def test_bad_date_and_bad_toml_fail(self):
        self.assertEqual(self.judge(stream(reachable=False), '[[waiver]]\nid="a"\nreason="r"\nexpires="soon"\n')[0], 1)
        self.assertEqual(self.judge(stream(reachable=False), "[[waiver\n")[0], 1)

    def test_missing_waivers_file_is_no_waivers(self):
        self.assertEqual(self.judge(stream(reachable=False))[0], 0)
        self.assertEqual(self.judge(stream())[0], 1)


class Cli(unittest.TestCase):
    def test_empty_input_fails(self):
        r = subprocess.run([sys.executable, str(HERE / "check-govulncheck.py")], input="", capture_output=True, text=True)
        self.assertEqual(r.returncode, 1)

    def test_repository_waivers_file_is_valid(self):
        root = HERE.parent
        active, problems = vuln.load_waivers(str(root / ".govulncheck-waivers.toml"), datetime.date.today())
        self.assertEqual(problems, [])


if __name__ == "__main__":
    unittest.main()
