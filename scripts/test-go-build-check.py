#!/usr/bin/env python3
"""Regression checks for tools/gate/checks/go-build.json (-trimpath, shared GOCACHE)."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
GO_BUILD_JSON = ROOT / "tools" / "gate" / "checks" / "go-build.json"

GO_MOD = "module example.invalid/app\n\ngo 1.21\n"
MAIN_GO = 'package main\n\nfunc main() { println("hi") }\n'


class GoBuildCheckTest(unittest.TestCase):
    def decl(self) -> dict:
        return json.loads(GO_BUILD_JSON.read_text())

    def test_declaration_fields(self):
        d = self.decl()
        self.assertEqual(d["id"], "go-build")
        self.assertEqual(d["label"], "Go binaries build cleanly")
        self.assertEqual(d["command"], ["go", "build", "-trimpath", "./cmd/..."])
        self.assertEqual(d["scope"], "tree")
        self.assertEqual(d["tier"], "fast")
        self.assertEqual(d["budget_ms"], 80000)
        self.assertEqual(
            d["reads"],
            ["cmd/", "internal/", "packs/", "go.mod", "go.sum", "vendor/"],
        )

    def test_gocache_reused_across_worktrees(self):
        cmd = self.decl()["command"]
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(os.path.realpath(td))
            cache = tmp / "gocache"
            cache.mkdir()
            env = dict(os.environ, GOCACHE=str(cache), GOWORK="off")
            env.pop("GOFLAGS", None)
            env["TMPDIR"] = str(tmp)
            outs = []
            for slot in ("slot-a", "slot-b"):
                wt = tmp / slot
                (wt / "cmd" / "app").mkdir(parents=True)
                (wt / "go.mod").write_text(GO_MOD)
                (wt / "cmd" / "app" / "main.go").write_text(MAIN_GO)
                res = subprocess.run(
                    [cmd[0], cmd[1], "-x", *cmd[2:]],
                    cwd=wt, env=env, text=True, capture_output=True,
                )
                self.assertEqual(res.returncode, 0, res.stderr)
                outs.append(res.stdout + res.stderr)
            compile_main = r"(?m)^.*/compile .*main\.go"
            self.assertRegex(outs[0], compile_main)
            self.assertNotRegex(outs[1], compile_main)


if __name__ == "__main__":
    unittest.main()
