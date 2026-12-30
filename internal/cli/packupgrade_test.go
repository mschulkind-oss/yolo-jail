package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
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
			if err := writeStubProgramOutputs(outTree, b.Fork, "built-v1"); err != nil {
				return nil, err
			}
			m, err := capture.ManifestForTree(outTree, "/home/agent", b.Platform)
			if err != nil {
				return nil, err
			}
			m.Relocatable = true
			// A container capture passes --scan-content-refs (capturehost.go), so its manifest is the full scan.
			m.RefScan = capture.RefScanFull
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

// multiFileEntry lays out a captured entry: files and symlinks are tree-relative, and the manifest
// records home /home/agent with the given scan label and absolute references.
func multiFileEntry(t *testing.T, key string, files, links map[string]string, scan string, refs []capture.AbsoluteRef) *capture.Entry {
	t.Helper()
	root := t.TempDir()
	tree := filepath.Join(root, "tree")
	for rel, content := range files {
		p := filepath.Join(tree, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for rel, target := range links {
		p := filepath.Join(tree, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := capture.WriteManifest(root, &capture.Manifest{
		Schema: capture.ManifestSchema, Home: "/home/agent", RefScan: scan, AbsoluteRefs: refs,
	}); err != nil {
		t.Fatal(err)
	}
	return &capture.Entry{Key: key, Root: root, Tree: tree}
}

// writeStubProgramOutputs lays out what a capture of fork leaves in outTree: a pack-tree program's
// link and program directory (packdecl.PackTreeProduces), or a bare executable for any other fork.
func writeStubProgramOutputs(outTree string, f packload.Fork, content string) error {
	if !f.IsPackTree() {
		bin := filepath.Join(outTree, ".local", "bin", f.Bin)
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			return err
		}
		return os.WriteFile(bin, []byte(content), 0o755)
	}
	prog := filepath.Join(outTree, filepath.FromSlash(packdecl.PackTreeProgramDir(f.Bin)))
	if err := os.MkdirAll(prog, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(prog, f.Run), []byte(content), 0o755); err != nil {
		return err
	}
	link := filepath.Join(outTree, filepath.FromSlash(packdecl.PackTreeProgramLink(f.Bin)))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	return os.Symlink(packdecl.PackTreeLinkTarget(f.Bin, f.Run), link)
}

// requireLiveDirUntouched fails when a refused upgrade left anything in liveDir.
func requireLiveDirUntouched(t *testing.T, liveDir string) {
	t.Helper()
	entries, err := os.ReadDir(liveDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("refused upgrade mutated liveDir: %v", names)
	}
}

func TestPackUpgradeSingleBinarySwapStaysRegularFile(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-single", map[string]string{".local/bin/mytool": "#!/bin/sh\necho v2\n"}, nil, capture.RefScanFull, nil)
	if err := atomicSwapProgramBinary(entry, "mytool", nil, liveDir); err != nil {
		t.Fatalf("atomicSwapProgramBinary: %v", err)
	}
	info, err := os.Lstat(filepath.Join(liveDir, "mytool"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("single-binary swap left %v, want a regular file", info.Mode())
	}
	if _, err := os.Stat(filepath.Join(liveDir, ".trees")); !os.IsNotExist(err) {
		t.Fatalf("single-binary swap created .trees: %v", err)
	}
}

func TestPackUpgradeMultiFileProgramPublishesSiblingsAndPrunesGenerations(t *testing.T) {
	liveDir := t.TempDir()
	produces := packdecl.PackTreeProduces("tool")
	for i, version := range []string{"v1", "v2", "v3"} {
		entry := multiFileEntry(t, "k-"+version,
			map[string]string{
				".local/lib/yolo-programs/tool/run":           "#!/bin/sh\necho " + version + "\n",
				".local/lib/yolo-programs/tool/lib/asset.txt": "asset " + version,
			},
			map[string]string{".local/bin/tool": "../lib/yolo-programs/tool/run"},
			capture.RefScanFull, nil)
		if err := atomicSwapProgramBinary(entry, "tool", produces, liveDir); err != nil {
			t.Fatalf("swap %d: %v", i, err)
		}
	}

	resolved, err := filepath.EvalSymlinks(filepath.Join(liveDir, "tool"))
	if err != nil {
		t.Fatalf("resolving liveDir/tool: %v", err)
	}
	run, err := os.ReadFile(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if string(run) != "#!/bin/sh\necho v3\n" {
		t.Errorf("liveDir/tool runs %q, want the v3 program", run)
	}
	asset, err := os.ReadFile(filepath.Join(filepath.Dir(resolved), "lib", "asset.txt"))
	if err != nil {
		t.Fatalf("sibling asset missing beside the program: %v", err)
	}
	if string(asset) != "asset v3" {
		t.Errorf("sibling asset = %q, want %q", asset, "asset v3")
	}
	gens, err := os.ReadDir(filepath.Join(liveDir, ".trees", "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if len(gens) != 2 {
		t.Errorf("kept %d generations, want 2 (keep = 2)", len(gens))
	}
	if !strings.Contains(resolved, string(filepath.Separator)+"k-v3-") {
		t.Errorf("liveDir/tool resolves to %s, want the newest generation (k-v3-<nonce>)", resolved)
	}
}

// TestPackUpgradeMultiFileGenerationsStayReadableUnderRestrictiveUmask pins the macos-user contract:
// the sandbox account runs the published program from a host-owned tree, so every directory from
// liveDir/.trees down to the program and its sibling assets must be 0755 whatever the host umask.
// os.MkdirTemp makes a 0700 generation and MkdirAll honours the umask, so both are chmodded explicitly.
func TestPackUpgradeMultiFileGenerationsStayReadableUnderRestrictiveUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)

	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-umask",
		map[string]string{
			".local/lib/yolo-programs/tool/run":                "#!/bin/sh\necho hi\n",
			".local/lib/yolo-programs/tool/lib/nested/one.txt": "asset",
		},
		map[string]string{".local/bin/tool": "../lib/yolo-programs/tool/run"},
		capture.RefScanFull, nil)
	if err := atomicSwapProgramBinary(entry, "tool", packdecl.PackTreeProduces("tool"), liveDir); err != nil {
		t.Fatalf("atomicSwapProgramBinary: %v", err)
	}

	checked := 0
	err := filepath.WalkDir(filepath.Join(liveDir, ".trees"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		checked++
		if perm := info.Mode().Perm(); perm != 0o755 {
			t.Errorf("%s is mode %04o, want 0755 so the sandbox account can traverse it", p, perm)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 6 {
		t.Fatalf("walked %d directories under .trees, want the generation chain down to the sibling assets", checked)
	}
}

func TestPackUpgradeMultiBinForkPublishesEveryDeclaredBinary(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-multi",
		map[string]string{".local/bin/alpha": "alpha-bytes", ".local/bin/beta": "beta-bytes"},
		nil, capture.RefScanFull, nil)
	if err := atomicSwapProgramBinary(entry, "alpha", []string{".local/bin/alpha", ".local/bin/beta"}, liveDir); err != nil {
		t.Fatalf("atomicSwapProgramBinary: %v", err)
	}
	for name, want := range map[string]string{"alpha": "alpha-bytes", "beta": "beta-bytes"} {
		got, err := os.ReadFile(filepath.Join(liveDir, name))
		if err != nil {
			t.Fatalf("liveDir/%s: %v", name, err)
		}
		if string(got) != want {
			t.Errorf("liveDir/%s = %q, want %q", name, got, want)
		}
	}
}

func TestPackUpgradeRefusesUndeclaredNonBinAssetBeforeMutation(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-asset",
		map[string]string{".local/bin/tool": "tool-bytes", ".config/tool/settings.toml": "x = 1"},
		nil, capture.RefScanFull, nil)
	err := atomicSwapProgramBinary(entry, "tool", []string{".local/bin/tool", ".config/tool/settings.toml"}, liveDir)
	if err == nil || !strings.Contains(err.Error(), "yolo stop && yolo") {
		t.Fatalf("err = %v, want a refusal naming yolo stop && yolo", err)
	}
	requireLiveDirUntouched(t, liveDir)
}

func TestPackUpgradeRefusesUnscannedManifestBeforeMutation(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-unscanned",
		map[string]string{".local/lib/yolo-programs/tool/run": "#!/bin/sh\n"},
		map[string]string{".local/bin/tool": "../lib/yolo-programs/tool/run"},
		capture.RefScanSymlinks, nil)
	err := atomicSwapProgramBinary(entry, "tool", packdecl.PackTreeProduces("tool"), liveDir)
	if err == nil || !strings.Contains(err.Error(), "yolo stop && yolo") {
		t.Fatalf("err = %v, want a refusal naming yolo stop && yolo", err)
	}
	requireLiveDirUntouched(t, liveDir)
}

func TestPackUpgradeRefusesFileContentNamingMovedOutput(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-shebang",
		map[string]string{".local/lib/yolo-programs/tool/run": "#!/home/agent/.local/lib/yolo-programs/tool/venv/bin/python\n"},
		map[string]string{".local/bin/tool": "../lib/yolo-programs/tool/run"},
		capture.RefScanFull,
		[]capture.AbsoluteRef{{Path: ".local/lib/yolo-programs/tool/run", Kind: capture.RefFileContent, Value: "/home/agent"}})
	err := atomicSwapProgramBinary(entry, "tool", packdecl.PackTreeProduces("tool"), liveDir)
	if err == nil || !strings.Contains(err.Error(), "yolo stop && yolo") {
		t.Fatalf("err = %v, want a refusal naming yolo stop && yolo", err)
	}
	requireLiveDirUntouched(t, liveDir)
}

func TestPackUpgradeRefusesSymlinkTargetIntoMovedOutput(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-abslink",
		map[string]string{".local/lib/yolo-programs/tool/run": "#!/bin/sh\n"},
		map[string]string{".local/bin/tool": "/home/agent/.local/lib/yolo-programs/tool/run"},
		capture.RefScanFull,
		[]capture.AbsoluteRef{{Path: ".local/bin/tool", Kind: capture.RefSymlinkTarget, Value: "/home/agent/.local/lib/yolo-programs/tool/run"}})
	err := atomicSwapProgramBinary(entry, "tool", packdecl.PackTreeProduces("tool"), liveDir)
	if err == nil || !strings.Contains(err.Error(), "yolo stop && yolo") {
		t.Fatalf("err = %v, want a refusal naming yolo stop && yolo", err)
	}
	requireLiveDirUntouched(t, liveDir)
}

func TestPackUpgradeRefusesSymlinkEscapingEntryTree(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-escape",
		map[string]string{".local/lib/yolo-programs/tool/run": "#!/bin/sh\n"},
		map[string]string{
			".local/bin/tool":                   "../lib/yolo-programs/tool/run",
			".local/lib/yolo-programs/tool/esc": "../../../../../../../../etc/hostname",
		},
		capture.RefScanFull, nil)
	err := atomicSwapProgramBinary(entry, "tool", packdecl.PackTreeProduces("tool"), liveDir)
	if err == nil || !strings.Contains(err.Error(), "yolo stop && yolo") {
		t.Fatalf("err = %v, want a refusal naming yolo stop && yolo", err)
	}
	requireLiveDirUntouched(t, liveDir)
}

func TestPackUpgradeLivesWhenDocumentMentionsHome(t *testing.T) {
	liveDir := t.TempDir()
	entry := multiFileEntry(t, "k-doc",
		map[string]string{
			".local/lib/yolo-programs/tool/run":       "#!/bin/sh\necho ok\n",
			".local/lib/yolo-programs/tool/README.md": "Set HOME=/home/agent and run from /home/agent/src.\n",
		},
		map[string]string{".local/bin/tool": "../lib/yolo-programs/tool/run"},
		capture.RefScanFull,
		[]capture.AbsoluteRef{{Path: ".local/lib/yolo-programs/tool/README.md", Kind: capture.RefFileContent, Value: "/home/agent"}})
	if err := atomicSwapProgramBinary(entry, "tool", packdecl.PackTreeProduces("tool"), liveDir); err != nil {
		t.Fatalf("a document naming only the home directory must upgrade live: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(liveDir, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(resolved), "README.md")); err != nil {
		t.Fatalf("README beside the program missing: %v", err)
	}
}

// Keep unused import check happy if packdecl is referenced only via types.
var _ = packdecl.Install{}

// packUpgradeTreeSnapshot includes links and modes, not just regular-file contents.
func packUpgradeTreeSnapshot(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s:%s:", rel, info.Mode())
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			io.WriteString(h, target)
		} else if info.Mode().IsRegular() {
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			h.Write(body)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

const packUpgradeCompanionManifest = `name = "coherent"
[[program]]
bin = "coherent-tool"
via = "pack"
from = "src"
run = "tool"
[[files]]
from = "support"
into = ".local/share/coherent"
[[files]]
from = "extra"
into = ".config/coherent-extra"
`
const packUpgradeBuiltCompanion = `
[[files]]
source = "npm:example@1.0.0"
into = ".pi/agent/yolo-ext/example"
`

func TestPackUpgradeCompanionFiles(t *testing.T) {
	for _, mode := range []string{"swap", "macos-user", "prune", "unchanged", "unchanged-direct", "second-unrouted", "legacy", "no-tree", "missing-routes", "unreadable-routes", "unrouted", "topology", "removed-files", "built-changed", "built-unchanged", "built-only-unchanged", "program-built-changed", "program-env-changed", "build-failure", "second-build-failure", "staging-failure", "binary-staging-failure", "second-binary-staging-failure", "repin-failure", "fetch-failure"} {
		t.Run(mode, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", root)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
			t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
			write := func(path, body string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			load := func(dir, manifest, revision string) *packload.Pack {
				t.Helper()
				write(filepath.Join(dir, "pack.toml"), manifest)
				write(filepath.Join(dir, "src/tool"), "source")
				write(filepath.Join(dir, "support/support-revision"), revision)
				write(filepath.Join(dir, "extra/unchanged-slot"), "unchanged")
				p, problems := packload.LoadDir(dir, "coherent")
				if len(problems) > 0 {
					t.Fatalf("load: %v", problems)
				}
				return p
			}
			manifest := packUpgradeCompanionManifest
			programOnly := strings.Split(packUpgradeCompanionManifest, "[[files]]")[0]
			if strings.HasPrefix(mode, "built-") {
				manifest += packUpgradeBuiltCompanion
			}
			if mode == "program-built-changed" {
				// A pack whose only files surface is one built extension tree: no ordinary files.
				manifest = programOnly + packUpgradeBuiltCompanion
			}
			if mode == "program-env-changed" {
				manifest = programOnly
			}
			bootRoot := filepath.Join(root, "pack-trees", "booted")
			boot := load(filepath.Join(bootRoot, "coherent"), manifest, "r0")
			if err := packload.WritePackTreeRecord(bootRoot, []*packload.Pack{boot}); err != nil {
				t.Fatal(err)
			}
			record := filepath.Join(root, "pack-trees/.live")
			write(record, "booted\n")
			nextManifest := manifest
			if mode == "topology" {
				nextManifest = strings.ReplaceAll(manifest, ".local/share/coherent", ".local/share/other")
			}
			if mode == "removed-files" {
				nextManifest = strings.Split(manifest, "[[files]]")[0]
			}
			if mode == "built-changed" || mode == "program-built-changed" {
				nextManifest = strings.ReplaceAll(manifest, "1.0.0", "2.0.0")
			}
			if mode == "program-env-changed" {
				// A non-files, non-program surface change in a pack with no files must still refuse.
				nextManifest += "\n[[env]]\nvars.COMPANION_TEST = \"changed\"\n"
			}
			if mode == "second-build-failure" || mode == "second-binary-staging-failure" {
				nextManifest += "\n[[program]]\nbin=\"second-tool\"\nvia=\"pack\"\nfrom=\"src\"\nrun=\"tool\"\n"
			}
			revision := "r1"
			if mode == "unchanged" || mode == "unchanged-direct" || mode == "built-only-unchanged" {
				revision = "r0"
			}
			if mode == "repin-failure" {
				nextManifest += "\n[[program]]\nbin=\"missing-source-tool\"\nvia=\"source\"\nfork_of=\"basepack\"\nproduces=[\".local/bin/missing-source-tool\"]\nsource=\"git+file://" + filepath.Join(root, "missing-repository") + "?ref=main\"\nbuild=\"true\"\n"
			}
			next := load(filepath.Join(root, "scratch/coherent"), nextManifest, revision)
			if mode == "second-unrouted" {
				write(filepath.Join(next.Root, "extra/unchanged-slot"), "changed")
			}
			live := filepath.Join(root, "live")
			write(filepath.Join(live, "coherent-tool"), "old-binary")
			files := filepath.Join(root, "files")
			slot := run.LiveFilesSlot(".local/share/coherent")
			write(filepath.Join(files, "coherent/gen-0/.local/share/coherent/support-revision"), "r0")
			extraSlot := run.LiveFilesSlot(".config/coherent-extra")
			write(filepath.Join(files, "coherent/gen-0/.config/coherent-extra/unchanged-slot"), "unchanged")
			write(filepath.Join(files, "other/gen-0/untouched"), "other-pack")
			if err := os.Symlink("gen-0", filepath.Join(files, "other/current")); err != nil {
				t.Fatal(err)
			}
			beforeOther := packUpgradeTreeSnapshot(t, filepath.Join(files, "other"))
			if err := os.Symlink("gen-0", filepath.Join(files, "coherent/current")); err != nil {
				t.Fatal(err)
			}
			routes := run.LiveFilesRoutes{Version: 1, Routes: []run.LiveFilesRoute{{Pack: "coherent", Dest: ".local/share/coherent", Slot: slot, IsDir: true}}}
			if mode != "second-unrouted" {
				routes.Routes = append(routes.Routes, run.LiveFilesRoute{Pack: "coherent", Dest: ".config/coherent-extra", Slot: extraSlot, IsDir: true})
			}
			if mode == "unrouted" || mode == "unchanged-direct" {
				routes.Routes = []run.LiveFilesRoute{}
			}
			body, err := json.Marshal(routes)
			if err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(files, run.LiveFilesRoutesFilename), string(body))
			if mode == "missing-routes" {
				if err := os.Remove(filepath.Join(files, run.LiveFilesRoutesFilename)); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "unreadable-routes" {
				write(filepath.Join(files, run.LiveFilesRoutesFilename), "{")
			}
			beforeTree := packUpgradeTreeSnapshot(t, filepath.Join(root, "pack-trees"))
			beforeLive := packUpgradeTreeSnapshot(t, live)
			beforeFiles := packUpgradeTreeSnapshot(t, files)
			buildCount := 0
			runner := &packUpgradeRunner{liveDir: live, liveFilesDir: files, packTreeDir: record, capturesDir: filepath.Join(root, "captures"), packsDir: filepath.Join(root, "packs"), rt: "podman", platform: "linux/amd64", force: true, out: io.Discard, errw: io.Discard,
				resolvePack: func(_, _, _ string) (*packload.Pack, error) {
					if mode == "fetch-failure" {
						return nil, errors.New("fetch failed")
					}
					return next, nil
				},
				buildForkFn: func(b forkBuild, _ buildMode, _, _ io.Writer, _ bool) (*capture.Entry, error) {
					buildCount++
					if mode == "build-failure" || mode == "second-build-failure" && buildCount == 2 {
						return nil, errors.New("sealed build failed")
					}
					tree := filepath.Join(root, fmt.Sprintf("capture-%d", buildCount))
					if err := writeStubProgramOutputs(tree, b.Fork, "new-binary"); err != nil {
						t.Fatal(err)
					}
					captureRoot := filepath.Join(root, fmt.Sprintf("entry-%d", buildCount))
					if err := os.MkdirAll(captureRoot, 0755); err != nil {
						t.Fatal(err)
					}
					m, err := capture.ManifestForTree(tree, "/home/agent", "linux/amd64")
					if err != nil {
						t.Fatal(err)
					}
					m.RefScan = capture.RefScanFull
					if err := capture.WriteManifest(captureRoot, m); err != nil {
						t.Fatal(err)
					}
					if mode == "staging-failure" {
						if err := os.RemoveAll(filepath.Join(next.Root, "support")); err != nil {
							t.Fatal(err)
						}
					}
					if mode == "binary-staging-failure" || mode == "second-binary-staging-failure" && buildCount == 2 {
						if err := os.Remove(filepath.Join(tree, ".local/bin", b.Fork.Bin)); err != nil {
							t.Fatal(err)
						}
					}
					return &capture.Entry{Key: fmt.Sprintf("key-%d", buildCount), Tree: tree, Root: captureRoot}, nil
				},
			}
			if mode == "macos-user" {
				runner.rt = "macos-user"
			}
			if mode == "legacy" {
				runner.liveFilesDir = ""
			}
			if mode == "no-tree" {
				runner.packTreeDir = ""
			}
			resp := runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"coherent"}})
			success := mode == "swap" || mode == "macos-user" || mode == "prune" || mode == "unchanged" || mode == "unchanged-direct" || mode == "built-unchanged" || mode == "built-only-unchanged"
			if success {
				if resp.ExitCode != 0 {
					t.Fatalf("upgrade: %+v", resp)
				}
				data, err := os.ReadFile(filepath.Join(live, "coherent-tool"))
				if err != nil || string(data) != "new-binary" {
					t.Fatalf("binary %q: %v", data, err)
				}
				if mode == "unchanged" || mode == "unchanged-direct" || mode == "built-only-unchanged" {
					if got := packUpgradeTreeSnapshot(t, files); got != beforeFiles {
						t.Fatal("unchanged files mutated")
					}
				} else {
					data, err := os.ReadFile(filepath.Join(files, "coherent/current/.local/share/coherent/support-revision"))
					if err != nil || string(data) != "r1" {
						t.Fatalf("support revision %q: %v", data, err)
					}
					extra, err := os.ReadFile(filepath.Join(files, "coherent/current/.config/coherent-extra/unchanged-slot"))
					if err != nil || string(extra) != "unchanged" {
						t.Fatalf("unchanged routed slot not staged: %q, %v", extra, err)
					}
					for _, notice := range resp.NonBinaryNotices {
						if strings.Contains(notice, "(files)") {
							t.Fatalf("stale notice: %s", notice)
						}
					}
				}
				if mode == "prune" {
					for _, rev := range []string{"r2", "r3"} {
						write(filepath.Join(next.Root, "support/support-revision"), rev)
						resp = runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"coherent"}})
						if resp.ExitCode != 0 {
							t.Fatalf("repeat: %+v", resp)
						}
					}
					gens, err := filepath.Glob(filepath.Join(files, "coherent/gen-*"))
					if err != nil || len(gens) != 2 || filepath.Base(gens[0]) != "gen-2" || filepath.Base(gens[1]) != "gen-3" {
						t.Fatalf("generations: %v, %v", gens, err)
					}
				}
			} else {
				if resp.ExitCode == 0 {
					t.Fatalf("expected failed exit: %+v", resp)
				}
				if !slices.ContainsFunc(resp.Results, func(result packUpgradeProgramResult) bool { return result.Action == "failed" }) {
					t.Fatalf("missing failed result: %+v", resp)
				}
				switch mode {
				case "legacy", "no-tree", "missing-routes", "unreadable-routes", "unrouted", "second-unrouted", "topology", "removed-files", "built-changed", "program-built-changed", "program-env-changed":
					if buildCount != 0 {
						t.Fatalf("refused files upgrade invoked %d builds", buildCount)
					}
				}
				if mode == "second-unrouted" && !strings.Contains(fmt.Sprint(resp), ".config/coherent-extra") {
					t.Fatalf("missing directly bound second destination: %+v", resp)
				}

				if packUpgradeTreeSnapshot(t, live) != beforeLive || packUpgradeTreeSnapshot(t, files) != beforeFiles {
					t.Fatalf("failed upgrade mutated live state: %+v", resp)
				}
				if mode != "build-failure" && mode != "second-build-failure" && mode != "staging-failure" && mode != "binary-staging-failure" && mode != "second-binary-staging-failure" && mode != "repin-failure" && mode != "fetch-failure" {
					text := fmt.Sprint(resp)
					if !strings.Contains(text, "yolo stop && yolo") {
						t.Fatalf("missing relaunch remedy: %+v", resp)
					}
					if strings.Contains(mode, "routes") || mode == "unrouted" {
						if !strings.Contains(text, ".local/share/coherent") {
							t.Fatalf("missing destination: %+v", resp)
						}
					}
				}
			}
			if got := packUpgradeTreeSnapshot(t, filepath.Join(files, "other")); got != beforeOther {
				t.Fatal("another pack's anchor mutated")
			}
			if got := packUpgradeTreeSnapshot(t, filepath.Join(root, "pack-trees")); got != beforeTree {
				t.Fatal("booted pack tree or .live mutated")
			}
		})
	}
}

func TestPackUpgradeDaemonCompanionFlags(t *testing.T) {
	cfg, err := parsePackUpgradeDaemonArgs([]string{"--socket", "socket", "--live-dir", "programs", "--live-files-dir", "files", "--pack-tree", "tree"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.liveFilesDir != "files" || cfg.packTreeDir != "tree" {
		t.Fatalf("config: %+v", cfg)
	}
}

func TestPackUpgradeAllRefusedInsideJailBeforeDialing(t *testing.T) {
	t.Setenv(paths.PackUpgradeEndpointEnv, filepath.Join(t.TempDir(), "no-such.endpoint"))
	var out, errw bytes.Buffer
	if rc := packUpgrade([]string{"--all", "claude"}, &out, &errw, false); rc != 2 {
		t.Fatalf("in-jail --all rc = %d, want 2 (err=%q)", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "refused inside a jail") {
		t.Errorf("errw = %q, want in-jail --all refusal", errw.String())
	}
	if strings.Contains(errw.String(), "cannot reach host pack-upgrade doorway") {
		t.Errorf("errw = %q: --all must refuse before dialing the doorway", errw.String())
	}
}

func TestPackUpgradeDoorwayRefusesAllRequest(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	go handlePackUpgradeConn(context.Background(), server, packUpgradeDaemonConfig{})
	go func() {
		_, _ = client.Write([]byte(`{"packs":["claude"],"all":true}` + "\n"))
	}()
	var resp packUpgradeStreamEvent
	if err := json.NewDecoder(client).Decode(&resp); err != nil {
		t.Fatalf("decode doorway reply: %v", err)
	}
	if resp.Final == nil || resp.Final.ExitCode != 2 || !strings.Contains(resp.Final.Error, "host-only") {
		t.Fatalf("doorway reply = %+v, want exit 2 host-only refusal", resp.Final)
	}
}

func TestSelectAllUpgradeTargetsFiltersSortsAndPartitions(t *testing.T) {
	recs := []allJailRecord{
		{cname: "zeta", backend: "podman", selectedPacks: []string{"tillr"}, launchID: "L3"},
		{cname: "alpha", backend: "macos-user", selectedPacks: []string{"tillr", "x"}, launchID: "L1"},
		{cname: "mid-other", backend: "podman", selectedPacks: []string{"other"}, launchID: "L9"},
		{cname: "beta", backend: "container", selectedPacks: []string{"tillr"}, launchID: "L2"},
		{cname: "legacy", backend: "podman", selectedPacks: []string{"tillr"}, launchID: ""},
		{cname: "host-one", backend: "", selectedPacks: []string{"tillr"}, launchID: "L4"},
	}
	got := selectAllUpgradeTargets(recs, "tillr")
	names := func(rs []allJailRecord) []string {
		var n []string
		for _, r := range rs {
			n = append(n, r.cname)
		}
		return n
	}
	if want := []string{"alpha", "zeta"}; !slices.Equal(names(got.eligible), want) {
		t.Errorf("eligible = %v, want %v", names(got.eligible), want)
	}
	if want := []string{"beta", "host-one", "legacy"}; !slices.Equal(names(got.unsupported), want) {
		t.Errorf("unsupported = %v, want %v", names(got.unsupported), want)
	}
}

func TestPackUpgradeAllFailsClosedWhenRuntimeUnreachable(t *testing.T) {
	deps := psDefaults(psDeps{
		GOOS:      "linux",
		HasBinary: func(bin string) bool { return bin == "podman" },
		RunCmd: func(ctx context.Context, argv []string) (string, error) {
			return "", errors.New("podman: connection refused")
		},
		PathIsDir:   func(string) bool { return true },
		SessionBase: t.TempDir(),
	})
	recs, refusal := enumerateLiveJailsForAll(deps)
	if refusal == "" || recs != nil {
		t.Fatalf("enumerate with unreachable podman = (%v, %q), want refusal and no records", recs, refusal)
	}
	if !strings.Contains(refusal, "podman") {
		t.Errorf("refusal = %q, want it to name podman", refusal)
	}
}

func TestPackUpgradeAllZeroTargetsExitsZeroWithoutBuilding(t *testing.T) {
	recs := []allJailRecord{{cname: "other", backend: "podman", selectedPacks: []string{"other"}, launchID: "L"}}
	var out, errw bytes.Buffer
	rc := runPackUpgradeAll(recs, "tillr", false, &out, &errw, false, func(r *packUpgradeRunner) {
		t.Errorf("zero-target fan-out must not build (runner created for %s)", r.workspace)
	})
	if rc != 0 {
		t.Fatalf("zero-target rc = %d, want 0 (err=%q)", rc, errw.String())
	}
	if !strings.Contains(out.String(), "nothing to upgrade") {
		t.Errorf("out = %q, want zero-targets summary", out.String())
	}
}

func TestPackUpgradeAllRunsSortedOneJailAtATimeWithSharedStorePerRuntime(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	recs := []allJailRecord{
		{cname: "c-podman-2", workspace: "/ws/c", backend: "podman", selectedPacks: []string{"tillr"}, launchID: "L3"},
		{cname: "a-mac", workspace: "/ws/a", backend: "macos-user", selectedPacks: []string{"tillr"}, launchID: "L1"},
		{cname: "b-podman", workspace: "/ws/b", backend: "podman", selectedPacks: []string{"tillr"}, launchID: "L2"},
	}
	for _, r := range recs {
		if err := os.MkdirAll(filepath.Dir(paths.LiveLaunchIDRecord(r.cname)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.LiveLaunchIDRecord(r.cname), []byte(r.launchID+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var order []string
	stores := map[string]*capture.Store{} // by workspace
	var out, errw bytes.Buffer
	rc := runPackUpgradeAll(recs, "tillr", false, &out, &errw, false, func(r *packUpgradeRunner) {
		order = append(order, r.workspace)
		stores[r.workspace] = r.sharedStore
		if r.sharedStore == nil {
			t.Errorf("runner for %s has no shared store", r.workspace)
		}
		// Refuse the resolve so no real build runs; the jail still went through the lock path.
		r.resolvePack = func(ref, ws, dest string) (*packload.Pack, error) { return nil, errors.New("test: no build") }
	})
	if rc != 1 {
		t.Errorf("rc = %d, want 1 (resolve refused)", rc)
	}
	if want := []string{"/ws/a", "/ws/b", "/ws/c"}; !slices.Equal(order, want) {
		t.Errorf("per-jail order = %v, want sorted by cname %v", order, want)
	}
	if stores["/ws/b"] == nil || stores["/ws/b"] != stores["/ws/c"] {
		t.Errorf("the two podman jails must share one capture store (got %p, %p)", stores["/ws/b"], stores["/ws/c"])
	}
	if stores["/ws/a"] == stores["/ws/b"] {
		t.Errorf("macos-user and podman must not share a capture store")
	}
}

func TestPackUpgradeAllTargetResolutionByBackend(t *testing.T) {
	p, _ := allLiveDirs("jail", "L1", "podman")
	if want := paths.LiveProgramsDir("jail", "L1"); p != want {
		t.Errorf("podman liveDir = %s, want %s", p, want)
	}
	m, mf := allLiveDirs("jail", "L1", "macos-user")
	if want := macosuser.StagedLiveProgramsDir("jail", "L1", ""); m != want {
		t.Errorf("macos-user liveDir = %s, want %s", m, want)
	}
	if want := macosuser.StagedLiveFilesDir("jail", "L1", ""); mf != want {
		t.Errorf("macos-user liveFilesDir = %s, want %s", mf, want)
	}
}

func TestPackUpgradeAllReportsAppleContainerHonestly(t *testing.T) {
	recs := []allJailRecord{{cname: "apple", workspace: "/ws/apple", backend: "container", selectedPacks: []string{"tillr"}, launchID: "L"}}
	var out, errw bytes.Buffer
	rc := runPackUpgradeAll(recs, "tillr", false, &out, &errw, false, func(r *packUpgradeRunner) {
		t.Errorf("apple-container-self must not build or swap")
	})
	if rc != 1 {
		t.Errorf("rc = %d, want 1 for unsupported-only fan-out", rc)
	}
	if !strings.Contains(out.String(), "yolo stop && yolo") || !strings.Contains(out.String(), "apple") {
		t.Errorf("out = %q, want honest relaunch guidance naming apple", out.String())
	}
}

func TestPackUpgradeBatchesCompatibleGoPackProgramsAndHitsInputsCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")

	packRoot := filepath.Join(home, "pack")
	writeFile(t, filepath.Join(packRoot, "go.mod"), "module example.test/demo\n\ngo 1.24\n")
	for _, bin := range []string{"alpha", "beta"} {
		writeFile(t, filepath.Join(packRoot, "cmd", bin, "main.go"), "package main\nfunc main() {}\n")
	}
	writeFile(t, filepath.Join(packRoot, "pack.toml"), `
name = "demo"

[[program]]
bin = "alpha"
via = "pack"
from = "."
build = "go build -o alpha ./cmd/alpha"
run = "alpha"
inputs = ["go.mod", "cmd/alpha"]

[[program]]
bin = "beta"
via = "pack"
from = "."
build = "go build -o beta ./cmd/beta"
run = "beta"
inputs = ["go.mod", "cmd/beta"]
`)
	p, problems := packload.LoadDir(packRoot, "demo")
	if len(problems) > 0 || p == nil {
		t.Fatalf("LoadDir: %v", problems)
	}

	var runs atomic.Int32
	var command atomic.Value
	withFakeCaptureJail(t, fakeBatchCaptureJail(t, &runs, &command, []string{"alpha", "beta"}, captureJailPlatform()))

	liveDir := filepath.Join(home, "live")
	if err := os.MkdirAll(liveDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runOnce := func() packUpgradeResponse {
		var out, errw bytes.Buffer
		runner := &packUpgradeRunner{
			capturesDir: paths.CapturesDir(),
			packsDir:    filepath.Join(home, "packs"),
			rt:          "podman",
			platform:    captureJailPlatform(),
			liveDir:     liveDir,
			out:         &out,
			errw:        &errw,
			resolvePack: func(ref, workspace, destDir string) (*packload.Pack, error) {
				return p, nil
			},
		}
		return runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"demo"}})
	}

	resp1 := runOnce()
	if resp1.ExitCode != 0 {
		t.Fatalf("first pack upgrade failed (exit %d): %+v", resp1.ExitCode, resp1)
	}
	if runs.Load() != 1 {
		t.Fatalf("first pack upgrade ran %d build jails, want 1 batched jail", runs.Load())
	}
	if len(resp1.Results) != 2 || resp1.Results[0].Detail != "built sealed" || resp1.Results[1].Detail != "built sealed" {
		t.Fatalf("first results = %+v, want 2 built sealed", resp1.Results)
	}

	// Second run with unchanged inputs must hit the inputs-scoped capture cache without a new jail.
	resp2 := runOnce()
	if resp2.ExitCode != 0 {
		t.Fatalf("second pack upgrade failed (exit %d): %+v", resp2.ExitCode, resp2)
	}
	if runs.Load() != 1 {
		t.Fatalf("second pack upgrade ran %d new build jails, want 0 (inputs cache hit)", runs.Load()-1)
	}
	if len(resp2.Results) != 2 || resp2.Results[0].Detail != "capture cache hit" || resp2.Results[1].Detail != "capture cache hit" {
		t.Fatalf("second results = %+v, want 2 capture cache hit", resp2.Results)
	}
}
