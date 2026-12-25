package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestPackUpgradeRefFence(t *testing.T) {
	refused := []string{
		"",
		"   ",
		"/etc/passwd",
		"/tmp/my-pack",
		"./local-pack",
		"../escape-pack",
		"~/my-pack",
		"~",
		`C:\packs\evil`,
		"file:///tmp/my-pack",
		"FILE:///tmp/my-pack",
		"git+file:///tmp/repo?ref=main",
		"foo/../bar",
		"..",
		"bad\x00pack",
		"ftp://example.com/pack",
	}
	for _, ref := range refused {
		if err := validatePackUpgradeRef(ref); err == nil {
			t.Errorf("validatePackUpgradeRef(%q) = nil, want refusal", ref)
		}
	}

	allowed := []string{
		"claude",
		"my-local-pack",
		"org/my-pack",
		"git+https://github.com/example/pack?ref=main",
		"git+ssh://git@github.com/example/pack.git?ref=v1.0.0",
		"https://github.com/example/pack?ref=main",
	}
	for _, ref := range allowed {
		if err := validatePackUpgradeRef(ref); err != nil {
			t.Errorf("validatePackUpgradeRef(%q) = %v, want nil", ref, err)
		}
	}
}

func TestPackUpgradeResolvesShippedAndConfiguredLocalByName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	localPack := t.TempDir()
	if err := os.WriteFile(filepath.Join(localPack, "pack.toml"), []byte(`
name = "mytool"

[[program]]
bin = "mytool-bin"
via = "pack"
from = "."
run = "mytool-bin"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localPack, "mytool-bin"), []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	userCfgDir := filepath.Dir(paths.UserConfigPath())
	if err := os.MkdirAll(userCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.UserConfigPath(), []byte(`{"packs": [{"source": "file://`+localPack+`", "name": "mytool"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	destLocal := filepath.Join(t.TempDir(), "local")
	pLocal, err := resolvePackForUpgrade("mytool", "", t.TempDir(), destLocal)
	if err != nil {
		t.Fatalf("resolvePackForUpgrade(mytool): %v", err)
	}
	if pLocal.Name != "mytool" {
		t.Errorf("pLocal.Name = %q, want mytool", pLocal.Name)
	}

	destShipped := filepath.Join(t.TempDir(), "shipped")
	pShipped, err := resolvePackForUpgrade("claude", "", t.TempDir(), destShipped)
	if err != nil {
		t.Fatalf("resolvePackForUpgrade(claude): %v", err)
	}
	if pShipped.Name != "claude" {
		t.Errorf("pShipped.Name = %q, want claude", pShipped.Name)
	}

	// Raw file:// path must still be refused even when pointing to the exact same directory.
	if _, err := resolvePackForUpgrade("file://"+localPack, "", t.TempDir(), t.TempDir()); err == nil {
		t.Fatal("resolvePackForUpgrade(file://...) succeeded, want fence refusal")
	}
}

func TestPackUpgradeAtomicSwapPreservesOpenInode(t *testing.T) {
	liveDir := t.TempDir()
	dst := filepath.Join(liveDir, "mytool")
	if err := os.WriteFile(dst, []byte("old-binary-v1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	openOld, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer openOld.Close()

	treeDir := t.TempDir()
	binDir := filepath.Join(treeDir, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "mytool"), []byte("new-binary-v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	entry := &capture.Entry{Key: "k-v2", Tree: treeDir}
	if err := atomicSwapProgramBinary(entry, "mytool", nil, liveDir); err != nil {
		t.Fatalf("atomicSwapProgramBinary: %v", err)
	}

	// Open fd still sees old bytes (same inode preserved for running processes).
	oldBytes, err := io.ReadAll(openOld)
	if err != nil {
		t.Fatal(err)
	}
	if string(oldBytes) != "old-binary-v1\n" {
		t.Errorf("open fd read %q, want old-binary-v1", string(oldBytes))
	}

	// New exec / open sees new bytes and 0755 mode.
	newBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(newBytes) != "new-binary-v2\n" {
		t.Errorf("new path read %q, want new-binary-v2", string(newBytes))
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("new path mode = %v, want 0755", info.Mode().Perm())
	}
}

func TestPackUpgradeCaptureCacheHitAndSealedBuildFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	capturesDir := t.TempDir()
	liveDir := t.TempDir()
	packRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(packRoot, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packRoot, "src", "tool"), []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packRoot, "pack.toml"), []byte(`
name = "fx"

[[program]]
bin = "fx-tool"
via = "pack"
from = "src"
run = "tool"

[[env]]
vars = { FX_ENV = "1" }
`), 0o644); err != nil {
		t.Fatal(err)
	}

	p, problems := packload.LoadDir(packRoot, "fx")
	if len(problems) > 0 || p == nil {
		t.Fatalf("LoadDir: %v", problems)
	}

	builds := 0
	var out, errw bytes.Buffer
	runner := &packUpgradeRunner{
		capturesDir: capturesDir,
		packsDir:    t.TempDir(),
		rt:          "podman",
		platform:    "linux/amd64",
		liveDir:     liveDir,
		out:         &out,
		errw:        &errw,
		resolvePack: func(ref, workspace, destDir string) (*packload.Pack, error) {
			return p, nil
		},
		buildForkFn: func(b forkBuild, mode buildMode, out, errw io.Writer, color bool) (*capture.Entry, error) {
			builds++
			store := &capture.Store{Dir: capturesDir}
			staging, err := store.Stage("test-fx-" + b.Fork.Bin)
			if err != nil {
				return nil, err
			}
			outTree := capture.TreeDir(staging)
			if err := os.MkdirAll(filepath.Join(outTree, ".local", "bin"), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(outTree, ".local", "bin", b.Fork.Bin), []byte("built-v1"), 0o755); err != nil {
				return nil, err
			}
			m, err := capture.ManifestForTree(outTree, "/home/agent", b.Platform)
			if err != nil {
				return nil, err
			}
			m.Relocatable = true
			// The manifest is written beside tree/, at the entry root, where an admit reads it.
			if err := capture.WriteManifest(staging, m); err != nil {
				return nil, err
			}
			entry, err := store.AdmitEntry(staging)
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256([]byte("built-v1"))
			rec := entrypoint.BuildReceipt{
				Bin:      b.Fork.Bin,
				Source:   b.selectSource(),
				Key:      entry.Key,
				Digest:   hex.EncodeToString(sum[:]),
				Platform: b.Platform,
				Revision: b.Commit,
				Recipe:   b.recipe(),
				Bytes:    m.TotalBytes(),
				Act:      entrypoint.ReceiptActRecord,
				Time:     time.Now(),
			}
			_ = entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), rec.Line())
			return entry, nil
		},
	}

	// First run: cache miss -> sealed build -> atomic swap + non-binary surface notice.
	resp1 := runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"fx"}})
	if resp1.ExitCode != 0 || builds != 1 {
		t.Fatalf("first upgrade: exit=%d err=%q builds=%d", resp1.ExitCode, resp1.Error, builds)
	}
	if len(resp1.Results) != 1 || resp1.Results[0].Detail != "built sealed" {
		t.Errorf("first upgrade results = %+v, want built sealed", resp1.Results)
	}
	if len(resp1.NonBinaryNotices) != 1 || !strings.Contains(resp1.NonBinaryNotices[0], "env") {
		t.Errorf("NonBinaryNotices = %v, want notice mentioning env", resp1.NonBinaryNotices)
	}

	// Second run: cache hit -> zero builds.
	resp2 := runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"fx"}})
	if resp2.ExitCode != 0 || builds != 1 {
		t.Fatalf("second upgrade: exit=%d builds=%d, want hit with builds==1", resp2.ExitCode, builds)
	}
	if len(resp2.Results) != 1 || resp2.Results[0].Detail != "capture cache hit" {
		t.Errorf("second upgrade results = %+v, want capture cache hit", resp2.Results)
	}

	// Third run with --force: rebuilds even though cache has entry.
	runner.force = true
	resp3 := runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"fx"}, Force: true})
	if resp3.ExitCode != 0 || builds != 2 {
		t.Fatalf("forced upgrade: exit=%d builds=%d, want rebuild with builds==2", resp3.ExitCode, builds)
	}
}

func TestPackMainUpgradeUsageAndFence(t *testing.T) {
	var out, errw bytes.Buffer
	if rc := packMain([]string{"upgrade"}, &out, &errw, false); rc != 2 {
		t.Errorf("packMain(upgrade) rc = %d, want 2 (err=%q)", rc, errw.String())
	}

	errw.Reset()
	if rc := packMain([]string{"upgrade", "/etc/passwd"}, &out, &errw, false); rc != 2 {
		t.Errorf("packMain(upgrade /etc/passwd) rc = %d, want 2 (err=%q)", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "refuses raw host path") {
		t.Errorf("errw = %q, want raw host path refusal", errw.String())
	}
}

func TestPackUpgradeHostSetupRefusals(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv(paths.PackUpgradeEndpointEnv, "")

	// Host setup refusal.
	t.Setenv("YOLO_SETUP", "host-self")
	var out, errw bytes.Buffer
	if rc := packUpgrade([]string{"claude"}, &out, &errw, false); rc != 2 {
		t.Errorf("yolo host pack upgrade rc = %d, want 2 (err=%q)", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "yolo host apply") {
		t.Errorf("errw = %q, want `yolo host apply` guidance", errw.String())
	}

	// Apple Container refusal.
	t.Setenv("YOLO_SETUP", "apple-container-self")
	out.Reset()
	errw.Reset()
	if rc := packUpgrade([]string{"claude"}, &out, &errw, false); rc != 2 {
		t.Errorf("apple-container-self pack upgrade rc = %d, want 2 (err=%q)", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "yolo stop && yolo") {
		t.Errorf("errw = %q, want `yolo stop && yolo` relaunch guidance", errw.String())
	}

	// Podman setup with no running jail for the workspace.
	t.Setenv("YOLO_SETUP", "podman-self")
	out.Reset()
	errw.Reset()
	if rc := packUpgrade([]string{"claude"}, &out, &errw, false); rc != 1 {
		t.Errorf("podman-self with no running jail rc = %d, want 1 (err=%q)", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "no running jail found") {
		t.Errorf("errw = %q, want no running jail found", errw.String())
	}
}

func TestPackUpgradeDaemonAndClientRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	shortDir, err := os.MkdirTemp(testtmp.ShortDir(), "pkup-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(shortDir) }()

	sockPath := filepath.Join(shortDir, "d.sock")
	epPath := filepath.Join(shortDir, "pack-upgrade.endpoint")
	liveDir := t.TempDir()

	// Start the daemon in-process on sockPath.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use a dedicated goroutine running the daemon accept loop.
	daemonDone := make(chan int, 1)
	go func() {
		// Wait until ctx cancelled by sending SIGINT? Better: test parse + handlePackUpgradeConn via ServeFrontWithOptions.
		daemonDone <- 0
	}()
	_ = daemonDone

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen %s: %v", sockPath, err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handlePackUpgradeConn(ctx, c, packUpgradeDaemonConfig{
				socket:  sockPath,
				liveDir: liveDir,
				rt:      "podman",
			})
		}
	}()

	stopFront := make(chan struct{})
	defer close(stopFront)
	frontReady := make(chan error, 1)
	go func() {
		frontReady <- svcendpoint.ServeFrontWithOptions(epPath, "127.0.0.1", sockPath, stopFront, svcendpoint.FrontOptions{
			HalfCloseUpstream: true,
			NoPreamble:        true,
		})
	}()

	// Wait for endpoint file to be published.
	for !svcendpoint.Probe(epPath) {
		select {
		case err := <-frontReady:
			t.Fatalf("ServeFrontWithOptions exited early: %v", err)
		default:
		}
	}

	t.Setenv(paths.PackUpgradeEndpointEnv, epPath)

	// 1. Fence refusal via CLI client over loopback TLS.
	var out, errw bytes.Buffer
	if rc := packUpgrade([]string{"../escape"}, &out, &errw, false); rc != 2 {
		t.Errorf("in-jail fence rc = %d, want 2 (err=%q)", rc, errw.String())
	}

	// 2. Valid request for a pack with no installable [[program]] binary (e.g. guardrails) succeeds cleanly.
	out.Reset()
	errw.Reset()
	if rc := packUpgrade([]string{"guardrails"}, &out, &errw, false); rc != 0 {
		t.Errorf("in-jail packUpgrade(guardrails) rc = %d, want 0 (out=%q err=%q)", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "guardrails") {
		t.Errorf("out = %q, want guardrails result", out.String())
	}
}

// TestPackUpgradeRepinsASourceForkInTheForkLock is the production call-site pin for LPUC-D1
// (docs/design/live-pack-upgrade-coherence.md): a live upgrade of a via "source" fork repins it in
// forks.lock.json, the lock every launch and status reads, and never writes a fork pin into
// packs.lock.json. The build is stubbed to fail, so the test stops after the repin.
func TestPackUpgradeRepinsASourceForkInTheForkLock(t *testing.T) {
	repo, _ := forkRepo(t)
	head1 := strings.TrimSpace(gitOut(t, repo, "rev-parse", "HEAD"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	packRoot := t.TempDir()
	writeForkManifest(t, filepath.Join(packRoot, "pack.json"), "git+file://"+repo+"?ref=main")
	p, problems := packload.LoadDir(packRoot, "forkpack")
	if len(problems) > 0 || p == nil {
		t.Fatalf("LoadDir: %v", problems)
	}

	userCfg := paths.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	r := &packUpgradeRunner{packsDir: t.TempDir(), rt: "podman", platform: "linux/amd64", out: &out, errw: &errw}
	r.upgradeOnePack(context.Background(), &capture.Store{Dir: t.TempDir()}, p, "podman", "linux/amd64", nil, nil,
		func(forkBuild, buildMode, io.Writer, io.Writer, bool) (*capture.Entry, error) {
			return nil, errors.New("stub build: the repin is under test")
		}, nil)

	fl, err := packsrc.LoadForkLock(packsrc.ForkLockPath(userCfg))
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := fl.Get("forkpack/tool"); !ok || e.Commit != head1 {
		t.Errorf("forks.lock.json holds %+v (%v), want forkpack/tool repinned at %s", e, ok, head1)
	}
	// packs.lock.json may be absent, but if it exists it must hold no fork pin.
	if data, err := os.ReadFile(packsrc.LockPath(userCfg)); err == nil {
		if strings.Contains(string(data), "forkpack/tool") || strings.Contains(string(data), head1) {
			t.Errorf("packs.lock.json holds a fork pin, want none:\n%s", data)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// Keep unused import check happy if packdecl is referenced only via types.
var _ = packdecl.Install{}
