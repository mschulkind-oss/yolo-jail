#!/usr/bin/env python3
"""Tests for check-tcb-audit.py, against a throwaway git repository."""
import importlib.util
import io
import subprocess
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("tcb", HERE / "check-tcb-audit.py")
tcb = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(tcb)

OWNERS = "# c\n/internal/config/gateread.go @m\n/internal/svcendpoint/ @m\n"
ZERO = "0" * 40


class Repo(unittest.TestCase):
    def setUp(self):
        self._t = tempfile.TemporaryDirectory()
        self.addCleanup(self._t.cleanup)
        self.d = Path(self._t.name).resolve()
        self.owners = self.d / "CODEOWNERS"
        self.owners.write_text(OWNERS)
        self.g("init", "-q", "-b", "main")
        self.g("config", "user.email", "t@example.com")
        self.g("config", "user.name", "t")
        self.g("config", "commit.gpgsign", "false")
        self.commit("base.txt", "chore: base")
        self.base = self.g("rev-parse", "HEAD").strip()

    def g(self, *a):
        return subprocess.run(["git", *a], cwd=self.d, check=True, capture_output=True, text=True).stdout

    def commit(self, path, msg):
        p = self.d / path
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(p.read_text() + "x\n" if p.exists() else "x\n")
        self.g("add", path)
        self.g("commit", "-q", "-m", msg)

    def run_check(self, base, body=None):
        args = ["--base", base, "--head", "HEAD", "--codeowners", str(self.owners)]
        if body is not None:
            f = self.d / "pr-body.txt"
            f.write_text(body)
            args += ["--pr-body-file", str(f)]
        out = io.StringIO()
        with redirect_stdout(out):
            rc = tcb.main(args, cwd=self.d)
        return rc, out.getvalue()


class CheckTest(Repo):
    def test_tcb_path_without_trailer_fails_naming_commit_and_trailer(self):
        self.commit("internal/config/gateread.go", "fix: gate")
        sha = self.g("rev-parse", "HEAD").strip()[:12]
        rc, out = self.run_check(self.base)
        self.assertEqual(rc, 1)
        self.assertIn(sha, out)
        self.assertIn("TCB-Audit:", out)

    def test_tcb_path_with_trailer_passes(self):
        self.commit("internal/svcendpoint/a/b.go", "fix: ep\n\nTCB-Audit: ran TestX")
        self.assertEqual(self.run_check(self.base)[0], 0)

    def test_non_tcb_change_passes(self):
        self.commit("internal/other/x.go", "feat: other")
        self.assertEqual(self.run_check(self.base)[0], 0)

    def test_pr_body_trailer_satisfies_range(self):
        self.commit("internal/config/gateread.go", "fix: gate")
        self.assertEqual(self.run_check(self.base, "body\n\nTCB-Audit: ran TestX\n")[0], 0)
        self.assertEqual(self.run_check(self.base, "no trailer here")[0], 1)

    def test_all_zero_before_checks_pushed_commits_against_main(self):
        self.g("checkout", "-q", "-b", "feature")
        self.commit("internal/config/gateread.go", "fix: gate")
        rc, out = self.run_check(ZERO)
        self.assertEqual(rc, 1)
        self.assertIn("gateread.go", out)
        self.g("checkout", "-q", "-b", "ok", "main")
        self.commit("docs/x.md", "docs: x")
        self.assertEqual(self.run_check(ZERO)[0], 0)

    def test_paths_come_only_from_codeowners(self):
        self.owners.write_text("/docs/\n")
        self.commit("internal/config/gateread.go", "fix: gate")
        self.assertEqual(self.run_check(self.base)[0], 0)


class ShippedFile(unittest.TestCase):
    def test_shipped_codeowners_lists_the_named_paths(self):
        pats = tcb.tcb_patterns((HERE.parent / ".github" / "CODEOWNERS").read_text())
        for p in ("internal/config/gateread.go", "internal/cli/run/cgddaemon_linux.go"):
            self.assertTrue(tcb.is_tcb(p, pats), p)

    def test_gate_runs_it_and_ci_runs_it_without_a_hook(self):
        self.assertIn("scripts/test-check-tcb-audit.py", (HERE.parent / "Justfile").read_text())
        self.assertIn("scripts/check-tcb-audit.py", (HERE.parent / ".github/workflows/ci.yml").read_text())


if __name__ == "__main__":
    unittest.main()
