package stores

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

// aliasDisposition is a fixture whose paths cannot be confused with any temp
// root, so an assertion about "the host's bytes" can only be satisfied by the
// row this section adds.
func aliasDisposition(hostSrc, stranded string, aliased bool) hostcas.Disposition {
	d := hostcas.Disposition{
		Store: hostcas.Store{
			Name: "pants-lmdb-store", Tool: "pants", Root: hostcas.RootCache, JailRel: "pants/lmdb_store",
			ReclaimCommand: "rm -rf <path>",
			Evidence:       "digest-named blobs, verified",
		},
		Aliased:  aliased,
		Source:   hostSrc,
		Dest:     "/home/agent/.cache/pants/lmdb_store",
		Stranded: stranded,
		Code:     hostcas.CodeAliased,
	}
	if !aliased {
		d.Code = hostcas.CodeAbsent
		d.Reason = "this host has no pants store"
	}
	return d
}

// THE ANTI-DOUBLE-COUNT, and it is the property the whole section exists to
// protect: the host's own store must never be summed into yolo's footprint.
// stateStores folds the shared-cache section into the state dir's `cache/` row,
// so an alias row placed in that section would inflate yolo's total by a 27 G
// tree yolo does not own and cannot reclaim.
func TestAliasRowIsNeverCountedInYolosOwnCache(t *testing.T) {
	o, state := testOptions(t)
	hostSrc := filepath.Join(t.TempDir(), "host-cache", "pants", "lmdb_store")
	writeFile(t, filepath.Join(hostSrc, "data.mdb"), 4096)
	stranded := filepath.Join(state, "cache", "pants", "lmdb_store")
	writeFile(t, filepath.Join(stranded, "old.mdb"), 100)
	o.HostCAS = func() []hostcas.Disposition {
		return []hostcas.Disposition{aliasDisposition(hostSrc, stranded, true)}
	}

	rep := Inventory(o)
	alias := storeByKey(t, rep, "alias.pants-lmdb-store")
	if alias.Section != SectionAlias {
		t.Fatalf("alias row is in section %q, want %q — any other section is summed somewhere",
			alias.Section, SectionAlias)
	}
	if alias.Bytes != 4096 {
		t.Errorf("alias row bytes = %d, want the host store's 4096", alias.Bytes)
	}

	// The jail's own cache row must count ONLY the stranded copy.
	cacheRow := storeByKey(t, rep, "state.cache")
	if cacheRow.Bytes != 100 {
		t.Errorf("state.cache = %d bytes, want 100 (the stranded copy alone). The host's %d "+
			"bytes have been folded into yolo's own footprint.", cacheRow.Bytes, alias.Bytes)
	}
	pants := storeByKey(t, rep, "cache.pants")
	if pants.Bytes != 100 {
		t.Errorf("cache.pants = %d bytes, want 100 — the shared-cache section walks yolo's "+
			"tree, never the host's", pants.Bytes)
	}
}

// MUST NOT OFFER TO RECLAIM BYTES THE HOST OWNS. renderText's "what nothing
// reclaims" list filters on VerdictHuman precisely because that is the class a
// user could decide about on yolo's behalf; another owner's build cache is not
// in it, and §5.5's forbidden list is what says so.
func TestAliasRowIsNotOffered(t *testing.T) {
	o, state := testOptions(t)
	hostSrc := filepath.Join(t.TempDir(), "host-cache", "pants", "lmdb_store")
	writeFile(t, filepath.Join(hostSrc, "data.mdb"), 4096)
	o.HostCAS = func() []hostcas.Disposition {
		return []hostcas.Disposition{
			aliasDisposition(hostSrc, filepath.Join(state, "cache", "pants", "lmdb_store"), true),
		}
	}

	rep := Inventory(o)
	alias := storeByKey(t, rep, "alias.pants-lmdb-store")
	if alias.Verdict != VerdictNotOurs {
		t.Errorf("alias verdict = %q, want %q — anything else puts a host-owned store in the "+
			"reclaimable list", alias.Verdict, VerdictNotOurs)
	}
	if alias.Reclaimer.Func != "" {
		t.Errorf("alias row names reclaimer %q; yolo has none for the host user's own store",
			alias.Reclaimer.Func)
	}

	var buf strings.Builder
	o.Out = &buf
	renderText(rep, o)
	out := buf.String()
	nothing := out[strings.Index(out, "What nothing reclaims"):]
	if strings.Contains(nothing, "pants/lmdb_store") {
		t.Errorf("the host's store appears under \"what nothing reclaims\", which reads as an "+
			"offer to delete it:\n%s", nothing)
	}
	// It still has to be VISIBLE, in its own section, with the paths.
	if !strings.Contains(out, SectionAlias) || !strings.Contains(out, hostSrc) {
		t.Errorf("the alias is not legible in the report at all:\n%s", out)
	}
}

// The row must say WHAT HAPPENS TO THE STATE ALREADY ON DISK — the design's own
// completeness question. Migrated, ignored, or left to be reclaimed? Left to be
// reclaimed, by the age purge that already covers the subdir, and the row names
// the path so a user can act sooner.
func TestAliasedRowNamesTheStrandedCopyAndWhatReclaimsIt(t *testing.T) {
	o, state := testOptions(t)
	hostSrc := filepath.Join(t.TempDir(), "host-cache", "pants", "lmdb_store")
	writeFile(t, filepath.Join(hostSrc, "data.mdb"), 4096)
	stranded := filepath.Join(state, "cache", "pants", "lmdb_store")
	o.HostCAS = func() []hostcas.Disposition {
		return []hostcas.Disposition{aliasDisposition(hostSrc, stranded, true)}
	}

	alias := storeByKey(t, Inventory(o), "alias.pants-lmdb-store")
	for _, want := range []string{"ALIASED", "/home/agent/.cache/pants/lmdb_store", stranded,
		"stranded", "PurgeCacheByAge", "cache/pants"} {
		if !strings.Contains(alias.Note, want) {
			t.Errorf("the aliased row's note does not mention %q:\n%s", want, alias.Note)
		}
	}
}

// A DECLINE IS EXPLAINED, not omitted. §5.5's whole subject is the inventory
// "including what nothing reclaims", and a store yolo considered and refused is
// exactly the kind of fact that is otherwise invisible.
func TestDeclinedRowExplainsItselfAndReportsAbsent(t *testing.T) {
	o, state := testOptions(t)
	stranded := filepath.Join(state, "cache", "pants", "lmdb_store")
	missing := filepath.Join(t.TempDir(), "host-cache", "pants", "lmdb_store")
	o.HostCAS = func() []hostcas.Disposition {
		return []hostcas.Disposition{aliasDisposition(missing, stranded, false)}
	}

	alias := storeByKey(t, Inventory(o), "alias.pants-lmdb-store")
	if alias.Sizing != SizingAbsent {
		t.Errorf("a missing host store reported %q, want absent (§5.5: not an error)", alias.Sizing)
	}
	if !strings.Contains(alias.Note, "not aliased") || !strings.Contains(alias.Note, "no pants store") {
		t.Errorf("the declined row does not say why:\n%s", alias.Note)
	}
	if !strings.Contains(alias.Note, stranded) {
		t.Errorf("the declined row does not say where this jail keeps its own copy:\n%s", alias.Note)
	}
}

// A disposition with no resolvable host cache root still gets a row: naming the
// store and the reason is the useful answer, and a silently missing row would
// read as "yolo does not know about this store".
func TestRowSurvivesAnUnresolvableHostCacheRoot(t *testing.T) {
	o, _ := testOptions(t)
	d := aliasDisposition("", "", false)
	d.Code = hostcas.CodeNoCacheRoot
	d.Reason = "the launching user's cache directory could not be resolved"
	o.HostCAS = func() []hostcas.Disposition { return []hostcas.Disposition{d} }

	alias := storeByKey(t, Inventory(o), "alias.pants-lmdb-store")
	if alias.Sizing != SizingAbsent {
		t.Errorf("sizing = %q, want absent", alias.Sizing)
	}
	if !strings.Contains(alias.Note, "could not be resolved") {
		t.Errorf("note does not carry the reason:\n%s", alias.Note)
	}
}

// THE CALL-SITE PIN for the inventory: Inventory must ASK. Delete the
// aliasStores call and every assertion above still passes when run against
// aliasStores directly, which is the shape AGENTS.md names.
func TestInventoryAsksForTheAliasSection(t *testing.T) {
	o, state := testOptions(t)
	hostSrc := filepath.Join(t.TempDir(), "host-cache", "pants", "lmdb_store")
	writeFile(t, filepath.Join(hostSrc, "data.mdb"), 7)
	called := false
	o.HostCAS = func() []hostcas.Disposition {
		called = true
		return []hostcas.Disposition{
			aliasDisposition(hostSrc, filepath.Join(state, "cache", "pants", "lmdb_store"), true),
		}
	}

	rep := Inventory(o)
	if !called {
		t.Fatal("Inventory never consulted the host-CAS seam — the section is unreachable from " +
			"the command")
	}
	found := false
	for _, s := range rep.Stores {
		if s.Section == SectionAlias {
			found = true
		}
	}
	if !found {
		t.Error("no alias row in the report Inventory built")
	}
}

// The section has to reach --format json too: it is the form an agent parses,
// and a row that only exists in the text renderer is a row half the consumers
// cannot see.
func TestAliasRowIsInTheJSON(t *testing.T) {
	o, state := testOptions(t)
	hostSrc := filepath.Join(t.TempDir(), "host-cache", "pants", "lmdb_store")
	writeFile(t, filepath.Join(hostSrc, "data.mdb"), 11)
	o.HostCAS = func() []hostcas.Disposition {
		return []hostcas.Disposition{
			aliasDisposition(hostSrc, filepath.Join(state, "cache", "pants", "lmdb_store"), true),
		}
	}
	o.JSON = true
	var buf strings.Builder
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("Run = %d, want 0", rc)
	}
	var rep Report
	if err := json.Unmarshal([]byte(buf.String()), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, buf.String())
	}
	for _, s := range rep.Stores {
		if s.Key == "alias.pants-lmdb-store" {
			if s.Verdict != VerdictNotOurs || s.Section != SectionAlias {
				t.Errorf("json row = %+v, want section %q and verdict %q", s, SectionAlias, VerdictNotOurs)
			}
			return
		}
	}
	t.Errorf("no alias row in the JSON report: %s", buf.String())
}

// THE NOTE MAKES A CLAIM ABOUT internal/prune, so it is checked against prune's
// own list rather than trusted: an aliased row tells the reader that the stranded
// private copy is reclaimed by PurgeCacheByAge once its files age out. That is
// only true while the store's top-level cache segment is on the purge's subdir
// list, so the claim is made exactly for the stores whose segment is on it, and
// the content-addressed store (27 G of pants) must stay one of them.
//
// It is also the answer to "what happens to the state already on disk the day
// this ships": nothing is migrated and nothing is deleted by the alias — the
// bytes stop being read and are left to the reclaimer that covers them, or the
// note says none does.
func TestEveryRecognisedStoresStrandedCopyHasAReclaimer(t *testing.T) {
	covered := map[string]bool{}
	for _, sub := range prune.CachePurgeDefaultSubdirs {
		covered[sub] = true
	}
	for _, sub := range prune.CachePurgeHeavySubdirs {
		covered[sub] = true
	}
	for _, s := range hostcas.Stores {
		seg := s.CacheSegment()
		claims := strings.Contains(strandedReclaimer(s), "PurgeCacheByAge")
		if want := seg != "" && covered[seg]; claims != want {
			t.Errorf("hostcas.Stores[%q] (cache segment %q): the note claims PurgeCacheByAge=%v, "+
				"but prune's lists say %v", s.Name, seg, claims, want)
		}
	}
	if !covered[hostcas.Stores[0].CacheSegment()] {
		t.Errorf("the content-addressed store's segment %q left PurgeCacheByAge's list",
			hostcas.Stores[0].CacheSegment())
	}
}

// `yolo stores` has no readiness gate, so it asks `podman info` itself for
// OQ-BF11's ownership fact — through the Exec seam, only for podman, and an
// answer it cannot read is unknown (which declines every path-keyed store, as
// the launch does).
func TestPodmanOwnershipAsksPodmanInfo(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the ownership read is podman-on-Linux only; macOS answers unknown without asking")
	}
	for _, tc := range []struct {
		name string
		rt   string
		res  prune.ProbeResult
		want hostcas.Ownership
		asks bool
	}{
		{"rootless", "podman", prune.ProbeResult{Ran: true, Stdout: `{"host":{"security":{"rootless":true}}}`}, hostcas.OwnershipYours, true},
		{"rootful", "podman", prune.ProbeResult{Ran: true, Stdout: `{"host":{"security":{"rootless":false}}}`}, hostcas.OwnershipNotYours, true},
		{"podman failed", "podman", prune.ProbeResult{Ran: true, RC: 125}, hostcas.OwnershipUnknown, true},
		{"podman absent", "podman", prune.ProbeResult{}, hostcas.OwnershipUnknown, true},
		{"apple container", "container", prune.ProbeResult{Ran: true, Stdout: `{"host":{"security":{"rootless":true}}}`}, hostcas.OwnershipUnknown, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := false
			o := &Options{Exec: func(argv []string, _ time.Duration) prune.ProbeResult {
				asked = true
				if strings.Join(argv, " ") != tc.rt+" info --format json" {
					t.Errorf("asked %v, want `%s info --format json`", argv, tc.rt)
				}
				return tc.res
			}}
			if got := podmanOwnership(o, tc.rt); got != tc.want {
				t.Errorf("ownership = %d, want %d", got, tc.want)
			}
			if asked != tc.asks {
				t.Errorf("asked podman = %v, want %v", asked, tc.asks)
			}
		})
	}
}

// The default HostCAS reader hands hostcas the ownership answer: on a rootless
// podman with a host npm cache, the inventory's npm row says ALIASED.
func TestDefaultHostCASReaderPassesTheOwnershipFact(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the alias is never-macOS")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Every variable the npm store's host path or the scope guard reads, cleared so
	// the developer's own environment cannot move the store.
	for _, k := range []string{"XDG_CACHE_HOME", "XDG_CONFIG_HOME", "npm_config_cache", "NPM_CONFIG_CACHE"} {
		t.Setenv(k, "")
	}
	writeFile(t, filepath.Join(home, ".npm", "_cacache", "index"), 10)
	o := &Options{
		SelectedRuntime: func() string { return "podman" },
		Exec: func([]string, time.Duration) prune.ProbeResult {
			return prune.ProbeResult{Ran: true, Stdout: `{"host":{"security":{"rootless":true}}}`}
		},
		GlobalCache: func() string { return filepath.Join(t.TempDir(), "cache") },
	}
	fillDefaults(o)
	for _, d := range o.HostCAS() {
		if d.Store.Name == "npm-cacache" {
			if !d.Aliased {
				t.Errorf("npm not aliased on a rootless podman: %q %s", d.Code, d.Reason)
			}
			return
		}
	}
	t.Fatal("no npm-cacache disposition")
}

// Under seatbelt-self (run-as-you mode), `yolo stores` passes run-as-you facts to hostcas.Plan,
// so linked host caches report as ALIASED with macOS paths rather than declined as the separate
// sandbox account or printed with Linux container paths (/home/agent/..., /mise/...).
func TestMacosUserSelfHostCASReportsLinkedCachesAsAliasedWithMacOSPaths(t *testing.T) {
	root := t.TempDir()
	hostHome := filepath.Join(root, "you")
	ws := filepath.Join(root, "ws")
	wsHome := paths.SetupHomeState(ws, "seatbelt-self")
	machineRoot := paths.MacosUserMachineRootUnder(hostHome)

	t.Setenv("HOME", hostHome)
	for _, k := range []string{
		"XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME",
		"GOCACHE", "GOMODCACHE", "GOPATH", "UV_CACHE_DIR", "CARGO_HOME",
		"PIP_CACHE_DIR", "YARN_CACHE_FOLDER", "PNPM_HOME",
		"npm_config_cache", "NPM_CONFIG_CACHE", "MISE_DATA_DIR",
	} {
		t.Setenv(k, "")
	}

	// Populate host caches and link them in the run-as-you home / machine root.
	linked := []struct {
		key     string
		hostDir string
		dest    string
	}{
		{"alias.go-build-cache", filepath.Join(hostHome, "Library", "Caches", "go-build"), filepath.Join(machineRoot, "Library", "Caches", "go-build")},
		{"alias.go-mod-cache", filepath.Join(hostHome, "go", "pkg", "mod"), filepath.Join(wsHome, "go", "pkg", "mod")},
		{"alias.uv-cache", filepath.Join(hostHome, ".cache", "uv"), filepath.Join(machineRoot, ".cache", "uv")},
		{"alias.cargo-registry", filepath.Join(hostHome, ".cargo", "registry"), filepath.Join(wsHome, ".cargo", "registry")},
	}
	for _, l := range linked {
		writeFile(t, filepath.Join(l.hostDir, "entry"), 64)
		if err := os.MkdirAll(filepath.Dir(l.dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(l.hostDir, l.dest); err != nil {
			t.Fatal(err)
		}
	}

	state := filepath.Join(root, "state")
	o := Options{
		NoRecord:        true,
		Workspace:       ws,
		IsMacOS:         func() bool { return true },
		SelectedRuntime: func() string { return "macos-user" },
		MacosUserMode:   func() macosuser.Mode { return macosuser.ModeSelf },
		SelectedSetup:   func() string { return "seatbelt-self" },
		hostPlatform:    hostcas.DarwinJailPlatform(),
		GlobalStorage:   func() string { return state },
		GlobalCache:     func() string { return filepath.Join(state, "cache") },
		SamplesDir:      func() string { return filepath.Join(state, "stores") },
		MiseStore:       func() string { return filepath.Join(state, "mise") },
		MacosUser:       func() MacosUserRoots { return MacosUserRoots{} },
		NixStore:        filepath.Join(root, "nix-store"),
	}
	rep := Inventory(o)

	for _, l := range linked {
		row := storeByKey(t, rep, l.key)
		if row.Section != SectionAlias {
			t.Fatalf("%s: section = %q, want %q", l.key, row.Section, SectionAlias)
		}
		if !strings.HasPrefix(row.Note, "ALIASED (writable) at "+l.dest) {
			t.Errorf("%s: note = %q, want prefix %q", l.key, row.Note, "ALIASED (writable) at "+l.dest)
		}
		if strings.Contains(row.Note, "separate sandbox account") {
			t.Errorf("%s: note still claims separate sandbox account:\n%s", l.key, row.Note)
		}
	}

	for _, s := range rep.Stores {
		if s.Section != SectionAlias {
			continue
		}
		if strings.Contains(s.Note, "/home/agent/") || strings.Contains(s.Note, " /mise/") || strings.HasPrefix(s.Note, "/mise/") {
			t.Errorf("%s: alias note contains Linux container path:\n%s", s.Key, s.Note)
		}
		if strings.Contains(s.Path, "/home/agent/") || strings.HasPrefix(s.Path, "/mise/") {
			t.Errorf("%s: alias path contains Linux container path: %q", s.Key, s.Path)
		}
	}

	// Account mode still declines with the separate sandbox account reason.
	o.MacosUserMode = func() macosuser.Mode { return macosuser.ModeAccount }
	accRep := Inventory(o)
	row := storeByKey(t, accRep, "alias.go-build-cache")
	if !strings.Contains(row.Note, "separate sandbox account") {
		t.Errorf("account mode note = %q, want separate sandbox account decline", row.Note)
	}
}

// A per-workspace store's private copy is named through paths.HomeSurfaces: the
// jail's ~/.local is the overlay's `local`, not `.local`.
func TestPerWorkspaceStrandedUsesTheOverlayMapping(t *testing.T) {
	for dest, want := range map[string]string{
		"/home/agent/.local/share/pnpm/store": "each workspace's .yolo/setups/<setup>/home/local/share/pnpm/store",
		"/home/agent/go/pkg/mod":              "each workspace's .yolo/setups/<setup>/home/go/pkg/mod",
	} {
		if got := perWorkspaceStranded(dest); got != want {
			t.Errorf("perWorkspaceStranded(%q) = %q, want %q", dest, got, want)
		}
	}
}

// darwinAliasFixture is one seatbelt-self run-as-you disposition whose Dest is a
// real host path, with Stranded == Dest as hostcas sets it in this mode.
func darwinAliasFixture(t *testing.T, store, dest string) (Options, hostcas.Disposition) {
	t.Helper()
	root := t.TempDir()
	var st hostcas.Store
	for _, s := range hostcas.Stores {
		if s.Name == store {
			st = s
		}
	}
	src := filepath.Join(root, "host", store)
	writeFile(t, filepath.Join(src, "entry"), 64)
	d := hostcas.Disposition{Store: st, Aliased: true, Darwin: true, Source: src,
		Dest: filepath.Join(root, dest), Stranded: filepath.Join(root, dest), Code: hostcas.CodeAliased}
	o, _ := testOptions(t)
	o.Workspace = filepath.Join(root, "ws")
	o.SelectedSetup = func() string { return "seatbelt-self" }
	o.HostCAS = func() []hostcas.Disposition { return []hostcas.Disposition{d} }
	return o, d
}

// A warm private npm cache is retired aside on launch, so the row must not say a launch leaves it.
func TestDarwinNpmAliasRowDescribesRetirement(t *testing.T) {
	o, d := darwinAliasFixture(t, "npm-cacache", "machine/.npm/_cacache")
	if err := os.MkdirAll(paths.SetupHomeState(o.Workspace, "seatbelt-self"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(d.Dest, "warm"), 10)
	n := storeByKey(t, Inventory(o), "alias.npm-cacache").Note
	if strings.Contains(n, "ONLY IF") || strings.Contains(n, "leaves a non-empty") ||
		!strings.Contains(n, "will be aliased at the next launch") || !strings.Contains(n, paths.RetiredNpmCachePrefix) ||
		!strings.Contains(n, "yolo prune") {
		t.Errorf("npm warm dir: %s", n)
	}
}

// Fix 1 and 2: the row reports what lstat finds, and never calls Dest its own
// "former private copy".
func TestDarwinAliasRowReportsOnDiskState(t *testing.T) {
	o, d := darwinAliasFixture(t, "uv-cache", "machine/.cache/uv")
	key := "alias.uv-cache"
	if err := os.MkdirAll(paths.SetupHomeState(o.Workspace, "seatbelt-self"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Missing destination: a launch would lay it.
	if n := storeByKey(t, Inventory(o), key).Note; !strings.Contains(n, "will be aliased at the next launch") {
		t.Errorf("missing dest: %s", n)
	}
	// Real non-empty directory: not aliased yet, and named as the private copy.
	writeFile(t, filepath.Join(d.Dest, "warm"), 10)
	n := storeByKey(t, Inventory(o), key).Note
	if strings.HasPrefix(n, "ALIASED") || !strings.Contains(n, "ONLY IF") || !strings.Contains(n, "neither moved aside nor deleted") {
		t.Errorf("real dir: %s", n)
	}
	// A link: ALIASED, and no stranded claim.
	if err := os.RemoveAll(d.Dest); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(d.Source, d.Dest); err != nil {
		t.Fatal(err)
	}
	n = storeByKey(t, Inventory(o), key).Note
	if !strings.HasPrefix(n, "ALIASED (writable) at "+d.Dest) {
		t.Errorf("link: %s", n)
	}
	if strings.Contains(n, "former private copy") || strings.Contains(n, "now stranded") {
		t.Errorf("Stranded == Dest reported as a former private copy: %s", n)
	}
	// Fix 4: the machine tier is machine-wide.
	if !strings.Contains(n, "MACHINE-WIDE") {
		t.Errorf("machine-tier alias not marked machine-wide: %s", n)
	}
}

func TestDarwinAliasRowNotLaunchedHere(t *testing.T) {
	o, d := darwinAliasFixture(t, "go-mod-cache", "ws-home/go/pkg/mod")
	// No sandbox home exists for the workspace.
	n := storeByKey(t, Inventory(o), "alias.go-mod-cache").Note
	if !strings.Contains(n, "not launched here") || strings.Contains(n, "MACHINE-WIDE") {
		t.Errorf("no sandbox home: %s", n)
	}
	// No workspace at all: a "~/" destination.
	d.Dest, d.Stranded = "~/go/pkg/mod", ""
	o.HostCAS = func() []hostcas.Disposition { return []hostcas.Disposition{d} }
	if n := storeByKey(t, Inventory(o), "alias.go-mod-cache").Note; !strings.Contains(n, "not launched here") {
		t.Errorf("~ dest: %s", n)
	}
}

// Fix 3: the row's name is a darwin path under seatbelt-self.
func TestDarwinAliasRowLabelUsesDarwinPaths(t *testing.T) {
	for store, want := range map[string]string{
		"pnpm-store": "~/Library/pnpm/store", "go-mod-cache": "~/go/pkg/mod",
		"cargo-registry": "~/.cargo/registry", "mise-downloads": "~/.yolo/mise/downloads",
		"npm-cacache": "npm/_cacache", "uv-cache": "uv", "go-build-cache": "go-build",
	} {
		o, _ := darwinAliasFixture(t, store, "x/"+store)
		if got := storeByKey(t, Inventory(o), "alias."+store).Name; got != want {
			t.Errorf("%s: name = %q, want %q", store, got, want)
		}
	}
}

// Every alias row expands <path> to its resolved host path, names its host tool as owner,
// and never names `yolo prune`: the host tool owns these bytes (SB-D7).
func TestAliasRowsExpandPathAndNeverNameYoloPrune(t *testing.T) {
	_, rep := ownershipFixture(t)
	found := 0
	for _, s := range rep.Stores {
		if !strings.HasPrefix(s.Key, "alias.") {
			continue
		}
		found++
		if strings.Contains(s.ReclaimCommand, "<path>") {
			t.Errorf("%s: <path> not expanded in %q", s.Key, s.ReclaimCommand)
		}
		if strings.Contains(s.ReclaimCommand, "yolo prune") {
			t.Errorf("%s names yolo prune: %q", s.Key, s.ReclaimCommand)
		}
		if s.Owner != "host (pants)" {
			t.Errorf("%s owner = %q, want host (pants)", s.Key, s.Owner)
		}
		if !strings.Contains(s.ReclaimCommand, s.Path) {
			t.Errorf("%s command %q does not name its path %q", s.Key, s.ReclaimCommand, s.Path)
		}
	}
	if found == 0 {
		t.Fatal("fixture produced no alias rows")
	}
}
