package paths

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestHomeResolution pins the audit-confirmed Python Path.home() parity: the
// paths constants must stay ABSOLUTE even when $HOME is unset or empty
// (Go's os.UserHomeDir would error there and yield relative paths).
func TestHomeResolution(t *testing.T) {
	orig, had := os.LookupEnv("HOME")
	t.Cleanup(func() {
		if had {
			os.Setenv("HOME", orig)
		} else {
			os.Unsetenv("HOME")
		}
	})

	// $HOME set and non-empty -> $HOME.
	os.Setenv("HOME", "/home/someone")
	if got := home(); got != "/home/someone" {
		t.Errorf("home() with HOME=/home/someone = %q, want /home/someone", got)
	}
	if got := GlobalStorage(); got != "/home/someone/.local/share/yolo-jail" {
		t.Errorf("GlobalStorage = %q", got)
	}

	// $HOME empty -> "/" (Python expanduser: userhome="" then `or "/"`).
	os.Setenv("HOME", "")
	if got := home(); got != "/" {
		t.Errorf("home() with HOME='' = %q, want /", got)
	}
	if got := GlobalStorage(); got != "/.local/share/yolo-jail" {
		t.Errorf("GlobalStorage with empty HOME = %q, want /.local/share/yolo-jail", got)
	}

	// $HOME unset -> passwd database home (Python pwd.getpwuid), which must be
	// absolute — never a relative path.
	os.Unsetenv("HOME")
	got := home()
	if got == "" || got[0] != '/' {
		t.Errorf("home() with HOME unset = %q, want an absolute passwd-db path", got)
	}
	// Sanity: it should match the current user's passwd home when available.
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		if got != u.HomeDir {
			t.Errorf("home() unset = %q, want passwd home %q", got, u.HomeDir)
		}
	}
}

// The conventional local pack sits BESIDE config.jsonc, and is DERIVED from it. That is the
// whole argument for the location — user-scope yolo config already lives there, so the
// convention extends an existing one rather than inventing a second place to remember — and a
// pair of independently-spelled suffixes could drift apart while both looked right.
func TestLocalPackDirIsBesideTheUserConfig(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	if got, want := LocalPackDir(), "/home/someone/.config/yolo-jail/local"; got != want {
		t.Errorf("LocalPackDir = %q, want %q", got, want)
	}
	if got, want := filepath.Dir(LocalPackDir()), filepath.Dir(UserConfigPath()); got != want {
		t.Errorf("LocalPackDir's parent %q is not the user config's dir %q — the convention is "+
			"\"beside config.jsonc\", so the two must share a parent by construction", got, want)
	}
	// Absolute even in a stripped environment, like every other path helper (see
	// TestHomeResolution): a relative pack root would be resolved against the process's cwd.
	t.Setenv("HOME", "")
	if got := LocalPackDir(); got[0] != '/' {
		t.Errorf("LocalPackDir with an empty HOME = %q, want an absolute path", got)
	}
}

// Codex's vendor installer splits one installation across ~/.local/bin and a payload under
// ~/.codex. Capture and prune need the payload, but mounting all of ~/.codex as an installed
// program surface would also classify mutable auth, sessions, and SQLite state as program bytes.
func TestInstalledProgramSurfacesIncludeOnlyCodexStandalonePayload(t *testing.T) {
	got := InstalledProgramSurfaces()
	want := HomeSurface{Subtree: filepath.Join("codex", "packages", "standalone"), HomeRel: filepath.Join(".codex", "packages", "standalone")}
	if !slices.Contains(got, want) {
		t.Fatalf("InstalledProgramSurfaces() = %+v, missing %+v", got, want)
	}
	for _, surface := range got {
		if surface.HomeRel == ".codex" {
			t.Fatalf("InstalledProgramSurfaces() includes all of mutable .codex: %+v", got)
		}
	}
	if slices.Contains(HomeSurfaces(), want) {
		t.Fatalf("HomeSurfaces() includes nested Codex payload %+v; it is already inside the pack state mount", want)
	}
}

// TestServiceEndpointConstants pins the producer/consumer contract for a host
// service's published endpoint file.
//
// These are pinned rather than trusted because the repo has already paid for a
// drifted name once: CgdSocketName's own comment records a refactor that kept a
// legacy spelling here and silently disabled the cgroup delegate in every jail.
// The run pipeline writes YOLO_SERVICE_<NAME>_ENDPOINT; yolo-ps, the OAuth
// terminator and the entrypoint's generated clients read it. Nothing catches a
// mismatch at build time.
func TestServiceEndpointConstants(t *testing.T) {
	if ServiceEndpointExt != ".endpoint" {
		t.Errorf("ServiceEndpointExt = %q, want \".endpoint\"", ServiceEndpointExt)
	}
	if ServiceEnvVarPrefix != "YOLO_SERVICE_" {
		t.Errorf("ServiceEnvVarPrefix = %q", ServiceEnvVarPrefix)
	}
	if ServiceEnvVarSuffix != "_ENDPOINT" {
		t.Errorf("ServiceEnvVarSuffix = %q", ServiceEnvVarSuffix)
	}
	// The composed name a consumer actually reads.
	if got, want := ServiceEnvVarPrefix+"HOST_PROCESSES"+ServiceEnvVarSuffix,
		"YOLO_SERVICE_HOST_PROCESSES_ENDPOINT"; got != want {
		t.Errorf("composed env var = %q, want %q", got, want)
	}
	// _SOCKET must not creep back as a second, drifting spelling.
	if ServiceEnvVarSuffix == "_SOCKET" {
		t.Error("the endpoint env var still says _SOCKET; the value is a file path, not a socket")
	}
}

// TestCgdEndpointNameIsComposed keeps the delegate's endpoint filename derived
// from its loophole name, for the same reason CgdSocketName is. Two independently
// spelled strings can both look right while naming different files.
func TestCgdEndpointNameIsComposed(t *testing.T) {
	if got, want := CgdEndpointName, "cgroup-delegate.endpoint"; got != want {
		t.Errorf("CgdEndpointName = %q, want %q", got, want)
	}
	if CgdEndpointName != BuiltinCgroupLoopholeName+ServiceEndpointExt {
		t.Errorf("CgdEndpointName %q is not composed from BuiltinCgroupLoopholeName %q + %q",
			CgdEndpointName, BuiltinCgroupLoopholeName, ServiceEndpointExt)
	}
	// The socket name and the endpoint name must name DIFFERENT files: during the
	// migration both spellings exist, and collapsing them would make a jail dial
	// an endpoint file as a socket.
	if CgdEndpointName == CgdSocketName {
		t.Error("CgdEndpointName and CgdSocketName are the same string")
	}
}

// TestJailHostServicesDirIsStable pins the in-jail mount point every consumer
// hardcodes in its own error text and every manifest's jail_endpoint must sit
// under.
func TestJailHostServicesDirIsStable(t *testing.T) {
	if got, want := JailHostServicesDir, "/run/yolo-services"; got != want {
		t.Errorf("JailHostServicesDir = %q, want %q", got, want)
	}
	if got, want := JailHostServicesDir+"/"+CgdEndpointName,
		"/run/yolo-services/cgroup-delegate.endpoint"; got != want {
		t.Errorf("composed delegate endpoint path = %q, want %q", got, want)
	}
}

// TestJailShortHashAndHostServicesDir pins the per-jail key and directory by
// VALUE, not by re-deriving them.
//
// Three packages carried hand-copied implementations of this hash before it moved
// here: the run pipeline (which creates the directory and spawns the relay),
// internal/cli/check (which probes them) and internal/prune (whose reap matches a
// broker-relay pid file back to a LIVE CONTAINER NAME through exactly this value).
// A drift there does not fail loudly — it either orphans every relay forever or
// kills a live one. Recomputing sha1 in the assertion would pin nothing, so the
// expected strings are literals taken from the shipped behaviour.
func TestJailShortHashAndHostServicesDir(t *testing.T) {
	// sha1("yolo-ws-abcd1234") = 0420db187f015c2f... (verified against sha1sum),
	// truncated to 8 hex chars.
	const cname = "yolo-ws-abcd1234"
	const wantHash = "0420db18"
	if got := JailShortHash(cname); got != wantHash {
		t.Errorf("JailShortHash(%q) = %q, want %q", cname, got, wantHash)
	}
	if got, want := HostServicesDirName(wantHash), "yolo-host-services-0420db18"; got != want {
		t.Errorf("HostServicesDirName = %q, want %q", got, want)
	}
	if got, want := HostServicesDir(cname, false), "/tmp/yolo-host-services-0420db18"; got != want {
		t.Errorf("HostServicesDir = %q, want %q", got, want)
	}
	// Distinct names must not collide into one directory: two jails sharing a
	// host-services dir would share each other's endpoint files, and each of those
	// carries a bearer token.
	if HostServicesDir("yolo-a", false) == HostServicesDir("yolo-b", false) {
		t.Error("two container names produced the same host-services dir")
	}
}

// TestHostServicesDirFollowsTheSingletonDir: a test package's host-singleton isolation
// (testsupport.IsolateHostSingletons) must carry the per-jail host-services dirs with it,
// or every test that starts host services writes /tmp/yolo-host-services-<8hex> on the
// machine path and the ones that never tear down leave it there.
func TestHostServicesDirFollowsTheSingletonDir(t *testing.T) {
	prev := HostSingletonDir
	t.Cleanup(func() { HostSingletonDir = prev })
	HostSingletonDir = "/tmp/ys-isolated"
	if got, want := HostServicesDir("yolo-ws-abcd1234", false),
		"/tmp/ys-isolated/yolo-host-services-0420db18"; got != want {
		t.Errorf("HostServicesDir = %q, want %q: it does not follow HostSingletonDir", got, want)
	}
}

// TestSessionHostServicesDirsNeverMatchAJailsDir: a macos-user session's own dir is the jail's
// dir name plus a dash and a suffix, and the session sweep's glob matches that family and not
// the container jail's dir, which has nothing after its hash. A glob that matched both would let
// the session sweep, which removes on its own liveness evidence, reach a container's endpoints.
func TestSessionHostServicesDirsNeverMatchAJailsDir(t *testing.T) {
	prev := HostSingletonDir
	t.Cleanup(func() { HostSingletonDir = prev })
	HostSingletonDir = "/tmp/ys-isolated"
	const cname = "yolo-ws-abcd1234"
	if got, want := HostServicesSessionPrefix(cname), "yolo-host-services-0420db18-"; got != want {
		t.Errorf("HostServicesSessionPrefix = %q, want %q", got, want)
	}
	if got := HostServicesBase(false); got != "/tmp/ys-isolated" {
		t.Errorf("HostServicesBase = %q: it does not follow HostSingletonDir", got)
	}
	glob := HostServicesSessionGlob(HostServicesBase(false))
	session := filepath.Join(HostServicesBase(false), HostServicesSessionPrefix(cname)+"123456")
	if ok, _ := filepath.Match(glob, session); !ok {
		t.Errorf("the session glob %q does not match a session dir %q", glob, session)
	}
	if ok, _ := filepath.Match(glob, HostServicesDir(cname, false)); ok {
		t.Errorf("the session glob %q matches the container jail's dir %q", glob, HostServicesDir(cname, false))
	}
}

func TestUserConfigPathFallsBackToJSON(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	// Neither exists -> returns config.jsonc default path
	wantJSONC := filepath.Join(tmp, ".config/yolo-jail/config.jsonc")
	if got := UserConfigPath(); got != wantJSONC {
		t.Errorf("UserConfigPath() = %q, want %q", got, wantJSONC)
	}

	// Create config.json only -> returns config.json
	cfgDir := filepath.Join(tmp, ".config/yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	jsonPath := filepath.Join(cfgDir, "config.json")
	if err := os.WriteFile(jsonPath, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := UserConfigPath(); got != jsonPath {
		t.Errorf("UserConfigPath() = %q, want %q", got, jsonPath)
	}

	// Create config.jsonc -> returns config.jsonc (jsonc takes precedence)
	if err := os.WriteFile(wantJSONC, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := UserConfigPath(); got != wantJSONC {
		t.Errorf("UserConfigPath() = %q, want %q", got, wantJSONC)
	}
}

// TestWrapDirUnderExplicitHome pins the host wrapper dir's location AND the reason it
// takes an explicit home: `apply` renders into a home it was handed, so a wrap dir
// derived from $HOME would write into the invoking user's real state dir the moment the
// two differ. The Under form must therefore ignore $HOME entirely.
func TestWrapDirUnderExplicitHome(t *testing.T) {
	orig, had := os.LookupEnv("HOME")
	t.Cleanup(func() {
		if had {
			os.Setenv("HOME", orig)
		} else {
			os.Unsetenv("HOME")
		}
	})
	os.Setenv("HOME", "/home/invoking-user")

	const rendered = "/tmp/rendered-home"
	want := "/tmp/rendered-home/.local/share/yolo-jail/bin/wrap"
	if got := WrapDirUnder(rendered); got != want {
		t.Errorf("WrapDirUnder(%q) = %q, want %q", rendered, got, want)
	}
	if got := GeneratedBinDirUnder(rendered); got != "/tmp/rendered-home/.local/share/yolo-jail/bin" {
		t.Errorf("GeneratedBinDirUnder(%q) = %q", rendered, got)
	}

	// The $HOME-reading form stays consistent with GlobalStorage.
	if got, want := WrapDir(), filepath.Join(GlobalStorage(), "bin", "wrap"); got != want {
		t.Errorf("WrapDir() = %q, want %q", got, want)
	}
}

// TestCapturesDirUnderExplicitHome pins the install-capture store's location and its Under form.
//
// The pair exists for the reason GlobalStorageUnder documents — a caller that has already resolved
// which home it is writing into must not re-derive it from $HOME — and the location matters on its
// own: a capture is admitted by renaming a staging tree into it, so the store and its staging area
// have to be one directory on one filesystem, not /tmp plus a copy.
func TestCapturesDirUnderExplicitHome(t *testing.T) {
	t.Setenv("HOME", "/home/invoking-user")

	const rendered = "/tmp/rendered-home"
	if got, want := CapturesDirUnder(rendered), "/tmp/rendered-home/.local/share/yolo-jail/captures"; got != want {
		t.Errorf("CapturesDirUnder(%q) = %q, want %q", rendered, got, want)
	}
	if got, want := CapturesDir(), "/home/invoking-user/.local/share/yolo-jail/captures"; got != want {
		t.Errorf("CapturesDir() = %q, want %q", got, want)
	}
	// A sibling of PacksDir, and for the same reason: both hold third-party bytes fetched once
	// per MACHINE, whose per-workspace effects live elsewhere.
	if got, want := filepath.Dir(CapturesDir()), filepath.Dir(PacksDir()); got != want {
		t.Errorf("captures and packs must share a parent: %q vs %q", got, want)
	}
}

// TestHomeSurfacesPinsBothSpellings pins the pair list itself: the two names for each of the
// three per-workspace dirs that hold installed programs.
//
// It is pinned here rather than left to its callers because the mapping is NOT derivable —
// `npm-global` becomes `.npm-global` and `go` stays `go` — and two subsystems act on it from
// opposite sides: prune walks the host spelling, install-capture walks the jail spelling. A
// silent edit to either column would make one of them walk a directory the other does not.
func TestHomeSurfacesPinsBothSpellings(t *testing.T) {
	want := []HomeSurface{
		{Subtree: "npm-global", HomeRel: ".npm-global"},
		{Subtree: "local", HomeRel: ".local"},
		{Subtree: "go", HomeRel: "go"},
	}
	got := HomeSurfaces()
	if len(got) != len(want) {
		t.Fatalf("HomeSurfaces() = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("HomeSurfaces()[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	// The returned slice is the caller's: a caller that sorts or filters it must not be
	// editing the next caller's list.
	got[0].Subtree = "clobbered"
	if HomeSurfaces()[0].Subtree != "npm-global" {
		t.Error("HomeSurfaces() hands out a shared backing array")
	}
}

// TreeCopyRootFor, from a launch's pack tree, names the same directory TreeCopyRoot does from the
// cname, so the launch that copies and anything that cleans up by cname agree.
func TestTreeCopyRootForAPackTreeIsTheWorkspacesTreeCopyRoot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tree := filepath.Join(PackTreeRoot("yolo-ws-1"), "20261018T000000Z-1")
	if got, want := TreeCopyRootFor(tree), TreeCopyRoot("yolo-ws-1"); got != want {
		t.Fatalf("TreeCopyRootFor(%q) = %q, want %q", tree, got, want)
	}
}

// TestMacosUserMachineRootIsItsOwnStore pins MMP-D6: the run-as-you machine root is its own
// state-dir child, never inside or around the shared cache, mise or home store that podman jails
// on the same Mac fill with Linux files.
func TestMacosUserMachineRootIsItsOwnStore(t *testing.T) {
	t.Setenv("HOME", "/Users/you")
	got := MacosUserMachineRoot()
	if want := filepath.Join(GlobalStorage(), "macos-user"); got != want {
		t.Errorf("MacosUserMachineRoot() = %q, want %q", got, want)
	}
	for _, shared := range []string{GlobalCache(), GlobalMise(), GlobalHome()} {
		if scopeUnderOrEqual(got, shared) || scopeUnderOrEqual(shared, got) {
			t.Errorf("the machine root %s overlaps the shared store %s", got, shared)
		}
	}
}

func TestHostScratchDir(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	got := HostScratchDir()
	want := filepath.Join(GlobalStorage(), "scratch")
	if got != want {
		t.Errorf("HostScratchDir() = %q, want %q", got, want)
	}
	if scopeUnderOrEqual(got, GlobalCache()) || scopeUnderOrEqual(GlobalCache(), got) {
		t.Errorf("HostScratchDir() %q overlaps GlobalCache() %q", got, GlobalCache())
	}
	if !scopeUnderOrEqual(got, GlobalStorage()) {
		t.Errorf("HostScratchDir() %q is not under GlobalStorage() %q", got, GlobalStorage())
	}
	if gotUnder := HostScratchDirUnder("/custom/home"); gotUnder != "/custom/home/.local/share/yolo-jail/scratch" {
		t.Errorf("HostScratchDirUnder = %q", gotUnder)
	}
	t.Setenv("HOME", "")
	if empty := HostScratchDir(); empty != "" {
		t.Errorf("HostScratchDir() with empty HOME = %q, want empty", empty)
	}
}

func TestSealedBuildCacheDir(t *testing.T) {
	if SealedBuildCacheLeaf != "build-cache" {
		t.Fatalf("SealedBuildCacheLeaf = %q, want %q", SealedBuildCacheLeaf, "build-cache")
	}
	t.Setenv("HOME", "/home/someone")
	got := SealedBuildCacheDir()
	want := filepath.Join(GlobalStorage(), "build-cache")
	if got != want {
		t.Errorf("SealedBuildCacheDir() = %q, want %q", got, want)
	}
	if !scopeUnderOrEqual(got, GlobalStorage()) {
		t.Errorf("SealedBuildCacheDir() %q is not under GlobalStorage() %q", got, GlobalStorage())
	}
	for _, shared := range []string{GlobalCache(), GlobalHome(), GlobalMise()} {
		if scopeUnderOrEqual(got, shared) || scopeUnderOrEqual(shared, got) {
			t.Errorf("SealedBuildCacheDir() %q overlaps %q", got, shared)
		}
	}
	if gotUnder := SealedBuildCacheDirUnder("/custom/home"); gotUnder != "/custom/home/.local/share/yolo-jail/build-cache" {
		t.Errorf("SealedBuildCacheDirUnder = %q", gotUnder)
	}
	t.Setenv("HOME", "")
	if empty := SealedBuildCacheDir(); empty != "" {
		t.Errorf("SealedBuildCacheDir() with empty HOME = %q, want empty", empty)
	}
}

func TestSealedKeyedCacheDir(t *testing.T) {
	if SealedKeyedCacheLeaf != "build-cache-keyed" {
		t.Fatalf("SealedKeyedCacheLeaf = %q, want %q", SealedKeyedCacheLeaf, "build-cache-keyed")
	}
	t.Setenv("HOME", "/home/someone")
	got := SealedKeyedCacheDir()
	want := filepath.Join(GlobalStorage(), "build-cache-keyed")
	if got != want {
		t.Errorf("SealedKeyedCacheDir() = %q, want %q", got, want)
	}
	if !scopeUnderOrEqual(got, GlobalStorage()) {
		t.Errorf("SealedKeyedCacheDir() %q is not under GlobalStorage() %q", got, GlobalStorage())
	}
	for _, other := range []string{GlobalCache(), GlobalHome(), GlobalMise(), SealedBuildCacheDir()} {
		if scopeUnderOrEqual(got, other) || scopeUnderOrEqual(other, got) {
			t.Errorf("SealedKeyedCacheDir() %q overlaps %q", got, other)
		}
	}
	if gotUnder := SealedKeyedCacheDirUnder("/custom/home"); gotUnder != "/custom/home/.local/share/yolo-jail/build-cache-keyed" {
		t.Errorf("SealedKeyedCacheDirUnder = %q", gotUnder)
	}
	t.Setenv("HOME", "")
	if empty := SealedKeyedCacheDir(); empty != "" {
		t.Errorf("SealedKeyedCacheDir() with empty HOME = %q, want empty", empty)
	}
}

func TestSharedArtifactsDir(t *testing.T) {
	if SharedArtifactsLeaf != "artifacts" {
		t.Fatalf("SharedArtifactsLeaf = %q, want %q", SharedArtifactsLeaf, "artifacts")
	}
	if JailSharedArtifactsDir != "/var/lib/yolo-artifacts/ro" {
		t.Fatalf("JailSharedArtifactsDir = %q, want /var/lib/yolo-artifacts/ro", JailSharedArtifactsDir)
	}
	t.Setenv("HOME", "/home/someone")
	got := SharedArtifactsDir()
	want := filepath.Join(GlobalStorage(), "artifacts")
	if got != want {
		t.Errorf("SharedArtifactsDir() = %q, want %q", got, want)
	}
	if !scopeUnderOrEqual(got, GlobalStorage()) {
		t.Errorf("SharedArtifactsDir() %q is not under GlobalStorage() %q", got, GlobalStorage())
	}
	for _, rw := range []string{GlobalCache(), GlobalHome(), GlobalMise()} {
		if scopeUnderOrEqual(got, rw) || scopeUnderOrEqual(rw, got) {
			t.Errorf("SharedArtifactsDir() %q overlaps %q", got, rw)
		}
	}
	if gotUnder := SharedArtifactsDirUnder("/custom/home"); gotUnder != "/custom/home/.local/share/yolo-jail/artifacts" {
		t.Errorf("SharedArtifactsDirUnder = %q", gotUnder)
	}
	t.Setenv("HOME", "")
	if empty := SharedArtifactsDir(); empty != "" {
		t.Errorf("SharedArtifactsDir() with empty HOME = %q, want empty", empty)
	}
}

func TestLocksDir(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	want := filepath.Join("/home/someone", ".local", "share", "yolo-jail", "locks")
	if got := LocksDir(); got != want {
		t.Errorf("LocksDir() = %q, want %q", got, want)
	}
	if got := LocksDir(); got != filepath.Join(GlobalStorage(), "locks") {
		t.Errorf("LocksDir() = %q, not GlobalStorage()/locks", got)
	}
}

// SharedTreeCopyRootUnder is the machine-wide tree-copy root: <GlobalStorage>/tree-copies, outside
// GlobalCache (which jails mount read-write), so every workspace on podman and macos-user shares it.
func TestSharedTreeCopyRootUnderIsGlobalStorageTreeCopies(t *testing.T) {
	h := filepath.Join(t.TempDir(), "h")
	got := SharedTreeCopyRootUnder(h)
	if want := filepath.Join(GlobalStorageUnder(h), "tree-copies"); got != want {
		t.Fatalf("SharedTreeCopyRootUnder(%q) = %q, want %q", h, got, want)
	}
	if cache := filepath.Join(GlobalStorageUnder(h), "cache"); got == cache || strings.HasPrefix(got, cache+string(filepath.Separator)) {
		t.Fatalf("SharedTreeCopyRootUnder(%q) = %q lies inside the jail-writable cache %q", h, got, cache)
	}
}

// SharedTreeCopyRoot follows the current home, and is "" when home resolves to "/" (as
// EmbeddedPacksDir is), so nothing lands under the filesystem root.
func TestSharedTreeCopyRootFollowsHomeAndIsEmptyAtRoot(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	if got, want := SharedTreeCopyRoot(), SharedTreeCopyRootUnder(h); got != want {
		t.Fatalf("SharedTreeCopyRoot() = %q, want %q", got, want)
	}
	t.Setenv("HOME", "/")
	if got := SharedTreeCopyRoot(); got != "" {
		t.Fatalf("SharedTreeCopyRoot() with HOME=/ = %q, want \"\"", got)
	}
}
