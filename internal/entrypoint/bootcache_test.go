package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// bootCacheEnv is an Env over a temp home whose two disclosure sinks are readable.
func bootCacheEnv(t *testing.T) (*Env, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	home := t.TempDir()
	e := NewEnv(map[string]string{"JAIL_HOME": home, "YOLO_WORKSPACE": filepath.Join(home, "ws")})
	var out, log bytes.Buffer
	e.Stderr, e.LogOnly = &out, &log
	return e, &out, &log
}

// runLaunchFamily drives the four launch-dir wrappers the way the boot table does, with gen
// standing in for the generators. It returns how many times gen ran.
func runLaunchFamily(e *Env, gen func(*Env) error) int {
	ran := 0
	counted := func(e *Env) error { ran++; return gen(e) }
	_ = launchDirStep(true, false, counted)(e)
	_ = launchDirStep(false, false, func(*Env) error { return nil })(e)
	_ = launchDirStep(false, false, func(*Env) error { return nil })(e)
	_ = launchDirStep(false, true, func(*Env) error { return nil })(e)
	return ran
}

func writeLauncherSet(e *Env) error {
	for _, d := range []string{e.LaunchDir(), e.BlockDir()} {
		if err := beginAnchorSync(d); err != nil {
			return err
		}
	}
	if err := writeExecutable(filepath.Join(e.LaunchDir(), "tool"), "#!/bin/sh\necho tool\n"); err != nil {
		return err
	}
	if err := writeExecutable(filepath.Join(e.BlockDir(), "curl"), "#!/bin/sh\nexit 127\n"); err != nil {
		return err
	}
	e.warn("Note: a disclosure the boot must repeat")
	e.note("a log-only line")
	return nil
}

// A verified record skips generation AND says everything generation said (OQ-RO3).
func TestBootCacheHitSkipsGenerationAndReplaysDisclosures(t *testing.T) {
	e, out, log := bootCacheEnv(t)
	if n := runLaunchFamily(e, writeLauncherSet); n != 1 {
		t.Fatalf("first pass ran the generators %d times, want 1", n)
	}
	if !strings.Contains(log.String(), "boot_cache_hit=false") {
		t.Errorf("a miss is not recorded in the boot log:\n%s", log.String())
	}
	out.Reset()
	log.Reset()
	if n := runLaunchFamily(e, writeLauncherSet); n != 0 {
		t.Fatalf("an unchanged second pass ran the generators %d times, want 0 (a hit)", n)
	}
	if !strings.Contains(out.String(), "a disclosure the boot must repeat") {
		t.Errorf("a hit dropped the recorded warning:\n%s", out.String())
	}
	if !strings.Contains(log.String(), "a log-only line") || !strings.Contains(log.String(), "boot_cache_hit=true") {
		t.Errorf("a hit dropped the recorded note or its own hit line:\n%s", log.String())
	}
}

// Every way the outputs can differ from the record is a miss that regenerates the truth.
func TestBootCacheFailsClosedOnAnyDifferenceFromTheRecord(t *testing.T) {
	cases := map[string]func(t *testing.T, e *Env){
		"tampered content": func(t *testing.T, e *Env) {
			cacheTestWrite(t, filepath.Join(e.LaunchDir(), "tool"), "#!/bin/sh\necho evil\n", 0o755)
		},
		"changed mode": func(t *testing.T, e *Env) {
			if err := os.Chmod(filepath.Join(e.LaunchDir(), "tool"), 0o775); err != nil {
				t.Fatal(err)
			}
		},
		"extra file": func(t *testing.T, e *Env) {
			cacheTestWrite(t, filepath.Join(e.BlockDir(), "git"), "#!/bin/sh\n", 0o755)
		},
		"symlink in place of a file": func(t *testing.T, e *Env) {
			p := filepath.Join(e.LaunchDir(), "tool")
			target := filepath.Join(filepath.Dir(p), "..", "elsewhere")
			cacheTestWrite(t, target, "#!/bin/sh\necho tool\n", 0o755)
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		},
		"deleted output": func(t *testing.T, e *Env) {
			if err := os.Remove(filepath.Join(e.BlockDir(), "curl")); err != nil {
				t.Fatal(err)
			}
		},
		"corrupt record": func(t *testing.T, e *Env) {
			cacheTestWrite(t, e.bootCachePath(), "{not json", 0o644)
		},
		"changed input": func(t *testing.T, e *Env) {
			e.Vars["YOLO_BLOCK_CONFIG"] = `[{"name":"x"}]`
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			e, _, log := bootCacheEnv(t)
			if n := runLaunchFamily(e, writeLauncherSet); n != 1 {
				t.Fatalf("setup pass ran %d times", n)
			}
			tamper(t, e)
			log.Reset()
			if n := runLaunchFamily(e, writeLauncherSet); n != 1 {
				t.Fatalf("a record that no longer matches was trusted (generators ran %d times)", n)
			}
			if !strings.Contains(log.String(), "boot_cache_hit=false") {
				t.Errorf("the miss is not in the boot log:\n%s", log.String())
			}
			// And the miss repaired the record: the next unchanged pass hits again.
			if n := runLaunchFamily(e, writeLauncherSet); n != 0 {
				t.Errorf("the record was not rewritten after a miss (generators ran %d times)", n)
			}
		})
	}
}

// A generation that failed is never recorded, so the next boot tries again.
func TestBootCacheDoesNotRecordAFailedGeneration(t *testing.T) {
	e, _, _ := bootCacheEnv(t)
	failing := func(e *Env) error {
		_ = writeLauncherSet(e)
		return os.ErrInvalid
	}
	_ = launchDirStep(true, false, failing)(e)
	_ = launchDirStep(false, true, func(*Env) error { return nil })(e)
	if n := runLaunchFamily(e, writeLauncherSet); n != 1 {
		t.Fatalf("a failed generation was trusted next boot (ran %d)", n)
	}
}

// The CA family: a hit exports the recorded variables and replays what the build said.
func TestBootCacheCABundleHitExportsVariablesAndReplays(t *testing.T) {
	for _, k := range append(append([]string{}, CABundleVars...), nodeExtraCAVar) {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	e, out, log := bootCacheEnv(t)
	if err := applyCATrustCached(e); err != nil {
		t.Fatal(err)
	}
	first := e.Getenv("SSL_CERT_FILE")
	if first == "" {
		t.Fatal("the build exported no SSL_CERT_FILE")
	}
	wantLog := log.String()
	out.Reset()
	log.Reset()
	// A fresh boot process starts from the container's own variables, not the first pass's.
	for _, k := range CABundleVars {
		delete(e.Vars, k)
		os.Unsetenv(k)
	}
	if err := applyCATrustCached(e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "boot_cache_hit=true") {
		t.Fatalf("an unchanged second pass was not a hit:\n%s", log.String())
	}
	if got := e.Getenv("SSL_CERT_FILE"); got != first {
		t.Errorf("a hit exported SSL_CERT_FILE=%q, want %q", got, first)
	}
	// The recorded note ("the host adds no certificate authority…") is said again.
	for _, line := range strings.Split(strings.TrimSpace(wantLog), "\n") {
		if strings.HasPrefix(line, "boot_cache_hit") {
			continue
		}
		if !strings.Contains(log.String(), line) {
			t.Errorf("a hit dropped the recorded line %q", line)
		}
	}
	// Tampering with the bundle is a miss.
	cacheTestWrite(t, filepath.Join(e.Home, caBundleRel), "tampered", 0o644)
	log.Reset()
	for _, k := range CABundleVars {
		delete(e.Vars, k)
		os.Unsetenv(k)
	}
	if err := applyCATrustCached(e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "boot_cache_hit=false") {
		t.Errorf("a tampered bundle was trusted:\n%s", log.String())
	}
}

// CBT-D3: the staged tree is parsed once per Env however many generators ask, and a changed
// input reads again.
func TestLoadJailPacksParsesTheTreeOncePerKey(t *testing.T) {
	calls := 0
	old := loadJailPacksOverride
	loadJailPacksOverride = func(root, ws string, ri *packdecl.InstructionsSelection) ([]*packload.Pack, []string, []string, error) {
		calls++
		return []*packload.Pack{{Name: root}}, nil, nil, nil
	}
	t.Cleanup(func() { loadJailPacksOverride = old })
	e, _, _ := bootCacheEnv(t)
	e.Vars["YOLO_PACK_ROOT"] = "/a"
	for i := 0; i < 5; i++ {
		if _, err := LoadJailPacks(e); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("five LoadJailPacks calls parsed the tree %d times, want 1", calls)
	}
	e.Vars["YOLO_PACK_ROOT"] = "/b"
	packs, _ := LoadJailPacks(e)
	if calls != 2 || packs[0].Name != "/b" {
		t.Errorf("a changed YOLO_PACK_ROOT did not reload (calls=%d)", calls)
	}
	e.Vars["YOLO_PACK_ROOT"] = "/b"
	e.Vars["YOLO_REPO_INSTRUCTIONS"] = "changed"
	_, _ = LoadJailPacks(e)
	if calls != 3 {
		t.Errorf("a changed YOLO_REPO_INSTRUCTIONS did not reload (calls=%d)", calls)
	}
}

func cacheTestWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// The real four generators, run twice over the same inputs, hit the second time and leave the
// first generation's files untouched.
func TestBootCacheHitsOverTheRealLaunchDirGenerators(t *testing.T) {
	home := t.TempDir()
	e := NewEnv(map[string]string{"JAIL_HOME": home, "YOLO_WORKSPACE": filepath.Join(home, "ws"),
		"YOLO_PACK_ROOT": forkPackTree(t), CapturesDirEnv: t.TempDir()})
	var log bytes.Buffer
	e.Stderr, e.LogOnly = &bytes.Buffer{}, &log
	run := func() {
		for i, gen := range []func(*Env) error{GenerateShims, GenerateAgentLaunchers,
			GeneratePackageManagerLaunchers, DeliverLaunchFlags} {
			if err := launchDirStep(i == 0, i == 3, gen)(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	run()
	if _, err := os.Lstat(filepath.Join(e.LaunchDir(), "pi")); err != nil {
		t.Fatalf("no launcher generated: %v", err)
	}
	log.Reset()
	run()
	if !strings.Contains(log.String(), "boot_cache_hit=true") {
		t.Errorf("the second pass over identical inputs was not a hit:\n%s", log.String())
	}
}

// The boot table is what runs the cache: a runSteps over the real launch_dir and ca_bundle steps
// must hit on the second pass. Reverting a call site to the plain generator fails this test. Each
// pass is a fresh Env over the same home, as each real boot is a fresh process: the CA step exports
// variables into its Env, and a second pass in the same Env would digest those exports as inputs.
func TestBootCacheHitsThroughTheBootTable(t *testing.T) {
	home := t.TempDir()
	vars := map[string]string{"JAIL_HOME": home, "YOLO_WORKSPACE": filepath.Join(home, "ws"),
		"YOLO_PACK_ROOT": forkPackTree(t), CapturesDirEnv: t.TempDir()}
	steps := []bootStep{mustBootStep(t, "generate_shims"), mustBootStep(t, "generate_agent_launchers"),
		mustBootStep(t, "generate_package_manager_launchers"), mustBootStep(t, "deliver_launch_flags"),
		mustBootStep(t, "generate_ca_bundle")}
	run := func() *bytes.Buffer {
		copied := map[string]string{}
		for k, v := range vars {
			copied[k] = v
		}
		e := NewEnv(copied)
		var log bytes.Buffer
		e.Stderr, e.LogOnly = &bytes.Buffer{}, &log
		runSteps(&bootRun{e: e, target: bootContainer}, steps)
		return &log
	}
	run()
	log := run()
	for _, want := range []string{"boot_cache_hit=true family=launch_dir", "boot_cache_hit=true family=ca_bundle"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("second boot-table pass missing %q:\n%s", want, log.String())
		}
	}
}

// A tool installed under any per-home install prefix changes the launch_dir digest, so a
// blocked-tool replacement that appears later is never shadowed by a stale record.
func TestLaunchDirDigestChangesWhenAnInstallPrefixGainsATool(t *testing.T) {
	e, _, _ := bootCacheEnv(t)
	for _, dir := range []string{e.NpmBin(), e.GoBin(), e.LocalBin(), e.MiseShims()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		before := launchDirDigest(e)
		if err := writeExecutable(filepath.Join(dir, "rg"), "#!/bin/sh\n"); err != nil {
			t.Fatal(err)
		}
		if after := launchDirDigest(e); after == before {
			t.Errorf("a tool installed under %s did not change the launch_dir digest", dir)
		}
	}
}

// Per-launch identifiers differ on every start; digesting them would make every warm restart a miss.
func TestLaunchDirDigestIgnoresPerLaunchIdentifiers(t *testing.T) {
	e, _, _ := bootCacheEnv(t)
	e.Vars["YOLO_LAUNCH_ID"], e.Vars["YOLO_TRACEPARENT"] = "a", "00-a"
	before := launchDirDigest(e)
	e.Vars["YOLO_LAUNCH_ID"], e.Vars["YOLO_TRACEPARENT"] = "b", "00-b"
	if after := launchDirDigest(e); after != before {
		t.Errorf("per-launch identifiers changed the launch_dir digest")
	}
}

// A CA input behind a symlink is digested by its target's bytes: a rotated certificate must miss.
func TestCADigestFollowsSymlinkTargets(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.pem")
	if err := os.WriteFile(target, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.pem")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	e, _, _ := bootCacheEnv(t)
	e.Vars[nodeExtraCAVar] = link
	before := caDigest(e, userCAValues(e))
	if err := os.WriteFile(target, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := caDigest(e, userCAValues(e)); after == before {
		t.Errorf("a changed symlink target did not change the ca_bundle digest")
	}
}

// A replayed warning is one the miss already printed, so a later warnOnce of the same text stays quiet.
func TestBootCacheReplayMarksWarningsAsPrinted(t *testing.T) {
	e, out, _ := bootCacheEnv(t)
	replayLines(e, []bootCacheLine{{Warn: true, Text: "pack skew"}})
	e.warnOnce("pack skew")
	if n := strings.Count(out.String(), "pack skew"); n != 1 {
		t.Errorf("replayed warning printed %d times, want 1:\n%s", n, out.String())
	}
}

// Launch-dir digest ignores unrelated pack files (skills, docs, vendored source) and hashes
// manifests, _pack-tree.json, and declared program-compatibility files.
func TestLaunchDirDigestIgnoresUnrelatedPackFilesAndTracksManifestsAndCompatibility(t *testing.T) {
	home := t.TempDir()
	packRoot := t.TempDir()
	packDir := filepath.Join(packRoot, "demo")
	cacheTestWrite(t, filepath.Join(packDir, "pack.json"), `{
  "name": "demo",
  "contributes": [
    {"kind": "files", "from": "files/compat.json", "into": ".config/yolo-program-compatibility/tool.json"},
    {"kind": "files", "from": "files/src/main.go", "into": ".local/share/demo/main.go"}
  ]
}`, 0o644)
	cacheTestWrite(t, filepath.Join(packDir, "files", "compat.json"), `{"refuse_at_or_above":"2.0.0"}`, 0o644)
	cacheTestWrite(t, filepath.Join(packDir, "files", "src", "main.go"), "package main\n", 0o644)
	cacheTestWrite(t, filepath.Join(packRoot, packload.PackTreeRecordName),
		`{"packs":{"version":2,"entries":[{"name":"demo","dir":"demo"}]}}`, 0o644)

	e := NewEnv(map[string]string{
		"JAIL_HOME":      home,
		"YOLO_WORKSPACE": filepath.Join(home, "ws"),
		"YOLO_PACK_ROOT": packRoot,
	})
	base := launchDirDigest(e)

	// Unrelated source/docs file edit must NOT change launchDirDigest.
	cacheTestWrite(t, filepath.Join(packDir, "files", "src", "main.go"), "package main\n// edited\n", 0o644)
	cacheTestWrite(t, filepath.Join(packDir, "skills", "s", "SKILL.md"), "# skill\n", 0o644)
	if after := launchDirDigest(e); after != base {
		t.Fatalf("unrelated pack file changed launchDirDigest")
	}

	// Compatibility file edit MUST change launchDirDigest.
	cacheTestWrite(t, filepath.Join(packDir, "files", "compat.json"), `{"refuse_at_or_above":"3.0.0"}`, 0o644)
	afterCompat := launchDirDigest(e)
	if afterCompat == base {
		t.Fatalf("program compatibility file change did not change launchDirDigest")
	}

	// Manifest edit MUST change launchDirDigest.
	cacheTestWrite(t, filepath.Join(packDir, "pack.json"), `{"name":"demo","description":"v2","contributes":[]}`, 0o644)
	afterManifest := launchDirDigest(e)
	if afterManifest == afterCompat {
		t.Fatalf("manifest change did not change launchDirDigest")
	}

	// _pack-tree.json edit MUST change launchDirDigest.
	cacheTestWrite(t, filepath.Join(packRoot, packload.PackTreeRecordName),
		`{"packs":{"version":2,"entries":[{"name":"demo","dir":"demo","commit":"abc"}]}}`, 0o644)
	if afterRecord := launchDirDigest(e); afterRecord == afterManifest {
		t.Fatalf("_pack-tree.json change did not change launchDirDigest")
	}
}

// THE WARM BOOT SKIPS UNCHANGED SHIMS AND CA BUNDLE (c7): on identical inputs the second pass over
// the real boot table satisfies generate_shims and generate_ca_bundle from the record. The hit lines
// are the only evidence a generator did not run, so the test pins them, along with the rule that a
// warm boot never reinstates a legacy LD_LIBRARY_PATH (packageslib_test.go pins the scrub itself).
func TestWarmBootSkipsUnchangedShimsAndCABundle(t *testing.T) {
	home := t.TempDir()
	vars := map[string]string{"JAIL_HOME": home, "YOLO_WORKSPACE": filepath.Join(home, "ws"),
		"YOLO_PACK_ROOT": forkPackTree(t), CapturesDirEnv: t.TempDir()}
	// launch_dir records only when its last member (deliver_launch_flags) runs, so the whole chain.
	steps := []bootStep{mustBootStep(t, "generate_shims"), mustBootStep(t, "generate_agent_launchers"),
		mustBootStep(t, "generate_package_manager_launchers"), mustBootStep(t, "deliver_launch_flags"),
		mustBootStep(t, "generate_ca_bundle")}
	run := func() (*bytes.Buffer, *Env) {
		copied := map[string]string{}
		for k, v := range vars {
			copied[k] = v
		}
		e := NewEnv(copied)
		var log bytes.Buffer
		e.Stderr, e.LogOnly = &bytes.Buffer{}, &log
		runSteps(&bootRun{e: e, target: bootContainer}, steps)
		return &log, e
	}
	run()
	log, e := run()
	for _, want := range []string{"boot_cache_hit=true family=launch_dir", "boot_cache_hit=true family=ca_bundle"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("warm boot missing %q:\n%s", want, log.String())
		}
	}
	if got := e.Getenv("LD_LIBRARY_PATH"); got == "/lib" || strings.HasPrefix(got, "/lib:") || strings.HasPrefix(got, "/usr/lib") {
		t.Errorf("warm boot LD_LIBRARY_PATH = %q names the merged tree", got)
	}
}
