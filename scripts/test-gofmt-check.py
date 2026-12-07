#!/usr/bin/env python3
"""Regression checks for tools/gate/checks/gofmt.json and scripts/gofmt-check.sh."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
GOFMT_JSON = ROOT / "tools" / "gate" / "checks" / "gofmt.json"

FORMATTED_GO = "package p\n\nfunc f() int {\n\treturn 1\n}\n"
UNFORMATTED_GO = "package p\nfunc f() int {return 1}\n"


def git(repo: Path, *args: str) -> str:
    env = dict(
        os.environ,
        GIT_AUTHOR_NAME="Test",
        GIT_AUTHOR_EMAIL="test@example.invalid",
        GIT_COMMITTER_NAME="Test",
        GIT_COMMITTER_EMAIL="test@example.invalid",
    )
    res = subprocess.run(
        ["git", *args],
        cwd=repo,
        env=env,
        text=True,
        capture_output=True,
        check=True,
    )
    return res.stdout.strip()


def write_file(repo: Path, rel: str, content: str) -> None:
    path = repo / rel
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content)


def init_repo(tmp: Path) -> Path:
    repo = tmp / "repo"
    repo.mkdir()
    git(repo, "init", "-q")
    for d in ("cmd", "internal", "integration"):
        (repo / d).mkdir()
    return repo


def run_declared_check(repo: Path, *extra_args: str) -> subprocess.CompletedProcess:
    decl = json.loads(GOFMT_JSON.read_text())
    cmd = list(decl["command"])
    # Resolve relative script paths against the real repository root so the
    # temporary repo runs the actual helper script from this checkout.
    resolved = [str(ROOT / arg) if (ROOT / arg).is_file() else arg for arg in cmd]
    resolved.extend(extra_args)
    return subprocess.run(resolved, cwd=repo, text=True, capture_output=True)


class GofmtCheckTest(unittest.TestCase):
    def test_declaration_is_change_scoped_and_fast(self):
        decl = json.loads(GOFMT_JSON.read_text())
        self.assertEqual(decl["id"], "gofmt")
        self.assertEqual(decl["scope"], "change")
        self.assertEqual(decl["tier"], "fast")
        self.assertEqual(decl["budget_ms"], 2000)
        for prefix in ("cmd/", "internal/", "integration/"):
            self.assertIn(prefix, decl["reads"])

    def test_checks_only_changed_go_files_in_scope(self):
        with tempfile.TemporaryDirectory() as td:
            repo = init_repo(Path(td))
            write_file(repo, "internal/unchanged/bad.go", UNFORMATTED_GO)
            write_file(repo, "cmd/ok/main.go", FORMATTED_GO)
            git(repo, "add", ".")
            git(repo, "commit", "-q", "-m", "base")
            base = git(repo, "rev-parse", "HEAD")

            write_file(repo, "cmd/ok/main.go", FORMATTED_GO.replace("return 1", "return 2"))
            git(repo, "add", "cmd/ok/main.go")
            git(repo, "commit", "-q", "-m", "head")
            head = git(repo, "rev-parse", "HEAD")

            res = run_declared_check(repo, base, head)
            self.assertEqual(res.returncode, 0, res.stderr)

    def test_fails_when_changed_go_file_is_unformatted(self):
        for target in ("cmd/a/a.go", "internal/b/b.go", "integration/c_test.go"):
            with self.subTest(target=target), tempfile.TemporaryDirectory() as td:
                repo = init_repo(Path(td))
                write_file(repo, "cmd/init/init.go", FORMATTED_GO)
                git(repo, "add", ".")
                git(repo, "commit", "-q", "-m", "base")
                base = git(repo, "rev-parse", "HEAD")

                write_file(repo, target, UNFORMATTED_GO)
                git(repo, "add", target)
                git(repo, "commit", "-q", "-m", "head")
                head = git(repo, "rev-parse", "HEAD")

                res = run_declared_check(repo, base, head)
                self.assertNotEqual(res.returncode, 0)
                self.assertIn(target, res.stderr)

    def test_ignores_unformatted_go_outside_scope_and_deleted_or_non_go_files(self):
        with tempfile.TemporaryDirectory() as td:
            repo = init_repo(Path(td))
            write_file(repo, "internal/gone/gone.go", FORMATTED_GO)
            git(repo, "add", ".")
            git(repo, "commit", "-q", "-m", "base")
            base = git(repo, "rev-parse", "HEAD")

            git(repo, "rm", "-q", "internal/gone/gone.go")
            write_file(repo, "tools/other.go", UNFORMATTED_GO)
            write_file(repo, "cmd/README.md", "# docs\n")
            git(repo, "add", ".")
            git(repo, "commit", "-q", "-m", "head")
            head = git(repo, "rev-parse", "HEAD")

            res = run_declared_check(repo, base, head)
            self.assertEqual(res.returncode, 0, res.stderr)

    def test_falls_back_when_base_or_head_absent(self):
        with tempfile.TemporaryDirectory() as td:
            repo = init_repo(Path(td))
            write_file(repo, "internal/bad/bad.go", UNFORMATTED_GO)

            res_none = run_declared_check(repo)
            self.assertNotEqual(res_none.returncode, 0)
            self.assertIn("internal/bad/bad.go", res_none.stderr)

            res_one = run_declared_check(repo, "HEAD")
            self.assertNotEqual(res_one.returncode, 0)
            self.assertIn("internal/bad/bad.go", res_one.stderr)

            write_file(repo, "internal/bad/bad.go", FORMATTED_GO)
            res_clean = run_declared_check(repo)
            self.assertEqual(res_clean.returncode, 0, res_clean.stderr)


if __name__ == "__main__":
    unittest.main()
