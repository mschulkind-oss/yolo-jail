// Package loopholes is the host-side registry that discovers, validates, and
// translates "loophole" manifests into container-runtime flags. A loophole is
// a single declared host<->jail permeability point (Claude OAuth broker TLS
// intercept, host-process viewer, audio socket pass-through).
//
// The manifest SCHEMA is not here: it lives in internal/loopholedecl, a leaf
// package the pack footprint can import (this one cannot be imported from there —
// see schema.go). What this package owns is everything the schema cannot decide on
// its own: resolving the module-dir tokens against real paths, evaluating
// `requires`, per-loophole state dirs, discovery order and precedence, the runtime
// argv, and toggling `enabled` in a manifest on disk.
package loopholes

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

// Source labels, ordered weakest -> strongest: pack < config.
//
// THERE USED TO BE FOUR, and both departures are channels that stopped existing rather
// than labels that got tidied away.
//
// `user` labelled a manifest hand-placed in RetiredUserLoopholesDir. It went with the
// channel (OQ-LP10) and must not come back under another name: it was the one source
// that started a host daemon with no selection step at all — drop a directory in and
// every launch discovered it — which contradicts AGENTS.md's "nothing is active by
// default" in the one place it matters most.
//
// `bundled` labelled a manifest inside `bundled_loopholes/`, embedded in the binary. It
// went the same way on 2026-08-19, when the last of them — `claude-oauth-broker` —
// became a contribution of `packs/claude` (docs/reference/loophole-system.md OQ-BP4). Two
// things that hung off the label went with it: the pack-shipped subset's exemption
// (`publishes: "endpoint"` was available to a bundled manifest and refused to a pack's),
// and the placement rule's exemption (yolo's own content inside the mounted workspace).
// Both were true of `bundled` because it meant "the yolo binary's own content", and a
// PACK — official or not — is judged rather than exempted. A pack (the conventional
// local one included) carries the same manifest with the same loader, and reaches the
// per-launch disclosure on the way.
//
// What the remaining order expresses: a config entry overrides a pack's loophole, which
// is what bundled/config already behaved like
// (docs/reference/loophole-system.md#selection-and-discovery, "Two sources, and the ordering
// is pack < config"). Name collisions never reach an ordering at
// all — the launch pre-flight (run.PackLoopholeNameConflicts) is fatal on them.
const (
	SourcePack          = "pack"
	SourceConfig        = "config"
	SourceCoreHTTPProxy = "core-http-proxy"
)

// RetiredUserLoopholesDir returns the hand-placed loopholes directory that yolo
// used to DISCOVER from and no longer reads at all (OQ-LP10, ruled yes in
// docs/reference/loophole-system.md#why-its-this-way). It survives as a path only so the
// migration notice can name it — see retired.go.
//
// Package var so tests can point it somewhere empty: a developer's real machine
// may well still have the directory, and a test that let the notice fire off it
// would pass or fail depending on whose home it ran in.
var RetiredUserLoopholesDir = func() string {
	return filepath.Join(paths.GlobalStorage(), "loopholes")
}

// StateDirFor returns the writable per-loophole state directory. Package var
// so tests can monkeypatch it.
var StateDirFor = func(name string) string {
	return paths.LoopholeStateDir(name)
}

// Loophole is one RESOLVED loophole: a decoded manifest (loopholedecl.Manifest)
// with its tokens substituted against this machine, plus where it came from.
type Loophole struct {
	Name          string
	Description   string
	ClientBin     string
	Path          string
	Enabled       bool
	Transport     string
	Lifecycle     string
	Intercepts    []Intercept
	BrokerIP      string
	CACert        string // "" == None
	CACertSet     bool
	JailEnv       *EnvMap
	DoctorCmd     []string // nil == None
	DoctorCmdSet  bool
	doctorCmdDecl []string // Original manifest tokens for settings-only doctor re-resolution.
	HostDaemon    *HostDaemon
	JailDaemon    *JailDaemon
	HostBindMount []HostBindMount
	HostDevices   []string
	// StateFiles narrows what crosses from the per-loophole state dir into the
	// jail: paths relative to StateDir(), each mounted as a single :ro file.
	// nil/empty keeps the historical whole-directory mount, so an external
	// manifest without the key does not change meaning. Declaring it is
	// least-privilege — see runtime.go and issue #33 (the broker CA's PRIVATE
	// key rode the whole-dir mount into every jail, where nothing reads it).
	StateFiles []string
	Requires   Requires
	// Platforms / PlatformsSet carry the manifest's `platforms` declaration
	// verbatim — WHERE this loophole can run at all, which `requires` cannot say
	// (docs/reference/loophole-system.md#requires-platforms-and-the-difference). Evaluated by
	// SupportedHere (load.go); absent
	// (PlatformsSet false) means every platform, so every manifest written before
	// the key existed keeps its meaning.
	Platforms    []string
	PlatformsSet bool
	// Serves carries the manifest's `serves` declaration verbatim: the CAPABILITIES —
	// named jobs — this loophole implements (docs/reference/pack-system.md). Nil or
	// empty means "not participating", which is what makes this mechanism unable to
	// change the behaviour of any manifest that does not opt in.
	Serves []string
	// Settings carries the manifest's `settings` declarations verbatim: the config
	// keys THIS loophole owns, under `loopholes.<name>.settings`
	// (docs/reference/pack-system.md). Nil or empty means it owns none, which is
	// every manifest written before the block existed.
	//
	// Verbatim rather than resolved, because a declaration is a fact about the
	// manifest and the VALUES are a fact about the config — they meet in
	// ResolveSettings (settings.go), which is the only place that combines the two.
	Settings []Setting
	// Brokered is the manifest's `brokered` block verbatim, or nil
	// (loopholedecl/brokered.go): the loophole's repository scope source, read from the
	// workspace's remotes at each fresh launch, approved in the config-change diff and
	// handed to its daemon in the launch's scope file.
	Brokered *Brokered
	// CallBroker is the selected manifest's call-broker declaration. It is metadata only until
	// the core call pipeline is implemented; it never admits a daemon by itself.
	CallBroker *loopholedecl.CallBroker
	// HTTPProxy is the selected manifest's declarative HTTP/SSE auth-proxy declaration.
	HTTPProxy *loopholedecl.HTTPProxy
	// CoreHTTPProxyEnv is the optional environment variable name(s) exported as
	// http://<listen> into granted jails for a pack-free [http_proxy.<name>].
	CoreHTTPProxyEnv []string
	// CoreHTTPProxySettings holds the pre-resolved settings (url, token_file,
	// allowed_routes, allowed_methods) for a pack-free [http_proxy.<name>].
	CoreHTTPProxySettings *jsonx.OrderedMap
	// Grants is the manifest's `[[grants]]` declarations verbatim (loopholedecl/grants.go): the
	// grant kinds a project can be granted. Nil means the loophole is ungated.
	Grants []Grant
	// Access is the manifest's top-level `access` line ("read the host's journal"), what the
	// loophole reaches, which the grant file hands its daemon for every refusal. Set exactly when
	// Grants is.
	Access string
	// LegacyDefaultOff is the manifest's LegacyDefaultOff (loopholedecl): a legacy manifest's
	// `default_enabled: false`, read through the legacy window (docs/reference/config/rulings.md
	// LC-D10). Nothing of the loophole starts or crosses until the launch holds its grant
	// (gateAdmitsCrossing, runtime.go).
	LegacyDefaultOff bool
	// Binaries and BinaryRefs carry the manifest's `binaries` declarations and which of them
	// its argvs name, verbatim (loopholedecl/binaries.go). The argvs themselves are resolved
	// at load (resolve, load.go); BinaryNeeds (binaries.go) is where the two meet this
	// machine's platform and the cache.
	Binaries   []Binary
	BinaryRefs BinaryRefs
	// InheritFromParentJail is the manifest's `inherit_from_parent_jail` block verbatim, or nil
	// (loopholedecl/parentjail.go): the variables a nested launch sharing the launching jail's
	// loopback may take this loophole's pointer from, and the line it prints when it does.
	InheritFromParentJail *ParentJailInheritance
	// SupersededBy is the claims that retired every capability this loophole serves —
	// set at DISCOVERY, where the selected packs' claims and the loophole records are
	// both in hand. Never a manifest declaration: the same manifest is superseded under
	// one pack selection and not under another, so it is a fact about the resolved set.
	// See supersede.go.
	SupersededBy []PackSupersession
	// Pack is the actual selected pack that contributed this loophole. It is empty for config or
	// other non-pack sources and is never derived from Name.
	Pack   string
	Source string
	// SkewNotes are the version-skew reports from the TOLERANT manifest read: one
	// line per manifest key this build does not know, so the declaration is not
	// honored. NOT errors — a manifest key only a newer yolo knows must not make
	// the loophole vanish, which is exactly what the tolerant read exists for — but
	// never silent either: loadModuleDirs warns each one, so a DEGRADED loophole (a
	// key this build cannot act on) is as visible as a rejected one. Always empty
	// on the strict authoring path, where the same manifest is refused outright.
	// Mirrors packload.Pack.SkewNotes.
	SkewNotes []string
}

// FromConfig reports whether this loophole came from a yolo-jail.jsonc
// loopholes: entry (no manifest file).
func (l *Loophole) FromConfig() bool { return l.Source == SourceConfig }

// HasCA reports whether ca_cert is set and points at a regular file.
func (l *Loophole) HasCA() bool {
	if !l.CACertSet || l.CACert == "" {
		return false
	}
	fi, err := os.Stat(l.CACert)
	return err == nil && fi.Mode().IsRegular()
}

func (l *Loophole) StateDir() string { return StateDirFor(l.Name) }

// inJail reports whether YOLO_VERSION is present in the environment (an empty
// value still counts).
func inJail() bool {
	_, ok := os.LookupEnv("YOLO_VERSION")
	return ok
}

// RequirementsMet evaluates `requires` — the PROBE half of activation ("the thing
// I need is present"). It deliberately does NOT fold in the `platforms`
// declaration: the two answers have different fixes (install it vs. nothing you
// can do), and Active() below is where they meet.
func (l *Loophole) RequirementsMet() bool {
	if inJail() {
		return l.inJailActive()
	}
	req := l.Requires
	if req.CommandOnPathSet {
		if _, err := exec.LookPath(req.CommandOnPath); err != nil {
			return false
		}
	}
	if req.FileExistsSet {
		expanded := expandEnv(req.FileExists)
		if expanded == "" || !pathExists(expanded) {
			return false
		}
	}
	return true
}

func (l *Loophole) inJailActive() bool {
	if len(l.HostBindMount) == 0 {
		return true
	}
	for _, bm := range l.HostBindMount {
		if pathExists(bm.Container) {
			return true
		}
	}
	return false
}

// Active is the one predicate RuntimeArgsFor and the run pipeline gate on.
//
// FIVE gates, ordered cheapest-and-most-categorical first, so no gate does work in
// service of a message a later one would have replaced:
//
//	Enabled          the user's switch
//	!Superseded()    a selected pack says the job no longer needs doing — a field
//	                 read, decided once at discovery (supersede.go)
//	SupportedHere()  the machine cannot run it at all; nothing is installable — a
//	                 `platforms` miss, or a binary with no build for this machine
//	BinariesFetched()every build it runs is in the pack-binary cache (binaries.go): a
//	                 probe with one fix, `yolo pack install`, since a launch never
//	                 fetches (docs/reference/pack-binaries.md BP-D1)
//	RequirementsMet()the `requires` probes (exec.LookPath, os.Stat)
//
// Superseded() sits second rather than third because it is the cheapest of the
// three added gates AND because it belongs with `Enabled`: both are decisions a
// user's configuration made, where the two below are facts about the machine. The
// order here matches InactiveReason's branch order exactly, which is what stops the
// gate and the explanation from disagreeing about WHY something is off.
//
// (The design doc writes the rule as `Enabled && RequirementsMet() && !Superseded()`
// and calls supersession "a third gate". That was written against a two-gate
// Active(); SupportedHere() had already landed, so it is the FOURTH — and the
// relative order of the two it does not mention is what the paragraph above
// settles.)
func (l *Loophole) Active() bool {
	return l.Enabled && !l.Superseded() && l.SupportedHere() && l.BinariesFetched() &&
		l.RequirementsMet()
}

// Returns "" for None.
func (l *Loophole) InactiveReason() (string, bool) {
	if !l.Enabled {
		return "disabled", true
	}
	// Supersession, before every machine fact, because an unexplained disappearance is
	// the failure mode this whole design exists to avoid: a loophole a pack turned off
	// must say WHICH pack and WHY, not "'claude' not on PATH" (which may also be true
	// and is not the answer the reader needs). Same position as in Active().
	if reason, ok := l.SupersessionReason(); ok {
		return reason, true
	}
	// Before the `requires` probes, and before the in-jail branch, for the reason
	// the field exists: an unsupported platform reported as an unmet requirement
	// reads as "install the missing thing", and on a Linux-only daemon under macOS
	// that advice can never succeed.
	if reason, ok := l.UnsupportedHereReason(); ok {
		return reason, true
	}
	// Before the in-jail branch, which applies its own rule inside BinariesFetched (a
	// jail daemon's build counts once it is mounted), and before `requires`, whose
	// fixes are the user's to find where this one is named.
	if reason, ok := l.UnfetchedBinaryReason(); ok {
		return reason, true
	}
	if inJail() {
		if len(l.HostBindMount) > 0 && !l.inJailActive() {
			return "host-side wiring not visible in this jail", true
		}
		return "", false
	}
	req := l.Requires
	if req.CommandOnPathSet {
		if _, err := exec.LookPath(req.CommandOnPath); err != nil {
			return pytext.Repr(req.CommandOnPath) + " not on PATH", true
		}
	}
	if req.FileExistsSet {
		expanded := expandEnv(req.FileExists)
		if expanded == "" || !pathExists(expanded) {
			raw := req.FileExists
			shown := expanded
			if shown == "" {
				shown = "<empty after env expansion>"
			}
			return "host path " + pytext.Repr(raw) + " missing (resolved to " + pytext.Repr(shown) + ")", true
		}
	}
	return "", false
}

// _ENV_REF: \$\{([^}]+)\}|\$([A-Za-z_][A-Za-z0-9_]*)
var envRef = regexp.MustCompile(`\$\{([^}]+)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// expandEnv expands ${VAR}/$VAR references against the environment.
// Unresolved refs collapse to the empty string (deliberately unlike shell).
func expandEnv(s string) string {
	return envRef.ReplaceAllStringFunc(s, func(m string) string {
		sub := envRef.FindStringSubmatch(m)
		name := sub[1]
		if name == "" {
			name = sub[2]
		}
		return os.Getenv(name)
	})
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// resolve symlinks + ".." as far as the filesystem allows, falling back to a
// lexical clean when the path doesn't exist. Matches internal/config's resolve.
func resolvePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if evaled, err := filepath.EvalSymlinks(abs); err == nil {
		return evaled
	}
	return filepath.Clean(abs)
}
