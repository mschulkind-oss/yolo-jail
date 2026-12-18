#!/usr/bin/env python3
"""Regression checks for scripts/go-affected-test.py."""
import importlib.util
import json
import os
import stat
import subprocess
import sys
import tempfile
import unittest
import unittest.mock
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "go-affected-test.py"
DECL = ROOT / "tools" / "gate" / "checks" / "go-affected.json"

spec = importlib.util.spec_from_file_location("go_affected", SCRIPT)
ga = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ga)

GO_MOD = "module example.test/m\n\ngo 1.21\n"


def git(repo, *args):
    env = dict(os.environ, GIT_AUTHOR_NAME="T", GIT_AUTHOR_EMAIL="t@example.invalid",
               GIT_COMMITTER_NAME="T", GIT_COMMITTER_EMAIL="t@example.invalid")
    return subprocess.run(["git", *args], cwd=repo, env=env, text=True, capture_output=True,
                          check=True).stdout.strip()


def write(repo, rel, content="x\n"):
    p = Path(repo) / rel
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text(content)


def commit(repo, msg="c"):
    git(repo, "add", "-A")
    git(repo, "commit", "-q", "-m", msg)


def pkg(name, imports=()):
    imp = "".join(f'\t_ "example.test/m/{i}"\n' for i in imports)
    src = f"package {name}\n\nimport (\n{imp})\n\nvar V = 1\n" if imports else f"package {name}\n\nvar V = 1\n"
    return src


def pkg_test(name):
    return f'package {name}\n\nimport "testing"\n\nfunc TestV(t *testing.T) {{\n\tif V != 1 {{\n\t\tt.Fatal("bad")\n\t}}\n}}\n'


def make_repo(tmp):
    """a <- b <- c (imports), d standalone, e only test-imports a."""
    repo = Path(tmp) / "repo"
    repo.mkdir()
    git(repo, "init", "-q", "-b", "main")
    write(repo, "go.mod", GO_MOD)
    write(repo, "internal/a/a.go", pkg("a"))
    write(repo, "internal/a/a_test.go", pkg_test("a"))
    write(repo, "internal/a/testdata/fixture.txt")
    write(repo, "internal/b/b.go", pkg("b", ["internal/a"]))
    write(repo, "internal/b/b_test.go", pkg_test("b"))
    write(repo, "internal/c/c.go", pkg("c", ["internal/b"]))
    write(repo, "internal/c/c_test.go", pkg_test("c"))
    write(repo, "internal/d/d.go", pkg("d"))
    write(repo, "internal/d/d_test.go", pkg_test("d"))
    write(repo, "internal/e/e.go", pkg("e"))
    write(repo, "internal/e/e_test.go",
          'package e\n\nimport (\n\t"testing"\n\t_ "example.test/m/internal/a"\n)\n\nfunc TestV(t *testing.T) {}\n')
    write(repo, "docs/readme.md")
    commit(repo, "base")
    return repo


def fake_go_path(tmp):
    """A `go` that records any call and fails."""
    d = Path(tmp) / "fakebin"
    d.mkdir()
    marker = Path(tmp) / "go-called"
    g = d / "go"
    g.write_text(f"#!/bin/sh\necho \"$@\" >> {marker}\nexit 97\n")
    g.chmod(g.stat().st_mode | stat.S_IEXEC)
    return d, marker


class Select(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.repo = make_repo(cls.tmp.name)
        cls.cc = ga._completion_check()

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def sel(self, *paths):
        return ga.select(self.repo, list(paths), self.cc)

    def test_non_go_skips(self):
        self.assertEqual(self.sel("docs/readme.md"), ("skip", None))

    def test_leaf_change_selects_reverse_deps_transitively(self):
        mode, pkgs = self.sel("internal/a/a.go")
        self.assertEqual(mode, "some")
        self.assertEqual(pkgs, ["./internal/a", "./internal/b", "./internal/c", "./internal/e"])

    def test_deleted_go_file_still_owned(self):
        mode, pkgs = self.sel("internal/c/gone.go")
        self.assertEqual((mode, pkgs), ("some", ["./internal/c"]))

    def test_testdata_is_package_owned(self):
        mode, pkgs = self.sel("internal/a/testdata/fixture.txt")
        self.assertEqual(mode, "some")
        self.assertIn("./internal/b", pkgs)

    def test_embedded_file_beside_go_source_is_owned(self):
        write(self.repo, "internal/d/schema.json", "{}\n")
        try:
            self.assertEqual(self.sel("internal/d/schema.json"), ("some", ["./internal/d"]))
        finally:
            (self.repo / "internal/d/schema.json").unlink()

    def test_global_inputs_invalidate(self):
        for p in ("go.mod", "go.sum", "vendor/x/y.go", "scripts/go_packages.py",
                  "scripts/tmp-leak-gate.py"):
            self.assertEqual(self.sel(p), ("all", None), p)

    def test_selector_script_alone_does_not_select_every_package(self):
        # Its own unit tests cover it; editing it must not run the whole module (a full run exceeds
        # the gate's budget), so it is not a global input.
        self.assertEqual(self.sel("scripts/go-affected-test.py"), ("skip", None))


class Diff(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.repo = make_repo(self.tmp.name)

    def test_deletions_and_renames_name_both_paths(self):
        git(self.repo, "rm", "-q", "internal/d/d.go")
        git(self.repo, "mv", "internal/c/c.go", "internal/c/c2.go")
        commit(self.repo)
        paths = ga.changed_paths(self.repo, "HEAD~1", "HEAD")
        self.assertEqual(sorted(paths), ["internal/c/c.go", "internal/c/c2.go", "internal/d/d.go"])

    def test_default_base_prefers_merge_base_with_main(self):
        git(self.repo, "checkout", "-q", "-b", "feature")
        main_sha = git(self.repo, "rev-parse", "main")
        write(self.repo, "docs/x.md")
        commit(self.repo)
        write(self.repo, "docs/y.md")
        commit(self.repo)
        self.assertEqual(ga.default_base(self.repo, "HEAD"), main_sha)

    def test_default_base_on_main_is_previous_commit(self):
        write(self.repo, "docs/x.md")
        commit(self.repo)
        self.assertEqual(ga.default_base(self.repo, "HEAD"), "HEAD~1")


class Run(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.repo = make_repo(self.tmp.name)

    def run_script(self, *args, env=None):
        # An inherited GOROOT can name a different Go than the `go` found on PATH (a toolchain
        # mismatch fails every compile), so let `go` find its own root.
        if env is None:
            env = {k: v for k, v in os.environ.items() if k != "GOROOT"}
        return subprocess.run([sys.executable, str(SCRIPT), *args], cwd=self.repo, text=True,
                              capture_output=True, env=env)

    def test_non_go_change_skips_without_calling_go(self):
        fake, marker = fake_go_path(self.tmp.name)
        write(self.repo, "docs/readme.md", "changed\n")
        commit(self.repo)
        env = dict(os.environ, PATH=f"{fake}{os.pathsep}{os.environ['PATH']}")
        r = self.run_script(env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("skipping", r.stdout)
        self.assertFalse(marker.exists())

    def test_go_change_runs_affected_tests_under_the_gate(self):
        write(self.repo, "internal/a/a.go", pkg("a") + "\nvar W = 2\n")
        commit(self.repo)
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("testing 4 package(s)", r.stdout)
        self.assertIn("internal/c", r.stdout)
        self.assertNotIn("internal/d", r.stdout)

    def test_failing_test_propagates_exit_code(self):
        write(self.repo, "internal/d/d.go", "package d\n\nvar V = 2\n")
        commit(self.repo)
        r = self.run_script("HEAD~1", "HEAD")
        self.assertNotEqual(r.returncode, 0)


class Batches(unittest.TestCase):
    """The call site: many selected packages run as batches under the gate, not one process."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.repo = make_repo(self.tmp.name)
        cwd = os.getcwd()
        os.chdir(self.repo)
        self.addCleanup(os.chdir, cwd)

    def run_main(self, count, codes):
        calls = []

        def fake_call(argv, cwd=None):
            calls.append(argv)
            return codes[len(calls) - 1]

        names = [f"./internal/p{i}" for i in range(count)]
        with unittest.mock.patch.object(ga, "changed_paths", return_value=["internal/a/a.go"]), \
                unittest.mock.patch.object(ga, "select", return_value=("some", names)), \
                unittest.mock.patch.object(ga.subprocess, "call", side_effect=fake_call):
            rc = ga.main(["HEAD~1", "HEAD"])
        return rc, calls

    def test_selection_runs_in_batches_under_the_gate(self):
        rc, calls = self.run_main(85, [0, 0, 0])
        self.assertEqual(rc, 0)
        self.assertEqual(len(calls), 3)
        for argv in calls:
            self.assertIn("tmp-leak-gate.py", argv[1])
        sizes = [len([a for a in argv if a.startswith("./")]) for argv in calls]
        self.assertEqual(sizes, [40, 40, 5])

    def test_failing_batch_does_not_stop_the_rest_and_fails_the_run(self):
        rc, calls = self.run_main(85, [0, 3, 0])
        self.assertEqual(len(calls), 3)
        self.assertEqual(rc, 3)


class Declaration(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.repo = make_repo(self.tmp.name)

    def run_declared(self, *extra):
        decl = json.loads(DECL.read_text())
        cmd = [sys.executable if a == "python3" else (str(ROOT / a) if (ROOT / a).is_file() else a)
               for a in decl["command"]]
        env = {k: v for k, v in os.environ.items() if k != "GOROOT"}
        return subprocess.run([*cmd, *extra], cwd=self.repo, text=True, capture_output=True, env=env)

    def test_declaration_is_change_scoped_and_fast(self):
        decl = json.loads(DECL.read_text())
        self.assertEqual(decl["id"], "go-affected")
        self.assertEqual(decl["scope"], "change")
        self.assertEqual(decl["tier"], "fast")
        self.assertEqual(decl["budget_ms"], 600000)
        self.assertEqual(decl["command"], ["python3", "scripts/go-affected-test.py"])
        for r in ("cmd/", "internal/", "packs/", "go.mod", "go.sum", "vendor/",
                  "scripts/go-affected-test.py", "scripts/go_packages.py", "scripts/tmp-leak-gate.py"):
            self.assertIn(r, decl["reads"])

    def test_declared_command_skips_a_non_go_change(self):
        write(self.repo, "docs/readme.md", "changed\n")
        commit(self.repo)
        r = self.run_declared()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("skipping", r.stdout)

    def test_declared_command_tests_affected_packages(self):
        write(self.repo, "internal/a/a.go", pkg("a") + "\nvar W = 2\n")
        commit(self.repo)
        r = self.run_declared()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("testing 4 package(s)", r.stdout)

    def test_declared_command_fails_on_a_failing_test(self):
        write(self.repo, "internal/d/d.go", "package d\n\nvar V = 2\n")
        commit(self.repo)
        r = self.run_declared("HEAD~1", "HEAD")
        self.assertNotEqual(r.returncode, 0)


if __name__ == "__main__":
    unittest.main()
