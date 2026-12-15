#!/usr/bin/env python3
"""Regression checks for scripts/vantage-check.sh, which keeps vantage-check off the gate's shared pipe.

The defect: vantage-check exits with its stdout pipe left O_NONBLOCK, and `just check-ci` runs
it in parallel with `go test` on one pipe, so go test's output for a failing package was cut
short with EAGAIN and CI showed a bare FAIL with no failing test named.
"""
from concurrent.futures import ThreadPoolExecutor
import fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
WRAPPER = HERE / "vantage-check.sh"
JUSTFILE = ROOT / "Justfile"
GATE_CHECK = ROOT / "tools" / "gate" / "checks" / "vantage-docs.json"

# A stand-in for uvx that does what vantage-check does to its descriptors: it sets O_NONBLOCK
# on its stdin, stdout and stderr, prints, and exits with the status the test asks for. Stdin
# is included so a wrapper that leaves the caller's stdin attached would be caught too.
FAKE_UVX = f"""#!{sys.executable}
import fcntl, os, sys
for fd in (0, 1, 2):
    try:
        fcntl.fcntl(fd, fcntl.F_SETFL, fcntl.fcntl(fd, fcntl.F_GETFL) | os.O_NONBLOCK)
    except OSError:
        pass
print("fake vantage-check:", " ".join(sys.argv[1:]), flush=True)
print("fake UV_CACHE_DIR=" + os.environ.get("UV_CACHE_DIR", "<unset>"), flush=True)
sys.exit(int(os.environ.get("FAKE_UVX_STATUS", "0")))
"""


def run_wrapper(status: int, extra_env: dict[str, str] | None = None):
    """Run the wrapper with a fake uvx, its output on a pipe this test owns, its stdin on a
    second pipe this test owns.

    Returns the exit status, the output, whether the write end of the output pipe was left
    O_NONBLOCK after the wrapper exited, and whether the read end of the stdin pipe (the
    wrapper's stdin) was left O_NONBLOCK."""
    with tempfile.TemporaryDirectory() as bindir:
        uvx = Path(bindir) / "uvx"
        uvx.write_text(FAKE_UVX)
        uvx.chmod(0o755)
        env = dict(os.environ, PATH=bindir + os.pathsep + os.environ["PATH"], FAKE_UVX_STATUS=str(status))
        if extra_env:
            env.update(extra_env)
        r, w = os.pipe()
        in_r, in_w = os.pipe()
        os.close(in_w)
        # Keep w for the flag check, but drain concurrently: waiting first can
        # block the child on a full pipe. Closing w lets the reader reach EOF.
        with os.fdopen(r, "rb") as reader, ThreadPoolExecutor(1) as pool:
            try:
                output = pool.submit(reader.read)
                rc = subprocess.call(["sh", str(WRAPPER), "CHANGELOG.md"],
                                     stdin=in_r, stdout=w, stderr=w, env=env)
                nonblocking = bool(fcntl.fcntl(w, fcntl.F_GETFL) & os.O_NONBLOCK)
                stdin_nonblocking = bool(fcntl.fcntl(in_r, fcntl.F_GETFL) & os.O_NONBLOCK)
            finally:
                os.close(w)
                os.close(in_r)
            out = output.result().decode()
    return rc, out, nonblocking, stdin_nonblocking


class WrapperTest(unittest.TestCase):
    def test_wrapper_drains_output_larger_than_a_pipe(self):
        # Run in a separate process so a wait-before-read deadlock fails this test
        # instead of hanging the entire gate. The timeout is only a hang guard.
        probe = '''
import runpy, sys
run = runpy.run_path(sys.argv[1])["run_wrapper"]
run.__globals__["FAKE_UVX"] = run.__globals__["FAKE_UVX"].replace(
    "for fd in", "print('x' * (2 ** 21), flush=True)\\nfor fd in")
rc, out, stdout_flag, stdin_flag = run(3)
assert rc == 3 and out.startswith('x' * (2 ** 21)) and 'fake vantage-check:' in out
assert not stdout_flag and not stdin_flag
'''
        subprocess.run([sys.executable, '-c', probe, str(Path(__file__).resolve())],
                       check=True, timeout=30)

    def test_the_shared_pipe_stays_blocking(self):
        rc, out, nonblocking, stdin_nonblocking = run_wrapper(0)
        self.assertEqual(rc, 0, out)
        self.assertIn("fake vantage-check: vantage-check@latest CHANGELOG.md", out)
        self.assertFalse(nonblocking, "the wrapper let vantage-check set O_NONBLOCK on the caller's pipe")
        self.assertFalse(stdin_nonblocking, "the wrapper let vantage-check set O_NONBLOCK on the caller's stdin")

    def test_a_finding_still_fails_the_gate(self):
        rc, out, _, _ = run_wrapper(3)
        self.assertEqual(rc, 3, "the wrapper must return vantage-check's own status, not cat's")

    def test_the_gate_runs_vantage_check_only_through_the_wrapper(self):
        # The call site: a bare `uvx ... vantage-check` line in the Justfile (with or without
        # flags before the tool) would put the shared pipe back in reach.
        justfile = JUSTFILE.read_text()
        self.assertIn("scripts/vantage-check.sh", justfile)
        bare = [line for line in justfile.splitlines()
                if re.search(r"\buvx\b.*\bvantage-check\b", line) and not line.lstrip().startswith("#")]
        self.assertEqual(bare, [], "run vantage-check through scripts/vantage-check.sh")

    def test_writable_uv_cache_dir_is_preserved(self):
        with tempfile.TemporaryDirectory() as cache_dir:
            rc, out, _, _ = run_wrapper(0, {"UV_CACHE_DIR": cache_dir})
            self.assertEqual(rc, 0, out)
            self.assertIn(f"fake UV_CACHE_DIR={cache_dir}", out)

    def test_nonwritable_uv_cache_dir_falls_back_to_writable_user_cache(self):
        with tempfile.TemporaryDirectory() as home_dir:
            rc, out, _, _ = run_wrapper(0, {
                "UV_CACHE_DIR": "/dev/null/uv",
                "XDG_CACHE_HOME": str(Path(home_dir) / ".cache"),
                "HOME": home_dir,
            })
            self.assertEqual(rc, 0, out)
            self.assertIn("fake UV_CACHE_DIR=<unset>", out)

    def test_nonwritable_uv_cache_and_home_uses_temp_dir_and_cleans_up(self):
        with tempfile.TemporaryDirectory() as tmp_dir:
            rc, out, _, _ = run_wrapper(0, {
                "UV_CACHE_DIR": "/dev/null/uv",
                "XDG_CACHE_HOME": "/dev/null/xdg",
                "HOME": "/dev/null/home",
                "TMPDIR": tmp_dir,
            })
            self.assertEqual(rc, 0, out)
            m = re.search(r"fake UV_CACHE_DIR=(.+)", out)
            self.assertIsNotNone(m, out)
            used_cache = m.group(1).strip()
            self.assertTrue(used_cache.startswith(tmp_dir), out)
            self.assertEqual(list(Path(tmp_dir).iterdir()), [], "temp UV_CACHE_DIR leaked in TMPDIR")


def _git(repo: Path, *args: str) -> str:
    env = dict(
        os.environ,
        GIT_AUTHOR_NAME="Test",
        GIT_AUTHOR_EMAIL="test@example.invalid",
        GIT_COMMITTER_NAME="Test",
        GIT_COMMITTER_EMAIL="test@example.invalid",
    )
    res = subprocess.run(["git", *args], cwd=repo, env=env, text=True, capture_output=True, check=True)
    return res.stdout.strip()


def _write(repo: Path, rel: str, content: str) -> None:
    p = repo / rel
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text(content)


def _run_gate_check(repo: Path, *extra_args: str, status: int = 0) -> subprocess.CompletedProcess:
    decl = json.loads(GATE_CHECK.read_text())
    resolved = [str(ROOT / arg) if (ROOT / arg).is_file() else arg for arg in decl["command"]]
    resolved.extend(extra_args)
    with tempfile.TemporaryDirectory() as bindir:
        uvx = Path(bindir) / "uvx"
        uvx.write_text(FAKE_UVX)
        uvx.chmod(0o755)
        env = dict(os.environ, PATH=bindir + os.pathsep + os.environ["PATH"], FAKE_UVX_STATUS=str(status))
        return subprocess.run(resolved, cwd=repo, env=env, text=True, capture_output=True)


class GateCheckTest(unittest.TestCase):
    def test_gate_declaration_is_change_scoped_and_fast(self):
        decl = json.loads(GATE_CHECK.read_text())
        self.assertEqual(decl["id"], "vantage-docs")
        self.assertEqual(decl["scope"], "change")
        self.assertEqual(decl["tier"], "fast")
        self.assertEqual(decl["command"], ["python3", "scripts/vantage-docs-check.py"])
        for entry in ("docs/", "userguide/", ".vantage.toml", "scripts/vantage-check.sh", "scripts/vantage-docs-check.py"):
            self.assertIn(entry, decl["reads"])

    def test_gate_check_skips_uvx_when_no_markdown_changed(self):
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td) / "repo"
            repo.mkdir()
            _git(repo, "init", "-q")
            _write(repo, "docs/a.md", "# A\n")
            _git(repo, "add", ".")
            _git(repo, "commit", "-q", "-m", "base")
            base = _git(repo, "rev-parse", "HEAD")

            _write(repo, "cmd/main.go", "package main\n")
            _git(repo, "add", "cmd/main.go")
            _git(repo, "commit", "-q", "-m", "head")
            head = _git(repo, "rev-parse", "HEAD")

            res = _run_gate_check(repo, base, head)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertNotIn("fake vantage-check:", res.stdout)

    def test_gate_check_passes_only_changed_markdown_paths(self):
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td) / "repo"
            repo.mkdir()
            _git(repo, "init", "-q")
            _write(repo, "docs/unchanged.md", "# Unchanged\n")
            _write(repo, "docs/changed.md", "# Changed\n")
            _git(repo, "add", ".")
            _git(repo, "commit", "-q", "-m", "base")
            base = _git(repo, "rev-parse", "HEAD")

            _write(repo, "docs/changed.md", "# Changed v2\n")
            _write(repo, "vendor/ignored.md", "# Ignored\n")
            _git(repo, "add", ".")
            _git(repo, "commit", "-q", "-m", "head")
            head = _git(repo, "rev-parse", "HEAD")

            res = _run_gate_check(repo, base, head)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertIn("fake vantage-check: vantage-check@latest docs/changed.md", res.stdout)
            self.assertNotIn("docs/unchanged.md", res.stdout)
            self.assertNotIn("vendor/ignored.md", res.stdout)

    def test_gate_check_checks_all_targets_when_vantage_toml_changed(self):
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td) / "repo"
            repo.mkdir()
            _git(repo, "init", "-q")
            _write(repo, "docs/a.md", "# A\n")
            _write(repo, ".vantage.toml", "[check]\nstrict = false\n")
            _git(repo, "add", ".")
            _git(repo, "commit", "-q", "-m", "base")
            base = _git(repo, "rev-parse", "HEAD")

            _write(repo, ".vantage.toml", "[check]\nstrict = true\n")
            _git(repo, "add", ".vantage.toml")
            _git(repo, "commit", "-q", "-m", "head")
            head = _git(repo, "rev-parse", "HEAD")

            res = _run_gate_check(repo, base, head)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertIn("fake vantage-check: vantage-check@latest docs", res.stdout)

    def test_gate_check_passes_explicit_targets_without_diff_args(self):
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td) / "repo"
            repo.mkdir()
            for rel in ("docs/a.md", "userguide/b.md", "README.md", "CHANGELOG.md"):
                _write(repo, rel, "# Doc\n")

            res = _run_gate_check(repo)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertIn("fake vantage-check: vantage-check@latest docs userguide README.md CHANGELOG.md", res.stdout)

    def test_gate_check_propagates_vantage_check_failure(self):
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td) / "repo"
            repo.mkdir()
            _git(repo, "init", "-q")
            _write(repo, "docs/a.md", "# A\n")
            _git(repo, "add", ".")
            _git(repo, "commit", "-q", "-m", "base")
            base = _git(repo, "rev-parse", "HEAD")

            _write(repo, "docs/a.md", "# A v2\n")
            _git(repo, "add", "docs/a.md")
            _git(repo, "commit", "-q", "-m", "head")
            head = _git(repo, "rev-parse", "HEAD")

            res = _run_gate_check(repo, base, head, status=3)
            self.assertEqual(res.returncode, 3, res.stderr)


if __name__ == "__main__":
    unittest.main()
