package run

import (
	"os"
	"path/filepath"
)

const (
	cacheDirTagFilename = "CACHEDIR.TAG"
	cacheDirTagContent  = "Signature: 8a477f597d28d172789f06886806bc55\n" +
		"# This file is a cache directory tag created by yolo-jail.\n" +
		"# For information about cache directory tags, see https://bford.info/cachedir/\n"
)

// regeneratableSetupHomeDirs are home-relative directories under
// `<workspace>/.yolo/setups/<setup>/home/` whose contents are regeneratable
// caches, installed pack/npm/go artifacts, or scratch state rather than
// irreplaceable user/session data.
var regeneratableSetupHomeDirs = []string{
	".npm-global",
	".local/lib",
	".local/share/yolo-jail",
	".local/share/pnpm",
	".local/share/uv",
	".local/share/Trash",
	".cache",
	"go/pkg",
}

// ensureCacheDirTag writes a standard CACHEDIR.TAG marker inside relDir under
// ws if relDir already exists as a real directory (not a symlink). Best-effort:
// never creates relDir itself and never fails a launch.
func ensureCacheDirTag(ws *os.Root, relDir string) {
	if ws == nil || relDir == "" {
		return
	}
	fi, err := ws.Lstat(relDir)
	if err != nil || !fi.IsDir() {
		return
	}
	tagRel := filepath.Join(relDir, cacheDirTagFilename)
	if _, err := ws.Lstat(tagRel); err == nil {
		return
	}
	f, err := ws.OpenFile(tagRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(cacheDirTagContent)
	_ = f.Close()
}

// tagRegeneratableSetupCacheDirs marks existing regeneratable directories under
// wsState with CACHEDIR.TAG so host backup tools using `--exclude-caches` skip
// them while preserving agent sessions and logins.
func tagRegeneratableSetupCacheDirs(ws *os.Root, rt string) {
	for _, homeRel := range regeneratableSetupHomeDirs {
		ensureCacheDirTag(ws, wsStateHomeRel(rt, homeRel))
	}
	ensureCacheDirTag(ws, "venv-shadows")
}
