package integration

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Install-MECHANISM tests: the two ways a pack can put a program in a jail, each
// exercised once, from bytes this repository chooses.
//
// They exist because the agent-install matrix was answering a question it could not
// answer honestly (docs/reference/agent-install-in-ci.md). Nine agent-CLI installs per run,
// eight of them the same npm code path with a different package string (fewer since codex
// and copilot flipped to their vendors' installers — OQ-PD13, OQ-NI1; the redundancy moved, it
// did not go away), every one resolving an unpinned `@latest` — so a green main could go red
// with no commit, and did:
// on 2026-08-20 codex's linux-arm64 tarball was published 37 minutes after the parent that
// `@latest` pointed at, and three tests went red for a defect in nobody's repository.
//
// The split these tests implement (docs/reference/agent-install-in-ci.md#the-every-push-mechanism-cells,
// #three-triggers-matched-to-three-causes): the every-push gate proves the
// MECHANISM from pinned bytes, and "do the six vendors' current releases still install?"
// moves to a weekly job plus a `packs/**`-triggered one, where a failure is caused by
// something a commit or a calendar can explain.
//
// Both fixtures are LOCAL (`file://`) packs, which matters twice over: a local pack's
// origin permits an `installerUrl` at all (config.PackEntry.MayGrantHostFiles is true for
// anything not fetched, so packload's HonoredInstalls grants it), and the pack tree is
// copied whole into /ctx/packs/<name>/ with exec bits preserved, so a pack can carry its
// own installer script.

// pinnedNpmPackage is the npm specimen for the mechanism cell, and every part of the
// choice is load-bearing:
//
//   - PINNED to an exact version, which is the whole point — `cowsay@1.6.0` is the same
//     bytes tomorrow, so this cell cannot go red without a commit.
//   - PURE JS, no platform optionalDependencies. The 2026-08-20 outage was a missing
//     per-arch tarball silently skipped by npm; a package with no such deps cannot express
//     that failure at all.
//   - SMALL (≈480 KiB unpacked) and long-stable (1.6.0 published 2024-01-26). A mechanism
//     test wants the smallest thing that exercises the path, not a 100 MB agent CLI.
//   - Its bin is NOT baked into the image. That is a real trap, and B2 sharpened it: the
//     generation-time collision check writes NO launcher for a name the image provides
//     (fzf is the documented case — see TestPackProgramDoesNotShadowABakedBinary), so a
//     fixture naming a baked binary would get no launcher at all and the test would pass
//     while installing nothing. Before B2 the same fixture failed the same way for a
//     different reason: the launcher was written and simply never reached.
const (
	pinnedNpmPackage = "cowsay@1.6.0"
	pinnedNpmBin     = "cowsay"
	pinnedNpmVersion = "1.6.0"
)

// TestPinnedNpmProgramInstallsTheDeclaredVersion is the npm mechanism cell.
//
// It asserts the thing the shipped packs cannot currently assert: that the version on disk
// is the version the repository DECLARED. A pack carrying no selector gets `@latest`
// appended (npmspec.go), so today's matrix can only assert "something installed" — which is
// why an upstream publish race read as a repo failure.
func TestPinnedNpmProgramInstallsTheDeclaredVersion(t *testing.T) {
	requireJail(t)

	pack := t.TempDir()
	manifest := `{
  "name": "pinned-npm-fixture",
  "description": "npm install mechanism, pinned",
  "contributes": [
    {"kind": "program", "bin": "` + pinnedNpmBin + `", "via": "npm", "package": "` + pinnedNpmPackage + `"}
  ]
}`
	if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := writeProject(t, `{}`)
	packHome(t, `{"packs": ["file://`+pack+`"]}`)

	// The installed version is read from node_modules rather than from a --version flag:
	// the flag is the package's business, the directory is npm's, and only the second is
	// evidence about what was INSTALLED.
	script := strings.Join([]string{
		`echo "=== RESOLVE ==="`,
		`command -v ` + pinnedNpmBin,
		`echo "=== RUN ==="`,
		pinnedNpmBin + ` mechanism`,
		`echo "=== VERSION ==="`,
		`jq -r .version "$NPM_CONFIG_PREFIX/lib/node_modules/` + pinnedNpmBin + `/package.json"`,
		`echo "=== PREPARED ==="`,
		`cat "$HOME/.cache/yolo-program-captures/` + pinnedNpmBin + `"`,
	}, "; ")

	r := runYolo(t, dir, script)
	if r.rc != 0 {
		t.Fatalf("pinned npm fixture failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}

	// Resolved through the LAUNCHER, not something already on PATH. Without this the test
	// would pass for a bin the image happens to bake, having installed nothing.
	if got := strings.TrimSpace(section(r.stdout, "=== RESOLVE ===", "=== RUN ===")); !strings.Contains(got, ".yolo/bin/launch") {
		t.Errorf("%s resolved to %q, want a path under ~/.yolo/bin/launch — a bin resolved "+
			"elsewhere means the launcher never ran and nothing was installed", pinnedNpmBin, got)
	}
	if got := section(r.stdout, "=== RUN ===", "=== VERSION ==="); !strings.Contains(got, "mechanism") {
		t.Errorf("the installed program did not run: %q", got)
	}
	if got := strings.TrimSpace(section(r.stdout, "=== VERSION ===", "=== PREPARED ===")); got != pinnedNpmVersion {
		t.Errorf("installed version = %q, want exactly %q — the DECLARATION must choose the "+
			"bytes, not the registry's `latest` dist-tag", got, pinnedNpmVersion)
	}
	// This public caller must consume prepared artifacts, not silently pass via
	// the legacy installer when the preparation or its production render is lost.
	identity := strings.TrimSpace(section(r.stdout, "=== PREPARED ===", ""))
	if raw, err := hex.DecodeString(identity); err != nil || len(raw) != 32 {
		t.Fatalf("public npm consumer did not materialize its exact prepared identity: %q", identity)
	}
}

// TestInstallerProgramRunsThePacksOwnScript is the `installer` (curl-piped) mechanism cell,
// and it is fully HERMETIC — no registry, no network at all.
//
// That is better than the retired design doc predicted: it assumed a pinned `installer` fixture
// would need "an installer URL the test controls" and worried about a local HTTP server;
// two shipped facts make the server unnecessary. The native launcher downloads with
// `curl -fsSL <url> -o <file>` before running it, and curl in the jail image supports the
// FILE protocol (verified 2026-08-21, curl 8.21.0). And a pack's tree is copied whole into
// /ctx/packs/<name>/, so the script can ride along inside the pack.
//
// So the mechanism yolo treats as its sharpest — packdecl calls installerUrl "a URL whose
// contents run as a shell script" — gets a test that reaches a real container while
// depending on nothing outside this repository. It is also the coverage docs/reference/agent-install-in-ci.md#two-install-mechanisms
// counted as thinnest: eight npm installs per run against one installer install, with `agy` having no
// cell at all.
func TestInstallerProgramRunsThePacksOwnScript(t *testing.T) {
	requireJail(t)

	const (
		packName = "local-installer-fixture"
		bin      = "yolo-fixture-tool"
		sentinel = "installer-mechanism-ok"
	)

	pack := t.TempDir()
	// The launcher's contract: an installer's job is to leave an executable at
	// $HOME/.local/bin/<bin>, which is the REAL_BIN the launcher then execs.
	//
	// It also records how it was run, for PS-D1 (docs/reference/provisioner-sets.md): the
	// launcher starts it through the jail's own `yolo internal no-terminal`, so it leads a
	// session of its own (no controlling terminal: its session id is its pid) and reads a
	// /dev/null stdin. The unit tier routes a stub yolo; this is the jail's real one.
	installer := `#!/bin/bash
set -euo pipefail
mkdir -p "$HOME/.local/bin"
printf 'stdin=%s session-leader=%s\n' "$(readlink /proc/$$/fd/0)" \
  "$([ "$(cut -d' ' -f6 /proc/$$/stat)" = "$$" ] && echo yes || echo no)" > "$HOME/.local/installer-run"
cat > "$HOME/.local/bin/` + bin + `" <<'TOOL'
#!/bin/bash
echo "` + sentinel + `"
TOOL
chmod +x "$HOME/.local/bin/` + bin + `"
`
	// 0644, and it stays 0644 now for the plain reason rather than the historical one: the
	// bit is POINTLESS here. The launcher curls the script to a temp file and runs
	// `bash <file>`, so an exec bit on the pack's copy is never consulted. (It used to be
	// 0644 because a pack could not stage an executable at all without the consumer's
	// `allow_exec`; that gate is gone, and this file would stage fine either way.)
	if err := os.WriteFile(filepath.Join(pack, "install.sh"), []byte(installer), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "name": "` + packName + `",
  "description": "native installer mechanism, from the pack's own tree",
  "contributes": [
    {"kind": "program", "bin": "` + bin + `", "via": "installer",
     "url": "file:///ctx/packs/` + packName + `/install.sh"}
  ]
}`
	if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := writeProject(t, `{}`)
	// The entry names itself EXPLICITLY, and that is required rather than tidy: a pack's
	// staged directory is named by defaultPackName, which takes the SOURCE URL's last path
	// segment and never reads the manifest's `name`. Under t.TempDir() that segment is a
	// counter, so the bare form staged this pack at /ctx/packs/001/ and the installerUrl
	// below pointed at a path that did not exist.
	packHome(t, `{"packs": [{"source": "file://`+pack+`", "name": "`+packName+`"}]}`)

	script := strings.Join([]string{
		`echo "=== RESOLVE ==="`,
		`command -v ` + bin,
		`echo "=== RUN ==="`,
		bin,
		`echo "=== HOW ==="`,
		`cat "$HOME/.local/installer-run"`,
	}, "; ")

	r := runYolo(t, dir, script)
	if r.rc != 0 {
		t.Fatalf("installer fixture failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}
	if got := strings.TrimSpace(section(r.stdout, "=== RESOLVE ===", "=== RUN ===")); !strings.Contains(got, ".yolo/bin/launch") {
		t.Errorf("%s resolved to %q, want a path under ~/.yolo/bin/launch", bin, got)
	}
	if got := section(r.stdout, "=== RUN ===", "=== HOW ==="); !strings.Contains(got, sentinel) {
		t.Errorf("the installed program did not run: %q", got)
	}
	how := section(r.stdout, "=== HOW ===", "")
	if !strings.Contains(how, "stdin=/dev/null") || !strings.Contains(how, "session-leader=yes") {
		t.Errorf("the installer must run in a session of its own with a /dev/null stdin "+
			"(PS-D1), got %q\nstderr: %s", how, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, "cannot detach") {
		t.Errorf("the jail's own yolo lacked the no-terminal verb, so the launcher fell back:\n%s%s",
			r.stdout, r.stderr)
	}
}

// TestAnUpdateVerbRunsDetachedUnderTheBoundInTheJail is the update half of the mechanism cell
// above (docs/reference/program-delivery/evergreen-and-updates.md, OQ-PD22): a program due its update runs the
// pack's declared verb through the jail's own `yolo internal no-terminal`, under the bound, in a
// session of its own with a /dev/null stdin. A verb run on the user's terminal under GNU
// timeout(1) is what hung `claude install` on 2026-10-01. The unit tier runs the verb through a
// stand-in yolo under a pty; this is the jail's real yolo, launcher and PATH, with no terminal,
// so what it pins is the route and the real binary's flags, not the SIGTTOU.
func TestAnUpdateVerbRunsDetachedUnderTheBoundInTheJail(t *testing.T) {
	requireJail(t)
	const (
		packName = "local-update-fixture"
		bin      = "yolo-update-fixture"
		sentinel = "update-fixture-ran"
	)
	pack := t.TempDir()
	// The installed tool's `self-update` records how it was run: its stdin, whether it leads a
	// session (its session id is its pid), and its parent's argv, which is the verb's.
	installer := `#!/bin/bash
set -euo pipefail
mkdir -p "$HOME/.local/bin"
cat > "$HOME/.local/bin/` + bin + `" <<'TOOL'
#!/bin/bash
if [ "${1:-}" = self-update ]; then
  printf 'stdin=%s session-leader=%s\n' "$(readlink /proc/$$/fd/0)" \
    "$([ "$(cut -d' ' -f6 /proc/$$/stat)" = "$$" ] && echo yes || echo no)" > "$HOME/.local/update-run"
  printf 'parent=%s\n' "$(tr '\0' ' ' < /proc/$PPID/cmdline)" >> "$HOME/.local/update-run"
  exit 0
fi
echo "` + sentinel + `"
TOOL
chmod +x "$HOME/.local/bin/` + bin + `"
`
	if err := os.WriteFile(filepath.Join(pack, "install.sh"), []byte(installer), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "name": "` + packName + `",
  "description": "native update-verb mechanism, from the pack's own tree",
  "contributes": [
    {"kind": "program", "bin": "` + bin + `", "via": "installer",
     "url": "file:///ctx/packs/` + packName + `/install.sh", "update": ["self-update"]}
  ]
}`
	if err := os.WriteFile(filepath.Join(pack, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := writeProject(t, `{}`)
	packHome(t, `{"packs": [{"source": "file://`+pack+`", "name": "`+packName+`"}]}`)

	// The check is once per jail start (docs/reference/launcher-update-per-jail-start.md): the first
	// run installs, and removing the check marker it may have claimed makes the second run, the
	// same start's first CHECK, the update. The boot's jail-start record is left alone, since a
	// launcher that finds none checks nothing.
	script := strings.Join([]string{
		bin,
		`rm -f "$HOME/.local/state/yolo/launch-checks/` + bin + `".*`,
		`echo "=== UPDATE ==="`,
		bin,
		`echo "=== HOW ==="`,
		`cat "$HOME/.local/update-run"`,
	}, "; ")
	r := runYolo(t, dir, script)
	if r.rc != 0 {
		t.Fatalf("update fixture failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}
	if got := section(r.stdout, "=== UPDATE ===", "=== HOW ==="); !strings.Contains(got, sentinel) {
		t.Errorf("the program did not run after its update: %q\nstderr: %s", got, r.stderr)
	}
	if !strings.Contains(r.stderr, "Updating "+bin+"...") {
		t.Errorf("the second run did not update:\n%s", r.stderr)
	}
	how := section(r.stdout, "=== HOW ===", "")
	for _, want := range []string{"stdin=/dev/null", "session-leader=yes", "internal no-terminal",
		"--timeout=60", "--kill-after=5", "self-update"} {
		if !strings.Contains(how, want) {
			t.Errorf("the update verb must run detached, under the bound (want %q), got %q\nstderr: %s",
				want, how, r.stderr)
		}
	}
	if strings.Contains(r.stdout+r.stderr, "cannot detach") {
		t.Errorf("the jail's own yolo lacked the bounded no-terminal verb, so the launcher fell back:\n%s%s",
			r.stdout, r.stderr)
	}
}
