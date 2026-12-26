package run

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestLiveBootReadOnlyAnchor(t *testing.T) {
	root := evalTempDir(t)
	in := relocationInput(t, "podman", filepath.Join(root, "home"), nil)
	in.liveFilesDir = filepath.Join(root, "live-files")
	want := in.liveFilesDir + ":/run/yolo/live-files:ro"
	if args := podmanBaseMounts("podman", nil, root, in, false); !slices.Contains(args, want) {
		t.Fatalf("missing anchor: %v", args)
	}
	o := goldenOptions(root, root)
	if args := o.assembleRunCmd(in); !slices.Contains(args, want) {
		t.Fatalf("assembly missing anchor: %v", args)
	}
	pm := persistenceMapFor("podman", in.cfg, in.packs, root, false)
	for _, p := range pm.Paths {
		if p.Path == "/run/yolo/live-files" {
			t.Fatal("read-only anchor disclosed as writable")
		}
	}
}

// liveBootFixture uses the package TestMain's testtmp.Isolate; all paths are children
// of t.TempDir, so the same cases replay under the tmp-leak gate and symlinked TMPDIR.
func liveBootFixture(t *testing.T, dest string, isDir bool, cfg *jsonx.OrderedMap, states ...string) (*packload.Pack, *liveFilesBoot, string) {
	t.Helper()
	var contents map[string]string
	if isDir {
		contents = map[string]string{"revision": "boot"}
	}
	// Load a valid pack first, then exercise routing defensively even for destinations
	// current manifest validation refuses (PATH roots such as .local and .yolo/bin/live).
	p := filesPack(t, "support", "files", "support-target", contents)
	p.Decl.Contributes[0].Into = dest
	for _, d := range states {
		p.Decl.Contributes = append(p.Decl.Contributes, packdecl.Contribution{Kind: packdecl.KindState, At: d, Scope: "workspace"})
	}
	packs := []*packload.Pack{p}
	base := evalTempDir(t)
	ws := filepath.Join(base, ".yolo", "home")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	boot, err := prepareLiveFilesBoot(filepath.Join(base, "live-files"), cfg, packs, planPackFilesMounts(packs, nil, base))
	if err != nil {
		t.Fatal(err)
	}
	return p, boot, ws
}

func assertLiveBootBinds(t *testing.T, boot *liveFilesBoot, dest string, routed bool) {
	t.Helper()
	o := goldenOptions(evalTempDir(t), evalTempDir(t))
	in := &assembleInput{rt: "podman", packFilesPlan: boot.plan, liveFilesDir: boot.dir, liveFilesRouted: boot.routed}
	for name, args := range map[string][]string{
		"preflight": plannedPackFilesBindArgs(boot.plan, "podman", boot.routed),
		"emission":  o.packFilesMountArgs(in),
	} {
		if bound := len(filesMounts(args, dest)) != 0; bound == routed {
			t.Errorf("%s direct bind=%v, routed=%v for %s: %v", name, bound, routed, dest, args)
		}
	}
	if err := boot.recordRoutes(); err != nil {
		t.Fatal(err)
	}
	routes, err := ReadLiveFilesRoutes(boot.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := routes.RouteFor("support", dest); ok != routed {
		t.Errorf("recorded route=%v, want %v: %+v", ok, routed, routes)
	}
}

func TestLiveBootWorkspaceRoutingMigrationRetirement(t *testing.T) {
	cases := []struct {
		dest, rel string
		cfg       *jsonx.OrderedMap
		states    []string
	}{
		{".local/share/support", "local/share/support", nil, nil},
		{".config/support", "config/support", nil, nil},
		{".yolo/bin/support", "yolo-bin/support", nil, nil},
		{".ssh/support", "ssh/support", nil, nil},
		{".npm-global/share/support", "npm-global/share/support", nil, nil},
		{"go/share/support", "go/share/support", nil, nil},
		{".pi/agent/extensions/support.ts", "pi/agent/extensions/support.ts", nil, []string{".pi"}},
		{".extra/nested/support", "writable-home/.extra/nested/support", newConfig("writable_home_dirs", []any{".extra"}), nil},
		{".extra/nested/support", "writable-home/.extra/nested/support", newConfig("writable_home_dirs", []any{".extra/nested"}), nil},
	}
	for _, tc := range cases {
		t.Run(tc.dest, func(t *testing.T) {
			for _, shape := range []string{"absent", "empty-file", "empty-dir", "owned-file", "user-file", "user-dir", "user-symlink"} {
				t.Run(shape, func(t *testing.T) {
					p, boot, ws := liveBootFixture(t, tc.dest, false, tc.cfg, tc.states...)
					path := filepath.Join(ws, tc.rel)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					switch shape {
					case "empty-file":
						mustWriteLiveBoot(t, path, "")
					case "owned-file":
						mustWriteLiveBoot(t, path, "owned scaffold")
						err := savePackFilesMountpointManifest(filepath.Join(filepath.Dir(ws), packFilesMountpointManifestName), &packFilesMountpointManifest{Version: 1, Entries: map[string]packFilesMountpoint{tc.rel: {Kind: "file", SHA256: fileSHA256(path)}}})
						if err != nil {
							t.Fatal(err)
						}
					case "empty-dir":
						if err := os.Mkdir(path, 0o755); err != nil {
							t.Fatal(err)
						}
					case "user-file":
						mustWriteLiveBoot(t, path, "user bytes")
					case "user-dir":
						if err := os.Mkdir(path, 0o755); err != nil {
							t.Fatal(err)
						}
						mustWriteLiveBoot(t, filepath.Join(path, "user"), "user bytes")
					case "user-symlink":
						if err := os.Symlink("user-owned", path); err != nil {
							t.Fatal(err)
						}
					}
					preparePackFilesReporting([]*packload.Pack{p}, nil, ws, "podman", boot)
					routed := !strings.HasPrefix(shape, "user-")
					if boot.routed[tc.dest] != routed {
						t.Fatalf("routed=%v; want %v; warnings=%v", boot.routed, routed, boot.warnings)
					}
					assertLiveBootBinds(t, boot, tc.dest, routed)
					if !routed {
						if !strings.Contains(strings.Join(boot.warnings, " "), "yolo stop && yolo") {
							t.Fatal("missing actionable warning")
						}
						if shape == "user-file" {
							body, _ := os.ReadFile(path)
							if string(body) != "user bytes" {
								t.Fatal("changed user file")
							}
						}
						if shape == "user-dir" {
							body, _ := os.ReadFile(filepath.Join(path, "user"))
							if string(body) != "user bytes" {
								t.Fatal("changed user directory")
							}
						}
						if shape == "user-symlink" {
							got, _ := os.Readlink(path)
							if got != "user-owned" {
								t.Fatal("changed user link")
							}
						}
						return
					}
					target, _ := os.Readlink(path)
					if target != liveFilesTarget(boot.candidates[tc.dest]) {
						t.Fatalf("target=%q", target)
					}
					// An unchanged owned link migrates to the next launch's target, then retires.
					next, err := prepareLiveFilesBoot(filepath.Join(filepath.Dir(boot.dir), "next"), tc.cfg, []*packload.Pack{p}, boot.plan)
					if err != nil {
						t.Fatal(err)
					}
					preparePackFilesReporting([]*packload.Pack{p}, nil, ws, "podman", next)
					if !next.routed[tc.dest] {
						t.Fatal("owned link not migrated")
					}
					_, retired := preparePackFilesReporting(nil, nil, ws, "podman")
					if !slices.Contains(retired, tc.rel) {
						t.Fatalf("not retired: %v", retired)
					}
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Fatalf("retired link remains: %v", err)
					}
				})
			}
		})
	}
}

func mustWriteLiveBoot(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLiveBootWorkspacePreservesRepointedAndEscapingLinks(t *testing.T) {
	for _, repoint := range []bool{false, true} {
		t.Run(fmt.Sprint(repoint), func(t *testing.T) {
			p, boot, ws := liveBootFixture(t, ".local/share/support", true, nil)
			dest := filepath.Join(ws, "local/share/support")
			outside := evalTempDir(t)
			mustWriteLiveBoot(t, filepath.Join(outside, "keep"), "untouched")
			if repoint {
				preparePackFilesReporting([]*packload.Pack{p}, nil, ws, "podman", boot)
				if err := os.Remove(dest); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, dest); err != nil {
					t.Fatal(err)
				}
				_, retired := preparePackFilesReporting(nil, nil, ws, "podman")
				if len(retired) != 0 {
					t.Fatalf("retired user-repointed link: %v", retired)
				}
				if got, err := os.Readlink(dest); err != nil || got != outside {
					t.Fatalf("user link changed: %q, %v", got, err)
				}
			} else {
				if err := os.Symlink(outside, filepath.Join(ws, "local")); err != nil {
					t.Fatal(err)
				}
				preparePackFilesReporting([]*packload.Pack{p}, nil, ws, "podman", boot)
				assertLiveBootBinds(t, boot, p.Decl.Contributes[0].Into, false)
			}
			body, err := os.ReadFile(filepath.Join(outside, "keep"))
			if err != nil || string(body) != "untouched" {
				t.Fatal("changed host file")
			}
		})
	}
}

func TestLiveBootWritableBindRootsRetainDirectBinds(t *testing.T) {
	for _, dest := range []string{".config", ".local", ".ssh", ".yolo/bin", ".pi", ".extra"} {
		t.Run(dest, func(t *testing.T) {
			cfg := newConfig("writable_home_dirs", []any{".extra"})
			p, boot, ws := liveBootFixture(t, dest, true, cfg, ".pi")
			rel, _, ok := podmanPackFilesWorkspaceRel(dest, podmanWritableHomeBinds(cfg, []*packload.Pack{p}))
			if !ok {
				t.Fatal("missing bind shape")
			}
			if err := os.MkdirAll(filepath.Join(ws, rel), 0o755); err != nil {
				t.Fatal(err)
			}
			// The old implementation recorded this directory scaffold; it still must not be replaced.
			if err := savePackFilesMountpointManifest(filepath.Join(filepath.Dir(ws), packFilesMountpointManifestName), &packFilesMountpointManifest{Version: 1, Entries: map[string]packFilesMountpoint{rel: {Kind: "dir"}}}); err != nil {
				t.Fatal(err)
			}
			preparePackFilesReporting([]*packload.Pack{p}, nil, ws, "podman", boot)
			info, err := os.Lstat(filepath.Join(ws, rel))
			if err != nil || !info.IsDir() {
				t.Fatalf("bind-source directory replaced: %v %v", info, err)
			}
			if w := strings.Join(boot.warnings, " "); !strings.Contains(w, dest) || !strings.Contains(w, "yolo stop && yolo") {
				t.Fatalf("missing root warning: %s", w)
			}
			sk, err := buildHomeSkeleton(filepath.Join(evalTempDir(t), "skeleton"), []*packload.Pack{p}, cfg, nil, nil, boot)
			if err != nil {
				t.Fatal(err)
			}
			info, err = os.Lstat(filepath.Join(sk.dir, dest))
			if err != nil || !info.IsDir() {
				t.Fatalf("skeleton root changed: %v %v", info, err)
			}
			assertLiveBootBinds(t, boot, dest, false)
		})
	}
}

func TestLiveBootSkeletonRoutesAndBestEffortFallback(t *testing.T) {
	for _, dest := range []string{"support-dir", "support-file", ".local/share/support", ".config/support", ".yolo/bin/support", ".ssh/support", ".pi/agent/support", ".extra/support", "ctx/nested"} {
		t.Run(dest, func(t *testing.T) {
			cfg := newConfig("writable_home_dirs", []any{".extra", "ctx/nested/child"})
			p, boot, _ := liveBootFixture(t, dest, dest != "support-file", cfg, ".pi")
			sk, err := buildHomeSkeleton(filepath.Join(evalTempDir(t), "skeleton"), []*packload.Pack{p}, cfg, nil, nil, boot)
			if err != nil {
				t.Fatal(err)
			}
			routed := strings.HasPrefix(dest, "support-")
			if boot.routed[dest] != routed {
				t.Fatalf("routed=%v, want %v", boot.routed, routed)
			}
			if routed {
				got, err := os.Readlink(filepath.Join(sk.dir, dest))
				if err != nil || got != liveFilesTarget(boot.candidates[dest]) {
					t.Fatalf("skeleton link=%q %v", got, err)
				}
				staged := filepath.Join(boot.dir, "support", "current", filepath.FromSlash(dest))
				if dest == "support-dir" {
					staged = filepath.Join(staged, "revision")
				}
				if _, err := os.ReadFile(staged); err != nil {
					t.Fatalf("gen-0 not populated: %v", err)
				}
			}
			if dest == "ctx/nested" && len(sk.warnings) == 0 {
				t.Fatal("best-effort failure was not warned")
			}
			assertLiveBootBinds(t, boot, dest, routed)
		})
	}
}

func TestLiveBootNonEligibleDirectBindRetention(t *testing.T) {
	for _, dest := range []string{".cache/support", ".shared/support", ".bash_history", ".yolo-bootstrap.sh", ".yolo/bin/live/support", ".gitconfig", ".claude.json", ".bashrc"} {
		t.Run(dest, func(t *testing.T) {
			p, boot, _ := liveBootFixture(t, dest, false, nil)
			p.Decl.Contributes = append(p.Decl.Contributes, packdecl.Contribution{Kind: packdecl.KindState, At: ".shared", Scope: "machine"})
			var err error
			boot, err = prepareLiveFilesBoot(filepath.Join(evalTempDir(t), "excluded"), nil, []*packload.Pack{p}, boot.plan)
			if err != nil {
				t.Fatal(err)
			}
			if len(boot.candidates) != 0 {
				t.Fatalf("excluded destination staged: %v", boot.candidates)
			}
			sk, err := buildHomeSkeleton(filepath.Join(evalTempDir(t), "skeleton"), []*packload.Pack{p}, nil, nil, nil, boot)
			if err != nil {
				t.Fatal(err)
			}
			_ = sk
			assertLiveBootBinds(t, boot, dest, false)
		})
	}
	for _, kind := range []string{"built-tree", "multi-pack", "multi-target"} {
		t.Run(kind, func(t *testing.T) {
			p, boot, _ := liveBootFixture(t, "support", true, nil)
			m := &boot.plan.Mounts[0]
			switch kind {
			case "built-tree":
				m.Targets[0].Tree = "built-extension"
			case "multi-pack":
				m.Packs = append(m.Packs, "other")
			case "multi-target":
				m.Targets = append(m.Targets, m.Targets[0])
			}
			var err error
			boot, err = prepareLiveFilesBoot(filepath.Join(evalTempDir(t), "excluded"), nil, []*packload.Pack{p}, boot.plan)
			if err != nil {
				t.Fatal(err)
			}
			if len(boot.candidates) != 0 {
				t.Fatal("non-eligible tree staged")
			}
			assertLiveBootBinds(t, boot, "support", false)
		})
	}
}

func TestLiveBootDisabledRetainsDirectBinds(t *testing.T) {
	_, boot, _ := liveBootFixture(t, "support", true, nil)
	o := goldenOptions(evalTempDir(t), evalTempDir(t))
	for _, rt := range []string{"podman", "container"} {
		in := &assembleInput{rt: rt, packFilesPlan: boot.plan, liveFilesRouted: map[string]bool{"support": true}}
		if args := o.packFilesMountArgs(in); len(filesMounts(args, "support")) != 1 {
			t.Fatalf("%s missing disabled direct bind: %v", rt, args)
		}
		if args := plannedPackFilesBindArgs(boot.plan, rt); len(filesMounts(args, "support")) != 1 {
			t.Fatalf("%s missing planned direct bind: %v", rt, args)
		}
	}
}

func TestLiveBootFreshLaunchCallSites(t *testing.T) {
	body, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	ordered := []string{
		`if !o.Sealed && rt == "podman" && o.launchID() != ""`,
		`paths.LiveFilesDir(cname, o.launchID())`,
		`writePackTreeLiveFiles(o.packTree, o.launchID())`,
		`prepareLiveFilesBoot(`,
		`o.prepareWsState(cfg, loadedPacks, rt, liveBoot)`,
		`in.packFilesPlan = liveBoot.plan`,
		`in.liveFilesDir = liveBoot.dir`,
		`in.liveFilesRouted = liveBoot.routed`,
		`buildHomeSkeleton(paths.HomeSkeletonRoot(cname), in.packs, in.cfg, in.hostFiles, in.treeDirs, liveBoot)`,
		`liveBoot.recordRoutes()`,
		`o.assembleRunCmd(in)`,
	}
	for _, needle := range ordered {
		i := strings.Index(source, needle)
		if i < 0 {
			t.Fatalf("fresh launch missing or reordered %s", needle)
		}
		source = source[i+len(needle):]
	}
	body, err = os.ReadFile("prepare.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `preparePackFilesReporting(loadedPacks, o.patchedTreeDirs(), wsState, rt, live...)`) {
		t.Fatal("prepareWsState must pass routing to workspace preparation")
	}
	body, err = os.ReadFile("inheritscope.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `plannedPackFilesBindArgs(in.packFilesPlan, in.rt, routed)`) || !strings.Contains(string(body), `if in.liveFilesDir != ""`) {
		t.Fatal("destination preflight must use the assembly routing set only with an anchor")
	}
}

func TestLiveBootBootRecordCombinesOnlySuccessfulRoutes(t *testing.T) {
	root := evalTempDir(t)
	cfg := newConfig("writable_home_dirs", []any{"ctx/nested/child"})
	var packs []*packload.Pack
	for i, dest := range []string{".local/share/support", "support", ".ssh/user", "ctx/nested", ".config", ".cache/excluded"} {
		packs = append(packs, filesPack(t, fmt.Sprintf("support%d", i), "files", dest, map[string]string{"revision": "boot"}))
	}
	boot, err := prepareLiveFilesBoot(filepath.Join(root, "anchor"), cfg, packs, planPackFilesMounts(packs, nil, root))
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(root, ".yolo", "home")
	if err := os.MkdirAll(filepath.Join(ws, "ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteLiveBoot(t, filepath.Join(ws, "ssh", "user"), "user bytes")
	preparePackFilesReporting(packs, nil, ws, "podman", boot)
	if _, err := buildHomeSkeleton(filepath.Join(root, "skeleton"), packs, cfg, nil, nil, boot); err != nil {
		t.Fatal(err)
	}
	// Routing is not inferred from staging: all eligible candidates are staged, but only
	// these two have working links and may lose their direct bind.
	if err := boot.recordRoutes(); err != nil {
		t.Fatal(err)
	}
	routes, err := ReadLiveFilesRoutes(boot.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(routes.Routes) != 2 {
		t.Fatalf("recorded non-routed destinations: %+v", routes)
	}
	for i, dest := range []string{".local/share/support", "support", ".ssh/user", "ctx/nested", ".config", ".cache/excluded"} {
		_, recorded := routes.RouteFor(fmt.Sprintf("support%d", i), dest)
		if recorded != (i < 2) {
			t.Errorf("%s recorded=%v", dest, recorded)
		}
		in := &assembleInput{rt: "podman", packFilesPlan: boot.plan, liveFilesDir: boot.dir, liveFilesRouted: boot.routed}
		o := goldenOptions(root, root)
		for _, argv := range [][]string{plannedPackFilesBindArgs(boot.plan, "podman", boot.routed), o.packFilesMountArgs(in)} {
			if (len(filesMounts(argv, dest)) == 0) != recorded {
				t.Errorf("record and actual binds disagree for %s: %v", dest, argv)
			}
		}
	}
}

func TestLiveBootRootFileContributionPreservesOwnedDirectory(t *testing.T) {
	p, boot, ws := liveBootFixture(t, ".config", false, nil)
	path := filepath.Join(ws, "config")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(filepath.Dir(ws), packFilesMountpointManifestName)
	if err := savePackFilesMountpointManifest(manifest, &packFilesMountpointManifest{Version: 1, Entries: map[string]packFilesMountpoint{"config": {Kind: "dir"}}}); err != nil {
		t.Fatal(err)
	}
	preparePackFilesReporting([]*packload.Pack{p}, nil, ws, "podman", boot)
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("file contribution replaced host bind source: %v %v", info, err)
	}
	assertLiveBootBinds(t, boot, ".config", false)
	preparePackFilesReporting(nil, nil, ws, "podman")
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		t.Fatalf("dropping root contribution retired a bind source: %v %v", info, err)
	}
}

func TestLiveBootPrepareWsStateRoutesThroughLaunchCaller(t *testing.T) {
	p, boot, _ := liveBootFixture(t, ".yolo/bin/support", false, nil)
	root := evalTempDir(t)
	t.Setenv("HOME", root)
	o := goldenOptions(root, root)
	ws := o.prepareWsState(newConfig(), []*packload.Pack{p}, "podman", boot)
	got, err := os.Readlink(filepath.Join(ws, "yolo-bin", "support"))
	if err != nil || got != liveFilesTarget(boot.candidates[".yolo/bin/support"]) {
		t.Fatalf("prepareWsState did not route generated-script subtree: %q %v", got, err)
	}
	if !boot.routed[".yolo/bin/support"] {
		t.Fatal("prepareWsState lost routing result")
	}
}

// TestLiveFilesPreservesRelativeSiblingPaths pins that live-files stages each destination at its
// home-relative path under gen-0/<dest> so symlink realpaths preserve filenames, extensions, and
// sibling relative imports (e.g. extensions/tok-stats.ts -> ./tok-stats/pi-adapter.ts).
func TestLiveFilesPreservesRelativeSiblingPaths(t *testing.T) {
	root := evalTempDir(t)
	packRoot := filepath.Join(root, "pack")
	if err := os.MkdirAll(filepath.Join(packRoot, "ext/tok-stats"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packRoot, "ext/tok-stats.ts"), []byte("import './tok-stats/pi-adapter.ts'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packRoot, "ext/tok-stats/pi-adapter.ts"), []byte("export const ok = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := filesPack(t, "support", "files", "support-target", nil)
	p.Name = "yolo-packs/matt-mods"
	p.Root = packRoot
	p.Decl.Contributes = []packdecl.Contribution{
		{Kind: packdecl.KindFiles, From: "ext/tok-stats.ts", Into: ".pi/agent/extensions/tok-stats.ts"},
		{Kind: packdecl.KindFiles, From: "ext/tok-stats", Into: ".pi/agent/extensions/tok-stats"},
	}
	plan := planPackFilesMounts([]*packload.Pack{p}, nil, root)
	boot, err := prepareLiveFilesBoot(filepath.Join(root, "live-files"), newConfig(), []*packload.Pack{p}, plan)
	if err != nil {
		t.Fatalf("prepareLiveFilesBoot: %v", err)
	}
	packDir := LiveFilesPackDir(p.Name)
	entry := filepath.Join(boot.dir, packDir, "current", ".pi/agent/extensions/tok-stats.ts")
	sibling := filepath.Join(filepath.Dir(entry), "tok-stats", "pi-adapter.ts")
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("entry missing at home-relative path %s: %v", entry, err)
	}
	if _, err := os.Stat(sibling); err != nil {
		t.Fatalf("relative sibling missing from realpath dir %s: %v", sibling, err)
	}
}
